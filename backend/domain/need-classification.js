const { normalizeCommunicationStyle, normalizeMedicalTraining } = require("./volunteer-profile");
const { uniqueValues, normalizeArray, titleCase } = require("../lib/values");

const MAP_REFRESH_CENTER = { lat: 18.5204, lng: 73.8567 };

const LOCALITY_INDEX = {
  shivajinagar: { name: "Shivajinagar", lat: 18.5314, lng: 73.8446, ngo: "Jeevan Dhara" },
  "kasba peth": { name: "Kasba Peth", lat: 18.5204, lng: 73.8567, ngo: "Jeevan Dhara" },
  kothrud: { name: "Kothrud", lat: 18.5074, lng: 73.8077, ngo: "Nagrik Mitra" },
  yerawada: { name: "Yerawada", lat: 18.5538, lng: 73.8893, ngo: "Jeevan Dhara" },
  hadapsar: { name: "Hadapsar", lat: 18.5089, lng: 73.9259, ngo: "Seva Setu" },
  pimpri: { name: "Pimpri", lat: 18.6298, lng: 73.7997, ngo: "Seva Setu" },
  camp: { name: "Camp", lat: 18.5169, lng: 73.8785, ngo: "Seva Setu" },
  baner: { name: "Baner", lat: 18.559, lng: 73.7868, ngo: "Nagrik Mitra" },
  wakad: { name: "Wakad", lat: 18.5981, lng: 73.7637, ngo: "Seva Setu" }
};

const TYPE_KEYWORDS = {
  water: [
    "water",
    "tanker",
    "refill",
    "purification",
    "drinking water",
    "contaminated well",
    "well water",
    "पाणी",
    "पेयजल",
    "बोरवेल",
    "पाण्याची टंचाई"
  ],
  sanitation: [
    "sanitation",
    "waste",
    "garbage",
    "overflow",
    "drain",
    "toilet",
    "cleaning",
    "कचरा",
    "गटार",
    "सांडपाणी",
    "घाण"
  ],
  volunteer: ["volunteer", "helper", "support staff", "community support", "स्वयंसेवक", "सहाय्यक"],
  medical: [
    "medical",
    "medicine",
    "doctor",
    "clinic",
    "fever",
    "triage",
    "hospital",
    "दवा",
    "औषध",
    "उलटी",
    "दस्त",
    "illness",
    "symptoms"
  ],
  food: ["food", "ration", "meal", "kitchen", "hunger", "groceries", "राशन", "अन्न", "भोजन"],
  shelter: ["shelter", "housing", "roof", "sleeping", "eviction", "आश्रय"],
  education: ["school", "education", "student", "supplies", "शाळा"]
};

const SKILL_MAP = {
  water: ["logistics", "community outreach"],
  sanitation: ["logistics", "community outreach"],
  volunteer: ["logistics", "meal distribution"],
  medical: ["medical", "triage", "community outreach"],
  food: ["meal distribution", "logistics"],
  shelter: ["community outreach", "coordination"],
  education: ["teaching", "community outreach"]
};

const SEVERITY_KEYWORDS = {
  critical: ["critical", "emergency", "urgent help", "immediate", "severe", "no water", "medical emergency"],
  urgent: ["urgent", "today", "soon", "backlog", "shortage", "delay"],
  stable: ["stable", "routine", "regular", "planned", "follow up"]
};

const LOCAL_DEFAULT_LANGUAGES = ["Marathi", "Hindi"];

const HIGH_RISK_TASK_TYPES = new Set(["medical", "water", "sanitation", "shelter"]);

const TASK_CONTEXT_BLUEPRINTS = {
  water: {
    category: "infrastructure",
    complementarySkills: ["route planning", "field assessment", "community translation"],
    contextTags: ["water access", "household support", "last-mile delivery"],
    preferredCommunicationStyles: ["community_bridge", "calm_reassuring"],
    minimumMedicalTraining: "none",
    timeWindows: ["morning", "afternoon"]
  },
  sanitation: {
    category: "public_health",
    complementarySkills: ["documentation", "local translation", "route planning"],
    contextTags: ["hygiene", "waste clearing", "resident coordination"],
    preferredCommunicationStyles: ["directive", "community_bridge"],
    minimumMedicalTraining: "none",
    timeWindows: ["morning", "afternoon"]
  },
  volunteer: {
    category: "operations",
    complementarySkills: ["coordination", "team leading", "data collection"],
    contextTags: ["surge support", "shift coverage"],
    preferredCommunicationStyles: ["community_bridge", "directive"],
    minimumMedicalTraining: "none",
    timeWindows: ["evening", "weekend"]
  },
  medical: {
    category: "health",
    complementarySkills: ["local translation", "logistics", "data collection"],
    contextTags: ["health response", "triage", "medication support"],
    preferredCommunicationStyles: ["calm_reassuring", "directive"],
    minimumMedicalTraining: "community_health",
    timeWindows: ["morning", "on_call"]
  },
  food: {
    category: "nutrition",
    complementarySkills: ["inventory tracking", "community translation", "route planning"],
    contextTags: ["meal support", "household delivery"],
    preferredCommunicationStyles: ["community_bridge", "calm_reassuring"],
    minimumMedicalTraining: "none",
    timeWindows: ["morning", "evening", "weekend"]
  },
  shelter: {
    category: "protection",
    complementarySkills: ["case coordination", "documentation", "community translation"],
    contextTags: ["temporary shelter", "family support", "high_stress"],
    preferredCommunicationStyles: ["calm_reassuring", "directive"],
    minimumMedicalTraining: "first_aid",
    timeWindows: ["afternoon", "on_call"]
  },
  education: {
    category: "education",
    complementarySkills: ["digital literacy", "translation", "student coordination"],
    contextTags: ["learning continuity", "supplies support"],
    preferredCommunicationStyles: ["analytical", "community_bridge"],
    minimumMedicalTraining: "none",
    timeWindows: ["morning", "afternoon", "weekend"]
  }
};

const ALERT_EVIDENCE_KEYWORDS = {
  water: ["contaminated", "well", "purification", "diarrhea", "vomiting", "पाणी", "बोरवेल"],
  sanitation: ["garbage", "overflow", "drain", "waste", "कचरा", "गटार"],
  medical: ["fever", "clinic", "medicine", "hospital", "दवा", "उलटी", "दस्त"],
  food: ["ration", "meal", "hunger", "अन्न", "राशन"],
  volunteer: ["volunteer", "helper", "support", "स्वयंसेवक"],
  shelter: ["roof", "sleeping", "eviction", "आश्रय"]
};

function normalizeSeverity(value) {
  const candidate = String(value || "").trim().toLowerCase();
  if (["critical", "urgent", "stable"].includes(candidate)) {
    return candidate;
  }
  return "stable";
}

function buildTaskRoutingProfile(input = {}) {
  const type = normalizeNeedType(input.type, input.description || "");
  const blueprint = TASK_CONTEXT_BLUEPRINTS[type] || TASK_CONTEXT_BLUEPRINTS.volunteer;
  const description = String(input.description || "").trim();
  const severity = normalizeSeverity(input.severity);
  const normalizedDescription = `${description} ${input.locationName || ""}`.toLowerCase();
  const inferredTimeWindows = uniqueValues([
    normalizedDescription.includes("morning") || normalizedDescription.includes("breakfast")
      ? "morning"
      : "",
    normalizedDescription.includes("afternoon") ? "afternoon" : "",
    normalizedDescription.includes("evening") ||
      normalizedDescription.includes("night") ||
      normalizedDescription.includes("dinner")
      ? "evening"
      : "",
    normalizedDescription.includes("weekend") ? "weekend" : "",
    severity === "critical" ? "on_call" : ""
  ]);
  const requiredSkills = uniqueValues([
    ...normalizeArray(input.requiredSkills),
    ...(normalizeArray(input.requiredSkills).length ? [] : SKILL_MAP[type] || ["community outreach"])
  ]);
  const complementarySkills = uniqueValues([
    ...normalizeArray(input.complementarySkills),
    ...blueprint.complementarySkills,
    normalizedDescription.includes("data") || normalizedDescription.includes("survey")
      ? "data collection"
      : "",
    normalizedDescription.includes("translate") || normalizedDescription.includes("language")
      ? "translation"
      : ""
  ]);
  const preferredLanguages = uniqueValues([
    ...normalizeArray(input.preferredLanguages),
    ...normalizeArray(input.languages),
    ...preferredLanguagesForTask({
      description,
      type,
      locationName: input.locationName
    })
  ]);
  const preferredCommunicationStyles = uniqueValues(
    [
      ...normalizeArray(input.preferredCommunicationStyles),
      ...blueprint.preferredCommunicationStyles
    ].map(normalizeCommunicationStyle)
  );
  const contextTags = uniqueValues([
    ...normalizeArray(input.contextTags),
    blueprint.category,
    ...blueprint.contextTags,
    severity === "critical" ? "high_stress" : "",
    type === "medical" ? "health" : ""
  ]);
  const timeWindows = uniqueValues([...normalizeArray(input.timeWindows), ...blueprint.timeWindows, ...inferredTimeWindows]);

  return {
    category: String(input.category || blueprint.category || "operations").trim(),
    requiredSkills,
    complementarySkills,
    preferredLanguages,
    preferredCommunicationStyles,
    contextTags,
    minimumMedicalTraining: normalizeMedicalTraining(
      input.minimumMedicalTraining || blueprint.minimumMedicalTraining
    ),
    timeWindows
  };
}

function detectLanguageHints(text = "") {
  const normalized = String(text || "").trim();
  if (!normalized) {
    return [];
  }

  const detected = [];
  if (/[ऀ-ॿ]/u.test(normalized)) {
    detected.push("Marathi", "Hindi");
  }
  if (/[ఀ-౿]/u.test(normalized)) {
    detected.push("Telugu");
  }
  if (/[ಀ-೿]/u.test(normalized)) {
    detected.push("Kannada");
  }
  if (/[؀-ۿ]/u.test(normalized)) {
    detected.push("Urdu");
  }
  if (/[A-Za-z]/.test(normalized)) {
    detected.push("English");
  }
  return uniqueValues(detected);
}

function extractNumericMentions(text = "") {
  return (String(text || "").match(/\b\d{1,4}\b/g) || [])
    .map((value) => Number(value))
    .filter((value) => Number.isFinite(value));
}

function requiresBuddy(task = {}) {
  return HIGH_RISK_TASK_TYPES.has(task.type) || task.severity === "critical";
}

function preferredLanguagesForTask(task = {}) {
  const hints = detectLanguageHints(`${task.description || ""} ${task.locationName || ""}`);
  if (!hints.length) {
    return LOCAL_DEFAULT_LANGUAGES;
  }
  return uniqueValues([...LOCAL_DEFAULT_LANGUAGES, ...hints]);
}

function summarizeEvidenceKeywords(text = "", type = "") {
  const normalized = String(text || "").toLowerCase();
  const keywords = ALERT_EVIDENCE_KEYWORDS[type] || [];
  return uniqueValues(keywords.filter((keyword) => normalized.includes(keyword.toLowerCase()))).slice(0, 4);
}

function detectLocation(text = "", fallbackLocationName = "", options = {}) {
  const normalized = String(text || "").toLowerCase();
  const fallback = String(fallbackLocationName || "").toLowerCase();

  for (const [key, value] of Object.entries(LOCALITY_INDEX)) {
    if (normalized.includes(key) || fallback.includes(key)) {
      return value;
    }
  }

  if (options.allowDefault === false) {
    return null;
  }

  return {
    name: fallbackLocationName || "Pune",
    lat: MAP_REFRESH_CENTER.lat,
    lng: MAP_REFRESH_CENTER.lng,
    ngo: "Jeevan Dhara"
  };
}

function inferNeedType(text = "") {
  const normalized = String(text || "").toLowerCase();

  for (const [type, keywords] of Object.entries(TYPE_KEYWORDS)) {
    if (keywords.some((keyword) => normalized.includes(keyword.toLowerCase()))) {
      return type;
    }
  }

  return "volunteer";
}

function normalizeNeedType(value = "", fallbackText = "") {
  const candidate = String(value || "").trim().toLowerCase();
  if (!candidate) {
    return inferNeedType(fallbackText);
  }

  if (TYPE_KEYWORDS[candidate]) {
    return candidate;
  }

  for (const [type, keywords] of Object.entries(TYPE_KEYWORDS)) {
    if (
      candidate.includes(type) ||
      keywords.some((keyword) => candidate.includes(String(keyword).toLowerCase()))
    ) {
      return type;
    }
  }

  return inferNeedType(`${candidate} ${fallbackText}`);
}

function inferSeverity(text = "") {
  const normalized = String(text || "").toLowerCase();

  for (const [severity, keywords] of Object.entries(SEVERITY_KEYWORDS)) {
    if (keywords.some((keyword) => normalized.includes(keyword.toLowerCase()))) {
      return severity;
    }
  }

  return "urgent";
}

function normalizeSeveritySignal(value = "", fallbackText = "") {
  const candidate = String(value || "").trim().toLowerCase();
  if (["critical", "urgent", "stable"].includes(candidate)) {
    return candidate;
  }
  if (["high", "severe", "emergency", "immediate"].includes(candidate)) {
    return "critical";
  }
  if (["medium", "moderate", "important", "soon"].includes(candidate)) {
    return "urgent";
  }
  if (["low", "routine", "normal"].includes(candidate)) {
    return "stable";
  }
  return inferSeverity(`${candidate} ${fallbackText}`);
}

function inferPeopleServed(type, severity) {
  const base = type === "food" ? 28 : type === "medical" ? 18 : 22;
  const multiplier = severity === "critical" ? 1.5 : severity === "urgent" ? 1.2 : 1;
  return Math.round(base * multiplier);
}

function buildTaskTitle(type, locationName) {
  return `${titleCase(type)} Support - ${locationName}`;
}

function inferPeopleMention(text = "") {
  const values = extractNumericMentions(text);
  if (!values.length) {
    return null;
  }
  return Math.max(...values);
}

function extractNeedSignals(text = "", fallback = {}) {
  const location = detectLocation(text, fallback.locationName);
  const type = normalizeNeedType(fallback.type, text);
  const severity = normalizeSeveritySignal(fallback.severity, text);
  const routingProfile = buildTaskRoutingProfile({
    type,
    severity,
    description: text,
    locationName: location.name,
    requiredSkills: fallback.requiredSkills,
    complementarySkills: fallback.complementarySkills,
    preferredLanguages: fallback.preferredLanguages || fallback.languages,
    preferredCommunicationStyles: fallback.preferredCommunicationStyles,
    contextTags: fallback.contextTags,
    minimumMedicalTraining: fallback.minimumMedicalTraining,
    timeWindows: fallback.timeWindows,
    category: fallback.category
  });
  const evidence = uniqueValues([
    ...normalizeArray(fallback.evidence),
    ...summarizeEvidenceKeywords(text, type)
  ]);
  const peopleMention = fallback.peopleMention || inferPeopleMention(text);

  return {
    type,
    severity,
    locationName: location.name,
    latitude: location.lat,
    longitude: location.lng,
    ngoName: location.ngo,
    title: fallback.title || buildTaskTitle(type, location.name),
    category: routingProfile.category,
    requiredSkills: routingProfile.requiredSkills,
    complementarySkills: routingProfile.complementarySkills,
    evidence,
    preferredLanguages: routingProfile.preferredLanguages,
    preferredCommunicationStyles: routingProfile.preferredCommunicationStyles,
    contextTags: routingProfile.contextTags,
    minimumMedicalTraining: routingProfile.minimumMedicalTraining,
    timeWindows: routingProfile.timeWindows,
    peopleMention
  };
}

module.exports = {
  MAP_REFRESH_CENTER,
  buildTaskRoutingProfile,
  buildTaskTitle,
  detectLanguageHints,
  detectLocation,
  extractNeedSignals,
  inferNeedType,
  inferPeopleMention,
  inferPeopleServed,
  inferSeverity,
  normalizeNeedType,
  normalizeSeverity,
  preferredLanguagesForTask,
  requiresBuddy,
  summarizeEvidenceKeywords
};
