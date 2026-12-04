const crypto = require("crypto");
const fsPromises = require("fs/promises");
const multer = require("multer");
const path = require("path");
const { UPLOAD_DIR } = require("../config/paths");

const MAX_SURVEY_UPLOAD_FILES = Number(process.env.MAX_SURVEY_UPLOAD_FILES || 10);

function ensureUploadsDirectory() {
  return fsPromises.mkdir(UPLOAD_DIR, { recursive: true });
}

const uploadStorage = multer.diskStorage({
  destination(request, file, callback) {
    ensureUploadsDirectory()
      .then(() => callback(null, UPLOAD_DIR))
      .catch((error) => callback(error));
  },
  filename(request, file, callback) {
    const extension = path.extname(file.originalname || "") || "";
    callback(null, `${Date.now()}-${crypto.randomUUID()}${extension}`);
  }
});

const upload = multer({
  storage: uploadStorage,
  limits: {
    fileSize: 20 * 1024 * 1024
  }
});

module.exports = {
  MAX_SURVEY_UPLOAD_FILES,
  upload
};
