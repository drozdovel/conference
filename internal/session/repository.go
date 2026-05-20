package session

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	sessionColumns = `id, room_id, livekit_room, status, started_at, ended_at`
	messageColumns = `id, room_session_id, participant_identity, participant_name, body, created_at`
)

// Repository is the PostgreSQL-backed store for sessions and chat.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository builds a session Repository.
func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// isUniqueViolation reports whether err is a PostgreSQL unique-constraint error
// (SQLSTATE 23505) — used to detect a concurrent session creation.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// InsertLive creates a new live session for a room.
func (r *Repository) InsertLive(ctx context.Context, roomID uuid.UUID, livekitRoom string) (Session, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO room_sessions (room_id, livekit_room, status)
		VALUES ($1, $2, 'live')
		RETURNING `+sessionColumns, roomID, livekitRoom)
	return scanSession(row)
}

// LiveByRoom returns the live session for a LiveKit room, or ErrNotFound.
func (r *Repository) LiveByRoom(ctx context.Context, livekitRoom string) (Session, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+sessionColumns+` FROM room_sessions
		WHERE livekit_room = $1 AND status = 'live'`, livekitRoom)
	return scanSessionOrNotFound(row)
}

// ByID fetches a session by primary key.
func (r *Repository) ByID(ctx context.Context, id uuid.UUID) (Session, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+sessionColumns+` FROM room_sessions WHERE id = $1`, id)
	return scanSessionOrNotFound(row)
}

// EndByRoom marks a room's live session as ended, or returns ErrNotFound.
func (r *Repository) EndByRoom(ctx context.Context, livekitRoom string) (Session, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE room_sessions SET status = 'ended', ended_at = now()
		WHERE livekit_room = $1 AND status = 'live'
		RETURNING `+sessionColumns, livekitRoom)
	return scanSessionOrNotFound(row)
}

// HasLiveByRoom reports whether a room currently has a live session — used to
// block slug changes while a meeting is in progress.
func (r *Repository) HasLiveByRoom(ctx context.Context, roomID uuid.UUID) (bool, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM room_sessions WHERE room_id = $1 AND status = 'live')`,
		roomID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check live session: %w", err)
	}
	return exists, nil
}

// sessionDurationMS is the SQL expression for a session's duration in
// milliseconds; a still-live session is measured against now().
const sessionDurationMS = `EXTRACT(EPOCH FROM (COALESCE(s.ended_at, now()) - s.started_at)) * 1000`

// sessionFilterSQL builds the WHERE clause and its ordered arguments for a
// company-scoped session query. company_id is always constrained; every other
// clause is added only when its filter field is set.
func sessionFilterSQL(companyID uuid.UUID, f Filter) (string, []any) {
	conds := []string{"r.company_id = $1"}
	args := []any{companyID}
	addCond := func(format string, val any) {
		args = append(args, val)
		conds = append(conds, fmt.Sprintf(format, len(args)))
	}
	if f.RoomID != nil {
		addCond("s.room_id = $%d", *f.RoomID)
	}
	if f.Status != nil {
		addCond("s.status = $%d", string(*f.Status))
	}
	if f.From != nil {
		addCond("s.started_at >= $%d", *f.From)
	}
	if f.To != nil {
		addCond("s.started_at <= $%d", *f.To)
	}
	if f.MinDurationMS != nil {
		addCond(sessionDurationMS+" >= $%d", *f.MinDurationMS)
	}
	if f.MaxDurationMS != nil {
		addCond(sessionDurationMS+" <= $%d", *f.MaxDurationMS)
	}
	return strings.Join(conds, " AND "), args
}

// ListByCompany lists a company's meeting sessions across all of its rooms,
// newest first, with aggregate counts. It returns the requested page and the
// total number of sessions matching the filter.
func (r *Repository) ListByCompany(ctx context.Context, companyID uuid.UUID, f Filter) ([]Summary, int, error) {
	where, args := sessionFilterSQL(companyID, f)

	var total int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM room_sessions s
			JOIN rooms r ON r.id = s.room_id WHERE `+where,
		args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count company sessions: %w", err)
	}
	if total == 0 {
		return nil, 0, nil
	}

	args = append(args, f.Limit, f.Offset)
	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT s.id, s.room_id, s.livekit_room, s.status, s.started_at, s.ended_at,
			r.name, r.slug,
			(SELECT count(*) FROM chat_messages c WHERE c.room_session_id = s.id),
			(SELECT count(*) FROM recording_sessions g WHERE g.room_session_id = s.id),
			COALESCE((SELECT t.status FROM transcripts t WHERE t.room_session_id = s.id), '')
		FROM room_sessions s
		JOIN rooms r ON r.id = s.room_id
		WHERE %s
		ORDER BY s.started_at DESC
		LIMIT $%d OFFSET $%d`, where, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("query company sessions: %w", err)
	}
	defer rows.Close()

	var out []Summary
	for rows.Next() {
		var s Summary
		if err := rows.Scan(&s.ID, &s.RoomID, &s.LiveKitRoom, &s.Status,
			&s.StartedAt, &s.EndedAt, &s.RoomName, &s.RoomSlug,
			&s.MessageCount, &s.RecordingCount, &s.TranscriptStatus); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

// InsertMessage stores a chat message.
func (r *Repository) InsertMessage(ctx context.Context, m ChatMessage) (ChatMessage, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO chat_messages
			(room_session_id, participant_identity, participant_name, body)
		VALUES ($1, $2, $3, $4)
		RETURNING `+messageColumns,
		m.RoomSessionID, m.ParticipantIdentity, m.ParticipantName, m.Body)
	return scanMessage(row)
}

// UpsertParticipant records a participant in a meeting session, keyed by the
// identity the backend issued. A re-join carrying a non-empty name refreshes
// the stored display name; an empty name never overwrites a known one.
func (r *Repository) UpsertParticipant(ctx context.Context, roomSessionID uuid.UUID, identity, displayName string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO meeting_participants (room_session_id, identity, display_name)
		VALUES ($1, $2, $3)
		ON CONFLICT (room_session_id, identity) DO UPDATE
			SET display_name = CASE
				WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name
				ELSE meeting_participants.display_name
			END`,
		roomSessionID, identity, displayName)
	if err != nil {
		return fmt.Errorf("upsert participant: %w", err)
	}
	return nil
}

// ParticipantNames returns the identity → display name map for a meeting
// session.
func (r *Repository) ParticipantNames(ctx context.Context, roomSessionID uuid.UUID) (map[string]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT identity, display_name FROM meeting_participants
		WHERE room_session_id = $1`, roomSessionID)
	if err != nil {
		return nil, fmt.Errorf("query participants: %w", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var identity, name string
		if err := rows.Scan(&identity, &name); err != nil {
			return nil, err
		}
		out[identity] = name
	}
	return out, rows.Err()
}

// MessagesBySession lists a session's chat messages, oldest first.
func (r *Repository) MessagesBySession(ctx context.Context, sessionID uuid.UUID) ([]ChatMessage, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+messageColumns+` FROM chat_messages
		WHERE room_session_id = $1 ORDER BY created_at`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	defer rows.Close()

	var out []ChatMessage
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanSession(row scanner) (Session, error) {
	var s Session
	if err := row.Scan(&s.ID, &s.RoomID, &s.LiveKitRoom, &s.Status,
		&s.StartedAt, &s.EndedAt); err != nil {
		return Session{}, err
	}
	return s, nil
}

func scanSessionOrNotFound(row scanner) (Session, error) {
	s, err := scanSession(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("scan session: %w", err)
	}
	return s, nil
}

func scanMessage(row scanner) (ChatMessage, error) {
	var m ChatMessage
	if err := row.Scan(&m.ID, &m.RoomSessionID, &m.ParticipantIdentity,
		&m.ParticipantName, &m.Body, &m.CreatedAt); err != nil {
		return ChatMessage{}, err
	}
	return m, nil
}
