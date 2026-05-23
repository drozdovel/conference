// Package api wires the HTTP layer: routing, auth and request handlers.
package api

import (
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/botassist/conference/internal/apitokens"
	"github.com/botassist/conference/internal/companies"
	"github.com/botassist/conference/internal/composite"
	"github.com/botassist/conference/internal/config"
	lk "github.com/botassist/conference/internal/livekit"
	"github.com/botassist/conference/internal/lobby"
	"github.com/botassist/conference/internal/mcpserver"
	"github.com/botassist/conference/internal/ratelimit"
	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/rooms"
	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/storage"
	"github.com/botassist/conference/internal/summary"
	"github.com/botassist/conference/internal/transcription"
	"github.com/botassist/conference/internal/users"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/livekit/protocol/auth"
)

// Server holds the HTTP dependencies and builds the router.
type Server struct {
	cfg           config.Config
	companies     *companies.Service
	users         *users.Service
	rooms         *rooms.Service
	recording     *recording.Service
	sessions      *session.Service
	transcription *transcription.Service
	composite     *composite.Service
	summary       *summary.Service
	apitokens     *apitokens.Service
	lobby         *lobby.Service
	lk            *lk.Client
	s3            *storage.S3 // nil when recording is not configured
	limiter       *ratelimit.Limiter
	ready         func(*http.Request) error
	log           *slog.Logger
	webhookKP     auth.KeyProvider
	mcpHandler    http.Handler
}

// NewServer constructs the HTTP server with its dependencies.
func NewServer(
	cfg config.Config,
	companiesSvc *companies.Service,
	usersSvc *users.Service,
	roomsSvc *rooms.Service,
	recordingSvc *recording.Service,
	sessionSvc *session.Service,
	transcriptionSvc *transcription.Service,
	compositeSvc *composite.Service,
	summarySvc *summary.Service,
	apiTokensSvc *apitokens.Service,
	lobbySvc *lobby.Service,
	client *lk.Client,
	s3 *storage.S3,
	limiter *ratelimit.Limiter,
	ready func(*http.Request) error,
	log *slog.Logger,
) *Server {
	return &Server{
		cfg:           cfg,
		companies:     companiesSvc,
		users:         usersSvc,
		rooms:         roomsSvc,
		recording:     recordingSvc,
		sessions:      sessionSvc,
		transcription: transcriptionSvc,
		composite:     compositeSvc,
		summary:       summarySvc,
		apitokens:     apiTokensSvc,
		lobby:         lobbySvc,
		lk:            client,
		s3:            s3,
		limiter:       limiter,
		ready:         ready,
		log:           log,
		webhookKP:     auth.NewSimpleKeyProvider(cfg.LiveKit.APIKey, cfg.LiveKit.APISecret),
		mcpHandler:    mcpserver.NewHandler(loopbackURL(cfg.HTTPAddr)),
	}
}

// Handler returns the fully-routed HTTP handler.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins: s.cfg.CORSOrigins,
		AllowedMethods: []string{"GET", "POST", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders: []string{"Authorization", "Content-Type"},
		MaxAge:         300,
	}))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, messageResponse{Message: "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if s.ready != nil {
			if err := s.ready(r); err != nil {
				s.log.Warn("readiness failed", "err", err)
				writeError(w, http.StatusServiceUnavailable, "not ready")
				return
			}
		}
		writeJSON(w, http.StatusOK, messageResponse{Message: "ok"})
	})

	// MCP endpoint — the admin API exposed to MCP clients (e.g. Claude Code) as
	// tools. Authenticated per request by an "Authorization: Bearer" API token,
	// not a session JWT. It sits at the root, beside /healthz, so its address
	// stays a bare origin + /mcp.
	r.Handle("/mcp", s.mcpHandler)

	// Every HTTP endpoint is versioned under /api/v1. Bump the prefix for a
	// breaking change rather than mutating routes in place.
	r.Route("/api/v1", func(r chi.Router) {
		// API documentation — a public contract, not a secret.
		r.Get("/openapi.yaml", s.handleOpenAPISpec)
		r.Get("/docs", s.handleDocs)

		// Public endpoints.
		r.With(s.rateLimit("auth:register", 10, time.Minute)).Post("/auth/register", s.handleRegister)
		r.With(s.rateLimit("auth:login", 20, time.Minute)).Post("/auth/login", s.handleLogin)
		r.With(s.requireAuth).Get("/auth/me", s.handleMe)
		r.Get("/rooms/{slug}", s.handlePublicRoom)
		r.With(s.rateLimit("rooms:join", 30, time.Minute)).Post("/rooms/{slug}/join", s.handleJoin)
		r.With(s.rateLimit("rooms:lobby-poll", 180, time.Minute)).Get("/rooms/{slug}/lobby/{requestId}", s.handleLobbyPoll)
		r.Get("/rooms/{slug}/messages", s.handleListMessages)
		r.With(s.rateLimit("rooms:chat", 120, time.Minute), s.requireRoomChat).Post("/rooms/{slug}/messages", s.handlePostMessage)
		// Browser-recorded audio chunks for transcription. A participant streams
		// one chunk every few seconds, so the limit allows many participants.
		r.With(s.rateLimit("rooms:audio", 1200, time.Minute), s.requireRoomChat).Post("/rooms/{slug}/audio", s.handleUploadAudioChunk)

		// Media-server webhook — authenticated by request signature, not session JWT.
		r.Post("/media/webhook", s.handleWebhook)

		// Room-host control — authorized by a room-scoped host token issued to
		// a joiner who supplied the room password, not a company session. The
		// room is carried in the token, so these routes take no {id} param.
		r.Route("/host", func(r chi.Router) {
			r.Use(s.requireRoomHost)
			r.Get("/lobby", s.handleListLobby)
			r.Post("/lobby/{requestId}/admit", s.handleAdmitLobby)
			r.Post("/lobby/{requestId}/deny", s.handleDenyLobby)
			r.Get("/participants", s.handleListParticipants)
			r.Post("/participants/{identity}/mute", s.handleMuteParticipant)
			r.Post("/participants/{identity}/remove", s.handleRemoveParticipant)
			r.Get("/recording/active", s.handleActiveRecording)
			r.Post("/recording/stop", s.handleStopRecording)
			r.Get("/session", s.handleGetHostSession)
			r.Patch("/session", s.handleUpdateHostSession)
		})

		// Authenticated endpoints — require a valid session JWT or API token.
		r.Route("/admin", func(r chi.Router) {
			r.Use(s.requireAuth)

			// Company & team: everyone can read; only admins can mutate.
			r.Get("/company", s.handleGetCompany)
			r.Get("/users", s.handleListUsers)

			// API tokens — long-lived programmatic credentials. Each token
			// belongs to and acts as one user, so every user manages their own.
			r.Get("/api-tokens", s.handleListAPITokens)
			r.Post("/api-tokens", s.handleCreateAPIToken)
			r.Delete("/api-tokens/{id}", s.handleRevokeAPIToken)

			r.Group(func(r chi.Router) {
				r.Use(s.requireRole(users.RoleAdmin))
				r.Patch("/company", s.handleUpdateCompany)
				r.Post("/users", s.handleCreateUser)
				r.Patch("/users/{id}", s.handleUpdateUser)
				r.Delete("/users/{id}", s.handleDeleteUser)
			})

			r.Get("/rooms", s.handleListRooms)
			r.Post("/rooms", s.handleCreateRoom)
			r.Get("/rooms/{id}", s.handleGetRoom)
			r.Patch("/rooms/{id}", s.handleUpdateRoom)
			r.Delete("/rooms/{id}", s.handleArchiveRoom)
			r.Post("/rooms/{id}/reactivate", s.handleReactivateRoom)

			r.Get("/rooms/{id}/participants", s.handleListParticipants)
			r.Post("/rooms/{id}/participants/{identity}/mute", s.handleMuteParticipant)
			r.Post("/rooms/{id}/participants/{identity}/remove", s.handleRemoveParticipant)

			// Waiting room: the host lists pending guests and admits or denies them.
			r.Get("/rooms/{id}/lobby", s.handleListLobby)
			r.Post("/rooms/{id}/lobby/{requestId}/admit", s.handleAdmitLobby)
			r.Post("/rooms/{id}/lobby/{requestId}/deny", s.handleDenyLobby)

			r.Post("/rooms/{id}/recording/start", s.handleStartRecording)
			r.Post("/rooms/{id}/recording/stop", s.handleStopRecording)
			r.Get("/rooms/{id}/recording/active", s.handleActiveRecording)
			r.Get("/rooms/{id}/recordings", s.handleListRecordings)
			r.Get("/recordings/{fileId}/url", s.handleRecordingURL)

			// Company-wide session search; the per-room list lives under /rooms.
			r.Get("/sessions", s.handleListCompanySessions)
			r.Get("/rooms/{id}/sessions", s.handleListSessions)
			r.Get("/sessions/{sessionId}", s.handleGetSession)
			r.Patch("/sessions/{sessionId}", s.handleUpdateSession)
			r.Delete("/sessions/{sessionId}", s.handleDeleteSession)
			r.Post("/sessions/{sessionId}/transcribe", s.handleTranscribeSession)
			r.Post("/sessions/{sessionId}/summarize", s.handleSummarizeSession)
		})
	})

	// Single-page app: the built React frontend (web/ -> public/) is served
	// for every path that is not an API route. spaFileServer falls through to
	// index.html so client-side routing works. Registered last — the explicit
	// /healthz, /readyz, /mcp and /api/v1 routes take precedence.
	r.Handle("/*", spaFileServer(s.cfg.PublicDir))

	return r
}

// loopbackURL turns the API listen address into an origin the in-process MCP
// handler calls back on. The MCP handler is a thin client of /api/v1, looping
// back to this same server over localhost.
func loopbackURL(httpAddr string) string {
	_, port, err := net.SplitHostPort(httpAddr)
	if err != nil || port == "" {
		port = "8080"
	}
	return "http://127.0.0.1:" + port
}
