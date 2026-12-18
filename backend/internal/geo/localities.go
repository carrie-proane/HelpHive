package geo

import "strings"

const DefaultLocalityName = "Pune"

// LocalityCoordinates maps a profile's base area using the original Pune
// locality list. Unrecognized areas use the city's map center.
func LocalityCoordinates(text string) Coordinates {
	_, coordinates := DetectLocality(text)
	return coordinates
}

// DetectLocality returns the display name and coordinates for free-text reports.
func DetectLocality(text string) (string, Coordinates) {
	if name, coordinates, ok := FindLocality(text); ok {
		return name, coordinates
	}
	return DefaultLocalityName, Coordinates{Latitude: 18.5204, Longitude: 73.8567}
}

// FindLocality distinguishes a recognized area from the default map center.
func FindLocality(text string) (string, Coordinates, bool) {
	normalized := strings.ToLower(text)
	for _, locality := range [...]struct {
		name string
		Coordinates
	}{
		{"Shivajinagar", Coordinates{18.5314, 73.8446}},
		{"Kasba Peth", Coordinates{18.5204, 73.8567}},
		{"Kothrud", Coordinates{18.5074, 73.8077}},
		{"Yerawada", Coordinates{18.5538, 73.8893}},
		{"Hadapsar", Coordinates{18.5089, 73.9259}},
		{"Pimpri", Coordinates{18.6298, 73.7997}},
		{"Camp", Coordinates{18.5169, 73.8785}},
		{"Baner", Coordinates{18.559, 73.7868}},
		{"Wakad", Coordinates{18.5981, 73.7637}},
	} {
		if strings.Contains(normalized, strings.ToLower(locality.name)) {
			return locality.name, locality.Coordinates, true
		}
	}
	if strings.Contains(normalized, "pune") || strings.Contains(normalized, "पुणे") {
		return DefaultLocalityName, Coordinates{Latitude: 18.5204, Longitude: 73.8567}, true
	}
	return "", Coordinates{}, false
}
