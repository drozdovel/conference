-- Per-meeting participant registry. The backend records every participant the
-- moment they join — keyed by the LiveKit identity it issued — so a meeting's
-- real display names can always be resolved later (e.g. when attributing
-- transcript segments) without depending on LiveKit echoing the name back.
CREATE TABLE meeting_participants (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    room_session_id UUID NOT NULL REFERENCES room_sessions (id) ON DELETE CASCADE,
    identity        TEXT NOT NULL,
    display_name    TEXT NOT NULL DEFAULT '',
    joined_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (room_session_id, identity)
);

CREATE INDEX meeting_participants_session_idx
    ON meeting_participants (room_session_id);
