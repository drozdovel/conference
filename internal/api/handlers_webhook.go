package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/session"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
)

// autoRecordStartTimeout bounds the background composite-egress dispatch
// kicked off when the first participant joins a room.
const autoRecordStartTimeout = 45 * time.Second

// trackCaptureTimeout bounds one background per-track egress dispatch kicked
// off by a track_published webhook. Video uses TrackComposite now, which can
// take longer to admit than direct audio egress when the egress worker is busy.
const trackCaptureTimeout = 60 * time.Second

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
	case "track_published":
		s.onTrackPublished(event)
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
	// Open the recording session synchronously (a single INSERT) so any
	// track_published webhook arriving moments later finds it. Dispatch the
	// slow composite egress in the background — that call can take tens of
	// seconds, and blocking the webhook response that long makes LiveKit
	// re-deliver the event and spawn duplicate attempts.
	rec, err := s.recording.Start(ctx, rm.ID, meeting.ID, rm.Slug, "auto")
	switch {
	case errors.Is(err, recording.ErrAlreadyActive):
		// A later participant joined an already-recording room — expected.
		return
	case err != nil:
		s.log.Error("auto-start recording session", "err", err, "room", rm.Slug)
		return
	}
	s.log.Info("auto-started recording session", "room", rm.Slug, "recordingSession", rec.ID)
	// Live composite still runs in parallel during the offline-composite
	// migration. The toggle lets us validate the offline path end-to-end by
	// switching the live path off; flipping it false also becomes the
	// final retirement step for the legacy path.
	if s.cfg.Recording.LiveCompositeEnabled {
		go s.launchCompositeBackground(rec)
	}
}

// launchCompositeBackground dispatches the live-composite egress off the
// webhook path. The request context dies when the webhook returns, so it
// carries its own bounded context. A dispatch failure is recorded against the
// session — the partial unique index then lets a future join try again.
func (s *Server) launchCompositeBackground(session recording.Session) {
	ctx, cancel := context.WithTimeout(context.Background(), autoRecordStartTimeout)
	defer cancel()
	if err := s.recording.LaunchComposite(ctx, session); err != nil {
		s.log.Error("launch composite recording", "err", err,
			"room", session.LiveKitRoom, "recordingSession", session.ID)
	}
}

// onTrackPublished kicks off a server-side per-track egress so the offline-render
// pipeline has its per-participant capture — camera, screen-share, or audio.
// Dispatch runs in a goroutine: the webhook returns immediately, the
// egress follows on its own bounded context. A no-op when S3 is not
// configured, when no recording session is active, or when the track is a
// kind we don't capture (egress kind, data tracks, screen-share audio).
func (s *Server) onTrackPublished(event *livekit.WebhookEvent) {
	if s.s3 == nil {
		return
	}
	room := event.GetRoom()
	if room == nil || room.GetName() == "" {
		return
	}
	p := event.GetParticipant()
	if p == nil || p.GetKind() == livekit.ParticipantInfo_EGRESS {
		// The recording egress itself publishes nothing — defensive.
		return
	}
	track := event.GetTrack()
	if track == nil || track.GetSid() == "" {
		return
	}
	kind, ok := trackFileKind(track)
	if !ok {
		// Visibility for debugging the capture path: if a track arrives
		// with a Source/Type we don't capture for, log it so we can see
		// why a meeting's captures are missing.
		s.log.Info("track_published skipped — unsupported source/type",
			"room", room.GetName(), "track", track.GetSid(),
			"type", track.GetType(), "source", track.GetSource(),
			"identity", p.GetIdentity())
		return
	}
	s.log.Info("track_published — dispatching capture",
		"room", room.GetName(), "track", track.GetSid(),
		"kind", kind, "identity", p.GetIdentity())
	go s.captureTrackBackground(room.GetName(), kind, track.GetSid(),
		p.GetIdentity(), p.GetName())
}

// captureTrackBackground runs CaptureTrack off any webhook context.
func (s *Server) captureTrackBackground(livekitRoom string, kind recording.FileKind, trackSID, identity, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), trackCaptureTimeout)
	defer cancel()
	if err := s.recording.CaptureTrack(ctx, livekitRoom, kind, trackSID, identity, name); err != nil {
		s.log.Error("capture track", "err", err,
			"room", livekitRoom, "track", trackSID, "kind", kind)
	}
}

// trackFileKind maps a LiveKit track to the recording-file kind we capture
// it as. Tracks we don't capture (data, screen-share audio) return false.
// Screen-share audio is recovered from the screen-share video file by the
// renderer, so a separate capture would only duplicate it.
func trackFileKind(t *livekit.TrackInfo) (recording.FileKind, bool) {
	switch t.GetType() {
	case livekit.TrackType_AUDIO:
		if t.GetSource() == livekit.TrackSource_MICROPHONE {
			return recording.KindParticipantAudio, true
		}
	case livekit.TrackType_VIDEO:
		switch t.GetSource() {
		case livekit.TrackSource_CAMERA:
			return recording.KindParticipantVideo, true
		case livekit.TrackSource_SCREEN_SHARE:
			return recording.KindScreenShare, true
		}
	}
	return "", false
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
	if err := s.composite.EnqueueAll(ctx, sess.ID); err != nil {
		s.log.Error("session: enqueue composite renders", "err", err, "session", sess.ID)
	}
}
