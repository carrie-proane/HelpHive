package dispatch

import (
	"cmp"
	"errors"
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	h3 "github.com/uber/h3-go/v4"
)

var ErrSpatialResolution = errors.New("H3 resolution must be between 0 and 15")

type SpatialMember struct {
	ID          string
	Coordinates geo.Coordinates
}

type SpatialCell struct {
	Cell string   `json:"cell"`
	IDs  []string `json:"ids"`
}

type SpatialIndex struct {
	Grid             string        `json:"grid"`
	Resolution       int           `json:"resolution"`
	VolunteersByCell []SpatialCell `json:"volunteersByCell"`
	TasksByCell      []SpatialCell `json:"tasksByCell"`
}

// BuildSpatialIndex groups available members in the same H3 cells as the
// original dispatch endpoint. The database snapshot is the source of membership.
func BuildSpatialIndex(resolution int, volunteers, tasks []SpatialMember) (SpatialIndex, error) {
	if resolution < 0 || resolution > h3.MaxResolution {
		return SpatialIndex{}, ErrSpatialResolution
	}
	return SpatialIndex{
		Grid: "h3", Resolution: resolution,
		VolunteersByCell: groupSpatialMembers(volunteers, resolution),
		TasksByCell:      groupSpatialMembers(tasks, resolution),
	}, nil
}

func groupSpatialMembers(members []SpatialMember, resolution int) []SpatialCell {
	groups := make(map[string][]string)
	for _, member := range members {
		point := member.Coordinates
		if geo.ValidateCoordinates(point, "location") != nil {
			continue
		}
		cell, err := h3.LatLngToCell(h3.NewLatLng(point.Latitude, point.Longitude), resolution)
		if err != nil {
			continue
		}
		key := cell.String()
		groups[key] = append(groups[key], member.ID)
	}
	cells := make([]SpatialCell, 0, len(groups))
	for key, ids := range groups {
		slices.Sort(ids)
		cells = append(cells, SpatialCell{Cell: key, IDs: slices.Compact(ids)})
	}
	slices.SortFunc(cells, func(a, b SpatialCell) int { return cmp.Compare(a.Cell, b.Cell) })
	return cells
}
