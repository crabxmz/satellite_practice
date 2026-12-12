package repository

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

const issTLE = `ISS (ZARYA)
1 25544U 98067A   08264.51782528 -.00002182  00000-0 -11606-4 0  2927
2 25544  51.6416 247.4627 0006703 130.5360 325.0288 15.72125391563537
`

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestDemoRepository(t *testing.T) {
	r := NewDemo()
	sats, _ := r.List(context.Background())
	if len(sats) != 4 {
		t.Fatalf("demo constellation has %d satellites, want 4", len(sats))
	}
	if _, err := r.Get(context.Background(), 99003); err != nil {
		t.Errorf("Get(99003): %v", err)
	}
	if _, err := r.Get(context.Background(), 1); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Get(1): err = %v, want ErrNotFound", err)
	}
	sats[0].Name = "mutated"
	again, _ := r.List(context.Background())
	if again[0].Name == "mutated" {
		t.Error("List must return a copy")
	}
}

func TestNewStaticRejectsDuplicates(t *testing.T) {
	if _, err := NewStatic(issTLE + issTLE); err == nil {
		t.Error("expected duplicate catalog number error")
	}
}

func TestCelesTrakCachesAndDeduplicatesRequests(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(50 * time.Millisecond) // simulate a slow upstream
		io.WriteString(w, issTLE)
	}))
	defer srv.Close()

	c := NewCelesTrak(srv.URL, time.Hour, nil, quiet)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Get(context.Background(), 25544); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	c.List(context.Background())

	if n := hits.Load(); n != 1 {
		t.Errorf("upstream hit %d times, want 1 (singleflight + cache)", n)
	}
}

func TestCelesTrakFallsBackWhenUpstreamFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	c := NewCelesTrak(srv.URL, time.Hour, NewDemo(), quiet)
	sats, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sats) != 4 {
		t.Errorf("expected fallback demo data, got %d satellites", len(sats))
	}

	noFallback := NewCelesTrak(srv.URL, time.Hour, nil, quiet)
	if _, err := noFallback.List(context.Background()); err == nil {
		t.Error("expected an error with no fallback")
	}
}

func TestCelesTrakServesStaleDataOnRefreshFailure(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		io.WriteString(w, issTLE)
	}))
	defer srv.Close()

	c := NewCelesTrak(srv.URL, time.Nanosecond, nil, quiet) // always stale
	if _, err := c.Get(context.Background(), 25544); err != nil {
		t.Fatal(err)
	}
	fail.Store(true)
	if _, err := c.Get(context.Background(), 25544); err != nil {
		t.Errorf("expected stale data, got %v", err)
	}
}

func TestStations(t *testing.T) {
	s := NewDemoStations()
	list, _ := s.List(context.Background())
	if len(list) == 0 {
		t.Fatal("no stations")
	}
	if _, err := s.Get(context.Background(), "tky"); err != nil {
		t.Error(err)
	}
	if _, err := s.Get(context.Background(), "xxx"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestNewDemoAtMovesEpoch(t *testing.T) {
	r := NewDemoAt(time.Date(2027, 3, 5, 17, 30, 0, 0, time.UTC))
	sats, _ := r.List(context.Background())
	want := time.Date(2027, 3, 5, 0, 0, 0, 0, time.UTC)
	for _, s := range sats {
		if !s.Epoch.Equal(want) {
			t.Errorf("%s epoch %v, want %v", s.Name, s.Epoch, want)
		}
	}
}

func TestCelesTrakOrbitUpdateOverride(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, issTLE) }))
	defer srv.Close()
	c := NewCelesTrak(srv.URL, time.Hour, nil, quiet)
	sat, _ := c.Get(context.Background(), 25544)
	moved, _ := domain.ShiftAlongTrack(sat, 60)
	if err := c.UpdateElements(context.Background(), moved); err != nil {
		t.Fatal(err)
	}
	got, _ := c.Get(context.Background(), 25544)
	if got.TLE.Line2 != moved.TLE.Line2 || c.Source() != "CelesTrak" {
		t.Errorf("override not applied: %s (%s)", got.TLE.Line2, c.Source())
	}
}

// Regression: with CelesTrak down, lookups must not each wait on a new
// upstream attempt (startup took 40 s+ and every request was slow).
func TestCelesTrakBacksOffAfterFailure(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c := NewCelesTrak(srv.URL, time.Hour, NewDemo(), quiet)
	for i := 0; i < 50; i++ {
		if _, err := c.List(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("upstream hit %d times, want 1 during backoff", n)
	}
	if c.Source() != "demo (CelesTrak unreachable)" {
		t.Errorf("source = %q", c.Source())
	}
}
