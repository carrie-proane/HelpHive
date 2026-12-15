package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/trust"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

func (s TaskStore) Complete(ctx context.Context, id string, actor account.User, notes string) (task.TaskPayload, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.TaskPayload{}, err
	}
	defer tx.Rollback()
	work, assignment, _, err := completionWork(ctx, tx, id, actor)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if !work.IsComplete() {
		if assignment.InProgress() {
			if err := lockRewardUsers(ctx, tx, actor.ID, ""); err != nil {
				return task.TaskPayload{}, err
			}
		}
		if err := finishWork(ctx, tx, work); err != nil {
			return task.TaskPayload{}, err
		}
		if assignment.InProgress() {
			_, err := tx.ExecContext(ctx, `
				INSERT INTO dispatch_outcomes (id, task_id, volunteer_id, assignment_id, outcome, notes)
				VALUES ($1, $2, $3, $4, 'completed', $5)
			`, values.CreateID("dispatch_outcome"), work.ID, assignment.VolunteerID, assignment.ID, strings.TrimSpace(notes))
			if err != nil {
				return task.TaskPayload{}, err
			}
			if _, err := trust.UpdateTrustScore(ctx, tx, actor.ID, true); err != nil {
				return task.TaskPayload{}, err
			}
		}
		work, err = loadWork(ctx, tx, id)
		if err != nil {
			return task.TaskPayload{}, err
		}
	}
	candidates, err := listTaskCandidates(ctx, tx)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if err := tx.Commit(); err != nil {
		return task.TaskPayload{}, err
	}
	return task.NewRoster(candidates).Payload(work, actor.ID), nil
}

func (s TaskStore) SubmitFeedback(ctx context.Context, id string, actor account.User, input task.FeedbackInput) (task.Feedback, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.Feedback{}, err
	}
	defer tx.Rollback()
	work, _, profileID, err := completionWork(ctx, tx, id, actor)
	if err != nil {
		return task.Feedback{}, err
	}
	// The task row lock serializes feedback and protects the rewards across retries.
	existing, err := feedbackForTask(ctx, tx, id, profileID)
	if err == nil {
		if existing.VolunteerID == profileID {
			return existing, nil
		}
		return task.Feedback{}, task.ErrFeedbackExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return task.Feedback{}, err
	}
	if err := lockRewardUsers(ctx, tx, actor.ID, work.ReporterID); err != nil {
		return task.Feedback{}, err
	}
	if profileID == "" {
		profileID, err = ensureTaskVolunteer(ctx, tx, actor.ID)
		if err != nil {
			return task.Feedback{}, err
		}
	}
	if !work.IsComplete() {
		if err := finishWork(ctx, tx, work); err != nil {
			return task.Feedback{}, err
		}
	}
	var feedback task.Feedback
	err = tx.QueryRowContext(ctx, `
		INSERT INTO task_feedback (id, task_id, volunteer_id, rating, verified, comments)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, task_id, volunteer_id, rating, verified, COALESCE(comments, ''), created_at
	`, values.CreateID("feedback"), work.ID, profileID, input.Rating, input.Verified, input.Comments).
		Scan(&feedback.ID, &feedback.TaskID, &feedback.VolunteerID, &feedback.Rating, &feedback.Verified,
			&feedback.Comments, &feedback.CreatedAt)
	if err != nil {
		return task.Feedback{}, err
	}
	if _, err := trust.UpdateTrustScore(ctx, tx, work.ReporterID, input.Verified); err != nil {
		return task.Feedback{}, err
	}
	points := 10
	if input.Verified {
		points = 50
	}
	if err := awardTaskPoints(ctx, tx, actor.ID, points); err != nil {
		return task.Feedback{}, err
	}
	if err := tx.Commit(); err != nil {
		return task.Feedback{}, err
	}
	return feedback, nil
}

func completionWork(ctx context.Context, tx *sql.Tx, id string, actor account.User) (task.Work, task.Assignment, string, error) {
	work, err := lockWork(ctx, tx, id)
	if err != nil {
		return task.Work{}, task.Assignment{}, "", err
	}
	profileID, err := taskVolunteerID(ctx, tx, actor.ID)
	if err != nil {
		return task.Work{}, task.Assignment{}, "", err
	}
	assignment := latestTaskAssignment(work, profileID)
	member := assignment.InProgress() || (work.IsComplete() && assignment.Status == task.AssignmentCompleted)
	if actor.Role != "admin" && actor.Role != "ngo" && (actor.Role != "volunteer" || !member) {
		return task.Work{}, task.Assignment{}, "", task.ErrCannotComplete
	}
	if !work.OpenForWork() && !work.IsComplete() {
		return task.Work{}, task.Assignment{}, "", task.ErrNotCompletable
	}
	return work, assignment, profileID, nil
}

func finishWork(ctx context.Context, tx *sql.Tx, work task.Work) error {
	var releasing []string
	for _, assignment := range work.Assignments {
		if assignment.InProgress() {
			releasing = append(releasing, assignment.VolunteerID)
		}
	}
	if err := lockTaskVolunteers(ctx, tx, releasing); err != nil {
		return err
	}
	people := work.PeopleServed
	if people == 0 {
		people = task.InferPeopleServed(work.Type, work.Severity)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET completed_at = now(), status = $2, people_served = $3, updated_at = now() WHERE id = $1
	`, work.ID, task.StatusCompleted, people); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE assignments SET status = 'completed' WHERE task_id = $1 AND status IN ('active', 'pending')
	`, work.ID); err != nil {
		return err
	}
	if len(releasing) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE volunteers v SET is_available = NOT EXISTS (
			SELECT 1 FROM assignments a JOIN tasks t ON t.id = a.task_id
			WHERE a.volunteer_id = v.id AND a.status IN ('active', 'pending')
			  AND t.status IN ($2, $3) AND t.completed_at IS NULL
		)
		WHERE v.id = ANY($1::text[])
	`, releasing, task.StatusOpen, task.StatusInProgress)
	return err
}

func feedbackForTask(ctx context.Context, tx *sql.Tx, id, profileID string) (task.Feedback, error) {
	var existing task.Feedback
	err := tx.QueryRowContext(ctx, `
		SELECT id, task_id, volunteer_id, rating, verified, COALESCE(comments, ''), created_at
		FROM task_feedback WHERE task_id = $1
		ORDER BY (volunteer_id = $2) DESC, created_at, id LIMIT 1
	`, id, profileID).Scan(&existing.ID, &existing.TaskID, &existing.VolunteerID, &existing.Rating,
		&existing.Verified, &existing.Comments, &existing.CreatedAt)
	return existing, err
}

func lockRewardUsers(ctx context.Context, tx *sql.Tx, a, b string) error {
	// Profile updates lock users before volunteer rows. Use the same order,
	// with a consistent order between users shared by different tasks.
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM users WHERE id IN ($1, $2) ORDER BY id FOR NO KEY UPDATE
	`, a, b)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
	}
	return rows.Err()
}

func awardTaskPoints(ctx context.Context, tx *sql.Tx, id string, added int) error {
	var points, confirmed int
	var score float64
	var badges []byte
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(points, 0), COALESCE(reports_confirmed, 0), COALESCE(trust_score, 0),
		       COALESCE(array_to_json(badges), '[]'::json)
		FROM users WHERE id = $1
	`, id).Scan(&points, &confirmed, &score, &badges)
	if err != nil {
		return err
	}
	var current []string
	if err := json.Unmarshal(badges, &current); err != nil {
		return err
	}
	points += added
	_, err = tx.ExecContext(ctx, "UPDATE users SET points = $2, badges = $3 WHERE id = $1",
		id, points, account.AwardedBadges(current, points, confirmed, score))
	return err
}
