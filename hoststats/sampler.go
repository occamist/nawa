package hoststats

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/net"
)

type snapshot struct {
	stats Stats
	err   error
}

// netCounter holds the last network byte totals and the time they were read. We use two of these to get bytes per second.
type netCounter struct {
	sent, recv uint64
	at         time.Time
}

// Sampler runs one shared background sampling loop for all subscribers, so N concurrent SSE connections cost one sys read cycle, not N.
type Sampler struct {
	diskPath string
	interval time.Duration

	subscriberCount atomic.Int32
	wake            chan struct{}
	latest          atomic.Pointer[snapshot]

	// prevNet is only read/written from within Run's single goroutine, so it needs no synchronization.
	prevNet *netCounter
}

func NewSampler(diskPath string, interval time.Duration) *Sampler {
	return &Sampler{diskPath: diskPath, interval: interval, wake: make(chan struct{}, 1)}
}

// Acquire/Release only track subscriber count; they own no goroutine.
func (s *Sampler) Acquire() {
	if s.subscriberCount.Add(1) == 1 {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

func (s *Sampler) Release() {
	s.subscriberCount.Add(-1)
}

var ErrNotReady = errors.New("stats not sampled yet")

func (s *Sampler) Peek() (Stats, error) {
	snap := s.latest.Load()
	if snap == nil {
		return Stats{}, ErrNotReady
	}
	return snap.stats, snap.err
}

// Run drives sampling for the lifetime of ctx. Call it once, e.g. `go sampler.Run(ctx)`.
// It idles when there are no subscribers.
func (s *Sampler) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if s.subscriberCount.Load() == 0 {
			// Nobody is watching, so forget the old data. It will be out of date when someone comes back.
			// We do this here, not in Release, because only this goroutine can safely use prevNet.
			s.prevNet = nil
			s.latest.Store(nil)
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
			}
			continue
		}

		// We need a starting value, or the first rate will be zero. So read the counters before Collect waits.
		// We ignore errors here. The netStats call after Collect will report them.
		if s.prevNet == nil {
			_, _, _ = s.netStats(ctx)
		}

		stats, err := Collect(ctx, s.diskPath, s.interval) // blocks ~interval
		if ctx.Err() != nil {
			return
		}

		if err == nil {
			stats.NetSentRate, stats.NetRecvRate, err = s.netStats(ctx)
		}
		s.latest.Store(&snapshot{stats: stats, err: err})

		// The only pause in this loop is the sleep inside Collect. An error can return before that sleep,
		// so without this wait a persistent failure would retry nonstop and keep a CPU core busy.
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.interval):
			}
		}
	}
}

// netStats reports bytes/sec sent and received since the previous call, based on cumulative counters.
// If prevNet is empty, it only saves the counters and returns zero.
func (s *Sampler) netStats(ctx context.Context) (sentRate, recvRate float64, err error) {
	counters, err := net.IOCountersWithContext(ctx, false)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to compute network io counters: %w", err)
	}
	if len(counters) == 0 {
		return 0, 0, nil
	}

	rateSince := func(cur, prev uint64, elapsedSeconds float64) float64 {
		if cur < prev {
			return 0
		}
		return float64(cur-prev) / elapsedSeconds
	}

	current := &netCounter{sent: counters[0].BytesSent, recv: counters[0].BytesRecv, at: time.Now()}
	if prev := s.prevNet; prev != nil {
		elapsed := current.at.Sub(prev.at).Seconds()
		sentRate = rateSince(current.sent, prev.sent, elapsed)
		recvRate = rateSince(current.recv, prev.recv, elapsed)
	}
	s.prevNet = current
	return sentRate, recvRate, nil
}
