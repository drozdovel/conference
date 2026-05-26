package composite

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/botassist/conference/internal/recording"
	"github.com/google/uuid"
)

// ffprobeFilterPlan re-examines a plan's downloaded inputs against the real
// container durations from ffprobe and rebuilds the plan over the survivors.
// An input with no readable duration (corrupt header) or below
// minRealDurationMS (the egress stub case) is dropped with a logged reason.
// Downloaded files on disk are not renamed — the rebuilt plan refers to
// them by their original path, just under new indices.
//
// The DB sanitizer (sanitizeCaptures) covers the cheap cases (zero-byte
// objects, dedup) before download; this ffprobe pass covers the lying-
// metadata case the DB sanitizer cannot catch — a 53-minute duration_ms
// stamped on a 4-second file, observed in the egress logs.
func (s *Service) ffprobeFilterPlan(ctx context.Context, plan *renderPlan) (*renderPlan, error) {
	if len(plan.inputs) == 0 {
		return plan, nil
	}
	pathByID := make(map[uuid.UUID]string, len(plan.inputs))
	survivors := make([]recording.File, 0, len(plan.inputs))
	rebuilt := false
	for i := range plan.inputs {
		in := &plan.inputs[i]
		pathByID[in.file.ID] = in.localPath
		dur, err := ffprobeDurationMS(ctx, "", in.localPath)
		if err != nil {
			s.log.Warn("composite ffprobe: unreadable input — dropping",
				"file", in.file.ID, "kind", in.file.Kind, "err", err)
			rebuilt = true
			continue
		}
		if dur < minRealDurationMS {
			s.log.Info("composite ffprobe: drop input below threshold",
				"file", in.file.ID, "kind", in.file.Kind,
				"real_ms", dur, "min_ms", minRealDurationMS)
			rebuilt = true
			continue
		}
		// Override the DB duration with the ffprobe one. The egress
		// webhook's duration_ms reports the wall-clock the egress was
		// running, not the playable extent of the file — a participant
		// who muted their camera halfway through still has their egress
		// "running", so its row claims 30 seconds when the webm
		// actually decodes to 15. Without this override, the cam tile
		// shows a frozen frame for the missing seconds (the cam track
		// ends earlier than the overlay expects, and overlay's default
		// eof_action repeats the last frame). We pair this with
		// eof_action=pass on the cam overlays so a cell that runs out
		// of frames reverts to the base canvas instead of freezing.
		f := in.file
		if dur != f.DurationMS {
			s.log.Info("composite ffprobe: duration override",
				"file", f.ID, "kind", f.Kind,
				"db_ms", f.DurationMS, "real_ms", dur)
			f.DurationMS = dur
			rebuilt = true
		}
		survivors = append(survivors, f)
	}
	if !rebuilt {
		return plan, nil
	}
	s.log.Info("composite ffprobe: rebuilt plan",
		"raw_inputs", len(plan.inputs), "survivors", len(survivors))
	out := buildPlan(survivors)
	for i := range out.inputs {
		out.inputs[i].localPath = pathByID[out.inputs[i].file.ID]
	}
	return out, nil
}

// runAudioOnlyVideoFallback produces a composite.mp4 from a meeting that has
// no usable video — a still black backdrop muxed with the pre-rendered
// composite.mp3. It runs when an audio-only meeting (no cameras, no screens)
// ends, or when ffprobe dropped every video input. The user always gets a
// downloadable video file alongside the audio mix and transcript, so a
// "video" link on the session page never 404s.
//
// audioPath is the local copy of composite.mp3 the caller already downloaded;
// when it is empty there is no audio either and the job completes without
// emitting any composite_video row.
func (s *Service) runAudioOnlyVideoFallback(ctx context.Context, job Job, recSession recording.Session, audioPath string, plan *renderPlan, tmp string) error {
	if audioPath == "" {
		s.log.Info("composite: no audio either — marking complete without artifact",
			"roomSession", job.RoomSessionID)
		return s.repo.SetStatus(ctx, job.ID, StatusComplete, "")
	}

	// Probe the mp3 for its real duration — the plan's totalMS reflects the
	// video timeline, which may be zero in an audio-only meeting.
	durationMS, err := ffprobeDurationMS(ctx, "", audioPath)
	if err != nil {
		return fmt.Errorf("ffprobe composite mp3: %w", err)
	}
	if durationMS <= 0 {
		s.log.Info("composite: empty audio mp3 — marking complete",
			"roomSession", job.RoomSessionID)
		return s.repo.SetStatus(ctx, job.ID, StatusComplete, "")
	}
	plan.totalMS = durationMS

	outPath := filepath.Join(tmp, "composite.mp4")
	args := s.buildAudioOnlyVideoArgs(audioPath, durationMS, outPath)
	s.publishStage(ctx, job.ID, StageRendering,
		"audio-only fallback: muxing into mp4", 50)
	s.log.Info("composite audio-only fallback starting",
		"roomSession", job.RoomSessionID, "duration_ms", durationMS)
	if err := s.runFFmpegWithWatchdog(ctx, job.ID, args, outPath, durationMS, 50, 88); err != nil {
		return fmt.Errorf("ffmpeg audio-only mp4: %w", err)
	}

	key := s.compositeKey(recSession.LiveKitRoom, recSession.ID.String(), "composite.mp4")
	s.publishStage(ctx, job.ID, StageUploading, "uploading audio-only video", 90)
	size, err := s.uploadResult(ctx, outPath, key, "video/mp4")
	if err != nil {
		return fmt.Errorf("upload audio-only mp4: %w", err)
	}
	if err := s.insertCompositeVideoRow(ctx, recSession.ID, key, size, plan); err != nil {
		return fmt.Errorf("insert composite video row: %w", err)
	}
	if err := s.repo.SetStatus(ctx, job.ID, StatusComplete, ""); err != nil {
		return fmt.Errorf("set job status: %w", err)
	}
	s.log.Info("composite audio-only fallback complete",
		"roomSession", job.RoomSessionID, "key", key,
		"duration_ms", durationMS, "size_bytes", size)
	return nil
}

// buildAudioOnlyVideoArgs assembles the ffmpeg argv for the audio-only
// fallback. Input 0 is a one-fps still black canvas via lavfi; input 1 is
// the pre-rendered composite.mp3 — no filter graph for audio, just a
// direct map to the AAC output.
func (s *Service) buildAudioOnlyVideoArgs(audioPath string, durationMS int64, out string) []string {
	args := []string{"-hide_banner", "-nostdin", "-y"}
	if s.ffmpegThreads > 0 {
		args = append(args, "-threads", strconv.Itoa(s.ffmpegThreads))
	}
	durationSec := float64(durationMS) / 1000.0
	args = append(args, "-f", "lavfi", "-i",
		fmt.Sprintf("color=c=0x1a1a1a:s=640x360:r=1:d=%.3f", durationSec))
	args = append(args, "-i", audioPath)
	args = append(args,
		"-map", "0:v", "-map", "1:a",
		"-c:v", "libx264", "-tune", "stillimage", "-preset", "ultrafast",
		"-pix_fmt", "yuv420p", "-r", "1",
		"-c:a", "aac", "-b:a", fmt.Sprintf("%dk", audioBitrateK), "-ac", "1",
		"-t", fmt.Sprintf("%.3f", durationSec),
		"-progress", "pipe:1", "-nostats",
		"-movflags", "+faststart", out)
	return args
}
