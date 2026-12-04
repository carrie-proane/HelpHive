const crypto = require("crypto");
const { Task, User, Assignment, Volunteer } = require("../database").models;
const { usePostGIS: USE_POSTGIS, sequelize } = require("../database");
const { computeMatchScore } = require("../domain/matching");
const {
  buildTaskRoutingProfile,
  requiresBuddy,
  normalizeNeedType,
  normalizeSeverity,
  buildTaskTitle,
  inferPeopleServed
} = require("../domain/need-classification");
const { normalizeTaskStatus, isHighImpactTask, buildLiveTaskWhere } = require("../domain/task-rules");
const TASK_STATUS = require("../domain/task-status");
const {
  pointToCoordinates,
  haversineKm,
  pointFromCoordinates,
  readLatLngFromBody
} = require("../lib/coordinates");
const { createId, normalizeArray } = require("../lib/values");
const { serializeUser } = require("./accounts");
const { setSpatialMembership } = require("./dispatch/spatial-index");
const { evaluateTaskStatus } = require("./trustService");

async function buildTaskPayload(task, currentUser = null, options = {}) {
  const { cachedVolunteerProfiles = null } = options;
  const taskWithRelations =
    task.assignments && task.ngo
      ? task
      : await Task.findByPk(task.id, {
        include: [
          { model: User, as: "ngo" },
          {
            model: Assignment,
            as: "assignments",
            include: [
              {
                model: Volunteer,
                as: "volunteer",
                include: [{ model: User, as: "user" }]
              }
            ]
          }
        ]
      });

  const assignedVolunteerProfiles = (taskWithRelations.assignments || [])
    .map((assignment) => assignment.volunteer)
    .filter(Boolean);
  const routingProfile = buildTaskRoutingProfile({
    type: taskWithRelations.type,
    severity: taskWithRelations.severity,
    description: taskWithRelations.description,
    locationName: taskWithRelations.locationName,
    requiredSkills: taskWithRelations.requiredSkills,
    complementarySkills: taskWithRelations.complementarySkills,
    preferredLanguages: taskWithRelations.preferredLanguages,
    preferredCommunicationStyles: taskWithRelations.preferredCommunicationStyles,
    contextTags: taskWithRelations.contextTags,
    minimumMedicalTraining: taskWithRelations.minimumMedicalTraining,
    timeWindows: taskWithRelations.timeWindows,
    category: taskWithRelations.category
  });

  const assignedUsers = assignedVolunteerProfiles
    .filter((profile) => profile.user)
    .map((profile) =>
      serializeUser({
        ...profile.user.get({ plain: true }),
        volunteerProfile: profile.get({ plain: true })
      })
    );

  const assignedVolunteerIds = new Set((taskWithRelations.assignments || []).map((assignment) => assignment.volunteerId));
  const volunteerProfiles = cachedVolunteerProfiles || await Volunteer.findAll({
    include: [{ model: User, as: "user" }],
    where: {},
    order: [["id", "ASC"]]
  });

  const availableSuggestions = volunteerProfiles
    .filter((profile) => profile.user && profile.user.role === "volunteer")
    .filter((profile) => !assignedVolunteerIds.has(profile.id))
    .map((profile) => ({
      profile,
      score: computeMatchScore(taskWithRelations, profile, assignedVolunteerProfiles)
    }))
    .sort((left, right) => right.score.score - left.score.score)
    .slice(0, 2);

  const taskCoords = pointToCoordinates(taskWithRelations.location);
  const currentCoords = pointToCoordinates(currentUser?.volunteerProfile?.location);
  const distanceKm = currentUser
    ? haversineKm(taskCoords.lat, taskCoords.lng, currentCoords.lat, currentCoords.lng)
    : null;
  const currentUserMatch =
    currentUser?.volunteerProfile && currentUser.role === "volunteer"
      ? computeMatchScore(taskWithRelations, currentUser.volunteerProfile, assignedVolunteerProfiles)
      : null;

  return {
    id: taskWithRelations.id,
    title: taskWithRelations.title,
    type: taskWithRelations.type,
    severity: taskWithRelations.severity,
    category: routingProfile.category,
    locationName: taskWithRelations.locationName,
    latitude: taskCoords.lat,
    longitude: taskCoords.lng,
    status:
      taskWithRelations.status === TASK_STATUS.PENDING_REVIEW
        ? TASK_STATUS.PENDING_REVIEW
        : taskWithRelations.status === TASK_STATUS.REJECTED
          ? TASK_STATUS.REJECTED
          : [TASK_STATUS.PENDING, TASK_STATUS.CONFIRMED, TASK_STATUS.AUTO_ACCEPTED].includes(taskWithRelations.status)
            ? taskWithRelations.status
            : taskWithRelations.completedAt || taskWithRelations.status === TASK_STATUS.COMPLETED
              ? TASK_STATUS.COMPLETED
              : taskWithRelations.isAssigned
                ? "in_progress"
                : TASK_STATUS.OPEN,
    requiredSkills: routingProfile.requiredSkills,
    complementarySkills: routingProfile.complementarySkills,
    assignedUsers,
    assignedVolunteerIds: (taskWithRelations.assignments || []).map((assignment) => assignment.volunteerId),
    sponsorCompanyId: taskWithRelations.companyId || null,
    createdAt: taskWithRelations.createdAt,
    updatedAt: taskWithRelations.updatedAt,
    confirmationCount: taskWithRelations.confirmationCount,
    gpsLat: taskWithRelations.gpsLat,
    gpsLng: taskWithRelations.gpsLng,
    contentHash: taskWithRelations.contentHash || null,
    mediaUrl: taskWithRelations.mediaUrl || null,
    reportedAt: taskWithRelations.reportedAt || null,
    completedAt: taskWithRelations.completedAt,
    notes: taskWithRelations.description,
    ngo: taskWithRelations.ngo?.name || "NGO Desk",
    preferredLanguages: routingProfile.preferredLanguages,
    preferredCommunicationStyles: routingProfile.preferredCommunicationStyles,
    contextTags: routingProfile.contextTags,
    minimumMedicalTraining: routingProfile.minimumMedicalTraining,
    timeWindows: routingProfile.timeWindows,
    requiresBuddy: requiresBuddy(taskWithRelations),
    recommendedTeamSize: requiresBuddy(taskWithRelations) ? 2 : 1,
    buddySuggestions: availableSuggestions.map(({ profile }) =>
      serializeUser({ ...profile.user.get({ plain: true }), volunteerProfile: profile.get({ plain: true }) })
    ),
    buddyReasons: availableSuggestions.map(({ score }) => score.reasons).flat(),
    currentUserMatch: currentUserMatch
      ? {
        score: currentUserMatch.score,
        reasons: currentUserMatch.reasons,
        distanceKm:
          currentUserMatch.distanceKm === null
            ? null
            : Number(currentUserMatch.distanceKm.toFixed(1))
      }
      : null,
    distanceKm: distanceKm === null ? null : Number(distanceKm.toFixed(1))
  };
}

async function createTaskRecord({
  ngoUserId,
  companyId = null,
  source = "manual",
  status = TASK_STATUS.OPEN,
  description,
  extractedText = "",
  title,
  type,
  severity,
  locationName,
  latitude,
  longitude,
  requiredSkills = [],
  complementarySkills = [],
  preferredLanguages = [],
  preferredCommunicationStyles = [],
  contextTags = [],
  minimumMedicalTraining = "none",
  category = "",
  timeWindows = [],
  peopleServed = 0,
  gpsLat = null,
  gpsLng = null,
  reportedAt = null,
  mediaUrl = null,
  contentHash = null,
  confirmationCount = 1,
  transaction = null
}) {
  const routingProfile = buildTaskRoutingProfile({
    type,
    severity,
    description,
    locationName,
    requiredSkills,
    complementarySkills,
    preferredLanguages,
    preferredCommunicationStyles,
    contextTags,
    minimumMedicalTraining,
    category,
    timeWindows
  });

  return Task.create({
    id: createId("task"),
    ngoId: ngoUserId,
    companyId,
    title,
    type,
    severity,
    description,
    source,
    locationName,
    category: routingProfile.category,
    requiredSkills: routingProfile.requiredSkills,
    complementarySkills: routingProfile.complementarySkills,
    preferredLanguages: routingProfile.preferredLanguages,
    preferredCommunicationStyles: routingProfile.preferredCommunicationStyles,
    contextTags: routingProfile.contextTags,
    minimumMedicalTraining: routingProfile.minimumMedicalTraining,
    timeWindows: routingProfile.timeWindows,
    peopleServed,
    location: pointFromCoordinates(latitude, longitude),
    isAssigned: false,
    status: normalizeTaskStatus(
      isHighImpactTask({ severity, peopleServed, description }) && status === TASK_STATUS.OPEN
        ? TASK_STATUS.PENDING_VETTING
        : status,
      TASK_STATUS.OPEN
    ),
    rejectedAt: null,
    confirmationCount,
    gpsLat,
    gpsLng,
    reportedAt: reportedAt || new Date(),
    mediaUrl,
    contentHash
  }, { transaction });
}

async function createDispatchTaskFromRequest(body = {}, reporter) {
  const coords = readLatLngFromBody(body);
  const description = String(body.description || body.notes || "").trim();
  const type = normalizeNeedType(body.type || body.category || "", description);
  const severity = normalizeSeverity(body.severity || body.urgency);
  const locationName = String(body.locationName || body.location_name || "Pinned location").trim();
  const requiredSkills = normalizeArray(body.requiredSkills || body.required_skills);
  const requiredLanguages = normalizeArray(body.requiredLanguages || body.required_languages);
  const taskContext = buildTaskRoutingProfile({
    type,
    severity,
    description,
    locationName,
    requiredSkills,
    preferredLanguages: requiredLanguages,
    category: body.category
  });
  const ngoDesk =
    reporter.role === "ngo" || reporter.role === "admin"
      ? reporter
      : (await User.findOne({ where: { role: "ngo" }, order: [["name", "ASC"]] })) ||
      (await User.findOne({ where: { role: "admin" }, order: [["name", "ASC"]] })) ||
      reporter;

  const task = await createTaskRecord({
    ngoUserId: ngoDesk.id,
    source: String(body.source || "dispatch_api"),
    status: TASK_STATUS.OPEN,
    description: description || String(body.title || "Volunteer dispatch task").trim(),
    title: String(body.title || "").trim() || buildTaskTitle(type, locationName),
    type,
    severity,
    locationName,
    latitude: coords.lat,
    longitude: coords.lng,
    requiredSkills: taskContext.requiredSkills,
    complementarySkills: taskContext.complementarySkills,
    preferredLanguages: taskContext.preferredLanguages,
    preferredCommunicationStyles: taskContext.preferredCommunicationStyles,
    contextTags: taskContext.contextTags,
    minimumMedicalTraining: taskContext.minimumMedicalTraining,
    category: taskContext.category,
    timeWindows: taskContext.timeWindows,
    peopleServed: inferPeopleServed(type, severity),
    gpsLat: coords.lat,
    gpsLng: coords.lng,
    reportedAt: body.createdAt ? new Date(body.createdAt) : new Date(),
    confirmationCount: Number(body.confirmationCount || 1) || 1
  });
  const cell = setSpatialMembership({
    kind: "task",
    id: task.id,
    latitude: coords.lat,
    longitude: coords.lng,
    active: true
  });

  return { task, cell };
}

function validateVerificationBody(body = {}) {
  const gpsLat = Number(body.gps_lat);
  const gpsLng = Number(body.gps_lng);
  const deviceTimestamp = String(body.device_timestamp || "").trim();

  if (!Number.isFinite(gpsLat) || !Number.isFinite(gpsLng) || !deviceTimestamp) {
    return {
      error: "gps_lat, gps_lng, and device_timestamp are required.",
      gpsLat,
      gpsLng,
      deviceTimestamp
    };
  }

  if (gpsLat < -90 || gpsLat > 90 || gpsLng < -180 || gpsLng > 180) {
    return {
      error: "gps_lat and gps_lng must be valid coordinates.",
      gpsLat,
      gpsLng,
      deviceTimestamp
    };
  }

  return { gpsLat, gpsLng, deviceTimestamp };
}

function buildContentHash({ reporterId, gpsLat, gpsLng, deviceTimestamp, mediaUrl = "" }) {
  return crypto
    .createHash("sha256")
    .update(`${reporterId}${gpsLat}${gpsLng}${deviceTimestamp}${mediaUrl || ""}`)
    .digest("hex");
}

async function findNearbyTaskForVerification({ category, gpsLat, gpsLng, transaction }) {
  if (!USE_POSTGIS) {
    return null;
  }

  const [matches] = await sequelize.query(
    `
      SELECT id, ngo_id, confirmation_count, status
      FROM tasks
      WHERE category = $1
        AND status IN ($2, $3)
        AND reported_at >= NOW() - INTERVAL '2 hours'
        AND location IS NOT NULL
        AND ST_DWithin(
          location,
          ST_SetSRID(ST_MakePoint($4, $5), 4326)::geography,
          100
        )
      ORDER BY reported_at DESC
      LIMIT 1
      FOR UPDATE
    `,
    {
      bind: [category, TASK_STATUS.PENDING, TASK_STATUS.CONFIRMED, gpsLng, gpsLat],
      transaction
    }
  );

  return matches[0] || null;
}

async function refreshVerificationStatus(taskId, reporter, transaction) {
  const task = await Task.findByPk(taskId, {
    include: [{ model: User, as: "ngo" }],
    transaction
  });
  if (!task) {
    return null;
  }

  const reporterToUse = task.ngo ? task.ngo : reporter;
  const nextStatus = evaluateTaskStatus(task.get({ plain: true }), reporterToUse.get({ plain: true }));
  await task.update({ status: nextStatus, updatedAt: new Date() }, { transaction });
  return Task.findByPk(taskId, {
    include: [{ model: User, as: "ngo" }],
    transaction
  });
}

async function insertTaskConfirmation({
  taskId,
  reporterId,
  gpsLat,
  gpsLng,
  transaction,
  conflictIsError = false
}) {
  const task = await Task.findByPk(taskId, { transaction });
  if (!task) {
    const error = new Error("Task not found.");
    error.statusCode = 404;
    throw error;
  }

  if (task.ngoId === reporterId) {
    if (conflictIsError) {
      const error = new Error("You have already confirmed this task.");
      error.statusCode = 409;
      throw error;
    }
    return { inserted: false, task };
  }

  const [inserted] = await sequelize.query(
    `
      INSERT INTO task_confirmations (task_id, reporter_id, gps_lat, gps_lng, reported_at)
      VALUES ($1, $2, $3, $4, NOW())
      ON CONFLICT (task_id, reporter_id) DO NOTHING
      RETURNING id
    `,
    {
      bind: [taskId, reporterId, gpsLat, gpsLng],
      transaction
    }
  );

  if (!inserted.length) {
    if (conflictIsError) {
      const error = new Error("You have already confirmed this task.");
      error.statusCode = 409;
      throw error;
    }
    return { inserted: false, task };
  }

  await task.increment("confirmationCount", { by: 1, transaction });
  await task.reload({ transaction });
  return { inserted: true, task };
}

async function createOrConfirmVerifiedTask(body, reporter) {
  const validation = validateVerificationBody(body);
  if (validation.error) {
    const error = new Error(validation.error);
    error.statusCode = 400;
    throw error;
  }

  const description = String(body.description || body.notes || "").trim();
  const title = String(body.title || "").trim() || "Community need report";
  const type = normalizeNeedType(body.type || body.category || "", description);
  const severity = normalizeSeverity(body.severity);
  const locationName = String(body.location_name || body.locationName || "Pinned location").trim();
  const mediaUrl = body.media_url ? String(body.media_url).trim() : null;
  const routingProfile = buildTaskRoutingProfile({
    type,
    severity,
    description,
    locationName,
    requiredSkills: body.required_skills || body.requiredSkills,
    category: body.category
  });
  const contentHash = buildContentHash({
    reporterId: reporter.id,
    gpsLat: validation.gpsLat,
    gpsLng: validation.gpsLng,
    deviceTimestamp: validation.deviceTimestamp,
    mediaUrl
  });

  return sequelize.transaction(async (transaction) => {
    const matched = await findNearbyTaskForVerification({
      category: routingProfile.category,
      gpsLat: validation.gpsLat,
      gpsLng: validation.gpsLng,
      transaction
    });

    if (matched) {
      await insertTaskConfirmation({
        taskId: matched.id,
        reporterId: reporter.id,
        gpsLat: validation.gpsLat,
        gpsLng: validation.gpsLng,
        transaction
      });
      return refreshVerificationStatus(matched.id, reporter, transaction);
    }

    const task = await createTaskRecord({
      ngoUserId: reporter.id,
      source: "verified_report",
      status: TASK_STATUS.PENDING,
      description: description || title,
      title,
      type,
      severity,
      locationName,
      latitude: validation.gpsLat,
      longitude: validation.gpsLng,
      requiredSkills: body.required_skills || body.requiredSkills,
      category: routingProfile.category,
      gpsLat: validation.gpsLat,
      gpsLng: validation.gpsLng,
      mediaUrl,
      contentHash,
      confirmationCount: 1,
      transaction
    });

    return refreshVerificationStatus(task.id, reporter, transaction);
  });
}

async function loadOpenTasksWithRelations() {
  return Task.findAll({
    where: buildLiveTaskWhere(),
    include: [
      { model: User, as: "ngo" },
      {
        model: Assignment,
        as: "assignments",
        include: [
          {
            model: Volunteer,
            as: "volunteer",
            include: [{ model: User, as: "user" }]
          }
        ]
      }
    ],
    order: sequelize.literal('"Task"."updated_at" DESC')
  });
}

module.exports = {
  buildTaskPayload,
  createDispatchTaskFromRequest,
  createOrConfirmVerifiedTask,
  createTaskRecord,
  insertTaskConfirmation,
  loadOpenTasksWithRelations,
  refreshVerificationStatus
};
