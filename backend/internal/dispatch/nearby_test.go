package dispatch

import (
	"errors"
	"testing"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/task"
)

func TestNearbyEligibility(t *testing.T) {
	origin := geo.Coordinates{Latitude: 18.52, Longitude: 73.85}
	near := geo.Coordinates{Latitude: 18.521, Longitude: 73.85}
	far := geo.Coordinates{Latitude: 18.56, Longitude: 73.85}
	work := task.Work{Coordinates: &origin, Routing: task.RoutingProfile{RequiredSkills: []string{"logistics"}, PreferredLanguages: []string{"Hindi"}}}
	for _, tc := range []struct {
		name     string
		point    *geo.Coordinates
		language string
		ok       bool
	}{
		{"no location", nil, "Hindi", false}, {"outside", &far, "Hindi", false}, {"no overlap", &near, "English", false}, {"language only", &near, "Hindi", true}, {"same point", &origin, "Hindi", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := task.Candidate{Coordinates: tc.point, Languages: []string{tc.language}}
			match, meters, eligible := EstimateNearby(work, candidate, NearbyOptions{RadiusMeters: 500, SpeedKMPH: 22})
			if eligible != tc.ok {
				t.Fatalf("eligibility %t", eligible)
			}
			if eligible && (meters > 500 || match.RouteTimeSeconds < 60 || match.LanguageMatchLevel != 1) {
				t.Fatalf("unexpected match %+v", match)
			}
		})
	}
}

func TestSpatialGrouping(t *testing.T) {
	members := []SpatialMember{{ID: "z"}, {ID: "a"}, {ID: "a"}, {ID: "invalid", Coordinates: geo.Coordinates{Latitude: 95}}}
	index, err := BuildSpatialIndex(8, members, nil)
	if err != nil || len(index.VolunteersByCell) != 1 {
		t.Fatalf("index %+v, err %v", index, err)
	}
	ids := index.VolunteersByCell[0].IDs
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "z" {
		t.Fatalf("IDs %v", ids)
	}
	if _, err := BuildSpatialIndex(16, nil, nil); !errors.Is(err, ErrSpatialResolution) {
		t.Fatal(err)
	}
}

func TestRedisRuntimeFallback(t *testing.T) {
	t.Setenv("DISPATCH_USE_REDIS", "true")
	t.Setenv("REDIS_URL", "invalid-url")
	runtime := OpenRuntime()
	defer runtime.Close()
	if runtime.Err != nil || runtime.Config.UseRedis {
		t.Fatalf("invalid URL must fall back to PostgreSQL, got %v", runtime.Err)
	}
	if stats, _ := runtime.RedisStats(); stats != nil {
		t.Error("unexpected pool")
	}
	t.Setenv("REDIS_URL", "redis://localhost:6379")
	pooled := OpenRuntime()
	defer pooled.Close()
	if stats, _ := pooled.RedisStats(); stats == nil || stats.TotalConns != 0 {
		t.Fatal("expected lazy pool")
	}
	if ids := SearchRedis(t.Context(), pooled.Config, nil, nil, false, geo.Coordinates{Latitude: 90}, 500); ids != nil {
		t.Fatal("polar query must fall back")
	}
}
