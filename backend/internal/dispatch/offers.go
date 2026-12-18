package dispatch

import (
	"math"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

const (
	ModeAutoAssign      = "auto_assign"
	ModeVolunteerChoice = "volunteer_choice"
)

func ParseMode(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ModeAutoAssign:
		return ModeAutoAssign, true
	case ModeVolunteerChoice, "self_assign", "self-assign", "manual":
		return ModeVolunteerChoice, true
	default:
		return "", false
	}
}

type Offer struct {
	ID       string    `json:"id"`
	Type     string    `json:"type"`
	Mode     string    `json:"mode"`
	Task     OfferTask `json:"task"`
	Score    float64   `json:"score"`
	Provider string    `json:"routeProvider"`
}

type OfferTask struct {
	ID                  string           `json:"id"`
	Title               string           `json:"title"`
	Description         string           `json:"description"`
	Severity            string           `json:"severity"`
	LocationName        string           `json:"locationName"`
	Location            *geo.Coordinates `json:"location"`
	RouteTimeSeconds    *int             `json:"routeTimeSeconds"`
	RouteDistanceMeters *int             `json:"routeDistanceMeters"`
}

// ScoreOffer uses the legacy dispatch weights with the nearby fallback ETA.
// The bool is false when the task is out of range or has no skill or language fit.
func ScoreOffer(work task.Work, volunteer task.Candidate, reliability float64, options NearbyOptions) (NearbyMatch, float64, bool) {
	match, _, eligible := EstimateNearby(work, volunteer, options)
	if !eligible {
		return NearbyMatch{}, 0, false
	}
	return match, OfferScore(work, reliability, match), true
}

// OfferScore can also be used after the routing engine refines the ETA.
func OfferScore(work task.Work, reliability float64, match NearbyMatch) float64 {
	urgency := 0.5
	switch work.Severity {
	case "critical":
		urgency = 1
	case "urgent":
		urgency = 0.7
	case "stable":
		urgency = 0.35
	}
	if reliability == 0 {
		reliability = 0.5
	}
	score := 5*match.SkillMatchLevel + 180/float64(max(60, match.RouteTimeSeconds)) + 2*urgency +
		2*reliability + 2*match.LanguageMatchLevel
	return math.Round(score*1000) / 1000
}
