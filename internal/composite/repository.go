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

const jobColumns = `id, room_session_id, status, error, created_at, updated_at`

// Repository is the PostgreSQL-backed store for composite-render jobs. Same
// claim/lease pattern as the transcript queue (008): FOR UPDATE SKIP LOCKED
// for atomic claim, updated_at as the lease watermark.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a composite Repository.
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// Enqueue creates the render job for a meeting, or resets an existing one
// back to pending for a re-run. A job that another worker has currently
// claimed (status='processing') is left alone so the in-flight render is not
// reset out from under it.
func (r *Repository) Enqueue(ctx context.Context, roomSessionID uuid.UUID) (Job, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO composite_jobs (room_session_id, status)
		VALUES ($1, 'pending')
		ON CONFLICT (room_session_id) DO UPDATE
			SET status = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.status
					ELSE 'pending'
				END,
			    error = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.error
					ELSE ''
				END,
			    updated_at = CASE
					WHEN composite_jobs.status = 'processing' THEN composite_jobs.updated_at
					ELSE now()
				END
		RETURNING `+jobColumns, roomSessionID)
	j, err := scanJob(row)
	if err != nil {
		return Job{}, fmt.Errorf("enqueue composite job: %w", err)
	}
	return j, nil
}

// ClaimNext atomically claims one pending render job, or one processing job
// whose worker lease has gone stale (updated_at older than staleBefore).
// ErrNotFound means there is no work right now.
func (r *Repository) ClaimNext(ctx context.Context, staleBefore time.Time) (Job, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE composite_jobs SET
			status = 'processing',
			error = '',
			updated_at = now()
		WHERE id = (
			SELECT id FROM composite_jobs
			WHERE status = 'pending'
			   OR (status = 'processing' AND updated_at < $1)
			ORDER BY updated_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING `+jobColumns, staleBefore)
	return scanJobOrNotFound(row)
}

// SetStatus updates a job's status and error message.
func (r *Repository) SetStatus(ctx context.Context, id uuid.UUID, status Status, errMsg string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE composite_jobs SET status = $2, error = $3, updated_at = now()
		WHERE id = $1`, id, status, errMsg)
	return err
}

// TouchProcessing extends the lease of a job currently being processed.
func (r *Repository) TouchProcessing(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE composite_jobs SET updated_at = now()
		WHERE id = $1 AND status = 'processing'`, id)
	return err
}

// ByRoomSession returns a meeting's render job, or ErrNotFound.
func (r *Repository) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) (Job, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+jobColumns+` FROM composite_jobs WHERE room_session_id = $1`, roomSessionID)
	j, err := scanJob(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("scan composite job: %w", err)
	}
	return j, nil
}

func scanJob(row interface{ Scan(dest ...any) error }) (Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.RoomSessionID, &j.Status, &j.Error, &j.CreatedAt, &j.UpdatedAt)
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
