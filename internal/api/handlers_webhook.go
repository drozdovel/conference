package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/session"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
)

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
	case "track_published":
		s.onTrackPublished(ctx, event)
	case "participant_joined":
		s.onParticipantJoined(ctx, event)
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

// onTrackPublished starts a per-participant audio egress when a new audio track
// appears in a room that is currently being recorded.
func (s *Server) onTrackPublished(ctx context.Context, event *livekit.WebhookEvent) {
	track := event.GetTrack()
	participant := event.GetParticipant()
	room := event.GetRoom()
	if track == nil || participant == nil || room == nil {
		return
	}
	if track.GetType() != livekit.TrackType_AUDIO {
		return
	}
	s.recording.OnAudioTrackPublished(ctx, room.GetName(),
		participant.GetIdentity(), participant.GetName(), track.GetSid())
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
	rec, err := s.recording.Start(ctx, rm.ID, meeting.ID, rm.Slug, "auto")
	switch {
	case err == nil:
		s.log.Info("auto-started recording", "room", rm.Slug, "recordingSession", rec.ID)
	case errors.Is(err, recording.ErrAlreadyActive):
		// A later participant joined an already-recording room — expected.
	default:
		s.log.Error("auto-start recording on join", "err", err, "room", rm.Slug)
	}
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
	s.transcription.TranscribeRoomSession(sess.ID)
}
