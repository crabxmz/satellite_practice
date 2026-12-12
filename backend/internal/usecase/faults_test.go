package usecase_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/propagator"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// slowControl models network latency to a real satellite control system.
type slowControl struct {
	usecase.ControlSystem
	delay time.Duration
}

func (s slowControl) Register(ctx context.Context, r usecase.RegistrationRequest) (string, error) {
	time.Sleep(s.delay)
	return s.ControlSystem.Register(ctx, r)
}

// approvedPair builds two approved plans that each validate on their own but
// command the same satellite at the same time.
func approvedPair(t *testing.T, e *env) (a, b usecase.PlanView) {
	t.Helper()
	ctx := context.Background()
	mk := func(name string) usecase.PlanView {
		v, err := e.pl.CreatePlan(ctx, "alice", name, now.Add(30*time.Minute), 24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		opps, _ := e.pl.Opportunities(ctx, "ORD-104", now.Add(4*time.Hour), 10*time.Hour)
		o := opps[0]
		v, _ = e.pl.AddActivities(ctx, "alice", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{{Type: domain.ActivityImaging, SatelliteID: o.SatelliteID, TargetID: "ORD-104", Start: o.SuggestedStart, End: o.SuggestedEnd}})
		props, _ := e.pl.ProposeContacts(ctx, v.Plan.ID)
		v = acceptAll(t, e.pl, "alice", v, props)
		if v, err = e.pl.Approve(ctx, "bob", v.Plan.ID, v.Plan.Version); err != nil {
			t.Fatalf("approve %s: %v", name, err)
		}
		return v
	}
	return mk("A"), mk("B")
}

// Regression: before registrations were serialised, two conflicting plans
// registered concurrently with a 150 ms control-system latency both
// succeeded in 10/10 trials, double-commanding the satellite.
func TestConcurrentConflictingRegistrationsOnlyOneWins(t *testing.T) {
	for trial := 0; trial < 5; trial++ {
		e := newEnv(t, 0, 0)
		clock := func() time.Time { return e.clock }
		svc := usecase.NewService(e.sats, repository.NewDemoStations(), propagator.SGP4{}, usecase.WithClock(clock))
		e.pl = usecase.NewPlanner(svc, repository.NewDemoTargets(), e.plans, slowControl{e.scs, 150 * time.Millisecond}, e.outages, domain.DefaultLimits())
		a, b := approvedPair(t, e)

		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, v := range []usecase.PlanView{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = e.pl.Register(context.Background(), "bob", v.Plan.ID, v.Plan.Version)
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
			}
		}
		if ok != 1 {
			t.Fatalf("trial %d: %d registrations succeeded (errors %v), want exactly 1", trial, ok, errs)
		}
		if len(e.scs.Registrations()) != 1 {
			t.Fatalf("control system holds %d registrations", len(e.scs.Registrations()))
		}
	}
}

func TestRegistrationIsQueuedDuringControlSystemOutageAndRetried(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	a, _ := approvedPair(t, e)
	if _, err := e.pl.InjectFault(ctx, "ops", usecase.FaultRequest{Kind: domain.FaultSCSOutage, From: now, Duration: 20 * time.Minute, Reason: "network partition"}); err != nil {
		t.Fatal(err)
	}

	v, err := e.pl.Register(ctx, "bob", a.Plan.ID, a.Plan.Version)
	if !errors.Is(err, domain.ErrRegistrationQueued) || v.Plan.Pending == nil || v.Plan.Pending.Attempts != 1 {
		t.Fatalf("register during outage: err=%v pending=%+v", err, v.Plan.Pending)
	}
	// Clicking again does not create a second request.
	if _, err := e.pl.Register(ctx, "bob", a.Plan.ID, v.Plan.Version); !errors.Is(err, domain.ErrRegistrationQueued) {
		t.Fatalf("second click: %v", err)
	}
	if n, _ := e.pl.ReconcileRegistrations(ctx); n != 0 {
		t.Errorf("reconciler resolved %d while the control system is still down", n)
	}

	e.clock = now.Add(25 * time.Minute)
	if n, err := e.pl.ReconcileRegistrations(ctx); err != nil || n != 1 {
		t.Fatalf("reconcile after recovery: n=%d err=%v", n, err)
	}
	got, _ := e.pl.GetPlan(ctx, a.Plan.ID)
	if got.Plan.Status != domain.PlanRegistered || got.Plan.Pending != nil || got.Plan.RegistrationID == "" {
		t.Fatalf("after retry: %s pending=%v", got.Plan.Status, got.Plan.Pending)
	}
	actions := []string{}
	for _, a := range got.Plan.Audit {
		actions = append(actions, a.Action)
	}
	if !slices.Contains(actions, "registration_queued") || !slices.Contains(actions, "registered") {
		t.Errorf("audit = %v", actions)
	}
}

// If the control system accepted the sequence but recording it failed (a
// crash), the reconciler finds it by lookup instead of registering twice.
func TestReconcilerRecoversRegistrationAfterCrash(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	a, _ := approvedPair(t, e)
	// Simulate: the outbox entry was written and the control system
	// accepted, but the process died before recording the result.
	req := usecase.RegistrationRequest{PlanID: a.Plan.ID, Commands: a.Plan.Commands, Checksum: a.Plan.CommandChecksum, Uplinks: domain.Batches(a.Plan, a.Plan.Commands)}
	regID, err := e.scs.Register(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := forcePending(e, a.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.pl.ReconcileRegistrations(ctx); n != 1 {
		t.Fatalf("reconciler resolved %d", n)
	}
	got, _ := e.pl.GetPlan(ctx, a.Plan.ID)
	if got.Plan.RegistrationID != regID || len(e.scs.Registrations()) != 1 {
		t.Errorf("registration %s (want %s), control system has %d", got.Plan.RegistrationID, regID, len(e.scs.Registrations()))
	}
}

func TestFaultsMarkThePlan(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	v := registeredPlan(t, e)
	img := byType(v.Plan, domain.ActivityImaging)[0]
	up := byType(v.Plan, domain.ActivityUplink)[0]

	inject := func(req usecase.FaultRequest) domain.Fault {
		t.Helper()
		f, err := e.pl.InjectFault(ctx, "ops", req)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	safe := inject(usecase.FaultRequest{Kind: domain.FaultSafeMode, SatelliteID: img.SatelliteID, From: now.Add(time.Minute), Reason: "battery undervoltage"})
	inject(usecase.FaultRequest{Kind: domain.FaultUplinkLoss, StationID: up.StationID, From: up.Start.Add(-time.Minute), Duration: 10 * time.Minute})

	view, _ := e.pl.GetPlan(ctx, v.Plan.ID)
	codes := map[string][]string{}
	for _, is := range view.Report.Issues {
		codes[is.Code] = append(codes[is.Code], is.ActivityIDs...)
	}
	if !slices.Contains(codes["satellite_safe_mode"], img.ID) {
		t.Errorf("acquisition not marked for safe mode: %v", codes)
	}
	if !slices.Contains(codes["uplink_link_loss"], up.ID) && !slices.Contains(codes["satellite_safe_mode"], up.ID) {
		t.Errorf("uplink not marked: %v", codes)
	}

	ex, _ := e.pl.Execution(ctx, v.Plan.ID)
	var att *domain.Attention
	for i := range ex.Report.Attention {
		if ex.Report.Attention[i].Code == string(domain.FaultSafeMode) {
			att = &ex.Report.Attention[i]
		}
	}
	if att == nil || att.FaultID != safe.ID || att.Action != "resolve_fault" || len(att.Runbook) == 0 || !slices.Contains(att.ActivityIDs, img.ID) {
		t.Fatalf("safe-mode attention = %+v", att)
	}
	if ex.Report.Attention[0].Severity != domain.SeverityError {
		t.Error("errors must come first")
	}

	if _, err := e.pl.ResolveFault(ctx, "ops", safe.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.ResolveFault(ctx, "ops", safe.ID); !errors.Is(err, domain.ErrFaultResolved) {
		t.Errorf("double resolve: %v", err)
	}
	view, _ = e.pl.GetPlan(ctx, v.Plan.ID)
	for _, is := range view.Report.Issues {
		if is.Code == "satellite_safe_mode" {
			t.Errorf("resolved fault still marks the plan: %s", is.Message)
		}
	}
}

func TestInjectFaultValidation(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	bad := []usecase.FaultRequest{
		{Kind: "meteor_strike"},
		{Kind: domain.FaultSafeMode, SatelliteID: 1},                                   // unknown satellite
		{Kind: domain.FaultStationOutage, StationID: "mars"},                           // unknown station
		{Kind: domain.FaultClockDrift, SatelliteID: 99001, Magnitude: 999},             // out of range
		{Kind: domain.FaultPayload, SatelliteID: 99001, From: now.Add(-2 * time.Hour)}, // in the past
	}
	for _, r := range bad {
		if _, err := e.pl.InjectFault(ctx, "ops", r); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	f, err := e.pl.InjectFault(ctx, "ops", usecase.FaultRequest{Kind: domain.FaultDownlinkDegraded, StationID: "svb"})
	if err != nil || f.Magnitude != 0.4 || !f.To.IsZero() {
		t.Errorf("defaults: %+v %v", f, err)
	}
	if _, err := e.pl.InjectFault(ctx, "ops", usecase.FaultRequest{Kind: domain.FaultEphemeris, SatelliteID: 99001, Magnitude: 60}); err != nil {
		t.Errorf("ephemeris inject: %v", err)
	}
	if _, err := e.pl.InjectFault(ctx, "", usecase.FaultRequest{Kind: domain.FaultPayload, SatelliteID: 99001}); !usecase.IsValidation(err) {
		t.Errorf("anonymous inject: %v", err)
	}
}

// After a degraded downlink leaves data on board, a recovery revision
// starts from the real recorder level and automation books more downlinks.
func TestRevisionPlansForDataLeftOnBoard(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	v := registeredPlan(t, e)
	dl := byType(v.Plan, domain.ActivityDownlink)[0]
	if _, err := e.pl.InjectFault(ctx, "ops", usecase.FaultRequest{Kind: domain.FaultDownlinkDegraded, StationID: dl.StationID, From: now, Duration: 24 * time.Hour, Magnitude: 0.05}); err != nil {
		t.Fatal(err)
	}
	e.clock = dl.End.Add(time.Minute)
	sc, _ := e.pl.Spacecraft(ctx)
	left := 0.0
	for _, s := range sc {
		if s.SatelliteID == dl.SatelliteID {
			left = s.StorageMB
		}
	}
	if left <= 0 {
		t.Fatal("expected data left on board after the degraded downlink")
	}
	ex, _ := e.pl.Execution(ctx, v.Plan.ID)
	if ex.Report.States[dl.ID] != domain.ActDegraded {
		t.Fatalf("downlink state = %s", ex.Report.States[dl.ID])
	}
	rev, err := e.pl.Revise(ctx, "carol", v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := rev.Report.Storage; len(got) == 0 {
		t.Fatal("no storage profile")
	}
	for _, sp := range rev.Report.Storage {
		if sp.SatelliteID == dl.SatelliteID && sp.Points[0].UsedMB != left {
			t.Errorf("revision starts at %.0f MB, telemetry says %.0f MB", sp.Points[0].UsedMB, left)
		}
	}
	props, _ := e.pl.ProposeContacts(ctx, rev.Plan.ID)
	n := 0
	for _, p := range props {
		if p.Activity.Type == domain.ActivityDownlink && p.Activity.SatelliteID == dl.SatelliteID {
			n++
			if p.Activity.StationID == dl.StationID {
				t.Errorf("automation booked the degraded station again")
			}
		}
	}
	if n == 0 {
		t.Error("automation booked no downlink for the leftover data")
	}
}

func TestAlertsAreRaisedOnceAndAcknowledged(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	v := registeredPlan(t, e)
	img := byType(v.Plan, domain.ActivityImaging)[0]
	if _, err := e.pl.InjectFault(ctx, "ops", usecase.FaultRequest{Kind: domain.FaultPayload, SatelliteID: img.SatelliteID, From: now}); err != nil {
		t.Fatal(err)
	}
	raised, err := e.pl.ScanAlerts(ctx)
	if err != nil || len(raised) == 0 {
		t.Fatalf("alerts: %v %v", raised, err)
	}
	again, _ := e.pl.ScanAlerts(ctx)
	if len(again) != 0 {
		t.Errorf("alerts raised twice: %v", again)
	}
	codes := []string{}
	for _, a := range e.pl.Alerts(0) {
		codes = append(codes, a.Code)
	}
	if !slices.Contains(codes, string(domain.FaultPayload)) {
		t.Errorf("alert codes = %v", codes)
	}
	al, err := e.pl.AckAlert("bob", raised[0].ID)
	if err != nil || al.AckedBy != "bob" {
		t.Errorf("ack: %+v %v", al, err)
	}
	if !strings.Contains(raised[0].Message, "Payload fault") && raised[0].Code == string(domain.FaultPayload) {
		t.Errorf("message = %s", raised[0].Message)
	}
}
