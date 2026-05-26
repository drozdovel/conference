// Command server runs the conference backend: HTTP API, LiveKit control and
// recording orchestration.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/botassist/conference/internal/api"
	"github.com/botassist/conference/internal/apitokens"
	"github.com/botassist/conference/internal/companies"
	"github.com/botassist/conference/internal/composite"
	"github.com/botassist/conference/internal/config"
	"github.com/botassist/conference/internal/database"
	lk "github.com/botassist/conference/internal/livekit"
	"github.com/botassist/conference/internal/lobby"
	"github.com/botassist/conference/internal/ratelimit"
	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/rooms"
	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/storage"
	"github.com/botassist/conference/internal/summary"
	"github.com/botassist/conference/internal/transcription"
	"github.com/botassist/conference/internal/users"
)

func main() {
	migrateOnly := flag.Bool("migrate", false, "apply database migrations and exit")
	workerOnly := flag.Bool("worker", false, "run only the background workers (no HTTP server, no maintenance) — for a dedicated recording-render box")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	if err := run(*migrateOnly, *workerOnly, log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(migrateOnly, workerOnly bool, log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx := context.Background()
	pool, err := database.Connect(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := database.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	log.Info("database migrations applied")
	if migrateOnly {
		return nil
	}

	s3, err := storage.NewS3(cfg.S3)
	if err != nil {
		return fmt.Errorf("init s3: %w", err)
	}
	if s3 == nil {
		log.Warn("S3 is not configured — recording endpoints will return HTTP 501")
	}

	lkClient := lk.NewClient(cfg.LiveKit, cfg.Room)
	companiesSvc := companies.NewService(companies.NewRepository(pool))
	usersSvc := users.NewService(users.NewRepository(pool))
	apiTokensSvc := apitokens.NewService(apitokens.NewRepository(pool))
	roomsSvc := rooms.NewService(rooms.NewRepository(pool))
	recordingSvc := recording.NewService(recording.NewRepository(pool), lkClient, cfg.S3, s3, log)
	sessionSvc := session.NewService(session.NewRepository(pool))
	lobbySvc := lobby.NewService(lobby.NewRepository(pool))

	transcriptionClient := transcription.NewClient(cfg.Transcription)
	scribeClient := transcription.NewScribeClient(cfg.Transcription)
	if transcriptionClient == nil && scribeClient == nil {
		log.Warn("transcription provider is not configured — meetings will not be transcribed")
	}
	transcriptionSvc := transcription.NewService(
		transcription.NewRepository(pool), recording.NewRepository(pool), sessionSvc,
		s3, transcriptionClient, scribeClient,
		cfg.Transcription.CompositeMode(), cfg.Transcription.KeepAudio, log)

	summaryClient := summary.NewClient(cfg.Summary)
	if summaryClient == nil {
		log.Warn("summary provider is not configured — meetings will not be summarized")
	}
	summarySvc := summary.NewService(
		summary.NewRepository(pool), companiesSvc, roomsSvc, sessionSvc,
		transcriptionSvc, summaryClient, log)

	// Chain the summary enqueue onto transcript completion: every meeting that
	// produces a transcript gets a summary job queued automatically.
	transcriptionSvc.SetOnComplete(summarySvc.SummarizeRoomSession)

	// Composite render worker: turns the per-track captures one meeting
	// produced into a single MP4 (see internal/composite). ffmpeg is taken
	// from PATH — same convention transcription uses (audio.go shells out
	// to ffmpeg too).
	compositeSvc := composite.NewService(
		composite.NewRepository(pool), recording.NewRepository(pool),
		s3, cfg.S3.Prefix, "ffmpeg",
		cfg.Recording.CompositeFFmpegThreads,
		cfg.Recording.KeepTrackCaptures, log)

	// Transcription's composite-mode wait now polls the audio composite
	// queue; without this, it gives up before ffmpeg amix finishes (the
	// composite_audio file row is only written at the end of the audio
	// render). The video composite is on its own slow queue and does not
	// gate transcription.
	transcriptionSvc.SetCompositePendingCheck(compositeSvc.AudioPending)

	// Worker-only mode: skip the HTTP server and the SFU-aware maintenance
	// loop entirely. The dedicated recording box pulls jobs from the same
	// composite_jobs / transcripts queues over the WG tunnel and never needs
	// to serve the API or manage room state.
	if workerOnly {
		log.Info("running in worker-only mode — no HTTP, no maintenance")
		workerCtx, stop := context.WithCancel(context.Background())
		defer stop()
		go compositeSvc.RunWorker(workerCtx)
		go transcriptionSvc.RunWorker(workerCtx)
		go summarySvc.RunWorker(workerCtx)

		shutdown := make(chan os.Signal, 1)
		signal.Notify(shutdown, syscall.SIGINT, syscall.SIGTERM)
		<-shutdown
		log.Info("shutting down workers")
		return nil
	}

	server := api.NewServer(
		cfg, companiesSvc, usersSvc, roomsSvc, recordingSvc, sessionSvc,
		transcriptionSvc, compositeSvc, summarySvc, apiTokensSvc, lobbySvc, lkClient, s3, ratelimit.New(pool),
		func(r *http.Request) error {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			return pool.Ping(ctx)
		},
		log,
	)

	// Background sweeper: closes meetings whose LiveKit room emptied without a
	// room_finished webhook (a recording egress can keep an empty room alive).
	maintCtx, stopMaintenance := context.WithCancel(context.Background())
	defer stopMaintenance()
	go server.RunMaintenance(maintCtx)
	// The composite/transcription/summary workers share their queues across
	// every process that has a worker loop — both the API process here and
	// any dedicated `-worker` box (M2) competing for the same rows via
	// FOR UPDATE SKIP LOCKED. In a split deployment that means two ffmpeg
	// renders can run concurrently — one on the API box, one on the worker
	// box — and the API box typically has the SFU + Postgres + Redis on it
	// already and no memory headroom for ffmpeg. Gate the in-process loop
	// off there; the dedicated worker still handles the queue.
	if cfg.Recording.InProcessWorkersEnabled {
		go transcriptionSvc.RunWorker(maintCtx)
		go compositeSvc.RunWorker(maintCtx)
		go summarySvc.RunWorker(maintCtx)
	} else {
		log.Info("in-process render workers disabled — relying on a dedicated -worker box")
	}

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("http server listening", "addr", cfg.HTTPAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		return err
	case <-stop:
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdownCtx)
	}
}
