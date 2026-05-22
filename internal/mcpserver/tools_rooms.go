package mcpserver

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

// createRoomArgs creates a room.
type createRoomArgs struct {
	Name            string   `json:"name" jsonschema:"the room's display name"`
	Description     string   `json:"description,omitempty" jsonschema:"optional room description"`
	Password        string   `json:"password,omitempty" jsonschema:"optional join password; if set, waitingRoom must be true too"`
	WaitingRoom     bool     `json:"waitingRoom,omitempty" jsonschema:"enable the waiting room; requires a non-empty password"`
	PrivateSessions bool     `json:"privateSessions,omitempty" jsonschema:"restrict the room and its session history to the owner and memberIds"`
	MemberIDs       []string `json:"memberIds,omitempty" jsonschema:"user UUIDs granted access while privateSessions is on (the owner always has access)"`
	ScheduledAt     string   `json:"scheduledAt,omitempty" jsonschema:"optional scheduled start as an RFC3339 timestamp, e.g. 2026-06-01T15:00:00Z"`
	MaxParticipants int      `json:"maxParticipants,omitempty" jsonschema:"optional participant cap, 1-500 (default 50)"`
}

// updateRoomArgs applies a partial update to a room.
type updateRoomArgs struct {
	RoomID          string    `json:"roomId" jsonschema:"the room's UUID"`
	Name            *string   `json:"name,omitempty" jsonschema:"new name; omit to leave unchanged"`
	Description     *string   `json:"description,omitempty" jsonschema:"new description; omit to leave unchanged"`
	Password        *string   `json:"password,omitempty" jsonschema:"new join password; password and waitingRoom must agree (both set or both empty); omit to leave unchanged"`
	WaitingRoom     *bool     `json:"waitingRoom,omitempty" jsonschema:"enable/disable the waiting room; must agree with password; omit to leave unchanged"`
	PrivateSessions *bool     `json:"privateSessions,omitempty" jsonschema:"restrict the room to its owner and memberIds; omit to leave unchanged"`
	MemberIDs       *[]string `json:"memberIds,omitempty" jsonschema:"replace the access list with these user UUIDs; omit to leave unchanged"`
	ScheduledAt     *string   `json:"scheduledAt,omitempty" jsonschema:"new scheduled start as an RFC3339 timestamp; omit to leave unchanged"`
	MaxParticipants *int      `json:"maxParticipants,omitempty" jsonschema:"new participant cap, 1-500; omit to leave unchanged"`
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
		Description: "Create a room.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createRoomArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, "/admin/rooms", in))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "conference_rooms_update",
		Description: "Update a room's name, description, schedule, capacity, " +
			"join password, waiting room or session privacy.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateRoomArgs) (*mcp.CallToolResult, any, error) {
		body := map[string]any{}
		if in.Name != nil {
			body["name"] = *in.Name
		}
		if in.Description != nil {
			body["description"] = *in.Description
		}
		if in.Password != nil {
			body["password"] = *in.Password
		}
		if in.WaitingRoom != nil {
			body["waitingRoom"] = *in.WaitingRoom
		}
		if in.PrivateSessions != nil {
			body["privateSessions"] = *in.PrivateSessions
		}
		if in.MemberIDs != nil {
			body["memberIds"] = *in.MemberIDs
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
