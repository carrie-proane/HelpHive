const h3 = require("h3-js");
const { DISPATCH_H3_RESOLUTION } = require("../../config/dispatch");
const { Volunteer, Task } = require("../../database").models;
const { buildLiveTaskWhere } = require("../../domain/task-rules");
const { assertValidCoordinates, pointToCoordinates } = require("../../lib/coordinates");

const spatialIndex = {
  volunteersByCell: new Map(),
  tasksByCell: new Map(),
  volunteerCells: new Map(),
  taskCells: new Map()
};

function cellForCoordinates(latitude, longitude) {
  const { lat, lng } = assertValidCoordinates(latitude, longitude);
  return h3.latLngToCell(lat, lng, DISPATCH_H3_RESOLUTION);
}

function setSpatialMembership({ kind, id, latitude, longitude, active = true }) {
  const idValue = String(id);
  const cellMap = kind === "volunteer" ? spatialIndex.volunteersByCell : spatialIndex.tasksByCell;
  const reverseMap = kind === "volunteer" ? spatialIndex.volunteerCells : spatialIndex.taskCells;
  const previousCell = reverseMap.get(idValue);

  if (previousCell && cellMap.has(previousCell)) {
    cellMap.get(previousCell).delete(idValue);
    if (cellMap.get(previousCell).size === 0) {
      cellMap.delete(previousCell);
    }
  }

  if (!active) {
    reverseMap.delete(idValue);
    return null;
  }

  const cell = cellForCoordinates(latitude, longitude);
  if (!cellMap.has(cell)) {
    cellMap.set(cell, new Set());
  }
  cellMap.get(cell).add(idValue);
  reverseMap.set(idValue, cell);
  return cell;
}

function serializeSpatialIndex() {
  const serializeMap = (map) =>
    [...map.entries()].map(([cell, ids]) => ({
      cell,
      ids: [...ids]
    }));

  return {
    grid: "h3",
    resolution: DISPATCH_H3_RESOLUTION,
    volunteersByCell: serializeMap(spatialIndex.volunteersByCell),
    tasksByCell: serializeMap(spatialIndex.tasksByCell)
  };
}

async function rebuildSpatialIndex() {
  spatialIndex.volunteersByCell.clear();
  spatialIndex.tasksByCell.clear();
  spatialIndex.volunteerCells.clear();
  spatialIndex.taskCells.clear();

  const [volunteers, tasks] = await Promise.all([
    Volunteer.findAll({ where: { isAvailable: true } }),
    Task.findAll({ where: buildLiveTaskWhere() })
  ]);

  for (const volunteer of volunteers) {
    const coords = pointToCoordinates(volunteer.location);
    if (Number.isFinite(coords.lat) && Number.isFinite(coords.lng)) {
      setSpatialMembership({
        kind: "volunteer",
        id: volunteer.id,
        latitude: coords.lat,
        longitude: coords.lng,
        active: true
      });
    }
  }

  for (const task of tasks) {
    const coords = pointToCoordinates(task.location);
    if (Number.isFinite(coords.lat) && Number.isFinite(coords.lng)) {
      setSpatialMembership({
        kind: "task",
        id: task.id,
        latitude: coords.lat,
        longitude: coords.lng,
        active: !task.isAssigned
      });
    }
  }
}

module.exports = {
  rebuildSpatialIndex,
  serializeSpatialIndex,
  setSpatialMembership
};
