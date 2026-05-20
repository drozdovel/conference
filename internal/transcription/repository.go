package transcription

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	transcriptColumns = `id, room_session_id, status, model, error, created_at, updated_at`
	segmentColumns    = `id, transcript_id, participant_identity, participant_name, start_ms, end_ms, text`
)

// Repository is the PostgreSQL-backed store for transcripts and their segments.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a transcription Repository.
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// Enqueue creates the transcript job for a session, or resets an existing one
// back to pending for a re-run. Workers claim pending jobs durably from the DB.
func (r *Repository) Enqueue(ctx context.Context, roomSessionID uuid.UUID, model string) (Transcript, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO transcripts (room_session_id, status, model)
		VALUES ($1, 'pending', $2)
		ON CONFLICT (room_session_id) DO UPDATE
			SET status = CASE
					WHEN transcripts.status = 'processing' THEN transcripts.status
					ELSE 'pending'
				END,
			    model = CASE
					WHEN transcripts.status = 'processing' THEN transcripts.model
					ELSE EXCLUDED.model
				END,
			    error = CASE
					WHEN transcripts.status = 'processing' THEN transcripts.error
					ELSE ''
				END,
			    updated_at = CASE
					WHEN transcripts.status = 'processing' THEN transcripts.updated_at
					ELSE now()
				END
		RETURNING `+transcriptColumns, roomSessionID, model)
	t, err := scanTranscript(row)
	if err != nil {
		return Transcript{}, fmt.Errorf("enqueue transcript: %w", err)
	}
	return t, nil
}

// ClaimNext atomically claims one pending transcript job, or one processing job
// whose worker lease has gone stale. ErrNotFound means there is no work.
func (r *Repository) ClaimNext(ctx context.Context, staleBefore time.Time) (Transcript, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE transcripts SET
			status = 'processing',
			error = '',
			updated_at = now()
		WHERE id = (
			SELECT id FROM transcripts
			WHERE status = 'pending'
			   OR (status = 'processing' AND updated_at < $1)
			ORDER BY updated_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING `+transcriptColumns, staleBefore)
	return scanTranscriptOrNotFound(row)
}

// SetStatus updates a transcript's status and error message.
func (r *Repository) SetStatus(ctx context.Context, id uuid.UUID, status Status, errMsg string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE transcripts SET status = $2, error = $3, updated_at = now()
		WHERE id = $1`, id, status, errMsg)
	return err
}

// TouchProcessing extends the lease of a transcript currently being processed.
func (r *Repository) TouchProcessing(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE transcripts SET updated_at = now()
		WHERE id = $1 AND status = 'processing'`, id)
	return err
}

// ByRoomSession returns a session's transcript with its segments loaded, or
// ErrNotFound.
func (r *Repository) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) (Transcript, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+transcriptColumns+` FROM transcripts WHERE room_session_id = $1`, roomSessionID)
	t, err := scanTranscript(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transcript{}, ErrNotFound
	}
	if err != nil {
		return Transcript{}, fmt.Errorf("scan transcript: %w", err)
	}

	segments, err := r.segments(ctx, t.ID)
	if err != nil {
		return Transcript{}, err
	}
	t.Segments = segments
	return t, nil
}

// ReplaceSegments swaps in a fresh, ordered set of segments for a transcript.
func (r *Repository) ReplaceSegments(ctx context.Context, transcriptID uuid.UUID, segments []Segment) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`DELETE FROM transcript_segments WHERE transcript_id = $1`, transcriptID); err != nil {
		return fmt.Errorf("clear segments: %w", err)
	}
	for _, seg := range segments {
		if _, err := tx.Exec(ctx, `
			INSERT INTO transcript_segments
				(transcript_id, participant_identity, participant_name,
				 start_ms, end_ms, text)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			transcriptID, seg.ParticipantIdentity, seg.ParticipantName,
			seg.StartMS, seg.EndMS, seg.Text); err != nil {
			return fmt.Errorf("insert segment: %w", err)
		}
	}
	return tx.Commit(ctx)
}

func (r *Repository) segments(ctx context.Context, transcriptID uuid.UUID) ([]Segment, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+segmentColumns+` FROM transcript_segments
		WHERE transcript_id = $1 ORDER BY start_ms, end_ms`, transcriptID)
	if err != nil {
		return nil, fmt.Errorf("query segments: %w", err)
	}
	defer rows.Close()

	out := []Segment{}
	for rows.Next() {
		var s Segment
		if err := rows.Scan(&s.ID, &s.TranscriptID, &s.ParticipantIdentity,
			&s.ParticipantName, &s.StartMS, &s.EndMS, &s.Text); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scanTranscript(row interface{ Scan(...any) error }) (Transcript, error) {
	var t Transcript
	if err := row.Scan(&t.ID, &t.RoomSessionID, &t.Status, &t.Model,
		&t.Error, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return Transcript{}, err
	}
	return t, nil
}

func scanTranscriptOrNotFound(row interface{ Scan(...any) error }) (Transcript, error) {
	t, err := scanTranscript(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transcript{}, ErrNotFound
	}
	if err != nil {
		return Transcript{}, fmt.Errorf("scan transcript: %w", err)
	}
	return t, nil
}
