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
	password_hash, waiting_room, private_sessions, company_id, owner_id,
	scheduled_at, max_participants, created_at, updated_at`

// AccessClauseSQL returns a SQL boolean predicate, true when the user bound to
// placeholder $userParam may reach a room: the room is not private, or the user
// owns it, or the user is on its access list. tableAlias is the name (or alias)
// the rooms table is referenced by in the surrounding query.
func AccessClauseSQL(tableAlias string, userParam int) string {
	return fmt.Sprintf(
		`(NOT %[1]s.private_sessions
		  OR %[1]s.owner_id = $%[2]d
		  OR EXISTS (SELECT 1 FROM room_members rm
		             WHERE rm.room_id = %[1]s.id AND rm.user_id = $%[2]d))`,
		tableAlias, userParam)
}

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

// Insert persists a new room row together with its private-session member list
// in a single transaction. A slug collision surfaces as ErrValidation so the
// caller can report it as a bad request rather than a server error.
func (r *Repository) Insert(ctx context.Context, room Room, memberIDs []uuid.UUID) (Room, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Room{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a no-op

	row := tx.QueryRow(ctx, `
		INSERT INTO rooms
			(slug, name, description, status, password_hash, waiting_room,
			 private_sessions, company_id, owner_id, scheduled_at, max_participants)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+roomColumns,
		room.Slug, room.Name, room.Description, room.Status,
		room.PasswordHash, room.WaitingRoom, room.PrivateSessions,
		nullUUID(room.CompanyID), nullUUID(room.OwnerID), room.ScheduledAt, room.MaxParticipants)
	out, err := scanRoom(row)
	if isUniqueViolation(err) {
		return Room{}, fmt.Errorf("%w: slug already taken", ErrValidation)
	}
	if err != nil {
		return Room{}, fmt.Errorf("insert room: %w", err)
	}

	if err := replaceMembers(ctx, tx, out.ID, memberIDs); err != nil {
		return Room{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Room{}, fmt.Errorf("commit tx: %w", err)
	}
	return out, nil
}

// List returns the rooms in a company that the given user may reach, active
// first, newest first.
func (r *Repository) List(ctx context.Context, companyID, userID uuid.UUID) ([]Room, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+roomColumns+` FROM rooms
		WHERE company_id = $1 AND `+AccessClauseSQL("rooms", 2)+`
		ORDER BY status = 'active' DESC, created_at DESC`, companyID, userID)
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

// GetByID fetches a single room by primary key, scoped to one company and to
// rooms the given user may reach. An inaccessible room yields ErrNotFound, so a
// caller cannot tell "no such room" from "not yours".
func (r *Repository) GetByID(ctx context.Context, companyID, userID, id uuid.UUID) (Room, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+roomColumns+` FROM rooms
		 WHERE id = $1 AND company_id = $2 AND `+AccessClauseSQL("rooms", 3),
		id, companyID, userID)
	return scanRoomOrNotFound(row)
}

// GetByIDUnscoped fetches a single room by primary key with no company or
// privacy scope. It backs the room-host control path, where the caller is
// authorized by a room-scoped host token rather than a company session.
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
// company and to rooms the user may reach; a non-nil in.MemberIDs replaces the
// access list. The row write and the member write share one transaction. A slug
// collision surfaces as ErrValidation.
func (r *Repository) Update(ctx context.Context, companyID, userID, id uuid.UUID, in UpdateInput) (Room, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Room{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a no-op

	row := tx.QueryRow(ctx, `
		UPDATE rooms SET
			slug             = COALESCE($3, slug),
			name             = COALESCE($4, name),
			description      = COALESCE($5, description),
			password_hash    = COALESCE($6, password_hash),
			waiting_room     = COALESCE($7, waiting_room),
			private_sessions = COALESCE($10, private_sessions),
			scheduled_at     = COALESCE($8, scheduled_at),
			max_participants = COALESCE($9, max_participants),
			updated_at       = now()
		WHERE id = $1 AND company_id = $2 AND `+AccessClauseSQL("rooms", 11)+`
		RETURNING `+roomColumns,
		id, companyID, in.Slug, in.Name, in.Description, in.Password,
		in.WaitingRoom, in.ScheduledAt, in.MaxParticipants, in.PrivateSessions, userID)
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

	if in.MemberIDs != nil {
		if err := replaceMembers(ctx, tx, id, *in.MemberIDs); err != nil {
			return Room{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Room{}, fmt.Errorf("commit tx: %w", err)
	}
	return room, nil
}

// SetStatus archives or reactivates a room, scoped to one company and to rooms
// the user may reach.
func (r *Repository) SetStatus(ctx context.Context, companyID, userID, id uuid.UUID, status Status) (Room, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE rooms SET status = $3, updated_at = now()
		WHERE id = $1 AND company_id = $2 AND `+AccessClauseSQL("rooms", 4)+`
		RETURNING `+roomColumns, id, companyID, status, userID)
	return scanRoomOrNotFound(row)
}

// ListMembers returns the user ids on a room's private-session access list,
// oldest grant first.
func (r *Repository) ListMembers(ctx context.Context, roomID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT user_id FROM room_members WHERE room_id = $1 ORDER BY created_at`, roomID)
	if err != nil {
		return nil, fmt.Errorf("query room members: %w", err)
	}
	defer rows.Close()

	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// replaceMembers overwrites a room's access list with exactly memberIDs, on the
// given transaction so it commits atomically with the room write.
func replaceMembers(ctx context.Context, tx pgx.Tx, roomID uuid.UUID, memberIDs []uuid.UUID) error {
	if _, err := tx.Exec(ctx,
		`DELETE FROM room_members WHERE room_id = $1`, roomID); err != nil {
		return fmt.Errorf("clear room members: %w", err)
	}
	for _, userID := range memberIDs {
		if _, err := tx.Exec(ctx,
			`INSERT INTO room_members (room_id, user_id) VALUES ($1, $2)
			 ON CONFLICT DO NOTHING`, roomID, userID); err != nil {
			return fmt.Errorf("insert room member: %w", err)
		}
	}
	return nil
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
		&room.Status, &room.PasswordHash, &room.WaitingRoom, &room.PrivateSessions,
		&companyID, &ownerID, &room.ScheduledAt,
		&room.MaxParticipants, &room.CreatedAt, &room.UpdatedAt)
	if err != nil {
		return Room{}, err
	}
	room.RequiresPassword = room.PasswordHash != ""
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
