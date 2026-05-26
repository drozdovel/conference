package composite

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/storage"
	"github.com/google/uuid"
)

const (
	// processingLease decides when a 'processing' job is considered
	// abandoned and may be re-claimed by another worker. Heartbeat ticks
	// well under this so an actively-running job's lease stays fresh.
	processingLease     = 3 * time.Minute
	processingHeartbeat = 30 * time.Second
	workerIdleInterval  = 5 * time.Second
	// captureReadyTimeout bounds how long the worker waits for per-track
	// egresses to finalize and upload before giving up on a job. Hit only
	// when egress webhooks never deliver a terminal status — the typical
	// path finishes inside seconds.
	captureReadyTimeout  = 10 * time.Minute
	captureReadyInterval = 5 * time.Second

	// progressWatchdogStaleAfter is how long the output file may go without
	// growing before the watchdog kills the in-flight ffmpeg. Long enough
	// that a slow encoder on a big input still finishes, short enough that
	// a truly stuck process (deadlocked filter graph, broken input) doesn't
	// sit in 'processing' forever. There is no overall jobTimeout — a job
	// is allowed to take as long as it needs as long as it makes progress.
	progressWatchdogStaleAfter = 10 * time.Minute
	progressWatchdogInterval   = 30 * time.Second
)

// Service runs the offline composite renders: claims jobs, gathers the
// per-track captures the meeting produced and emits one audio mix +/- one
// video composite per meeting. It is inert when no S3 backend or ffmpeg
// binary is configured.
type Service struct {
	repo          *Repository
	recordings    *recording.Repository
	s3            *storage.S3
	s3Prefix      string
	ffmpeg        string
	ffmpegThreads int
	keepCaptures  bool
	log           *slog.Logger
}

// NewService builds a composite Service. ffmpegPath may be empty (the service
// then reports Enabled() false and the worker exits early); s3 may be nil for
// the same reason. ffmpegThreads caps how many threads each render uses
// (0 = ffmpeg default = saturate the box). keepCaptures retains the per-track
// raw video files in S3 after a successful video render — false by default,
// since they have done their job once the composite_video file lands.
func NewService(repo *Repository, recordings *recording.Repository, s3 *storage.S3, s3Prefix, ffmpegPath string, ffmpegThreads int, keepCaptures bool, log *slog.Logger) *Service {
	return &Service{
		repo: repo, recordings: recordings,
		s3: s3, s3Prefix: s3Prefix,
		ffmpeg: ffmpegPath, ffmpegThreads: ffmpegThreads,
		keepCaptures: keepCaptures,
		log:          log,
	}
}

// Enabled reports whether the worker can run: object storage plus an ffmpeg
// binary on PATH.
func (s *Service) Enabled() bool { return s.s3 != nil && s.ffmpeg != "" }

// EnqueueRender adds a render job to the queue. A no-op when the service is
// not configured — callers from webhook handlers should always invoke it and
// let the gate live here. Webhooks enqueue both kinds (audio + video) for one
// meeting; the audio job runs first and unblocks transcription, the video job
// catches up later.
func (s *Service) EnqueueRender(ctx context.Context, roomSessionID uuid.UUID, kind Kind) error {
	if !s.Enabled() {
		return nil
	}
	if _, err := s.repo.Enqueue(ctx, roomSessionID, kind); err != nil {
		return err
	}
	return nil
}

// EnqueueAll enqueues every render kind for a finished meeting. Called from
// the room-finished webhook so both the fast audio composite and the slow
// video composite are queued at once.
func (s *Service) EnqueueAll(ctx context.Context, roomSessionID uuid.UUID) error {
	if !s.Enabled() {
		return nil
	}
	for _, k := range AllKinds {
		if err := s.EnqueueRender(ctx, roomSessionID, k); err != nil {
			return fmt.Errorf("enqueue %s: %w", k, err)
		}
	}
	return nil
}

// ByRoomSession returns every render job for a meeting (audio + video).
// Used by the API to surface 'processing' state to the host UI.
func (s *Service) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) ([]Job, error) {
	return s.repo.ByRoomSession(ctx, roomSessionID)
}

// AudioPending reports whether the audio composite for a meeting is queued
// or still running. Transcription's composite mode uses it to wait for the
// composite.mp3 to land before transcribing.
func (s *Service) AudioPending(ctx context.Context, roomSessionID uuid.UUID) (bool, error) {
	job, err := s.repo.ByRoomSessionKind(ctx, roomSessionID, KindAudio)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return job.Status == StatusPending || job.Status == StatusProcessing, nil
}

// VideoPending reports whether the video composite for a meeting is queued
// or still running. Kept for the host UI so it can show "video still
// processing" without conflating the two pipelines.
func (s *Service) VideoPending(ctx context.Context, roomSessionID uuid.UUID) (bool, error) {
	job, err := s.repo.ByRoomSessionKind(ctx, roomSessionID, KindVideo)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return job.Status == StatusPending || job.Status == StatusProcessing, nil
}

// RunWorker claims and processes queued render jobs until ctx is cancelled.
// Multiple workers — on the same host or across hosts — can run this loop
// safely: ClaimNext uses FOR UPDATE SKIP LOCKED and processing jobs are
// leased through updated_at. Audio jobs are ordered ahead of video at the
// same timestamp so the fast path never starves behind a slow video render.
func (s *Service) RunWorker(ctx context.Context) {
	if !s.Enabled() {
		s.log.Info("composite worker disabled — set FFMPEG_PATH and S3 to enable")
		return
	}
	for {
		worked, err := s.processNext(ctx)
		if err != nil {
			s.log.Error("composite worker", "err", err)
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
	job, err := s.repo.ClaimNext(ctx, staleBefore)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	// No overall jobTimeout — a job is allowed to take as long as it needs
	// while it makes progress. The progress watchdog inside the ffmpeg step
	// kills a truly stuck process (no output growth for ten minutes) without
	// blowing up a long-but-honest render.
	jobCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopHeartbeat := s.startHeartbeat(jobCtx, job.ID)
	err = s.run(jobCtx, job)
	stopHeartbeat()
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), job.ID, StatusFailed, truncate(err.Error(), 500))
		s.log.Error("composite job failed",
			"err", err, "roomSession", job.RoomSessionID, "kind", job.Kind)
	}
	return true, nil
}

// run dispatches a claimed job to the per-kind render pipeline.
func (s *Service) run(ctx context.Context, job Job) error {
	switch job.Kind {
	case KindAudio:
		return s.runAudio(ctx, job)
	case KindVideo:
		return s.runVideo(ctx, job)
	default:
		return fmt.Errorf("unknown composite kind %q", job.Kind)
	}
}

// publishStage publishes the worker's current step to the host UI. Errors
// are logged, not surfaced — stage publishing is a progress signal, not a
// correctness signal; failing to update it must not fail the render.
func (s *Service) publishStage(ctx context.Context, jobID uuid.UUID, stage Stage, message string, progress int) {
	if err := s.repo.SetStage(ctx, jobID, stage, message, progress); err != nil {
		s.log.Warn("composite stage update", "err", err, "job", jobID, "stage", stage)
	}
}

// startHeartbeat keeps a job's lease fresh while it processes. Returns a stop
// function to call once the job is done.
func (s *Service) startHeartbeat(ctx context.Context, jobID uuid.UUID) func() {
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
				if err := s.repo.TouchProcessing(context.Background(), jobID); err != nil {
					s.log.Warn("composite heartbeat", "err", err, "job", jobID)
				}
			}
		}
	}()
	return func() { close(done) }
}

// compositeKey is where the rendered artifact lands in S3. The path matches
// what the live composite path used to write, so transcription's composite
// mode and the signed-URL endpoint see no difference between live and
// offline outputs. ext picks between "mp4" (video) and "mp3" (audio).
func (s *Service) compositeKey(room, recordingSessionID, filename string) string {
	base := strings.Trim(s.s3Prefix, "/")
	seg := room + "/" + recordingSessionID + "/" + filename
	if base == "" {
		return seg
	}
	return base + "/" + seg
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
