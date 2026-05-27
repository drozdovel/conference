package transcription

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Per-participant recording tracks are mostly silence: each captures one
// speaker while everyone else is muted on that track. Whisper decodes audio in
// 30-second windows and abandons a window early when it opens on silence, so
// real speech later in the window is never transcribed — which is how a
// recording with clearly audible speech comes back as a few words of nonsense.
// stripSilence cuts the silence out first so Whisper only ever sees speech, and
// records how to map the result back onto the original timeline.
const (
	// silenceNoiseFloor: audio quieter than this counts as silence. Set very
	// low on purpose — even the faintest speech must survive, so only near-dead
	// air (a muted mic, true digital silence) is ever cut. Quiet words, breaths
	// and room tone all sit above this and are kept. The hallucination filter
	// (filter.go) is the backstop for any silence that slips through.
	silenceNoiseFloor = "-60dB"
	// silenceMinDuration: a quiet stretch is only cut once it runs at least
	// this long (seconds). With the noise floor this low only genuine dead air
	// trips silencedetect — the natural pauses of speech keep room tone above
	// the floor and are never seen as silence — so a 1s minimum is plenty.
	silenceMinDuration = 1.0
	// minSpeechDuration: a speech span shorter than this (seconds) is a click or
	// a breath, not a word, and is dropped.
	minSpeechDuration = 0.1
	// speechPadding: kept on each side of every speech span so quiet word
	// onsets and tails are not clipped and Whisper still sees gaps between
	// utterances.
	speechPadding = 0.3
	// gapPaddingSeconds: a silent buffer inserted between adjacent speech
	// spans when concatenating, so Whisper treats two phrases that were
	// far apart in the original recording as two utterances rather than
	// one. Without it the compacted audio looks like one continuous
	// stream of speech and Whisper happily returns a single segment whose
	// timestamp points at the *first* phrase — the second phrase ends up
	// stamped at a moment it was not actually said.
	gapPaddingSeconds = 0.6
	// minSilenceStripInputDuration: short clips are better sent as their
	// original OGG/Opus. The silence stripper exists to rescue Whisper's
	// 30-second windows from long silent lead-ins; on short captures the
	// extra WAV transcode can make Groq's whisper-large-v3 collapse into
	// placeholder text such as "...".
	minSilenceStripInputDuration = 30.0
	// minSilenceStripSavedDuration: even on longer clips, skip stripping
	// when it would barely shorten the file. Re-encoding without a real
	// silence reduction only adds risk and cost.
	minSilenceStripSavedDuration = 3.0
	// maxSilenceStripRetainedRatio: require at least 20% reduction before
	// replacing the original capture with the compacted WAV.
	maxSilenceStripRetainedRatio = 0.8
	// maxChunkBytes caps every per-request audio payload. Whisper providers
	// (Groq, OpenAI) reject uploads above ~25 MB with HTTP 413; we keep a
	// safety margin for the multipart form overhead.
	maxChunkBytes = 20 << 20
	// wavBytesPerSecond is the data rate of pcm_s16le 16 kHz mono — the
	// output of trimToSpans. Used to estimate a batch's final WAV size from
	// its compacted-speech duration.
	wavBytesPerSecond = 16000 * 2
)

// errNoSpeech reports that an audio file held no speech worth transcribing.
var errNoSpeech = errors.New("audio contains no speech")

// audioChunk is one piece of audio ready for a single transcription API call.
// regions maps every timestamp inside this chunk back onto the original
// recording's timeline; an empty regions slice means the chunk's clock
// equals the original's (used when the original audio is forwarded as one
// piece without silence stripping).
type audioChunk struct {
	filename string
	audio    []byte
	regions  []speechRegion
}

// span is a [start, end] stretch of time, in seconds.
type span struct {
	start float64
	end   float64
}

// speechRegion maps one span of the silence-stripped audio back onto the
// original recording's timeline.
type speechRegion struct {
	compactStart float64 // seconds into the silence-stripped audio
	origStart    float64 // seconds into the original recording
	dur          float64 // span length in seconds
}

// prepareChunks turns a per-participant audio capture into one or more
// transcription-ready chunks that each fit under maxChunkBytes (provider
// upload limit). Two paths share the result type:
//
//   - silence-stripped WAV: every chunk is one ffmpeg-built pcm_s16le 16 kHz
//     mono WAV whose [start, end] segments were batched so the encoded WAV
//     does not exceed the byte budget. Each chunk's regions map its own
//     compact clock onto the original recording.
//   - OGG passthrough: when stripping would not materially help (short or
//     mostly-speech captures), the original OGG/Opus is sent unchanged when
//     it already fits; otherwise it is sliced losslessly with `-c:a copy`
//     into time-equal pieces, each carrying a single region for the
//     compact -> original mapping.
//
// Returns errNoSpeech when the capture holds no speech worth transcribing.
// Any other error means the caller should fall back to sending the original
// audio as a single best-effort request.
func prepareChunks(ctx context.Context, audio []byte) ([]audioChunk, error) {
	silences, duration, err := detectSilence(ctx, audio)
	if err != nil {
		return nil, err
	}
	spans := padAndMerge(speechSpans(silences, duration), duration)
	if len(spans) == 0 {
		return nil, errNoSpeech
	}
	if !shouldStripSilence(spans, duration) {
		return chunkOgg(ctx, audio, duration)
	}
	return chunkStrippedWav(ctx, audio, spans)
}

// chunkStrippedWav slices the speech spans into batches whose compacted WAV
// stays under maxChunkBytes, then renders one WAV per batch with the existing
// silence-stripping pipeline. Each chunk's regions describe its own compact
// clock — so utterance timestamps from that chunk map directly onto the
// original recording.
func chunkStrippedWav(ctx context.Context, audio []byte, spans []span) ([]audioChunk, error) {
	batches := splitSpansForChunks(spans, maxChunkBytes, wavBytesPerSecond, gapPaddingSeconds)
	chunks := make([]audioChunk, 0, len(batches))
	for _, batch := range batches {
		trimmed, err := trimToSpans(ctx, audio, batch)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, audioChunk{
			filename: "audio.wav",
			audio:    trimmed,
			regions:  regionsOf(batch),
		})
	}
	return chunks, nil
}

// chunkOgg forwards the original capture untouched when it already fits the
// per-request budget, and otherwise slices it losslessly (`ffmpeg -c:a copy`)
// into time-equal pieces. Each piece carries a single region that anchors its
// internal clock at its position on the original recording.
func chunkOgg(ctx context.Context, audio []byte, duration float64) ([]audioChunk, error) {
	if len(audio) <= maxChunkBytes {
		return []audioChunk{{filename: "audio.ogg", audio: audio}}, nil
	}
	n := (len(audio) + maxChunkBytes - 1) / maxChunkBytes
	chunkDur := duration / float64(n)
	chunks := make([]audioChunk, 0, n)
	for i := 0; i < n; i++ {
		start := chunkDur * float64(i)
		end := chunkDur * float64(i+1)
		if i == n-1 {
			end = duration
		}
		sliced, err := sliceOgg(ctx, audio, start, end)
		if err != nil {
			return nil, fmt.Errorf("slice ogg chunk %d/%d: %w", i+1, n, err)
		}
		chunks = append(chunks, audioChunk{
			filename: "audio.ogg",
			audio:    sliced,
			regions:  []speechRegion{{compactStart: 0, origStart: start, dur: end - start}},
		})
	}
	return chunks, nil
}

// splitSpansForChunks packs speech spans into batches such that each batch's
// compacted WAV stays at or below maxBytes. The size of a batch matches
// compactedDuration: spans plus one gapSeconds of inserted silence between
// adjacent spans (trimToSpans pads the gaps so Whisper hears two phrases
// instead of one). A single span larger than the per-chunk budget is itself
// sliced into time-aligned sub-spans — a rare case (only continuous speech
// without any silence longer than the per-chunk seconds budget) where a word
// may straddle a sub-span boundary.
func splitSpansForChunks(spans []span, maxBytes, bytesPerSecond int, gapSeconds float64) [][]span {
	if len(spans) == 0 {
		return nil
	}
	maxSeconds := float64(maxBytes) / float64(bytesPerSecond)
	var (
		batches []([]span)
		current []span
		filled  float64
	)
	flush := func() {
		if len(current) > 0 {
			batches = append(batches, current)
			current = nil
			filled = 0
		}
	}
	for _, sp := range spans {
		d := sp.end - sp.start
		if d > maxSeconds {
			flush()
			for cursor := sp.start; cursor < sp.end; {
				end := cursor + maxSeconds
				if end > sp.end {
					end = sp.end
				}
				batches = append(batches, []span{{cursor, end}})
				cursor = end
			}
			continue
		}
		add := d
		if len(current) > 0 {
			add += gapSeconds
		}
		if filled+add > maxSeconds {
			flush()
			current = []span{sp}
			filled = d
			continue
		}
		current = append(current, sp)
		filled += add
	}
	flush()
	return batches
}

func shouldStripSilence(spans []span, duration float64) bool {
	if duration < minSilenceStripInputDuration {
		return false
	}
	compacted := compactedDuration(spans)
	if duration-compacted < minSilenceStripSavedDuration {
		return false
	}
	return compacted/duration <= maxSilenceStripRetainedRatio
}

func compactedDuration(spans []span) float64 {
	var total float64
	for _, sp := range spans {
		total += sp.end - sp.start
	}
	if len(spans) > 1 {
		total += float64(len(spans)-1) * gapPaddingSeconds
	}
	return total
}

// regionsOf builds the compacted -> original timeline map for a set of speech
// spans concatenated in the stripped audio with gapPaddingSeconds of silence
// between adjacent spans (see concatGraph). Each region only describes a
// speech span — the inserted silence has no original counterpart and so
// occupies blank space in the compacted timeline between two regions.
func regionsOf(spans []span) []speechRegion {
	regions := make([]speechRegion, 0, len(spans))
	compact := 0.0
	for i, sp := range spans {
		if i > 0 {
			compact += gapPaddingSeconds
		}
		d := sp.end - sp.start
		regions = append(regions, speechRegion{
			compactStart: compact,
			origStart:    sp.start,
			dur:          d,
		})
		compact += d
	}
	return regions
}

// speechSpans returns the stretches of speech between the silences — the
// complement of the silent spans within [0, duration] — dropping any span too
// short to hold a word.
func speechSpans(silences []span, duration float64) []span {
	var spans []span
	cursor := 0.0
	for _, s := range silences {
		if s.start-cursor >= minSpeechDuration {
			spans = append(spans, span{cursor, s.start})
		}
		if s.end > cursor {
			cursor = s.end
		}
	}
	if duration-cursor >= minSpeechDuration {
		spans = append(spans, span{cursor, duration})
	}
	return spans
}

// padAndMerge widens every speech span by speechPadding on each side (clamped
// to the recording) and merges spans that then overlap, so word edges survive
// the cut and abutting utterances are not split apart.
func padAndMerge(spans []span, duration float64) []span {
	if len(spans) == 0 {
		return nil
	}
	merged := make([]span, 0, len(spans))
	cur := padSpan(spans[0], duration)
	for _, s := range spans[1:] {
		p := padSpan(s, duration)
		if p.start <= cur.end {
			cur = span{cur.start, max(cur.end, p.end)}
			continue
		}
		merged = append(merged, cur)
		cur = p
	}
	return append(merged, cur)
}

func padSpan(s span, duration float64) span {
	start := s.start - speechPadding
	if start < 0 {
		start = 0
	}
	end := s.end + speechPadding
	if end > duration {
		end = duration
	}
	return span{start, end}
}

// remapTime maps a timestamp (seconds) on the silence-stripped clock back onto
// the original recording. With no regions — stripping was skipped — it is the
// identity, so callers need no special case.
func remapTime(regions []speechRegion, t float64) float64 {
	return remapTimestamp(regions, t).seconds
}

// wavFilename swaps a filename's extension for .wav; the silence-stripped audio
// is re-encoded to WAV, so the provider must see a matching name.
func wavFilename(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	if name == "" {
		return "audio.wav"
	}
	return name + ".wav"
}

var (
	reProgressTime = regexp.MustCompile(`time=(\d+):(\d+):([\d.]+)`)
	reSilenceStart = regexp.MustCompile(`silence_start:\s*(-?[\d.]+)`)
	reSilenceEnd   = regexp.MustCompile(`silence_end:\s*(-?[\d.]+)`)
)

// detectSilence runs ffmpeg's silencedetect over the audio and returns the
// silent spans together with the recording's total duration.
func detectSilence(ctx context.Context, audio []byte) ([]span, float64, error) {
	filter := fmt.Sprintf("silencedetect=noise=%s:d=%g", silenceNoiseFloor, silenceMinDuration)
	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-nostdin",
		"-i", "pipe:0", "-af", filter, "-f", "null", "-")
	cmd.Stdin = bytes.NewReader(audio)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, 0, fmt.Errorf("ffmpeg silencedetect: %w", err)
	}
	report := stderr.String()

	duration, err := parseDuration(report)
	if err != nil {
		return nil, 0, err
	}
	return parseSilences(report, duration), duration, nil
}

// parseDuration reads the total audio duration from ffmpeg's progress output.
// ffmpeg cannot report a Duration header for a stream piped in on stdin (it is
// not seekable), but its final progress line carries the processed time, which
// equals the full duration once the whole stream has been read.
func parseDuration(report string) (float64, error) {
	matches := reProgressTime.FindAllStringSubmatch(report, -1)
	if len(matches) == 0 {
		return 0, errors.New("ffmpeg reported no processed time")
	}
	last := matches[len(matches)-1]
	h, _ := strconv.ParseFloat(last[1], 64)
	min, _ := strconv.ParseFloat(last[2], 64)
	sec, _ := strconv.ParseFloat(last[3], 64)
	duration := h*3600 + min*60 + sec
	if duration <= 0 {
		return 0, errors.New("ffmpeg reported zero duration")
	}
	return duration, nil
}

// parseSilences pairs the silence_start / silence_end lines of a silencedetect
// report. A silence still open at end of file is closed at the duration.
func parseSilences(report string, duration float64) []span {
	starts := reSilenceStart.FindAllStringSubmatch(report, -1)
	ends := reSilenceEnd.FindAllStringSubmatch(report, -1)
	silences := make([]span, 0, len(starts))
	for i, m := range starts {
		start, _ := strconv.ParseFloat(m[1], 64)
		end := duration
		if i < len(ends) {
			if e, err := strconv.ParseFloat(ends[i][1], 64); err == nil {
				end = e
			}
		}
		silences = append(silences, span{start, end})
	}
	return silences
}

// trimToSpans extracts the given spans from the audio and concatenates them
// into a single gapless 16 kHz mono WAV.
func trimToSpans(ctx context.Context, audio []byte, spans []span) ([]byte, error) {
	tmp, err := os.CreateTemp("", "transcribe-*.wav")
	if err != nil {
		return nil, fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close temp file: %w", err)
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-nostdin", "-y",
		"-i", "pipe:0", "-filter_complex", concatGraph(spans), "-map", "[out]",
		"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", "-f", "wav", tmpName)
	cmd.Stdin = bytes.NewReader(audio)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg trim: %w (%s)", err, truncate(stderr.String(), 200))
	}

	trimmed, err := os.ReadFile(tmpName)
	if err != nil {
		return nil, fmt.Errorf("read trimmed audio: %w", err)
	}
	if len(trimmed) == 0 {
		return nil, errors.New("ffmpeg produced empty audio")
	}
	return trimmed, nil
}

// sliceOgg extracts [start, end] seconds of an OGG/Opus capture without
// re-encoding (`-c:a copy`), so audio quality is preserved bit-for-bit and the
// slice cost is just packet repackaging. Cut accuracy is one Opus packet
// (~20 ms): a word that straddles the boundary may land in either chunk.
func sliceOgg(ctx context.Context, audio []byte, start, end float64) ([]byte, error) {
	if end <= start {
		return nil, fmt.Errorf("invalid slice range [%.3f, %.3f]", start, end)
	}
	tmp, err := os.CreateTemp("", "ogg-slice-*.ogg")
	if err != nil {
		return nil, fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(audio); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("write temp audio: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close temp audio: %w", err)
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-nostdin", "-y",
		"-ss", fmt.Sprintf("%.3f", start),
		"-t", fmt.Sprintf("%.3f", end-start),
		"-i", tmpName,
		"-c:a", "copy", "-f", "ogg", "pipe:1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg slice ogg: %w (%s)", err, truncate(stderr.String(), 200))
	}
	if stdout.Len() == 0 {
		return nil, errors.New("ffmpeg produced empty audio")
	}
	return stdout.Bytes(), nil
}

// extractAudio strips the audio out of a video file as a compact mono MP3 —
// the upload for "composite" transcription mode, which sends the meeting's
// composite-video audio as a single file to the diarizing provider.
func extractAudio(ctx context.Context, video []byte) ([]byte, error) {
	tmp, err := os.CreateTemp("", "composite-*.mp4")
	if err != nil {
		return nil, fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(video); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("write temp video: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close temp video: %w", err)
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-nostdin", "-y",
		"-i", tmpName, "-vn", "-ac", "1", "-c:a", "libmp3lame", "-b:a", "64k",
		"-f", "mp3", "pipe:1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg extract audio: %w (%s)", err, truncate(stderr.String(), 200))
	}
	if stdout.Len() == 0 {
		return nil, errors.New("ffmpeg produced empty audio")
	}
	return stdout.Bytes(), nil
}

// concatGraph builds an ffmpeg filter_complex that trims each span from the
// input and concatenates them in order onto one output pad named [out],
// inserting gapPaddingSeconds of silence between adjacent spans. The padding
// is what gives Whisper a phrasing cue: without it the two phrases of a
// quiet speaker that were 25 seconds apart in the original recording look
// adjacent to the model and come back as a single segment timestamped at
// the first phrase — see regionsOf for the matching timeline accounting.
func concatGraph(spans []span) string {
	var g strings.Builder
	for i, s := range spans {
		fmt.Fprintf(&g, "[0:a]atrim=start=%.3f:end=%.3f,asetpts=N/SR/TB[s%d];",
			s.start, s.end, i)
	}
	gaps := len(spans) - 1
	if gaps > 0 {
		// One silent source split N-1 ways so every gap between spans
		// gets its own pad — concat refuses to read the same labelled
		// pad twice. asplit's outputs are independent streams of the
		// same content.
		fmt.Fprintf(&g,
			"anullsrc=channel_layout=mono:sample_rate=48000,atrim=duration=%.3f,asetpts=N/SR/TB",
			gapPaddingSeconds)
		if gaps == 1 {
			g.WriteString("[gap0];")
		} else {
			g.WriteString(",asplit=")
			fmt.Fprintf(&g, "%d", gaps)
			for i := 0; i < gaps; i++ {
				fmt.Fprintf(&g, "[gap%d]", i)
			}
			g.WriteString(";")
		}
	}
	totalParts := len(spans) + gaps
	for i := range spans {
		fmt.Fprintf(&g, "[s%d]", i)
		if i < gaps {
			fmt.Fprintf(&g, "[gap%d]", i)
		}
	}
	fmt.Fprintf(&g, "concat=n=%d:v=0:a=1[out]", totalParts)
	return g.String()
}
