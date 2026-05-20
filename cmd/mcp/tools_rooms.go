package main

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// roomIDArgs identifies a single room by id. It is shared by every room-scoped
// tool — rooms, recordings, participants and the per-room session list.
type roomIDArgs struct {
	RoomID string `json:"roomId" jsonschema:"the room's UUID"`
}

// createRoomArgs creates a conference or permanent room.
type createRoomArgs struct {
	Name            string `json:"name" jsonschema:"the room's display name"`
	Description     string `json:"description,omitempty" jsonschema:"optional room description"`
	Type            string `json:"type" jsonschema:"room type: conference (scheduled) or permanent"`
	ScheduledAt     string `json:"scheduledAt,omitempty" jsonschema:"optional scheduled start as an RFC3339 timestamp, e.g. 2026-06-01T15:00:00Z"`
	MaxParticipants int    `json:"maxParticipants,omitempty" jsonschema:"optional participant cap, 1-500 (default 50)"`
}

// updateRoomArgs applies a partial update to a room.
type updateRoomArgs struct {
	RoomID          string  `json:"roomId" jsonschema:"the room's UUID"`
	Name            *string `json:"name,omitempty" jsonschema:"new name; omit to leave unchanged"`
	Description     *string `json:"description,omitempty" jsonschema:"new description; omit to leave unchanged"`
	ScheduledAt     *string `json:"scheduledAt,omitempty" jsonschema:"new scheduled start as an RFC3339 timestamp; omit to leave unchanged"`
	MaxParticipants *int    `json:"maxParticipants,omitempty" jsonschema:"new participant cap, 1-500; omit to leave unchanged"`
}

// registerRoomTools registers the room CRUD and lifecycle tools.
func registerRoomTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_rooms_list",
		Description: "List every room in the caller's company.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/rooms"))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_rooms_get",
		Description: "Get a single room by id.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_rooms_create",
		Description: "Create a conference or permanent room.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createRoomArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, "/admin/rooms", in))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_rooms_update",
		Description: "Update a room's name, description, schedule or capacity.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateRoomArgs) (*mcp.CallToolResult, any, error) {
		body := map[string]any{}
		if in.Name != nil {
			body["name"] = *in.Name
		}
		if in.Description != nil {
			body["description"] = *in.Description
		}
		if in.ScheduledAt != nil {
			body["scheduledAt"] = *in.ScheduledAt
		}
		if in.MaxParticipants != nil {
			body["maxParticipants"] = *in.MaxParticipants
		}
		return reply(c.patch(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID), body))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_rooms_archive",
		Description: "Archive a room (soft delete): it stays in the database but is no longer joinable.",
		Annotations: destroys(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.delete(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_rooms_reactivate",
		Description: "Restore an archived room to active, making it joinable again.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)+"/reactivate", nil))
	})
}
