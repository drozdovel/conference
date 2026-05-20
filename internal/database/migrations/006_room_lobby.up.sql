-- Room access controls: an optional join password and an optional waiting room.
-- Both default to "off" so existing rooms keep their open, no-password behaviour.
ALTER TABLE rooms
    ADD COLUMN password     TEXT NOT NULL DEFAULT '',
    ADD COLUMN waiting_room BOOLEAN NOT NULL DEFAULT false;

-- Lobby requests: when a room has its waiting room enabled, a guest's join
-- attempt creates a pending request instead of issuing a LiveKit token. The
-- host admits or denies it; the guest polls until the decision is made and the
-- token is minted only once they are admitted.
CREATE TABLE lobby_requests (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    room_id      UUID NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    display_name TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending', 'admitted', 'denied')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Set when the host admits or denies the request.
    decided_at   TIMESTAMPTZ
);

CREATE INDEX lobby_requests_room_status_idx
    ON lobby_requests (room_id, status);
