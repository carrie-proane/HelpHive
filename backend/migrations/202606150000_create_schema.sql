-- Baseline for the Go backend. The earlier SQL files document the incremental
-- changes applied by Express. Existing tables and records are kept in place.

CREATE TABLE IF NOT EXISTS companies (
  id VARCHAR(255) PRIMARY KEY,
  name VARCHAR(255) NOT NULL UNIQUE,
  details TEXT
);

CREATE TABLE IF NOT EXISTS users (
  id VARCHAR(255) PRIMARY KEY,
  name VARCHAR(255) NOT NULL,
  email VARCHAR(255) NOT NULL UNIQUE,
  password_hash VARCHAR(255) NOT NULL,
  role VARCHAR(255) NOT NULL,
  company_id VARCHAR(255) REFERENCES companies(id) ON UPDATE CASCADE ON DELETE SET NULL,
  trust_score DOUBLE PRECISION NOT NULL DEFAULT 0.5,
  reports_total INTEGER NOT NULL DEFAULT 0,
  reports_confirmed INTEGER NOT NULL DEFAULT 0,
  points INTEGER NOT NULL DEFAULT 0,
  badges TEXT[] NOT NULL DEFAULT '{}',
  base_location TEXT
);

-- Express could initialize a database without running the separate SQL script.
ALTER TABLE users ADD COLUMN IF NOT EXISTS base_location TEXT;

CREATE TABLE IF NOT EXISTS volunteers (
  id VARCHAR(255) PRIMARY KEY,
  user_id VARCHAR(255) NOT NULL UNIQUE REFERENCES users(id) ON UPDATE CASCADE ON DELETE CASCADE,
  skills TEXT[] NOT NULL DEFAULT '{}',
  technical_skills TEXT[] NOT NULL DEFAULT '{}',
  languages TEXT[] NOT NULL DEFAULT '{}',
  medical_training VARCHAR(255) NOT NULL DEFAULT 'none',
  communication_style VARCHAR(255) NOT NULL DEFAULT 'community_bridge',
  preferred_causes TEXT[] NOT NULL DEFAULT '{}',
  availability VARCHAR(255) DEFAULT '',
  base_location VARCHAR(255),
  gov_id_last4 VARCHAR(255),
  emergency_contact_name VARCHAR(255),
  emergency_contact_phone VARCHAR(255),
  vaccination_status VARCHAR(255) NOT NULL DEFAULT 'unknown',
  is_available BOOLEAN NOT NULL DEFAULT TRUE,
  location JSONB
);

CREATE TABLE IF NOT EXISTS tasks (
  id VARCHAR(255) PRIMARY KEY,
  ngo_id VARCHAR(255) NOT NULL REFERENCES users(id) ON UPDATE CASCADE ON DELETE RESTRICT,
  company_id VARCHAR(255) REFERENCES companies(id) ON UPDATE CASCADE ON DELETE SET NULL,
  title VARCHAR(255) NOT NULL,
  type VARCHAR(255) NOT NULL,
  severity VARCHAR(255) NOT NULL,
  description TEXT NOT NULL,
  source VARCHAR(255) DEFAULT 'manual',
  location_name VARCHAR(255) NOT NULL,
  required_skills TEXT[] NOT NULL DEFAULT '{}',
  complementary_skills TEXT[] NOT NULL DEFAULT '{}',
  preferred_languages TEXT[] NOT NULL DEFAULT '{}',
  preferred_communication_styles TEXT[] NOT NULL DEFAULT '{}',
  context_tags TEXT[] NOT NULL DEFAULT '{}',
  minimum_medical_training VARCHAR(255) NOT NULL DEFAULT 'none',
  category VARCHAR(255) NOT NULL DEFAULT 'operations',
  time_windows TEXT[] NOT NULL DEFAULT '{}',
  people_served INTEGER NOT NULL DEFAULT 0,
  location JSONB,
  is_assigned BOOLEAN NOT NULL DEFAULT FALSE,
  status VARCHAR(255) NOT NULL DEFAULT 'open',
  completed_at TIMESTAMPTZ,
  rejected_at TIMESTAMPTZ,
  confirmation_count INTEGER NOT NULL DEFAULT 1,
  gps_lat DOUBLE PRECISION,
  gps_lng DOUBLE PRECISION,
  reported_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  media_url TEXT,
  content_hash VARCHAR(255),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT tasks_status_check CHECK (
    status IN ('open', 'in_progress', 'completed', 'resolved', 'pending_review',
               'pending_vetting', 'pending', 'confirmed', 'rejected', 'auto_accepted')
  )
);

CREATE TABLE IF NOT EXISTS task_confirmations (
  id SERIAL PRIMARY KEY,
  task_id VARCHAR(255) NOT NULL REFERENCES tasks(id) ON UPDATE CASCADE ON DELETE CASCADE,
  reporter_id VARCHAR(255) NOT NULL REFERENCES users(id) ON UPDATE CASCADE ON DELETE CASCADE,
  gps_lat DOUBLE PRECISION,
  gps_lng DOUBLE PRECISION,
  reported_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (task_id, reporter_id)
);

CREATE TABLE IF NOT EXISTS assignments (
  id VARCHAR(255) PRIMARY KEY,
  task_id VARCHAR(255) NOT NULL REFERENCES tasks(id) ON UPDATE CASCADE ON DELETE CASCADE,
  volunteer_id VARCHAR(255) NOT NULL REFERENCES volunteers(id) ON UPDATE CASCADE ON DELETE CASCADE,
  assigned_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  status VARCHAR(255) NOT NULL DEFAULT 'pending',
  match_score NUMERIC(10, 3) NOT NULL DEFAULT 0,
  CONSTRAINT assignments_status_check CHECK (status IN ('pending', 'active', 'completed', 'cancelled', 'declined'))
);

CREATE TABLE IF NOT EXISTS dispatch_outcomes (
  id VARCHAR(255) PRIMARY KEY,
  task_id VARCHAR(255) NOT NULL REFERENCES tasks(id) ON UPDATE CASCADE ON DELETE CASCADE,
  volunteer_id VARCHAR(255) REFERENCES volunteers(id) ON UPDATE CASCADE ON DELETE SET NULL,
  assignment_id VARCHAR(255) REFERENCES assignments(id) ON UPDATE CASCADE ON DELETE SET NULL,
  outcome VARCHAR(255) NOT NULL CHECK (outcome IN ('accepted', 'declined', 'completed', 'cancelled', 'false')),
  notes TEXT,
  correction JSONB NOT NULL DEFAULT '{}',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS contributions (
  id VARCHAR(255) PRIMARY KEY,
  company_id VARCHAR(255) NOT NULL REFERENCES companies(id) ON UPDATE CASCADE ON DELETE CASCADE,
  volunteer_hours NUMERIC(12, 2) NOT NULL,
  funds NUMERIC(14, 2) NOT NULL,
  date TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS csr_reports (
  id VARCHAR(255) PRIMARY KEY,
  company_id VARCHAR(255) NOT NULL REFERENCES companies(id) ON UPDATE CASCADE ON DELETE CASCADE,
  file_path TEXT NOT NULL,
  generated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS messages (
  id VARCHAR(255) PRIMARY KEY,
  phone_number VARCHAR(255),
  direction VARCHAR(255) NOT NULL DEFAULT 'incoming',
  from_user TEXT NOT NULL,
  body TEXT,
  media_url TEXT,
  timestamp TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS reviews (
  id VARCHAR(255) PRIMARY KEY,
  task_id VARCHAR(255) NOT NULL REFERENCES tasks(id) ON UPDATE CASCADE ON DELETE CASCADE,
  source VARCHAR(255) NOT NULL,
  raw_text TEXT,
  confidence NUMERIC(5, 2) NOT NULL,
  status VARCHAR(255) NOT NULL DEFAULT 'pending',
  suggested_type VARCHAR(255),
  suggested_severity VARCHAR(255),
  suggested_location VARCHAR(255),
  corrected_payload JSONB,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS intake_sessions (
  id VARCHAR(255) PRIMARY KEY,
  phone_number VARCHAR(255) NOT NULL UNIQUE,
  step VARCHAR(255) NOT NULL DEFAULT 'awaiting_location',
  pending_payload JSONB,
  user_id VARCHAR(255),
  last_inbound_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sos_alerts (
  id VARCHAR(255) PRIMARY KEY,
  volunteer_id VARCHAR(255) NOT NULL REFERENCES users(id) ON UPDATE CASCADE ON DELETE CASCADE,
  volunteer_name VARCHAR(255) NOT NULL DEFAULT 'Unknown',
  latitude DOUBLE PRECISION,
  longitude DOUBLE PRECISION,
  status VARCHAR(255) NOT NULL DEFAULT 'active',
  resolved_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS task_feedback (
  id VARCHAR(255) PRIMARY KEY,
  task_id VARCHAR(255) NOT NULL REFERENCES tasks(id) ON UPDATE CASCADE ON DELETE CASCADE,
  volunteer_id VARCHAR(255) NOT NULL REFERENCES volunteers(id) ON UPDATE CASCADE ON DELETE CASCADE,
  rating INTEGER NOT NULL DEFAULT 3,
  verified BOOLEAN NOT NULL DEFAULT TRUE,
  comments TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS assignments_task_status_idx ON assignments (task_id, status);
CREATE INDEX IF NOT EXISTS volunteers_available_idx ON volunteers (is_available);
CREATE INDEX IF NOT EXISTS dispatch_outcomes_task_idx ON dispatch_outcomes (task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS dispatch_outcomes_volunteer_idx ON dispatch_outcomes (volunteer_id, created_at DESC);
