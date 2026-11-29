package usecase

import (
	"context"
	"fmt"
	"sort"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

const (
	// MaxPassWindow limits how far ahead passes can be predicted. TLE accuracy
	// drops after a few days anyway.
	MaxPassWindow = 7 * 24 * time.Hour
	// passCoarseStep is the scan interval. For low Earth orbit, passes above
	// 5° last several minutes, so 30 s will not miss operationally useful
	// passes. Each edge is then refined to the second by bisection.
	passCoarseStep = 30 * time.Second
	passPrecision  = time.Second
)

// PassRequest asks for contact windows. Zero values mean "all".
type PassRequest struct {
	Start     time.Time
	Duration  time.Duration
	NoradID   int
	StationID string
}

// PredictPasses finds every satellite/station contact window in the request
// window, sorted by AOS. Each satellite/station pair is an independent job
// run on a bounded worker pool.
func (s *Service) PredictPasses(ctx context.Context, req PassRequest) ([]domain.Pass, error) {
	if req.Duration <= 0 || req.Duration > MaxPassWindow {
		return nil, invalid("duration must be between 0 and %s", MaxPassWindow)
	}
	if req.Start.IsZero() {
		req.Start = s.now()
	}
	// The model has one-second resolution, so work on whole seconds.
	req.Start = req.Start.UTC().Truncate(time.Second)

	sats, err := s.selectSatellites(ctx, req.NoradID)
	if err != nil {
		return nil, err
	}
	stations, err := s.selectStations(ctx, req.StationID)
	if err != nil {
		return nil, err
	}

	// Prepare each orbit once and share it across that satellite's jobs.
	orbits := make([]Orbit, len(sats))
	for i, sat := range sats {
		if orbits[i], err = s.prop.Prepare(sat); err != nil {
			return nil, fmt.Errorf("prepare %d: %w", sat.NoradID, err)
		}
	}

	results := make([][]domain.Pass, len(sats)*len(stations))
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(s.workers)
	for i, sat := range sats {
		for j, st := range stations {
			idx := i*len(stations) + j
			orbit := orbits[i]
			g.Go(func() error {
				passes, err := findPasses(ctx, orbit, sat, st, req.Start, req.Start.Add(req.Duration))
				if err != nil {
					return fmt.Errorf("passes %d/%s: %w", sat.NoradID, st.ID, err)
				}
				results[idx] = passes
				return nil
			})
		}
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	var all []domain.Pass
	for _, r := range results {
		all = append(all, r...)
	}
	sort.Slice(all, func(a, b int) bool {
		if !all[a].AOS.Equal(all[b].AOS) {
			return all[a].AOS.Before(all[b].AOS)
		}
		return all[a].StationID < all[b].StationID
	})
	return all, nil
}

func (s *Service) selectSatellites(ctx context.Context, id int) ([]domain.Satellite, error) {
	if id == 0 {
		return s.sats.List(ctx)
	}
	sat, err := s.sats.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return []domain.Satellite{sat}, nil
}

func (s *Service) selectStations(ctx context.Context, id string) ([]domain.GroundStation, error) {
	if id == "" {
		return s.stations.List(ctx)
	}
	st, err := s.stations.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return []domain.GroundStation{st}, nil
}

// findPasses scans [start, end] for intervals where the satellite is above
// the station's elevation mask.
//
// A pass already in progress at start gets AOS = start. A pass still in
// progress at end gets LOS = end. The timeline shows these clipped passes
// at the edge of the window.
func findPasses(ctx context.Context, orbit Orbit, sat domain.Satellite, st domain.GroundStation, start, end time.Time) ([]domain.Pass, error) {
	// margin returns elevation above the mask: positive means visible.
	margin := func(t time.Time) (float64, error) {
		la, err := orbit.LookAnglesAt(t, st)
		if err != nil {
			return 0, err
		}
		return la.ElevationDeg - st.MinElevationDeg, nil
	}

	var passes []domain.Pass
	prevT := start
	prevM, err := margin(prevT)
	if err != nil {
		return nil, err
	}
	var cur *domain.Pass
	if prevM > 0 {
		cur = &domain.Pass{AOS: start}
	}

	for t := start.Add(passCoarseStep); ; t = t.Add(passCoarseStep) {
		if t.After(end) {
			t = end
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m, err := margin(t)
		if err != nil {
			return nil, err
		}

		switch {
		case prevM <= 0 && m > 0: // rising edge
			aos, err := bisect(margin, prevT, t)
			if err != nil {
				return nil, err
			}
			cur = &domain.Pass{AOS: aos}
		case prevM > 0 && m <= 0 && cur != nil: // falling edge
			los, err := bisect(margin, prevT, t)
			if err != nil {
				return nil, err
			}
			cur.LOS = los
			if err := finishPass(cur, orbit, st); err != nil {
				return nil, err
			}
			passes = append(passes, *cur)
			cur = nil
		}

		prevT, prevM = t, m
		if !t.Before(end) {
			break
		}
	}

	if cur != nil { // still visible at the end of the window
		cur.LOS = end
		if err := finishPass(cur, orbit, st); err != nil {
			return nil, err
		}
		passes = append(passes, *cur)
	}

	for i := range passes {
		passes[i].SatelliteID = sat.NoradID
		passes[i].SatelliteName = sat.Name
		passes[i].StationID = st.ID
		passes[i].StationName = st.Name
	}
	return passes, nil
}

// bisect finds the time in (lo, hi] where f changes sign, to passPrecision.
func bisect(f func(time.Time) (float64, error), lo, hi time.Time) (time.Time, error) {
	flo, err := f(lo)
	if err != nil {
		return time.Time{}, err
	}
	for hi.Sub(lo) > passPrecision {
		mid := lo.Add(hi.Sub(lo) / 2)
		fm, err := f(mid)
		if err != nil {
			return time.Time{}, err
		}
		if (fm > 0) == (flo > 0) {
			lo, flo = mid, fm
		} else {
			hi = mid
		}
	}
	return hi.Truncate(passPrecision), nil
}

// finishPass finds the time of max elevation with a ternary search. A LEO
// pass's elevation curve has a single peak, so the search converges.
func finishPass(p *domain.Pass, orbit Orbit, st domain.GroundStation) error {
	elev := func(t time.Time) (float64, error) {
		la, err := orbit.LookAnglesAt(t, st)
		return la.ElevationDeg, err
	}
	lo, hi := p.AOS, p.LOS
	for hi.Sub(lo) > 2*passPrecision {
		third := hi.Sub(lo) / 3
		m1, m2 := lo.Add(third), hi.Add(-third)
		e1, err := elev(m1)
		if err != nil {
			return err
		}
		e2, err := elev(m2)
		if err != nil {
			return err
		}
		if e1 < e2 {
			lo = m1
		} else {
			hi = m2
		}
	}
	p.TCA = lo.Add(hi.Sub(lo) / 2).Truncate(passPrecision)
	e, err := elev(p.TCA)
	if err != nil {
		return err
	}
	p.MaxElevationDeg = e
	return nil
}
