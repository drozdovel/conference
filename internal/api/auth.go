package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/botassist/conference/internal/apitokens"
	"github.com/botassist/conference/internal/users"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// sessionClaims is the payload of a user session JWT. Subject is the user id;
// cid and role scope and authorize every request without a database round-trip.
type sessionClaims struct {
	CompanyID string `json:"cid"`
	Role      string `json:"role"`
	jwt.RegisteredClaims
}

// mintToken issues a signed session JWT for a user.
func (s *Server) mintToken(u users.User) (string, time.Time, error) {
	expiresAt := time.Now().Add(s.cfg.SessionTTL())
	claims := sessionClaims{
		CompanyID: u.CompanyID.String(),
		Role:      string(u.Role),
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   u.ID.String(),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(s.cfg.JWTSecret))
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expiresAt, nil
}

// parseToken verifies a session JWT and extracts the authenticated identity.
func (s *Server) parseToken(raw string) (identity, error) {
	var claims sessionClaims
	_, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(s.cfg.JWTSecret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return identity{}, err
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return identity{}, errors.New("invalid subject")
	}
	companyID, err := uuid.Parse(claims.CompanyID)
	if err != nil {
		return identity{}, errors.New("invalid company")
	}
	role := users.Role(claims.Role)
	if !role.Valid() {
		return identity{}, errors.New("invalid role")
	}
	return identity{UserID: userID, CompanyID: companyID, Role: role}, nil
}

// authenticate resolves a Bearer credential to the identity it represents. The
// credential is either a session JWT or a long-lived API token; an API token
// is recognised by its fixed prefix before any database lookup.
func (s *Server) authenticate(ctx context.Context, raw string) (identity, error) {
	if strings.HasPrefix(raw, apitokens.SecretPrefix) {
		return s.authenticateToken(ctx, raw)
	}
	id, err := s.parseToken(raw)
	if err != nil {
		return identity{}, err
	}
	user, err := s.users.GetByID(ctx, id.UserID)
	if err != nil {
		return identity{}, err
	}
	if user.CompanyID != id.CompanyID {
		return identity{}, errors.New("session company no longer matches account")
	}
	return identity{UserID: user.ID, CompanyID: user.CompanyID, Role: user.Role}, nil
}

// authenticateToken verifies an API token and maps it to the identity of the
// user it belongs to. The token acts as that user: it resolves to the user's
// current company and role, so a role change or a company move takes effect at
// once — exactly as for a session JWT.
func (s *Server) authenticateToken(ctx context.Context, raw string) (identity, error) {
	token, err := s.apitokens.Verify(ctx, raw)
	if err != nil {
		return identity{}, err
	}
	// Usage tracking is best-effort: a failed metadata write must not reject
	// an otherwise valid credential.
	if err := s.apitokens.MarkUsed(ctx, token.ID); err != nil {
		s.log.Warn("touch api token last-used", "err", err, "token", token.ID)
	}
	user, err := s.users.GetByID(ctx, token.UserID)
	if err != nil {
		return identity{}, err
	}
	return identity{UserID: user.ID, CompanyID: user.CompanyID, Role: user.Role}, nil
}

// requireAuth is middleware that rejects requests without a valid credential
// and stores the authenticated identity in the request context.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || strings.TrimSpace(raw) == "" {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		id, err := s.authenticate(r.Context(), strings.TrimSpace(raw))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid or expired credentials")
			return
		}
		next.ServeHTTP(w, r.WithContext(withIdentity(r.Context(), id)))
	})
}

// requireRole returns middleware that allows only the given role through. It
// must be mounted inside a group already protected by requireAuth.
func (s *Server) requireRole(role users.Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := identityFrom(r.Context())
			if !ok || id.Role != role {
				writeError(w, http.StatusForbidden, "insufficient permissions")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// identityOf returns the authenticated identity for a request. It must only be
// called from handlers mounted behind requireAuth.
func (s *Server) identityOf(r *http.Request) identity {
	id, _ := identityFrom(r.Context())
	return id
}

// roomHostTokenKind marks a JWT as a room-host credential, keeping it disjoint
// from a user session JWT signed with the same secret.
const roomHostTokenKind = "room-host"

// roomHostClaims is the payload of a room-host JWT: a credential that
// authorizes host control of exactly one room. It is minted for a guest who
// supplied the room password and therefore has no company account.
type roomHostClaims struct {
	Kind string `json:"kind"`
	jwt.RegisteredClaims
}

// mintRoomHostToken issues a signed JWT authorizing host control of one room.
// Subject carries the room id, so a handler never trusts a path parameter.
func (s *Server) mintRoomHostToken(roomID uuid.UUID) (string, error) {
	now := time.Now()
	claims := roomHostClaims{
		Kind: roomHostTokenKind,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   roomID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.cfg.SessionTTL())),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(s.cfg.JWTSecret))
	if err != nil {
		return "", err
	}
	return signed, nil
}

// parseRoomHostToken verifies a room-host JWT and returns the room it grants
// host control of. It rejects any token that is not of the room-host kind.
func (s *Server) parseRoomHostToken(raw string) (uuid.UUID, error) {
	var claims roomHostClaims
	_, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(s.cfg.JWTSecret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return uuid.Nil, err
	}
	if claims.Kind != roomHostTokenKind {
		return uuid.Nil, errors.New("not a room-host token")
	}
	roomID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return uuid.Nil, errors.New("invalid room")
	}
	return roomID, nil
}

// requireRoomHost is middleware that admits a request bearing a valid room-host
// token and stores the room it authorizes in the request context.
func (s *Server) requireRoomHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || strings.TrimSpace(raw) == "" {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		roomID, err := s.parseRoomHostToken(strings.TrimSpace(raw))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid or expired credentials")
			return
		}
		next.ServeHTTP(w, r.WithContext(withRoomHost(r.Context(), roomID)))
	})
}

const roomChatTokenKind = "room-chat"

type roomChatClaims struct {
	Kind     string `json:"kind"`
	RoomSlug string `json:"room"`
	Name     string `json:"name"`
	jwt.RegisteredClaims
}

func (s *Server) mintRoomChatToken(roomSlug, identity, name string) (string, error) {
	now := time.Now()
	claims := roomChatClaims{
		Kind:     roomChatTokenKind,
		RoomSlug: roomSlug,
		Name:     name,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   identity,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.cfg.SessionTTL())),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(s.cfg.JWTSecret))
	if err != nil {
		return "", err
	}
	return signed, nil
}

func (s *Server) parseRoomChatToken(raw string) (roomChatIdentity, error) {
	var claims roomChatClaims
	_, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(s.cfg.JWTSecret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return roomChatIdentity{}, err
	}
	if claims.Kind != roomChatTokenKind {
		return roomChatIdentity{}, errors.New("not a room-chat token")
	}
	if strings.TrimSpace(claims.Subject) == "" || strings.TrimSpace(claims.RoomSlug) == "" {
		return roomChatIdentity{}, errors.New("invalid chat token")
	}
	return roomChatIdentity{
		RoomSlug: strings.TrimSpace(claims.RoomSlug),
		Identity: strings.TrimSpace(claims.Subject),
		Name:     strings.TrimSpace(claims.Name),
	}, nil
}

func (s *Server) requireRoomChat(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || strings.TrimSpace(raw) == "" {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		id, err := s.parseRoomChatToken(strings.TrimSpace(raw))
		if err != nil || id.RoomSlug != chi.URLParam(r, "slug") {
			writeError(w, http.StatusUnauthorized, "invalid or expired credentials")
			return
		}
		next.ServeHTTP(w, r.WithContext(withRoomChat(r.Context(), id)))
	})
}
