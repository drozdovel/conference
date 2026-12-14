package recording

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/botassist/conference/internal/config"
	lk "github.com/botassist/conference/internal/livekit"
	"github.com/botassist/conference/internal/storage"
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
)

// Service orchestrates the composite-video recording: it starts the egress,
// tracks its file and reacts to LiveKit egress webhooks. Per-participant audio
// for transcription is recorded in each participant's browser, not here.
type Service struct {
	repo  *Repository
	lk    *lk.Client
	s3    config.S3Config
	store *storage.S3 // object storage; nil when S3 is not configured
	log   *slog.Logger
}

// NewService builds a recording Service. store may be nil when S3 is not
// configured; deleting a recording then skips its stored objects.
func NewService(repo *Repository, client *lk.Client, s3 config.S3Config, store *storage.S3, log *slog.Logger) *Service {
	return &Service{repo: repo, lk: client, s3: s3, store: store, log: log}
}

// Start opens a recording session for a live room — a single INSERT, no
// egress dispatch. The session row is the container files attach to; the
// live composite egress (and now per-track captures) start separately.
// Splitting it lets the caller insert the session synchronously on the
// participant-joined webhook and dispatch the slow egress in the background,
// so any track_published webhook arriving moments later finds the session.
func (s *Service) Start(ctx context.Context, roomID, roomSessionID uuid.UUID, livekitRoom, startedBy string) (Session, error) {
	if _, err := s.repo.ActiveSessionByRoom(ctx, livekitRoom); err == nil {
		return Session{}, ErrAlreadyActive
	} else if !errors.Is(err, ErrNotFound) {
		return Session{}, err
	}

	session, err := s.repo.InsertSession(ctx, Session{
		RoomID:        roomID,
		RoomSessionID: &roomSessionID,
		LiveKitRoom:   livekitRoom,
		StartedBy:     startedBy,
	})
	if err != nil {
		if IsUniqueViolation(err) {
			return Session{}, ErrAlreadyActive
		}
		return Session{}, fmt.Errorf("insert session: %w", err)
	}
	return session, nil
}

// LaunchComposite dispatches the live-composite egress for an open recording
// session and records its file row. The egress dispatch can block for tens of
// seconds; callers reached from a webhook should run it off the request path.
// On dispatch failure the session is marked failed so it doesn't block a
// later restart for the room (the partial unique index gates ActiveByRoom).
func (s *Service) LaunchComposite(ctx context.Context, session Session) error {
	compositeKey := s.objectPrefix(session.LiveKitRoom, session.ID.String()) + "/composite.mp4"
	egressID, err := s.lk.StartCompositeEgress(ctx, session.LiveKitRoom, compositeKey, s.s3)
	if err != nil {
		_ = s.repo.CompleteSession(ctx, session.ID, SessionFailed, err.Error())
		return fmt.Errorf("start composite recording: %w", err)
	}
	if _, err := s.repo.InsertFile(ctx, File{
		SessionID: session.ID,
		EgressID:  egressID,
		Kind:      KindCompositeVideo,
		S3Key:     compositeKey,
	}); err != nil {
		s.log.Error("insert composite file", "err", err, "session", session.ID)
	}
	return nil
}

// CaptureTrack starts a server-side egress for one published track and records
// it as a file on the room's active recording session. Audio stays on direct
// TrackEgress so transcription keeps the original Opus payload. Camera and
// screen tracks use TrackComposite egress to produce continuous H.264 MP4
// captures; direct browser video captures can freeze or turn black when a
// second participant joins, simulcast layers change, or screen sharing starts.
// A no-op when no recording session is active for the room or when the track is
// already being captured (idempotent under webhook redelivery, backed by the
// partial unique index on (session_id, track_sid)).
func (s *Service) WithRepository(repo *Repository) *Service {
	copy := *s
	copy.repo = repo
	return &copy
}

func (s *Service) CaptureTrack(ctx context.Context, livekitRoom string, kind FileKind, trackSID, participantIdentity, participantName string) error {
	session, err := s.repo.ActiveSessionByRoom(ctx, livekitRoom)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lookup active session: %w", err)
	}

	active, err := s.repo.ActiveTrackSIDs(ctx, session.ID)
	if err != nil {
		return fmt.Errorf("list active tracks: %w", err)
	}
	if active[trackSID] {
		return nil
	}

	key := s.trackObjectKey(session.LiveKitRoom, session.ID.String(), kind, trackSID)
	egressID, err := s.startCaptureEgress(ctx, session.LiveKitRoom, kind, trackSID, key)
	if err != nil {
		return fmt.Errorf("start track egress: %w", err)
	}
	if _, err := s.repo.InsertFile(ctx, File{
		SessionID:           session.ID,
		EgressID:            egressID,
		Kind:                kind,
		ParticipantIdentity: participantIdentity,
		ParticipantName:     participantName,
		TrackSID:            trackSID,
		S3Key:               key,
	}); err != nil {
		if IsUniqueViolation(err) {
			// A concurrent webhook delivery beat us to the insert; the egress
			// we just started is an orphan — stop it so it doesn't write a
			// duplicate file out under the same track.
			if stopErr := s.lk.StopEgress(ctx, egressID); stopErr != nil {
				s.log.Warn("stop duplicate track egress", "err", stopErr, "egress", egressID)
			}
			return nil
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if stopErr := s.lk.StopEgress(cleanup, egressID); stopErr != nil {
			s.log.Error("stop unregistered track egress", "err", stopErr, "egress", egressID)
		}
		return fmt.Errorf("insert track file: %w", err)
	}
	s.log.Info("track captured", "room", livekitRoom, "track", trackSID,
		"kind", kind, "egress", egressID, "session", session.ID)
	return nil
}

// StartCapture launches media I/O only. The caller must commit the file under
// its job lease or stop the unregistered egress.
func (s *Service) StartCapture(ctx context.Context, room string, file File) (File, error) {
	file.S3Key = s.trackObjectKey(room, file.SessionID.String(), file.Kind, file.TrackSID)
	id, err := s.startCaptureEgress(ctx, room, file.Kind, file.TrackSID, file.S3Key)
	file.EgressID = id
	if err == nil && id == "" {
		err = errors.New("capture returned no egress id")
	}
	return file, err
}

func (s *Service) startCaptureEgress(ctx context.Context, room string, kind FileKind, trackSID, key string) (string, error) {
	switch kind {
	case KindParticipantAudio:
		return s.lk.StartTrackEgress(ctx, room, trackSID, key, s.s3)
	case KindParticipantVideo, KindScreenShare:
		return s.lk.StartVideoTrackEgress(ctx, room, trackSID, key, s.s3, kind == KindScreenShare)
	default:
		return "", fmt.Errorf("unsupported capture kind %q", kind)
	}
}

// trackObjectKey builds the S3 key for one captured track. Video captures are
// normalized TrackComposite MP4 files; audio remains direct Opus/OGG for
// transcription.
func (s *Service) trackObjectKey(room, sessionID string, kind FileKind, trackSID string) string {
	ext := ".mp4"
	if kind == KindParticipantAudio {
		ext = ".ogg"
	}
	return s.objectPrefix(room, sessionID) + "/tracks/" + string(kind) + "-" + trackSID + ext
}

// SessionWithFiles returns a recording session by id with its files loaded.
// Callers needing both in one round-trip (e.g. the manual start endpoint
// after dispatching the composite egress) use this rather than two queries.
func (s *Service) SessionWithFiles(ctx context.Context, id uuid.UUID) (Session, error) {
	return s.sessionWithFiles(ctx, id)
}

// Stop ends the active recording for a room, stopping every running egress.
func (s *Service) Stop(ctx context.Context, livekitRoom string) (Session, error) {
	session, err := s.repo.ActiveSessionByRoom(ctx, livekitRoom)
	if err != nil {
		return Session{}, err
	}

	files, err := s.repo.FilesBySession(ctx, session.ID)
	if err != nil {
		return Session{}, err
	}
	for _, f := range files {
		if f.Status != FileStarting && f.Status != FileActive {
			continue
		}
		if err := s.lk.StopEgress(ctx, f.EgressID); err != nil {
			// Egress may have already ended (e.g. room emptied) — log, continue.
			s.log.Warn("stop egress", "err", err, "egress", f.EgressID)
		}
	}

	if err := s.repo.CompleteSession(ctx, session.ID, SessionCompleted, ""); err != nil {
		return Session{}, fmt.Errorf("complete session: %w", err)
	}
	return s.sessionWithFiles(ctx, session.ID)
}

// OnRoomFinished closes any active recording session for a room that ended.
// LiveKit stops the egresses automatically when the room closes.
func (s *Service) OnRoomFinished(ctx context.Context, livekitRoom string) {
	session, err := s.repo.ActiveSessionByRoom(ctx, livekitRoom)
	if errors.Is(err, ErrNotFound) {
		return
	}
	if err != nil {
		s.log.Error("lookup active session", "err", err, "room", livekitRoom)
		return
	}
	if err := s.repo.CompleteSession(ctx, session.ID, SessionCompleted, ""); err != nil {
		s.log.Error("complete session on room finish", "err", err, "session", session.ID)
	}
}

// HandleEgressInfo applies a LiveKit egress webhook to the matching file row.
func (s *Service) HandleEgressInfo(ctx context.Context, info *livekit.EgressInfo) {
	if info == nil || info.GetEgressId() == "" {
		return
	}
	if err := s.repo.ApplyEgressUpdate(ctx, info.GetEgressId(), egressInfoToUpdate(info)); err != nil {
		s.log.Error("apply egress update", "err", err, "egress", info.GetEgressId())
	}
}

// egressInfoToUpdate maps a LiveKit EgressInfo to the file-row patch it implies.
// It is shared by the webhook handler and the reconciliation backstop.
//
// Size and duration are clamped to >=0: LiveKit egress has been observed to
// report a negative Duration in some egress_ended races (≈ a clock skew on
// the egress side computing ended_at − started_at). A negative value isn't
// meaningful here and writing it would only confuse the UI later.
func egressInfoToUpdate(info *livekit.EgressInfo) EgressUpdate {
	update := EgressUpdate{Status: mapEgressStatus(info.GetStatus())}
	if results := info.GetFileResults(); len(results) > 0 {
		r := results[0]
		update.S3Key = r.GetFilename()
		if size := r.GetSize(); size > 0 {
			update.SizeBytes = size
		}
		// LiveKit egress reports Duration reliably for audio direct egress but
		// can leave it 0 for video egress. Fall back to ended_at − started_at
		// when the explicit field is empty, so downstream code (notably the
		// offline-render filter graph) has a real interval for every track.
		if dur := r.GetDuration() / int64(time.Millisecond); dur > 0 {
			update.DurationMS = dur
		} else if r.GetStartedAt() > 0 && r.GetEndedAt() > 0 {
			derived := (r.GetEndedAt() - r.GetStartedAt()) / int64(time.Millisecond)
			if derived > 0 {
				update.DurationMS = derived
			}
		}
		if r.GetStartedAt() > 0 {
			t := time.Unix(0, r.GetStartedAt())
			update.StartedAt = &t
		}
		if r.GetEndedAt() > 0 {
			t := time.Unix(0, r.GetEndedAt())
			update.EndedAt = &t
		}
	}
	return update
}

// ReconcileStaleFiles re-checks recording files stuck in a non-terminal status
// against LiveKit and applies their true egress state. It is the backstop for
// egress_updated / egress_ended webhooks missed while the server was down — the
// recording itself finished, but the file row never learned it.
func (s *Service) ReconcileStaleFiles(ctx context.Context, minAge time.Duration) {
	files, err := s.repo.UnfinishedFilesBefore(ctx, time.Now().Add(-minAge))
	if err != nil {
		s.log.Error("reconcile: list unfinished files", "err", err)
		return
	}
	var tasks sync.WaitGroup
	defer tasks.Wait()
	gate := make(chan struct{}, 3)
	for _, f := range files {
		select {
		case <-ctx.Done():
			return
		case gate <- struct{}{}:
		}
		tasks.Go(func() {
			defer func() { <-gate }()
			budget, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			s.reconcileFile(budget, f)
		})
	}
}

// reconcileFile patches one file row from LiveKit's authoritative egress state.
// An egress LiveKit no longer knows is marked failed so it is not retried.
func (s *Service) reconcileFile(ctx context.Context, f File) {
	info, err := s.lk.GetEgress(ctx, f.EgressID)
	if err != nil {
		s.log.Warn("reconcile: query egress", "err", err, "egress", f.EgressID)
		return
	}
	if info == nil {
		if err := s.repo.ApplyEgressUpdate(ctx, f.EgressID, EgressUpdate{Status: FileFailed}); err != nil {
			s.log.Error("reconcile: fail unknown egress", "err", err, "egress", f.EgressID)
			return
		}
		s.log.Info("reconcile: egress unknown to livekit, marked failed", "egress", f.EgressID, "file", f.ID)
		return
	}
	update := egressInfoToUpdate(info)
	if update.Status == f.Status {
		return
	}
	if err := s.repo.ApplyEgressUpdate(ctx, f.EgressID, update); err != nil {
		s.log.Error("reconcile: apply egress update", "err", err, "egress", f.EgressID)
		return
	}
	s.log.Info("reconcile: recovered missed egress webhook", "egress", f.EgressID, "from", f.Status, "to", update.Status)
}

// SessionsByRoom lists every recording session for a room with its files loaded.
func (s *Service) SessionsByRoom(ctx context.Context, roomID uuid.UUID) ([]Session, error) {
	sessions, err := s.repo.SessionsByRoom(ctx, roomID)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		files, err := s.repo.FilesBySession(ctx, sessions[i].ID)
		if err != nil {
			return nil, err
		}
		sessions[i].Files = files
	}
	return sessions, nil
}

// SessionsByRoomSession lists the recording sessions of one meeting session,
// each with its files loaded.
func (s *Service) SessionsByRoomSession(ctx context.Context, roomSessionID uuid.UUID) ([]Session, error) {
	sessions, err := s.repo.SessionsByRoomSession(ctx, roomSessionID)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		files, err := s.repo.FilesBySession(ctx, sessions[i].ID)
		if err != nil {
			return nil, err
		}
		sessions[i].Files = files
	}
	return sessions, nil
}

// DeleteByRoomSession purges every recording produced by one meeting session:
// each recording session's objects are removed from storage, then its rows are
// deleted (the file rows cascade). Storage removal is best-effort — the meeting
// is being deleted whole, so a failed object delete is logged and the database
// rows are still dropped rather than kept as an unreachable orphan.
func (s *Service) DeleteByRoomSession(ctx context.Context, roomSessionID uuid.UUID) error {
	sessions, err := s.repo.SessionsByRoomSession(ctx, roomSessionID)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		files, err := s.repo.FilesBySession(ctx, sess.ID)
		if err != nil {
			return err
		}
		for _, f := range files {
			if s.store == nil || f.S3Key == "" {
				continue
			}
			if err := s.store.Delete(ctx, f.S3Key); err != nil {
				s.log.Warn("purge recording object", "err", err,
					"key", f.S3Key, "file", f.ID)
			}
		}
		if err := s.repo.DeleteSession(ctx, sess.ID); err != nil {
			return err
		}
	}
	return nil
}

// ActiveSession returns the running recording session for a room, or ErrNotFound.
func (s *Service) ActiveSession(ctx context.Context, livekitRoom string) (Session, error) {
	return s.repo.ActiveSessionByRoom(ctx, livekitRoom)
}

// FileByID returns a single recording file (used to presign a download URL).
func (s *Service) FileByID(ctx context.Context, id uuid.UUID) (File, error) {
	return s.repo.FileByID(ctx, id)
}

// SessionByID returns a recording session by id. It is used to resolve a
// file's owning room for cross-tenant authorization checks.
func (s *Service) SessionByID(ctx context.Context, id uuid.UUID) (Session, error) {
	return s.repo.SessionByID(ctx, id)
}

// objectPrefix builds the S3 key prefix for one recording session, rooted at
// the configured S3 prefix — e.g. "record/<room>/<session>".
func (s *Service) objectPrefix(room, sessionID string) string {
	base := strings.Trim(s.s3.Prefix, "/")
	seg := room + "/" + sessionID
	if base == "" {
		return seg
	}
	return base + "/" + seg
}

func (s *Service) sessionWithFiles(ctx context.Context, id uuid.UUID) (Session, error) {
	session, err := s.repo.SessionByID(ctx, id)
	if err != nil {
		return Session{}, err
	}
	files, err := s.repo.FilesBySession(ctx, id)
	if err != nil {
		return Session{}, err
	}
	session.Files = files
	return session, nil
}

func mapEgressStatus(st livekit.EgressStatus) FileStatus {
	switch st {
	case livekit.EgressStatus_EGRESS_STARTING:
		return FileStarting
	case livekit.EgressStatus_EGRESS_COMPLETE:
		return FileComplete
	case livekit.EgressStatus_EGRESS_ABORTED:
		return FileAborted
	case livekit.EgressStatus_EGRESS_FAILED, livekit.EgressStatus_EGRESS_LIMIT_REACHED:
		return FileFailed
	default: // EGRESS_ACTIVE, EGRESS_ENDING
		return FileActive
	}
}
