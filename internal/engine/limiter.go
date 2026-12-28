package engine

import (
	"context"
	"sync"
	"time"
)

// Limiter paces reads to a byte rate. A zero rate means unlimited.
type Limiter struct {
	mu   sync.Mutex
	rate int64
	next time.Time
}

func (l *Limiter) Set(rate int64) {
	l.mu.Lock()
	if rate != l.rate {
		l.rate, l.next = rate, time.Time{}
	}
	l.mu.Unlock()
}

// chunk is the largest read that keeps pacing smooth at the current rate.
func (l *Limiter) chunk(max int) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate <= 0 {
		return max
	}
	return min(max, int(max64(1024, l.rate/10)))
}

func (l *Limiter) Wait(ctx context.Context, n int) error {
	l.mu.Lock()
	if l.rate <= 0 {
		l.mu.Unlock()
		return nil
	}
	now := time.Now()
	if l.next.Before(now) {
		l.next = now
	}
	l.next = l.next.Add(time.Duration(float64(n) / float64(l.rate) * float64(time.Second)))
	d := l.next.Sub(now)
	l.mu.Unlock()
	return sleep(ctx, d)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
