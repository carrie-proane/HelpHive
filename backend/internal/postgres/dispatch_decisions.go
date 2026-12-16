package postgres

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

func (s TaskStore) AcceptDispatchTask(ctx context.Context, id, target string, actor account.User) (task.TaskPayload, dispatch.Assignment, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	defer tx.Rollback()
	work, err := lockWork(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	profileID, err := dispatchVolunteer(ctx, tx, actor, target)
	if err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	own := latestTaskAssignment(work, profileID)
	if !canRespondToDispatch(work, own) {
		return task.TaskPayload{}, dispatch.Assignment{}, task.ErrNotOpen
	}
	if !own.InProgress() && slices.ContainsFunc(work.Assignments, task.Assignment.InProgress) {
		return task.TaskPayload{}, dispatch.Assignment{}, dispatch.ErrTaskTaken
	}
	if err := lockTaskVolunteers(ctx, tx, []string{profileID}); err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	candidates, err := listTaskCandidates(ctx, tx)
	if err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	assignment, err := activateTaskAssignment(ctx, tx, work, profileID, candidates)
	if err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	// The task lock serializes retries and transitions across app instances.
	_, err = tx.ExecContext(ctx, `
		INSERT INTO dispatch_outcomes (id, task_id, volunteer_id, assignment_id, outcome, created_at)
		SELECT $1, a.task_id, a.volunteer_id, a.id, 'accepted', clock_timestamp()
		FROM assignments a WHERE a.id = $2 AND COALESCE((
			SELECT o.outcome FROM dispatch_outcomes o
			WHERE o.assignment_id = a.id AND o.outcome IN ('accepted', 'declined', 'cancelled')
			ORDER BY o.created_at DESC, o.id DESC LIMIT 1
		), '') <> 'accepted'
	`, values.CreateID("dispatch_outcome"), assignment.ID)
	if err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	work, err = loadWork(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	if err := tx.Commit(); err != nil {
		return task.TaskPayload{}, dispatch.Assignment{}, err
	}
	return task.NewRoster(candidates).Payload(work, actor.ID), dispatch.Assignment{
		ID: assignment.ID, TaskID: id, VolunteerID: profileID, Status: assignment.Status,
	}, nil
}

func (s TaskStore) DeclineDispatchTask(ctx context.Context, id, target, notes string, actor account.User) (string, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	work, err := lockWork(ctx, tx, id)
	if err != nil {
		return "", err
	}
	profileID, err := dispatchVolunteer(ctx, tx, actor, target)
	if err != nil {
		return "", err
	}
	assignment := latestTaskAssignment(work, profileID)
	if assignment.Status == "declined" {
		return profileID, nil
	}
	if !assignment.InProgress() {
		return "", dispatch.ErrAssignmentMissing
	}
	if !canRespondToDispatch(work, assignment) {
		return "", task.ErrNotOpen
	}
	if err := lockTaskVolunteers(ctx, tx, []string{profileID}); err != nil {
		return "", err
	}
	if err := declineAssignment(ctx, tx, work, assignment, notes); err != nil {
		return "", err
	}
	if err := setVolunteerAvailability(ctx, tx, []string{profileID}, true); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return profileID, nil
}

func declineAssignment(ctx context.Context, tx *sql.Tx, work task.Work, assignment task.Assignment, notes string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE assignments SET status = 'declined'
		WHERE task_id = $1 AND volunteer_id = $2 AND status IN ('active', 'pending')
	`, work.ID, assignment.VolunteerID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO dispatch_outcomes (id, task_id, volunteer_id, assignment_id, outcome, notes, created_at)
		VALUES ($1, $2, $3, $4, 'declined', $5, clock_timestamp())
	`, values.CreateID("dispatch_outcome"), work.ID, assignment.VolunteerID, assignment.ID, strings.TrimSpace(notes))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE tasks SET is_assigned = false, status = $2, updated_at = now()
		WHERE id = $1 AND NOT EXISTS (
			SELECT 1 FROM assignments WHERE task_id = $1 AND status IN ('active', 'pending')
		)
	`, work.ID, task.StatusOpen)
	return err
}

func canRespondToDispatch(work task.Work, assignment task.Assignment) bool {
	return work.OpenForWork() ||
		(!work.IsComplete() && work.Status == task.StatusAutoAccepted && assignment.InProgress())
}
