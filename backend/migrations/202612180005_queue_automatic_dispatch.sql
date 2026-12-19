CREATE TABLE IF NOT EXISTS dispatch_task_queue (
  task_id VARCHAR(255) PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE ON UPDATE CASCADE,
  queued_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  available_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  lease_token TEXT
);

CREATE INDEX IF NOT EXISTS dispatch_task_queue_available_idx
  ON dispatch_task_queue (available_at, queued_at, task_id);

-- Queue changes in the same transaction as the task, so a rollback cannot
-- dispatch an uncommitted report. A newly reopened or edited task supersedes
-- any older claim for that task ID.
CREATE OR REPLACE FUNCTION queue_open_task_dispatch() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status <> 'open' OR NEW.completed_at IS NOT NULL OR NEW.is_assigned OR NEW.location IS NULL THEN
    RETURN NEW;
  END IF;
  IF TG_OP = 'UPDATE' THEN
    IF OLD.status IS NOT DISTINCT FROM NEW.status
       AND OLD.completed_at IS NOT DISTINCT FROM NEW.completed_at
       AND OLD.is_assigned IS NOT DISTINCT FROM NEW.is_assigned
       AND OLD.location::text IS NOT DISTINCT FROM NEW.location::text
       AND OLD.required_skills IS NOT DISTINCT FROM NEW.required_skills
       AND OLD.preferred_languages IS NOT DISTINCT FROM NEW.preferred_languages
       AND OLD.severity IS NOT DISTINCT FROM NEW.severity
       AND OLD.type IS NOT DISTINCT FROM NEW.type THEN
      RETURN NEW;
    END IF;
  END IF;
  INSERT INTO dispatch_task_queue (task_id) VALUES (NEW.id)
  ON CONFLICT (task_id) DO UPDATE SET queued_at = clock_timestamp(),
    available_at = clock_timestamp(), lease_token = NULL;
  RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS tasks_queue_open_dispatch ON tasks;
CREATE TRIGGER tasks_queue_open_dispatch
  AFTER INSERT OR UPDATE OF status, completed_at, is_assigned, location, required_skills, preferred_languages, severity, type
  ON tasks FOR EACH ROW EXECUTE FUNCTION queue_open_task_dispatch();

INSERT INTO dispatch_task_queue (task_id)
SELECT id FROM tasks
WHERE status = 'open' AND completed_at IS NULL AND NOT is_assigned AND location IS NOT NULL
ON CONFLICT (task_id) DO NOTHING;
