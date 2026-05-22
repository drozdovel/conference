package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/session"
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
)

// autoRecordStartTimeout bounds the background egress dispatch kicked off when
// the first participant joins a room.
const autoRecordStartTimeout = 45 * time.Second

// handleWebhook receives LiveKit server webhooks. The request is verified
// against the API key/secret before any event is processed.
func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	event, err := webhook.ReceiveWebhookEvent(r, s.webhookKP)
	if err != nil {
		s.log.Warn("reject livekit webhook", "err", err)
		writeError(w, http.StatusUnauthorized, "invalid webhook signature")
		return
	}

	ctx := r.Context()
	switch event.GetEvent() {
	case "participant_joined":
		s.onParticipantJoined(ctx, event)
	case "participant_left":
		s.onParticipantLeft(ctx, event)
	case "egress_started", "egress_updated", "egress_ended":
		s.recording.HandleEgressInfo(ctx, event.GetEgressInfo())
	case "room_finished":
		if room := event.GetRoom(); room != nil {
			s.onRoomFinished(ctx, room.GetName())
		}
	}

	// Always 200 once verified — LiveKit retries on non-2xx.
	w.WriteHeader(http.StatusOK)
}

// onParticipantJoined opens (or reuses) the meeting session for a room as soon
// as the first participant arrives and auto-starts recording. Creating the
// session lazily on join — rather than on room creation — avoids empty sessions
// for rooms nobody ever entered.
func (s *Server) onParticipantJoined(ctx context.Context, event *livekit.WebhookEvent) {
	room := event.GetRoom()
	if room == nil || room.GetName() == "" {
		return
	}
	// A recording egress connects as a participant — it must not be registered
	// as a meeting participant nor treated as a real join.
	if p := event.GetParticipant(); p != nil && p.GetKind() == livekit.ParticipantInfo_EGRESS {
		return
	}
	rm, err := s.rooms.GetBySlug(ctx, room.GetName())
	if err != nil {
		s.log.Error("session: resolve room on join", "err", err, "room", room.GetName())
		return
	}
	meeting, err := s.sessions.EnsureLive(ctx, rm.ID, rm.Slug)
	if err != nil {
		s.log.Error("session: ensure live on join", "err", err, "room", rm.Slug)
		return
	}

	// Record who joined under which identity, with the name the backend issued
	// in their join token. Transcript speaker attribution reads this back —
	// LiveKit's own per-track participant info cannot be trusted to carry it.
	if p := event.GetParticipant(); p != nil {
		if err := s.sessions.RegisterParticipant(ctx, meeting.ID, p.GetIdentity(), p.GetName()); err != nil {
			s.log.Error("session: register participant on join", "err", err, "room", rm.Slug)
		}
	}

	// Auto-start recording the first time someone joins; later joins find a
	// recording already running and are harmless no-ops. Skipped when S3 is
	// not configured — the host can still start/stop it from the host panel.
	if s.s3 == nil {
		return
	}
	// Dispatch the egress off the webhook request path: starting an egress can
	// take tens of seconds, and blocking the webhook response that long makes
	// LiveKit treat delivery as failed and re-send the event — every
	// redelivery would spawn another recording attempt.
	go s.autoStartRecording(rm.ID, meeting.ID, rm.Slug)
}

// autoStartRecording starts the composite recording for a freshly-joined room.
// It runs in its own goroutine off the webhook path, so it cannot use the
// request context (cancelled once the webhook returns) — it carries its own
// bounded context instead. Concurrent joins racing here are safe: the partial
// unique index on recording_sessions collapses them to one ErrAlreadyActive.
func (s *Server) autoStartRecording(roomID, meetingID uuid.UUID, slug string) {
	ctx, cancel := context.WithTimeout(context.Background(), autoRecordStartTimeout)
	defer cancel()

	rec, err := s.recording.Start(ctx, roomID, meetingID, slug, "auto")
	switch {
	case err == nil:
		s.log.Info("auto-started recording", "room", slug, "recordingSession", rec.ID)
	case errors.Is(err, recording.ErrAlreadyActive):
		// A later participant joined an already-recording room — expected.
	default:
		s.log.Error("auto-start recording on join", "err", err, "room", slug)
	}
}

// onParticipantLeft closes a meeting the moment its last human leaves. LiveKit
// only fires room_finished after an empty-room timeout — and the recording
// egress, still connected as a hidden participant, can postpone that
// indefinitely — so a session would otherwise stay 'live' long after the call
// really ended.
func (s *Server) onParticipantLeft(ctx context.Context, event *livekit.WebhookEvent) {
	room := event.GetRoom()
	if room == nil || room.GetName() == "" {
		return
	}
	parts, err := s.lk.ListParticipants(ctx, room.GetName())
	if err != nil {
		// The maintenance sweeper is the backstop if this lookup fails.
		s.log.Warn("participant left: list participants", "err", err, "room", room.GetName())
		return
	}
	if hasHumanParticipant(parts) {
		return
	}
	s.endEmptyMeeting(ctx, room.GetName())
}

// onRoomFinished closes a meeting when its LiveKit room ends: it finalizes the
// recording, ends the meeting session and kicks off transcription of the
// per-participant audio.
func (s *Server) onRoomFinished(ctx context.Context, livekitRoom string) {
	s.recording.OnRoomFinished(ctx, livekitRoom)

	sess, err := s.sessions.End(ctx, livekitRoom)
	if errors.Is(err, session.ErrNotFound) {
		return
	}
	if err != nil {
		s.log.Error("session: end on room finish", "err", err, "room", livekitRoom)
		return
	}
	if err := s.transcription.TranscribeRoomSession(ctx, sess.ID); err != nil {
		s.log.Error("session: enqueue transcription", "err", err, "session", sess.ID)
	}
}
