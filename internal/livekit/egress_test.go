package livekit

import (
	"testing"

	lkproto "github.com/livekit/protocol/livekit"
)

func TestVideoTrackEncodingOptions(t *testing.T) {
	tests := []struct {
		name        string
		screenShare bool
		width       int32
		height      int32
		bitrate     int32
	}{
		{name: "camera", width: 1280, height: 720, bitrate: 1500},
		{name: "screen share", screenShare: true, width: 1920, height: 1080, bitrate: 3000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := videoTrackEncodingOptions(tt.screenShare)
			if opts.Width != tt.width || opts.Height != tt.height {
				t.Fatalf("expected %dx%d, got %dx%d", tt.width, tt.height, opts.Width, opts.Height)
			}
			if opts.Framerate != 24 {
				t.Fatalf("expected 24fps, got %d", opts.Framerate)
			}
			if opts.VideoCodec != lkproto.VideoCodec_H264_MAIN {
				t.Fatalf("expected H264_MAIN, got %v", opts.VideoCodec)
			}
			if opts.VideoBitrate != tt.bitrate {
				t.Fatalf("expected bitrate %d, got %d", tt.bitrate, opts.VideoBitrate)
			}
			if opts.KeyFrameInterval != 2 {
				t.Fatalf("expected 2s keyframe interval, got %f", opts.KeyFrameInterval)
			}
		})
	}
}
