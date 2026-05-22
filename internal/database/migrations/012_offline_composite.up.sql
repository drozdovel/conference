-- 012: Offline composite recording.
--
-- Recording moves away from a live room-composite egress (a headless-Chrome
-- render that costs ~4 CPU per meeting for its whole duration) to cheap raw
-- per-track capture during the call plus an offline ffmpeg render afterwards.
-- See deploy/livekit/SCALING.md for the rationale.

-- recording_files gains two raw capture kinds: a participant's camera video and
-- a screen-share video. 'composite_video' now denotes the offline-rendered
-- output, 'participant_audio' the raw per-participant audio (unchanged).
ALTER TABLE recording_files DROP CONSTRAINT recording_files_kind_check;
ALTER TABLE recording_files ADD CONSTRAINT recording_files_kind_check
    CHECK (kind IN ('composite_video', 'participant_audio',
                    'participant_video', 'screen_share'));

-- The offline-rendered composite is produced by the render worker, not an
-- egress, so its egress_id is empty. Scope the egress-id uniqueness to rows
-- that actually have one — raw capture files each carry a distinct egress id;
-- only the rendered output has none.
DROP INDEX recording_files_egress_idx;
CREATE UNIQUE INDEX recording_files_egress_idx
    ON recording_files (egress_id) WHERE egress_id <> '';

-- One offline-render job per finished meeting. Background workers claim jobs
-- with FOR UPDATE SKIP LOCKED and lease them through updated_at — the same
-- queue pattern as the transcript jobs (see transcripts / 008).
CREATE TABLE composite_jobs (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    room_session_id UUID NOT NULL UNIQUE REFERENCES room_sessions (id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'processing', 'complete', 'failed')),
    error           TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Background workers claim render jobs by status and updated_at.
CREATE INDEX composite_jobs_status_updated_idx ON composite_jobs (status, updated_at);
