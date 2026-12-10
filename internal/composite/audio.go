package composite

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/botassist/conference/internal/recording"
	"github.com/google/uuid"
)

// runAudio is the fast sibling of runVideo: one ffmpeg amix of every
// participant_audio track into composite.mp3. No grid, no overlays, no
// libx264 — finishes in minutes. The MP3 lands in the same recording session
// as the (future) composite_video, so transcription's composite mode can
// pick it up without waiting for the slow video render.
func (s *Service) runAudio(ctx context.Context, job Job) error {
	s.log.Info("composite audio job claimed",
		"roomSession", job.RoomSessionID, "job", job.ID)

	s.publishStage(ctx, job.ID, StageWaiting, "waiting for audio captures to finalize", 5)
	rawAudios, err := s.waitForParticipantAudio(ctx, job.RoomSessionID)
	if err != nil {
		return fmt.Errorf("wait for audio captures: %w", err)
	}
	audios := sanitizeCaptures(rawAudios, s.log)
	if len(audios) == 0 {
		s.log.Info("composite audio skipped — no audio captures",
			"roomSession", job.RoomSessionID, "raw", len(rawAudios))
		return s.repo.SetStatus(ctx, job.ID, StatusComplete, "")
	}

	recSession, err := s.recordingSessionFor(ctx, job.RoomSessionID)
	if err != nil {
		return err
	}

	// Idempotent re-runs: if an earlier worker (or a manual trigger) already
	// produced a composite_audio for this recording session, leave it alone.
	if has, err := s.hasCompositeFileKind(ctx, recSession.ID, recording.KindCompositeAudio); err != nil {
		return fmt.Errorf("check existing composite audio: %w", err)
	} else if has {
		s.log.Info("composite audio already present — skipped",
			"roomSession", job.RoomSessionID, "recordingSession", recSession.ID)
		return s.repo.SetStatus(ctx, job.ID, StatusComplete, "")
	}

	plan := buildAudioPlan(audios)
	s.log.Info("composite audio plan",
		"roomSession", job.RoomSessionID,
		"inputs", len(plan.inputs), "duration_ms", plan.totalMS)
	for i, in := range plan.inputs {
		s.log.Info("composite audio input",
			"roomSession", job.RoomSessionID,
			"i", i, "kind", in.file.Kind,
			"offset_ms", in.offsetMS, "duration_ms", in.durationMS,
			"size_bytes", in.file.SizeBytes,
			"s3_key", in.file.S3Key)
	}

	tmp, err := os.MkdirTemp("", "composite-audio-*")
	if err != nil {
		return fmt.Errorf("create tmp dir: %w", err)
	}
	defer os.RemoveAll(tmp)

	s.publishStage(ctx, job.ID, StageDownloading,
		fmt.Sprintf("downloading %d audio track(s)", len(plan.inputs)), 10)
	if err := s.downloadInputs(ctx, plan, tmp, job.ID, downloadProgressForAudio); err != nil {
		return fmt.Errorf("download audio inputs: %w", err)
	}

	// Drop inputs whose real container duration is sub-second — they cause
	// adelay+amix to stall just like they do for the video render.
	plan, err = s.ffprobeFilterPlan(ctx, plan)
	if err != nil {
		return fmt.Errorf("ffprobe filter: %w", err)
	}
	if !plan.hasAudio() {
		s.log.Info("composite audio: every input was unusable — marking complete",
			"roomSession", job.RoomSessionID)
		return s.repo.SetStatus(ctx, job.ID, StatusComplete, "")
	}

	outPath := filepath.Join(tmp, "composite.mp3")
	s.publishStage(ctx, job.ID, StageRendering, "running ffmpeg amix", 35)
	args := s.buildAudioFFmpegArgs(plan, outPath)
	if err := s.runFFmpegWithWatchdog(ctx, job.ID, args, outPath, plan.totalMS, 35, 88); err != nil {
		return fmt.Errorf("ffmpeg amix: %w", err)
	}

	key := s.compositeKey(recSession.LiveKitRoom, recSession.ID.String(), "composite.mp3")
	s.publishStage(ctx, job.ID, StageUploading, "uploading composite.mp3", 90)
	size, err := s.uploadResult(ctx, outPath, key, "audio/mpeg")
	if err != nil {
		return fmt.Errorf("upload result: %w", err)
	}
	if err := s.insertCompositeAudioRow(ctx, recSession.ID, key, size, plan); err != nil {
		return fmt.Errorf("insert composite audio row: %w", err)
	}

	if err := s.repo.SetStatus(ctx, job.ID, StatusComplete, ""); err != nil {
		return fmt.Errorf("set job status: %w", err)
	}
	s.log.Info("composite audio rendered",
		"roomSession", job.RoomSessionID, "key", key,
		"duration_ms", plan.totalMS, "size_bytes", size)
	// Note: the participant_audio source files are owned by the transcription
	// worker, not us — it cleans them up after it has transcribed them. The
	// audio composite is built from copies on disk; the originals stay in S3
	// until the transcript is stored.
	return nil
}

// downloadProgressForAudio maps "downloaded N of M tracks" to 10–30% on the
// host UI progress bar — between "downloading" and "running ffmpeg amix".
func downloadProgressForAudio(done, total int) int {
	if total <= 0 {
		return 10
	}
	return 10 + (done*20)/total
}

// waitForParticipantAudio is the audio-job equivalent of waitForCaptures —
// it reuses the kind-agnostic wait loop with an accept filter limited to
// participant_audio. The same settle window applies, so a late-arriving
// audio egress lands in the mix instead of being silently dropped.
func (s *Service) waitForParticipantAudio(ctx context.Context, roomSessionID uuid.UUID) ([]recording.File, error) {
	return s.waitForCapturesFiltered(ctx, roomSessionID, isParticipantAudioKind, "audio captures")
}

func isParticipantAudioKind(k recording.FileKind) bool {
	return k == recording.KindParticipantAudio
}

// buildAudioPlan turns participant_audio files into an ffmpeg plan. The same
// renderPlan struct as the video path uses, with cams/screens empty — so
// downloadInputs and the watchdog work unchanged.
func buildAudioPlan(files []recording.File) *renderPlan {
	if len(files) == 0 {
		return &renderPlan{}
	}
	origin := earliestStart(files)
	plan := &renderPlan{origin: origin}
	for _, f := range files {
		offset := offsetFromOrigin(f, origin)
		dur := f.DurationMS
		if dur <= 0 && f.StartedAt != nil && f.EndedAt != nil {
			dur = f.EndedAt.Sub(*f.StartedAt).Milliseconds()
		}
		if dur < 0 {
			dur = 0
		}
		idx := len(plan.inputs)
		plan.inputs = append(plan.inputs, renderInput{
			file: f, offsetMS: offset, durationMS: dur,
		})
		plan.audios = append(plan.audios, idx)
		if total := offset + dur; total > plan.totalMS {
			plan.totalMS = total
		}
	}
	return plan
}

// buildAudioFFmpegArgs assembles the argv for the audio mix. One ffmpeg
// invocation, one -filter_complex with adelay+amix, mp3 out.
func (s *Service) buildAudioFFmpegArgs(plan *renderPlan, out string) []string {
	args := []string{"-hide_banner", "-nostdin", "-y"}
	if s.ffmpegThreads > 0 {
		args = append(args, "-threads", strconv.Itoa(s.ffmpegThreads))
	}
	for _, in := range plan.inputs {
		args = append(args, "-i", in.localPath)
	}
	args = append(args, "-filter_complex", buildAudioFilter(plan))
	args = append(args, "-map", "[aout]",
		"-c:a", "libmp3lame", "-q:a", "5", "-ac", "1",
		"-t", fmt.Sprintf("%.3f", float64(plan.totalMS)/1000.0),
		"-progress", "pipe:1", "-nostats",
		out)
	return args
}

// buildAudioFilter produces a simple adelay+amix filter. aresample=async=1000
// in front of each adelay normalises any clock drift the per-track Opus
// captures might carry — without it amix occasionally emits "Queue input is
// backward in time" warnings and stalls in older ffmpeg builds.
func buildAudioFilter(p *renderPlan) string {
	var b strings.Builder
	for j, idx := range p.audios {
		fmt.Fprintf(&b,
			"[%d:a]aresample=async=1000,adelay=%d:all=1[a%d];",
			idx, p.inputs[idx].offsetMS, j)
	}
	if len(p.audios) == 1 {
		fmt.Fprintf(&b, "[a0]anull[aout]")
		return b.String()
	}
	for j := range p.audios {
		fmt.Fprintf(&b, "[a%d]", j)
	}
	fmt.Fprintf(&b, "amix=inputs=%d:duration=longest:normalize=0:dropout_transition=0[aout]", len(p.audios))
	return b.String()
}

func (s *Service) insertCompositeAudioRow(ctx context.Context, recordingSessionID uuid.UUID, key string, size int64, plan *renderPlan) error {
	started, ended := plan.span()
	timeline := make([]recording.AudioInput, 0, len(plan.audios))
	for _, i := range plan.audios {
		in := plan.inputs[i]
		timeline = append(timeline, recording.AudioInput{
			FileID: in.file.ID, OffsetMS: in.offsetMS, DurationMS: in.durationMS,
		})
	}
	_, err := s.recordings.InsertCompositeFile(ctx, recording.File{
		SessionID:     recordingSessionID,
		Kind:          recording.KindCompositeAudio,
		S3Key:         key,
		SizeBytes:     size,
		DurationMS:    plan.totalMS,
		AudioTimeline: timeline,
		StartedAt:     started,
		EndedAt:       ended,
	})
	return err
}
