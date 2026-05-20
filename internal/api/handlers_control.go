package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/livekit/protocol/livekit"
)

// handleListParticipants returns the live participants in a room (admin).
func (s *Server) handleListParticipants(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}
	parts, err := s.lk.ListParticipants(r.Context(), room.Slug)
	if err != nil {
		s.log.Error("list participants", "err", err, "room", room.Slug)
		writeError(w, http.StatusBadGateway, "could not reach the media server")
		return
	}
	out := make([]participantResponse, 0, len(parts))
	for _, p := range parts {
		out = append(out, toParticipantResponse(p))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleMuteParticipant server-mutes a participant's audio (admin / host).
func (s *Server) handleMuteParticipant(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}
	identity := chi.URLParam(r, "identity")
	count, err := s.lk.MuteParticipantAudio(r.Context(), room.Slug, identity)
	if err != nil {
		s.log.Error("mute participant", "err", err, "identity", identity)
		writeError(w, http.StatusBadGateway, "could not mute participant")
		return
	}
	writeJSON(w, http.StatusOK, messageResponse{
		Message: fmt.Sprintf("muted %d audio track(s)", count),
	})
}

// handleRemoveParticipant disconnects a participant from a room (admin / host).
func (s *Server) handleRemoveParticipant(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}
	identity := chi.URLParam(r, "identity")
	if err := s.lk.RemoveParticipant(r.Context(), room.Slug, identity); err != nil {
		s.log.Error("remove participant", "err", err, "identity", identity)
		writeError(w, http.StatusBadGateway, "could not remove participant")
		return
	}
	writeJSON(w, http.StatusOK, messageResponse{Message: "participant removed"})
}

// toParticipantResponse flattens a LiveKit ParticipantInfo for the admin UI.
func toParticipantResponse(p *livekit.ParticipantInfo) participantResponse {
	out := participantResponse{
		Identity: p.GetIdentity(),
		Name:     p.GetName(),
		SID:      p.GetSid(),
		JoinedAt: p.GetJoinedAt(),
	}

	var meta struct {
		Role string `json:"role"`
	}
	if raw := p.GetMetadata(); raw != "" {
		_ = json.Unmarshal([]byte(raw), &meta) // metadata is best-effort
	}
	out.IsHost = meta.Role == "host"

	for _, track := range p.GetTracks() {
		switch track.GetType() {
		case livekit.TrackType_AUDIO:
			out.HasAudio = true
			out.AudioMuted = out.AudioMuted || track.GetMuted()
		case livekit.TrackType_VIDEO:
			out.HasVideo = true
		}
	}
	return out
}
