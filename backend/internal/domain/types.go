// Package domain holds the core business types of the satellite operations
// demo. It has no dependencies on frameworks, transport or storage.
package domain

import (
	"errors"
	"time"
)

var (
	// ErrNotFound is returned when a requested entity does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalidTLE is returned when a two-line element set fails validation.
	ErrInvalidTLE = errors.New("invalid TLE")
	// ErrPropagation is returned when the orbit model cannot produce a state
	// (for example, the satellite has decayed or the elements are unusable).
	ErrPropagation = errors.New("propagation failed")
)

// TLE is a raw two-line element set with an optional name line.
type TLE struct {
	Name  string
	Line1 string
	Line2 string
}

// Satellite is a tracked spacecraft and its latest orbital elements.
type Satellite struct {
	NoradID int
	Name    string
	TLE     TLE
	// Epoch is the moment the orbital elements describe.
	Epoch time.Time
	// InclinationDeg and MeanMotionRevPerDay are parsed for display.
	InclinationDeg      float64
	MeanMotionRevPerDay float64
}

// OrbitalPeriod returns the time taken for one revolution.
func (s Satellite) OrbitalPeriod() time.Duration {
	if s.MeanMotionRevPerDay <= 0 {
		return 0
	}
	return time.Duration(float64(24*time.Hour) / s.MeanMotionRevPerDay)
}

// Geodetic is a position relative to the WGS-84 ellipsoid.
type Geodetic struct {
	LatDeg float64
	LonDeg float64
	AltKm  float64
}

// State is the satellite's position at a given instant.
type State struct {
	Time     time.Time
	Position Geodetic
	SpeedKmS float64
}

// LookAngles describe where a satellite appears from a ground observer.
type LookAngles struct {
	AzimuthDeg   float64
	ElevationDeg float64
	RangeKm      float64
}

// GroundStation is an antenna site that can communicate with satellites.
type GroundStation struct {
	ID              string
	Name            string
	Location        Geodetic
	MinElevationDeg float64
}

// Pass is a contact window between a satellite and a ground station.
type Pass struct {
	SatelliteID     int
	SatelliteName   string
	StationID       string
	StationName     string
	AOS             time.Time // acquisition of signal
	TCA             time.Time // time of closest approach (max elevation)
	LOS             time.Time // loss of signal
	MaxElevationDeg float64
}

// Duration returns how long the contact lasts.
func (p Pass) Duration() time.Duration { return p.LOS.Sub(p.AOS) }
