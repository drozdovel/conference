package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultBaseURL = "http://localhost:8080"
	apiPrefix      = "/api/v1"
	maxResponse    = 4 << 20 // 4 MiB cap on a response body
	requestTimeout = 30 * time.Second
)

// Client is a thin HTTP client for the Conference admin API. It targets the
// versioned /api/v1 surface; it carries no credential of its own — each request
// is authenticated with the caller's token taken from the context (see auth.go).
type Client struct {
	baseURL string
	http    *http.Client
}

// newClient builds a Client targeting the Conference API at baseURL. No API
// token is read or stored — tokens arrive per request, carried by the incoming
// MCP call (see auth.go).
func newClient(baseURL string) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = defaultBaseURL
	}
	return &Client{
		baseURL: base,
		http:    &http.Client{Timeout: requestTimeout},
	}
}

// apiError is a non-2xx response from the API. Its message carries the status
// and the server's error text so the model can see what went wrong.
type apiError struct {
	status int
	body   string
}

func (e *apiError) Error() string {
	if e.body == "" {
		return fmt.Sprintf("conference API returned HTTP %d", e.status)
	}
	return fmt.Sprintf("conference API returned HTTP %d: %s", e.status, e.body)
}

func (c *Client) get(ctx context.Context, path string) (string, error) {
	return c.do(ctx, http.MethodGet, path, nil)
}

func (c *Client) post(ctx context.Context, path string, body any) (string, error) {
	return c.do(ctx, http.MethodPost, path, body)
}

func (c *Client) patch(ctx context.Context, path string, body any) (string, error) {
	return c.do(ctx, http.MethodPatch, path, body)
}

func (c *Client) delete(ctx context.Context, path string) (string, error) {
	return c.do(ctx, http.MethodDelete, path, nil)
}

// do issues one authenticated request and returns the response body. The bearer
// token is taken from ctx, where bearerAuthMiddleware put it; a request that
// carries none is rejected before any network call. A non-2xx status becomes an
// *apiError; transport and decoding failures are wrapped.
func (c *Client) do(ctx context.Context, method, path string, body any) (string, error) {
	token := tokenFromContext(ctx)
	if token == "" {
		return "", errors.New("missing API token: the MCP request carried no 'Authorization: Bearer' header")
	}

	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return "", fmt.Errorf("encode request body: %w", err)
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+apiPrefix+path, reader)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("request %s %s failed: %w", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &apiError{status: resp.StatusCode, body: strings.TrimSpace(string(raw))}
	}
	return string(raw), nil
}
