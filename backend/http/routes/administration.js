const { Review, Task, User } = require("../../database").models;
const { sequelize } = require("../../database");
const {
  detectLocation,
  buildTaskRoutingProfile,
  normalizeSeverity
} = require("../../domain/need-classification");
const TASK_STATUS = require("../../domain/task-status");
const { requireAuth, requireRole } = require("../auth");
const { pointFromCoordinates } = require("../../lib/coordinates");
const { readTimestamp } = require("../../lib/dates");
const { buildAdminSummary } = require("../../services/overview");
const { buildReviewQueue } = require("../../services/reviews");

function registerAdministrationRoutes(app) {
  app.get("/api/admin-summary", requireAuth, requireRole(["admin"]), async (request, response, next) => {
    try {
      response.json(await buildAdminSummary());
    } catch (error) {
      next(error);
    }
  });

  app.get("/api/review-queue", requireAuth, requireRole(["admin"]), async (request, response, next) => {
    try {
      response.json({ items: await buildReviewQueue() });
    } catch (error) {
      next(error);
    }
  });

  app.put("/api/needs/:id", requireAuth, requireRole(["admin"]), async (request, response, next) => {
    try {
      const review = await Review.findByPk(request.params.id, {
        include: [{ model: Task, as: "task" }]
      });

      if (!review || !review.task) {
        response.status(404).json({ error: "Review item not found." });
        return;
      }

      if (review.status !== "pending") {
        response.status(400).json({ error: "This review item has already been processed." });
        return;
      }

      const location = detectLocation(request.body.locationName || review.task.locationName);
      const correctedText = String(request.body.correctedText || request.body.description || "").trim();
      const existingPayload = review.correctedPayload || {};
      const routingProfile = buildTaskRoutingProfile({
        type: review.task.type,
        severity: request.body.severity || review.task.severity,
        description: correctedText || request.body.description || review.task.description,
        locationName: request.body.locationName || review.task.locationName,
        requiredSkills: review.task.requiredSkills,
        complementarySkills: review.task.complementarySkills,
        preferredLanguages: review.task.preferredLanguages,
        preferredCommunicationStyles: review.task.preferredCommunicationStyles,
        contextTags: review.task.contextTags,
        minimumMedicalTraining: review.task.minimumMedicalTraining,
        category: review.task.category,
        timeWindows: review.task.timeWindows
      });
      await review.task.update({
        title: request.body.title || review.task.title,
        description: correctedText || request.body.description || review.task.description,
        severity: normalizeSeverity(request.body.severity || review.task.severity),
        locationName: request.body.locationName || review.task.locationName,
        status: TASK_STATUS.OPEN,
        category: routingProfile.category,
        requiredSkills: routingProfile.requiredSkills,
        complementarySkills: routingProfile.complementarySkills,
        preferredLanguages: routingProfile.preferredLanguages,
        preferredCommunicationStyles: routingProfile.preferredCommunicationStyles,
        contextTags: routingProfile.contextTags,
        minimumMedicalTraining: routingProfile.minimumMedicalTraining,
        timeWindows: routingProfile.timeWindows,
        location: pointFromCoordinates(location.lat, location.lng),
        rejectedAt: null,
        updatedAt: new Date()
      });

      await review.update({
        status: "approved",
        correctedPayload: {
          ...existingPayload,
          title: request.body.title || review.task.title,
          description: correctedText || request.body.description || review.task.description,
          correctedText: correctedText || review.task.description,
          severity: normalizeSeverity(request.body.severity || review.task.severity),
          locationName: request.body.locationName || review.task.locationName,
          trainingStatus: "approved_for_feedback",
          reviewedAt: new Date().toISOString()
        }
      });

      response.json({ ok: true });
    } catch (error) {
      next(error);
    }
  });

  app.put("/api/needs/:id/reject", requireAuth, requireRole(["admin"]), async (request, response, next) => {
    try {
      const review = await Review.findByPk(request.params.id, {
        include: [{ model: Task, as: "task" }]
      });

      if (!review || !review.task) {
        response.status(404).json({ error: "Review item not found." });
        return;
      }

      if (review.status !== "pending") {
        response.status(400).json({ error: "This review item has already been processed." });
        return;
      }

      const rejectedAt = new Date();
      const existingPayload = review.correctedPayload || {};

      await review.task.update({
        status: TASK_STATUS.REJECTED,
        rejectedAt,
        updatedAt: rejectedAt
      });

      await review.update({
        status: "rejected",
        correctedPayload: {
          ...existingPayload,
          trainingStatus: "rejected_for_feedback",
          rejectedAt: rejectedAt.toISOString()
        }
      });

      response.json({ ok: true, rejectedAt: rejectedAt.toISOString() });
    } catch (error) {
      next(error);
    }
  });

  app.get("/api/coordinators/vetting-queue", requireAuth, requireRole(["admin", "ngo"]), async (request, response, next) => {
    try {
      const tasks = await Task.findAll({
        where: { status: TASK_STATUS.PENDING_VETTING },
        include: [{ model: User, as: "ngo" }],
        order: [sequelize.literal('"Task"."updated_at" DESC')]
      });

      response.json({
        items: tasks.map((task) => ({
          id: task.id,
          title: task.title,
          description: task.description,
          severity: task.severity,
          locationName: task.locationName,
          peopleServed: task.peopleServed,
          type: task.type,
          reporter: task.ngo?.name || "Unknown",
          createdAt: readTimestamp(task, "createdAt")
        }))
      });
    } catch (error) {
      next(error);
    }
  });

  app.post("/api/tasks/:id/vet", requireAuth, requireRole(["admin", "ngo"]), async (request, response, next) => {
    try {
      const task = await Task.findByPk(request.params.id);
      if (!task) {
        response.status(404).json({ error: "Task not found." });
        return;
      }

      if (task.status !== TASK_STATUS.PENDING_VETTING) {
        response.status(400).json({ error: "This task is not awaiting vetting." });
        return;
      }

      const approved = request.body.approved !== false;
      await task.update({
        status: approved ? TASK_STATUS.OPEN : TASK_STATUS.REJECTED,
        rejectedAt: approved ? null : new Date(),
        updatedAt: new Date()
      });

      response.json({
        task: { id: task.id, title: task.title, status: task.status },
        message: approved ? "Task approved and now visible to volunteers." : "Task rejected."
      });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerAdministrationRoutes;
