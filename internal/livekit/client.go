// Package livekit wraps the LiveKit server SDK: room control, access tokens and
// recording egress.
package livekit

import (
	"context"
	"fmt"

	"github.com/botassist/conference/internal/config"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// Client is a thin facade over the LiveKit room and egress service clients.
type Client struct {
	room    *lksdk.RoomServiceClient
	egress  *lksdk.EgressClient
	cfg     config.LiveKitConfig
	roomCfg config.RoomConfig
}

// NewClient builds a LiveKit client from configuration.
func NewClient(cfg config.LiveKitConfig, roomCfg config.RoomConfig) *Client {
	return &Client{
		room:    lksdk.NewRoomServiceClient(cfg.APIURL, cfg.APIKey, cfg.APISecret),
		egress:  lksdk.NewEgressClient(cfg.APIURL, cfg.APIKey, cfg.APISecret),
		cfg:     cfg,
		roomCfg: roomCfg,
	}
}

// WSURL is the public signaling URL handed to browser clients.
func (c *Client) WSURL() string { return c.cfg.WSURL }

// EnsureRoom creates the LiveKit room (idempotent) so lifecycle timeouts and
// the participant cap are applied before anyone joins.
func (c *Client) EnsureRoom(ctx context.Context, name string, maxParticipants uint32) error {
	if maxParticipants == 0 {
		maxParticipants = c.roomCfg.MaxParticipants
	}
	_, err := c.room.CreateRoom(ctx, &livekit.CreateRoomRequest{
		Name:             name,
		EmptyTimeout:     c.roomCfg.EmptyTimeout,
		DepartureTimeout: c.roomCfg.DepartureTimeout,
		MaxParticipants:  maxParticipants,
	})
	if err != nil {
		return fmt.Errorf("create livekit room %q: %w", name, err)
	}
	return nil
}

func (c *Client) DeleteRoom(ctx context.Context, name string) error {
	_, err := c.room.DeleteRoom(ctx, &livekit.DeleteRoomRequest{Room: name})
	return err
}

// ListRooms reports the rooms currently hosted by LiveKit.
func (c *Client) ListRooms(ctx context.Context) ([]*livekit.Room, error) {
	resp, err := c.room.ListRooms(ctx, &livekit.ListRoomsRequest{})
	if err != nil {
		return nil, fmt.Errorf("list livekit rooms: %w", err)
	}
	return resp.GetRooms(), nil
}

// ListParticipants returns the live participants currently in a room.
func (c *Client) ListParticipants(ctx context.Context, room string) ([]*livekit.ParticipantInfo, error) {
	resp, err := c.room.ListParticipants(ctx, &livekit.ListParticipantsRequest{Room: room})
	if err != nil {
		return nil, fmt.Errorf("list participants: %w", err)
	}
	return resp.GetParticipants(), nil
}

// GetParticipant returns one live participant in a room.
func (c *Client) GetParticipant(ctx context.Context, room, identity string) (*livekit.ParticipantInfo, error) {
	p, err := c.room.GetParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     room,
		Identity: identity,
	})
	if err != nil {
		return nil, fmt.Errorf("get participant: %w", err)
	}
	return p, nil
}

// RemoveParticipant disconnects a participant from a room.
func (c *Client) RemoveParticipant(ctx context.Context, room, identity string) error {
	_, err := c.room.RemoveParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     room,
		Identity: identity,
	})
	if err != nil {
		return fmt.Errorf("remove participant: %w", err)
	}
	return nil
}

// MuteParticipantAudio server-mutes every audio track a participant publishes
// and reports how many tracks were affected.
func (c *Client) MuteParticipantAudio(ctx context.Context, room, identity string) (int, error) {
	p, err := c.GetParticipant(ctx, room, identity)
	if err != nil {
		return 0, err
	}

	muted := 0
	for _, track := range p.GetTracks() {
		if track.GetType() != livekit.TrackType_AUDIO {
			continue
		}
		if err := c.muteTrack(ctx, room, identity, track.GetSid()); err != nil {
			return muted, err
		}
		muted++
	}
	return muted, nil
}

// MuteMicrophone mutes the published microphone tracks from a participant snapshot.
func (c *Client) MuteMicrophone(ctx context.Context, room string, participant *livekit.ParticipantInfo) error {
	for _, track := range participant.GetTracks() {
		if track.GetSource() == livekit.TrackSource_MICROPHONE && !track.GetMuted() {
			if err := c.muteTrack(ctx, room, participant.GetIdentity(), track.GetSid()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) muteTrack(ctx context.Context, room, identity, sid string) error {
	if _, err := c.room.MutePublishedTrack(ctx, &livekit.MuteRoomTrackRequest{
		Room: room, Identity: identity, TrackSid: sid, Muted: true,
	}); err != nil {
		return fmt.Errorf("mute track %s: %w", sid, err)
	}
	return nil
}
