function formatTimeAgo(isoValue) {
  const timestamp = new Date(isoValue);
  if (Number.isNaN(timestamp.getTime())) {
    return "Unknown";
  }

  return timestamp.toLocaleTimeString("en-IN", {
    hour: "numeric",
    minute: "2-digit"
  });
}

function readTimestamp(record, preferredKey, fallbackKey) {
  if (!record) {
    return null;
  }

  const directValue = record[preferredKey] || record[fallbackKey];
  if (directValue) {
    return directValue instanceof Date ? directValue : new Date(directValue);
  }

  if (typeof record.get === "function") {
    const value =
      record.get(preferredKey) ||
      record.get(fallbackKey) ||
      record.get(preferredKey === "updatedAt" ? "updated_at" : "created_at") ||
      null;
    return value ? (value instanceof Date ? value : new Date(value)) : null;
  }

  return null;
}

function hoursSince(value) {
  const timestamp = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(timestamp.getTime())) {
    return 999;
  }
  return Math.max((Date.now() - timestamp.getTime()) / (1000 * 60 * 60), 0);
}

module.exports = {
  formatTimeAgo,
  hoursSince,
  readTimestamp
};
