package api

import (
	"errors"
	"net/http"

	"github.com/botassist/conference/internal/lobby"
)

// handleListLobby returns a room's pending waiting-room guests — admin only.
func (s *Server) handleListLobby(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}
	requests, err := s.lobby.ListPending(r.Context(), room.ID)
	if err != nil {
		s.log.Error("list lobby", "err", err, "room", room.ID)
		writeError(w, http.StatusInternalServerError, "could not list waiting guests")
		return
	}
	out := make([]lobbyRequestResponse, 0, len(requests))
	for _, req := range requests {
		out = append(out, lobbyRequestResponse{
			ID:          req.ID.String(),
			DisplayName: req.DisplayName,
			CreatedAt:   req.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAdmitLobby admits a pending waiting-room guest — admin only.
func (s *Server) handleAdmitLobby(w http.ResponseWriter, r *http.Request) {
	s.decideLobby(w, r, true)
}

// handleDenyLobby denies a pending waiting-room guest — admin only.
func (s *Server) handleDenyLobby(w http.ResponseWriter, r *http.Request) {
	s.decideLobby(w, r, false)
}

// decideLobby admits or denies a pending lobby request after verifying it
// belongs to a room in the caller's company.
func (s *Server) decideLobby(w http.ResponseWriter, r *http.Request, admit bool) {
	room, ok := s.roomByID(w, r)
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

	decided, err := s.lobby.Decide(r.Context(), requestID, admit)
	if errors.Is(err, lobby.ErrNotFound) {
		writeError(w, http.StatusConflict, "lobby request has already been decided")
		return
	}
	if err != nil {
		s.log.Error("decide lobby request", "err", err, "request", requestID)
		writeError(w, http.StatusInternalServerError, "could not update lobby request")
		return
	}
	writeJSON(w, http.StatusOK, lobbyRequestResponse{
		ID:          decided.ID.String(),
		DisplayName: decided.DisplayName,
		CreatedAt:   decided.CreatedAt,
	})
}
