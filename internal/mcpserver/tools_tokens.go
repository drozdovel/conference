package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerTokenTools registers the API-token listing tool.
//
// Minting and revoking tokens are deliberately not exposed: a freshly minted
// secret would land in the model's context. Manage tokens from the company
// settings UI instead.
func registerTokenTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "conference_api_tokens_list",
		Description: "List the company's API tokens (metadata only — secrets are never " +
			"returned). Mint or revoke tokens from the company settings UI.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/api-tokens"))
	})
}
