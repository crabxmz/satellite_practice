package repository

import (
	"context"
	"fmt"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// demoStations is an illustrative ground network of well-known public
// antenna sites. It does not describe any operator's actual network.
var demoStations = []domain.GroundStation{
	{ID: "tky", Name: "Tokyo", Location: domain.Geodetic{LatDeg: 35.68, LonDeg: 139.77, AltKm: 0.04}, MinElevationDeg: 5},
	{ID: "svb", Name: "Svalbard", Location: domain.Geodetic{LatDeg: 78.23, LonDeg: 15.39, AltKm: 0.5}, MinElevationDeg: 5},
	{ID: "fbk", Name: "Fairbanks", Location: domain.Geodetic{LatDeg: 64.86, LonDeg: -147.85, AltKm: 0.15}, MinElevationDeg: 5},
	{ID: "hbk", Name: "Hartebeesthoek", Location: domain.Geodetic{LatDeg: -25.89, LonDeg: 27.69, AltKm: 1.4}, MinElevationDeg: 5},
	{ID: "pta", Name: "Punta Arenas", Location: domain.Geodetic{LatDeg: -52.94, LonDeg: -70.85, AltKm: 0.05}, MinElevationDeg: 5},
}

// Stations is a read-only, in-memory station repository.
type Stations struct{ list []domain.GroundStation }

var _ usecase.StationRepository = (*Stations)(nil)

// NewDemoStations returns the illustrative station network.
func NewDemoStations() *Stations { return &Stations{list: demoStations} }

func (s *Stations) List(context.Context) ([]domain.GroundStation, error) {
	return append([]domain.GroundStation(nil), s.list...), nil
}

func (s *Stations) Get(_ context.Context, id string) (domain.GroundStation, error) {
	for _, st := range s.list {
		if st.ID == id {
			return st, nil
		}
	}
	return domain.GroundStation{}, fmt.Errorf("ground station %q: %w", id, domain.ErrNotFound)
}
