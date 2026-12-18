package postgres

import (
	"context"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
)

func (s AccountStore) ListNGOs(ctx context.Context, actor account.User) ([]account.NGOStats, error) {
	restricted := actor.Role == "corporate" || actor.Role == "csr_partner"
	if actor.CompanyID != nil && *actor.CompanyID != "" {
		restricted = true
	}
	rows, err := s.pool.QueryContext(ctx, `
		WITH statistics AS (
			SELECT ngo_id, count(*) AS total_tasks,
			       count(*) FILTER (WHERE status = 'completed') AS completed_tasks,
			       COALESCE(sum(people_served), 0) AS people_served,
			       max(GREATEST(completed_at, created_at)) AS latest_activity
			FROM tasks
			WHERE NOT $1 OR company_id = $2
			GROUP BY ngo_id
		)
		SELECT u.id, u.name, u.email, COALESCE(v.base_location, ''),
		       COALESCE(s.total_tasks, 0), COALESCE(s.completed_tasks, 0), COALESCE(s.people_served, 0),
		       s.latest_activity
		FROM users u LEFT JOIN volunteers v ON v.user_id = u.id
		             LEFT JOIN statistics s ON s.ngo_id = u.id
		WHERE u.role = 'ngo'
		ORDER BY u.name, u.id
	`, restricted, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ngos := make([]account.NGOStats, 0)
	for rows.Next() {
		var ngo account.NGOStats
		if err := rows.Scan(&ngo.ID, &ngo.Name, &ngo.Email, &ngo.BaseLocation,
			&ngo.TotalTasks, &ngo.CompletedTasks, &ngo.PeopleServed, &ngo.LatestActivity); err != nil {
			return nil, err
		}
		ngos = append(ngos, ngo)
	}
	return ngos, rows.Err()
}
