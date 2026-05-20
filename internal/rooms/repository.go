package rooms

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const roomColumns = `id, slug, name, description, status,
	password, waiting_room, company_id, owner_id, scheduled_at, max_participants,
	created_at, updated_at`

// isUniqueViolation reports whether err is a PostgreSQL unique-constraint error
// (SQLSTATE 23505) — raised when two rooms race for the same slug.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// Repository is the PostgreSQL-backed store for rooms.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a Repository over the given pool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// Insert persists a new room row. A slug collision surfaces as ErrValidation so
// the caller can report it as a bad request rather than a server error.
func (r *Repository) Insert(ctx context.Context, room Room) (Room, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO rooms
			(slug, name, description, status, password, waiting_room,
			 company_id, owner_id, scheduled_at, max_participants)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING `+roomColumns,
		room.Slug, room.Name, room.Description, room.Status,
		room.Password, room.WaitingRoom,
		nullUUID(room.CompanyID), nullUUID(room.OwnerID), room.ScheduledAt, room.MaxParticipants)
	out, err := scanRoom(row)
	if isUniqueViolation(err) {
		return Room{}, fmt.Errorf("%w: slug already taken", ErrValidation)
	}
	if err != nil {
		return Room{}, fmt.Errorf("insert room: %w", err)
	}
	return out, nil
}

// List returns a company's rooms, active first, newest first.
func (r *Repository) List(ctx context.Context, companyID uuid.UUID) ([]Room, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+roomColumns+` FROM rooms
		WHERE company_id = $1
		ORDER BY status = 'active' DESC, created_at DESC`, companyID)
	if err != nil {
		return nil, fmt.Errorf("query rooms: %w", err)
	}
	defer rows.Close()

	var out []Room
	for rows.Next() {
		room, err := scanRoom(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, room)
	}
	return out, rows.Err()
}

// GetByID fetches a single room by primary key, scoped to one company.
func (r *Repository) GetByID(ctx context.Context, companyID, id uuid.UUID) (Room, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+roomColumns+` FROM rooms WHERE id = $1 AND company_id = $2`, id, companyID)
	return scanRoomOrNotFound(row)
}

// GetByIDUnscoped fetches a single room by primary key with no company scope.
// It backs the room-host control path, where the caller is authorized by a
// room-scoped host token rather than a company session.
func (r *Repository) GetByIDUnscoped(ctx context.Context, id uuid.UUID) (Room, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+roomColumns+` FROM rooms WHERE id = $1`, id)
	return scanRoomOrNotFound(row)
}

// GetBySlug fetches a single room by its URL slug. It is not company-scoped:
// the slug is globally unique and drives the public, unauthenticated join flow.
func (r *Repository) GetBySlug(ctx context.Context, slug string) (Room, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+roomColumns+` FROM rooms WHERE slug = $1`, slug)
	return scanRoomOrNotFound(row)
}

// SlugExists reports whether a slug is already taken. Slugs are globally unique,
// so this check is not company-scoped.
func (r *Repository) SlugExists(ctx context.Context, slug string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM rooms WHERE slug = $1)`, slug).Scan(&exists)
	return exists, err
}

// Update applies a partial update and returns the refreshed row, scoped to one
// company. A slug collision surfaces as ErrValidation.
func (r *Repository) Update(ctx context.Context, companyID, id uuid.UUID, in UpdateInput) (Room, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE rooms SET
			slug             = COALESCE($3, slug),
			name             = COALESCE($4, name),
			description      = COALESCE($5, description),
			password         = COALESCE($6, password),
			waiting_room     = COALESCE($7, waiting_room),
			scheduled_at     = COALESCE($8, scheduled_at),
			max_participants = COALESCE($9, max_participants),
			updated_at       = now()
		WHERE id = $1 AND company_id = $2
		RETURNING `+roomColumns,
		id, companyID, in.Slug, in.Name, in.Description, in.Password,
		in.WaitingRoom, in.ScheduledAt, in.MaxParticipants)
	room, err := scanRoom(row)
	if isUniqueViolation(err) {
		return Room{}, fmt.Errorf("%w: slug already taken", ErrValidation)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Room{}, ErrNotFound
	}
	if err != nil {
		return Room{}, fmt.Errorf("scan room: %w", err)
	}
	return room, nil
}

// SetStatus archives or reactivates a room, scoped to one company.
func (r *Repository) SetStatus(ctx context.Context, companyID, id uuid.UUID, status Status) (Room, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE rooms SET status = $3, updated_at = now()
		WHERE id = $1 AND company_id = $2
		RETURNING `+roomColumns, id, companyID, status)
	return scanRoomOrNotFound(row)
}

// nullUUID converts an optional UUID into a pgx-friendly nullable value, so a
// nil pointer is stored as SQL NULL rather than the zero UUID.
func nullUUID(id *uuid.UUID) uuid.NullUUID {
	if id == nil {
		return uuid.NullUUID{}
	}
	return uuid.NullUUID{UUID: *id, Valid: true}
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRoom(row scanner) (Room, error) {
	var room Room
	var companyID, ownerID uuid.NullUUID
	err := row.Scan(&room.ID, &room.Slug, &room.Name, &room.Description,
		&room.Status, &room.Password, &room.WaitingRoom,
		&companyID, &ownerID, &room.ScheduledAt,
		&room.MaxParticipants, &room.CreatedAt, &room.UpdatedAt)
	if err != nil {
		return Room{}, err
	}
	if companyID.Valid {
		id := companyID.UUID
		room.CompanyID = &id
	}
	if ownerID.Valid {
		id := ownerID.UUID
		room.OwnerID = &id
	}
	return room, nil
}

func scanRoomOrNotFound(row scanner) (Room, error) {
	room, err := scanRoom(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Room{}, ErrNotFound
	}
	if err != nil {
		return Room{}, fmt.Errorf("scan room: %w", err)
	}
	return room, nil
}
