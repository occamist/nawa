package store

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// SizeCache serves the last measured sizes and refreshes them in the background once they're stale,
// so that no request waits for docker to measure.
type SizeCache struct {
	ttl     time.Duration // how long sizes stay fresh
	timeout time.Duration // limit on one measurement
	measure func(context.Context) (map[string]int64, error)

	mu             sync.Mutex
	sizes          map[string]int64 // replaced on refresh, never modified
	lastMeasuredAt time.Time
	refreshing     bool
}

// NewSizeCache returns an empty cache, filled by measure on first use. Sizes older than ttl are refreshed,
// and a measurement is cancelled after timeout.
func NewSizeCache(ttl, timeout time.Duration, measure func(context.Context) (map[string]int64, error)) *SizeCache {
	return &SizeCache{ttl: ttl, timeout: timeout, measure: measure, sizes: map[string]int64{}}
}

// Sizes returns the cached sizes without blocking. The map is never nil, and it's empty until
// the first measurement finishes. Callers must not modify it.
func (c *SizeCache) Sizes(ctx context.Context) map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.refreshing && time.Since(c.lastMeasuredAt) >= c.ttl {
		c.refreshing = true
		// the refresh outlives the request that started it
		go c.refresh(context.WithoutCancel(ctx))
	}
	return c.sizes
}

// refresh measures the sizes, keeping the old sizes if that fails.
func (c *SizeCache) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	sizes, err := c.measure(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshing = false
	if err != nil {
		slog.Error("measure sizes", "err", err)
		return
	}
	if sizes == nil {
		sizes = map[string]int64{}
	}
	c.sizes, c.lastMeasuredAt = sizes, time.Now()
}
