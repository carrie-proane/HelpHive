package account

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type sessionStore struct {
	Store
	user User
	hash string
	err  error
}

func (s *sessionStore) FindForLogin(_ context.Context, email, alias string) (User, string, error) {
	if s.err != nil {
		return User{}, "", s.err
	}
	if email != s.user.Email && alias != s.user.Email {
		return User{}, "", ErrNotFound
	}
	return s.user, s.hash, nil
}

func (s *sessionStore) FindByID(_ context.Context, id string) (User, error) {
	if id != s.user.ID {
		return User{}, ErrNotFound
	}
	return s.user, s.err
}

func TestLoginAndCurrentUser(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("demo-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	store := &sessionStore{user: User{ID: "existing", Email: "old@kindredpune.org", Role: "volunteer"}, hash: string(hash)}
	sessions, err := NewSessions(store, strings.Repeat("x", 32))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	session, err := sessions.SignIn(ctx, "  OLD@HELPHIVE.ORG ", "demo-password")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Name = "Updated"
	user, err := sessions.CurrentUser(ctx, session.Token)
	if err != nil || user.Name != "Updated" {
		t.Fatalf("current user %q, err %v", user.Name, err)
	}
	if _, err := sessions.SignIn(ctx, store.user.Email, "incorrect"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("expected invalid credentials")
	}
	store.err = ErrNotFound
	if _, err := sessions.CurrentUser(ctx, session.Token); !errors.Is(err, ErrUnauthorized) {
		t.Error("deleted account still accepted")
	}
	store.err = errors.New("database offline")
	if _, err := sessions.SignIn(ctx, store.user.Email, "demo-password"); !errors.Is(err, store.err) {
		t.Fatal("lookup failure misclassified")
	}
}

func TestSessionExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := User{ID: "demo"}
		sessions, err := NewSessions(&sessionStore{user: u}, strings.Repeat("k", 32))
		if err != nil {
			t.Fatal(err)
		}
		session, err := sessions.newSession(u)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sessions.CurrentUser(t.Context(), session.Token); err != nil {
			t.Fatal(err)
		}
		time.Sleep(sessionLifetime + time.Second)
		if _, err := sessions.CurrentUser(t.Context(), session.Token); !errors.Is(err, ErrUnauthorized) {
			t.Fatal("expired session accepted")
		}
	})
}

func TestSignupRejectsInvalidInput(t *testing.T) {
	sessions := &Sessions{}
	for _, tc := range []struct {
		role, password string
		want           error
	}{
		{"admin", "password", ErrInvalidRole}, {"volunteer", strings.Repeat("a", 73), ErrPasswordLength},
	} {
		_, err := sessions.SignUp(t.Context(), SignupInput{Name: "Example", Email: "demo@example.test", Role: tc.role, Password: tc.password})
		if !errors.Is(err, tc.want) {
			t.Errorf("got %v want %v", err, tc.want)
		}
	}
}
