package mcpserver

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// createUserArgs adds a user to the caller's company.
type createUserArgs struct {
	Name     string `json:"name" jsonschema:"the user's display name"`
	Email    string `json:"email" jsonschema:"the user's email address; must be unique within the company"`
	Password string `json:"password" jsonschema:"the user's initial password, at least 8 characters"`
	Role     string `json:"role" jsonschema:"the user's role: admin or member"`
}

// updateUserArgs applies a partial update to a team member.
type updateUserArgs struct {
	UserID string  `json:"userId" jsonschema:"the target user's UUID"`
	Name   *string `json:"name,omitempty" jsonschema:"new display name; omit to leave unchanged"`
	Role   *string `json:"role,omitempty" jsonschema:"new role: admin or member; omit to leave unchanged"`
}

// userIDArgs identifies a single user by id.
type userIDArgs struct {
	UserID string `json:"userId" jsonschema:"the target user's UUID"`
}

// registerUserTools registers the team-member management tools.
func registerUserTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_users_list",
		Description: "List every user in the caller's company.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/users"))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_users_create",
		Description: "Add a user to the caller's company.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createUserArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.post(ctx, "/admin/users", in))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_users_update",
		Description: "Update a user's name or role. The company's last admin cannot be demoted.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateUserArgs) (*mcp.CallToolResult, any, error) {
		body := map[string]any{}
		if in.Name != nil {
			body["name"] = *in.Name
		}
		if in.Role != nil {
			body["role"] = *in.Role
		}
		return reply(c.patch(ctx, "/admin/users/"+url.PathEscape(in.UserID), body))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_users_delete",
		Description: "Remove a user from the company. The company's last admin cannot be deleted.",
		Annotations: destroys(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in userIDArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.delete(ctx, "/admin/users/"+url.PathEscape(in.UserID)))
	})
}
