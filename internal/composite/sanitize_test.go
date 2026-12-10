package composite

import (
	"log/slog"
	"testing"

	"github.com/botassist/conference/internal/recording"
)

func TestSanitizeKeepsShortAudioAndVideo(t *testing.T) {
	files := []recording.File{
		{Kind: recording.KindParticipantAudio, TrackSID: "mic", Status: recording.FileComplete, SizeBytes: 1200},
		{Kind: recording.KindScreenShare, TrackSID: "screen", Status: recording.FileComplete, SizeBytes: 2300},
		{Kind: recording.KindParticipantAudio, TrackSID: "empty", Status: recording.FileComplete},
	}
	kept := sanitizeCaptures(files, slog.Default())
	if len(kept) != 2 || kept[0].TrackSID != "mic" || kept[1].TrackSID != "screen" {
		t.Fatalf("expected both valid captures, got %#v", kept)
	}
}
