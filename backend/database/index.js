const { Sequelize } = require("sequelize");
const { isProductionRuntime, isRunningInDocker, readFirstEnvValue } = require("../config/environment");
const TASK_STATUS = require("../domain/task-status");
const defineModels = require("./models");

const DEFAULT_DATABASE_URL = "postgres://postgres:postgres@127.0.0.1:5432/kindredpune";
const DB_LOCATION_MODE = String(process.env.DB_LOCATION_MODE || "jsonb").trim().toLowerCase();
const USE_POSTGIS = DB_LOCATION_MODE !== "jsonb";
const DB_CONNECTION_RETRY_ATTEMPTS = Number(process.env.DB_CONNECTION_RETRY_ATTEMPTS || 12);
const DB_CONNECTION_RETRY_DELAY_MS = Number(process.env.DB_CONNECTION_RETRY_DELAY_MS || 2500);
const DB_CONNECTION_TIMEOUT_MS = Number(process.env.DB_CONNECTION_TIMEOUT_MS || 30000);

function resolveDatabaseHost() {
  const configuredHost = readFirstEnvValue("PGHOST", "POSTGRES_HOST");

  if (configuredHost) {
    return configuredHost;
  }

  const instanceConnectionName = readFirstEnvValue("INSTANCE_CONNECTION_NAME");
  if (instanceConnectionName) {
    return `/cloudsql/${instanceConnectionName}`;
  }

  if (isRunningInDocker()) {
    return "postgres";
  }

  return "";
}

function buildDatabaseUrlFromParts() {
  const host = resolveDatabaseHost();
  const database = readFirstEnvValue("PGDATABASE", "POSTGRES_DB", "POSTGRES_DATABASE");
  const username = readFirstEnvValue("PGUSER", "POSTGRES_USER");
  const password = readFirstEnvValue("PGPASSWORD", "POSTGRES_PASSWORD");
  const portValue = readFirstEnvValue("PGPORT", "POSTGRES_PORT");
  const portNumber = Number(portValue || 5432);
  const port = Number.isFinite(portNumber) && portNumber > 0 ? String(portNumber) : "5432";

  if (!host || !database || !username) {
    return null;
  }

  if (host.startsWith("/")) {
    return {
      connectionParts: {
        database,
        username,
        password,
        host,
        port
      },
      displayUrl: `postgres://${encodeURIComponent(username)}:****@${host}/${database}`
    };
  }

  const auth = `${encodeURIComponent(username)}:${encodeURIComponent(password)}`;
  return {
    connectionString: `postgres://${auth}@${host}:${port}/${database}`,
    displayUrl: `postgres://${encodeURIComponent(username)}:****@${host}:${port}/${database}`
  };
}

function resolveDatabaseConnection() {
  const configuredUrl = readFirstEnvValue("DATABASE_URL");

  if (configuredUrl) {
    return normalizeDatabaseConnection({ connectionString: configuredUrl });
  }

  const databaseConfigFromParts = buildDatabaseUrlFromParts();
  if (databaseConfigFromParts) {
    return normalizeDatabaseConnection(databaseConfigFromParts);
  }

  if (isProductionRuntime()) {
    throw new Error(
      "Database configuration missing. Set DATABASE_URL or PGHOST/PGDATABASE/PGUSER/PGPASSWORD before starting the production server."
    );
  }

  return normalizeDatabaseConnection({ connectionString: DEFAULT_DATABASE_URL });
}

function normalizeDatabaseConnection(connection) {
  if (connection.connectionString) {
    return normalizeDatabaseConnectionString(connection.connectionString, connection.displayUrl);
  }

  return {
    ...connection,
    host: connection.connectionParts?.host || "",
    displayUrl:
      connection.displayUrl ||
      `postgres://${encodeURIComponent(connection.connectionParts?.username || "unknown")}:****@${connection.connectionParts?.host || "unknown"
      }/${connection.connectionParts?.database || "unknown"}`
  };
}

function normalizeDatabaseConnectionString(rawUrl, displayOverride) {
  const configuredUrl = rawUrl || DEFAULT_DATABASE_URL;

  try {
    const parsed = new URL(configuredUrl);
    const hostLooksLocal = ["localhost", "127.0.0.1", "0.0.0.0"].includes(parsed.hostname);

    if (isRunningInDocker() && hostLooksLocal) {
      parsed.hostname = process.env.POSTGRES_HOST || "postgres";
      return {
        connectionString: parsed.toString(),
        host: parsed.hostname,
        displayUrl: displayOverride || redactDatabaseUrl(parsed.toString())
      };
    }
  } catch (error) {
    console.warn(`Unable to parse DATABASE_URL, using it as-is: ${error.message}`);
  }

  return {
    connectionString: configuredUrl,
    host: safeReadHostname(configuredUrl),
    displayUrl: displayOverride || redactDatabaseUrl(configuredUrl)
  };
}

function safeReadHostname(rawUrl) {
  try {
    return new URL(rawUrl).hostname;
  } catch (error) {
    return "";
  }
}

function redactDatabaseUrl(rawUrl) {
  try {
    const parsed = new URL(rawUrl);
    if (parsed.password) {
      parsed.password = "****";
    }
    return parsed.toString();
  } catch (error) {
    return rawUrl;
  }
}

function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function shouldRetryDatabaseConnection(error) {
  const code = error?.original?.code || error?.parent?.code || error?.code;
  const message = String(error?.message || error?.original?.message || error?.parent?.message || "");
  return (
    code === "ECONNREFUSED" ||
    code === "ENOTFOUND" ||
    code === "EHOSTUNREACH" ||
    code === "ETIMEDOUT" ||
    /timeout expired|connection timeout|connect etimedout/i.test(message)
  );
}

function shouldUseDatabaseSsl(databaseConnection) {
  const configuredSsl = readFirstEnvValue("DB_SSL");
  if (configuredSsl) {
    return configuredSsl === "true";
  }

  const pgSslMode = readFirstEnvValue("PGSSLMODE");
  if (pgSslMode) {
    return pgSslMode === "require";
  }

  const host = databaseConnection.host || "";
  const isUnixSocket = host.startsWith("/");
  const isLocalHost = ["localhost", "127.0.0.1", "0.0.0.0", "postgres"].includes(host);

  return isProductionRuntime() && host && !isUnixSocket && !isLocalHost;
}

const DATABASE_CONNECTION = resolveDatabaseConnection();
const DISPLAY_DATABASE_URL = DATABASE_CONNECTION.displayUrl;
const DATABASE_SSL_ENABLED = shouldUseDatabaseSsl(DATABASE_CONNECTION);

const sequelizeOptions = {
  dialect: "postgres",
  logging: false,
  dialectOptions: {
    connectionTimeoutMillis: DB_CONNECTION_TIMEOUT_MS,
    connectTimeout: DB_CONNECTION_TIMEOUT_MS,
    ...(DATABASE_SSL_ENABLED ? { ssl: { require: true, rejectUnauthorized: false } } : {})
  }
};

const sequelize = DATABASE_CONNECTION.connectionString
  ? new Sequelize(DATABASE_CONNECTION.connectionString, sequelizeOptions)
  : new Sequelize({
    ...DATABASE_CONNECTION.connectionParts,
    ...sequelizeOptions
  });

const models = defineModels(sequelize, USE_POSTGIS);

async function waitForDatabaseConnection() {
  for (let attempt = 1; attempt <= DB_CONNECTION_RETRY_ATTEMPTS; attempt += 1) {
    try {
      await sequelize.authenticate();
      return;
    } catch (error) {
      if (!shouldRetryDatabaseConnection(error) || attempt === DB_CONNECTION_RETRY_ATTEMPTS) {
        throw error;
      }

      console.warn(
        `Database connection attempt ${attempt}/${DB_CONNECTION_RETRY_ATTEMPTS} failed for ${DISPLAY_DATABASE_URL}. Retrying in ${DB_CONNECTION_RETRY_DELAY_MS}ms.`
      );
      await delay(DB_CONNECTION_RETRY_DELAY_MS);
    }
  }
}

async function ensureDatabase() {
  await waitForDatabaseConnection();

  if (USE_POSTGIS) {
    await sequelize.query("CREATE EXTENSION IF NOT EXISTS postgis;");
  }
  await sequelize.sync();
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS technical_skills TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];"
  );
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS medical_training VARCHAR(64) NOT NULL DEFAULT 'none';"
  );
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS communication_style VARCHAR(64) NOT NULL DEFAULT 'community_bridge';"
  );
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS preferred_causes TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];"
  );
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS gov_id_last4 VARCHAR(4);"
  );
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS emergency_contact_name VARCHAR(255);"
  );
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS emergency_contact_phone VARCHAR(32);"
  );
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS vaccination_status VARCHAR(32) NOT NULL DEFAULT 'unknown';"
  );
  await sequelize.query(
    "ALTER TABLE volunteers ADD COLUMN IF NOT EXISTS is_available BOOLEAN NOT NULL DEFAULT TRUE;"
  );
  await sequelize.query(
    "ALTER TABLE users ADD COLUMN IF NOT EXISTS trust_score FLOAT NOT NULL DEFAULT 0.5;"
  );
  await sequelize.query(
    "ALTER TABLE users ADD COLUMN IF NOT EXISTS reports_total INT NOT NULL DEFAULT 0;"
  );
  await sequelize.query(
    "ALTER TABLE users ADD COLUMN IF NOT EXISTS reports_confirmed INT NOT NULL DEFAULT 0;"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS complementary_skills TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS preferred_languages TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS preferred_communication_styles TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS context_tags TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS minimum_medical_training VARCHAR(64) NOT NULL DEFAULT 'none';"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS category VARCHAR(64) NOT NULL DEFAULT 'operations';"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS time_windows TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];"
  );
  await sequelize.query(
    `ALTER TABLE tasks ADD COLUMN IF NOT EXISTS status VARCHAR(32) NOT NULL DEFAULT '${TASK_STATUS.OPEN}';`
  );
  await sequelize.query(`
    DO $$
    BEGIN
      IF EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'tasks_status_check'
          AND conrelid = 'tasks'::regclass
      ) THEN
        ALTER TABLE tasks DROP CONSTRAINT tasks_status_check;
      END IF;
    END $$;
  `);
  await sequelize.query(
    "ALTER TABLE tasks ADD CONSTRAINT tasks_status_check CHECK (status IN ('open', 'in_progress', 'completed', 'resolved', 'pending_review', 'pending_vetting', 'pending', 'confirmed', 'rejected', 'auto_accepted')) NOT VALID;"
  ).catch((error) => {
    if (!/already exists/i.test(error.message)) {
      throw error;
    }
  });
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS rejected_at TIMESTAMP WITH TIME ZONE;"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS confirmation_count INT NOT NULL DEFAULT 1;"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS gps_lat DOUBLE PRECISION;"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS gps_lng DOUBLE PRECISION;"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS reported_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW();"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS media_url TEXT;"
  );
  await sequelize.query(
    "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS content_hash VARCHAR;"
  );
  await sequelize.query(
    "CREATE TABLE IF NOT EXISTS task_confirmations (id SERIAL PRIMARY KEY, task_id VARCHAR REFERENCES tasks(id) ON DELETE CASCADE, reporter_id VARCHAR REFERENCES users(id) ON DELETE CASCADE, gps_lat DOUBLE PRECISION, gps_lng DOUBLE PRECISION, reported_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(), UNIQUE(task_id, reporter_id));"
  );
  await sequelize.query(
    "ALTER TABLE assignments ADD COLUMN IF NOT EXISTS status VARCHAR(32) NOT NULL DEFAULT 'pending';"
  );
  await sequelize.query(
    "ALTER TABLE assignments ADD COLUMN IF NOT EXISTS match_score NUMERIC(10, 3) NOT NULL DEFAULT 0;"
  );
  await sequelize.query(`
    DO $$
    BEGIN
      IF EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'assignments_status_check'
          AND conrelid = 'assignments'::regclass
      ) THEN
        ALTER TABLE assignments DROP CONSTRAINT assignments_status_check;
      END IF;
    END $$;
  `);
  await sequelize.query(
    "ALTER TABLE assignments ADD CONSTRAINT assignments_status_check CHECK (status IN ('pending', 'active', 'completed', 'cancelled', 'declined')) NOT VALID;"
  ).catch((error) => {
    if (!/already exists/i.test(error.message)) {
      throw error;
    }
  });
  await sequelize.query(
    "CREATE INDEX IF NOT EXISTS assignments_task_status_idx ON assignments (task_id, status);"
  );
  await sequelize.query(
    "CREATE INDEX IF NOT EXISTS volunteers_available_idx ON volunteers (is_available);"
  );
  await sequelize.query(
    `UPDATE tasks SET status = '${TASK_STATUS.COMPLETED}' WHERE completed_at IS NOT NULL;`
  );
  await sequelize.query(
    `UPDATE tasks SET status = '${TASK_STATUS.PENDING_REVIEW}' WHERE id IN (SELECT task_id FROM reviews WHERE status = 'pending');`
  );
  if (USE_POSTGIS) {
    await sequelize.query("CREATE INDEX IF NOT EXISTS volunteers_location_idx ON volunteers USING GIST (location);");
    await sequelize.query("CREATE INDEX IF NOT EXISTS tasks_location_idx ON tasks USING GIST (location);");
  }
  await sequelize.query(
    "ALTER TABLE users ADD COLUMN IF NOT EXISTS points INT NOT NULL DEFAULT 0;"
  );
  await sequelize.query(
    "ALTER TABLE users ADD COLUMN IF NOT EXISTS badges TEXT[] NOT NULL DEFAULT ARRAY[]::TEXT[];"
  );
  await sequelize.query(`
    CREATE TABLE IF NOT EXISTS sos_alerts (
      id VARCHAR PRIMARY KEY,
      volunteer_id VARCHAR REFERENCES users(id) ON DELETE CASCADE,
      volunteer_name VARCHAR NOT NULL DEFAULT 'Unknown',
      latitude DOUBLE PRECISION,
      longitude DOUBLE PRECISION,
      status VARCHAR NOT NULL DEFAULT 'active',
      resolved_at TIMESTAMP WITH TIME ZONE,
      created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
    );
  `);
  await sequelize.query(`
    CREATE TABLE IF NOT EXISTS task_feedback (
      id VARCHAR PRIMARY KEY,
      task_id VARCHAR REFERENCES tasks(id) ON DELETE CASCADE,
      volunteer_id VARCHAR REFERENCES users(id) ON DELETE CASCADE,
      rating INT NOT NULL DEFAULT 3,
      verified BOOLEAN NOT NULL DEFAULT TRUE,
      comments TEXT,
      created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
    );
  `);
}

module.exports = {
  sequelize,
  models,
  locationMode: DB_LOCATION_MODE,
  usePostGIS: USE_POSTGIS,
  displayUrl: DISPLAY_DATABASE_URL,
  sslEnabled: DATABASE_SSL_ENABLED,
  ensureDatabase,
  waitForDatabaseConnection
};
