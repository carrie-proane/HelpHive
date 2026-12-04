const { Volunteer, User, Task, SOSAlert, Review } = require("../database").models;
const { sequelize } = require("../database");
const { inferPeopleMention, summarizeEvidenceKeywords } = require("../domain/need-classification");
const { buildLiveTaskWhere } = require("../domain/task-rules");
const TASK_STATUS = require("../domain/task-status");
const { pointToCoordinates } = require("../lib/coordinates");
const { hoursSince, readTimestamp, formatTimeAgo } = require("../lib/dates");
const { uniqueValues, titleCase } = require("../lib/values");
const { loadOpenTasksWithRelations, buildTaskPayload } = require("./tasks");

const SILENT_NEED_DECAY_LAMBDA = Number(process.env.SILENT_NEED_DECAY_LAMBDA || 0.08);

const SILENT_NEED_LOOKBACK_DAYS = Number(process.env.SILENT_NEED_LOOKBACK_DAYS || 5);

function severityWeight(severity = "") {
  if (severity === "critical") {
    return 2.4;
  }
  if (severity === "urgent") {
    return 1.5;
  }
  return 1;
}

function computeTimeDecayWeight(value) {
  return Math.exp(-1 * SILENT_NEED_DECAY_LAMBDA * hoursSince(value));
}

async function buildOverview() {
  const tasks = await loadOpenTasksWithRelations();
  const uniqueLocations = new Set(tasks.map((task) => task.locationName));
  const matchedCount = tasks.filter((task) => (task.assignments || []).length > 0).length;
  const activeVolunteers = await Volunteer.count({
    include: [
      {
        model: User,
        as: "user",
        where: { role: "volunteer" }
      }
    ]
  });
  const responseMinutes =
    tasks.reduce((total, task) => {
      const started = readTimestamp(task, "createdAt", "updatedAt");
      const updated = readTimestamp(task, "updatedAt", "createdAt") || started;
      if (!started || !updated) {
        return total + 10;
      }
      return total + Math.max((updated.getTime() - started.getTime()) / 60000, 10);
    }, 0) / Math.max(tasks.length, 1);

  return {
    wardsLive: uniqueLocations.size || 1,
    openNeeds: tasks.length,
    criticalClusters: (await buildAlerts()).filter((alert) => alert.severity === "critical").length,
    responseCycle: `${Math.round(responseMinutes)} min`,
    volunteerReadiness: `${Math.round((matchedCount / Math.max(tasks.length, 1)) * 100)}%`,
    activeVolunteers
  };
}

function buildSilentNeedAlertsFromTasks(tasks = []) {
  const groups = new Map();

  tasks.forEach((task) => {
    const updatedAt = readTimestamp(task, "updatedAt", "createdAt");
    if (!updatedAt || hoursSince(updatedAt) > SILENT_NEED_LOOKBACK_DAYS * 24) {
      return;
    }

    const key = `${task.type}::${String(task.locationName || "pune").toLowerCase()}`;
    const bucket = groups.get(key) || [];
    bucket.push(task);
    groups.set(key, bucket);
  });

  return [...groups.values()]
    .map((group) => {
      const sample = group[0];
      const coords = pointToCoordinates(sample.location);
      const weightedCount = group.reduce((sum, task) => {
        const updatedAt = readTimestamp(task, "updatedAt", "createdAt");
        return sum + severityWeight(task.severity) * computeTimeDecayWeight(updatedAt);
      }, 0);
      const peopleMentioned = group.reduce((sum, task) => {
        const detected = inferPeopleMention(task.description || "");
        return sum + (detected || 0);
      }, 0);
      const evidenceKeywords = uniqueValues(
        group.flatMap((task) => summarizeEvidenceKeywords(task.description || "", task.type))
      ).slice(0, 5);
      const criticalMentions = group.filter((task) => task.severity === "critical").length;
      const evidence = uniqueValues([
        `${group.length} reports within roughly 3 km over the last ${SILENT_NEED_LOOKBACK_DAYS} days`,
        peopleMentioned
          ? `${peopleMentioned} people or households explicitly referenced in these reports`
          : "",
        evidenceKeywords.length ? `Repeated keywords: ${evidenceKeywords.join(", ")}` : "",
        criticalMentions ? `${criticalMentions} of these reports were marked critical` : ""
      ]).slice(0, 4);
      const meetsThreshold = weightedCount >= 2.3 || criticalMentions > 0;

      if (!meetsThreshold) {
        return null;
      }

      return {
        id: `alert-${sample.type}-${sample.locationName}`.replace(/\s+/g, "-").toLowerCase(),
        type: sample.type,
        severity: weightedCount >= 4.2 || criticalMentions > 0 ? "critical" : "urgent",
        title: `${titleCase(sample.type)} pressure rising in ${sample.locationName}`,
        locationName: sample.locationName,
        latitude: coords.lat,
        longitude: coords.lng,
        evidenceCount: group.length,
        weightedCount: Number(weightedCount.toFixed(2)),
        explanation: evidence[0] || `${titleCase(sample.type)} reports are clustering in ${sample.locationName}.`,
        evidence
      };
    })
    .filter(Boolean)
    .sort((left, right) => right.weightedCount - left.weightedCount)
    .slice(0, 8);
}

async function buildAlerts() {
  const tasks = await Task.findAll({
    where: buildLiveTaskWhere(),
    order: sequelize.literal('"Task"."updated_at" DESC')
  });

  return buildSilentNeedAlertsFromTasks(tasks);
}

async function buildAdminSummary() {
  const overview = await buildOverview();
  const alerts = await buildAlerts();
  const openTasks = await loadOpenTasksWithRelations();
  const activeSosAlerts = await SOSAlert.findAll({ where: { status: "active" }, order: [["created_at", "DESC"]] });
  const vettingCount = await Task.count({ where: { status: TASK_STATUS.PENDING_VETTING } });

  return {
    metrics: [
      { label: "Open needs", value: overview.openNeeds },
      { label: "Review queue", value: (await Review.count({ where: { status: "pending" } })).toString() },
      { label: "Alerts raised", value: alerts.length.toString() },
      { label: "Volunteer coverage", value: overview.volunteerReadiness },
      { label: "Active SOS", value: activeSosAlerts.length.toString() },
      { label: "Pending vetting", value: vettingCount.toString() }
    ],
    alerts,
    sosAlerts: activeSosAlerts,
    vettingCount,
    openTasks: await Promise.all(openTasks.slice(0, 6).map((task) => buildTaskPayload(task)))
  };
}

async function buildIssuePayloads() {
  const tasks = await Task.findAll({
    where: buildLiveTaskWhere(),
    include: [{ model: User, as: "ngo" }],
    order: sequelize.literal('"Task"."updated_at" DESC')
  });

  return tasks.map((task) => {
    const coords = pointToCoordinates(task.location);
    const updatedAt = readTimestamp(task, "updatedAt", "createdAt");
    const heatWeight = Number(
      (severityWeight(task.severity) * computeTimeDecayWeight(updatedAt)).toFixed(2)
    );
    return {
      id: task.id,
      type: task.type,
      severity: task.severity,
      label: task.title,
      updated: formatTimeAgo(readTimestamp(task, "updatedAt", "createdAt")),
      updated_at: updatedAt,
      ngo: task.ngo?.name || "NGO Desk",
      locationName: task.locationName,
      coordinates: coords,
      lat: coords.lat,
      lng: coords.lng,
      heatWeight,
      evidenceKeywords: summarizeEvidenceKeywords(task.description || "", task.type),
      peopleMention: inferPeopleMention(task.description || "")
    };
  });
}

module.exports = {
  buildAdminSummary,
  buildAlerts,
  buildIssuePayloads,
  buildOverview
};
