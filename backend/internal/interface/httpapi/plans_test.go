package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/controlsystem"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/propagator"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

func newPlanServer(t *testing.T) *httptest.Server {
	srv, _ := newPlanServerClock(t)
	return srv
}

// newPlanServerClock also returns a pointer to the server's clock so tests
// can move time forward and watch execution.
func newPlanServerClock(t *testing.T) (*httptest.Server, *time.Time) {
	t.Helper()
	cur := now
	clock := func() time.Time { return cur }
	svc := usecase.NewService(repository.NewDemo(), repository.NewDemoStations(), propagator.SGP4{}, usecase.WithClock(clock))
	outages := repository.NewOutages()
	scs := controlsystem.NewSimulated(controlsystem.Config{Now: clock, Outages: outages})
	planner := usecase.NewPlanner(svc, repository.NewDemoTargets(), repository.NewPlans(), scs, outages, domain.DefaultLimits())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(NewRouter(svc, planner, log, Config{Now: clock, ClockSpeed: 60}))
	t.Cleanup(srv.Close)
	return srv, &cur
}

// call sends a JSON request as an operator and decodes the response.
func call(t *testing.T, srv *httptest.Server, method, path, operator string, body any, wantStatus int, out any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if operator != "" {
		req.Header.Set("X-Operator", operator)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("%s %s: status %d, want %d; body %s", method, path, resp.StatusCode, wantStatus, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s: %v (%s)", path, err, raw)
		}
	}
}

func TestPlanningAPIWorkflow(t *testing.T) {
	srv := newPlanServer(t)
	var plan planViewDTO

	// Creating needs an operator identity.
	call(t, srv, "POST", "/api/v1/plans", "", map[string]any{"durationHours": 24}, 400, nil)
	call(t, srv, "POST", "/api/v1/plans", "alice", map[string]any{"name": "Test", "start": now.Add(30 * time.Minute), "durationHours": 24}, 201, &plan)
	if plan.Status != "draft" || plan.Version != 1 || len(plan.Contacts) == 0 {
		t.Fatalf("new plan: %+v", plan.planSummaryDTO)
	}
	base := "/api/v1/plans/" + plan.ID

	var opps []opportunityDTO
	call(t, srv, "GET", "/api/v1/opportunities?target=ORD-104&start="+plan.Start.Format(time.RFC3339)+"&duration=12h", "", nil, 200, &opps)
	if len(opps) == 0 {
		t.Fatal("no opportunities")
	}
	o := opps[0]
	call(t, srv, "POST", base+"/activities", "alice", map[string]any{
		"version":    plan.Version,
		"activities": []map[string]any{{"type": "imaging", "satelliteId": o.SatelliteID, "targetId": "ORD-104", "start": o.SuggestedStart, "end": o.SuggestedEnd}},
	}, 200, &plan)
	if plan.Validation.Errors != 1 || plan.Validation.Issues[0].Code != "no_uplink" || plan.Validation.Warnings == 0 {
		t.Fatalf("after imaging: %+v", plan.Validation.Issues)
	}

	// Stale version → 409 so the UI knows to reload.
	var e errorDTO
	call(t, srv, "PATCH", base+"/activities/"+plan.Activities[0].ID, "alice",
		map[string]any{"version": plan.Version - 1, "start": o.SuggestedStart, "end": o.SuggestedEnd}, 409, &e)
	if e.Error.Code != "version_conflict" {
		t.Errorf("code %s", e.Error.Code)
	}

	var props []proposalDTO
	call(t, srv, "POST", base+"/proposals/contacts", "alice", nil, 200, &props)
	if len(props) == 0 || props[0].Reason == "" {
		t.Fatalf("proposals: %+v", props)
	}
	acts := make([]activityDTO, len(props))
	for i, p := range props {
		acts[i] = p.Activity
	}
	call(t, srv, "POST", base+"/activities", "alice", map[string]any{"version": plan.Version, "activities": acts}, 200, &plan)
	if plan.Validation.Errors+plan.Validation.Warnings != 0 {
		t.Fatalf("plan not clean: %+v", plan.Validation.Issues)
	}

	var cmds commandsDTO
	call(t, srv, "GET", base+"/commands", "", nil, 200, &cmds)
	if !cmds.Preview || len(cmds.Commands) == 0 || len(cmds.Checksum) != 64 {
		t.Fatalf("preview commands: %d preview=%v", len(cmds.Commands), cmds.Preview)
	}

	call(t, srv, "POST", base+"/approve", "alice", map[string]any{"version": plan.Version}, 403, &e)
	if e.Error.Code != "four_eyes" {
		t.Errorf("code %s", e.Error.Code)
	}
	call(t, srv, "POST", base+"/approve", "bob", map[string]any{"version": plan.Version}, 200, &plan)
	if plan.Status != "approved" || plan.ApprovedBy != "bob" || plan.Checksum != cmds.Checksum {
		t.Fatalf("approved: %+v", plan.planSummaryDTO)
	}

	call(t, srv, "DELETE", fmt.Sprintf("%s/activities/%s?version=%d", base, plan.Activities[0].ID, plan.Version), "alice", nil, 409, &e)
	if e.Error.Code != "invalid_state" {
		t.Errorf("code %s", e.Error.Code)
	}

	call(t, srv, "POST", base+"/register", "bob", map[string]any{"version": plan.Version}, 200, &plan)
	if plan.Status != "registered" || plan.RegistrationID == "" {
		t.Fatalf("registered: %+v", plan.planSummaryDTO)
	}

	var rev planViewDTO
	call(t, srv, "POST", base+"/revisions", "carol", nil, 201, &rev)
	if rev.ParentID != plan.ID || rev.Revision != 2 || len(rev.Activities) != len(plan.Activities) {
		t.Fatalf("revision: %+v", rev.planSummaryDTO)
	}
	call(t, srv, "DELETE", fmt.Sprintf("/api/v1/plans/%s/activities/%s?version=%d", rev.ID, rev.Activities[0].ID, rev.Version), "carol", nil, 200, &rev)
	var d diffDTO
	call(t, srv, "GET", "/api/v1/plans/"+rev.ID+"/diff", "", nil, 200, &d)
	if d.ParentID != plan.ID || len(d.Changes) != 1 || d.Changes[0].Kind != "removed" {
		t.Fatalf("diff: %+v", d)
	}

	var list []planSummaryDTO
	call(t, srv, "GET", "/api/v1/plans", "", nil, 200, &list)
	if len(list) != 2 {
		t.Errorf("list has %d plans", len(list))
	}
	if len(rev.Audit) < 2 {
		t.Errorf("audit: %+v", rev.Audit)
	}
}

func TestApprovalBlockedReturnsIssues(t *testing.T) {
	srv := newPlanServer(t)
	var plan planViewDTO
	call(t, srv, "POST", "/api/v1/plans", "alice", map[string]any{"start": now.Add(time.Hour), "durationHours": 12}, 201, &plan)
	call(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/activities", "alice", map[string]any{
		"version": plan.Version,
		"activities": []map[string]any{{"type": "downlink", "satelliteId": 99001, "stationId": "hbk",
			"start": now.Add(2 * time.Hour), "end": now.Add(2*time.Hour + 5*time.Minute)}},
	}, 200, &plan)

	var blocked approvalBlockedDTO
	call(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/approve", "bob", map[string]any{"version": plan.Version}, 422, &blocked)
	if blocked.Error.Code != "approval_blocked" || len(blocked.Issues) == 0 || blocked.Issues[0].ActivityIDs[0] != plan.Activities[0].ID {
		t.Fatalf("blocked: %+v", blocked)
	}
}

func TestPlanningInputErrors(t *testing.T) {
	srv := newPlanServer(t)
	call(t, srv, "GET", "/api/v1/plans/PLN-9999", "", nil, 404, nil)
	call(t, srv, "GET", "/api/v1/opportunities", "", nil, 400, nil)
	call(t, srv, "GET", "/api/v1/opportunities?target=ORD-999", "", nil, 404, nil)
	call(t, srv, "POST", "/api/v1/plans", "alice", map[string]any{"bogus": 1}, 400, nil)

	var targets []targetDTO
	call(t, srv, "GET", "/api/v1/targets", "", nil, 200, &targets)
	var lim limitsDTO
	call(t, srv, "GET", "/api/v1/limits", "", nil, 200, &lim)
	if len(targets) == 0 || lim.StorageCapacityMB == 0 {
		t.Errorf("targets %d, limits %+v", len(targets), lim)
	}
}

func TestExecutionAPI(t *testing.T) {
	srv, clock := newPlanServerClock(t)
	var plan planViewDTO
	call(t, srv, "POST", "/api/v1/plans", "alice", map[string]any{"start": now.Add(30 * time.Minute), "durationHours": 24}, 201, &plan)
	base := "/api/v1/plans/" + plan.ID

	var opps []opportunityDTO
	call(t, srv, "GET", "/api/v1/opportunities?target=ORD-101&start="+now.Add(3*time.Hour).Format(time.RFC3339)+"&duration=12h", "", nil, 200, &opps)
	o := opps[0]
	call(t, srv, "POST", base+"/activities", "alice", map[string]any{"version": plan.Version,
		"activities": []map[string]any{{"type": "imaging", "satelliteId": o.SatelliteID, "targetId": "ORD-101", "start": o.SuggestedStart, "end": o.SuggestedEnd}}}, 200, &plan)
	var props []proposalDTO
	call(t, srv, "POST", base+"/proposals/contacts", "alice", nil, 200, &props)
	acts := make([]activityDTO, len(props))
	hasUplink := false
	for i, p := range props {
		acts[i] = p.Activity
		hasUplink = hasUplink || p.Activity.Type == "uplink"
	}
	if !hasUplink {
		t.Fatalf("automation proposed no uplink: %+v", props)
	}
	call(t, srv, "POST", base+"/activities", "alice", map[string]any{"version": plan.Version, "activities": acts}, 200, &plan)

	var e errorDTO
	call(t, srv, "GET", base+"/execution", "", nil, 409, &e) // not registered yet

	call(t, srv, "POST", base+"/approve", "bob", map[string]any{"version": plan.Version}, 200, &plan)
	var cmds commandsDTO
	call(t, srv, "GET", base+"/commands", "", nil, 200, &cmds)
	for _, c := range cmds.Commands {
		if c.UplinkID == "" {
			t.Fatalf("command %d has no uplink", c.Seq)
		}
	}
	call(t, srv, "POST", base+"/register", "bob", map[string]any{"version": plan.Version}, 200, &plan)

	var ex executionDTO
	call(t, srv, "GET", base+"/execution", "", nil, 200, &ex)
	if ex.Summary["planned"] != len(plan.Activities) || len(ex.Batches) == 0 || len(ex.Events) == 0 {
		t.Fatalf("initial execution: %+v", ex.Summary)
	}

	// Take the station of the first downlink down, then run the plan.
	var dl activityDTO
	for _, a := range plan.Activities {
		if a.Type == "downlink" {
			dl = a
			break
		}
	}
	var out outageDTO
	call(t, srv, "POST", "/api/v1/outages", "ops", map[string]any{"stationId": dl.StationID, "from": dl.Start.Add(-time.Minute), "to": dl.End.Add(time.Minute), "reason": "storm"}, 201, &out)
	var outs []outageDTO
	call(t, srv, "GET", "/api/v1/outages", "", nil, 200, &outs)
	if len(outs) != 1 || outs[0].Reason != "storm" {
		t.Fatalf("outages = %+v", outs)
	}

	var last time.Time
	for _, a := range plan.Activities {
		if a.End.After(last) {
			last = a.End
		}
	}
	*clock = last.Add(5 * time.Minute)
	call(t, srv, "GET", base+"/execution", "", nil, 200, &ex)
	if ex.States[dl.ID] != "failed" {
		t.Fatalf("downlink during outage = %s", ex.States[dl.ID])
	}
	found := false
	for _, a := range ex.Attention {
		found = found || (a.Code == "downlink_failed" && a.Action == "revise")
	}
	if !found {
		t.Errorf("attention = %+v", ex.Attention)
	}

	var cl map[string]any
	call(t, srv, "GET", "/api/v1/clock", "", nil, 200, &cl)
	if cl["speed"].(float64) != 60 {
		t.Errorf("clock = %v", cl)
	}
	call(t, srv, "DELETE", "/api/v1/outages/"+out.ID, "ops", nil, 200, nil)
	call(t, srv, "POST", fmt.Sprintf("/api/v1/satellites/%d/orbit-update", o.SatelliteID), "fdyn", map[string]any{"alongTrackShiftSec": 30}, 200, nil)
	call(t, srv, "POST", "/api/v1/satellites/99001/orbit-update", "fdyn", map[string]any{"alongTrackShiftSec": 9999}, 400, nil)
}
