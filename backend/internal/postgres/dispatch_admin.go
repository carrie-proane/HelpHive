package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/dispatch"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

// SpatialIndex reads a single PostgreSQL snapshot instead of maintaining
// separate mutable cell maps that can drift across server instances.
func (s TaskStore) SpatialIndex(ctx context.Context, resolution int) (dispatch.SpatialIndex, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT 'volunteer', v.id, v.location::text
		FROM volunteers v JOIN users u ON u.id = v.user_id
		WHERE u.role = 'volunteer' AND v.is_available AND v.location IS NOT NULL
		  AND NOT EXISTS (
			SELECT 1 FROM assignments a JOIN tasks t ON t.id = a.task_id
			WHERE a.volunteer_id = v.id AND a.status IN ('pending', 'active')
			  AND t.status IN ('open', 'in_progress', 'auto_accepted') AND t.completed_at IS NULL
		  )
		UNION ALL
		SELECT 'task', t.id, t.location::text FROM tasks t
		WHERE t.status = 'open' AND t.completed_at IS NULL AND NOT t.is_assigned AND t.location IS NOT NULL
		  AND NOT EXISTS (
			SELECT 1 FROM assignments a WHERE a.task_id = t.id AND a.status IN ('pending', 'active')
		  )
	`)
	if err != nil {
		return dispatch.SpatialIndex{}, err
	}
	defer rows.Close()
	var volunteers, tasks []dispatch.SpatialMember
	for rows.Next() {
		var kind, id, raw string
		if err := rows.Scan(&kind, &id, &raw); err != nil {
			return dispatch.SpatialIndex{}, err
		}
		point, ok := accountCoordinates(raw)
		if !ok {
			continue
		}
		member := dispatch.SpatialMember{ID: id, Coordinates: point}
		if kind == "volunteer" {
			volunteers = append(volunteers, member)
		} else {
			tasks = append(tasks, member)
		}
	}
	if err := rows.Err(); err != nil {
		return dispatch.SpatialIndex{}, err
	}
	return dispatch.BuildSpatialIndex(resolution, volunteers, tasks)
}

type MatchVolunteer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	task.Match
	VerificationReady bool     `json:"verificationReady"`
	MissingChecks     []string `json:"missingChecks"`
}

type AdminMatch struct {
	Task                string           `json:"task"`
	TaskID              string           `json:"taskId"`
	TaskTitle           string           `json:"taskTitle"`
	Category            string           `json:"category"`
	LocationName        string           `json:"locationName"`
	RequiredSkills      []string         `json:"requiredSkills"`
	ComplementarySkills []string         `json:"complementarySkills"`
	ContextTags         []string         `json:"contextTags"`
	PreferredLanguages  []string         `json:"preferredLanguages"`
	RequiresBuddy       bool             `json:"requiresBuddy"`
	SafetyMode          string           `json:"safetyMode"`
	Volunteers          []MatchVolunteer `json:"volunteers"`
	Warnings            []string         `json:"warnings"`
}

// RunAdminMatching locks the candidate tasks first, then volunteer profiles in
// ID order (the same order used by other assignment transactions).
func (s TaskStore) RunAdminMatching(ctx context.Context) ([]AdminMatch, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids, err := queryDispatchIDs(ctx, tx, `
		SELECT id FROM tasks WHERE status = 'open' AND completed_at IS NULL AND NOT is_assigned
		ORDER BY id FOR UPDATE
	`)
	if err != nil {
		return nil, err
	}
	matches := make([]AdminMatch, 0, len(ids))
	if len(ids) == 0 {
		return matches, tx.Commit()
	}
	// Re-read after waiting for row locks. Existing assignments can make an
	// otherwise open task ineligible for this batch.
	work, err := loadMatchTasks(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	lockedVolunteers, err := queryDispatchIDs(ctx, tx, `
		SELECT v.id FROM volunteers v JOIN users u ON u.id = v.user_id
		WHERE u.role = 'volunteer' ORDER BY v.id FOR NO KEY UPDATE OF v
	`)
	if err != nil {
		return nil, err
	}
	available, err := queryDispatchIDs(ctx, tx, `
		SELECT v.id FROM volunteers v JOIN users u ON u.id = v.user_id
		WHERE v.id = ANY($1::text[]) AND u.role = 'volunteer' AND v.is_available
		  AND NOT EXISTS (
			SELECT 1 FROM assignments a JOIN tasks t ON t.id = a.task_id
			WHERE a.volunteer_id = v.id AND a.status IN ('pending', 'active')
			  AND t.status IN ('open', 'in_progress', 'auto_accepted') AND t.completed_at IS NULL
		  )
		ORDER BY v.id
	`, lockedVolunteers)
	if err != nil {
		return nil, err
	}
	slices.Sort(available)
	candidates, err := listTaskCandidates(ctx, tx)
	if err != nil {
		return nil, err
	}
	pool := make(map[string]task.Candidate, len(available))
	for _, candidate := range candidates {
		if _, ok := slices.BinarySearch(available, candidate.ProfileID); ok {
			if candidate.Coordinates != nil && geo.ValidateCoordinates(*candidate.Coordinates, "volunteer.location") != nil {
				candidate.Coordinates = nil
			}
			pool[candidate.ProfileID] = candidate
		}
	}
	for _, item := range work {
		match, err := assignMatchTeam(ctx, tx, item, pool)
		if err != nil {
			return nil, err
		}
		matches = append(matches, match)
	}
	return matches, tx.Commit()
}

func queryDispatchIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func loadMatchTasks(ctx context.Context, tx *sql.Tx, ids []string) ([]task.Work, error) {
	rows, err := tx.QueryContext(ctx, workSelection+`
		WHERE t.id = ANY($1::text[]) AND t.status = 'open' AND t.completed_at IS NULL AND NOT t.is_assigned
		  AND NOT EXISTS (SELECT 1 FROM assignments a WHERE a.task_id = t.id AND a.status IN ('pending', 'active'))
		ORDER BY t.updated_at DESC, t.id
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var work []task.Work
	for rows.Next() {
		item, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		if item.Coordinates != nil && geo.ValidateCoordinates(*item.Coordinates, "task.location") != nil {
			item.Coordinates = nil
		}
		work = append(work, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(work, func(a, b task.Work) int {
		return cmp.Compare(severityOrder(a.Severity), severityOrder(b.Severity))
	})
	return work, nil
}

type rankedMatch struct {
	candidate task.Candidate
	match     task.Match
}

func assignMatchTeam(ctx context.Context, tx *sql.Tx, work task.Work, pool map[string]task.Candidate) (AdminMatch, error) {
	result := AdminMatch{
		Task: work.Title, TaskID: work.ID, TaskTitle: work.Title, Category: work.Routing.Category,
		LocationName: work.LocationName, RequiredSkills: work.Routing.RequiredSkills,
		ComplementarySkills: work.Routing.ComplementarySkills, ContextTags: work.Routing.ContextTags,
		PreferredLanguages: work.Routing.PreferredLanguages, RequiresBuddy: work.RequiresBuddy(),
		SafetyMode: "solo_allowed", Volunteers: []MatchVolunteer{}, Warnings: []string{},
	}
	target := 1
	if result.RequiresBuddy {
		target, result.SafetyMode = 2, "buddy_required"
	}
	team := make([]task.Candidate, 0, target)
	selected := make([]rankedMatch, 0, target)
	for len(team) < target {
		best, ok := bestMatch(work, pool, team)
		if !ok {
			break
		}
		team = append(team, best.candidate)
		selected = append(selected, best)
	}
	if len(team) < target {
		result.Warnings = append(result.Warnings, fmt.Sprintf("Only %d of %d recommended responders were available. The task remains open.", len(team), target))
		return result, nil
	}
	for _, entry := range selected {
		candidate := entry.candidate
		_, err := tx.ExecContext(ctx, `
			INSERT INTO assignments (id, task_id, volunteer_id, assigned_at, status, match_score)
			VALUES ($1, $2, $3, now(), 'pending', $4)
		`, values.CreateID("assignment"), work.ID, candidate.ProfileID, entry.match.Score)
		if err != nil {
			return AdminMatch{}, err
		}
		if err := setVolunteerAvailability(ctx, tx, []string{candidate.ProfileID}, false); err != nil {
			return AdminMatch{}, err
		}
		delete(pool, candidate.ProfileID)
		verification := volunteer.BuildVerificationSummary(candidate.Profile)
		result.Volunteers = append(result.Volunteers, MatchVolunteer{
			ID: candidate.ID, Name: candidate.Name, Match: entry.match,
			VerificationReady: verification.Ready, MissingChecks: verification.Missing,
		})
	}
	_, err := tx.ExecContext(ctx, "UPDATE tasks SET is_assigned = true, updated_at = now() WHERE id = $1", work.ID)
	return result, err
}

func bestMatch(work task.Work, pool map[string]task.Candidate, team []task.Candidate) (rankedMatch, bool) {
	var best rankedMatch
	found := false
	for _, candidate := range pool {
		if slices.ContainsFunc(team, func(member task.Candidate) bool { return member.ProfileID == candidate.ProfileID }) ||
			slices.ContainsFunc(work.Assignments, func(a task.Assignment) bool {
				return a.VolunteerID == candidate.ProfileID && (a.Status == "declined" || a.Status == "cancelled")
			}) {
			continue
		}
		score := task.ComputeMatch(work, candidate, team)
		if score.Score <= -6 {
			continue
		}
		if !found || score.Score > best.match.Score || (score.Score == best.match.Score && candidate.ProfileID < best.candidate.ProfileID) {
			best, found = rankedMatch{candidate, score}, true
		}
	}
	return best, found
}
