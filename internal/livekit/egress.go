package livekit

import (
	"context"
	"fmt"

	"github.com/botassist/conference/internal/config"
	"github.com/livekit/protocol/livekit"
)

func s3Upload(cfg config.S3Config) *livekit.S3Upload {
	return &livekit.S3Upload{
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
	info, err := c.egress.StartRoomCompositeEgress(ctx, &livekit.RoomCompositeEgressRequest{
		RoomName: room,
		Layout:   "grid",
		FileOutputs: []*livekit.EncodedFileOutput{{
			FileType: livekit.EncodedFileType_MP4,
			Filepath: filepath,
			Output:   &livekit.EncodedFileOutput_S3{S3: s3Upload(s3)},
		}},
	})
	if err != nil {
		return "", fmt.Errorf("start composite egress: %w", err)
	}
	return info.GetEgressId(), nil
}

// StartTrackEgress records a single track to its own file without
// transcoding — encoded RTP frames go straight into the container LiveKit
// picks for the codec (WebM for VP8/VP9, MP4 for H.264, OGG for Opus). The
// cheapest egress mode: no Chrome, no re-encode. Used by the offline-composite
// pipeline as the per-track capture path (camera, screen-share, audio).
func (c *Client) StartTrackEgress(ctx context.Context, room, trackSID, filepath string, s3 config.S3Config) (string, error) {
	info, err := c.egress.StartTrackEgress(ctx, &livekit.TrackEgressRequest{
		RoomName: room,
		TrackId:  trackSID,
		Output: &livekit.TrackEgressRequest_File{
			File: &livekit.DirectFileOutput{
				Filepath: filepath,
				Output:   &livekit.DirectFileOutput_S3{S3: s3Upload(s3)},
			},
		},
	})
	if err != nil {
		return "", fmt.Errorf("start track egress: %w", err)
	}
	return info.GetEgressId(), nil
}

// StopEgress stops a running egress; the recording is finalized and uploaded.
func (c *Client) StopEgress(ctx context.Context, egressID string) error {
	if _, err := c.egress.StopEgress(ctx, &livekit.StopEgressRequest{EgressId: egressID}); err != nil {
		return fmt.Errorf("stop egress %s: %w", egressID, err)
	}
	return nil
}

// GetEgress returns the current state of one egress by id. It returns a nil
// EgressInfo (and nil error) when LiveKit no longer knows the egress — the
// backstop for reconciling a file whose egress webhook was missed.
func (c *Client) GetEgress(ctx context.Context, egressID string) (*livekit.EgressInfo, error) {
	resp, err := c.egress.ListEgress(ctx, &livekit.ListEgressRequest{EgressId: egressID})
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
