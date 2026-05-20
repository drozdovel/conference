-- A meeting session can be labelled after the fact: a free-text name and a set
-- of tags, so a particular meeting can be marked and found later.
ALTER TABLE room_sessions
    ADD COLUMN name TEXT   NOT NULL DEFAULT '',
    ADD COLUMN tags TEXT[] NOT NULL DEFAULT '{}';

-- Back tag containment/overlap lookups for the session search.
CREATE INDEX room_sessions_tags_idx ON room_sessions USING GIN (tags);
