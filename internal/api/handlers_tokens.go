package api

import (
	"errors"
	"net/http"

	"github.com/botassist/conference/internal/apitokens"
)

// handleListAPITokens returns the caller's own API tokens. Secrets are never
// included — only the display prefix and usage metadata.
func (s *Server) handleListAPITokens(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	list, err := s.apitokens.ListByUser(r.Context(), id.UserID)
	if err != nil {
		s.log.Error("list api tokens", "err", err, "user", id.UserID)
		writeError(w, http.StatusInternalServerError, "could not list API tokens")
		return
	}
	if list == nil {
		list = []apitokens.Token{}
	}
	writeJSON(w, http.StatusOK, list)
}

// handleCreateAPIToken mints a new API token for the calling user. The token
// acts as that user and inherits their role. The plaintext secret is returned
// exactly once, in the response body — it is never stored and cannot be
// recovered afterwards.
func (s *Server) handleCreateAPIToken(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	var req createTokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	minted, err := s.apitokens.Mint(r.Context(), apitokens.CreateInput{
		CompanyID:     id.CompanyID,
		UserID:        id.UserID,
		Name:          req.Name,
		Role:          apitokens.Role(id.Role),
		ExpiresInDays: req.ExpiresInDays,
	})
	if errors.Is(err, apitokens.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.log.Error("create api token", "err", err, "user", id.UserID)
		writeError(w, http.StatusInternalServerError, "could not create API token")
		return
	}
	writeJSON(w, http.StatusCreated, minted)
}

// handleRevokeAPIToken permanently disables one of the caller's own API tokens.
// Revoking an already-revoked token is idempotent.
func (s *Server) handleRevokeAPIToken(w http.ResponseWriter, r *http.Request) {
	id := s.identityOf(r)
	tokenID, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}
	token, err := s.apitokens.Revoke(r.Context(), id.UserID, tokenID)
	if errors.Is(err, apitokens.ErrNotFound) {
		writeError(w, http.StatusNotFound, "API token not found")
		return
	}
	if err != nil {
		s.log.Error("revoke api token", "err", err, "user", id.UserID, "token", tokenID)
		writeError(w, http.StatusInternalServerError, "could not revoke API token")
		return
	}
	writeJSON(w, http.StatusOK, token)
}
