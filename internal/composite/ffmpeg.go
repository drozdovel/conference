package composite

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/botassist/conference/internal/recording"
)

// Output encoding defaults. 24 fps everywhere; 720p grid, 1080p when a screen
// share is present in the meeting (the simplification the host requested —
// see deploy/wireguard/README.md context and the recording design discussion).
const (
	fpsOut          = 24
	gridCanvasW     = 1280
	gridCanvasH     = 720
	shareCanvasW   = 1920
	shareCanvasH   = 1080
	videoBitrateK   = 1500 // kbps target for libx264
	audioBitrateK   = 128
	x264Preset      = "veryfast"
	x264CRF         = "23"
)

// renderInput is one ffmpeg input — a single captured track with its
// position on the meeting timeline.
type renderInput struct {
	file       recording.File
	localPath  string
	offsetMS   int64 // ms after the meeting's earliest captured frame
	durationMS int64
}

// renderPlan groups the ffmpeg inputs by role and carries the canvas size +
// timeline metadata the filtergraph needs.
type renderPlan struct {
	inputs   []renderInput // all inputs, in ffmpeg index order
	cams     []int         // indices into inputs
	screens  []int
	audios   []int
	canvasW  int
	canvasH  int
	origin   time.Time
	totalMS  int64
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
		if dur < 0 {
			dur = 0
		}
		idx := len(plan.inputs)
		plan.inputs = append(plan.inputs, renderInput{
			file: f, offsetMS: offset, durationMS: dur,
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

	// Any input we couldn't derive a duration for — stretch its assumed
	// extent to the meeting's end. This matters for screen-share overlays:
	// without it, the enable expression collapses to between(t,X,X) and
	// the overlay never appears. overlay's eof_action=pass cleanly hides
	// the overlay once the actual file's frames run out, so over-claiming
	// the window is safe and the user sees the screen-share for as long
	// as it actually has content.
	for i := range plan.inputs {
		if plan.inputs[i].durationMS <= 0 {
			plan.inputs[i].durationMS = plan.totalMS - plan.inputs[i].offsetMS
			if plan.inputs[i].durationMS < 0 {
				plan.inputs[i].durationMS = 0
			}
		}
	}
	return plan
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

// runFFmpeg builds and runs the ffmpeg command for one render plan. ffmpeg's
// stderr is captured and surfaced on failure — its filtergraph error messages
// are the only useful diagnostic if a render goes wrong.
func (s *Service) runFFmpeg(ctx context.Context, plan *renderPlan, out string) error {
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
	args = append(args, "-filter_complex", buildFilter(plan))

	args = append(args, "-map", "[vout]")
	if plan.hasAudio() {
		args = append(args, "-map", "[aout]")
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
	if plan.hasAudio() {
		args = append(args, "-c:a", "aac", "-b:a", fmt.Sprintf("%dk", audioBitrateK))
	}
	// -t bounds the output duration as a belt-and-braces safety net on top
	// of the color filter's d= — if any filter accidentally extends past
	// the meeting end (overlay chains, amix=duration=longest interacting
	// with bounded video) ffmpeg stops here regardless.
	durationSec := float64(plan.totalMS) / 1000.0
	args = append(args, "-t", fmt.Sprintf("%.3f", durationSec))
	args = append(args, "-movflags", "+faststart", out)

	// Log the command line at INFO so a wrong filter is reproducible by
	// running the same args by hand. Quoting -filter_complex (which has
	// spaces and special chars) is left as the operator's job — the slice
	// itself shows exactly what was passed to exec.
	s.log.Info("composite ffmpeg cmd", "argv", append([]string{s.ffmpeg}, args...))

	cmd := exec.CommandContext(ctx, s.ffmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, truncate(stderr.String(), 800))
	}
	return nil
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

	// Per-camera: tpad to the meeting start, scale to the grid cell, reset PTS.
	positions := gridPositions(len(p.cams), p.canvasW, p.canvasH)
	for j, idx := range p.cams {
		fmt.Fprintf(&b,
			"[%d:v]tpad=start_duration=%s:start_mode=add:color=black,scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black,setpts=PTS-STARTPTS[cam%d];",
			idx, secs(p.inputs[idx].offsetMS),
			positions[j].w, positions[j].h, positions[j].w, positions[j].h,
			j)
	}

	// Build the grid by overlaying each camera onto the base in order.
	last := "base"
	for j := range p.cams {
		next := fmt.Sprintf("g%d", j)
		fmt.Fprintf(&b, "[%s][cam%d]overlay=%d:%d[%s];",
			last, j, positions[j].x, positions[j].y, next)
		last = next
	}

	// Screen shares: scale to the full canvas, overlay during their interval.
	// eof_action=pass keeps the chain flowing once the screenshare file ends.
	for j, idx := range p.screens {
		fmt.Fprintf(&b,
			"[%d:v]tpad=start_duration=%s:start_mode=add:color=black,scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black,setpts=PTS-STARTPTS[s%d];",
			idx, secs(p.inputs[idx].offsetMS),
			p.canvasW, p.canvasH, p.canvasW, p.canvasH, j)
		startSec := secsFloat(p.inputs[idx].offsetMS)
		endSec := secsFloat(p.inputs[idx].offsetMS + p.inputs[idx].durationMS)
		next := fmt.Sprintf("sh%d", j)
		fmt.Fprintf(&b,
			"[%s][s%d]overlay=0:0:enable='between(t,%.3f,%.3f)':eof_action=pass[%s];",
			last, j, startSec, endSec, next)
		last = next
	}

	// Final video label.
	fmt.Fprintf(&b, "[%s]format=yuv420p[vout]", last)

	if len(p.audios) > 0 {
		b.WriteString(";")
		for j, idx := range p.audios {
			fmt.Fprintf(&b, "[%d:a]adelay=%d:all=1[a%d];", idx, p.inputs[idx].offsetMS, j)
		}
		// amix=inputs=1 is a no-op that has been observed dropping the
		// audio entirely in some ffmpeg builds; pipe single-track audio
		// straight to [aout] instead. Use amix only when there really are
		// multiple microphones to mix.
		if len(p.audios) == 1 {
			fmt.Fprintf(&b, "[a0]anull[aout]")
		} else {
			for j := range p.audios {
				fmt.Fprintf(&b, "[a%d]", j)
			}
			fmt.Fprintf(&b, "amix=inputs=%d:duration=longest:normalize=0[aout]", len(p.audios))
		}
	}
	return b.String()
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
