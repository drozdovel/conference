package mcpserver

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// recordingFileArgs identifies a single recording file by id.
type recordingFileArgs struct {
	FileID string `json:"fileId" jsonschema:"the recording file's UUID"`
}

// registerRecordingTools registers the recording listing and control tools.
func registerRecordingTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_recordings_list",
		Description: "List the recording files captured for a room.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)+"/recordings"))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_recording_url",
		Description: "Get a short-lived presigned download URL for one recording file.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in recordingFileArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/recordings/"+url.PathEscape(in.FileID)+"/url"))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_recording_start",
		Description: "Start recording a room's live call (composite video plus per-participant audio).",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)+"/recording/start", nil))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_recording_stop",
		Description: "Stop the active recording for a room.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)+"/recording/stop", nil))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_recording_active",
		Description: "Get the active recording session for a room, if one is running.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)+"/recording/active"))
	})
}
