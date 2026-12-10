package teachers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (c *Server) runOutbox(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		for range 50 {
			found, err := c.deliverNext(ctx)
			if err != nil && ctx.Err() == nil {
				c.log.Warn("Teachers webhook outbox", "err", err)
			}
			if !found || err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Server) deliverNext(ctx context.Context) (bool, error) {
	var id string
	var payload []byte
	err := c.db.QueryRow(ctx, `UPDATE teachers_call_outbox SET deliver_after = now() + interval '30 seconds'
		WHERE id = (SELECT id FROM teachers_call_outbox WHERE delivered_at IS NULL AND deliver_after <= now()
			ORDER BY deliver_after, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, payload`).Scan(&id, &payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if deliveryErr := c.deliver(ctx, payload); deliveryErr != nil {
		c.log.Warn("Teachers webhook delivery", "id", id, "err", deliveryErr)
		_, err = c.db.Exec(ctx, `UPDATE teachers_call_outbox SET attempts = attempts + 1,
		    deliver_after = now() + make_interval(secs => LEAST(300, 2 ^ LEAST(attempts, 9))) WHERE id = $1`, id)
	} else {
		_, err = c.db.Exec(ctx, `UPDATE teachers_call_outbox SET delivered_at = now() WHERE id = $1`, id)
	}
	return true, err
}

func (c *Server) deliver(ctx context.Context, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.TeachersCallWebhookURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.TeachersCallWebhookToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Teachers returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Server) runCaptures(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		for range 50 {
			found, err := c.captureNext(ctx)
			if err != nil && ctx.Err() == nil {
				c.log.Warn("Teachers capture queue", "err", err)
			}
			if !found || err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Server) captureNext(ctx context.Context) (bool, error) {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	var room, track, identity, name string
	var recordingID uuid.UUID
	var kind recording.FileKind
	err = tx.QueryRow(ctx, `SELECT job.recording_id, job.room, job.track, job.kind, job.identity, job.name
	    FROM teachers_track_jobs job JOIN rooms room ON room.slug = job.room
	    WHERE job.completed_at IS NULL AND job.retry_at <= now()
	    ORDER BY job.retry_at, job.track LIMIT 1 FOR UPDATE OF job, room SKIP LOCKED`).Scan(&recordingID, &room, &track, &kind, &identity, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var active bool
	err = tx.QueryRow(ctx, `SELECT rec.status = 'active' AND room.status = 'active'
	    FROM recording_sessions rec JOIN rooms room ON room.id = rec.room_id
	    WHERE rec.id = $1`, recordingID).Scan(&active)
	if err != nil {
		return false, err
	}
	var captureErr error
	if active {
		captureCtx, stop := context.WithTimeout(ctx, trackCaptureTimeout)
		captureErr = c.recording.WithRepository(recording.NewRepository(tx)).CaptureTrack(captureCtx, room, kind, track, identity, name)
		stop()
	}
	if captureErr != nil {
		_, err = tx.Exec(ctx, `UPDATE teachers_track_jobs SET attempts = attempts + 1, error = $3,
		    completed_at = CASE WHEN attempts >= 4 THEN now() END,
		    retry_at = now() + make_interval(secs => 2 ^ attempts) WHERE recording_id = $1 AND track = $2`, recordingID, track, captureErr.Error())
	} else {
		_, err = tx.Exec(ctx, `UPDATE teachers_track_jobs SET completed_at = now(), error = NULL WHERE recording_id = $1 AND track = $2`, recordingID, track)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
