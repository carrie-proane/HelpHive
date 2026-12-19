package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sync"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
)

// SearchOptions combines request-specific matching criteria with the optional
// routing and Redis integration settings.
type SearchOptions struct {
	NearbyOptions
	Config Config
}

type RouteCandidate struct {
	Origin      geo.Coordinates
	Destination geo.Coordinates
	Match       *NearbyMatch
}

// RefineRoutes replaces estimates for the highest-ranked candidates in parallel.
// Callers supply fallback matches in priority order so failed or disabled
// routing leaves a complete, usable list.
func RefineRoutes(ctx context.Context, config Config, candidates []RouteCandidate) {
	if !config.RemoteRouting || config.RoutingEngineURL == "" || config.RouteTimeout <= 0 || config.MaxRouteCandidates <= 0 {
		return
	}
	var pending sync.WaitGroup
	for _, candidate := range candidates[:min(len(candidates), config.MaxRouteCandidates)] {
		pending.Go(func() {
			*candidate.Match = refineRoute(ctx, config, candidate.Origin, candidate.Destination, *candidate.Match)
		})
	}
	pending.Wait()
}

func refineRoute(ctx context.Context, config Config, origin, destination geo.Coordinates, fallback NearbyMatch) NearbyMatch {
	if geo.ValidateCoordinates(origin, "origin") != nil || geo.ValidateCoordinates(destination, "destination") != nil {
		return fallback
	}
	endpoint, err := url.Parse(config.RoutingEngineURL)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return fallback
	}
	query := endpoint.Query()
	switch config.RoutingEngine {
	case "graphhopper":
		endpoint.Path += "/route"
		query.Del("point")
		query.Add("point", fmt.Sprintf("%g,%g", origin.Latitude, origin.Longitude))
		query.Add("point", fmt.Sprintf("%g,%g", destination.Latitude, destination.Longitude))
		query.Set("profile", "car")
		query.Set("locale", "en")
		query.Set("calc_points", "false")
		if config.RoutingEngineAPIKey != "" {
			query.Set("key", config.RoutingEngineAPIKey)
		}
	case "osrm":
		endpoint.Path += fmt.Sprintf("/route/v1/driving/%g,%g;%g,%g", origin.Longitude, origin.Latitude, destination.Longitude, destination.Latitude)
		query.Set("overview", "false")
	default:
		return fallback
	}
	endpoint.RawQuery = query.Encode()
	ctx, cancel := context.WithTimeout(ctx, config.RouteTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return fallback
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fallback
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fallback
	}
	var payload struct {
		Code   string `json:"code"`
		Routes []struct {
			Distance *float64 `json:"distance"`
			Duration *float64 `json:"duration"`
		} `json:"routes"`
		Paths []struct {
			Distance *float64 `json:"distance"`
			Time     *float64 `json:"time"`
		} `json:"paths"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return fallback
	}
	var distance, duration *float64
	if config.RoutingEngine == "graphhopper" && len(payload.Paths) > 0 {
		distance, duration = payload.Paths[0].Distance, payload.Paths[0].Time
		if duration != nil {
			*duration /= 1000 // GraphHopper reports milliseconds.
		}
	} else if config.RoutingEngine == "osrm" && payload.Code == "Ok" && len(payload.Routes) > 0 {
		distance, duration = payload.Routes[0].Distance, payload.Routes[0].Duration
	}
	// PostgreSQL stores both values as integers. Keep the fallback when the
	// provider returns a missing, negative, or unrepresentable measurement.
	if !validRouteValue(distance) || !validRouteValue(duration) {
		return fallback
	}
	fallback.RouteDistanceMeters = int(math.Round(*distance))
	fallback.RouteTimeSeconds = int(math.Round(*duration))
	fallback.RouteProvider = config.RoutingEngine
	return fallback
}

func validRouteValue(value *float64) bool {
	return value != nil && *value >= 0 && *value <= math.MaxInt32 && !math.IsNaN(*value)
}
