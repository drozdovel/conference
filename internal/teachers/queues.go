package teachers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (c *Server) runOutbox(ctx context.Context) {
	delay := time.Second

	for {
		for range 50 {
			found, err := c.deliverNext(ctx)
			if err != nil && ctx.Err() == nil {
				c.log.Warn("Teachers webhook outbox", "err", err)
			}
			if found {
				delay = time.Second
			}
			if !found || err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay + time.Duration(rand.IntN(200))*time.Millisecond):
			delay = min(delay*2, 3*time.Second)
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
		case <-c.captureReady:
		case <-time.After(time.Second):
			// Retry due jobs and notice work committed by another replica.
		}
	}
}

func (c *Server) wakeCaptureWorkers() {
	for range cap(c.captureReady) {
		select {
		case c.captureReady <- struct{}{}:
		default:
			return
		}
	}
}

func (c *Server) captureNext(ctx context.Context) (bool, error) {
	lease := uuid.New()
	var f recording.File
	var room string
	var active bool
	err := c.db.QueryRow(ctx, `WITH candidate AS (
    SELECT job.recording_id,job.track,r.status='active' AND rec.status='active' AND NOT EXISTS (
      SELECT 1 FROM recording_files f WHERE f.session_id=job.recording_id AND f.track_sid=job.track
       AND f.status IN ('starting','active')) AS active
    FROM teachers_track_jobs job JOIN rooms r ON r.slug=job.room
    JOIN recording_sessions rec ON rec.id=job.recording_id
    WHERE job.completed_at IS NULL AND job.retry_at<=now()
      AND (r.status='active' OR rec.status<>'active')
      AND (r.transition_until IS NULL OR r.transition_until<=now())
    ORDER BY job.retry_at,job.track LIMIT 1 FOR UPDATE OF job,r SKIP LOCKED)
    UPDATE teachers_track_jobs j SET lease_id=$1,retry_at=now()+interval '30 seconds'
    FROM candidate c WHERE j.recording_id=c.recording_id AND j.track=c.track
    RETURNING j.recording_id,j.room,j.track,j.kind,j.identity,j.name,c.active`, lease).Scan(&f.SessionID, &room, &f.TrackSID, &f.Kind, &f.ParticipantIdentity, &f.ParticipantName, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var captureErr error
	if active {
		budget, cancel := context.WithTimeout(ctx, trackCaptureTimeout)
		f, captureErr = c.recording.StartCapture(budget, room, f)
		cancel()
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	registered, err := c.completeCapture(cleanup, f, lease, captureErr)
	if f.EgressID != "" && !registered {
		// A dropped COMMIT reply can still mean the file was committed.
		if err != nil {
			verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			file, lookup := recording.NewRepository(c.db).FileByEgressID(verify, f.EgressID)
			cancel()
			if lookup == nil && file.SessionID == f.SessionID {
				return true, nil
			}
		}
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if stopErr := c.lk.StopEgress(stop, f.EgressID); stopErr != nil {
			c.log.Error("stop unregistered egress", "egress", f.EgressID, "err", stopErr)
		}
	}
	return true, err
}

func (c *Server) completeCapture(ctx context.Context, f recording.File, lease uuid.UUID, captureErr error) (bool, error) {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	var active, roomActive bool
	err = tx.QueryRow(ctx, `SELECT rec.status='active' AND j.retry_at>now(), r.status='active'
 FROM teachers_track_jobs j JOIN recording_sessions rec ON rec.id=j.recording_id JOIN rooms r ON r.id=rec.room_id
 WHERE j.recording_id=$1 AND j.track=$2 AND j.lease_id=$3 FOR UPDATE OF r,j,rec`, f.SessionID, f.TrackSID, lease).Scan(&active, &roomActive)
	if err != nil {
		return false, err
	}
	register := active && captureErr == nil && f.EgressID != ""
	if register {
		if _, err = recording.NewRepository(tx).InsertFile(ctx, f); err != nil {
			return false, err
		}
	}
	if captureErr != nil && active && roomActive {
		_, err = tx.Exec(ctx, `UPDATE teachers_track_jobs SET lease_id=NULL, attempts=attempts+1,error=$3,
 completed_at=CASE WHEN attempts>=4 THEN now() END,retry_at=now()+make_interval(secs=>2^attempts)
 WHERE recording_id=$1 AND track=$2`, f.SessionID, f.TrackSID, captureErr.Error())
	} else {
		_, err = tx.Exec(ctx, `UPDATE teachers_track_jobs SET lease_id=NULL,completed_at=now(),error=NULL WHERE recording_id=$1 AND track=$2`, f.SessionID, f.TrackSID)
	}
	if err != nil {
		return false, err
	}
	err = tx.Commit(ctx)
	return register && err == nil, err
}
