package task

import (
	"cmp"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var (
	ErrDescriptionRequired = errors.New("please describe the need")
	ErrCorrectionTooLong   = errors.New("title and location must be at most 255 characters")
	ErrReviewNotFound      = errors.New("review item not found")
	ErrReviewProcessed     = errors.New("this review item has already been processed")
	ErrTaskNotFound        = errors.New("task not found")
	ErrTaskNotPending      = errors.New("this task is not awaiting vetting")
)

type Need struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Type        string `json:"type"`
	Severity    string `json:"severity"`
	Status      Status `json:"status"`
}

type ManualNeed struct {
	Need
	LocationName string
	Coordinates  geo.Coordinates
	PeopleServed int
	RoutingProfile
}

func NewManualNeed(description string) (ManualNeed, error) {
	description = strings.TrimSpace(description)
	if description == "" {
		return ManualNeed{}, ErrDescriptionRequired
	}
	location, coordinates := geo.DetectLocality(description)
	kind := InferNeedType(description)
	severity := InferSeverity(description)
	people := InferPeopleServed(kind, severity)
	status := StatusOpen
	if IsHighImpactTask(severity, people, description) {
		status = StatusPendingVetting
	}
	return ManualNeed{
		Need: Need{
			ID:          values.CreateID("task"),
			Title:       values.TitleCase(kind) + " Support - " + location,
			Description: description,
			Type:        kind,
			Severity:    severity,
			Status:      status,
		},
		LocationName:   location,
		Coordinates:    coordinates,
		PeopleServed:   people,
		RoutingProfile: BuildRoutingProfile(kind, severity, description, location, RoutingProfile{}),
	}, nil
}

type ReviewCorrection struct {
	Title         string `json:"title"`
	Description   string `json:"description"`
	CorrectedText string `json:"correctedText"`
	Severity      string `json:"severity"`
	LocationName  string `json:"locationName"`
}

func (c ReviewCorrection) ApplyTo(current ReviewCorrection) (ReviewCorrection, error) {
	title := strings.TrimSpace(c.Title)
	location := strings.TrimSpace(c.LocationName)
	if utf8.RuneCountInString(title) > 255 || utf8.RuneCountInString(location) > 255 {
		return ReviewCorrection{}, ErrCorrectionTooLong
	}
	description := cmp.Or(strings.TrimSpace(c.CorrectedText), strings.TrimSpace(c.Description), current.Description)
	return ReviewCorrection{
		Title:         cmp.Or(title, current.Title),
		Description:   description,
		CorrectedText: description,
		Severity:      NormalizeSeverity(cmp.Or(strings.TrimSpace(c.Severity), current.Severity)),
		LocationName:  cmp.Or(location, current.LocationName),
	}, nil
}

type ReviewItem struct {
	ID               string          `json:"id"`
	TaskID           string          `json:"taskId"`
	Source           string          `json:"source"`
	Title            string          `json:"title"`
	Description      string          `json:"description"`
	Severity         string          `json:"severity"`
	LocationName     string          `json:"locationName"`
	Confidence       float64         `json:"confidence"`
	RawText          string          `json:"rawText"`
	RawContent       string          `json:"raw_content"`
	RawExtractedText string          `json:"rawExtractedText"`
	CleanedContent   string          `json:"cleanedContent"`
	CleanedContentV1 string          `json:"cleaned_content"`
	FormattedContent string          `json:"formattedContent"`
	HasTable         bool            `json:"hasTable"`
	CorrectedText    string          `json:"correctedText"`
	FlaggedWords     []string        `json:"flaggedWords"`
	Evidence         []string        `json:"evidence"`
	Pipeline         json.RawMessage `json:"pipeline"`
	Languages        []string        `json:"languages"`
	ImageURL         *string         `json:"imageUrl"`
	ImageURLV1       *string         `json:"image_url"`
	ImageURLs        []string        `json:"imageUrls"`
	ImageURLsV1      []string        `json:"image_urls"`
}

type VettingItem struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
	Severity     string    `json:"severity"`
	LocationName string    `json:"locationName"`
	PeopleServed int       `json:"peopleServed"`
	Type         string    `json:"type"`
	Reporter     string    `json:"reporter"`
	CreatedAt    time.Time `json:"createdAt"`
}

type VettedTask struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status Status `json:"status"`
}
