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

// scribeTimeout bounds one ElevenLabs Scribe transcription request.
const scribeTimeout = 20 * time.Minute

// ScribeClient calls the ElevenLabs Scribe speech-to-text API, which returns a
// diarized, word-timestamped transcript of a single mixed audio file. It backs
// the "composite" transcription mode.
type ScribeClient struct {
	endpoint string
	apiKey   string
	model    string
	http     *http.Client
}

// NewScribeClient builds a Scribe client, or returns nil when no API key is
// configured so "composite" transcription degrades gracefully.
func NewScribeClient(cfg config.TranscriptionConfig) *ScribeClient {
	key := strings.TrimSpace(cfg.ScribeAPIKey)
	if key == "" {
		return nil
	}
	// Normalise the base: accept it with or without a trailing "/v1", so a
	// bare proxy origin and the API's own "…/v1" URL both work.
	base := strings.TrimRight(strings.TrimSpace(cfg.ScribeBaseURL), "/")
	base = strings.TrimSuffix(base, "/v1")
	model := strings.TrimSpace(cfg.ScribeModel)
	if model == "" {
		model = "scribe_v1"
	}
	return &ScribeClient{
		endpoint: base + "/v1/speech-to-text",
		apiKey:   key,
		model:    model,
		http:     &http.Client{Timeout: scribeTimeout},
	}
}

// ScribeWord is one diarized, timestamped word (seconds).
type ScribeWord struct {
	Text    string
	Start   float64
	End     float64
	Speaker string
}

// ScribeResult is a Scribe transcription response.
type ScribeResult struct {
	Language string
	Words    []ScribeWord
}

// Transcribe sends one audio file and returns its diarized word timeline.
func (c *ScribeClient) Transcribe(ctx context.Context, filename string, audio []byte) (ScribeResult, error) {
	body, contentType, err := buildScribeForm(c.model, filename, audio)
	if err != nil {
		return ScribeResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, body)
	if err != nil {
		return ScribeResult{}, fmt.Errorf("build scribe request: %w", err)
	}
	req.Header.Set("xi-api-key", c.apiKey)
	req.Header.Set("Content-Type", contentType)

	resp, err := c.http.Do(req)
	if err != nil {
		return ScribeResult{}, fmt.Errorf("call scribe api: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return ScribeResult{}, fmt.Errorf("read scribe response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return ScribeResult{}, fmt.Errorf("scribe api status %d: %s",
			resp.StatusCode, truncate(string(raw), 300))
	}
	return parseScribeResult(raw)
}

// buildScribeForm assembles the multipart body: the audio file plus the model
// and the diarization / word-timestamp flags.
func buildScribeForm(model, filename string, audio []byte) (io.Reader, string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	fields := [][2]string{
		{"model_id", model},
		{"diarize", "true"},
		{"timestamps_granularity", "word"},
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

// scribeResponse is the subset of an ElevenLabs Scribe response we use.
type scribeResponse struct {
	LanguageCode string `json:"language_code"`
	Words        []struct {
		Text      string  `json:"text"`
		Start     float64 `json:"start"`
		End       float64 `json:"end"`
		Type      string  `json:"type"`
		SpeakerID string  `json:"speaker_id"`
	} `json:"words"`
}

func parseScribeResult(raw []byte) (ScribeResult, error) {
	var r scribeResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return ScribeResult{}, fmt.Errorf("decode scribe response: %w", err)
	}
	out := ScribeResult{Language: r.LanguageCode}
	for _, w := range r.Words {
		// Only real words carry text — skip spacing and audio-event tokens.
		if w.Type != "word" {
			continue
		}
		text := strings.TrimSpace(w.Text)
		if text == "" {
			continue
		}
		out.Words = append(out.Words, ScribeWord{
			Text:    text,
			Start:   w.Start,
			End:     w.End,
			Speaker: w.SpeakerID,
		})
	}
	return out, nil
}
