package task

import (
	"cmp"
	"errors"
	"slices"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

const (
	StatusInProgress    Status = "in_progress"
	AssignmentPending          = "pending"
	AssignmentActive           = "active"
	AssignmentCompleted        = "completed"
)

var (
	ErrNotOpen        = errors.New("task is not available for volunteering")
	ErrNotCompletable = errors.New("task is not available for completion")
	ErrCannotComplete = errors.New("you cannot complete this task")
	ErrFeedbackExists = errors.New("feedback has already been submitted for this task")
)

type Work struct {
	Need
	LocationName      string
	Coordinates       *geo.Coordinates
	ReporterID        string
	ReporterName      string
	ReporterTrust     float64
	SponsorCompanyID  *string
	Routing           RoutingProfile
	PeopleServed      int
	IsAssigned        bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
	CompletedAt       *time.Time
	ReportedAt        *time.Time
	ConfirmationCount int
	GPSLat            *float64
	GPSLng            *float64
	ContentHash       *string
	MediaURL          *string
	Assignments       []Assignment
}

func (w Work) OpenForWork() bool {
	return w.CompletedAt == nil && (w.Status == StatusOpen || w.Status == StatusInProgress)
}

func (w Work) IsComplete() bool {
	return w.CompletedAt != nil || w.Status == StatusCompleted
}

func (w Work) RequiresBuddy() bool {
	switch w.Type {
	case "medical", "water", "sanitation", "shelter":
		return true
	default:
		return w.Severity == "critical"
	}
}

type Assignment struct {
	ID          string `json:"id"`
	VolunteerID string `json:"volunteerId"`
	Status      string `json:"status"`
}

func (a Assignment) InProgress() bool {
	return a.Status == AssignmentPending || a.Status == AssignmentActive
}

type Person struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	RoleLabel string `json:"roleLabel"`
}

type Candidate struct {
	Person
	ProfileID          string
	Profile            volunteer.Profile
	Coordinates        *geo.Coordinates
	Languages          []string
	PreferredCauses    []string
	CommunicationStyle string
	Availability       string
	BaseLocation       string
}

type FeedbackInput struct {
	Rating   int
	Verified bool
	Comments string
}

type Feedback struct {
	ID          string    `json:"id"`
	TaskID      string    `json:"taskId"`
	VolunteerID string    `json:"volunteerId"`
	Rating      int       `json:"rating"`
	Verified    bool      `json:"verified"`
	Comments    string    `json:"comments"`
	CreatedAt   time.Time `json:"createdAt"`
}

// TaskPayload is the task-list and mutation response used by the browser.
// Assigned users and suggestions expose only the fields used to identify them.
type TaskPayload struct {
	Need
	Notes                        string     `json:"notes"`
	Category                     string     `json:"category"`
	LocationName                 string     `json:"locationName"`
	Latitude                     *float64   `json:"latitude"`
	Longitude                    *float64   `json:"longitude"`
	NGO                          string     `json:"ngo"`
	PeopleServed                 int        `json:"peopleServed"`
	RequiredSkills               []string   `json:"requiredSkills"`
	ComplementarySkills          []string   `json:"complementarySkills"`
	PreferredLanguages           []string   `json:"preferredLanguages"`
	PreferredCommunicationStyles []string   `json:"preferredCommunicationStyles"`
	ContextTags                  []string   `json:"contextTags"`
	MinimumMedicalTraining       string     `json:"minimumMedicalTraining"`
	TimeWindows                  []string   `json:"timeWindows"`
	RequiresBuddy                bool       `json:"requiresBuddy"`
	RecommendedTeamSize          int        `json:"recommendedTeamSize"`
	AssignedUsers                []Person   `json:"assignedUsers"`
	AssignedVolunteerIDs         []string   `json:"assignedVolunteerIds"`
	BuddySuggestions             []Person   `json:"buddySuggestions"`
	BuddyReasons                 []string   `json:"buddyReasons"`
	CurrentUserMatch             *Match     `json:"currentUserMatch"`
	DistanceKM                   *float64   `json:"distanceKm"`
	SponsorCompanyID             *string    `json:"sponsorCompanyId"`
	CreatedAt                    time.Time  `json:"createdAt"`
	UpdatedAt                    time.Time  `json:"updatedAt"`
	CompletedAt                  *time.Time `json:"completedAt"`
	ReportedAt                   *time.Time `json:"reportedAt"`
	ConfirmationCount            int        `json:"confirmationCount"`
	GPSLat                       *float64   `json:"gpsLat"`
	GPSLng                       *float64   `json:"gpsLng"`
	ContentHash                  *string    `json:"contentHash"`
	MediaURL                     *string    `json:"mediaUrl"`
}

type Roster struct {
	candidates []Candidate
	byProfile  map[string]int
	byUser     map[string]int
}

func NewRoster(candidates []Candidate) Roster {
	roster := Roster{
		candidates: candidates,
		byProfile:  make(map[string]int, len(candidates)),
		byUser:     make(map[string]int, len(candidates)),
	}
	for i := range candidates {
		roster.byProfile[candidates[i].ProfileID] = i
		roster.byUser[candidates[i].ID] = i
	}
	return roster
}

func (r Roster) Payload(work Work, viewerID string) TaskPayload {
	routing := work.Routing
	result := TaskPayload{
		Need: work.Need, Notes: work.Description, Category: routing.Category, LocationName: work.LocationName,
		NGO: cmp.Or(work.ReporterName, "NGO Desk"), PeopleServed: work.PeopleServed,
		RequiredSkills: routing.RequiredSkills, ComplementarySkills: routing.ComplementarySkills,
		PreferredLanguages: routing.PreferredLanguages, PreferredCommunicationStyles: routing.PreferredCommunicationStyles,
		ContextTags: routing.ContextTags, MinimumMedicalTraining: routing.MinimumMedicalTraining, TimeWindows: routing.TimeWindows,
		RequiresBuddy: work.RequiresBuddy(), RecommendedTeamSize: 1,
		AssignedUsers: []Person{}, AssignedVolunteerIDs: []string{}, BuddySuggestions: []Person{}, BuddyReasons: []string{},
		SponsorCompanyID: work.SponsorCompanyID, CreatedAt: work.CreatedAt, UpdatedAt: work.UpdatedAt,
		CompletedAt: work.CompletedAt, ReportedAt: work.ReportedAt, ConfirmationCount: work.ConfirmationCount,
		GPSLat: work.GPSLat, GPSLng: work.GPSLng, ContentHash: work.ContentHash, MediaURL: work.MediaURL,
	}
	if work.Coordinates != nil {
		result.Latitude, result.Longitude = &work.Coordinates.Latitude, &work.Coordinates.Longitude
	}
	if result.RequiresBuddy {
		result.RecommendedTeamSize = 2
	}

	team := make([]Candidate, 0, len(work.Assignments))
	for _, assignment := range work.Assignments {
		if !assignment.InProgress() && assignment.Status != AssignmentCompleted {
			continue
		}
		index, found := r.byProfile[assignment.VolunteerID]
		if found && !slices.Contains(result.AssignedVolunteerIDs, assignment.VolunteerID) {
			member := r.candidates[index]
			team = append(team, member)
			result.AssignedVolunteerIDs = append(result.AssignedVolunteerIDs, member.ProfileID)
			result.AssignedUsers = append(result.AssignedUsers, member.Person)
		}
	}
	switch {
	case work.IsComplete():
		result.Status = StatusCompleted
	case work.OpenForWork() && (work.IsAssigned || len(team) != 0):
		result.Status = StatusInProgress
	}
	if index, found := r.byUser[viewerID]; found {
		viewer := r.candidates[index]
		result.DistanceKM = roundedTaskDistance(work.Coordinates, viewer.Coordinates)
		if viewer.Role == "volunteer" {
			match := ComputeMatch(work, viewer, team)
			result.CurrentUserMatch = &match
		}
	}
	if work.OpenForWork() {
		result.BuddySuggestions, result.BuddyReasons = r.buddies(work, team, result.AssignedVolunteerIDs)
	}
	return result
}

func (r Roster) buddies(work Work, team []Candidate, assignedIDs []string) ([]Person, []string) {
	// Rank first, then format reasons only for the two displayed suggestions.
	// Strict comparisons keep the original roster order when scores tie.
	type ranked struct {
		index int
		score float64
	}
	var best [2]ranked
	count := 0
	for i, candidate := range r.candidates {
		if candidate.Role != "volunteer" || slices.Contains(assignedIDs, candidate.ProfileID) {
			continue
		}
		entry := ranked{i, computeMatch(work, candidate, team, false).Score}
		switch {
		case count == 0 || entry.score > best[0].score:
			best[1], best[0] = best[0], entry
		case count == 1 || entry.score > best[1].score:
			best[1] = entry
		default:
			continue
		}
		count = min(count+1, len(best))
	}
	people := make([]Person, 0, count)
	var reasons []string
	for _, entry := range best[:count] {
		candidate := r.candidates[entry.index]
		people = append(people, candidate.Person)
		reasons = append(reasons, ComputeMatch(work, candidate, team).Reasons...)
	}
	return people, values.UniqueValues(reasons...)
}
