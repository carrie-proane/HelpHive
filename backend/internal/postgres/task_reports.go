package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

// Use separate advisory lock namespaces for report identities and categories.
// Every submission takes the identity lock first.
const (
	reportHashLock     = 294261
	reportCategoryLock = 294262
)

func (s TaskStore) CreatePinnedTask(ctx context.Context, report task.Report, actor account.User) (task.TaskPayload, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.TaskPayload{}, err
	}
	defer tx.Rollback()

	reporterID := actor.ID
	if actor.Role != "admin" && actor.Role != "ngo" {
		err := tx.QueryRowContext(ctx, `
			SELECT COALESCE((
				SELECT id FROM users WHERE role IN ('ngo', 'admin')
				ORDER BY (role = 'ngo') DESC, name, id LIMIT 1
			), $1)
		`, actor.ID).Scan(&reporterID)
		if err != nil {
			return task.TaskPayload{}, err
		}
	}
	if err := insertTaskReport(ctx, tx, report, reporterID, ""); err != nil {
		return task.TaskPayload{}, err
	}
	return commitReportedTask(ctx, tx, report.ID, actor.ID)
}

func (s TaskStore) SubmitVerifiedReport(ctx context.Context, report task.Report, fingerprint string, actor account.User) (task.TaskPayload, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.TaskPayload{}, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", reportHashLock, fingerprint); err != nil {
		return task.TaskPayload{}, err
	}
	id, err := findReportByHash(ctx, tx, fingerprint)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if id != "" {
		return commitReportedTask(ctx, tx, id, actor.ID)
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", reportCategoryLock, report.Category); err != nil {
		return task.TaskPayload{}, err
	}

	nearby, err := findNearbyVerifiedTask(ctx, tx, report.Category, report.Coordinates)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if nearby != nil {
		id = nearby.ID
		coordinates := task.ConfirmationCoordinates{Latitude: &report.Coordinates.Latitude, Longitude: &report.Coordinates.Longitude}
		if _, err := addTaskConfirmation(ctx, tx, *nearby, actor.ID, coordinates); err != nil {
			return task.TaskPayload{}, err
		}
	} else {
		id = report.ID
		var reporterTrust float64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(trust_score, 0.5) FROM users WHERE id = $1", actor.ID).
			Scan(&reporterTrust); err != nil {
			return task.TaskPayload{}, err
		}
		report.Status = task.VerificationStatus(reporterTrust, 1)
		if err := insertTaskReport(ctx, tx, report, actor.ID, fingerprint); err != nil {
			return task.TaskPayload{}, err
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO task_report_submissions (content_hash, task_id) VALUES ($1, $2)
	`, fingerprint, id)
	if err != nil {
		return task.TaskPayload{}, err
	}
	return commitReportedTask(ctx, tx, id, actor.ID)
}

func findReportByHash(ctx context.Context, tx *sql.Tx, fingerprint string) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(
			(SELECT task_id FROM task_report_submissions WHERE content_hash = $1),
			(SELECT id FROM tasks WHERE content_hash = $1 ORDER BY created_at, id LIMIT 1),
			''
		)
	`, fingerprint).Scan(&id)
	return id, err
}

func findNearbyVerifiedTask(ctx context.Context, tx *sql.Tx, category string, point geo.Coordinates) (*task.Work, error) {
	ids, err := nearbyReportIDs(ctx, tx, category, point)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		work, err := lockWork(ctx, tx, id)
		if errors.Is(err, task.ErrTaskNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if work.Status != task.StatusPending && work.Status != task.StatusConfirmed {
			continue
		}
		if work.IsComplete() {
			continue
		}
		decision, err := verificationDecision(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if decision == nil {
			return &work, nil
		}
	}
	return nil, nil
}

func nearbyReportIDs(ctx context.Context, tx *sql.Tx, category string, point geo.Coordinates) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, location::text FROM tasks
		WHERE category = $1 AND status IN ('pending', 'confirmed') AND verification_valid IS NULL
		  AND reported_at >= now() - INTERVAL '2 hours' AND location IS NOT NULL AND completed_at IS NULL
		ORDER BY reported_at DESC, id
	`, category)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nearby []string
	for rows.Next() {
		var id, location string
		if err := rows.Scan(&id, &location); err != nil {
			return nil, err
		}
		if coords, ok := accountCoordinates(location); ok {
			if distance, ok := geo.HaversineKM(point, coords); ok && distance <= task.VerificationRadiusKM {
				nearby = append(nearby, id)
			}
		}
	}
	return nearby, rows.Err()
}

func insertTaskReport(ctx context.Context, tx *sql.Tx, report task.Report, reporterID, fingerprint string) error {
	location, err := seedLocationExpression(ctx, tx, "tasks", 17)
	if err != nil {
		return err
	}
	query := fmt.Sprintf(`
		INSERT INTO tasks (
			id, ngo_id, title, type, severity, description, source, location_name,
			required_skills, complementary_skills, preferred_languages, preferred_communication_styles,
			context_tags, minimum_medical_training, category, time_windows, location,
			people_served, status, reported_at, gps_lat, gps_lng, media_url, content_hash,
			is_assigned, confirmation_count, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, %s,
			$18, $19, COALESCE($20::timestamptz, now()), $21, $22, $23, NULLIF($24, ''),
			false, 1, now(), now()
		)
	`, location)
	_, err = tx.ExecContext(ctx, query, report.ID, reporterID, report.Title, report.Type, report.Severity,
		report.Description, report.Source, report.LocationName, report.RequiredSkills, report.ComplementarySkills,
		report.PreferredLanguages, report.PreferredCommunicationStyles, report.ContextTags,
		report.MinimumMedicalTraining, report.Category, report.TimeWindows,
		seedPoint(&report.Coordinates.Latitude, &report.Coordinates.Longitude), report.PeopleServed,
		report.Status, report.ReportedAt, report.Coordinates.Latitude, report.Coordinates.Longitude, report.MediaURL, fingerprint)
	return err
}

func commitReportedTask(ctx context.Context, tx *sql.Tx, id, viewerID string) (task.TaskPayload, error) {
	work, err := loadWork(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, err
	}
	candidates, err := listTaskCandidates(ctx, tx)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if err := tx.Commit(); err != nil {
		return task.TaskPayload{}, err
	}
	return task.NewRoster(candidates).Payload(work, viewerID), nil
}
