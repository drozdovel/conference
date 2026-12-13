package livekit

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
)

// Role is embedded in participant metadata so clients can render a host badge.
type Role string

const (
	RoleHost  Role = "host"
	RoleGuest Role = "guest"
)

// TokenParams describes the access token to mint for one room join.
type TokenParams struct {
	Room           string
	Identity       string
	Name           string
	Host           bool
	Managed        bool
	ListenOnly     bool
	MicrophoneOnly bool
}

// BuildJoinToken mints a LiveKit access token. Guests may publish and subscribe;
// hosts additionally get RoomAdmin (server-side mute/remove) and RoomRecord.
func (c *Client) BuildJoinToken(p TokenParams, ttl time.Duration) (string, error) {
	allowed := true
	grant := &auth.VideoGrant{
		Room:                 p.Room,
		RoomJoin:             true,
		CanPublish:           &allowed,
		CanSubscribe:         &allowed,
		CanPublishData:       &allowed,
		CanUpdateOwnMetadata: &allowed,
	}

	if p.Managed {
		disabled := false
		grant.CanUpdateOwnMetadata = &disabled
		grant.CanPublishData = &disabled
	}

	if p.ListenOnly {
		disabled := false
		grant.CanPublish = &disabled
	}
	if p.MicrophoneOnly {
		disabled := false
		grant.CanSubscribe = &disabled
		grant.SetCanPublishSources([]livekit.TrackSource{livekit.TrackSource_MICROPHONE})
	}

	role := RoleGuest
	if p.Host {
		role = RoleHost
		grant.RoomAdmin = true
		grant.RoomRecord = true
	}

	metadata, err := json.Marshal(map[string]string{"role": string(role)})
	if err != nil {
		return "", fmt.Errorf("marshal metadata: %w", err)
	}

	jwt, err := auth.NewAccessToken(c.cfg.APIKey, c.cfg.APISecret).
		SetVideoGrant(grant).
		SetIdentity(p.Identity).
		SetName(p.Name).
		SetMetadata(string(metadata)).
		SetValidFor(ttl).
		ToJWT()
	if err != nil {
		return "", fmt.Errorf("sign access token: %w", err)
	}
	return jwt, nil
}
