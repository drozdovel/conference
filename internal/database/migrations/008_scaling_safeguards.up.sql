-- Scaling safeguards for multi-instance API deployments.

-- Prevent two API replicas / webhook deliveries from keeping duplicate
-- participant-audio egresses for the same LiveKit track in one recording.
CREATE UNIQUE INDEX recording_files_session_track_audio_idx
    ON recording_files (session_id, track_sid)
    WHERE kind = 'participant_audio' AND track_sid <> '';

-- Background workers claim transcript jobs by status and updated_at.
CREATE INDEX transcripts_status_updated_idx
    ON transcripts (status, updated_at);

-- The maintenance sweeper scans live sessions by age.
CREATE INDEX room_sessions_status_started_idx
    ON room_sessions (status, started_at);

-- Cross-replica fixed-window rate limiting for public/auth endpoints.
CREATE TABLE request_limits (
    key          TEXT PRIMARY KEY,
    window_start TIMESTAMPTZ NOT NULL,
    count        INTEGER NOT NULL
);

CREATE INDEX request_limits_window_idx
    ON request_limits (window_start);
