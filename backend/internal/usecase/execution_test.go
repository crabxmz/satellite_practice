package usecase_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// registeredPlan builds a plan with one acquisition several hours ahead plus
// the contacts automation proposes, approved by bob and registered.
func registeredPlan(t *testing.T, e *env) usecase.PlanView {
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
	v, err = e.pl.AddActivities(ctx, "alice", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{{
		Type: domain.ActivityImaging, SatelliteID: o.SatelliteID, TargetID: "ORD-104", Start: o.SuggestedStart, End: o.SuggestedEnd,
	}})
	if err != nil {
		t.Fatal(err)
	}
	props, err := e.pl.ProposeContacts(ctx, v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	v = acceptAll(t, e.pl, "alice", v, props)
	if v.Report.Count(domain.SeverityError) != 0 {
		t.Fatalf("plan not clean: %+v", v.Report.Issues)
	}
	if v, err = e.pl.Approve(ctx, "bob", v.Plan.ID, v.Plan.Version); err != nil {
		t.Fatal(err)
	}
	if v, err = e.pl.Register(ctx, "bob", v.Plan.ID, v.Plan.Version); err != nil {
		t.Fatal(err)
	}
	return v
}

func byType(p domain.Plan, typ domain.ActivityType) []domain.Activity {
	var out []domain.Activity
	for _, a := range p.Activities {
		if a.Type == typ {
			out = append(out, a)
		}
	}
	return out
}

func lastEnd(p domain.Plan) time.Time {
	var t time.Time
	for _, a := range p.Activities {
		if a.End.After(t) {
			t = a.End
		}
	}
	return t
}

func attentionCodes(v usecase.ExecutionView) []string {
	var out []string
	for _, a := range v.Report.Attention {
		out = append(out, a.Code)
	}
	return out
}

func TestNominalExecutionClosesTheLoop(t *testing.T) {
	e := newEnv(t, 0, 0)
	v := registeredPlan(t, e)
	ctx := context.Background()

	ex, err := e.pl.Execution(ctx, v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	for id, s := range ex.Report.States {
		if s != domain.ActPlanned {
			t.Errorf("before any pass %s = %s, want planned", id, s)
		}
	}

	e.clock = lastEnd(v.Plan).Add(5 * time.Minute)
	ex, _ = e.pl.Execution(ctx, v.Plan.ID)
	for id, s := range ex.Report.States {
		if s != domain.ActCompleted {
			t.Errorf("after the plan %s = %s, want completed", id, s)
		}
	}
	if len(ex.Report.Attention) != 0 {
		t.Errorf("unexpected attention: %v", attentionCodes(ex))
	}
	if len(ex.Batches) == 0 || ex.Batches[0].State != domain.BatchOnBoard {
		t.Errorf("batches = %+v", ex.Batches)
	}
	kinds := map[string]bool{}
	for _, ev := range ex.Events {
		kinds[ev.Kind] = true
	}
	for _, k := range []string{"registered", "uplink_ack", "executed"} {
		if !kinds[k] {
			t.Errorf("missing %s event", k)
		}
	}
}

// A station outage is announced after registration. The registered plan
// turns invalid, so the operator revises proactively, re-books the uplink
// elsewhere, and the acquisition still happens.
func TestProactiveRecoveryFromStationOutage(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	v := registeredPlan(t, e)
	up := byType(v.Plan, domain.ActivityUplink)
	if len(up) == 0 {
		t.Fatal("no uplink in plan")
	}
	u := up[0]

	if _, err := e.pl.AddOutage(ctx, "ops", u.StationID, u.Start.Add(-30*time.Minute), u.End.Add(30*time.Minute), "antenna drive failure"); err != nil {
		t.Fatal(err)
	}
	ex, _ := e.pl.Execution(ctx, v.Plan.ID)
	if !slices.Contains(attentionCodes(ex), "plan_invalidated") {
		t.Fatalf("attention = %v", attentionCodes(ex))
	}

	rev, err := e.pl.Revise(ctx, "carol", v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Report.Count(domain.SeverityError) == 0 {
		t.Fatal("revision should inherit the outage error")
	}
	rev, err = e.pl.DeleteActivity(ctx, "carol", rev.Plan.ID, rev.Plan.Version, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	props, _ := e.pl.ProposeContacts(ctx, rev.Plan.ID)
	rev = acceptAll(t, e.pl, "carol", rev, props)
	if n := rev.Report.Count(domain.SeverityError); n != 0 {
		t.Fatalf("revision still invalid: %+v", rev.Report.Issues)
	}
	for _, a := range byType(rev.Plan, domain.ActivityUplink) {
		if a.StationID == u.StationID && a.Overlaps(u, 30*time.Minute) {
			t.Fatalf("automation re-booked the station that is down: %+v", a)
		}
	}
	if rev, err = e.pl.Approve(ctx, "dave", rev.Plan.ID, rev.Plan.Version); err != nil {
		t.Fatal(err)
	}
	if rev, err = e.pl.Register(ctx, "dave", rev.Plan.ID, rev.Plan.Version); err != nil {
		t.Fatal(err)
	}

	e.clock = lastEnd(rev.Plan).Add(5 * time.Minute)
	ex, _ = e.pl.Execution(ctx, rev.Plan.ID)
	img := byType(rev.Plan, domain.ActivityImaging)[0]
	if s := ex.Report.States[img.ID]; s != domain.ActCompleted {
		t.Fatalf("acquisition after recovery = %s; attention %v", s, attentionCodes(ex))
	}
	parent, _ := e.pl.Execution(ctx, v.Plan.ID)
	if parent.Plan.Status != domain.PlanSuperseded || parent.Report.States[u.ID] != domain.ActCancelled {
		t.Errorf("parent: status %s, old uplink %s", parent.Plan.Status, parent.Report.States[u.ID])
	}
}

func TestPayloadFailureIsReportedAndDroppedFromRevision(t *testing.T) {
	e := newEnv(t, 0, 1)
	ctx := context.Background()
	v := registeredPlan(t, e)
	img := byType(v.Plan, domain.ActivityImaging)[0]

	e.clock = img.End.Add(time.Minute)
	ex, _ := e.pl.Execution(ctx, v.Plan.ID)
	if ex.Report.States[img.ID] != domain.ActFailed || !slices.Contains(attentionCodes(ex), "imaging_failed") {
		t.Fatalf("state %s, attention %v", ex.Report.States[img.ID], attentionCodes(ex))
	}
	for _, a := range ex.Report.Attention {
		if a.Code == "imaging_failed" && a.Action != "revise" {
			t.Errorf("failed acquisition should suggest a revision")
		}
	}

	rev, err := e.pl.Revise(ctx, "carol", v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := (&rev.Plan).Activity(img.ID); ok {
		t.Error("the failed acquisition did not happen and must not be carried into the revision")
	}
	for _, a := range rev.Plan.Activities {
		if a.End.Before(e.clock) && !a.Locked {
			t.Errorf("past activity %s should be locked", a.ID)
		}
	}
	locked := slices.IndexFunc(rev.Plan.Activities, func(a domain.Activity) bool { return a.Locked })
	if locked >= 0 {
		la := rev.Plan.Activities[locked]
		if _, err := e.pl.MoveActivity(ctx, "carol", rev.Plan.ID, rev.Plan.Version, la.ID, la.Start.Add(time.Minute), la.End.Add(time.Minute)); !errors.Is(err, domain.ErrInvalidState) {
			t.Errorf("moving a locked activity: %v", err)
		}
	}
}

func TestOrbitUpdateInvalidatesRegisteredPlan(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	v := registeredPlan(t, e)
	img := byType(v.Plan, domain.ActivityImaging)[0]

	if _, err := e.pl.ApplyOrbitUpdate(ctx, "fdyn", img.SatelliteID, 240); err != nil {
		t.Fatal(err)
	}
	view, _ := e.pl.GetPlan(ctx, v.Plan.ID)
	if view.Report.Count(domain.SeverityError) == 0 {
		t.Fatal("a 4-minute along-track shift must break the acquisition geometry")
	}
	ex, _ := e.pl.Execution(ctx, v.Plan.ID)
	if !slices.Contains(attentionCodes(ex), "plan_invalidated") {
		t.Errorf("attention = %v", attentionCodes(ex))
	}
	if _, err := e.pl.ApplyOrbitUpdate(ctx, "fdyn", img.SatelliteID, 0); !usecase.IsValidation(err) {
		t.Errorf("zero shift: %v", err)
	}
}

func TestOutageValidation(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	if _, err := e.pl.AddOutage(ctx, "ops", "tky", now.Add(-time.Hour), now.Add(time.Hour), "x"); !usecase.IsValidation(err) {
		t.Errorf("past outage: %v", err)
	}
	if _, err := e.pl.AddOutage(ctx, "ops", "mars", now, now.Add(time.Hour), "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown station: %v", err)
	}
	o, err := e.pl.AddOutage(ctx, "ops", "tky", now, now.Add(time.Hour), "")
	if err != nil || o.Reason != "unspecified" {
		t.Fatalf("add: %+v %v", o, err)
	}
	if err := e.pl.RemoveOutage(ctx, "ops", o.ID); err != nil {
		t.Error(err)
	}
	if _, err := e.pl.Execution(ctx, "PLN-9"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown plan: %v", err)
	}
}

// Activities whose commands are already on board stay committed in a
// revision: they must not need a second uplink.
func TestRevisionKeepsOnBoardWorkCommitted(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	v := registeredPlan(t, e)
	up := byType(v.Plan, domain.ActivityUplink)
	e.clock = up[0].End.Add(time.Minute) // first batch acknowledged

	ex, _ := e.pl.Execution(ctx, v.Plan.ID)
	var onBoard []string
	for id, s := range ex.Report.States {
		if s == domain.ActOnBoard {
			onBoard = append(onBoard, id)
		}
	}
	if len(onBoard) == 0 {
		t.Fatal("expected activities on board after the first uplink")
	}
	rev, err := e.pl.Revise(ctx, "carol", v.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range onBoard {
		a, ok := (&rev.Plan).Activity(id)
		if !ok || !a.Locked {
			t.Errorf("on-board activity %s should be locked in the revision", id)
		}
	}
	for _, is := range rev.Report.Issues {
		if is.Code == "no_uplink" && slices.ContainsFunc(is.ActivityIDs, func(id string) bool { return slices.Contains(onBoard, id) }) {
			t.Errorf("on-board activity flagged for re-uplink: %s", is.Message)
		}
	}
}

// Regression: a second plan overlapping a registered one must not be able
// to command the same satellite or book the same antenna.
func TestOverlappingPlanCannotDoubleBook(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	reg := registeredPlan(t, e)
	dl := byType(reg.Plan, domain.ActivityDownlink)[0]

	v, _ := e.pl.CreatePlan(ctx, "carol", "Urgent tasking", now.Add(30*time.Minute), 24*time.Hour)
	v, err := e.pl.AddActivities(ctx, "carol", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{{
		Type: domain.ActivityDownlink, SatelliteID: dl.SatelliteID, StationID: dl.StationID, Start: dl.Start, End: dl.End,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if c := codes(v); c["error:conflicts_with_registered_plan"] != 1 {
		t.Fatalf("issues = %v", c)
	}
	var blocked *domain.ApprovalBlockedError
	if _, err := e.pl.Approve(ctx, "bob", v.Plan.ID, v.Plan.Version); !errors.As(err, &blocked) {
		t.Fatalf("approve: %v", err)
	}
	// Automation must route around the other plan's commitments.
	v, _ = e.pl.DeleteActivity(ctx, "carol", v.Plan.ID, v.Plan.Version, v.Plan.Activities[0].ID)
	opps, _ := e.pl.Opportunities(ctx, "ORD-108", now.Add(2*time.Hour), 10*time.Hour)
	v, _ = e.pl.AddActivities(ctx, "carol", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{{
		Type: domain.ActivityImaging, SatelliteID: opps[0].SatelliteID, TargetID: "ORD-108", Start: opps[0].SuggestedStart, End: opps[0].SuggestedEnd,
	}})
	props, _ := e.pl.ProposeContacts(ctx, v.Plan.ID)
	v = acceptAll(t, e.pl, "carol", v, props)
	for _, is := range v.Report.Issues {
		if is.Code == "conflicts_with_registered_plan" || is.Code == "antenna_booked" {
			t.Errorf("automation created a cross-plan conflict: %s", is.Message)
		}
	}
}

// Regression: registering after the first uplink pass must fail with a clear
// reason, not an internal error.
func TestLateRegistrationIsRefusedClearly(t *testing.T) {
	e := newEnv(t, 0, 0)
	ctx := context.Background()
	v, _ := e.pl.CreatePlan(ctx, "alice", "Late", now.Add(30*time.Minute), 24*time.Hour)
	opps, _ := e.pl.Opportunities(ctx, "ORD-101", now.Add(4*time.Hour), 10*time.Hour)
	v, _ = e.pl.AddActivities(ctx, "alice", v.Plan.ID, v.Plan.Version, []usecase.NewActivity{{
		Type: domain.ActivityImaging, SatelliteID: opps[0].SatelliteID, TargetID: "ORD-101", Start: opps[0].SuggestedStart, End: opps[0].SuggestedEnd,
	}})
	props, _ := e.pl.ProposeContacts(ctx, v.Plan.ID)
	v = acceptAll(t, e.pl, "alice", v, props)
	v, err := e.pl.Approve(ctx, "bob", v.Plan.ID, v.Plan.Version)
	if err != nil {
		t.Fatal(err)
	}
	by := v.Plan.RegisterBy()
	if by.IsZero() {
		t.Fatal("approved plan has no registration deadline")
	}
	e.clock = by.Add(time.Second)
	if _, err := e.pl.Register(ctx, "bob", v.Plan.ID, v.Plan.Version); !errors.Is(err, domain.ErrRegistrationWindowClosed) {
		t.Fatalf("late register: %v", err)
	}
}
