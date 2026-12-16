package overview

import (
	"cmp"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/timeutil"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

type Trends struct {
	DecayPerHour float64
	LookbackDays float64
}

func LoadTrends() Trends {
	return Trends{
		DecayPerHour: trendSetting("SILENT_NEED_DECAY_LAMBDA", 0.08),
		LookbackDays: trendSetting("SILENT_NEED_LOOKBACK_DAYS", 5),
	}
}

func trendSetting(key string, fallback float64) float64 {
	value, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(key)), 64)
	if err != nil || value < 0 || math.IsInf(value, 0) || math.IsNaN(value) {
		return fallback
	}
	return value
}

type Alert struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	Severity      string   `json:"severity"`
	Title         string   `json:"title"`
	LocationName  string   `json:"locationName"`
	Latitude      *float64 `json:"latitude"`
	Longitude     *float64 `json:"longitude"`
	EvidenceCount int      `json:"evidenceCount"`
	WeightedCount float64  `json:"weightedCount"`
	Explanation   string   `json:"explanation"`
	Evidence      []string `json:"evidence"`
}

func (t Trends) Alerts(work []task.Work, now time.Time) []Alert {
	type key struct{ kind, area string }
	type group struct {
		kind, area                    string
		latest                        time.Time
		latestPoint                   time.Time
		location                      *geo.Coordinates
		weight                        float64
		reportCount, people, critical int
		evidence                      []string
	}
	groups := make(map[key]*group)
	for _, item := range work {
		updated := timeutil.ReadTimestamp(item.UpdatedAt, item.CreatedAt)
		if updated.IsZero() || timeutil.HoursSince(updated, now) > t.LookbackDays*24 {
			continue
		}
		area := cmp.Or(strings.TrimSpace(item.LocationName), geo.DefaultLocalityName)
		identity := key{item.Type, localityKey(area)}
		entry := groups[identity]
		if entry == nil {
			entry = &group{kind: item.Type}
			groups[identity] = entry
		}
		if entry.latest.IsZero() || entry.latest.Before(updated) {
			entry.area, entry.latest = area, updated
		}
		if point := item.Coordinates; point != nil && geo.ValidateCoordinates(*point, "location") == nil &&
			(entry.latestPoint.IsZero() || entry.latestPoint.Before(updated)) {
			entry.location, entry.latestPoint = point, updated
		}
		entry.reportCount++
		entry.weight += t.weight(item.Severity, updated, now)
		if people := task.PeopleMention(item.Description); people != nil {
			entry.people += *people
		}
		if item.Severity == "critical" {
			entry.critical++
		}
		entry.evidence = append(entry.evidence, task.EvidenceKeywords(item.Description, item.Type)...)
	}

	result := make([]Alert, 0, len(groups))
	for _, entry := range groups {
		if entry.weight < 2.3 && entry.critical == 0 {
			continue
		}
		severity := "urgent"
		if entry.weight >= 4.2 || entry.critical != 0 {
			severity = "critical"
		}
		explanation := fmt.Sprintf("%d reports in %s over the last %g days", entry.reportCount, entry.area, t.LookbackDays)
		evidence := []string{explanation}
		if entry.people > 0 {
			evidence = append(evidence, fmt.Sprintf("%d people or households referenced in these reports", entry.people))
		}
		if keywords := values.UniqueValues(entry.evidence...); len(keywords) > 0 {
			evidence = append(evidence, "Report keywords: "+strings.Join(keywords[:min(len(keywords), 5)], ", "))
		}
		if entry.critical != 0 {
			evidence = append(evidence, fmt.Sprintf("%d reports marked critical", entry.critical))
		}
		point := dashboardPoint(entry.location)
		identifier := "alert-" + strings.Join(strings.Fields(strings.ToLower(entry.kind+"-"+entry.area)), "-")
		result = append(result, Alert{
			ID: identifier, Type: entry.kind, Severity: severity,
			Title: values.TitleCase(entry.kind) + " pressure rising in " + entry.area, LocationName: entry.area,
			Latitude: point.Latitude, Longitude: point.Longitude, EvidenceCount: entry.reportCount,
			WeightedCount: roundWeight(entry.weight), Explanation: explanation, Evidence: evidence,
		})
	}
	slices.SortFunc(result, func(a, b Alert) int {
		if delta := cmp.Compare(b.WeightedCount, a.WeightedCount); delta != 0 {
			return delta
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return result[:min(len(result), 8)]
}

func (t Trends) weight(severity string, updated, now time.Time) float64 {
	base := 1.0
	switch severity {
	case "critical":
		base = 2.4
	case "urgent":
		base = 1.5
	}
	return base * math.Exp(-t.DecayPerHour*timeutil.HoursSince(updated, now))
}

func roundWeight(weight float64) float64 {
	return math.Round(weight*100) / 100
}
