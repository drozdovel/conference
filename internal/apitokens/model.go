// Package apitokens owns long-lived API tokens: company-scoped bearer
// credentials for programmatic admin access (Claude Code / the MCP server).
// A token authorizes a request exactly like a user session JWT — it carries a
// company and a role — so the same requireAuth / requireRole gates apply.
package apitokens

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Domain errors returned by the apitokens package.
var (
	ErrNotFound   = errors.New("api token not found")
	ErrValidation = errors.New("validation failed")
)

// SecretPrefix is the fixed leading marker of every token secret. Auth uses it
// to tell an API token apart from a session JWT before any lookup.
const SecretPrefix = "cft_"

// Role is a token's permission level. It mirrors users.Role and the database
// CHECK constraint; it is kept local so this package needs no users import.
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Valid reports whether r is a recognised role.
func (r Role) Valid() bool { return r == RoleAdmin || r == RoleMember }

// Token is an API token as stored in the database. The secret and its hash
// never leave the server — Token carries neither: the plaintext is returned
// exactly once at creation (see Minted), and only its SHA-256 hash is stored.
type Token struct {
	ID         uuid.UUID  `json:"id"`
	CompanyID  uuid.UUID  `json:"companyId"`
	CreatedBy  *uuid.UUID `json:"createdBy,omitempty"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Role       Role       `json:"role"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	RevokedAt  *time.Time `json:"revokedAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// Revoked reports whether the token has been revoked.
func (t Token) Revoked() bool { return t.RevokedAt != nil }

// Minted is the result of creating a token: the stored Token plus the plaintext
// secret. The secret is present only here and is never persisted.
type Minted struct {
	Token  Token  `json:"token"`
	Secret string `json:"secret"`
}

// CreateInput is the payload for minting a token. CompanyID and CreatedBy come
// from the authenticated caller.
type CreateInput struct {
	CompanyID uuid.UUID
	CreatedBy uuid.UUID
	Name      string
	Role      Role
	// ExpiresInDays is optional; 0 means the token never expires.
	ExpiresInDays int
}
