const { WebSocketServer } = require("ws");
const { DISPATCH_H3_RESOLUTION, DISPATCH_WS_PATH } = require("../../config/dispatch");
const { Task, Assignment } = require("../../database").models;
const { dispatchScore } = require("../../domain/matching");
const TASK_STATUS = require("../../domain/task-status");
const { pointToCoordinates } = require("../../lib/coordinates");
const appState = require("../../runtime/state");
const { authenticateWebSocket, ensureVolunteerProfileForUser } = require("../accounts");
const { assignTaskToVolunteer, recordDispatchOutcome } = require("./assignments");
const { volunteerSocketStreams } = require("./notifications");
const { computeRouteEstimate } = require("./ranking");
const { indexTaskInRedis, indexVolunteerInRedis } = require("./redis-index");
const {
  updateVolunteerLocationStatus,
  enqueueDispatchWork,
  normalizeDispatchMode
} = require("./work-queue");
const { createDispatchTaskFromRequest, buildTaskPayload } = require("../tasks");

function sendSocketJson(socket, payload) {
  if (socket.readyState === 1) {
    socket.send(JSON.stringify({ createdAt: new Date().toISOString(), ...payload }));
  }
}

async function handleDispatchSocketMessage({ socket, user, volunteer, rawMessage }) {
  let message;
  try {
    message = JSON.parse(String(rawMessage || "{}"));
  } catch (error) {
    sendSocketJson(socket, { type: "error", error: "WebSocket messages must be JSON." });
    return;
  }

  const type = String(message.type || "").trim();
  try {
    if (type === "volunteer_location_update" || type === "status_update") {
      if (!volunteer) {
        sendSocketJson(socket, { type: "error", error: "Volunteer profile required." });
        return;
      }
      const result = await updateVolunteerLocationStatus(volunteer, message);
      sendSocketJson(socket, { type: "volunteer_status_updated", ...result });
      return;
    }

    if (type === "task_ingest") {
      if (!["ngo", "admin"].includes(user.role)) {
        sendSocketJson(socket, { type: "error", error: "Only NGO workers or admins can ingest dispatch tasks." });
        return;
      }
      const { task, cell } = await createDispatchTaskFromRequest(message.task || message, user);
      await indexTaskInRedis(task);
      enqueueDispatchWork({
        kind: "new_task",
        taskId: task.id,
        mode: normalizeDispatchMode(message.assignmentMode || message.mode),
        radiusMeters: message.radiusMeters || message.radius_meters
      });
      sendSocketJson(socket, {
        type: "task_ingested",
        task: await buildTaskPayload(task, user),
        spatial: { grid: "h3", cell, resolution: DISPATCH_H3_RESOLUTION }
      });
      return;
    }

    if (type === "accept_task") {
      if (!volunteer) {
        sendSocketJson(socket, { type: "error", error: "Volunteer profile required." });
        return;
      }
      const task = await Task.findByPk(message.taskId || message.task_id);
      if (!task) {
        sendSocketJson(socket, { type: "error", error: "Task not found." });
        return;
      }
      let assignment = await Assignment.findOne({ where: { taskId: task.id, volunteerId: volunteer.id } });
      if (!assignment) {
        const taskCoords = pointToCoordinates(task.location);
        const volunteerCoords = pointToCoordinates(volunteer.location);
        const route = await computeRouteEstimate(taskCoords, volunteerCoords);
        const score = dispatchScore({ task, volunteer, route });
        assignment = (await assignTaskToVolunteer({
          task,
          rankedCandidate: { volunteer, ...score },
          mode: "volunteer_choice"
        })).assignment;
      } else {
        await Promise.all([
          assignment.update({ status: "active", assignedAt: new Date() }),
          task.update({ isAssigned: true, status: TASK_STATUS.OPEN, updatedAt: new Date() }),
          volunteer.update({ isAvailable: false })
        ]);
      }
      await recordDispatchOutcome({ task, volunteer, assignment, outcome: "accepted" });
      await Promise.all([
        indexTaskInRedis(task, { active: false }),
        indexVolunteerInRedis(volunteer, { isAvailable: false })
      ]);
      sendSocketJson(socket, { type: "task_acceptance_recorded", taskId: task.id, assignmentId: assignment.id });
      return;
    }

    if (type === "decline_task") {
      if (!volunteer) {
        sendSocketJson(socket, { type: "error", error: "Volunteer profile required." });
        return;
      }
      const task = await Task.findByPk(message.taskId || message.task_id);
      if (!task) {
        sendSocketJson(socket, { type: "error", error: "Task not found." });
        return;
      }
      const assignment = await Assignment.findOne({ where: { taskId: task.id, volunteerId: volunteer.id } });
      if (assignment) {
        await assignment.update({ status: "declined" });
      }
      await volunteer.update({ isAvailable: true });
      await recordDispatchOutcome({ task, volunteer, assignment, outcome: "declined", notes: message.notes });
      await indexVolunteerInRedis(volunteer, { isAvailable: true });
      enqueueDispatchWork({
        kind: "new_task",
        taskId: task.id,
        radiusMeters: message.radiusMeters || message.radius_meters
      });
      sendSocketJson(socket, { type: "task_decline_recorded", taskId: task.id });
      return;
    }

    if (type === "dispatch_outcome") {
      const task = await Task.findByPk(message.taskId || message.task_id);
      if (!task) {
        sendSocketJson(socket, { type: "error", error: "Task not found." });
        return;
      }
      const assignment = message.assignmentId
        ? await Assignment.findByPk(message.assignmentId)
        : volunteer
          ? await Assignment.findOne({ where: { taskId: task.id, volunteerId: volunteer.id } })
          : null;
      const outcomeRecord = await recordDispatchOutcome({
        task,
        volunteer,
        assignment,
        outcome: message.outcome,
        notes: message.notes,
        correction: message.correction
      });
      sendSocketJson(socket, { type: "dispatch_outcome_recorded", outcomeId: outcomeRecord.id });
      return;
    }

    sendSocketJson(socket, { type: "error", error: "Unknown dispatch WebSocket message type." });
  } catch (error) {
    sendSocketJson(socket, { type: "error", error: error.message || "Dispatch WebSocket action failed." });
  }
}

async function attachDispatchWebSocketServer(httpServer) {
  const webSocketServer = new WebSocketServer({ noServer: true });

  httpServer.on("upgrade", async (request, socket, head) => {
    let pathname = "";
    try {
      pathname = new URL(request.url, "http://localhost").pathname;
    } catch (error) {
      socket.destroy();
      return;
    }

    if (pathname !== DISPATCH_WS_PATH) {
      return;
    }

    if (!appState.databaseReady) {
      socket.write("HTTP/1.1 503 Service Unavailable\r\n\r\n");
      socket.destroy();
      return;
    }

    let user = null;
    try {
      user = await authenticateWebSocket(request);
    } catch (error) {
      socket.write("HTTP/1.1 503 Service Unavailable\r\n\r\n");
      socket.destroy();
      return;
    }
    if (!user) {
      socket.write("HTTP/1.1 401 Unauthorized\r\n\r\n");
      socket.destroy();
      return;
    }

    webSocketServer.handleUpgrade(request, socket, head, async (ws) => {
      try {
        const volunteer =
          user.role === "volunteer" ? await ensureVolunteerProfileForUser(user.id) : user.volunteerProfile || null;
        webSocketServer.emit("connection", ws, request, user, volunteer);
      } catch (error) {
        ws.close(1011, "Dispatch socket initialization failed.");
      }
    });
  });

  webSocketServer.on("connection", (socket, request, user, volunteer) => {
    if (volunteer) {
      const streams = volunteerSocketStreams.get(String(volunteer.id)) || new Set();
      streams.add(socket);
      volunteerSocketStreams.set(String(volunteer.id), streams);
    }

    sendSocketJson(socket, {
      type: "ready",
      userId: user.id,
      role: user.role,
      volunteerId: volunteer?.id || null,
      protocol: {
        location: "volunteer_location_update",
        taskIngest: "task_ingest",
        accept: "accept_task",
        decline: "decline_task",
        outcome: "dispatch_outcome"
      }
    });

    socket.on("message", (rawMessage) => {
      handleDispatchSocketMessage({ socket, user, volunteer, rawMessage });
    });

    socket.on("close", () => {
      if (!volunteer) {
        return;
      }
      const streams = volunteerSocketStreams.get(String(volunteer.id));
      if (!streams) {
        return;
      }
      streams.delete(socket);
      if (!streams.size) {
        volunteerSocketStreams.delete(String(volunteer.id));
      }
    });
  });

  return webSocketServer;
}

module.exports = {
  attachDispatchWebSocketServer
};
