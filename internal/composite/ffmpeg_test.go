package composite

import (
	"strings"
	"testing"
	"time"

	"github.com/botassist/conference/internal/recording"
)

func TestBuildFilterNormalizesVideoBeforeTimelinePadding(t *testing.T) {
	start := time.Date(2026, 5, 26, 19, 10, 0, 0, time.UTC)
	later := start.Add(17500 * time.Millisecond)
	files := []recording.File{
		{
			Kind:       recording.KindParticipantVideo,
			DurationMS: 45000,
			StartedAt:  &start,
			CreatedAt:  start,
		},
		{
			Kind:       recording.KindParticipantVideo,
			DurationMS: 20000,
			StartedAt:  &later,
			CreatedAt:  later,
		},
	}

	filter := buildFilter(buildPlan(files))

	assertContains(t, filter, "settb=AVTB,setpts=PTS-STARTPTS,fps=24")
	assertContains(t, filter, "tpad=start_duration=17.500:start_mode=add:color=black")
	assertOrder(t, filter, "settb=AVTB,setpts=PTS-STARTPTS,fps=24", "tpad=start_duration=17.500")
	assertContains(t, filter, "overlay=0:0:enable='between(t,0.000,45.000)':eof_action=repeat:repeatlast=1")
	assertContains(t, filter, "overlay=640:0:enable='between(t,17.500,37.500)':eof_action=repeat:repeatlast=1")
}

func TestBuildFilterScreenSharePassesBackToGridAfterInterval(t *testing.T) {
	start := time.Date(2026, 5, 26, 19, 10, 0, 0, time.UTC)
	shareStart := start.Add(29050 * time.Millisecond)
	files := []recording.File{
		{
			Kind:       recording.KindParticipantVideo,
			DurationMS: 44428,
			StartedAt:  &start,
			CreatedAt:  start,
		},
		{
			Kind:       recording.KindScreenShare,
			DurationMS: 4935,
			StartedAt:  &shareStart,
			CreatedAt:  shareStart,
		},
	}

	filter := buildFilter(buildPlan(files))

	assertContains(t, filter, "s=1920x1080")
	assertContains(t, filter, "tpad=start_duration=29.050:start_mode=add:color=black")
	assertContains(t, filter, "trim=duration=33.985")
	assertContains(t, filter, "overlay=0:0:enable='between(t,29.050,33.985)':eof_action=pass:repeatlast=0")
}

func TestBuildPlanExtendsOpenEndedInputsToKnownTimeline(t *testing.T) {
	start := time.Date(2026, 5, 26, 19, 10, 0, 0, time.UTC)
	shareStart := start.Add(10 * time.Second)
	files := []recording.File{
		{
			Kind:       recording.KindParticipantVideo,
			DurationMS: 30000,
			StartedAt:  &start,
			CreatedAt:  start,
		},
		{
			Kind:      recording.KindScreenShare,
			StartedAt: &shareStart,
			CreatedAt: shareStart,
		},
	}

	plan := buildPlan(files)
	if len(plan.screens) != 1 {
		t.Fatalf("expected one screen share, got %d", len(plan.screens))
	}
	screen := plan.inputs[plan.screens[0]]
	if screen.durationMS != 20000 {
		t.Fatalf("expected open-ended screen to run to plan end, got %dms", screen.durationMS)
	}
}

func assertContains(t *testing.T, s, want string) {
	t.Helper()
	if !strings.Contains(s, want) {
		t.Fatalf("expected filter to contain %q\nfilter: %s", want, s)
	}
}

func assertOrder(t *testing.T, s, first, second string) {
	t.Helper()
	i := strings.Index(s, first)
	j := strings.Index(s, second)
	if i < 0 || j < 0 || i >= j {
		t.Fatalf("expected %q to appear before %q\nfilter: %s", first, second, s)
	}
}

func TestAlignAudioAndVideoOnTheSameTimeline(t *testing.T) {
	videoStart := time.Unix(1000, 0)
	for _, tt := range []struct {
		name       string
		shift      time.Duration
		videoDelay int64
		audioDelay int64
		duration   int64
	}{
		{name: "audio starts after video", shift: 2 * time.Second, audioDelay: 2000, duration: 9000},
		{name: "audio starts before video", shift: -2 * time.Second, videoDelay: 2000, duration: 7000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan := &renderPlan{origin: videoStart, inputs: []renderInput{{durationMS: 5000}}, cams: []int{0}, totalMS: 5000}
			start := videoStart.Add(tt.shift)
			plan.alignAudio(&start, 7000)
			if plan.audioDelayMS != tt.audioDelay || plan.inputs[0].offsetMS != tt.videoDelay || plan.totalMS != tt.duration {
				t.Fatalf("unexpected timeline: %#v", plan)
			}
		})
	}
}
