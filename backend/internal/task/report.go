package task

import (
	"cmp"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var (
	ErrMissingReportGPS = errors.New("gps_lat, gps_lng, and device_timestamp are required")
	ErrInvalidReportGPS = errors.New("gps_lat and gps_lng must be valid coordinates")
	ErrReportFieldSize  = errors.New("title, location, source and category must be at most 255 characters")
)

type ReportFields struct {
	Title, Description, Kind, Severity, LocationName, Category, Source string
	RequiredSkills, RequiredLanguages                                  []string
	Coordinates                                                        geo.Coordinates
}

type Report struct {
	ManualNeed
	Source     string
	ReportedAt *time.Time
	MediaURL   *string
}

func NewPinnedReport(fields ReportFields, reportedAt *time.Time) (Report, error) {
	fields.Source = cmp.Or(strings.TrimSpace(fields.Source), "dispatch_api")
	fields.Description = cmp.Or(strings.TrimSpace(fields.Description), strings.TrimSpace(fields.Title), "Volunteer dispatch task")
	report, err := newReport(fields, StatusOpen)
	if err != nil {
		return Report{}, err
	}
	report.ReportedAt = reportedAt
	if IsHighImpactTask(report.Severity, report.PeopleServed, report.Description) {
		report.Status = StatusPendingVetting
	}
	return report, nil
}

func NewVerifiedReport(fields ReportFields, mediaURL string) (Report, error) {
	fields.Source = "verified_report"
	fields.Title = cmp.Or(strings.TrimSpace(fields.Title), "Community need report")
	fields.Description = cmp.Or(strings.TrimSpace(fields.Description), fields.Title)
	report, err := newReport(fields, StatusPending)
	if err != nil {
		return Report{}, err
	}
	if mediaURL = strings.TrimSpace(mediaURL); mediaURL != "" {
		report.MediaURL = &mediaURL
	}
	return report, nil
}

func newReport(fields ReportFields, status Status) (Report, error) {
	location := cmp.Or(strings.TrimSpace(fields.LocationName), "Pinned location")
	kind := NormalizeNeedType(cmp.Or(fields.Kind, fields.Category), fields.Description)
	severity := NormalizeSeverity(fields.Severity)
	title := cmp.Or(strings.TrimSpace(fields.Title), values.TitleCase(kind)+" Support - "+location)
	category := strings.TrimSpace(fields.Category)
	for _, text := range []string{title, location, fields.Source, category} {
		if utf8.RuneCountInString(text) > 255 {
			return Report{}, ErrReportFieldSize
		}
	}
	routing := BuildRoutingProfile(kind, severity, fields.Description, location, RoutingProfile{
		Category: category, RequiredSkills: fields.RequiredSkills, PreferredLanguages: fields.RequiredLanguages,
	})
	return Report{
		ManualNeed: ManualNeed{
			Need: Need{ID: values.CreateID("task"), Title: title, Description: fields.Description,
				Type: kind, Severity: severity, Status: status},
			LocationName: location, Coordinates: fields.Coordinates, RoutingProfile: routing,
			PeopleServed: InferPeopleServed(kind, severity),
		},
		Source: fields.Source,
	}, nil
}
