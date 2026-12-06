package api

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"hotelbooking/internal/rooms"
)

const defaultCacheTTL = 30 * time.Second

// AvailabilityCache caches room availability search results using cache-aside.
type AvailabilityCache interface {
	Get(ctx context.Context, checkIn, checkOut string) ([]rooms.Room, bool)
	Set(ctx context.Context, checkIn, checkOut string, list []rooms.Room)
	BumpVersion(ctx context.Context)
}

type cacheEntry struct {
	rooms     []rooms.Room
	expiresAt time.Time
}

// InMemoryAvailabilityCache is a thread-safe in-memory cache for tests and local runs.
type InMemoryAvailabilityCache struct {
	mu      sync.Mutex
	version int64
	ttl     time.Duration
	entries map[string]cacheEntry
}

// NewInMemoryAvailabilityCache creates an in-memory cache with 30s TTL.
func NewInMemoryAvailabilityCache(ttl time.Duration) *InMemoryAvailabilityCache {
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
	return &InMemoryAvailabilityCache{
		version: 1,
		ttl:     ttl,
		entries: make(map[string]cacheEntry),
	}
}

func (c *InMemoryAvailabilityCache) key(checkIn, checkOut string) string {
	return fmt.Sprintf("availability:v%d:%s:%s", c.version, checkIn, checkOut)
}

func (c *InMemoryAvailabilityCache) Get(_ context.Context, checkIn, checkOut string) ([]rooms.Room, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[c.key(checkIn, checkOut)]
	if !ok || time.Now().After(entry.expiresAt) {
		return nil, false
	}
	out := make([]rooms.Room, len(entry.rooms))
	copy(out, entry.rooms)
	return out, true
}

func (c *InMemoryAvailabilityCache) Set(_ context.Context, checkIn, checkOut string, list []rooms.Room) {
	c.mu.Lock()
	defer c.mu.Unlock()
	copied := make([]rooms.Room, len(list))
	copy(copied, list)
	c.entries[c.key(checkIn, checkOut)] = cacheEntry{
		rooms:     copied,
		expiresAt: time.Now().Add(c.ttl),
	}
}

func (c *InMemoryAvailabilityCache) BumpVersion(_ context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version++
}

// RedisAvailabilityCache stores availability answers in Redis with a 30s TTL and versioned keys.
type RedisAvailabilityCache struct {
	client *redis.Client
	ttl    time.Duration
}

// NewRedisAvailabilityCache constructs a Redis-backed cache.
func NewRedisAvailabilityCache(client *redis.Client, ttl time.Duration) *RedisAvailabilityCache {
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
	return &RedisAvailabilityCache{client: client, ttl: ttl}
}

func (c *RedisAvailabilityCache) version(ctx context.Context) int64 {
	v, err := c.client.Get(ctx, "availability:version").Int64()
	if err != nil {
		return 1
	}
	return v
}

func (c *RedisAvailabilityCache) Get(ctx context.Context, checkIn, checkOut string) ([]rooms.Room, bool) {
	key := fmt.Sprintf("availability:v%d:%s:%s", c.version(ctx), checkIn, checkOut)
	raw, err := c.client.Get(ctx, key).Bytes()
	if err != nil {
		return nil, false
	}
	var list []rooms.Room
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, false
	}
	return list, true
}

func (c *RedisAvailabilityCache) Set(ctx context.Context, checkIn, checkOut string, list []rooms.Room) {
	key := fmt.Sprintf("availability:v%d:%s:%s", c.version(ctx), checkIn, checkOut)
	raw, err := json.Marshal(list)
	if err != nil {
		return
	}
	_ = c.client.Set(ctx, key, raw, c.ttl).Err()
}

func (c *RedisAvailabilityCache) BumpVersion(ctx context.Context) {
	_ = c.client.Incr(ctx, "availability:version").Err()
}
