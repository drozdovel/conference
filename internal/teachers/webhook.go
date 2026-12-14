package teachers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/session"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
	"github.com/twitchtv/twirp"
)

const trackCaptureTimeout = 12 * time.Second

func (s *Server) liveKitWebhook(keys auth.KeyProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		event, err := webhook.ReceiveWebhookEvent(r, keys)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid webhook")
			return
		}
		if err := s.handleMediaEvent(r.Context(), event); err != nil {
			s.log.Warn("media webhook", "err", err, "event", event.GetEvent())
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleMediaEvent(ctx context.Context, event *livekit.WebhookEvent) error {
	room := event.GetRoom().GetName()
	if egress := event.GetEgressInfo(); egress != nil {
		room = egress.GetRoomName()
	}
	if _, ownRoom := s.callID(room); !ownRoom {
		return nil
	}
	p := event.GetParticipant()
	switch event.GetEvent() {
	case "egress_started", "egress_updated", "egress_ended":
		s.recording.HandleEgressInfo(ctx, event.GetEgressInfo())
	case "track_published":
		return s.capturePublishedTrack(ctx, room, p, event.GetTrack())
	case "participant_joined":
		if !isHuman(p) {
			return nil
		}
		// Use the session created when Teachers provisioned the room.
		_, err := s.db.Exec(ctx, `INSERT INTO meeting_participants (room_session_id, identity, display_name)
		    SELECT id, $2, $3 FROM room_sessions WHERE livekit_room = $1 AND status = 'live'
		    ON CONFLICT (room_session_id, identity) DO UPDATE SET display_name = EXCLUDED.display_name`, room, p.GetIdentity(), p.GetName())
		return err
	case "participant_left":
		if isHuman(p) {
			return s.finishIfEmpty(ctx, room)
		}
	case "room_finished":
		return s.finishIfEmpty(ctx, room)
	}
	return nil
}

func isHuman(p *livekit.ParticipantInfo) bool {
	return p != nil && p.GetKind() != livekit.ParticipantInfo_EGRESS
}

func (s *Server) finishIfEmpty(ctx context.Context, room string) error {
	_, err, _ := s.finishing.Do(room, func() (any, error) {
		budget, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return nil, s.closeEmpty(budget, room)
	})
	return err
}
func (s *Server) closeEmpty(ctx context.Context, room string) error {
	participants, err := s.lk.ListParticipants(ctx, room)
	if err != nil && !roomMissing(err) {
		return err
	}
	for _, p := range participants {
		if isHuman(p) {
			return nil
		}
	}
	if active, err := s.hasGroupRoom(ctx, room); err != nil || active {
		return err
	}
	if err := s.lk.DeleteRoom(ctx, room); err != nil && !roomMissing(err) {
		return err
	}
	return s.finish(ctx, room)
}

func (s *Server) finish(ctx context.Context, room string) error {
	// Archiving prevents new starts. Keep the recording active until the leases
	// issued before archiving have registered their files or expired.
	if _, err := s.db.Exec(ctx, `UPDATE rooms SET status = 'archived' WHERE slug = $1 AND teachers_mode IS NOT NULL AND status = 'active'`, room); err != nil {
		return err
	}
	if err := s.waitForCaptures(ctx, room); err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, `UPDATE recording_sessions SET status='completed', ended_at=now()
		WHERE livekit_room=$1 AND teachers_mode IS NOT NULL AND status='active'`, room); err != nil {
		return err
	}
	_, err := s.sessions.End(ctx, room)
	if errors.Is(err, session.ErrNotFound) {
		return nil
	}
	return err
}

func (s *Server) runMaintenance(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.claimScan(ctx, "maintenance", 55) {
				continue
			}
			s.sweep(ctx)
			s.recording.ReconcileStaleFiles(ctx, 2*time.Minute)
		}
	}
}

func (s *Server) sweep(ctx context.Context) {
	meetings, err := s.sessions.ListLiveStartedBefore(ctx, time.Now().Add(-3*time.Minute))
	if err != nil {
		s.log.Warn("find stale calls", "err", err)
		return
	}
	if len(meetings) == 0 {
		return
	}
	rooms, err := s.lk.ListRooms(ctx)
	if err != nil {
		s.log.Warn("list active calls", "err", err)
		return
	}
	occupied := map[string]bool{}
	for _, r := range rooms {
		if r.NumParticipants > 0 {
			occupied[r.Name] = true
		}
		if main, _, group := strings.Cut(r.Name, "/group:"); group {
			occupied[main] = true
		}
	}
	for _, meeting := range meetings {
		if occupied[meeting.LiveKitRoom] {
			continue
		}
		if _, ownRoom := s.callID(meeting.LiveKitRoom); !ownRoom {
			continue
		}
		if err := s.finishIfEmpty(ctx, meeting.LiveKitRoom); err != nil {
			s.log.Warn("close empty call", "err", err, "room", meeting.LiveKitRoom)
		}
	}
}

func trackFileKind(t *livekit.TrackInfo) (recording.FileKind, bool) {
	switch t.GetSource() {
	case livekit.TrackSource_MICROPHONE, livekit.TrackSource_SCREEN_SHARE_AUDIO:
		return recording.KindParticipantAudio, t.GetType() == livekit.TrackType_AUDIO
	case livekit.TrackSource_CAMERA:
		return recording.KindParticipantVideo, t.GetType() == livekit.TrackType_VIDEO
	case livekit.TrackSource_SCREEN_SHARE:
		return recording.KindScreenShare, t.GetType() == livekit.TrackType_VIDEO
	case livekit.TrackSource_UNKNOWN:
		if t.GetType() == livekit.TrackType_AUDIO {
			return recording.KindParticipantAudio, true
		}
		return recording.KindParticipantVideo, t.GetType() == livekit.TrackType_VIDEO
	default:
		return "", false
	}
}

func roomMissing(err error) bool {
	var rpcErr twirp.Error
	return errors.As(err, &rpcErr) && rpcErr.Code() == twirp.NotFound
}
