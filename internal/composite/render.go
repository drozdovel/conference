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

// runVideo is the per-job video render: gathers the per-track captures, picks
// a layout from their kinds and timeline, drives ffmpeg, uploads the result
// and writes the composite_video file row transcription waits on.
func (s *Service) runVideo(ctx context.Context, job Job) error {
	s.log.Info("composite job claimed",
		"roomSession", job.RoomSessionID, "job", job.ID, "kind", job.Kind)

	s.publishStage(ctx, job.ID, StageWaiting, "waiting for captures to finalize", 5)
	rawFiles, err := s.waitForCaptures(ctx, job.RoomSessionID)
	if err != nil {
		return fmt.Errorf("wait for captures: %w", err)
	}
	files := sanitizeCaptures(rawFiles, s.log)
	s.log.Info("composite captures ready",
		"roomSession", job.RoomSessionID,
		"files", len(files), "raw", len(rawFiles))

	recSession, err := s.recordingSessionFor(ctx, job.RoomSessionID)
	if err != nil {
		return err
	}

	// Live-composite leftover wins. The live path still runs alongside until
	// Phase 5 retires it; if it already produced the composite_video file
	// for this session, skip — duplicates would confuse downstream readers.
	if has, err := s.hasCompositeFileKind(ctx, recSession.ID, recording.KindCompositeVideo); err != nil {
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
	tmp, err := os.MkdirTemp("", "composite-*")
	if err != nil {
		return fmt.Errorf("create tmp dir: %w", err)
	}
	defer os.RemoveAll(tmp)

	s.publishStage(ctx, job.ID, StageDownloading,
		fmt.Sprintf("downloading %d input(s)", len(plan.inputs)), 10)
	s.log.Info("composite downloading inputs",
		"roomSession", job.RoomSessionID, "count", len(plan.inputs))
	if err := s.downloadInputs(ctx, plan, tmp, job.ID, downloadProgressForVideo); err != nil {
		return fmt.Errorf("download inputs: %w", err)
	}

	// Re-sanitize with ffprobe on the actual files — DB metadata is
	// unreliable and the filter graph deadlocks on inputs whose real
	// duration is sub-second. Anything dropped here triggers a plan
	// rebuild so the indices and grid cells all close cleanly over the
	// surviving inputs.
	plan, err = s.ffprobeFilterPlan(ctx, plan)
	if err != nil {
		return fmt.Errorf("ffprobe filter: %w", err)
	}

	// Use the mixed audio and its original start time on the same timeline as the video.
	audio, err := s.compositeAudio(ctx, recSession.ID)
	if err != nil {
		return fmt.Errorf("lookup composite audio: %w", err)
	}
	audioPath := ""
	if audio != nil {
		audioPath, err = s.downloadCompositeAudio(ctx, audio.S3Key, tmp)
		if err != nil {
			return err
		}
		duration, err := ffprobeDurationMS(ctx, "", audioPath)
		if err != nil {
			return fmt.Errorf("probe composite audio: %w", err)
		}
		plan.alignAudio(audio.StartedAt, duration)
	} else {
		audioJob, err := s.repo.ByRoomSessionKind(ctx, job.RoomSessionID, KindAudio)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if audioJob.Status == StatusFailed {
			return errors.New("cannot render video: audio render failed")
		}
	}

	if !plan.hasVideo() {
		s.log.Info("composite: no usable video after ffprobe — falling back to audio-only mp4",
			"roomSession", job.RoomSessionID)
		return s.runAudioOnlyVideoFallback(ctx, job, recSession, audioPath, plan, tmp)
	}

	outPath := filepath.Join(tmp, "composite.mp4")
	s.publishStage(ctx, job.ID, StageRendering, "running ffmpeg", 25)
	s.log.Info("composite ffmpeg starting",
		"roomSession", job.RoomSessionID, "out", outPath, "audio", audioPath != "")
	args := s.buildVideoFFmpegArgs(plan, audioPath, outPath)
	if err := s.runFFmpegWithWatchdog(ctx, job.ID, args, outPath, plan.totalMS, 25, 88); err != nil {
		return fmt.Errorf("ffmpeg: %w", err)
	}
	s.log.Info("composite ffmpeg done", "roomSession", job.RoomSessionID)

	key := s.compositeKey(recSession.LiveKitRoom, recSession.ID.String(), "composite.mp4")
	s.publishStage(ctx, job.ID, StageUploading, "uploading to object storage", 90)
	s.log.Info("composite uploading", "roomSession", job.RoomSessionID, "key", key)
	size, err := s.uploadResult(ctx, outPath, key, "video/mp4")
	if err != nil {
		return fmt.Errorf("upload result: %w", err)
	}
	if err := s.insertCompositeVideoRow(ctx, recSession.ID, key, size, plan); err != nil {
		return fmt.Errorf("insert composite row: %w", err)
	}

	if err := s.repo.SetStatus(ctx, job.ID, StatusComplete, ""); err != nil {
		return fmt.Errorf("set job status: %w", err)
	}
	s.log.Info("composite rendered",
		"roomSession", job.RoomSessionID, "key", key,
		"duration_ms", plan.durationMS(), "size_bytes", size)

	// Video captures (camera, screen) have served their purpose — the composite
	// is in S3. participant_audio is left for the transcription worker, which
	// owns its lifecycle: deleting it here would race a tracks-mode transcription
	// that hasn't started downloading yet. Best-effort: a cleanup failure just
	// leaves the originals in S3 — the render itself is committed.
	if !s.keepCaptures {
		s.cleanupCaptures(ctx, files)
	}
	return nil
}

// downloadProgressForVideo maps "downloaded N of M inputs" to the host
// progress bar's 10–25% window — between "downloading" and "rendering".
func downloadProgressForVideo(done, total int) int {
	if total <= 0 {
		return 10
	}
	return 10 + (done*15)/total
}

// cleanupCaptures removes the per-track video captures the render consumed —
// from S3 and from recording_files. Errors are logged, not surfaced; this
// runs after the composite is already committed and shouldn't fail the job.
// participant_audio is intentionally excluded — transcription owns it.
func (s *Service) cleanupCaptures(ctx context.Context, files []recording.File) {
	removedKeys := 0
	removedRows := 0
	for _, f := range files {
		if !isVideoCaptureKind(f.Kind) {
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
// terminal state AND the set has been stable for captureSettleWindow. Captures
// may still be finalising right after the meeting closes — a snapshot taken
// 200 ms after room_finished can easily be missing the egress_ended webhook
// for the second participant's late-published video. The settle window keeps
// polling for a bit after pending=false so those late arrivals land in the
// render instead of being silently dropped.
//
// The video render reads cameras and screens only — audio comes from the
// composite.mp3 that the audio job has already produced, so adding the
// participant_audio rows here would just clutter the filter graph and risk
// the amix/adelay bugs that motivated the audio-only mix in the first place.
func (s *Service) waitForCaptures(ctx context.Context, roomSessionID uuid.UUID) ([]recording.File, error) {
	return s.waitForCapturesFiltered(ctx, roomSessionID, isVideoCaptureKind, "video captures")
}

// captureSettleWindow is the minimum elapsed time the wait stays in "looks
// done" before returning. Egress webhooks arrive a few seconds after the
// room closes; a short test meeting can have the composite job claimed
// before all egress_ended webhooks have been processed. Hold the wait open
// for this long even when nothing currently looks pending — late-arriving
// rows transition through pending=true → complete during this window.
const captureSettleWindow = 15 * time.Second

func (s *Service) waitForCapturesFiltered(ctx context.Context, roomSessionID uuid.UUID, accept func(recording.FileKind) bool, label string) ([]recording.File, error) {
	deadline := time.Now().Add(captureReadyTimeout)
	settleStart := time.Now()
	prevReady := -1
	var kinds []string
	for _, kind := range []recording.FileKind{recording.KindParticipantAudio, recording.KindParticipantVideo, recording.KindScreenShare} {
		if accept(kind) {
			kinds = append(kinds, string(kind))
		}
	}
	for i := 0; ; i++ {
		ready, pending, err := s.recordings.CaptureCounts(ctx, roomSessionID, kinds)
		if err != nil {
			return nil, err
		}
		if ready != prevReady {
			// The set is still moving — reset the settle window. We only
			// return once it has been stable for captureSettleWindow.
			settleStart = time.Now()
			prevReady = ready
		}
		if i == 0 || i%6 == 0 {
			s.log.Info("composite waiting for "+label,
				"roomSession", roomSessionID,
				"ready", ready, "still_pending", pending,
				"settled_for", time.Since(settleStart).Round(time.Second))
		}
		expired := time.Now().After(deadline)
		if expired || (!pending && time.Since(settleStart) >= captureSettleWindow) {
			files, stillPending, err := s.gatherCaptureFilesFiltered(ctx, roomSessionID, accept)
			if err != nil {
				return nil, err
			}
			if expired {
				s.log.Warn("composite: capture wait timed out", "roomSession", roomSessionID, "ready", len(files))
				return files, nil
			}
			if !stillPending && len(files) == ready {
				return files, nil
			}
			settleStart = time.Now()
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
	return s.gatherCaptureFilesFiltered(ctx, roomSessionID, isCaptureKind)
}

// gatherCaptureFilesFiltered is the kind-agnostic gatherer. accept decides
// which file kinds belong in the result — the video render takes
// everything; the audio render takes only participant_audio. The status
// rules are intentionally generous: a complete-with-s3-key file is in,
// a starting/active file (or a complete-with-empty-key one, which is the
// "egress finished but the S3 path hasn't been committed yet" case) is
// pending. Failed/aborted rows that *do* have an s3_key are included with
// a warning — LiveKit sometimes marks an egress aborted but still leaves
// useful bytes in the object; the ffprobe sanitiser will drop them later
// if they truly cannot be decoded.
func (s *Service) gatherCaptureFilesFiltered(ctx context.Context, roomSessionID uuid.UUID, accept func(recording.FileKind) bool) ([]recording.File, bool, error) {
	files, err := s.recordings.FilesByRoomSession(ctx, roomSessionID)
	if err != nil {
		return nil, false, fmt.Errorf("list captures: %w", err)
	}
	var out []recording.File
	pending := false
	for _, f := range files {
		if !accept(f.Kind) {
			continue
		}
		switch f.Status {
		case recording.FileComplete:
			if f.S3Key != "" {
				out = append(out, f)
			} else {
				pending = true
			}
		case recording.FileStarting, recording.FileActive:
			pending = true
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

// isVideoCaptureKind is the subset of captures the composite worker owns the
// cleanup of. participant_audio is excluded — its lifecycle is owned by the
// transcription worker, which deletes it after a successful transcription.
func isVideoCaptureKind(k recording.FileKind) bool {
	switch k {
	case recording.KindParticipantVideo, recording.KindScreenShare:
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

// hasCompositeFileKind reports whether the given recording session already has
// a complete composite of one kind. Used to skip a render when a leftover
// live-composite already produced its artifact, and to make re-runs idempotent.
func (s *Service) hasCompositeFileKind(ctx context.Context, recordingSessionID uuid.UUID, kind recording.FileKind) (bool, error) {
	files, err := s.recordings.FilesBySession(ctx, recordingSessionID)
	if err != nil {
		return false, err
	}
	for _, f := range files {
		if f.Kind == kind && f.S3Key != "" {
			return true, nil
		}
	}
	return false, nil
}

// compositeAudio returns the rendered MP3 and its timing on the capture timeline.
func (s *Service) compositeAudio(ctx context.Context, recordingSessionID uuid.UUID) (*recording.File, error) {
	files, err := s.recordings.FilesBySession(ctx, recordingSessionID)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if file.Kind == recording.KindCompositeAudio && file.Status == recording.FileComplete && file.S3Key != "" {
			return &file, nil
		}
	}
	return nil, nil
}

// downloadCompositeAudio pulls the rendered composite.mp3 to a local file in
// dir. Returns the local path the ffmpeg input should reference.
func (s *Service) downloadCompositeAudio(ctx context.Context, key, dir string) (string, error) {
	data, err := s.s3.Download(ctx, key)
	if err != nil {
		return "", fmt.Errorf("download composite audio: %w", err)
	}
	if len(data) == 0 {
		return "", fmt.Errorf("composite audio %q is empty", key)
	}
	local := filepath.Join(dir, "composite-audio.mp3")
	if err := os.WriteFile(local, data, 0o600); err != nil {
		return "", fmt.Errorf("write composite audio: %w", err)
	}
	return local, nil
}

// downloadInputs pulls every input file from S3 to a local path. ffmpeg
// reads from local disk — feeding it streams from S3 over the network would
// double the IO cost and add stalls. progressFn maps (done, total) to a
// percentage on the host UI's progress bar.
//
// A storage error fails the job so it cannot publish an incomplete result.
func (s *Service) downloadInputs(ctx context.Context, plan *renderPlan, dir string, jobID uuid.UUID, progressFn func(done, total int) int) error {
	total := len(plan.inputs)
	for i := range plan.inputs {
		in := &plan.inputs[i]
		key := in.file.S3Key
		local := filepath.Join(dir, fmt.Sprintf("in%d%s", i, filepath.Ext(key)))
		data, err := s.s3.Download(ctx, key)
		if err != nil {
			return fmt.Errorf("download capture %s: %w", in.file.ID, err)
		}

		if err := os.WriteFile(local, data, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", local, err)
		}
		in.localPath = local
		s.publishStage(ctx, jobID, StageDownloading,
			fmt.Sprintf("downloaded %d/%d input(s)", i+1, total),
			progressFn(i+1, total))
	}
	return nil
}

func (s *Service) uploadResult(ctx context.Context, path, key, contentType string) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read output: %w", err)
	}
	if err := s.s3.Upload(ctx, key, contentType, data); err != nil {
		return 0, fmt.Errorf("upload to %s: %w", key, err)
	}
	return int64(len(data)), nil
}

func (s *Service) insertCompositeVideoRow(ctx context.Context, recordingSessionID uuid.UUID, key string, size int64, plan *renderPlan) error {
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
