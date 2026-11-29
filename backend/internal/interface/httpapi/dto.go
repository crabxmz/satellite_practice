package httpapi

import (
	"math"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// The DTOs below define the public JSON contract. They are kept separate
// from domain types so internal changes don't break the frontend.

type positionDTO struct {
	Time     time.Time `json:"time"`
	Lat      float64   `json:"lat"`
	Lon      float64   `json:"lon"`
	AltKm    float64   `json:"altKm"`
	SpeedKmS float64   `json:"speedKmS,omitempty"`
}

type tleDTO struct {
	Line1 string `json:"line1"`
	Line2 string `json:"line2"`
}

type satelliteDTO struct {
	NoradID        int         `json:"noradId"`
	Name           string      `json:"name"`
	Epoch          time.Time   `json:"epoch"`
	TLEAgeHours    float64     `json:"tleAgeHours"`
	InclinationDeg float64     `json:"inclinationDeg"`
	PeriodMinutes  float64     `json:"periodMinutes"`
	TLE            tleDTO      `json:"tle"`
	Position       positionDTO `json:"position"`
}

type trackDTO struct {
	NoradID     int           `json:"noradId"`
	Start       time.Time     `json:"start"`
	StepSeconds float64       `json:"stepSeconds"`
	Points      []positionDTO `json:"points"`
}

type stationDTO struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Lat             float64 `json:"lat"`
	Lon             float64 `json:"lon"`
	AltKm           float64 `json:"altKm"`
	MinElevationDeg float64 `json:"minElevationDeg"`
}

type passDTO struct {
	SatelliteID     int       `json:"satelliteId"`
	SatelliteName   string    `json:"satelliteName"`
	StationID       string    `json:"stationId"`
	StationName     string    `json:"stationName"`
	AOS             time.Time `json:"aos"`
	TCA             time.Time `json:"tca"`
	LOS             time.Time `json:"los"`
	DurationSeconds float64   `json:"durationSeconds"`
	MaxElevationDeg float64   `json:"maxElevationDeg"`
}

type passesDTO struct {
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Passes []passDTO `json:"passes"`
}

type errorDTO struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

func toPosition(s domain.State) positionDTO {
	return positionDTO{
		Time:     s.Time,
		Lat:      round(s.Position.LatDeg, 4),
		Lon:      round(s.Position.LonDeg, 4),
		AltKm:    round(s.Position.AltKm, 2),
		SpeedKmS: round(s.SpeedKmS, 3),
	}
}

func toSatellite(s usecase.SatelliteStatus) satelliteDTO {
	return satelliteDTO{
		NoradID:        s.Satellite.NoradID,
		Name:           s.Satellite.Name,
		Epoch:          s.Satellite.Epoch,
		TLEAgeHours:    round(s.TLEAge.Hours(), 2),
		InclinationDeg: s.Satellite.InclinationDeg,
		PeriodMinutes:  round(s.Satellite.OrbitalPeriod().Minutes(), 2),
		TLE:            tleDTO{Line1: s.Satellite.TLE.Line1, Line2: s.Satellite.TLE.Line2},
		Position:       toPosition(s.State),
	}
}

func toStation(s domain.GroundStation) stationDTO {
	return stationDTO{
		ID: s.ID, Name: s.Name,
		Lat: s.Location.LatDeg, Lon: s.Location.LonDeg, AltKm: s.Location.AltKm,
		MinElevationDeg: s.MinElevationDeg,
	}
}

func toPass(p domain.Pass) passDTO {
	return passDTO{
		SatelliteID: p.SatelliteID, SatelliteName: p.SatelliteName,
		StationID: p.StationID, StationName: p.StationName,
		AOS: p.AOS, TCA: p.TCA, LOS: p.LOS,
		DurationSeconds: p.Duration().Seconds(),
		MaxElevationDeg: round(p.MaxElevationDeg, 2),
	}
}
