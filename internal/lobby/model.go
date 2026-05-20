// Package lobby owns waiting-room join requests. When a room has its waiting
// room enabled, a guest's join attempt creates a pending Request instead of
// minting a token; the host admits or denies it and the guest polls until a
// decision is made.
package lobby

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a lobby request lookup matches no row.
var ErrNotFound = errors.New("lobby request not found")

// ErrValidation indicates a caller-supplied payload was rejected.
var ErrValidation = errors.New("validation failed")

// Status is the lifecycle state of a lobby request.
type Status string

const (
	StatusPending  Status = "pending"
	StatusAdmitted Status = "admitted"
	StatusDenied   Status = "denied"
)

// Valid reports whether s is a recognised lobby status.
func (s Status) Valid() bool {
	return s == StatusPending || s == StatusAdmitted || s == StatusDenied
}

// Request is one guest's attempt to enter a room through its waiting room.
type Request struct {
	ID          uuid.UUID  `json:"id"`
	RoomID      uuid.UUID  `json:"roomId"`
	DisplayName string     `json:"displayName"`
	Status      Status     `json:"status"`
	CreatedAt   time.Time  `json:"createdAt"`
	DecidedAt   *time.Time `json:"decidedAt,omitempty"`
}
