package teachers

import (
	"context"
	"net/http"
	"strings"
	"time"

	lk "github.com/botassist/conference/internal/livekit"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func voiceChannel(channel string) bool {
	kind, id, found := strings.Cut(channel, ":")
	parsed, err := uuid.Parse(id)
	return found && err == nil && parsed.String() == id && (kind == "group" || kind == "announcement")
}

func (s *Server) mediaRoom(room string) (callID, channel string, ok bool) {
	if id, main := s.callID(room); main {
		return id, "", true
	}
	base, channel, found := strings.Cut(room, "/")
	id, main := s.callID(base)
	return id, channel, found && main && voiceChannel(channel)
}

func (s *Server) joinVoice(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	channel := chi.URLParam(r, "channel")
	if err != nil || !voiceChannel(channel) {
		writeError(w, http.StatusBadRequest, "invalid voice room")
		return
	}
	var input struct {
		Identity      string `json:"identity"`
		Name          string `json:"name"`
		Role          string `json:"role"`
		AudienceCalls uint32 `json:"audienceCalls"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	group := strings.HasPrefix(channel, "group:")
	if !validIdentity(input.Identity) || !strings.HasPrefix(input.Identity, "account:") || input.Name == "" || len([]rune(input.Name)) > 120 ||
		(group && input.Role != "member") || (!group && input.Role != "speaker" && input.Role != "listener") ||
		input.AudienceCalls > 33 || (input.AudienceCalls > 0 && input.Role != "speaker") {
		writeError(w, http.StatusBadRequest, "invalid voice participant")
		return
	}
	var active bool
	if err := s.db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM rooms WHERE id = $1 AND teachers_mode IS NOT NULL AND status = 'active')`, id).Scan(&active); err != nil {
		s.failure(w, err)
		return
	}
	if !active {
		writeError(w, http.StatusGone, "call ended")
		return
	}
	room := s.roomPrefix + id.String() + "/" + channel
	if input.Role != "listener" {
		capacity := s.cfg.Room.MaxParticipants
		if input.AudienceCalls > 0 {
			// Include the speaker and stay within the participant authorization batch limit.
			capacity = uint32(min(uint64(capacity)*uint64(input.AudienceCalls)+1, 500))
		}
		if err := s.lk.EnsureRoom(r.Context(), room, capacity); err != nil {
			s.failure(w, err)
			return
		}
	}
	token, err := s.lk.BuildJoinToken(lk.TokenParams{Room: room, Identity: input.Identity, Name: input.Name, Managed: true,
		ListenOnly: input.Role == "listener", MicrophoneOnly: input.Role == "speaker"}, time.Minute)
	if err != nil {
		s.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": token, "url": s.lk.WSURL()})
}

func (s *Server) disconnectVoice(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	channel, identity := chi.URLParam(r, "channel"), chi.URLParam(r, "identity")
	if err != nil || !validIdentity(identity) || (channel != "main" && !voiceChannel(channel)) {
		writeError(w, http.StatusBadRequest, "invalid voice participant")
		return
	}
	room := s.roomPrefix + id.String()
	if channel != "main" {
		room += "/" + channel
	}
	if err := s.lk.RemoveParticipant(r.Context(), room, identity); err != nil && !roomMissing(err) {
		s.failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteAnnouncement(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	channel := chi.URLParam(r, "channel")
	if err != nil || !voiceChannel(channel) || !strings.HasPrefix(channel, "announcement:") {
		writeError(w, http.StatusBadRequest, "invalid announcement")
		return
	}
	if err := s.lk.DeleteRoom(r.Context(), s.roomPrefix+id.String()+"/"+channel); err != nil && !roomMissing(err) {
		s.failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) hasGroupRoom(ctx context.Context, main string) (bool, error) {
	rooms, err := s.lk.ListRooms(ctx)
	if err != nil {
		return false, err
	}
	for _, room := range rooms {
		if strings.HasPrefix(room.Name, main+"/group:") {
			return true, nil
		}
	}
	return false, nil
}
