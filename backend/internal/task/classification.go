package task

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

// Ordering matters when descriptions contain keywords from several categories.
var needKeywords = []struct {
	kind  string
	words []string
}{
	{"water", []string{"water", "tanker", "refill", "purification", "drinking water", "contaminated well", "well water", "पाणी", "पेयजल", "बोरवेल", "पाण्याची टंचाई"}},
	{"sanitation", []string{"sanitation", "waste", "garbage", "overflow", "drain", "toilet", "cleaning", "कचरा", "गटार", "सांडपाणी", "घाण"}},
	{"volunteer", []string{"volunteer", "helper", "support staff", "community support", "स्वयंसेवक", "सहाय्यक"}},
	{"medical", []string{"medical", "medicine", "doctor", "clinic", "fever", "triage", "hospital", "दवा", "औषध", "उलटी", "दस्त", "illness", "symptoms"}},
	{"food", []string{"food", "ration", "meal", "kitchen", "hunger", "groceries", "राशन", "अन्न", "भोजन"}},
	{"shelter", []string{"shelter", "housing", "roof", "sleeping", "eviction", "आश्रय"}},
	{"education", []string{"school", "education", "student", "supplies", "शाळा"}},
}

var alertEvidence = map[string][]string{
	"water":      {"contaminated", "well", "purification", "diarrhea", "vomiting", "पाणी", "बोरवेल"},
	"sanitation": {"garbage", "overflow", "drain", "waste", "कचरा", "गटार"},
	"medical":    {"fever", "clinic", "medicine", "hospital", "दवा", "उलटी", "दस्त"},
	"food":       {"ration", "meal", "hunger", "अन्न", "राशन"},
	"volunteer":  {"volunteer", "helper", "support", "स्वयंसेवक"},
	"shelter":    {"roof", "sleeping", "eviction", "आश्रय"},
}

var numericMention = regexp.MustCompile(`\b[0-9]{1,4}\b`)

// EvidenceKeywords returns the first four category-specific signals in the report.
func EvidenceKeywords(description, kind string) []string {
	text := strings.ToLower(description)
	evidence := make([]string, 0, 4)
	for _, keyword := range alertEvidence[kind] {
		if strings.Contains(text, keyword) {
			evidence = append(evidence, keyword)
			if len(evidence) == 4 {
				break
			}
		}
	}
	return evidence
}

// PeopleMention preserves the legacy estimate based on the largest number in a report.
func PeopleMention(description string) *int {
	matches := numericMention.FindAllString(description, -1)
	if len(matches) == 0 {
		return nil
	}
	largest := 0
	for _, match := range matches {
		number, _ := strconv.Atoi(match)
		largest = max(largest, number)
	}
	return &largest
}

func InferNeedType(description string) string {
	if kind, ok := MatchNeedType(description); ok {
		return kind
	}
	return "volunteer"
}

// MatchNeedType reports whether the text contains a recognized need signal.
func MatchNeedType(description string) (string, bool) {
	normalized := strings.ToLower(description)
	for _, entry := range needKeywords {
		if strings.TrimSpace(normalized) == entry.kind || containsAny(normalized, entry.words...) {
			return entry.kind, true
		}
	}
	return "", false
}

func NormalizeNeedType(value, description string) string {
	candidate := values.NormalizeToken(value)
	if candidate == "" {
		return InferNeedType(description)
	}
	for _, entry := range needKeywords {
		if candidate == entry.kind {
			return entry.kind
		}
	}
	for _, entry := range needKeywords {
		if strings.Contains(candidate, entry.kind) || containsAny(candidate, entry.words...) {
			return entry.kind
		}
	}
	return InferNeedType(candidate + " " + description)
}

func InferSeverity(description string) string {
	if severity, ok := MatchSeverity(description); ok {
		return severity
	}
	return "urgent"
}

// MatchSeverity recognizes severity cues without assigning a default.
func MatchSeverity(description string) (string, bool) {
	normalized := strings.ToLower(description)
	switch {
	case containsAny(normalized, "critical", "emergency", "urgent help", "immediate", "severe", "no water", "medical emergency"):
		return "critical", true
	case containsAny(normalized, "urgent", "today", "soon", "backlog", "shortage", "delay"):
		return "urgent", true
	case containsAny(normalized, "stable", "routine", "regular", "planned", "follow up"):
		return "stable", true
	default:
		return "", false
	}
}

func NormalizeSeverity(value string) string {
	switch severity := values.NormalizeToken(value); severity {
	case "critical", "urgent", "stable":
		return severity
	default:
		return "stable"
	}
}

func InferPeopleServed(kind, severity string) int {
	base := 22.0
	switch kind {
	case "food":
		base = 28
	case "medical":
		base = 18
	}
	switch severity {
	case "critical":
		return int(math.Round(base * 1.5))
	case "urgent":
		return int(math.Round(base * 1.2))
	default:
		return int(base)
	}
}

func containsAny(text string, keywords ...string) bool {
	for _, keyword := range keywords {
		if strings.Contains(text, keyword) {
			return true
		}
	}
	return false
}
