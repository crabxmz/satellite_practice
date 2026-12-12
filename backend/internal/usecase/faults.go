package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

// --- faults --------------------------------------------------------------------

// FaultRequest declares a fault, either injected for training or reported
// by monitoring.
type FaultRequest struct {
	Kind        domain.FaultKind
	SatelliteID int
	StationID   string
	From        time.Time
	// Duration is the expected length. Zero means open-ended: the fault lasts
	// until an operator resolves it (typical for safe mode and payload faults).
	Duration  time.Duration
	Magnitude float64
	Reason    string
}

// Faults returns the fault log, newest first.
func (p *Planner) Faults(ctx context.Context) ([]domain.Fault, error) {
	list, err := p.faults.List(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(list, func(a, b domain.Fault) int { return b.From.Compare(a.From) })
	return list, nil
}

// InjectFault records a fault after checking it against the catalog. An
// ephemeris error is applied immediately as new orbital elements.
func (p *Planner) InjectFault(ctx context.Context, actor string, req FaultRequest) (domain.Fault, error) {
	if err := requireActor(actor); err != nil {
		return domain.Fault{}, err
	}
	spec, ok := domain.Spec(req.Kind)
	if !ok {
		return domain.Fault{}, invalid("unknown fault kind %q", req.Kind)
	}
	now := p.now().UTC()
	if req.From.IsZero() {
		req.From = now
	}
	req.From = req.From.UTC().Truncate(time.Second)
	if req.From.Before(now.Add(-time.Minute)) {
		return domain.Fault{}, invalid("a fault cannot start in the past: the past is what telemetry reported")
	}
	if req.Duration < 0 || req.Duration > 72*time.Hour {
		return domain.Fault{}, invalid("duration must be between 0 (open-ended) and 72h")
	}
	f := domain.Fault{Kind: req.Kind, From: req.From, Reason: strings.TrimSpace(req.Reason), CreatedBy: actor}
	if req.Duration > 0 {
		f.To = f.From.Add(req.Duration)
	}
	switch spec.Scope {
	case domain.ScopeStation:
		if _, err := p.stations.Get(ctx, req.StationID); err != nil {
			return domain.Fault{}, err
		}
		f.StationID = req.StationID
	case domain.ScopeSatellite:
		if _, err := p.sats.Get(ctx, req.SatelliteID); err != nil {
			return domain.Fault{}, err
		}
		f.SatelliteID = req.SatelliteID
	}
	if spec.MagnitudeLabel != "" {
		f.Magnitude = req.Magnitude
		if f.Magnitude == 0 {
			f.Magnitude = spec.MagnitudeDefault
		}
		if f.Magnitude < spec.MagnitudeMin || f.Magnitude > spec.MagnitudeMax {
			return domain.Fault{}, invalid("%s must be between %g and %g %s", spec.MagnitudeLabel, spec.MagnitudeMin, spec.MagnitudeMax, spec.MagnitudeUnit)
		}
	}
	if spec.Instant {
		f.From, f.To = now, now
		if _, err := p.ApplyOrbitUpdate(ctx, actor, f.SatelliteID, f.Magnitude); err != nil {
			return domain.Fault{}, err
		}
	}
	if f.Reason == "" {
		f.Reason = "injected by " + actor
	}
	return p.faults.Add(ctx, f)
}

// ResolveFault closes a fault: the runbook is done (station back, safe mode
// exited, clock synchronised). Announced faults that have not started yet
// are cancelled.
func (p *Planner) ResolveFault(ctx context.Context, actor, id string) (domain.Fault, error) {
	if err := requireActor(actor); err != nil {
		return domain.Fault{}, err
	}
	f, err := p.faults.Get(ctx, id)
	if err != nil {
		return domain.Fault{}, err
	}
	if spec, _ := domain.Spec(f.Kind); spec.Instant {
		return domain.Fault{}, fmt.Errorf("%w: an orbit update is applied, not resolved; revise affected plans", domain.ErrInvalidState)
	}
	return p.faults.Resolve(ctx, id, actor, p.now().UTC())
}

// Outages lists unresolved ground station outages (a view over the fault log).
func (p *Planner) Outages(ctx context.Context) ([]domain.Outage, error) {
	list, err := p.faults.List(ctx)
	if err != nil {
		return nil, err
	}
	now := p.now().UTC()
	var open []domain.Fault
	for _, f := range list {
		if end := f.End(); end.IsZero() || end.After(now) {
			open = append(open, f)
		}
	}
	return domain.OutagesOf(open), nil
}

// AddOutage declares a station unavailable: a station_outage fault.
func (p *Planner) AddOutage(ctx context.Context, actor, stationID string, from, to time.Time, reason string) (domain.Outage, error) {
	if !to.After(from) {
		return domain.Outage{}, invalid("outage must last between 0 and 72h")
	}
	if strings.TrimSpace(reason) == "" {
		reason = "unspecified"
	}
	f, err := p.InjectFault(ctx, actor, FaultRequest{Kind: domain.FaultStationOutage, StationID: stationID, From: from, Duration: to.Sub(from), Reason: reason})
	if err != nil {
		return domain.Outage{}, err
	}
	return domain.OutagesOf([]domain.Fault{f})[0], nil
}

// RemoveOutage clears an outage by resolving its fault.
func (p *Planner) RemoveOutage(ctx context.Context, actor, id string) error {
	_, err := p.ResolveFault(ctx, actor, id)
	if errors.Is(err, domain.ErrFaultResolved) {
		return nil // already over: clearing is idempotent
	}
	return err
}

// Spacecraft returns telemetry summaries for the whole fleet.
func (p *Planner) Spacecraft(ctx context.Context) ([]domain.SpacecraftState, error) {
	sats, err := p.sats.List(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]int, len(sats))
	for i, s := range sats {
		ids[i] = s.NoradID
	}
	return p.control.Spacecraft(ctx, ids)
}

// --- registration outbox and reconciliation ---------------------------------

// ReconcileRegistrations resolves registrations left in flight and repairs
// revision lineage. It runs periodically in the background and is safe to run
// at any time:
//
//   - A plan with an outbox entry is looked up in the control system. If it
//     is there (the earlier call succeeded but recording failed), it is
//     marked registered. If not, it is re-checked and retried; if it is no
//     longer valid, the entry is abandoned with an audit record.
//   - A registered revision whose parent is not yet marked superseded gets
//     its parent fixed.
func (p *Planner) ReconcileRegistrations(ctx context.Context) (resolved int, err error) {
	p.commit.Lock()
	defer p.commit.Unlock()
	plans, err := p.plans.List(ctx)
	if err != nil {
		return 0, err
	}
	for _, pl := range plans {
		switch {
		case pl.Status == domain.PlanApproved && pl.Pending != nil:
			regID, found, err := p.control.Lookup(ctx, pl.ID, pl.Pending.Checksum)
			if err != nil {
				continue // still unreachable; try again next round
			}
			if found {
				if _, err := p.completeRegistration(ctx, pl.ID, regID, pl.Pending.RequestedBy); err == nil {
					resolved++
				}
				continue
			}
			if err := p.preRegistrationChecks(ctx, pl); err != nil {
				p.abandon(ctx, pl.ID, err)
				resolved++
				continue
			}
			if _, err := p.deliver(ctx, pl); err == nil {
				resolved++
			}
		case pl.Status == domain.PlanRegistered && pl.ParentID != "":
			if err := p.supersedeParent(ctx, pl, pl.RegisteredBy); err == nil {
				resolved++
			}
		}
	}
	return resolved, nil
}

// deliver sends a plan whose outbox entry is recorded to the control system
// and records the outcome.
func (p *Planner) deliver(ctx context.Context, plan domain.Plan) (PlanView, error) {
	req := RegistrationRequest{PlanID: plan.ID, Commands: plan.Commands, Checksum: plan.CommandChecksum, Uplinks: domain.Batches(plan, plan.Commands)}
	if plan.ParentID != "" {
		if parent, err := p.plans.Get(ctx, plan.ParentID); err == nil && parent.RegistrationID != "" && parent.Status != domain.PlanSuperseded {
			req.Replaces = parent.RegistrationID
			for _, a := range plan.Activities {
				if a.Locked {
					req.KeepActivities = append(req.KeepActivities, a.ID)
				}
			}
		}
	}
	actor := plan.Pending.RequestedBy
	now := p.now().UTC()
	regID, err := p.control.Register(ctx, req)
	if err != nil {
		if errors.Is(err, domain.ErrControlSystemUnavailable) {
			updated, uerr := p.plans.Update(ctx, plan.ID, -1, func(pl *domain.Plan) error {
				if pl.Pending == nil {
					return nil
				}
				pl.Pending.Attempts++
				pl.Pending.LastError, pl.Pending.LastAttempt = err.Error(), now
				if pl.Pending.Attempts == 1 {
					pl.Audit = append(pl.Audit, domain.AuditEntry{Time: now, Actor: actor, Action: "registration_queued", Detail: err.Error(), Version: pl.Version})
				}
				return nil
			})
			if uerr != nil {
				return PlanView{}, uerr
			}
			v, verr := p.view(ctx, updated)
			if verr != nil {
				return PlanView{}, verr
			}
			return v, fmt.Errorf("%w: %v; it will be retried automatically", domain.ErrRegistrationQueued, err)
		}
		p.abandon(ctx, plan.ID, err)
		return PlanView{}, fmt.Errorf("%w: %v", domain.ErrRegistrationRejected, err)
	}
	return p.completeRegistration(ctx, plan.ID, regID, actor)
}

// abandon clears an outbox entry that will not be delivered.
func (p *Planner) abandon(ctx context.Context, planID string, cause error) {
	now := p.now().UTC()
	_, _ = p.plans.Update(ctx, planID, -1, func(pl *domain.Plan) error {
		if pl.Pending == nil {
			return nil
		}
		actor := pl.Pending.RequestedBy
		pl.Pending = nil
		pl.Audit = append(pl.Audit, domain.AuditEntry{Time: now, Actor: actor, Action: "registration_rejected", Detail: cause.Error(), Version: pl.Version})
		return nil
	})
}

// completeRegistration records a successful registration (idempotently) and
// supersedes the parent.
func (p *Planner) completeRegistration(ctx context.Context, planID, regID, actor string) (PlanView, error) {
	updated, err := p.plans.Update(ctx, planID, -1, func(pl *domain.Plan) error {
		if pl.Status == domain.PlanRegistered && pl.RegistrationID == regID {
			return nil
		}
		return pl.MarkRegistered(actor, p.now().UTC(), regID)
	})
	if err != nil {
		return PlanView{}, err
	}
	if err := p.supersedeParent(ctx, updated, actor); err != nil {
		return PlanView{}, fmt.Errorf("registered as %s, but marking the replaced plan superseded failed (the reconciler will retry): %w", regID, err)
	}
	return p.view(ctx, updated)
}

func (p *Planner) supersedeParent(ctx context.Context, plan domain.Plan, actor string) error {
	if plan.ParentID == "" {
		return nil
	}
	_, err := p.plans.Update(ctx, plan.ParentID, -1, func(parent *domain.Plan) error {
		if parent.Status == domain.PlanRegistered || parent.Status == domain.PlanApproved {
			parent.Status = domain.PlanSuperseded
			parent.Pending = nil
			parent.Version++
			parent.Audit = append(parent.Audit, domain.AuditEntry{Time: p.now().UTC(), Actor: actor, Action: "superseded", Detail: "replaced by " + plan.ID, Version: parent.Version})
		}
		return nil
	})
	return err
}

// --- alerts --------------------------------------------------------------------

// Alert is an attention item raised by the background monitor, so problems
// are noticed even when nobody has the Operations view open.
type Alert struct {
	ID          int
	Time        time.Time
	PlanID      string
	Severity    domain.Severity
	Code        string
	Message     string
	FaultID     string
	ActivityIDs []string
	AckedBy     string
	AckedAt     time.Time
}

type alertLog struct {
	mu   sync.Mutex
	seq  int
	list []Alert
	keys map[string]bool
}

// ScanAlerts reconciles every registered plan and raises an alert for each
// new attention item. It returns the alerts it raised.
func (p *Planner) ScanAlerts(ctx context.Context) ([]Alert, error) {
	plans, err := p.plans.List(ctx)
	if err != nil {
		return nil, err
	}
	now := p.now().UTC()
	var raised []Alert
	for _, pl := range plans {
		if pl.Status != domain.PlanRegistered {
			continue
		}
		ex, err := p.Execution(ctx, pl.ID)
		if err != nil {
			continue
		}
		for _, a := range ex.Report.Attention {
			key := pl.ID + "|" + a.Code + "|" + a.FaultID + "|" + strings.Join(a.ActivityIDs, ",")
			p.alerts.mu.Lock()
			if p.alerts.keys == nil {
				p.alerts.keys = map[string]bool{}
			}
			if !p.alerts.keys[key] {
				p.alerts.keys[key] = true
				p.alerts.seq++
				al := Alert{ID: p.alerts.seq, Time: now, PlanID: pl.ID, Severity: a.Severity, Code: a.Code, Message: a.Message, FaultID: a.FaultID, ActivityIDs: a.ActivityIDs}
				p.alerts.list = append(p.alerts.list, al)
				raised = append(raised, al)
			}
			p.alerts.mu.Unlock()
		}
	}
	return raised, nil
}

// Alerts returns alerts newer than afterID, newest first.
func (p *Planner) Alerts(afterID int) []Alert {
	p.alerts.mu.Lock()
	defer p.alerts.mu.Unlock()
	var out []Alert
	for i := len(p.alerts.list) - 1; i >= 0; i-- {
		if p.alerts.list[i].ID > afterID {
			out = append(out, p.alerts.list[i])
		}
	}
	return out
}

// AckAlert records that an operator has seen an alert.
func (p *Planner) AckAlert(actor string, id int) (Alert, error) {
	if err := requireActor(actor); err != nil {
		return Alert{}, err
	}
	p.alerts.mu.Lock()
	defer p.alerts.mu.Unlock()
	for i := range p.alerts.list {
		if p.alerts.list[i].ID == id {
			if p.alerts.list[i].AckedBy == "" {
				p.alerts.list[i].AckedBy, p.alerts.list[i].AckedAt = actor, p.now().UTC()
			}
			return p.alerts.list[i], nil
		}
	}
	return Alert{}, fmt.Errorf("alert %d: %w", id, domain.ErrNotFound)
}
