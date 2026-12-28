package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

type TaskStore struct {
	pool *sql.DB
}

func NewTaskStore(pool *sql.DB) TaskStore {
	return TaskStore{pool: pool}
}

const workSelection = `
	SELECT t.id, t.title, t.description, t.type, t.severity, t.status, t.location_name,
	       COALESCE(t.location::text, ''), t.ngo_id, COALESCE(u.name, ''), COALESCE(u.trust_score, 0.5),
	       NULLIF(t.company_id, ''), t.is_assigned, t.people_served, t.created_at, t.updated_at, t.completed_at,
	       t.reported_at, t.confirmation_count, t.gps_lat, t.gps_lng, t.content_hash, t.media_url,
	       jsonb_build_object(
	           'Category', t.category, 'RequiredSkills', t.required_skills,
	           'ComplementarySkills', t.complementary_skills, 'PreferredLanguages', t.preferred_languages,
	           'PreferredCommunicationStyles', t.preferred_communication_styles, 'ContextTags', t.context_tags,
	           'MinimumMedicalTraining', t.minimum_medical_training, 'TimeWindows', t.time_windows
	       ),
	       COALESCE(a.assignments, '[]'::jsonb)
	FROM tasks AS t
	LEFT JOIN users AS u ON u.id = t.ngo_id
	LEFT JOIN LATERAL (
		SELECT jsonb_agg(jsonb_build_object('id', id, 'volunteerId', volunteer_id, 'status', status)
		                 ORDER BY assigned_at, id) AS assignments
		FROM assignments WHERE task_id = t.id
	) AS a ON true
`

func (s TaskStore) List(ctx context.Context, viewer account.User) ([]task.TaskPayload, error) {
	tx, err := s.pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	candidates, err := listTaskCandidates(ctx, tx)
	if err != nil {
		return nil, err
	}
	roster := task.NewRoster(candidates)
	work, err := loadLiveWork(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	result := make([]task.TaskPayload, 0, len(work))
	for _, item := range work {
		result = append(result, roster.Payload(item, viewer.ID))
	}
	if viewer.Role == "volunteer" {
		slices.SortStableFunc(result, func(a, b task.TaskPayload) int {
			if a.CurrentUserMatch != nil && b.CurrentUserMatch != nil {
				if delta := cmp.Compare(b.CurrentUserMatch.Score, a.CurrentUserMatch.Score); delta != 0 {
					return delta
				}
			}
			return cmp.Compare(severityOrder(a.Severity), severityOrder(b.Severity))
		})
	}
	return result, nil
}

func loadLiveWork(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]task.Work, error) {
	rows, err := db.QueryContext(ctx, workSelection+`
		WHERE t.status IN ($1, $2) AND t.completed_at IS NULL
		ORDER BY t.updated_at DESC, t.id
	`, task.StatusOpen, task.StatusInProgress)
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
		work = append(work, item)
	}
	return work, rows.Err()
}

const candidateSelection = `
		SELECT v.id, u.id, u.name, u.role, COALESCE(v.location::text, ''),
		       COALESCE(v.communication_style, ''), COALESCE(v.availability, ''), COALESCE(v.base_location, ''),
		       COALESCE(v.medical_training, ''), COALESCE(v.gov_id_last4, ''), COALESCE(v.emergency_contact_name, ''),
		       COALESCE(v.emergency_contact_phone, ''), COALESCE(v.vaccination_status, ''),
		       jsonb_build_object('Skills', v.skills, 'TechnicalSkills', v.technical_skills,
		                          'Languages', v.languages, 'PreferredCauses', v.preferred_causes)
		FROM volunteers v JOIN users u ON u.id = v.user_id
`

func taskCandidateByProfile(ctx context.Context, tx *sql.Tx, id string) (task.Candidate, error) {
	return scanCandidate(tx.QueryRowContext(ctx, candidateSelection+" WHERE v.id = $1", id))
}

func listTaskCandidates(ctx context.Context, tx *sql.Tx) ([]task.Candidate, error) {
	return queryCandidates(ctx, tx, candidateSelection+" ORDER BY v.id")
}

func queryCandidates(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]task.Candidate, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := make([]task.Candidate, 0)
	for rows.Next() {
		candidate, err := scanCandidate(rows)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

func scanCandidate(row interface{ Scan(...any) error }) (task.Candidate, error) {
	var candidate task.Candidate
	var point string
	var raw []byte
	err := row.Scan(&candidate.ProfileID, &candidate.ID, &candidate.Name, &candidate.Role, &point,
		&candidate.CommunicationStyle, &candidate.Availability, &candidate.BaseLocation,
		&candidate.Profile.MedicalTraining, &candidate.Profile.GovIDLast4, &candidate.Profile.EmergencyContactName,
		&candidate.Profile.EmergencyContactPhone, &candidate.Profile.VaccinationStatus, &raw)
	if err != nil {
		return task.Candidate{}, err
	}
	var lists struct {
		Skills, TechnicalSkills, Languages, PreferredCauses []string
	}
	if err := json.Unmarshal(raw, &lists); err != nil {
		return task.Candidate{}, err
	}
	candidate.Profile.Skills, candidate.Profile.TechnicalSkills = lists.Skills, lists.TechnicalSkills
	candidate.Languages, candidate.PreferredCauses = lists.Languages, lists.PreferredCauses
	candidate.RoleLabel = account.RoleLabel(candidate.Role)
	if coords, ok := accountCoordinates(point); ok {
		candidate.Coordinates = &coords
	}
	return candidate, nil
}

func loadWork(ctx context.Context, tx *sql.Tx, id string) (task.Work, error) {
	return scanWork(tx.QueryRowContext(ctx, workSelection+"WHERE t.id = $1", id))
}

func scanWork(row interface{ Scan(...any) error }) (task.Work, error) {
	var work task.Work
	var point string
	var routing, assignments []byte
	err := row.Scan(&work.ID, &work.Title, &work.Description, &work.Type, &work.Severity, &work.Status,
		&work.LocationName, &point, &work.ReporterID, &work.ReporterName, &work.ReporterTrust, &work.SponsorCompanyID,
		&work.IsAssigned, &work.PeopleServed, &work.CreatedAt, &work.UpdatedAt, &work.CompletedAt, &work.ReportedAt,
		&work.ConfirmationCount, &work.GPSLat, &work.GPSLng, &work.ContentHash, &work.MediaURL, &routing, &assignments)
	if errors.Is(err, sql.ErrNoRows) {
		return task.Work{}, task.ErrTaskNotFound
	}
	if err != nil {
		return task.Work{}, err
	}
	if err := json.Unmarshal(routing, &work.Routing); err != nil {
		return task.Work{}, err
	}
	work.Routing = task.BuildRoutingProfile(work.Type, work.Severity, work.Description, work.LocationName, work.Routing)
	if err := json.Unmarshal(assignments, &work.Assignments); err != nil {
		return task.Work{}, err
	}
	if coords, ok := accountCoordinates(point); ok {
		work.Coordinates = &coords
	}
	return work, nil
}

func severityOrder(value string) int {
	switch value {
	case "critical":
		return 0
	case "urgent":
		return 1
	case "stable":
		return 2
	default:
		return 3
	}
}
