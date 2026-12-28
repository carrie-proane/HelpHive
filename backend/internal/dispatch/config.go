package dispatch

import (
	"cmp"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config contains the routing, spatial-index, and socket settings for dispatch.
type Config struct {
	redisClient         *redisIndex
	H3Resolution        int
	DefaultRadiusMeters float64
	RouteTimeout        time.Duration
	MaxRouteCandidates  int
	AverageSpeedKMPH    float64
	RoutingEngine       string
	RoutingEngineURL    string
	RoutingEngineAPIKey string
	RemoteRouting       bool
	RedisURL            string
	UseRedis            bool
	RedisConnectTimeout time.Duration
	WebSocketPath       string
	GeoVolunteersKey    string
	GeoTasksKey         string
	VolunteerHashKey    string
	TaskHashKey         string
	SelfAssignLimit     int
}

// LoadConfig reads dispatch settings without opening any network connections.
func LoadConfig() (Config, error) {
	_, err := os.Stat("/.dockerenv")
	return configFromEnv(os.Getenv, err == nil)
}

func configFromEnv(getenv func(string) string, inDocker bool) (Config, error) {
	redisDefault := "redis://127.0.0.1:6379"
	if inDocker {
		redisDefault = "redis://redis:6379"
	}

	config := Config{
		H3Resolution:        8,
		DefaultRadiusMeters: 7500,
		RouteTimeout:        800 * time.Millisecond,
		MaxRouteCandidates:  5,
		AverageSpeedKMPH:    22,
		RoutingEngine:       strings.ToLower(strings.TrimSpace(cmp.Or(getenv("ROUTING_ENGINE"), "osrm"))),
		RoutingEngineURL:    strings.TrimRight(getenv("ROUTING_ENGINE_URL"), "/"),
		RoutingEngineAPIKey: getenv("ROUTING_ENGINE_API_KEY"),
		RemoteRouting:       getenv("DISPATCH_REMOTE_ROUTING") == "true",
		RedisURL:            cmp.Or(getenv("REDIS_URL"), redisDefault),
		UseRedis:            getenv("DISPATCH_USE_REDIS") != "false",
		RedisConnectTimeout: time.Second,
		WebSocketPath:       cmp.Or(getenv("DISPATCH_WS_PATH"), "/dispatch/ws"),
		GeoVolunteersKey:    cmp.Or(getenv("DISPATCH_GEO_VOLUNTEERS_KEY"), "dispatch:geo:volunteers"),
		GeoTasksKey:         cmp.Or(getenv("DISPATCH_GEO_TASKS_KEY"), "dispatch:geo:tasks"),
		VolunteerHashKey:    cmp.Or(getenv("DISPATCH_VOLUNTEER_HASH_KEY"), "dispatch:volunteers"),
		TaskHashKey:         cmp.Or(getenv("DISPATCH_TASK_HASH_KEY"), "dispatch:tasks"),
		SelfAssignLimit:     20,
	}

	for _, setting := range []struct {
		name   string
		target *int
	}{
		{"DISPATCH_H3_RESOLUTION", &config.H3Resolution},
		{"DISPATCH_MAX_ROUTE_CANDIDATES", &config.MaxRouteCandidates},
		{"DISPATCH_SELF_ASSIGN_LIMIT", &config.SelfAssignLimit},
	} {
		if raw := getenv(setting.name); raw != "" {
			value, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return Config{}, fmt.Errorf("%s must be an integer", setting.name)
			}
			*setting.target = value
		}
	}

	for _, setting := range []struct {
		name   string
		target *float64
	}{
		{"DISPATCH_DEFAULT_RADIUS_METERS", &config.DefaultRadiusMeters},
		{"DISPATCH_AVERAGE_SPEED_KMPH", &config.AverageSpeedKMPH},
	} {
		if raw := getenv(setting.name); raw != "" {
			value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				return Config{}, fmt.Errorf("%s must be a finite number", setting.name)
			}
			*setting.target = value
		}
	}

	for _, setting := range []struct {
		name   string
		target *time.Duration
	}{
		{"DISPATCH_ROUTE_TIMEOUT_MS", &config.RouteTimeout},
		{"DISPATCH_REDIS_CONNECT_TIMEOUT_MS", &config.RedisConnectTimeout},
	} {
		if raw := getenv(setting.name); raw != "" {
			value, err := time.ParseDuration(strings.TrimSpace(raw) + "ms")
			if err != nil {
				return Config{}, fmt.Errorf("%s must be a number of milliseconds", setting.name)
			}
			*setting.target = value
		}
	}
	return config, nil
}
