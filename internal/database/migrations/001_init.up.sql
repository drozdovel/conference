-- Rooms: conferences (optionally scheduled) and permanent rooms.
CREATE TABLE rooms (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    slug             TEXT NOT NULL UNIQUE,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    type             TEXT NOT NULL CHECK (type IN ('conference', 'permanent')),
    status           TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    scheduled_at     TIMESTAMPTZ,
    max_participants INTEGER NOT NULL DEFAULT 50,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX rooms_status_idx ON rooms (status);

-- A recording session groups every egress started for one "Start recording" click.
CREATE TABLE recording_sessions (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    room_id      UUID NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    livekit_room TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'active'
                 CHECK (status IN ('active', 'completed', 'failed')),
    started_by   TEXT NOT NULL DEFAULT '',
    error        TEXT NOT NULL DEFAULT '',
    started_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    ended_at     TIMESTAMPTZ
);

CREATE INDEX recording_sessions_room_idx ON recording_sessions (room_id);
-- At most one active recording per live room.
CREATE UNIQUE INDEX recording_sessions_active_idx
    ON recording_sessions (livekit_room)
    WHERE status = 'active';

-- One row per egress: the composite MP4 plus one audio file per participant.
CREATE TABLE recording_files (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id           UUID NOT NULL REFERENCES recording_sessions (id) ON DELETE CASCADE,
    egress_id            TEXT NOT NULL,
    kind                 TEXT NOT NULL
                         CHECK (kind IN ('composite_video', 'participant_audio')),
    participant_identity TEXT NOT NULL DEFAULT '',
    participant_name     TEXT NOT NULL DEFAULT '',
    track_sid            TEXT NOT NULL DEFAULT '',
    status               TEXT NOT NULL DEFAULT 'starting'
                         CHECK (status IN ('starting', 'active', 'complete', 'failed', 'aborted')),
    s3_key               TEXT NOT NULL DEFAULT '',
    size_bytes           BIGINT NOT NULL DEFAULT 0,
    duration_ms          BIGINT NOT NULL DEFAULT 0,
    started_at           TIMESTAMPTZ,
    ended_at             TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX recording_files_session_idx ON recording_files (session_id);
CREATE UNIQUE INDEX recording_files_egress_idx ON recording_files (egress_id);
