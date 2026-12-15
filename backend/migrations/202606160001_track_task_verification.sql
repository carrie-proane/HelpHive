ALTER TABLE tasks ADD COLUMN IF NOT EXISTS verification_valid BOOLEAN;

CREATE TABLE IF NOT EXISTS task_report_submissions (
  content_hash VARCHAR(64) PRIMARY KEY,
  task_id VARCHAR(255) NOT NULL REFERENCES tasks(id) ON UPDATE CASCADE ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS task_report_submissions_task_idx ON task_report_submissions (task_id);
CREATE INDEX IF NOT EXISTS tasks_verification_hash_idx ON tasks (content_hash) WHERE content_hash IS NOT NULL;
CREATE INDEX IF NOT EXISTS tasks_verification_nearby_idx ON tasks (category, reported_at DESC)
  WHERE status IN ('pending', 'confirmed') AND verification_valid IS NULL;
