package mcpserver

import "github.com/modelcontextprotocol/go-sdk/mcp"

// noArgs is the input type for tools that take no parameters.
type noArgs struct{}

func ptrBool(v bool) *bool { return &v }

// readOnly annotates a tool that never modifies company state.
func readOnly() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true}
}

// writes annotates a tool that changes state additively (create/update).
func writes() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{DestructiveHint: ptrBool(false)}
}

// destroys annotates a tool whose change can lose data (delete/archive/remove).
func destroys() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{DestructiveHint: ptrBool(true)}
}

// reply turns a Conference API response into an MCP tool result. On error the
// error is handed back to the SDK, which surfaces it to the model as a failed
// (IsError) result so it can correct rather than abort the session.
func reply(body string, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: body}},
	}, nil, nil
}
