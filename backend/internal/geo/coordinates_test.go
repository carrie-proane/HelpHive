package geo

import (
	"math"
	"testing"
)

func TestCoordinateInputs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		body  map[string]any
		valid bool
	}{
		{"short keys", map[string]any{"lat": "18.52", "lng": 73.85}, true},
		{"device", map[string]any{"gps_lat": 18.52, "gps_lng": "73.85"}, true},
		{"nested", map[string]any{"location": map[string]any{"latitude": 18.52, "longitude": 73.85}}, true},
		{"missing", map[string]any{"lat": 0}, false},
		{"out of bounds", map[string]any{"latitude": 91, "longitude": 90}, false},
		{"nonfinite", map[string]any{"latitude": math.NaN(), "longitude": 45}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			point, err := ReadLatLngFromBody(tc.body)
			if (err == nil) != tc.valid {
				t.Fatalf("point %+v err %v", point, err)
			}
			if !tc.valid {
				return
			}
			if point.Latitude != 18.52 || point.Longitude != 73.85 {
				t.Fatalf("point %+v", point)
			}
			geojson := PointFromCoordinates(point)
			if geojson.Coordinates[0] != point.Longitude {
				t.Fatal("invalid GeoJSON longitude")
			}
			if got, ok := PointToCoordinates(geojson); !ok || got != point {
				t.Fatal(got)
			}
		})
	}
}

func TestDistance(t *testing.T) {
	a, b := Coordinates{Longitude: 179.5}, Coordinates{Longitude: -179.5}
	distance, ok := HaversineKM(a, b)
	if !ok || math.Abs(distance-111.195) > 0.01 {
		t.Fatal(distance)
	}
	if back, ok := HaversineKM(b, a); !ok || back != distance {
		t.Fatal("asymmetric distance")
	}
	if d, ok := HaversineKM(a, a); !ok || d != 0 {
		t.Fatal(d)
	}
}
