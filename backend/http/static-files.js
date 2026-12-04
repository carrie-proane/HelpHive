const express = require("express");

function registerStaticFiles(app, { frontendDir, reportsDir, uploadDir }) {
  app.get("/favicon.ico", (request, response) => {
    response.status(204).end();
  });
  app.use("/generated-reports", express.static(reportsDir));
  app.use("/uploads", express.static(uploadDir));
  app.use(express.static(frontendDir));
}

module.exports = registerStaticFiles;
