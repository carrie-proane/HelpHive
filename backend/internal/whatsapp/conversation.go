// Package whatsapp models the conversational field intake workflow.
package whatsapp

import (
	"cmp"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

const (
	AwaitingLocation = "awaiting_location"
	AwaitingNeedType = "awaiting_need_type"
	AwaitingSeverity = "awaiting_severity"
)

type Inbound struct {
	MessageSID string
	From       string
	To         string
	Body       string
	MediaURL   string
	Label      string
	Pin        *geo.Coordinates
}

// Pending preserves the keys used by the original conversation records.
// Coordinate pointers distinguish a valid zero from an absent value.
type Pending struct {
	LocationName string   `json:"locationName,omitempty"`
	Latitude     *float64 `json:"latitude,omitempty"`
	Longitude    *float64 `json:"longitude,omitempty"`
	Kind         string   `json:"type,omitempty"`
	Description  string   `json:"description,omitempty"`
}

type Session struct {
	Step    string
	Pending Pending
}

const (
	locationPrompt = "Please share the locality, such as Kothrud or Pimpri, or send a WhatsApp location pin."
	typePrompt     = "What kind of need is this? Reply with water, sanitation, food, medical, volunteer, shelter, or education."
	severityPrompt = "How severe is this right now? Reply with critical, urgent, or stable."
)

// Advance computes the next conversational state. A completed report contains
// a need ready for the caller to persist with the state and message history.
func Advance(session Session, inbound Inbound) (Session, string, *task.ManualNeed) {
	body := strings.TrimSpace(inbound.Body)
	switch strings.Trim(values.NormalizeToken(body), ".!?") {
	case "restart", "start over", "reset":
		return Session{Step: AwaitingLocation}, "The intake has been reset. " + locationPrompt, nil
	}
	if inbound.Pin != nil {
		location := cmp.Or(strings.TrimSpace(inbound.Label), "Pinned location")
		if geo.ValidateCoordinates(*inbound.Pin, "location") != nil {
			return session, "Please send a valid location pin. " + locationPrompt, nil
		}
		return locationSession(location, *inbound.Pin), "Thanks. " + typePrompt, nil
	}
	switch session.Step {
	case AwaitingLocation:
		location, coordinates, ok := geo.FindLocality(body)
		if !ok {
			return session, "I couldn't identify the area yet. " + locationPrompt, nil
		}
		return locationSession(location, coordinates), "Thanks. " + typePrompt, nil
	case AwaitingNeedType:
		if !hasLocation(session.Pending) {
			return Session{Step: AwaitingLocation}, locationPrompt, nil
		}
		kind, ok := task.MatchNeedType(body)
		if !ok {
			return session, typePrompt, nil
		}
		session.Pending.Kind = kind
		session.Pending.Description = body
		session.Step = AwaitingSeverity
		return session, "Got it. " + severityPrompt, nil
	case AwaitingSeverity:
		if !hasLocation(session.Pending) {
			return Session{Step: AwaitingLocation}, locationPrompt, nil
		}
		kind, ok := task.MatchNeedType(session.Pending.Kind)
		if !ok {
			session.Step = AwaitingNeedType
			return session, typePrompt, nil
		}
		severity, ok := severityReply(body)
		if !ok {
			return session, severityPrompt, nil
		}
		need := buildNeed(session.Pending, kind, severity, body)
		reply := "Thanks. I created " + need.Title + " with " + values.TitleCase(severity) + " severity."
		if need.Status == task.StatusPendingVetting {
			reply += " A coordinator will review it before dispatch."
		}
		reply += " Send another locality to log another need."
		return Session{Step: AwaitingLocation}, reply, &need
	default:
		return Session{Step: AwaitingLocation}, locationPrompt, nil
	}
}

func locationSession(name string, coordinates geo.Coordinates) Session {
	// Reserve room for the task title prefix in the existing database column.
	if runes := []rune(name); len(runes) > 200 {
		name = strings.TrimSpace(string(runes[:200]))
	}
	return Session{Step: AwaitingNeedType, Pending: Pending{
		LocationName: name, Latitude: &coordinates.Latitude, Longitude: &coordinates.Longitude,
	}}
}

func hasLocation(pending Pending) bool {
	return strings.TrimSpace(pending.LocationName) != "" && pending.Latitude != nil && pending.Longitude != nil &&
		geo.ValidateCoordinates(geo.Coordinates{Latitude: *pending.Latitude, Longitude: *pending.Longitude}, "location") == nil
}

func severityReply(body string) (string, bool) {
	switch strings.Trim(values.NormalizeToken(body), ".!?") {
	case "high":
		return "critical", true
	case "medium":
		return "urgent", true
	case "low":
		return "stable", true
	default:
		return task.MatchSeverity(body)
	}
}

func buildNeed(pending Pending, kind, severity, lastMessage string) task.ManualNeed {
	location := locationSession(pending.LocationName, geo.Coordinates{
		Latitude: *pending.Latitude, Longitude: *pending.Longitude,
	}).Pending
	description := "WhatsApp intake: " + cmp.Or(pending.Description, values.TitleCase(kind)) + ". Severity report: " + lastMessage
	people := task.InferPeopleServed(kind, severity)
	status := task.StatusOpen
	if task.IsHighImpactTask(severity, people, description) {
		status = task.StatusPendingVetting
	}
	return task.ManualNeed{
		Need: task.Need{
			ID: values.CreateID("task"), Title: values.TitleCase(kind) + " Support - " + location.LocationName,
			Description: description, Type: kind, Severity: severity, Status: status,
		},
		LocationName:   location.LocationName,
		Coordinates:    geo.Coordinates{Latitude: *location.Latitude, Longitude: *location.Longitude},
		PeopleServed:   people,
		RoutingProfile: task.BuildRoutingProfile(kind, severity, description, location.LocationName, task.RoutingProfile{}),
	}
}
