package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

type IntakeStore struct {
	pool *sql.DB
}

func NewIntakeStore(pool *sql.DB) IntakeStore {
	return IntakeStore{pool: pool}
}

func (s IntakeStore) CreateManualNeed(ctx context.Context, reporterID, description string) (task.Need, error) {
	need, err := task.NewManualNeed(description)
	if err != nil {
		return task.Need{}, err
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.Need{}, err
	}
	defer tx.Rollback()

	if err := insertIntakeTask(ctx, tx, reporterID, "manual", need); err != nil {
		return task.Need{}, err
	}
	if err := tx.Commit(); err != nil {
		return task.Need{}, err
	}
	return need.Need, nil
}

// insertIntakeTask lets manual and conversational intake share the same task
// schema, including support for both JSONB and PostGIS locations.
func insertIntakeTask(ctx context.Context, tx *sql.Tx, reporterID, source string, need task.ManualNeed) error {
	location, err := seedLocationExpression(ctx, tx, "tasks", 18)
	if err != nil {
		return err
	}
	query := fmt.Sprintf(`
		INSERT INTO tasks (
			id, ngo_id, title, type, severity, description, source, location_name,
			required_skills, complementary_skills, preferred_languages, preferred_communication_styles,
			context_tags, minimum_medical_training, category, time_windows, people_served,
			location, status, reported_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8,
			$9, $10, $11, $12, $13, $14, $15, $16, $17, %s, $19, now(), now(), now()
		)
	`, location)
	_, err = tx.ExecContext(ctx, query, need.ID, reporterID, need.Title, need.Type, need.Severity,
		need.Description, source, need.LocationName, need.RequiredSkills, need.ComplementarySkills,
		need.PreferredLanguages, need.PreferredCommunicationStyles, need.ContextTags,
		need.MinimumMedicalTraining, need.Category, need.TimeWindows, need.PeopleServed,
		seedPoint(&need.Coordinates.Latitude, &need.Coordinates.Longitude), need.Status,
	)
	if err != nil {
		return fmt.Errorf("insert %s need: %w", source, err)
	}
	return nil
}

func (s IntakeStore) VettingQueue(ctx context.Context) ([]task.VettingItem, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT t.id, t.title, t.description, t.severity, t.location_name, t.people_served,
		       t.type, COALESCE(NULLIF(u.name, ''), 'Unknown'), t.created_at
		  FROM tasks AS t LEFT JOIN users AS u ON u.id = t.ngo_id
		 WHERE t.status = $1
		 ORDER BY t.updated_at DESC, t.id
	`, task.StatusPendingVetting)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]task.VettingItem, 0)
	for rows.Next() {
		var item task.VettingItem
		if err := rows.Scan(&item.ID, &item.Title, &item.Description, &item.Severity, &item.LocationName,
			&item.PeopleServed, &item.Type, &item.Reporter, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s IntakeStore) VetTask(ctx context.Context, id string, approved bool) (task.VettedTask, error) {
	status := task.StatusRejected
	if approved {
		status = task.StatusOpen
	}
	var result task.VettedTask
	err := s.pool.QueryRowContext(ctx, `
		UPDATE tasks SET status = $2, updated_at = now(), rejected_at = CASE WHEN $3 THEN NULL ELSE now() END
		WHERE id = $1 AND status = $4
		RETURNING id, title, status
	`, id, status, approved, task.StatusPendingVetting).Scan(&result.ID, &result.Title, &result.Status)
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	var exists bool
	if err := s.pool.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM tasks WHERE id = $1)", id).Scan(&exists); err != nil {
		return result, err
	}
	if exists {
		return result, task.ErrTaskNotPending
	}
	return result, task.ErrTaskNotFound
}
