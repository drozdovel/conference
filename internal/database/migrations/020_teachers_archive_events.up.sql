CREATE FUNCTION teachers_publish_archive(meeting room_sessions) RETURNS void LANGUAGE sql AS $$
    INSERT INTO teachers_call_outbox (id, payload)
    SELECT 'archive:' || meeting.id,
        jsonb_build_object('id', 'archive:' || meeting.id, 'type', 'archive', 'callId', room.id,
            'startedAt', meeting.started_at, 'endedAt', meeting.ended_at, 'participants', (
                SELECT COALESCE(jsonb_agg(jsonb_build_object('identity', p.identity, 'name', left(p.display_name, 120))
                    ORDER BY p.joined_at, p.id), '[]'::jsonb)
                FROM (
                    SELECT id, identity, display_name, joined_at FROM meeting_participants
                    WHERE room_session_id = meeting.id
                        AND identity ~ '^(account|guest):[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
                    ORDER BY joined_at, id LIMIT 500
                ) p
            ))
    FROM rooms room
    WHERE room.id = meeting.room_id AND room.teachers_mode IS NOT NULL AND meeting.ended_at IS NOT NULL
    ON CONFLICT DO NOTHING;
$$;

CREATE FUNCTION teachers_archive_finished() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status = 'ended' AND OLD.status <> NEW.status THEN
        PERFORM teachers_publish_archive(NEW);
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER teachers_archive_finished AFTER UPDATE OF status ON room_sessions
FOR EACH ROW EXECUTE FUNCTION teachers_archive_finished();

CREATE FUNCTION teachers_publish_render_state(job composite_jobs) RETURNS void LANGUAGE sql AS $$
    INSERT INTO teachers_call_outbox (id, payload)
    SELECT event.id,
        jsonb_build_object('id', event.id, 'type', 'render', 'callId', room.id, 'kind', job.kind,
            'state', CASE job.status WHEN 'failed' THEN 'failed' WHEN 'complete' THEN 'unavailable' ELSE 'processing' END,
            'updatedAt', job.updated_at)
    FROM room_sessions meeting
    JOIN rooms room ON room.id = meeting.room_id AND room.teachers_mode IS NOT NULL
    CROSS JOIN LATERAL (
        SELECT 'render:' || job.id || ':' || (EXTRACT(EPOCH FROM job.updated_at) * 1000000)::bigint AS id
    ) event
    WHERE meeting.id = job.room_session_id AND NOT EXISTS (
        SELECT 1 FROM recording_sessions rec JOIN recording_files f ON f.session_id = rec.id
        WHERE rec.room_session_id = meeting.id AND f.kind = 'composite_' || job.kind
            AND f.status = 'complete' AND f.s3_key <> '' AND f.size_bytes > 0
    )
    ON CONFLICT DO NOTHING;
$$;

CREATE FUNCTION teachers_render_status_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status <> OLD.status AND (NEW.status IN ('failed', 'complete') OR OLD.status = 'failed') THEN
        PERFORM teachers_publish_render_state(NEW);
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER teachers_render_status_changed AFTER UPDATE OF status ON composite_jobs
FOR EACH ROW EXECUTE FUNCTION teachers_render_status_changed();

-- Populate metadata for calls and terminal jobs that predate the workflow.
SELECT teachers_publish_archive(meeting)
FROM room_sessions meeting JOIN rooms room ON room.id = meeting.room_id
WHERE room.teachers_mode IS NOT NULL AND meeting.status = 'ended';

SELECT teachers_publish_render_state(job)
FROM composite_jobs job
JOIN room_sessions meeting ON meeting.id = job.room_session_id
JOIN rooms room ON room.id = meeting.room_id
WHERE room.teachers_mode IS NOT NULL AND job.status IN ('failed', 'complete');
