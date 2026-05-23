-- 013: Idempotency for every captured track kind.
--
-- 008 added a partial unique index on (session_id, track_sid) scoped to
-- 'participant_audio' only, because that was the single track kind in flight.
-- Offline composite (012) adds 'participant_video' and 'screen_share' captures
-- with the same need: a re-delivered track_published webhook must not start a
-- second egress for the same track. Broaden the index to any row that carries
-- a track id.
DROP INDEX recording_files_session_track_audio_idx;
CREATE UNIQUE INDEX recording_files_session_track_idx
    ON recording_files (session_id, track_sid)
    WHERE track_sid <> '';
