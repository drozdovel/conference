package api

import (
	"errors"
	"net/http"
	"path"
	"time"

	"github.com/botassist/conference/internal/recording"
	"github.com/botassist/conference/internal/rooms"
)

const recordingURLTTL = time.Hour

// recordingDisabled writes a 501 when S3 is not configured.
func (s *Server) recordingDisabled(w http.ResponseWriter) bool {
	if s.s3 == nil {
		writeError(w, http.StatusNotImplemented,
			"recording is not configured — set S3 credentials in the backend env")
		return true
	}
	return false
}

// handleStartRecording starts the composite + per-participant audio egresses.
func (s *Server) handleStartRecording(w http.ResponseWriter, r *http.Request) {
	if s.recordingDisabled(w) {
		return
	}
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}

	// Tie the recording to the room's meeting session so its files, chat and
	// transcript all hang off one session.
	meeting, err := s.sessions.EnsureLive(r.Context(), room.ID, room.Slug)
	if err != nil {
		s.log.Error("ensure meeting session", "err", err, "room", room.Slug)
		writeError(w, http.StatusInternalServerError, "could not start recording")
		return
	}

	session, err := s.recording.Start(r.Context(), room.ID, meeting.ID, room.Slug, "admin")
	if errors.Is(err, recording.ErrAlreadyActive) {
		writeError(w, http.StatusConflict, "a recording is already running for this room")
		return
	}
	if err != nil {
		s.log.Error("start recording session", "err", err, "room", room.Slug)
		writeError(w, http.StatusInternalServerError, "could not start recording")
		return
	}
	if err := s.recording.LaunchComposite(r.Context(), session); err != nil {
		s.log.Error("launch composite recording", "err", err, "room", room.Slug)
		writeError(w, http.StatusBadGateway,
			"could not start recording — make sure the call is live")
		return
	}
	// Reload to include the just-inserted composite file.
	result, err := s.recording.SessionWithFiles(r.Context(), session.ID)
	if err != nil {
		s.log.Error("reload recording session", "err", err, "session", session.ID)
		writeError(w, http.StatusInternalServerError, "could not load recording state")
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

// handleStopRecording stops the active recording for a room.
func (s *Server) handleStopRecording(w http.ResponseWriter, r *http.Request) {
	if s.recordingDisabled(w) {
		return
	}
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}

	session, err := s.recording.Stop(r.Context(), room.Slug)
	if errors.Is(err, recording.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no active recording for this room")
		return
	}
	if err != nil {
		s.log.Error("stop recording", "err", err, "room", room.Slug)
		writeError(w, http.StatusInternalServerError, "could not stop recording")
		return
	}
	writeJSON(w, http.StatusOK, session)
}

// handleActiveRecording returns the running recording session, or 204 if none.
func (s *Server) handleActiveRecording(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}
	session, err := s.recording.ActiveSession(r.Context(), room.Slug)
	if errors.Is(err, recording.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		s.log.Error("active recording", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load recording state")
		return
	}
	writeJSON(w, http.StatusOK, session)
}

// handleListRecordings lists every recording session for a room.
func (s *Server) handleListRecordings(w http.ResponseWriter, r *http.Request) {
	room, ok := s.roomByID(w, r)
	if !ok {
		return
	}
	sessions, err := s.recording.SessionsByRoom(r.Context(), room.ID)
	if err != nil {
		s.log.Error("list recordings", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list recordings")
		return
	}
	if sessions == nil {
		sessions = []recording.Session{}
	}
	writeJSON(w, http.StatusOK, sessions)
}

// handleRecordingURL presigns a short-lived download URL for a recording file.
func (s *Server) handleRecordingURL(w http.ResponseWriter, r *http.Request) {
	if s.recordingDisabled(w) {
		return
	}
	id, ok := uuidParam(w, r, "fileId")
	if !ok {
		return
	}

	file, err := s.recording.FileByID(r.Context(), id)
	if errors.Is(err, recording.ErrNotFound) {
		writeError(w, http.StatusNotFound, "recording file not found")
		return
	}
	if err != nil {
		s.log.Error("get recording file", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load recording file")
		return
	}

	// Authorize: the file must belong to a room in the caller's company.
	recSession, err := s.recording.SessionByID(r.Context(), file.SessionID)
	if err != nil {
		s.log.Error("get recording session", "err", err, "session", file.SessionID)
		writeError(w, http.StatusInternalServerError, "could not load recording file")
		return
	}
	if !s.ensureRoomInCompany(w, r, recSession.RoomID, "recording file not found") {
		return
	}

	if file.S3Key == "" {
		writeError(w, http.StatusConflict, "recording is not finalized yet")
		return
	}

	url, err := s.s3.PresignDownload(r.Context(), file.S3Key, path.Base(file.S3Key), recordingURLTTL)
	if err != nil {
		s.log.Error("presign recording", "err", err, "key", file.S3Key)
		writeError(w, http.StatusBadGateway, "could not presign recording URL")
		return
	}
	writeJSON(w, http.StatusOK, recordingURLResponse{
		URL:       url,
		ExpiresAt: time.Now().Add(recordingURLTTL),
	})
}

// roomByID resolves the room a control request targets. A room-host request
// carries its room in the token; a company request addresses it by the {id}
// path param, scoped to the caller's company. It writes its own error
// response when the lookup fails.
func (s *Server) roomByID(w http.ResponseWriter, r *http.Request) (rooms.Room, bool) {
	if roomID, ok := roomHostFrom(r.Context()); ok {
		room, err := s.rooms.GetByIDUnscoped(r.Context(), roomID)
		return s.checkRoomLookup(w, room, err)
	}

	roomID, ok := uuidParam(w, r, "id")
	if !ok {
		return rooms.Room{}, false
	}
	caller := s.identityOf(r)
	room, err := s.rooms.GetByID(r.Context(), caller.CompanyID, caller.UserID, roomID)
	return s.checkRoomLookup(w, room, err)
}

// checkRoomLookup turns a room lookup result into the (room, ok) pair the
// control handlers expect, writing the error response on failure.
func (s *Server) checkRoomLookup(w http.ResponseWriter, room rooms.Room, err error) (rooms.Room, bool) {
	if errors.Is(err, rooms.ErrNotFound) {
		writeError(w, http.StatusNotFound, "room not found")
		return rooms.Room{}, false
	}
	if err != nil {
		s.log.Error("get room", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load room")
		return rooms.Room{}, false
	}
	return room, true
}
