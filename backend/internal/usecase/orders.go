package usecase

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

// OrderRequest is a new customer imaging order entered by a planner.
type OrderRequest struct {
	Name     string
	Customer string
	LatDeg   float64
	LonDeg   float64
	Priority int
	Mode     domain.ImagingMode
}

// OrderPlan is one plan that images an order.
type OrderPlan struct {
	PlanID       string
	Name         string
	Revision     int
	Status       domain.PlanStatus
	Acquisitions int
	First        time.Time
}

// Order is a customer order with the live plans that image it, so planners
// see at a glance whether an order is covered, and by which plan.
type Order struct {
	domain.Target
	Plans []OrderPlan
}

// OrderBook lists every order with its plan bindings. Superseded plans are
// left out: their work lives on in the revision that replaced them.
func (p *Planner) OrderBook(ctx context.Context) ([]Order, error) {
	targets, err := p.targets.List(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := p.plans.List(ctx)
	if err != nil {
		return nil, err
	}
	bound := map[string][]OrderPlan{}
	for _, pl := range plans {
		if pl.Status == domain.PlanSuperseded {
			continue
		}
		byTarget := map[string]*OrderPlan{}
		for _, a := range pl.Activities {
			if a.Type != domain.ActivityImaging || a.TargetID == "" {
				continue
			}
			op, ok := byTarget[a.TargetID]
			if !ok {
				op = &OrderPlan{PlanID: pl.ID, Name: pl.Name, Revision: pl.Revision, Status: pl.Status, First: a.Start}
				byTarget[a.TargetID] = op
			}
			op.Acquisitions++
			if a.Start.Before(op.First) {
				op.First = a.Start
			}
		}
		for id, op := range byTarget {
			bound[id] = append(bound[id], *op)
		}
	}
	out := make([]Order, len(targets))
	for i, t := range targets {
		ps := bound[t.ID]
		slices.SortFunc(ps, func(a, b OrderPlan) int { return a.First.Compare(b.First) })
		out[i] = Order{Target: t, Plans: ps}
	}
	return out, nil
}

// CreateOrder adds a customer order to the order book.
func (p *Planner) CreateOrder(ctx context.Context, actor string, r OrderRequest) (domain.Target, error) {
	if err := requireActor(actor); err != nil {
		return domain.Target{}, err
	}
	r.Name, r.Customer = strings.TrimSpace(r.Name), strings.TrimSpace(r.Customer)
	switch {
	case r.Name == "" || len(r.Name) > 80:
		return domain.Target{}, invalid("order name is required (at most 80 characters)")
	case r.Customer == "" || len(r.Customer) > 80:
		return domain.Target{}, invalid("customer is required (at most 80 characters)")
	case r.LatDeg < -90 || r.LatDeg > 90:
		return domain.Target{}, invalid("latitude must be between -90 and 90 degrees")
	case r.LonDeg < -180 || r.LonDeg > 180:
		return domain.Target{}, invalid("longitude must be between -180 and 180 degrees")
	case r.Priority < 1 || r.Priority > 3:
		return domain.Target{}, invalid("priority must be 1 (highest), 2 or 3")
	}
	if _, ok := p.limits.ImagingDataRateMBps[r.Mode]; !ok {
		return domain.Target{}, invalid("imaging mode must be stripmap or spotlight")
	}
	return p.targets.Add(ctx, domain.Target{
		Name: r.Name, Customer: r.Customer, Location: domain.Geodetic{LatDeg: r.LatDeg, LonDeg: r.LonDeg},
		Priority: r.Priority, Mode: r.Mode, CreatedBy: actor, CreatedAt: p.now().UTC(),
	})
}
