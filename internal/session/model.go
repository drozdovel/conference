// Package session owns meeting sessions and their in-room chat. A session
// spans one occupied lifetime of a room and groups the recordings, chat and
// transcript a single meeting produced.
package session

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a session lookup matches no row.
var ErrNotFound = errors.New("session not found")

// ErrValidation indicates a caller-supplied payload was rejected.
var ErrValidation = errors.New("validation failed")

// Status is the lifecycle state of a meeting session.
type Status string

const (
	StatusLive  Status = "live"
	StatusEnded Status = "ended"
)

// Valid reports whether s is a recognised session status.
func (s Status) Valid() bool { return s == StatusLive || s == StatusEnded }

// Session is one meeting occurrence in a room. Name and Tags are an optional
// label a host or admin sets to mark and later find the meeting.
type Session struct {
	ID          uuid.UUID  `json:"id"`
	RoomID      uuid.UUID  `json:"roomId"`
	LiveKitRoom string     `json:"mediaRoom"`
	Name        string     `json:"name"`
	Tags        []string   `json:"tags"`
	Status      Status     `json:"status"`
	StartedAt   time.Time  `json:"startedAt"`
	EndedAt     *time.Time `json:"endedAt,omitempty"`
}

// Summary is a Session enriched with aggregate counts for the sessions list.
// RoomName and RoomSlug are populated only by the company-wide listing, where a
// row's room is not implied by the request path.
type Summary struct {
	Session
	RoomName         string `json:"roomName,omitempty"`
	RoomSlug         string `json:"roomSlug,omitempty"`
	MessageCount     int    `json:"messageCount"`
	RecordingCount   int    `json:"recordingCount"`
	TranscriptStatus string `json:"transcriptStatus"`
}

// Participant is one attendee of a meeting session, from the per-meeting
// registry. JoinedAt anchors their audio track on the shared timeline.
type Participant struct {
	Identity string    `json:"identity"`
	Name     string    `json:"name"`
	JoinedAt time.Time `json:"joinedAt"`
}

// ChatMessage is a single in-room chat message.
type ChatMessage struct {
	ID                  uuid.UUID `json:"id"`
	RoomSessionID       uuid.UUID `json:"roomSessionId"`
	ParticipantIdentity string    `json:"identity"`
	ParticipantName     string    `json:"name"`
	Body                string    `json:"body"`
	CreatedAt           time.Time `json:"createdAt"`
}

// Filter narrows a company-wide session search. Every field is optional: a nil
// pointer is not applied, and Limit/Offset are clamped by the service.
//
// MinDurationMS / MaxDurationMS bound a session's duration in milliseconds; a
// live session's duration is measured against now(). Search is a free-text
// query matched against a session's name, tags, chat and transcript.
type Filter struct {
	RoomID        *uuid.UUID
	Status        *Status
	Search        *string
	From          *time.Time
	To            *time.Time
	MinDurationMS *int
	MaxDurationMS *int
	Limit         int
	Offset        int
}

// Page is one page of a session search: the matching summaries plus the total
// count of sessions matching the filter, ignoring Limit and Offset.
type Page struct {
	Items  []Summary `json:"items"`
	Total  int       `json:"total"`
	Limit  int       `json:"limit"`
	Offset int       `json:"offset"`
}
