const path = require("path");

const backendDir = path.resolve(__dirname, "..");
const FRONTEND_DIR = path.join(backendDir, "..", "frontend", "public");
const REPORTS_DIR = path.join(backendDir, "generated-reports");
const UPLOAD_DIR = path.join(backendDir, "uploads");
const SEED_DATA_FILE = path.join(backendDir, "data", "db.json");

module.exports = {
  FRONTEND_DIR,
  REPORTS_DIR,
  SEED_DATA_FILE,
  UPLOAD_DIR
};
