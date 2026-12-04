const bcrypt = require("bcryptjs");
const { User, Volunteer } = require("../../database").models;
const { sequelize } = require("../../database");
const { requireAuth, requireRole } = require("../auth");
const { createId } = require("../../lib/values");
const { ensureVolunteerProfileForUser, getUserWithProfile } = require("../../services/accounts");

function registerOrganizationRoutes(app) {
  app.get("/api/ngos", requireAuth, async (request, response, next) => {
    try {
      const ngos = await User.findAll({
        where: { role: "ngo" },
        attributes: ["id", "name", "email"],
        include: [{ model: Volunteer, as: "volunteerProfile", attributes: ["baseLocation"], required: false }],
        order: [["name", "ASC"]]
      });

      // Fetch task stats per NGO in one query
      const companyId = request.user?.companyId || null;
      const taskStatsRows = await sequelize.query(
        `SELECT
         ngo_id AS "ngoId",
         COUNT(*)::int AS "totalTasks",
         COUNT(CASE WHEN status = 'completed' THEN 1 END)::int AS "completedTasks",
         COALESCE(SUM(people_served), 0)::int AS "peopleServed",
         MAX(GREATEST(COALESCE(completed_at, created_at), created_at)) AS "latestActivity"
       FROM tasks
       WHERE ngo_id = ANY($1::text[])
       ${companyId ? "AND company_id = $2" : ""}
       GROUP BY ngo_id`,
        {
          bind: companyId
            ? [ngos.map(n => n.id), companyId]
            : [ngos.map(n => n.id)],
          type: sequelize.QueryTypes.SELECT
        }
      );

      const statsMap = {};
      for (const row of taskStatsRows) {
        statsMap[row.ngoId] = row;
      }

      response.json({
        ngos: ngos.map(ngo => {
          const stats = statsMap[ngo.id] || {
            totalTasks: 0,
            completedTasks: 0,
            peopleServed: 0,
            latestActivity: null
          };
          return {
            id: ngo.id,
            name: ngo.name,
            email: ngo.email,
            baseLocation: ngo.volunteerProfile?.baseLocation || "",
            totalTasks: stats.totalTasks,
            completedTasks: stats.completedTasks,
            peopleServed: stats.peopleServed,
            latestActivity: stats.latestActivity
          };
        })
      });
    } catch (error) {
      next(error);
    }
  });

  app.post("/api/ngos", requireAuth, requireRole(["corporate", "admin"]), async (request, response, next) => {
    try {
      const { name, email, password, baseLocation } = request.body;
      if (!name || !email || !password) {
        response.status(400).json({ error: "Name, email, and password are required." });
        return;
      }

      const existing = await User.findOne({ where: { email: email.toLowerCase() } });
      if (existing) {
        response.status(409).json({ error: "An account with that email already exists." });
        return;
      }

      const ngoUser = await User.create({
        id: createId("user"),
        name: name.trim(),
        email: email.toLowerCase().trim(),
        passwordHash: await bcrypt.hash(password, 10),
        role: "ngo"
      });

      await ensureVolunteerProfileForUser(ngoUser.id, {
        baseLocation: baseLocation ? baseLocation.trim() : ""
      });

      const createdNgo = await getUserWithProfile(ngoUser.id);

      response.status(201).json({
        ngo: {
          id: createdNgo.id,
          name: createdNgo.name,
          email: createdNgo.email,
          baseLocation: createdNgo.volunteerProfile?.baseLocation || ""
        }
      });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerOrganizationRoutes;
