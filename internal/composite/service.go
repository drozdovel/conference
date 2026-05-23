package composite

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/storage"
	"github.com/google/uuid"
)

const (
	// jobTimeout is the overall budget for one render job — generous enough
	// for a long meeting on a slow worker, but bounded so a stuck ffmpeg run
	// doesn't sit in 'processing' forever.
	jobTimeout = 30 * time.Minute
	// processingLease decides when a 'processing' job is considered
	// abandoned and may be re-claimed by another worker.
	processingLease     = 3 * time.Minute
	processingHeartbeat = time.Minute
	workerIdleInterval  = 5 * time.Second
	// captureReadyTimeout bounds how long the worker waits for per-track
	// egresses to finalize and upload before giving up on a job.
	captureReadyTimeout  = 10 * time.Minute
	captureReadyInterval = 5 * time.Second
)

// Service runs the offline composite render: claims jobs, gathers the
// per-track captures the meeting produced and emits one composite MP4. It is
// inert when no S3 backend or ffmpeg binary is configured.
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
// raw files in S3 after a successful render — false by default, since they
// have done their job once the composite_video file lands.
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
// let the gate live here.
func (s *Service) EnqueueRender(ctx context.Context, roomSessionID uuid.UUID) error {
	if !s.Enabled() {
		return nil
	}
	if _, err := s.repo.Enqueue(ctx, roomSessionID); err != nil {
		return err
	}
	return nil
}

// ByRoomSession returns the render job for a meeting, or ErrNotFound. Used by
// the API to surface 'processing' state to the host UI.
func (s *Service) ByRoomSession(ctx context.Context, roomSessionID uuid.UUID) (Job, error) {
	return s.repo.ByRoomSession(ctx, roomSessionID)
}

// IsPending reports whether an offline composite render is queued or running
// for a meeting. Transcription's composite mode wires this in so it waits
// for the offline render to finish before giving up — recording_files alone
// no longer signals "in progress" since the composite row is only inserted
// once ffmpeg succeeds.
func (s *Service) IsPending(ctx context.Context, roomSessionID uuid.UUID) (bool, error) {
	job, err := s.repo.ByRoomSession(ctx, roomSessionID)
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
// leased through updated_at. Workers on the live host (M1) and the recording
// host (M2) share one queue and pull whichever job is up next.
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

	jobCtx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()
	stopHeartbeat := s.startHeartbeat(jobCtx, job.ID)
	err = s.run(jobCtx, job)
	stopHeartbeat()
	if err != nil {
		_ = s.repo.SetStatus(context.Background(), job.ID, StatusFailed, truncate(err.Error(), 500))
		s.log.Error("composite job failed", "err", err, "roomSession", job.RoomSessionID)
	}
	return true, nil
}

// startHeartbeat keeps a job's lease fresh while it processes. Returns a stop
// function to call once the job is done — same shape as transcription's.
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

// compositeKey is where the rendered MP4 lands in S3. The path matches what
// the live composite path used to write, so transcription's composite mode
// and the signed-URL endpoint see no difference between live and offline
// outputs.
func (s *Service) compositeKey(room, recordingSessionID string) string {
	base := strings.Trim(s.s3Prefix, "/")
	seg := room + "/" + recordingSessionID + "/composite.mp4"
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
