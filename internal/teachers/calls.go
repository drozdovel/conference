package teachers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	lk "github.com/botassist/conference/internal/livekit"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const teachersRoomPrefix = "teachers:"

func isTeachersRoom(room string) bool { return strings.HasPrefix(room, teachersRoomPrefix) }

func (c *Server) routes(r chi.Router) {
	r.Use(c.authorize)
	r.Put("/{id}", c.create)
	r.Delete("/{id}", c.end)
	r.Post("/{id}/join", c.join)
	r.Put("/{id}/recording", c.setRecording)
	r.Get("/{id}/files/{fileId}", c.download)
	r.Head("/{id}/files/{fileId}", c.download)
}

func (c *Server) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wanted := sha256.Sum256([]byte("Bearer " + c.cfg.TeachersCallToken))
		actual := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(wanted[:], actual[:]) != 1 {
			writeError(w, http.StatusUnauthorized, "invalid integration token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (c *Server) create(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	var input struct {
		Mode string `json:"mode"`
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid call ID")
		return
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if !validMode(input.Mode) {
		writeError(w, http.StatusBadRequest, "invalid recording mode")
		return
	}
	if input.Mode != "off" && (c.s3 == nil) {
		writeError(w, http.StatusServiceUnavailable, "recording unavailable")
		return
	}
	status, err := c.provision(r.Context(), id, input.Mode)
	if err != nil {
		c.failure(w, err)
		return
	}
	if status == "archived" {
		writeError(w, http.StatusGone, "call ended")
		return
	}
	if status != "active" {
		writeError(w, http.StatusConflict, "recording mode differs")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Server) provision(ctx context.Context, id uuid.UUID, mode string) (string, error) {
	slug := teachersRoomPrefix + id.String()
	var current, status string
	err := c.db.QueryRow(ctx, `INSERT INTO rooms (id, slug, name, teachers_mode)
	    VALUES ($1, $2, 'Teachers', $3) ON CONFLICT (id) DO UPDATE SET id = rooms.id
	    RETURNING COALESCE(teachers_mode, ''), status`, id, slug, mode).Scan(&current, &status)
	if err != nil || status != "active" {
		return status, err
	}
	if current != mode {
		return "conflict", nil
	}
	if err := c.lk.EnsureRoom(ctx, slug, c.cfg.Room.MaxParticipants); err != nil {
		return status, err
	}
	if _, err := c.sessions.EnsureLive(ctx, id, slug); err != nil {
		return status, err
	}
	_, err = c.changeRecording(ctx, id, mode)
	return status, err
}

func (c *Server) join(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid call ID")
		return
	}
	var input struct {
		Identity string `json:"identity"`
		Name     string `json:"name"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len([]rune(input.Name)) > 120 || !validIdentity(input.Identity) {
		writeError(w, http.StatusBadRequest, "invalid participant")
		return
	}
	var active bool
	err = c.db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM rooms WHERE id = $1 AND teachers_mode IS NOT NULL AND status = 'active')`, id).Scan(&active)
	if err != nil {
		c.failure(w, err)
		return
	}
	if !active {
		writeError(w, http.StatusGone, "call ended")
		return
	}
	token, err := c.lk.BuildJoinToken(lk.TokenParams{Room: teachersRoomPrefix + id.String(), Identity: input.Identity, Name: input.Name, Managed: true}, time.Minute)
	if err != nil {
		c.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": token, "url": c.lk.WSURL()})
}

func (c *Server) end(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid call ID")
		return
	}
	slug := teachersRoomPrefix + id.String()
	if err := c.lk.DeleteRoom(r.Context(), slug); err != nil && !roomMissing(err) {
		c.failure(w, err)
		return
	}
	if err := c.finish(r.Context(), slug); err != nil {
		c.failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Server) download(w http.ResponseWriter, r *http.Request) {
	callID, callErr := uuid.Parse(chi.URLParam(r, "id"))
	fileID, fileErr := uuid.Parse(chi.URLParam(r, "fileId"))
	if callErr != nil || fileErr != nil || c.s3 == nil {
		writeError(w, http.StatusNotFound, "recording not found")
		return
	}
	var key, name string
	err := c.db.QueryRow(r.Context(), `SELECT f.s3_key, o.payload->>'name'
	    FROM recording_files f JOIN recording_sessions rec ON rec.id = f.session_id
	    JOIN teachers_call_outbox o ON o.id = 'artifact:' || f.id
	    WHERE f.id = $1 AND rec.room_id = $2 AND f.status = 'complete'`, fileID, callID).Scan(&key, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "recording not found")
		return
	}
	if err != nil {
		c.failure(w, err)
		return
	}
	object, modified, size, err := c.s3.Open(r.Context(), key)
	if err != nil {
		c.failure(w, err)
		return
	}
	defer object.Close()
	if size <= 0 {
		writeError(w, http.StatusNotFound, "recording not found")
		return
	}
	// Probe before writing HTTP headers so a storage error cannot turn into a partial success.
	var first [1]byte
	if _, err := io.ReadFull(object, first[:]); err != nil {
		c.failure(w, err)
		return
	}
	if _, err := object.Seek(0, io.SeekStart); err != nil {
		c.failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, modified, object)
}

func (c *Server) failure(w http.ResponseWriter, err error) {
	c.log.Error("Teachers call", "err", err)
	writeError(w, http.StatusBadGateway, "call service unavailable")
}
