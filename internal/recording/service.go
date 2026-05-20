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
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
)

// Service orchestrates recording: it starts the composite-video and
// per-participant-audio egresses, tracks their files and reacts to LiveKit
// webhooks.
type Service struct {
	repo *Repository
	lk   *lk.Client
	s3   config.S3Config
	log  *slog.Logger
}

// NewService builds a recording Service.
func NewService(repo *Repository, client *lk.Client, s3 config.S3Config, log *slog.Logger) *Service {
	return &Service{repo: repo, lk: client, s3: s3, log: log}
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

	compositeKey := prefix + "/composite.mp4"
	egressID, err := s.lk.StartCompositeEgress(ctx, livekitRoom, compositeKey, s.s3)
	if err != nil {
		_ = s.repo.CompleteSession(ctx, session.ID, SessionFailed, err.Error())
		return Session{}, fmt.Errorf("start composite recording: %w", err)
	}
	if _, err := s.repo.InsertFile(ctx, File{
		SessionID: session.ID,
		EgressID:  egressID,
		Kind:      KindCompositeVideo,
		S3Key:     compositeKey,
	}); err != nil {
		s.log.Error("insert composite file", "err", err, "session", session.ID)
	}

	// Per-participant audio: best-effort — a failure here must not abort the
	// session, the composite recording is already running.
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

	return s.sessionWithFiles(ctx, session.ID)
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

	if err := s.repo.ApplyEgressUpdate(ctx, info.GetEgressId(), update); err != nil {
		s.log.Error("apply egress update", "err", err, "egress", info.GetEgressId())
	}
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
	key := fmt.Sprintf("%s/audio-%s.ogg", prefix, sanitizeSegment(identity))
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
