-- Older Express databases can predate the volunteer reward fields.
-- CREATE TABLE IF NOT EXISTS in the baseline does not add missing columns.
ALTER TABLE users
  ADD COLUMN IF NOT EXISTS points INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS badges TEXT[] NOT NULL DEFAULT '{}';
