package postgres

import (
	"context"
	"database/sql"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/trust"
)

func (s TaskStore) ResolveVerification(ctx context.Context, id string, actor account.User, valid bool) (task.TaskPayload, int, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return task.TaskPayload{}, 0, err
	}
	defer tx.Rollback()
	work, err := lockWork(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, 0, err
	}
	initial, err := verificationDecision(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, 0, err
	}
	switch {
	case initial != nil && *initial != valid:
		return task.TaskPayload{}, 0, task.ErrVerificationResolved
	case initial == nil && !work.AwaitingVerification():
		return task.TaskPayload{}, 0, task.ErrNotVerifiable
	}

	reporters, err := verificationReporters(ctx, tx, id)
	if err != nil {
		return task.TaskPayload{}, 0, err
	}
	if initial == nil {
		status := task.StatusRejected
		if valid {
			status = task.StatusConfirmed
		}
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks
			SET status = $2, verification_valid = $3, updated_at = now(),
			    rejected_at = CASE WHEN $3 THEN NULL ELSE now() END
			WHERE id = $1
		`, id, status, valid)
		if err != nil {
			return task.TaskPayload{}, 0, err
		}
		for _, reporterID := range reporters {
			if _, err := trust.UpdateTrustScore(ctx, tx, reporterID, valid); err != nil {
				return task.TaskPayload{}, 0, err
			}
		}
	}
	payload, err := commitReportedTask(ctx, tx, id, actor.ID)
	return payload, len(reporters), err
}

func verificationReporters(ctx context.Context, tx *sql.Tx, id string) ([]string, error) {
	// A stable order makes simultaneous decisions involving the same users
	// acquire the reporter rows in the same order.
	rows, err := tx.QueryContext(ctx, `
		SELECT ngo_id AS reporter FROM tasks WHERE id = $1
		UNION
		SELECT reporter_id FROM task_confirmations WHERE task_id = $1 AND reporter_id IS NOT NULL
		ORDER BY reporter
	`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var reporters []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		reporters = append(reporters, id)
	}
	return reporters, rows.Err()
}
