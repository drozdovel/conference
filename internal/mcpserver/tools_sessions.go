package mcpserver

import (
	"context"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sessionsListArgs filters the company-wide meeting session search.
type sessionsListArgs struct {
	From   string `json:"from,omitempty" jsonschema:"only sessions started at or after this RFC3339 timestamp, e.g. 2026-01-01T00:00:00Z"`
	To     string `json:"to,omitempty" jsonschema:"only sessions started at or before this RFC3339 timestamp"`
	RoomID string `json:"roomId,omitempty" jsonschema:"restrict the search to one room by its UUID"`
	Status string `json:"status,omitempty" jsonschema:"filter by status: live or ended"`
	Search string `json:"search,omitempty" jsonschema:"free-text query matched against a session's name, tags, chat and transcript"`
	Limit  int    `json:"limit,omitempty" jsonschema:"page size, 1-200 (default 50)"`
	Offset int    `json:"offset,omitempty" jsonschema:"number of results to skip, for pagination"`
}

// sessionIDArgs identifies a single meeting session by id.
type sessionIDArgs struct {
	SessionID string `json:"sessionId" jsonschema:"the meeting session's UUID"`
}

// sessionUpdateArgs sets a meeting session's label. An omitted field is left
// unchanged; an explicit empty tags array clears the tags.
type sessionUpdateArgs struct {
	SessionID string    `json:"sessionId" jsonschema:"the meeting session's UUID"`
	Name      *string   `json:"name,omitempty" jsonschema:"new name for the session; omit to leave unchanged"`
	Tags      *[]string `json:"tags,omitempty" jsonschema:"replacement tag set; omit to leave unchanged, send [] to clear"`
}

// registerSessionTools registers the meeting-session query tools.
func registerSessionTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "conference_sessions_list",
		Description: "Search past and live meeting sessions across the whole company, " +
			"with optional date-range, room and status filters. Returns a paginated " +
			"page: {items, total, limit, offset}.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sessionsListArgs) (*mcp.CallToolResult, any, error) {
		q := url.Values{}
		if in.From != "" {
			q.Set("from", in.From)
		}
		if in.To != "" {
			q.Set("to", in.To)
		}
		if in.RoomID != "" {
			q.Set("roomId", in.RoomID)
		}
		if in.Status != "" {
			q.Set("status", in.Status)
		}
		if in.Search != "" {
			q.Set("search", in.Search)
		}
		if in.Limit > 0 {
			q.Set("limit", strconv.Itoa(in.Limit))
		}
		if in.Offset > 0 {
			q.Set("offset", strconv.Itoa(in.Offset))
		}
		path := "/admin/sessions"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		return reply(c.get(ctx, path))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_session_get",
		Description: "Get full detail for one meeting session: timing, participants, recordings and transcript.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sessionIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/sessions/"+url.PathEscape(in.SessionID)))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_room_sessions_list",
		Description: "List every meeting session for a single room.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in roomIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/rooms/"+url.PathEscape(in.RoomID)+"/sessions"))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "conference_session_update",
		Description: "Set a meeting session's label — its name and tags — so it can be " +
			"marked and found later. Omit a field to leave it unchanged; send an " +
			"empty tags array to clear the tags.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sessionUpdateArgs) (*mcp.CallToolResult, any, error) {
		body := map[string]any{}
		if in.Name != nil {
			body["name"] = *in.Name
		}
		if in.Tags != nil {
			body["tags"] = *in.Tags
		}
		return reply(c.patch(ctx, "/admin/sessions/"+url.PathEscape(in.SessionID), body))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "conference_session_delete",
		Description: "Permanently delete a meeting session and everything it " +
			"produced — its chat, transcript, participants and recordings, " +
			"including the stored video and audio files. A meeting still in " +
			"progress cannot be deleted.",
		Annotations: destroys(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sessionIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.delete(ctx, "/admin/sessions/"+url.PathEscape(in.SessionID)))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "conference_session_transcribe",
		Description: "Start (or re-run) transcription for a meeting session. Runs in the " +
			"background; requires a transcription provider to be configured on the backend.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sessionIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, "/admin/sessions/"+url.PathEscape(in.SessionID)+"/transcribe", nil))
	})
}
