package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

func (s TaskStore) Nearby(ctx context.Context, actor account.User, target string, options dispatch.NearbyOptions) ([]dispatch.NearbyTask, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	id, err := dispatchVolunteer(ctx, tx, actor, target)
	if err != nil {
		return nil, err
	}
	candidates, err := listTaskCandidates(ctx, tx)
	if err != nil {
		return nil, err
	}
	position := slices.IndexFunc(candidates, func(candidate task.Candidate) bool {
		return candidate.ProfileID == id
	})
	if position == -1 {
		return nil, dispatch.ErrVolunteerNotFound
	}
	candidate := candidates[position]
	if candidate.Coordinates == nil || geo.ValidateCoordinates(*candidate.Coordinates, "volunteer.location") != nil {
		return nil, dispatch.ErrLocationRequired
	}

	rows, err := tx.QueryContext(ctx, workSelection+`
		WHERE t.status = $1 AND t.completed_at IS NULL AND t.location IS NOT NULL AND NOT t.is_assigned
		  AND NOT EXISTS (
			SELECT 1 FROM assignments a WHERE a.task_id = t.id
			  AND (a.status IN ('pending', 'active') OR (a.volunteer_id = $2 AND a.status = 'declined'))
		  )
		ORDER BY t.id
	`, task.StatusOpen, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type candidateTask struct {
		work     task.Work
		match    dispatch.NearbyMatch
		distance float64
	}
	var matches []candidateTask
	for rows.Next() {
		work, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		if match, distance, visible := dispatch.EstimateNearby(work, candidate, options); visible {
			matches = append(matches, candidateTask{work, match, distance})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(matches, func(a, b candidateTask) int {
		if options.SortByUrgency {
			if delta := cmp.Compare(severityOrder(a.work.Severity), severityOrder(b.work.Severity)); delta != 0 {
				return delta
			}
		}
		return cmp.Compare(a.distance, b.distance)
	})

	const nearbyLimit = 100
	roster := task.NewRoster(candidates)
	matches = matches[:min(len(matches), nearbyLimit)]
	result := make([]dispatch.NearbyTask, 0, len(matches))
	for _, entry := range matches {
		result = append(result, dispatch.NearbyTask{
			TaskPayload: roster.Payload(entry.work, actor.ID), Match: entry.match,
		})
	}
	return result, nil
}
