package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

// RunTaskDispatchQueue consumes tasks created or reopened by any intake path.
// A short-lived PostgreSQL claim allows multiple servers to share the worker
// load, while the reservation itself uses the normal task and volunteer locks.
func (s TaskStore) RunTaskDispatchQueue(ctx context.Context, config dispatch.Config) {
	options := dispatch.SearchOptions{
		NearbyOptions: dispatch.NearbyOptions{RadiusMeters: config.DefaultRadiusMeters, SpeedKMPH: config.AverageSpeedKMPH},
		Config:        config,
	}
	if options.RadiusMeters <= 0 {
		return
	}
	for ctx.Err() == nil {
		worked, err := s.processDispatchTask(ctx, options)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Warn("Task dispatch queue will retry", "error", err)
		}
		if worked && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (s TaskStore) processDispatchTask(ctx context.Context, options dispatch.SearchOptions) (bool, error) {
	claim := values.CreateID("dispatch_claim")
	var id string
	request, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := s.pool.QueryRowContext(request, `
		WITH next_task AS (
			SELECT task_id FROM dispatch_task_queue
			WHERE available_at <= clock_timestamp()
			ORDER BY queued_at, task_id LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		UPDATE dispatch_task_queue q
		SET lease_token = $1, available_at = clock_timestamp() + interval '30 seconds'
		FROM next_task WHERE q.task_id = next_task.task_id RETURNING q.task_id
	`, claim).Scan(&id)
	cancel()
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	// Keep the work deadline shorter than the claim lease. If the process
	// stops unexpectedly the lease expires and another worker can retry.
	request, cancel = context.WithTimeout(ctx, 15*time.Second)
	err = s.offerTaskToVolunteer(request, id, options)
	cancel()
	// Release failed work even during graceful shutdown. The token prevents an
	// old worker from removing a newer request for the same task.
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer stop()
	if err != nil {
		_, releaseErr := s.pool.ExecContext(finish, `
			UPDATE dispatch_task_queue SET lease_token = NULL, available_at = clock_timestamp() + interval '5 seconds'
			WHERE task_id = $1 AND lease_token = $2
		`, id, claim)
		return true, errors.Join(err, releaseErr)
	}
	_, err = s.pool.ExecContext(finish, "DELETE FROM dispatch_task_queue WHERE task_id = $1 AND lease_token = $2", id, claim)
	return true, err
}

type rankedVolunteer struct {
	candidate task.Candidate
	trust     float64
	entry     rankedTask
}

func (s TaskStore) offerTaskToVolunteer(ctx context.Context, id string, options dispatch.SearchOptions) error {
	ranked, err := s.rankAutomaticVolunteers(ctx, id, options)
	if err != nil {
		return err
	}
	for _, volunteer := range ranked {
		offer, _, err := s.reserveDispatchOffer(ctx, volunteer.entry, volunteer.candidate, options.NearbyOptions)
		if err != nil || offer != nil {
			return err
		}
	}
	return nil
}

func (s TaskStore) rankAutomaticVolunteers(ctx context.Context, id string, options dispatch.SearchOptions) ([]rankedVolunteer, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	work, err := loadWork(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, task.ErrTaskNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if work.Status != task.StatusOpen || !work.OpenForWork() || work.IsAssigned || work.Coordinates == nil ||
		geo.ValidateCoordinates(*work.Coordinates, "task.location") != nil || slices.ContainsFunc(work.Assignments, task.Assignment.InProgress) {
		return nil, nil
	}
	ids, err := redisDispatchMembers(ctx, tx, options, *work.Coordinates, true)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT v.id, COALESCE(u.trust_score, 0.5)
		FROM volunteers v JOIN users u ON u.id = v.user_id
		WHERE u.role = 'volunteer' AND v.dispatch_mode = $1 AND v.is_available AND v.location IS NOT NULL
		  AND ($2::text[] IS NULL OR v.id = ANY($2::text[]))
		  AND NOT EXISTS (
		    SELECT 1 FROM assignments a JOIN tasks t ON t.id = a.task_id
		    WHERE a.volunteer_id = v.id AND a.status IN ('pending', 'active')
		      AND t.status IN ('open', 'in_progress', 'auto_accepted') AND t.completed_at IS NULL
		  )
	`, dispatch.ModeAutoAssign, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	trust := make(map[string]float64)
	var eligibleIDs []string
	for rows.Next() {
		var profile string
		var score float64
		if err := rows.Scan(&profile, &score); err != nil {
			return nil, err
		}
		trust[profile] = score
		eligibleIDs = append(eligibleIDs, profile)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(eligibleIDs) == 0 {
		return nil, nil
	}
	// Decode only eligible profiles, retaining deterministic tie order.
	roster, err := queryCandidates(ctx, tx, candidateSelection+" WHERE v.id = ANY($1::text[]) ORDER BY v.id", eligibleIDs)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	var ranked []rankedVolunteer
	for _, candidate := range roster {
		reliability, available := trust[candidate.ProfileID]
		if !available || candidate.Coordinates == nil || geo.ValidateCoordinates(*candidate.Coordinates, "volunteer.location") != nil ||
			!canReserveOffer(work, candidate.ProfileID) {
			continue
		}
		if match, score, eligible := dispatch.ScoreOffer(work, candidate, reliability, options.NearbyOptions); eligible {
			ranked = append(ranked, rankedVolunteer{candidate, reliability, rankedTask{work, match, score}})
		}
	}
	compare := func(a, b rankedVolunteer) int { return cmp.Compare(b.entry.score, a.entry.score) }
	slices.SortStableFunc(ranked, compare)
	routes := make([]dispatch.RouteCandidate, 0, len(ranked))
	for i := range ranked {
		routes = append(routes, dispatch.RouteCandidate{Origin: *ranked[i].candidate.Coordinates,
			Destination: *work.Coordinates, Match: &ranked[i].entry.match})
	}
	dispatch.RefineRoutes(ctx, options.Config, routes)
	for i := range ranked {
		ranked[i].entry.score = dispatch.OfferScore(work, ranked[i].trust, ranked[i].entry.match)
	}
	slices.SortStableFunc(ranked, compare)
	return ranked, nil
}
