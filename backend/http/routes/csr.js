const { Company } = require("../../database").models;
const { requireAuth, requireRole } = require("../auth");
const { buildPublicOrigin } = require("../public-urls");
const { getCompaniesForUser, buildCSRStats, generateCSRReport } = require("../../services/csr");

function registerCsrRoutes(app) {
  app.get("/api/companies", requireAuth, requireRole(["corporate", "admin"]), async (request, response, next) => {
    try {
      const companies = await getCompaniesForUser(request.user);
      response.json({
        companies: companies.map((company) => company.get({ plain: true }))
      });
    } catch (error) {
      next(error);
    }
  });

  app.get(
    "/api/companies/:id/csr-stats",
    requireAuth,
    requireRole(["corporate", "admin"]),
    async (request, response, next) => {
      try {
        const companyId = request.user.role === "corporate" ? request.user.companyId : request.params.id;
        if (!companyId) {
          response.status(400).json({ error: "No company is linked to this account." });
          return;
        }

        const stats = await buildCSRStats(companyId, request.query);
        if (!stats) {
          response.status(404).json({ error: "Company not found." });
          return;
        }

        response.json(stats);
      } catch (error) {
        next(error);
      }
    }
  );

  app.get("/api/csr-report", requireAuth, requireRole(["corporate", "admin"]), async (request, response, next) => {
    try {
      const fallbackCompanyId =
        request.user.companyId || (await Company.findOne({ order: [["name", "ASC"]] }))?.id;
      if (!fallbackCompanyId) {
        response.status(404).json({ error: "Company not found." });
        return;
      }

      const stats = await buildCSRStats(fallbackCompanyId, request.query);
      if (!stats) {
        response.status(404).json({ error: "Company not found." });
        return;
      }

      response.json(stats);
    } catch (error) {
      next(error);
    }
  });

  app.post(
    "/api/companies/:id/report",
    requireAuth,
    requireRole(["corporate", "admin"]),
    async (request, response, next) => {
      try {
        const companyId = request.user.role === "corporate" ? request.user.companyId : request.params.id;
        if (!companyId) {
          response.status(400).json({ error: "No company is linked to this account." });
          return;
        }

        const generated = await generateCSRReport(companyId, request.body || {});
        if (!generated) {
          response.status(404).json({ error: "Company not found." });
          return;
        }

        const publicOrigin = buildPublicOrigin(request);
        response.status(201).json({
          ...generated,
          downloadUrl: publicOrigin
            ? new URL(generated.downloadUrl, publicOrigin).toString()
            : generated.downloadUrl
        });
      } catch (error) {
        next(error);
      }
    }
  );
}

module.exports = registerCsrRoutes;
