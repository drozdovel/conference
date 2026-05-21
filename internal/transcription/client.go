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

// Word is one timestamped word (seconds). Word-level timestamps let segments
// from different speakers be interleaved precisely on the meeting timeline —
// an interruption lands exactly where it happened, not after the other
// speaker's whole turn.
type Word struct {
	Start float64
	End   float64
	Text  string
}

// Result is a provider transcription response. Words is preferred when the
// provider returns word-level timestamps; Utterances is the segment-level
// fallback for providers that do not.
type Result struct {
	Language   string
	Words      []Word
	Utterances []Utterance
	// Dropped counts segments removed as likely hallucinations (see filter.go).
	Dropped int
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
		// Word timestamps drive speaker-interleaving on the merged timeline;
		// segment timestamps are kept for the hallucination filter and as a
		// fallback for providers that do not return words.
		{"timestamp_granularities[]", "segment"},
		{"timestamp_granularities[]", "word"},
		// temperature 0 is greedy decoding: it makes the result deterministic
		// and disables Whisper's temperature-fallback ladder, whose random
		// re-rolls otherwise drop clauses from clean, silence-stripped audio.
		{"temperature", "0"},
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
	Language string       `json:"language"`
	Text     string       `json:"text"`
	Segments []apiSegment `json:"segments"`
	Words    []apiWord    `json:"words"`
}

// apiWord is one word-level timestamp from a verbose_json response.
type apiWord struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// apiSegment is one timestamped span of a verbose_json response. The three
// score fields are Whisper quality signals used to drop hallucinated segments;
// a provider that omits them leaves the segment untouched (see filter.go).
type apiSegment struct {
	Start            float64 `json:"start"`
	End              float64 `json:"end"`
	Text             string  `json:"text"`
	NoSpeechProb     float64 `json:"no_speech_prob"`
	AvgLogprob       float64 `json:"avg_logprob"`
	CompressionRatio float64 `json:"compression_ratio"`
}

func parseResult(raw []byte) (Result, error) {
	var r apiResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return Result{}, fmt.Errorf("decode transcription response: %w", err)
	}

	kept, dropped := filterHallucinations(r.Segments)
	out := Result{Language: r.Language, Dropped: dropped}

	// Prefer word-level timestamps: they let the merge interleave speakers
	// precisely. Words inside a segment dropped as a hallucination are dropped
	// with it, so the silence/noise filtering still applies.
	if len(r.Words) > 0 {
		bad := hallucinatedRanges(r.Segments)
		for _, w := range r.Words {
			text := strings.TrimSpace(w.Word)
			if text == "" || inAnyRange(bad, (w.Start+w.End)/2) {
				continue
			}
			out.Words = append(out.Words, Word{Start: w.Start, End: w.End, Text: text})
		}
		return out, nil
	}

	// Segment-level fallback for providers without word timestamps.
	if len(r.Segments) == 0 {
		if text := strings.TrimSpace(r.Text); text != "" {
			out.Utterances = append(out.Utterances, Utterance{Text: text})
		}
		return out, nil
	}
	for _, seg := range kept {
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
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
