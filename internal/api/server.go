// Package api wires the HTTP layer: routing, auth and request handlers.
package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/botassist/conference/internal/apitokens"
	"github.com/botassist/conference/internal/companies"
	"github.com/botassist/conference/internal/config"
	lk "github.com/botassist/conference/internal/livekit"
	"github.com/botassist/conference/internal/lobby"
	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/rooms"
	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/storage"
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
	apitokens     *apitokens.Service
	lobby         *lobby.Service
	lk            *lk.Client
	s3            *storage.S3 // nil when recording is not configured
	log           *slog.Logger
	webhookKP     auth.KeyProvider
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
	apiTokensSvc *apitokens.Service,
	lobbySvc *lobby.Service,
	client *lk.Client,
	s3 *storage.S3,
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
		apitokens:     apiTokensSvc,
		lobby:         lobbySvc,
		lk:            client,
		s3:            s3,
		log:           log,
		webhookKP:     auth.NewSimpleKeyProvider(cfg.LiveKit.APIKey, cfg.LiveKit.APISecret),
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

	// Every HTTP endpoint is versioned under /api/v1. Bump the prefix for a
	// breaking change rather than mutating routes in place.
	r.Route("/api/v1", func(r chi.Router) {
		// API documentation — a public contract, not a secret.
		r.Get("/openapi.yaml", s.handleOpenAPISpec)
		r.Get("/docs", s.handleDocs)

		// Public endpoints.
		r.Post("/auth/register", s.handleRegister)
		r.Post("/auth/login", s.handleLogin)
		r.With(s.requireAuth).Get("/auth/me", s.handleMe)
		r.Get("/rooms/{slug}", s.handlePublicRoom)
		r.Post("/rooms/{slug}/join", s.handleJoin)
		r.Get("/rooms/{slug}/lobby/{requestId}", s.handleLobbyPoll)
		r.Get("/rooms/{slug}/messages", s.handleListMessages)
		r.Post("/rooms/{slug}/messages", s.handlePostMessage)

		// LiveKit webhook — authenticated by request signature, not session JWT.
		r.Post("/livekit/webhook", s.handleWebhook)

		// Authenticated endpoints — require a valid session JWT or API token.
		r.Route("/admin", func(r chi.Router) {
			r.Use(s.requireAuth)

			// Company & team: everyone can read; only admins can mutate.
			r.Get("/company", s.handleGetCompany)
			r.Get("/users", s.handleListUsers)
			r.Group(func(r chi.Router) {
				r.Use(s.requireRole(users.RoleAdmin))
				r.Patch("/company", s.handleUpdateCompany)
				r.Post("/users", s.handleCreateUser)
				r.Patch("/users/{id}", s.handleUpdateUser)
				r.Delete("/users/{id}", s.handleDeleteUser)

				// API tokens — long-lived programmatic credentials. Listing
				// shows usage metadata, so it too is admin-only.
				r.Get("/api-tokens", s.handleListAPITokens)
				r.Post("/api-tokens", s.handleCreateAPIToken)
				r.Delete("/api-tokens/{id}", s.handleRevokeAPIToken)
			})

			r.Get("/rooms", s.handleListRooms)
			r.Post("/rooms", s.handleCreateRoom)
			r.Get("/rooms/{id}", s.handleGetRoom)
			r.Patch("/rooms/{id}", s.handleUpdateRoom)
			r.Delete("/rooms/{id}", s.handleArchiveRoom)
			r.Post("/rooms/{id}/reactivate", s.handleReactivateRoom)
			r.Post("/rooms/{id}/host-token", s.handleHostToken)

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
			r.Post("/sessions/{sessionId}/transcribe", s.handleTranscribeSession)
		})
	})

	return r
}
