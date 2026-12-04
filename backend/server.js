const { loadLocalEnvironment } = require("./config/environment");

if (process.env.LOAD_DOTENV !== "false" && !process.env.K_SERVICE && !process.env.GOOGLE_CLOUD_PROJECT) {
  loadLocalEnvironment();
}

const fsPromises = require("fs/promises");
const http = require("http");
const { DISPATCH_WS_PATH } = require("./config/dispatch");
const { REPORTS_DIR, UPLOAD_DIR } = require("./config/paths");
const {
  waitForDatabaseConnection,
  displayUrl: DISPLAY_DATABASE_URL,
  ensureDatabase
} = require("./database");
const { seedDatabase } = require("./database/seed");
const app = require("./http/app");
const appState = require("./runtime/state");
const { connectRedis, rebuildRedisDispatchIndex } = require("./services/dispatch/redis-index");
const { rebuildSpatialIndex } = require("./services/dispatch/spatial-index");
const { attachDispatchWebSocketServer } = require("./services/dispatch/websocket");

const port = Number(process.env.PORT || 8080);
const host = process.env.HOST || process.env.BIND_HOST || "0.0.0.0";

async function ensureDirectories() {
  await fsPromises.mkdir(REPORTS_DIR, { recursive: true });
  await fsPromises.mkdir(UPLOAD_DIR, { recursive: true });
}

async function initializeApp() {
  appState.initializationStartedAt = new Date().toISOString();
  appState.initializationCompletedAt = null;
  appState.startupError = null;
  await ensureDirectories();
  await waitForDatabaseConnection();
  appState.databaseReady = true;
  appState.initializationCompletedAt = new Date().toISOString();
  console.log(`Database connection ready: ${DISPLAY_DATABASE_URL}`);

  runSchemaMaintenance();
}

async function runSchemaMaintenance() {
  if (appState.schemaMaintenanceRunning) {
    return;
  }

  appState.schemaMaintenanceRunning = true;
  try {
    await ensureDatabase();
    await seedDatabase();
    appState.schemaReady = true;
    warmDispatchInfrastructure();
  } catch (error) {
    appState.startupError = error;
    console.error("Database schema maintenance failed:", error);
  } finally {
    appState.schemaMaintenanceRunning = false;
  }
}

async function warmDispatchInfrastructure() {
  try {
    await rebuildSpatialIndex();
  } catch (error) {
    console.warn(`In-memory dispatch index warmup skipped: ${error.message}`);
  }

  const redisConnected = await connectRedis();
  if (!redisConnected) {
    return;
  }

  try {
    await rebuildRedisDispatchIndex();
  } catch (error) {
    console.warn(`Redis dispatch index warmup skipped: ${error.message}`);
  }
}

const httpServer = http.createServer(app);

function startHttpServer({ dispatchWebSocketReady = false } = {}) {
  httpServer.once("error", (error) => {
    if (error.code === "EADDRINUSE") {
      console.error(
        `Port ${port} is already in use. Stop the existing server or start this app with a different PORT.`
      );
      process.exit(1);
    }

    if (error.code === "EPERM") {
      console.error(
        `Unable to bind ${host}:${port}. Try setting HOST=127.0.0.1 for local development or choose a different PORT.`
      );
      process.exit(1);
    }

    console.error("HTTP server startup failed:", error);
    process.exit(1);
  });

  httpServer.listen(port, host, () => {
    console.log(`Server is running at http://${host}:${port}`);
    console.log(`Data services initializing in background.`);
    if (dispatchWebSocketReady) {
      console.log(`Dispatch WebSocket ready at ${DISPATCH_WS_PATH}`);
    }
  });
}

attachDispatchWebSocketServer(httpServer)
  .then(() => {
    startHttpServer({ dispatchWebSocketReady: true });
  })
  .catch((error) => {
    console.error("Dispatch WebSocket startup failed:", error);
    startHttpServer();
  });

initializeApp().catch((error) => {
  appState.databaseReady = false;
  appState.startupError = error;
  appState.initializationCompletedAt = new Date().toISOString();
  console.error("Application startup failed:", error);
  if (error?.name?.includes("Sequelize")) {
    console.error(
      `Check that PostgreSQL is running and the service has DATABASE_URL or PGHOST/PGDATABASE/PGUSER/PGPASSWORD configured. Effective database target: ${DISPLAY_DATABASE_URL}`
    );
  }
});
