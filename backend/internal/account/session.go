// Package account authenticates users and manages signed session tokens.
package account

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/carrie-proane/HelpHive/backend/internal/volunteer"
)

var (
	ErrNotFound           = errors.New("account not found")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrUnauthorized       = errors.New("authentication required")
)

const (
	sessionLifetime = 7 * 24 * time.Hour
	// Use a bcrypt comparison even when the account lookup finds no match.
	missingAccountHash = "$2a$10$qyWstVr1ZKBgdyvVVsI2FeWO1VIvkqcWJMJYMCMnqUXjlE3kHSK8W"
)

type User struct {
	ID                    string                        `json:"id"`
	Name                  string                        `json:"name"`
	Email                 string                        `json:"email"`
	Role                  string                        `json:"role"`
	RoleLabel             string                        `json:"roleLabel"`
	CompanyID             *string                       `json:"companyId"`
	CompanyName           *string                       `json:"companyName"`
	CompanyDetails        json.RawMessage               `json:"companyDetails"`
	Skills                []string                      `json:"skills"`
	TechnicalSkills       []string                      `json:"technicalSkills"`
	Languages             []string                      `json:"languages"`
	MedicalTraining       string                        `json:"medicalTraining"`
	CommunicationStyle    string                        `json:"communicationStyle"`
	PreferredCauses       []string                      `json:"preferredCauses"`
	Availability          string                        `json:"availability"`
	BaseLocation          string                        `json:"baseLocation"`
	Latitude              *float64                      `json:"latitude"`
	Longitude             *float64                      `json:"longitude"`
	Verification          volunteer.VerificationSummary `json:"verification"`
	Points                int                           `json:"points"`
	Badges                []string                      `json:"badges"`
	TrustScore            string                        `json:"trustScore"`
	GovIDLast4            string                        `json:"govIdLast4"`
	EmergencyContactName  string                        `json:"emergencyContactName"`
	EmergencyContactPhone string                        `json:"emergencyContactPhone"`
	VaccinationStatus     string                        `json:"vaccinationStatus"`
}

type Store interface {
	FindForLogin(ctx context.Context, email, alias string) (User, string, error)
	FindByID(ctx context.Context, id string) (User, error)
	CreateAccount(ctx context.Context, input SignupInput, passwordHash string) (User, error)
	UpdateProfile(ctx context.Context, id string, input ProfileUpdate) (User, error)
	Leaderboard(ctx context.Context) ([]LeaderboardEntry, error)
	Trust(ctx context.Context, id string) (TrustMetrics, error)
}

type Session struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

type Sessions struct {
	store Store
	key   []byte
}

func NewSessions(store Store, secret string) (*Sessions, error) {
	if len(secret) < 32 || strings.TrimSpace(secret) == "" {
		return nil, errors.New("JWT_SECRET must be at least 32 bytes")
	}
	return &Sessions{store: store, key: []byte(secret)}, nil
}

func (s *Sessions) SignIn(ctx context.Context, email, password string) (Session, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	user, hash, err := s.store.FindForLogin(ctx, email, emailAlias(email))
	missing := errors.Is(err, ErrNotFound)
	if err != nil && !missing {
		return Session{}, err
	}
	if missing {
		hash = missingAccountHash
	}

	// Existing Node accounts use bcrypt's 72-byte password limit.
	passwordBytes := []byte(password)
	passwordBytes = passwordBytes[:min(len(passwordBytes), 72)]
	if err := bcrypt.CompareHashAndPassword([]byte(hash), passwordBytes); err != nil || missing {
		return Session{}, ErrInvalidCredentials
	}
	return s.newSession(user)
}

func (s *Sessions) newSession(user User) (Session, error) {
	now := time.Now()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, sessionClaims{
		Role:      user.Role,
		Email:     user.Email,
		CompanyID: user.CompanyID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   user.ID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(sessionLifetime)),
		},
	}).SignedString(s.key)
	if err != nil {
		return Session{}, err
	}
	return Session{Token: token, User: user}, nil
}

func (s *Sessions) CurrentUser(ctx context.Context, token string) (User, error) {
	var claims jwt.RegisteredClaims
	_, err := jwt.ParseWithClaims(token, &claims, func(_ *jwt.Token) (any, error) {
		return s.key, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if err != nil || claims.Subject == "" {
		return User{}, ErrUnauthorized
	}

	user, err := s.store.FindByID(ctx, claims.Subject)
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrUnauthorized
	}
	return user, err
}

type sessionClaims struct {
	Role      string  `json:"role"`
	Email     string  `json:"email"`
	CompanyID *string `json:"companyId"`
	jwt.RegisteredClaims
}

func emailAlias(email string) string {
	const current = "@helphive.org"
	const legacy = "@kindredpune.org"

	switch {
	case strings.HasSuffix(email, current):
		return strings.TrimSuffix(email, current) + legacy
	case strings.HasSuffix(email, legacy):
		return strings.TrimSuffix(email, legacy) + current
	default:
		return email
	}
}
