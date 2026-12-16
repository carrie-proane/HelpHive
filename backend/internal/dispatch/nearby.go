package dispatch

import (
	"errors"
	"math"
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

var (
	ErrVolunteerNotFound = errors.New("volunteer not found")
	ErrVolunteerAccess   = errors.New("this volunteer belongs to another user")
	ErrLocationRequired  = errors.New("a volunteer location is required")
	ErrTaskTaken         = errors.New("this task is already assigned")
	ErrAssignmentMissing = errors.New("assignment not found")
)

type NearbyOptions struct {
	RadiusMeters  float64
	SpeedKMPH     float64
	SortByUrgency bool
}

type NearbyMatch struct {
	SkillMatchLevel     float64 `json:"skillMatchLevel"`
	LanguageMatchLevel  float64 `json:"languageMatchLevel"`
	RouteTimeSeconds    int     `json:"routeTimeSeconds"`
	RouteDistanceMeters int     `json:"routeDistanceMeters"`
	RouteProvider       string  `json:"routeProvider"`
}

type NearbyTask struct {
	task.TaskPayload
	Match NearbyMatch `json:"match"`
}

type AvailabilityUpdate struct {
	Coordinates *geo.Coordinates
	Available   *bool
}

type VolunteerLocation struct {
	ID           string          `json:"id"`
	UserID       string          `json:"userId"`
	Status       string          `json:"status"`
	DispatchMode string          `json:"dispatchMode"`
	Location     geo.Coordinates `json:"location"`
}

type Assignment struct {
	ID          string `json:"id"`
	TaskID      string `json:"taskId"`
	VolunteerID string `json:"volunteerId"`
	Status      string `json:"status"`
}

// EstimateNearby returns the same straight-line travel estimate used by the
// original nearby list before route-engine or Redis integration.
func EstimateNearby(work task.Work, candidate task.Candidate, options NearbyOptions) (NearbyMatch, float64, bool) {
	if work.Coordinates == nil || candidate.Coordinates == nil {
		return NearbyMatch{}, 0, false
	}
	distance, ok := geo.HaversineKM(*work.Coordinates, *candidate.Coordinates)
	meters := distance * 1000
	if !ok || meters > options.RadiusMeters {
		return NearbyMatch{}, 0, false
	}
	skills := overlapFraction(work.Routing.RequiredSkills, volunteer.SkillCorpus(candidate.Profile))
	languages := overlapFraction(work.Routing.PreferredLanguages, candidate.Languages)
	if skills == 0 && languages == 0 {
		return NearbyMatch{}, 0, false
	}
	seconds := max(60, distance/max(1, options.SpeedKMPH)*3600)
	return NearbyMatch{
		SkillMatchLevel:     math.Round(skills*1000) / 1000,
		LanguageMatchLevel:  math.Round(languages*1000) / 1000,
		RouteTimeSeconds:    int(math.Round(seconds)),
		RouteDistanceMeters: int(math.Round(meters)),
		RouteProvider:       "haversine_fallback",
	}, meters, true
}

func overlapFraction(required, offered []string) float64 {
	if len(required) == 0 {
		return 1
	}
	offered = slices.Clone(offered)
	for i := range offered {
		offered[i] = values.NormalizeToken(offered[i])
	}
	matched := 0
	for _, item := range required {
		if slices.Contains(offered, values.NormalizeToken(item)) {
			matched++
		}
	}
	return float64(matched) / float64(len(required))
}
