// Package repository contains the data source adapters: an embedded demo
// constellation, a CelesTrak HTTP client and a static ground station list.
package repository

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// demoTLEs is a synthetic four-satellite SAR constellation in two
// sun-synchronous planes at ~560 km. The elements are made up for
// demonstration and do not describe any real spacecraft.
//
//go:embed data/tles.txt
var demoTLEs string

// Static is an in-memory satellite repository, safe for concurrent use. It
// accepts element updates (simulated orbit determination) through
// UpdateElements.
type Static struct {
	mu   sync.RWMutex
	sats []domain.Satellite
	byID map[int]int
}

var (
	_ usecase.SatelliteRepository = (*Static)(nil)
	_ usecase.ElementsWriter      = (*Static)(nil)
)

// NewStatic builds a repository from TLE text (2- or 3-line format).
func NewStatic(tleText string) (*Static, error) {
	sats, err := domain.ParseTLEText(tleText)
	if err != nil {
		return nil, err
	}
	if len(sats) == 0 {
		return nil, fmt.Errorf("no satellites in TLE data")
	}
	r := &Static{sats: sats, byID: make(map[int]int, len(sats))}
	for i, s := range sats {
		if _, dup := r.byID[s.NoradID]; dup {
			return nil, fmt.Errorf("duplicate catalog number %d", s.NoradID)
		}
		r.byID[s.NoradID] = i
	}
	return r, nil
}

// NewDemo returns the embedded demo constellation with its original epoch,
// so tests are deterministic.
func NewDemo() *Static {
	r, err := NewStatic(demoTLEs)
	if err != nil {
		panic("embedded demo TLEs are invalid: " + err.Error())
	}
	return r
}

// NewDemoAt returns the demo constellation re-epoched to the start of the
// UTC day of t. The elements are synthetic, so moving their epoch keeps the
// demo "fresh" instead of slowly turning every prediction stale. Never do
// this with real TLEs.
func NewDemoAt(t time.Time) *Static {
	day := t.UTC().Truncate(24 * time.Hour)
	doy := float64(day.YearDay())
	var b strings.Builder
	for _, line := range strings.Split(demoTLEs, "\n") {
		if strings.HasPrefix(line, "1 ") && len(line) == 69 {
			epoch := fmt.Sprintf("%02d%012.8f", day.Year()%100, doy)
			line = line[:18] + epoch + line[32:68]
			line += string(rune('0' + domain.TLEChecksum(line+"0")))
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	r, err := NewStatic(b.String())
	if err != nil {
		panic("re-epoched demo TLEs are invalid: " + err.Error())
	}
	return r
}

func (r *Static) List(context.Context) ([]domain.Satellite, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]domain.Satellite(nil), r.sats...), nil
}

// UpdateElements replaces a satellite's orbital elements.
func (r *Static) UpdateElements(_ context.Context, sat domain.Satellite) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i, ok := r.byID[sat.NoradID]
	if !ok {
		return fmt.Errorf("satellite %d: %w", sat.NoradID, domain.ErrNotFound)
	}
	r.sats[i] = sat
	return nil
}

func (r *Static) Get(_ context.Context, id int) (domain.Satellite, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	i, ok := r.byID[id]
	if !ok {
		return domain.Satellite{}, fmt.Errorf("satellite %d: %w", id, domain.ErrNotFound)
	}
	return r.sats[i], nil
}
