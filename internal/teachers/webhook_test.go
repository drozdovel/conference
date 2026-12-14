package teachers

import (
	"context"
	"testing"

	"github.com/livekit/protocol/livekit"
)

func TestSharedLiveKitIsolation(t *testing.T) {
	const callID = "46625893-cf45-47bc-b617-2700123a3684"
	production := &Server{roomPrefix: "teachers:"}
	beta := &Server{roomPrefix: "teachers:beta:"}
	prodRoom := production.roomPrefix + callID
	betaRoom := beta.roomPrefix + callID

	for _, tt := range []struct {
		server    *Server
		ownRoom   string
		otherRoom string
	}{
		{production, prodRoom, betaRoom},
		{beta, betaRoom, prodRoom},
	} {
		t.Run(tt.ownRoom, func(t *testing.T) {
			if id, ownRoom := tt.server.callID(tt.ownRoom); !ownRoom || id != callID {
				t.Fatalf("local room parsed as %q, %t", id, ownRoom)
			}
			if _, ownRoom := tt.server.callID(tt.otherRoom); ownRoom {
				t.Fatal("foreign room granted access")
			}
			// A foreign event must return without reaching the database or storage.
			for _, event := range []*livekit.WebhookEvent{
				{Event: "room_finished", Room: &livekit.Room{Name: tt.otherRoom}},
				{Event: "egress_ended", EgressInfo: &livekit.EgressInfo{RoomName: tt.otherRoom}},
			} {
				if err := tt.server.handleMediaEvent(context.Background(), event); err != nil {
					t.Fatal(err)
				}
			}
			for _, channel := range []string{"group:" + callID, "announcement:" + callID} {
				room := tt.ownRoom + "/" + channel
				if id, got, ok := tt.server.mediaRoom(room); !ok || id != callID || got != channel {
					t.Fatalf("local media room parsed as %q, %q, %t", id, got, ok)
				}
				if _, _, ok := tt.server.mediaRoom(tt.otherRoom + "/" + channel); ok {
					t.Fatal("foreign media room granted access")
				}
				for _, event := range []*livekit.WebhookEvent{
					{Event: "track_published", Room: &livekit.Room{Name: room}},
					{Event: "participant_joined", Room: &livekit.Room{Name: room}},
					{Event: "room_finished", Room: &livekit.Room{Name: room}},
					{Event: "egress_ended", EgressInfo: &livekit.EgressInfo{RoomName: room}},
				} {
					if err := tt.server.handleMediaEvent(context.Background(), event); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}
