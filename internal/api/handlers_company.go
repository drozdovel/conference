package api

import (
	"errors"
	"net/http"

	"github.com/botassist/conference/internal/companies"
)

// handleGetCompany returns the caller's company.
func (s *Server) handleGetCompany(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	company, err := s.companies.GetByID(r.Context(), id.CompanyID)
	if errors.Is(err, companies.ErrNotFound) {
		writeError(w, http.StatusNotFound, "company not found")
		return
	}
	if err != nil {
		s.log.Error("get company", "err", err, "company", id.CompanyID)
		writeError(w, http.StatusInternalServerError, "could not load company")
		return
	}
	writeJSON(w, http.StatusOK, company)
}

// handleUpdateCompany renames the caller's company (admin only).
func (s *Server) handleUpdateCompany(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	var req updateCompanyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	company, err := s.companies.Rename(r.Context(), id.CompanyID, req.Name)
	if errors.Is(err, companies.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if errors.Is(err, companies.ErrNotFound) {
		writeError(w, http.StatusNotFound, "company not found")
		return
	}
	if err != nil {
		s.log.Error("update company", "err", err, "company", id.CompanyID)
		writeError(w, http.StatusInternalServerError, "could not update company")
		return
	}
	writeJSON(w, http.StatusOK, company)
}
