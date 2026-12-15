package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

func (s AccountStore) CreateAccount(ctx context.Context, input account.SignupInput, passwordHash string) (account.User, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return account.User{}, err
	}
	defer tx.Rollback()

	userID := values.CreateID("user")
	var inserted string
	err = tx.QueryRowContext(ctx, `
		INSERT INTO users (id, name, email, password_hash, role) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (email) DO NOTHING RETURNING id
	`, userID, input.Name, input.Email, passwordHash, input.Role).Scan(&inserted)
	if errors.Is(err, sql.ErrNoRows) {
		return account.User{}, account.ErrEmailTaken
	}
	if err != nil {
		return account.User{}, err
	}

	if input.Role == "corporate" {
		companyID := values.CreateID("company")
		_, err := tx.ExecContext(ctx, `
			INSERT INTO companies (id, name, details) VALUES ($1, $2, $3)
		`, companyID, input.CompanyName, input.CompanyName+" joined HelpHive through the public signup flow.")
		if err != nil {
			return account.User{}, companyWriteError(err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE users SET company_id = $2 WHERE id = $1", userID, companyID); err != nil {
			return account.User{}, err
		}
	}

	if err := saveVolunteerProfile(ctx, tx, userID, input.VolunteerProfile); err != nil {
		return account.User{}, err
	}
	return commitAccount(ctx, tx, userID)
}

func (s AccountStore) UpdateProfile(ctx context.Context, id string, input account.ProfileUpdate) (account.User, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return account.User{}, err
	}
	defer tx.Rollback()

	var role, companyID string
	err = tx.QueryRowContext(ctx, `
		UPDATE users SET name = COALESCE(NULLIF($2, ''), name)
		WHERE id = $1 RETURNING role, COALESCE(company_id, '')
	`, id, input.Name).Scan(&role, &companyID)
	if errors.Is(err, sql.ErrNoRows) {
		return account.User{}, account.ErrNotFound
	}
	if err != nil {
		return account.User{}, err
	}

	if (role == "corporate" || role == "csr_partner") && companyID != "" {
		err = saveCompanyProfile(ctx, tx, companyID, input.CompanyName, input.CompanyProfile)
	} else {
		err = saveVolunteerProfile(ctx, tx, id, input.VolunteerProfile)
	}
	if err != nil {
		return account.User{}, err
	}
	return commitAccount(ctx, tx, id)
}

func commitAccount(ctx context.Context, tx *sql.Tx, id string) (account.User, error) {
	user, err := findAccountByID(ctx, tx, id)
	if err != nil {
		return account.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return account.User{}, err
	}
	return user, nil
}

func saveVolunteerProfile(ctx context.Context, tx *sql.Tx, id string, input account.VolunteerProfile) error {
	location, err := seedLocationExpression(ctx, tx, "volunteers", 15)
	if err != nil {
		return err
	}
	var baseLocation string
	if input.BaseLocation != nil {
		baseLocation = *input.BaseLocation
	}
	coords := geo.LocalityCoordinates(baseLocation)

	query := fmt.Sprintf(`
		INSERT INTO volunteers (
			id, user_id, skills, technical_skills, languages, medical_training, communication_style,
			preferred_causes, availability, base_location, gov_id_last4, emergency_contact_name,
			emergency_contact_phone, vaccination_status, location
		) VALUES (
			$1, $2, COALESCE($3::text[], '{}'), COALESCE($4::text[], '{}'), COALESCE($5::text[], '{}'),
			COALESCE($6, 'none'), COALESCE($7, 'community_bridge'), COALESCE($8::text[], '{}'),
			COALESCE($9, ''), COALESCE(NULLIF($10, ''), $17), COALESCE($11, ''), COALESCE($12, ''),
			COALESCE($13, ''), COALESCE($14, 'unknown'), %s
		)
		ON CONFLICT (user_id) DO UPDATE SET
			skills = COALESCE($3, volunteers.skills),
			technical_skills = COALESCE($4, volunteers.technical_skills),
			languages = COALESCE($5, volunteers.languages),
			medical_training = COALESCE($6, volunteers.medical_training),
			communication_style = COALESCE($7, volunteers.communication_style),
			preferred_causes = COALESCE($8, volunteers.preferred_causes),
			availability = COALESCE($9, volunteers.availability),
			base_location = COALESCE($10, volunteers.base_location),
			gov_id_last4 = COALESCE($11, volunteers.gov_id_last4),
			emergency_contact_name = COALESCE($12, volunteers.emergency_contact_name),
			emergency_contact_phone = COALESCE($13, volunteers.emergency_contact_phone),
			vaccination_status = COALESCE($14, volunteers.vaccination_status),
			location = CASE WHEN $16 THEN EXCLUDED.location ELSE volunteers.location END
	`, location)

	_, err = tx.ExecContext(ctx, query, values.CreateID("volunteer"), id,
		[]string(input.Skills), []string(input.TechnicalSkills), []string(input.Languages),
		input.MedicalTraining, input.CommunicationStyle, []string(input.PreferredCauses),
		input.Availability, input.BaseLocation, input.GovIDLast4, input.EmergencyContactName,
		input.EmergencyContactPhone, input.VaccinationStatus, seedPoint(&coords.Latitude, &coords.Longitude),
		baseLocation != "", geo.DefaultLocalityName,
	)
	return err
}

func saveCompanyProfile(ctx context.Context, tx *sql.Tx, id, name string, input account.CompanyProfile) error {
	var stored string
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(details, '') FROM companies WHERE id = $1 FOR UPDATE
	`, id).Scan(&stored); err != nil {
		return err
	}

	details := make(map[string]json.RawMessage)
	// Older company rows contain a plain-text description.
	if err := json.Unmarshal(accountCompanyDetails(stored), &details); err != nil {
		description, _ := json.Marshal(stored)
		details = map[string]json.RawMessage{"description": description}
	}
	if details == nil {
		details = make(map[string]json.RawMessage)
	}
	for key, value := range map[string]*string{
		"sector": input.Sector, "budgetRange": input.BudgetRange, "headquarters": input.Headquarters,
		"website": input.Website, "description": input.Description,
	} {
		if value != nil {
			details[key], _ = json.Marshal(strings.TrimSpace(*value))
		}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE companies SET name = COALESCE(NULLIF($2, ''), name), details = $3 WHERE id = $1
	`, id, name, string(raw))
	return companyWriteError(err)
}

func companyWriteError(err error) error {
	var dbErr *pgconn.PgError
	if errors.As(err, &dbErr) && dbErr.Code == "23505" {
		return account.ErrCompanyTaken
	}
	return err
}
