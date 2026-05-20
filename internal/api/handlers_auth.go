package api

import (
	"errors"
	"net/http"

	"github.com/botassist/conference/internal/companies"
	"github.com/botassist/conference/internal/users"
)

// handleRegister creates a new company with its first user — an admin — and
// returns a session for that user.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	company, user, err := s.users.Register(r.Context(), users.RegisterInput{
		CompanyName: req.CompanyName,
		Name:        req.Name,
		Email:       req.Email,
		Password:    req.Password,
	})
	if errors.Is(err, users.ErrValidation) || errors.Is(err, companies.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, users.ErrEmailTaken) {
		writeError(w, http.StatusConflict, "that email is already registered")
		return
	}
	if err != nil {
		s.log.Error("register company", "err", err)
		writeError(w, http.StatusInternalServerError, "could not complete registration")
		return
	}

	s.writeSession(w, user, company)
}

// handleLogin verifies an email/password pair and returns a session.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	user, err := s.users.Authenticate(r.Context(), req.Email, req.Password)
	if errors.Is(err, users.ErrInvalidCredentials) {
		writeError(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	if err != nil {
		s.log.Error("authenticate user", "err", err)
		writeError(w, http.StatusInternalServerError, "could not sign in")
		return
	}

	company, err := s.companies.GetByID(r.Context(), user.CompanyID)
	if err != nil {
		s.log.Error("load company for login", "err", err, "company", user.CompanyID)
		writeError(w, http.StatusInternalServerError, "could not sign in")
		return
	}

	s.writeSession(w, user, company)
}

// handleMe returns the current user and company for a valid session.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)

	user, err := s.users.GetByID(r.Context(), id.UserID)
	if errors.Is(err, users.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "this account no longer exists")
		return
	}
	if err != nil {
		s.log.Error("load current user", "err", err, "user", id.UserID)
		writeError(w, http.StatusInternalServerError, "could not load account")
		return
	}

	company, err := s.companies.GetByID(r.Context(), user.CompanyID)
	if err != nil {
		s.log.Error("load current company", "err", err, "company", user.CompanyID)
		writeError(w, http.StatusInternalServerError, "could not load account")
		return
	}

	writeJSON(w, http.StatusOK, accountResponse{User: user, Company: company})
}

// writeSession mints a session JWT and writes the auth response.
func (s *Server) writeSession(w http.ResponseWriter, user users.User, company companies.Company) {
	token, expiresAt, err := s.mintToken(user)
	if err != nil {
		s.log.Error("mint session token", "err", err)
		writeError(w, http.StatusInternalServerError, "could not issue session")
		return
	}
	writeJSON(w, http.StatusOK, authResponse{
		Token:     token,
		ExpiresAt: expiresAt,
		User:      user,
		Company:   company,
	})
}
