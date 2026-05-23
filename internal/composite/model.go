// Package composite renders one offline MP4 per meeting from the per-track
// captures written during the call (camera, screen-share, microphone).
//
// The worker pulls render jobs from the composite_jobs queue and produces a
// recording_files row of kind 'composite_video' — the same artifact the live
// composite path used to emit, just built offline from cheap per-track
// captures instead of a real-time headless-Chrome render. Transcription's
// composite mode then picks the rendered output up unchanged.
package composite

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a render-job lookup matches no row.
var ErrNotFound = errors.New("composite job not found")

// Status is the lifecycle state of one render job.
type Status string

const (
	StatusPending    Status = "pending"
	StatusProcessing Status = "processing"
	StatusComplete   Status = "complete"
	StatusFailed     Status = "failed"
)

// Job is one offline render task for a finished meeting.
type Job struct {
	ID            uuid.UUID `json:"id"`
	RoomSessionID uuid.UUID `json:"roomSessionId"`
	Status        Status    `json:"status"`
	Error         string    `json:"error,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}
