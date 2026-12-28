package task

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/trust"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

type Match struct {
	Score      float64  `json:"score"`
	Reasons    []string `json:"reasons"`
	DistanceKM *float64 `json:"distanceKm"`
}

// ComputeMatch scores the browser's task and buddy suggestions. Live dispatch
// can layer route travel time on top of its own assignment workflow.
func ComputeMatch(work Work, candidate Candidate, teammates []Candidate) Match {
	return computeMatch(work, candidate, teammates, true)
}

func computeMatch(work Work, candidate Candidate, teammates []Candidate, explain bool) Match {
	profile := work.Routing
	skills := volunteer.SkillCorpus(candidate.Profile)
	skillSet := tokens(skills)
	languageMatches := countTokens(profile.PreferredLanguages, tokens(candidate.Languages))
	skillMatches := countTokens(profile.RequiredSkills, skillSet)
	causes := countTokens(
		append([]string{work.Type, profile.Category}, profile.ContextTags...),
		tokens(candidate.PreferredCauses),
	)
	style := volunteer.NormalizeCommunicationStyle(candidate.CommunicationStyle)
	styleFit := slices.Contains(profile.PreferredCommunicationStyles, style)
	styleComplement := len(teammates) > 0
	teamSkills := make(map[string]bool)
	for _, teammate := range teammates {
		styleComplement = styleComplement && volunteer.NormalizeCommunicationStyle(teammate.CommunicationStyle) != style
		for _, skill := range volunteer.SkillCorpus(teammate.Profile) {
			teamSkills[values.NormalizeToken(skill)] = true
		}
	}
	complementary, unique := 0, 0
	for _, skill := range profile.ComplementarySkills {
		token := values.NormalizeToken(skill)
		if skillSet[token] && !teamSkills[token] {
			complementary++
		}
	}
	for _, skill := range skills {
		if !teamSkills[values.NormalizeToken(skill)] {
			unique++
		}
	}
	medicalRank := volunteer.MedicalTrainingRank(candidate.Profile.MedicalTraining)
	requiredRank := volunteer.MedicalTrainingRank(profile.MinimumMedicalTraining)
	windowMatches := countTokens(profile.TimeWindows, tokens(volunteer.AvailabilitySignals(candidate.Availability)))
	verification := volunteer.BuildVerificationSummary(candidate.Profile)
	distanceKM := taskDistance(work.Coordinates, candidate.Coordinates)
	distance := 15.0
	if distanceKM != nil {
		distance = *distanceKM
	}
	severityBonus := 0.5
	switch work.Severity {
	case "critical":
		severityBonus = 4
	case "urgent":
		severityBonus = 2
	}
	nearWard := work.LocationName != "" && strings.Contains(
		strings.ToLower(candidate.BaseLocation), strings.ToLower(work.LocationName),
	)
	score := float64(skillMatches)*5 + float64(languageMatches)*3 + float64(complementary)*3.5 +
		float64(unique)*0.4 + float64(causes)*1.8 + float64(windowMatches)*1.4 +
		float64(max(medicalRank-requiredRank, 0))*2.5 + severityBonus - distance*0.7 -
		float64(max(requiredRank-medicalRank, 0))*4 - float64(len(verification.Missing))*1.35

	if languageMatches != 0 && work.Type == "medical" {
		score += float64(languageMatches) * 2.2
	}
	if styleFit {
		score += 1.6
	}
	if styleComplement {
		score += 1.2
	}
	if nearWard {
		score += 1.5
	}
	if work.RequiresBuddy() && len(teammates) != 0 {
		score += 2
	}
	if work.ReporterTrust < trust.LowTrustThreshold {
		score -= 8
	}
	score = math.Round(score*100) / 100
	if !explain {
		return Match{Score: score}
	}

	reasons := make([]string, 0, 10)
	if skillMatches != 0 {
		reasons = append(reasons, fmt.Sprintf("%d required skills aligned", skillMatches))
	}
	if languageMatches != 0 {
		reasons = append(reasons, fmt.Sprintf("%d language matches", languageMatches))
	}
	if complementary != 0 {
		reasons = append(reasons, "covers complementary field skills")
	}
	if causes != 0 {
		reasons = append(reasons, "fits the response context")
	}
	if styleFit {
		reasons = append(reasons, "communication style matches the task")
	}
	if styleComplement {
		reasons = append(reasons, "balances the field team communication mix")
	}
	if windowMatches != 0 {
		reasons = append(reasons, "availability lines up with the shift window")
	}
	if medicalRank >= requiredRank && requiredRank != 0 {
		reasons = append(reasons, "medical readiness meets the task threshold")
	}
	if nearWard {
		reasons = append(reasons, "based near the affected ward")
	}
	if verification.Ready {
		reasons = append(reasons, "safety checks ready")
	} else {
		reasons = append(reasons, "missing "+strings.Join(verification.Missing, ", "))
	}
	return Match{Score: score, Reasons: reasons, DistanceKM: roundDistance(distanceKM)}
}

func tokens(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[values.NormalizeToken(item)] = true
	}
	return set
}

func countTokens(targets []string, matches map[string]bool) int {
	count := 0
	for _, target := range targets {
		if matches[values.NormalizeToken(target)] {
			count++
		}
	}
	return count
}

func taskDistance(a, b *geo.Coordinates) *float64 {
	if a == nil || b == nil {
		return nil
	}
	distance, ok := geo.HaversineKM(*a, *b)
	if !ok {
		return nil
	}
	return &distance
}

func roundDistance(distance *float64) *float64 {
	if distance == nil {
		return nil
	}
	rounded := math.Round(*distance*10) / 10
	return &rounded
}

func roundedTaskDistance(a, b *geo.Coordinates) *float64 {
	return roundDistance(taskDistance(a, b))
}
