package account

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/carrie-proane/HelpHive/backend/internal/values"
	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

var (
	ErrInvalidRole    = errors.New("choose a valid role")
	ErrMissingFields  = errors.New("name, email, and password are required")
	ErrPasswordLength = errors.New("password must be at most 72 bytes")
	ErrFieldLength    = errors.New("a profile field exceeds 255 characters")
	ErrEmailTaken     = errors.New("an account with that email already exists")
	ErrCompanyTaken   = errors.New("a company with that name already exists")
)

type SignupInput struct {
	Name        string `json:"name"`
	Email       string `json:"email"`
	Password    string `json:"password"`
	Role        string `json:"role"`
	CompanyName string `json:"companyName"`
	VolunteerProfile
}

type ProfileUpdate struct {
	Name        string `json:"name"`
	CompanyName string `json:"companyName"`
	CompanyProfile
	VolunteerProfile
}

type CompanyProfile struct {
	Sector       *string `json:"sector"`
	BudgetRange  *string `json:"budgetRange"`
	Headquarters *string `json:"headquarters"`
	Website      *string `json:"website"`
	Description  *string `json:"description"`
}

type VolunteerProfile struct {
	Skills                ProfileList `json:"skills"`
	TechnicalSkills       ProfileList `json:"technicalSkills"`
	Languages             ProfileList `json:"languages"`
	MedicalTraining       *string     `json:"medicalTraining"`
	CommunicationStyle    *string     `json:"communicationStyle"`
	PreferredCauses       ProfileList `json:"preferredCauses"`
	Availability          *string     `json:"availability"`
	BaseLocation          *string     `json:"baseLocation"`
	GovIDLast4            *string     `json:"govIdLast4"`
	EmergencyContactName  *string     `json:"emergencyContactName"`
	EmergencyContactPhone *string     `json:"emergencyContactPhone"`
	VaccinationStatus     *string     `json:"vaccinationStatus"`
}

// ProfileList accepts the comma-separated browser form value and JSON arrays.
// A nil list leaves an existing value alone; an empty list clears it.
type ProfileList []string

func (list *ProfileList) UnmarshalJSON(raw []byte) error {
	if bytes.Equal(raw, []byte("null")) {
		*list = nil
		return nil
	}
	if len(raw) > 0 && raw[0] == '"' {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return err
		}
		*list = values.SplitList(text)
		return nil
	}
	var items []string
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	*list = values.NormalizeList(items)
	return nil
}

func (s *Sessions) SignUp(ctx context.Context, input SignupInput) (Session, error) {
	user, err := s.registerAccount(ctx, input)
	if err != nil {
		return Session{}, err
	}
	return s.newSession(user)
}

func (s *Sessions) registerAccount(ctx context.Context, input SignupInput) (User, error) {
	switch values.NormalizeToken(input.Role) {
	case "volunteer":
		input.Role = "volunteer"
	case "ngo", "ngo_worker":
		input.Role = "ngo"
	case "corporate", "csr_partner":
		input.Role = "corporate"
	default:
		return User{}, ErrInvalidRole
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Email = values.NormalizeToken(input.Email)
	if input.Name == "" || input.Email == "" || input.Password == "" {
		return User{}, ErrMissingFields
	}
	if len(input.Password) > 72 {
		return User{}, ErrPasswordLength
	}
	input.CompanyName = strings.TrimSpace(input.CompanyName)
	if input.Role == "corporate" && input.CompanyName == "" {
		input.CompanyName = input.Name + " Corporate Desk"
	}
	input.VolunteerProfile.normalize()
	if tooLong(input.Name, input.Email, input.CompanyName) || input.VolunteerProfile.tooLong() {
		return User{}, ErrFieldLength
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return User{}, err
	}
	input.Password = ""
	return s.store.CreateAccount(ctx, input, string(hash))
}

func (s *Sessions) UpdateProfile(ctx context.Context, id string, input ProfileUpdate) (User, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.CompanyName = strings.TrimSpace(input.CompanyName)
	input.VolunteerProfile.normalize()
	if tooLong(input.Name, input.CompanyName) || input.VolunteerProfile.tooLong() {
		return User{}, ErrFieldLength
	}
	return s.store.UpdateProfile(ctx, id, input)
}

func (p *VolunteerProfile) normalize() {
	p.MedicalTraining = normalizeOptional(p.MedicalTraining, volunteer.NormalizeMedicalTraining)
	p.CommunicationStyle = normalizeOptional(p.CommunicationStyle, volunteer.NormalizeCommunicationStyle)
	p.BaseLocation = normalizeOptional(p.BaseLocation, strings.TrimSpace)
	p.GovIDLast4 = normalizeOptional(p.GovIDLast4, volunteer.NormalizeGovIDLast4)
	p.EmergencyContactName = normalizeOptional(p.EmergencyContactName, strings.TrimSpace)
	p.EmergencyContactPhone = normalizeOptional(p.EmergencyContactPhone, volunteer.NormalizePhoneValue)
	p.VaccinationStatus = normalizeOptional(p.VaccinationStatus, volunteer.NormalizeVaccinationStatus)
}

func normalizeOptional(value *string, normalize func(string) string) *string {
	if value == nil {
		return nil
	}
	result := normalize(*value)
	return &result
}

func (p VolunteerProfile) tooLong() bool {
	for _, field := range []*string{p.Availability, p.BaseLocation, p.EmergencyContactName} {
		if field != nil && tooLong(*field) {
			return true
		}
	}
	return false
}

func tooLong(fields ...string) bool {
	for _, field := range fields {
		if utf8.RuneCountInString(field) > 255 {
			return true
		}
	}
	return false
}
