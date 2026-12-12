package usecase_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/controlsystem"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/propagator"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// These tests run the planning workflow against real SGP4 geometry with the
// demo constellation, as an operator would.

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// env is a planning stack with a controllable clock and simulator.
type env struct {
	pl      *usecase.Planner
	scs     *controlsystem.Simulated
	outages *repository.Faults
	sats    *repository.Static
	plans   *repository.Plans
	clock   time.Time
}

func newEnv(t *testing.T, uplinkFail, payloadFail float64) *env {
	t.Helper()
	e := &env{clock: now, outages: repository.NewFaults(), sats: repository.NewDemo(), plans: repository.NewPlans()}
	clock := func() time.Time { return e.clock }
	svc := usecase.NewService(e.sats, repository.NewDemoStations(), propagator.SGP4{}, usecase.WithClock(clock))
	e.scs = controlsystem.NewSimulated(controlsystem.Config{Now: clock, UplinkFailRate: uplinkFail, PayloadFailRate: payloadFail, Faults: e.outages})
	e.pl = usecase.NewPlanner(svc, repository.NewDemoTargets(), e.plans, e.scs, e.outages, domain.DefaultLimits())
	return e
}

// forcePending writes an outbox entry directly, as if the process crashed
// right after calling the control system.
func forcePending(e *env, planID string) error {
	_, err := e.plans.Update(context.Background(), planID, -1, func(pl *domain.Plan) error {
		pl.Pending = &domain.PendingRegistration{Checksum: pl.CommandChecksum, RequestedBy: "bob", RequestedAt: e.clock}
		return nil
	})
	return err
}

func newPlanner(t *testing.T) (*usecase.Planner, *controlsystem.Simulated) {
	e := newEnv(t, 0, 0)
	return e.pl, e.scs
}

// acceptAll adds proposals to the plan as the given operator.
func acceptAll(t *testing.T, pl *usecase.Planner, actor string, v usecase.PlanView, props []usecase.Proposal) usecase.PlanView {
	t.Helper()
	var items []usecase.NewActivity
	for _, p := range props {
		a := p.Activity
		items = append(items, usecase.NewActivity{Type: a.Type, SatelliteID: a.SatelliteID, StationID: a.StationID, Start: a.Start, End: a.End})
	}
	out, err := pl.AddActivities(context.Background(), actor, v.Plan.ID, v.Plan.Version, items)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func commanded(acts []domain.Activity) int {
	n := 0
	for _, a := range acts {
		if domain.NeedsCommands(a) {
			n++
		}
	}
	return n
}

func codes(v usecase.PlanView) map[string]int {
	m := map[string]int{}
	for _, i := range v.Report.Issues {
		m[string(i.Severity)+":"+i.Code]++
	}
	return m
}

func errorsIn(v usecase.PlanView) int { return v.Report.Count(domain.SeverityError) }

func TestOpportunitiesRespectIncidenceLimits(t *testing.T) {
	pl, _ := newPlanner(t)
	opps, err := pl.Opportunities(context.Background(), "ORD-101", now, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(opps) < 4 {
		t.Fatalf("expected several opportunities for 4 satellites over 24h, got %d", len(opps))
	}
	lim := domain.DefaultLimits()
	for _, o := range opps {
		for _, inc := range []float64{o.IncidenceStartDeg, o.IncidenceEndDeg} {
			if inc < lim.MinIncidenceDeg-0.5 || inc > lim.MaxIncidenceDeg+0.5 {
				t.Errorf("%s: edge incidence %.2f outside limits", o.SatelliteName, inc)
			}
		}
		if o.BestIncidenceDeg > min(o.IncidenceStartDeg, o.IncidenceEndDeg)+0.01 || o.BestIncidenceDeg < lim.MinIncidenceDeg-0.5 {
			t.Errorf("%s: best incidence %.2f inconsistent with edges %.2f/%.2f", o.SatelliteName, o.BestIncidenceDeg, o.IncidenceStartDeg, o.IncidenceEndDeg)
		}
		if o.SuggestedStart.Before(o.Start) || o.SuggestedEnd.After(o.End) {
			t.Errorf("suggestion %v–%v outside window %v–%v", o.SuggestedStart, o.SuggestedEnd, o.Start, o.End)
		}
	}
	if _, err := pl.Opportunities(context.Background(), "nope", now, time.Hour); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown order: %v", err)
	}
}

// TestFullWorkflow walks plan → validate → automate → approve (four eyes) →
// register → revise → diff → re-approve → supersede.
func TestFullWorkflow(t *testing.T) {
	ctx := context.Background()
	pl, scs := newPlanner(t)

	view, err := pl.CreatePlan(ctx, "alice", "Daily plan", now.Add(30*time.Minute), 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Plan.ID

	// 1. Operator picks an imaging opportunity for a high-priority order.
	opps, err := pl.Opportunities(ctx, "ORD-104", view.Plan.Start, 12*time.Hour)
	if err != nil || len(opps) == 0 {
		t.Fatalf("opportunities: %v (%d)", err, len(opps))
	}
	o := opps[0]
	view, err = pl.AddActivities(ctx, "alice", id, view.Plan.Version, []usecase.NewActivity{{
		Type: domain.ActivityImaging, SatelliteID: o.SatelliteID, TargetID: "ORD-104", Mode: domain.ModeStripmap,
		Start: o.SuggestedStart, End: o.SuggestedEnd,
	}})
	if err != nil {
		t.Fatal(err)
	}
	// Without an uplink the commands can never reach the satellite.
	if c := codes(view); errorsIn(view) != 1 || c["error:no_uplink"] != 1 || c["warning:data_not_downlinked"] != 1 {
		t.Fatalf("after imaging, issues = %v", c)
	}

	// 2. Automation proposes downlinks and the uplinks that carry the
	// commands; the operator accepts them.
	props, err := pl.ProposeContacts(ctx, id)
	if err != nil || len(props) == 0 {
		t.Fatalf("proposals: %v (%d)", err, len(props))
	}
	var accept []usecase.NewActivity
	for _, p := range props {
		a := p.Activity
		accept = append(accept, usecase.NewActivity{Type: a.Type, SatelliteID: a.SatelliteID, StationID: a.StationID, Start: a.Start, End: a.End})
	}
	view, err = pl.AddActivities(ctx, "alice", id, view.Plan.Version, accept)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Report.Issues) != 0 {
		t.Fatalf("plan should be clean after accepting proposals, issues = %v", codes(view))
	}

	// 3. Four-eyes: alice cannot approve her own plan.
	if _, err := pl.Approve(ctx, "alice", id, view.Plan.Version); !errors.Is(err, domain.ErrFourEyes) {
		t.Fatalf("self-approval: %v", err)
	}
	// Stale version is rejected.
	if _, err := pl.Approve(ctx, "bob", id, view.Plan.Version-1); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("stale approval: %v", err)
	}
	view, err = pl.Approve(ctx, "bob", id, view.Plan.Version)
	if err != nil {
		t.Fatal(err)
	}
	if view.Plan.Status != domain.PlanApproved || len(view.Plan.Commands) != 6*commanded(view.Plan.Activities) {
		t.Fatalf("approved plan: status %s, %d commands", view.Plan.Status, len(view.Plan.Commands))
	}

	// Frozen: edits are rejected.
	if _, err := pl.DeleteActivity(ctx, "alice", id, view.Plan.Version, view.Plan.Activities[0].ID); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("edit after approval: %v", err)
	}

	// 4. Register with the control system.
	view, err = pl.Register(ctx, "bob", id, view.Plan.Version)
	if err != nil {
		t.Fatal(err)
	}
	if view.Plan.Status != domain.PlanRegistered || view.Plan.RegistrationID == "" || len(scs.Registrations()) != 1 {
		t.Fatalf("registration: %+v", view.Plan)
	}

	// 5. Revise: carol shifts the acquisition by 2 s; dave approves.
	rev, err := pl.Revise(ctx, "carol", id)
	if err != nil {
		t.Fatal(err)
	}
	img := rev.Plan.Activities[0]
	for _, a := range rev.Plan.Activities {
		if a.Type == domain.ActivityImaging {
			img = a
		}
	}
	rev, err = pl.MoveActivity(ctx, "carol", rev.Plan.ID, rev.Plan.Version, img.ID, img.Start.Add(2*time.Second), img.End.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	parentID, changes, err := pl.Diff(ctx, rev.Plan.ID)
	if err != nil || parentID != id || len(changes) != 1 || changes[0].Kind != domain.ChangeModified || changes[0].ActivityID != img.ID {
		t.Fatalf("diff: %v %s %+v", err, parentID, changes)
	}
	rev, err = pl.Approve(ctx, "dave", rev.Plan.ID, rev.Plan.Version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pl.Register(ctx, "dave", rev.Plan.ID, rev.Plan.Version); err != nil {
		t.Fatal(err)
	}
	parent, _ := pl.GetPlan(ctx, id)
	if parent.Plan.Status != domain.PlanSuperseded {
		t.Errorf("parent status %s, want superseded", parent.Plan.Status)
	}
	if n := len(parent.Plan.Audit); n < 5 {
		t.Errorf("parent audit has %d entries", n)
	}
}

func TestApprovalBlockedByErrors(t *testing.T) {
	ctx := context.Background()
	pl, _ := newPlanner(t)
	v, _ := pl.CreatePlan(ctx, "alice", "", now.Add(time.Hour), 12*time.Hour)
	// A downlink at an arbitrary time is almost certainly outside any contact.
	v, err := pl.AddActivities(ctx, "alice", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{{
		Type: domain.ActivityDownlink, SatelliteID: 99001, StationID: "hbk", Start: now.Add(2 * time.Hour), End: now.Add(2*time.Hour + 5*time.Minute),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if codes(v)["error:no_contact"] != 1 {
		t.Fatalf("issues = %v", codes(v))
	}
	var blocked *domain.ApprovalBlockedError
	if _, err := pl.Approve(ctx, "bob", v.Plan.ID, v.Plan.Version); !errors.As(err, &blocked) {
		t.Fatalf("approve: %v", err)
	}
}

func TestConcurrentEditsExactlyOneWins(t *testing.T) {
	ctx := context.Background()
	pl, _ := newPlanner(t)
	v, _ := pl.CreatePlan(ctx, "alice", "", now.Add(time.Hour), 12*time.Hour)
	v, _ = pl.AddActivities(ctx, "alice", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{{
		Type: domain.ActivityDownlink, SatelliteID: 99001, StationID: "svb", Start: now.Add(2 * time.Hour), End: now.Add(2*time.Hour + 5*time.Minute),
	}})
	a := v.Plan.Activities[0]

	var wins, conflicts atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			shift := time.Duration(i+1) * time.Minute
			_, err := pl.MoveActivity(ctx, "op", v.Plan.ID, v.Plan.Version, a.ID, a.Start.Add(shift), a.End.Add(shift))
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, domain.ErrVersionConflict):
				conflicts.Add(1)
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != 9 {
		t.Errorf("wins=%d conflicts=%d, want 1 and 9", wins.Load(), conflicts.Load())
	}
}

func TestInputValidation(t *testing.T) {
	ctx := context.Background()
	pl, _ := newPlanner(t)
	if _, err := pl.CreatePlan(ctx, "", "", now, 24*time.Hour); !usecase.IsValidation(err) {
		t.Errorf("missing operator: %v", err)
	}
	if _, err := pl.CreatePlan(ctx, "alice", "", now, 10*time.Minute); !usecase.IsValidation(err) {
		t.Errorf("too short: %v", err)
	}
	v, _ := pl.CreatePlan(ctx, "alice", "", now, 24*time.Hour)
	bad := []usecase.NewActivity{
		{Type: "dance", SatelliteID: 99001, Start: now, End: now.Add(time.Minute)},
		{Type: domain.ActivityImaging, SatelliteID: 99001, Start: now, End: now.Add(time.Minute)},
		{Type: domain.ActivityDownlink, SatelliteID: 99001, StationID: "svb", Start: now, End: now},
	}
	for _, b := range bad {
		if _, err := pl.AddActivities(ctx, "alice", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{b}); !usecase.IsValidation(err) {
			t.Errorf("%+v: err = %v", b, err)
		}
	}
}
