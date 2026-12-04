const { requireAuth } = require("../auth");
const { buildOverview, buildIssuePayloads, buildAlerts } = require("../../services/overview");

function registerOverviewRoutes(app) {
  app.get("/api/overview", requireAuth, async (request, response, next) => {
    try {
      response.json(await buildOverview());
    } catch (error) {
      next(error);
    }
  });

  app.get("/api/issues", requireAuth, async (request, response, next) => {
    try {
      response.json({
        issues: await buildIssuePayloads(),
        alerts: await buildAlerts()
      });
    } catch (error) {
      next(error);
    }
  });

  app.get("/api/alerts", requireAuth, async (request, response, next) => {
    try {
      response.json({ alerts: await buildAlerts() });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerOverviewRoutes;
