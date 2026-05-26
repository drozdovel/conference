-- 015: Split composite_jobs into an audio and a video pipeline, and give the
-- worker a place to surface in-flight progress.
--
-- Why split:
--   The audio composite (one amix into composite.mp3) finishes in minutes
--   and unblocks transcription and summary. The video composite (multi-input
--   ffmpeg with overlays into composite.mp4) runs for hours on the same box.
--   Sharing one job row coupled the two — every video failure also meant no
--   audio artifact, no transcript, no summary. They are now separate rows in
--   the same queue table, distinguished by `kind`, claimed one at a time by
--   the same FOR UPDATE SKIP LOCKED loop.
--
-- Why stage/message/progress:
--   `status` answers "is it running?" — pending/processing/complete/failed.
--   `stage` answers "what step is it on right now?" — downloading inputs,
--   running ffmpeg, uploading the result. `message` carries a free-text
--   detail the heartbeat refreshes ("ffmpeg t=12:34/58:30"), so the host UI
--   can show concrete progress instead of an indeterminate spinner.

ALTER TABLE composite_jobs
    ADD COLUMN kind TEXT NOT NULL DEFAULT 'video'
        CHECK (kind IN ('audio', 'video')),
    ADD COLUMN stage TEXT NOT NULL DEFAULT '',
    ADD COLUMN message TEXT NOT NULL DEFAULT '',
    ADD COLUMN progress_pct SMALLINT NOT NULL DEFAULT 0
        CHECK (progress_pct BETWEEN 0 AND 100);

-- One row per (meeting, kind): a meeting now has one audio job and one
-- video job, both addressable independently. The old single-row uniqueness
-- on room_session_id is replaced.
ALTER TABLE composite_jobs DROP CONSTRAINT composite_jobs_room_session_id_key;
CREATE UNIQUE INDEX composite_jobs_room_session_kind_idx
    ON composite_jobs (room_session_id, kind);

-- The audio composite is a separate recording_files row alongside the
-- existing composite_video: same path scheme, .mp3 extension. Transcription
-- in 'composite' mode now reads this instead of pulling the audio out of
-- composite_video — same diarized output, available the moment the audio
-- mix lands rather than after the multi-hour video render.
ALTER TABLE recording_files DROP CONSTRAINT recording_files_kind_check;
ALTER TABLE recording_files ADD CONSTRAINT recording_files_kind_check
    CHECK (kind IN ('composite_video', 'composite_audio', 'participant_audio',
                    'participant_video', 'screen_share'));
