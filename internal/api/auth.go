package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/botassist/conference/internal/apitokens"
	"github.com/botassist/conference/internal/users"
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
	return s.parseToken(raw)
}

// authenticateToken verifies an API token and maps it to an identity. The
// token's company and role scope and authorize the request exactly as a JWT's
// claims would; UserID is the admin who minted it (zero if that user is gone).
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
	id := identity{CompanyID: token.CompanyID, Role: users.Role(token.Role)}
	if token.CreatedBy != nil {
		id.UserID = *token.CreatedBy
	}
	return id, nil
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
