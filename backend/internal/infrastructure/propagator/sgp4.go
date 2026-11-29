// Package propagator adapts the go-satellite SGP4 implementation to the
// usecase.Propagator port.
package propagator

import (
	"fmt"
	"math"
	"time"

	gosat "github.com/joshuaferrara/go-satellite"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

const earthRadiusKm = 6378.137

// SGP4 is a stateless propagator. TLEs are designed to be used with SGP4 and
// the WGS-72 constants, so that is what we use.
type SGP4 struct{}

var _ usecase.Propagator = SGP4{}

// Prepare initialises the SGP4 model for a satellite. The satellite must come
// from domain.ParseTLE, which validates every field first. The underlying
// library calls log.Fatal on malformed numbers, so unvalidated input is unsafe.
func (SGP4) Prepare(sat domain.Satellite) (usecase.Orbit, error) {
	if sat.TLE.Line1 == "" || sat.TLE.Line2 == "" {
		return nil, fmt.Errorf("%w: satellite %d has no elements", domain.ErrPropagation, sat.NoradID)
	}
	s := gosat.TLEToSat(sat.TLE.Line1, sat.TLE.Line2, gosat.GravityWGS72)
	if s.Error != 0 {
		return nil, fmt.Errorf("%w: sgp4 init: %s", domain.ErrPropagation, s.ErrorStr)
	}
	return orbit{sat: s}, nil
}

// orbit holds an initialised SGP4 record. gosat.Propagate takes the record
// by value, so concurrent evaluations never share mutable state.
type orbit struct{ sat gosat.Satellite }

func (o orbit) eci(t time.Time) (pos, vel gosat.Vector3, err error) {
	t = t.UTC()
	pos, vel = gosat.Propagate(o.sat, t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second())
	// Propagate works on a copy and drops the library's error code, so
	// check the result for failures instead.
	r := math.Sqrt(pos.X*pos.X + pos.Y*pos.Y + pos.Z*pos.Z)
	if math.IsNaN(r) || math.IsInf(r, 0) {
		return pos, vel, fmt.Errorf("%w: non-finite state at %s", domain.ErrPropagation, t.Format(time.RFC3339))
	}
	if r < earthRadiusKm {
		return pos, vel, fmt.Errorf("%w: satellite below Earth's surface at %s (decayed?)", domain.ErrPropagation, t.Format(time.RFC3339))
	}
	return pos, vel, nil
}

// StateAt returns the sub-satellite point and speed at t.
func (o orbit) StateAt(t time.Time) (domain.State, error) {
	pos, vel, err := o.eci(t)
	if err != nil {
		return domain.State{}, err
	}
	u := t.UTC()
	gmst := gosat.GSTimeFromDate(u.Year(), int(u.Month()), u.Day(), u.Hour(), u.Minute(), u.Second())
	alt, _, ll := gosat.ECIToLLA(pos, gmst)

	return domain.State{
		Time: u.Truncate(time.Second),
		Position: domain.Geodetic{
			LatDeg: ll.Latitude * 180 / math.Pi,
			LonDeg: NormalizeLonDeg(ll.Longitude * 180 / math.Pi),
			AltKm:  alt,
		},
		SpeedKmS: math.Sqrt(vel.X*vel.X + vel.Y*vel.Y + vel.Z*vel.Z),
	}, nil
}

// LookAnglesAt returns azimuth, elevation and range from the station to the
// satellite at time t.
func (o orbit) LookAnglesAt(t time.Time, st domain.GroundStation) (domain.LookAngles, error) {
	pos, _, err := o.eci(t)
	if err != nil {
		return domain.LookAngles{}, err
	}
	u := t.UTC()
	jd := gosat.JDay(u.Year(), int(u.Month()), u.Day(), u.Hour(), u.Minute(), u.Second())
	obs := gosat.LatLong{
		Latitude:  st.Location.LatDeg * math.Pi / 180,
		Longitude: st.Location.LonDeg * math.Pi / 180,
	}
	la := gosat.ECIToLookAngles(pos, obs, st.Location.AltKm, jd)
	return domain.LookAngles{
		AzimuthDeg:   la.Az * 180 / math.Pi,
		ElevationDeg: la.El * 180 / math.Pi,
		RangeKm:      la.Rg,
	}, nil
}

// NormalizeLonDeg wraps a longitude into [-180, 180).
func NormalizeLonDeg(lon float64) float64 {
	lon = math.Mod(lon+180, 360)
	if lon < 0 {
		lon += 360
	}
	return lon - 180
}
