// Package recording owns recording sessions and the per-egress files they produce.
package recording

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when a recording lookup matches no row.
var ErrNotFound = errors.New("recording not found")

// ErrAlreadyActive is returned when a room already has a running recording.
var ErrAlreadyActive = errors.New("recording already active for this room")

// SessionStatus is the lifecycle state of a recording session.
type SessionStatus string

const (
	SessionActive    SessionStatus = "active"
	SessionCompleted SessionStatus = "completed"
	SessionFailed    SessionStatus = "failed"
)

// FileKind distinguishes the recorded artifacts: the per-track captures
// taken during the call and the composite video rendered offline from them.
type FileKind string

const (
	// KindCompositeVideo is the single mixed MP4 (grid layout, all
	// participants) — rendered offline by the composite worker from the
	// captures below, not produced by an egress directly.
	KindCompositeVideo FileKind = "composite_video"
	// KindCompositeAudio is the single mixed audio MP3 — the fast sibling of
	// composite_video. The audio mix finishes in minutes, so the host gets a
	// listenable artifact and transcription can run long before the video
	// composite finishes (or even if it never does).
	KindCompositeAudio FileKind = "composite_audio"
	// KindParticipantAudio is one isolated audio track per participant — used
	// for transcription, where speaker attribution matters.
	KindParticipantAudio FileKind = "participant_audio"
	// KindParticipantVideo is one participant's camera video track, captured
	// as normalized H.264 MP4 for the offline composite render.
	KindParticipantVideo FileKind = "participant_video"
	// KindScreenShare is a screen-share video track, captured as normalized
	// H.264 MP4 at 1080p so shared slides and code stay sharp.
	KindScreenShare FileKind = "screen_share"
)

// FileStatus mirrors the LiveKit egress status.
type FileStatus string

const (
	FileStarting FileStatus = "starting"
	FileActive   FileStatus = "active"
	FileComplete FileStatus = "complete"
	FileFailed   FileStatus = "failed"
	FileAborted  FileStatus = "aborted"
)

// Session groups every egress started by one "Start recording" action.
type Session struct {
	ID            uuid.UUID     `json:"id"`
	RoomID        uuid.UUID     `json:"roomId"`
	RoomSessionID *uuid.UUID    `json:"roomSessionId,omitempty"`
	LiveKitRoom   string        `json:"mediaRoom"`
	Status        SessionStatus `json:"status"`
	StartedBy     string        `json:"startedBy"`
	Error         string        `json:"error,omitempty"`
	StartedAt     time.Time     `json:"startedAt"`
	EndedAt       *time.Time    `json:"endedAt,omitempty"`
	Files         []File        `json:"files"`
}

// AudioInput is one of the inputs in the final mix. Its offset is relative
// to the same origin as the published MP3.
type AudioInput struct {
	FileID     uuid.UUID `json:"fileId"`
	OffsetMS   int64     `json:"offsetMs"`
	DurationMS int64     `json:"durationMs"`
}

// File is one recorded artifact backed by a single LiveKit egress.
type File struct {
	AudioTimeline       []AudioInput `json:"-"`
	ID                  uuid.UUID    `json:"id"`
	SessionID           uuid.UUID    `json:"sessionId"`
	EgressID            string       `json:"egressId"`
	Kind                FileKind     `json:"kind"`
	ParticipantIdentity string       `json:"participantIdentity,omitempty"`
	ParticipantName     string       `json:"participantName,omitempty"`
	TrackSID            string       `json:"trackSid,omitempty"`
	Status              FileStatus   `json:"status"`
	S3Key               string       `json:"s3Key,omitempty"`
	SizeBytes           int64        `json:"sizeBytes"`
	DurationMS          int64        `json:"durationMs"`
	StartedAt           *time.Time   `json:"startedAt,omitempty"`
	EndedAt             *time.Time   `json:"endedAt,omitempty"`
	CreatedAt           time.Time    `json:"createdAt"`
}
