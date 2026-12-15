package account

import (
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

// AwardedBadges keeps existing badges and appends those earned at the
// updated points, confirmation, and trust thresholds.
func AwardedBadges(existing []string, points, confirmed int, score float64) []string {
	badges := values.NormalizeList(existing)
	for _, rule := range [...]struct {
		badge string
		met   bool
	}{
		{"First Responder", confirmed >= 1},
		{"Pathfinder", points >= 50},
		{"Guardian", score >= 0.9},
		{"Elite Rescuer", points >= 300},
	} {
		if rule.met && !slices.Contains(badges, rule.badge) {
			badges = append(badges, rule.badge)
		}
	}
	return badges
}
