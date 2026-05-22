-- Per-room session privacy. When private_sessions is on, the room and its
-- session history are reachable only by the room's owner and the users listed
-- in room_members — even another company admin is denied. It defaults to off so
-- every existing room keeps its company-wide visibility.
ALTER TABLE rooms
    ADD COLUMN private_sessions BOOLEAN NOT NULL DEFAULT false;

-- room_members grants a user access to a private room. The room's owner
-- (rooms.owner_id) always has access implicitly and is never stored here, so an
-- empty member list means "owner only".
CREATE TABLE room_members (
    room_id    UUID NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (room_id, user_id)
);

-- Backs the access check that filters a user's visible rooms and sessions.
CREATE INDEX room_members_user_idx ON room_members (user_id);
