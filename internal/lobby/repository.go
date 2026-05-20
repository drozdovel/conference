package lobby

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const requestColumns = `id, room_id, display_name, status, created_at, decided_at`

// Repository is the PostgreSQL-backed store for lobby requests.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a lobby Repository over the given pool.
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// Insert persists a new pending lobby request for a room.
func (r *Repository) Insert(ctx context.Context, roomID uuid.UUID, displayName string) (Request, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO lobby_requests (room_id, display_name, status)
		VALUES ($1, $2, 'pending')
		RETURNING `+requestColumns, roomID, displayName)
	return scanRequest(row)
}

// ByID fetches a lobby request by primary key, or returns ErrNotFound.
func (r *Repository) ByID(ctx context.Context, id uuid.UUID) (Request, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+requestColumns+` FROM lobby_requests WHERE id = $1`, id)
	return scanRequestOrNotFound(row)
}

// ListPending returns a room's pending lobby requests, oldest first.
func (r *Repository) ListPending(ctx context.Context, roomID uuid.UUID) ([]Request, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+requestColumns+` FROM lobby_requests
		WHERE room_id = $1 AND status = 'pending'
		ORDER BY created_at`, roomID)
	if err != nil {
		return nil, fmt.Errorf("query lobby requests: %w", err)
	}
	defer rows.Close()

	var out []Request
	for rows.Next() {
		req, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, rows.Err()
}

// SetStatus moves a pending request to admitted or denied and stamps
// decided_at. It returns ErrNotFound when no pending request matches.
func (r *Repository) SetStatus(ctx context.Context, id uuid.UUID, status Status) (Request, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE lobby_requests SET status = $2, decided_at = now()
		WHERE id = $1 AND status = 'pending'
		RETURNING `+requestColumns, id, string(status))
	return scanRequestOrNotFound(row)
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRequest(row scanner) (Request, error) {
	var req Request
	if err := row.Scan(&req.ID, &req.RoomID, &req.DisplayName, &req.Status,
		&req.CreatedAt, &req.DecidedAt); err != nil {
		return Request{}, err
	}
	return req, nil
}

func scanRequestOrNotFound(row scanner) (Request, error) {
	req, err := scanRequest(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("scan lobby request: %w", err)
	}
	return req, nil
}
