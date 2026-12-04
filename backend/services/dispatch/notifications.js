const { createId } = require("../../lib/values");

const volunteerNotificationStreams = new Map();

const volunteerNotificationBacklog = new Map();

const volunteerSocketStreams = new Map();

function sendVolunteerNotification(volunteerId, payload) {
  const id = String(volunteerId);
  const event = {
    id: createId("notification"),
    createdAt: new Date().toISOString(),
    ...payload
  };
  const backlog = volunteerNotificationBacklog.get(id) || [];
  backlog.push(event);
  volunteerNotificationBacklog.set(id, backlog.slice(-20));

  for (const response of volunteerNotificationStreams.get(id) || []) {
    response.write(`event: dispatch\n`);
    response.write(`data: ${JSON.stringify(event)}\n\n`);
  }

  sendVolunteerSocketMessage(id, "dispatch", event);
  return event;
}

function sendVolunteerSocketMessage(volunteerId, type, payload = {}) {
  const sockets = volunteerSocketStreams.get(String(volunteerId));
  if (!sockets?.size) {
    return 0;
  }

  const message = JSON.stringify({
    type,
    createdAt: new Date().toISOString(),
    ...payload
  });
  let sent = 0;
  for (const socket of sockets) {
    if (socket.readyState === 1) {
      socket.send(message);
      sent += 1;
    }
  }
  return sent;
}

module.exports = {
  sendVolunteerNotification,
  volunteerNotificationBacklog,
  volunteerNotificationStreams,
  volunteerSocketStreams
};
