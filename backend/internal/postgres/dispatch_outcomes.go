package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/trust"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var (
	ErrInvalidOutcome    = errors.New("invalid dispatch outcome")
	ErrOutcomeAccess     = errors.New("cannot record this dispatch outcome")
	ErrOutcomeMismatch   = errors.New("assignment does not belong to the specified task or volunteer")
	ErrOutcomeTransition = errors.New("dispatch outcome conflicts with the current task or assignment status")
)

type OutcomeInput struct {
	TaskID       string
	VolunteerID  string
	AssignmentID string
	Outcome      string
	Notes        string
	Correction   json.RawMessage
}

type DispatchOutcome struct {
	ID           string  `json:"id"`
	TaskID       string  `json:"taskId"`
	VolunteerID  *string `json:"volunteerId"`
	AssignmentID *string `json:"assignmentId"`
	Outcome      string  `json:"outcome"`
}

// RecordDispatchOutcome serializes task decisions and persists the corresponding
// record, trust change and availability updates in one transaction.
func (s TaskStore) RecordDispatchOutcome(ctx context.Context, actor account.User, input OutcomeInput) (DispatchOutcome, bool, error) {
	input.Outcome = values.NormalizeToken(input.Outcome)
	if input.Outcome == "canceled" {
		input.Outcome = "cancelled"
	}
	switch input.Outcome {
	case "accepted", "declined", "completed", "cancelled", "false":
	default:
		return DispatchOutcome{}, false, ErrInvalidOutcome
	}
	if actor.Role != "admin" && actor.Role != "ngo" && actor.Role != "volunteer" {
		return DispatchOutcome{}, false, ErrOutcomeAccess
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return DispatchOutcome{}, false, err
	}
	defer tx.Rollback()
	work, err := lockWork(ctx, tx, input.TaskID)
	if err != nil {
		return DispatchOutcome{}, false, err
	}
	assignment, userID, err := outcomeAssignment(ctx, tx, work, actor, input)
	if err != nil {
		return DispatchOutcome{}, false, err
	}
	prior, err := previousOutcome(ctx, tx, work.ID, assignment.ID, input.Outcome)
	if err == nil && prior.Outcome == input.Outcome && outcomeAlreadyApplied(work, assignment, input.Outcome) {
		if actor.Role == "volunteer" && prior.AssignmentID != nil && *prior.AssignmentID != assignment.ID {
			return DispatchOutcome{}, false, ErrOutcomeTransition
		}
		return prior, false, tx.Commit()
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return DispatchOutcome{}, false, err
	}

	if err := applyDispatchOutcome(ctx, tx, work, assignment, userID, input.Outcome); err != nil {
		return DispatchOutcome{}, false, err
	}
	if len(input.Correction) == 0 {
		input.Correction = json.RawMessage("{}")
	}
	var record DispatchOutcome
	err = tx.QueryRowContext(ctx, `
		INSERT INTO dispatch_outcomes (id, task_id, volunteer_id, assignment_id, outcome, notes, correction, created_at)
		VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5, $6, $7::jsonb, clock_timestamp())
		RETURNING id, task_id, volunteer_id, assignment_id, outcome
	`, values.CreateID("dispatch_outcome"), work.ID, assignment.VolunteerID, assignment.ID, input.Outcome,
		strings.TrimSpace(input.Notes), string(input.Correction)).
		Scan(&record.ID, &record.TaskID, &record.VolunteerID, &record.AssignmentID, &record.Outcome)
	if err != nil {
		return DispatchOutcome{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return DispatchOutcome{}, false, err
	}
	return record, true, nil
}

func outcomeAlreadyApplied(work task.Work, assignment task.Assignment, outcome string) bool {
	switch outcome {
	case "accepted":
		return assignment.Status == task.AssignmentActive
	case "declined":
		return assignment.Status == "declined"
	case "cancelled":
		if assignment.ID != "" {
			return assignment.Status == "cancelled"
		}
		return work.OpenForWork() && !work.IsAssigned && !slices.ContainsFunc(work.Assignments, task.Assignment.InProgress)
	case "completed", "false":
		// These are terminal trust events. Never apply the same recorded event twice.
		return true
	default:
		return false
	}
}

func outcomeAssignment(ctx context.Context, tx *sql.Tx, work task.Work, actor account.User, input OutcomeInput) (task.Assignment, string, error) {
	var assignment task.Assignment
	var profileID, userID string
	if input.VolunteerID != "" {
		var err error
		profileID, userID, err = lookupDispatchVolunteer(ctx, tx, input.VolunteerID)
		if err != nil {
			return assignment, "", err
		}
	}
	if actor.Role == "volunteer" {
		if userID != "" && userID != actor.ID {
			return assignment, "", ErrOutcomeAccess
		}
		if profileID == "" {
			var err error
			profileID, err = taskVolunteerID(ctx, tx, actor.ID)
			if err != nil {
				return assignment, "", err
			}
			userID = actor.ID
		}
		if profileID == "" {
			return assignment, "", ErrOutcomeAccess
		}
	}
	if input.AssignmentID != "" {
		for _, item := range work.Assignments {
			if item.ID == input.AssignmentID {
				assignment = item
				break
			}
		}
		if assignment.ID == "" || (profileID != "" && assignment.VolunteerID != profileID) {
			return task.Assignment{}, "", ErrOutcomeMismatch
		}
		if profileID == "" {
			var err error
			profileID, userID, err = lookupDispatchVolunteer(ctx, tx, assignment.VolunteerID)
			if err != nil {
				return task.Assignment{}, "", err
			}
		}
	} else if profileID != "" {
		assignment = latestTaskAssignment(work, profileID)
	}
	if actor.Role == "volunteer" && (assignment.ID == "" || userID != actor.ID) {
		return task.Assignment{}, "", ErrOutcomeAccess
	}
	if profileID != "" && assignment.ID == "" {
		return task.Assignment{}, "", dispatch.ErrAssignmentMissing
	}
	if assignment.ID == "" && (input.Outcome == "accepted" || input.Outcome == "declined") {
		return task.Assignment{}, "", dispatch.ErrAssignmentMissing
	}
	return assignment, userID, nil
}

func previousOutcome(ctx context.Context, tx *sql.Tx, taskID, assignmentID, outcome string) (DispatchOutcome, error) {
	var record DispatchOutcome
	err := tx.QueryRowContext(ctx, `
		SELECT id, task_id, volunteer_id, assignment_id, outcome FROM dispatch_outcomes
		WHERE task_id = $1 AND (
			($3 = 'false' AND outcome = 'false') OR
			($3 = 'completed' AND outcome = 'completed' AND assignment_id IS NOT DISTINCT FROM NULLIF($2, '')) OR
			($3 NOT IN ('false', 'completed') AND assignment_id IS NOT DISTINCT FROM NULLIF($2, ''))
		)
		ORDER BY created_at DESC, id DESC LIMIT 1
	`, taskID, assignmentID, outcome).
		Scan(&record.ID, &record.TaskID, &record.VolunteerID, &record.AssignmentID, &record.Outcome)
	return record, err
}

func applyDispatchOutcome(ctx context.Context, tx *sql.Tx, work task.Work, assignment task.Assignment, userID, outcome string) error {
	live := work.OpenForWork() || (!work.IsComplete() && work.Status == task.StatusAutoAccepted)
	if outcome == "completed" && work.IsComplete() {
		if assignment.ID == "" {
			return nil
		}
		if assignment.Status != task.AssignmentCompleted {
			return ErrOutcomeTransition
		}
		_, err := trust.UpdateTrustScore(ctx, tx, userID, true)
		return err
	}
	if !live {
		return ErrOutcomeTransition
	}
	if assignment.ID != "" && !assignment.InProgress() {
		return ErrOutcomeTransition
	}

	switch outcome {
	case "accepted":
		if err := lockTaskVolunteers(ctx, tx, []string{assignment.VolunteerID}); err != nil {
			return err
		}
		// Keep the scoring evidence already stored when the assignment was offered.
		if _, err := tx.ExecContext(ctx, "UPDATE assignments SET status = 'active', assigned_at = now() WHERE id = $1 AND status = 'pending'", assignment.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks SET is_assigned = true, status = CASE WHEN status = 'auto_accepted' THEN 'open' ELSE status END,
			       updated_at = now() WHERE id = $1
		`, work.ID); err != nil {
			return err
		}
		return setVolunteerAvailability(ctx, tx, []string{assignment.VolunteerID}, false)
	case "completed":
		if userID != "" {
			if _, err := trust.UpdateTrustScore(ctx, tx, userID, true); err != nil {
				return err
			}
		}
		return finishWork(ctx, tx, work)
	case "false":
		if _, err := trust.UpdateTrustScore(ctx, tx, work.ReporterID, false); err != nil {
			return err
		}
		return releaseDispatchAssignments(ctx, tx, work, "", "cancelled", true)
	case "declined", "cancelled":
		return releaseDispatchAssignments(ctx, tx, work, assignment.VolunteerID, outcome, false)
	default:
		return ErrInvalidOutcome
	}
}

// releaseDispatchAssignments keeps other active buddy assignments intact for
// individual declines/cancellations. A false report cancels all work.
func releaseDispatchAssignments(ctx context.Context, tx *sql.Tx, work task.Work, profileID, status string, rejected bool) error {
	var releasing []string
	for _, assignment := range work.Assignments {
		if assignment.InProgress() && (profileID == "" || assignment.VolunteerID == profileID) {
			releasing = append(releasing, assignment.VolunteerID)
		}
	}
	if err := lockTaskVolunteers(ctx, tx, releasing); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE assignments SET status = $3
		WHERE task_id = $1 AND ($2 = '' OR volunteer_id = $2) AND status IN ('pending', 'active')
	`, work.ID, profileID, status); err != nil {
		return err
	}
	if rejected {
		if _, err := tx.ExecContext(ctx, "UPDATE tasks SET status = 'rejected', is_assigned = false, rejected_at = now(), updated_at = now() WHERE id = $1", work.ID); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks SET status = 'open', is_assigned = false, updated_at = now()
			WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM assignments WHERE task_id = $1 AND status IN ('pending', 'active'))
		`, work.ID); err != nil {
			return err
		}
	}
	return setVolunteerAvailability(ctx, tx, releasing, true)
}
