package geo

import "strings"

const DefaultLocalityName = "Pune"

// LocalityCoordinates maps a profile's base area using the original Pune
// locality list. Unrecognized areas use the city's map center.
func LocalityCoordinates(text string) Coordinates {
	normalized := strings.ToLower(text)
	for _, locality := range [...]struct {
		name string
		Coordinates
	}{
		{"shivajinagar", Coordinates{18.5314, 73.8446}},
		{"kasba peth", Coordinates{18.5204, 73.8567}},
		{"kothrud", Coordinates{18.5074, 73.8077}},
		{"yerawada", Coordinates{18.5538, 73.8893}},
		{"hadapsar", Coordinates{18.5089, 73.9259}},
		{"pimpri", Coordinates{18.6298, 73.7997}},
		{"camp", Coordinates{18.5169, 73.8785}},
		{"baner", Coordinates{18.559, 73.7868}},
		{"wakad", Coordinates{18.5981, 73.7637}},
	} {
		if strings.Contains(normalized, locality.name) {
			return locality.Coordinates
		}
	}
	return Coordinates{Latitude: 18.5204, Longitude: 73.8567}
}
