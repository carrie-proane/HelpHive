const { Op } = require("sequelize");
const { DISPATCH_DEFAULT_RADIUS_METERS } = require("../../config/dispatch");
const { Volunteer, User, Task, Assignment } = require("../../database").models;
const { sequelize } = require("../../database");
const {
  scoreSkillMatch,
  scoreLanguageMatch,
  urgencyToScore,
  dispatchScore,
  computeMatchScore
} = require("../../domain/matching");
const { preferredLanguagesForTask, requiresBuddy } = require("../../domain/need-classification");
const { buildLiveTaskWhere } = require("../../domain/task-rules");
const TASK_STATUS = require("../../domain/task-status");
const { requireAuth, requireRole } = require("../auth");
const { pointToCoordinates, haversineKm, assertValidCoordinates } = require("../../lib/coordinates");
const { normalizeArray, createId } = require("../../lib/values");
const { ensureVolunteerProfileForUser } = require("../../services/accounts");
const {
  dispatchTask,
  assignTaskToVolunteer,
  recordDispatchOutcome
} = require("../../services/dispatch/assignments");
const {
  volunteerNotificationStreams,
  volunteerNotificationBacklog,
  sendVolunteerNotification
} = require("../../services/dispatch/notifications");
const { findOpenTasksNear, computeRouteEstimate } = require("../../services/dispatch/ranking");
const { indexTaskInRedis, indexVolunteerInRedis } = require("../../services/dispatch/redis-index");
const { serializeSpatialIndex, setSpatialMembership } = require("../../services/dispatch/spatial-index");
const { updateVolunteerLocationStatus } = require("../../services/dispatch/work-queue");
const { buildTaskPayload } = require("../../services/tasks");

function registerDispatchRoutes(app) {
  app.get(["/api/dispatch/spatial-index", "/dispatch/spatial-index"], requireAuth, requireRole(["admin"]), async (request, response) => {
    response.json(serializeSpatialIndex());
  });

  app.get(
    ["/api/volunteers/:id/notifications", "/volunteers/:id/notifications"],
    requireAuth,
    requireRole(["volunteer", "admin"]),
    async (request, response, next) => {
      try {
        const volunteer = await Volunteer.findOne({
          where: {
            [Op.or]: [{ id: request.params.id }, { userId: request.params.id }]
          }
        });

        if (!volunteer) {
          response.status(404).json({ error: "Volunteer not found." });
          return;
        }

        if (request.user.role !== "admin" && volunteer.userId !== request.user.id) {
          response.status(403).json({ error: "You cannot subscribe to this volunteer stream." });
          return;
        }

        response.setHeader("Content-Type", "text/event-stream");
        response.setHeader("Cache-Control", "no-cache");
        response.setHeader("Connection", "keep-alive");
        response.flushHeaders?.();

        const key = String(volunteer.id);
        const streams = volunteerNotificationStreams.get(key) || new Set();
        streams.add(response);
        volunteerNotificationStreams.set(key, streams);

        response.write(`event: ready\n`);
        response.write(`data: ${JSON.stringify({ volunteerId: volunteer.id })}\n\n`);
        for (const event of volunteerNotificationBacklog.get(key) || []) {
          response.write(`event: dispatch\n`);
          response.write(`data: ${JSON.stringify(event)}\n\n`);
        }

        request.on("close", () => {
          const activeStreams = volunteerNotificationStreams.get(key);
          if (!activeStreams) {
            return;
          }
          activeStreams.delete(response);
          if (activeStreams.size === 0) {
            volunteerNotificationStreams.delete(key);
          }
        });
      } catch (error) {
        next(error);
      }
    }
  );

  app.post(
    ["/api/volunteers/:id/location", "/volunteers/:id/location"],
    requireAuth,
    requireRole(["volunteer", "admin"]),
    async (request, response, next) => {
      try {
        const volunteer = await Volunteer.findOne({
          include: [{ model: User, as: "user" }],
          where: {
            [Op.or]: [{ id: request.params.id }, { userId: request.params.id }]
          }
        });

        if (!volunteer) {
          response.status(404).json({ error: "Volunteer not found." });
          return;
        }

        if (request.user.role !== "admin" && volunteer.userId !== request.user.id) {
          response.status(403).json({ error: "You cannot update this volunteer location." });
          return;
        }

        const result = await updateVolunteerLocationStatus(volunteer, request.body);

        let rematch = null;
        if (result.volunteer.status === "available" && request.body.autoDispatch === true) {
          const nearbyTasks = await Task.findAll({
            where: buildLiveTaskWhere({ isAssigned: false }),
            limit: 5,
            order: [["updatedAt", "DESC"]]
          });
          const dispatched = [];
          for (const task of nearbyTasks) {
            const taskCoords = pointToCoordinates(task.location);
            const coords = result.volunteer.location;
            const distanceKm = haversineKm(coords.lat, coords.lng, taskCoords.lat, taskCoords.lng);
            if (distanceKm !== null && distanceKm * 1000 <= DISPATCH_DEFAULT_RADIUS_METERS) {
              dispatched.push({ taskId: task.id, result: await dispatchTask(task) });
            }
          }
          rematch = dispatched;
        }

        response.json({
          ...result,
          rematch
        });
      } catch (error) {
        next(error);
      }
    }
  );

  app.get(["/api/tasks/nearby", "/tasks/nearby"], requireAuth, requireRole(["volunteer", "admin"]), async (request, response, next) => {
    try {
      const volunteer =
        request.user.role === "admin" && request.query.volunteerId
          ? await Volunteer.findOne({
            where: {
              [Op.or]: [{ id: request.query.volunteerId }, { userId: request.query.volunteerId }]
            },
            include: [{ model: User, as: "user" }]
          })
          : await ensureVolunteerProfileForUser(request.user.id);

      if (!volunteer) {
        response.status(404).json({ error: "Volunteer not found." });
        return;
      }

      const volunteerCoords = pointToCoordinates(volunteer.location);
      assertValidCoordinates(volunteerCoords.lat, volunteerCoords.lng, "volunteer.location");
      const radiusMeters = Number(request.query.radiusMeters || request.query.radius_meters || DISPATCH_DEFAULT_RADIUS_METERS);
      const sort = String(request.query.sort || "distance").toLowerCase();
      const tasks = await findOpenTasksNear(volunteerCoords, radiusMeters);

      const visibleTasks = [];
      for (const task of tasks) {
        const skillMatchLevel = scoreSkillMatch(task.requiredSkills, volunteer);
        const languageMatchLevel = scoreLanguageMatch(
          normalizeArray(task.preferredLanguages).length ? task.preferredLanguages : preferredLanguagesForTask(task),
          volunteer
        );
        if (skillMatchLevel <= 0 && languageMatchLevel <= 0) {
          continue;
        }

        const taskCoords = pointToCoordinates(task.location);
        const route = await computeRouteEstimate(taskCoords, volunteerCoords);
        visibleTasks.push({
          task,
          skillMatchLevel,
          languageMatchLevel,
          route,
          distanceMeters: route.distanceMeters,
          urgencyScore: urgencyToScore(task)
        });
      }

      visibleTasks.sort((left, right) => {
        if (sort === "urgency") {
          const urgencyDelta = right.urgencyScore - left.urgencyScore;
          if (urgencyDelta !== 0) {
            return urgencyDelta;
          }
        }
        return Number(left.distanceMeters || Infinity) - Number(right.distanceMeters || Infinity);
      });

      response.json({
        tasks: await Promise.all(
          visibleTasks.map(async (entry) => ({
            ...(await buildTaskPayload(entry.task, request.user)),
            match: {
              skillMatchLevel: Number(entry.skillMatchLevel.toFixed(3)),
              languageMatchLevel: Number(entry.languageMatchLevel.toFixed(3)),
              routeTimeSeconds:
                entry.route.durationSeconds === null ? null : Math.round(entry.route.durationSeconds),
              routeDistanceMeters:
                entry.route.distanceMeters === null ? null : Math.round(entry.route.distanceMeters),
              routeProvider: entry.route.provider
            }
          }))
        )
      });
    } catch (error) {
      next(error);
    }
  });

  app.post(["/api/tasks/:id/accept", "/tasks/:id/accept"], requireAuth, requireRole(["volunteer", "admin"]), async (request, response, next) => {
    try {
      const task = await Task.findByPk(request.params.id);
      if (!task) {
        response.status(404).json({ error: "Task not found." });
        return;
      }

      const volunteer =
        request.user.role === "admin" && request.body.volunteerId
          ? await Volunteer.findOne({ where: { [Op.or]: [{ id: request.body.volunteerId }, { userId: request.body.volunteerId }] } })
          : await ensureVolunteerProfileForUser(request.user.id);

      if (!volunteer) {
        response.status(404).json({ error: "Volunteer not found." });
        return;
      }

      let assignment = await Assignment.findOne({ where: { taskId: task.id, volunteerId: volunteer.id } });
      if (!assignment) {
        const taskCoords = pointToCoordinates(task.location);
        const volunteerCoords = pointToCoordinates(volunteer.location);
        const route = await computeRouteEstimate(taskCoords, volunteerCoords);
        const score = dispatchScore({ task, volunteer, route });
        const assigned = await assignTaskToVolunteer({
          task,
          rankedCandidate: { volunteer, ...score },
          mode: "volunteer_choice"
        });
        assignment = assigned.assignment;
      } else {
        await assignment.update({
          status: "active",
          assignedAt: new Date()
        });
        await Promise.all([
          task.update({ isAssigned: true, status: TASK_STATUS.OPEN, updatedAt: new Date() }),
          volunteer.update({ isAvailable: false })
        ]);
      }

      const taskCoords = pointToCoordinates(task.location);
      setSpatialMembership({ kind: "task", id: task.id, latitude: taskCoords.lat, longitude: taskCoords.lng, active: false });
      setSpatialMembership({ kind: "volunteer", id: volunteer.id, latitude: pointToCoordinates(volunteer.location).lat, longitude: pointToCoordinates(volunteer.location).lng, active: false });
      await recordDispatchOutcome({ task, volunteer, assignment, outcome: "accepted" });
      sendVolunteerNotification(volunteer.id, { type: "task_acceptance_recorded", taskId: task.id, assignmentId: assignment.id });

      response.json({
        task: await buildTaskPayload(await Task.findByPk(task.id), request.user),
        assignment: {
          id: assignment.id,
          taskId: assignment.taskId,
          volunteerId: assignment.volunteerId,
          status: "active"
        }
      });
    } catch (error) {
      next(error);
    }
  });

  app.post(["/api/tasks/:id/decline", "/tasks/:id/decline"], requireAuth, requireRole(["volunteer", "admin"]), async (request, response, next) => {
    try {
      const task = await Task.findByPk(request.params.id);
      if (!task) {
        response.status(404).json({ error: "Task not found." });
        return;
      }

      const volunteer =
        request.user.role === "admin" && request.body.volunteerId
          ? await Volunteer.findOne({ where: { [Op.or]: [{ id: request.body.volunteerId }, { userId: request.body.volunteerId }] } })
          : await ensureVolunteerProfileForUser(request.user.id);

      if (!volunteer) {
        response.status(404).json({ error: "Volunteer not found." });
        return;
      }

      const assignment = await Assignment.findOne({ where: { taskId: task.id, volunteerId: volunteer.id } });
      if (assignment) {
        await assignment.update({ status: "declined" });
        await recordDispatchOutcome({
          task,
          volunteer,
          assignment,
          outcome: "declined",
          notes: request.body.notes
        });
      }

      const remaining = await Assignment.count({
        where: {
          taskId: task.id,
          status: { [Op.in]: ["pending", "active"] }
        }
      });

      if (!remaining) {
        const coords = pointToCoordinates(task.location);
        await task.update({ isAssigned: false, status: TASK_STATUS.OPEN, updatedAt: new Date() });
        setSpatialMembership({ kind: "task", id: task.id, latitude: coords.lat, longitude: coords.lng, active: true });
      }

      sendVolunteerNotification(volunteer.id, { type: "task_decline_recorded", taskId: task.id });
      const rematch = await dispatchTask(task, { excludeVolunteerIds: [volunteer.id] });

      response.json({
        declined: true,
        taskId: task.id,
        volunteerId: volunteer.id,
        rematch
      });
    } catch (error) {
      next(error);
    }
  });

  app.post("/api/dispatch/outcomes", requireAuth, async (request, response, next) => {
    try {
      const task = await Task.findByPk(request.body.taskId || request.body.task_id);
      if (!task) {
        response.status(404).json({ error: "Task not found." });
        return;
      }

      const volunteer = request.body.volunteerId || request.body.volunteer_id
        ? await Volunteer.findOne({
          where: {
            [Op.or]: [
              { id: request.body.volunteerId || request.body.volunteer_id },
              { userId: request.body.volunteerId || request.body.volunteer_id }
            ]
          }
        })
        : await Volunteer.findOne({ where: { userId: request.user.id } });
      const assignment = request.body.assignmentId || request.body.assignment_id
        ? await Assignment.findByPk(request.body.assignmentId || request.body.assignment_id)
        : volunteer
          ? await Assignment.findOne({ where: { taskId: task.id, volunteerId: volunteer.id } })
          : null;
      const isAssignedVolunteer = Boolean(volunteer && assignment && volunteer.userId === request.user.id);
      const canRecord =
        request.user.role === "admin" ||
        request.user.role === "ngo" ||
        isAssignedVolunteer;

      if (!canRecord) {
        response.status(403).json({ error: "You cannot record this dispatch outcome." });
        return;
      }

      const outcome = String(request.body.outcome || "").trim().toLowerCase();
      const outcomeRecord = await recordDispatchOutcome({
        task,
        volunteer,
        assignment,
        outcome,
        notes: request.body.notes,
        correction: request.body.correction
      });

      if (["cancelled", "canceled", "false"].includes(outcome)) {
        await task.update({
          status: outcome === "false" ? TASK_STATUS.REJECTED : TASK_STATUS.OPEN,
          isAssigned: false,
          rejectedAt: outcome === "false" ? new Date() : task.rejectedAt,
          updatedAt: new Date()
        });
        if (assignment) {
          await assignment.update({ status: "cancelled" });
        }
        const taskCoords = pointToCoordinates(task.location);
        const shouldRemainDispatchable = outcome !== "false";
        setSpatialMembership({
          kind: "task",
          id: task.id,
          latitude: taskCoords.lat,
          longitude: taskCoords.lng,
          active: shouldRemainDispatchable
        });
        await indexTaskInRedis(task, { coords: taskCoords, active: shouldRemainDispatchable });
      }

      if (volunteer && ["cancelled", "canceled", "false", "completed"].includes(outcome)) {
        await volunteer.update({ isAvailable: true });
        await indexVolunteerInRedis(volunteer, { isAvailable: true });
      }

      response.status(201).json({
        outcome: {
          id: outcomeRecord.id,
          taskId: outcomeRecord.taskId,
          volunteerId: outcomeRecord.volunteerId,
          assignmentId: outcomeRecord.assignmentId,
          outcome: outcomeRecord.outcome
        }
      });
    } catch (error) {
      next(error);
    }
  });

  app.post("/api/match", requireAuth, requireRole(["admin"]), async (request, response, next) => {
    try {
      const tasks = await Task.findAll({
        where: buildLiveTaskWhere({
          isAssigned: false
        }),
        order: [sequelize.literal('"Task"."severity" ASC'), sequelize.literal('"Task"."updated_at" DESC')]
      });

      const volunteers = await Volunteer.findAll({
        include: [{ model: User, as: "user", where: { role: "volunteer" } }]
      });

      const activeAssignments = await Assignment.findAll({
        include: [{ model: Task, as: "task", where: buildLiveTaskWhere() }]
      });

      const unavailableVolunteerIds = new Set(activeAssignments.map((assignment) => assignment.volunteerId));
      const availableVolunteers = volunteers.filter((volunteer) => !unavailableVolunteerIds.has(volunteer.id));
      const volunteerPool = new Map(availableVolunteers.map((volunteer) => [volunteer.id, volunteer]));
      const pairings = [];

      const tasksByPriority = [...tasks].sort((left, right) => {
        const severityOrder = { critical: 0, urgent: 1, stable: 2 };
        return severityOrder[left.severity] - severityOrder[right.severity];
      });

      for (const task of tasksByPriority) {
        const targetCount = requiresBuddy(task) ? 2 : 1;
        const selected = [];

        for (let index = 0; index < targetCount; index += 1) {
          const ranked = [...volunteerPool.values()]
            .filter((volunteer) => !selected.some((entry) => entry.volunteer.id === volunteer.id))
            .map((volunteer) => ({
              volunteer,
              score: computeMatchScore(
                task,
                volunteer,
                selected.map((entry) => entry.volunteer)
              )
            }))
            .sort((left, right) => right.score.score - left.score.score);

          const nextVolunteer = ranked.find((entry) => entry.score.score > -6);
          if (!nextVolunteer) {
            break;
          }
          selected.push(nextVolunteer);
        }

        const assignedUsers = [];
        for (const entry of selected) {
          await Assignment.create({
            id: createId("assignment"),
            taskId: task.id,
            volunteerId: entry.volunteer.id,
            assignedAt: new Date()
          });
          volunteerPool.delete(entry.volunteer.id);
          assignedUsers.push(entry.volunteer.user.name);
        }

        if (assignedUsers.length) {
          await task.update({
            isAssigned: true,
            updatedAt: new Date()
          });
        }

        pairings.push({
          task: task.title,
          taskId: task.id,
          taskTitle: task.title,
          category: task.category,
          locationName: task.locationName,
          requiredSkills: task.requiredSkills || [],
          complementarySkills: task.complementarySkills || [],
          contextTags: task.contextTags || [],
          requiresBuddy: requiresBuddy(task),
          preferredLanguages: normalizeArray(task.preferredLanguages).length
            ? task.preferredLanguages
            : preferredLanguagesForTask(task),
          safetyMode: requiresBuddy(task) ? "buddy_required" : "solo_allowed",
          volunteers: selected.map((entry) => ({
            id: entry.volunteer.user.id,
            name: entry.volunteer.user.name,
            score: Number(entry.score.score.toFixed(2)),
            reasons: entry.score.reasons,
            verificationReady: entry.score.verification.ready,
            missingChecks: entry.score.verification.missing,
            distanceKm:
              entry.score.distanceKm === null ? null : Number(entry.score.distanceKm.toFixed(2))
          })),
          warnings:
            selected.length < targetCount
              ? [`Only ${selected.length} of ${targetCount} recommended responders could be assigned.`]
              : []
        });
      }

      response.json({ matches: pairings });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerDispatchRoutes;
