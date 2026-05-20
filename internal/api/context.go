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

const (
	identityKey ctxKey = iota
	roomHostKey
	roomChatKey
)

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

// withRoomHost returns a copy of ctx carrying the room a room-host token
// authorizes control of.
func withRoomHost(ctx context.Context, roomID uuid.UUID) context.Context {
	return context.WithValue(ctx, roomHostKey, roomID)
}

// roomHostFrom extracts the room placed by requireRoomHost. ok is false when
// the request did not pass through requireRoomHost.
func roomHostFrom(ctx context.Context) (roomID uuid.UUID, ok bool) {
	roomID, ok = ctx.Value(roomHostKey).(uuid.UUID)
	return roomID, ok
}

type roomChatIdentity struct {
	RoomSlug string
	Identity string
	Name     string
}

func withRoomChat(ctx context.Context, id roomChatIdentity) context.Context {
	return context.WithValue(ctx, roomChatKey, id)
}

func roomChatFrom(ctx context.Context) (id roomChatIdentity, ok bool) {
	id, ok = ctx.Value(roomChatKey).(roomChatIdentity)
	return id, ok
}
