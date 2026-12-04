function pointFromCoordinates(latitude, longitude) {
  const lat = Number(latitude);
  const lng = Number(longitude);

  if (!Number.isFinite(lat) || !Number.isFinite(lng)) {
    return null;
  }

  return {
    type: "Point",
    coordinates: [lng, lat]
  };
}

function pointToCoordinates(point) {
  if (!point || !Array.isArray(point.coordinates) || point.coordinates.length < 2) {
    return { lat: null, lng: null };
  }

  return {
    lat: Number(point.coordinates[1]),
    lng: Number(point.coordinates[0])
  };
}

function haversineKm(aLat, aLng, bLat, bLng) {
  if ([aLat, aLng, bLat, bLng].some((value) => !Number.isFinite(Number(value)))) {
    return null;
  }

  const toRadians = (value) => (Number(value) * Math.PI) / 180;
  const earthRadiusKm = 6371;
  const dLat = toRadians(Number(bLat) - Number(aLat));
  const dLng = toRadians(Number(bLng) - Number(aLng));
  const sinLat = Math.sin(dLat / 2);
  const sinLng = Math.sin(dLng / 2);
  const a =
    sinLat * sinLat +
    Math.cos(toRadians(aLat)) * Math.cos(toRadians(bLat)) * sinLng * sinLng;
  const c = 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
  return earthRadiusKm * c;
}

function assertValidCoordinates(latitude, longitude, label = "location") {
  const lat = Number(latitude);
  const lng = Number(longitude);

  if (!Number.isFinite(lat) || !Number.isFinite(lng) || lat < -90 || lat > 90 || lng < -180 || lng > 180) {
    const error = new Error(`${label}.lat and ${label}.lng must be valid coordinates.`);
    error.statusCode = 400;
    throw error;
  }

  return { lat, lng };
}

function readLatLngFromBody(body = {}) {
  const nested = body.location && typeof body.location === "object" ? body.location : {};
  const latitude = body.latitude ?? body.lat ?? body.gps_lat ?? nested.latitude ?? nested.lat;
  const longitude = body.longitude ?? body.lng ?? body.gps_lng ?? nested.longitude ?? nested.lng;
  return assertValidCoordinates(latitude, longitude);
}

module.exports = {
  assertValidCoordinates,
  haversineKm,
  pointFromCoordinates,
  pointToCoordinates,
  readLatLngFromBody
};
