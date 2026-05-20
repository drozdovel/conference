package mcpserver

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ctxKey is the unexported type for context keys defined in this package.
type ctxKey int

// tokenKey indexes the caller's Conference API bearer token in a context.
const tokenKey ctxKey = 0

// withToken returns a copy of ctx carrying the caller's API token.
func withToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, tokenKey, token)
}

// tokenFromContext returns the API token carried by ctx, or "" when absent.
func tokenFromContext(ctx context.Context) string {
	token, _ := ctx.Value(tokenKey).(string)
	return token
}

// bearerAuthMiddleware is receiving middleware that copies the inbound MCP
// request's "Authorization: Bearer" token into the context, where the Client
// picks it up. The server keeps no credential of its own — each tool call
// authenticates to the Conference API as the MCP client that made the request.
func bearerAuthMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if extra := req.GetExtra(); extra != nil {
			if token := bearerToken(extra.Header); token != "" {
				ctx = withToken(ctx, token)
			}
		}
		return next(ctx, method, req)
	}
}

// bearerToken extracts the credential from an "Authorization: Bearer <token>"
// header. It returns "" when the header is missing or not a bearer credential.
func bearerToken(h http.Header) string {
	if h == nil {
		return ""
	}
	token, ok := strings.CutPrefix(h.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return strings.TrimSpace(token)
}
