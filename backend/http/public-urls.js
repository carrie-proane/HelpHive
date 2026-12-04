const { readFirstEnvValue } = require("../config/environment");

function buildPublicOrigin(request) {
  const configuredPublicUrl = readFirstEnvValue("BACKEND_PUBLIC_URL", "REPORT_BASE_URL");
  if (configuredPublicUrl) {
    return configuredPublicUrl.replace(/\/+$/, "");
  }

  const forwardedProto = String(request.get("x-forwarded-proto") || "").trim();
  const protocol = forwardedProto || request.protocol || "https";
  const forwardedHost = String(request.get("x-forwarded-host") || "").trim();
  const host = String(forwardedHost || request.get("host") || request.headers.host || request.hostname || "").trim();
  return host ? `${protocol}://${host}` : "";
}

function buildUploadUrl(request, filename) {
  const normalizedFilename = String(filename || "").trim();
  if (!normalizedFilename) {
    return null;
  }

  const relativePath = `/uploads/${encodeURIComponent(normalizedFilename)}`;
  const origin = buildPublicOrigin(request);
  return origin ? `${origin}${relativePath}` : relativePath;
}

module.exports = {
  buildPublicOrigin,
  buildUploadUrl
};
