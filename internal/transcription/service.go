package transcription

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/storage"
	"github.com/google/uuid"
)

const (
	// How long to wait for participant-audio egresses to finish uploading
	// before transcribing whatever is ready.
	filesReadyTimeout  = 3 * time.Minute
	filesReadyInterval = 4 * time.Second
	// Overall budget for one transcription job.
	jobTimeout = 30 * time.Minute
)

// Participants resolves a meeting's participant identities to the display names
// the backend issued. session.Service satisfies it; transcription depends only
// on this narrow interface to avoid importing the session package.
type Participants interface {
	ParticipantNames(ctx context.Context, roomSessionID uuid.UUID) (map[string]string, error)
}

// Service orchestrates post-meeting transcription: it waits for per-participant
// audio recordings, transcribes them in parallel through the provider and
// merges the result into a single speaker-attributed timeline.
type Service struct {
	repo         *Repository
	recordings   *recording.Repository
	participants Participants
	s3           *storage.S3
	client       *Client
	log          *slog.Logger
}

// NewService builds a transcription Service. It is inert (Enabled reports
// false) unless both a storage backend and a transcription provider are
// configured.
func NewService(repo *Repository, recordings *recording.Repository, participants Participants, s3 *storage.S3, client *Client, log *slog.Logger) *Service {
	return &Service{
		repo:         repo,
		recordings:   recordings,
		participants: participants,
		s3:           s3,
		client:       client,
		log:          log,
	}
}

// Enabled reports whether transcription can run.
func (s *Service) Enabled() bool {
	return s.client != nil && s.s3 != nil
}

// ByRoomSession returns a meeting session's transcript, or ErrNotFound.
func (s *Service) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) (Transcript, error) {
	return s.repo.ByRoomSession(ctx, roomSessionID)
}

// TranscribeRoomSession kicks off transcription for a finished meeting in the
// background. It is a no-op when transcription is not configured.
func (s *Service) TranscribeRoomSession(roomSessionID uuid.UUID) {
	if !s.Enabled() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
		defer cancel()
		if err := s.run(ctx, roomSessionID); err != nil {
			s.log.Error("transcription job failed", "err", err, "roomSession", roomSessionID)
		}
	}()
}

func (s *Service) run(ctx context.Context, roomSessionID uuid.UUID) error {
	files, err := s.waitForAudio(ctx, roomSessionID)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		s.log.Info("transcription skipped — no participant audio",
			"roomSession", roomSessionID)
		return nil
	}

	transcript, err := s.repo.Upsert(ctx, roomSessionID, s.client.Model())
	if err != nil {
		return err
	}

	names := s.participantNames(ctx, roomSessionID)
	segments, err := s.transcribeFiles(ctx, files, names)
	if err != nil {
		_ = s.repo.SetStatus(ctx, transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}
	if err := s.repo.ReplaceSegments(ctx, transcript.ID, segments); err != nil {
		_ = s.repo.SetStatus(ctx, transcript.ID, StatusFailed, "could not store transcript")
		return fmt.Errorf("store segments: %w", err)
	}
	if err := s.repo.SetStatus(ctx, transcript.ID, StatusComplete, ""); err != nil {
		return fmt.Errorf("finalize transcript: %w", err)
	}
	s.log.Info("transcription complete", "roomSession", roomSessionID,
		"files", len(files), "segments", len(segments))

	s.cleanupAudio(ctx, files)
	return nil
}

// cleanupAudio discards the per-participant audio files now that the transcript
// is saved: they exist only as transcription input, while the composite video
// is kept as the meeting's recording. Failures are logged but never fail the
// job — the transcript itself is already persisted. When dropping the storage
// object fails the DB row is left in place so the two stay consistent and a
// later re-transcribe can retry.
func (s *Service) cleanupAudio(ctx context.Context, files []recording.File) {
	deleted := 0
	for _, f := range files {
		if err := s.s3.Delete(ctx, f.S3Key); err != nil {
			s.log.Warn("delete transcribed audio from storage",
				"err", err, "key", f.S3Key)
			continue
		}
		if err := s.recordings.DeleteParticipantAudioFile(ctx, f.ID); err != nil {
			s.log.Warn("delete transcribed audio record", "err", err, "file", f.ID)
			continue
		}
		deleted++
	}
	s.log.Info("transcribed audio cleaned up", "deleted", deleted, "total", len(files))
}

// waitForAudio collects a meeting's participant-audio files once their egresses
// have finished uploading, or once the wait budget runs out.
func (s *Service) waitForAudio(ctx context.Context, roomSessionID uuid.UUID) ([]recording.File, error) {
	deadline := time.Now().Add(filesReadyTimeout)
	for {
		sessions, err := s.recordings.SessionsByRoomSession(ctx, roomSessionID)
		if err != nil {
			return nil, fmt.Errorf("list recording sessions: %w", err)
		}

		var ready []recording.File
		pending := false
		for _, rs := range sessions {
			files, err := s.recordings.FilesBySession(ctx, rs.ID)
			if err != nil {
				return nil, fmt.Errorf("list recording files: %w", err)
			}
			for _, f := range files {
				if f.Kind != recording.KindParticipantAudio {
					continue
				}
				switch f.Status {
				case recording.FileComplete:
					if f.S3Key != "" {
						ready = append(ready, f)
					}
				case recording.FileStarting, recording.FileActive:
					pending = true
				}
			}
		}

		if !pending || time.Now().After(deadline) {
			return ready, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(filesReadyInterval):
		}
	}
}

// participantNames loads the meeting's identity → display name map. A lookup
// failure is not fatal: segments simply fall back to the name LiveKit reported
// on the audio file, so transcription still completes.
func (s *Service) participantNames(ctx context.Context, roomSessionID uuid.UUID) map[string]string {
	if s.participants == nil {
		return nil
	}
	names, err := s.participants.ParticipantNames(ctx, roomSessionID)
	if err != nil {
		s.log.Warn("resolve participant names", "err", err, "roomSession", roomSessionID)
		return nil
	}
	return names
}

// resolveName picks the display name for a participant's audio file: the name
// the backend recorded at join time wins, then whatever LiveKit reported on the
// file, and finally the raw identity so a speaker is never left blank.
func resolveName(names map[string]string, f recording.File) string {
	if n := names[f.ParticipantIdentity]; n != "" {
		return n
	}
	if f.ParticipantName != "" {
		return f.ParticipantName
	}
	return f.ParticipantIdentity
}

// transcribeFiles transcribes each participant's audio in parallel and merges
// every utterance onto one meeting timeline.
func (s *Service) transcribeFiles(ctx context.Context, files []recording.File, names map[string]string) ([]Segment, error) {
	origin := earliestStart(files)

	var (
		mu       sync.Mutex
		segments []Segment
		firstErr error
		wg       sync.WaitGroup
	)
	for _, f := range files {
		wg.Add(1)
		go func(f recording.File) {
			defer wg.Done()
			fileSegments, err := s.transcribeFile(ctx, f, origin, names)

			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				s.log.Error("transcribe participant audio", "err", err,
					"identity", f.ParticipantIdentity, "key", f.S3Key)
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			segments = append(segments, fileSegments...)
		}(f)
	}
	wg.Wait()

	// Surface an error only when nothing could be transcribed; a partial
	// result (some participants succeeded) is still worth keeping.
	if len(segments) == 0 && firstErr != nil {
		return nil, firstErr
	}
	sort.SliceStable(segments, func(i, j int) bool {
		if segments[i].StartMS != segments[j].StartMS {
			return segments[i].StartMS < segments[j].StartMS
		}
		return segments[i].EndMS < segments[j].EndMS
	})
	return segments, nil
}

func (s *Service) transcribeFile(ctx context.Context, f recording.File, origin time.Time, names map[string]string) ([]Segment, error) {
	audio, err := s.s3.Download(ctx, f.S3Key)
	if err != nil {
		return nil, fmt.Errorf("download audio: %w", err)
	}
	result, err := s.client.Transcribe(ctx, audioFilename(f.S3Key), audio)
	if err != nil {
		return nil, err
	}

	// Each file's clock is local to when its egress started; shift it onto
	// the shared meeting timeline rooted at the earliest egress.
	offsetMS := fileStart(f).Sub(origin).Milliseconds()
	if offsetMS < 0 {
		offsetMS = 0
	}

	name := resolveName(names, f)
	out := make([]Segment, 0, len(result.Utterances))
	for _, u := range result.Utterances {
		out = append(out, Segment{
			ParticipantIdentity: f.ParticipantIdentity,
			ParticipantName:     name,
			StartMS:             offsetMS + clampMS(u.Start),
			EndMS:               offsetMS + clampMS(u.End),
			Text:                u.Text,
		})
	}
	return out, nil
}

func earliestStart(files []recording.File) time.Time {
	origin := fileStart(files[0])
	for _, f := range files[1:] {
		if t := fileStart(f); t.Before(origin) {
			origin = t
		}
	}
	return origin
}

// fileStart is when a participant's audio egress began — the anchor for
// aligning that file's segments onto the shared meeting timeline.
func fileStart(f recording.File) time.Time {
	if f.StartedAt != nil {
		return *f.StartedAt
	}
	return f.CreatedAt
}

func audioFilename(s3Key string) string {
	if i := strings.LastIndexByte(s3Key, '/'); i >= 0 && i+1 < len(s3Key) {
		return s3Key[i+1:]
	}
	if s3Key == "" {
		return "audio.ogg"
	}
	return s3Key
}

func clampMS(seconds float64) int64 {
	if seconds <= 0 {
		return 0
	}
	return int64(seconds * 1000)
}
