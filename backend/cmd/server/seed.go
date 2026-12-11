package main

import (
	"context"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// seedDemoPlans recreates a typical morning:
//
//   - "Daily operation plan" for the next 24 h, written by alice, approved
//     and registered by bob, so it is already executing.
//   - "Next-day plan", a draft by alice with acquisitions but no ground
//     contacts yet, ready for the planner to finish.
func seedDemoPlans(ctx context.Context, p *usecase.Planner, now time.Time) error {
	start := now.Add(15 * time.Minute)
	today, err := draftWithAcquisitions(ctx, p, "Daily operation plan", start, []string{"ORD-101", "ORD-104", "ORD-103", "ORD-102"})
	if err != nil || today.Plan.ID == "" {
		return err
	}
	props, err := p.ProposeContacts(ctx, today.Plan.ID)
	if err != nil {
		return err
	}
	if len(props) > 0 {
		items := make([]usecase.NewActivity, len(props))
		for i, pr := range props {
			a := pr.Activity
			items[i] = usecase.NewActivity{Type: a.Type, SatelliteID: a.SatelliteID, StationID: a.StationID, Start: a.Start, End: a.End}
		}
		if today, err = p.AddActivities(ctx, "alice", today.Plan.ID, today.Plan.Version, items); err != nil {
			return err
		}
	}
	if today, err = p.Approve(ctx, "bob", today.Plan.ID, today.Plan.Version); err == nil {
		_, err = p.Register(ctx, "bob", today.Plan.ID, today.Plan.Version)
	}
	if err != nil {
		return err
	}
	_, err = draftWithAcquisitions(ctx, p, "Next-day plan", start.Add(24*time.Hour), []string{"ORD-108", "ORD-107", "ORD-105"})
	return err
}

func draftWithAcquisitions(ctx context.Context, p *usecase.Planner, name string, start time.Time, orders []string) (usecase.PlanView, error) {
	view, err := p.CreatePlan(ctx, "alice", name, start, 24*time.Hour)
	if err != nil {
		return view, err
	}
	targets, err := p.Targets(ctx)
	if err != nil {
		return view, err
	}
	modes := map[string]domain.ImagingMode{}
	for _, t := range targets {
		modes[t.ID] = t.Mode
	}
	var acts []usecase.NewActivity
	busy := map[int][]domain.Activity{}
	for _, order := range orders {
		// Leave room before the first acquisition for an uplink pass.
		opps, err := p.Opportunities(ctx, order, view.Plan.Start.Add(90*time.Minute), 20*time.Hour)
		if err != nil {
			return view, err
		}
		for _, o := range opps {
			cand := domain.Activity{SatelliteID: o.SatelliteID, Start: o.SuggestedStart, End: o.SuggestedEnd}
			if clashes(busy[o.SatelliteID], cand) {
				continue
			}
			busy[o.SatelliteID] = append(busy[o.SatelliteID], cand)
			acts = append(acts, usecase.NewActivity{Type: domain.ActivityImaging, SatelliteID: o.SatelliteID, TargetID: order, Mode: modes[order], Start: o.SuggestedStart, End: o.SuggestedEnd})
			break
		}
	}
	if len(acts) == 0 {
		return view, nil
	}
	return p.AddActivities(ctx, "alice", view.Plan.ID, view.Plan.Version, acts)
}

func clashes(existing []domain.Activity, cand domain.Activity) bool {
	for _, a := range existing {
		if a.Overlaps(cand, 5*time.Minute) {
			return true
		}
	}
	return false
}
