package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	lk "github.com/botassist/conference/internal/livekit"
	"github.com/botassist/conference/internal/lobby"
	"github.com/botassist/conference/internal/rooms"
	"github.com/go-chi/chi/v5"
)

const maxDisplayNameRunes = 60

// handlePublicRoom returns non-sensitive room info for the pre-join screen.
func (s *Server) handlePublicRoom(w http.ResponseWriter, r *http.Request) {
	room, err := s.rooms.GetBySlug(r.Context(), chi.URLParam(r, "slug"))
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return
	}
	if err != nil {
		s.log.Error("get room by slug", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load room")
		return
	}
	if room.Status != rooms.StatusActive {
		writeError(w, http.StatusNotFound, "room is no longer available")
		return
	}
	writeJSON(w, http.StatusOK, publicRoomResponse{
		Slug:             room.Slug,
		Name:             room.Name,
		Description:      room.Description,
		Type:             string(room.Type),
		RequiresPassword: room.Password != "",
		WaitingRoom:      room.WaitingRoom,
	})
}

// handleJoin handles a public room join. A wrong password is rejected; a room
// with its waiting room enabled parks the guest in the lobby; otherwise a
// guest LiveKit token is issued straight away.
func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	var req joinRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > maxDisplayNameRunes {
		writeError(w, http.StatusBadRequest, "name must be 1..60 characters")
		return
	}

	room, ok := s.activeRoomBySlug(w, r)
	if !ok {
		return
	}

	if room.Password != "" &&
		subtle.ConstantTimeCompare([]byte(req.Password), []byte(room.Password)) != 1 {
		writeError(w, http.StatusForbidden, "incorrect room password")
		return
	}

	if room.WaitingRoom {
		request, err := s.lobby.Create(r.Context(), room.ID, name)
		if err != nil {
			s.log.Error("create lobby request", "err", err, "room", room.ID)
			writeError(w, http.StatusInternalServerError, "could not enter the waiting room")
			return
		}
		writeJSON(w, http.StatusOK, joinResultResponse{
			Status:    "waiting",
			RequestID: request.ID.String(),
		})
		return
	}

	join, ok := s.buildJoinResponse(w, r.Context(), room, name, false)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, joinResultResponse{Status: "admitted", Join: &join})
}

// handleHostToken issues a host LiveKit token (RoomAdmin) — admin only.
func (s *Server) handleHostToken(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	var req joinRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Host"
	}
	if len([]rune(name)) > maxDisplayNameRunes {
		writeError(w, http.StatusBadRequest, "name too long")
		return
	}

	room, err := s.rooms.GetByID(r.Context(), s.identityOf(r).CompanyID, id)
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return
	}
	if err != nil {
		s.log.Error("get room by id", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load room")
		return
	}

	join, ok := s.buildJoinResponse(w, r.Context(), room, name, true)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, join)
}

// activeRoomBySlug loads a room by its URL slug for the public join path,
// writing a 404 when it is missing or no longer joinable.
func (s *Server) activeRoomBySlug(w http.ResponseWriter, r *http.Request) (rooms.Room, bool) {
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

// buildJoinResponse ensures the LiveKit room exists and mints a join token. On
// failure it writes the error response and returns ok=false.
func (s *Server) buildJoinResponse(w http.ResponseWriter, ctx context.Context, room rooms.Room, displayName string, host bool) (joinResponse, bool) {
	identity, err := newIdentity(displayName)
	if err != nil {
		s.log.Error("generate identity", "err", err)
		writeError(w, http.StatusInternalServerError, "could not create session")
		return joinResponse{}, false
	}

	if err := s.lk.EnsureRoom(ctx, room.Slug, uint32(room.MaxParticipants)); err != nil {
		s.log.Error("ensure livekit room", "err", err, "room", room.Slug)
		writeError(w, http.StatusBadGateway, "could not reach the media server")
		return joinResponse{}, false
	}

	token, err := s.lk.BuildJoinToken(lk.TokenParams{
		Room:     room.Slug,
		Identity: identity,
		Name:     displayName,
		Host:     host,
	}, s.cfg.SessionTTL())
	if err != nil {
		s.log.Error("build join token", "err", err)
		writeError(w, http.StatusInternalServerError, "could not create token")
		return joinResponse{}, false
	}

	return joinResponse{
		Token:       token,
		WSURL:       s.lk.WSURL(),
		RoomName:    room.Slug,
		RoomTitle:   room.Name,
		Identity:    identity,
		DisplayName: displayName,
		IsHost:      host,
	}, true
}

// handleLobbyPoll lets a waiting guest poll their lobby request. While the
// request is pending or denied only the status is returned; once it is
// admitted a fresh LiveKit token is minted so its TTL is not eaten by the
// time the guest spent waiting.
func (s *Server) handleLobbyPoll(w http.ResponseWriter, r *http.Request) {
	room, ok := s.activeRoomBySlug(w, r)
	if !ok {
		return
	}
	requestID, ok := uuidParam(w, r, "requestId")
	if !ok {
		return
	}

	request, err := s.lobby.Get(r.Context(), requestID)
	if errors.Is(err, lobby.ErrNotFound) || (err == nil && request.RoomID != room.ID) {
		writeError(w, http.StatusNotFound, "lobby request not found")
		return
	}
	if err != nil {
		s.log.Error("get lobby request", "err", err, "request", requestID)
		writeError(w, http.StatusInternalServerError, "could not load lobby request")
		return
	}

	if request.Status != lobby.StatusAdmitted {
		writeJSON(w, http.StatusOK, lobbyPollResponse{Status: string(request.Status)})
		return
	}

	join, ok := s.buildJoinResponse(w, r.Context(), room, request.DisplayName, false)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, lobbyPollResponse{Status: "admitted", Join: &join})
}

// newIdentity builds a unique, URL- and filename-safe participant identity.
func newIdentity(displayName string) (string, error) {
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}

	var b strings.Builder
	for _, ru := range strings.ToLower(displayName) {
		if (ru >= 'a' && ru <= 'z') || (ru >= '0' && ru <= '9') {
			b.WriteRune(ru)
		}
	}
	base := b.String()
	if len(base) > 24 {
		base = base[:24]
	}
	if base == "" {
		base = "guest"
	}
	return base + "-" + hex.EncodeToString(suffix), nil
}
