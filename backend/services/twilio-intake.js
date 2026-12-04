const twilio = require("twilio");
const { Message } = require("../database").models;
const { createId } = require("../lib/values");

const twilioClient =
  process.env.TWILIO_ACCOUNT_SID && process.env.TWILIO_AUTH_TOKEN
    ? twilio(process.env.TWILIO_ACCOUNT_SID, process.env.TWILIO_AUTH_TOKEN)
    : null;

async function sendTwilioReply(to, body) {
  if (!twilioClient || !process.env.TWILIO_WHATSAPP_FROM) {
    return null;
  }

  return twilioClient.messages.create({
    from: process.env.TWILIO_WHATSAPP_FROM,
    to,
    body
  });
}

async function logMessage({
  phoneNumber = null,
  direction = "incoming",
  fromUser,
  body = "",
  mediaUrl = null
}) {
  await Message.create({
    id: createId("message"),
    phoneNumber,
    direction,
    fromUser,
    body,
    mediaUrl,
    timestamp: new Date()
  });
}

module.exports = {
  logMessage,
  sendTwilioReply
};
