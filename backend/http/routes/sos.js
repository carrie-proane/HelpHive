const { Volunteer, SOSAlert } = require("../../database").models;
const { requireAuth, requireRole } = require("../auth");
const { createId } = require("../../lib/values");
const { awardPointsAndBadges } = require("../../services/accounts");

function registerSosRoutes(app) {
  app.post("/api/volunteers/sos", requireAuth, requireRole(["volunteer"]), async (request, response, next) => {
    try {
      const latitude = Number(request.body.latitude || 0) || null;
      const longitude = Number(request.body.longitude || 0) || null;

      const volunteer = await Volunteer.findOne({ where: { userId: request.user.id } });
      if (!volunteer) {
        response.status(404).json({ error: "Volunteer profile not found." });
        return;
      }

      const alert = await SOSAlert.create({
        id: createId("sos"),
        volunteerId: request.user.id,
        volunteerName: request.user.name || "Unknown",
        latitude,
        longitude,
        status: "active"
      });

      await awardPointsAndBadges(request.user, 5);

      response.status(201).json({ alert, message: "SOS alert sent. Coordinators have been notified." });
    } catch (error) {
      next(error);
    }
  });

  app.post("/api/sos/:id/resolve", requireAuth, requireRole(["admin", "ngo"]), async (request, response, next) => {
    try {
      const alert = await SOSAlert.findByPk(request.params.id);
      if (!alert) {
        response.status(404).json({ error: "SOS alert not found." });
        return;
      }

      if (alert.status !== "active") {
        response.status(400).json({ error: "This alert has already been resolved." });
        return;
      }

      await alert.update({ status: "resolved", resolvedAt: new Date() });

      response.json({ alert, message: "SOS alert resolved." });
    } catch (error) {
      next(error);
    }
  });

  app.get("/api/sos/active", requireAuth, requireRole(["admin", "ngo"]), async (request, response, next) => {
    try {
      const alerts = await SOSAlert.findAll({
        where: { status: "active" },
        order: [["created_at", "DESC"]]
      });
      response.json({ alerts });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerSosRoutes;
