package api

import (
	"errors"
	"net/http"

	"github.com/botassist/conference/internal/rooms"
)

// handleListRooms returns every room in the caller's company.
func (s *Server) handleListRooms(w http.ResponseWriter, r *http.Request) {
	list, err := s.rooms.List(r.Context(), s.identityOf(r).CompanyID)
	if err != nil {
		s.log.Error("list rooms", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list rooms")
		return
	}
	if list == nil {
		list = []rooms.Room{}
	}
	writeJSON(w, http.StatusOK, list)
}

// handleCreateRoom creates a conference or permanent room owned by the caller.
func (s *Server) handleCreateRoom(w http.ResponseWriter, r *http.Request) {
	var req createRoomRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id := s.identityOf(r)
	room, err := s.rooms.Create(r.Context(), rooms.CreateInput{
		CompanyID:       id.CompanyID,
		OwnerID:         id.UserID,
		Name:            req.Name,
		Description:     req.Description,
		Type:            rooms.Type(req.Type),
		ScheduledAt:     req.ScheduledAt,
		MaxParticipants: req.MaxParticipants,
	})
	if errors.Is(err, rooms.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.log.Error("create room", "err", err)
		writeError(w, http.StatusInternalServerError, "could not create room")
		return
	}
	writeJSON(w, http.StatusCreated, room)
}

// handleGetRoom returns a single room by id (within the caller's company).
func (s *Server) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	room, err := s.rooms.GetByID(r.Context(), s.identityOf(r).CompanyID, id)
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return
	}
	if err != nil {
		s.log.Error("get room", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load room")
		return
	}
	writeJSON(w, http.StatusOK, room)
}

// handleUpdateRoom applies a partial room update (within the caller's company).
// Changing the slug is rejected with 409 while a meeting is live, because the
// slug doubles as the LiveKit room name of any in-progress session.
func (s *Server) handleUpdateRoom(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	var req updateRoomRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	companyID := s.identityOf(r).CompanyID
	current, err := s.rooms.GetByID(r.Context(), companyID, id)
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return
	}
	if err != nil {
		s.log.Error("get room", "err", err, "room", id)
		writeError(w, http.StatusInternalServerError, "could not load room")
		return
	}

	if req.Slug != nil && *req.Slug != current.Slug {
		live, err := s.sessions.HasLiveByRoom(r.Context(), id)
		if err != nil {
			s.log.Error("check live session", "err", err, "room", id)
			writeError(w, http.StatusInternalServerError, "could not update room")
			return
		}
		if live {
			writeError(w, http.StatusConflict,
				"cannot change the room link while a meeting is in progress")
			return
		}
	}

	room, err := s.rooms.Update(r.Context(), companyID, id, rooms.UpdateInput{
		Slug:            req.Slug,
		Name:            req.Name,
		Description:     req.Description,
		Password:        req.Password,
		WaitingRoom:     req.WaitingRoom,
		ScheduledAt:     req.ScheduledAt,
		MaxParticipants: req.MaxParticipants,
	})
	if errors.Is(err, rooms.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return
	}
	if err != nil {
		s.log.Error("update room", "err", err)
		writeError(w, http.StatusInternalServerError, "could not update room")
		return
	}
	writeJSON(w, http.StatusOK, room)
}

// handleArchiveRoom soft-deletes a room (within the caller's company).
func (s *Server) handleArchiveRoom(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	room, err := s.rooms.Archive(r.Context(), s.identityOf(r).CompanyID, id)
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return
	}
	if err != nil {
		s.log.Error("archive room", "err", err)
		writeError(w, http.StatusInternalServerError, "could not archive room")
		return
	}
	writeJSON(w, http.StatusOK, room)
}

// handleReactivateRoom restores an archived room to active, making it joinable
// again (within the caller's company).
func (s *Server) handleReactivateRoom(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	room, err := s.rooms.Reactivate(r.Context(), s.identityOf(r).CompanyID, id)
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return
	}
	if err != nil {
		s.log.Error("reactivate room", "err", err)
		writeError(w, http.StatusInternalServerError, "could not reactivate room")
		return
	}
	writeJSON(w, http.StatusOK, room)
}
