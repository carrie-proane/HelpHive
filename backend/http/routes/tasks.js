const { Sequelize, Op } = require("sequelize");
const { DISPATCH_H3_RESOLUTION } = require("../../config/dispatch");
const { Volunteer, User, Task, Assignment, TaskFeedback } = require("../../database").models;
const { sequelize } = require("../../database");
const { computeMatchScore } = require("../../domain/matching");
const { inferPeopleServed } = require("../../domain/need-classification");
const TASK_STATUS = require("../../domain/task-status");
const { requireAuth, requireRole } = require("../auth");
const { pointToCoordinates } = require("../../lib/coordinates");
const { createId, uniqueValues } = require("../../lib/values");
const { awardPointsAndBadges, ensureVolunteerProfileForUser } = require("../../services/accounts");
const { dispatchTask, recordDispatchOutcome } = require("../../services/dispatch/assignments");
const { indexTaskInRedis, indexVolunteerInRedis } = require("../../services/dispatch/redis-index");
const { setSpatialMembership } = require("../../services/dispatch/spatial-index");
const {
  loadOpenTasksWithRelations,
  buildTaskPayload,
  createOrConfirmVerifiedTask,
  createDispatchTaskFromRequest,
  insertTaskConfirmation,
  refreshVerificationStatus
} = require("../../services/tasks");
const { updateTrustScore } = require("../../services/trustService");

function registerTaskRoutes(app) {
  app.get("/api/tasks", requireAuth, async (request, response, next) => {
    try {
      const tasks = await loadOpenTasksWithRelations();
      const cachedVolunteerProfiles = await Volunteer.findAll({
        include: [{ model: User, as: "user" }],
        where: {},
        order: [["id", "ASC"]]
      });
      const payloads = await Promise.all(tasks.map((task) => buildTaskPayload(task, request.user, { cachedVolunteerProfiles })));
      const rankedTasks =
        request.user.role === "volunteer"
          ? [...payloads].sort((left, right) => {
            const scoreDelta =
              Number(right.currentUserMatch?.score || -999) - Number(left.currentUserMatch?.score || -999);
            if (scoreDelta !== 0) {
              return scoreDelta;
            }
            const severityOrder = { critical: 0, urgent: 1, stable: 2 };
            return (severityOrder[left.severity] || 3) - (severityOrder[right.severity] || 3);
          })
          : payloads;
      response.json({
        tasks: rankedTasks
      });
    } catch (error) {
      next(error);
    }
  });

  app.post(["/api/tasks", "/tasks"], requireAuth, async (request, response, next) => {
    try {
      const hasVerificationFields = [
        "gps_lat",
        "gps_lng",
        "device_timestamp",
        "media_url"
      ].some((field) => request.body[field] !== undefined);
      const hasDispatchLocation = Boolean(
        request.body.location ||
        request.body.latitude !== undefined ||
        request.body.lat !== undefined
      );

      if (hasVerificationFields || !hasDispatchLocation) {
        const task = await createOrConfirmVerifiedTask(request.body, request.user);
        const taskCoords = pointToCoordinates(task.location);
        if (Number.isFinite(taskCoords.lat) && Number.isFinite(taskCoords.lng)) {
          setSpatialMembership({
            kind: "task",
            id: task.id,
            latitude: taskCoords.lat,
            longitude: taskCoords.lng,
            active: task.status === TASK_STATUS.OPEN && !task.isAssigned
          });
        }
        await indexTaskInRedis(task);
        const dispatch =
          task.status === TASK_STATUS.OPEN && !task.isAssigned
            ? await dispatchTask(task, { mode: "auto_assign" })
            : null;
        response.status(201).json({ task: await buildTaskPayload(task, request.user), dispatch });
        return;
      }

      const { task, cell } = await createDispatchTaskFromRequest(request.body, request.user);
      const dispatch = await dispatchTask(task, {
        mode: String(request.body.assignmentMode || request.body.mode || "auto_assign") === "volunteer_choice"
          ? "volunteer_choice"
          : "auto_assign",
        radiusMeters: request.body.radiusMeters || request.body.radius_meters
      });
      await indexTaskInRedis(task, { active: !dispatch?.assigned });
      response.status(201).json({
        task: await buildTaskPayload(task, request.user),
        dispatch,
        spatial: { grid: "h3", cell, resolution: DISPATCH_H3_RESOLUTION }
      });
    } catch (error) {
      next(error);
    }
  });

  app.post(["/api/tasks/:id/confirm", "/tasks/:id/confirm"], requireAuth, async (request, response, next) => {
    try {
      const gpsLat =
        request.body.gps_lat === undefined || request.body.gps_lat === null
          ? null
          : Number(request.body.gps_lat);
      const gpsLng =
        request.body.gps_lng === undefined || request.body.gps_lng === null
          ? null
          : Number(request.body.gps_lng);

      if (
        (gpsLat !== null && !Number.isFinite(gpsLat)) ||
        (gpsLng !== null && !Number.isFinite(gpsLng)) ||
        (gpsLat !== null && (gpsLat < -90 || gpsLat > 90)) ||
        (gpsLng !== null && (gpsLng < -180 || gpsLng > 180))
      ) {
        response.status(400).json({ error: "gps_lat and gps_lng must be valid coordinates when provided." });
        return;
      }

      const task = await sequelize.transaction(async (transaction) => {
        await insertTaskConfirmation({
          taskId: request.params.id,
          reporterId: request.user.id,
          gpsLat,
          gpsLng,
          transaction,
          conflictIsError: true
        });
        const refreshedUser = await User.findByPk(request.user.id, { transaction });
        if (refreshedUser) {
          await awardPointsAndBadges(refreshedUser, 10, transaction);
        }
        return refreshVerificationStatus(request.params.id, request.user, transaction);
      });

      response.json({ task: await buildTaskPayload(task, request.user) });
    } catch (error) {
      next(error);
    }
  });

  app.patch(
    ["/api/tasks/:id/resolve", "/tasks/:id/resolve"],
    requireAuth,
    requireRole(["ngo", "admin"]),
    async (request, response, next) => {
      try {
        if (typeof request.body.valid !== "boolean") {
          response.status(400).json({ error: "valid must be a boolean." });
          return;
        }

        const result = await sequelize.transaction(async (transaction) => {
          const task = await Task.findByPk(request.params.id, {
            transaction,
            lock: transaction.LOCK.UPDATE
          });

          if (!task) {
            const error = new Error("Task not found.");
            error.statusCode = 404;
            throw error;
          }

          await task.update(
            {
              status: request.body.valid ? TASK_STATUS.CONFIRMED : TASK_STATUS.REJECTED,
              updatedAt: new Date()
            },
            { transaction }
          );

          const [reporters] = await sequelize.query(
            `
            SELECT DISTINCT reporter_id
            FROM (
              SELECT ngo_id AS reporter_id
              FROM tasks
              WHERE id = $1
              UNION
              SELECT reporter_id
              FROM task_confirmations
              WHERE task_id = $1
            ) reporters
            WHERE reporter_id IS NOT NULL
          `,
            {
              bind: [request.params.id],
              transaction
            }
          );

          for (const reporter of reporters) {
            await updateTrustScore(reporter.reporter_id, request.body.valid, {
              query(sql, params) {
                return sequelize.query(sql, {
                  bind: params,
                  transaction,
                  type: Sequelize.QueryTypes.SELECT
                }).then((rows) => ({ rows }));
              }
            });
          }

          return {
            task: await Task.findByPk(request.params.id, {
              include: [{ model: User, as: "ngo" }],
              transaction
            }),
            reporterCount: reporters.length
          };
        });

        response.json({
          task: await buildTaskPayload(result.task, request.user),
          reporterCount: result.reporterCount
        });
      } catch (error) {
        next(error);
      }
    }
  );

  app.post("/api/tasks/:id/volunteer", requireAuth, requireRole(["volunteer", "admin"]), async (request, response, next) => {
    try {
      const task = await Task.findByPk(request.params.id);
      if (!task) {
        response.status(404).json({ error: "Task not found." });
        return;
      }

      if (task.status !== TASK_STATUS.OPEN) {
        response.status(400).json({ error: "This task is not available for volunteering." });
        return;
      }

      if (task.completedAt) {
        response.status(400).json({ error: "This task is already completed." });
        return;
      }

      const volunteerProfile = await ensureVolunteerProfileForUser(request.user.id);
      const existingAssignment = await Assignment.findOne({
        where: {
          taskId: task.id,
          volunteerId: volunteerProfile.id
        }
      });

      if (!existingAssignment) {
        await Assignment.create({
          id: createId("assignment"),
          taskId: task.id,
          volunteerId: volunteerProfile.id,
          assignedAt: new Date(),
          status: "active",
          matchScore: computeMatchScore(task, volunteerProfile).score
        });
      } else {
        await existingAssignment.update({
          status: "active",
          assignedAt: new Date()
        });
      }

      await Promise.all([
        task.update({
          isAssigned: true,
          updatedAt: new Date()
        }),
        volunteerProfile.update({ isAvailable: false })
      ]);

      const taskCoords = pointToCoordinates(task.location);
      const volunteerCoords = pointToCoordinates(volunteerProfile.location);
      if (Number.isFinite(taskCoords.lat) && Number.isFinite(taskCoords.lng)) {
        setSpatialMembership({ kind: "task", id: task.id, latitude: taskCoords.lat, longitude: taskCoords.lng, active: false });
      }
      if (Number.isFinite(volunteerCoords.lat) && Number.isFinite(volunteerCoords.lng)) {
        setSpatialMembership({
          kind: "volunteer",
          id: volunteerProfile.id,
          latitude: volunteerCoords.lat,
          longitude: volunteerCoords.lng,
          active: false
        });
      }

      const refreshedTask = await Task.findByPk(task.id, {
        include: [
          { model: User, as: "ngo" },
          {
            model: Assignment,
            as: "assignments",
            include: [{ model: Volunteer, as: "volunteer", include: [{ model: User, as: "user" }] }]
          }
        ]
      });

      response.json({ task: await buildTaskPayload(refreshedTask, request.user) });
    } catch (error) {
      next(error);
    }
  });

  app.post("/api/tasks/:id/complete", requireAuth, async (request, response, next) => {
    try {
      const task = await Task.findByPk(request.params.id, {
        include: [{ model: Assignment, as: "assignments" }]
      });
      if (!task) {
        response.status(404).json({ error: "Task not found." });
        return;
      }

      const volunteerProfile = await Volunteer.findOne({ where: { userId: request.user.id } });
      const assignedVolunteerIds = new Set((task.assignments || []).map((assignment) => assignment.volunteerId));
      const canComplete =
        request.user.role === "admin" ||
        request.user.role === "ngo" ||
        (volunteerProfile && assignedVolunteerIds.has(volunteerProfile.id));

      if (!canComplete) {
        response.status(403).json({ error: "You cannot complete this task." });
        return;
      }

      await task.update({
        completedAt: new Date(),
        status: TASK_STATUS.COMPLETED,
        peopleServed: task.peopleServed || inferPeopleServed(task.type, task.severity),
        updatedAt: new Date()
      });
      await Promise.all(
        (task.assignments || [])
          .filter((assignment) => ["active", "pending"].includes(assignment.status))
          .map((assignment) => assignment.update({ status: "completed" }))
      );
      const assignedVolunteerIdsToRelease = uniqueValues(
        (task.assignments || []).map((assignment) => assignment.volunteerId)
      );
      if (assignedVolunteerIdsToRelease.length) {
        const volunteersToRelease = await Volunteer.findAll({
          where: { id: { [Op.in]: assignedVolunteerIdsToRelease } }
        });
        await Promise.all(
          volunteersToRelease.map(async (volunteer) => {
            await volunteer.update({ isAvailable: true });
            await indexVolunteerInRedis(volunteer, { isAvailable: true });
            const coords = pointToCoordinates(volunteer.location);
            if (Number.isFinite(coords.lat) && Number.isFinite(coords.lng)) {
              setSpatialMembership({
                kind: "volunteer",
                id: volunteer.id,
                latitude: coords.lat,
                longitude: coords.lng,
                active: true
              });
            }
          })
        );
      }
      if (volunteerProfile) {
        const assignment = (task.assignments || []).find(
          (entry) => entry.volunteerId === volunteerProfile.id
        );
        await recordDispatchOutcome({
          task,
          volunteer: volunteerProfile,
          assignment,
          outcome: "completed",
          notes: request.body.notes
        });
      }
      const taskCoords = pointToCoordinates(task.location);
      await indexTaskInRedis(task, { coords: taskCoords, active: false });
      if (Number.isFinite(taskCoords.lat) && Number.isFinite(taskCoords.lng)) {
        setSpatialMembership({
          kind: "task",
          id: task.id,
          latitude: taskCoords.lat,
          longitude: taskCoords.lng,
          active: false
        });
      }

      const refreshedTask = await Task.findByPk(task.id, {
        include: [
          { model: User, as: "ngo" },
          {
            model: Assignment,
            as: "assignments",
            include: [{ model: Volunteer, as: "volunteer", include: [{ model: User, as: "user" }] }]
          }
        ]
      });

      response.json({ task: await buildTaskPayload(refreshedTask, request.user) });
    } catch (error) {
      next(error);
    }
  });

  app.post("/api/tasks/:id/feedback", requireAuth, requireRole(["volunteer", "admin", "ngo"]), async (request, response, next) => {
    try {
      const task = await Task.findByPk(request.params.id, {
        include: [{ model: User, as: "ngo" }]
      });
      if (!task) {
        response.status(404).json({ error: "Task not found." });
        return;
      }

      const rating = Math.max(1, Math.min(5, Number(request.body.rating || 3)));
      const verified = request.body.verified !== false;
      const comments = String(request.body.comments || "").trim();

      const volunteer = await ensureVolunteerProfileForUser(request.user.id);
      if (!volunteer) {
        response.status(400).json({ error: "Volunteer profile not found." });
        return;
      }

      const feedback = await sequelize.transaction(async (transaction) => {
        const created = await TaskFeedback.create({
          id: createId("feedback"),
          taskId: task.id,
          volunteerId: volunteer.id,
          rating,
          verified,
          comments
        }, { transaction });

        // Mark task completed
        await task.update({
          status: TASK_STATUS.COMPLETED,
          completedAt: new Date()
        }, { transaction });

        // Update volunteer availability
        if (volunteer) {
          await volunteer.update({ isAvailable: true }, { transaction });
        }

        // Update trust scores for reporters
        const reporterUser = task.ngo;
        if (reporterUser) {
          const queryable = {
            query(sql, params) {
              return sequelize.query(sql, {
                bind: params,
                transaction,
                type: Sequelize.QueryTypes.SELECT
              }).then((rows) => ({ rows }));
            }
          };
          await updateTrustScore(reporterUser.id, verified, queryable);
        }

        // Award gamification points to the volunteer
        const refreshedUser = await User.findByPk(request.user.id, { transaction });
        if (refreshedUser) {
          await awardPointsAndBadges(refreshedUser, verified ? 50 : 10, transaction);
        }

        return created;
      });

      response.json({ feedback, message: "Thank you for your feedback." });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerTaskRoutes;
