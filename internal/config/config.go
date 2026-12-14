// Package config loads runtime configuration from environment variables.
package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config is the fully-resolved application configuration.
type Config struct {
	HTTPAddr    string
	CORSOrigins []string
	// PublicDir is the directory holding the built SPA the API also serves
	// (monolith deploy). When it has no index.html — local API-only dev — only
	// the API routes stay active.
	PublicDir string

	DatabaseURL      string
	DatabaseMaxConns int32
	MigrateOnStart   bool

	JWTSecret                string
	TeachersCallToken        string
	TeachersCallWebhookURL   string
	TeachersCallWebhookToken string
	TeachersRoomNamespace    string
	SignalingLimit           int

	LiveKit       LiveKitConfig
	Room          RoomConfig
	S3            S3Config
	Recording     RecordingConfig
	Transcription TranscriptionConfig
	Summary       SummaryConfig
}

// RecordingConfig toggles the recording pipeline paths. The legacy live
// composite (room_composite egress, headless-Chrome render) runs in parallel
// with the offline composite (per-track captures + ffmpeg render) during the
// migration; disabling it leaves only the offline path, which is the target
// state once that path is validated. Will go away once the live path is
// removed entirely.
type RecordingConfig struct {
	LiveCompositeEnabled bool
	// CompositeFFmpegThreads caps how many threads libx264 + the filter
	// graph use per render. ffmpeg defaults to "as many as it wants", which
	// for an offline render means saturating every core for the few seconds
	// the render takes — fine on a dedicated worker box, painful on a dev
	// laptop or a shared host. 0 leaves ffmpeg's default (no -threads flag).
	CompositeFFmpegThreads int
	// KeepTrackCaptures retains the per-track raw captures (camera, screen,
	// audio) after a successful composite render. The default is true because
	// a successful ffmpeg exit can still be visually bad if a browser/egress
	// bug produced black frames; keeping raw captures is the only way to
	// re-render after fixing the compositor. Set false to reclaim storage once
	// the video path is trusted.
	KeepTrackCaptures bool
	// InProcessWorkersEnabled lets the API process also claim composite +
	// transcription + summary jobs from the shared queues. The default true
	// keeps single-box installs (just M1) working. In a split deployment
	// where a dedicated `-worker` box (M2) is the only one that should run
	// ffmpeg renders — so the API box never competes for memory with a
	// 1080p ffmpeg run — set this false on the API process.
	InProcessWorkersEnabled bool
}

// LiveKitConfig holds SFU connection details.
type LiveKitConfig struct {
	APIURL    string // backend -> LiveKit (HTTP)
	WSURL     string // browser -> LiveKit (WebSocket)
	APIKey    string
	APISecret string
}

// RoomConfig holds defaults applied to every LiveKit room created by the backend.
type RoomConfig struct {
	EmptyTimeout     uint32
	DepartureTimeout uint32
	MaxParticipants  uint32
}

// S3Config holds the recording storage target.
type S3Config struct {
	Endpoint       string
	EgressEndpoint string
	Region         string
	Bucket         string
	Prefix         string // key prefix for every recording object, e.g. "record/"
	AccessKey      string
	SecretKey      string
	ForcePathStyle bool
}

// TranscriptionConfig holds the post-meeting transcription provider. The
// provider is abstract: any service exposing an OpenAI-spec
// POST /audio/transcriptions endpoint works, so it can be swapped purely
// through these env vars. Transcription stays disabled while it is unset.
type TranscriptionConfig struct {
	BaseURL string
	APIKey  string
	Model   string
	// Language is an optional ISO-639-1 hint (e.g. "ru") passed to the
	// provider. Empty leaves the provider to auto-detect the spoken language.
	Language string
	// KeepAudio retains the per-participant audio files (the per-track egress
	// OGGs in recording_files / S3) after transcription instead of purging
	// them. Useful while debugging the transcription pipeline; set false to
	// reclaim storage once it is trusted.
	KeepAudio bool
	// Mode selects the transcription pipeline. "tracks" (default) transcribes
	// each participant's server-side egress audio (one OGG/Opus per
	// microphone) separately and merges them — independent of the browser, so
	// a flaky mobile client cannot lose the transcript. "composite" sends the
	// single composite-video audio to the diarizing ElevenLabs Scribe provider.
	Mode string
	// Scribe* configure the ElevenLabs Scribe provider used by "composite"
	// mode. ScribeBaseURL may be the API itself or a reverse proxy; a trailing
	// "/v1" is optional. Scribe is unavailable while ScribeAPIKey is empty.
	ScribeBaseURL string
	ScribeAPIKey  string
	ScribeModel   string
}

// CompositeMode reports whether transcription runs in single-file diarized
// ("composite") mode rather than per-participant ("tracks") mode.
func (t TranscriptionConfig) CompositeMode() bool { return t.Mode == "composite" }

// SummaryConfig holds the post-meeting AI-summary provider. It talks to any
// OpenAI-spec POST /chat/completions endpoint (OpenAI, an aggregator/router, a
// self-hosted vLLM, …), so the provider is selected purely through these env
// vars. Summarization stays disabled while it is unset.
type SummaryConfig struct {
	BaseURL string
	APIKey  string
	Model   string
	// MaxInputChars caps how much transcript text the worker sends to the
	// model. The transcript is truncated, never split — a meeting longer than
	// this loses its tail rather than billing for multiple requests. Defaults
	// to ~60k characters, which fits comfortably inside the context window of
	// every model we care about while leaving room for the prompt + output.
	MaxInputChars int
}

// Load reads .env (if present) and resolves configuration, failing fast on
// missing required values.
func Load(mediaAPI bool) (Config, error) {
	// .env is optional: in production the environment is populated directly.
	_ = godotenv.Load()

	cfg := Config{
		HTTPAddr:         env("HTTP_ADDR", ":8080"),
		CORSOrigins:      splitCSV(env("CORS_ORIGINS", "http://localhost:5173")),
		PublicDir:        env("PUBLIC_DIR", "public"),
		DatabaseURL:      env("DATABASE_URL", ""),
		DatabaseMaxConns: int32(envInt("DATABASE_MAX_CONNS", 10)),
		MigrateOnStart:   envBool("APP_CALLS_MIGRATE_ON_START", true),

		JWTSecret:                env("JWT_SECRET", ""),
		TeachersCallToken:        env("APP_CALLS_TOKEN", ""),
		TeachersCallWebhookURL:   env("APP_CALLS_WEBHOOK_URL", ""),
		TeachersCallWebhookToken: env("APP_CALLS_WEBHOOK_TOKEN", ""),
		TeachersRoomNamespace:    env("APP_CALLS_ROOM_NAMESPACE", ""),
		SignalingLimit:           envInt("APP_CALLS_SIGNALING_LIMIT", 2048),

		LiveKit: LiveKitConfig{
			APIURL:    env("LIVEKIT_API_URL", "http://localhost:7880"),
			WSURL:     env("LIVEKIT_WS_URL", "ws://localhost:7880"),
			APIKey:    env("LIVEKIT_API_KEY", ""),
			APISecret: env("LIVEKIT_API_SECRET", ""),
		},
		Room: RoomConfig{
			EmptyTimeout:     uint32(envInt("ROOM_EMPTY_TIMEOUT", 300)),
			DepartureTimeout: uint32(envInt("ROOM_DEPARTURE_TIMEOUT", 20)),
			MaxParticipants:  uint32(envInt("ROOM_MAX_PARTICIPANTS", 50)),
		},
		// S3 env names match the voice project so a single block of
		// credentials works across both; legacy S3_* names stay as fallbacks.
		S3: S3Config{
			Endpoint:       envAny("", "S3_ENDPOINT_URL", "S3_ENDPOINT"),
			EgressEndpoint: env("S3_EGRESS_ENDPOINT_URL", ""),
			Region:         envAny("us-east-1", "AWS_DEFAULT_REGION", "S3_REGION"),
			Bucket:         env("S3_BUCKET", ""),
			Prefix:         env("S3_PREFIX", "record/"),
			AccessKey:      envAny("", "AWS_ACCESS_KEY_ID", "S3_ACCESS_KEY"),
			SecretKey:      envAny("", "AWS_SECRET_ACCESS_KEY", "S3_SECRET_KEY"),
			ForcePathStyle: envBool("S3_FORCE_PATH_STYLE", false),
		},
		Recording: RecordingConfig{
			LiveCompositeEnabled:    envBool("RECORDING_LIVE_COMPOSITE_ENABLED", true),
			CompositeFFmpegThreads:  envInt("FFMPEG_THREADS", 0),
			KeepTrackCaptures:       envBool("RECORDING_KEEP_TRACK_CAPTURES", true),
			InProcessWorkersEnabled: envBool("RECORDING_INPROCESS_WORKERS_ENABLED", true),
		},
		// Provider-agnostic OpenAI-spec endpoint. The COMMON_* fallbacks let a
		// single block of aggregator credentials be shared with the voice
		// project; nothing here is tied to a specific vendor.
		Transcription: TranscriptionConfig{
			BaseURL:       envAny("", "TRANSCRIPTION_BASE_URL", "COMMON_BASE_URL"),
			APIKey:        envAny("", "TRANSCRIPTION_API_KEY", "COMMON_API_KEY"),
			Model:         env("TRANSCRIPTION_MODEL", "openai/whisper-1"),
			Language:      env("TRANSCRIPTION_LANGUAGE", ""),
			KeepAudio:     envBool("TRANSCRIPTION_KEEP_AUDIO", true),
			Mode:          env("TRANSCRIPTION_MODE", "tracks"),
			ScribeBaseURL: envAny("https://elevenlabs.botamin-proxy.ru", "ELEVENLABS_API_BASE", "ELEVENLABS_BASE_URL"),
			ScribeAPIKey:  env("ELEVENLABS_API_KEY", ""),
			ScribeModel:   env("ELEVENLABS_TRANSCRIBE_MODEL", "scribe_v1"),
		},
		// Post-meeting AI summary. Uses the same OpenAI-spec chat-completions
		// pattern as transcription does for /audio/transcriptions; the COMMON_*
		// fallbacks let one aggregator credential serve both jobs.
		Summary: SummaryConfig{
			BaseURL:       envAny("", "SUMMARY_BASE_URL", "COMMON_BASE_URL"),
			APIKey:        envAny("", "SUMMARY_API_KEY", "COMMON_API_KEY"),
			Model:         env("SUMMARY_MODEL", "qwen/qwen3-30b-a3b"),
			MaxInputChars: envInt("SUMMARY_MAX_INPUT_CHARS", 60000),
		},
	}

	if err := cfg.validate(mediaAPI); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// RecordingConfigured reports whether S3 credentials are present. Recording
// endpoints stay disabled (HTTP 501) until they are.
func (c Config) RecordingConfigured() bool {
	return c.S3.Bucket != "" && c.S3.AccessKey != "" && c.S3.SecretKey != ""
}

func (c Config) validate(mediaAPI bool) error {
	if c.DatabaseURL == "" {
		return fmt.Errorf("missing required env var: DATABASE_URL")
	}
	if c.DatabaseMaxConns <= 0 {
		return fmt.Errorf("DATABASE_MAX_CONNS must be positive")
	}
	if !mediaAPI {
		return nil
	}
	if c.SignalingLimit < 0 || c.SignalingLimit > 1000000 {
		return fmt.Errorf("invalid APP_CALLS_SIGNALING_LIMIT")
	}
	if c.LiveKit.APIKey == "" || c.LiveKit.APISecret == "" {
		return fmt.Errorf("configure LIVEKIT_API_KEY and LIVEKIT_API_SECRET")
	}
	if c.JWTSecret != "" && len(c.JWTSecret) < 16 {
		return fmt.Errorf("JWT_SECRET must be at least 16 characters")
	}
	if c.TeachersRoomNamespace != "" && !roomNamespacePattern.MatchString(c.TeachersRoomNamespace) {
		return fmt.Errorf("invalid APP_CALLS_ROOM_NAMESPACE")
	}
	if c.TeachersCallToken != "" || c.TeachersCallWebhookURL != "" || c.TeachersCallWebhookToken != "" {
		if len(c.TeachersCallToken) < 32 || len(c.TeachersCallWebhookToken) < 32 || c.TeachersCallToken == c.TeachersCallWebhookToken {
			return fmt.Errorf("Teachers Calls requires distinct control and callback secrets of at least 32 characters")
		}
		mediaAPI, apiErr := url.Parse(c.LiveKit.APIURL)
		signaling, signalErr := url.Parse(c.LiveKit.WSURL)
		if apiErr != nil || signalErr != nil || mediaAPI.Host == "" ||
			(mediaAPI.Scheme != "https" && mediaAPI.Scheme != "http") || strings.EqualFold(mediaAPI.Host, signaling.Host) ||
			!callsWebhookURL(c.TeachersCallWebhookURL) || !callsURL(c.LiveKit.WSURL, "wss", "ws", "") {
			return fmt.Errorf("configure protected APP_CALLS_WEBHOOK_URL and LIVEKIT_WS_URL on the Teachers Calls gateway")
		}
	}
	return nil
}

// SessionTTL is how long an admin session JWT stays valid.
func (c Config) SessionTTL() time.Duration { return 12 * time.Hour }

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// envAny returns the first non-empty value among keys, or fallback. It lets a
// setting be supplied under either its canonical or a legacy env name.
func envAny(fallback string, keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

var roomNamespacePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

const (
	callsWebhookPath       = "/internal/v1/calls/events"
	legacyCallsWebhookPath = "/api/v1/internal/calls/events"
)

func callsWebhookURL(raw string) bool {
	return callsURL(raw, "https", "http", callsWebhookPath) || callsURL(raw, "https", "http", legacyCallsWebhookPath)
}

func callsURL(raw, secure, local, path string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.TrimSuffix(u.Path, "/") != path {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return u.Scheme == secure || u.Scheme == local
	case "teachers-http.teachers.svc.cluster.local", "teachers-http.teachers-beta.svc.cluster.local":
		if (path == callsWebhookPath || path == legacyCallsWebhookPath) && u.Scheme == "http" {
			return u.Port() == "" || u.Port() == "80"
		}
	}
	return u.Scheme == secure
}
