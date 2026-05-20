// Package rooms owns conference / permanent room metadata.
package rooms

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a room lookup matches no row.
var ErrNotFound = errors.New("room not found")

// Type distinguishes a one-off conference from an always-on permanent room.
type Type string

const (
	TypeConference Type = "conference"
	TypePermanent  Type = "permanent"
)

// Valid reports whether t is a recognised room type.
func (t Type) Valid() bool { return t == TypeConference || t == TypePermanent }

// Status is the lifecycle state of a room row.
type Status string

const (
	StatusActive   Status = "active"
	StatusArchived Status = "archived"
)

// Room is a conference or permanent room as stored in the database. The DB row
// is the source of truth; the LiveKit room (named by Slug) is ephemeral and is
// auto-created whenever a participant joins.
//
// CompanyID and OwnerID are pointers because rooms created before multi-tenancy
// have neither; every room created through the API carries both.
//
// Password and WaitingRoom gate the public join path. Password is stored in
// plaintext so the host can view and share it; it is therefore only ever
// returned on the host-authenticated room endpoints, never on the public ones.
type Room struct {
	ID              uuid.UUID  `json:"id"`
	Slug            string     `json:"slug"`
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	Type            Type       `json:"type"`
	Status          Status     `json:"status"`
	Password        string     `json:"password"`
	WaitingRoom     bool       `json:"waitingRoom"`
	CompanyID       *uuid.UUID `json:"companyId,omitempty"`
	OwnerID         *uuid.UUID `json:"ownerId,omitempty"`
	ScheduledAt     *time.Time `json:"scheduledAt,omitempty"`
	MaxParticipants int        `json:"maxParticipants"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

// CreateInput is the validated payload for creating a room. CompanyID and
// OwnerID come from the authenticated caller. An empty Slug means "allocate a
// random one".
type CreateInput struct {
	CompanyID       uuid.UUID
	OwnerID         uuid.UUID
	Slug            string
	Name            string
	Description     string
	Type            Type
	Password        string
	WaitingRoom     bool
	ScheduledAt     *time.Time
	MaxParticipants int
}

// UpdateInput carries optional field updates; nil fields are left unchanged.
type UpdateInput struct {
	Slug            *string
	Name            *string
	Description     *string
	Password        *string
	WaitingRoom     *bool
	ScheduledAt     *time.Time
	MaxParticipants *int
}
