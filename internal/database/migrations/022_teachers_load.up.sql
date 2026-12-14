ALTER TABLE teachers_track_jobs ADD COLUMN lease_id uuid;
CREATE INDEX teachers_capturing ON teachers_track_jobs(room,retry_at) WHERE lease_id IS NOT NULL AND completed_at IS NULL;
ALTER TABLE rooms ADD COLUMN recording_transition uuid, ADD COLUMN transition_until timestamptz;
CREATE TABLE teachers_maintenance_leases(name text PRIMARY KEY, expires_at timestamptz NOT NULL);
ALTER TABLE recording_files ADD COLUMN reconcile_at timestamptz NOT NULL DEFAULT '-infinity';
CREATE INDEX recording_files_reconcile ON recording_files(reconcile_at,created_at) WHERE status IN ('starting','active');
