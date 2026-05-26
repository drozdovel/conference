package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/botassist/conference/internal/composite"
	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/rooms"
	"github.com/botassist/conference/internal/session"
	"github.com/botassist/conference/internal/summary"
	"github.com/botassist/conference/internal/transcription"
	"github.com/google/uuid"
)

// sessionDetailResponse is one meeting session with everything it produced:
// its recordings, its in-room chat, (when available) its transcript, AI
// summary and the per-kind composite render jobs — one for the audio mix
// and one for the video composite — surfaced so the host UI can show a
// "audio ready / video processing" state while a long video render is in
// flight without coupling the two.
type sessionDetailResponse struct {
	Session        session.Session           `json:"session"`
	Recordings     []recording.Session       `json:"recordings"`
	Chat           []session.ChatMessage     `json:"chat"`
	Transcript     *transcription.Transcript `json:"transcript,omitempty"`
	Summary        *summary.Summary          `json:"summary,omitempty"`
	CompositeJobs  []composite.Job           `json:"compositeJobs,omitempty"`
}

// parseSessionFilter parses the status, free-text search, started-at range,
// duration range and pagination query parameters shared by the room-scoped and
// company-wide session listings. RoomID is left unset for the caller to fill
// in. Duration query parameters are given in seconds and converted to
// milliseconds. On a malformed value it writes a 400 response and returns
// ok=false.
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
		Search:        queryOptionalString(r, "search"),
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

	id := s.identityOf(r)
	page, err := s.sessions.ListByCompany(r.Context(), id.CompanyID, id.UserID, filter)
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

	id := s.identityOf(r)
	page, err := s.sessions.ListByCompany(r.Context(), id.CompanyID, id.UserID, filter)
	if err != nil {
		s.log.Error("list company sessions", "err", err, "company", id.CompanyID)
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

	sum, err := s.summary.ByRoomSession(r.Context(), id)
	switch {
	case err == nil:
		resp.Summary = &sum
	case errors.Is(err, summary.ErrNotFound):
		// No summary yet — leave it nil.
	default:
		s.log.Error("session summary", "err", err, "session", id)
	}

	jobs, err := s.composite.ByRoomSession(r.Context(), id)
	if err != nil {
		s.log.Error("session composite jobs", "err", err, "session", id)
	} else if len(jobs) > 0 {
		resp.CompositeJobs = jobs
	}

	writeJSON(w, http.StatusOK, resp)
}

// handleUpdateSession sets a meeting session's label — its name and tags —
// addressed by session id and scoped to the caller's company.
func (s *Server) handleUpdateSession(w http.ResponseWriter, r *http.Request) {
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

	var req updateSessionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	updated, err := s.sessions.UpdateMeta(r.Context(), id, req.Name, req.Tags)
	if errors.Is(err, session.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.log.Error("update session", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not update session")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleDeleteSession permanently removes a meeting session and everything it
// produced. Its chat, transcript and participants cascade away in the database;
// its recordings — including the stored video and audio objects — are purged
// first, while the link needed to find them still exists. A meeting still in
// progress cannot be deleted.
func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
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
	if sess.Status == session.StatusLive {
		writeError(w, http.StatusConflict,
			"cannot delete a meeting that is still in progress")
		return
	}

	// Purge the recordings before the session row: their stored objects
	// outlive the database, and the row carries the only link to find them.
	if err := s.recording.DeleteByRoomSession(r.Context(), id); err != nil {
		s.log.Error("delete session recordings", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not delete session")
		return
	}
	if err := s.sessions.Delete(r.Context(), id); err != nil {
		s.log.Error("delete session", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not delete session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// hostSession resolves the live meeting session of the room a room-host token
// authorizes, opening one if the join webhook has not yet done so. It writes
// its own error response on failure.
func (s *Server) hostSession(w http.ResponseWriter, r *http.Request) (session.Session, bool) {
	room, ok := s.roomByID(w, r)
	if !ok {
		return session.Session{}, false
	}
	sess, err := s.sessions.EnsureLive(r.Context(), room.ID, room.Slug)
	if err != nil {
		s.log.Error("ensure live session", "err", err, "room", room.Slug)
		writeError(w, http.StatusInternalServerError, "could not load session")
		return session.Session{}, false
	}
	return sess, true
}

// handleGetHostSession returns the room's current meeting session to its host,
// so the in-room UI can show and edit the meeting's name and tags.
func (s *Server) handleGetHostSession(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.hostSession(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

// handleUpdateHostSession lets a room's host name and tag the meeting in
// progress without leaving the room.
func (s *Server) handleUpdateHostSession(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.hostSession(w, r)
	if !ok {
		return
	}
	var req updateSessionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	updated, err := s.sessions.UpdateMeta(r.Context(), sess.ID, req.Name, req.Tags)
	if errors.Is(err, session.ErrValidation) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.log.Error("update session", "err", err, "session", sess.ID)
		writeError(w, http.StatusInternalServerError, "could not update session")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleSummarizeSession kicks off (or re-runs) AI summarization for a meeting
// session in the background. The session must already have a complete
// transcript — the summary worker reads from it.
func (s *Server) handleSummarizeSession(w http.ResponseWriter, r *http.Request) {
	if !s.summary.Enabled() {
		writeError(w, http.StatusNotImplemented,
			"summary is not configured — set the summary provider in the backend env")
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

	if err := s.summary.SummarizeRoomSession(r.Context(), id); err != nil {
		s.log.Error("enqueue summary", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not start summary")
		return
	}
	writeJSON(w, http.StatusAccepted, messageResponse{Message: "summary started"})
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

	if err := s.transcription.TranscribeRoomSession(r.Context(), id); err != nil {
		s.log.Error("enqueue transcription", "err", err, "session", id)
		writeError(w, http.StatusInternalServerError, "could not start transcription")
		return
	}
	writeJSON(w, http.StatusAccepted, messageResponse{Message: "transcription started"})
}

// ensureRoomInCompany verifies a room belongs to the caller's company. It
// writes the error response and returns false when it does not, so it doubles
// as a cross-tenant authorization guard for resources owned by a room.
func (s *Server) ensureRoomInCompany(w http.ResponseWriter, r *http.Request, roomID uuid.UUID, notFoundMsg string) bool {
	id := s.identityOf(r)
	_, err := s.rooms.GetByID(r.Context(), id.CompanyID, id.UserID, roomID)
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
