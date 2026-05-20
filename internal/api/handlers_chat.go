package api

import (
	"errors"
	"net/http"

	"github.com/botassist/conference/internal/rooms"
	"github.com/botassist/conference/internal/session"
	"github.com/go-chi/chi/v5"
)

// roomBySlug resolves the {slug} path param to a room, writing the error
// response itself when the lookup fails.
func (s *Server) roomBySlug(w http.ResponseWriter, r *http.Request) (rooms.Room, bool) {
	room, err := s.rooms.GetBySlug(r.Context(), chi.URLParam(r, "slug"))
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return rooms.Room{}, false
	}
	if err != nil {
		s.log.Error("get room by slug", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load room")
		return rooms.Room{}, false
	}
	if room.Status != rooms.StatusActive {
		writeError(w, http.StatusNotFound, "room is no longer available")
		return rooms.Room{}, false
	}
	return room, true
}

// handlePostMessage stores an in-room chat message in a room's live meeting
// session. Realtime delivery to other participants goes over LiveKit data
// channels; this endpoint only persists the message so it survives in the
// session history.
func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomBySlug(w, r)
	if !ok {
		return
	}

	var req chatMessageRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	chatID, ok := roomChatFrom(r.Context())
	if !ok || chatID.RoomSlug != room.Slug {
		writeError(w, http.StatusUnauthorized, "invalid chat credentials")
		return
	}
	if _, err := s.lk.GetParticipant(r.Context(), room.Slug, chatID.Identity); err != nil {
		s.log.Warn("chat participant not live", "err", err, "room", room.Slug, "identity", chatID.Identity)
		writeError(w, http.StatusUnauthorized, "participant is not in the room")
		return
	}

	msg, err := s.sessions.PostMessage(r.Context(), room.ID, room.Slug,
		chatID.Identity, chatID.Name, req.Body)
	if errors.Is(err, session.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.log.Error("post chat message", "err", err, "room", room.Slug)
		writeError(w, http.StatusInternalServerError, "could not post message")
		return
	}
	writeJSON(w, http.StatusCreated, msg)
}

// handleListMessages returns the chat of a room's live meeting session, or an
// empty list when no meeting is in progress.
func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomBySlug(w, r)
	if !ok {
		return
	}

	sess, err := s.sessions.ActiveByRoom(r.Context(), room.Slug)
	if errors.Is(err, session.ErrNotFound) {
		writeJSON(w, http.StatusOK, []session.ChatMessage{})
		return
	}
	if err != nil {
		s.log.Error("active session", "err", err, "room", room.Slug)
		writeError(w, http.StatusInternalServerError, "could not load chat")
		return
	}

	messages, err := s.sessions.Messages(r.Context(), sess.ID)
	if err != nil {
		s.log.Error("list messages", "err", err, "session", sess.ID)
		writeError(w, http.StatusInternalServerError, "could not load chat")
		return
	}
	if messages == nil {
		messages = []session.ChatMessage{}
	}
	writeJSON(w, http.StatusOK, messages)
}
