const { getUserFromRequest } = require("../services/accounts");

async function requireAuth(request, response, next) {
  const user = await getUserFromRequest(request);
  if (!user) {
    response.status(401).json({ error: "Authentication required." });
    return;
  }

  request.user = user;
  next();
}

function requireRole(roles) {
  return (request, response, next) => {
    if (!request.user) {
      response.status(401).json({ error: "Authentication required." });
      return;
    }

    if (!roles.includes(request.user.role)) {
      response.status(403).json({ error: "You do not have access to this route." });
      return;
    }

    next();
  };
}

module.exports = {
  requireAuth,
  requireRole
};
