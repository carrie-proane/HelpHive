-- Media evidence is stored together with its task and served through an
-- authenticated endpoint. Existing external media URLs remain intact.
CREATE TABLE IF NOT EXISTS report_media (
  id VARCHAR(255) PRIMARY KEY,
  task_id VARCHAR(255) NOT NULL REFERENCES tasks(id) ON UPDATE CASCADE ON DELETE CASCADE,
  filename TEXT NOT NULL,
  content_type VARCHAR(255) NOT NULL CHECK (content_type LIKE 'image/%' OR content_type LIKE 'audio/%'),
  data BYTEA NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 20971520),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS report_media_task_idx ON report_media (task_id);
