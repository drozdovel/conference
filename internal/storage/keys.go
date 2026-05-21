package storage

import (
	"fmt"
	"strings"
)

// AudioChunkDir is the S3 key prefix under which one participant's browser-
// recorded audio chunks for a meeting are stored. The meeting session id keys
// it (globally unique), so no room slug lookup is needed to find the chunks.
func AudioChunkDir(s3Prefix, roomSessionID, identity string) string {
	dir := "audio/" + roomSessionID + "/" + sanitizeKey(identity)
	if base := strings.Trim(s3Prefix, "/"); base != "" {
		return base + "/" + dir
	}
	return dir
}

// AudioChunkKey is the S3 key for one chunk. seq is zero-padded so a plain
// lexical sort of the keys yields recording order.
func AudioChunkKey(s3Prefix, roomSessionID, identity string, seq int) string {
	return fmt.Sprintf("%s/%06d.webm", AudioChunkDir(s3Prefix, roomSessionID, identity), seq)
}

// sanitizeKey keeps a participant identity safe to embed in an S3 key.
func sanitizeKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "participant"
	}
	return out
}
