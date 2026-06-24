package store

import (
	"context"
	"sync"
	"time"
)

// MemoryStore is an in-process CounterStore backed by a mutex-guarded map. It
// requires no external services and is the default backend. Expired counters
// are reclaimed lazily on access and by a background janitor.
type MemoryStore struct {
	mu       sync.Mutex
	counters map[string]*memoryCounter
	stop     chan struct{}
	stopOnce sync.Once
}

type memoryCounter struct {
	count     int64
	expiresAt time.Time
}

// MemoryOption customises a MemoryStore.
type MemoryOption func(*memoryConfig)

type memoryConfig struct {
	cleanupInterval time.Duration
}

// WithCleanupInterval sets how often the janitor sweeps expired counters. A
// non-positive interval disables the janitor (expired counters are still
// reclaimed lazily on access).
func WithCleanupInterval(d time.Duration) MemoryOption {
	return func(c *memoryConfig) { c.cleanupInterval = d }
}

// NewMemoryStore returns a ready-to-use in-memory store. Call Close to stop the
// background janitor when the store is no longer needed.
func NewMemoryStore(opts ...MemoryOption) *MemoryStore {
	cfg := memoryConfig{cleanupInterval: time.Minute}
	for _, opt := range opts {
		opt(&cfg)
	}

	s := &MemoryStore{
		counters: make(map[string]*memoryCounter),
		stop:     make(chan struct{}),
	}
	if cfg.cleanupInterval > 0 {
		go s.janitor(cfg.cleanupInterval)
	}
	return s
}

// Increment implements CounterStore.
func (s *MemoryStore) Increment(_ context.Context, key string, period time.Duration) (int64, time.Time, error) {
	now := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	c, ok := s.counters[key]
	if !ok || now.After(c.expiresAt) {
		c = &memoryCounter{expiresAt: now.Add(period)}
		s.counters[key] = c
	}
	c.count++
	return c.count, c.expiresAt, nil
}

// Reset implements CounterStore.
func (s *MemoryStore) Reset(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.counters, key)
	return nil
}

// Close stops the background janitor. It is safe to call multiple times.
func (s *MemoryStore) Close() error {
	s.stopOnce.Do(func() { close(s.stop) })
	return nil
}

func (s *MemoryStore) janitor(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case now := <-ticker.C:
			s.mu.Lock()
			for key, c := range s.counters {
				if now.After(c.expiresAt) {
					delete(s.counters, key)
				}
			}
			s.mu.Unlock()
		}
	}
}
