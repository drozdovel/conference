package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/botassist/conference/internal/rooms"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	sessionColumns = `id, room_id, livekit_room, name, tags, status, started_at, ended_at`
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

// UpdateMeta sets a session's label. A nil name or nil tags pointer leaves that
// column unchanged; a non-nil pointer to an empty slice clears the tags. Both
// are passed as pointers so a nil one encodes as SQL NULL for the COALESCE. It
// returns ErrNotFound when no row matches.
func (r *Repository) UpdateMeta(ctx context.Context, id uuid.UUID, name *string, tags *[]string) (Session, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE room_sessions
		SET name = COALESCE($2, name), tags = COALESCE($3, tags)
		WHERE id = $1
		RETURNING `+sessionColumns, id, name, tags)
	return scanSessionOrNotFound(row)
}

// Delete removes a meeting session by id. Its chat messages, transcript and
// participant rows are dropped by the database's ON DELETE CASCADE; recordings
// are purged separately by the caller, since their stored objects outlive the
// row. It returns ErrNotFound when no session matches.
func (r *Repository) Delete(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM room_sessions WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// EndByRoom marks a room's live session as ended, or returns ErrNotFound.
func (r *Repository) EndByRoom(ctx context.Context, livekitRoom string) (Session, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE room_sessions SET status = 'ended', ended_at = now()
		WHERE livekit_room = $1 AND status = 'live'
		RETURNING `+sessionColumns, livekitRoom)
	return scanSessionOrNotFound(row)
}

// ListLiveStartedBefore returns every live session that started before the
// given instant. It backs the maintenance sweeper that closes meetings whose
// LiveKit room emptied without a room_finished webhook.
func (r *Repository) ListLiveStartedBefore(ctx context.Context, before time.Time) ([]Session, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+sessionColumns+` FROM room_sessions
		WHERE status = 'live' AND started_at < $1
		ORDER BY started_at`, before)
	if err != nil {
		return nil, fmt.Errorf("query live sessions: %w", err)
	}
	defer rows.Close()

	var out []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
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

// sessionSearchSQL matches a free-text query against a session's name, its
// tags, its chat and its transcript. The single ILIKE pattern is bound once
// and referenced by every clause through the reused %[1]d index.
const sessionSearchSQL = `(
		s.name ILIKE $%[1]d
		OR EXISTS (SELECT 1 FROM unnest(s.tags) AS tag WHERE tag ILIKE $%[1]d)
		OR EXISTS (SELECT 1 FROM chat_messages c
			WHERE c.room_session_id = s.id AND c.body ILIKE $%[1]d)
		OR EXISTS (SELECT 1 FROM transcripts t
			JOIN transcript_segments g ON g.transcript_id = t.id
			WHERE t.room_session_id = s.id AND g.text ILIKE $%[1]d))`

// escapeLike escapes the ILIKE metacharacters in a user search term so it is
// matched literally; backslash is PostgreSQL's default ILIKE escape character.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// sessionFilterSQL builds the WHERE clause and its ordered arguments for a
// company-scoped session query. company_id and the room-access predicate (which
// hides private rooms the caller cannot reach) are always constrained; every
// other clause is added only when its filter field is set.
func sessionFilterSQL(companyID, userID uuid.UUID, f Filter) (string, []any) {
	conds := []string{"r.company_id = $1"}
	args := []any{companyID}
	args = append(args, userID)
	conds = append(conds, rooms.AccessClauseSQL("r", len(args)))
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
	if f.Search != nil {
		args = append(args, "%"+escapeLike(*f.Search)+"%")
		conds = append(conds, fmt.Sprintf(sessionSearchSQL, len(args)))
	}
	return strings.Join(conds, " AND "), args
}

// ListByCompany lists a company's meeting sessions across all of its rooms,
// newest first, with aggregate counts. Sessions of private rooms the caller
// cannot reach are excluded. It returns the requested page and the total
// number of sessions matching the filter.
func (r *Repository) ListByCompany(ctx context.Context, companyID, userID uuid.UUID, f Filter) ([]Summary, int, error) {
	where, args := sessionFilterSQL(companyID, userID, f)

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
		SELECT s.id, s.room_id, s.livekit_room, s.name, s.tags, s.status,
			s.started_at, s.ended_at, r.name, r.slug,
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
		if err := rows.Scan(&s.ID, &s.RoomID, &s.LiveKitRoom, &s.Name, &s.Tags,
			&s.Status, &s.StartedAt, &s.EndedAt, &s.RoomName, &s.RoomSlug,
			&s.MessageCount, &s.RecordingCount, &s.TranscriptStatus); err != nil {
			return nil, 0, err
		}
		if s.Tags == nil {
			s.Tags = []string{}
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

// Participants lists a meeting session's attendees, oldest join first.
func (r *Repository) Participants(ctx context.Context, roomSessionID uuid.UUID) ([]Participant, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT identity, display_name, joined_at FROM meeting_participants
		WHERE room_session_id = $1 ORDER BY joined_at`, roomSessionID)
	if err != nil {
		return nil, fmt.Errorf("query participants: %w", err)
	}
	defer rows.Close()

	var out []Participant
	for rows.Next() {
		var p Participant
		if err := rows.Scan(&p.Identity, &p.Name, &p.JoinedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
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
	if err := row.Scan(&s.ID, &s.RoomID, &s.LiveKitRoom, &s.Name, &s.Tags,
		&s.Status, &s.StartedAt, &s.EndedAt); err != nil {
		return Session{}, err
	}
	if s.Tags == nil {
		s.Tags = []string{}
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
