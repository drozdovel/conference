package summary

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const summaryColumns = `id, room_session_id, status, model, prompt, content, error, created_at, updated_at`

// Repository is the PostgreSQL-backed store for meeting summaries.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a summary Repository.
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// Enqueue creates the summary job for a meeting session, or resets an existing
// one back to pending for a re-run. Workers claim pending jobs durably from
// the DB. Prompt and model are recorded on enqueue so a later prompt edit
// does not silently change a re-run's inputs from under it.
func (r *Repository) Enqueue(ctx context.Context, roomSessionID uuid.UUID, model, prompt string) (Summary, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO meeting_summaries (room_session_id, status, model, prompt)
		VALUES ($1, 'pending', $2, $3)
		ON CONFLICT (room_session_id) DO UPDATE
			SET status = CASE
					WHEN meeting_summaries.status = 'processing' THEN meeting_summaries.status
					ELSE 'pending'
				END,
			    model = CASE
					WHEN meeting_summaries.status = 'processing' THEN meeting_summaries.model
					ELSE EXCLUDED.model
				END,
			    prompt = CASE
					WHEN meeting_summaries.status = 'processing' THEN meeting_summaries.prompt
					ELSE EXCLUDED.prompt
				END,
			    error = CASE
					WHEN meeting_summaries.status = 'processing' THEN meeting_summaries.error
					ELSE ''
				END,
			    updated_at = CASE
					WHEN meeting_summaries.status = 'processing' THEN meeting_summaries.updated_at
					ELSE now()
				END
		RETURNING `+summaryColumns, roomSessionID, model, prompt)
	s, err := scanSummary(row)
	if err != nil {
		return Summary{}, fmt.Errorf("enqueue summary: %w", err)
	}
	return s, nil
}

// ClaimNext atomically claims one pending summary job, or one processing job
// whose worker lease has gone stale. ErrNotFound means there is no work.
func (r *Repository) ClaimNext(ctx context.Context, staleBefore time.Time) (Summary, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE meeting_summaries SET
			status = 'processing',
			error = '',
			updated_at = now()
		WHERE id = (
			SELECT id FROM meeting_summaries
			WHERE status = 'pending'
			   OR (status = 'processing' AND updated_at < $1)
			ORDER BY updated_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING `+summaryColumns, staleBefore)
	return scanSummaryOrNotFound(row)
}

// SetStatus updates a summary's status and error message.
func (r *Repository) SetStatus(ctx context.Context, id uuid.UUID, status Status, errMsg string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE meeting_summaries SET status = $2, error = $3, updated_at = now()
		WHERE id = $1`, id, status, errMsg)
	return err
}

// SetContent stores the rendered summary and marks the job complete in one tx.
func (r *Repository) SetContent(ctx context.Context, id uuid.UUID, content string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE meeting_summaries SET
			content = $2,
			status = 'complete',
			error = '',
			updated_at = now()
		WHERE id = $1`, id, content)
	return err
}

// TouchProcessing extends the lease of a summary currently being processed.
func (r *Repository) TouchProcessing(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE meeting_summaries SET updated_at = now()
		WHERE id = $1 AND status = 'processing'`, id)
	return err
}

// ByRoomSession returns a meeting session's summary, or ErrNotFound.
func (r *Repository) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) (Summary, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+summaryColumns+` FROM meeting_summaries WHERE room_session_id = $1`, roomSessionID)
	return scanSummaryOrNotFound(row)
}

func scanSummary(row interface{ Scan(...any) error }) (Summary, error) {
	var s Summary
	if err := row.Scan(&s.ID, &s.RoomSessionID, &s.Status, &s.Model, &s.Prompt,
		&s.Content, &s.Error, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return Summary{}, err
	}
	return s, nil
}

func scanSummaryOrNotFound(row interface{ Scan(...any) error }) (Summary, error) {
	s, err := scanSummary(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Summary{}, ErrNotFound
	}
	if err != nil {
		return Summary{}, fmt.Errorf("scan summary: %w", err)
	}
	return s, nil
}
