// Package cache provides a Redis-backed caching layer with JSON helpers,
// distributed locking, and pattern-based invalidation for CloudHive.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Config holds Redis connection parameters.
type Config struct {
	Host         string        `json:"host" yaml:"host"`
	Port         int           `json:"port" yaml:"port"`
	Password     string        `json:"password" yaml:"password"`
	DB           int           `json:"db" yaml:"db"`
	MaxRetries   int           `json:"max_retries" yaml:"max_retries"`
	DialTimeout  time.Duration `json:"dial_timeout" yaml:"dial_timeout"`
	ReadTimeout  time.Duration `json:"read_timeout" yaml:"read_timeout"`
	WriteTimeout time.Duration `json:"write_timeout" yaml:"write_timeout"`
	PoolSize     int           `json:"pool_size" yaml:"pool_size"`
	MinIdleConns int           `json:"min_idle_conns" yaml:"min_idle_conns"`
	KeyPrefix    string        `json:"key_prefix" yaml:"key_prefix"`
}

func (c *Config) applyDefaults() {
	if c.Port == 0 {
		c.Port = 6379
	}
	if c.MaxRetries == 0 {
		c.MaxRetries = 3
	}
	if c.DialTimeout == 0 {
		c.DialTimeout = 5 * time.Second
	}
	if c.ReadTimeout == 0 {
		c.ReadTimeout = 3 * time.Second
	}
	if c.WriteTimeout == 0 {
		c.WriteTimeout = 3 * time.Second
	}
	if c.PoolSize == 0 {
		c.PoolSize = 20
	}
	if c.MinIdleConns == 0 {
		c.MinIdleConns = 5
	}
}

// Cache wraps a Redis client and provides high-level caching operations.
type Cache struct {
	client    *redis.Client
	keyPrefix string
}

// NewRedisClient creates a connected Cache instance. It pings Redis to
// verify connectivity before returning.
func NewRedisClient(ctx context.Context, cfg Config) (*Cache, error) {
	cfg.applyDefaults()

	client := redis.NewClient(&redis.Options{
		Addr:         fmt.Sprintf("%s:%d", cfg.Host, cfg.Port),
		Password:     cfg.Password,
		DB:           cfg.DB,
		MaxRetries:   cfg.MaxRetries,
		DialTimeout:  cfg.DialTimeout,
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		PoolSize:     cfg.PoolSize,
		MinIdleConns: cfg.MinIdleConns,
	})

	pingCtx, cancel := context.WithTimeout(ctx, cfg.DialTimeout)
	defer cancel()

	if err := client.Ping(pingCtx).Err(); err != nil {
		return nil, fmt.Errorf("cache: redis ping: %w", err)
	}

	return &Cache{client: client, keyPrefix: cfg.KeyPrefix}, nil
}

// prefixed returns the key with the configured prefix applied.
func (c *Cache) prefixed(key string) string {
	if c.keyPrefix == "" {
		return key
	}
	return c.keyPrefix + ":" + key
}

// Client returns the underlying redis.Client for advanced operations.
func (c *Cache) Client() *redis.Client {
	return c.client
}

// Close gracefully shuts down the Redis connection.
func (c *Cache) Close() error {
	return c.client.Close()
}

// HealthCheck pings Redis and returns an error if the connection is broken.
func (c *Cache) HealthCheck(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return c.client.Ping(ctx).Err()
}

// Get retrieves a string value by key. It returns ("", nil) when the key
// does not exist, distinguishing a miss from an actual error.
func (c *Cache) Get(ctx context.Context, key string) (string, error) {
	val, err := c.client.Get(ctx, c.prefixed(key)).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("cache: get %q: %w", key, err)
	}
	return val, nil
}

// Set stores a string value with no expiration.
func (c *Cache) Set(ctx context.Context, key, value string) error {
	if err := c.client.Set(ctx, c.prefixed(key), value, 0).Err(); err != nil {
		return fmt.Errorf("cache: set %q: %w", key, err)
	}
	return nil
}

// SetWithTTL stores a string value that expires after ttl.
func (c *Cache) SetWithTTL(ctx context.Context, key, value string, ttl time.Duration) error {
	if err := c.client.Set(ctx, c.prefixed(key), value, ttl).Err(); err != nil {
		return fmt.Errorf("cache: set_ttl %q: %w", key, err)
	}
	return nil
}

// Delete removes one or more keys.
func (c *Cache) Delete(ctx context.Context, keys ...string) error {
	prefixed := make([]string, len(keys))
	for i, k := range keys {
		prefixed[i] = c.prefixed(k)
	}
	if err := c.client.Del(ctx, prefixed...).Err(); err != nil {
		return fmt.Errorf("cache: delete: %w", err)
	}
	return nil
}

// Exists checks whether a key exists in the cache.
func (c *Cache) Exists(ctx context.Context, key string) (bool, error) {
	n, err := c.client.Exists(ctx, c.prefixed(key)).Result()
	if err != nil {
		return false, fmt.Errorf("cache: exists %q: %w", key, err)
	}
	return n > 0, nil
}

// GetJSON retrieves a value and JSON-unmarshals it into dest.
// It returns false (with no error) on a cache miss.
func (c *Cache) GetJSON(ctx context.Context, key string, dest interface{}) (bool, error) {
	val, err := c.client.Get(ctx, c.prefixed(key)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cache: get_json %q: %w", key, err)
	}
	if err := json.Unmarshal([]byte(val), dest); err != nil {
		return false, fmt.Errorf("cache: unmarshal %q: %w", key, err)
	}
	return true, nil
}

// SetJSON marshals value to JSON and stores it with the given TTL.
// Pass 0 for ttl to store without expiration.
func (c *Cache) SetJSON(ctx context.Context, key string, value interface{}, ttl time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("cache: marshal %q: %w", key, err)
	}
	if err := c.client.Set(ctx, c.prefixed(key), data, ttl).Err(); err != nil {
		return fmt.Errorf("cache: set_json %q: %w", key, err)
	}
	return nil
}

// Increment atomically increments an integer key and returns the new value.
func (c *Cache) Increment(ctx context.Context, key string) (int64, error) {
	val, err := c.client.Incr(ctx, c.prefixed(key)).Result()
	if err != nil {
		return 0, fmt.Errorf("cache: incr %q: %w", key, err)
	}
	return val, nil
}

// Invalidate deletes all keys matching the given glob pattern (e.g.
// "user:*:profile"). It uses SCAN to avoid blocking Redis.
func (c *Cache) Invalidate(ctx context.Context, pattern string) (int64, error) {
	prefixedPattern := c.prefixed(pattern)
	var cursor uint64
	var totalDeleted int64

	for {
		keys, nextCursor, err := c.client.Scan(ctx, cursor, prefixedPattern, 100).Result()
		if err != nil {
			return totalDeleted, fmt.Errorf("cache: scan %q: %w", pattern, err)
		}

		if len(keys) > 0 {
			deleted, err := c.client.Del(ctx, keys...).Result()
			if err != nil {
				return totalDeleted, fmt.Errorf("cache: delete batch: %w", err)
			}
			totalDeleted += deleted
		}

		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}

	return totalDeleted, nil
}

// DistributedLock represents a Redis-based distributed lock.
type DistributedLock struct {
	cache  *Cache
	key    string
	value  string
	ttl    time.Duration
}

// AcquireLock attempts to obtain a distributed lock identified by key.
// The lock is held for ttl; after that Redis automatically releases it.
// value should be a unique token (e.g. UUID) so that only the holder can
// release the lock. Returns (lock, true) on success or (nil, false) when
// the lock is already held.
func (c *Cache) AcquireLock(ctx context.Context, key, value string, ttl time.Duration) (*DistributedLock, bool, error) {
	lockKey := c.prefixed("lock:" + key)

	err := c.client.SetArgs(ctx, lockKey, value, redis.SetArgs{Mode: "NX", TTL: ttl}).Err()
	if errors.Is(err, redis.Nil) { // the key exists
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("cache: acquire lock %q: %w", key, err)
	}

	return &DistributedLock{
		cache: c,
		key:   lockKey,
		value: value,
		ttl:   ttl,
	}, true, nil
}

// releaseLockScript atomically checks that the lock value matches before
// deleting. This prevents one holder from releasing another's lock.
var releaseLockScript = redis.NewScript(`
	if redis.call("GET", KEYS[1]) == ARGV[1] then
		return redis.call("DEL", KEYS[1])
	end
	return 0
`)

// ReleaseLock releases the distributed lock, but only if the caller still
// owns it (the value matches). Returns true if the lock was released.
func (l *DistributedLock) ReleaseLock(ctx context.Context) (bool, error) {
	result, err := releaseLockScript.Run(ctx, l.cache.client, []string{l.key}, l.value).Int64()
	if err != nil {
		return false, fmt.Errorf("cache: release lock %q: %w", l.key, err)
	}
	return result == 1, nil
}

// ExtendLock extends the lock's TTL, but only if the caller still owns it.
func (l *DistributedLock) ExtendLock(ctx context.Context, ttl time.Duration) (bool, error) {
	script := redis.NewScript(`
		if redis.call("GET", KEYS[1]) == ARGV[1] then
			return redis.call("PEXPIRE", KEYS[1], ARGV[2])
		end
		return 0
	`)
	result, err := script.Run(ctx, l.cache.client, []string{l.key}, l.value, ttl.Milliseconds()).Int64()
	if err != nil {
		return false, fmt.Errorf("cache: extend lock %q: %w", l.key, err)
	}
	l.ttl = ttl
	return result == 1, nil
}

// WaitForLock retries AcquireLock until it succeeds or the context expires.
// retryInterval controls how long to sleep between attempts.
func (c *Cache) WaitForLock(ctx context.Context, key, value string, ttl, retryInterval time.Duration) (*DistributedLock, error) {
	for {
		lock, acquired, err := c.AcquireLock(ctx, key, value, ttl)
		if err != nil {
			return nil, err
		}
		if acquired {
			return lock, nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("cache: wait for lock %q: %w", key, ctx.Err())
		case <-time.After(retryInterval):
			// retry
		}
	}
}
