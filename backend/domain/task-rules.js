const TASK_STATUS = require("./task-status");

function normalizeTaskStatus(value, fallback = TASK_STATUS.OPEN) {
  const candidate = String(value || "")
    .trim()
    .toLowerCase()
    .replace(/\s+/g, "_");
  return Object.values(TASK_STATUS).includes(candidate) ? candidate : fallback;
}

function buildLiveTaskWhere(additionalWhere = {}) {
  return {
    status: TASK_STATUS.OPEN,
    completedAt: null,
    ...additionalWhere
  };
}

function isHighImpactTask({ severity, peopleServed, description }) {
  if (severity === "critical") return true;
  if (Number(peopleServed || 0) >= 50) return true;
  if (String(description || "").toLowerCase().includes("large aid request")) return true;
  return false;
}

module.exports = {
  buildLiveTaskWhere,
  isHighImpactTask,
  normalizeTaskStatus
};
