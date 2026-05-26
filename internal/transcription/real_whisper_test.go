//go:build integration

package transcription

import (
	"context"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/botassist/conference/internal/config"
)

func TestRealWhisperParticipantTrackTimeline(t *testing.T) {
	audioPath := os.Getenv("TRANSCRIPTION_REAL_AUDIO")
	if audioPath == "" {
		t.Skip("set TRANSCRIPTION_REAL_AUDIO to an OGG/WAV file to run this integration test")
	}
	client := NewClient(config.TranscriptionConfig{
		BaseURL:  os.Getenv("TRANSCRIPTION_BASE_URL"),
		APIKey:   os.Getenv("TRANSCRIPTION_API_KEY"),
		Model:    os.Getenv("TRANSCRIPTION_MODEL"),
		Language: os.Getenv("TRANSCRIPTION_LANGUAGE"),
	})
	if client == nil {
		t.Skip("transcription provider is not configured")
	}

	segments := transcribeRealAudio(t, client, audioPath, 0, "real")
	for _, seg := range segments {
		t.Logf("%d..%d %s", seg.StartMS, seg.EndMS, seg.Text)
	}

	wantText := envOr("TRANSCRIPTION_REAL_EXPECT_TEXT", "до свидания")
	minStartMS := envInt64("TRANSCRIPTION_REAL_MIN_START_MS", 40000)
	assertSegmentStartsAfter(t, segments, wantText, minStartMS)
}

func TestRealWhisperTwoTrackTimeline(t *testing.T) {
	firstPath := os.Getenv("TRANSCRIPTION_REAL_AUDIO")
	secondPath := os.Getenv("TRANSCRIPTION_REAL_AUDIO_SECOND")
	if firstPath == "" || secondPath == "" {
		t.Skip("set TRANSCRIPTION_REAL_AUDIO and TRANSCRIPTION_REAL_AUDIO_SECOND")
	}
	client := NewClient(config.TranscriptionConfig{
		BaseURL:  os.Getenv("TRANSCRIPTION_BASE_URL"),
		APIKey:   os.Getenv("TRANSCRIPTION_API_KEY"),
		Model:    os.Getenv("TRANSCRIPTION_MODEL"),
		Language: os.Getenv("TRANSCRIPTION_LANGUAGE"),
	})
	if client == nil {
		t.Skip("transcription provider is not configured")
	}

	segments := append(
		transcribeRealAudio(t, client, firstPath, 0, "first"),
		transcribeRealAudio(t, client, secondPath, envInt64("TRANSCRIPTION_REAL_AUDIO_SECOND_OFFSET_MS", 0), "second")...,
	)
	sort.SliceStable(segments, func(i, j int) bool {
		if segments[i].StartMS != segments[j].StartMS {
			return segments[i].StartMS < segments[j].StartMS
		}
		return segments[i].EndMS < segments[j].EndMS
	})
	for _, seg := range segments {
		t.Logf("%d..%d %s: %s", seg.StartMS, seg.EndMS, seg.ParticipantName, seg.Text)
	}

	assertSegmentStartsAfter(t, segments, envOr("TRANSCRIPTION_REAL_EXPECT_TEXT", "до свидания"), envInt64("TRANSCRIPTION_REAL_MIN_START_MS", 40000))
	if idxContains(segments, "до свидания") <= idxContains(segments, "выходим") {
		t.Fatalf("expected final first-speaker phrase to sort after second-speaker ending")
	}
}

func transcribeRealAudio(t *testing.T, client *Client, audioPath string, offsetMS int64, name string) []Segment {
	t.Helper()

	audio, err := os.ReadFile(audioPath)
	if err != nil {
		t.Fatalf("read audio: %v", err)
	}

	filename := "audio.ogg"
	var regions []speechRegion
	trimmed, trimRegions, err := stripSilence(context.Background(), audio)
	switch {
	case errors.Is(err, errNoSpeech):
		t.Fatal("audio contains no speech")
	case errors.Is(err, errNoUsefulTrim):
	case err != nil:
		t.Fatalf("strip silence: %v", err)
	default:
		audio, regions, filename = trimmed, trimRegions, "audio.wav"
	}

	result, err := client.Transcribe(context.Background(), filename, audio)
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	return trackSegments(result, regions, track{name: name, offsetMS: offsetMS})
}

func assertSegmentStartsAfter(t *testing.T, segments []Segment, wantText string, minStartMS int64) {
	t.Helper()
	for _, seg := range segments {
		if strings.Contains(strings.ToLower(seg.Text), strings.ToLower(wantText)) {
			if seg.StartMS < minStartMS {
				t.Fatalf("segment %q starts at %dms, want >= %dms", seg.Text, seg.StartMS, minStartMS)
			}
			return
		}
	}
	t.Fatalf("no segment contains %q", wantText)
}

func idxContains(segments []Segment, text string) int {
	text = strings.ToLower(text)
	for i, seg := range segments {
		if strings.Contains(strings.ToLower(seg.Text), text) {
			return i
		}
	}
	return -1
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt64(key string, fallback int64) int64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return fallback
	}
	return n
}
