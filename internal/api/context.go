package api

import (
	"context"

	"github.com/botassist/conference/internal/users"
	"github.com/google/uuid"
)

// identity is the authenticated principal carried by a request, decoded from
// its session JWT. Every authenticated handler is scoped to one CompanyID.
type identity struct {
	UserID    uuid.UUID
	CompanyID uuid.UUID
	Role      users.Role
}

// IsAdmin reports whether the principal is a company admin.
func (i identity) IsAdmin() bool { return i.Role == users.RoleAdmin }

type ctxKey int

const identityKey ctxKey = iota

// withIdentity returns a copy of ctx carrying the authenticated identity.
func withIdentity(ctx context.Context, id identity) context.Context {
	return context.WithValue(ctx, identityKey, id)
}

// identityFrom extracts the identity placed by requireAuth. ok is false when
// the request did not pass through requireAuth.
func identityFrom(ctx context.Context) (id identity, ok bool) {
	id, ok = ctx.Value(identityKey).(identity)
	return id, ok
}
