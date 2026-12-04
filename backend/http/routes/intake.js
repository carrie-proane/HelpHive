const path = require("path");
const { Op } = require("sequelize");
const { IntakeSession, User } = require("../../database").models;
const {
  detectLocation,
  inferNeedType,
  inferSeverity,
  buildTaskRoutingProfile,
  buildTaskTitle,
  MAP_REFRESH_CENTER,
  inferPeopleServed,
  extractNeedSignals
} = require("../../domain/need-classification");
const TASK_STATUS = require("../../domain/task-status");
const { requireAuth, requireRole } = require("../auth");
const { buildUploadUrl } = require("../public-urls");
const { upload, MAX_SURVEY_UPLOAD_FILES } = require("../uploads");
const { createId, titleCase } = require("../../lib/values");
const {
  runOCR,
  shouldRequireReview,
  mergeSurveyBatchExtractions,
  isLikelyMarkdownTable,
  GEMINI_MULTIMODAL_MODEL,
  transcribeAudio
} = require("../../services/ocr");
const { createReviewIfNeeded } = require("../../services/reviews");
const { createTaskRecord } = require("../../services/tasks");
const { logMessage, sendTwilioReply } = require("../../services/twilio-intake");

function registerIntakeRoutes(app) {
  app.post("/api/whatsapp", async (request, response, next) => {
    try {
      const from = String(request.body.From || "").trim();
      const body = String(request.body.Body || "").trim();
      const mediaUrl = request.body.MediaUrl0 || null;
      const latitude = request.body.Latitude ? Number(request.body.Latitude) : null;
      const longitude = request.body.Longitude ? Number(request.body.Longitude) : null;

      await logMessage({
        phoneNumber: from,
        direction: "incoming",
        fromUser: from,
        body,
        mediaUrl
      });

      let session = await IntakeSession.findOne({ where: { phoneNumber: from } });
      if (!session) {
        session = await IntakeSession.create({
          id: createId("session"),
          phoneNumber: from,
          step: "awaiting_location",
          pendingPayload: {}
        });
      }

      let reply =
        "Welcome to HelpHive. Please share the locality first, or send a WhatsApp location pin so we can start the intake.";
      const ngoUser =
        (await User.findOne({ where: { role: "ngo" }, order: [["name", "ASC"]] })) ||
        (await User.findOne({ where: { role: "admin" }, order: [["name", "ASC"]] }));

      if (/restart|start over|reset/i.test(body)) {
        await session.update({
          step: "awaiting_location",
          pendingPayload: {},
          lastInboundAt: new Date()
        });
        reply = "The intake has been reset. Share the locality or a location pin to begin again.";
      } else if (session.step === "awaiting_location") {
        const location =
          Number.isFinite(latitude) && Number.isFinite(longitude)
            ? {
              name: request.body.Address || request.body.Label || "Pinned location",
              lat: latitude,
              lng: longitude,
              ngo: detectLocation(request.body.Address || request.body.Label || "").ngo
            }
            : detectLocation(body, "", { allowDefault: false });

        if (!location?.name) {
          reply = "I couldn't identify the area yet. Please send the locality name, like Kothrud or Pimpri.";
        } else {
          await session.update({
            step: "awaiting_need_type",
            pendingPayload: {
              locationName: location.name,
              latitude: location.lat,
              longitude: location.lng,
              ngoName: location.ngo
            },
            lastInboundAt: new Date()
          });
          reply =
            "Thanks. What kind of need is this: water, sanitation, food, medical, volunteer, or shelter?";
        }
      } else if (session.step === "awaiting_need_type") {
        const type = inferNeedType(body);
        if (!type) {
          reply = "Please reply with a need type like water, sanitation, food, medical, volunteer, or shelter.";
        } else {
          await session.update({
            step: "awaiting_severity",
            pendingPayload: {
              ...(session.pendingPayload || {}),
              type
            },
            lastInboundAt: new Date()
          });
          reply = "Got it. How severe is this right now: critical, urgent, or stable?";
        }
      } else if (session.step === "awaiting_severity") {
        const severity = inferSeverity(body);
        const pending = session.pendingPayload || {};
        const ngoDesk =
          ngoUser ||
          (await User.findOne({
            where: {
              role: {
                [Op.in]: ["ngo", "admin"]
              }
            },
            order: [["name", "ASC"]]
          }));

        const taskContext = buildTaskRoutingProfile({
          type: pending.type || "volunteer",
          severity,
          description: `WhatsApp intake from ${from}: ${body}`,
          locationName: pending.locationName || "Pune"
        });

        const task = await createTaskRecord({
          ngoUserId: ngoDesk.id,
          source: "whatsapp",
          description: `WhatsApp intake from ${from}: ${body}`,
          extractedText: body,
          title: buildTaskTitle(pending.type || "volunteer", pending.locationName || "Pune"),
          type: pending.type || "volunteer",
          severity,
          locationName: pending.locationName || "Pune",
          latitude: pending.latitude || MAP_REFRESH_CENTER.lat,
          longitude: pending.longitude || MAP_REFRESH_CENTER.lng,
          requiredSkills: taskContext.requiredSkills,
          complementarySkills: taskContext.complementarySkills,
          preferredLanguages: taskContext.preferredLanguages,
          preferredCommunicationStyles: taskContext.preferredCommunicationStyles,
          contextTags: taskContext.contextTags,
          minimumMedicalTraining: taskContext.minimumMedicalTraining,
          category: taskContext.category,
          timeWindows: taskContext.timeWindows,
          peopleServed: inferPeopleServed(pending.type || "volunteer", severity)
        });

        await session.update({
          step: "awaiting_location",
          pendingPayload: {},
          lastInboundAt: new Date()
        });

        reply = `Thanks. I created ${task.title} with ${titleCase(severity)} severity. Reply again with a locality if you want to log another need.`;
      }

      try {
        await sendTwilioReply(from, reply);
      } catch (twilioError) {
        console.warn("Twilio send failed:", twilioError.message);
      }

      await logMessage({
        phoneNumber: from,
        direction: "outgoing",
        fromUser: process.env.TWILIO_WHATSAPP_FROM || "kindred-whatsapp-bot",
        body: reply
      });

      response.json({ ok: true, reply });
    } catch (error) {
      next(error);
    }
  });

  app.post(
    "/api/surveys",
    requireAuth,
    requireRole(["ngo", "admin"]),
    upload.array("image", MAX_SURVEY_UPLOAD_FILES),
    async (request, response, next) => {
      try {
        const files = Array.isArray(request.files) ? request.files : [];
        if (!files.length) {
          response.status(400).json({ error: "Please upload at least one survey image." });
          return;
        }

        const batchImageUrls = files.map((file) => buildUploadUrl(request, file.filename)).filter(Boolean);
        const results = [];
        const successfulExtractions = [];
        let processedCount = 0;
        let passedCount = 0;
        let failedCount = 0;

        for (const file of files) {
          const filename = file.originalname || file.filename || path.basename(file.path || "");
          const imageUrl = buildUploadUrl(request, file.filename);

          try {
            const ocr = await runOCR(file.path, file.mimetype || "");
            const capturedClearly = !shouldRequireReview(ocr.averageConfidence, ocr.lowConfidenceWords);
            processedCount += 1;
            if (capturedClearly) {
              passedCount += 1;
            }

            successfulExtractions.push({
              ...ocr,
              filename,
              imageUrl
            });
            results.push({
              filename,
              imageUrl,
              imageUrls: batchImageUrls,
              ocr,
              capturedClearly
            });
          } catch (error) {
            failedCount += 1;
            results.push({
              filename,
              imageUrl,
              imageUrls: batchImageUrls,
              capturedClearly: false,
              error: error.message || "Survey image could not be processed."
            });
          }
        }

        if (!successfulExtractions.length) {
          const error = new Error("No survey images could be processed from this upload.");
          error.statusCode = 422;
          throw error;
        }

        const mergedBatch = await mergeSurveyBatchExtractions(successfulExtractions);
        const mergedContent = String(mergedBatch.text || "").trim();
        console.log("Merged content:", mergedContent);
        const routingText = mergedBatch.rawText || mergedBatch.text || "";
        const displayText = mergedBatch.cleanedContent || mergedContent || routingText;
        const parsed = extractNeedSignals(displayText, mergedBatch.structuredExtraction || {});
        const needsReview = shouldRequireReview(mergedBatch.averageConfidence, mergedBatch.lowConfidenceWords);
        const task = await createTaskRecord({
          ngoUserId: request.user.id,
          source: "ocr",
          status: needsReview ? TASK_STATUS.PENDING_REVIEW : TASK_STATUS.OPEN,
          description: displayText || "OCR survey intake",
          extractedText: displayText,
          title: parsed.title,
          type: parsed.type,
          severity: parsed.severity,
          locationName: parsed.locationName,
          latitude: parsed.latitude,
          longitude: parsed.longitude,
          requiredSkills: parsed.requiredSkills,
          complementarySkills: parsed.complementarySkills,
          preferredLanguages: parsed.preferredLanguages,
          preferredCommunicationStyles: parsed.preferredCommunicationStyles,
          contextTags: parsed.contextTags,
          minimumMedicalTraining: parsed.minimumMedicalTraining,
          category: parsed.category,
          timeWindows: parsed.timeWindows,
          peopleServed: inferPeopleServed(parsed.type, parsed.severity),
          mediaUrl: batchImageUrls[0] || null
        });

        const review = await createReviewIfNeeded({
          taskId: task.id,
          source: "ocr",
          rawText: displayText,
          rawExtractedText: routingText,
          cleanedContent: mergedBatch.cleanedContent,
          formattedContent: mergedContent,
          hasTable: isLikelyMarkdownTable(mergedContent),
          confidence: mergedBatch.averageConfidence,
          suggestedType: parsed.type,
          suggestedSeverity: parsed.severity,
          suggestedLocation: parsed.locationName,
          flaggedWords: mergedBatch.lowConfidenceWords,
          evidence: parsed.evidence,
          pipeline: {
            provider: "OCR batch merge",
            model: GEMINI_MULTIMODAL_MODEL,
            engines: successfulExtractions.flatMap((entry) => entry.engines || []),
            keyPhrases: mergedBatch.keyPhrases
          },
          languages: mergedBatch.languagesDetected,
          imageUrl: batchImageUrls[0] || null,
          imageUrls: batchImageUrls
        });

        response.status(201).json({
          summary: {
            submittedCount: files.length,
            processedCount,
            passedCount,
            flaggedCount: review ? 1 : 0,
            failedCount
          },
          task: {
            id: task.id,
            title: task.title,
            type: task.type,
            severity: task.severity,
            locationName: task.locationName,
            needsReview: Boolean(review)
          },
          merged: {
            text: mergedContent,
            rawText: mergedBatch.rawText,
            cleanedContent: mergedBatch.cleanedContent,
            formattedContent: mergedContent,
            averageConfidence: mergedBatch.averageConfidence,
            languagesDetected: mergedBatch.languagesDetected,
            keyPhrases: mergedBatch.keyPhrases
          },
          reviewId: review?.id || null,
          results
        });
      } catch (error) {
        next(error);
      }
    }
  );

  app.post(
    "/api/voice",
    requireAuth,
    requireRole(["ngo", "admin"]),
    upload.single("audio"),
    async (request, response, next) => {
      try {
        if (!request.file) {
          response.status(400).json({ error: "Please upload an audio file." });
          return;
        }

        const transcript = await transcribeAudio(request.file.path, request.file.mimetype || "audio/webm");
        const parsed = extractNeedSignals(transcript.text, transcript.structuredExtraction || {});
        const needsReview = shouldRequireReview(transcript.averageConfidence, []);
        const task = await createTaskRecord({
          ngoUserId: request.user.id,
          source: "voice",
          status: needsReview ? TASK_STATUS.PENDING_REVIEW : TASK_STATUS.OPEN,
          description: transcript.text,
          extractedText: transcript.text,
          title: parsed.title,
          type: parsed.type,
          severity: parsed.severity,
          locationName: parsed.locationName,
          latitude: parsed.latitude,
          longitude: parsed.longitude,
          requiredSkills: parsed.requiredSkills,
          complementarySkills: parsed.complementarySkills,
          preferredLanguages: parsed.preferredLanguages,
          preferredCommunicationStyles: parsed.preferredCommunicationStyles,
          contextTags: parsed.contextTags,
          minimumMedicalTraining: parsed.minimumMedicalTraining,
          category: parsed.category,
          timeWindows: parsed.timeWindows,
          peopleServed: inferPeopleServed(parsed.type, parsed.severity)
        });

        const review = await createReviewIfNeeded({
          taskId: task.id,
          source: "voice",
          rawText: transcript.text,
          confidence: transcript.averageConfidence,
          suggestedType: parsed.type,
          suggestedSeverity: parsed.severity,
          suggestedLocation: parsed.locationName,
          flaggedWords: [],
          evidence: parsed.evidence,
          pipeline: {
            provider: transcript.provider,
            model: transcript.model,
            keyPhrases: transcript.keyPhrases
          },
          languages: transcript.languagesDetected
        });

        response.status(201).json({
          transcript,
          need: {
            id: task.id,
            title: task.title,
            type: task.type,
            severity: task.severity,
            locationName: task.locationName,
            needsReview: Boolean(review)
          },
          reviewId: review?.id || null
        });
      } catch (error) {
        next(error);
      }
    }
  );

  app.post("/api/manual-need", requireAuth, requireRole(["ngo", "admin"]), async (request, response, next) => {
    try {
      const description = String(request.body.description || "").trim();
      if (!description) {
        response.status(400).json({ error: "Please describe the need." });
        return;
      }

      const parsed = extractNeedSignals(description);
      const task = await createTaskRecord({
        ngoUserId: request.user.id,
        source: "manual",
        description,
        title: parsed.title,
        type: parsed.type,
        severity: parsed.severity,
        locationName: parsed.locationName,
        latitude: parsed.latitude,
        longitude: parsed.longitude,
        requiredSkills: parsed.requiredSkills,
        complementarySkills: parsed.complementarySkills,
        preferredLanguages: parsed.preferredLanguages,
        preferredCommunicationStyles: parsed.preferredCommunicationStyles,
        contextTags: parsed.contextTags,
        minimumMedicalTraining: parsed.minimumMedicalTraining,
        category: parsed.category,
        timeWindows: parsed.timeWindows,
        peopleServed: inferPeopleServed(parsed.type, parsed.severity)
      });

      response.status(201).json({
        need: {
          id: task.id,
          title: task.title,
          description: task.description,
          type: task.type,
          severity: task.severity
        }
      });
    } catch (error) {
      next(error);
    }
  });
}

module.exports = registerIntakeRoutes;
