const {
  preferredLanguagesForTask,
  buildTaskRoutingProfile,
  requiresBuddy
} = require("./need-classification");
const {
  getVolunteerSkillCorpus,
  buildVerificationSummary,
  availabilitySignals,
  medicalTrainingRank,
  normalizeCommunicationStyle
} = require("./volunteer-profile");
const { pointToCoordinates, haversineKm } = require("../lib/coordinates");
const { normalizeArray, normalizeToken, uniqueValues } = require("../lib/values");

const LOW_TRUST_THRESHOLD = 0.4;

function scoreSkillMatch(requiredSkills = [], volunteer = {}) {
  const required = normalizeArray(requiredSkills);
  if (!required.length) {
    return 1;
  }

  const volunteerSkills = getVolunteerSkillCorpus(volunteer).map(normalizeToken);
  const matched = required.filter((skill) => volunteerSkills.includes(normalizeToken(skill)));
  return matched.length / required.length;
}

function scoreLanguageMatch(requiredLanguages = [], volunteer = {}) {
  const required = normalizeArray(requiredLanguages);
  if (!required.length) {
    return 1;
  }

  const volunteerLanguages = normalizeArray(volunteer.languages).map(normalizeToken);
  const matched = required.filter((language) => volunteerLanguages.includes(normalizeToken(language)));
  return matched.length / required.length;
}

function urgencyToScore(task = {}) {
  const explicit = Number(task.urgencyScore ?? task.metadata?.urgencyScore);
  if (Number.isFinite(explicit)) {
    return Math.max(0, explicit);
  }

  const severityScores = { critical: 1, urgent: 0.7, stable: 0.35 };
  return severityScores[task.severity] ?? 0.5;
}

function volunteerReliabilityScore(volunteer = {}) {
  return Number(volunteer.user?.trustScore ?? volunteer.reliabilityScore ?? 0.5) || 0.5;
}

function dispatchScore({ task, volunteer, route }) {
  const routeTimeSeconds = Math.max(Number(route.durationSeconds || 0), 60);
  const skillMatchLevel = scoreSkillMatch(task.requiredSkills, volunteer);
  const languageMatchLevel = scoreLanguageMatch(
    normalizeArray(task.preferredLanguages).length ? task.preferredLanguages : preferredLanguagesForTask(task),
    volunteer
  );
  const urgencyScore = urgencyToScore(task);
  const reliabilityScore = volunteerReliabilityScore(volunteer);
  const weights = { skill: 5, route: 180, urgency: 2, reliability: 2, language: 2 };
  const score =
    weights.skill * skillMatchLevel +
    weights.route * (1 / routeTimeSeconds) +
    weights.urgency * urgencyScore +
    weights.reliability * reliabilityScore +
    weights.language * languageMatchLevel;

  return {
    score,
    skillMatchLevel,
    languageMatchLevel,
    urgencyScore,
    reliabilityScore,
    routeTimeSeconds,
    routeDistanceMeters: route.distanceMeters,
    routeProvider: route.provider
  };
}

function computeMatchScore(task, volunteer, teammates = []) {
  const taskCoords = pointToCoordinates(task.location);
  const volunteerCoords = pointToCoordinates(volunteer.location);
  const routingProfile = buildTaskRoutingProfile({
    type: task.type,
    severity: task.severity,
    description: task.description,
    locationName: task.locationName,
    requiredSkills: task.requiredSkills,
    complementarySkills: task.complementarySkills,
    preferredLanguages: task.preferredLanguages,
    preferredCommunicationStyles: task.preferredCommunicationStyles,
    contextTags: task.contextTags,
    minimumMedicalTraining: task.minimumMedicalTraining,
    timeWindows: task.timeWindows,
    category: task.category
  });
  const taskSkills = normalizeArray(routingProfile.requiredSkills);
  const complementarySkillTargets = normalizeArray(routingProfile.complementarySkills);
  const volunteerSkills = getVolunteerSkillCorpus(volunteer);
  const volunteerLanguages = normalizeArray(volunteer.languages);
  const preferredLanguages = normalizeArray(routingProfile.preferredLanguages);
  const preferredCauses = normalizeArray(volunteer.preferredCauses);
  const preferredCommunicationStyles = normalizeArray(routingProfile.preferredCommunicationStyles);
  const timeWindows = normalizeArray(routingProfile.timeWindows);
  const verification = buildVerificationSummary(volunteer);
  const volunteerAvailability = availabilitySignals(volunteer.availability);
  const currentMedicalRank = medicalTrainingRank(volunteer.medicalTraining);
  const requiredMedicalRank = medicalTrainingRank(routingProfile.minimumMedicalTraining);

  const overlapCount = taskSkills.filter((skill) =>
    volunteerSkills.some((volunteerSkill) => normalizeToken(volunteerSkill) === normalizeToken(skill))
  ).length;
  const languageOverlap = preferredLanguages.filter((language) =>
    volunteerLanguages.some(
      (volunteerLanguage) => normalizeToken(volunteerLanguage) === normalizeToken(language)
    )
  ).length;
  const coveredSkills = new Set(
    teammates
      .flatMap((teammate) => getVolunteerSkillCorpus(teammate))
      .map((skill) => normalizeToken(skill))
  );
  const complementaryCoverage = complementarySkillTargets.filter(
    (skill) =>
      volunteerSkills.some((volunteerSkill) => normalizeToken(volunteerSkill) === normalizeToken(skill)) &&
      !coveredSkills.has(normalizeToken(skill))
  ).length;
  const uniqueSkillContribution = volunteerSkills.filter(
    (skill) => !coveredSkills.has(normalizeToken(skill))
  ).length;
  const causeAlignment = [task.type, routingProfile.category, ...normalizeArray(routingProfile.contextTags)].filter(
    (tag) => preferredCauses.some((cause) => normalizeToken(cause) === normalizeToken(tag))
  ).length;
  const communicationFit = preferredCommunicationStyles.includes(
    normalizeCommunicationStyle(volunteer.communicationStyle)
  )
    ? 1
    : 0;
  const communicationComplement = teammates.length
    ? teammates.every(
      (teammate) =>
        normalizeCommunicationStyle(teammate.communicationStyle) !==
        normalizeCommunicationStyle(volunteer.communicationStyle)
    )
      ? 1
      : 0
    : 0;
  const medicalReadiness = Math.max(currentMedicalRank - requiredMedicalRank, -2);
  const timeWindowOverlap = timeWindows.filter((window) => volunteerAvailability.includes(window)).length;

  const distanceKm = haversineKm(taskCoords.lat, taskCoords.lng, volunteerCoords.lat, volunteerCoords.lng);
  const normalizedDistance = distanceKm === null ? 15 : distanceKm;
  const severityBonus = task.severity === "critical" ? 4 : task.severity === "urgent" ? 2 : 0.5;
  const buddyBonus = requiresBuddy(task) && teammates.length > 0 ? 2 : 0;
  const safetyPenalty = verification.ready ? 0 : verification.missing.length * 1.35;
  const locationBonus = String(volunteer.baseLocation || "")
    .toLowerCase()
    .includes(String(task.locationName || "").toLowerCase())
    ? 1.5
    : 0;
  const healthLanguageBonus =
    task.type === "medical" && languageOverlap > 0 ? languageOverlap * 2.2 : 0;
  const medicalPenalty = currentMedicalRank < requiredMedicalRank ? (requiredMedicalRank - currentMedicalRank) * 4 : 0;
  const totalScore =
    overlapCount * 5 +
    languageOverlap * 3 +
    complementaryCoverage * 3.5 +
    uniqueSkillContribution * 0.4 +
    causeAlignment * 1.8 +
    communicationFit * 1.6 +
    communicationComplement * 1.2 +
    healthLanguageBonus +
    timeWindowOverlap * 1.4 +
    Math.max(medicalReadiness, 0) * 2.5 +
    severityBonus +
    buddyBonus +
    locationBonus -
    normalizedDistance * 0.7 -
    medicalPenalty -
    safetyPenalty;
  const reporterTrustScore = Number(task.ngo?.trustScore ?? task.ngo?.trust_score ?? 0.5);
  const lowTrustPenalty = reporterTrustScore < LOW_TRUST_THRESHOLD ? 8.0 : 0;
  const finalScore = totalScore - lowTrustPenalty;
  const reasons = uniqueValues([
    overlapCount ? `${overlapCount} required skills aligned` : "",
    languageOverlap ? `${languageOverlap} language matches` : "",
    complementaryCoverage ? "covers complementary field skills" : "",
    causeAlignment ? "fits the response context" : "",
    communicationFit ? "communication style matches the task" : "",
    communicationComplement ? "balances the field team communication mix" : "",
    timeWindowOverlap ? "availability lines up with the shift window" : "",
    currentMedicalRank >= requiredMedicalRank && requiredMedicalRank > 0
      ? "medical readiness meets the task threshold"
      : "",
    locationBonus ? "based near the affected ward" : "",
    !verification.ready ? `missing ${verification.missing.join(", ")}` : "safety checks ready"
  ]);

  return {
    overlapCount,
    languageOverlap,
    complementaryCoverage,
    causeAlignment,
    communicationFit,
    timeWindowOverlap,
    medicalReadiness,
    distanceKm,
    score: Number(finalScore.toFixed(2)),
    reasons,
    verification
  };
}

module.exports = {
  computeMatchScore,
  dispatchScore,
  scoreLanguageMatch,
  scoreSkillMatch,
  urgencyToScore
};
