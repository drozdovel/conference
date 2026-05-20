package transcription

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/botassist/conference/internal/config"
)

// transcribeTimeout bounds a single audio file's transcription request.
const transcribeTimeout = 15 * time.Minute

// Client calls an OpenAI-spec audio-transcription endpoint. It is provider
// agnostic: any service exposing POST /audio/transcriptions works, so the
// concrete provider can be swapped purely through configuration.
type Client struct {
	baseURL  string
	apiKey   string
	model    string
	language string
	http     *http.Client
}

// NewClient builds a transcription client, or returns nil when the provider is
// not configured (missing base URL or API key) so transcription degrades
// gracefully instead of failing at startup.
func NewClient(cfg config.TranscriptionConfig) *Client {
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.APIKey) == "" {
		return nil
	}
	return &Client{
		baseURL:  strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		apiKey:   strings.TrimSpace(cfg.APIKey),
		model:    strings.TrimSpace(cfg.Model),
		language: strings.TrimSpace(cfg.Language),
		http:     &http.Client{Timeout: transcribeTimeout},
	}
}

// Model is the transcription model this client requests.
func (c *Client) Model() string { return c.model }

// Utterance is one timestamped span of speech (seconds) as returned by the
// transcription provider.
type Utterance struct {
	Start float64
	End   float64
	Text  string
}

// Result is a provider transcription response.
type Result struct {
	Language   string
	Utterances []Utterance
}

// Transcribe sends one audio file and returns its timestamped segments.
func (c *Client) Transcribe(ctx context.Context, filename string, audio []byte) (Result, error) {
	body, contentType, err := buildForm(c.model, c.language, filename, audio)
	if err != nil {
		return Result{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/audio/transcriptions", body)
	if err != nil {
		return Result{}, fmt.Errorf("build transcription request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", contentType)

	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("call transcription api: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return Result{}, fmt.Errorf("read transcription response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("transcription api status %d: %s",
			resp.StatusCode, truncate(string(raw), 300))
	}
	return parseResult(raw)
}

// buildForm assembles the multipart body for an OpenAI-spec transcription
// request, asking for verbose JSON with per-segment timestamps. A non-empty
// language is sent as a hint; empty leaves the provider to auto-detect.
func buildForm(model, language, filename string, audio []byte) (io.Reader, string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	fields := [][2]string{
		{"model", model},
		{"response_format", "verbose_json"},
		{"timestamp_granularities[]", "segment"},
	}
	if language != "" {
		fields = append(fields, [2]string{"language", language})
	}
	for _, f := range fields {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			return nil, "", fmt.Errorf("write form field %s: %w", f[0], err)
		}
	}

	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, "", fmt.Errorf("create form file: %w", err)
	}
	if _, err := fw.Write(audio); err != nil {
		return nil, "", fmt.Errorf("write audio: %w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, "", fmt.Errorf("close form: %w", err)
	}
	return &buf, mw.FormDataContentType(), nil
}

// apiResponse is the subset of an OpenAI-spec verbose_json response we use.
type apiResponse struct {
	Language string `json:"language"`
	Text     string `json:"text"`
	Segments []struct {
		Start float64 `json:"start"`
		End   float64 `json:"end"`
		Text  string  `json:"text"`
	} `json:"segments"`
}

func parseResult(raw []byte) (Result, error) {
	var r apiResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return Result{}, fmt.Errorf("decode transcription response: %w", err)
	}

	out := Result{Language: r.Language}
	for _, seg := range r.Segments {
		text := strings.TrimSpace(seg.Text)
		if text == "" {
			continue
		}
		out.Utterances = append(out.Utterances, Utterance{
			Start: seg.Start,
			End:   seg.End,
			Text:  text,
		})
	}
	// Some providers omit segments and return only the full transcript text.
	if len(out.Utterances) == 0 {
		if text := strings.TrimSpace(r.Text); text != "" {
			out.Utterances = append(out.Utterances, Utterance{Text: text})
		}
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
