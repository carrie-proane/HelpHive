const { DISPATCH_SELF_ASSIGN_LIMIT, DISPATCH_H3_RESOLUTION } = require("../../config/dispatch");
const { Task, Volunteer, User } = require("../../database").models;
const TASK_STATUS = require("../../domain/task-status");
const {
  pointToCoordinates,
  readLatLngFromBody,
  assertValidCoordinates,
  pointFromCoordinates
} = require("../../lib/coordinates");
const { createId } = require("../../lib/values");
const { assignTaskToVolunteer } = require("./assignments");
const { sendVolunteerNotification } = require("./notifications");
const { rankTasksForVolunteer, rankCandidatesForTask } = require("./ranking");
const { indexVolunteerInRedis, indexTaskInRedis } = require("./redis-index");
const { setSpatialMembership } = require("./spatial-index");
const { buildTaskPayload } = require("../tasks");

const volunteerDispatchModes = new Map();

const dispatchWorkQueue = [];

let dispatchWorkScheduled = false;

let dispatchWorkRunning = false;

function normalizeDispatchMode(value = "") {
  const candidate = String(value || "").trim().toLowerCase();
  if (["self_assign", "self-assign", "volunteer_choice", "manual"].includes(candidate)) {
    return "self_assign";
  }
  return "auto_assign";
}

function parseBooleanLike(value, fallback = false) {
  if (typeof value === "boolean") {
    return value;
  }
  const normalized = String(value ?? "").trim().toLowerCase();
  if (["true", "1", "yes", "available"].includes(normalized)) {
    return true;
  }
  if (["false", "0", "no", "busy", "offline"].includes(normalized)) {
    return false;
  }
  return fallback;
}

function enqueueDispatchWork(work) {
  dispatchWorkQueue.push({
    id: createId("dispatch_work"),
    createdAt: new Date().toISOString(),
    ...work
  });

  if (!dispatchWorkScheduled) {
    dispatchWorkScheduled = true;
    setImmediate(processDispatchWorkQueue);
  }
}

async function sendSelfAssignTaskList(volunteer, options = {}) {
  const ranked = await rankTasksForVolunteer(volunteer, {
    radiusMeters: options.radiusMeters,
    requireFilter: true
  });
  const entries = ranked.slice(0, DISPATCH_SELF_ASSIGN_LIMIT);

  sendVolunteerNotification(volunteer.id, {
    type: "task_list_update",
    mode: "self_assign",
    tasks: await Promise.all(
      entries.map(async (entry) => ({
        ...(await buildTaskPayload(entry.task, { role: "volunteer", volunteerProfile: volunteer })),
        match: {
          score: Number(entry.score.toFixed(3)),
          skillMatchLevel: Number(entry.skillMatchLevel.toFixed(3)),
          languageMatchLevel: Number(entry.languageMatchLevel.toFixed(3)),
          reliabilityScore: Number(entry.reliabilityScore.toFixed(3)),
          routeTimeSeconds:
            entry.routeTimeSeconds === null ? null : Math.round(entry.routeTimeSeconds),
          routeDistanceMeters:
            entry.routeDistanceMeters === null ? null : Math.round(entry.routeDistanceMeters),
          routeProvider: entry.routeProvider
        }
      }))
    )
  });

  return entries;
}

async function autoAssignBestTaskForVolunteer(volunteer, options = {}) {
  const ranked = await rankTasksForVolunteer(volunteer, {
    radiusMeters: options.radiusMeters,
    requireFilter: true
  });
  const best = ranked[0];
  if (!best) {
    sendVolunteerNotification(volunteer.id, {
      type: "dispatch_idle",
      reason: "No nearby matching open tasks were found."
    });
    return { assigned: false, reason: "No nearby matching open tasks were found." };
  }

  const result = await assignTaskToVolunteer({
    task: best.task,
    rankedCandidate: { volunteer, ...best },
    mode: "auto_assign"
  });
  await indexVolunteerInRedis(volunteer, { isAvailable: false });
  await indexTaskInRedis(best.task, { active: false });

  return {
    assigned: true,
    taskId: best.task.id,
    volunteerId: volunteer.id,
    assignmentId: result.assignment.id,
    score: Number(best.score.toFixed(3))
  };
}

async function processDispatchWorkQueue() {
  dispatchWorkScheduled = false;
  if (dispatchWorkRunning) {
    return;
  }

  dispatchWorkRunning = true;
  try {
    while (dispatchWorkQueue.length) {
      const work = dispatchWorkQueue.shift();
      try {
        if (work.kind === "new_task") {
          const task = await Task.findByPk(work.taskId);
          if (!task || task.status !== TASK_STATUS.OPEN || task.isAssigned || task.completedAt) {
            continue;
          }

          await indexTaskInRedis(task);
          const taskCoords = pointToCoordinates(task.location);
          const rankedVolunteers = await rankCandidatesForTask(task, {
            radiusMeters: work.radiusMeters
          });
          const selfAssignVolunteers = [];
          for (const candidate of rankedVolunteers) {
            const mode =
              work.mode === "self_assign"
                ? "self_assign"
                : volunteerDispatchModes.get(String(candidate.volunteer.id)) || "auto_assign";

            if (mode === "self_assign") {
              selfAssignVolunteers.push(candidate.volunteer);
              continue;
            }

            await assignTaskToVolunteer({
              task,
              rankedCandidate: candidate,
              mode: "auto_assign"
            });
            await indexTaskInRedis(task, { coords: taskCoords, active: false });
            break;
          }

          for (const volunteer of selfAssignVolunteers) {
            await sendSelfAssignTaskList(volunteer, { radiusMeters: work.radiusMeters });
          }
          continue;
        }

        if (work.kind === "volunteer_available") {
          const volunteer = await Volunteer.findByPk(work.volunteerId, {
            include: [{ model: User, as: "user", where: { role: "volunteer" } }]
          });
          if (!volunteer || !volunteer.isAvailable) {
            continue;
          }

          await indexVolunteerInRedis(volunteer);
          const mode = normalizeDispatchMode(work.mode || volunteerDispatchModes.get(String(volunteer.id)));
          if (mode === "self_assign") {
            await sendSelfAssignTaskList(volunteer, { radiusMeters: work.radiusMeters });
          } else {
            await autoAssignBestTaskForVolunteer(volunteer, { radiusMeters: work.radiusMeters });
          }
        }
      } catch (error) {
        console.warn(`Dispatch work item failed: ${error.message}`);
      }
    }
  } finally {
    dispatchWorkRunning = false;
    if (dispatchWorkQueue.length && !dispatchWorkScheduled) {
      dispatchWorkScheduled = true;
      setImmediate(processDispatchWorkQueue);
    }
  }
}

async function updateVolunteerLocationStatus(volunteer, body = {}) {
  const hasCoordinates =
    body.location ||
    body.latitude !== undefined ||
    body.lat !== undefined ||
    body.gps_lat !== undefined ||
    body.longitude !== undefined ||
    body.lng !== undefined ||
    body.gps_lng !== undefined;
  const existingCoords = pointToCoordinates(volunteer.location);
  const coords = hasCoordinates
    ? readLatLngFromBody(body)
    : assertValidCoordinates(existingCoords.lat, existingCoords.lng, "volunteer.location");
  const requestedStatus = String(body.status || "").trim().toLowerCase();
  const isAvailable =
    requestedStatus === "busy" || requestedStatus === "offline"
      ? false
      : requestedStatus === "available"
        ? true
        : body.isAvailable === undefined
          ? volunteer.isAvailable
          : parseBooleanLike(body.isAvailable, volunteer.isAvailable);
  const dispatchMode = normalizeDispatchMode(body.dispatchMode || body.assignmentMode || body.mode);

  await volunteer.update({
    location: pointFromCoordinates(coords.lat, coords.lng),
    isAvailable
  });
  volunteerDispatchModes.set(String(volunteer.id), dispatchMode);

  const cell = setSpatialMembership({
    kind: "volunteer",
    id: volunteer.id,
    latitude: coords.lat,
    longitude: coords.lng,
    active: isAvailable
  });
  await indexVolunteerInRedis(volunteer, { coords, isAvailable });

  if (isAvailable) {
    enqueueDispatchWork({
      kind: "volunteer_available",
      volunteerId: volunteer.id,
      mode: dispatchMode,
      radiusMeters: body.radiusMeters || body.radius_meters
    });
  }

  return {
    volunteer: {
      id: volunteer.id,
      userId: volunteer.userId,
      status: isAvailable ? "available" : "busy",
      dispatchMode,
      location: coords
    },
    spatial: { grid: "h3", cell, resolution: DISPATCH_H3_RESOLUTION }
  };
}

module.exports = {
  enqueueDispatchWork,
  normalizeDispatchMode,
  updateVolunteerLocationStatus
};
