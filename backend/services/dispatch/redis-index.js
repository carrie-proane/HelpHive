const { createClient } = require("redis");
const {
  DISPATCH_USE_REDIS,
  REDIS_URL,
  DISPATCH_REDIS_CONNECT_TIMEOUT_MS,
  DISPATCH_VOLUNTEER_HASH_KEY,
  DISPATCH_GEO_VOLUNTEERS_KEY,
  DISPATCH_TASK_HASH_KEY,
  DISPATCH_GEO_TASKS_KEY
} = require("../../config/dispatch");
const { Volunteer, Task } = require("../../database").models;
const { buildLiveTaskWhere } = require("../../domain/task-rules");
const TASK_STATUS = require("../../domain/task-status");
const { pointToCoordinates } = require("../../lib/coordinates");

function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

let redisClient = null;

let redisReady = false;

function isRedisUsable() {
  return Boolean(redisClient && redisReady);
}

async function connectRedis() {
  if (!DISPATCH_USE_REDIS || !REDIS_URL) {
    return false;
  }

  redisClient = createClient({ url: REDIS_URL });
  redisClient.on("error", (error) => {
    if (redisReady) {
      console.warn(`Redis dispatch index unavailable, using database fallback: ${error.message}`);
    }
    redisReady = false;
  });
  redisClient.on("ready", () => {
    redisReady = true;
  });
  redisClient.on("end", () => {
    redisReady = false;
  });

  try {
    await Promise.race([
      redisClient.connect(),
      delay(DISPATCH_REDIS_CONNECT_TIMEOUT_MS).then(() => {
        throw new Error(`Redis connection timed out after ${DISPATCH_REDIS_CONNECT_TIMEOUT_MS}ms`);
      })
    ]);
    redisReady = true;
    console.log(`Redis dispatch index ready: ${REDIS_URL}`);
    return true;
  } catch (error) {
    redisReady = false;
    try {
      await redisClient.disconnect();
    } catch (disconnectError) {
      // Ignore cleanup errors when Redis was never fully connected.
    }
    redisClient = null;
    console.warn(`Redis dispatch index unavailable, using database fallback: ${error.message}`);
    return false;
  }
}

async function runRedisCommand(command) {
  if (!isRedisUsable()) {
    return null;
  }

  try {
    return await redisClient.sendCommand(command.map((value) => String(value)));
  } catch (error) {
    redisReady = false;
    console.warn(`Redis command failed, using database fallback: ${error.message}`);
    return null;
  }
}

async function geoAddToRedis(key, id, coords) {
  if (!Number.isFinite(coords.lat) || !Number.isFinite(coords.lng)) {
    return false;
  }
  const result = await runRedisCommand(["GEOADD", key, coords.lng, coords.lat, id]);
  return result !== null;
}

async function geoRemoveFromRedis(key, id) {
  await runRedisCommand(["ZREM", key, id]);
}

async function queryRedisGeoRadius(key, coords, radiusMeters, count = 50) {
  if (!Number.isFinite(coords.lat) || !Number.isFinite(coords.lng)) {
    return null;
  }

  const result = await runRedisCommand([
    "GEORADIUS",
    key,
    coords.lng,
    coords.lat,
    radiusMeters,
    "m",
    "WITHDIST",
    "COUNT",
    count,
    "ASC"
  ]);

  if (!Array.isArray(result)) {
    return null;
  }

  return result
    .map((entry) => {
      if (Array.isArray(entry)) {
        return { id: String(entry[0]), distanceMeters: Number(entry[1]) };
      }
      return { id: String(entry), distanceMeters: null };
    })
    .filter((entry) => entry.id);
}

async function indexVolunteerInRedis(volunteer, options = {}) {
  if (!volunteer?.id || !isRedisUsable()) {
    return;
  }

  const coords = options.coords || pointToCoordinates(volunteer.location);
  const isAvailable = options.isAvailable ?? volunteer.isAvailable;
  const payload = {
    id: volunteer.id,
    userId: volunteer.userId,
    isAvailable,
    skills: volunteer.skills || [],
    technicalSkills: volunteer.technicalSkills || [],
    languages: volunteer.languages || [],
    updatedAt: new Date().toISOString()
  };

  try {
    await redisClient.hSet(DISPATCH_VOLUNTEER_HASH_KEY, String(volunteer.id), JSON.stringify(payload));
  } catch (error) {
    redisReady = false;
    console.warn(`Redis volunteer hash update failed: ${error.message}`);
    return;
  }
  if (isAvailable) {
    await geoAddToRedis(DISPATCH_GEO_VOLUNTEERS_KEY, volunteer.id, coords);
  } else {
    await geoRemoveFromRedis(DISPATCH_GEO_VOLUNTEERS_KEY, volunteer.id);
  }
}

async function indexTaskInRedis(task, options = {}) {
  if (!task?.id || !isRedisUsable()) {
    return;
  }

  const coords = options.coords || pointToCoordinates(task.location);
  const isDispatchable =
    options.active ?? (task.status === TASK_STATUS.OPEN && !task.isAssigned && !task.completedAt);
  const payload = {
    id: task.id,
    type: task.type,
    severity: task.severity,
    requiredSkills: task.requiredSkills || [],
    preferredLanguages: task.preferredLanguages || [],
    isDispatchable,
    updatedAt: new Date().toISOString()
  };

  try {
    await redisClient.hSet(DISPATCH_TASK_HASH_KEY, String(task.id), JSON.stringify(payload));
  } catch (error) {
    redisReady = false;
    console.warn(`Redis task hash update failed: ${error.message}`);
    return;
  }
  if (isDispatchable) {
    await geoAddToRedis(DISPATCH_GEO_TASKS_KEY, task.id, coords);
  } else {
    await geoRemoveFromRedis(DISPATCH_GEO_TASKS_KEY, task.id);
  }
}

async function rebuildRedisDispatchIndex() {
  if (!isRedisUsable()) {
    return;
  }

  try {
    await Promise.all([
      redisClient.del(DISPATCH_GEO_VOLUNTEERS_KEY),
      redisClient.del(DISPATCH_GEO_TASKS_KEY),
      redisClient.del(DISPATCH_VOLUNTEER_HASH_KEY),
      redisClient.del(DISPATCH_TASK_HASH_KEY)
    ]);
  } catch (error) {
    redisReady = false;
    console.warn(`Redis dispatch index rebuild failed: ${error.message}`);
    return;
  }

  const [volunteers, tasks] = await Promise.all([
    Volunteer.findAll({ where: { isAvailable: true } }),
    Task.findAll({ where: buildLiveTaskWhere({ isAssigned: false }) })
  ]);

  for (const volunteer of volunteers) {
    await indexVolunteerInRedis(volunteer);
  }
  for (const task of tasks) {
    await indexTaskInRedis(task);
  }
}

function isRedisReady() {
  return redisReady;
}

module.exports = {
  connectRedis,
  indexTaskInRedis,
  indexVolunteerInRedis,
  isRedisReady,
  queryRedisGeoRadius,
  rebuildRedisDispatchIndex
};
