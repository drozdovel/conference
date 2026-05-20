// Package mcpserver builds the Conference MCP endpoint: a Streamable-HTTP MCP
// handler that exposes the company-admin HTTP API to MCP clients such as Claude
// Code. It is mounted at /mcp on the API server — not a separate process.
// Every tool forwards to the versioned /api/v1 surface. The handler holds no
// credential of its own — each MCP request carries an "Authorization: Bearer"
// token, which is forwarded to the API as the caller's identity (see auth.go).
package mcpserver

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// NewHandler builds the Streamable-HTTP MCP handler, mounted at /mcp on the API
// server. apiBaseURL is the origin of the Conference API the tools call — a
// loopback address, since the handler runs inside the API process itself.
//
// The MCP server is stateless: every request stands on its own, which suits a
// per-request-authenticated proxy and avoids session bookkeeping. The inbound
// bearer token is lifted into the request context before any tool handler runs,
// so every API call authenticates as the calling MCP client (see auth.go).
func NewHandler(apiBaseURL string) http.Handler {
	client := newClient(apiBaseURL)

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "conference",
		Title:   "Conference admin",
		Version: "1.0.0",
	}, nil)

	server.AddReceivingMiddleware(bearerAuthMiddleware)

	registerCompanyTools(server, client)
	registerUserTools(server, client)
	registerRoomTools(server, client)
	registerSessionTools(server, client)
	registerRecordingTools(server, client)
	registerParticipantTools(server, client)
	registerTokenTools(server, client)

	return mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
}
