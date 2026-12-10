package composite

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const jobColumns = `id, room_session_id, kind, status, stage, message, progress_pct, error, created_at, updated_at`

// Repository is the PostgreSQL-backed store for composite-render jobs. Same
// claim/lease pattern as the transcript queue (008): FOR UPDATE SKIP LOCKED
// for atomic claim, updated_at as the lease watermark.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a composite Repository.
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// Enqueue creates the render job for a (meeting, kind), or resets an existing
// one back to pending for a re-run. A job that another worker has currently
// claimed (status='processing') is left alone so the in-flight render is not
// reset out from under it.
func (r *Repository) Enqueue(ctx context.Context, roomSessionID uuid.UUID, kind Kind) (Job, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO composite_jobs (room_session_id, kind, status, stage)
		VALUES ($1, $2, 'pending', 'queued')
		ON CONFLICT (room_session_id, kind) DO UPDATE
			SET status = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.status
					ELSE 'pending'
				END,
			    stage = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.stage
					ELSE 'queued'
				END,
			    message = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.message
					ELSE ''
				END,
			    progress_pct = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.progress_pct
					ELSE 0
				END,
			    error = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.error
					ELSE ''
				END,
			    updated_at = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.updated_at
					ELSE now()
				END
		RETURNING `+jobColumns, roomSessionID, string(kind))
	j, err := scanJob(row)
	if err != nil {
		return Job{}, fmt.Errorf("enqueue composite job: %w", err)
	}
	return j, nil
}

// ClaimNext atomically claims one pending render job, or one processing job
// whose worker lease has gone stale (updated_at older than staleBefore).
// Audio jobs are picked ahead of video jobs at the same timestamp — the fast
// path keeps moving even when the queue is full of slow video renders.
// ErrNotFound means there is no work right now.
func (r *Repository) ClaimNext(ctx context.Context, staleBefore time.Time) (Job, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE composite_jobs SET
			status = 'processing',
			stage = 'queued',
			message = '',
			progress_pct = 0,
			error = '',
			updated_at = now()
		WHERE id = (
			SELECT job.id FROM composite_jobs job
			WHERE (job.status = 'pending' OR (job.status = 'processing' AND job.updated_at < $1))
			  AND (job.kind = 'audio' OR NOT EXISTS (
			    SELECT 1 FROM composite_jobs audio WHERE audio.room_session_id = job.room_session_id
			      AND audio.kind = 'audio' AND audio.status IN ('pending', 'processing')
			  ))
			ORDER BY
				CASE kind WHEN 'audio' THEN 0 ELSE 1 END,
				updated_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING `+jobColumns, staleBefore)
	return scanJobOrNotFound(row)
}

// SetStatus updates a job's terminal status and error message. Used to mark
// a job complete or failed at the end of the run.
func (r *Repository) SetStatus(ctx context.Context, id uuid.UUID, status Status, errMsg string) error {
	stage := StageDone
	if status == StatusFailed {
		stage = StageFailed
	}
	progress := 100
	if status == StatusFailed {
		progress = 0
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE composite_jobs SET
			status = $2,
			stage = $3,
			progress_pct = $4,
			error = $5,
			updated_at = now()
		WHERE id = $1`, id, status, string(stage), progress, errMsg)
	return err
}

// SetStage publishes the current step of an in-flight job. Heartbeat-driven —
// the worker calls this every time it moves on (downloading → rendering →
// uploading) and whenever a step-internal counter advances (frames rendered,
// objects downloaded). progress is clamped to [0, 100]; passing 0 leaves the
// previous value untouched (so a stage transition without a fresh progress
// number doesn't reset the bar).
func (r *Repository) SetStage(ctx context.Context, id uuid.UUID, stage Stage, message string, progress int) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	_, err := r.pool.Exec(ctx, `
		UPDATE composite_jobs SET
			stage = $2,
			message = $3,
			progress_pct = GREATEST($4, progress_pct),
			updated_at = now()
		WHERE id = $1 AND status = 'processing'`, id, string(stage), message, progress)
	return err
}

// TouchProcessing extends the lease of a job currently being processed without
// changing stage/message. Used by the background heartbeat when there is no
// new step to publish.
func (r *Repository) TouchProcessing(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE composite_jobs SET updated_at = now()
		WHERE id = $1 AND status = 'processing'`, id)
	return err
}

// ByRoomSessionKind returns one (meeting, kind) job, or ErrNotFound.
func (r *Repository) ByRoomSessionKind(ctx context.Context, roomSessionID uuid.UUID, kind Kind) (Job, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+jobColumns+` FROM composite_jobs
		 WHERE room_session_id = $1 AND kind = $2`, roomSessionID, string(kind))
	j, err := scanJob(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("scan composite job: %w", err)
	}
	return j, nil
}

// ByRoomSession returns every render job for a meeting (one row per kind).
// Empty slice if no jobs were enqueued — e.g. for the legacy live-composite
// path or a meeting that produced no captures.
func (r *Repository) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) ([]Job, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+jobColumns+` FROM composite_jobs
		 WHERE room_session_id = $1
		 ORDER BY CASE kind WHEN 'audio' THEN 0 ELSE 1 END`, roomSessionID)
	if err != nil {
		return nil, fmt.Errorf("query composite jobs: %w", err)
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("scan composite job: %w", err)
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func scanJob(row interface{ Scan(dest ...any) error }) (Job, error) {
	var j Job
	err := row.Scan(
		&j.ID, &j.RoomSessionID, &j.Kind, &j.Status,
		&j.Stage, &j.Message, &j.Progress,
		&j.Error, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

func scanJobOrNotFound(row interface{ Scan(dest ...any) error }) (Job, error) {
	j, err := scanJob(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("scan composite job: %w", err)
	}
	return j, nil
}
