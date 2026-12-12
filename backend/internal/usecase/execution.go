package usecase

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

// ExecutionView is a registered plan reconciled with what the control
// system and spacecraft reported back.
type ExecutionView struct {
	Plan       domain.Plan
	Report     domain.ExecutionReport
	Validation domain.ValidationReport
	Batches    []domain.BatchStatus
	Commands   []domain.CommandStatus
	Events     []domain.ExecEvent // newest first
	AsOf       time.Time
}

// statusChain returns execution reports for a plan and the registrations it
// replaced, newest first. Locked activities in a revision were commanded by
// an ancestor, so their state lives there.
func (p *Planner) statusChain(ctx context.Context, plan domain.Plan) ([]domain.ExecutionStatus, error) {
	var out []domain.ExecutionStatus
	cur := plan
	for depth := 0; depth < 20; depth++ {
		if cur.RegistrationID != "" {
			st, err := p.control.Status(ctx, cur.RegistrationID)
			if err != nil {
				return nil, err
			}
			out = append(out, st)
		}
		if cur.ParentID == "" {
			break
		}
		parent, err := p.plans.Get(ctx, cur.ParentID)
		if err != nil {
			return nil, err
		}
		cur = parent
	}
	return out, nil
}

// Execution reconciles a registered (or superseded) plan with telemetry.
func (p *Planner) Execution(ctx context.Context, planID string) (ExecutionView, error) {
	plan, err := p.plans.Get(ctx, planID)
	if err != nil {
		return ExecutionView{}, err
	}
	if plan.RegistrationID == "" {
		return ExecutionView{}, fmt.Errorf("%w: plan %s has not been registered with the control system", domain.ErrInvalidState, plan.ID)
	}
	chain, err := p.statusChain(ctx, plan)
	if err != nil {
		return ExecutionView{}, err
	}
	in, err := p.validationInput(ctx, plan)
	if err != nil {
		return ExecutionView{}, err
	}
	validation := domain.Validate(in)
	now := p.now().UTC()
	rep := domain.ReconcileFull(domain.ReconcileInput{
		Plan: plan, Statuses: chain, Validation: validation, Targets: in.Targets, Stations: in.Stations,
		Satellites: in.Satellites, Faults: in.Faults, Now: now, PrepassCheck: in.Limits.PrepassCheck,
	})

	v := ExecutionView{Plan: plan, Report: rep, Validation: validation, AsOf: now}
	inPlan := map[string]bool{}
	for _, a := range plan.Activities {
		inPlan[a.ID] = true
	}
	seenBatch := map[string]bool{}
	seenCmd := map[string]bool{}
	for _, st := range chain {
		for _, b := range st.Batches {
			if inPlan[b.UplinkID] && !seenBatch[b.UplinkID] {
				seenBatch[b.UplinkID] = true
				v.Batches = append(v.Batches, b)
			}
		}
		for _, c := range st.Commands {
			if !inPlan[c.ActivityID] {
				continue
			}
			key := fmt.Sprintf("%s/%s/%d", st.RegistrationID, c.ActivityID, c.Seq)
			// Commands of an activity come from the newest registration that has it.
			owner := ""
			for _, s2 := range chain {
				if slices.ContainsFunc(s2.Commands, func(x domain.CommandStatus) bool { return x.ActivityID == c.ActivityID }) {
					owner = s2.RegistrationID
					break
				}
			}
			if owner == st.RegistrationID && !seenCmd[key] {
				seenCmd[key] = true
				v.Commands = append(v.Commands, c)
			}
		}
		v.Events = append(v.Events, st.Events...)
	}
	slices.SortStableFunc(v.Batches, func(a, b domain.BatchStatus) int { return a.End.Compare(b.End) })
	slices.SortStableFunc(v.Commands, func(a, b domain.CommandStatus) int { return a.Time.Compare(b.Time) })
	// Ground events (faults) appear in every registration's report: keep one copy.
	seenEv := map[string]bool{}
	v.Events = slices.DeleteFunc(v.Events, func(e domain.ExecEvent) bool {
		k := e.Time.String() + "|" + e.Kind + "|" + e.Message
		if seenEv[k] {
			return true
		}
		seenEv[k] = true
		return false
	})
	slices.SortStableFunc(v.Events, func(a, b domain.ExecEvent) int { return b.Time.Compare(a.Time) })
	return v, nil
}

// rollForward prepares a revision's activities from a registered plan.
// An activity is committed, and gets locked so it is not commanded twice,
// when it:
//   - starts within the command lead time or is in the past, or
//   - already has its commands on board (or is running or done). Re-uplinking
//     work that is safely on the spacecraft would only add risk and use up
//     contact time, so it is not touched.
//
// Committed activities that failed or never ran are dropped, because they
// did not happen. Everything else stays editable and will be re-commanded
// through new uplinks.
func (p *Planner) rollForward(ctx context.Context, src domain.Plan, now time.Time) (acts []domain.Activity, locked int, dropped []string, err error) {
	if src.RegistrationID == "" {
		return slices.Clone(src.Activities), 0, nil, nil
	}
	chain, err := p.statusChain(ctx, src)
	if err != nil {
		return nil, 0, nil, err
	}
	rep := domain.Reconcile(src, chain, domain.ValidationReport{}, nil, map[string]domain.GroundStation{}, nil, now)
	cutoff := now.Add(p.limits.CommandLeadTime)
	for _, a := range src.Activities {
		st := rep.States[a.ID]
		committed := a.Locked || a.Start.Before(cutoff) ||
			st == domain.ActOnBoard || st == domain.ActInProgress || st == domain.ActCompleted
		if !committed {
			a.Locked = false
			acts = append(acts, a)
			continue
		}
		switch st {
		case domain.ActFailed, domain.ActMissed, domain.ActCancelled:
			dropped = append(dropped, a.ID)
		default:
			a.Locked = true
			locked++
			acts = append(acts, a)
		}
	}
	return acts, locked, dropped, nil
}

// --- orbit updates -------------------------------------------------------------

// ApplyOrbitUpdate installs new elements for a satellite that place it
// shiftSec seconds along its orbit. In operations this happens when flight
// dynamics delivers a fresh orbit determination. Every prediction then moves,
// and registered plans must be re-checked against the new geometry.
func (p *Planner) ApplyOrbitUpdate(ctx context.Context, actor string, satID int, shiftSec float64) (domain.Satellite, error) {
	if err := requireActor(actor); err != nil {
		return domain.Satellite{}, err
	}
	if math.Abs(shiftSec) > 600 || shiftSec == 0 {
		return domain.Satellite{}, invalid("along-track shift must be non-zero and within ±600 s")
	}
	w, ok := p.sats.(ElementsWriter)
	if !ok {
		return domain.Satellite{}, invalid("the satellite data source is read-only (live CelesTrak data)")
	}
	sat, err := p.sats.Get(ctx, satID)
	if err != nil {
		return domain.Satellite{}, err
	}
	moved, err := domain.ShiftAlongTrack(sat, shiftSec)
	if err != nil {
		return domain.Satellite{}, err
	}
	if err := w.UpdateElements(ctx, moved); err != nil {
		return domain.Satellite{}, err
	}
	return moved, nil
}

// externalCommitments returns activities of other registered plans that are
// still ahead and overlap this plan's window. Plans in the same revision
// lineage are excluded: a revision replaces its ancestors when registered.
func (p *Planner) externalCommitments(ctx context.Context, plan domain.Plan, now time.Time) ([]domain.ExternalActivity, error) {
	all, err := p.plans.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]domain.Plan, len(all))
	for _, q := range all {
		byID[q.ID] = q
	}
	root := func(q domain.Plan) string {
		for i := 0; i < 50 && q.ParentID != ""; i++ {
			parent, ok := byID[q.ParentID]
			if !ok {
				break
			}
			q = parent
		}
		return q.ID
	}
	mine := root(plan)
	var out []domain.ExternalActivity
	for _, q := range all {
		if q.ID == plan.ID || q.Status != domain.PlanRegistered || root(q) == mine {
			continue
		}
		for _, a := range q.Activities {
			if a.End.After(now) && a.End.After(plan.Start) && a.Start.Before(plan.End) {
				out = append(out, domain.ExternalActivity{PlanID: q.ID, Activity: a})
			}
		}
	}
	return out, nil
}
