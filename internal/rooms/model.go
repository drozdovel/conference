// Package rooms owns room metadata.
package rooms

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a room lookup matches no row.
var ErrNotFound = errors.New("room not found")

// Status is the lifecycle state of a room row.
type Status string

const (
	StatusActive   Status = "active"
	StatusArchived Status = "archived"
)

// Room is a meeting room as stored in the database. The DB row is the source
// of truth; the LiveKit room (named by Slug) is ephemeral and is auto-created
// whenever a participant joins.
//
// CompanyID and OwnerID are pointers because rooms created before multi-tenancy
// have neither; every room created through the API carries both.
//
// Password and WaitingRoom gate the public join path. Password is stored in
// plaintext so the host can view and share it; it is therefore only ever
// returned on the host-authenticated room endpoints, never on the public ones.
//
// PrivateSessions gates the authenticated admin surface: when it is on, the
// room and its session history are reachable only by OwnerID and the users in
// MemberIDs. MemberIDs is populated only on single-room reads (it is omitted
// from the rooms list to avoid a per-row query).
type Room struct {
	ID              uuid.UUID   `json:"id"`
	Slug            string      `json:"slug"`
	Name            string      `json:"name"`
	Description     string      `json:"description"`
	Status          Status      `json:"status"`
	Password        string      `json:"password"`
	WaitingRoom     bool        `json:"waitingRoom"`
	PrivateSessions bool        `json:"privateSessions"`
	CompanyID       *uuid.UUID  `json:"companyId,omitempty"`
	OwnerID         *uuid.UUID  `json:"ownerId,omitempty"`
	MemberIDs       []uuid.UUID `json:"memberIds,omitempty"`
	ScheduledAt     *time.Time  `json:"scheduledAt,omitempty"`
	MaxParticipants int         `json:"maxParticipants"`
	CreatedAt       time.Time   `json:"createdAt"`
	UpdatedAt       time.Time   `json:"updatedAt"`
}

// CreateInput is the validated payload for creating a room. CompanyID and
// OwnerID come from the authenticated caller. An empty Slug means "allocate a
// random one". MemberIDs is the private-session access list (ignored unless
// PrivateSessions is on); the owner always has access and need not be listed.
type CreateInput struct {
	CompanyID       uuid.UUID
	OwnerID         uuid.UUID
	Slug            string
	Name            string
	Description     string
	Password        string
	WaitingRoom     bool
	PrivateSessions bool
	MemberIDs       []uuid.UUID
	ScheduledAt     *time.Time
	MaxParticipants int
}

// UpdateInput carries optional field updates; nil fields are left unchanged. A
// non-nil MemberIDs replaces the room's whole access list (an empty slice
// clears it).
type UpdateInput struct {
	Slug            *string
	Name            *string
	Description     *string
	Password        *string
	WaitingRoom     *bool
	PrivateSessions *bool
	MemberIDs       *[]uuid.UUID
	ScheduledAt     *time.Time
	MaxParticipants *int
}
