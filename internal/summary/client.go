package summary

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/botassist/conference/internal/config"
)

// chatTimeout bounds one summary chat-completion request. Generous enough for a
// reasoning-heavy model on a long transcript but short of any HTTP idle timeout
// upstream would impose.
const chatTimeout = 5 * time.Minute

// Client calls an OpenAI-spec /chat/completions endpoint. It is provider
// agnostic — any service that speaks that contract works, so the vendor is
// chosen entirely through SummaryConfig.
type Client struct {
	baseURL       string
	apiKey        string
	model         string
	maxInputChars int
	http          *http.Client
}

// NewClient builds a summary Client, or returns nil when the provider is not
// configured (missing base URL or API key) so summarization degrades
// gracefully — the rest of the pipeline keeps running.
func NewClient(cfg config.SummaryConfig) *Client {
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.APIKey) == "" {
		return nil
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "qwen/qwen3-30b-a3b"
	}
	max := cfg.MaxInputChars
	if max <= 0 {
		max = 60000
	}
	return &Client{
		baseURL:       strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		apiKey:        strings.TrimSpace(cfg.APIKey),
		model:         model,
		maxInputChars: max,
		http:          &http.Client{Timeout: chatTimeout},
	}
}

// Model is the chat-completion model this client requests.
func (c *Client) Model() string { return c.model }

// MaxInputChars is the cap the worker should truncate a transcript to before
// calling Summarize.
func (c *Client) MaxInputChars() int { return c.maxInputChars }

// Summarize asks the chat model to turn transcript into a Markdown summary
// using the supplied system prompt. The transcript should already be truncated
// to MaxInputChars by the caller.
func (c *Client) Summarize(ctx context.Context, systemPrompt, transcript string) (string, error) {
	payload := chatRequest{
		Model:       c.model,
		Temperature: 0.2,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: transcript},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal chat request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build chat request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("call chat api: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("read chat response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("chat api status %d: %s",
			resp.StatusCode, truncate(string(raw), 300))
	}

	var decoded chatResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return "", fmt.Errorf("decode chat response: %w", err)
	}
	if len(decoded.Choices) == 0 {
		return "", fmt.Errorf("chat api returned no choices")
	}
	content := strings.TrimSpace(decoded.Choices[0].Message.Content)
	if content == "" {
		return "", fmt.Errorf("chat api returned empty content")
	}
	return content, nil
}

// chatRequest is the subset of an OpenAI-spec chat-completions payload we use.
type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatResponse is the subset of an OpenAI-spec chat-completions response we
// read. We only need the first choice's assistant message content.
type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
