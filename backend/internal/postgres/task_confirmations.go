package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

func (s TaskStore) ConfirmReport(ctx context.Context, id string, actor account.User, coordinates task.ConfirmationCoordinates) (task.TaskPayload, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.TaskPayload{}, err
	}
	defer tx.Rollback()
	work, err := lockWork(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if work.ReporterID == actor.ID {
		return task.TaskPayload{}, task.ErrAlreadyConfirmed
	}
	if !work.AwaitingVerification() {
		return task.TaskPayload{}, task.ErrNotVerifiable
	}
	decision, err := verificationDecision(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if decision != nil {
		return task.TaskPayload{}, task.ErrVerificationResolved
	}

	inserted, err := addTaskConfirmation(ctx, tx, work, actor.ID, coordinates)
	if err != nil {
		return task.TaskPayload{}, err
	}
	if !inserted {
		return task.TaskPayload{}, task.ErrAlreadyConfirmed
	}
	if err := lockRewardUsers(ctx, tx, actor.ID, ""); err != nil {
		return task.TaskPayload{}, err
	}
	if err := awardTaskPoints(ctx, tx, actor.ID, 10); err != nil {
		return task.TaskPayload{}, err
	}
	return commitReportedTask(ctx, tx, id, actor.ID)
}

// The caller holds the task row lock, including when a nearby report is merged.
func addTaskConfirmation(ctx context.Context, tx *sql.Tx, work task.Work, reporterID string, coords task.ConfirmationCoordinates) (bool, error) {
	if reporterID == work.ReporterID {
		return false, nil
	}
	var insertedID int
	err := tx.QueryRowContext(ctx, `
		INSERT INTO task_confirmations (task_id, reporter_id, gps_lat, gps_lng, reported_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (task_id, reporter_id) DO NOTHING RETURNING id
	`, work.ID, reporterID, coords.Latitude, coords.Longitude).Scan(&insertedID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	count := max(work.ConfirmationCount, 1) + 1
	status := task.VerificationStatus(work.ReporterTrust, count)
	if work.Status == task.StatusAutoAccepted || (work.Status == task.StatusConfirmed && status == task.StatusPending) {
		status = work.Status
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE tasks SET confirmation_count = $2, status = $3, updated_at = now() WHERE id = $1
	`, work.ID, count, status)
	return err == nil, err
}

func verificationDecision(ctx context.Context, tx *sql.Tx, id string) (*bool, error) {
	var decision *bool
	err := tx.QueryRowContext(ctx, "SELECT verification_valid FROM tasks WHERE id = $1", id).Scan(&decision)
	return decision, err
}
