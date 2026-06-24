package store

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// incrExpireScript atomically increments a key and, only on the first
// increment of a window, attaches the window TTL. Returning the PTTL lets the
// caller derive the exact window expiry. Doing this in a single Lua script
// avoids the increment/expire race that plagues a naive INCR + EXPIRE pair.
var incrExpireScript = redis.NewScript(`
local count = redis.call("INCR", KEYS[1])
if count == 1 then
	redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
local ttl = redis.call("PTTL", KEYS[1])
return {count, ttl}
`)

// RedisStore is a CounterStore backed by Redis, suitable for sharing limits
// across multiple application instances.
type RedisStore struct {
	client    redis.UniversalClient
	keyPrefix string
}

// RedisOption customises a RedisStore.
type RedisOption func(*RedisStore)

// WithKeyPrefix namespaces every Redis key, e.g. "ratelimit:".
func WithKeyPrefix(prefix string) RedisOption {
	return func(s *RedisStore) { s.keyPrefix = prefix }
}

// NewRedisStore returns a CounterStore that persists counters in Redis. The
// client may be any go-redis client (single node, cluster, or ring).
func NewRedisStore(client redis.UniversalClient, opts ...RedisOption) *RedisStore {
	s := &RedisStore{client: client, keyPrefix: "ratelimit:"}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Increment implements CounterStore.
func (s *RedisStore) Increment(ctx context.Context, key string, period time.Duration) (int64, time.Time, error) {
	fullKey := s.keyPrefix + key
	ms := period.Milliseconds()
	if ms <= 0 {
		ms = 1
	}

	res, err := incrExpireScript.Run(ctx, s.client, []string{fullKey}, ms).Result()
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("redis increment %q: %w", fullKey, err)
	}

	values, ok := res.([]any)
	if !ok || len(values) != 2 {
		return 0, time.Time{}, fmt.Errorf("redis increment %q: unexpected reply %T", fullKey, res)
	}
	count, ok := values[0].(int64)
	if !ok {
		return 0, time.Time{}, fmt.Errorf("redis increment %q: unexpected count type %T", fullKey, values[0])
	}
	ttlMs, ok := values[1].(int64)
	if !ok {
		return 0, time.Time{}, fmt.Errorf("redis increment %q: unexpected ttl type %T", fullKey, values[1])
	}

	expiresAt := time.Now().Add(time.Duration(ttlMs) * time.Millisecond)
	return count, expiresAt, nil
}

// Reset implements CounterStore.
func (s *RedisStore) Reset(ctx context.Context, key string) error {
	if err := s.client.Del(ctx, s.keyPrefix+key).Err(); err != nil {
		return fmt.Errorf("redis reset %q: %w", s.keyPrefix+key, err)
	}
	return nil
}
