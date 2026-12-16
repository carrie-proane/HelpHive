package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

func (s TaskStore) UpdateDispatchLocation(ctx context.Context, key string, actor account.User, input dispatch.AvailabilityUpdate, mode string) (dispatch.VolunteerLocation, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return dispatch.VolunteerLocation{}, err
	}
	defer tx.Rollback()
	profileID, userID, err := lookupDispatchVolunteer(ctx, tx, key)
	if err != nil {
		return dispatch.VolunteerLocation{}, err
	}
	if actor.Role != "admin" && userID != actor.ID {
		return dispatch.VolunteerLocation{}, dispatch.ErrVolunteerAccess
	}
	if err := lockTaskVolunteers(ctx, tx, []string{profileID}); err != nil {
		return dispatch.VolunteerLocation{}, err
	}

	if input.Coordinates != nil {
		location, err := seedLocationExpression(ctx, tx, "volunteers", 2)
		if err != nil {
			return dispatch.VolunteerLocation{}, err
		}
		query := fmt.Sprintf("UPDATE volunteers SET location = %s WHERE id = $1", location)
		if _, err := tx.ExecContext(ctx, query, profileID, seedPoint(&input.Coordinates.Latitude, &input.Coordinates.Longitude)); err != nil {
			return dispatch.VolunteerLocation{}, err
		}
	}
	if input.Available != nil {
		if err := setVolunteerAvailability(ctx, tx, []string{profileID}, *input.Available); err != nil {
			return dispatch.VolunteerLocation{}, err
		}
	}
	if mode != "" {
		if _, err := tx.ExecContext(ctx, "UPDATE volunteers SET dispatch_mode = $2 WHERE id = $1 AND dispatch_mode <> $2", profileID, mode); err != nil {
			return dispatch.VolunteerLocation{}, err
		}
	}

	var raw, storedMode string
	var available bool
	err = tx.QueryRowContext(ctx, "SELECT COALESCE(location::text, ''), is_available, dispatch_mode FROM volunteers WHERE id = $1", profileID).
		Scan(&raw, &available, &storedMode)
	if err != nil {
		return dispatch.VolunteerLocation{}, err
	}
	coords, ok := accountCoordinates(raw)
	if !ok || geo.ValidateCoordinates(coords, "volunteer.location") != nil {
		return dispatch.VolunteerLocation{}, dispatch.ErrLocationRequired
	}
	status := "busy"
	if available {
		status = "available"
	}
	if err := tx.Commit(); err != nil {
		return dispatch.VolunteerLocation{}, err
	}
	return dispatch.VolunteerLocation{
		ID: profileID, UserID: userID, Status: status,
		DispatchMode: storedMode, Location: coords,
	}, nil
}

func lookupDispatchVolunteer(ctx context.Context, tx *sql.Tx, key string) (string, string, error) {
	var id, userID string
	err := tx.QueryRowContext(ctx, `
		SELECT id, user_id FROM volunteers WHERE id = $1 OR user_id = $1
		ORDER BY (user_id = $1) DESC, id LIMIT 1
	`, key).Scan(&id, &userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", dispatch.ErrVolunteerNotFound
	}
	return id, userID, err
}

func dispatchVolunteer(ctx context.Context, tx *sql.Tx, actor account.User, target string) (string, error) {
	if actor.Role == "admin" && target != "" {
		id, _, err := lookupDispatchVolunteer(ctx, tx, target)
		return id, err
	}
	return ensureTaskVolunteer(ctx, tx, actor.ID)
}

// The caller holds the volunteer row locks. A ping or task release cannot make
// a volunteer available while another live assignment is still pending or active.
func setVolunteerAvailability(ctx context.Context, tx *sql.Tx, ids []string, available bool) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE volunteers v SET is_available = $2 AND NOT EXISTS (
			SELECT 1 FROM assignments a JOIN tasks t ON t.id = a.task_id
			WHERE a.volunteer_id = v.id AND a.status IN ('active', 'pending')
			  AND t.status IN ($3, $4, $5) AND t.completed_at IS NULL
		)
		WHERE v.id = ANY($1::text[])
	`, ids, available, task.StatusOpen, task.StatusInProgress, task.StatusAutoAccepted)
	return err
}
