// Package simclock provides the system clock, optionally accelerated.
//
// Operations teams rehearse with simulators that run faster than real time.
// With speed 60, one real minute is one simulated hour, so a day's plan
// executes in 24 minutes. Every component (propagation, validation,
// execution, the UI via /api/v1/clock) reads time from the same Clock, so
// they never disagree.
package simclock

import (
	"sync"
	"time"
)

// Clock maps real time onto simulated time.
type Clock struct {
	mu        sync.RWMutex
	real      func() time.Time
	realStart time.Time
	simStart  time.Time
	speed     float64
}

// New returns a clock that starts at the current real time and runs at speed.
func New(speed float64) *Clock { return NewWith(time.Now, speed) }

// NewWith uses a custom real-time source (for tests).
func NewWith(real func() time.Time, speed float64) *Clock {
	if speed <= 0 {
		speed = 1
	}
	now := real()
	return &Clock{real: real, realStart: now, simStart: now, speed: speed}
}

// Now returns the current simulated time.
func (c *Clock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	elapsed := c.real().Sub(c.realStart)
	return c.simStart.Add(time.Duration(float64(elapsed) * c.speed)).UTC()
}

// Speed returns the acceleration factor.
func (c *Clock) Speed() float64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.speed
}
