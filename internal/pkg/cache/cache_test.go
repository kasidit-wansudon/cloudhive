package cache

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// Needs REDIS_URL (set in ci.yml); skipped without it.
func TestAcquireLockIsExclusive(t *testing.T) {
	raw := os.Getenv("REDIS_URL")
	if raw == "" {
		t.Skip("REDIS_URL is not set: no Redis to test against")
	}
	opts, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c := &Cache{client: redis.NewClient(opts), keyPrefix: "cloudhive-test:"}
	defer c.Close()
	key := "lock-" + time.Now().Format(time.RFC3339Nano)

	lock, ok, err := c.AcquireLock(ctx, key, "first", time.Minute)
	if err != nil || !ok {
		t.Fatalf("free lock: %v, %v", ok, err)
	}
	if ttl := c.client.TTL(ctx, c.prefixed("lock:"+key)).Val(); ttl <= 0 || ttl > time.Minute {
		t.Errorf("lock expires in %v, want up to a minute", ttl)
	}
	if _, ok, err := c.AcquireLock(ctx, key, "second", time.Minute); err != nil || ok {
		t.Errorf("held lock: %v, %v; want false without an error", ok, err)
	}
	if ok, err := lock.ReleaseLock(ctx); err != nil || !ok {
		t.Fatalf("release: %v, %v", ok, err)
	}
	again, ok, err := c.AcquireLock(ctx, key, "second", time.Minute)
	if err != nil || !ok {
		t.Fatalf("released lock: %v, %v", ok, err)
	}
	_, _ = again.ReleaseLock(ctx)
}
