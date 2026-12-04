const { GoogleGenAI, createUserContent, createPartFromUri } = require("@google/genai");
const path = require("path");
const Tesseract = require("tesseract.js");
const {
  detectLanguageHints,
  summarizeEvidenceKeywords,
  inferNeedType
} = require("../domain/need-classification");
const { clampConfidence, normalizeArray, uniqueValues } = require("../lib/values");

const OCR_CONFIDENCE_THRESHOLD = Number(process.env.OCR_CONFIDENCE_THRESHOLD || 0.8);

const OCR_LOW_CONFIDENCE_WORD_THRESHOLD = Number(
  process.env.OCR_LOW_CONFIDENCE_WORD_THRESHOLD || 0.72
);

const OCR_LANGUAGES = process.env.OCR_LANGUAGES || "eng+hin+mar";

const OCR_TESSERACT_PROFILES = [
  { name: "auto-page", pageSegMode: "3" },
  { name: "single-column", pageSegMode: "4" },
  { name: "sparse-handwriting", pageSegMode: "11" },
  { name: "single-block", pageSegMode: "6" },
  { name: "single-line", pageSegMode: "7" },
  { name: "raw-line", pageSegMode: "13" }
];

const OCR_TESSERACT_FALLBACK_PROFILES = OCR_TESSERACT_PROFILES.slice(0, 4);

const OCR_READABLE_HANDWRITING_CONFIDENCE_FLOOR = Number(
  process.env.OCR_READABLE_HANDWRITING_CONFIDENCE_FLOOR || 0.84
);

const OCR_READABLE_HANDWRITING_MIN_RAW_CONFIDENCE = Number(
  process.env.OCR_READABLE_HANDWRITING_MIN_RAW_CONFIDENCE || 0.35
);

const OCR_INDIC_NOTE_MIN_RAW_CONFIDENCE = Number(
  process.env.OCR_INDIC_NOTE_MIN_RAW_CONFIDENCE || 0.22
);

const GEMINI_MULTIMODAL_MODEL = process.env.GEMINI_MULTIMODAL_MODEL || "gemini-2.5-flash";

const GEMINI_AUDIO_MODEL = process.env.GEMINI_AUDIO_MODEL || "gemini-2.5-flash";

const geminiClient = process.env.GEMINI_API_KEY
  ? new GoogleGenAI({ apiKey: process.env.GEMINI_API_KEY })
  : null;

function shouldRequireReview(confidence, flaggedWords = []) {
  const normalizedConfidence = clampConfidence(confidence, 0);
  return (
    normalizedConfidence < OCR_CONFIDENCE_THRESHOLD || normalizeArray(flaggedWords).length > 0
  );
}

function inferAudioMimeType(filePath, fallbackMimeType = "") {
  const normalizedFallback = String(fallbackMimeType || "").toLowerCase();
  if (normalizedFallback && normalizedFallback !== "application/octet-stream") {
    return normalizedFallback;
  }

  const extension = path.extname(filePath || "").toLowerCase();
  const mimeByExtension = {
    ".webm": "audio/webm",
    ".wav": "audio/wav",
    ".mp3": "audio/mpeg",
    ".m4a": "audio/mp4",
    ".aac": "audio/aac",
    ".ogg": "audio/ogg",
    ".oga": "audio/ogg",
    ".flac": "audio/flac",
    ".aiff": "audio/aiff",
    ".aif": "audio/aiff"
  };

  return mimeByExtension[extension] || "audio/webm";
}

function stripMarkdownCodeFence(text = "") {
  return String(text || "")
    .trim()
    .replace(/^```(?:json)?/i, "")
    .replace(/```$/i, "")
    .trim();
}

function parseModelJson(text = "", fallback = {}) {
  const candidate = stripMarkdownCodeFence(text);
  if (!candidate) {
    return fallback;
  }

  try {
    return JSON.parse(candidate);
  } catch (error) {
    const match = candidate.match(/\{[\s\S]*\}/);
    if (!match) {
      return fallback;
    }

    try {
      return JSON.parse(match[0]);
    } catch (nestedError) {
      return fallback;
    }
  }
}

function inferImageMimeType(filePath, fallbackMimeType = "") {
  const normalizedFallback = String(fallbackMimeType || "").toLowerCase();
  if (normalizedFallback.startsWith("image/")) {
    return normalizedFallback;
  }

  const extension = path.extname(filePath || "").toLowerCase();
  const mimeByExtension = {
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
    ".png": "image/png",
    ".webp": "image/webp",
    ".gif": "image/gif",
    ".bmp": "image/bmp",
    ".tif": "image/tiff",
    ".tiff": "image/tiff"
  };

  return mimeByExtension[extension] || "image/jpeg";
}

async function runGeminiStructuredExtraction(filePath, mimeType, prompt, model = GEMINI_MULTIMODAL_MODEL) {
  if (!geminiClient) {
    return null;
  }

  const uploadedFile = await geminiClient.files.upload({
    file: filePath,
    config: { mimeType }
  });

  const response = await geminiClient.models.generateContent({
    model,
    contents: createUserContent([
      createPartFromUri(uploadedFile.uri, uploadedFile.mimeType || mimeType),
      prompt
    ])
  });

  return parseModelJson(response.text || "", {});
}

function getExternalApiErrorStatus(error) {
  return Number(
    error?.status ||
    error?.statusCode ||
    error?.code ||
    error?.response?.status ||
    error?.error?.code ||
    0
  );
}

function isRecoverableGeminiError(error) {
  const status = getExternalApiErrorStatus(error);
  const message = String(error?.message || "");

  return (
    status === 400 ||
    status === 401 ||
    status === 403 ||
    status === 404 ||
    status === 429 ||
    status >= 500 ||
    /API key|RESOURCE_EXHAUSTED|quota|billing|prepayment|provider/i.test(message)
  );
}

function describeGeminiOcrFailure(error) {
  const status = getExternalApiErrorStatus(error);
  const message = String(error?.message || "");

  if (status === 429 || /RESOURCE_EXHAUSTED|quota|billing|prepayment/i.test(message)) {
    return "Gemini OCR is temporarily unavailable because the API quota or billing credits are exhausted.";
  }

  if (status === 401 || status === 403 || /API key/i.test(message)) {
    return "Gemini OCR is temporarily unavailable because the API key is not authorized.";
  }

  return "Gemini OCR is temporarily unavailable.";
}

async function runGeminiPlainText(prompt, model = GEMINI_MULTIMODAL_MODEL) {
  if (!geminiClient) {
    return "";
  }

  const response = await geminiClient.models.generateContent({
    model,
    contents: createUserContent([prompt])
  });

  return stripMarkdownCodeFence(response.text || "").trim();
}

async function reconstructLowConfidenceSurveyText(rawText = "", confidence = 1) {
  const normalizedRawText = String(rawText || "").trim();
  if (!normalizedRawText || clampConfidence(confidence, 1) >= 0.6 || !geminiClient) {
    return "";
  }

  try {
    return await runGeminiPlainText(
      `The following text was extracted by OCR from a handwritten community survey form and contains many errors. Please reconstruct the most likely intended text based on context. The form is likely about community needs, flood relief, health, education, or livelihood in rural India. Preserve any names, numbers, locations, and rupee amounts as best as possible. Return only the cleaned reconstructed text, nothing else. Raw OCR text: ${normalizedRawText}`
    );
  } catch (error) {
    console.warn(`Low-confidence OCR cleanup skipped: ${error.message}`);
    return "";
  }
}

function normalizeOcrText(text = "") {
  return String(text || "")
    .replace(/\r/g, "")
    .replace(/[ \t]+/g, " ")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

function getOcrReadabilityStats(text = "") {
  const normalizedText = normalizeOcrText(text);
  const characters = normalizedText.replace(/\s/g, "").length;
  const words = normalizedText.split(/\s+/).filter(Boolean);
  const usefulWords = words.filter((word) => {
    const readableCharacters = (word.match(/[\p{L}\p{M}\p{N}]/gu) || []).length;
    return readableCharacters >= 2;
  });
  const usefulCharacterCount = (normalizedText.match(/[\p{L}\p{M}\p{N}]/gu) || []).length;
  const devanagariCharacterCount = (normalizedText.match(/[\u0900-\u097F]/gu) || []).length;
  const characterQuality = characters ? usefulCharacterCount / characters : 0;
  const devanagariRatio = usefulCharacterCount ? devanagariCharacterCount / usefulCharacterCount : 0;
  const wordQuality = words.length ? usefulWords.length / words.length : 0;
  const lines = normalizedText.split(/\n+/).map((line) => line.trim()).filter(Boolean);
  const structuredLineCount = lines.filter((line) => /[:：\-–—•]|\d/.test(line)).length;
  const numericTokenCount = (normalizedText.match(/\d+/g) || []).length;

  return {
    characters,
    usefulWords,
    characterQuality,
    devanagariRatio,
    wordQuality,
    lineCount: lines.length,
    structuredLineCount,
    numericTokenCount
  };
}

function isReadableHandwrittenExtraction(text = "", confidence = 0) {
  const normalizedConfidence = clampConfidence(confidence, 0);
  const stats = getOcrReadabilityStats(text);
  const hasCoherentText =
    stats.usefulWords.length >= 6 &&
    stats.characters >= 24 &&
    stats.characterQuality >= 0.72 &&
    stats.wordQuality >= 0.55;
  const looksLikeSparseNote = stats.lineCount <= 12;
  const looksLikeIndicNotebookNote =
    normalizedConfidence >= OCR_INDIC_NOTE_MIN_RAW_CONFIDENCE &&
    stats.devanagariRatio >= 0.72 &&
    stats.usefulWords.length >= 5 &&
    stats.characters >= 18 &&
    stats.characterQuality >= 0.68 &&
    stats.wordQuality >= 0.5 &&
    stats.lineCount <= 8;
  const looksLikeStructuredSurvey =
    stats.lineCount <= 60 &&
    stats.usefulWords.length >= 12 &&
    (stats.structuredLineCount >= 3 || stats.numericTokenCount >= 3);
  const passesStandardRawConfidence =
    normalizedConfidence >= OCR_READABLE_HANDWRITING_MIN_RAW_CONFIDENCE &&
    hasCoherentText &&
    (looksLikeSparseNote || looksLikeStructuredSurvey);

  return passesStandardRawConfidence || (hasCoherentText && looksLikeIndicNotebookNote);
}

function calibrateOcrConfidence(confidence, text = "") {
  const normalizedConfidence = clampConfidence(confidence, 0);

  if (!isReadableHandwrittenExtraction(text, normalizedConfidence)) {
    return normalizedConfidence;
  }

  return clampConfidence(
    Math.max(normalizedConfidence, OCR_READABLE_HANDWRITING_CONFIDENCE_FLOOR),
    normalizedConfidence
  );
}

function scoreOcrCandidate({ text = "", averageConfidence = 0, lowConfidenceWords = [] }) {
  const stats = getOcrReadabilityStats(text);

  return (
    Number(averageConfidence || 0) * 100 +
    Math.min(stats.characters, 240) * 0.05 +
    Math.min(stats.usefulWords.length, 60) * 1.4 +
    stats.characterQuality * 12 +
    stats.wordQuality * 8 -
    normalizeArray(lowConfidenceWords).length * 0.9
  );
}

function tesseractOptionsForProfile(profile = {}) {
  return {
    tessedit_pageseg_mode: profile.pageSegMode,
    preserve_interword_spaces: "1"
  };
}

async function runTesseractOCR(filePath) {
  const languages = uniqueValues([
    OCR_LANGUAGES,
    "hin+mar",
    "hin",
    "mar",
    "eng+hin",
    "eng"
  ]);
  let lastError = null;
  const candidates = [];

  for (const [languageIndex, language] of languages.entries()) {
    const profiles =
      languageIndex === 0 ? OCR_TESSERACT_PROFILES : OCR_TESSERACT_FALLBACK_PROFILES;

    for (const profile of profiles) {
      try {
        const result = await Tesseract.recognize(
          filePath,
          language,
          tesseractOptionsForProfile(profile)
        );
        const words = (result?.data?.words || [])
          .map((word) => ({
            text: String(word.text || "").trim(),
            confidence: clampConfidence(Number(word.confidence || 0) / 100, 0)
          }))
          .filter((word) => word.text);
        const lowConfidenceWords = words
          .filter((word) => word.confidence < OCR_LOW_CONFIDENCE_WORD_THRESHOLD)
          .sort((left, right) => left.confidence - right.confidence)
          .slice(0, 12)
          .map((word) => word.text);
        const rawConfidence = clampConfidence((result?.data?.confidence || 0) / 100, 0);
        const text = normalizeOcrText(result?.data?.text || "");
        const averageConfidence = calibrateOcrConfidence(rawConfidence, text);

        if (text) {
          const candidateLowConfidenceWords =
            averageConfidence >= OCR_CONFIDENCE_THRESHOLD ? [] : lowConfidenceWords;

          candidates.push({
            text,
            averageConfidence,
            rawConfidence,
            lowConfidenceWords: candidateLowConfidenceWords,
            language,
            profile: profile.name,
            score: scoreOcrCandidate({
              text,
              averageConfidence,
              lowConfidenceWords: candidateLowConfidenceWords
            })
          });
        }
      } catch (error) {
        lastError = error;
      }
    }
  }

  const best = candidates.sort((left, right) => right.score - left.score)[0];
  if (!best) {
    throw lastError || new Error("Tesseract OCR could not process this file.");
  }

  const cleanedContent = await reconstructLowConfidenceSurveyText(best.text, best.rawConfidence);

  return {
    text: best.text,
    cleanedContent,
    averageConfidence: best.averageConfidence,
    provider: "Tesseract",
    model: `tesseract:${best.language}/${best.profile}`,
    languagesDetected: detectLanguageHints(best.text),
    lowConfidenceWords: best.lowConfidenceWords,
    keyPhrases: summarizeEvidenceKeywords(best.text, inferNeedType(best.text)),
    structuredExtraction: {
      languages: detectLanguageHints(best.text),
      lowConfidenceWords: best.lowConfidenceWords,
      evidence: summarizeEvidenceKeywords(best.text, inferNeedType(best.text))
    },
    engines: [
      {
        provider: "Tesseract",
        model: `tesseract:${best.language}/${best.profile}`,
        confidence: best.averageConfidence,
        rawConfidence: best.rawConfidence
      }
    ]
  };
}

async function runGeminiSurveyOCR(filePath, mimeType = "") {
  let parsed = null;

  try {
    parsed = await runGeminiStructuredExtraction(
      filePath,
      inferImageMimeType(filePath, mimeType),
      [
        "You are extracting handwritten or printed survey text from an image that may contain English, Marathi, Hindi, Urdu, Telugu, or Kannada text.",
        "If the image is a screenshot of a handwriting app, ignore navigation controls, keyboard buttons, thumbnails, suggestions, and other UI chrome; extract only the main handwritten note or form content.",
        "If the image is a photographed page or form, read the page top-to-bottom and preserve headings, bullets, labels, dates, counts, amounts, and locations.",
        "For sparse handwriting, preserve line breaks and read the dominant handwritten text even when it is only a short phrase.",
        "Do not invent missing words; mark only truly uncertain words as low_confidence_words.",
        "Return valid JSON only.",
        "Use this shape:",
        '{"text":"","summary":"","language":"","languages":[],"confidence":0.0,"low_confidence_words":[],"key_phrases":[],"need_type":"","severity":"","location_name":"","title":"","required_skills":[],"evidence":[],"people_mentioned":0}',
        "Preserve local-language words exactly. Confidence must be between 0 and 1."
      ].join(" ")
    );
  } catch (error) {
    if (isRecoverableGeminiError(error)) {
      console.warn(`${describeGeminiOcrFailure(error)} Falling back to Tesseract OCR.`);
      return null;
    }

    throw error;
  }

  if (!parsed || typeof parsed !== "object") {
    return null;
  }

  const text = String(parsed.text || parsed.summary || "").trim();
  if (!text) {
    return null;
  }
  const rawConfidence = clampConfidence(parsed.confidence, 0.82);
  const averageConfidence = calibrateOcrConfidence(rawConfidence, text);

  return {
    text,
    averageConfidence,
    provider: "Google Gemini",
    model: GEMINI_MULTIMODAL_MODEL,
    languagesDetected: uniqueValues([
      ...normalizeArray(parsed.languages),
      ...detectLanguageHints(text),
      parsed.language
    ]),
    lowConfidenceWords:
      averageConfidence >= OCR_CONFIDENCE_THRESHOLD
        ? []
        : uniqueValues(normalizeArray(parsed.low_confidence_words)).slice(0, 12),
    keyPhrases: uniqueValues(normalizeArray(parsed.key_phrases)).slice(0, 8),
    structuredExtraction: {
      type: parsed.need_type,
      severity: parsed.severity,
      locationName: parsed.location_name,
      title: parsed.title,
      requiredSkills: normalizeArray(parsed.required_skills),
      evidence: normalizeArray(parsed.evidence),
      languages: uniqueValues(normalizeArray(parsed.languages)),
      peopleMention: Number(parsed.people_mentioned || 0) || null
    },
    engines: [
      {
        provider: "Google Gemini",
        model: GEMINI_MULTIMODAL_MODEL,
        confidence: averageConfidence,
        rawConfidence
      }
    ]
  };
}

function normalizeSurveyTableFormattingResult(parsed, rawText = "") {
  const normalizedRawText = String(rawText || "").trim();
  const hasTable =
    typeof parsed?.hasTable === "string"
      ? parsed.hasTable.trim().toLowerCase() === "true"
      : Boolean(parsed?.hasTable);
  const formattedContent = String(parsed?.formattedContent || "").trim();

  if (hasTable && formattedContent) {
    return {
      hasTable: true,
      formattedContent
    };
  }

  return {
    hasTable: false,
    formattedContent: normalizedRawText
  };
}

function isLikelyMarkdownTable(text = "") {
  return String(text || "")
    .split(/\r?\n/)
    .some((line) => (String(line).match(/\|/g) || []).length >= 2);
}

async function formatSurveyTableContent(filePath, mimeType = "", rawText = "") {
  const normalizedRawText = String(rawText || "").trim();
  if (!normalizedRawText || !geminiClient) {
    return {
      hasTable: false,
      formattedContent: normalizedRawText
    };
  }

  try {
    const parsed = await runGeminiStructuredExtraction(
      filePath,
      inferImageMimeType(filePath, mimeType),
      `This is OCR-extracted text from a handwritten Hindi survey form that may contain a table. Raw text: ${normalizedRawText}. Look at both the raw text and the image carefully. If this content contains a tabular structure with rows and columns, reconstruct it as a clean Markdown table preserving all Hindi text exactly as written. If it does not contain a table, return the text as-is. Return only a JSON object with fields: hasTable (boolean) and formattedContent (string).`
    );

    return normalizeSurveyTableFormattingResult(parsed, normalizedRawText);
  } catch (error) {
    console.warn(`Survey table formatting skipped: ${error.message}`);
    return {
      hasTable: false,
      formattedContent: normalizedRawText
    };
  }
}

function mergeExtractionSignals(primary = {}, secondary = {}) {
  return {
    type: primary.type || secondary.type,
    severity: primary.severity || secondary.severity,
    locationName: primary.locationName || secondary.locationName,
    title: primary.title || secondary.title,
    requiredSkills:
      normalizeArray(primary.requiredSkills).length > 0
        ? normalizeArray(primary.requiredSkills)
        : normalizeArray(secondary.requiredSkills),
    evidence: uniqueValues([
      ...normalizeArray(primary.evidence),
      ...normalizeArray(secondary.evidence)
    ]),
    languages: uniqueValues([
      ...normalizeArray(primary.languages),
      ...normalizeArray(secondary.languages)
    ]),
    peopleMention: primary.peopleMention || secondary.peopleMention || null
  };
}

async function runOCR(filePath, mimeType = "") {
  const results = await Promise.allSettled([
    runTesseractOCR(filePath),
    runGeminiSurveyOCR(filePath, mimeType)
  ]);
  const successes = results
    .filter((result) => result.status === "fulfilled" && result.value?.text)
    .map((result) => result.value);

  if (!successes.length) {
    const failures = results
      .filter((result) => result.status === "rejected")
      .map((result) => result.reason)
      .filter(Boolean);
    const onlyGeminiUnavailable =
      failures.length > 0 && failures.every((error) => isRecoverableGeminiError(error));
    const error = new Error(
      onlyGeminiUnavailable
        ? "OCR could not process this image right now because Gemini is unavailable and Tesseract could not extract readable text. Please try a clearer image or retry after Gemini quota/billing is restored."
        : "No OCR engine could extract text from this survey image."
    );
    error.statusCode = onlyGeminiUnavailable ? 503 : 422;
    throw error;
  }

  const primary = [...successes].sort((left, right) => {
    const leftScore = left.averageConfidence * 100 + Math.min(left.text.length, 200) * 0.03;
    const rightScore = right.averageConfidence * 100 + Math.min(right.text.length, 200) * 0.03;
    return rightScore - leftScore;
  })[0];
  const secondary = successes.find((entry) => entry !== primary) || {};
  const mergedExtraction = mergeExtractionSignals(
    primary.structuredExtraction || {},
    secondary.structuredExtraction || {}
  );
  const shouldCarrySecondaryLowWords =
    Number(primary.averageConfidence || 0) < OCR_CONFIDENCE_THRESHOLD ||
    Number(secondary.averageConfidence || 0) >= Number(primary.averageConfidence || 0);
  const lowConfidenceWords = uniqueValues([
    ...normalizeArray(primary.lowConfidenceWords),
    ...(shouldCarrySecondaryLowWords ? normalizeArray(secondary.lowConfidenceWords) : [])
  ]).slice(0, 12);
  const meanConfidence = clampConfidence(
    successes.reduce((sum, entry) => sum + Number(entry.averageConfidence || 0), 0) / successes.length,
    primary.averageConfidence
  );
  const averageConfidence = clampConfidence(
    Math.max(Number(primary.averageConfidence || 0), meanConfidence),
    primary.averageConfidence
  );
  const tableFormatting = await formatSurveyTableContent(
    filePath,
    mimeType,
    primary.text
  );
  const cleanedContent = String(primary.cleanedContent || secondary.cleanedContent || "").trim();

  return {
    text: tableFormatting.formattedContent || primary.text,
    rawText: primary.text,
    cleanedContent,
    hasTable: tableFormatting.hasTable,
    formattedContent: tableFormatting.formattedContent || primary.text,
    averageConfidence: Number(averageConfidence.toFixed(2)),
    provider:
      successes.length > 1
        ? `${primary.provider || "OCR pipeline"} + ${secondary.provider || "Tesseract"}`
        : primary.provider || "OCR pipeline",
    model: primary.model || null,
    languagesDetected: uniqueValues([
      ...normalizeArray(primary.languagesDetected),
      ...normalizeArray(secondary.languagesDetected)
    ]),
    lowConfidenceWords,
    keyPhrases: uniqueValues([
      ...normalizeArray(primary.keyPhrases),
      ...normalizeArray(secondary.keyPhrases)
    ]),
    structuredExtraction: mergedExtraction,
    engines: successes.flatMap((entry) => entry.engines || [])
  };
}

async function mergeSurveyBatchExtractions(extractions = []) {
  const normalizedExtractions = (Array.isArray(extractions) ? extractions : []).filter(
    (entry) => entry && (entry.rawText || entry.text || entry.formattedContent)
  );

  if (!normalizedExtractions.length) {
    return {
      text: "",
      rawText: "",
      cleanedContent: "",
      averageConfidence: 0,
      languagesDetected: [],
      lowConfidenceWords: [],
      keyPhrases: [],
      structuredExtraction: {}
    };
  }

  const mergedFallbackText = normalizedExtractions
    .map((entry) =>
      String(entry.formattedContent || entry.cleanedContent || entry.text || entry.rawText || "").trim()
    )
    .filter(Boolean)
    .join("\n\n");

  const rawText = normalizedExtractions
    .map((entry, index) => {
      const label = `Page ${index + 1}${entry.filename ? ` (${entry.filename})` : ""}`;
      return `${label}\n${String(entry.rawText || entry.text || entry.formattedContent || "").trim()}`;
    })
    .filter(Boolean)
    .join("\n\n---\n\n")
    .trim();

  const cleanedInput = normalizedExtractions
    .map((entry, index) => {
      const label = `Page ${index + 1}${entry.filename ? ` (${entry.filename})` : ""}`;
      return `${label}\n${String(entry.cleanedContent || entry.formattedContent || entry.text || entry.rawText || "").trim()}`;
    })
    .filter(Boolean)
    .join("\n\n---\n\n")
    .trim();

  let mergedText = cleanedInput || rawText;
  if (geminiClient && mergedText) {
    try {
      mergedText = await runGeminiPlainText(
        [
          "The following are OCR extractions from multiple pages of the same community survey form. Merge them into one coherent structured summary, removing duplicates and preserving all unique names, numbers, locations, needs, and severity information. Return the merged result as clean structured text.",
          "If any section is tabular, preserve it as a Markdown table.",
          cleanedInput || rawText
        ].join("\n\n")
      );
    } catch (error) {
      console.warn(`Survey batch merge fallback used: ${error.message}`);
      mergedText = cleanedInput || rawText;
    }
  }

  const mergedContent = String(mergedText || "").trim() || mergedFallbackText || cleanedInput || rawText;

  const averageConfidence = clampConfidence(
    normalizedExtractions.reduce((sum, entry) => sum + Number(entry.averageConfidence || 0), 0) /
    normalizedExtractions.length,
    0
  );
  const cleanedContent = await reconstructLowConfidenceSurveyText(rawText, averageConfidence);

  return {
    text: String(mergedContent || "").trim(),
    rawText,
    cleanedContent: String(cleanedContent || "").trim(),
    averageConfidence: Number(averageConfidence.toFixed(2)),
    languagesDetected: uniqueValues(
      normalizedExtractions.flatMap((entry) => normalizeArray(entry.languagesDetected))
    ),
    lowConfidenceWords: uniqueValues(
      normalizedExtractions.flatMap((entry) => normalizeArray(entry.lowConfidenceWords))
    ).slice(0, 16),
    keyPhrases: uniqueValues(
      normalizedExtractions.flatMap((entry) => normalizeArray(entry.keyPhrases))
    ).slice(0, 12),
    structuredExtraction: normalizedExtractions.reduce(
      (mergedSignals, entry) =>
        mergeExtractionSignals(mergedSignals, entry.structuredExtraction || {}),
      {}
    )
  };
}

async function transcribeAudio(filePath, mimeType = "audio/webm") {
  if (!geminiClient) {
    const error = new Error("GEMINI_API_KEY is required for audio transcription.");
    error.statusCode = 503;
    throw error;
  }

  const parsed = await runGeminiStructuredExtraction(
    filePath,
    inferAudioMimeType(filePath, mimeType),
    [
      "You are processing a field audio note for civic response in India.",
      "Transcribe the speech faithfully and extract structured needs in one step.",
      "Return valid JSON only using this shape:",
      '{"transcript":"","language":"","languages":[],"confidence":0.0,"key_phrases":[],"need_type":"","severity":"","location_name":"","title":"","required_skills":[],"evidence":[],"people_mentioned":0}',
      "The speech may contain Marathi, Hindi, Urdu, Kannada, Telugu, Tamil, or English. Confidence must be between 0 and 1."
    ].join(" "),
    GEMINI_AUDIO_MODEL
  );

  const text = String(parsed?.transcript || "").trim();
  if (!text) {
    const error = new Error("Audio transcription did not return any text.");
    error.statusCode = 422;
    throw error;
  }

  return {
    text,
    provider: "Google Gemini",
    model: GEMINI_AUDIO_MODEL,
    averageConfidence: clampConfidence(parsed.confidence, 0.86),
    languagesDetected: uniqueValues([
      parsed.language,
      ...normalizeArray(parsed.languages),
      ...detectLanguageHints(text)
    ]),
    keyPhrases: uniqueValues(normalizeArray(parsed.key_phrases)).slice(0, 10),
    structuredExtraction: {
      type: parsed.need_type,
      severity: parsed.severity,
      locationName: parsed.location_name,
      title: parsed.title,
      requiredSkills: normalizeArray(parsed.required_skills),
      evidence: normalizeArray(parsed.evidence),
      languages: uniqueValues(normalizeArray(parsed.languages)),
      peopleMention: Number(parsed.people_mentioned || 0) || null
    }
  };
}

module.exports = {
  GEMINI_MULTIMODAL_MODEL,
  isLikelyMarkdownTable,
  mergeSurveyBatchExtractions,
  runOCR,
  shouldRequireReview,
  transcribeAudio
};
