// Package composite renders the audio and video composites of a finished
// meeting from the per-track captures it produced.
//
// The worker pulls jobs from the composite_jobs queue, one job per
// (meeting, kind). Two kinds run independently:
//
//   - audio (Job.Kind = "audio"): one ffmpeg amix into composite.mp3.
//     Finishes in minutes — the user gets a listenable file and
//     transcription can start long before the video composite is done.
//
//   - video (Job.Kind = "video"): the multi-input ffmpeg with grid +
//     screen-share overlays into composite.mp4. Slow, expensive; runs
//     whenever the queue gets to it.
//
// Each job carries its own Stage / Message / Progress so the host UI can
// show what step it is on rather than an indeterminate spinner.
package composite

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a render-job lookup matches no row.
var ErrNotFound = errors.New("composite job not found")

// Kind selects the artifact a job produces.
type Kind string

const (
	// KindAudio is the audio-only mix (composite.mp3). Fast, near-always
	// completes; the unblocker for transcription + summary.
	KindAudio Kind = "audio"
	// KindVideo is the full ffmpeg render with grid + screen-share overlays
	// (composite.mp4). Slow, large, the heavy job in the queue.
	KindVideo Kind = "video"
)

// AllKinds is the iteration order callers use when enqueuing both jobs for a
// finished meeting — audio first so the fast path is in the queue ahead of
// the long video render.
var AllKinds = []Kind{KindAudio, KindVideo}

// Status is the high-level lifecycle of one job: queued, in flight, finished.
type Status string

const (
	StatusPending    Status = "pending"
	StatusProcessing Status = "processing"
	StatusComplete   Status = "complete"
	StatusFailed     Status = "failed"
)

// Stage names the in-flight step inside StatusProcessing — what the worker
// is doing right now. Used together with Message + Progress so the host UI
// can show concrete progress.
type Stage string

const (
	StageQueued      Stage = "queued"
	StageWaiting     Stage = "waiting_for_captures"
	StageDownloading Stage = "downloading"
	StageRendering   Stage = "rendering"
	StageUploading   Stage = "uploading"
	StageDone        Stage = "done"
	StageFailed      Stage = "failed"
)

// Job is one render task for a finished meeting. A meeting has at most one
// row per Kind (enforced by the (room_session_id, kind) unique index).
type Job struct {
	ID            uuid.UUID `json:"id"`
	RoomSessionID uuid.UUID `json:"roomSessionId"`
	Kind          Kind      `json:"kind"`
	Status        Status    `json:"status"`
	Stage         Stage     `json:"stage,omitempty"`
	Message       string    `json:"message,omitempty"`
	Progress      int       `json:"progressPct"`
	Error         string    `json:"error,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}
