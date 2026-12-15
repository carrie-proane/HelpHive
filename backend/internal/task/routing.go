package task

import (
	"cmp"
	"slices"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

type RoutingProfile struct {
	Category                     string
	RequiredSkills               []string
	ComplementarySkills          []string
	PreferredLanguages           []string
	PreferredCommunicationStyles []string
	ContextTags                  []string
	MinimumMedicalTraining       string
	TimeWindows                  []string
}

var routingBlueprints = map[string]RoutingProfile{
	"water": {
		Category: "infrastructure", RequiredSkills: []string{"logistics", "community outreach"},
		ComplementarySkills:          []string{"route planning", "field assessment", "community translation"},
		ContextTags:                  []string{"water access", "household support", "last-mile delivery"},
		PreferredCommunicationStyles: []string{"community_bridge", "calm_reassuring"},
		TimeWindows:                  []string{"morning", "afternoon"},
	},
	"sanitation": {
		Category: "public_health", RequiredSkills: []string{"logistics", "community outreach"},
		ComplementarySkills:          []string{"documentation", "local translation", "route planning"},
		ContextTags:                  []string{"hygiene", "waste clearing", "resident coordination"},
		PreferredCommunicationStyles: []string{"directive", "community_bridge"},
		TimeWindows:                  []string{"morning", "afternoon"},
	},
	"volunteer": {
		Category: "operations", RequiredSkills: []string{"logistics", "meal distribution"},
		ComplementarySkills:          []string{"coordination", "team leading", "data collection"},
		ContextTags:                  []string{"surge support", "shift coverage"},
		PreferredCommunicationStyles: []string{"community_bridge", "directive"},
		TimeWindows:                  []string{"evening", "weekend"},
	},
	"medical": {
		Category: "health", RequiredSkills: []string{"medical", "triage", "community outreach"},
		ComplementarySkills:          []string{"local translation", "logistics", "data collection"},
		ContextTags:                  []string{"health response", "triage", "medication support"},
		PreferredCommunicationStyles: []string{"calm_reassuring", "directive"},
		MinimumMedicalTraining:       "community_health", TimeWindows: []string{"morning", "on_call"},
	},
	"food": {
		Category: "nutrition", RequiredSkills: []string{"meal distribution", "logistics"},
		ComplementarySkills:          []string{"inventory tracking", "community translation", "route planning"},
		ContextTags:                  []string{"meal support", "household delivery"},
		PreferredCommunicationStyles: []string{"community_bridge", "calm_reassuring"},
		TimeWindows:                  []string{"morning", "afternoon", "evening"},
	},
	"shelter": {
		Category: "protection", RequiredSkills: []string{"community outreach", "coordination"},
		ComplementarySkills:          []string{"case coordination", "documentation", "local translation"},
		ContextTags:                  []string{"temporary shelter", "family support", "high_stress"},
		PreferredCommunicationStyles: []string{"calm_reassuring", "directive"},
		MinimumMedicalTraining:       "first_aid", TimeWindows: []string{"afternoon", "on_call"},
	},
	"education": {
		Category: "education", RequiredSkills: []string{"teaching", "community outreach"},
		ComplementarySkills:          []string{"digital literacy", "translation", "student coordination"},
		ContextTags:                  []string{"learning continuity", "supplies support"},
		PreferredCommunicationStyles: []string{"analytical", "community_bridge"},
		TimeWindows:                  []string{"morning", "afternoon", "weekend"},
	},
}

// BuildRoutingProfile adds the category defaults and signals from the report
// to any routing information that has already been stored for the task.
func BuildRoutingProfile(kind, severity, description, location string, existing RoutingProfile) RoutingProfile {
	blueprint, ok := routingBlueprints[values.NormalizeToken(kind)]
	if !ok {
		blueprint = routingBlueprints[InferNeedType(kind+" "+description)]
	}
	text := strings.ToLower(description + " " + location)
	required := values.UniqueValues(existing.RequiredSkills...)
	if len(required) == 0 {
		required = slices.Clone(blueprint.RequiredSkills)
	}
	complementary := slices.Concat(existing.ComplementarySkills, blueprint.ComplementarySkills)
	if containsAny(text, "data", "survey") {
		complementary = append(complementary, "data collection")
	}
	if containsAny(text, "translate", "language") {
		complementary = append(complementary, "translation")
	}
	styles := slices.Concat(existing.PreferredCommunicationStyles, blueprint.PreferredCommunicationStyles)
	for i, style := range styles {
		styles[i] = volunteer.NormalizeCommunicationStyle(style)
	}
	tags := append(slices.Clone(existing.ContextTags), blueprint.Category)
	tags = append(tags, blueprint.ContextTags...)
	if severity == "critical" {
		tags = append(tags, "high_stress")
	}
	if blueprint.Category == "health" {
		tags = append(tags, "health")
	}
	return RoutingProfile{
		Category:                     cmp.Or(strings.TrimSpace(existing.Category), blueprint.Category),
		RequiredSkills:               required,
		ComplementarySkills:          values.UniqueValues(complementary...),
		PreferredLanguages:           values.UniqueValues(slices.Concat(existing.PreferredLanguages, routingLanguages(text))...),
		PreferredCommunicationStyles: values.UniqueValues(styles...),
		ContextTags:                  values.UniqueValues(tags...),
		MinimumMedicalTraining:       volunteer.NormalizeMedicalTraining(cmp.Or(existing.MinimumMedicalTraining, blueprint.MinimumMedicalTraining)),
		TimeWindows:                  values.UniqueValues(slices.Concat(existing.TimeWindows, blueprint.TimeWindows, routingWindows(text, severity))...),
	}
}

func routingLanguages(text string) []string {
	languages := []string{"Marathi", "Hindi"}
	for _, script := range [...]struct {
		name     string
		min, max rune
	}{
		{"Telugu", '\u0c00', '\u0c7f'},
		{"Kannada", '\u0c80', '\u0cff'},
		{"Urdu", '\u0600', '\u06ff'},
		{"English", 'a', 'z'},
	} {
		if strings.IndexFunc(text, func(r rune) bool { return r >= script.min && r <= script.max }) >= 0 {
			languages = append(languages, script.name)
		}
	}
	return languages
}

func routingWindows(text, severity string) []string {
	windows := make([]string, 0, 5)
	for _, rule := range [...]struct {
		window   string
		keywords []string
	}{
		{"morning", []string{"morning", "breakfast"}},
		{"afternoon", []string{"afternoon"}},
		{"evening", []string{"evening", "night", "dinner"}},
		{"weekend", []string{"weekend"}},
	} {
		if containsAny(text, rule.keywords...) {
			windows = append(windows, rule.window)
		}
	}
	if severity == "critical" {
		windows = append(windows, "on_call")
	}
	return windows
}
