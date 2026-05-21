package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/storage"
)

// maxAudioChunkBytes caps a single uploaded audio chunk. A ~8s Opus chunk is
// tens of KB; the ceiling is generous headroom, not an expected size.
const maxAudioChunkBytes = 8 << 20

// handleUploadAudioChunk stores one browser-recorded audio chunk for the
// calling participant. Each participant's browser records its own microphone
// and streams it up in ordered chunks; post-meeting transcription concatenates
// them per participant. This keeps audio capture off the egress worker, so it
// never competes with the composite-video recording.
func (s *Server) handleUploadAudioChunk(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomBySlug(w, r)
	if !ok {
		return
	}
	chatID, ok := roomChatFrom(r.Context())
	if !ok || chatID.RoomSlug != room.Slug {
		writeError(w, http.StatusUnauthorized, "invalid room credentials")
		return
	}
	if s.s3 == nil || s.cfg.Transcription.CompositeMode() {
		// No storage, or "composite" mode transcribes the composite video
		// instead — the browser should not be recording at all.
		writeError(w, http.StatusNotImplemented, "browser audio recording is disabled")
		return
	}

	seq, ok := queryInt(w, r, "seq", -1)
	if !ok {
		return
	}
	if seq < 0 {
		writeError(w, http.StatusBadRequest, "invalid seq: expected a non-negative integer")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAudioChunkBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read audio chunk")
		return
	}
	if len(body) == 0 {
		writeError(w, http.StatusBadRequest, "empty audio chunk")
		return
	}

	// Attach the chunk to the room's live meeting. A chunk with no live meeting
	// is the trailing flush of a call that just ended — drop it rather than
	// spawn an orphan session. The participant_joined webhook creates the
	// session within seconds of joining, well before a participant's first
	// chunk (one timeslice in), so mid-meeting chunks always find it.
	meeting, err := s.sessions.ActiveByRoom(r.Context(), room.Slug)
	if errors.Is(err, session.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		s.log.Error("audio chunk: resolve session", "err", err, "room", room.Slug)
		writeError(w, http.StatusInternalServerError, "could not store audio")
		return
	}
	if err := s.sessions.RegisterParticipant(r.Context(), meeting.ID,
		chatID.Identity, chatID.Name); err != nil && !errors.Is(err, session.ErrValidation) {
		s.log.Warn("audio chunk: register participant", "err", err, "room", room.Slug)
	}

	key := storage.AudioChunkKey(s.cfg.S3.Prefix, meeting.ID.String(), chatID.Identity, seq)
	if err := s.s3.Upload(r.Context(), key, "audio/webm", body); err != nil {
		s.log.Error("audio chunk: upload", "err", err, "key", key)
		writeError(w, http.StatusInternalServerError, "could not store audio")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
