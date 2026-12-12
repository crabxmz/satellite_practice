package controlsystem

import (
	"context"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

var t0 = time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)

// scenario: uplink U (10:00–10:02 at tky) carries an acquisition at 10:30
// and a downlink at 11:00 via svb.
func scenario() usecase.RegistrationRequest {
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	cmds := []domain.Command{
		{Seq: 1, SatelliteID: 1, ActivityID: "I", UplinkID: "U", Time: at(29), Opcode: "ATT_SLEW"},
		{Seq: 2, SatelliteID: 1, ActivityID: "I", UplinkID: "U", Time: at(30), Opcode: "SAR_ACQ_START"},
		{Seq: 3, SatelliteID: 1, ActivityID: "I", UplinkID: "U", Time: at(31), Opcode: "SAR_ACQ_STOP"},
		{Seq: 4, SatelliteID: 1, ActivityID: "D", UplinkID: "U", Time: at(60), Opcode: "DL_START", Params: []domain.Param{{Key: "station", Value: "svb"}}},
		{Seq: 5, SatelliteID: 1, ActivityID: "D", UplinkID: "U", Time: at(66), Opcode: "DL_STOP"},
	}
	return usecase.RegistrationRequest{
		PlanID: "P1", Commands: cmds, Checksum: domain.Checksum(cmds),
		Uplinks: []domain.UplinkBatch{{UplinkID: "U", SatelliteID: 1, StationID: "tky", Start: at(600 / 60), End: at(12)}},
	}
}

type harness struct {
	now     time.Time
	sim     *Simulated
	outages *repository.Faults
}

func newHarness(uplinkFail, payloadFail float64) *harness {
	h := &harness{now: t0, outages: repository.NewFaults()}
	h.sim = NewSimulated(Config{Now: func() time.Time { return h.now }, UplinkFailRate: uplinkFail, PayloadFailRate: payloadFail, Faults: h.outages})
	return h
}

func (h *harness) status(t *testing.T, id string) domain.ExecutionStatus {
	t.Helper()
	st, err := h.sim.Status(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func states(st domain.ExecutionStatus) map[int]domain.CommandState {
	m := map[int]domain.CommandState{}
	for _, c := range st.Commands {
		m[c.Seq] = c.State
	}
	return m
}

func TestNominalExecution(t *testing.T) {
	h := newHarness(0, 0)
	id, err := h.sim.Register(context.Background(), scenario())
	if err != nil {
		t.Fatal(err)
	}
	h.now = t0.Add(20 * time.Minute)
	st := h.status(t, id)
	if st.Batches[0].State != domain.BatchOnBoard || states(st)[1] != domain.CmdOnBoard {
		t.Fatalf("after uplink: %+v", st.Batches[0])
	}
	h.now = t0.Add(30 * time.Minute)
	if s := states(h.status(t, id)); s[2] != domain.CmdExecuted || s[3] != domain.CmdOnBoard {
		t.Fatalf("at 10:30: %v", s)
	}
	h.now = t0.Add(2 * time.Hour)
	st = h.status(t, id)
	for seq, s := range states(st) {
		if s != domain.CmdExecuted {
			t.Errorf("cmd %d = %s", seq, s)
		}
	}
	if len(st.Events) < 5 {
		t.Errorf("expected registration, ack and milestone events, got %d", len(st.Events))
	}
	again, _ := h.sim.Register(context.Background(), scenario())
	if again != id {
		t.Error("registration is not idempotent")
	}
}

func TestStationOutageFailsUplinkAndCommandsAreSkipped(t *testing.T) {
	h := newHarness(0, 0)
	id, _ := h.sim.Register(context.Background(), scenario())
	h.outages.Add(context.Background(), domain.Fault{Kind: domain.FaultStationOutage, StationID: "tky", From: t0.Add(5 * time.Minute), To: t0.Add(15 * time.Minute), Reason: "power failure"})
	h.now = t0.Add(2 * time.Hour)
	st := h.status(t, id)
	if st.Batches[0].State != domain.BatchFailed || st.Batches[0].Detail == "" {
		t.Fatalf("batch = %+v", st.Batches[0])
	}
	for seq, s := range states(st) {
		if s != domain.CmdSkipped {
			t.Errorf("cmd %d = %s, want skipped", seq, s)
		}
	}
}

func TestDownlinkFailsWhenStationDown(t *testing.T) {
	h := newHarness(0, 0)
	id, _ := h.sim.Register(context.Background(), scenario())
	h.outages.Add(context.Background(), domain.Fault{Kind: domain.FaultStationOutage, StationID: "svb", From: t0.Add(50 * time.Minute), To: t0.Add(90 * time.Minute), Reason: "snow on antenna"})
	h.now = t0.Add(2 * time.Hour)
	if s := states(h.status(t, id)); s[4] != domain.CmdFailed || s[2] != domain.CmdExecuted {
		t.Errorf("states = %v", s)
	}
}

func TestPayloadAndUplinkFailureRates(t *testing.T) {
	h := newHarness(0, 1)
	id, _ := h.sim.Register(context.Background(), scenario())
	h.now = t0.Add(2 * time.Hour)
	if s := states(h.status(t, id)); s[2] != domain.CmdFailed {
		t.Errorf("payload fail rate 1: %v", s)
	}
	h2 := newHarness(1, 0)
	id2, _ := h2.sim.Register(context.Background(), scenario())
	h2.now = t0.Add(2 * time.Hour)
	if st := h2.status(t, id2); st.Batches[0].State != domain.BatchFailed {
		t.Errorf("uplink fail rate 1: %+v", st.Batches[0])
	}
}

func TestSupersedeKeepsCommittedActivities(t *testing.T) {
	h := newHarness(0, 0)
	parent, _ := h.sim.Register(context.Background(), scenario())
	h.now = t0.Add(25 * time.Minute) // I is committed (on board, starts soon); D is not

	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	cmds := []domain.Command{{Seq: 1, SatelliteID: 1, ActivityID: "D2", UplinkID: "U2", Time: at(80), Opcode: "DL_START"}}
	child, err := h.sim.Register(context.Background(), usecase.RegistrationRequest{
		PlanID: "P2", Commands: cmds, Checksum: domain.Checksum(cmds), Replaces: parent, KeepActivities: []string{"I"},
		Uplinks: []domain.UplinkBatch{{UplinkID: "U2", SatelliteID: 1, StationID: "svb", Start: at(40), End: at(42)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.now = t0.Add(2 * time.Hour)
	s := states(h.status(t, parent))
	if s[1] != domain.CmdExecuted || s[2] != domain.CmdExecuted || s[4] != domain.CmdCancelled {
		t.Errorf("parent after supersede: %v", s)
	}
	if cs := states(h.status(t, child)); cs[1] != domain.CmdExecuted {
		t.Errorf("child: %v", cs)
	}
}

func TestRegisterRejectsBadSequences(t *testing.T) {
	h := newHarness(0, 0)
	ctx := context.Background()
	bad := scenario()
	bad.Checksum = "x"
	if _, err := h.sim.Register(ctx, bad); err == nil {
		t.Error("accepted corrupted sequence")
	}
	noUplink := scenario()
	noUplink.Uplinks = nil
	if _, err := h.sim.Register(ctx, noUplink); err == nil {
		t.Error("accepted commands without an uplink pass")
	}
	h.now = t0.Add(13 * time.Minute) // uplink already over
	if _, err := h.sim.Register(ctx, scenario()); err == nil {
		t.Error("accepted an uplink in the past")
	}
}
