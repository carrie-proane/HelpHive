const { Review, Task } = require("../database").models;
const { sequelize } = require("../database");
const TASK_STATUS = require("../domain/task-status");
const { clampConfidence, createId, uniqueValues, normalizeArray } = require("../lib/values");
const { shouldRequireReview } = require("./ocr");

async function createReviewIfNeeded({
  taskId,
  source,
  rawText,
  rawExtractedText = "",
  cleanedContent = "",
  formattedContent = "",
  hasTable = false,
  confidence,
  suggestedType,
  suggestedSeverity,
  suggestedLocation,
  flaggedWords = [],
  evidence = [],
  pipeline = {},
  languages = [],
  imageUrl = null,
  imageUrls = []
}) {
  const normalizedConfidence = clampConfidence(confidence, 0);
  const requiresReview = shouldRequireReview(normalizedConfidence, flaggedWords);

  if (!requiresReview) {
    return null;
  }

  return Review.create({
    id: createId("review"),
    taskId,
    source,
    rawText,
    confidence: Number(normalizedConfidence.toFixed(2)),
    suggestedType,
    suggestedSeverity,
    suggestedLocation,
    status: "pending",
    correctedPayload: {
      flaggedWords: uniqueValues(normalizeArray(flaggedWords)),
      evidence: uniqueValues(normalizeArray(evidence)),
      pipeline,
      languages: uniqueValues(normalizeArray(languages)),
      imageUrl: imageUrl || null,
      imageUrls: uniqueValues(normalizeArray(imageUrls)),
      rawExtractedText: String(rawExtractedText || "").trim(),
      cleaned_content: String(cleanedContent || "").trim(),
      formattedContent: String(formattedContent || rawText || "").trim(),
      hasTable: Boolean(hasTable),
      trainingStatus: "pending_annotation"
    }
  });
}

async function buildReviewQueue() {
  const reviews = await Review.findAll({
    where: {
      status: "pending"
    },
    include: [{ model: Task, as: "task" }],
    order: sequelize.literal('"Review"."created_at" DESC')
  });

  return reviews
    .filter((review) => review.task && review.task.status === TASK_STATUS.PENDING_REVIEW)
    .map((review) => ({
      id: review.id,
      taskId: review.taskId,
      source: review.source,
      title: review.task.title,
      description: review.task.description,
      severity: review.task.severity,
      locationName: review.task.locationName,
      confidence: Number(review.confidence),
      rawText: review.rawText || "",
      raw_content: review.correctedPayload?.rawExtractedText || review.rawText || "",
      rawExtractedText: review.correctedPayload?.rawExtractedText || "",
      cleanedContent: review.correctedPayload?.cleaned_content || "",
      cleaned_content: review.correctedPayload?.cleaned_content || "",
      formattedContent:
        review.correctedPayload?.formattedContent ||
        review.rawText ||
        review.task.description,
      hasTable: Boolean(review.correctedPayload?.hasTable),
      correctedText:
        review.correctedPayload?.correctedText ||
        review.correctedPayload?.cleaned_content ||
        review.correctedPayload?.description ||
        review.task.description,
      flaggedWords: review.correctedPayload?.flaggedWords || [],
      evidence: review.correctedPayload?.evidence || [],
      pipeline: review.correctedPayload?.pipeline || {},
      languages: review.correctedPayload?.languages || [],
      imageUrl: review.correctedPayload?.imageUrl || null,
      image_url: review.correctedPayload?.imageUrl || null,
      imageUrls: review.correctedPayload?.imageUrls || [],
      image_urls: review.correctedPayload?.imageUrls || []
    }));
}

module.exports = {
  buildReviewQueue,
  createReviewIfNeeded
};
