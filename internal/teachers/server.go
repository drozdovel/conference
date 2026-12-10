package teachers

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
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
)

type Server struct {
	cfg        config.Config
	db         *pgxpool.Pool
	http       *http.Client
	log        *slog.Logger
	lk         *lk.Client
	s3         *storage.S3
	sessions   *session.Service
	recording  *recording.Service
	roomPrefix string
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
	return &Server{cfg: cfg, db: db, log: log, lk: client, s3: store, roomPrefix: prefix,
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
		if err := s.db.Ping(r.Context()); err != nil {
			writeError(w, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	r.Route("/api/v1/calls", s.routes)
	key := auth.NewSimpleKeyProvider(s.cfg.LiveKit.WebhookKey, s.cfg.LiveKit.WebhookSecret)
	r.Post("/api/v1/media/webhook", s.liveKitWebhook(key))
	return r
}

func (s *Server) RunWorkers(ctx context.Context) {
	go s.runOutbox(ctx)
	go s.watchAccess(ctx)
	for range 3 {
		go s.runCaptures(ctx)
	}
	go s.runMaintenance(ctx)
}
