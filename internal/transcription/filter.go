package transcription

// Whisper transcribes silent or noisy audio into confident-sounding text — a
// well-known failure mode, badly aggravated here because per-participant
// recording tracks are mostly silence while other people speak. Each segment a
// provider returns carries the scores of the decoding window it came from;
// these thresholds mirror openai-whisper's own internal quality gates, and a
// segment whose window trips any of them is dropped as a hallucination.
const (
	// maxNoSpeechProb: above this the decoding window scored as non-speech.
	maxNoSpeechProb = 0.6
	// maxCompressionRatio: above this the text is abnormally repetitive — the
	// signature of a Whisper repeat-loop (one phrase emitted over and over).
	maxCompressionRatio = 2.4
	// minAvgLogprob: below this the decoding confidence is too low to trust.
	minAvgLogprob = -1.0
)

// filterHallucinations drops transcription segments whose decoding window
// scored past a Whisper quality threshold. It returns the kept segments and
// the number dropped. Segments are never modified — only removed — so the
// timestamps of whatever survives stay exact.
func filterHallucinations(segs []apiSegment) ([]apiSegment, int) {
	kept := make([]apiSegment, 0, len(segs))
	for _, s := range segs {
		if isHallucination(s) {
			continue
		}
		kept = append(kept, s)
	}
	return kept, len(segs) - len(kept)
}

// isHallucination reports whether a segment looks like transcribed silence or
// noise rather than speech. A provider that omits the score fields leaves them
// at zero, which trips no threshold — filtering then degrades to a safe no-op.
func isHallucination(s apiSegment) bool {
	return s.NoSpeechProb > maxNoSpeechProb ||
		s.CompressionRatio > maxCompressionRatio ||
		s.AvgLogprob < minAvgLogprob
}

// timeRange is a [start, end] span of seconds.
type timeRange struct{ start, end float64 }

// hallucinatedRanges returns the time spans of the segments that scored as
// hallucinations. Word-level timestamps falling inside one are dropped, so
// word output gets the same silence/noise filtering as segment output.
func hallucinatedRanges(segs []apiSegment) []timeRange {
	var out []timeRange
	for _, s := range segs {
		if isHallucination(s) {
			out = append(out, timeRange{s.Start, s.End})
		}
	}
	return out
}

// inAnyRange reports whether t (seconds) falls within any of the ranges.
func inAnyRange(ranges []timeRange, t float64) bool {
	for _, r := range ranges {
		if t >= r.start && t <= r.end {
			return true
		}
	}
	return false
}
