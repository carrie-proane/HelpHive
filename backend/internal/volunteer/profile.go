// Package volunteer normalizes volunteer profiles for assignment and verification.
package volunteer

import (
	"slices"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

type Profile struct {
	Skills                []string
	TechnicalSkills       []string
	MedicalTraining       string
	GovIDLast4            string
	EmergencyContactName  string
	EmergencyContactPhone string
	VaccinationStatus     string
}

type VerificationSummary struct {
	Ready   bool     `json:"ready"`
	Missing []string `json:"missing"`
}

const (
	trainingNone            = "none"
	trainingFirstAid        = "first_aid"
	trainingCommunityHealth = "community_health"
	trainingNurse           = "nurse"
	trainingDoctor          = "doctor"
)

func NormalizeMedicalTraining(value string) string {
	switch underscoreToken(value) {
	case trainingDoctor, "physician", "mbbs":
		return trainingDoctor
	case trainingNurse, "nursing":
		return trainingNurse
	case trainingCommunityHealth, "health_worker", "anm", "asha":
		return trainingCommunityHealth
	case trainingFirstAid, "emt", "paramedic":
		return trainingFirstAid
	default:
		return trainingNone
	}
}

func MedicalTrainingRank(value string) int {
	levels := [...]string{trainingNone, trainingFirstAid, trainingCommunityHealth, trainingNurse, trainingDoctor}
	return slices.Index(levels[:], NormalizeMedicalTraining(value))
}

func NormalizeCommunicationStyle(value string) string {
	candidate := underscoreToken(value)
	switch candidate {
	case "community_bridge", "calm_reassuring", "directive", "analytical", "translator":
		return candidate
	}

	switch {
	case strings.Contains(candidate, "calm") || strings.Contains(candidate, "reassuring"):
		return "calm_reassuring"
	case strings.Contains(candidate, "direct"):
		return "directive"
	case strings.Contains(candidate, "analysis") || strings.Contains(candidate, "data"):
		return "analytical"
	case strings.Contains(candidate, "translat"):
		return "translator"
	default:
		return "community_bridge"
	}
}

func AvailabilitySignals(value string) []string {
	normalized := values.NormalizeToken(value)
	fullTime := strings.Contains(normalized, "full-time")
	matches := []struct {
		name    string
		matches bool
	}{
		{"morning", strings.Contains(normalized, "morning")},
		{"afternoon", strings.Contains(normalized, "afternoon")},
		{"evening", strings.Contains(normalized, "evening")},
		{"night", strings.Contains(normalized, "night")},
		{"weekend", strings.Contains(normalized, "weekend")},
		{"weekday", strings.Contains(normalized, "weekday")},
		{"afternoon", fullTime || strings.Contains(normalized, "business hours")},
		{"on_call", fullTime || strings.Contains(normalized, "on-call")},
	}
	signals := make([]string, 0, len(matches))
	for _, match := range matches {
		if match.matches {
			signals = append(signals, match.name)
		}
	}
	return values.UniqueValues(signals...)
}

func SkillCorpus(profile Profile) []string {
	items := make([]string, 0, len(profile.Skills)+len(profile.TechnicalSkills))
	items = append(items, profile.Skills...)
	items = append(items, profile.TechnicalSkills...)
	items = append(items, trainingSkills(NormalizeMedicalTraining(profile.MedicalTraining))...)
	return values.UniqueValues(items...)
}

func NormalizePhoneValue(value string) string {
	phone := keepDigits(value, true)
	return phone[:min(len(phone), 16)]
}

func NormalizeGovIDLast4(value string) string {
	digits := keepDigits(value, false)
	return digits[max(0, len(digits)-4):]
}

func NormalizeVaccinationStatus(value string) string {
	switch candidate := values.NormalizeToken(value); candidate {
	case "up_to_date", "partial", "not_disclosed":
		return candidate
	default:
		return "unknown"
	}
}

func BuildVerificationSummary(profile Profile) VerificationSummary {
	missing := make([]string, 0, 4)
	if NormalizeGovIDLast4(profile.GovIDLast4) == "" {
		missing = append(missing, "ID reference")
	}
	if strings.TrimSpace(profile.EmergencyContactName) == "" {
		missing = append(missing, "emergency contact")
	}
	if NormalizePhoneValue(profile.EmergencyContactPhone) == "" {
		missing = append(missing, "emergency phone")
	}
	if NormalizeVaccinationStatus(profile.VaccinationStatus) == "unknown" {
		missing = append(missing, "vaccination status")
	}
	return VerificationSummary{Ready: len(missing) == 0, Missing: missing}
}

func underscoreToken(value string) string {
	return strings.Join(strings.Fields(values.NormalizeToken(value)), "_")
}

func trainingSkills(level string) []string {
	switch level {
	case trainingDoctor:
		return []string{"medical", "triage", "clinical care", "first aid"}
	case trainingNurse:
		return []string{"medical", "triage", "patient support", "first aid"}
	case trainingCommunityHealth:
		return []string{"medical", "triage", "health outreach", "first aid"}
	case trainingFirstAid:
		return []string{"first aid", "medical support"}
	default:
		return nil
	}
}

func keepDigits(value string, allowPlus bool) string {
	return strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || (allowPlus && r == '+') {
			return r
		}
		return -1
	}, value)
}
