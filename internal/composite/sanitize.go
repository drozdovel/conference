package composite

import (
	"log/slog"
	"sort"

	"github.com/botassist/conference/internal/recording"
)

// sanitizeCaptures drops the inputs that ffmpeg cannot use safely and
// de-duplicates per-track repeats. The contract:
//
//   - drop status != complete already happened upstream (gatherCaptureFiles).
//   - drop captures with no S3 key (already dropped upstream).
//   - discard empty completed objects. ffprobe verifies decodable tracks;
//     bitrate and file size cannot distinguish short recordings from stubs.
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
		// An interrupted egress may still have a playable object in S3.
		if f.Status == recording.FileComplete && f.SizeBytes <= 0 {
			log.Info("composite sanitize: drop empty capture",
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
