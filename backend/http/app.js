const cors = require("cors");
const express = require("express");
const { FRONTEND_DIR, REPORTS_DIR, UPLOAD_DIR } = require("../config/paths");
const registerStaticFiles = require("./static-files");
const appState = require("../runtime/state");
const registerAccountRoutes = require("./routes/accounts");
const registerHealthRoutes = require("./routes/health");
const registerIntakeRoutes = require("./routes/intake");
const registerOverviewRoutes = require("./routes/overview");
const registerTaskRoutes = require("./routes/tasks");
const registerDispatchRoutes = require("./routes/dispatch");
const registerAdministrationRoutes = require("./routes/administration");
const registerCsrRoutes = require("./routes/csr");
const registerOrganizationRoutes = require("./routes/organizations");
const registerSosRoutes = require("./routes/sos");

const app = express();

function isDatabaseBackedRequest(request) {
  const pathname = request.path || "";
  return (
    pathname.startsWith("/api/") ||
    pathname === "/tasks" ||
    pathname.startsWith("/tasks/") ||
    pathname === "/volunteers" ||
    pathname.startsWith("/volunteers/") ||
    pathname === "/dispatch" ||
    pathname.startsWith("/dispatch/")
  );
}

app.use(cors());
app.use(express.json({ limit: "10mb" }));
app.use(express.urlencoded({ extended: true }));

registerStaticFiles(app, {
  frontendDir: FRONTEND_DIR,
  reportsDir: REPORTS_DIR,
  uploadDir: UPLOAD_DIR
});

app.use((request, response, next) => {
  if (request.path === "/api/health" || !isDatabaseBackedRequest(request) || appState.databaseReady) {
    next();
    return;
  }

  response.status(503).json({
    error: "Backend data services are still starting. Please retry shortly.",
    ready: false,
    startedAt: appState.initializationStartedAt,
    startupError: appState.startupError ? appState.startupError.message : null
  });
});

registerAccountRoutes(app);
registerHealthRoutes(app);
registerIntakeRoutes(app);
registerOverviewRoutes(app);
registerTaskRoutes(app);
registerDispatchRoutes(app);
registerAdministrationRoutes(app);
registerCsrRoutes(app);
registerOrganizationRoutes(app);
registerSosRoutes(app);

app.use((error, request, response, next) => {
  console.error(error);
  response.status(error.statusCode || 500).json({
    error: error.message || "Something went wrong."
  });
});

module.exports = app;
