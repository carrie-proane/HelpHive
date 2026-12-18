package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/csr"
)

type CSRStore struct {
	pool *sql.DB
}

func NewCSRStore(pool *sql.DB) CSRStore {
	return CSRStore{pool: pool}
}

func (s CSRStore) Companies(ctx context.Context, actor account.User) ([]csr.Company, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT id, name, COALESCE(details, '') FROM companies
		WHERE $1 OR id = $2 ORDER BY name, id
	`, actor.Role == "admin", actor.CompanyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	companies := make([]csr.Company, 0)
	for rows.Next() {
		company, err := scanCompany(rows)
		if err != nil {
			return nil, err
		}
		companies = append(companies, company)
	}
	return companies, rows.Err()
}

func (s CSRStore) Stats(ctx context.Context, companyID string, dates csr.DateRange) (csr.Stats, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return csr.Stats{}, err
	}
	defer tx.Rollback()

	company, err := scanCompany(tx.QueryRowContext(ctx, `
		SELECT id, name, COALESCE(details, '') FROM companies WHERE id = $1
	`, companyID))
	if errors.Is(err, sql.ErrNoRows) {
		return csr.Stats{}, csr.ErrCompanyNotFound
	}
	if err != nil {
		return csr.Stats{}, err
	}
	contributions, err := loadContributions(ctx, tx, companyID, dates)
	if err != nil {
		return csr.Stats{}, err
	}
	tasks, err := loadCSRTasks(ctx, tx, companyID, dates)
	if err != nil {
		return csr.Stats{}, err
	}
	if err := tx.Commit(); err != nil {
		return csr.Stats{}, err
	}
	return csr.BuildStats(company, dates, contributions, tasks), nil
}

func scanCompany(row interface{ Scan(...any) error }) (csr.Company, error) {
	var company csr.Company
	var details string
	err := row.Scan(&company.ID, &company.Name, &details)
	company.Details = accountCompanyDetails(details)
	return company, err
}

func loadContributions(ctx context.Context, tx *sql.Tx, companyID string, dates csr.DateRange) ([]csr.Contribution, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT date, volunteer_hours::float8, funds::float8 FROM contributions
		WHERE company_id = $1
		  AND ($2::timestamptz IS NULL OR date >= $2)
		  AND ($3::timestamptz IS NULL OR date < $3)
		ORDER BY date, id
	`, companyID, dates.Start, dates.EndExclusive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	contributions := make([]csr.Contribution, 0)
	for rows.Next() {
		var item csr.Contribution
		if err := rows.Scan(&item.Date, &item.VolunteerHours, &item.Funds); err != nil {
			return nil, err
		}
		contributions = append(contributions, item)
	}
	return contributions, rows.Err()
}

func loadCSRTasks(ctx context.Context, tx *sql.Tx, companyID string, dates csr.DateRange) ([]csr.CompletedTask, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT t.title, t.location_name, t.type, t.severity, t.status, COALESCE(t.people_served, 0),
		       COALESCE(t.created_at, t.updated_at, t.completed_at), t.completed_at,
		       (SELECT count(DISTINCT volunteer_id) FROM assignments a
		        WHERE a.task_id = t.id AND a.status NOT IN ('cancelled', 'declined'))
		FROM tasks t
		WHERE t.company_id = $1 AND t.completed_at IS NOT NULL
		  AND ($2::timestamptz IS NULL OR t.completed_at >= $2)
		  AND ($3::timestamptz IS NULL OR t.completed_at < $3)
		  AND ($4 = '' OR t.ngo_id = $4)
		ORDER BY t.completed_at DESC, t.id
	`, companyID, dates.Start, dates.EndExclusive, dates.NGOID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := make([]csr.CompletedTask, 0)
	for rows.Next() {
		var item csr.CompletedTask
		work := &item.Work
		if err := rows.Scan(&work.Title, &work.LocationName, &work.Type, &work.Severity, &work.Status,
			&work.PeopleServed, &work.CreatedAt, &work.CompletedAt, &item.VolunteerCount); err != nil {
			return nil, err
		}
		tasks = append(tasks, item)
	}
	return tasks, rows.Err()
}

// SaveReport commits the metadata and PDF together so a download is available
// after a successful export, including after the server restarts.
func (s CSRStore) SaveReport(ctx context.Context, id, companyID, path string, generated time.Time, pdf []byte) error {
	_, err := s.pool.ExecContext(ctx, `
		INSERT INTO csr_reports (id, company_id, file_path, generated_at, pdf_data)
		VALUES ($1, $2, $3, $4, $5)
	`, id, companyID, path, generated, pdf)
	return err
}

func (s CSRStore) Download(ctx context.Context, id string, actor account.User) ([]byte, error) {
	var pdf []byte
	err := s.pool.QueryRowContext(ctx, `
		SELECT pdf_data FROM csr_reports
		WHERE id = $1 AND pdf_data IS NOT NULL AND ($2 OR company_id = $3)
	`, id, actor.Role == "admin", actor.CompanyID).Scan(&pdf)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, csr.ErrReportNotFound
	}
	return pdf, err
}
