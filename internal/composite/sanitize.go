package composite

import (
	"log/slog"
	"sort"

	"github.com/botassist/conference/internal/recording"
)

// Sanitizer thresholds. The render workers have seen ffmpeg deadlock on
// nearly-empty captures — a 0.4-second screen-share that the egress wrote
// the moment a tab refreshed, or a participant_audio that contains only one
// codec init packet. Throwing those out before they reach the filter graph
// is the cheapest reliability fix we have. Limits are intentionally low so
// real-but-short captures (a 15-second clarification on screen-share) still
// land in the output.
const (
	// minVideoBytes drops camera or screen-share captures whose stored
	// object is too small to plausibly hold useful frames. ~3 seconds of
	// 540p VP8 at 1 Mbps is ~375 KiB; anything under that is a stub.
	minVideoBytes int64 = 200 * 1024
	// minAudioBytes drops participant_audio captures whose stored object
	// is too small to contain meaningful speech. ~5 seconds of 64 kbps
	// Opus is ~40 KiB; anything under that is silence + container headers.
	minAudioBytes int64 = 30 * 1024
)

// sanitizeCaptures drops the inputs that ffmpeg cannot use safely and
// de-duplicates per-track repeats. The contract:
//
//   - drop status != complete already happened upstream (gatherCaptureFiles).
//   - drop captures with no S3 key (already dropped upstream).
//   - drop captures whose stored object is too small for the kind. Tiny
//     screen-shares and stub audio cause filtergraph stalls without
//     contributing any frames.
//   - de-duplicate by track_sid: when a track produced multiple files
//     (a reconnect, an egress retry), keep the one with the most bytes.
//     Tracks without a track_sid (e.g. legacy rows) pass through unchanged.
//
// The drop reasons are logged at INFO with the file id so an operator can
// trace why a particular capture didn't appear in the final composite.
func sanitizeCaptures(files []recording.File, log *slog.Logger) []recording.File {
	if len(files) == 0 {
		return files
	}
	byTrack := map[string]recording.File{}
	var keyless []recording.File
	for _, f := range files {
		// The size threshold only applies to "clean" egresses: a complete
		// row whose size_bytes we can trust. Failed/aborted rows arrive
		// with size_bytes=0 even when LiveKit did write usable bytes to
		// S3 (the egress_ended webhook fires before the final flush in
		// some setups). Let those through unconditionally — the
		// downloadInputs step tolerates a missing object, and the
		// ffprobe sanitiser drops anything that turns out to be empty
		// or unreadable.
		if f.Status == recording.FileComplete && !isBigEnough(f) {
			log.Info("composite sanitize: drop tiny capture",
				"file", f.ID, "kind", f.Kind,
				"size_bytes", f.SizeBytes, "track_sid", f.TrackSID)
			continue
		}
		if f.TrackSID == "" {
			keyless = append(keyless, f)
			continue
		}
		prev, exists := byTrack[f.TrackSID]
		if !exists {
			byTrack[f.TrackSID] = f
			continue
		}
		// Same track produced twice — pick the larger object. Logging
		// both ids leaves an explicit breadcrumb for the loser.
		if f.SizeBytes > prev.SizeBytes {
			log.Info("composite sanitize: prefer larger duplicate",
				"track_sid", f.TrackSID,
				"kept", f.ID, "kept_bytes", f.SizeBytes,
				"dropped", prev.ID, "dropped_bytes", prev.SizeBytes)
			byTrack[f.TrackSID] = f
		} else {
			log.Info("composite sanitize: prefer larger duplicate",
				"track_sid", f.TrackSID,
				"kept", prev.ID, "kept_bytes", prev.SizeBytes,
				"dropped", f.ID, "dropped_bytes", f.SizeBytes)
		}
	}

	out := make([]recording.File, 0, len(byTrack)+len(keyless))
	for _, f := range byTrack {
		out = append(out, f)
	}
	out = append(out, keyless...)
	// Preserve the kind-then-created_at ordering downstream code (buildPlan,
	// audio plan) relies on for stable layouts.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func isBigEnough(f recording.File) bool {
	switch f.Kind {
	case recording.KindParticipantAudio:
		return f.SizeBytes >= minAudioBytes
	case recording.KindParticipantVideo, recording.KindScreenShare:
		return f.SizeBytes >= minVideoBytes
	}
	// Other kinds (composite_video/composite_audio rows from legacy data)
	// are not inputs to a render — let them through unchanged.
	return true
}
