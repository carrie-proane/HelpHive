ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS dispatch_mode TEXT NOT NULL DEFAULT 'volunteer_choice'
  CHECK (dispatch_mode IN ('volunteer_choice', 'auto_assign'));

ALTER TABLE assignments
  ADD COLUMN IF NOT EXISTS route_distance_meters INTEGER,
  ADD COLUMN IF NOT EXISTS route_time_seconds INTEGER;

CREATE INDEX IF NOT EXISTS assignments_pending_volunteer_idx ON assignments (volunteer_id, assigned_at)
  WHERE status = 'pending';
