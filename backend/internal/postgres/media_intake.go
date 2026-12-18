package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/media"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var ErrMediaNotFound = errors.New("report media not found")

type MediaNeed struct {
	task.Need
	LocationName string `json:"locationName"`
	NeedsReview  bool   `json:"needsReview"`
}

type StoredMedia struct {
	Filename    string
	ContentType string
	Data        []byte
}

func mediaNeed(extraction media.Extraction, review bool) (task.ManualNeed, error) {
	need, err := task.NewManualNeed(extraction.Text)
	if err != nil {
		return task.ManualNeed{}, err
	}
	signals := extraction.StructuredExtraction
	text := cmp.Or(extraction.RoutingText, extraction.RawText, extraction.Text)
	need.Type = task.NormalizeNeedType(signals.Type, text)
	need.Severity = task.InferSeverity(text)
	switch values.NormalizeToken(signals.Severity) {
	case "critical", "high", "severe", "emergency", "immediate":
		need.Severity = "critical"
	case "urgent", "medium", "moderate", "important", "soon":
		if need.Severity != "critical" {
			need.Severity = "urgent"
		}
	case "stable", "low", "routine", "normal":
		if need.Severity != "critical" {
			need.Severity = "stable"
		}
	}
	need.LocationName, need.Coordinates = geo.DetectLocality(text + " " + signals.LocationName)
	if need.LocationName == geo.DefaultLocalityName && signals.LocationName != "" && utf8.RuneCountInString(strings.TrimSpace(signals.LocationName)) <= 255 {
		need.LocationName = cmp.Or(strings.TrimSpace(signals.LocationName), need.LocationName)
	}
	need.Title = strings.TrimSpace(signals.Title)
	if need.Title == "" || utf8.RuneCountInString(need.Title) > 255 {
		need.Title = values.TitleCase(need.Type) + " Support - " + need.LocationName
		if utf8.RuneCountInString(need.Title) > 255 {
			need.Title = values.TitleCase(need.Type) + " Support"
		}
	}
	need.PeopleServed = task.InferPeopleServed(need.Type, need.Severity)
	need.RoutingProfile = task.BuildRoutingProfile(need.Type, need.Severity, text, need.LocationName, task.RoutingProfile{
		RequiredSkills: signals.RequiredSkills, PreferredLanguages: signals.Languages,
	})
	need.Status = task.StatusOpen
	if task.IsHighImpactTask(need.Severity, need.PeopleServed, text) {
		need.Status = task.StatusPendingVetting
	}
	if review {
		need.Status = task.StatusPendingReview
	}
	return need, nil
}

// CreateMediaNeed writes the classified task, its media and any review item in
// one transaction so a stored report can always be reviewed with its evidence.
func (s IntakeStore) CreateMediaNeed(ctx context.Context, reporterID, source string, extraction media.Extraction, uploads []media.Upload, review bool) (MediaNeed, *string, error) {
	need, err := mediaNeed(extraction, review)
	if err != nil {
		return MediaNeed{}, nil, err
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return MediaNeed{}, nil, err
	}
	defer tx.Rollback()
	location, err := seedLocationExpression(ctx, tx, "tasks", 18)
	if err != nil {
		return MediaNeed{}, nil, err
	}
	var mediaURL *string
	if len(uploads) > 0 {
		path := uploads[0].URL()
		mediaURL = &path
	}
	query := fmt.Sprintf(`
		INSERT INTO tasks (
			id, ngo_id, title, type, severity, description, source, location_name,
			required_skills, complementary_skills, preferred_languages, preferred_communication_styles,
			context_tags, minimum_medical_training, category, time_windows, people_served,
			location, status, media_url, reported_at, created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,%s,$19,$20,now(),now(),now()
		)
	`, location)
	_, err = tx.ExecContext(ctx, query, need.ID, reporterID, need.Title, need.Type, need.Severity, need.Description, source, need.LocationName,
		need.RequiredSkills, need.ComplementarySkills, need.PreferredLanguages, need.PreferredCommunicationStyles,
		need.ContextTags, need.MinimumMedicalTraining, need.Category, need.TimeWindows, need.PeopleServed,
		seedPoint(&need.Coordinates.Latitude, &need.Coordinates.Longitude), need.Status, mediaURL)
	if err != nil {
		return MediaNeed{}, nil, err
	}
	for _, upload := range uploads {
		data, err := os.ReadFile(upload.Path)
		if err != nil {
			return MediaNeed{}, nil, err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO report_media (id, task_id, filename, content_type, data)
			VALUES ($1,$2,$3,$4,$5)
		`, upload.ID, need.ID, upload.Filename, upload.MIMEType, data)
		if err != nil {
			return MediaNeed{}, nil, err
		}
	}
	var reviewID *string
	if review {
		id, err := insertMediaReview(ctx, tx, source, need, extraction, uploads)
		if err != nil {
			return MediaNeed{}, nil, err
		}
		reviewID = &id
	}
	if err := tx.Commit(); err != nil {
		return MediaNeed{}, nil, err
	}
	return MediaNeed{Need: need.Need, LocationName: need.LocationName, NeedsReview: review}, reviewID, nil
}

func insertMediaReview(ctx context.Context, tx *sql.Tx, source string, need task.ManualNeed, extraction media.Extraction, uploads []media.Upload) (string, error) {
	imageURLs := []string{}
	var audioURL string
	for _, upload := range uploads {
		if strings.HasPrefix(upload.MIMEType, "image/") {
			imageURLs = append(imageURLs, upload.URL())
		} else if strings.HasPrefix(upload.MIMEType, "audio/") {
			audioURL = upload.URL()
		}
	}
	var imageURL *string
	if len(imageURLs) > 0 {
		imageURL = &imageURLs[0]
	}
	payload, err := json.Marshal(map[string]any{
		"flaggedWords": extraction.LowConfidenceWords,
		"evidence":     values.UniqueValues(append(task.EvidenceKeywords(need.Description, need.Type), extraction.StructuredExtraction.Evidence...)...),
		"pipeline":     map[string]any{"provider": extraction.Provider, "model": extraction.Model, "engines": extraction.Engines, "keyPhrases": extraction.KeyPhrases},
		"languages":    extraction.LanguagesDetected, "imageUrl": imageURL, "imageUrls": imageURLs, "audioUrl": audioURL,
		"rawExtractedText": extraction.RawText, "cleaned_content": extraction.CleanedContent, "formattedContent": extraction.FormattedContent,
		"hasTable": extraction.HasTable, "trainingStatus": "pending_annotation",
	})
	if err != nil {
		return "", err
	}
	id := values.CreateID("review")
	_, err = tx.ExecContext(ctx, `
		INSERT INTO reviews (id,task_id,source,raw_text,confidence,status,suggested_type,suggested_severity,suggested_location,corrected_payload)
		VALUES ($1,$2,$3,$4,$5,'pending',$6,$7,$8,$9::jsonb)
	`, id, need.ID, source, extraction.Text, extraction.AverageConfidence, need.Type, need.Severity, need.LocationName, string(payload))
	return id, err
}

func (s IntakeStore) ReadReportMedia(ctx context.Context, id string, actor account.User) (StoredMedia, error) {
	var result StoredMedia
	err := s.pool.QueryRowContext(ctx, `
		SELECT m.filename,m.content_type,m.data
		FROM report_media m JOIN tasks t ON t.id = m.task_id
		WHERE m.id = $1 AND ($2 OR t.ngo_id = $3)
	`, id, actor.Role == "admin", actor.ID).Scan(&result.Filename, &result.ContentType, &result.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredMedia{}, ErrMediaNotFound
	}
	return result, err
}
