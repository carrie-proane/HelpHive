const { User, Task, Company } = require("../../database").models;
const appState = require("../../runtime/state");
const { isRedisReady } = require("../../services/dispatch/redis-index");

function registerHealthRoutes(app) {
  app.get("/api/health", async (request, response, next) => {
    if (!appState.databaseReady) {
      response.status(appState.startupError ? 500 : 503).json({
        ok: false,
        ready: false,
        initializing: !appState.startupError,
        startedAt: appState.initializationStartedAt,
        completedAt: appState.initializationCompletedAt,
        error: appState.startupError ? appState.startupError.message : null
      });
      return;
    }

    if (!appState.schemaReady) {
      response.json({
        ok: true,
        ready: true,
        schemaReady: false,
        schemaMaintenanceRunning: appState.schemaMaintenanceRunning,
        startedAt: appState.initializationStartedAt,
        completedAt: appState.initializationCompletedAt,
        redisReady: isRedisReady()
      });
      return;
    }

    try {
      response.json({
        ok: true,
        ready: true,
        schemaReady: true,
        users: await User.count(),
        tasks: await Task.count(),
        companies: await Company.count(),
        redisReady: isRedisReady()
      });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerHealthRoutes;
