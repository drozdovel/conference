package api

import (
	"errors"
	"net/http"

	"github.com/botassist/conference/internal/users"
)

// handleListUsers returns every user in the caller's company.
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	list, err := s.users.ListByCompany(r.Context(), id.CompanyID)
	if err != nil {
		s.log.Error("list users", "err", err, "company", id.CompanyID)
		writeError(w, http.StatusInternalServerError, "could not list users")
		return
	}
	if list == nil {
		list = []users.User{}
	}
	writeJSON(w, http.StatusOK, list)
}

// handleCreateUser adds a user to the caller's company (admin only).
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	var req createUserRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	user, err := s.users.Create(r.Context(), users.CreateInput{
		CompanyID: id.CompanyID,
		Name:      req.Name,
		Email:     req.Email,
		Password:  req.Password,
		Role:      users.Role(req.Role),
	})
	if errors.Is(err, users.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, users.ErrEmailTaken) {
		writeError(w, http.StatusConflict, "that email is already registered")
		return
	}
	if err != nil {
		s.log.Error("create user", "err", err, "company", id.CompanyID)
		writeError(w, http.StatusInternalServerError, "could not create user")
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

// handleUpdateUser applies a partial update to a team member (admin only).
func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	targetID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	var req updateUserRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	var role *users.Role
	if req.Role != nil {
		parsed := users.Role(*req.Role)
		role = &parsed
	}
	user, err := s.users.Update(r.Context(), id.CompanyID, targetID, users.UpdateInput{
		Name: req.Name,
		Role: role,
	})
	if errors.Is(err, users.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, users.ErrLastAdmin) {
		writeError(w, http.StatusConflict, "cannot demote the company's last admin")
		return
	}
	if errors.Is(err, users.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		s.log.Error("update user", "err", err, "company", id.CompanyID, "user", targetID)
		writeError(w, http.StatusInternalServerError, "could not update user")
		return
	}
	writeJSON(w, http.StatusOK, user)
}

// handleDeleteUser removes a team member (admin only). The caller cannot delete
// their own account, and the company's last admin cannot be removed.
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	targetID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	if targetID == id.UserID {
		writeError(w, http.StatusBadRequest, "you cannot delete your own account")
		return
	}
	err := s.users.Delete(r.Context(), id.CompanyID, targetID)
	if errors.Is(err, users.ErrLastAdmin) {
		writeError(w, http.StatusConflict, "cannot delete the company's last admin")
		return
	}
	if errors.Is(err, users.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		s.log.Error("delete user", "err", err, "company", id.CompanyID, "user", targetID)
		writeError(w, http.StatusInternalServerError, "could not delete user")
		return
	}
	writeJSON(w, http.StatusOK, messageResponse{Message: "user deleted"})
}
