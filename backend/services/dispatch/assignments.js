const { Op } = require("sequelize");
const { DispatchOutcome, Assignment } = require("../../database").models;
const { sequelize } = require("../../database");
const { urgencyToScore } = require("../../domain/matching");
const { preferredLanguagesForTask } = require("../../domain/need-classification");
const TASK_STATUS = require("../../domain/task-status");
const { pointToCoordinates } = require("../../lib/coordinates");
const { createId, normalizeArray } = require("../../lib/values");
const { sendVolunteerNotification } = require("./notifications");
const { rankCandidatesForTask } = require("./ranking");
const { indexTaskInRedis, indexVolunteerInRedis } = require("./redis-index");
const { setSpatialMembership } = require("./spatial-index");

async function recordDispatchOutcome({
  task,
  volunteer = null,
  assignment = null,
  outcome,
  notes = "",
  correction = {}
}) {
  const normalizedOutcome = String(outcome || "").trim().toLowerCase();
  const allowed = new Set(["completed", "cancelled", "canceled", "false", "declined", "accepted"]);
  if (!allowed.has(normalizedOutcome)) {
    const error = new Error("Dispatch outcome must be completed, cancelled, false, declined, or accepted.");
    error.statusCode = 400;
    throw error;
  }

  const storedOutcome = normalizedOutcome === "canceled" ? "cancelled" : normalizedOutcome;
  const outcomeRecord = await DispatchOutcome.create({
    id: createId("dispatch_outcome"),
    taskId: task.id,
    volunteerId: volunteer?.id || assignment?.volunteerId || null,
    assignmentId: assignment?.id || null,
    outcome: storedOutcome,
    notes: String(notes || "").trim(),
    correction: correction && typeof correction === "object" ? correction : {}
  });

  if (storedOutcome === "completed" && volunteer?.userId) {
    await sequelize.query(
      `
        UPDATE users
        SET reports_total = reports_total + 1,
            reports_confirmed = reports_confirmed + 1,
            trust_score = (reports_confirmed + 2)::float / (reports_total + 3)
        WHERE id = $1
      `,
      { bind: [volunteer.userId] }
    );
  }

  if (storedOutcome === "false" && task.ngoId) {
    await sequelize.query(
      `
        UPDATE users
        SET reports_total = reports_total + 1,
            trust_score = (reports_confirmed + 1)::float / (reports_total + 3)
        WHERE id = $1
      `,
      { bind: [task.ngoId] }
    );
  }

  return outcomeRecord;
}

async function assignTaskToVolunteer({ task, rankedCandidate, mode = "auto_assign", transaction = null }) {
  const volunteer = rankedCandidate.volunteer;
  const [assignment] = await Assignment.findOrCreate({
    where: { taskId: task.id, volunteerId: volunteer.id },
    defaults: {
      id: createId("assignment"),
      taskId: task.id,
      volunteerId: volunteer.id,
      assignedAt: new Date(),
      status: mode === "volunteer_choice" ? "active" : "pending",
      matchScore: rankedCandidate.score
    },
    transaction
  });

  await assignment.update(
    {
      status: mode === "volunteer_choice" ? "active" : "pending",
      matchScore: rankedCandidate.score,
      assignedAt: new Date()
    },
    { transaction }
  );

  await task.update(
    {
      isAssigned: true,
      status: mode === "volunteer_choice" ? TASK_STATUS.OPEN : TASK_STATUS.AUTO_ACCEPTED,
      updatedAt: new Date()
    },
    { transaction }
  );

  await volunteer.update({ isAvailable: false }, { transaction });

  const taskCoords = pointToCoordinates(task.location);
  setSpatialMembership({ kind: "task", id: task.id, latitude: taskCoords.lat, longitude: taskCoords.lng, active: false });
  const volunteerCoords = pointToCoordinates(volunteer.location);
  if (Number.isFinite(volunteerCoords.lat) && Number.isFinite(volunteerCoords.lng)) {
    setSpatialMembership({
      kind: "volunteer",
      id: volunteer.id,
      latitude: volunteerCoords.lat,
      longitude: volunteerCoords.lng,
      active: false
    });
  }
  await Promise.all([
    indexTaskInRedis(task, { coords: taskCoords, active: false }),
    indexVolunteerInRedis(volunteer, { coords: volunteerCoords, isAvailable: false })
  ]);

  const notification = sendVolunteerNotification(volunteer.id, {
    type: "task_assigned",
    mode,
    task: {
      id: task.id,
      title: task.title,
      description: task.description,
      requiredSkills: task.requiredSkills || [],
      requiredLanguages: normalizeArray(task.preferredLanguages).length
        ? task.preferredLanguages
        : preferredLanguagesForTask(task),
      urgencyScore: urgencyToScore(task),
      location: taskCoords
    },
    score: Number(rankedCandidate.score.toFixed(3)),
    routeTimeSeconds: rankedCandidate.routeTimeSeconds,
    routeDistanceMeters: rankedCandidate.routeDistanceMeters,
    routeProvider: rankedCandidate.routeProvider
  });

  return { assignment, notification };
}

async function dispatchTask(task, options = {}) {
  const excludedVolunteerIds = new Set(options.excludeVolunteerIds || []);
  const declinedRows = await Assignment.findAll({
    where: {
      taskId: task.id,
      status: { [Op.in]: ["cancelled", "declined"] }
    }
  });
  declinedRows.forEach((assignment) => excludedVolunteerIds.add(assignment.volunteerId));

  const ranked = await rankCandidatesForTask(task, {
    radiusMeters: options.radiusMeters,
    excludeVolunteerIds: [...excludedVolunteerIds]
  });

  if (!ranked.length) {
    return {
      assigned: false,
      candidates: [],
      reason: "No available volunteers were found inside the dispatch radius."
    };
  }

  const best = ranked[0];
  const assignmentResult = await assignTaskToVolunteer({
    task,
    rankedCandidate: best,
    mode: options.mode || "auto_assign"
  });

  return {
    assigned: true,
    volunteerId: best.volunteer.id,
    volunteerUserId: best.volunteer.userId,
    score: Number(best.score.toFixed(3)),
    ranking: ranked.map((candidate) => ({
      volunteerId: candidate.volunteer.id,
      volunteerUserId: candidate.volunteer.userId,
      score: Number(candidate.score.toFixed(3)),
      skillMatchLevel: Number(candidate.skillMatchLevel.toFixed(3)),
      languageMatchLevel: Number(candidate.languageMatchLevel.toFixed(3)),
      reliabilityScore: Number(candidate.reliabilityScore.toFixed(3)),
      routeTimeSeconds: Math.round(candidate.routeTimeSeconds),
      routeDistanceMeters:
        candidate.routeDistanceMeters === null ? null : Math.round(candidate.routeDistanceMeters),
      routeProvider: candidate.routeProvider
    })),
    notification: assignmentResult.notification
  };
}

module.exports = {
  assignTaskToVolunteer,
  dispatchTask,
  recordDispatchOutcome
};
