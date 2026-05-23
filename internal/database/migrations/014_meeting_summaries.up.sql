-- 014: AI-generated meeting summaries.
--
-- After transcription completes, a chat-completion worker turns the transcript
-- into a short meeting summary using a per-company prompt. The prompt lives on
-- the companies row so an admin can tune it; the rendered summary lives in its
-- own table, queued and leased the same way transcripts are (see 002 / 008).

ALTER TABLE companies
    ADD COLUMN summary_prompt TEXT NOT NULL DEFAULT '';

CREATE TABLE meeting_summaries (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    room_session_id UUID NOT NULL UNIQUE REFERENCES room_sessions (id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'processing', 'complete', 'failed')),
    model           TEXT NOT NULL DEFAULT '',
    prompt          TEXT NOT NULL DEFAULT '',
    content         TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX meeting_summaries_status_updated_idx
    ON meeting_summaries (status, updated_at);
