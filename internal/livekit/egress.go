package livekit

import (
	"context"
	"fmt"

	"github.com/botassist/conference/internal/config"
	lkproto "github.com/livekit/protocol/livekit"
)

func s3Upload(cfg config.S3Config) *lkproto.S3Upload {
	return &lkproto.S3Upload{
		AccessKey:      cfg.AccessKey,
		Secret:         cfg.SecretKey,
		Region:         cfg.Region,
		Endpoint:       cfg.Endpoint,
		Bucket:         cfg.Bucket,
		ForcePathStyle: cfg.ForcePathStyle,
	}
}

// StartCompositeEgress records the whole room as a single grid-layout MP4 and
// returns the egress id.
func (c *Client) StartCompositeEgress(ctx context.Context, room, filepath string, s3 config.S3Config) (string, error) {
	info, err := c.egress.StartRoomCompositeEgress(ctx, &lkproto.RoomCompositeEgressRequest{
		RoomName: room,
		Layout:   "grid",
		FileOutputs: []*lkproto.EncodedFileOutput{{
			FileType: lkproto.EncodedFileType_MP4,
			Filepath: filepath,
			Output:   &lkproto.EncodedFileOutput_S3{S3: s3Upload(s3)},
		}},
	})
	if err != nil {
		return "", fmt.Errorf("start composite egress: %w", err)
	}
	return info.GetEgressId(), nil
}

// StartTrackEgress records a single track to its own file without transcoding:
// encoded RTP frames go straight into the container LiveKit picks for the codec
// (WebM for VP8/VP9, MP4 for H.264, OGG for Opus). This path is intentionally
// kept for participant audio, where the raw Opus capture is stable and useful
// for transcription.
func (c *Client) StartTrackEgress(ctx context.Context, room, trackSID, filepath string, s3 config.S3Config) (string, error) {
	info, err := c.egress.StartTrackEgress(ctx, &lkproto.TrackEgressRequest{
		RoomName: room,
		TrackId:  trackSID,
		Output: &lkproto.TrackEgressRequest_File{
			File: &lkproto.DirectFileOutput{
				Filepath: filepath,
				Output:   &lkproto.DirectFileOutput_S3{S3: s3Upload(s3)},
			},
		},
	})
	if err != nil {
		return "", fmt.Errorf("start track egress: %w", err)
	}
	return info.GetEgressId(), nil
}

// StartVideoTrackEgress records a single video track as a normalized H.264 MP4.
// It uses TrackComposite egress with only video_track_id set: unlike direct
// TrackEgress, LiveKit subscribes through the SDK pipeline and re-encodes a
// continuous file, so browser renegotiation, simulcast layer changes and screen
// share events do not leak raw RTP gaps into the offline composite.
func (c *Client) StartVideoTrackEgress(ctx context.Context, room, trackSID, filepath string, s3 config.S3Config, screenShare bool) (string, error) {
	info, err := c.egress.StartTrackCompositeEgress(ctx, &lkproto.TrackCompositeEgressRequest{
		RoomName:     room,
		VideoTrackId: trackSID,
		Options: &lkproto.TrackCompositeEgressRequest_Advanced{
			Advanced: videoTrackEncodingOptions(screenShare),
		},
		FileOutputs: []*lkproto.EncodedFileOutput{{
			FileType: lkproto.EncodedFileType_MP4,
			Filepath: filepath,
			Output:   &lkproto.EncodedFileOutput_S3{S3: s3Upload(s3)},
		}},
	})
	if err != nil {
		return "", fmt.Errorf("start video track egress: %w", err)
	}
	return info.GetEgressId(), nil
}

func videoTrackEncodingOptions(screenShare bool) *lkproto.EncodingOptions {
	if screenShare {
		return &lkproto.EncodingOptions{
			Width:            1920,
			Height:           1080,
			Framerate:        24,
			VideoCodec:       lkproto.VideoCodec_H264_MAIN,
			VideoBitrate:     3000,
			KeyFrameInterval: 2,
		}
	}
	return &lkproto.EncodingOptions{
		Width:            1280,
		Height:           720,
		Framerate:        24,
		VideoCodec:       lkproto.VideoCodec_H264_MAIN,
		VideoBitrate:     1500,
		KeyFrameInterval: 2,
	}
}

// StopEgress stops a running egress; the recording is finalized and uploaded.
func (c *Client) StopEgress(ctx context.Context, egressID string) error {
	if _, err := c.egress.StopEgress(ctx, &lkproto.StopEgressRequest{EgressId: egressID}); err != nil {
		return fmt.Errorf("stop egress %s: %w", egressID, err)
	}
	return nil
}

// GetEgress returns the current state of one egress by id. It returns a nil
// EgressInfo (and nil error) when LiveKit no longer knows the egress — the
// backstop for reconciling a file whose egress webhook was missed.
func (c *Client) GetEgress(ctx context.Context, egressID string) (*lkproto.EgressInfo, error) {
	resp, err := c.egress.ListEgress(ctx, &lkproto.ListEgressRequest{EgressId: egressID})
	if err != nil {
		return nil, fmt.Errorf("list egress %s: %w", egressID, err)
	}
	for _, info := range resp.GetItems() {
		if info.GetEgressId() == egressID {
			return info, nil
		}
	}
	return nil, nil
}
