package teachers

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type callAudioSource struct {
	FileID     uuid.UUID `json:"fileId"`
	OffsetMS   int64     `json:"offsetMs"`
	DurationMS int64     `json:"durationMs"`
	Identity   string    `json:"identity"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
}

func (c *Server) audioSources(w http.ResponseWriter, r *http.Request) {
	callID, callErr := uuid.Parse(chi.URLParam(r, "id"))
	fileID, fileErr := uuid.Parse(chi.URLParam(r, "fileId"))
	if callErr != nil || fileErr != nil {
		writeError(w, http.StatusNotFound, "recording not found")
		return
	}
	var duration int64
	var hasTimeline bool
	err := c.db.QueryRow(r.Context(), `
		SELECT f.duration_ms, f.audio_timeline IS NOT NULL
		FROM recording_files f JOIN recording_sessions rec ON rec.id = f.session_id
		JOIN teachers_call_outbox o ON o.id = 'artifact:' || f.id
		WHERE f.id = $1 AND rec.room_id = $2 AND f.status = 'complete' AND f.kind = 'composite_audio'
	`, fileID, callID).Scan(&duration, &hasTimeline)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "recording not found")
		return
	}
	if err != nil {
		c.failure(w, err)
		return
	}
	sources := make([]callAudioSource, 0)
	if !hasTimeline {
		sources = append(sources, callAudioSource{FileID: fileID, DurationMS: duration, Kind: "unknown"})
	} else {
		rows, err := c.db.Query(r.Context(), `
			SELECT track.id, source."offsetMs", COALESCE(source."durationMs", track.duration_ms), track.participant_identity,
				COALESCE(NULLIF(p.display_name, ''), track.participant_name), COALESCE(job.source, 'unknown')
			FROM recording_files composite
			CROSS JOIN LATERAL jsonb_to_recordset(composite.audio_timeline) AS source("fileId" uuid, "offsetMs" bigint, "durationMs" bigint)
			JOIN recording_files track ON track.id = source."fileId" AND track.kind = 'participant_audio' AND track.status = 'complete'
			JOIN recording_sessions rec ON rec.id = track.session_id AND rec.room_id = $2
			LEFT JOIN teachers_track_jobs job ON job.recording_id = track.session_id AND job.track = track.track_sid
			LEFT JOIN meeting_participants p ON p.room_session_id = rec.room_session_id AND p.identity = track.participant_identity
			WHERE composite.id = $1 ORDER BY source."offsetMs", track.id
		`, fileID, callID)
		if err != nil {
			c.failure(w, err)
			return
		}
		sources, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (callAudioSource, error) {
			var source callAudioSource
			err := row.Scan(&source.FileID, &source.OffsetMS, &source.DurationMS, &source.Identity, &source.Name, &source.Kind)
			return source, err
		})
		if err != nil {
			c.failure(w, err)
			return
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{"durationMs": duration, "sources": sources})
}
