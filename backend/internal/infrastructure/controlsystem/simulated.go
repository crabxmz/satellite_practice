// Package controlsystem simulates the satellite control system that
// receives approved command sequences and queues them for uplink.
package controlsystem

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// Registration is a sequence accepted by the simulated control system.
type Registration struct {
	ID       string
	PlanID   string
	Checksum string
	Commands int
	At       time.Time
}

// Simulated accepts sequences in memory. Like a real system, it checks
// integrity and refuses commands that would execute in the past, and it is
// idempotent: registering the same checksum twice returns the same ID.
type Simulated struct {
	mu    sync.Mutex
	now   func() time.Time
	seq   int
	regs  []Registration
	byKey map[string]string
}

var _ usecase.ControlSystem = (*Simulated)(nil)

// NewSimulated returns an empty simulated control system.
func NewSimulated(now func() time.Time) *Simulated {
	return &Simulated{now: now, byKey: map[string]string{}}
}

func (s *Simulated) Register(_ context.Context, planID string, cmds []domain.Command, checksum string) (string, error) {
	if len(cmds) == 0 {
		return "", errors.New("empty command sequence")
	}
	if domain.Checksum(cmds) != checksum {
		return "", errors.New("checksum mismatch: sequence corrupted in transit")
	}
	now := s.now().UTC()
	for _, c := range cmds {
		if c.Time.Before(now) {
			return "", fmt.Errorf("command %d (%s) for satellite %d is scheduled in the past at %s", c.Seq, c.Opcode, c.SatelliteID, c.Time.Format(time.RFC3339))
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	key := planID + "/" + checksum
	if id, ok := s.byKey[key]; ok {
		return id, nil
	}
	s.seq++
	id := fmt.Sprintf("SCS-%s-%04d", now.Format("20060102"), s.seq)
	s.byKey[key] = id
	s.regs = append(s.regs, Registration{ID: id, PlanID: planID, Checksum: checksum, Commands: len(cmds), At: now})
	return id, nil
}

// Registrations returns everything accepted so far.
func (s *Simulated) Registrations() []Registration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Registration(nil), s.regs...)
}
