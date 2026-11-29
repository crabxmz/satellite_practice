package usecase

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

// --- fakes -----------------------------------------------------------------

type fakeSats struct{ sats []domain.Satellite }

func (f fakeSats) List(context.Context) ([]domain.Satellite, error) { return f.sats, nil }
func (f fakeSats) Get(_ context.Context, id int) (domain.Satellite, error) {
	for _, s := range f.sats {
		if s.NoradID == id {
			return s, nil
		}
	}
	return domain.Satellite{}, domain.ErrNotFound
}

type fakeStations struct{ st []domain.GroundStation }

func (f fakeStations) List(context.Context) ([]domain.GroundStation, error) { return f.st, nil }
func (f fakeStations) Get(_ context.Context, id string) (domain.GroundStation, error) {
	for _, s := range f.st {
		if s.ID == id {
			return s, nil
		}
	}
	return domain.GroundStation{}, domain.ErrNotFound
}

// sineOrbit is an analytic stand-in for SGP4. Elevation over every station
// is amp*sin(2π·t/period), so the expected passes can be computed exactly.
// Longitude moves linearly so ground tracks can be checked.
type sineOrbit struct {
	epoch  time.Time
	period time.Duration
	amp    float64
	phase  time.Duration // per-satellite offset
}

func (o sineOrbit) x(t time.Time) float64 {
	return 2 * math.Pi * float64(t.Sub(o.epoch)+o.phase) / float64(o.period)
}

func (o sineOrbit) StateAt(t time.Time) (domain.State, error) {
	return domain.State{Time: t, Position: domain.Geodetic{LonDeg: t.Sub(o.epoch).Seconds() / 10, AltKm: 550}}, nil
}

func (o sineOrbit) LookAnglesAt(t time.Time, _ domain.GroundStation) (domain.LookAngles, error) {
	return domain.LookAngles{ElevationDeg: o.amp * math.Sin(o.x(t))}, nil
}

type fakeProp struct {
	epoch   time.Time
	failFor int
}

func (p fakeProp) Prepare(sat domain.Satellite) (Orbit, error) {
	if sat.NoradID == p.failFor {
		return nil, domain.ErrPropagation
	}
	return sineOrbit{epoch: p.epoch, period: 10 * time.Minute, amp: 50, phase: time.Duration(sat.NoradID%10) * time.Minute}, nil
}

var t0 = time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

func newTestService(sats ...domain.Satellite) *Service {
	if len(sats) == 0 {
		sats = []domain.Satellite{{NoradID: 10, Name: "A", Epoch: t0.Add(-6 * time.Hour)}}
	}
	stations := fakeStations{st: []domain.GroundStation{
		{ID: "gs1", Name: "One", MinElevationDeg: 10},
		{ID: "gs2", Name: "Two", MinElevationDeg: 10},
	}}
	return NewService(fakeSats{sats: sats}, stations, fakeProp{epoch: t0},
		WithClock(func() time.Time { return t0 }), WithWorkers(4))
}

// --- tests -----------------------------------------------------------------

func TestPredictPassesMatchesAnalyticSolution(t *testing.T) {
	svc := newTestService()
	passes, err := svc.PredictPasses(context.Background(), PassRequest{Start: t0, Duration: 30 * time.Minute, StationID: "gs1"})
	if err != nil {
		t.Fatal(err)
	}
	// 50·sin(x) > 10 ⇔ sin(x) > 0.2. Over a 600 s period that is
	// t ∈ (19.24 s, 280.76 s) + k·600 s → 3 passes in 30 minutes.
	if len(passes) != 3 {
		t.Fatalf("got %d passes, want 3: %+v", len(passes), passes)
	}
	aosOffset := time.Duration(math.Asin(0.2) / (2 * math.Pi) * float64(10*time.Minute))
	for k, p := range passes {
		base := t0.Add(time.Duration(k) * 10 * time.Minute)
		assertNear(t, "AOS", p.AOS, base.Add(aosOffset), 2*time.Second)
		assertNear(t, "LOS", p.LOS, base.Add(5*time.Minute-aosOffset), 2*time.Second)
		assertNear(t, "TCA", p.TCA, base.Add(150*time.Second), 2*time.Second)
		if math.Abs(p.MaxElevationDeg-50) > 0.1 {
			t.Errorf("pass %d max elevation = %.2f, want 50", k, p.MaxElevationDeg)
		}
		if p.StationID != "gs1" || p.SatelliteName != "A" {
			t.Errorf("pass %d metadata = %+v", k, p)
		}
	}
}

func TestPredictPassesClipsAtWindowEdges(t *testing.T) {
	svc := newTestService()
	// Start in the middle of a pass and end in the middle of the next one.
	start := t0.Add(2 * time.Minute)
	passes, err := svc.PredictPasses(context.Background(), PassRequest{Start: start, Duration: 10 * time.Minute, StationID: "gs1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(passes) != 2 {
		t.Fatalf("got %d passes, want 2", len(passes))
	}
	if !passes[0].AOS.Equal(start) {
		t.Errorf("first pass AOS = %v, want clipped to %v", passes[0].AOS, start)
	}
	if !passes[1].LOS.Equal(start.Add(10 * time.Minute)) {
		t.Errorf("last pass LOS = %v, want clipped to window end", passes[1].LOS)
	}
}

func TestPredictPassesAllPairsSortedAndConcurrent(t *testing.T) {
	sats := []domain.Satellite{{NoradID: 11, Name: "B"}, {NoradID: 13, Name: "C"}, {NoradID: 17, Name: "D"}}
	svc := newTestService(sats...)
	passes, err := svc.PredictPasses(context.Background(), PassRequest{Start: t0, Duration: 2 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, p := range passes {
		seen[p.SatelliteName+"/"+p.StationID] = true
		if i > 0 && p.AOS.Before(passes[i-1].AOS) {
			t.Fatalf("passes not sorted at %d", i)
		}
	}
	if len(seen) != 6 {
		t.Errorf("expected passes for all 6 satellite/station pairs, got %v", seen)
	}
}

func TestPredictPassesValidation(t *testing.T) {
	svc := newTestService()
	for _, d := range []time.Duration{0, -time.Hour, MaxPassWindow + time.Hour} {
		if _, err := svc.PredictPasses(context.Background(), PassRequest{Duration: d}); !IsValidation(err) {
			t.Errorf("duration %v: err = %v, want validation error", d, err)
		}
	}
	if _, err := svc.PredictPasses(context.Background(), PassRequest{Duration: time.Hour, StationID: "nope"}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown station: err = %v", err)
	}
}

func TestPredictPassesHonoursCancellation(t *testing.T) {
	svc := newTestService()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.PredictPasses(ctx, PassRequest{Duration: 24 * time.Hour}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestGroundTrack(t *testing.T) {
	svc := newTestService()
	track, err := svc.GroundTrack(context.Background(), TrackRequest{NoradID: 10, Start: t0, Duration: 10 * time.Minute, Step: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if len(track) != 11 {
		t.Fatalf("got %d points, want 11", len(track))
	}
	if !track[10].Time.Equal(t0.Add(10 * time.Minute)) {
		t.Errorf("last point at %v", track[10].Time)
	}

	bad := []TrackRequest{
		{NoradID: 10, Duration: 0, Step: time.Minute},
		{NoradID: 10, Duration: 25 * time.Hour, Step: time.Minute},
		{NoradID: 10, Duration: time.Hour, Step: time.Second},
	}
	for _, r := range bad {
		if _, err := svc.GroundTrack(context.Background(), r); !IsValidation(err) {
			t.Errorf("%+v: err = %v, want validation error", r, err)
		}
	}
	if _, err := svc.GroundTrack(context.Background(), TrackRequest{NoradID: 999, Duration: time.Hour, Step: time.Minute}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown satellite: err = %v", err)
	}
}

func TestFleetStatusKeepsOrderAndReportsTLEAge(t *testing.T) {
	sats := make([]domain.Satellite, 20)
	for i := range sats {
		sats[i] = domain.Satellite{NoradID: 100 + i, Epoch: t0.Add(-time.Duration(i) * time.Hour)}
	}
	svc := newTestService(sats...)
	status, err := svc.FleetStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range status {
		if s.Satellite.NoradID != 100+i {
			t.Fatalf("order not preserved at %d", i)
		}
		if s.TLEAge != time.Duration(i)*time.Hour {
			t.Errorf("sat %d TLE age = %v", i, s.TLEAge)
		}
	}
}

func TestFleetStatusPropagatesErrors(t *testing.T) {
	svc := NewService(fakeSats{sats: []domain.Satellite{{NoradID: 1}, {NoradID: 2}}},
		fakeStations{}, fakeProp{epoch: t0, failFor: 2}, WithClock(func() time.Time { return t0 }))
	if _, err := svc.FleetStatus(context.Background()); !errors.Is(err, domain.ErrPropagation) {
		t.Errorf("err = %v, want ErrPropagation", err)
	}
}

func assertNear(t *testing.T, what string, got, want time.Time, tol time.Duration) {
	t.Helper()
	if d := got.Sub(want); d > tol || d < -tol {
		t.Errorf("%s = %v, want %v ± %v (off by %v)", what, got.Format(time.TimeOnly), want.Format(time.TimeOnly), tol, d)
	}
}
