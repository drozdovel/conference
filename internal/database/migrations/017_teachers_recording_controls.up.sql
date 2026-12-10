ALTER TABLE recording_sessions ADD COLUMN teachers_mode text CHECK (teachers_mode IN ('audio', 'video'));
UPDATE recording_sessions rec SET teachers_mode = room.teachers_mode
FROM rooms room WHERE room.id = rec.room_id AND room.teachers_mode IN ('audio', 'video');

ALTER TABLE teachers_track_jobs ADD COLUMN recording_id uuid REFERENCES recording_sessions(id) ON DELETE CASCADE;
UPDATE teachers_track_jobs job SET recording_id = rec.id
FROM recording_sessions rec WHERE rec.livekit_room = job.room AND rec.status = 'active';
DELETE FROM teachers_track_jobs WHERE recording_id IS NULL;
ALTER TABLE teachers_track_jobs ALTER COLUMN recording_id SET NOT NULL;
ALTER TABLE teachers_track_jobs DROP CONSTRAINT teachers_track_jobs_pkey;
ALTER TABLE teachers_track_jobs ADD PRIMARY KEY (recording_id, track);

CREATE OR REPLACE FUNCTION teachers_enqueue_renders() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status <> 'ended' OR NEW.status = OLD.status THEN RETURN NEW; END IF;
    IF EXISTS (SELECT 1 FROM recording_sessions WHERE room_session_id = NEW.id AND teachers_mode IS NOT NULL) THEN
        INSERT INTO composite_jobs (room_session_id, kind) VALUES (NEW.id, 'audio') ON CONFLICT DO NOTHING;
    END IF;
    IF EXISTS (SELECT 1 FROM recording_sessions WHERE room_session_id = NEW.id AND teachers_mode = 'video') THEN
        INSERT INTO composite_jobs (room_session_id, kind) VALUES (NEW.id, 'video') ON CONFLICT DO NOTHING;
    END IF;
    RETURN NEW;
END;
$$;
