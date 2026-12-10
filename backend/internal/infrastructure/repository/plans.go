package repository

import (
	"context"
	"fmt"
	"sync"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// Plans is an in-memory plan store with compare-and-swap updates. A
// production version would use a database row version column or etcd/Spanner
// transactions for the same guarantee.
type Plans struct {
	mu    sync.Mutex
	plans map[string]domain.Plan
	seq   int
}

var _ usecase.PlanRepository = (*Plans)(nil)

// NewPlans returns an empty store.
func NewPlans() *Plans { return &Plans{plans: map[string]domain.Plan{}} }

func (r *Plans) Create(_ context.Context, p domain.Plan) (domain.Plan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	p.ID = fmt.Sprintf("PLN-%04d", r.seq)
	r.plans[p.ID] = p.Clone()
	return p.Clone(), nil
}

func (r *Plans) Get(_ context.Context, id string) (domain.Plan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.plans[id]
	if !ok {
		return domain.Plan{}, fmt.Errorf("plan %s: %w", id, domain.ErrNotFound)
	}
	return p.Clone(), nil
}

func (r *Plans) List(_ context.Context) ([]domain.Plan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Plan, 0, len(r.plans))
	for _, p := range r.plans {
		out = append(out, p.Clone())
	}
	return out, nil
}

// Update applies fn to a copy and stores it only if fn succeeds and the
// version still matches. The lock is held for the whole read-modify-write,
// so fn must be fast and must not call back into the repository.
func (r *Plans) Update(_ context.Context, id string, expectedVersion int, fn func(*domain.Plan) error) (domain.Plan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.plans[id]
	if !ok {
		return domain.Plan{}, fmt.Errorf("plan %s: %w", id, domain.ErrNotFound)
	}
	if expectedVersion >= 0 && cur.Version != expectedVersion {
		return domain.Plan{}, fmt.Errorf("%w (you have version %d, current is %d)", domain.ErrVersionConflict, expectedVersion, cur.Version)
	}
	next := cur.Clone()
	if err := fn(&next); err != nil {
		return domain.Plan{}, err
	}
	r.plans[id] = next
	return next.Clone(), nil
}
