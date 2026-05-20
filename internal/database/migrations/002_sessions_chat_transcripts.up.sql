-- Meeting sessions: one row per occupied lifetime of a room (first join until
-- the room closes). A session groups the recordings, chat and transcript of a
-- single meeting.
CREATE TABLE room_sessions (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    room_id      UUID NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    livekit_room TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'live' CHECK (status IN ('live', 'ended')),
    started_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    ended_at     TIMESTAMPTZ
);

CREATE INDEX room_sessions_room_idx ON room_sessions (room_id, started_at DESC);
-- At most one live session per LiveKit room.
CREATE UNIQUE INDEX room_sessions_live_idx
    ON room_sessions (livekit_room)
    WHERE status = 'live';

-- Tie each recording session to the meeting it belongs to.
ALTER TABLE recording_sessions
    ADD COLUMN room_session_id UUID REFERENCES room_sessions (id) ON DELETE SET NULL;
CREATE INDEX recording_sessions_room_session_idx
    ON recording_sessions (room_session_id);

-- In-room chat, attributed to the participant who sent each message.
CREATE TABLE chat_messages (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    room_session_id      UUID NOT NULL REFERENCES room_sessions (id) ON DELETE CASCADE,
    participant_identity TEXT NOT NULL,
    participant_name     TEXT NOT NULL,
    body                 TEXT NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX chat_messages_session_idx
    ON chat_messages (room_session_id, created_at);

-- One transcript per meeting session, built from per-participant audio.
CREATE TABLE transcripts (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    room_session_id UUID NOT NULL UNIQUE REFERENCES room_sessions (id) ON DELETE CASCADE,
    status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'processing', 'complete', 'failed')),
    model           TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Time-ordered, speaker-attributed transcript segments. start_ms / end_ms are
-- offsets from the start of the meeting, so segments from different
-- participants share a single timeline.
CREATE TABLE transcript_segments (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    transcript_id        UUID NOT NULL REFERENCES transcripts (id) ON DELETE CASCADE,
    participant_identity TEXT NOT NULL,
    participant_name     TEXT NOT NULL,
    start_ms             BIGINT NOT NULL,
    end_ms               BIGINT NOT NULL,
    text                 TEXT NOT NULL
);

CREATE INDEX transcript_segments_transcript_idx
    ON transcript_segments (transcript_id, start_ms);
