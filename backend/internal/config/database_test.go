package config

import "testing"

func TestDatabaseURL(t *testing.T) {
	for _, tc := range []struct {
		value string
		valid bool
	}{
		{"", true}, {" postgres://localhost/preview ", true}, {"postgresql://db/test?sslmode=disable", true},
		{"mysql://localhost/test", false}, {"postgres://localhost/#fragment", false}, {"postgres://%xx", false},
	} {
		t.Setenv("DATABASE_URL", tc.value)
		got, err := DatabaseURL()
		if (err == nil) != tc.valid || !tc.valid && got != "" {
			t.Errorf("input %s got %q err %v", tc.value, got, err)
		}
	}
}
