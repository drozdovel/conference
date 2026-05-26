package transcription

import "testing"

func TestUtteranceTimelineAnchorsLongCrossRegionSegmentToEndingSpeech(t *testing.T) {
	regions := []speechRegion{
		{compactStart: 0, origStart: 0, dur: 9.9},
		{compactStart: 10.5, origStart: 11.3, dur: 10.8},
		{compactStart: 21.9, origStart: 44.4, dur: 4.2},
	}

	start, end := utteranceTimeline(regions, Utterance{
		Start: 5.38,
		End:   25.42,
		Text:  "1 юзер говорит пока до свидания",
	})

	if !approx(start, 44.4) {
		t.Fatalf("start = %.3f, want ending region start 44.400", start)
	}
	if !approx(end, 47.92) {
		t.Fatalf("end = %.3f, want 47.920", end)
	}
}

func TestTrackSegmentsUsesAnchoredTimeline(t *testing.T) {
	regions := []speechRegion{
		{compactStart: 0, origStart: 0, dur: 9.9},
		{compactStart: 10.5, origStart: 11.3, dur: 10.8},
		{compactStart: 21.9, origStart: 44.4, dur: 4.2},
	}
	segs := trackSegments(Result{Utterances: []Utterance{{
		Start: 5.38,
		End:   25.42,
		Text:  "1 юзер говорит пока до свидания",
	}}}, regions, track{identity: "p1", name: "алекс", offsetMS: 1000})

	if len(segs) != 1 {
		t.Fatalf("segments = %d, want 1", len(segs))
	}
	if segs[0].StartMS != 45400 || segs[0].EndMS != 48920 {
		t.Fatalf("timeline = %d..%d, want 45400..48920", segs[0].StartMS, segs[0].EndMS)
	}
}

func TestUtteranceTimelineKeepsSameRegionTimestamp(t *testing.T) {
	regions := []speechRegion{
		{compactStart: 0, origStart: 0, dur: 10},
		{compactStart: 10.6, origStart: 30, dur: 5},
	}

	start, end := utteranceTimeline(regions, Utterance{Start: 2, End: 5, Text: "hello"})

	if !approx(start, 2) || !approx(end, 5) {
		t.Fatalf("timeline = %.3f..%.3f, want 2.000..5.000", start, end)
	}
}

func TestUtteranceTimelineKeepsShortCrossRegionTimestamp(t *testing.T) {
	regions := []speechRegion{
		{compactStart: 0, origStart: 0, dur: 3},
		{compactStart: 3.6, origStart: 5, dur: 3},
	}

	start, end := utteranceTimeline(regions, Utterance{Start: 2.8, End: 4.2, Text: "short pause"})

	if !approx(start, 2.8) || !approx(end, 5.6) {
		t.Fatalf("timeline = %.3f..%.3f, want 2.800..5.600", start, end)
	}
}
