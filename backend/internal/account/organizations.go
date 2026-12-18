package account

import (
	"context"
	"time"
)

type NGORegistration struct {
	Name         string  `json:"name"`
	Email        string  `json:"email"`
	Password     string  `json:"password"`
	BaseLocation *string `json:"baseLocation"`
}

type NGO struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	BaseLocation string `json:"baseLocation"`
}

type NGOStats struct {
	NGO
	TotalTasks     int64      `json:"totalTasks"`
	CompletedTasks int64      `json:"completedTasks"`
	PeopleServed   int64      `json:"peopleServed"`
	LatestActivity *time.Time `json:"latestActivity"`
}

// RegisterNGO reuses the signup validation and account transaction without
// issuing a new session to the administrator or corporate partner.
func (s *Sessions) RegisterNGO(ctx context.Context, input NGORegistration) (NGO, error) {
	user, err := s.registerAccount(ctx, SignupInput{
		Name: input.Name, Email: input.Email, Password: input.Password, Role: "ngo",
		VolunteerProfile: VolunteerProfile{BaseLocation: input.BaseLocation},
	})
	if err != nil {
		return NGO{}, err
	}
	return NGO{ID: user.ID, Name: user.Name, Email: user.Email, BaseLocation: user.BaseLocation}, nil
}
