package repository

import (
	"context"
	"fmt"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// demoTargets are fictional customer orders at real places, chosen for
// typical SAR use cases (ports, ground deformation, floods, forests, ice).
var demoTargets = []domain.Target{
	{ID: "ORD-101", Name: "Tokyo Bay port", Customer: "Maritime analytics", Location: domain.Geodetic{LatDeg: 35.45, LonDeg: 139.82}, Priority: 1, Mode: domain.ModeSpotlight},
	{ID: "ORD-102", Name: "Jakarta subsidence", Customer: "Infrastructure monitoring", Location: domain.Geodetic{LatDeg: -6.12, LonDeg: 106.85}, Priority: 1, Mode: domain.ModeStripmap},
	{ID: "ORD-103", Name: "Port of Rotterdam", Customer: "Maritime analytics", Location: domain.Geodetic{LatDeg: 51.95, LonDeg: 4.14}, Priority: 2, Mode: domain.ModeSpotlight},
	{ID: "ORD-104", Name: "Houston flood plain", Customer: "Insurance", Location: domain.Geodetic{LatDeg: 29.76, LonDeg: -95.37}, Priority: 1, Mode: domain.ModeStripmap},
	{ID: "ORD-105", Name: "Rondônia forest", Customer: "Environmental NGO", Location: domain.Geodetic{LatDeg: -10.8, LonDeg: -62.9}, Priority: 3, Mode: domain.ModeStripmap},
	{ID: "ORD-106", Name: "Svalbard glacier", Customer: "Research institute", Location: domain.Geodetic{LatDeg: 78.9, LonDeg: 12.0}, Priority: 3, Mode: domain.ModeStripmap},
	{ID: "ORD-107", Name: "Nile delta farmland", Customer: "Agriculture", Location: domain.Geodetic{LatDeg: 31.0, LonDeg: 31.0}, Priority: 2, Mode: domain.ModeStripmap},
	{ID: "ORD-108", Name: "Sydney harbour", Customer: "Maritime analytics", Location: domain.Geodetic{LatDeg: -33.85, LonDeg: 151.2}, Priority: 2, Mode: domain.ModeSpotlight},
}

// Targets is a read-only in-memory order list.
type Targets struct{ list []domain.Target }

var _ usecase.TargetRepository = (*Targets)(nil)

// NewDemoTargets returns the demo order book.
func NewDemoTargets() *Targets { return &Targets{list: demoTargets} }

func (t *Targets) List(context.Context) ([]domain.Target, error) {
	return append([]domain.Target(nil), t.list...), nil
}

func (t *Targets) Get(_ context.Context, id string) (domain.Target, error) {
	for _, x := range t.list {
		if x.ID == id {
			return x, nil
		}
	}
	return domain.Target{}, fmt.Errorf("order %q: %w", id, domain.ErrNotFound)
}
