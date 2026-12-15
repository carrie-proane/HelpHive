package account

import (
	"context"
	"errors"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var ErrForbidden = errors.New("you do not have access to this route")

type LeaderboardEntry struct {
	Rank       int      `json:"rank"`
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Role       string   `json:"role"`
	RoleLabel  string   `json:"roleLabel"`
	Points     int      `json:"points"`
	Badges     []string `json:"badges"`
	TrustScore string   `json:"trustScore"`
}

type TrustMetrics struct {
	Score            float64 `json:"trust_score"`
	ReportsTotal     int     `json:"reports_total"`
	ReportsConfirmed int     `json:"reports_confirmed"`
}

func (s *Sessions) Leaderboard(ctx context.Context) ([]LeaderboardEntry, error) {
	return s.store.Leaderboard(ctx)
}

func (s *Sessions) Trust(ctx context.Context, actor User, targetID string) (TrustMetrics, error) {
	if actor.Role != "admin" {
		return TrustMetrics{}, ErrForbidden
	}
	return s.store.Trust(ctx, targetID)
}

func RoleLabel(role string) string {
	switch role {
	case "volunteer":
		return "Volunteer"
	case "ngo":
		return "NGO Worker"
	case "admin":
		return "Admin"
	case "corporate":
		return "Corporate"
	default:
		return values.TitleCase(role)
	}
}
