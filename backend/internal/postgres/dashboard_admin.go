package postgres

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/overview"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

type AdminSummary struct {
	Metrics      []AdminMetric      `json:"metrics"`
	Alerts       []overview.Alert   `json:"alerts"`
	SOSAlerts    []DashboardSOS     `json:"sosAlerts"`
	VettingCount int                `json:"vettingCount"`
	OpenTasks    []task.TaskPayload `json:"openTasks"`
}

type AdminMetric struct {
	Label string `json:"label"`
	Value any    `json:"value"`
}

type DashboardSOS struct {
	ID            string     `json:"id"`
	VolunteerID   string     `json:"volunteerId"`
	VolunteerName string     `json:"volunteerName"`
	Latitude      *float64   `json:"latitude"`
	Longitude     *float64   `json:"longitude"`
	Status        string     `json:"status"`
	ResolvedAt    *time.Time `json:"resolvedAt"`
	CreatedAt     time.Time  `json:"createdAt"`
}

func (s DashboardStore) AdminSummary(ctx context.Context, now time.Time) (AdminSummary, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return AdminSummary{}, err
	}
	defer tx.Rollback()
	work, err := loadLiveWork(ctx, tx)
	if err != nil {
		return AdminSummary{}, err
	}
	reviewCount, vettingCount, err := dashboardQueueCounts(ctx, tx)
	if err != nil {
		return AdminSummary{}, err
	}
	activeSOS, err := dashboardSOSAlerts(ctx, tx)
	if err != nil {
		return AdminSummary{}, err
	}
	var candidates []task.Candidate
	if len(work) != 0 {
		candidates, err = listTaskCandidates(ctx, tx)
		if err != nil {
			return AdminSummary{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return AdminSummary{}, err
	}

	recent := work[:min(len(work), 6)]
	tasks := make([]task.TaskPayload, 0, len(recent))
	roster := task.NewRoster(candidates)
	for _, item := range recent {
		tasks = append(tasks, roster.Payload(item, ""))
	}
	alerts := s.trends.Alerts(work, now)
	// The admin response uses coverage and open needs from the same snapshot.
	summary := overview.Summarize(work, alerts, 0)
	return AdminSummary{
		Metrics: []AdminMetric{
			{Label: "Open needs", Value: summary.OpenNeeds},
			{Label: "Review queue", Value: strconv.Itoa(reviewCount)},
			{Label: "Alerts raised", Value: strconv.Itoa(len(alerts))},
			{Label: "Volunteer coverage", Value: summary.VolunteerReadiness},
			{Label: "Active SOS", Value: strconv.Itoa(len(activeSOS))},
			{Label: "Pending vetting", Value: strconv.Itoa(vettingCount)},
		},
		Alerts: alerts, SOSAlerts: activeSOS, VettingCount: vettingCount, OpenTasks: tasks,
	}, nil
}

func dashboardQueueCounts(ctx context.Context, tx *sql.Tx) (reviews, vetting int, err error) {
	err = tx.QueryRowContext(ctx, `
		SELECT
		  (SELECT count(*) FROM reviews r JOIN tasks t ON t.id = r.task_id
		   WHERE r.status = 'pending' AND t.status = $1),
		  (SELECT count(*) FROM tasks WHERE status = $2)
	`, task.StatusPendingReview, task.StatusPendingVetting).Scan(&reviews, &vetting)
	return reviews, vetting, err
}

func dashboardSOSAlerts(ctx context.Context, tx *sql.Tx) ([]DashboardSOS, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, volunteer_id, volunteer_name, latitude, longitude, status, resolved_at, created_at
		FROM sos_alerts WHERE status = 'active' ORDER BY created_at DESC, id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	alerts := make([]DashboardSOS, 0)
	for rows.Next() {
		var alert DashboardSOS
		if err := rows.Scan(&alert.ID, &alert.VolunteerID, &alert.VolunteerName, &alert.Latitude,
			&alert.Longitude, &alert.Status, &alert.ResolvedAt, &alert.CreatedAt); err != nil {
			return nil, err
		}
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}
