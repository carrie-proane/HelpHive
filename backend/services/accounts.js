const jwt = require("jsonwebtoken");
const { User, Volunteer, Company } = require("../database").models;
const { detectLocation } = require("../domain/need-classification");
const {
  buildVerificationSummary,
  normalizeMedicalTraining,
  normalizeCommunicationStyle,
  normalizeGovIdLast4,
  normalizePhoneValue,
  normalizeVaccinationStatus
} = require("../domain/volunteer-profile");
const { pointToCoordinates, pointFromCoordinates } = require("../lib/coordinates");
const { titleCase, normalizeArray, createId } = require("../lib/values");

const JWT_SECRET = process.env.JWT_SECRET || "kindred-dev-secret";

const HELPHIVE_LOGIN_DOMAIN = "@helphive.org";

const LEGACY_LOGIN_DOMAIN = "@kindredpune.org";

const ROLE_ALIASES = {
  volunteer: "volunteer",
  ngo: "ngo",
  ngo_worker: "ngo",
  admin: "admin",
  corporate: "corporate",
  csr_partner: "corporate"
};

const ROLE_LABELS = {
  volunteer: "Volunteer",
  ngo: "NGO Worker",
  admin: "Admin",
  corporate: "Corporate"
};

function normalizeRole(role) {
  return ROLE_ALIASES[String(role || "").trim().toLowerCase()] || null;
}

function getLoginEmailCandidates(email = "") {
  const normalizedEmail = String(email || "").trim().toLowerCase();
  if (!normalizedEmail) {
    return [];
  }

  const candidates = new Set([normalizedEmail]);

  if (normalizedEmail.endsWith(HELPHIVE_LOGIN_DOMAIN)) {
    candidates.add(
      `${normalizedEmail.slice(0, -HELPHIVE_LOGIN_DOMAIN.length)}${LEGACY_LOGIN_DOMAIN}`
    );
  }

  if (normalizedEmail.endsWith(LEGACY_LOGIN_DOMAIN)) {
    candidates.add(
      `${normalizedEmail.slice(0, -LEGACY_LOGIN_DOMAIN.length)}${HELPHIVE_LOGIN_DOMAIN}`
    );
  }

  return [...candidates];
}

function buildToken(user) {
  return jwt.sign(
    {
      sub: user.id,
      role: user.role,
      email: user.email,
      companyId: user.companyId || null
    },
    JWT_SECRET,
    { expiresIn: "7d" }
  );
}

function parseAuthorizationToken(request) {
  let token = null;
  const authHeader = request.headers.authorization || "";
  if (authHeader.startsWith("Bearer ")) {
    token = authHeader.slice(7);
  } else if (request.query && request.query.token) {
    token = request.query.token;
  }

  if (!token) {
    return null;
  }

  try {
    return jwt.verify(token, JWT_SECRET);
  } catch (error) {
    return null;
  }
}

async function getUserWithProfile(userId) {
  return User.findByPk(userId, {
    include: [
      { model: Volunteer, as: "volunteerProfile" },
      { model: Company, as: "company" }
    ]
  });
}

async function getUserFromRequest(request) {
  const payload = parseAuthorizationToken(request);
  if (!payload?.sub) {
    return null;
  }
  return getUserWithProfile(payload.sub);
}

function serializeUser(user, options = {}) {
  const profile = user?.volunteerProfile || null;
  const coordinates = pointToCoordinates(profile?.location);
  const verification = buildVerificationSummary(profile || {});

  let companyDetails = {};
  if (user?.company?.details) {
    const rawDetails = user.company.details;
    if (typeof rawDetails === "object") {
      companyDetails = rawDetails;
    } else {
      try {
        companyDetails = JSON.parse(rawDetails);
      } catch (e) {
        companyDetails = { description: rawDetails };
      }
    }
  }

  const payload = {
    id: user.id,
    name: user.name,
    email: user.email,
    role: user.role,
    roleLabel: ROLE_LABELS[user.role] || titleCase(user.role),
    companyId: user.companyId || null,
    companyName: user.company?.name || null,
    companyDetails,
    skills: profile?.skills || [],
    technicalSkills: profile?.technicalSkills || [],
    languages: profile?.languages || [],
    medicalTraining: profile?.medicalTraining || "none",
    communicationStyle: profile?.communicationStyle || "community_bridge",
    preferredCauses: profile?.preferredCauses || [],
    availability: profile?.availability || "",
    baseLocation: profile?.baseLocation || "",
    latitude: coordinates.lat,
    longitude: coordinates.lng,
    verification,
    points: user.points || 0,
    badges: user.badges || [],
    trustScore: Number(user.trustScore || 0).toFixed(2)
  };

  if (options.includePrivate) {
    payload.govIdLast4 = profile?.govIdLast4 || "";
    payload.emergencyContactName = profile?.emergencyContactName || "";
    payload.emergencyContactPhone = profile?.emergencyContactPhone || "";
    payload.vaccinationStatus = profile?.vaccinationStatus || "unknown";
  }

  return payload;
}

async function ensureVolunteerProfileForUser(userId, payload = {}) {
  const existing = await Volunteer.findOne({ where: { userId } });
  const detectedLocation = detectLocation(payload.baseLocation || payload.locationName || "");
  const latitude = payload.latitude ?? detectedLocation.lat;
  const longitude = payload.longitude ?? detectedLocation.lng;

  if (existing) {
    await existing.update({
      skills: payload.skills ? normalizeArray(payload.skills) : existing.skills,
      technicalSkills:
        payload.technicalSkills !== undefined
          ? normalizeArray(payload.technicalSkills)
          : existing.technicalSkills,
      languages: payload.languages ? normalizeArray(payload.languages) : existing.languages,
      medicalTraining:
        payload.medicalTraining !== undefined
          ? normalizeMedicalTraining(payload.medicalTraining)
          : existing.medicalTraining,
      communicationStyle:
        payload.communicationStyle !== undefined
          ? normalizeCommunicationStyle(payload.communicationStyle)
          : existing.communicationStyle,
      preferredCauses:
        payload.preferredCauses !== undefined
          ? normalizeArray(payload.preferredCauses)
          : existing.preferredCauses,
      availability: payload.availability ?? existing.availability,
      baseLocation: payload.baseLocation ?? existing.baseLocation,
      govIdLast4:
        payload.govIdLast4 !== undefined ? normalizeGovIdLast4(payload.govIdLast4) : existing.govIdLast4,
      emergencyContactName:
        payload.emergencyContactName !== undefined
          ? String(payload.emergencyContactName || "").trim()
          : existing.emergencyContactName,
      emergencyContactPhone:
        payload.emergencyContactPhone !== undefined
          ? normalizePhoneValue(payload.emergencyContactPhone)
          : existing.emergencyContactPhone,
      vaccinationStatus:
        payload.vaccinationStatus !== undefined
          ? normalizeVaccinationStatus(payload.vaccinationStatus)
          : existing.vaccinationStatus,
      location:
        payload.latitude !== undefined || payload.longitude !== undefined || payload.baseLocation
          ? pointFromCoordinates(latitude, longitude)
          : existing.location
    });
    return existing;
  }

  return Volunteer.create({
    id: createId("volunteer"),
    userId,
    skills: normalizeArray(payload.skills),
    technicalSkills: normalizeArray(payload.technicalSkills),
    languages: normalizeArray(payload.languages),
    medicalTraining: normalizeMedicalTraining(payload.medicalTraining),
    communicationStyle: normalizeCommunicationStyle(payload.communicationStyle),
    preferredCauses: normalizeArray(payload.preferredCauses),
    availability: payload.availability || "",
    baseLocation: payload.baseLocation || detectedLocation.name,
    govIdLast4: normalizeGovIdLast4(payload.govIdLast4),
    emergencyContactName: String(payload.emergencyContactName || "").trim(),
    emergencyContactPhone: normalizePhoneValue(payload.emergencyContactPhone),
    vaccinationStatus: normalizeVaccinationStatus(payload.vaccinationStatus),
    location: pointFromCoordinates(latitude, longitude)
  });
}

const BADGE_DEFINITIONS = [
  { id: "first_responder", label: "First Responder", check: (user) => Number(user.reportsConfirmed || 0) >= 1 },
  { id: "pathfinder", label: "Pathfinder", check: (user) => Number(user.points || 0) >= 50 },
  { id: "guardian", label: "Guardian", check: (user) => Number(user.trustScore || user.trust_score || 0) >= 0.9 },
  { id: "elite_rescuer", label: "Elite Rescuer", check: (user) => Number(user.points || 0) >= 300 }
];

async function awardPointsAndBadges(user, pointsToAdd, transaction = null) {
  const newPoints = Number(user.points || 0) + pointsToAdd;
  const currentBadges = normalizeArray(user.badges);
  const updatedUser = { ...user.get ? user.get({ plain: true }) : user, points: newPoints };
  const earnedBadges = BADGE_DEFINITIONS
    .filter((badge) => badge.check(updatedUser) && !currentBadges.includes(badge.label))
    .map((badge) => badge.label);
  const newBadges = [...currentBadges, ...earnedBadges];
  await user.update({ points: newPoints, badges: newBadges }, { transaction });
  return { points: newPoints, badges: newBadges, newBadges: earnedBadges };
}

function parseWebSocketToken(requestUrl = "", headers = {}) {
  const authHeader = headers.authorization || "";
  if (authHeader.startsWith("Bearer ")) {
    return authHeader.slice(7);
  }

  try {
    const parsed = new URL(requestUrl, "http://localhost");
    return parsed.searchParams.get("token") || "";
  } catch (error) {
    return "";
  }
}

async function authenticateWebSocket(request) {
  const token = parseWebSocketToken(request.url, request.headers);
  if (!token) {
    return null;
  }

  try {
    const payload = jwt.verify(token, JWT_SECRET);
    if (!payload?.sub) {
      return null;
    }
    return getUserWithProfile(payload.sub);
  } catch (error) {
    return null;
  }
}

module.exports = {
  ROLE_LABELS,
  authenticateWebSocket,
  awardPointsAndBadges,
  buildToken,
  ensureVolunteerProfileForUser,
  getLoginEmailCandidates,
  getUserFromRequest,
  getUserWithProfile,
  normalizeRole,
  serializeUser
};
