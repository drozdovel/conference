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

// handleUpdateCompany updates the caller's company (admin only). Currently
// supports renaming and setting the AI-summary system prompt; a nil field is
// left unchanged.
func (s *Server) handleUpdateCompany(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	var req updateCompanyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.SummaryPrompt == nil {
		writeError(w, http.StatusBadRequest, "nothing to update")
		return
	}

	company, err := s.companies.GetByID(r.Context(), id.CompanyID)
	if errors.Is(err, companies.ErrNotFound) {
		writeError(w, http.StatusNotFound, "company not found")
		return
	}
	if err != nil {
		s.log.Error("load company", "err", err, "company", id.CompanyID)
		writeError(w, http.StatusInternalServerError, "could not update company")
		return
	}

	if req.Name != nil {
		company, err = s.companies.Rename(r.Context(), id.CompanyID, *req.Name)
		if errors.Is(err, companies.ErrValidation) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, companies.ErrNotFound) {
			writeError(w, http.StatusNotFound, "company not found")
			return
		}
		if err != nil {
			s.log.Error("rename company", "err", err, "company", id.CompanyID)
			writeError(w, http.StatusInternalServerError, "could not update company")
			return
		}
	}
	if req.SummaryPrompt != nil {
		company, err = s.companies.SetSummaryPrompt(r.Context(), id.CompanyID, *req.SummaryPrompt)
		if errors.Is(err, companies.ErrValidation) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, companies.ErrNotFound) {
			writeError(w, http.StatusNotFound, "company not found")
			return
		}
		if err != nil {
			s.log.Error("set summary prompt", "err", err, "company", id.CompanyID)
			writeError(w, http.StatusInternalServerError, "could not update company")
			return
		}
	}
	writeJSON(w, http.StatusOK, company)
}
