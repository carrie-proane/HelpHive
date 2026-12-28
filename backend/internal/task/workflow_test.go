package task

import (
	"fmt"
	"slices"
	"testing"
)

func TestBuddyRanking(t *testing.T) {
	candidates := []Candidate{
		{ProfileID: "admin", Person: Person{ID: "admin", Role: "admin"}},
		{ProfileID: "a", Person: Person{ID: "one", Role: "volunteer"}},
		{ProfileID: "b", Person: Person{ID: "two", Role: "volunteer"}},
		{ProfileID: "c", Person: Person{ID: "three", Role: "volunteer"}},
		{ProfileID: "d", Person: Person{ID: "four", Role: "volunteer"}, Languages: []string{"Hindi"}},
	}
	work := Work{Need: Need{Status: StatusOpen, Type: "medical"}, Routing: RoutingProfile{PreferredLanguages: []string{"Hindi"}}}
	for _, candidate := range candidates {
		full := ComputeMatch(work, candidate, nil)
		if got := computeMatch(work, candidate, nil, false); got.Score != full.Score || len(got.Reasons) != 0 {
			t.Fatal("ranking diverged from displayed score")
		}
	}
	for _, tc := range []struct {
		size     int
		assigned string
		want     []string
	}{
		{1, "", nil}, {2, "", []string{"one"}}, {4, "", []string{"one", "two"}},
		{5, "", []string{"four", "one"}}, {5, "a", []string{"four", "two"}},
	} {
		work.Assignments = nil
		if tc.assigned != "" {
			work.Assignments = []Assignment{{VolunteerID: tc.assigned, Status: AssignmentActive}}
		}
		payload := NewRoster(candidates[:tc.size]).Payload(work, "one")
		var ids []string
		for _, person := range payload.BuddySuggestions {
			ids = append(ids, person.ID)
		}
		if !slices.Equal(ids, tc.want) {
			t.Errorf("size %d assigned %q got %v want %v", tc.size, tc.assigned, ids, tc.want)
		}
		if tc.size > 1 && payload.CurrentUserMatch == nil {
			t.Error("missing viewer match")
		}
		if tc.assigned != "" && len(payload.AssignedUsers) != 1 {
			t.Error("missing assigned user")
		}
	}
}

func BenchmarkRoster(b *testing.B) {
	candidates := make([]Candidate, 1000)
	for i := range candidates {
		id := fmt.Sprint(i)
		candidates[i] = Candidate{ProfileID: "v" + id, Person: Person{ID: id, Role: "volunteer"}, Languages: []string{"Hindi", "English"}}
	}
	work := Work{Need: Need{Status: StatusOpen}, Routing: RoutingProfile{PreferredLanguages: []string{"Hindi"}}}
	b.Run("Build1000", func(b *testing.B) {
		for b.Loop() {
			NewRoster(candidates)
		}
	})
	roster := NewRoster(candidates)
	b.Run("Match1000", func(b *testing.B) {
		for b.Loop() {
			roster.Payload(work, "0")
		}
	})
}
