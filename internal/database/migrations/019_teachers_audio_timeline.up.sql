ALTER TABLE teachers_track_jobs ADD COLUMN source text NOT NULL DEFAULT 'unknown'
    CHECK (source IN ('microphone', 'screen_share', 'unknown'));
ALTER TABLE recording_files ADD COLUMN audio_timeline jsonb;
