package simclock

import (
	"testing"
	"time"
)

func TestClockAcceleration(t *testing.T) {
	real := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	c := NewWith(func() time.Time { return real }, 60)
	start := c.Now()
	real = real.Add(time.Minute)
	if got := c.Now().Sub(start); got != time.Hour {
		t.Errorf("1 real minute at 60x = %v, want 1h", got)
	}
	if NewWith(time.Now, 0).Speed() != 1 {
		t.Error("non-positive speed must default to 1")
	}
}
