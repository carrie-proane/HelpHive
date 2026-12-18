-- Newly generated reports are served from PostgreSQL with company authorization.
-- Earlier file-based report metadata remains intact.
ALTER TABLE csr_reports ADD COLUMN IF NOT EXISTS pdf_data BYTEA;

CREATE INDEX IF NOT EXISTS csr_contributions_company_date_idx
  ON contributions (company_id, date);

CREATE INDEX IF NOT EXISTS csr_tasks_company_completed_idx
  ON tasks (company_id, completed_at) WHERE completed_at IS NOT NULL;
