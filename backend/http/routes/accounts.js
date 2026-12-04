const bcrypt = require("bcryptjs");
const { Op } = require("sequelize");
const { User, Company, Volunteer } = require("../../database").models;
const { requireAuth, requireRole } = require("../auth");
const { createId, titleCase } = require("../../lib/values");
const {
  normalizeRole,
  ensureVolunteerProfileForUser,
  getUserWithProfile,
  buildToken,
  serializeUser,
  getLoginEmailCandidates,
  ROLE_LABELS
} = require("../../services/accounts");

function registerAccountRoutes(app) {
  app.post("/api/signup", async (request, response, next) => {
    try {
      const role = normalizeRole(request.body.role);
      if (!role) {
        response.status(400).json({ error: "Choose a valid role." });
        return;
      }

      const email = String(request.body.email || "").trim().toLowerCase();
      const password = String(request.body.password || "");
      const name = String(request.body.name || "").trim();

      if (!name || !email || !password) {
        response.status(400).json({ error: "Name, email, and password are required." });
        return;
      }

      const existing = await User.findOne({ where: { email } });
      if (existing) {
        response.status(409).json({ error: "An account with that email already exists." });
        return;
      }

      let companyId = null;
      if (role === "corporate") {
        const companyName = String(request.body.companyName || `${name} Corporate Desk`).trim();
        const company = await Company.create({
          id: createId("company"),
          name: companyName,
          details: `${companyName} joined HelpHive through the public signup flow.`
        });
        companyId = company.id;
      }

      const user = await User.create({
        id: createId("user"),
        name,
        email,
        passwordHash: await bcrypt.hash(password, 10),
        role,
        companyId
      });

      await ensureVolunteerProfileForUser(user.id, {
        skills: request.body.skills,
        technicalSkills: request.body.technicalSkills,
        languages: request.body.languages,
        medicalTraining: request.body.medicalTraining,
        communicationStyle: request.body.communicationStyle,
        preferredCauses: request.body.preferredCauses,
        availability: request.body.availability,
        baseLocation: request.body.baseLocation,
        govIdLast4: request.body.govIdLast4,
        emergencyContactName: request.body.emergencyContactName,
        emergencyContactPhone: request.body.emergencyContactPhone,
        vaccinationStatus: request.body.vaccinationStatus
      });

      const createdUser = await getUserWithProfile(user.id);
      response.status(201).json({
        token: buildToken(createdUser),
        user: serializeUser(createdUser, { includePrivate: true })
      });
    } catch (error) {
      next(error);
    }
  });

  app.post("/api/login", async (request, response, next) => {
    try {
      const email = String(request.body.email || "").trim().toLowerCase();
      const password = String(request.body.password || "");

      if (!email || !password) {
        response.status(400).json({ error: "Email and password are required." });
        return;
      }

      const user = await User.findOne({
        where: {
          email: {
            [Op.in]: getLoginEmailCandidates(email)
          }
        },
        include: [
          { model: Volunteer, as: "volunteerProfile" },
          { model: Company, as: "company" }
        ]
      });

      if (!user) {
        response.status(401).json({ error: "Invalid email or password." });
        return;
      }

      const passwordValid = await bcrypt.compare(password, user.passwordHash);
      if (!passwordValid) {
        response.status(401).json({ error: "Invalid email or password." });
        return;
      }

      response.json({
        token: buildToken(user),
        user: serializeUser(user, { includePrivate: true })
      });
    } catch (error) {
      next(error);
    }
  });

  app.get("/api/me", requireAuth, async (request, response) => {
    response.json({ user: serializeUser(request.user, { includePrivate: true }) });
  });

  app.put("/api/profile", requireAuth, async (request, response, next) => {
    try {
      await request.user.update({
        name: request.body.name || request.user.name
      });

      if ((request.user.role === "csr_partner" || request.user.role === "corporate") && request.user.companyId) {
        const company = await Company.findByPk(request.user.companyId);
        if (company) {
          const companyName = String(request.body.companyName || "").trim();
          if (companyName && companyName !== company.name) {
            const existing = await Company.findOne({ where: { name: companyName } });
            if (existing) {
              response.status(409).json({ error: "A company with that name already exists." });
              return;
            }
            await company.update({ name: companyName });
          }

          let existingDetails = {};
          if (company.details) {
            if (typeof company.details === "object") {
              existingDetails = company.details;
            } else {
              try {
                existingDetails = JSON.parse(company.details);
              } catch (e) {
                existingDetails = { description: company.details };
              }
            }
          }

          const updatedDetails = {
            ...existingDetails,
            sector: request.body.sector !== undefined ? String(request.body.sector).trim() : existingDetails.sector,
            budgetRange: request.body.budgetRange !== undefined ? String(request.body.budgetRange).trim() : existingDetails.budgetRange,
            headquarters: request.body.headquarters !== undefined ? String(request.body.headquarters).trim() : existingDetails.headquarters,
            website: request.body.website !== undefined ? String(request.body.website).trim() : existingDetails.website,
            description: request.body.description !== undefined ? String(request.body.description).trim() : existingDetails.description
          };

          await company.update({
            details: JSON.stringify(updatedDetails)
          });
        }
      } else {
        await ensureVolunteerProfileForUser(request.user.id, {
          skills: request.body.skills,
          technicalSkills: request.body.technicalSkills,
          languages: request.body.languages,
          medicalTraining: request.body.medicalTraining,
          communicationStyle: request.body.communicationStyle,
          preferredCauses: request.body.preferredCauses,
          availability: request.body.availability,
          baseLocation: request.body.baseLocation,
          govIdLast4: request.body.govIdLast4,
          emergencyContactName: request.body.emergencyContactName,
          emergencyContactPhone: request.body.emergencyContactPhone,
          vaccinationStatus: request.body.vaccinationStatus
        });
      }

      const refreshed = await getUserWithProfile(request.user.id);
      response.json({ user: serializeUser(refreshed, { includePrivate: true }) });
    } catch (error) {
      next(error);
    }
  });

  app.get(
    ["/api/users/:id/trust", "/users/:id/trust"],
    requireAuth,
    requireRole(["admin"]),
    async (request, response, next) => {
      try {
        const user = await User.findByPk(request.params.id, {
          attributes: ["trustScore", "reportsTotal", "reportsConfirmed"]
        });

        if (!user) {
          response.status(404).json({ error: "User not found." });
          return;
        }

        response.json({
          trust_score: user.trustScore,
          reports_total: user.reportsTotal,
          reports_confirmed: user.reportsConfirmed
        });
      } catch (error) {
        next(error);
      }
    }
  );

  app.get("/api/leaderboard", requireAuth, async (request, response, next) => {
    try {
      const users = await User.findAll({
        where: { points: { [Op.gt]: 0 } },
        order: [["points", "DESC"]],
        limit: 25
      });

      response.json({
        leaderboard: users.map((user, index) => ({
          rank: index + 1,
          id: user.id,
          name: user.name,
          role: user.role,
          roleLabel: ROLE_LABELS[user.role] || titleCase(user.role),
          points: user.points,
          badges: user.badges || [],
          trustScore: Number(user.trustScore || 0).toFixed(2)
        }))
      });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerAccountRoutes;
