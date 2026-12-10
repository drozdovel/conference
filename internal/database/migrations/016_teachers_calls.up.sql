ALTER TABLE rooms ADD COLUMN teachers_mode text CHECK (teachers_mode IN ('off', 'audio', 'video'));

CREATE TABLE teachers_call_outbox (
    id text PRIMARY KEY,
    payload jsonb NOT NULL,
    deliver_after timestamptz NOT NULL DEFAULT now(),
    attempts integer NOT NULL DEFAULT 0,
    delivered_at timestamptz
);

CREATE INDEX teachers_call_outbox_due ON teachers_call_outbox (deliver_after) WHERE delivered_at IS NULL;

CREATE FUNCTION teachers_call_finished() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.teachers_mode IS NOT NULL AND NEW.status = 'archived' AND OLD.status <> NEW.status THEN
        INSERT INTO teachers_call_outbox (id, payload) VALUES (
            'ended:' || NEW.id,
            jsonb_build_object('id', 'ended:' || NEW.id, 'type', 'ended', 'callId', NEW.id)
        ) ON CONFLICT DO NOTHING;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER teachers_call_finished AFTER UPDATE OF status ON rooms
FOR EACH ROW EXECUTE FUNCTION teachers_call_finished();

CREATE FUNCTION teachers_recording_ready() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    call_id uuid;
    artifact_name text;
    participant_label text;
BEGIN
    IF NEW.status <> 'complete' OR NEW.s3_key = '' OR NEW.size_bytes <= 0 THEN RETURN NEW; END IF;
    IF NEW.kind NOT IN ('composite_audio', 'composite_video', 'participant_audio') THEN RETURN NEW; END IF;
    SELECT room.id, COALESCE(NULLIF(NEW.participant_name, ''), NULLIF(p.display_name, ''), 'Audio')
        INTO call_id, participant_label
        FROM recording_sessions rec JOIN rooms room ON room.id = rec.room_id
        LEFT JOIN meeting_participants p ON p.room_session_id = rec.room_session_id AND p.identity = NEW.participant_identity
        WHERE rec.id = NEW.session_id AND room.teachers_mode IS NOT NULL;
    IF call_id IS NULL THEN RETURN NEW; END IF;
    artifact_name := CASE NEW.kind
        WHEN 'composite_video' THEN 'conference.mp4'
        WHEN 'composite_audio' THEN 'conference.mp3'
        ELSE participant_label || ' - ' || right(NEW.track_sid, 6) || '.ogg'
    END;
    INSERT INTO teachers_call_outbox (id, payload) VALUES (
        'artifact:' || NEW.id,
        jsonb_build_object('id', 'artifact:' || NEW.id, 'type', 'artifact', 'callId', call_id,
            'artifactId', NEW.id, 'kind', NEW.kind, 'name', artifact_name)
    ) ON CONFLICT DO NOTHING;
    RETURN NEW;
END;
$$;

CREATE TRIGGER teachers_recording_ready AFTER INSERT OR UPDATE OF status ON recording_files
FOR EACH ROW EXECUTE FUNCTION teachers_recording_ready();

CREATE FUNCTION teachers_enqueue_renders() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    mode text;
BEGIN
    IF NEW.status <> 'ended' OR NEW.status = OLD.status THEN RETURN NEW; END IF;
    SELECT teachers_mode INTO mode FROM rooms WHERE id = NEW.room_id;
    IF mode IN ('audio', 'video') THEN
        INSERT INTO composite_jobs (room_session_id, kind) VALUES (NEW.id, 'audio') ON CONFLICT DO NOTHING;
    END IF;
    IF mode = 'video' THEN
        INSERT INTO composite_jobs (room_session_id, kind) VALUES (NEW.id, 'video') ON CONFLICT DO NOTHING;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER teachers_enqueue_renders AFTER UPDATE OF status ON room_sessions
FOR EACH ROW EXECUTE FUNCTION teachers_enqueue_renders();

CREATE TABLE teachers_track_jobs (
    room text NOT NULL,
    track text NOT NULL,
    kind text NOT NULL,
    identity text NOT NULL,
    name text NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    retry_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    error text,
    PRIMARY KEY (room, track)
);
CREATE INDEX teachers_track_jobs_due ON teachers_track_jobs (retry_at) WHERE completed_at IS NULL;
