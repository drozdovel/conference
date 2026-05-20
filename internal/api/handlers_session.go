package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/rooms"
	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/transcription"
	"github.com/google/uuid"
)

// sessionDetailResponse is one meeting session with everything it produced:
// its recordings, its in-room chat and (when available) its transcript.
type sessionDetailResponse struct {
	Session    session.Session           `json:"session"`
	Recordings []recording.Session       `json:"recordings"`
	Chat       []session.ChatMessage     `json:"chat"`
	Transcript *transcription.Transcript `json:"transcript,omitempty"`
}

// parseSessionFilter parses the status, started-at range, duration range and
// pagination query parameters shared by the room-scoped and company-wide
// session listings. RoomID is left unset for the caller to fill in. Duration
// query parameters are given in seconds and converted to milliseconds. On a
// malformed value it writes a 400 response and returns ok=false.
func (s *Server) parseSessionFilter(w http.ResponseWriter, r *http.Request) (session.Filter, bool) {
	from, ok := queryTime(w, r, "from")
	if !ok {
		return session.Filter{}, false
	}
	to, ok := queryTime(w, r, "to")
	if !ok {
		return session.Filter{}, false
	}
	limit, ok := queryInt(w, r, "limit", 0)
	if !ok {
		return session.Filter{}, false
	}
	offset, ok := queryInt(w, r, "offset", 0)
	if !ok {
		return session.Filter{}, false
	}
	minDurationSec, ok := queryOptionalInt(w, r, "minDuration")
	if !ok {
		return session.Filter{}, false
	}
	maxDurationSec, ok := queryOptionalInt(w, r, "maxDuration")
	if !ok {
		return session.Filter{}, false
	}

	var status *session.Status
	if raw := strings.TrimSpace(r.URL.Query().Get("status")); raw != "" {
		st := session.Status(raw)
		if !st.Valid() {
			writeError(w, http.StatusBadRequest, "invalid status: expected 'live' or 'ended'")
			return session.Filter{}, false
		}
		status = &st
	}

	return session.Filter{
		Status:        status,
		From:          from,
		To:            to,
		MinDurationMS: secondsToMillisPtr(minDurationSec),
		MaxDurationMS: secondsToMillisPtr(maxDurationSec),
		Limit:         limit,
		Offset:        offset,
	}, true
}

// secondsToMillisPtr converts an optional seconds value to milliseconds,
// preserving nil.
func secondsToMillisPtr(sec *int) *int {
	if sec == nil {
		return nil
	}
	ms := *sec * 1000
	return &ms
}

// handleListSessions lists one room's meeting sessions with aggregate counts,
// narrowed by an optional status, started-at range and duration range, and
// paginated with limit/offset.
func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}
	filter, ok := s.parseSessionFilter(w, r)
	if !ok {
		return
	}
	filter.RoomID = &room.ID

	companyID := s.identityOf(r).CompanyID
	page, err := s.sessions.ListByCompany(r.Context(), companyID, filter)
	if err != nil {
		s.log.Error("list sessions", "err", err, "room", room.ID)
		writeError(w, http.StatusInternalServerError, "could not list sessions")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleListCompanySessions lists meeting sessions across all of the caller
// company's rooms, narrowed by an optional room, status, started-at range and
// duration range, and paginated with limit/offset.
func (s *Server) handleListCompanySessions(w http.ResponseWriter, r *http.Request) {
	roomID, ok := queryUUID(w, r, "roomId")
	if !ok {
		return
	}
	filter, ok := s.parseSessionFilter(w, r)
	if !ok {
		return
	}
	filter.RoomID = roomID

	companyID := s.identityOf(r).CompanyID
	page, err := s.sessions.ListByCompany(r.Context(), companyID, filter)
	if err != nil {
		s.log.Error("list company sessions", "err", err, "company", companyID)
		writeError(w, http.StatusInternalServerError, "could not list sessions")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleGetSession returns one meeting session with its recordings, chat and
// transcript.
func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(w, r, "sessionId")
	if !ok {
		return
	}

	sess, err := s.sessions.ByID(r.Context(), id)
	if errors.Is(err, session.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		s.log.Error("get session", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not load session")
		return
	}
	if !s.ensureRoomInCompany(w, r, sess.RoomID, "session not found") {
		return
	}

	chat, err := s.sessions.Messages(r.Context(), id)
	if err != nil {
		s.log.Error("session chat", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not load session")
		return
	}

	recordings, err := s.recording.SessionsByRoomSession(r.Context(), id)
	if err != nil {
		s.log.Error("session recordings", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not load session")
		return
	}

	resp := sessionDetailResponse{
		Session:    sess,
		Recordings: recordings,
		Chat:       chat,
	}
	if resp.Recordings == nil {
		resp.Recordings = []recording.Session{}
	}
	if resp.Chat == nil {
		resp.Chat = []session.ChatMessage{}
	}

	transcript, err := s.transcription.ByRoomSession(r.Context(), id)
	switch {
	case err == nil:
		resp.Transcript = &transcript
	case errors.Is(err, transcription.ErrNotFound):
		// No transcript yet — leave it nil.
	default:
		s.log.Error("session transcript", "err", err, "session", id)
	}

	writeJSON(w, http.StatusOK, resp)
}

// handleTranscribeSession kicks off (or re-runs) transcription for a meeting
// session in the background.
func (s *Server) handleTranscribeSession(w http.ResponseWriter, r *http.Request) {
	if !s.transcription.Enabled() {
		writeError(w, http.StatusNotImplemented,
			"transcription is not configured — set the transcription provider in the backend env")
		return
	}
	id, ok := uuidParam(w, r, "sessionId")
	if !ok {
		return
	}

	sess, err := s.sessions.ByID(r.Context(), id)
	if errors.Is(err, session.ErrNotFound) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		s.log.Error("get session", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not load session")
		return
	}
	if !s.ensureRoomInCompany(w, r, sess.RoomID, "session not found") {
		return
	}

	s.transcription.TranscribeRoomSession(id)
	writeJSON(w, http.StatusAccepted, messageResponse{Message: "transcription started"})
}

// ensureRoomInCompany verifies a room belongs to the caller's company. It
// writes the error response and returns false when it does not, so it doubles
// as a cross-tenant authorization guard for resources owned by a room.
func (s *Server) ensureRoomInCompany(w http.ResponseWriter, r *http.Request, roomID uuid.UUID, notFoundMsg string) bool {
	_, err := s.rooms.GetByID(r.Context(), s.identityOf(r).CompanyID, roomID)
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, notFoundMsg)
		return false
	}
	if err != nil {
		s.log.Error("authorize room access", "err", err, "room", roomID)
		writeError(w, http.StatusInternalServerError, "could not load room")
		return false
	}
	return true
}
