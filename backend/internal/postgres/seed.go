package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

type demoFixtures struct {
	Companies []struct{ ID, Name, Details string }
	Users     []demoUser
	Tasks     []demoTask
	Messages  []struct {
		ID, From, Body string
		MediaURL       *string
		CreatedAt      time.Time
	}
}

type demoUser struct {
	ID, Name, Email, PasswordHash, Role, CompanyID string
	MedicalTraining, CommunicationStyle            string
	Availability, BaseLocation                     string
	Skills, TechnicalSkills, Languages             []string
	PreferredCauses                                []string
	Latitude, Longitude                            *float64
}

type demoTask struct {
	ID, Title, Type, Severity, Notes, Status         string
	LocationName, SponsorCompanyID, Category         string
	MinimumMedicalTraining                           string
	RequiredSkills, ComplementarySkills              []string
	PreferredLanguages, PreferredCommunicationStyles []string
	ContextTags, TimeWindows, AssignedVolunteerIDs   []string
	Latitude, Longitude                              *float64
	CreatedAt, UpdatedAt                             time.Time
	CompletedAt                                      *time.Time
}

func seedDemoData(ctx context.Context, tx *sql.Tx) error {
	var hasUsers bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&hasUsers); err != nil {
		return err
	}
	if hasUsers {
		return nil
	}

	raw, err := helphive.DatabaseAssets.ReadFile("data/db.json")
	if err != nil {
		return err
	}
	var demo demoFixtures
	if err := json.Unmarshal(raw, &demo); err != nil {
		return fmt.Errorf("decode fixtures: %w", err)
	}

	for _, company := range demo.Companies {
		details := cmp.Or(company.Details, company.Name+" contributes funds and volunteer hours into HelpHive response lanes.")
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO companies (id, name, details) VALUES ($1, $2, $3)
			ON CONFLICT (id) DO NOTHING
		`, company.ID, company.Name, details); err != nil {
			return fmt.Errorf("insert demo company %s: %w", company.ID, err)
		}
	}
	volunteers, reporter, err := seedDemoAccounts(ctx, tx, demo.Users)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	if err := seedDemoTasks(ctx, tx, demo.Tasks, volunteers, reporter, now); err != nil {
		return err
	}
	for _, message := range demo.Messages {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO messages (id, phone_number, direction, from_user, body, media_url, timestamp)
			VALUES ($1, $2::text, 'incoming', $2::text, $3, $4, $5)
			ON CONFLICT (id) DO NOTHING
		`, message.ID, message.From, message.Body, message.MediaURL, seedTime(message.CreatedAt, now)); err != nil {
			return fmt.Errorf("insert demo message %s: %w", message.ID, err)
		}
	}

	return seedDemoReview(ctx, tx)
}

func seedDemoAccounts(ctx context.Context, tx *sql.Tx, users []demoUser) (map[string]string, string, error) {
	location, err := seedLocationExpression(ctx, tx, "volunteers", 11)
	if err != nil {
		return nil, "", err
	}
	profileQuery := fmt.Sprintf(`
		INSERT INTO volunteers (id, user_id, skills, technical_skills, languages, medical_training,
			communication_style, preferred_causes, availability, base_location, location)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, %s)
	`, location)
	volunteers := make(map[string]string, len(users))
	var reporter string
	for _, user := range users {
		role := demoRole(user.Role)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO users (id, name, email, password_hash, role, company_id)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''))
		`, user.ID, user.Name, values.NormalizeToken(user.Email), user.PasswordHash, role, user.CompanyID); err != nil {
			return nil, "", fmt.Errorf("insert demo user %s: %w", user.ID, err)
		}
		volunteerID := values.CreateID("volunteer")
		if _, err := tx.ExecContext(ctx, profileQuery,
			volunteerID, user.ID, values.NormalizeList(user.Skills), values.NormalizeList(user.TechnicalSkills),
			values.NormalizeList(user.Languages), volunteer.NormalizeMedicalTraining(user.MedicalTraining),
			volunteer.NormalizeCommunicationStyle(user.CommunicationStyle), values.NormalizeList(user.PreferredCauses),
			user.Availability, user.BaseLocation, seedPoint(user.Latitude, user.Longitude),
		); err != nil {
			return nil, "", fmt.Errorf("insert demo volunteer %s: %w", user.ID, err)
		}
		volunteers[user.ID] = volunteerID
		if reporter == "" && (role == "ngo" || role == "admin") {
			reporter = user.ID
		}
	}
	return volunteers, reporter, nil
}

func seedDemoTasks(ctx context.Context, tx *sql.Tx, tasks []demoTask, volunteers map[string]string, reporter string, now time.Time) error {
	if len(tasks) > 0 && reporter == "" {
		return fmt.Errorf("demo tasks require an admin or NGO account")
	}
	location, err := seedLocationExpression(ctx, tx, "tasks", 18)
	if err != nil {
		return err
	}
	query := fmt.Sprintf(`
		INSERT INTO tasks (id, ngo_id, company_id, title, type, severity, description, source,
			location_name, required_skills, complementary_skills, preferred_languages,
			preferred_communication_styles, context_tags, minimum_medical_training, category,
			time_windows, people_served, location, is_assigned, status, completed_at, created_at, updated_at)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, 'seed',
			$8, $9, $10, $11, $12, $13, $14, $15, $16, $17, %s, $19, $20, $21, $22, $23)
	`, location)
	type contributionKey struct {
		company string
		month   time.Time
	}
	contributions := make(map[contributionKey]int)
	for _, fixture := range tasks {
		status := task.StatusOpen
		if fixture.CompletedAt != nil {
			status = task.StatusCompleted
		}
		status = task.NormalizeStatus(fixture.Status, status)
		severity := values.NormalizeToken(fixture.Severity)
		switch severity {
		case "critical", "urgent", "stable":
		default:
			severity = "stable"
		}
		peopleServed := 0
		if fixture.Status == "completed" {
			peopleServed = demoPeopleServed(fixture.Type, severity)
		}
		updated := seedTime(fixture.UpdatedAt, now)
		if _, err := tx.ExecContext(ctx, query,
			fixture.ID, reporter, fixture.SponsorCompanyID, fixture.Title, fixture.Type, severity,
			cmp.Or(fixture.Notes, fixture.Title), fixture.LocationName, values.NormalizeList(fixture.RequiredSkills),
			values.NormalizeList(fixture.ComplementarySkills), values.NormalizeList(fixture.PreferredLanguages),
			values.NormalizeList(fixture.PreferredCommunicationStyles), values.NormalizeList(fixture.ContextTags),
			volunteer.NormalizeMedicalTraining(fixture.MinimumMedicalTraining), cmp.Or(fixture.Category, "operations"),
			values.NormalizeList(fixture.TimeWindows), peopleServed, seedPoint(fixture.Latitude, fixture.Longitude),
			len(fixture.AssignedVolunteerIDs) > 0, status, fixture.CompletedAt, seedTime(fixture.CreatedAt, now), updated,
		); err != nil {
			return fmt.Errorf("insert demo task %s: %w", fixture.ID, err)
		}
		for _, userID := range fixture.AssignedVolunteerIDs {
			if volunteerID := volunteers[userID]; volunteerID != "" {
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO assignments (id, task_id, volunteer_id, assigned_at)
					VALUES ($1, $2, $3, $4)
				`, values.CreateID("assignment"), fixture.ID, volunteerID, updated); err != nil {
					return fmt.Errorf("assign demo task %s: %w", fixture.ID, err)
				}
			}
		}
		if fixture.CompletedAt != nil && fixture.SponsorCompanyID != "" {
			date := fixture.CompletedAt.UTC()
			month := time.Date(date.Year(), date.Month(), 15, 10, 0, 0, 0, time.UTC)
			contributions[contributionKey{fixture.SponsorCompanyID, month}]++
		}
	}
	for key, count := range contributions {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO contributions (id, company_id, volunteer_hours, funds, date)
			VALUES ($1, $2, $3, $4, $5)
		`, values.CreateID("contribution"), key.company, count*6, count*25000, key.month); err != nil {
			return fmt.Errorf("insert demo contribution for %s: %w", key.company, err)
		}
	}
	return nil
}

func seedDemoReview(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
		WITH updated_task AS (
			UPDATE tasks
			SET status = 'pending_review', updated_at = now()
			WHERE id = (
				SELECT id FROM tasks
				WHERE source = 'seed' AND completed_at IS NULL AND severity IN ('critical', 'urgent')
				ORDER BY id LIMIT 1
			)
			RETURNING id, type, severity, location_name
		)
		INSERT INTO reviews (id, task_id, source, raw_text, confidence, suggested_type, suggested_severity, suggested_location)
		SELECT $1, id, 'ocr', $2, 0.74, type, severity, location_name FROM updated_task
	`, values.CreateID("review"), "पाणी कमी आहे शिवाजीनगर 14 घरे")
	return err
}

func seedLocationExpression(ctx context.Context, tx *sql.Tx, table string, parameter int) (string, error) {
	var columnType string
	err := tx.QueryRowContext(ctx, `
		SELECT t.typname
		FROM pg_attribute a JOIN pg_type t ON t.oid = a.atttypid
		WHERE a.attrelid = to_regclass($1) AND a.attname = 'location' AND NOT a.attisdropped
	`, table).Scan(&columnType)
	if err != nil {
		return "", fmt.Errorf("read %s location type: %w", table, err)
	}
	switch columnType {
	case "jsonb":
		return fmt.Sprintf("$%d::jsonb", parameter), nil
	case "geography":
		return fmt.Sprintf("ST_SetSRID(ST_GeomFromGeoJSON($%d::text), 4326)::geography", parameter), nil
	default:
		return "", fmt.Errorf("unsupported %s location type %q", table, columnType)
	}
}

func seedPoint(latitude, longitude *float64) any {
	if latitude == nil || longitude == nil {
		return nil
	}
	point := geo.PointFromCoordinates(geo.Coordinates{Latitude: *latitude, Longitude: *longitude})
	if point == nil {
		return nil
	}
	raw, _ := json.Marshal(point)
	return string(raw)
}

func seedTime(value, fallback time.Time) time.Time {
	if value.IsZero() {
		return fallback
	}
	return value
}

func demoRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "admin":
		return "admin"
	case "ngo", "ngo_worker":
		return "ngo"
	case "corporate", "csr_partner":
		return "corporate"
	default:
		return "volunteer"
	}
}

func demoPeopleServed(taskType, severity string) int {
	base := 22.0
	switch taskType {
	case "food":
		base = 28
	case "medical":
		base = 18
	}
	switch severity {
	case "critical":
		base *= 1.5
	case "urgent":
		base *= 1.2
	}
	return int(math.Round(base))
}
