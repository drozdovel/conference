package transcription

import (
	"math"
	"testing"
)

const eps = 1e-6

func approx(a, b float64) bool { return math.Abs(a-b) < eps }

func spansEqual(a, b []span) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !approx(a[i].start, b[i].start) || !approx(a[i].end, b[i].end) {
			return false
		}
	}
	return true
}

func TestSpeechSpans(t *testing.T) {
	tests := []struct {
		name     string
		silences []span
		duration float64
		want     []span
	}{
		{
			name:     "complement of interior silences",
			silences: []span{{0, 1}, {5, 8}},
			duration: 10,
			want:     []span{{1, 5}, {8, 10}},
		},
		{
			name:     "no silence yields the whole file",
			silences: nil,
			duration: 10,
			want:     []span{{0, 10}},
		},
		{
			name:     "sub-minimum gaps between silences are dropped",
			silences: []span{{0, 1}, {1.05, 2}},
			duration: 2,
			want:     nil,
		},
		{
			name:     "file ending in silence has no trailing span",
			silences: []span{{2, 10}},
			duration: 10,
			want:     []span{{0, 2}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := speechSpans(tc.silences, tc.duration)
			if !spansEqual(got, tc.want) {
				t.Errorf("speechSpans() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPadAndMerge(t *testing.T) {
	tests := []struct {
		name  string
		spans []span
		dur   float64
		want  []span
	}{
		{
			name:  "well-separated spans keep their gap",
			spans: []span{{2, 3}, {5, 6}},
			dur:   10,
			want:  []span{{1.7, 3.3}, {4.7, 6.3}},
		},
		{
			name:  "spans that overlap once padded are merged",
			spans: []span{{2, 3}, {3.2, 4}},
			dur:   10,
			want:  []span{{1.7, 4.3}},
		},
		{
			name:  "padding is clamped to the recording bounds",
			spans: []span{{0.1, 4.9}},
			dur:   5,
			want:  []span{{0, 5}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := padAndMerge(tc.spans, tc.dur)
			if !spansEqual(got, tc.want) {
				t.Errorf("padAndMerge() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRemapTime(t *testing.T) {
	// Two speech spans, [1,5] and [8,10], laid end to end in the stripped audio
	// with gapPaddingSeconds of silence inserted between them — so the second
	// region starts at compactStart 4+gapPaddingSeconds.
	regions := regionsOf([]span{{1, 5}, {8, 10}})
	g := gapPaddingSeconds

	tests := []struct {
		name    string
		regions []speechRegion
		in      float64
		want    float64
	}{
		{"nil regions is the identity", nil, 7, 7},
		{"start of first region", regions, 0, 1},
		{"inside first region", regions, 2, 3},
		{"boundary maps to first region end", regions, 4, 5},
		{"inside second region", regions, 5 + g, 9},
		{"past the end clamps to last region", regions, 100, 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := remapTime(tc.regions, tc.in); !approx(got, tc.want) {
				t.Errorf("remapTime(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestRegionsOf(t *testing.T) {
	got := regionsOf([]span{{1, 5}, {8, 10}})
	want := []speechRegion{
		{compactStart: 0, origStart: 1, dur: 4},
		{compactStart: 4 + gapPaddingSeconds, origStart: 8, dur: 2},
	}
	if len(got) != len(want) {
		t.Fatalf("regionsOf() len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if !approx(got[i].compactStart, want[i].compactStart) ||
			!approx(got[i].origStart, want[i].origStart) ||
			!approx(got[i].dur, want[i].dur) {
			t.Errorf("region %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestShouldStripSilence(t *testing.T) {
	tests := []struct {
		name     string
		duration float64
		spans    []span
		want     bool
	}{
		{
			name:     "short clips use original ogg",
			duration: 12.37,
			spans:    []span{{0, 5.54}, {6.38, 12.37}},
			want:     false,
		},
		{
			name:     "long barely trimmed clips use original ogg",
			duration: 60,
			spans:    []span{{0, 57.5}},
			want:     false,
		},
		{
			name:     "long mostly silent clips are compacted",
			duration: 38.74,
			spans:    []span{{0, 5}, {10, 20}, {30, 35}},
			want:     true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldStripSilence(tc.spans, tc.duration); got != tc.want {
				t.Fatalf("shouldStripSilence() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		name    string
		report  string
		want    float64
		wantErr bool
	}{
		{"progress time line", "size=N/A time=00:00:38.74 bitrate=N/A speed=628x", 38.74, false},
		{"with hours", "time=01:02:03.50 bitrate=N/A", 3723.5, false},
		{"takes the last time", "time=00:00:01.00\nframe=2\ntime=00:00:38.74", 38.74, false},
		{"no time line", "nothing here", 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseDuration(tc.report)
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseDuration() err = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && !approx(got, tc.want) {
				t.Errorf("parseDuration() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseSilences(t *testing.T) {
	t.Run("pairs start and end lines", func(t *testing.T) {
		report := `[silencedetect @ 0x1] silence_start: 0
[silencedetect @ 0x1] silence_end: 1.039292 | silence_duration: 1.039292
[silencedetect @ 0x1] silence_start: 1.435062
[silencedetect @ 0x1] silence_end: 8.465583 | silence_duration: 7.030521`
		got := parseSilences(report, 38.75)
		want := []span{{0, 1.039292}, {1.435062, 8.465583}}
		if !spansEqual(got, want) {
			t.Errorf("parseSilences() = %v, want %v", got, want)
		}
	})

	t.Run("a silence still open at EOF closes at the duration", func(t *testing.T) {
		report := `[silencedetect @ 0x1] silence_start: 5.0
[silencedetect @ 0x1] silence_end: 6.0 | silence_duration: 1.0
[silencedetect @ 0x1] silence_start: 30.0`
		got := parseSilences(report, 38.75)
		want := []span{{5, 6}, {30, 38.75}}
		if !spansEqual(got, want) {
			t.Errorf("parseSilences() = %v, want %v", got, want)
		}
	})
}

// realReport is an actual ffmpeg silencedetect run at silenceMinDuration (audio
// piped on stdin, so there is no Duration header) over a per-participant
// recording whose speech transcribed correctly only after silence removal.
const realReport = `[silencedetect @ 0x1] silence_start: 1.435062
[silencedetect @ 0x1] silence_end: 8.465583 | silence_duration: 7.030521
[silencedetect @ 0x1] silence_start: 8.465708
[silencedetect @ 0x1] silence_end: 9.966208 | silence_duration: 1.5005
[silencedetect @ 0x1] silence_start: 12.695437
[silencedetect @ 0x1] silence_end: 14.466188 | silence_duration: 1.77075
[silencedetect @ 0x1] silence_start: 16.768562
[silencedetect @ 0x1] silence_end: 17.984396 | silence_duration: 1.215833
[silencedetect @ 0x1] silence_start: 18.364417
[silencedetect @ 0x1] silence_end: 19.844646 | silence_duration: 1.480229
[silencedetect @ 0x1] silence_start: 30.848229
[silencedetect @ 0x1] silence_end: 32.088646 | silence_duration: 1.240417
[silencedetect @ 0x1] silence_start: 32.147875
[silencedetect @ 0x1] silence_end: 38.740542 | silence_duration: 6.592667
size=N/A time=00:00:38.74 bitrate=N/A speed= 637x elapsed=0:00:00.06`

// TestStripPipelineOnRealReport runs the pure pipeline (parse -> complement ->
// pad/merge) over a real silencedetect report and checks it compacts a 38.74 s
// recording down to the ~20.6 s of speech that transcribed correctly.
func TestStripPipelineOnRealReport(t *testing.T) {
	duration, err := parseDuration(realReport)
	if err != nil {
		t.Fatalf("parseDuration() error: %v", err)
	}
	if !approx(duration, 38.74) {
		t.Fatalf("duration = %v, want 38.74", duration)
	}

	silences := parseSilences(realReport, duration)
	if len(silences) != 7 {
		t.Fatalf("parseSilences() = %d silences, want 7", len(silences))
	}

	speech := speechSpans(silences, duration)
	if len(speech) != 5 {
		t.Fatalf("speechSpans() = %d spans, want 5", len(speech))
	}

	merged := padAndMerge(speech, duration)
	if len(merged) != 5 {
		t.Fatalf("padAndMerge() = %d spans, want 5", len(merged))
	}

	var total float64
	for _, s := range merged {
		if s.start < 0 || s.end > duration || s.end <= s.start {
			t.Errorf("span %+v outside [0,%v]", s, duration)
		}
		total += s.end - s.start
	}
	if total < 20.2 || total > 20.9 {
		t.Errorf("compacted speech = %.2fs, want ~20.6s", total)
	}
}

func TestWavFilename(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"audio-alex-7f3c.ogg", "audio-alex-7f3c.wav"},
		{"audio", "audio.wav"},
		{"", "audio.wav"},
		{"clip.part1.ogg", "clip.part1.wav"},
	}
	for _, tc := range tests {
		if got := wavFilename(tc.in); got != tc.want {
			t.Errorf("wavFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSplitSpansForChunks(t *testing.T) {
	const bps = 32000 // pcm_s16le 16 kHz mono
	const gap = gapPaddingSeconds

	t.Run("single short span — one batch", func(t *testing.T) {
		got := splitSpansForChunks([]span{{0, 5}}, 320_000 /* ~10s */, bps, gap)
		want := [][]span{{{0, 5}}}
		if !batchesEqual(got, want) {
			t.Errorf("batches = %v, want %v", got, want)
		}
	})

	t.Run("spans fit inside one batch with gap padding", func(t *testing.T) {
		// 5 + gap + 5 = 10.6s; budget 12s ⇒ one batch.
		got := splitSpansForChunks([]span{{0, 5}, {10, 15}}, 12*bps, bps, gap)
		want := [][]span{{{0, 5}, {10, 15}}}
		if !batchesEqual(got, want) {
			t.Errorf("batches = %v, want %v", got, want)
		}
	})

	t.Run("spans overflow into separate batches", func(t *testing.T) {
		// 5 + gap + 5 = 10.6s > 8s budget ⇒ each span lands in its own batch.
		got := splitSpansForChunks([]span{{0, 5}, {10, 15}, {20, 25}}, 8*bps, bps, gap)
		want := [][]span{{{0, 5}}, {{10, 15}}, {{20, 25}}}
		if !batchesEqual(got, want) {
			t.Errorf("batches = %v, want %v", got, want)
		}
	})

	t.Run("single span larger than budget is sliced into sub-spans", func(t *testing.T) {
		got := splitSpansForChunks([]span{{0, 30}}, 10*bps, bps, gap)
		want := [][]span{{{0, 10}}, {{10, 20}}, {{20, 30}}}
		if !batchesEqual(got, want) {
			t.Errorf("batches = %v, want %v", got, want)
		}
	})

	t.Run("oversized span flushes the pending batch first", func(t *testing.T) {
		// Pack 5s, then a 25s span exceeds the 10s budget ⇒ flush, then slice.
		got := splitSpansForChunks([]span{{0, 5}, {10, 35}}, 10*bps, bps, gap)
		want := [][]span{{{0, 5}}, {{10, 20}}, {{20, 30}}, {{30, 35}}}
		if !batchesEqual(got, want) {
			t.Errorf("batches = %v, want %v", got, want)
		}
	})

	t.Run("empty input returns nil", func(t *testing.T) {
		if got := splitSpansForChunks(nil, 1<<20, bps, gap); got != nil {
			t.Errorf("batches = %v, want nil", got)
		}
	})
}

func batchesEqual(a, b [][]span) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !spansEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func TestConcatGraph(t *testing.T) {
	t.Run("single span — no gap", func(t *testing.T) {
		got := concatGraph([]span{{1, 2}})
		want := "[0:a]atrim=start=1.000:end=2.000,asetpts=N/SR/TB[s0];" +
			"[s0]concat=n=1:v=0:a=1[out]"
		if got != want {
			t.Errorf("concatGraph()\n got = %q\nwant = %q", got, want)
		}
	})
	t.Run("two spans — one gap", func(t *testing.T) {
		got := concatGraph([]span{{1, 2}, {3, 4.5}})
		want := "[0:a]atrim=start=1.000:end=2.000,asetpts=N/SR/TB[s0];" +
			"[0:a]atrim=start=3.000:end=4.500,asetpts=N/SR/TB[s1];" +
			"anullsrc=channel_layout=mono:sample_rate=48000,atrim=duration=0.600,asetpts=N/SR/TB[gap0];" +
			"[s0][gap0][s1]concat=n=3:v=0:a=1[out]"
		if got != want {
			t.Errorf("concatGraph()\n got = %q\nwant = %q", got, want)
		}
	})
	t.Run("three spans — split gap into two pads", func(t *testing.T) {
		got := concatGraph([]span{{1, 2}, {3, 4}, {5, 6}})
		want := "[0:a]atrim=start=1.000:end=2.000,asetpts=N/SR/TB[s0];" +
			"[0:a]atrim=start=3.000:end=4.000,asetpts=N/SR/TB[s1];" +
			"[0:a]atrim=start=5.000:end=6.000,asetpts=N/SR/TB[s2];" +
			"anullsrc=channel_layout=mono:sample_rate=48000,atrim=duration=0.600,asetpts=N/SR/TB,asplit=2[gap0][gap1];" +
			"[s0][gap0][s1][gap1][s2]concat=n=5:v=0:a=1[out]"
		if got != want {
			t.Errorf("concatGraph()\n got = %q\nwant = %q", got, want)
		}
	})
}
