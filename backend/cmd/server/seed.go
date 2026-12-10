package main

import (
	"context"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// seedDemoPlan creates a draft that looks like a planner's morning work:
// a few acquisitions for high-priority orders, with downlinks not yet
// scheduled. The UI then shows real warnings that the operator can resolve
// with the downlink automation.
func seedDemoPlan(ctx context.Context, p *usecase.Planner) error {
	start := time.Now().UTC().Add(20 * time.Minute)
	view, err := p.CreatePlan(ctx, "alice", "Daily operation plan", start, 24*time.Hour)
	if err != nil {
		return err
	}
	targets, err := p.Targets(ctx)
	if err != nil {
		return err
	}
	modes := map[string]domain.ImagingMode{}
	for _, t := range targets {
		modes[t.ID] = t.Mode
	}
	var acts []usecase.NewActivity
	busy := map[int][]domain.Activity{}
	for _, order := range []string{"ORD-101", "ORD-104", "ORD-103", "ORD-102"} {
		opps, err := p.Opportunities(ctx, order, view.Plan.Start.Add(15*time.Minute), 18*time.Hour)
		if err != nil {
			return err
		}
		for _, o := range opps {
			cand := domain.Activity{SatelliteID: o.SatelliteID, Start: o.SuggestedStart, End: o.SuggestedEnd}
			if clashes(busy[o.SatelliteID], cand) {
				continue
			}
			busy[o.SatelliteID] = append(busy[o.SatelliteID], cand)
			acts = append(acts, usecase.NewActivity{
				Type: domain.ActivityImaging, SatelliteID: o.SatelliteID, TargetID: order, Mode: modes[order],
				Start: o.SuggestedStart, End: o.SuggestedEnd,
			})
			break
		}
	}
	if len(acts) == 0 {
		return nil
	}
	_, err = p.AddActivities(ctx, "alice", view.Plan.ID, view.Plan.Version, acts)
	return err
}

func clashes(existing []domain.Activity, cand domain.Activity) bool {
	for _, a := range existing {
		if a.Overlaps(cand, 5*time.Minute) {
			return true
		}
	}
	return false
}
