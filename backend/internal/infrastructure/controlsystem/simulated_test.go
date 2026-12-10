package controlsystem

import (
	"context"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

func TestSimulatedRegister(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	s := NewSimulated(func() time.Time { return now })
	cmds := []domain.Command{{Seq: 1, Time: now.Add(time.Hour), SatelliteID: 1, Opcode: "X"}}
	sum := domain.Checksum(cmds)

	id, err := s.Register(context.Background(), "P1", cmds, sum)
	if err != nil || id == "" {
		t.Fatalf("register: %q %v", id, err)
	}
	again, _ := s.Register(context.Background(), "P1", cmds, sum)
	if again != id || len(s.Registrations()) != 1 {
		t.Errorf("registration is not idempotent: %s vs %s", again, id)
	}
	if _, err := s.Register(context.Background(), "P1", cmds, "bad"); err == nil {
		t.Error("accepted a corrupted sequence")
	}
	past := []domain.Command{{Seq: 1, Time: now.Add(-time.Minute), SatelliteID: 1, Opcode: "X"}}
	if _, err := s.Register(context.Background(), "P2", past, domain.Checksum(past)); err == nil {
		t.Error("accepted a command in the past")
	}
}
