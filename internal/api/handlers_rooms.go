package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/botassist/conference/internal/rooms"
	"github.com/google/uuid"
)

// handleListRooms returns every room in the caller's company that the caller
// may reach — a private room is hidden from everyone but its owner and members.
func (s *Server) handleListRooms(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	list, err := s.rooms.List(r.Context(), id.CompanyID, id.UserID)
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

// handleCreateRoom creates a room owned by the caller.
func (s *Server) handleCreateRoom(w http.ResponseWriter, r *http.Request) {
	var req createRoomRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id := s.identityOf(r)
	if !s.ensureMembersInCompany(w, r, id.CompanyID, req.MemberIDs) {
		return
	}
	room, err := s.rooms.Create(r.Context(), rooms.CreateInput{
		CompanyID:       id.CompanyID,
		OwnerID:         id.UserID,
		Name:            req.Name,
		Description:     req.Description,
		Password:        req.Password,
		WaitingRoom:     req.WaitingRoom,
		PrivateSessions: req.PrivateSessions,
		MemberIDs:       req.MemberIDs,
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

// handleGetRoom returns a single room by id (within the caller's company, and
// only if the caller may reach it).
func (s *Server) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	roomID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	id := s.identityOf(r)
	room, err := s.rooms.GetByID(r.Context(), id.CompanyID, id.UserID, roomID)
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

// handleUpdateRoom applies a partial room update (within the caller's company,
// and only if the caller may reach the room). Changing the slug is rejected
// with 409 while a meeting is live, because the slug doubles as the LiveKit
// room name of any in-progress session.
func (s *Server) handleUpdateRoom(w http.ResponseWriter, r *http.Request) {
	roomID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	var req updateRoomRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	id := s.identityOf(r)
	current, err := s.rooms.GetByID(r.Context(), id.CompanyID, id.UserID, roomID)
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return
	}
	if err != nil {
		s.log.Error("get room", "err", err, "room", roomID)
		writeError(w, http.StatusInternalServerError, "could not load room")
		return
	}

	// Password and waiting room are coupled: validate the effective post-update
	// pair, computed from the current room and the partial request.
	if req.Password != nil || req.WaitingRoom != nil {
		password := current.PasswordHash
		if req.Password != nil {
			password = strings.TrimSpace(*req.Password)
		}
		waitingRoom := current.WaitingRoom
		if req.WaitingRoom != nil {
			waitingRoom = *req.WaitingRoom
		}
		if err := rooms.ValidatePasswordLobby(password, waitingRoom); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	if req.MemberIDs != nil && !s.ensureMembersInCompany(w, r, id.CompanyID, *req.MemberIDs) {
		return
	}

	if req.Slug != nil && *req.Slug != current.Slug {
		live, err := s.sessions.HasLiveByRoom(r.Context(), roomID)
		if err != nil {
			s.log.Error("check live session", "err", err, "room", roomID)
			writeError(w, http.StatusInternalServerError, "could not update room")
			return
		}
		if live {
			writeError(w, http.StatusConflict,
				"cannot change the room link while a meeting is in progress")
			return
		}
	}

	room, err := s.rooms.Update(r.Context(), id.CompanyID, id.UserID, roomID, rooms.UpdateInput{
		Slug:            req.Slug,
		Name:            req.Name,
		Description:     req.Description,
		Password:        req.Password,
		WaitingRoom:     req.WaitingRoom,
		PrivateSessions: req.PrivateSessions,
		MemberIDs:       req.MemberIDs,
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

// handleArchiveRoom soft-deletes a room (within the caller's company, and only
// if the caller may reach it).
func (s *Server) handleArchiveRoom(w http.ResponseWriter, r *http.Request) {
	roomID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	id := s.identityOf(r)
	room, err := s.rooms.Archive(r.Context(), id.CompanyID, id.UserID, roomID)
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
// again (within the caller's company, and only if the caller may reach it).
func (s *Server) handleReactivateRoom(w http.ResponseWriter, r *http.Request) {
	roomID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	id := s.identityOf(r)
	room, err := s.rooms.Reactivate(r.Context(), id.CompanyID, id.UserID, roomID)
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

// ensureMembersInCompany verifies a private room's access list references only
// users of the caller's company, writing the error response and returning false
// when it does not.
func (s *Server) ensureMembersInCompany(w http.ResponseWriter, r *http.Request, companyID uuid.UUID, memberIDs []uuid.UUID) bool {
	if len(memberIDs) == 0 {
		return true
	}
	ok, err := s.users.AllInCompany(r.Context(), companyID, memberIDs)
	if err != nil {
		s.log.Error("validate room members", "err", err)
		writeError(w, http.StatusInternalServerError, "could not validate the room access list")
		return false
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "the access list must reference users in your company")
		return false
	}
	return true
}
