const fs = require("fs");
const path = require("path");
const dotenv = require("dotenv");

const ENV_FILE_CANDIDATES = [
  path.join(__dirname, "..", ".env"),
  path.join(__dirname, "..", "..", ".env")
];

function loadLocalEnvironment() {
  for (const envFilePath of ENV_FILE_CANDIDATES) {
    if (fs.existsSync(envFilePath)) {
      dotenv.config({ path: envFilePath, override: false });
    }
  }
}

function isRunningInDocker() {
  return fs.existsSync("/.dockerenv");
}

function isProductionRuntime() {
  return (
    process.env.NODE_ENV === "production" ||
    Boolean(process.env.K_SERVICE) ||
    Boolean(process.env.GOOGLE_CLOUD_PROJECT)
  );
}

function readFirstEnvValue(...names) {
  for (const name of names) {
    const value = process.env[name];
    if (typeof value === "string" && value.trim()) {
      return value.trim();
    }
  }

  return "";
}

module.exports = {
  isProductionRuntime,
  isRunningInDocker,
  loadLocalEnvironment,
  readFirstEnvValue
};
