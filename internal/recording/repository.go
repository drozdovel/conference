package recording

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// IsUniqueViolation reports whether err is a PostgreSQL unique-constraint error
// (SQLSTATE 23505) — used to detect a concurrent "start recording".
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

const (
	sessionColumns = `id, room_id, room_session_id, livekit_room, status, started_by, error, started_at, ended_at`
	fileColumns    = `id, session_id, egress_id, kind, participant_identity, participant_name,
		track_sid, status, s3_key, size_bytes, duration_ms, started_at, ended_at, created_at`
)

// Repository is the PostgreSQL-backed store for recordings.
type DB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type Repository struct {
	pool DB
}

// NewRepository builds a recording Repository.
func NewRepository(pool DB) *Repository {
	return &Repository{pool: pool}
}

// InsertSession creates a new active recording session.
func (r *Repository) InsertSession(ctx context.Context, s Session) (Session, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO recording_sessions (room_id, room_session_id, livekit_room, status, started_by)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING `+sessionColumns,
		s.RoomID, s.RoomSessionID, s.LiveKitRoom, SessionActive, s.StartedBy)
	return scanSession(row)
}

// ActiveSessionByRoom returns the running recording session for a LiveKit room,
// or ErrNotFound if there is none.
func (r *Repository) ActiveSessionByRoom(ctx context.Context, livekitRoom string) (Session, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+sessionColumns+` FROM recording_sessions
		WHERE livekit_room = $1 AND status = 'active'`, livekitRoom)
	return scanSessionOrNotFound(row)
}

// SessionByID fetches a session by primary key.
func (r *Repository) SessionByID(ctx context.Context, id uuid.UUID) (Session, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+sessionColumns+` FROM recording_sessions WHERE id = $1`, id)
	return scanSessionOrNotFound(row)
}

// SessionsByRoom lists every recording session for a room, newest first.
func (r *Repository) SessionsByRoom(ctx context.Context, roomID uuid.UUID) ([]Session, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+sessionColumns+` FROM recording_sessions
		WHERE room_id = $1 ORDER BY started_at DESC`, roomID)
	if err != nil {
		return nil, fmt.Errorf("query sessions: %w", err)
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

// SessionsByRoomSession lists the recording sessions tied to one meeting
// session, oldest first.
func (r *Repository) SessionsByRoomSession(ctx context.Context, roomSessionID uuid.UUID) ([]Session, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+sessionColumns+` FROM recording_sessions
		WHERE room_session_id = $1 ORDER BY started_at`, roomSessionID)
	if err != nil {
		return nil, fmt.Errorf("query sessions: %w", err)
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

// CompleteSession marks a session as completed or failed.
func (r *Repository) CompleteSession(ctx context.Context, id uuid.UUID, status SessionStatus, errMsg string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE recording_sessions
		SET status = $2, error = $3, ended_at = now()
		WHERE id = $1 AND status = 'active'`, id, status, errMsg)
	return err
}

// InsertCompositeFile records a fully-rendered composite video produced by
// the offline render worker. The file has no egress (the worker, not LiveKit,
// produced it) and is inserted directly as 'complete' — the partial unique
// index on egress_id (013) only enforces uniqueness for non-empty ids, so
// composite rows do not collide with each other or with track-egress rows.
func (r *Repository) InsertCompositeFile(ctx context.Context, f File) (File, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO recording_files
			(session_id, egress_id, kind, status, s3_key,
			 size_bytes, duration_ms, started_at, ended_at, audio_timeline)
		VALUES ($1, '', $2, 'complete', $3, $4, $5, $6, $7, $8)
		RETURNING `+fileColumns,
		f.SessionID, f.Kind, f.S3Key, f.SizeBytes, f.DurationMS, f.StartedAt, f.EndedAt, f.AudioTimeline)
	return scanFile(row)
}

// InsertFile records a newly started egress.
func (r *Repository) InsertFile(ctx context.Context, f File) (File, error) {
	row := r.pool.QueryRow(ctx, `
		INSERT INTO recording_files
			(session_id, egress_id, kind, participant_identity, participant_name,
			 track_sid, s3_key, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+fileColumns,
		f.SessionID, f.EgressID, f.Kind, f.ParticipantIdentity,
		f.ParticipantName, f.TrackSID, f.S3Key, FileStarting)
	return scanFile(row)
}

// FileByEgressID looks up a file by its LiveKit egress id.
func (r *Repository) FileByEgressID(ctx context.Context, egressID string) (File, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+fileColumns+` FROM recording_files WHERE egress_id = $1`, egressID)
	return scanFileOrNotFound(row)
}

// FileByID looks up a file by primary key.
func (r *Repository) FileByID(ctx context.Context, id uuid.UUID) (File, error) {
	row := r.pool.QueryRow(ctx,
		`SELECT `+fileColumns+` FROM recording_files WHERE id = $1`, id)
	return scanFileOrNotFound(row)
}

// FilesBySession lists every file produced by a session.
func (r *Repository) FilesBySession(ctx context.Context, sessionID uuid.UUID) ([]File, error) {
	return r.files(ctx, "session_id = $1", sessionID)
}

// CaptureCounts reads only the readiness state during FFmpeg's settle window.
func (r *Repository) CaptureCounts(ctx context.Context, roomSessionID uuid.UUID, kinds []string) (int, bool, error) {
	var ready int
	var pending bool
	err := r.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE f.status='complete' AND f.s3_key<>''),
 coalesce(bool_or(f.status IN ('starting','active') OR (f.status='complete' AND coalesce(f.s3_key,'')='')),false)
 FROM recording_files f JOIN recording_sessions s ON f.session_id=s.id
 WHERE s.room_session_id=$1 AND f.kind=ANY($2::text[])`, roomSessionID, kinds).Scan(&ready, &pending)
	return ready, pending, err
}

// FilesByRoomSession returns files spanning all recording intervals of one call.
func (r *Repository) FilesByRoomSession(ctx context.Context, roomSessionID uuid.UUID) ([]File, error) {
	return r.files(ctx, "session_id IN (SELECT id FROM recording_sessions WHERE room_session_id = $1)", roomSessionID)
}

func (r *Repository) files(ctx context.Context, filter string, id uuid.UUID) ([]File, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+fileColumns+` FROM recording_files
		WHERE `+filter+` ORDER BY kind, participant_name, created_at`, id)
	if err != nil {
		return nil, fmt.Errorf("query files: %w", err)
	}
	defer rows.Close()

	// Never nil: this slice becomes a recording session's `files` JSON array,
	// and the API contract declares it a (possibly empty) array, not null.
	out := []File{}
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ParticipantAudioByRoomSession returns every per-participant audio file
// captured for a meeting session, across all of its recording sessions. Used by
// transcription as its input — each row points at a server-side egress
// OGG/Opus track in S3. The transcription wait loop inspects the statuses to
// know when every egress has finalized.
func (r *Repository) ParticipantAudioByRoomSession(ctx context.Context, roomSessionID uuid.UUID) ([]File, error) {
	// fileColumns shares unqualified names (id, session_id, started_at, …) with
	// recording_sessions; the join needs every file column explicitly prefixed.
	rows, err := r.pool.Query(ctx, `
		SELECT f.id, f.session_id, f.egress_id, f.kind, f.participant_identity,
		       f.participant_name, f.track_sid, f.status, f.s3_key, f.size_bytes,
		       f.duration_ms, f.started_at, f.ended_at, f.created_at
		FROM recording_files f
		JOIN recording_sessions rs ON rs.id = f.session_id
		WHERE rs.room_session_id = $1
		  AND f.kind = 'participant_audio'
		ORDER BY f.started_at NULLS LAST, f.created_at`, roomSessionID)
	if err != nil {
		return nil, fmt.Errorf("query participant audio: %w", err)
	}
	defer rows.Close()
	out := []File{}
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// DeleteParticipantAudioFile removes one participant-audio file row. The kind
// guard makes it impossible to ever drop the composite video through this path:
// per-participant audio exists only as transcription input and is discarded
// once the transcript is built.
func (r *Repository) DeleteParticipantAudioFile(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		DELETE FROM recording_files
		WHERE id = $1 AND kind = 'participant_audio'`, id)
	if err != nil {
		return fmt.Errorf("delete participant audio file: %w", err)
	}
	return nil
}

// DeleteCaptureFile removes one per-track capture (camera, screen-share or
// audio). The composite_video file is excluded by the kind guard so this can
// never drop the rendered output; it is called by the composite worker as a
// post-render cleanup once the source captures have served their purpose.
func (r *Repository) DeleteCaptureFile(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `
		DELETE FROM recording_files
		WHERE id = $1
		  AND kind IN ('participant_video', 'screen_share', 'participant_audio')`, id)
	if err != nil {
		return fmt.Errorf("delete capture file: %w", err)
	}
	return nil
}

// DeleteSession removes a recording session and, by cascade, its file rows. The
// stored S3 objects are dropped separately by the service before this is
// called — deleting the row first would lose the keys needed to find them.
func (r *Repository) DeleteSession(ctx context.Context, id uuid.UUID) error {
	if _, err := r.pool.Exec(ctx,
		`DELETE FROM recording_sessions WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete recording session: %w", err)
	}
	return nil
}

// ActiveTrackSIDs returns the set of track SIDs already being captured for a
// session — used to short-circuit duplicate egresses from a re-delivered
// track_published webhook. Covers every track-bearing kind (audio, video,
// screen-share); the composite output carries no track id and is excluded.
func (r *Repository) ActiveTrackSIDs(ctx context.Context, sessionID uuid.UUID) (map[string]bool, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT track_sid FROM recording_files
		WHERE session_id = $1 AND track_sid <> ''
		  AND status IN ('starting', 'active')`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("query active tracks: %w", err)
	}
	defer rows.Close()

	out := make(map[string]bool)
	for rows.Next() {
		var sid string
		if err := rows.Scan(&sid); err != nil {
			return nil, err
		}
		out[sid] = true
	}
	return out, rows.Err()
}

// EgressUpdate carries the fields a webhook reports about an egress.
type EgressUpdate struct {
	Status     FileStatus
	S3Key      string
	SizeBytes  int64
	DurationMS int64
	StartedAt  *time.Time
	EndedAt    *time.Time
}

// ApplyEgressUpdate patches a file row from a LiveKit egress webhook. Empty
// fields in the update are not overwritten. Size and duration are cast to
// bigint explicitly — without the cast Postgres infers the parameter type
// from the `> 0` literal as int4 and pgx then fails to encode any int64 that
// doesn't fit in 32 bits (which has been seen happen with a stray negative
// duration from a misbehaving egress).
func (r *Repository) ApplyEgressUpdate(ctx context.Context, egressID string, u EgressUpdate) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE recording_files SET
			status      = $2,
			s3_key      = CASE WHEN $3 <> '' THEN $3 ELSE s3_key END,
			size_bytes  = CASE WHEN $4::bigint > 0 THEN $4::bigint ELSE size_bytes END,
			duration_ms = CASE WHEN $5::bigint > 0 THEN $5::bigint ELSE duration_ms END,
			started_at  = COALESCE($6, started_at),
			ended_at    = COALESCE($7, ended_at)
		WHERE egress_id = $1`,
		egressID, u.Status, u.S3Key, u.SizeBytes, u.DurationMS, u.StartedAt, u.EndedAt)
	return err
}

// UnfinishedFilesBefore returns recording files still in a non-terminal egress
// status that were created before the given instant. They are the candidates
// for reconciliation against LiveKit when an egress_updated / egress_ended
// webhook was missed while the server was unavailable.
func (r *Repository) UnfinishedFilesBefore(ctx context.Context, before time.Time) ([]File, error) {
	rows, err := r.pool.Query(ctx, `
		UPDATE recording_files SET reconcile_at = now() + interval '1 minute'
        WHERE id IN (SELECT id FROM recording_files
            WHERE status IN ('starting','active') AND created_at < $1 AND reconcile_at <= now()
            ORDER BY reconcile_at,created_at LIMIT 100 FOR UPDATE SKIP LOCKED)
        RETURNING `+fileColumns+``, before)
	if err != nil {
		return nil, fmt.Errorf("query unfinished files: %w", err)
	}
	defer rows.Close()

	var out []File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func scanSession(row scanner) (Session, error) {
	var s Session
	err := row.Scan(&s.ID, &s.RoomID, &s.RoomSessionID, &s.LiveKitRoom, &s.Status,
		&s.StartedBy, &s.Error, &s.StartedAt, &s.EndedAt)
	if err != nil {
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

func scanFile(row scanner) (File, error) {
	var f File
	err := row.Scan(&f.ID, &f.SessionID, &f.EgressID, &f.Kind,
		&f.ParticipantIdentity, &f.ParticipantName, &f.TrackSID, &f.Status,
		&f.S3Key, &f.SizeBytes, &f.DurationMS, &f.StartedAt, &f.EndedAt, &f.CreatedAt)
	if err != nil {
		return File{}, err
	}
	return f, nil
}

func scanFileOrNotFound(row scanner) (File, error) {
	f, err := scanFile(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, fmt.Errorf("scan file: %w", err)
	}
	return f, nil
}

type scanner interface {
	Scan(dest ...any) error
}
