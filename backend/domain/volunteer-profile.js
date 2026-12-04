const { normalizeToken, uniqueValues, normalizeArray } = require("../lib/values");

const MEDICAL_TRAINING_LEVELS = ["none", "first_aid", "community_health", "nurse", "doctor"];

function normalizeMedicalTraining(value = "") {
  const candidate = String(value || "")
    .trim()
    .toLowerCase()
    .replace(/\s+/g, "_");
  if (MEDICAL_TRAINING_LEVELS.includes(candidate)) {
    return candidate;
  }
  if (["doctor", "physician", "mbbs"].includes(candidate)) {
    return "doctor";
  }
  if (["nurse", "nursing"].includes(candidate)) {
    return "nurse";
  }
  if (["community_health", "health_worker", "anm", "asha"].includes(candidate)) {
    return "community_health";
  }
  if (["first_aid", "emt", "paramedic"].includes(candidate)) {
    return "first_aid";
  }
  return "none";
}

function normalizeCommunicationStyle(value = "") {
  const candidate = String(value || "")
    .trim()
    .toLowerCase()
    .replace(/\s+/g, "_");
  const allowed = ["community_bridge", "calm_reassuring", "directive", "analytical", "translator"];
  if (allowed.includes(candidate)) {
    return candidate;
  }
  if (candidate.includes("calm") || candidate.includes("reassuring")) {
    return "calm_reassuring";
  }
  if (candidate.includes("direct")) {
    return "directive";
  }
  if (candidate.includes("analysis") || candidate.includes("data")) {
    return "analytical";
  }
  if (candidate.includes("translat")) {
    return "translator";
  }
  return "community_bridge";
}

function medicalTrainingRank(value = "") {
  return MEDICAL_TRAINING_LEVELS.indexOf(normalizeMedicalTraining(value));
}

function medicalTrainingSkillAliases(level = "") {
  const normalized = normalizeMedicalTraining(level);
  if (normalized === "doctor") {
    return ["medical", "triage", "clinical care", "first aid"];
  }
  if (normalized === "nurse") {
    return ["medical", "triage", "patient support", "first aid"];
  }
  if (normalized === "community_health") {
    return ["medical", "triage", "health outreach", "first aid"];
  }
  if (normalized === "first_aid") {
    return ["first aid", "medical support"];
  }
  return [];
}

function availabilitySignals(value = "") {
  const normalized = normalizeToken(value);
  if (!normalized) {
    return [];
  }

  return uniqueValues(
    [
      normalized.includes("morning") ? "morning" : "",
      normalized.includes("afternoon") ? "afternoon" : "",
      normalized.includes("evening") ? "evening" : "",
      normalized.includes("night") ? "night" : "",
      normalized.includes("weekend") ? "weekend" : "",
      normalized.includes("weekday") ? "weekday" : "",
      normalized.includes("full-time") || normalized.includes("business hours") ? "afternoon" : "",
      normalized.includes("full-time") || normalized.includes("on-call") ? "on_call" : ""
    ].filter(Boolean)
  );
}

function getVolunteerSkillCorpus(volunteer = {}) {
  return uniqueValues([
    ...normalizeArray(volunteer.skills),
    ...normalizeArray(volunteer.technicalSkills),
    ...medicalTrainingSkillAliases(volunteer.medicalTraining)
  ]);
}

function normalizePhoneValue(value = "") {
  return String(value || "")
    .replace(/[^\d+]/g, "")
    .slice(0, 16);
}

function normalizeGovIdLast4(value = "") {
  return String(value || "").replace(/\D/g, "").slice(-4);
}

function normalizeVaccinationStatus(value = "") {
  const candidate = String(value || "")
    .trim()
    .toLowerCase();
  if (["up_to_date", "partial", "unknown", "not_disclosed"].includes(candidate)) {
    return candidate;
  }
  return "unknown";
}

function buildVerificationSummary(profile = {}) {
  const missing = [];
  if (!normalizeGovIdLast4(profile.govIdLast4)) {
    missing.push("ID reference");
  }
  if (!String(profile.emergencyContactName || "").trim()) {
    missing.push("emergency contact");
  }
  if (!normalizePhoneValue(profile.emergencyContactPhone)) {
    missing.push("emergency phone");
  }
  if (normalizeVaccinationStatus(profile.vaccinationStatus) === "unknown") {
    missing.push("vaccination status");
  }

  return {
    ready: missing.length === 0,
    missing
  };
}

module.exports = {
  availabilitySignals,
  buildVerificationSummary,
  getVolunteerSkillCorpus,
  medicalTrainingRank,
  normalizeCommunicationStyle,
  normalizeGovIdLast4,
  normalizeMedicalTraining,
  normalizePhoneValue,
  normalizeVaccinationStatus
};
