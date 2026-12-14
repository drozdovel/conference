package teachers

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/botassist/conference/internal/config"
	lk "github.com/botassist/conference/internal/livekit"
	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/livekit/protocol/auth"
	"golang.org/x/sync/singleflight"
)

type Server struct {
	sockets             chan struct{}
	captureReady        chan struct{}
	background          *pgxpool.Pool
	prepares, finishing singleflight.Group
	admission           admission
	cfg                 config.Config
	db                  *pgxpool.Pool
	http                *http.Client
	log                 *slog.Logger
	lk                  *lk.Client
	s3                  *storage.S3
	sessions            *session.Service
	recording           *recording.Service
	roomPrefix          string
}

func New(cfg config.Config, db *pgxpool.Pool, store *storage.S3, log *slog.Logger) *Server {
	client := lk.NewClient(cfg.LiveKit, cfg.Room)
	egressS3 := cfg.S3
	if cfg.S3.EgressEndpoint != "" {
		egressS3.Endpoint = cfg.S3.EgressEndpoint
	}
	prefix := "teachers:"
	if cfg.TeachersRoomNamespace != "" {
		prefix += cfg.TeachersRoomNamespace + ":"
	}
	limit := cfg.SignalingLimit
	if limit == 0 {
		limit = 2048
	}
	return &Server{sockets: make(chan struct{}, limit), captureReady: make(chan struct{}, 3),
		cfg: cfg, db: db, log: log, lk: client, s3: store, roomPrefix: prefix,
		sessions:  session.NewService(session.NewRepository(db)),
		recording: recording.NewService(recording.NewRepository(db), client, egressS3, store, log),
		http: &http.Client{Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (s *Server) callID(room string) (string, bool) {
	id, matches := strings.CutPrefix(room, s.roomPrefix)
	_, err := uuid.Parse(id)
	return id, matches && len(id) == 36 && err == nil
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	target, err := url.Parse(s.cfg.LiveKit.APIURL)
	if err == nil && target.Host != "" {
		signal := r.With(cors.Handler(cors.Options{AllowedOrigins: s.cfg.CORSOrigins, AllowedMethods: []string{"GET"}}))
		for _, path := range []string{"/rtc", "/rtc/validate", "/rtc/v1", "/rtc/v1/validate"} {
			signal.Get(path, s.signaling(target))
			signal.Options(path, s.signaling(target))
		}
	}
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 750*time.Millisecond)
		defer cancel()
		if err := s.db.Ping(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	r.Get("/metrics", s.metrics)
	r.With(middleware.Throttle(512)).Route("/api/v1/calls", s.routes)
	key := auth.NewSimpleKeyProvider(s.cfg.LiveKit.APIKey, s.cfg.LiveKit.APISecret)
	r.With(middleware.Throttle(256), middleware.Timeout(15*time.Second)).Post("/api/v1/media/webhook", s.liveKitWebhook(key))
	return r
}

func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	s.admission.mu.Lock()
	queued := s.admission.queued
	s.admission.mu.Unlock()
	fmt.Fprintf(w, "conference_signaling_active %d\nconference_signaling_limit %d\nconference_admission_pending %d\n", len(s.sockets), cap(s.sockets), queued)
	for role, pool := range map[string]*pgxpool.Pool{"api": s.db, "background": s.background} {
		if pool == nil || role == "background" && pool == s.db {
			continue
		}
		stats := pool.Stat()
		for name, value := range map[string]any{
			"acquired": stats.AcquiredConns(), "limit": stats.MaxConns(), "idle": stats.IdleConns(),
			"wait_total": stats.EmptyAcquireCount(), "acquire_seconds_total": stats.AcquireDuration().Seconds(),
			"cancel_total": stats.CanceledAcquireCount(),
		} {
			fmt.Fprintf(w, "conference_pg_%s{role=%q} %v\n", name, role, value)
		}
	}
}

// RunWorkers starts the media queues with their share of the connection budget.
// Drain them before closing either pool, including capture compensation on shutdown.
func (s *Server) RunWorkers(ctx context.Context, pool *pgxpool.Pool) func() {
	s.background = pool
	worker := New(s.cfg, pool, s.s3, s.log)
	worker.captureReady = s.captureReady
	ctx, cancel := context.WithCancel(ctx)
	var jobs sync.WaitGroup
	for _, run := range []func(context.Context){worker.runOutbox, worker.watchAccess, worker.runCaptures, worker.runCaptures, worker.runCaptures, worker.runMaintenance} {
		jobs.Go(func() { run(ctx) })
	}
	return func() { cancel(); jobs.Wait() }
}
