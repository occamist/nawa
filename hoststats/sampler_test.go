package hoststats

import (
	"context"
	"errors"
	"testing"
	"time"
)

func waitForSnapshot(t *testing.T, s *Sampler, timeout time.Duration) Stats {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if stats, err := s.Peek(); err == nil {
			return stats
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("sampler did not produce a snapshot within %v", timeout)
	return Stats{}
}

func TestSampler_SnapshotNotReadyBeforeSampling(t *testing.T) {
	s := NewSampler("/", 10*time.Millisecond)
	if _, err := s.Peek(); !errors.Is(err, ErrNotReady) {
		t.Fatalf("want ErrNotReady before any sampling, got %v", err)
	}
}

func TestSampler_IdlesWithoutSubscribers(t *testing.T) {
	s := NewSampler("/", 10*time.Millisecond)
	go s.Run(t.Context())

	// Never Acquire. If Run ignored the subscriber count it would have
	// produced a sample well within this window at a 10ms interval.
	time.Sleep(150 * time.Millisecond)

	if _, err := s.Peek(); !errors.Is(err, ErrNotReady) {
		t.Errorf("want sampler to stay idle without subscribers, got a snapshot (err = %v)", err)
	}
}

func TestSampler_SamplesAfterAcquire(t *testing.T) {
	s := NewSampler("/", 10*time.Millisecond)
	go s.Run(t.Context())

	s.Acquire()
	defer s.Release()

	stats := waitForSnapshot(t, s, 2*time.Second)
	if stats.MemTotal == 0 {
		t.Error("want MemTotal > 0 in sampled stats, got 0")
	}
}

func TestSampler_SharedSnapshotAcrossSubscribers(t *testing.T) {
	s := NewSampler("/", 10*time.Millisecond)
	go s.Run(t.Context())

	s.Acquire()
	defer s.Release()
	s.Acquire() // simulate a second concurrent SSE connection
	defer s.Release()

	waitForSnapshot(t, s, 2*time.Second)

	stats1, err1 := s.Peek()
	stats2, err2 := s.Peek()
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err1, err2)
	}
	if stats1 != stats2 {
		t.Errorf("want both subscribers to read the identical cached snapshot, got %+v vs %+v", stats1, stats2)
	}
}

func TestSampler_NetworkRatesAreNonNegative(t *testing.T) {
	s := NewSampler("/", 10*time.Millisecond)
	go s.Run(t.Context())

	s.Acquire()
	defer s.Release()

	waitForSnapshot(t, s, 3*time.Second)

	stats, err := s.Peek()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stats.NetSentRate < 0 || stats.NetRecvRate < 0 {
		t.Errorf("want non-negative network rates, got sent=%f recv=%f", stats.NetSentRate, stats.NetRecvRate)
	}
}

func TestSampler_RunExitsOnContextCancelWhileActive(t *testing.T) {
	s := NewSampler("/", 5*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())

	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()

	s.Acquire()
	waitForSnapshot(t, s, 2*time.Second)

	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit after context cancellation while actively sampling")
	}
}

func TestSampler_RunExitsOnContextCancelWhileIdle(t *testing.T) {
	s := NewSampler("/", 5*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())

	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()

	time.Sleep(20 * time.Millisecond) // let Run settle into the idle branch (no Acquire)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit while idle after context cancellation")
	}
}

func TestSampler_DropsStateWhenIdle(t *testing.T) {
	s := NewSampler("/", 10*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()

	s.Acquire()
	waitForSnapshot(t, s, 2*time.Second)
	s.Release()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := s.Peek(); errors.Is(err, ErrNotReady) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("want the old snapshot cleared once there are no subscribers")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Only Run can safely use prevNet, so wait for Run to stop before reading it.
	cancel()
	<-done
	if s.prevNet != nil {
		t.Errorf("want network baseline cleared while idle, got %+v", *s.prevNet)
	}
}

func TestSampler_NetworkRatesUseElapsedTime(t *testing.T) {
	s := NewSampler("/", time.Second)
	// Pretend the counters were zero one hour ago. The rate should be the current total divided by one hour.
	s.prevNet = &netCounter{at: time.Now().Add(-time.Hour)}

	sent, recv, err := s.netStats(t.Context())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	const hour = 3600.0
	wantSent := float64(s.prevNet.sent) / hour
	wantRecv := float64(s.prevNet.recv) / hour
	if sent > wantSent || sent < wantSent*0.99 || recv > wantRecv || recv < wantRecv*0.99 {
		t.Errorf("want rates averaged over the elapsed hour (sent≈%f recv≈%f), got sent=%f recv=%f", wantSent, wantRecv, sent, recv)
	}
}
