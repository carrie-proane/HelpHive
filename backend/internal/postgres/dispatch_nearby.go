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

func (s TaskStore) Nearby(ctx context.Context, actor account.User, target string, options dispatch.SearchOptions) ([]dispatch.NearbyTask, error) {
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
	ids, err := redisDispatchMembers(ctx, tx, options, *candidate.Coordinates, false)
	if err != nil {
		return nil, err
	}

	rows, err := tx.QueryContext(ctx, workSelection+`
		WHERE t.status = $1 AND t.completed_at IS NULL AND t.location IS NOT NULL AND NOT t.is_assigned
		  AND ($3::text[] IS NULL OR t.id = ANY($3::text[]))
		  AND NOT EXISTS (
			SELECT 1 FROM assignments a WHERE a.task_id = t.id
			  AND (a.status IN ('pending', 'active') OR (a.volunteer_id = $2 AND a.status = 'declined'))
		  )
		ORDER BY t.id
	`, task.StatusOpen, id, ids)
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
		if match, distance, visible := dispatch.EstimateNearby(work, candidate, options.NearbyOptions); visible {
			matches = append(matches, candidateTask{work, match, distance})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	compare := func(a, b candidateTask) int {
		if options.SortByUrgency {
			if delta := cmp.Compare(severityOrder(a.work.Severity), severityOrder(b.work.Severity)); delta != 0 {
				return delta
			}
		}
		return cmp.Compare(a.distance, b.distance)
	}
	slices.SortStableFunc(matches, compare)
	routes := make([]dispatch.RouteCandidate, 0, len(matches))
	for i := range matches {
		routes = append(routes, dispatch.RouteCandidate{Origin: *candidate.Coordinates, Destination: *matches[i].work.Coordinates, Match: &matches[i].match})
	}
	dispatch.RefineRoutes(ctx, options.Config, routes)
	for i := range matches {
		if matches[i].match.RouteProvider != "haversine_fallback" {
			matches[i].distance = float64(matches[i].match.RouteDistanceMeters)
		}
	}
	slices.SortStableFunc(matches, compare)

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

// Build a Redis index from the same repeatable-read snapshot used to load work.
// This keeps new tasks and availability changes visible even after Redis fails
// or another application instance updates the database.
func redisDispatchMembers(ctx context.Context, tx *sql.Tx, options dispatch.SearchOptions, origin geo.Coordinates, searchVolunteers bool) ([]string, error) {
	if !options.Config.UseRedis {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT 'volunteer', v.id, v.location::text,
		       jsonb_build_object('id', v.id, 'userId', v.user_id, 'isAvailable', true,
		          'skills', v.skills, 'technicalSkills', v.technical_skills, 'languages', v.languages, 'updatedAt', now())
		FROM volunteers v JOIN users u ON u.id = v.user_id
		WHERE u.role = 'volunteer' AND v.is_available AND v.location IS NOT NULL
		  AND NOT EXISTS (
		    SELECT 1 FROM assignments a JOIN tasks t ON t.id = a.task_id
		    WHERE a.volunteer_id = v.id AND a.status IN ('pending', 'active')
		      AND t.status IN ('open', 'in_progress', 'auto_accepted') AND t.completed_at IS NULL
		  )
		UNION ALL
		SELECT 'task', t.id, t.location::text,
		       jsonb_build_object('id', t.id, 'type', t.type, 'severity', t.severity,
		          'requiredSkills', t.required_skills, 'preferredLanguages', t.preferred_languages,
		          'isDispatchable', true, 'updatedAt', now())
		FROM tasks t
		WHERE t.status = 'open' AND t.completed_at IS NULL AND NOT t.is_assigned AND t.location IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM assignments a WHERE a.task_id = t.id AND a.status IN ('pending', 'active'))
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var volunteers, tasks []dispatch.IndexedMember
	for rows.Next() {
		var kind, id, raw, metadata string
		if err := rows.Scan(&kind, &id, &raw, &metadata); err != nil {
			return nil, err
		}
		point, ok := accountCoordinates(raw)
		if !ok {
			continue
		}
		member := dispatch.IndexedMember{SpatialMember: dispatch.SpatialMember{ID: id, Coordinates: point}, Metadata: metadata}
		if kind == "volunteer" {
			volunteers = append(volunteers, member)
		} else {
			tasks = append(tasks, member)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return dispatch.SearchRedis(ctx, options.Config, volunteers, tasks, searchVolunteers, origin, options.RadiusMeters), nil
}
