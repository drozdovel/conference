// Package transcription turns a meeting's per-participant recording audio into
// a single time-ordered, speaker-attributed transcript.
//
// The transcription provider is abstract: any OpenAI-spec
// /audio/transcriptions endpoint works (OpenAI, an aggregator/router, or a
// self-hosted Whisper). It is selected purely through configuration.
package transcription

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a transcript lookup matches no row.
var ErrNotFound = errors.New("transcript not found")

// Status is the lifecycle state of a transcript.
type Status string

const (
	StatusPending    Status = "pending"
	StatusProcessing Status = "processing"
	StatusComplete   Status = "complete"
	StatusFailed     Status = "failed"
)

// Transcript is the merged transcript of one meeting session.
type Transcript struct {
	ID            uuid.UUID `json:"id"`
	RoomSessionID uuid.UUID `json:"roomSessionId"`
	Status        Status    `json:"status"`
	Model         string    `json:"model"`
	Error         string    `json:"error,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	Segments      []Segment `json:"segments"`
}

// Segment is one utterance: a span of speech by a single participant,
// timestamped as a millisecond offset from the start of the meeting so
// segments from every participant share one timeline.
type Segment struct {
	ID                  uuid.UUID `json:"id"`
	TranscriptID        uuid.UUID `json:"transcriptId"`
	ParticipantIdentity string    `json:"identity"`
	ParticipantName     string    `json:"name"`
	StartMS             int64     `json:"startMs"`
	EndMS               int64     `json:"endMs"`
	Text                string    `json:"text"`
}
