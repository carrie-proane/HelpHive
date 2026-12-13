// Package geo validates coordinates and converts between latitude/longitude and GeoJSON.
package geo

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type Coordinates struct {
	Latitude  float64 `json:"lat"`
	Longitude float64 `json:"lng"`
}

type Point struct {
	Type        string    `json:"type"`
	Coordinates []float64 `json:"coordinates"`
}

func PointFromCoordinates(coords Coordinates) *Point {
	if !finite(coords.Latitude) || !finite(coords.Longitude) {
		return nil
	}
	return &Point{Type: "Point", Coordinates: []float64{coords.Longitude, coords.Latitude}}
}

func PointToCoordinates(point *Point) (Coordinates, bool) {
	if point == nil || len(point.Coordinates) < 2 {
		return Coordinates{}, false
	}
	coords := Coordinates{Latitude: point.Coordinates[1], Longitude: point.Coordinates[0]}
	return coords, finite(coords.Latitude) && finite(coords.Longitude)
}

func HaversineKM(a, b Coordinates) (float64, bool) {
	if !finite(a.Latitude) || !finite(a.Longitude) || !finite(b.Latitude) || !finite(b.Longitude) {
		return 0, false
	}

	const radians = math.Pi / 180
	const earthRadiusKM = 6371
	dLat := (b.Latitude - a.Latitude) * radians
	dLng := (b.Longitude - a.Longitude) * radians
	sinLat, sinLng := math.Sin(dLat/2), math.Sin(dLng/2)
	h := sinLat*sinLat + math.Cos(a.Latitude*radians)*math.Cos(b.Latitude*radians)*sinLng*sinLng
	h = min(1, max(0, h))
	return earthRadiusKM * 2 * math.Atan2(math.Sqrt(h), math.Sqrt(1-h)), true
}

func ValidateCoordinates(coords Coordinates, label string) error {
	if !finite(coords.Latitude) || !finite(coords.Longitude) ||
		coords.Latitude < -90 || coords.Latitude > 90 ||
		coords.Longitude < -180 || coords.Longitude > 180 {
		return fmt.Errorf("%s.lat and %s.lng must be valid coordinates", label, label)
	}
	return nil
}

// ReadLatLngFromBody accepts the coordinate field names used by existing clients.
func ReadLatLngFromBody(body map[string]any) (Coordinates, error) {
	nested, _ := body["location"].(map[string]any)
	coords := Coordinates{
		Latitude:  firstCoordinate(body["latitude"], body["lat"], body["gps_lat"], nested["latitude"], nested["lat"]),
		Longitude: firstCoordinate(body["longitude"], body["lng"], body["gps_lng"], nested["longitude"], nested["lng"]),
	}
	if err := ValidateCoordinates(coords, "location"); err != nil {
		return Coordinates{}, err
	}
	return coords, nil
}

func firstCoordinate(aliases ...any) float64 {
	for _, candidate := range aliases {
		if candidate == nil {
			continue
		}
		switch value := candidate.(type) {
		case float64:
			return value
		case int:
			return float64(value)
		case json.Number:
			return parseCoordinate(value.String())
		case string:
			return parseCoordinate(value)
		default:
			return math.NaN()
		}
	}
	return math.NaN()
}

func parseCoordinate(value string) float64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	coordinate, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return math.NaN()
	}
	return coordinate
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
