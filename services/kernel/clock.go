package kernel

import (
	"sync"
	"time"
)

// Clock is the only way domain code learns the time. Production code uses SystemClock;
// tests use FakeClock so expiry and ordering are deterministic.
type Clock interface {
	Now() time.Time
}

// SystemClock reads the real clock. It always returns UTC.
//
// The returned time is wall-clock time only: converting to UTC drops Go's monotonic
// reading, so the difference between two readings follows the wall clock and can jump
// if the system time is stepped. Compare absolute instants (an expiry time against
// Now), and do not use SystemClock to measure elapsed durations.
type SystemClock struct{}

// Now returns the current time in UTC, without a monotonic reading.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// FakeClock is a manually driven Clock for tests. It is safe for concurrent use.
type FakeClock struct {
	mu sync.Mutex
	t  time.Time
}

// NewFakeClock returns a FakeClock that reads t (converted to UTC).
func NewFakeClock(t time.Time) *FakeClock { return &FakeClock{t: t.UTC()} }

// Now returns the fake time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Set moves the fake time to t (converted to UTC).
func (c *FakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t.UTC()
}

// Advance moves the fake time forward (or backward, for a negative d) by d.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}
