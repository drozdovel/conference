package recording

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/botassist/conference/internal/config"
	lk "github.com/botassist/conference/internal/livekit"
	"github.com/botassist/conference/internal/storage"
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
)

// compositeEgressDelay is how long the composite-video egress waits after a
// recording starts, so the lightweight per-participant audio egresses claim
// the egress worker first. See scheduleCompositeEgress.
const compositeEgressDelay = 10 * time.Second

// Service orchestrates recording: it starts the composite-video and
// per-participant-audio egresses, tracks their files and reacts to LiveKit
// webhooks.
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

// Start begins recording a live room: one composite MP4 plus one audio file per
// participant currently publishing audio. The LiveKit room name is the slug.
// roomSessionID ties the recording to the meeting session it belongs to.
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

	prefix := s.objectPrefix(livekitRoom, session.ID.String())

	// Per-participant audio FIRST. These TrackEgresses feed transcription and
	// must start capturing the instant recording begins — so they go before
	// the composite egress below, whose browser-backed startup can take many
	// seconds. Gating them behind it loses the opening speech of whoever is
	// already in the room. Best-effort: a failure here must not abort the
	// session; tracks published later are picked up by OnAudioTrackPublished.
	participants, err := s.lk.ListParticipants(ctx, livekitRoom)
	if err != nil {
		s.log.Warn("list participants for audio egress", "err", err, "room", livekitRoom)
	}
	for _, p := range participants {
		for _, track := range p.GetTracks() {
			if track.GetType() != livekit.TrackType_AUDIO {
				continue
			}
			s.startAudioEgress(ctx, session.ID, prefix, livekitRoom,
				p.GetIdentity(), p.GetName(), track.GetSid())
		}
	}

	// Composite video egress is deferred. Its browser-based startup pins the
	// egress worker for ~15s, and a per-participant audio TrackEgress requested
	// in that window stalls behind it — silently dropping the opening speech of
	// whoever is already talking. Deferring it lets the lightweight audio
	// egresses (started above and by OnAudioTrackPublished) come up first; the
	// composite then misses only its first few seconds of video.
	s.scheduleCompositeEgress(prefix, livekitRoom, session.ID)

	return s.sessionWithFiles(ctx, session.ID)
}

// scheduleCompositeEgress starts the room's composite-video egress after
// compositeEgressDelay — see Start for why it must not race the audio
// egresses. It runs in the background and is best-effort: a composite failure
// is logged, never fatal, since the per-participant audio (and the transcript
// it feeds) is the part that matters.
func (s *Service) scheduleCompositeEgress(prefix, livekitRoom string, sessionID uuid.UUID) {
	go func() {
		time.Sleep(compositeEgressDelay)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Skip if the recording was already stopped — e.g. a meeting shorter
		// than the delay.
		session, err := s.repo.SessionByID(ctx, sessionID)
		if err != nil || session.Status != SessionActive {
			return
		}

		compositeKey := prefix + "/composite.mp4"
		egressID, err := s.lk.StartCompositeEgress(ctx, livekitRoom, compositeKey, s.s3)
		if err != nil {
			s.log.Error("start composite egress", "err", err, "session", sessionID)
			return
		}
		if _, err := s.repo.InsertFile(ctx, File{
			SessionID: sessionID,
			EgressID:  egressID,
			Kind:      KindCompositeVideo,
			S3Key:     compositeKey,
		}); err != nil {
			s.log.Error("insert composite file", "err", err, "session", sessionID)
		}
	}()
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

// OnAudioTrackPublished is called from the webhook handler when a participant
// publishes an audio track. If the room is being recorded, the new track gets
// its own audio egress so late joiners are captured too.
func (s *Service) OnAudioTrackPublished(ctx context.Context, livekitRoom, identity, name, trackSID string) {
	session, err := s.repo.ActiveSessionByRoom(ctx, livekitRoom)
	if errors.Is(err, ErrNotFound) {
		return
	}
	if err != nil {
		s.log.Error("lookup active session", "err", err, "room", livekitRoom)
		return
	}

	active, err := s.repo.ActiveTrackEgressTracks(ctx, session.ID)
	if err != nil {
		s.log.Error("lookup active tracks", "err", err, "session", session.ID)
		return
	}
	if active[trackSID] {
		return // already recording this track
	}

	prefix := s.objectPrefix(livekitRoom, session.ID.String())
	s.startAudioEgress(ctx, session.ID, prefix, livekitRoom, identity, name, trackSID)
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
func egressInfoToUpdate(info *livekit.EgressInfo) EgressUpdate {
	update := EgressUpdate{Status: mapEgressStatus(info.GetStatus())}
	if results := info.GetFileResults(); len(results) > 0 {
		r := results[0]
		update.S3Key = r.GetFilename()
		update.SizeBytes = r.GetSize()
		update.DurationMS = r.GetDuration() / int64(time.Millisecond) // ns -> ms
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
	for _, f := range files {
		s.reconcileFile(ctx, f)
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

func (s *Service) startAudioEgress(ctx context.Context, sessionID uuid.UUID, prefix, livekitRoom, identity, name, trackSID string) {
	// The track SID is part of the key so a participant who republishes audio
	// (a reconnect, a mic toggle) gets a distinct file instead of overwriting
	// the earlier one — which would silently drop their opening speech.
	key := fmt.Sprintf("%s/audio-%s-%s.ogg", prefix,
		sanitizeSegment(identity), sanitizeSegment(trackSID))
	egressID, err := s.lk.StartAudioTrackEgress(ctx, livekitRoom, trackSID, key, s.s3)
	if err != nil {
		s.log.Error("start audio egress", "err", err, "track", trackSID, "identity", identity)
		return
	}
	if _, err := s.repo.InsertFile(ctx, File{
		SessionID:           sessionID,
		EgressID:            egressID,
		Kind:                KindParticipantAudio,
		ParticipantIdentity: identity,
		ParticipantName:     name,
		TrackSID:            trackSID,
		S3Key:               key,
	}); err != nil {
		if IsUniqueViolation(err) {
			if stopErr := s.lk.StopEgress(ctx, egressID); stopErr != nil {
				s.log.Warn("stop duplicate audio egress", "err", stopErr, "egress", egressID, "track", trackSID)
			}
			return
		}
		s.log.Error("insert audio file", "err", err, "session", sessionID)
	}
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

// sanitizeSegment keeps a participant identity safe to embed in an S3 key.
func sanitizeSegment(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "participant"
	}
	return out
}
