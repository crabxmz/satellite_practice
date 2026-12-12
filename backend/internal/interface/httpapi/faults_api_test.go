package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/controlsystem"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/propagator"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

func newAuthServer(t *testing.T) *httptest.Server {
	t.Helper()
	cur := now
	clock := func() time.Time { return cur }
	svc := usecase.NewService(repository.NewDemo(), repository.NewDemoStations(), propagator.SGP4{}, usecase.WithClock(clock))
	faults := repository.NewFaults()
	scs := controlsystem.NewSimulated(controlsystem.Config{Now: clock, Faults: faults})
	planner := usecase.NewPlanner(svc, repository.NewDemoTargets(), repository.NewPlans(), scs, faults, domain.DefaultLimits())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auth := NewAuth(map[string]string{"alice": "a-pass", "bob": "b-pass"}, clock)
	srv := httptest.NewServer(NewRouter(svc, planner, log, Config{Now: clock, Auth: auth, Ready: func() bool { return true }}))
	t.Cleanup(srv.Close)
	return srv
}

// do sends a request with an optional bearer token and extra headers.
func do(t *testing.T, srv *httptest.Server, method, path, token string, body any, headers map[string]string, wantStatus int, out any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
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
			t.Fatalf("decode: %v (%s)", err, raw)
		}
	}
}

func login(t *testing.T, srv *httptest.Server, user, pass string) string {
	t.Helper()
	var s struct{ Token string }
	do(t, srv, "POST", "/api/v1/session", "", map[string]string{"username": user, "password": pass}, nil, 201, &s)
	return s.Token
}

func TestAuthenticationProtectsFourEyes(t *testing.T) {
	srv := newAuthServer(t)
	// Anonymous and forged-header changes are refused.
	do(t, srv, "POST", "/api/v1/plans", "", map[string]any{"durationHours": 24}, nil, 401, nil)
	do(t, srv, "POST", "/api/v1/plans", "", map[string]any{"durationHours": 24}, map[string]string{"X-Operator": "bob"}, 401, nil)
	do(t, srv, "POST", "/api/v1/session", "", map[string]string{"username": "bob", "password": "wrong"}, nil, 401, nil)

	alice := login(t, srv, "alice", "a-pass")
	var plan planViewDTO
	// The header cannot override the token's identity.
	do(t, srv, "POST", "/api/v1/plans", alice, map[string]any{"start": now.Add(time.Hour), "durationHours": 24}, map[string]string{"X-Operator": "bob"}, 201, &plan)
	if plan.CreatedBy != "alice" {
		t.Fatalf("plan created by %q, want alice", plan.CreatedBy)
	}
	var opps []opportunityDTO
	do(t, srv, "GET", "/api/v1/opportunities?target=ORD-104&start="+now.Add(4*time.Hour).Format(time.RFC3339)+"&duration=10h", "", nil, nil, 200, &opps)
	o := opps[0]
	do(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/activities", alice, map[string]any{"version": plan.Version,
		"activities": []map[string]any{{"type": "imaging", "satelliteId": o.SatelliteID, "targetId": "ORD-104", "start": o.SuggestedStart, "end": o.SuggestedEnd}}}, nil, 200, &plan)
	var props []proposalDTO
	do(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/proposals/contacts", alice, nil, nil, 200, &props)
	acts := make([]activityDTO, len(props))
	for i, p := range props {
		acts[i] = p.Activity
	}
	do(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/activities", alice, map[string]any{"version": plan.Version, "activities": acts}, nil, 200, &plan)

	// Alice cannot approve her own plan by claiming to be bob.
	do(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/approve", alice, map[string]any{"version": plan.Version}, map[string]string{"X-Operator": "bob"}, 403, nil)
	bob := login(t, srv, "bob", "b-pass")
	do(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/approve", bob, map[string]any{"version": plan.Version}, nil, 200, &plan)
	if plan.ApprovedBy != "bob" {
		t.Errorf("approved by %q", plan.ApprovedBy)
	}

	// Control system outage: registration is accepted into the outbox (202).
	do(t, srv, "POST", "/api/v1/faults", bob, map[string]any{"kind": "control_system_outage", "durationMinutes": 30, "reason": "failover"}, nil, 201, nil)
	do(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/register", bob, map[string]any{"version": plan.Version}, nil, 202, &plan)
	if plan.Pending == nil || plan.Pending.Attempts != 1 || plan.Status != "approved" {
		t.Fatalf("queued plan: status %s pending %+v", plan.Status, plan.Pending)
	}

	var sess map[string]any
	do(t, srv, "GET", "/api/v1/session", bob, nil, nil, 200, &sess)
	if sess["operator"] != "bob" {
		t.Errorf("session = %v", sess)
	}
	do(t, srv, "DELETE", "/api/v1/session", bob, nil, nil, 200, nil)
	do(t, srv, "POST", "/api/v1/faults", bob, map[string]any{"kind": "payload_fault", "satelliteId": 99001}, nil, 401, nil)
}

func TestFaultAPI(t *testing.T) {
	srv := newAuthServer(t)
	ops := login(t, srv, "alice", "a-pass")

	var catalog []faultSpecDTO
	do(t, srv, "GET", "/api/v1/faults/catalog", "", nil, nil, 200, &catalog)
	if len(catalog) != 10 || catalog[0].Kind != "station_outage" || len(catalog[0].Runbook) == 0 {
		t.Fatalf("catalog = %+v", catalog)
	}

	var f faultDTO
	do(t, srv, "POST", "/api/v1/faults", ops, map[string]any{"kind": "safe_mode", "satelliteId": 99001, "reason": "battery undervoltage"}, nil, 201, &f)
	if f.Status != "active" || f.ID == "" || f.End != nil {
		t.Fatalf("fault = %+v", f)
	}
	do(t, srv, "POST", "/api/v1/faults", ops, map[string]any{"kind": "clock_drift", "satelliteId": 99001, "magnitude": 500}, nil, 400, nil)
	do(t, srv, "POST", "/api/v1/faults", ops, map[string]any{"kind": "nope"}, nil, 400, nil)

	var sc []spacecraftDTO
	do(t, srv, "GET", "/api/v1/spacecraft", "", nil, nil, 200, &sc)
	if len(sc) != 4 || sc[0].Mode != "SAFE" {
		t.Fatalf("spacecraft = %+v", sc)
	}

	do(t, srv, "POST", "/api/v1/faults/"+f.ID+"/resolve", ops, nil, nil, 200, &f)
	if f.Status != "resolved" || f.ResolvedBy != "alice" {
		t.Fatalf("resolved = %+v", f)
	}
	var e errorDTO
	do(t, srv, "POST", "/api/v1/faults/"+f.ID+"/resolve", ops, nil, nil, 409, &e)
	var list []faultDTO
	do(t, srv, "GET", "/api/v1/faults", "", nil, nil, 200, &list)
	if len(list) != 1 {
		t.Errorf("faults = %+v", list)
	}
	var alerts []alertDTO
	do(t, srv, "GET", "/api/v1/alerts", "", nil, nil, 200, &alerts)
	do(t, srv, "POST", "/api/v1/alerts/999/ack", ops, nil, nil, 404, nil)

	var ready map[string]string
	do(t, srv, "GET", "/api/v1/readyz", "", nil, nil, 200, &ready)
	if !strings.Contains(ready["status"], "ready") {
		t.Errorf("readyz = %v", ready)
	}
}
