package repository

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// Faults is an in-memory fault log. Faults are never deleted, only
// resolved, so the history stays available for post-incident review.
type Faults struct {
	mu   sync.RWMutex
	list []domain.Fault
	seq  int
}

var _ usecase.FaultRepository = (*Faults)(nil)

// NewFaults returns an empty fault log.
func NewFaults() *Faults { return &Faults{} }

func (r *Faults) List(context.Context) ([]domain.Fault, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.list), nil
}

func (r *Faults) Get(_ context.Context, id string) (domain.Fault, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, f := range r.list {
		if f.ID == id {
			return f, nil
		}
	}
	return domain.Fault{}, fmt.Errorf("fault %s: %w", id, domain.ErrNotFound)
}

func (r *Faults) Add(_ context.Context, f domain.Fault) (domain.Fault, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	f.ID = fmt.Sprintf("FLT-%03d", r.seq)
	r.list = append(r.list, f)
	return f, nil
}

func (r *Faults) Resolve(_ context.Context, id, by string, at time.Time) (domain.Fault, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.IndexFunc(r.list, func(f domain.Fault) bool { return f.ID == id })
	if i < 0 {
		return domain.Fault{}, fmt.Errorf("fault %s: %w", id, domain.ErrNotFound)
	}
	f := &r.list[i]
	if !f.ResolvedAt.IsZero() || (!f.To.IsZero() && !f.To.After(at)) {
		return *f, fmt.Errorf("%w: %s", domain.ErrFaultResolved, id)
	}
	if at.Before(f.From) {
		at = f.From // resolving an announced fault cancels it
	}
	f.ResolvedAt, f.ResolvedBy = at, by
	return *f, nil
}
