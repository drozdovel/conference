package api

import (
	"context"
	"errors"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/session"
	"github.com/livekit/protocol/livekit"
)

const (
	// sweepInterval is how often the maintenance loop scans for stale sessions.
	sweepInterval = time.Minute
	// sweepMinSessionAge is the grace period a live session is given before the
	// sweeper will consider closing it — a safety margin against a transient
	// empty-room reading from the LiveKit API closing a healthy meeting.
	sweepMinSessionAge = 3 * time.Minute
	// reconcileMinFileAge is the grace period a recording file is given before
	// the maintenance loop reconciles it against LiveKit — long enough for the
	// egress_updated / egress_ended webhook to arrive on its own first.
	reconcileMinFileAge = 2 * time.Minute
)

// RunMaintenance runs the background loop that repairs state LiveKit webhooks
// failed to deliver. It closes meetings whose room emptied without a
// room_finished webhook — the recording egress connects as a hidden participant
// and can keep an otherwise-empty room from ever "finishing", so without this
// sweep such a session would stay 'live' forever — and it reconciles recording
// files left in a non-terminal status by a missed egress webhook.
// It returns when ctx is cancelled.
func (s *Server) RunMaintenance(ctx context.Context) {
	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sweepStaleSessions(ctx)
			s.recording.ReconcileStaleFiles(ctx, reconcileMinFileAge)
		}
	}
}

// sweepStaleSessions closes every live session whose LiveKit room no longer
// holds a human participant.
func (s *Server) sweepStaleSessions(ctx context.Context) {
	cutoff := time.Now().Add(-sweepMinSessionAge)
	sessions, err := s.sessions.ListLiveStartedBefore(ctx, cutoff)
	if err != nil {
		s.log.Error("sweep: list live sessions", "err", err)
		return
	}
	for _, sess := range sessions {
		parts, err := s.lk.ListParticipants(ctx, sess.LiveKitRoom)
		if err != nil {
			// Transient API error — leave the session for the next sweep.
			s.log.Warn("sweep: list participants", "err", err, "room", sess.LiveKitRoom)
			continue
		}
		if hasHumanParticipant(parts) {
			continue
		}
		s.log.Info("sweep: closing empty meeting", "room", sess.LiveKitRoom, "session", sess.ID)
		s.endEmptyMeeting(ctx, sess.LiveKitRoom)
	}
}

// endEmptyMeeting closes a meeting whose LiveKit room has no human left: it
// stops any running recording (which disconnects the egress), ends the meeting
// session and kicks off transcription. It is idempotent — ending the session
// is the gate, so a caller that loses the race to a webhook simply returns.
func (s *Server) endEmptyMeeting(ctx context.Context, livekitRoom string) {
	if _, err := s.recording.Stop(ctx, livekitRoom); err != nil && !errors.Is(err, recording.ErrNotFound) {
		s.log.Error("end empty meeting: stop recording", "err", err, "room", livekitRoom)
	}

	sess, err := s.sessions.End(ctx, livekitRoom)
	if errors.Is(err, session.ErrNotFound) {
		return
	}
	if err != nil {
		s.log.Error("end empty meeting: end session", "err", err, "room", livekitRoom)
		return
	}
	if err := s.transcription.TranscribeRoomSession(ctx, sess.ID); err != nil {
		s.log.Error("end empty meeting: enqueue transcription", "err", err, "session", sess.ID)
	}
	if err := s.composite.EnqueueRender(ctx, sess.ID); err != nil {
		s.log.Error("end empty meeting: enqueue composite render", "err", err, "session", sess.ID)
	}
}

// hasHumanParticipant reports whether any participant in the room is a real
// person. A recording egress also shows up as a participant, but it must not
// keep a meeting marked live.
func hasHumanParticipant(parts []*livekit.ParticipantInfo) bool {
	for _, p := range parts {
		if p.GetKind() != livekit.ParticipantInfo_EGRESS {
			return true
		}
	}
	return false
}
