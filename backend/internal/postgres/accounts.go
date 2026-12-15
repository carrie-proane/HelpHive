package postgres

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/account"
	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

type AccountStore struct {
	pool *sql.DB
}

func NewAccountStore(pool *sql.DB) AccountStore {
	return AccountStore{pool: pool}
}

const accountColumns = `
	SELECT u.id, u.name, u.email, u.role,
	       NULLIF(u.company_id, ''), NULLIF(c.name, ''), COALESCE(c.details, ''),
	       COALESCE(u.points, 0), COALESCE(u.trust_score, 0),
	       COALESCE(array_to_json(u.badges), '[]'::json),
	       COALESCE(array_to_json(v.skills), '[]'::json),
	       COALESCE(array_to_json(v.technical_skills), '[]'::json),
	       COALESCE(array_to_json(v.languages), '[]'::json),
	       COALESCE(array_to_json(v.preferred_causes), '[]'::json),
	       COALESCE(NULLIF(v.medical_training, ''), 'none'),
	       COALESCE(NULLIF(v.communication_style, ''), 'community_bridge'),
	       COALESCE(v.availability, ''), COALESCE(v.base_location, ''),
	       COALESCE(v.gov_id_last4, ''), COALESCE(v.emergency_contact_name, ''),
	       COALESCE(v.emergency_contact_phone, ''),
	       COALESCE(NULLIF(v.vaccination_status, ''), 'unknown'),
	       COALESCE(v.location::text, ''),
	       %s
	FROM users u
	LEFT JOIN volunteers v ON v.user_id = u.id
	LEFT JOIN companies c ON c.id = u.company_id
`

func (s AccountStore) FindForLogin(ctx context.Context, email, alias string) (account.User, string, error) {
	query := fmt.Sprintf(accountColumns, "u.password_hash") + `
	WHERE u.email IN ($1, $2)
	ORDER BY (u.email = $1) DESC
	LIMIT 1`
	return scanAccount(s.pool.QueryRowContext(ctx, query, email, alias))
}

func (s AccountStore) FindByID(ctx context.Context, id string) (account.User, error) {
	return findAccountByID(ctx, s.pool, id)
}

func findAccountByID(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) (account.User, error) {
	query := fmt.Sprintf(accountColumns, "''::text") + "WHERE u.id = $1"
	user, _, err := scanAccount(db.QueryRowContext(ctx, query, id))
	return user, err
}

func (s AccountStore) Leaderboard(ctx context.Context) ([]account.LeaderboardEntry, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT id, name, role, points, COALESCE(array_to_json(badges), '[]'::json), COALESCE(trust_score, 0)
		FROM users WHERE points > 0 ORDER BY points DESC, id LIMIT 25
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := make([]account.LeaderboardEntry, 0)
	for rows.Next() {
		var entry account.LeaderboardEntry
		var badges []byte
		var trustScore float64
		if err := rows.Scan(&entry.ID, &entry.Name, &entry.Role, &entry.Points, &badges, &trustScore); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(badges, &entry.Badges); err != nil {
			return nil, err
		}
		entry.Rank = len(entries) + 1
		entry.RoleLabel = account.RoleLabel(entry.Role)
		entry.TrustScore = formatTrustScore(trustScore)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (s AccountStore) Trust(ctx context.Context, id string) (account.TrustMetrics, error) {
	var metrics account.TrustMetrics
	err := s.pool.QueryRowContext(ctx, `
		SELECT trust_score, reports_total, reports_confirmed FROM users WHERE id = $1
	`, id).Scan(&metrics.Score, &metrics.ReportsTotal, &metrics.ReportsConfirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return account.TrustMetrics{}, account.ErrNotFound
	}
	return metrics, err
}

func scanAccount(row *sql.Row) (account.User, string, error) {
	var user account.User
	var location, details, hash string
	var trustScore float64
	var badges, skills, technicalSkills, languages, causes []byte

	err := row.Scan(
		&user.ID, &user.Name, &user.Email, &user.Role,
		&user.CompanyID, &user.CompanyName, &details,
		&user.Points, &trustScore, &badges, &skills, &technicalSkills, &languages, &causes,
		&user.MedicalTraining, &user.CommunicationStyle, &user.Availability, &user.BaseLocation,
		&user.GovIDLast4, &user.EmergencyContactName, &user.EmergencyContactPhone,
		&user.VaccinationStatus, &location, &hash,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return account.User{}, "", account.ErrNotFound
	}
	if err != nil {
		return account.User{}, "", fmt.Errorf("read account: %w", err)
	}

	for _, list := range []struct {
		raw    []byte
		target *[]string
	}{
		{badges, &user.Badges}, {skills, &user.Skills}, {technicalSkills, &user.TechnicalSkills},
		{languages, &user.Languages}, {causes, &user.PreferredCauses},
	} {
		if err := json.Unmarshal(list.raw, list.target); err != nil {
			return account.User{}, "", fmt.Errorf("decode account list: %w", err)
		}
	}

	user.RoleLabel = account.RoleLabel(user.Role)
	user.CompanyDetails = accountCompanyDetails(details)
	user.TrustScore = formatTrustScore(trustScore)
	user.Verification = volunteer.BuildVerificationSummary(volunteer.Profile{
		GovIDLast4:            user.GovIDLast4,
		EmergencyContactName:  user.EmergencyContactName,
		EmergencyContactPhone: user.EmergencyContactPhone,
		VaccinationStatus:     user.VaccinationStatus,
	})
	if coords, ok := accountCoordinates(location); ok {
		user.Latitude = &coords.Latitude
		user.Longitude = &coords.Longitude
	}
	return user, hash, nil
}

func accountCompanyDetails(details string) json.RawMessage {
	switch {
	case details == "":
		return json.RawMessage("{}")
	case json.Valid([]byte(details)):
		return json.RawMessage(details)
	default:
		raw, _ := json.Marshal(map[string]string{"description": details})
		return raw
	}
}

func formatTrustScore(score float64) string {
	if score == 0 || math.IsNaN(score) {
		return "0.00"
	}
	// Match JavaScript toFixed for exactly representable halfway values.
	if math.Abs(math.Mod(score, .25)) == .125 {
		score = math.Nextafter(score, math.Copysign(math.Inf(1), score))
	}
	return strconv.FormatFloat(score, 'f', 2, 64)
}

func accountCoordinates(location string) (geo.Coordinates, bool) {
	if strings.HasPrefix(location, "{") {
		var point geo.Point
		if err := json.Unmarshal([]byte(location), &point); err != nil {
			return geo.Coordinates{}, false
		}
		return geo.PointToCoordinates(&point)
	}

	// PostGIS geography columns use hex EWKB when cast to text. Accept 2D points
	// with or without the optional SRID used by that representation.
	data, err := hex.DecodeString(location)
	if err != nil || len(data) < 21 || data[0] > 1 {
		return geo.Coordinates{}, false
	}
	var order binary.ByteOrder = binary.BigEndian
	if data[0] == 1 {
		order = binary.LittleEndian
	}
	pointType := order.Uint32(data[1:5])
	const hasSRID = 0x20000000
	if pointType&^hasSRID != 1 {
		return geo.Coordinates{}, false
	}
	offset := 5
	if pointType&hasSRID != 0 {
		offset += 4
	}
	if len(data) != offset+16 {
		return geo.Coordinates{}, false
	}
	coords := geo.Coordinates{
		Longitude: math.Float64frombits(order.Uint64(data[offset : offset+8])),
		Latitude:  math.Float64frombits(order.Uint64(data[offset+8:])),
	}
	return coords, geo.ValidateCoordinates(coords, "location") == nil
}
