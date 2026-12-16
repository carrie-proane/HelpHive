package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

// OfferAutomaticTask picks one task for an available, opted-in volunteer.
// Selection is read-only. The final reservation rechecks both rows under locks.
func (s TaskStore) OfferAutomaticTask(ctx context.Context, profileID string, options dispatch.NearbyOptions) (*dispatch.Offer, error) {
	candidate, ids, err := s.rankAutomaticTasks(ctx, profileID, options)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		offered, volunteerAvailable, err := s.reserveDispatchOffer(ctx, id, candidate, options)
		if err != nil || offered != nil || !volunteerAvailable {
			return offered, err
		}
	}
	return nil, nil
}

func (s TaskStore) rankAutomaticTasks(ctx context.Context, profileID string, options dispatch.NearbyOptions) (task.Candidate, []string, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return task.Candidate{}, nil, err
	}
	defer tx.Rollback()
	point, trust, err := automaticVolunteer(ctx, tx, profileID)
	if err != nil || point == nil {
		return task.Candidate{}, nil, err
	}
	roster, err := listTaskCandidates(ctx, tx)
	if err != nil {
		return task.Candidate{}, nil, err
	}
	index := slices.IndexFunc(roster, func(candidate task.Candidate) bool {
		return candidate.ProfileID == profileID
	})
	if index == -1 {
		return task.Candidate{}, nil, nil
	}
	candidate := roster[index]
	candidate.Coordinates = point
	rows, err := tx.QueryContext(ctx, workSelection+`
		WHERE t.status = $1 AND t.completed_at IS NULL AND t.location IS NOT NULL AND NOT t.is_assigned
		  AND NOT EXISTS (
			SELECT 1 FROM assignments a WHERE a.task_id = t.id
			  AND (a.status IN ('pending', 'active') OR a.volunteer_id = $2)
		  )
		ORDER BY t.id
	`, task.StatusOpen, profileID)
	if err != nil {
		return task.Candidate{}, nil, err
	}
	defer rows.Close()
	type rankedTask struct {
		id    string
		score float64
	}
	var ranked []rankedTask
	for rows.Next() {
		work, err := scanWork(rows)
		if err != nil {
			return task.Candidate{}, nil, err
		}
		if _, score, eligible := dispatch.ScoreOffer(work, candidate, trust, options); eligible {
			ranked = append(ranked, rankedTask{work.ID, score})
		}
	}
	if err := rows.Err(); err != nil {
		return task.Candidate{}, nil, err
	}
	slices.SortStableFunc(ranked, func(a, b rankedTask) int { return cmp.Compare(b.score, a.score) })
	ids := make([]string, 0, len(ranked))
	for _, entry := range ranked {
		ids = append(ids, entry.id)
	}
	return candidate, ids, nil
}

func (s TaskStore) reserveDispatchOffer(ctx context.Context, id string, candidate task.Candidate, options dispatch.NearbyOptions) (*dispatch.Offer, bool, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	work, err := lockWork(ctx, tx, id)
	if errors.Is(err, task.ErrTaskNotFound) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !canReserveOffer(work, candidate.ProfileID) {
		return nil, true, nil
	}
	if err := lockTaskVolunteers(ctx, tx, []string{candidate.ProfileID}); err != nil {
		return nil, false, err
	}
	point, trust, err := automaticVolunteer(ctx, tx, candidate.ProfileID)
	if err != nil || point == nil {
		return nil, false, err
	}
	candidate.Coordinates = point
	match, score, eligible := dispatch.ScoreOffer(work, candidate, trust, options)
	if !eligible {
		return nil, true, nil
	}
	assignmentID := values.CreateID("assignment")
	_, err = tx.ExecContext(ctx, `
		INSERT INTO assignments (id, task_id, volunteer_id, assigned_at, status, match_score, route_time_seconds, route_distance_meters)
		VALUES ($1, $2, $3, now(), 'pending', $4, $5, $6)
	`, assignmentID, work.ID, candidate.ProfileID, score, match.RouteTimeSeconds, match.RouteDistanceMeters)
	if err != nil {
		return nil, false, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE tasks SET status = $2, is_assigned = true, updated_at = now() WHERE id = $1", work.ID, task.StatusAutoAccepted)
	if err != nil {
		return nil, false, err
	}
	if err := setVolunteerAvailability(ctx, tx, []string{candidate.ProfileID}, false); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return &dispatch.Offer{
		ID: assignmentID, Type: "task_assigned", Mode: dispatch.ModeAutoAssign,
		Task: dispatch.OfferTask{
			ID: work.ID, Title: work.Title, Description: work.Description,
			Severity: work.Severity, LocationName: work.LocationName, Location: work.Coordinates,
			RouteTimeSeconds: &match.RouteTimeSeconds, RouteDistanceMeters: &match.RouteDistanceMeters,
		},
		Score: score, Provider: match.RouteProvider,
	}, true, nil
}

func automaticVolunteer(ctx context.Context, tx *sql.Tx, id string) (*geo.Coordinates, float64, error) {
	var location string
	var score float64
	err := tx.QueryRowContext(ctx, `
		SELECT v.location::text, COALESCE(u.trust_score, 0.5)
		FROM volunteers v JOIN users u ON u.id = v.user_id
		WHERE v.id = $1 AND u.role = 'volunteer' AND v.dispatch_mode = $2 AND v.is_available AND v.location IS NOT NULL
		  AND NOT EXISTS (
			SELECT 1 FROM assignments a JOIN tasks t ON t.id = a.task_id
			WHERE a.volunteer_id = v.id AND a.status IN ('active', 'pending')
			  AND t.status IN ($3, $4, $5) AND t.completed_at IS NULL
		  )
	`, id, dispatch.ModeAutoAssign, task.StatusOpen, task.StatusInProgress, task.StatusAutoAccepted).Scan(&location, &score)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	coords, ok := accountCoordinates(location)
	if !ok || geo.ValidateCoordinates(coords, "volunteer.location") != nil {
		return nil, 0, nil
	}
	return &coords, score, nil
}

func canReserveOffer(work task.Work, volunteerID string) bool {
	if work.Status != task.StatusOpen || !work.OpenForWork() || work.IsAssigned {
		return false
	}
	return !slices.ContainsFunc(work.Assignments, func(assignment task.Assignment) bool {
		return assignment.InProgress() || assignment.VolunteerID == volunteerID
	})
}

func (s TaskStore) DispatchNotificationProfile(ctx context.Context, key string, actor account.User) (string, string, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	id, userID, err := lookupDispatchVolunteer(ctx, tx, key)
	if err != nil {
		return "", "", err
	}
	if actor.Role != "admin" && userID != actor.ID {
		return "", "", dispatch.ErrVolunteerAccess
	}
	var mode string
	err = tx.QueryRowContext(ctx, "SELECT dispatch_mode FROM volunteers WHERE id = $1", id).Scan(&mode)
	return id, mode, err
}

func (s TaskStore) PendingDispatchOffer(ctx context.Context, profileID string) (*dispatch.Offer, error) {
	var offer dispatch.Offer
	var location string
	err := s.pool.QueryRowContext(ctx, `
		SELECT a.id, a.match_score, a.route_time_seconds, a.route_distance_meters,
		       t.id, t.title, t.description, t.severity, t.location_name, COALESCE(t.location::text, '')
		FROM assignments a JOIN tasks t ON t.id = a.task_id
		WHERE a.volunteer_id = $1 AND a.status = 'pending' AND t.status = $2 AND t.completed_at IS NULL
		ORDER BY a.assigned_at, a.id LIMIT 1
	`, profileID, task.StatusAutoAccepted).Scan(&offer.ID, &offer.Score, &offer.Task.RouteTimeSeconds,
		&offer.Task.RouteDistanceMeters, &offer.Task.ID, &offer.Task.Title, &offer.Task.Description,
		&offer.Task.Severity, &offer.Task.LocationName, &location)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if point, ok := accountCoordinates(location); ok {
		offer.Task.Location = &point
	}
	offer.Type = "task_assigned"
	offer.Mode = dispatch.ModeAutoAssign
	if offer.Task.RouteTimeSeconds != nil {
		offer.Provider = "haversine_fallback"
	}
	return &offer, nil
}
