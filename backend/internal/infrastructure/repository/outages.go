package repository

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// Outages is an in-memory store of ground station outages.
type Outages struct {
	mu   sync.RWMutex
	list []domain.Outage
	seq  int
}

var _ usecase.OutageRepository = (*Outages)(nil)

// NewOutages returns an empty store.
func NewOutages() *Outages { return &Outages{} }

func (r *Outages) List(context.Context) ([]domain.Outage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.list), nil
}

func (r *Outages) Add(_ context.Context, o domain.Outage) (domain.Outage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	o.ID = fmt.Sprintf("OUT-%d", r.seq)
	r.list = append(r.list, o)
	return o, nil
}

func (r *Outages) Remove(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.IndexFunc(r.list, func(o domain.Outage) bool { return o.ID == id })
	if i < 0 {
		return fmt.Errorf("outage %s: %w", id, domain.ErrNotFound)
	}
	r.list = slices.Delete(r.list, i, i+1)
	return nil
}
