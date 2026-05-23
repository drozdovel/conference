package composite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/google/uuid"
)

// run is the per-job render: gathers the per-track captures, picks a layout
// from their kinds and timeline, drives ffmpeg, uploads the result and writes
// the composite_video file row transcription waits on.
func (s *Service) run(ctx context.Context, job Job) error {
	s.log.Info("composite job claimed", "roomSession", job.RoomSessionID, "job", job.ID)

	files, err := s.waitForCaptures(ctx, job.RoomSessionID)
	if err != nil {
		return fmt.Errorf("wait for captures: %w", err)
	}
	s.log.Info("composite captures ready",
		"roomSession", job.RoomSessionID, "files", len(files))
	if len(files) == 0 {
		s.log.Info("composite skipped — no captures", "roomSession", job.RoomSessionID)
		return s.repo.SetStatus(ctx, job.ID, StatusComplete, "")
	}

	recSession, err := s.recordingSessionFor(ctx, job.RoomSessionID)
	if err != nil {
		return err
	}

	// Live-composite leftover wins. The live path still runs alongside until
	// Phase 5 retires it; if it already produced the composite_video file
	// for this session, skip — duplicates would confuse downstream readers.
	if has, err := s.hasCompositeFile(ctx, recSession.ID); err != nil {
		return fmt.Errorf("check existing composite: %w", err)
	} else if has {
		s.log.Info("composite already present — render skipped",
			"roomSession", job.RoomSessionID, "recordingSession", recSession.ID)
		return s.repo.SetStatus(ctx, job.ID, StatusComplete, "")
	}

	plan := buildPlan(files)
	s.log.Info("composite plan",
		"roomSession", job.RoomSessionID,
		"cams", len(plan.cams), "screens", len(plan.screens), "audios", len(plan.audios),
		"canvas", fmt.Sprintf("%dx%d", plan.canvasW, plan.canvasH),
		"duration_ms", plan.durationMS())
	// Per-input metadata — surfaces the timing math the filtergraph uses,
	// so a screen-share that didn't make it into the output reveals
	// itself as a zero duration or a stray offset.
	for i, in := range plan.inputs {
		s.log.Info("composite input",
			"roomSession", job.RoomSessionID,
			"i", i, "kind", in.file.Kind,
			"offset_ms", in.offsetMS, "duration_ms", in.durationMS,
			"size_bytes", in.file.SizeBytes,
			"s3_key", in.file.S3Key)
	}
	if !plan.hasVideo() {
		s.log.Info("composite skipped — no video tracks", "roomSession", job.RoomSessionID)
		return s.repo.SetStatus(ctx, job.ID, StatusComplete, "")
	}

	tmp, err := os.MkdirTemp("", "composite-*")
	if err != nil {
		return fmt.Errorf("create tmp dir: %w", err)
	}
	defer os.RemoveAll(tmp)

	s.log.Info("composite downloading inputs",
		"roomSession", job.RoomSessionID, "count", len(plan.inputs))
	if err := s.downloadInputs(ctx, plan, tmp); err != nil {
		return fmt.Errorf("download inputs: %w", err)
	}

	outPath := filepath.Join(tmp, "composite.mp4")
	s.log.Info("composite ffmpeg starting", "roomSession", job.RoomSessionID, "out", outPath)
	if err := s.runFFmpeg(ctx, plan, outPath); err != nil {
		return fmt.Errorf("ffmpeg: %w", err)
	}
	s.log.Info("composite ffmpeg done", "roomSession", job.RoomSessionID)

	key := s.compositeKey(recSession.LiveKitRoom, recSession.ID.String())
	s.log.Info("composite uploading", "roomSession", job.RoomSessionID, "key", key)
	size, err := s.uploadResult(ctx, outPath, key)
	if err != nil {
		return fmt.Errorf("upload result: %w", err)
	}
	if err := s.insertCompositeRow(ctx, recSession.ID, key, size, plan); err != nil {
		return fmt.Errorf("insert composite row: %w", err)
	}

	if err := s.repo.SetStatus(ctx, job.ID, StatusComplete, ""); err != nil {
		return fmt.Errorf("set job status: %w", err)
	}
	s.log.Info("composite rendered",
		"roomSession", job.RoomSessionID, "key", key,
		"duration_ms", plan.durationMS(), "size_bytes", size)

	// Source captures have served their purpose; the composite is in S3 and
	// transcription reads from it, not the raw tracks. Best-effort: a cleanup
	// failure just leaves the originals in S3 — the render itself is
	// committed and the user has their video.
	if !s.keepCaptures {
		s.cleanupCaptures(ctx, files)
	}
	return nil
}

// cleanupCaptures removes the per-track raw captures the render consumed —
// from S3 and from recording_files. Errors are logged, not surfaced; this
// runs after the composite is already committed and shouldn't fail the job.
func (s *Service) cleanupCaptures(ctx context.Context, files []recording.File) {
	removedKeys := 0
	removedRows := 0
	for _, f := range files {
		if !isCaptureKind(f.Kind) {
			continue
		}
		if f.S3Key != "" {
			if err := s.s3.Delete(ctx, f.S3Key); err != nil {
				s.log.Warn("cleanup: delete capture object",
					"err", err, "key", f.S3Key, "file", f.ID)
				continue
			}
			removedKeys++
		}
		if err := s.recordings.DeleteCaptureFile(ctx, f.ID); err != nil {
			s.log.Warn("cleanup: delete capture row",
				"err", err, "file", f.ID)
			continue
		}
		removedRows++
	}
	s.log.Info("composite cleanup",
		"removed_objects", removedKeys, "removed_rows", removedRows)
}

// waitForCaptures polls until every capture file for the meeting reaches a
// terminal state (or the wait budget runs out). Captures may still be
// uploading right after the meeting closes — proceeding before they finalize
// would render a truncated MP4.
func (s *Service) waitForCaptures(ctx context.Context, roomSessionID uuid.UUID) ([]recording.File, error) {
	deadline := time.Now().Add(captureReadyTimeout)
	for i := 0; ; i++ {
		files, pending, err := s.gatherCaptureFiles(ctx, roomSessionID)
		if err != nil {
			return nil, err
		}
		if i == 0 || i%6 == 0 {
			// Every ~30s of polling, surface progress so a stuck wait is
			// obvious in the log without spamming every poll cycle.
			s.log.Info("composite waiting for captures",
				"roomSession", roomSessionID,
				"ready", len(files), "still_pending", pending)
		}
		if !pending {
			return files, nil
		}
		if time.Now().After(deadline) {
			s.log.Warn("composite: capture wait timed out — rendering what is ready",
				"roomSession", roomSessionID, "ready", len(files))
			return files, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(captureReadyInterval):
		}
	}
}

// gatherCaptureFiles collects every per-track capture row across the
// recording sessions of one meeting and reports whether any are still in
// flight.
func (s *Service) gatherCaptureFiles(ctx context.Context, roomSessionID uuid.UUID) ([]recording.File, bool, error) {
	sessions, err := s.recordings.SessionsByRoomSession(ctx, roomSessionID)
	if err != nil {
		return nil, false, fmt.Errorf("list recording sessions: %w", err)
	}
	var out []recording.File
	pending := false
	for _, rs := range sessions {
		fs, err := s.recordings.FilesBySession(ctx, rs.ID)
		if err != nil {
			return nil, false, fmt.Errorf("list files: %w", err)
		}
		for _, f := range fs {
			if !isCaptureKind(f.Kind) {
				continue
			}
			switch f.Status {
			case recording.FileComplete:
				if f.S3Key != "" {
					out = append(out, f)
				}
			case recording.FileStarting, recording.FileActive:
				pending = true
			}
		}
	}
	// Stable ordering — ffmpeg input indices follow this slice.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, pending, nil
}

func isCaptureKind(k recording.FileKind) bool {
	switch k {
	case recording.KindParticipantVideo,
		recording.KindScreenShare,
		recording.KindParticipantAudio:
		return true
	}
	return false
}

func (s *Service) recordingSessionFor(ctx context.Context, roomSessionID uuid.UUID) (recording.Session, error) {
	sessions, err := s.recordings.SessionsByRoomSession(ctx, roomSessionID)
	if err != nil {
		return recording.Session{}, fmt.Errorf("list recording sessions: %w", err)
	}
	if len(sessions) == 0 {
		return recording.Session{}, errors.New("no recording session for meeting")
	}
	// One active or completed session normally; prefer a non-failed one.
	for i := range sessions {
		if sessions[i].Status != recording.SessionFailed {
			return sessions[i], nil
		}
	}
	return sessions[0], nil
}

func (s *Service) hasCompositeFile(ctx context.Context, recordingSessionID uuid.UUID) (bool, error) {
	files, err := s.recordings.FilesBySession(ctx, recordingSessionID)
	if err != nil {
		return false, err
	}
	for _, f := range files {
		if f.Kind == recording.KindCompositeVideo && f.S3Key != "" {
			return true, nil
		}
	}
	return false, nil
}

// downloadInputs pulls every input file from S3 to a local path. ffmpeg
// reads from local disk — feeding it streams from S3 over the network would
// double the IO cost and add stalls.
func (s *Service) downloadInputs(ctx context.Context, plan *renderPlan, dir string) error {
	for i := range plan.inputs {
		in := &plan.inputs[i]
		key := in.file.S3Key
		data, err := s.s3.Download(ctx, key)
		if err != nil {
			return fmt.Errorf("download %s: %w", key, err)
		}
		local := filepath.Join(dir, fmt.Sprintf("in%d%s", i, filepath.Ext(key)))
		if err := os.WriteFile(local, data, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", local, err)
		}
		in.localPath = local
	}
	return nil
}

func (s *Service) uploadResult(ctx context.Context, path, key string) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read output: %w", err)
	}
	if err := s.s3.Upload(ctx, key, "video/mp4", data); err != nil {
		return 0, fmt.Errorf("upload to %s: %w", key, err)
	}
	return int64(len(data)), nil
}

func (s *Service) insertCompositeRow(ctx context.Context, recordingSessionID uuid.UUID, key string, size int64, plan *renderPlan) error {
	started, ended := plan.span()
	_, err := s.recordings.InsertCompositeFile(ctx, recording.File{
		SessionID:  recordingSessionID,
		Kind:       recording.KindCompositeVideo,
		S3Key:      key,
		SizeBytes:  size,
		DurationMS: plan.durationMS(),
		StartedAt:  started,
		EndedAt:    ended,
	})
	return err
}
