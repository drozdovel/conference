// Command server runs the Teachers Calls media service or its render worker.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/botassist/conference/internal/composite"
	"github.com/botassist/conference/internal/config"
	"github.com/botassist/conference/internal/database"
	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/storage"
	"github.com/botassist/conference/internal/teachers"
)

func main() {
	migrate := flag.Bool("migrate", false, "apply migrations and exit")
	worker := flag.Bool("worker", false, "run the render queue without HTTP")
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, *migrate, *worker, log); err != nil {
		log.Error("Teachers Calls", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, migrate, worker bool, log *slog.Logger) error {
	cfg, err := config.Load(!migrate && !worker)
	if err != nil {
		return err
	}
	var backgroundSize int32
	if !worker && !migrate && cfg.DatabaseMaxConns >= 5 {
		backgroundSize = max(1, cfg.DatabaseMaxConns/5)
	}
	pool, err := database.Connect(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns-backgroundSize)
	if err != nil {
		return err
	}
	defer pool.Close()
	if migrate || cfg.MigrateOnStart {
		if err := database.Migrate(ctx, pool); err != nil || migrate {
			return err
		}
	}
	store, err := storage.NewS3(cfg.S3)
	if err != nil {
		return err
	}
	if worker || cfg.Recording.InProcessWorkersEnabled && store != nil {
		ffmpeg, err := exec.LookPath("ffmpeg")
		if err != nil {
			return fmt.Errorf("recording worker needs ffmpeg: %w", err)
		}
		if store == nil {
			return errors.New("recording worker needs S3")
		}
		render := composite.NewService(composite.NewRepository(pool), recording.NewRepository(pool), store,
			cfg.S3.Prefix, ffmpeg, cfg.Recording.CompositeFFmpegThreads, cfg.Recording.KeepTrackCaptures, log)
		if worker {
			render.RunWorker(ctx)
			return nil
		}
		go render.RunWorker(ctx)
	}
	if cfg.TeachersCallToken == "" {
		return errors.New("configure APP_CALLS_TOKEN and APP_CALLS_WEBHOOK_URL")
	}
	calls := teachers.New(cfg, pool, store, log)
	background := pool
	if backgroundSize > 0 {
		background, err = database.Connect(ctx, cfg.DatabaseURL, backgroundSize)
		if err != nil {
			return err
		}
		defer background.Close()
	}
	drain := calls.RunWorkers(ctx, background)
	defer drain()
	return serve(ctx, cfg.HTTPAddr, calls.Handler())
}

func serve(ctx context.Context, addr string, handler http.Handler) error {
	server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	failure := make(chan error, 1)
	go func() { failure <- server.ListenAndServe() }()
	select {
	case err := <-failure:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
