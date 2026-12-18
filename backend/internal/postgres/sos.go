package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var (
	ErrSOSProfileMissing = errors.New("volunteer profile not found")
	ErrSOSNotFound       = errors.New("SOS alert not found")
	ErrSOSResolved       = errors.New("this alert has already been resolved")
)

type SOSAlert struct {
	ID            string     `json:"id"`
	VolunteerID   string     `json:"volunteerId"`
	VolunteerName string     `json:"volunteerName"`
	Latitude      *float64   `json:"latitude"`
	Longitude     *float64   `json:"longitude"`
	Status        string     `json:"status"`
	ResolvedAt    *time.Time `json:"resolvedAt"`
	CreatedAt     time.Time  `json:"createdAt"`
}

const sosColumns = `id, volunteer_id, volunteer_name, latitude, longitude, status, resolved_at, created_at`

type SOSStore struct {
	pool *sql.DB
}

func NewSOSStore(pool *sql.DB) SOSStore {
	return SOSStore{pool: pool}
}

func (s SOSStore) Raise(ctx context.Context, userID string, latitude, longitude *float64) (SOSAlert, bool, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return SOSAlert{}, false, err
	}
	defer tx.Rollback()

	// Lock the account before checking for an active alert. Concurrent
	// submissions then share one alert and one points award.
	var name string
	err = tx.QueryRowContext(ctx, `
		SELECT u.name FROM users u WHERE u.id = $1 AND u.role = 'volunteer'
		  AND EXISTS (SELECT 1 FROM volunteers v WHERE v.user_id = u.id)
		FOR NO KEY UPDATE
	`, userID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return SOSAlert{}, false, ErrSOSProfileMissing
	}
	if err != nil {
		return SOSAlert{}, false, err
	}

	alert, err := scanSOS(tx.QueryRowContext(ctx, "SELECT "+sosColumns+`
		FROM sos_alerts WHERE volunteer_id = $1 AND status = 'active'
		ORDER BY created_at DESC, id LIMIT 1 FOR UPDATE
	`, userID))
	if err == nil {
		if latitude != nil || longitude != nil {
			alert, err = scanSOS(tx.QueryRowContext(ctx, `
				UPDATE sos_alerts SET latitude = $2, longitude = $3, volunteer_name = $4
				WHERE id = $1 RETURNING `+sosColumns, alert.ID, latitude, longitude, cmp.Or(name, "Unknown")))
			if err != nil {
				return SOSAlert{}, false, err
			}
		}
		if err := tx.Commit(); err != nil {
			return SOSAlert{}, false, err
		}
		return alert, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return SOSAlert{}, false, err
	}

	alert, err = scanSOS(tx.QueryRowContext(ctx, `
		INSERT INTO sos_alerts (id, volunteer_id, volunteer_name, latitude, longitude, status, created_at)
		VALUES ($1, $2, $3, $4, $5, 'active', now())
		RETURNING `+sosColumns, values.CreateID("sos"), userID, cmp.Or(name, "Unknown"), latitude, longitude))
	if err != nil {
		return SOSAlert{}, false, err
	}
	if err := awardTaskPoints(ctx, tx, userID, 5); err != nil {
		return SOSAlert{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return SOSAlert{}, false, err
	}
	return alert, true, nil
}

func (s SOSStore) Resolve(ctx context.Context, id string) (SOSAlert, error) {
	alert, err := scanSOS(s.pool.QueryRowContext(ctx, `
		UPDATE sos_alerts SET status = 'resolved', resolved_at = now()
		WHERE id = $1 AND status = 'active' RETURNING `+sosColumns, id))
	if !errors.Is(err, sql.ErrNoRows) {
		return alert, err
	}
	var exists bool
	if err := s.pool.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sos_alerts WHERE id = $1)", id).Scan(&exists); err != nil {
		return SOSAlert{}, err
	}
	if exists {
		return SOSAlert{}, ErrSOSResolved
	}
	return SOSAlert{}, ErrSOSNotFound
}

func (s SOSStore) Active(ctx context.Context) ([]SOSAlert, error) {
	return listActiveSOS(ctx, s.pool)
}

func listActiveSOS(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]SOSAlert, error) {
	rows, err := db.QueryContext(ctx, "SELECT "+sosColumns+`
		FROM sos_alerts WHERE status = 'active' ORDER BY created_at DESC, id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	alerts := make([]SOSAlert, 0)
	for rows.Next() {
		alert, err := scanSOS(rows)
		if err != nil {
			return nil, err
		}
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}

func scanSOS(row interface{ Scan(...any) error }) (SOSAlert, error) {
	var alert SOSAlert
	err := row.Scan(&alert.ID, &alert.VolunteerID, &alert.VolunteerName, &alert.Latitude,
		&alert.Longitude, &alert.Status, &alert.ResolvedAt, &alert.CreatedAt)
	return alert, err
}
