package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// companyRenameArgs renames the caller's company.
type companyRenameArgs struct {
	Name string `json:"name" jsonschema:"the company's new display name"`
}

// registerCompanyTools registers the company read/rename tools.
func registerCompanyTools(s *mcp.Server, c *Client) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_company_get",
		Description: "Get the caller's company: id, name and timestamps.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.get(ctx, "/admin/company"))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "conference_company_rename",
		Description: "Rename the caller's company.",
		Annotations: writes(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in companyRenameArgs) (*mcp.CallToolResult, any, error) {
		return reply(c.patch(ctx, "/admin/company", in))
	})
}
