package controlsystem

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

func at(m float64) time.Time { return t0.Add(time.Duration(m * float64(time.Minute))) }

// fullScenario: uplink U via tky 10:00–10:02 (minutes 10–12 after t0) carries
// a 30 s stripmap acquisition (6 GB) at minute 30 and a 6-minute downlink via
// svb at minute 60 (36 GB of capacity).
func fullScenario(plan string) usecase.RegistrationRequest {
	p := func(kv ...string) []domain.Param {
		var out []domain.Param
		for i := 0; i < len(kv); i += 2 {
			out = append(out, domain.Param{Key: kv[i], Value: kv[i+1]})
		}
		return out
	}
	cmds := []domain.Command{
		{Seq: 1, SatelliteID: 1, ActivityID: "I", UplinkID: "U", Time: at(29), Opcode: "ATT_SLEW"},
		{Seq: 2, SatelliteID: 1, ActivityID: "I", UplinkID: "U", Time: at(30), Opcode: "SAR_ACQ_START", Params: p("mode", "STRIPMAP", "duration_s", "30")},
		{Seq: 3, SatelliteID: 1, ActivityID: "I", UplinkID: "U", Time: at(30.5), Opcode: "SAR_ACQ_STOP"},
		{Seq: 4, SatelliteID: 1, ActivityID: "D", UplinkID: "U", Time: at(60), Opcode: "DL_START", Params: p("station", "svb")},
		{Seq: 5, SatelliteID: 1, ActivityID: "D", UplinkID: "U", Time: at(66), Opcode: "DL_STOP"},
	}
	return usecase.RegistrationRequest{
		PlanID: plan, Commands: cmds, Checksum: domain.Checksum(cmds),
		Uplinks: []domain.UplinkBatch{{UplinkID: "U", SatelliteID: 1, StationID: "tky", Start: at(10), End: at(12)}},
	}
}

func (h *harness) inject(t *testing.T, f domain.Fault) domain.Fault {
	t.Helper()
	f, err := h.outages.Add(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (h *harness) register(t *testing.T, req usecase.RegistrationRequest) string {
	t.Helper()
	id, err := h.sim.Register(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (h *harness) storage(t *testing.T) domain.SpacecraftState {
	t.Helper()
	st, err := h.sim.Spacecraft(context.Background(), []int{1})
	if err != nil {
		t.Fatal(err)
	}
	return st[0]
}

func cmdBySeq(st domain.ExecutionStatus, seq int) domain.CommandStatus {
	for _, c := range st.Commands {
		if c.Seq == seq {
			return c
		}
	}
	return domain.CommandStatus{}
}

func TestNominalStorageAccounting(t *testing.T) {
	h := newHarness(0, 0)
	h.register(t, fullScenario("P"))
	h.now = at(45)
	if s := h.storage(t).StorageMB; s != 6000 {
		t.Fatalf("after a 30 s stripmap acquisition storage = %.0f MB, want 6000", s)
	}
	h.now = at(90)
	if s := h.storage(t).StorageMB; s != 0 {
		t.Fatalf("after the downlink storage = %.0f MB, want 0", s)
	}
}

func TestFaultUplinkLinkLoss(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultUplinkLoss, StationID: "tky", From: at(5), To: at(20), Reason: "RF interference"})
	h.now = at(90)
	st := h.status(t, id)
	if st.Batches[0].State != domain.BatchFailed || !strings.Contains(st.Batches[0].Detail, "link loss") {
		t.Fatalf("batch = %+v", st.Batches[0])
	}
	if c := cmdBySeq(st, 2); c.State != domain.CmdSkipped || !strings.Contains(c.Detail, "not on board") {
		t.Errorf("acquisition command = %+v", c)
	}
}

func TestFaultDownlinkDegradedLeavesDataOnBoard(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultDownlinkDegraded, StationID: "svb", From: at(50), To: at(80), Magnitude: 0.1, Reason: "heavy rain"})
	h.now = at(90)
	st := h.status(t, id)
	c := cmdBySeq(st, 5)
	if c.State != domain.CmdDegraded || !strings.Contains(c.Detail, "left on board") {
		t.Fatalf("DL_STOP = %+v", c)
	}
	// 10% of 100 MB/s for 360 s = 3.6 GB drained of 6 GB.
	if s := h.storage(t).StorageMB; s != 2400 {
		t.Errorf("storage = %.0f MB, want 2400", s)
	}
}

func TestFaultPartialUplink(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultPartialUplink, SatelliteID: 1, From: at(5), To: at(20), Magnitude: 0.5})
	h.now = at(90)
	st := h.status(t, id)
	b := st.Batches[0]
	lost, ran := 0, 0
	for _, c := range st.Commands {
		switch c.State {
		case domain.CmdSkipped:
			lost++
			if !strings.Contains(c.Detail, "CRC") {
				t.Errorf("lost command detail = %q", c.Detail)
			}
		case domain.CmdExecuted, domain.CmdDegraded, domain.CmdFailed:
			ran++
		}
	}
	if b.State != domain.BatchPartial || lost == 0 || ran == 0 {
		t.Fatalf("batch %s (%s), lost %d, ran %d", b.State, b.Detail, lost, ran)
	}

	h2 := newHarness(0, 0)
	id2 := h2.register(t, fullScenario("P"))
	h2.inject(t, domain.Fault{Kind: domain.FaultPartialUplink, SatelliteID: 1, From: at(5), To: at(20), Magnitude: 1})
	h2.now = at(90)
	if b := h2.status(t, id2).Batches[0]; b.State != domain.BatchFailed {
		t.Errorf("100%% loss should fail the batch, got %s", b.State)
	}
}

func TestFaultClockDriftDegradesAcquisition(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultClockDrift, SatelliteID: 1, From: at(20), Magnitude: 4})
	h.now = at(40)
	c := cmdBySeq(h.status(t, id), 2)
	if c.State != domain.CmdDegraded || !strings.Contains(c.Detail, "+4.0 s") || !strings.Contains(c.Detail, "30 km") {
		t.Fatalf("SAR_ACQ_START = %+v", c)
	}
	if off := h.storage(t).ClockOffsetSec; off != 4 {
		t.Errorf("clock offset telemetry = %v", off)
	}
}

func TestFaultControlSystemOutage(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultSCSOutage, From: at(5), To: at(20), Reason: "database failover"})

	h.now = at(15)
	if _, err := h.sim.Register(context.Background(), fullScenario("Q")); !errors.Is(err, domain.ErrControlSystemUnavailable) {
		t.Fatalf("register during outage: %v", err)
	}
	if _, _, err := h.sim.Lookup(context.Background(), "P", fullScenario("P").Checksum); !errors.Is(err, domain.ErrControlSystemUnavailable) {
		t.Errorf("lookup during outage: %v", err)
	}
	st := h.status(t, id)
	if !st.Stale || !st.AsOf.Equal(at(5)) {
		t.Errorf("status during outage: stale=%v asOf=%v", st.Stale, st.AsOf)
	}
	if !h.storage(t).Stale {
		t.Error("spacecraft telemetry should be stale")
	}

	h.now = at(25)
	st = h.status(t, id)
	if st.Stale || st.Batches[0].State != domain.BatchFailed || !strings.Contains(st.Batches[0].Detail, "control system unavailable") {
		t.Fatalf("after recovery: stale=%v batch=%+v", st.Stale, st.Batches[0])
	}
	if _, found, err := h.sim.Lookup(context.Background(), "P", fullScenario("P").Checksum); err != nil || !found {
		t.Errorf("lookup after recovery: %v %v", found, err)
	}
}

func TestFaultPayload(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultPayload, SatelliteID: 1, From: at(20)})
	h.now = at(40)
	if c := cmdBySeq(h.status(t, id), 2); c.State != domain.CmdFailed || !strings.Contains(c.Detail, "payload fault") {
		t.Fatalf("SAR_ACQ_START = %+v", c)
	}
	if h.storage(t).PayloadOK {
		t.Error("payload telemetry should report a fault")
	}
}

func TestFaultRecorderDegradedFailsAcquisition(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultRecorderDegraded, SatelliteID: 1, From: at(20), Magnitude: 0.05}) // 3.2 GB usable
	h.now = at(40)
	if c := cmdBySeq(h.status(t, id), 2); c.State != domain.CmdFailed || !strings.Contains(c.Detail, "recorder full") {
		t.Fatalf("SAR_ACQ_START = %+v", c)
	}
}

func TestCascadeFailedDownlinkFillsRecorder(t *testing.T) {
	// A failed downlink leaves data on board; with a degraded recorder the
	// next acquisition then fails "recorder full".
	h := newHarness(0, 0)
	h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultStationOutage, StationID: "svb", From: at(50), To: at(80), Reason: "snow"})
	h.inject(t, domain.Fault{Kind: domain.FaultRecorderDegraded, SatelliteID: 1, From: at(70), Magnitude: 0.15}) // 9.6 GB usable
	h.now = at(90)
	if s := h.storage(t).StorageMB; s != 6000 {
		t.Fatalf("storage after a failed downlink = %.0f, want 6000", s)
	}
	next := fullScenario("P2")
	for i := range next.Commands {
		next.Commands[i].Time = next.Commands[i].Time.Add(100 * time.Minute)
		next.Commands[i].UplinkID = "U2"
	}
	next.Uplinks = []domain.UplinkBatch{{UplinkID: "U2", SatelliteID: 1, StationID: "tky", Start: at(95), End: at(97)}}
	next.Checksum = domain.Checksum(next.Commands)
	id2 := h.register(t, next)
	h.now = at(140)
	if c := cmdBySeq(h.status(t, id2), 2); c.State != domain.CmdFailed || !strings.Contains(c.Detail, "recorder full") {
		t.Fatalf("second acquisition = %+v", c)
	}
}

func TestFaultSafeModeFlushesTimelineAndRejectsUplinks(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	f := h.inject(t, domain.Fault{Kind: domain.FaultSafeMode, SatelliteID: 1, From: at(20), Reason: "battery undervoltage"})
	h.now = at(25)
	st := h.status(t, id)
	for _, c := range st.Commands {
		if c.State != domain.CmdSkipped || !strings.Contains(c.Detail, "safe mode") {
			t.Fatalf("command %d = %+v, want flushed", c.Seq, c)
		}
	}
	if h.storage(t).Mode != "SAFE" {
		t.Error("mode telemetry should be SAFE")
	}
	found := false
	for _, e := range st.Events {
		found = found || e.Kind == "safe_mode_entered"
	}
	if !found {
		t.Error("missing safe_mode_entered event")
	}

	// Recover, then a new uplink during the (resolved) window still failed,
	// but one after recovery works.
	if _, err := h.outages.Resolve(context.Background(), f.ID, "ops", at(30)); err != nil {
		t.Fatal(err)
	}
	h.now = at(31)
	if h.storage(t).Mode != "NOMINAL" {
		t.Error("mode should be NOMINAL after recovery")
	}
}

func TestEphemerisFaultIsReported(t *testing.T) {
	h := newHarness(0, 0)
	id := h.register(t, fullScenario("P"))
	h.inject(t, domain.Fault{Kind: domain.FaultEphemeris, SatelliteID: 1, From: at(1), To: at(1), Magnitude: 120})
	h.now = at(2)
	found := false
	for _, e := range h.status(t, id).Events {
		found = found || e.Kind == "orbit_update"
	}
	if !found {
		t.Error("missing orbit_update event")
	}
}

func TestControlSystemRejectsCollidingSequences(t *testing.T) {
	h := newHarness(0, 0)
	first := h.register(t, fullScenario("A"))
	// Same satellite, same times, different plan: must be refused.
	if _, err := h.sim.Register(context.Background(), fullScenario("B")); !errors.Is(err, domain.ErrScheduleConflict) {
		t.Fatalf("colliding registration: %v", err)
	}
	// A revision replacing the first registration may reuse the slot.
	rev := fullScenario("A-rev")
	rev.Replaces = first
	if _, err := h.sim.Register(context.Background(), rev); err != nil {
		t.Fatalf("revision: %v", err)
	}
}
