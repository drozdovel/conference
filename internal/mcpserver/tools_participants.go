package mcpserver

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// participantArgs identifies one live participant within a room.
type participantArgs struct {
	RoomID   string `json:"roomId" jsonschema:"the room's UUID"`
	Identity string `json:"identity" jsonschema:"the participant's LiveKit identity, as returned by conference_participants_list"`
}

// registerParticipantTools registers the live-participant control tools.
func registerParticipantTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_participants_list",
		Description: "List the participants currently connected to a room's live call.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)+"/participants"))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_participant_mute",
		Description: "Server-mute a participant's audio tracks.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in participantArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, participantPath(in, "mute"), nil))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_participant_remove",
		Description: "Disconnect a participant from a room's live call.",
		Annotations: destroys(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in participantArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, participantPath(in, "remove"), nil))
	})
}

// participantPath builds the API path for a participant action.
func participantPath(in participantArgs, action string) string {
	return "/admin/rooms/" + url.PathEscape(in.RoomID) +
		"/participants/" + url.PathEscape(in.Identity) + "/" + action
}
