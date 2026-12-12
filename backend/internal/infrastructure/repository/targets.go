package repository

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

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

// Targets is an in-memory order book.
type Targets struct {
	mu   sync.RWMutex
	list []domain.Target
}

var _ usecase.TargetRepository = (*Targets)(nil)

// NewDemoTargets returns the demo order book.
func NewDemoTargets() *Targets { return &Targets{list: append([]domain.Target(nil), demoTargets...)} }

func (t *Targets) List(context.Context) ([]domain.Target, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return append([]domain.Target(nil), t.list...), nil
}

// Add stores a new order under the next free ORD-nnn ID. Names are unique
// (case-insensitive) so planners can't create the same order twice.
func (t *Targets) Add(_ context.Context, o domain.Target) (domain.Target, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next := 101
	for _, x := range t.list {
		if strings.EqualFold(strings.TrimSpace(x.Name), strings.TrimSpace(o.Name)) {
			return domain.Target{}, fmt.Errorf("%w: an order named %q already exists (%s)", domain.ErrDuplicate, x.Name, x.ID)
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(x.ID, "ORD-")); err == nil && n >= next {
			next = n + 1
		}
	}
	o.ID = fmt.Sprintf("ORD-%03d", next)
	t.list = append(t.list, o)
	return o, nil
}

func (t *Targets) Get(_ context.Context, id string) (domain.Target, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, x := range t.list {
		if x.ID == id {
			return x, nil
		}
	}
	return domain.Target{}, fmt.Errorf("order %q: %w", id, domain.ErrNotFound)
}
