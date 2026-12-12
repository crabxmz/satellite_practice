package usecase

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

// Limits that protect the service from oversized requests.
const (
	MaxTrackDuration = 24 * time.Hour
	MinTrackStep     = 10 * time.Second
	MaxTrackPoints   = 10_000
)

// Service is the application service used by the delivery layer.
type Service struct {
	sats     SatelliteRepository
	stations StationRepository
	prop     Propagator
	now      func() time.Time
	workers  int
	passes   passCache
}

// Option configures a Service.
type Option func(*Service)

// WithClock overrides the time source (used in tests).
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

// WithWorkers sets the maximum number of concurrent propagation jobs.
func WithWorkers(n int) Option {
	return func(s *Service) {
		if n > 0 {
			s.workers = n
		}
	}
}

// NewService wires the use cases to their ports.
func NewService(sats SatelliteRepository, stations StationRepository, prop Propagator, opts ...Option) *Service {
	s := &Service{
		sats:     sats,
		stations: stations,
		prop:     prop,
		now:      time.Now,
		workers:  runtime.GOMAXPROCS(0),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// SatelliteStatus is a satellite with its position at the time of the request.
type SatelliteStatus struct {
	Satellite domain.Satellite
	State     domain.State
	// TLEAge is how old the orbital elements are. Old elements mean less
	// accurate predictions, so operators should see it.
	TLEAge time.Duration
}

// FleetStatus returns the current state of every satellite. Satellites are
// propagated concurrently. The output order matches the repository order.
func (s *Service) FleetStatus(ctx context.Context) ([]SatelliteStatus, error) {
	sats, err := s.sats.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list satellites: %w", err)
	}
	now := s.now().UTC()
	out := make([]SatelliteStatus, len(sats))

	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(s.workers)
	for i, sat := range sats {
		g.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			orbit, err := s.prop.Prepare(sat)
			if err != nil {
				return fmt.Errorf("prepare %d: %w", sat.NoradID, err)
			}
			st, err := orbit.StateAt(now)
			if err != nil {
				return fmt.Errorf("propagate %d: %w", sat.NoradID, err)
			}
			out[i] = SatelliteStatus{Satellite: sat, State: st, TLEAge: now.Sub(sat.Epoch)}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return out, nil
}

// Satellite returns a single satellite's current status.
func (s *Service) Satellite(ctx context.Context, noradID int) (SatelliteStatus, error) {
	sat, err := s.sats.Get(ctx, noradID)
	if err != nil {
		return SatelliteStatus{}, err
	}
	orbit, err := s.prop.Prepare(sat)
	if err != nil {
		return SatelliteStatus{}, err
	}
	now := s.now().UTC()
	st, err := orbit.StateAt(now)
	if err != nil {
		return SatelliteStatus{}, err
	}
	return SatelliteStatus{Satellite: sat, State: st, TLEAge: now.Sub(sat.Epoch)}, nil
}

// TrackRequest asks for a satellite's ground track over a time window.
type TrackRequest struct {
	NoradID  int
	Start    time.Time
	Duration time.Duration
	Step     time.Duration
}

// GroundTrack samples the sub-satellite point over the requested window.
func (s *Service) GroundTrack(ctx context.Context, req TrackRequest) ([]domain.State, error) {
	if req.Duration <= 0 || req.Duration > MaxTrackDuration {
		return nil, invalid("duration must be between 0 and %s", MaxTrackDuration)
	}
	if req.Step < MinTrackStep {
		return nil, invalid("step must be at least %s", MinTrackStep)
	}
	n := int(req.Duration/req.Step) + 1
	if n > MaxTrackPoints {
		return nil, invalid("request would produce %d points (max %d); increase step", n, MaxTrackPoints)
	}
	if req.Start.IsZero() {
		req.Start = s.now()
	}
	req.Start = req.Start.UTC().Truncate(time.Second)

	sat, err := s.sats.Get(ctx, req.NoradID)
	if err != nil {
		return nil, err
	}
	orbit, err := s.prop.Prepare(sat)
	if err != nil {
		return nil, err
	}

	track := make([]domain.State, 0, n)
	for i := 0; i < n; i++ {
		if i%500 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		st, err := orbit.StateAt(req.Start.Add(time.Duration(i) * req.Step).UTC())
		if err != nil {
			return nil, err
		}
		track = append(track, st)
	}
	return track, nil
}

// GroundStations lists the station network.
func (s *Service) GroundStations(ctx context.Context) ([]domain.GroundStation, error) {
	return s.stations.List(ctx)
}
