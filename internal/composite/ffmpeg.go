package composite

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/google/uuid"
)

// Output encoding defaults. 24 fps everywhere; 720p grid, 1080p when a screen
// share is present in the meeting (the simplification the host requested —
// see deploy/wireguard/README.md context and the recording design discussion).
const (
	fpsOut        = 24
	gridCanvasW   = 1280
	gridCanvasH   = 720
	shareCanvasW  = 1920
	shareCanvasH  = 1080
	videoBitrateK = 1500 // kbps target for libx264
	audioBitrateK = 128
	x264Preset    = "veryfast"
	x264CRF       = "23"
)

// renderInput is one ffmpeg input — a single captured track with its
// position on the meeting timeline.
type renderInput struct {
	file       recording.File
	localPath  string
	offsetMS   int64 // ms after the meeting's earliest captured frame
	durationMS int64
	// openEnded marks an input whose original duration was unknown
	// (DurationMS<=0 in the DB row). buildPlan stretches such inputs to
	// the plan's totalMS; if the plan is later widened to fit the audio
	// composite, these inputs are stretched again. Inputs with a known
	// real duration are left alone.
	openEnded bool
}

// renderPlan groups the ffmpeg inputs by role and carries the canvas size +
// timeline metadata the filtergraph needs.
type renderPlan struct {
	inputs       []renderInput // all inputs, in ffmpeg index order
	cams         []int         // indices into inputs
	screens      []int
	audios       []int
	canvasW      int
	canvasH      int
	origin       time.Time
	totalMS      int64
	audioDelayMS int64
}

// alignAudio places the pre-mixed audio and all video inputs on a common origin.
func (p *renderPlan) alignAudio(start *time.Time, durationMS int64) {
	if start != nil {
		if p.origin.IsZero() || !p.hasVideo() {
			p.origin = *start
		} else if offset := start.Sub(p.origin).Milliseconds(); offset < 0 {
			for i := range p.inputs {
				p.inputs[i].offsetMS -= offset
			}
			p.totalMS -= offset
			p.origin = *start
		} else {
			p.audioDelayMS = offset
		}
	}
	p.totalMS = max(p.totalMS, p.audioDelayMS+durationMS)
	p.extendOpenEnded()
}

func (p *renderPlan) hasVideo() bool { return len(p.cams) > 0 || len(p.screens) > 0 }

func (p *renderPlan) hasAudio() bool { return len(p.audios) > 0 }

func (p *renderPlan) durationMS() int64 { return p.totalMS }

// span returns started_at/ended_at to stamp on the composite_video row, for
// parity with what the live composite path used to record.
func (p *renderPlan) span() (*time.Time, *time.Time) {
	if p.totalMS <= 0 {
		return nil, nil
	}
	started := p.origin
	ended := p.origin.Add(time.Duration(p.totalMS) * time.Millisecond)
	return &started, &ended
}

// buildPlan turns the gathered capture rows into an ffmpeg plan: the inputs
// are ordered by kind (cameras → screens → audios), then by start time so the
// grid order is stable across re-renders.
func buildPlan(files []recording.File) *renderPlan {
	if len(files) == 0 {
		return &renderPlan{}
	}
	origin := earliestStart(files)

	plan := &renderPlan{origin: origin}
	addInput := func(f recording.File, slot *[]int) {
		offset := offsetFromOrigin(f, origin)
		dur := f.DurationMS
		if dur <= 0 && f.StartedAt != nil && f.EndedAt != nil {
			dur = f.EndedAt.Sub(*f.StartedAt).Milliseconds()
		}
		openEnded := dur <= 0
		if dur < 0 {
			dur = 0
		}
		idx := len(plan.inputs)
		plan.inputs = append(plan.inputs, renderInput{
			file:       f,
			offsetMS:   offset,
			durationMS: dur,
			openEnded:  openEnded,
		})
		*slot = append(*slot, idx)
		if total := offset + dur; total > plan.totalMS {
			plan.totalMS = total
		}
	}

	cams, screens, audios := splitByKind(files)
	for _, f := range cams {
		addInput(f, &plan.cams)
	}
	for _, f := range screens {
		addInput(f, &plan.screens)
	}
	for _, f := range audios {
		addInput(f, &plan.audios)
	}

	if len(plan.screens) > 0 {
		plan.canvasW, plan.canvasH = shareCanvasW, shareCanvasH
	} else {
		plan.canvasW, plan.canvasH = gridCanvasW, gridCanvasH
	}

	plan.extendOpenEnded()
	return plan
}

// extendOpenEnded stretches every openEnded input to run to plan.totalMS.
// An openEnded input is one whose DB duration_ms was empty when the plan
// was built — the screen-share whose egress hadn't yet reported a final
// duration is the common case. The overlay's eof_action=pass cleanly hides
// it once the file actually runs out of frames, so over-claiming the
// window is safe and lets the user see the screen-share for as long as it
// has content; under-claiming (the previous between(t,X,X) bug) showed
// nothing at all. Idempotent — call it after totalMS is bumped to keep
// open-ended inputs in sync.
func (p *renderPlan) extendOpenEnded() {
	for i := range p.inputs {
		if !p.inputs[i].openEnded {
			continue
		}
		newDur := p.totalMS - p.inputs[i].offsetMS
		if newDur < 0 {
			newDur = 0
		}
		p.inputs[i].durationMS = newDur
	}
}

// splitByKind orders each file group by start time so the grid layout is
// stable from one render to the next.
func splitByKind(files []recording.File) (cams, screens, audios []recording.File) {
	for _, f := range files {
		switch f.Kind {
		case recording.KindParticipantVideo:
			cams = append(cams, f)
		case recording.KindScreenShare:
			screens = append(screens, f)
		case recording.KindParticipantAudio:
			audios = append(audios, f)
		}
	}
	byStart := func(s []recording.File) {
		sort.SliceStable(s, func(i, j int) bool {
			return startTime(s[i]).Before(startTime(s[j]))
		})
	}
	byStart(cams)
	byStart(screens)
	byStart(audios)
	return
}

func earliestStart(files []recording.File) time.Time {
	earliest := startTime(files[0])
	for _, f := range files[1:] {
		if t := startTime(f); t.Before(earliest) {
			earliest = t
		}
	}
	return earliest
}

func startTime(f recording.File) time.Time {
	if f.StartedAt != nil {
		return *f.StartedAt
	}
	return f.CreatedAt
}

func offsetFromOrigin(f recording.File, origin time.Time) int64 {
	d := startTime(f).Sub(origin).Milliseconds()
	if d < 0 {
		return 0
	}
	return d
}

// buildVideoFFmpegArgs assembles the argv for one video render plan. The
// audio track is appended as a separate ffmpeg input (the rendered
// composite.mp3 produced by the audio job) rather than mixed inside the
// filter graph: a pre-mixed mp3 is the single audio source we trust to be
// well-formed for every meeting, and feeding it straight through avoids the
// reams of amix/adelay/aresample edge cases we hit when the video composite
// tried to redo the same mixing on its own.
//
// audioPath is "" when no composite.mp3 is available (audio job failed or
// the meeting captured no audio) — the mp4 is then video-only.
func (s *Service) buildVideoFFmpegArgs(plan *renderPlan, audioPath, out string) []string {
	args := []string{"-hide_banner", "-nostdin", "-y"}
	// -threads applies globally to decoders + the encoder when placed
	// before -i, so one knob caps the whole render. 0 leaves ffmpeg's
	// default ("use all the cores you can").
	if s.ffmpegThreads > 0 {
		args = append(args, "-threads", strconv.Itoa(s.ffmpegThreads))
	}
	for _, in := range plan.inputs {
		args = append(args, "-i", in.localPath)
	}
	audioInputIdx := -1
	if audioPath != "" {
		// The audio input goes last so its ffmpeg index is len(plan.inputs);
		// the video filter graph only references the video indices.
		audioInputIdx = len(plan.inputs)
		args = append(args, "-i", audioPath)
	}
	args = append(args, "-filter_complex", buildFilter(plan))

	args = append(args, "-map", "[vout]")
	if audioInputIdx >= 0 {
		args = append(args, "-map", fmt.Sprintf("%d:a", audioInputIdx))
		if plan.audioDelayMS > 0 {
			args = append(args, "-af", fmt.Sprintf("adelay=%d:all=1", plan.audioDelayMS))
		}
	}
	args = append(args,
		"-c:v", "libx264",
		"-preset", x264Preset,
		"-crf", x264CRF,
		"-pix_fmt", "yuv420p",
		"-r", fmt.Sprintf("%d", fpsOut),
		"-b:v", fmt.Sprintf("%dk", videoBitrateK),
		"-maxrate", fmt.Sprintf("%dk", videoBitrateK*2),
		"-bufsize", fmt.Sprintf("%dk", videoBitrateK*4),
	)
	if audioInputIdx >= 0 {
		// Re-encode the mp3 to AAC mono so the mp4 container is
		// universally playable; mp3-in-mp4 works in some players and
		// fails silently in others.
		args = append(args,
			"-c:a", "aac",
			"-b:a", fmt.Sprintf("%dk", audioBitrateK),
			"-ac", "1")
	}
	// -t bounds the output duration as a belt-and-braces safety net on top
	// of the color filter's d= — if any filter accidentally extends past
	// the meeting end, ffmpeg stops here regardless.
	durationSec := float64(plan.totalMS) / 1000.0
	args = append(args, "-t", fmt.Sprintf("%.3f", durationSec))
	// -progress pipe:1 + -nostats feed structured progress lines into
	// stdout (one block per second). The watchdog reads them to publish
	// "rendering t=12:34 / 58:30" to the host UI and to know the process
	// is still alive.
	args = append(args, "-progress", "pipe:1", "-nostats")
	args = append(args, "-movflags", "+faststart", out)
	return args
}

// minRealDurationMS is the floor for a useful input. Egress webhooks
// occasionally write recording_files rows with `duration_ms` borrowed from
// the meeting timeline rather than the actual track (we have seen 53-minute
// duration_ms on a 4-second screen-share file). Anything genuinely shorter
// than this is either a stub the egress wrote during a refresh or a track
// that never produced frames — feeding either to the filter graph has
// caused ffmpeg to deadlock. The threshold is the same for every kind: 3
// seconds is below "useful clip", above "noise".
const minRealDurationMS int64 = 3000

// ffprobeDurationMS asks ffprobe for the real container-reported duration
// of one downloaded input. Used as the truth source for the sanitizer step
// that runs *after* download — DB metadata from the egress is unreliable,
// the file on disk is not. Returns 0 + error when the file is unreadable
// or has no duration metadata (corrupt header, zero-byte capture).
func ffprobeDurationMS(ctx context.Context, ffprobePath, path string) (int64, error) {
	if ffprobePath == "" {
		ffprobePath = "ffprobe"
	}
	cmd := exec.CommandContext(ctx, ffprobePath,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=nw=1:nk=1",
		path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("ffprobe %s: %w: %s",
			path, err, truncate(stderr.String(), 200))
	}
	s := strings.TrimSpace(stdout.String())
	if s == "" || s == "N/A" {
		return 0, fmt.Errorf("ffprobe %s: no duration", path)
	}
	sec, err := strconv.ParseFloat(s, 64)
	if err != nil || sec < 0 {
		return 0, fmt.Errorf("ffprobe %s: parse %q: %w", path, s, err)
	}
	return int64(sec * 1000), nil
}

// runFFmpegWithWatchdog runs an ffmpeg invocation under two safety nets:
//
//  1. progress publisher — reads `-progress pipe:1` lines from stdout and
//     refreshes the job's stage/message with current encoder t= and the
//     percentage inside [progressFromPct, progressToPct].
//  2. output watchdog — polls outPath every progressWatchdogInterval; if
//     the file size doesn't grow for progressWatchdogStaleAfter, the
//     process is force-killed and the job fails with a clear "stuck"
//     error. There is no overall jobTimeout: long-but-honest renders
//     finish.
//
// ffmpeg's stderr is captured and surfaced on failure — its filtergraph
// error messages are the only useful diagnostic if a render goes wrong.
func (s *Service) runFFmpegWithWatchdog(parentCtx context.Context, jobID uuid.UUID, args []string, outPath string, totalMS int64, progressFromPct, progressToPct int) error {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	s.log.Info("composite ffmpeg cmd", "argv", append([]string{s.ffmpeg}, args...))
	cmd := exec.CommandContext(ctx, s.ffmpeg, args...)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("ffmpeg stdout pipe: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("ffmpeg start: %w", err)
	}

	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		s.scanFFmpegProgress(ctx, stdout, jobID, totalMS, progressFromPct, progressToPct)
	}()

	stuck := make(chan struct{})
	watchdogStop := make(chan struct{})
	go s.runOutputWatchdog(outPath, stuck, watchdogStop)

	cmdErr := make(chan error, 1)
	go func() { cmdErr <- cmd.Wait() }()

	var killedByWatchdog bool
	select {
	case err = <-cmdErr:
		close(watchdogStop)
	case <-stuck:
		killedByWatchdog = true
		close(watchdogStop)
		_ = cmd.Process.Kill()
		err = <-cmdErr
	}
	<-progressDone

	if killedByWatchdog {
		return fmt.Errorf(
			"ffmpeg killed by watchdog: no output growth for %s (stderr: %s)",
			progressWatchdogStaleAfter, truncate(stderr.String(), 400))
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, truncate(stderr.String(), 800))
	}
	return nil
}

// scanFFmpegProgress reads `-progress pipe:1` lines and publishes the
// encoder's current t= to the host UI. The stream is key=value lines and a
// `progress=continue` / `progress=end` marker per block; one block per second.
// Best-effort: any parse trouble is shrugged off — progress reporting must
// never fail the render itself.
func (s *Service) scanFFmpegProgress(ctx context.Context, r io.Reader, jobID uuid.UUID, totalMS int64, fromPct, toPct int) {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 0, 4096), 64*1024)
	var lastOutMS int64
	var lastPublish time.Time
	for scan.Scan() {
		line := scan.Text()
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key, val := line[:eq], line[eq+1:]
		if key != "out_time_us" && key != "out_time_ms" {
			continue
		}
		// ffmpeg's keys are confusing: out_time_us is microseconds
		// (newer builds) or sometimes milliseconds (older builds labelled
		// out_time_ms). Both are large; we want a milliseconds figure on
		// the meeting timeline.
		n, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
		if err != nil || n < 0 {
			continue
		}
		ms := n / 1000
		if ms == lastOutMS {
			continue
		}
		lastOutMS = ms
		// Don't spam the DB — at most one update per second.
		if time.Since(lastPublish) < time.Second {
			continue
		}
		lastPublish = time.Now()
		pct := mapProgress(ms, totalMS, fromPct, toPct)
		s.publishStage(ctx, jobID, StageRendering, formatRenderProgress(ms, totalMS), pct)
	}
}

// mapProgress turns a (current, total) ms pair into a percentage on a
// [fromPct, toPct] band. Used so the rendering stage occupies a known slice
// of the host UI progress bar rather than its own 0-100 scale.
func mapProgress(currentMS, totalMS int64, fromPct, toPct int) int {
	if totalMS <= 0 || toPct <= fromPct {
		return fromPct
	}
	if currentMS >= totalMS {
		return toPct
	}
	span := toPct - fromPct
	return fromPct + int((currentMS*int64(span))/totalMS)
}

func formatRenderProgress(currentMS, totalMS int64) string {
	if totalMS <= 0 {
		return fmt.Sprintf("ffmpeg t=%s", formatHMS(currentMS))
	}
	return fmt.Sprintf("ffmpeg t=%s / %s", formatHMS(currentMS), formatHMS(totalMS))
}

func formatHMS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := ms / 1000
	h := total / 3600
	m := (total / 60) % 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// runOutputWatchdog kills the render when its output file stops growing for
// progressWatchdogStaleAfter. It is the only liveness check on the render —
// there is no overall jobTimeout, so a slow-but-honest run completes.
//
// The watchdog never reports "stuck" until it has seen the file exist and
// grow at least once — without that, the initial seconds of an ffmpeg run
// (codec init, filter graph setup) would look stuck.
func (s *Service) runOutputWatchdog(outPath string, stuck chan<- struct{}, stop <-chan struct{}) {
	ticker := time.NewTicker(progressWatchdogInterval)
	defer ticker.Stop()
	var lastSize int64 = -1
	var lastGrowth time.Time
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		info, err := os.Stat(outPath)
		if err != nil {
			// Output doesn't exist yet — that's normal during codec
			// init. Reset the growth clock so we don't immediately
			// declare a process stuck on its setup phase.
			lastGrowth = time.Now()
			continue
		}
		size := info.Size()
		if size > lastSize {
			lastSize = size
			lastGrowth = time.Now()
			continue
		}
		if lastGrowth.IsZero() {
			lastGrowth = time.Now()
			continue
		}
		if time.Since(lastGrowth) >= progressWatchdogStaleAfter {
			s.log.Warn("composite watchdog: output file is not growing — killing ffmpeg",
				"out", outPath, "size", size, "stale_for", time.Since(lastGrowth))
			select {
			case stuck <- struct{}{}:
			default:
			}
			return
		}
	}
}

// buildFilter produces the -filter_complex graph for a plan.
//
// Layout v1 — deliberately simple:
//   - black canvas at the plan's resolution;
//   - cameras laid out in a sqrt-based grid (1x1, 2x1, 2x2, 3x2, 3x3 …) for
//     the whole meeting; each camera is tpad-padded at the start so a late
//     joiner shows black until they actually appear;
//   - each screen-share overlays full-canvas over the grid during its
//     own interval (overlay=enable='between(t,S,E)') — when shaaring is
//     active it covers the grid; when not, the grid shows through;
//   - all microphone tracks are adelay-ed to the meeting timeline and amix-ed
//     into one stream — audio plays back from every speaker regardless of
//     who is visible (a screen-share doesn't silence anyone).
func buildFilter(p *renderPlan) string {
	var b strings.Builder

	// Black canvas as the base layer, bounded to the meeting's total
	// duration. The color source is otherwise infinite — without d= it
	// keeps generating frames after every overlay has ended and ffmpeg
	// renders forever instead of stopping at the meeting end.
	durationSec := float64(p.totalMS) / 1000.0
	fmt.Fprintf(&b, "color=c=black:s=%dx%d:r=%d:d=%.3f[base];",
		p.canvasW, p.canvasH, fpsOut, durationSec)

	// Per-camera: normalise the capture's own timestamps first, then pad it
	// onto the meeting timeline. This also protects re-renders of legacy direct
	// WebM captures whose PTS could jump after simulcast/track churn; doing
	// tpad before PTS reset has produced "black until the next participant
	// joins" renders because the synthetic black padding became the visible
	// part of the overlay window.
	positions := gridPositions(len(p.cams), p.canvasW, p.canvasH)
	for j, idx := range p.cams {
		appendVideoTrackFilter(&b, idx, p.inputs[idx], positions[j].w, positions[j].h, fmt.Sprintf("cam%d", j))
	}

	// Build the grid by overlaying each camera onto the base in order.
	// eof_action=repeat: camera captures sometimes stop producing frames
	// before LiveKit finalises the container (most often around screen-share
	// start/stop or client renegotiation). Repeating the latest decoded frame
	// is a better recording fallback than replacing the participant tile with
	// black while the track's nominal interval is still active.
	last := "base"
	for j, idx := range p.cams {
		startSec := secsFloat(p.inputs[idx].offsetMS)
		endSec := secsFloat(p.inputs[idx].offsetMS + p.inputs[idx].durationMS)
		next := fmt.Sprintf("g%d", j)
		fmt.Fprintf(&b,
			"[%s][cam%d]overlay=%d:%d:enable='between(t,%.3f,%.3f)':eof_action=repeat:repeatlast=1[%s];",
			last, j, positions[j].x, positions[j].y, startSec, endSec, next)
		last = next
	}

	// Screen shares: scale to the full canvas, overlay during their interval.
	// eof_action=pass + repeatlast=0 makes the grid come back immediately once
	// the share file ends instead of holding a stale/black share frame.
	for j, idx := range p.screens {
		appendVideoTrackFilter(&b, idx, p.inputs[idx], p.canvasW, p.canvasH, fmt.Sprintf("s%d", j))
		startSec := secsFloat(p.inputs[idx].offsetMS)
		endSec := secsFloat(p.inputs[idx].offsetMS + p.inputs[idx].durationMS)
		next := fmt.Sprintf("sh%d", j)
		fmt.Fprintf(&b,
			"[%s][s%d]overlay=0:0:enable='between(t,%.3f,%.3f)':eof_action=pass:repeatlast=0[%s];",
			last, j, startSec, endSec, next)
		last = next
	}

	// Final video label. The audio is *not* part of this filter graph —
	// the video render's audio comes from the pre-rendered composite.mp3,
	// muxed in as a separate ffmpeg input (see buildVideoFFmpegArgs).
	// Mixing audio inside the filter chain repeatedly produced "user 2
	// inaudible" mixes under various Opus channel-layout edge cases; the
	// pre-mixed mp3 is the one audio source we trust to be correct.
	fmt.Fprintf(&b, "[%s]format=yuv420p[vout]", last)
	return b.String()
}

func appendVideoTrackFilter(b *strings.Builder, inputIdx int, in renderInput, w, h int, label string) {
	trackDurationMS := in.offsetMS + in.durationMS
	if trackDurationMS < 0 {
		trackDurationMS = 0
	}
	fmt.Fprintf(b,
		"[%d:v]settb=AVTB,setpts=PTS-STARTPTS,fps=%d,scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black,tpad=start_duration=%s:start_mode=add:color=black,trim=duration=%s,setpts=PTS-STARTPTS[%s];",
		inputIdx, fpsOut, w, h, w, h, secs(in.offsetMS), secs(trackDurationMS), label)
}

// gridCell is one slot of the camera grid on the output canvas.
type gridCell struct{ x, y, w, h int }

// gridPositions returns the cell rectangles for n cameras on a wxh canvas,
// laid out in the smallest near-square grid that fits them all.
func gridPositions(n, w, h int) []gridCell {
	if n == 0 {
		return nil
	}
	cols := int(math.Ceil(math.Sqrt(float64(n))))
	rows := int(math.Ceil(float64(n) / float64(cols)))
	cellW := w / cols
	cellH := h / rows
	out := make([]gridCell, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, gridCell{
			x: (i % cols) * cellW,
			y: (i / cols) * cellH,
			w: cellW,
			h: cellH,
		})
	}
	return out
}

// secs formats milliseconds as a seconds string for ffmpeg filter args.
func secs(ms int64) string {
	return fmt.Sprintf("%.3f", float64(ms)/1000.0)
}

func secsFloat(ms int64) float64 { return float64(ms) / 1000.0 }
