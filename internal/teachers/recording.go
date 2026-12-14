package teachers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/livekit/protocol/livekit"
)

func validMode(mode string) bool { return mode == "off" || mode == "audio" || mode == "video" }

func (c *Server) setRecording(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid call ID")
		return
	}
	var input struct {
		Mode string `json:"mode"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if !validMode(input.Mode) {
		writeError(w, http.StatusBadRequest, "invalid recording mode")
		return
	}
	if input.Mode != "off" && c.s3 == nil {
		writeError(w, http.StatusServiceUnavailable, "recording unavailable")
		return
	}
	state, err := c.changeRecording(r.Context(), id, input.Mode)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusGone, "call ended")
		return
	}
	if err != nil {
		c.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

type recordingState struct {
	Mode    string `json:"mode"`
	Version int    `json:"version"`
}

func (c *Server) changeRecording(ctx context.Context, callID uuid.UUID, mode string) (recordingState, error) {
	room := c.roomPrefix + callID.String()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	token := uuid.New()
	for {
		tag, err := c.db.Exec(ctx, `UPDATE rooms SET recording_transition=$2,transition_until=now()+interval '30 seconds'
 WHERE id=$1 AND status='active' AND teachers_mode IS NOT NULL AND (transition_until IS NULL OR transition_until<=now())`, callID, token)
		if err != nil {
			return recordingState{}, err
		}
		if tag.RowsAffected() == 1 {
			break
		}
		var exists bool
		if err := c.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM rooms WHERE id=$1 AND status='active' AND teachers_mode IS NOT NULL)`, callID).Scan(&exists); err != nil {
			return recordingState{}, err
		}
		if !exists {
			return recordingState{}, pgx.ErrNoRows
		}
		select {
		case <-ctx.Done():
			return recordingState{}, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_, _ = c.db.Exec(cleanup, `UPDATE rooms SET recording_transition=NULL,transition_until=NULL WHERE id=$1 AND recording_transition=$2`, callID, token)
		c.wakeCaptureWorkers()
	}()
	// Starts already in flight may still register. New claims skip this room.
	if err := c.waitForCaptures(ctx, room); err != nil {
		return recordingState{}, err
	}
	var previous recordingState
	if err := c.db.QueryRow(ctx, `SELECT teachers_mode, teachers_recording_version FROM rooms
		WHERE id = $1 AND status = 'active' AND recording_transition=$2`, callID, token).Scan(&previous.Mode, &previous.Version); err != nil {
		return recordingState{}, err
	}
	repo := recording.NewRepository(c.db)
	active, err := repo.ActiveSessionByRoom(ctx, room)
	if err != nil && !errors.Is(err, recording.ErrNotFound) {
		return recordingState{}, err
	}
	if previous.Mode == mode && ((mode == "off") == (active.ID == uuid.Nil)) {
		return previous, nil
	}
	var participants []*livekit.ParticipantInfo
	if mode != "off" {
		participants, err = c.lk.ListParticipants(ctx, room)
		if err != nil {
			return recordingState{}, err
		}
	}
	if active.ID != uuid.Nil {
		if err := c.stopCaptures(ctx, repo, active.ID); err != nil {
			return recordingState{}, err
		}
	}
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return recordingState{}, err
	}
	defer tx.Rollback(context.Background())
	var valid bool
	if err := tx.QueryRow(ctx, `SELECT true FROM rooms WHERE id=$1 AND status='active' AND recording_transition=$2 AND transition_until>now() FOR UPDATE`, callID, token).Scan(&valid); err != nil {
		return recordingState{}, err
	}
	repo = recording.NewRepository(tx)
	if active.ID != uuid.Nil {
		if err := repo.CompleteSession(ctx, active.ID, recording.SessionCompleted, ""); err != nil {
			return recordingState{}, err
		}
	}

	if mode != "off" {
		var sessionID uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO recording_sessions (room_id, room_session_id, livekit_room, started_by, teachers_mode)
			SELECT $1, id, $2, 'Teachers', $3 FROM room_sessions WHERE room_id = $1 AND status = 'live'
			RETURNING id`, callID, room, mode).Scan(&sessionID)
		if err != nil {
			return recordingState{}, err
		}
		for _, p := range participants {
			if !isHuman(p) {
				continue
			}
			for _, track := range p.GetTracks() {
				if err := enqueueTrack(ctx, tx, room, p, track); err != nil {
					return recordingState{}, err
				}
			}
		}
	}

	state := recordingState{Mode: mode}
	if err := tx.QueryRow(ctx, `UPDATE rooms SET teachers_mode = $2, teachers_recording_version = teachers_recording_version + 1
		WHERE id = $1 RETURNING teachers_recording_version`, callID, mode).Scan(&state.Version); err != nil {
		return recordingState{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO teachers_call_outbox (id, payload)
		SELECT id, jsonb_build_object('id', id, 'type', 'recording', 'callId', $1::uuid, 'mode', $2::text, 'version', $3::integer)
		FROM (SELECT 'recording:' || $1::uuid || ':' || $3::integer AS id) event`, callID, mode, state.Version); err != nil {
		return recordingState{}, err
	}
	return state, tx.Commit(ctx)
}

func (c *Server) waitForCaptures(ctx context.Context, room string) error {
	for {
		var busy bool
		err := c.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM teachers_track_jobs
			WHERE room=$1 AND lease_id IS NOT NULL AND completed_at IS NULL AND retry_at>now())`, room).Scan(&busy)
		if err != nil || !busy {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (c *Server) stopCaptures(ctx context.Context, repo *recording.Repository, id uuid.UUID) error {
	files, err := repo.FilesBySession(ctx, id)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.Status != recording.FileStarting && f.Status != recording.FileActive {
			continue
		}
		if err := c.lk.StopEgress(ctx, f.EgressID); err != nil {
			info, lookupErr := c.lk.GetEgress(ctx, f.EgressID)
			if lookupErr != nil && !roomMissing(lookupErr) {
				return err
			}
			if info != nil && (info.Status == livekit.EgressStatus_EGRESS_STARTING || info.Status == livekit.EgressStatus_EGRESS_ACTIVE) {
				return err
			}
		}
	}
	return nil
}

func (c *Server) capturePublishedTrack(ctx context.Context, room string, participant *livekit.ParticipantInfo, track *livekit.TrackInfo) error {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	var active, switching bool
	if err := tx.QueryRow(ctx, "SELECT status = 'active', COALESCE(transition_until > now(),false) FROM rooms WHERE slug = $1 FOR SHARE", room).Scan(&active, &switching); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if switching {
		return errors.New("recording transition in progress")
	}
	if active {
		if err := enqueueTrack(ctx, tx, room, participant, track); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if active {
		c.wakeCaptureWorkers()
	}
	return nil
}

func enqueueTrack(ctx context.Context, db recording.DB, room string, participant *livekit.ParticipantInfo, track *livekit.TrackInfo) error {
	if !isHuman(participant) || track.GetSid() == "" {
		return nil
	}
	kind, ok := trackFileKind(track)
	if !ok {
		return nil
	}
	source := "unknown"
	switch track.GetSource() {
	case livekit.TrackSource_MICROPHONE:
		source = "microphone"
	case livekit.TrackSource_SCREEN_SHARE_AUDIO:
		source = "screen_share"
	}
	_, err := db.Exec(ctx, `INSERT INTO teachers_track_jobs (recording_id, room, track, kind, identity, name, source)
		SELECT id, $1, $2, $3, $4, $5, $6 FROM recording_sessions WHERE livekit_room = $1 AND status = 'active'
			AND (teachers_mode = 'video' OR teachers_mode = 'audio' AND $3 = 'participant_audio')
		ON CONFLICT DO NOTHING`, room, track.GetSid(), kind, participant.GetIdentity(), participant.GetName(), source)
	return err
}
