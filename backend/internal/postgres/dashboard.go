package postgres

import (
	"context"
	"database/sql"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/overview"
)

type DashboardStore struct {
	pool   *sql.DB
	trends overview.Trends
}

func NewDashboardStore(pool *sql.DB, trends overview.Trends) DashboardStore {
	return DashboardStore{pool: pool, trends: trends}
}

func (s DashboardStore) Metrics(ctx context.Context, now time.Time) (overview.Metrics, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return overview.Metrics{}, err
	}
	defer tx.Rollback()
	work, err := loadLiveWork(ctx, tx)
	if err != nil {
		return overview.Metrics{}, err
	}
	volunteers, err := countDashboardVolunteers(ctx, tx)
	if err != nil {
		return overview.Metrics{}, err
	}
	if err := tx.Commit(); err != nil {
		return overview.Metrics{}, err
	}
	return overview.Summarize(work, s.trends.Alerts(work, now), volunteers), nil
}

func (s DashboardStore) Issues(ctx context.Context, now time.Time) (overview.MapData, error) {
	work, err := loadLiveWork(ctx, s.pool)
	if err != nil {
		return overview.MapData{}, err
	}
	return s.trends.Map(work, now), nil
}

func (s DashboardStore) Alerts(ctx context.Context, now time.Time) ([]overview.Alert, error) {
	work, err := loadLiveWork(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	return s.trends.Alerts(work, now), nil
}

func countDashboardVolunteers(ctx context.Context, tx *sql.Tx) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM volunteers v JOIN users u ON u.id = v.user_id WHERE u.role = 'volunteer'
	`).Scan(&count)
	return count, err
}
