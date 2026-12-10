package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/propagator"
	"github.com/crabxmz/stallite_practice/backend/internal/infrastructure/repository"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// newServer wires the real use cases, SGP4 and demo data, so these tests
// cover the whole request path end to end.
func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	clock := func() time.Time { return now }
	svc := usecase.NewService(repository.NewDemo(), repository.NewDemoStations(), propagator.SGP4{}, usecase.WithClock(clock))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(NewRouter(svc, nil, log, Config{Now: clock, AllowedOrigin: "http://localhost:5173"}))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, srv *httptest.Server, path string, wantStatus int, out any) {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("GET %s: status %d, want %d; body: %s", path, resp.StatusCode, wantStatus, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("GET %s: content-type %q", path, ct)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			t.Fatalf("GET %s: decode: %v; body: %s", path, err, body)
		}
	}
}

func TestListSatellites(t *testing.T) {
	srv := newServer(t)
	var sats []satelliteDTO
	get(t, srv, "/api/v1/satellites", http.StatusOK, &sats)
	if len(sats) != 4 {
		t.Fatalf("got %d satellites", len(sats))
	}
	s := sats[0]
	if s.NoradID != 99001 || s.Name != "SAR-DEMO-1" {
		t.Errorf("first satellite = %+v", s)
	}
	if s.Position.AltKm < 500 || s.Position.AltKm > 650 || !s.Position.Time.Equal(now) {
		t.Errorf("unexpected position %+v", s.Position)
	}
	if s.PeriodMinutes < 95 || s.PeriodMinutes > 97 {
		t.Errorf("period %.2f min", s.PeriodMinutes)
	}
}

func TestGroundTrack(t *testing.T) {
	srv := newServer(t)
	var tr trackDTO
	get(t, srv, "/api/v1/satellites/99002/groundtrack?start=2026-11-29T10:00:00Z&duration=1h&step=1m", http.StatusOK, &tr)
	if len(tr.Points) != 61 || tr.StepSeconds != 60 {
		t.Fatalf("got %d points, step %v", len(tr.Points), tr.StepSeconds)
	}
	if !tr.Points[0].Time.Equal(time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("first point at %v", tr.Points[0].Time)
	}
}

func TestPasses(t *testing.T) {
	srv := newServer(t)
	var res passesDTO
	get(t, srv, "/api/v1/passes?duration=24h", http.StatusOK, &res)
	// Four polar-orbiting satellites and five stations, two of them near the
	// poles: expect many contacts per day.
	if len(res.Passes) < 40 {
		t.Fatalf("only %d passes in 24h", len(res.Passes))
	}
	for _, p := range res.Passes {
		if !p.AOS.Before(p.LOS) || p.TCA.Before(p.AOS) || p.TCA.After(p.LOS) {
			t.Fatalf("inconsistent pass %+v", p)
		}
		if p.MaxElevationDeg < 5 || p.MaxElevationDeg > 90 {
			t.Fatalf("max elevation %.2f out of range", p.MaxElevationDeg)
		}
		if p.DurationSeconds > 16*60 {
			t.Fatalf("pass of %.0f s is too long for a 560 km orbit", p.DurationSeconds)
		}
	}

	var one passesDTO
	get(t, srv, "/api/v1/passes?duration=24h&satellite=99001&station=svb", http.StatusOK, &one)
	if len(one.Passes) == 0 {
		t.Fatal("expected Svalbard passes for a polar orbit")
	}
	for _, p := range one.Passes {
		if p.SatelliteID != 99001 || p.StationID != "svb" {
			t.Fatalf("filter not applied: %+v", p)
		}
	}
}

func TestErrors(t *testing.T) {
	srv := newServer(t)
	cases := []struct {
		path   string
		status int
		code   string
	}{
		{"/api/v1/satellites/abc", 400, "bad_request"},
		{"/api/v1/satellites/123", 404, "not_found"},
		{"/api/v1/satellites/99001/groundtrack?duration=48h", 400, "bad_request"},
		{"/api/v1/satellites/99001/groundtrack?step=banana", 400, "bad_request"},
		{"/api/v1/passes?start=yesterday", 400, "bad_request"},
		{"/api/v1/passes?station=mars", 404, "not_found"},
		{"/api/v1/nope", 404, "not_found"},
	}
	for _, c := range cases {
		var e errorDTO
		get(t, srv, c.path, c.status, &e)
		if e.Error.Code != c.code || e.Error.Message == "" {
			t.Errorf("%s: error = %+v", c.path, e)
		}
	}
}

func TestCORSPreflight(t *testing.T) {
	srv := newServer(t)
	req, _ := http.NewRequest(http.MethodOptions, srv.URL+"/api/v1/satellites", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Errorf("preflight: %d %v", resp.StatusCode, resp.Header)
	}
}
