package dispatch

import (
	"context"
	"math"
	"sync/atomic"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/redis/go-redis/v9"
)

// IndexedMember carries the spatial point and the JSON metadata from the same
// database snapshot. Redis is a replaceable index of eligible members.
type IndexedMember struct {
	SpatialMember
	Metadata string
}

type redisIndex struct {
	*redis.Client
	fallbacks atomic.Uint64
}

// Runtime shares one Redis connection pool between the worker and HTTP routes.
// Keep configuration errors local to dispatch so other features remain usable.
type Runtime struct {
	Config Config
	Err    error
}

func OpenRuntime() Runtime {
	config, err := LoadConfig()
	if err == nil && config.UseRedis && config.RedisConnectTimeout > 0 {
		config.redisClient = newRedisClient(config)
		if config.redisClient == nil {
			config.UseRedis = false
		}
	}
	return Runtime{Config: config, Err: err}
}

func (r Runtime) Close() error {
	if r.Config.redisClient != nil {
		return r.Config.redisClient.Close()
	}
	return nil
}

// RedisStats returns a snapshot without opening connections or pinging Redis.
func (r Runtime) RedisStats() (*redis.PoolStats, uint64) {
	if r.Config.redisClient == nil {
		return nil, 0
	}
	return r.Config.redisClient.PoolStats(), r.Config.redisClient.fallbacks.Load()
}

func newRedisClient(config Config) *redisIndex {
	options, err := redis.ParseURL(config.RedisURL)
	if err != nil {
		return nil
	}
	options.MaxRetries = -1
	options.DialTimeout = config.RedisConnectTimeout
	options.DialerRetries = 1
	options.ReadTimeout = config.RedisConnectTimeout
	options.WriteTimeout = config.RedisConnectTimeout
	options.ContextTimeoutEnabled = true
	return &redisIndex{Client: redis.NewClient(options)}
}

// SearchRedis refreshes both indexes and looks up nearby task or volunteer IDs
// in one Redis transaction. A nil result tells the caller to use PostgreSQL.
func SearchRedis(ctx context.Context, config Config, volunteers, tasks []IndexedMember, searchVolunteers bool, origin geo.Coordinates, radius float64) []string {
	if !config.UseRedis || config.RedisURL == "" || config.RedisConnectTimeout <= 0 ||
		!redisCoordinates(origin) || radius <= 0 || math.IsNaN(radius) || radius >= 20_000_000 {
		return nil
	}
	keys := []string{config.GeoVolunteersKey, config.GeoTasksKey, config.VolunteerHashKey, config.TaskHashKey}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if key == "" || seen[key] {
			return nil
		}
		seen[key] = true
	}
	client := config.redisClient
	if client == nil {
		// Direct callers may supply an independent Config.
		client = newRedisClient(config)
		if client == nil {
			return nil
		}
		defer client.Close()
	}
	ctx, cancel := context.WithTimeout(ctx, config.RedisConnectTimeout)
	defer cancel()

	searchKey, members := config.GeoTasksKey, tasks
	if searchVolunteers {
		searchKey, members = config.GeoVolunteersKey, volunteers
	}
	var nearby *redis.StringSliceCmd
	_, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Del(ctx, keys...)
		writeRedisMembers(ctx, pipe, config.GeoVolunteersKey, config.VolunteerHashKey, volunteers)
		writeRedisMembers(ctx, pipe, config.GeoTasksKey, config.TaskHashKey, tasks)
		// Redis's earth radius and coordinate quantization differ slightly from
		// HaversineKM. Widen the search; Go applies the exact radius afterwards.
		nearby = pipe.GeoSearch(ctx, searchKey, &redis.GeoSearchQuery{
			Longitude: origin.Longitude, Latitude: origin.Latitude,
			Radius: radius*1.001 + 2, RadiusUnit: "m",
		})
		return nil
	})
	if err != nil {
		client.fallbacks.Add(1)
		return nil
	}
	ids := append([]string{}, nearby.Val()...)
	// Redis cannot store locations at the poles. Leave these members eligible
	// for the same exact Go distance check as other candidates.
	for _, member := range members {
		if !redisCoordinates(member.Coordinates) {
			ids = append(ids, member.ID)
		}
	}
	return ids
}

func writeRedisMembers(ctx context.Context, pipe redis.Pipeliner, geoKey, hashKey string, members []IndexedMember) {
	locations := make([]*redis.GeoLocation, 0, len(members))
	metadata := make(map[string]any, len(members))
	for _, member := range members {
		metadata[member.ID] = member.Metadata
		if redisCoordinates(member.Coordinates) {
			locations = append(locations, &redis.GeoLocation{
				Name: member.ID, Longitude: member.Coordinates.Longitude, Latitude: member.Coordinates.Latitude,
			})
		}
	}
	const ttl = 5 * time.Minute
	if len(locations) > 0 {
		pipe.GeoAdd(ctx, geoKey, locations...)
		pipe.Expire(ctx, geoKey, ttl)
	}
	if len(metadata) > 0 {
		pipe.HSet(ctx, hashKey, metadata)
		pipe.Expire(ctx, hashKey, ttl)
	}
}

func redisCoordinates(point geo.Coordinates) bool {
	return geo.ValidateCoordinates(point, "location") == nil && math.Abs(point.Latitude) <= 85.05112878
}
