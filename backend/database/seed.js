const fsPromises = require("fs/promises");
const { Op } = require("sequelize");
const { SEED_DATA_FILE } = require("../config/paths");
const { User, Company, Volunteer, Task, Assignment, Contribution, Message, Review } = require("./").models;
const {
  detectLocation,
  buildTaskRoutingProfile,
  normalizeSeverity,
  inferPeopleServed
} = require("../domain/need-classification");
const { normalizeTaskStatus } = require("../domain/task-rules");
const TASK_STATUS = require("../domain/task-status");
const { normalizeMedicalTraining, normalizeCommunicationStyle } = require("../domain/volunteer-profile");
const { pointFromCoordinates } = require("../lib/coordinates");
const { createId, normalizeArray } = require("../lib/values");
const { normalizeRole } = require("../services/accounts");

async function seedDatabase() {
  const existingUsers = await User.count();
  if (existingUsers > 0) {
    return;
  }

  const raw = await fsPromises.readFile(SEED_DATA_FILE, "utf8");
  const seed = JSON.parse(raw);

  const companyIdMap = new Map();
  for (const company of seed.companies || []) {
    const created = await Company.create({
      id: company.id,
      name: company.name,
      details:
        company.details ||
        `${company.name} contributes funds and volunteer hours into HelpHive response lanes.`
    });
    companyIdMap.set(company.id, created.id);
  }

  const userIdToVolunteerId = new Map();
  const ngoUsers = [];

  for (const seededUser of seed.users || []) {
    const normalizedRole = normalizeRole(seededUser.role) || "volunteer";

    const createdUser = await User.create({
      id: seededUser.id,
      name: seededUser.name,
      email: seededUser.email.toLowerCase(),
      passwordHash: seededUser.passwordHash,
      role: normalizedRole,
      companyId: seededUser.companyId || null
    });

    const volunteerProfile = await Volunteer.create({
      id: createId("volunteer"),
      userId: createdUser.id,
      skills: normalizeArray(seededUser.skills),
      technicalSkills: normalizeArray(seededUser.technicalSkills),
      languages: normalizeArray(seededUser.languages),
      medicalTraining: normalizeMedicalTraining(seededUser.medicalTraining),
      communicationStyle: normalizeCommunicationStyle(seededUser.communicationStyle),
      preferredCauses: normalizeArray(seededUser.preferredCauses),
      availability: seededUser.availability || "",
      baseLocation: seededUser.baseLocation || "",
      location: pointFromCoordinates(seededUser.latitude, seededUser.longitude)
    });

    userIdToVolunteerId.set(createdUser.id, volunteerProfile.id);

    if (createdUser.role === "ngo" || createdUser.role === "admin") {
      ngoUsers.push(createdUser);
    }
  }

  const fallbackNgo = ngoUsers[0];

  for (const task of seed.tasks || []) {
    const locationSeed =
      detectLocation(task.notes || task.title || task.locationName, task.locationName) ||
      detectLocation(task.locationName);
    const ngoUser = ngoUsers.find((user) => user.name.includes(locationSeed.ngo)) || fallbackNgo;
    const routingProfile = buildTaskRoutingProfile({
      type: task.type,
      severity: task.severity,
      description: task.notes || task.title,
      locationName: task.locationName || locationSeed.name,
      requiredSkills: task.requiredSkills,
      complementarySkills: task.complementarySkills,
      preferredLanguages: task.preferredLanguages,
      preferredCommunicationStyles: task.preferredCommunicationStyles,
      contextTags: task.contextTags,
      minimumMedicalTraining: task.minimumMedicalTraining,
      timeWindows: task.timeWindows,
      category: task.category
    });
    const createdTask = await Task.create({
      id: task.id,
      ngoId: ngoUser ? ngoUser.id : fallbackNgo.id,
      companyId: task.sponsorCompanyId || null,
      title: task.title,
      type: task.type,
      severity: normalizeSeverity(task.severity),
      description: task.notes || task.title,
      source: "seed",
      locationName: task.locationName || locationSeed.name,
      category: routingProfile.category,
      requiredSkills: routingProfile.requiredSkills,
      complementarySkills: routingProfile.complementarySkills,
      preferredLanguages: routingProfile.preferredLanguages,
      preferredCommunicationStyles: routingProfile.preferredCommunicationStyles,
      contextTags: routingProfile.contextTags,
      minimumMedicalTraining: routingProfile.minimumMedicalTraining,
      timeWindows: routingProfile.timeWindows,
      peopleServed: task.status === "completed" ? inferPeopleServed(task.type, task.severity) : 0,
      location: pointFromCoordinates(task.latitude, task.longitude),
      isAssigned: Boolean((task.assignedVolunteerIds || []).length),
      status: normalizeTaskStatus(
        task.status,
        task.completedAt ? TASK_STATUS.COMPLETED : TASK_STATUS.OPEN
      ),
      createdAt: task.createdAt ? new Date(task.createdAt) : new Date(),
      updatedAt: task.updatedAt ? new Date(task.updatedAt) : new Date(),
      completedAt: task.completedAt ? new Date(task.completedAt) : null,
      rejectedAt: task.rejectedAt ? new Date(task.rejectedAt) : null
    });

    for (const volunteerUserId of task.assignedVolunteerIds || []) {
      const volunteerId = userIdToVolunteerId.get(volunteerUserId);
      if (!volunteerId) {
        continue;
      }

      await Assignment.create({
        id: createId("assignment"),
        taskId: createdTask.id,
        volunteerId,
        assignedAt: task.updatedAt ? new Date(task.updatedAt) : new Date()
      });
    }
  }

  for (const [companyId] of companyIdMap.entries()) {
    const companyTasks = await Task.findAll({
      where: {
        companyId,
        completedAt: {
          [Op.not]: null
        }
      }
    });

    if (!companyTasks.length) {
      continue;
    }

    const taskGroups = companyTasks.reduce((accumulator, task) => {
      const month = new Date(task.completedAt || task.updatedAt).toISOString().slice(0, 7);
      const bucket = accumulator.get(month) || [];
      bucket.push(task);
      accumulator.set(month, bucket);
      return accumulator;
    }, new Map());

    for (const [month, tasks] of taskGroups.entries()) {
      const monthDate = new Date(`${month}-15T10:00:00.000Z`);
      const volunteerHours = tasks.length * 6;
      const funds = tasks.length * 25000;
      await Contribution.create({
        id: createId("contribution"),
        companyId,
        volunteerHours,
        funds,
        date: monthDate
      });
    }
  }

  for (const message of seed.messages || []) {
    await Message.create({
      id: message.id,
      phoneNumber: message.from,
      direction: "incoming",
      fromUser: message.from,
      body: message.body,
      mediaUrl: message.mediaUrl,
      timestamp: message.createdAt ? new Date(message.createdAt) : new Date()
    });
  }

  const lowConfidenceTasks = await Task.findAll({
    where: {
      completedAt: null,
      severity: {
        [Op.in]: ["critical", "urgent"]
      }
    },
    limit: 1
  });

  if (lowConfidenceTasks[0]) {
    await lowConfidenceTasks[0].update({
      status: TASK_STATUS.PENDING_REVIEW,
      updatedAt: new Date()
    });

    await Review.create({
      id: createId("review"),
      taskId: lowConfidenceTasks[0].id,
      source: "ocr",
      rawText: "पाणी कमी आहे शिवाजीनगर 14 घरे",
      confidence: 0.74,
      status: "pending",
      suggestedType: lowConfidenceTasks[0].type,
      suggestedSeverity: lowConfidenceTasks[0].severity,
      suggestedLocation: lowConfidenceTasks[0].locationName
    });
  }
}

module.exports = {
  seedDatabase
};
