// Package store defines the counter storage abstraction used by the rate
// limiter together with ready-to-use in-memory and Redis implementations.
package store

import (
	"context"
	"time"
)

// CounterStore is the pluggable backend that tracks how many requests a given
// key has made inside a fixed time window. Implementations must be safe for
// concurrent use.
type CounterStore interface {
	// Increment atomically increases the counter identified by key. If the key
	// does not exist (or its window has elapsed) the counter starts at 1 and a
	// fresh window of the given period is opened. It returns the post-increment
	// count and the instant at which the current window expires.
	Increment(ctx context.Context, key string, period time.Duration) (count int64, expiresAt time.Time, err error)

	// Reset clears the counter for key, immediately freeing its quota.
	Reset(ctx context.Context, key string) error
}
