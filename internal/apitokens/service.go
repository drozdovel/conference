package apitokens

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	maxNameLength = 120
	secretBytes   = 32 // 256 bits of entropy in the random part
	prefixChars   = 6  // visible characters kept after SecretPrefix for display
	maxExpiryDays = 3650
)

// Service holds API token business logic: minting, verification and revocation.
type Service struct {
	repo *Repository
}

// NewService builds an API token Service.
func NewService(repo *Repository) *Service { return &Service{repo: repo} }

// Mint validates the input, generates a cryptographically random secret and
// stores only its SHA-256 hash. The plaintext secret is returned once, in
// Minted — it cannot be recovered afterwards.
func (s *Service) Mint(ctx context.Context, in CreateInput) (Minted, error) {
	if in.CompanyID == uuid.Nil {
		return Minted{}, fmt.Errorf("%w: company is required", ErrValidation)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > maxNameLength {
		return Minted{}, fmt.Errorf("%w: name must be 1..%d characters", ErrValidation, maxNameLength)
	}
	role := in.Role
	if role == "" {
		role = RoleAdmin
	}
	if !role.Valid() {
		return Minted{}, fmt.Errorf("%w: role must be 'admin' or 'member'", ErrValidation)
	}
	if in.ExpiresInDays < 0 || in.ExpiresInDays > maxExpiryDays {
		return Minted{}, fmt.Errorf("%w: expiresInDays must be 0..%d", ErrValidation, maxExpiryDays)
	}

	secret, err := generateSecret()
	if err != nil {
		return Minted{}, err
	}

	token := Token{
		CompanyID: in.CompanyID,
		Name:      name,
		Prefix:    secret[:len(SecretPrefix)+prefixChars],
		Role:      role,
	}
	if in.CreatedBy != uuid.Nil {
		createdBy := in.CreatedBy
		token.CreatedBy = &createdBy
	}
	if in.ExpiresInDays > 0 {
		expiresAt := time.Now().Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
		token.ExpiresAt = &expiresAt
	}

	stored, err := s.repo.Insert(ctx, token, hashSecret(secret))
	if err != nil {
		return Minted{}, err
	}
	return Minted{Token: stored, Secret: secret}, nil
}

// Verify resolves a presented secret to its token. It returns ErrNotFound when
// the secret is malformed, unknown, revoked or expired — all indistinguishable
// to the caller. Verify does not record usage; call MarkUsed for that.
func (s *Service) Verify(ctx context.Context, secret string) (Token, error) {
	secret = strings.TrimSpace(secret)
	if !strings.HasPrefix(secret, SecretPrefix) {
		return Token{}, ErrNotFound
	}
	return s.repo.ActiveByHash(ctx, hashSecret(secret))
}

// MarkUsed records that a token was just used. It is best-effort: the caller
// logs but does not fail the request on error.
func (s *Service) MarkUsed(ctx context.Context, id uuid.UUID) error {
	return s.repo.TouchLastUsed(ctx, id)
}

// List returns a company's API tokens, newest first.
func (s *Service) List(ctx context.Context, companyID uuid.UUID) ([]Token, error) {
	return s.repo.ListByCompany(ctx, companyID)
}

// Revoke permanently disables a token within a company.
func (s *Service) Revoke(ctx context.Context, companyID, id uuid.UUID) (Token, error) {
	return s.repo.Revoke(ctx, companyID, id)
}

// generateSecret builds a token secret: SecretPrefix followed by a URL-safe,
// unpadded base64 encoding of 32 random bytes.
func generateSecret() (string, error) {
	buf := make([]byte, secretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("read random: %w", err)
	}
	return SecretPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// hashSecret returns the hex-encoded SHA-256 digest of a secret. The secret has
// 256 bits of entropy, so a plain hash — not bcrypt — is both safe against
// brute force and fast enough for per-request verification.
func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
