package usecase_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/controlsystem"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/propagator"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// telemetryControl reports a recorder fill, as telemetry would after a
// downlink failed.
type telemetryControl struct {
	usecase.ControlSystem
	fill map[int]float64
}

func (c telemetryControl) Spacecraft(ctx context.Context, ids []int) ([]domain.SpacecraftState, error) {
	out, err := c.ControlSystem.Spacecraft(ctx, ids)
	for i := range out {
		if mb, ok := c.fill[out[i].SatelliteID]; ok {
			out[i].StorageMB = mb
		}
	}
	return out, err
}

// envWith rebuilds the planner with other limits or a wrapped control system.
func envWith(t *testing.T, planLimits, craftLimits domain.SpacecraftLimits, wrap func(usecase.ControlSystem) usecase.ControlSystem) *env {
	t.Helper()
	e := newEnv(t, 0, 0)
	clock := func() time.Time { return e.clock }
	svc := usecase.NewService(e.sats, repository.NewDemoStations(), propagator.SGP4{}, usecase.WithClock(clock))
	e.scs = controlsystem.NewSimulated(controlsystem.Config{Now: clock, Faults: e.outages, Limits: craftLimits})
	var cs usecase.ControlSystem = e.scs
	if wrap != nil {
		cs = wrap(cs)
	}
	e.pl = usecase.NewPlanner(svc, repository.NewDemoTargets(), e.plans, cs, e.outages, planLimits)
	return e
}

// draftWithAcquisition is a complete draft: one acquisition plus the
// contacts automation proposes for it.
func draftWithAcquisition(t *testing.T, e *env) usecase.PlanView {
	t.Helper()
	ctx := context.Background()
	v, err := e.pl.CreatePlan(ctx, "alice", "Ops", now.Add(30*time.Minute), 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	opps, err := e.pl.Opportunities(ctx, "ORD-104", now.Add(4*time.Hour), 10*time.Hour)
	if err != nil || len(opps) == 0 {
		t.Fatalf("opportunities: %v", err)
	}
	o := opps[0]
	if v, err = e.pl.AddActivities(ctx, "alice", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{{
		Type: domain.ActivityImaging, SatelliteID: o.SatelliteID, TargetID: "ORD-104", Start: o.SuggestedStart, End: o.SuggestedEnd,
	}}); err != nil {
		t.Fatal(err)
	}
	props, err := e.pl.ProposeContacts(ctx, v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	return acceptAll(t, e.pl, "alice", v, props)
}

// Regression: registration re-validated an approved plan from an empty
// recorder. A downlink that failed between approval and registration went
// unnoticed until the acquisition failed on board with "recorder full".
func TestRegistrationChecksLiveRecorderFill(t *testing.T) {
	fill := map[int]float64{}
	e := envWith(t, domain.DefaultLimits(), domain.DefaultLimits(), func(cs usecase.ControlSystem) usecase.ControlSystem {
		return telemetryControl{cs, fill}
	})
	ctx := context.Background()
	v := draftWithAcquisition(t, e)
	if n := errorsIn(v); n != 0 {
		t.Fatalf("draft not clean: %+v", v.Report.Issues)
	}
	v, err := e.pl.Approve(ctx, "bob", v.Plan.ID, v.Plan.Version)
	if err != nil {
		t.Fatal(err)
	}
	img := byType(v.Plan, domain.ActivityImaging)[0]
	fill[img.SatelliteID] = 63_000 // a downlink failed: the recorder is nearly full

	_, err = e.pl.Register(ctx, "bob", v.Plan.ID, v.Plan.Version)
	var blocked *domain.RegistrationBlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("register = %v, want registration_blocked", err)
	}
	if !slices.ContainsFunc(blocked.Issues, func(is domain.Issue) bool { return is.Code == "storage_overflow" }) {
		t.Fatalf("issues %+v, want storage_overflow", blocked.Issues)
	}
	if len(e.scs.Registrations()) != 0 {
		t.Fatal("a sequence that would overflow the recorder reached the control system")
	}
}

func TestPrepassCheckRaisesNoGoBeforeTheUplink(t *testing.T) {
	fill := map[int]float64{}
	e := envWith(t, domain.DefaultLimits(), domain.DefaultLimits(), func(cs usecase.ControlSystem) usecase.ControlSystem {
		return telemetryControl{cs, fill}
	})
	ctx := context.Background()
	v := registeredPlan(t, e)
	img := byType(v.Plan, domain.ActivityImaging)[0]
	up := byType(v.Plan, domain.ActivityUplink)[0]
	fill[img.SatelliteID] = 63_000

	// Long before the pass: the plan is invalid, but no go/no-go yet.
	ex, err := e.pl.Execution(ctx, v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := attentionCodes(ex); !slices.Contains(got, "plan_invalidated") || slices.Contains(got, "uplink_no_go") {
		t.Fatalf("attention %v, want plan_invalidated only", got)
	}

	e.clock = up.Start.Add(-5 * time.Minute)
	ex, _ = e.pl.Execution(ctx, v.Plan.ID)
	i := slices.IndexFunc(ex.Report.Attention, func(a domain.Attention) bool { return a.Code == "uplink_no_go" })
	if i < 0 {
		t.Fatalf("attention %v, want uplink_no_go", attentionCodes(ex))
	}
	nogo := ex.Report.Attention[i]
	if nogo.ActivityIDs[0] != up.ID || !slices.Contains(nogo.ActivityIDs, img.ID) || len(nogo.Runbook) == 0 || nogo.Action != "revise" {
		t.Fatalf("no-go item %+v", nogo)
	}
	if !strings.Contains(nogo.Message, "recorder") {
		t.Errorf("message does not say why: %s", nogo.Message)
	}
	raised, _ := e.pl.ScanAlerts(ctx)
	if !slices.ContainsFunc(raised, func(a usecase.Alert) bool { return a.Code == "uplink_no_go" }) {
		t.Fatalf("no alert raised: %+v", raised)
	}
}

func TestCommandTableLimitIsPlannedAndEnforced(t *testing.T) {
	ctx := context.Background()
	small := domain.DefaultLimits()
	small.CommandTableSlots = 6 // one acquisition's worth

	// Planning: the uplink that loads 12 commands is flagged.
	e := envWith(t, small, small, nil)
	v := draftWithAcquisition(t, e)
	is := slices.IndexFunc(v.Report.Issues, func(i domain.Issue) bool { return i.Code == "command_table_full" })
	if is < 0 {
		t.Fatalf("issues %+v, want command_table_full", v.Report.Issues)
	}
	if up := byType(v.Plan, domain.ActivityUplink)[0]; v.Report.Issues[is].ActivityIDs[0] != up.ID {
		t.Errorf("issue on %v, want the uplink %s", v.Report.Issues[is].ActivityIDs, up.ID)
	}

	// On board: a spacecraft with a smaller table than planned rejects the load.
	e = envWith(t, domain.DefaultLimits(), small, nil)
	v = registeredPlan(t, e)
	up := byType(v.Plan, domain.ActivityUplink)[0]
	e.clock = up.End.Add(time.Minute)
	ex, err := e.pl.Execution(ctx, v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ex.Batches) == 0 || ex.Batches[0].State != domain.BatchFailed || !strings.Contains(ex.Batches[0].Detail, "command table full") {
		t.Fatalf("batches %+v, want the load rejected", ex.Batches)
	}
	sc, _ := e.pl.Spacecraft(ctx)
	for _, s := range sc {
		if s.CommandSlots != 6 || s.CommandsOnBoard != 0 {
			t.Errorf("telemetry %+v, want 0 of 6 slots", s)
		}
	}
}
