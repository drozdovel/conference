package recording

import (
	"testing"

	"github.com/botassist/conference/internal/config"
)

func TestTrackObjectKeyUsesStableCaptureExtensions(t *testing.T) {
	s := &Service{s3: config.S3Config{Prefix: "record"}}

	tests := []struct {
		name string
		kind FileKind
		want string
	}{
		{name: "camera", kind: KindParticipantVideo, want: "record/room/session/tracks/participant_video-TR_camera.mp4"},
		{name: "screen share", kind: KindScreenShare, want: "record/room/session/tracks/screen_share-TR_camera.mp4"},
		{name: "audio", kind: KindParticipantAudio, want: "record/room/session/tracks/participant_audio-TR_camera.ogg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := s.trackObjectKey("room", "session", tt.kind, "TR_camera")
			if got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}
