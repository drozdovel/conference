package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	defaultBaseURL = "http://localhost:8080"
	apiPrefix      = "/api/v1"
	maxResponse    = 4 << 20 // 4 MiB cap on a response body
	requestTimeout = 30 * time.Second
)

// Client is a thin, authenticated HTTP client for the Conference admin API. It
// targets the versioned /api/v1 surface and carries a long-lived API token.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewClient builds a Client from the environment:
//
//	CONFERENCE_API_TOKEN  long-lived API token minted in company settings (required)
//	CONFERENCE_API_URL    backend base URL (optional, default http://localhost:8080)
func NewClient() (*Client, error) {
	token := strings.TrimSpace(os.Getenv("CONFERENCE_API_TOKEN"))
	if token == "" {
		return nil, errors.New("CONFERENCE_API_TOKEN is required")
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("CONFERENCE_API_URL")), "/")
	if base == "" {
		base = defaultBaseURL
	}
	return &Client{
		baseURL: base,
		token:   token,
		http:    &http.Client{Timeout: requestTimeout},
	}, nil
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

// do issues one authenticated request and returns the response body. A non-2xx
// status becomes an *apiError; transport and decoding failures are wrapped.
func (c *Client) do(ctx context.Context, method, path string, body any) (string, error) {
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
	req.Header.Set("Authorization", "Bearer "+c.token)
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
