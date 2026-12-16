// Package overview builds the task map, alerts, and dashboard metrics.
package overview

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/timeutil"
)

type Metrics struct {
	WardsLive          int    `json:"wardsLive"`
	OpenNeeds          int    `json:"openNeeds"`
	CriticalClusters   int    `json:"criticalClusters"`
	ResponseCycle      string `json:"responseCycle"`
	VolunteerReadiness string `json:"volunteerReadiness"`
	ActiveVolunteers   int    `json:"activeVolunteers"`
}

func Summarize(work []task.Work, alerts []Alert, volunteers int) Metrics {
	wards := make(map[string]struct{})
	var minutes float64
	covered := 0
	for _, item := range work {
		wards[localityKey(item.LocationName)] = struct{}{}
		if slices.ContainsFunc(item.Assignments, task.Assignment.InProgress) {
			covered++
		}
		created := timeutil.ReadTimestamp(item.CreatedAt, item.UpdatedAt)
		updated := timeutil.ReadTimestamp(item.UpdatedAt, created)
		minutes += max(updated.Sub(created).Minutes(), 10)
	}
	critical := 0
	for _, alert := range alerts {
		if alert.Severity == "critical" {
			critical++
		}
	}
	denominator := float64(max(len(work), 1))
	return Metrics{
		WardsLive: max(1, len(wards)), OpenNeeds: len(work), CriticalClusters: critical,
		ResponseCycle:      strconv.Itoa(int(math.Round(minutes/denominator))) + " min",
		VolunteerReadiness: strconv.Itoa(int(math.Round(float64(covered)*100/denominator))) + "%",
		ActiveVolunteers:   volunteers,
	}
}

func localityKey(name string) string {
	return strings.ToLower(cmp.Or(strings.Join(strings.Fields(name), " "), geo.DefaultLocalityName))
}

type Point struct {
	Latitude  *float64 `json:"lat"`
	Longitude *float64 `json:"lng"`
}

func dashboardPoint(coordinates *geo.Coordinates) Point {
	if coordinates == nil || geo.ValidateCoordinates(*coordinates, "location") != nil {
		return Point{}
	}
	return Point{Latitude: &coordinates.Latitude, Longitude: &coordinates.Longitude}
}

type Issue struct {
	ID               string    `json:"id"`
	Type             string    `json:"type"`
	Severity         string    `json:"severity"`
	Label            string    `json:"label"`
	Updated          string    `json:"updated"`
	UpdatedAt        time.Time `json:"updated_at"`
	NGO              string    `json:"ngo"`
	LocationName     string    `json:"locationName"`
	Coordinates      Point     `json:"coordinates"`
	Latitude         *float64  `json:"lat"`
	Longitude        *float64  `json:"lng"`
	HeatWeight       float64   `json:"heatWeight"`
	EvidenceKeywords []string  `json:"evidenceKeywords"`
	PeopleMention    *int      `json:"peopleMention"`
}

type MapData struct {
	Issues []Issue `json:"issues"`
	Alerts []Alert `json:"alerts"`
}

func (t Trends) Map(work []task.Work, now time.Time) MapData {
	result := MapData{Issues: make([]Issue, 0, len(work)), Alerts: t.Alerts(work, now)}
	for _, item := range work {
		updated := timeutil.ReadTimestamp(item.UpdatedAt, item.CreatedAt)
		point := dashboardPoint(item.Coordinates)
		result.Issues = append(result.Issues, Issue{
			ID: item.ID, Type: item.Type, Severity: item.Severity, Label: item.Title,
			Updated: timeutil.FormatTimeAgo(updated), UpdatedAt: updated,
			NGO: cmp.Or(item.ReporterName, "NGO Desk"), LocationName: item.LocationName,
			Coordinates: point, Latitude: point.Latitude, Longitude: point.Longitude,
			HeatWeight:       roundWeight(t.weight(item.Severity, updated, now)),
			EvidenceKeywords: task.EvidenceKeywords(item.Description, item.Type), PeopleMention: task.PeopleMention(item.Description),
		})
	}
	return result
}
