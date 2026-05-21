package transcription

import (
	"context"
	"errors"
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
	// Worker lease: processing jobs whose updated_at is older than this are
	// considered abandoned and can be claimed by another API replica.
	processingLease     = 3 * time.Minute
	processingHeartbeat = time.Minute
	workerIdleInterval  = 5 * time.Second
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
	keepAudio    bool
	log          *slog.Logger
}

// NewService builds a transcription Service. It is inert (Enabled reports
// false) unless both a storage backend and a transcription provider are
// configured. keepAudio retains the per-participant audio after transcription
// instead of purging it.
func NewService(repo *Repository, recordings *recording.Repository, participants Participants, s3 *storage.S3, client *Client, keepAudio bool, log *slog.Logger) *Service {
	return &Service{
		repo:         repo,
		recordings:   recordings,
		participants: participants,
		s3:           s3,
		client:       client,
		keepAudio:    keepAudio,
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

// TranscribeRoomSession enqueues transcription for a finished meeting. It is a
// no-op when transcription is not configured; configured jobs are claimed by
// RunWorker from any API replica through PostgreSQL row locking.
func (s *Service) TranscribeRoomSession(ctx context.Context, roomSessionID uuid.UUID) error {
	if !s.Enabled() {
		return nil
	}
	if _, err := s.repo.Enqueue(ctx, roomSessionID, s.client.Model()); err != nil {
		return err
	}
	return nil
}

// RunWorker claims and processes queued transcription jobs until ctx is
// cancelled. Multiple API replicas can run this loop safely: ClaimNext uses
// FOR UPDATE SKIP LOCKED and processing jobs are leased through updated_at.
func (s *Service) RunWorker(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	for {
		worked, err := s.processNext(ctx)
		if err != nil {
			s.log.Error("transcription worker", "err", err)
		}
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(workerIdleInterval):
		}
	}
}

func (s *Service) processNext(ctx context.Context) (bool, error) {
	staleBefore := time.Now().Add(-processingLease)
	transcript, err := s.repo.ClaimNext(ctx, staleBefore)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	jobCtx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()
	stopHeartbeat := s.startHeartbeat(jobCtx, transcript.ID)
	err = s.run(jobCtx, transcript)
	stopHeartbeat()
	if err != nil {
		s.log.Error("transcription job failed", "err", err, "roomSession", transcript.RoomSessionID)
	}
	return true, nil
}

func (s *Service) startHeartbeat(ctx context.Context, transcriptID uuid.UUID) func() {
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(processingHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				if err := s.repo.TouchProcessing(context.Background(), transcriptID); err != nil {
					s.log.Warn("transcription heartbeat failed", "err", err, "transcript", transcriptID)
				}
			}
		}
	}()
	return func() { close(done) }
}

func (s *Service) run(ctx context.Context, transcript Transcript) error {
	files, err := s.waitForAudio(ctx, transcript.RoomSessionID)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}
	if len(files) == 0 {
		s.log.Info("transcription skipped — no participant audio",
			"roomSession", transcript.RoomSessionID)
		if err := s.repo.SetStatus(ctx, transcript.ID, StatusComplete, ""); err != nil {
			return fmt.Errorf("finalize empty transcript: %w", err)
		}
		return nil
	}

	names := s.participantNames(ctx, transcript.RoomSessionID)
	segments, transcribed, err := s.transcribeFiles(ctx, files, names)
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, truncate(err.Error(), 500))
		return err
	}
	if err := s.repo.ReplaceSegments(ctx, transcript.ID, segments); err != nil {
		_ = s.repo.SetStatus(context.Background(), transcript.ID, StatusFailed, "could not store transcript")
		return fmt.Errorf("store segments: %w", err)
	}
	if err := s.repo.SetStatus(ctx, transcript.ID, StatusComplete, ""); err != nil {
		return fmt.Errorf("finalize transcript: %w", err)
	}
	s.log.Info("transcription complete", "roomSession", transcript.RoomSessionID,
		"files", len(files), "segments", len(segments))

	// Per-participant audio exists only as transcription input, so it is
	// normally purged here to keep storage bounded — the composite video is
	// always kept. keepAudio retains it instead, for debugging the pipeline.
	if !s.keepAudio {
		s.purgeParticipantAudio(ctx, transcribed)
	} else {
		s.log.Info("per-participant audio retained (keepAudio)",
			"roomSession", transcript.RoomSessionID, "files", len(transcribed))
	}
	return nil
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
// every utterance onto one meeting timeline. It also returns the files that
// transcribed without error, so their now-redundant audio can be purged.
func (s *Service) transcribeFiles(ctx context.Context, files []recording.File, names map[string]string) ([]Segment, []recording.File, error) {
	origin := earliestStart(files)

	var (
		mu          sync.Mutex
		segments    []Segment
		transcribed []recording.File
		firstErr    error
		wg          sync.WaitGroup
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
			transcribed = append(transcribed, f)
		}(f)
	}
	wg.Wait()

	// Surface an error only when nothing could be transcribed; a partial
	// result (some participants succeeded) is still worth keeping.
	if len(segments) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	sort.SliceStable(segments, func(i, j int) bool {
		if segments[i].StartMS != segments[j].StartMS {
			return segments[i].StartMS < segments[j].StartMS
		}
		return segments[i].EndMS < segments[j].EndMS
	})
	return segments, transcribed, nil
}

func (s *Service) transcribeFile(ctx context.Context, f recording.File, origin time.Time, names map[string]string) ([]Segment, error) {
	audio, err := s.s3.Download(ctx, f.S3Key)
	if err != nil {
		return nil, fmt.Errorf("download audio: %w", err)
	}

	// Per-participant tracks are mostly silence; strip it so Whisper does not
	// abandon a 30-second decoding window on its silent lead-in (see audio.go).
	filename := audioFilename(f.S3Key)
	var regions []speechRegion
	trimmed, trimRegions, err := stripSilence(ctx, audio)
	switch {
	case errors.Is(err, errNoSpeech):
		s.log.Info("transcription skipped — file has no speech",
			"identity", f.ParticipantIdentity, "key", f.S3Key)
		return nil, nil
	case err != nil:
		s.log.Warn("silence strip failed; transcribing original audio",
			"err", err, "identity", f.ParticipantIdentity, "key", f.S3Key)
	default:
		audio, regions, filename = trimmed, trimRegions, wavFilename(filename)
	}

	result, err := s.client.Transcribe(ctx, filename, audio)
	if err != nil {
		return nil, err
	}
	if result.Dropped > 0 {
		s.log.Info("dropped hallucinated transcription segments",
			"dropped", result.Dropped,
			"identity", f.ParticipantIdentity, "key", f.S3Key)
	}
	return buildSegments(result, regions, f, origin, names), nil
}

// purgeParticipantAudio drops the per-participant audio of files that were
// transcribed: it served only as transcription input, and keeping it would
// grow S3 storage without bound. The S3 object is removed first so a partial
// failure leaves a findable row rather than an orphaned object; the kind guard
// on DeleteParticipantAudioFile keeps the composite video safe. Best-effort —
// the transcript is already stored, so a failed cleanup is logged, not surfaced.
func (s *Service) purgeParticipantAudio(ctx context.Context, files []recording.File) {
	for _, f := range files {
		if f.S3Key != "" {
			if err := s.s3.Delete(ctx, f.S3Key); err != nil {
				s.log.Warn("purge transcribed audio: storage delete failed",
					"err", err, "key", f.S3Key, "file", f.ID)
				continue
			}
		}
		if err := s.recordings.DeleteParticipantAudioFile(ctx, f.ID); err != nil {
			s.log.Warn("purge transcribed audio: row delete failed",
				"err", err, "file", f.ID)
		}
	}
}

// buildSegments places a provider result onto the meeting timeline: each
// utterance's timestamps are mapped from the silence-stripped clock back onto
// the original recording, then shifted by the file's offset from the earliest
// egress so every speaker shares one clock.
func buildSegments(result Result, regions []speechRegion, f recording.File, origin time.Time, names map[string]string) []Segment {
	offsetMS := fileStart(f).Sub(origin).Milliseconds()
	if offsetMS < 0 {
		offsetMS = 0
	}

	name := resolveName(names, f)
	out := make([]Segment, 0, len(result.Utterances))
	for _, u := range result.Utterances {
		start := remapTime(regions, u.Start)
		end := remapTime(regions, u.End)
		if end < start {
			end = start
		}
		out = append(out, Segment{
			ParticipantIdentity: f.ParticipantIdentity,
			ParticipantName:     name,
			StartMS:             offsetMS + clampMS(start),
			EndMS:               offsetMS + clampMS(end),
			Text:                u.Text,
		})
	}
	return out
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
