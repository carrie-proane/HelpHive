// Package trust evaluates task confirmations and records reporter outcomes.
package trust

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const (
	HighTrustThreshold = 0.8
	LowTrustThreshold  = 0.4
)

type Status string

const (
	StatusAutoAccepted Status = "auto_accepted"
	StatusConfirmed    Status = "confirmed"
	StatusPending      Status = "pending"
)

func EvaluateTaskStatus(trustScore float64, confirmationCount int) Status {
	if trustScore >= HighTrustThreshold {
		return StatusAutoAccepted
	}

	requiredConfirmations := 2
	if trustScore < LowTrustThreshold {
		requiredConfirmations = 4
	}
	if confirmationCount >= requiredConfirmations {
		return StatusConfirmed
	}

	return StatusPending
}

type Score struct {
	TrustScore       float64
	ReportsTotal     int
	ReportsConfirmed int
}

// UpdateTrustScore adds one report outcome to the caller's transaction.
// A nil score and nil error indicate that the user does not exist.
func UpdateTrustScore(ctx context.Context, tx *sql.Tx, userID string, wasValid bool) (*Score, error) {
	if tx == nil {
		return nil, errors.New("a database transaction is required to update trust scores")
	}

	confirmedIncrement := 0
	if wasValid {
		confirmedIncrement = 1
	}

	// PostgreSQL evaluates the assignments against the old row. The smoothing
	// denominator includes the new report and the two prior observations.
	var score Score
	err := tx.QueryRowContext(ctx, `
		UPDATE users
		SET reports_total = COALESCE(reports_total, 0) + 1,
		    reports_confirmed = COALESCE(reports_confirmed, 0) + $2::integer,
		    trust_score = (COALESCE(reports_confirmed, 0) + $2::integer + 1)::double precision
		                  / (COALESCE(reports_total, 0) + 3)
		WHERE id = $1
		RETURNING trust_score, reports_total, reports_confirmed
	`, userID, confirmedIncrement).Scan(&score.TrustScore, &score.ReportsTotal, &score.ReportsConfirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("update trust score for user %q: %w", userID, err)
	}
	return &score, nil
}
