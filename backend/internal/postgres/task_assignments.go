package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

func (s TaskStore) Volunteer(ctx context.Context, id string, actor account.User) (task.TaskPayload, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.TaskPayload{}, err
	}
	defer tx.Rollback()
	work, err := lockWork(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if !work.OpenForWork() {
		return task.TaskPayload{}, task.ErrNotOpen
	}
	profileID, err := ensureTaskVolunteer(ctx, tx, actor.ID)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if err := lockTaskVolunteers(ctx, tx, []string{profileID}); err != nil {
		return task.TaskPayload{}, err
	}
	candidates, err := listTaskCandidates(ctx, tx)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if _, err := activateTaskAssignment(ctx, tx, work, profileID, candidates); err != nil {
		return task.TaskPayload{}, err
	}
	work, err = loadWork(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if err := tx.Commit(); err != nil {
		return task.TaskPayload{}, err
	}
	return task.NewRoster(candidates).Payload(work, actor.ID), nil
}

// The caller holds the task and volunteer row locks.
func activateTaskAssignment(ctx context.Context, tx *sql.Tx, work task.Work, profileID string, candidates []task.Candidate) (task.Assignment, error) {
	assignment := latestTaskAssignment(work, profileID)
	changed := assignment.Status != task.AssignmentActive
	if changed {
		var score float64
		for _, candidate := range candidates {
			if candidate.ProfileID == profileID {
				score = task.ComputeMatch(work, candidate, nil).Score
				break
			}
		}
		var err error
		if assignment.ID == "" {
			assignment.ID = values.CreateID("assignment")
			_, err = tx.ExecContext(ctx, `
				INSERT INTO assignments (id, task_id, volunteer_id, assigned_at, status, match_score)
				VALUES ($1, $2, $3, now(), 'active', $4)
			`, assignment.ID, work.ID, profileID, score)
		} else {
			reserved := work.Status == task.StatusAutoAccepted && assignment.Status == task.AssignmentPending
			_, err = tx.ExecContext(ctx, `
				UPDATE assignments SET status = 'active', assigned_at = now(),
				    match_score = CASE WHEN $3 THEN match_score ELSE $2 END
				WHERE id = $1
			`, assignment.ID, score, reserved)
		}
		if err != nil {
			return task.Assignment{}, err
		}
	}
	assignment.VolunteerID, assignment.Status = profileID, task.AssignmentActive
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET is_assigned = true, updated_at = now(),
		    status = CASE WHEN status = $3 THEN $4 ELSE status END
		WHERE id = $1 AND ($2 OR NOT is_assigned OR status = $3)
	`, work.ID, changed, task.StatusAutoAccepted, task.StatusOpen); err != nil {
		return task.Assignment{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE volunteers SET is_available = false WHERE id = $1 AND is_available", profileID); err != nil {
		return task.Assignment{}, err
	}
	return assignment, nil
}

func lockWork(ctx context.Context, tx *sql.Tx, id string) (task.Work, error) {
	var found string
	err := tx.QueryRowContext(ctx, "SELECT id FROM tasks WHERE id = $1 FOR UPDATE", id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return task.Work{}, task.ErrTaskNotFound
	}
	if err != nil {
		return task.Work{}, err
	}
	return loadWork(ctx, tx, found)
}

func taskVolunteerID(ctx context.Context, tx *sql.Tx, userID string) (string, error) {
	var profileID string
	err := tx.QueryRowContext(ctx, "SELECT id FROM volunteers WHERE user_id = $1", userID).Scan(&profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return profileID, err
}

func ensureTaskVolunteer(ctx context.Context, tx *sql.Tx, userID string) (string, error) {
	id, err := taskVolunteerID(ctx, tx, userID)
	if err != nil || id != "" {
		return id, err
	}
	if err := saveVolunteerProfile(ctx, tx, userID, account.VolunteerProfile{}); err != nil {
		return "", err
	}
	return taskVolunteerID(ctx, tx, userID)
}

func lockTaskVolunteers(ctx context.Context, tx *sql.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM volunteers WHERE id = ANY($1::text[]) ORDER BY id FOR NO KEY UPDATE
	`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
	}
	return rows.Err()
}

func latestTaskAssignment(work task.Work, profileID string) task.Assignment {
	var latest, pending, completed task.Assignment
	for i := len(work.Assignments) - 1; i >= 0; i-- {
		assignment := work.Assignments[i]
		if assignment.VolunteerID != profileID {
			continue
		}
		if assignment.Status == task.AssignmentActive {
			return assignment
		}
		if latest.ID == "" {
			latest = assignment
		}
		if pending.ID == "" && assignment.Status == task.AssignmentPending {
			pending = assignment
		}
		if completed.ID == "" && assignment.Status == task.AssignmentCompleted {
			completed = assignment
		}
	}
	if pending.ID != "" {
		return pending
	}
	if work.IsComplete() && completed.ID != "" {
		return completed
	}
	return latest
}
