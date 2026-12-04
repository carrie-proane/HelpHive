const { Op } = require("sequelize");
const {
  DISPATCH_AVERAGE_SPEED_KMPH,
  DISPATCH_ROUTE_TIMEOUT_MS,
  DISPATCH_REMOTE_ROUTING,
  ROUTING_ENGINE_URL,
  ROUTING_ENGINE,
  ROUTING_ENGINE_API_KEY,
  DISPATCH_DEFAULT_RADIUS_METERS,
  DISPATCH_GEO_VOLUNTEERS_KEY,
  DISPATCH_GEO_TASKS_KEY,
  DISPATCH_MAX_ROUTE_CANDIDATES
} = require("../../config/dispatch");
const { Volunteer, User, Task } = require("../../database").models;
const { usePostGIS: USE_POSTGIS, sequelize } = require("../../database");
const { dispatchScore, scoreSkillMatch, scoreLanguageMatch } = require("../../domain/matching");
const { preferredLanguagesForTask } = require("../../domain/need-classification");
const { buildLiveTaskWhere } = require("../../domain/task-rules");
const TASK_STATUS = require("../../domain/task-status");
const { haversineKm, assertValidCoordinates, pointToCoordinates } = require("../../lib/coordinates");
const { normalizeArray } = require("../../lib/values");
const { queryRedisGeoRadius } = require("./redis-index");

function routingFallback(taskCoords, volunteerCoords) {
  const distanceKm = haversineKm(taskCoords.lat, taskCoords.lng, volunteerCoords.lat, volunteerCoords.lng);
  const durationMinutes =
    distanceKm === null
      ? null
      : Math.max(1, (distanceKm / Math.max(DISPATCH_AVERAGE_SPEED_KMPH, 1)) * 60);

  return {
    distanceMeters: distanceKm === null ? null : distanceKm * 1000,
    durationSeconds: durationMinutes === null ? null : durationMinutes * 60,
    provider: "haversine_fallback"
  };
}

async function fetchWithTimeout(url, options = {}, timeoutMs = DISPATCH_ROUTE_TIMEOUT_MS) {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), timeoutMs);
  try {
    return await fetch(url, { ...options, signal: controller.signal });
  } finally {
    clearTimeout(timeout);
  }
}

async function computeRouteEstimate(taskCoords, volunteerCoords, options = {}) {
  if (!options.allowRemote || !DISPATCH_REMOTE_ROUTING || !ROUTING_ENGINE_URL) {
    return routingFallback(taskCoords, volunteerCoords);
  }

  try {
    if (ROUTING_ENGINE === "graphhopper") {
      const url = new URL(`${ROUTING_ENGINE_URL}/route`);
      url.searchParams.append("point", `${volunteerCoords.lat},${volunteerCoords.lng}`);
      url.searchParams.append("point", `${taskCoords.lat},${taskCoords.lng}`);
      url.searchParams.set("profile", "car");
      url.searchParams.set("locale", "en");
      url.searchParams.set("calc_points", "false");
      if (ROUTING_ENGINE_API_KEY) {
        url.searchParams.set("key", ROUTING_ENGINE_API_KEY);
      }

      const response = await fetchWithTimeout(url);
      if (!response.ok) {
        throw new Error(`GraphHopper responded ${response.status}`);
      }
      const payload = await response.json();
      const pathResult = payload.paths?.[0];
      return {
        distanceMeters: Number.isFinite(Number(pathResult?.distance)) ? Number(pathResult.distance) : null,
        durationSeconds: Number.isFinite(Number(pathResult?.time)) ? Number(pathResult.time) / 1000 : null,
        provider: "graphhopper"
      };
    }

    const url = `${ROUTING_ENGINE_URL}/route/v1/driving/${volunteerCoords.lng},${volunteerCoords.lat};${taskCoords.lng},${taskCoords.lat}?overview=false`;
    const response = await fetchWithTimeout(url);
    if (!response.ok) {
      throw new Error(`OSRM responded ${response.status}`);
    }
    const payload = await response.json();
    const route = payload.routes?.[0];
    return {
      distanceMeters: Number.isFinite(Number(route?.distance)) ? Number(route.distance) : null,
      durationSeconds: Number.isFinite(Number(route?.duration)) ? Number(route.duration) : null,
      provider: "osrm"
    };
  } catch (error) {
    console.warn(`Routing engine unavailable, using fallback ETA: ${error.message}`);
    return routingFallback(taskCoords, volunteerCoords);
  }
}

async function findAvailableVolunteersNear(location, radiusMeters = DISPATCH_DEFAULT_RADIUS_METERS, excludeVolunteerIds = []) {
  const coords = assertValidCoordinates(location.lat, location.lng);
  const excluded = new Set(excludeVolunteerIds.map(String));

  const redisMatches = await queryRedisGeoRadius(DISPATCH_GEO_VOLUNTEERS_KEY, coords, radiusMeters, 50);
  if (redisMatches) {
    const ids = redisMatches.map((row) => row.id).filter((id) => !excluded.has(String(id)));
    if (!ids.length) {
      return [];
    }

    const volunteers = await Volunteer.findAll({
      where: { id: { [Op.in]: ids }, isAvailable: true },
      include: [{ model: User, as: "user", where: { role: "volunteer" } }]
    });
    const byId = new Map(volunteers.map((volunteer) => [String(volunteer.id), volunteer]));
    return ids.map((id) => byId.get(String(id))).filter(Boolean);
  }

  if (!USE_POSTGIS) {
    const volunteers = await Volunteer.findAll({
      where: { isAvailable: true },
      include: [{ model: User, as: "user", where: { role: "volunteer" } }]
    });
    return volunteers
      .filter((volunteer) => !excluded.has(String(volunteer.id)))
      .filter((volunteer) => {
        const volunteerCoords = pointToCoordinates(volunteer.location);
        const distanceKm = haversineKm(coords.lat, coords.lng, volunteerCoords.lat, volunteerCoords.lng);
        return distanceKm !== null && distanceKm * 1000 <= radiusMeters;
      });
  }

  const [rows] = await sequelize.query(
    `
      SELECT v.id
      FROM volunteers v
      JOIN users u ON u.id = v.user_id
      WHERE u.role = 'volunteer'
        AND v.is_available = TRUE
        AND v.location IS NOT NULL
        AND ST_DWithin(
          v.location,
          ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography,
          $3
        )
      ORDER BY v.location <-> ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography
      LIMIT 50
    `,
    { bind: [coords.lng, coords.lat, radiusMeters] }
  );

  const ids = rows.map((row) => row.id).filter((id) => !excluded.has(String(id)));
  if (!ids.length) {
    return [];
  }

  return Volunteer.findAll({
    where: { id: { [Op.in]: ids } },
    include: [{ model: User, as: "user", where: { role: "volunteer" } }]
  });
}

async function findOpenTasksNear(location, radiusMeters = DISPATCH_DEFAULT_RADIUS_METERS) {
  const coords = assertValidCoordinates(location.lat, location.lng);
  const redisMatches = await queryRedisGeoRadius(DISPATCH_GEO_TASKS_KEY, coords, radiusMeters, 100);

  if (redisMatches) {
    const ids = redisMatches.map((row) => row.id);
    if (!ids.length) {
      return [];
    }
    const tasks = await Task.findAll({
      where: {
        id: { [Op.in]: ids },
        ...buildLiveTaskWhere({ isAssigned: false })
      },
      include: [{ model: User, as: "ngo" }]
    });
    const byId = new Map(tasks.map((task) => [String(task.id), task]));
    return ids.map((id) => byId.get(String(id))).filter(Boolean);
  }

  if (USE_POSTGIS) {
    const [rows] = await sequelize.query(
      `
        SELECT id
        FROM tasks
        WHERE status = $1
          AND completed_at IS NULL
          AND is_assigned = FALSE
          AND location IS NOT NULL
          AND ST_DWithin(
            location,
            ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography,
            $4
          )
        ORDER BY location <-> ST_SetSRID(ST_MakePoint($2, $3), 4326)::geography
        LIMIT 100
      `,
      { bind: [TASK_STATUS.OPEN, coords.lng, coords.lat, radiusMeters] }
    );
    return rows.length
      ? Task.findAll({
        where: { id: { [Op.in]: rows.map((row) => row.id) } },
        include: [{ model: User, as: "ngo" }]
      })
      : [];
  }

  const tasks = await Task.findAll({
    where: buildLiveTaskWhere({ isAssigned: false }),
    include: [{ model: User, as: "ngo" }]
  });
  return tasks.filter((task) => {
    const taskCoords = pointToCoordinates(task.location);
    const distanceKm = haversineKm(coords.lat, coords.lng, taskCoords.lat, taskCoords.lng);
    return distanceKm !== null && distanceKm * 1000 <= radiusMeters;
  });
}

async function rankCandidatesForTask(task, options = {}) {
  const taskCoords = pointToCoordinates(task.location);
  const radiusMeters = Number(options.radiusMeters || DISPATCH_DEFAULT_RADIUS_METERS);
  const excludedVolunteerIds = options.excludeVolunteerIds || [];
  const candidates = await findAvailableVolunteersNear(taskCoords, radiusMeters, excludedVolunteerIds);
  const fallbackRanked = candidates.map((volunteer) => {
    const volunteerCoords = pointToCoordinates(volunteer.location);
    const route = routingFallback(taskCoords, volunteerCoords);
    const details = dispatchScore({ task, volunteer, route });
    return { volunteer, volunteerCoords, ...details };
  }).sort((left, right) => right.score - left.score);

  if (!DISPATCH_REMOTE_ROUTING || !ROUTING_ENGINE_URL) {
    return fallbackRanked;
  }

  const refined = await Promise.all(
    fallbackRanked.slice(0, DISPATCH_MAX_ROUTE_CANDIDATES).map(async (candidate) => {
      const route = await computeRouteEstimate(taskCoords, candidate.volunteerCoords, {
        allowRemote: true
      });
      const details = dispatchScore({ task, volunteer: candidate.volunteer, route });
      return { volunteer: candidate.volunteer, volunteerCoords: candidate.volunteerCoords, ...details };
    })
  );

  return [
    ...refined,
    ...fallbackRanked.slice(DISPATCH_MAX_ROUTE_CANDIDATES)
  ].sort((left, right) => right.score - left.score);
}

async function rankTasksForVolunteer(volunteer, options = {}) {
  const volunteerCoords = pointToCoordinates(volunteer.location);
  const radiusMeters = Number(options.radiusMeters || DISPATCH_DEFAULT_RADIUS_METERS);
  const tasks = await findOpenTasksNear(volunteerCoords, radiusMeters);
  const fallbackRanked = tasks.map((task) => {
    const skillMatchLevel = scoreSkillMatch(task.requiredSkills, volunteer);
    const languageMatchLevel = scoreLanguageMatch(
      normalizeArray(task.preferredLanguages).length ? task.preferredLanguages : preferredLanguagesForTask(task),
      volunteer
    );
    if (options.requireFilter !== false && skillMatchLevel <= 0 && languageMatchLevel <= 0) {
      return null;
    }

    const taskCoords = pointToCoordinates(task.location);
    const route = routingFallback(taskCoords, volunteerCoords);
    const details = dispatchScore({ task, volunteer, route });
    return { task, taskCoords, ...details };
  }).filter(Boolean).sort((left, right) => right.score - left.score);

  if (!DISPATCH_REMOTE_ROUTING || !ROUTING_ENGINE_URL) {
    return fallbackRanked;
  }

  const refined = await Promise.all(
    fallbackRanked.slice(0, DISPATCH_MAX_ROUTE_CANDIDATES).map(async (candidate) => {
      const route = await computeRouteEstimate(candidate.taskCoords, volunteerCoords, {
        allowRemote: true
      });
      const details = dispatchScore({ task: candidate.task, volunteer, route });
      return { task: candidate.task, taskCoords: candidate.taskCoords, ...details };
    })
  );

  return [
    ...refined,
    ...fallbackRanked.slice(DISPATCH_MAX_ROUTE_CANDIDATES)
  ].sort((left, right) => right.score - left.score);
}

module.exports = {
  computeRouteEstimate,
  findOpenTasksNear,
  rankCandidatesForTask,
  rankTasksForVolunteer
};
