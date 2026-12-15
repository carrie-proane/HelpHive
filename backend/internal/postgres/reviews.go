package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

func (s IntakeStore) ReviewQueue(ctx context.Context) ([]task.ReviewItem, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT r.id, t.id, r.source, t.title, t.description, t.severity, t.location_name,
		       r.confidence, COALESCE(r.raw_text, ''), COALESCE(r.corrected_payload, '{}'::jsonb)
		  FROM reviews AS r JOIN tasks AS t ON t.id = r.task_id
		 WHERE r.status = 'pending' AND t.status = $1
		 ORDER BY r.created_at DESC, r.id
	`, task.StatusPendingReview)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]task.ReviewItem, 0)
	for rows.Next() {
		var item task.ReviewItem
		var payload []byte
		if err := rows.Scan(&item.ID, &item.TaskID, &item.Source, &item.Title, &item.Description,
			&item.Severity, &item.LocationName, &item.Confidence, &item.RawText, &payload); err != nil {
			return nil, err
		}
		if err := populateReviewItem(&item, payload); err != nil {
			return nil, fmt.Errorf("decode review %s: %w", item.ID, err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func populateReviewItem(item *task.ReviewItem, raw []byte) error {
	var payload struct {
		RawExtractedText string          `json:"rawExtractedText"`
		CleanedContent   string          `json:"cleaned_content"`
		FormattedContent string          `json:"formattedContent"`
		Description      string          `json:"description"`
		CorrectedText    string          `json:"correctedText"`
		HasTable         bool            `json:"hasTable"`
		FlaggedWords     []string        `json:"flaggedWords"`
		Evidence         []string        `json:"evidence"`
		Pipeline         json.RawMessage `json:"pipeline"`
		Languages        []string        `json:"languages"`
		ImageURL         *string         `json:"imageUrl"`
		ImageURLs        []string        `json:"imageUrls"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return err
	}
	item.RawExtractedText = payload.RawExtractedText
	item.RawContent = cmp.Or(payload.RawExtractedText, item.RawText)
	item.CleanedContent = payload.CleanedContent
	item.CleanedContentV1 = payload.CleanedContent
	item.FormattedContent = cmp.Or(payload.FormattedContent, item.RawText, item.Description)
	item.CorrectedText = cmp.Or(payload.CorrectedText, payload.CleanedContent, payload.Description, item.Description)
	item.HasTable = payload.HasTable
	item.FlaggedWords = append([]string{}, payload.FlaggedWords...)
	item.Evidence = append([]string{}, payload.Evidence...)
	item.Pipeline = payload.Pipeline
	if len(item.Pipeline) == 0 || string(item.Pipeline) == "null" {
		item.Pipeline = json.RawMessage("{}")
	}
	item.Languages = append([]string{}, payload.Languages...)
	item.ImageURL, item.ImageURLV1 = payload.ImageURL, payload.ImageURL
	item.ImageURLs = append([]string{}, payload.ImageURLs...)
	item.ImageURLsV1 = item.ImageURLs
	return nil
}

// ResolveReview approves with the supplied corrections. A nil correction
// rejects the review. Both the review and its task move in one transaction.
func (s IntakeStore) ResolveReview(ctx context.Context, id string, correction *task.ReviewCorrection) (time.Time, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback()

	var work pendingReview
	err = tx.QueryRowContext(ctx, `
		SELECT r.status, t.status, t.id, t.type, t.title, t.description, t.severity, t.location_name
		  FROM reviews AS r JOIN tasks AS t ON r.task_id = t.id
		 WHERE r.id = $1
		   FOR UPDATE OF r, t
	`, id).Scan(&work.reviewStatus, &work.taskStatus, &work.taskID, &work.kind,
		&work.Title, &work.Description, &work.Severity, &work.LocationName)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, task.ErrReviewNotFound
	}
	if err != nil {
		return time.Time{}, err
	}
	if work.reviewStatus != "pending" || work.taskStatus != task.StatusPendingReview {
		return time.Time{}, task.ErrReviewProcessed
	}

	now := time.Now().UTC()
	status := "rejected"
	payload := map[string]string{
		"trainingStatus": "rejected_for_feedback",
		"rejectedAt":     now.Format(time.RFC3339Nano),
	}
	if correction == nil {
		_, err = tx.ExecContext(ctx, `
			UPDATE tasks SET status = $2, rejected_at = $3, updated_at = $3 WHERE id = $1
		`, work.taskID, task.StatusRejected, now)
	} else {
		var updated task.ReviewCorrection
		updated, err = correction.ApplyTo(work.ReviewCorrection)
		if err != nil {
			return time.Time{}, err
		}
		err = approveReviewTask(ctx, tx, work, updated, now)
		status = "approved"
		payload = map[string]string{
			"title": updated.Title, "description": updated.Description, "correctedText": updated.CorrectedText,
			"severity": updated.Severity, "locationName": updated.LocationName,
			"trainingStatus": "approved_for_feedback", "reviewedAt": now.Format(time.RFC3339Nano),
		}
	}
	if err != nil {
		return time.Time{}, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return time.Time{}, err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE reviews
		SET status = $2, updated_at = $3,
		    corrected_payload = (
		        CASE WHEN jsonb_typeof(corrected_payload) = 'object' THEN corrected_payload ELSE '{}'::jsonb END
		    ) || $4::jsonb
		WHERE id = $1
	`, id, status, now, string(raw))
	if err != nil {
		return time.Time{}, err
	}
	if err := tx.Commit(); err != nil {
		return time.Time{}, err
	}
	return now, nil
}

type pendingReview struct {
	reviewStatus string
	taskStatus   task.Status
	taskID       string
	kind         string
	task.ReviewCorrection
}

func approveReviewTask(ctx context.Context, tx *sql.Tx, work pendingReview, updated task.ReviewCorrection, now time.Time) error {
	var raw []byte
	err := tx.QueryRowContext(ctx, `
		SELECT jsonb_build_object(
			'Category', category, 'RequiredSkills', required_skills, 'ComplementarySkills', complementary_skills,
			'PreferredLanguages', preferred_languages, 'PreferredCommunicationStyles', preferred_communication_styles,
			'ContextTags', context_tags, 'MinimumMedicalTraining', minimum_medical_training, 'TimeWindows', time_windows
		)
		FROM tasks WHERE id = $1
	`, work.taskID).Scan(&raw)
	if err != nil {
		return err
	}
	var existing task.RoutingProfile
	if err := json.Unmarshal(raw, &existing); err != nil {
		return err
	}
	routing := task.BuildRoutingProfile(work.kind, updated.Severity, updated.Description, updated.LocationName, existing)
	location, err := seedLocationExpression(ctx, tx, "tasks", 17)
	if err != nil {
		return err
	}
	coordinates := geo.LocalityCoordinates(updated.LocationName)
	query := fmt.Sprintf(`
		UPDATE tasks
		SET title = $2, description = $3, severity = $4, location_name = $5, status = $6,
		    category = $7, required_skills = $8, complementary_skills = $9, preferred_languages = $10,
		    preferred_communication_styles = $11, context_tags = $12, minimum_medical_training = $13,
		    time_windows = $14, rejected_at = NULL, updated_at = $15,
		    location = CASE WHEN $16 THEN %s ELSE location END
		WHERE id = $1
	`, location)
	_, err = tx.ExecContext(ctx, query, work.taskID, updated.Title, updated.Description, updated.Severity,
		updated.LocationName, task.StatusOpen, routing.Category, routing.RequiredSkills, routing.ComplementarySkills,
		routing.PreferredLanguages, routing.PreferredCommunicationStyles, routing.ContextTags,
		routing.MinimumMedicalTraining, routing.TimeWindows, now, updated.LocationName != work.LocationName,
		seedPoint(&coordinates.Latitude, &coordinates.Longitude),
	)
	return err
}
