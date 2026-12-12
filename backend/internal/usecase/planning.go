package usecase

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

// PlanRepository stores plans. Update must apply fn atomically and only if
// the stored version equals expectedVersion (compare-and-swap). This is
// what makes concurrent edits by several operators safe. A negative
// expectedVersion skips the check (internal bookkeeping only).
type PlanRepository interface {
	Create(ctx context.Context, p domain.Plan) (domain.Plan, error)
	Get(ctx context.Context, id string) (domain.Plan, error)
	List(ctx context.Context) ([]domain.Plan, error)
	Update(ctx context.Context, id string, expectedVersion int, fn func(*domain.Plan) error) (domain.Plan, error)
}

// TargetRepository provides customer imaging orders.
type TargetRepository interface {
	List(ctx context.Context) ([]domain.Target, error)
	Get(ctx context.Context, id string) (domain.Target, error)
	Add(ctx context.Context, t domain.Target) (domain.Target, error)
}

// RegistrationRequest is what the planning subsystem hands to the satellite
// control system: the frozen commands, the uplink passes that carry them,
// and, for a revision, which registration it replaces and which of that
// registration's activities are already committed and must be kept.
type RegistrationRequest struct {
	PlanID         string
	Commands       []domain.Command
	Checksum       string
	Uplinks        []domain.UplinkBatch
	Replaces       string
	KeepActivities []string
}

// ControlSystem is the satellite control system. It accepts command
// sequences, uplinks them in the scheduled passes and reports what the
// spacecraft acknowledged and executed.
type ControlSystem interface {
	// Register queues a sequence. It is idempotent per (plan, checksum) and
	// returns domain.ErrControlSystemUnavailable on transient failure.
	Register(ctx context.Context, req RegistrationRequest) (registrationID string, err error)
	Status(ctx context.Context, registrationID string) (domain.ExecutionStatus, error)
	// Lookup finds an earlier registration of the same plan and checksum,
	// used to resolve outbox entries after a crash or outage.
	Lookup(ctx context.Context, planID, checksum string) (registrationID string, found bool, err error)
	// Spacecraft reports the latest telemetry summary per satellite.
	Spacecraft(ctx context.Context, satellites []int) ([]domain.SpacecraftState, error)
}

// FaultRepository is the operations fault log.
type FaultRepository interface {
	List(ctx context.Context) ([]domain.Fault, error)
	Get(ctx context.Context, id string) (domain.Fault, error)
	Add(ctx context.Context, f domain.Fault) (domain.Fault, error)
	Resolve(ctx context.Context, id, by string, at time.Time) (domain.Fault, error)
}

// ElementsWriter is implemented by satellite repositories that accept new
// orbital elements (an orbit determination update).
type ElementsWriter interface {
	UpdateElements(ctx context.Context, sat domain.Satellite) error
}

// Planner implements the operation planning use cases.
type Planner struct {
	*Service
	targets TargetRepository
	plans   PlanRepository
	control ControlSystem
	faults  FaultRepository
	commit  sync.Mutex // serialises registrations: see Register
	alerts  alertLog
	limits  domain.SpacecraftLimits
	newID   func() string
}

// NewPlanner builds the planning service on top of the tracking service.
func NewPlanner(svc *Service, targets TargetRepository, plans PlanRepository, control ControlSystem, faults FaultRepository, limits domain.SpacecraftLimits) *Planner {
	return &Planner{Service: svc, targets: targets, plans: plans, control: control, faults: faults, limits: limits, newID: randomID}
}

func randomID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "A-" + strings.ToUpper(hex.EncodeToString(b))
}

// Limits returns the spacecraft limits used for validation.
func (p *Planner) Limits() domain.SpacecraftLimits { return p.limits }

// Targets lists customer orders.
func (p *Planner) Targets(ctx context.Context) ([]domain.Target, error) { return p.targets.List(ctx) }

// --- opportunities -------------------------------------------------------------

// Opportunity is a window when a satellite can image a target with an
// acceptable radar incidence angle.
type Opportunity struct {
	SatelliteID   int
	SatelliteName string
	TargetID      string
	Start, End    time.Time
	// Incidence at the start and end of the window. A rising pass goes from
	// steep to shallow. The UI shows the range.
	IncidenceStartDeg, IncidenceEndDeg float64
	// BestIncidenceDeg is the steepest (smallest) incidence in the window,
	// reached near closest approach. Steeper means better range resolution.
	BestIncidenceDeg float64
	// Suggested is a ready-to-add acquisition in the middle of the window.
	SuggestedStart, SuggestedEnd time.Time
}

// Opportunities returns imaging windows for one target over [start, start+d].
// Each satellite is searched concurrently.
func (p *Planner) Opportunities(ctx context.Context, targetID string, start time.Time, d time.Duration) ([]Opportunity, error) {
	if d <= 0 || d > 3*24*time.Hour {
		return nil, invalid("duration must be between 0 and 72h")
	}
	target, err := p.targets.Get(ctx, targetID)
	if err != nil {
		return nil, err
	}
	sats, err := p.sats.List(ctx)
	if err != nil {
		return nil, err
	}
	start = start.UTC().Truncate(time.Second)
	results := make([][]Opportunity, len(sats))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(p.workers)
	for i, sat := range sats {
		g.Go(func() error {
			orbit, err := p.prop.Prepare(sat)
			if err != nil {
				return err
			}
			opps, err := p.accessWindows(gctx, orbit, sat, target, start, start.Add(d))
			results[i] = opps
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	var all []Opportunity
	for _, r := range results {
		all = append(all, r...)
	}
	slices.SortFunc(all, func(a, b Opportunity) int { return a.Start.Compare(b.Start) })
	return all, nil
}

func incidenceAt(orbit Orbit, t time.Time, target domain.Target) (float64, error) {
	la, err := orbit.LookAnglesAt(t, domain.GroundStation{Location: target.Location})
	if err != nil {
		return 0, err
	}
	// For a radar looking down at flat ground, the incidence angle is the
	// complement of the elevation angle seen from the target.
	return 90 - la.ElevationDeg, nil
}

func (p *Planner) accessWindows(ctx context.Context, orbit Orbit, sat domain.Satellite, target domain.Target, start, end time.Time) ([]Opportunity, error) {
	lo, hi := p.limits.MinIncidenceDeg, p.limits.MaxIncidenceDeg
	// margin > 0 ⇔ incidence inside [lo, hi].
	margin := func(t time.Time) (float64, error) {
		inc, err := incidenceAt(orbit, t, target)
		if err != nil {
			return 0, err
		}
		return min(inc-lo, hi-inc), nil
	}
	const step = 10 * time.Second
	var out []Opportunity
	var winStart time.Time
	prevT := start
	prevM, err := margin(start)
	if err != nil {
		return nil, err
	}
	if prevM > 0 {
		winStart = start
	}
	for t := start.Add(step); !t.After(end); t = t.Add(step) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m, err := margin(t)
		if err != nil {
			return nil, err
		}
		if prevM <= 0 && m > 0 {
			if winStart, err = bisect(margin, prevT, t); err != nil {
				return nil, err
			}
		} else if prevM > 0 && m <= 0 && !winStart.IsZero() {
			winEnd, err := bisect(margin, prevT, t)
			if err != nil {
				return nil, err
			}
			if o, ok, err := p.makeOpportunity(orbit, sat, target, winStart, winEnd.Add(-time.Second)); err != nil {
				return nil, err
			} else if ok {
				out = append(out, o)
			}
			winStart = time.Time{}
		}
		prevT, prevM = t, m
	}
	return out, nil
}

func (p *Planner) makeOpportunity(orbit Orbit, sat domain.Satellite, target domain.Target, s, e time.Time) (Opportunity, bool, error) {
	if e.Sub(s) < p.limits.MinImaging {
		return Opportunity{}, false, nil
	}
	i0, err := incidenceAt(orbit, s, target)
	if err != nil {
		return Opportunity{}, false, err
	}
	i1, err := incidenceAt(orbit, e, target)
	if err != nil {
		return Opportunity{}, false, err
	}
	best, bestT := min(i0, i1), s
	for t := s; !t.After(e); t = t.Add(5 * time.Second) {
		inc, err := incidenceAt(orbit, t, target)
		if err != nil {
			return Opportunity{}, false, err
		}
		if inc < best {
			best, bestT = inc, t
		}
	}
	// Centre the suggested acquisition on the best geometry, kept inside the window.
	dur := min(30*time.Second, e.Sub(s))
	sugStart := bestT.Add(-dur / 2).Truncate(time.Second)
	if sugStart.Add(dur).After(e) {
		sugStart = e.Add(-dur).Truncate(time.Second)
	}
	if sugStart.Before(s) {
		sugStart = s
	}
	return Opportunity{
		SatelliteID: sat.NoradID, SatelliteName: sat.Name, TargetID: target.ID,
		Start: s, End: e, IncidenceStartDeg: i0, IncidenceEndDeg: i1, BestIncidenceDeg: best,
		SuggestedStart: sugStart, SuggestedEnd: sugStart.Add(dur),
	}, true, nil
}

// --- reading & validating ----------------------------------------------------

// PlanView is a plan with its validation result and the contact windows in
// its time range, which is everything the planning UI needs in one response.
type PlanView struct {
	Plan     domain.Plan
	Report   domain.ValidationReport
	Contacts []domain.Pass
}

// ListPlans returns all plans, newest first.
func (p *Planner) ListPlans(ctx context.Context) ([]domain.Plan, error) {
	plans, err := p.plans.List(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(plans, func(a, b domain.Plan) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return plans, nil
}

// GetPlan loads a plan and validates it against the current orbit data.
func (p *Planner) GetPlan(ctx context.Context, id string) (PlanView, error) {
	plan, err := p.plans.Get(ctx, id)
	if err != nil {
		return PlanView{}, err
	}
	return p.view(ctx, plan)
}

func (p *Planner) view(ctx context.Context, plan domain.Plan) (PlanView, error) {
	in, err := p.validationInput(ctx, plan)
	if err != nil {
		return PlanView{}, err
	}
	return PlanView{Plan: plan, Report: domain.Validate(in), Contacts: in.Contacts}, nil
}

func (p *Planner) validationInput(ctx context.Context, plan domain.Plan) (domain.ValidationInput, error) {
	in := domain.ValidationInput{
		Plan: plan, Now: p.now().UTC(), Limits: p.limits,
		Satellites: map[int]domain.Satellite{}, Stations: map[string]domain.GroundStation{},
		Targets: map[string]domain.Target{}, Incidence: map[string]domain.IncidenceRange{},
	}
	sats, err := p.sats.List(ctx)
	if err != nil {
		return in, err
	}
	for _, s := range sats {
		in.Satellites[s.NoradID] = s
	}
	stations, err := p.stations.List(ctx)
	if err != nil {
		return in, err
	}
	for _, s := range stations {
		in.Stations[s.ID] = s
	}
	targets, err := p.targets.List(ctx)
	if err != nil {
		return in, err
	}
	for _, t := range targets {
		in.Targets[t.ID] = t
	}

	if in.Contacts, err = p.PredictPasses(ctx, PassRequest{Start: plan.Start, Duration: plan.End.Sub(plan.Start)}); err != nil {
		return in, err
	}
	if in.Faults, err = p.faults.List(ctx); err != nil {
		return in, err
	}
	in.Outages = domain.OutagesOf(in.Faults)
	// A plan running now or soon starts from the recorder fill in telemetry:
	// drafts so they plan for data already on board, and approval,
	// registration and execution so a downlink that failed in the meantime
	// is noticed before the next acquisition overflows the recorder.
	if plan.Start.Before(in.Now.Add(2*time.Hour)) && plan.End.After(in.Now) {
		ids := make([]int, 0, len(sats))
		for _, s := range sats {
			ids = append(ids, s.NoradID)
		}
		if states, err := p.control.Spacecraft(ctx, ids); err == nil {
			in.InitialStorageMB = map[int]float64{}
			in.StorageAsOf = in.Now
			for _, st := range states {
				// Stale telemetry (control system outage) is as of its last report.
				if st.AsOf.Before(in.StorageAsOf) && !st.AsOf.IsZero() {
					in.StorageAsOf = st.AsOf
				}
				if st.StorageMB > 0 {
					in.InitialStorageMB[st.SatelliteID] = st.StorageMB
				}
			}
		}
	}
	if in.External, err = p.externalCommitments(ctx, plan, in.Now); err != nil {
		return in, err
	}

	// Incidence over each acquisition, sampled every 5 s.
	orbits := map[int]Orbit{}
	for _, a := range plan.Activities {
		if a.Type != domain.ActivityImaging {
			continue
		}
		sat, ok1 := in.Satellites[a.SatelliteID]
		tgt, ok2 := in.Targets[a.TargetID]
		if !ok1 || !ok2 || !a.End.After(a.Start) {
			continue
		}
		orbit, ok := orbits[sat.NoradID]
		if !ok {
			if orbit, err = p.prop.Prepare(sat); err != nil {
				return in, err
			}
			orbits[sat.NoradID] = orbit
		}
		r := domain.IncidenceRange{MinDeg: 180, MaxDeg: -180, Visible: true}
		for t := a.Start; ; t = t.Add(5 * time.Second) {
			if t.After(a.End) {
				t = a.End
			}
			inc, err := incidenceAt(orbit, t, tgt)
			if err != nil {
				return in, err
			}
			r.MinDeg, r.MaxDeg = min(r.MinDeg, inc), max(r.MaxDeg, inc)
			if inc >= 90 {
				r.Visible = false
			}
			if !t.Before(a.End) {
				break
			}
		}
		in.Incidence[a.ID] = r
	}
	return in, nil
}

// --- editing -----------------------------------------------------------------

// CreatePlan starts an empty draft for [start, start+d].
func (p *Planner) CreatePlan(ctx context.Context, actor, name string, start time.Time, d time.Duration) (PlanView, error) {
	if err := requireActor(actor); err != nil {
		return PlanView{}, err
	}
	if d < time.Hour || d > 3*24*time.Hour {
		return PlanView{}, invalid("plan length must be between 1h and 72h")
	}
	if strings.TrimSpace(name) == "" {
		name = "Operation plan " + start.UTC().Format("2006-01-02 15:04Z")
	}
	now := p.now().UTC()
	plan := domain.Plan{
		Name: strings.TrimSpace(name), Revision: 1,
		Start: start.UTC().Truncate(time.Minute), Status: domain.PlanDraft, Version: 1,
		CreatedBy: actor, CreatedAt: now, UpdatedBy: actor, UpdatedAt: now, Contributors: []string{actor},
		Audit: []domain.AuditEntry{{Time: now, Actor: actor, Action: "created", Version: 1}},
	}
	plan.End = plan.Start.Add(d)
	created, err := p.plans.Create(ctx, plan)
	if err != nil {
		return PlanView{}, err
	}
	return p.view(ctx, created)
}

// NewActivity is the input for adding an activity.
type NewActivity struct {
	Type        domain.ActivityType
	SatelliteID int
	Start, End  time.Time
	TargetID    string
	Mode        domain.ImagingMode
	StationID   string
}

// AddActivities adds one or more activities in a single versioned edit.
// Constraint violations are allowed in a draft (they show up in validation).
// Malformed input is rejected.
func (p *Planner) AddActivities(ctx context.Context, actor, planID string, version int, items []NewActivity) (PlanView, error) {
	if err := requireActor(actor); err != nil {
		return PlanView{}, err
	}
	if len(items) == 0 || len(items) > 200 {
		return PlanView{}, invalid("provide between 1 and 200 activities")
	}
	acts := make([]domain.Activity, len(items))
	for i, n := range items {
		a := domain.Activity{ID: p.newID(), Type: n.Type, SatelliteID: n.SatelliteID, Start: n.Start.UTC().Truncate(time.Second), End: n.End.UTC().Truncate(time.Second)}
		switch n.Type {
		case domain.ActivityImaging:
			if n.TargetID == "" {
				return PlanView{}, invalid("activity %d: imaging needs a target", i)
			}
			a.TargetID, a.Mode = n.TargetID, n.Mode
			if a.Mode == "" {
				a.Mode = domain.ModeStripmap
			}
			if a.Mode != domain.ModeStripmap && a.Mode != domain.ModeSpotlight {
				return PlanView{}, invalid("activity %d: unknown imaging mode %q", i, n.Mode)
			}
		case domain.ActivityDownlink, domain.ActivityUplink:
			if n.StationID == "" {
				return PlanView{}, invalid("activity %d: %s needs a station", i, n.Type)
			}
			a.StationID = n.StationID
		default:
			return PlanView{}, invalid("activity %d: type must be imaging, downlink or uplink", i)
		}
		if !a.End.After(a.Start) {
			return PlanView{}, invalid("activity %d: end must be after start", i)
		}
		acts[i] = a
	}
	return p.edit(ctx, actor, planID, version, func(plan *domain.Plan) (string, string, error) {
		plan.Activities = append(plan.Activities, acts...)
		return "activities_added", describe(acts), nil
	})
}

// MoveActivity changes an activity's start and end. This is how the UI's
// drag-to-reschedule is persisted.
func (p *Planner) MoveActivity(ctx context.Context, actor, planID string, version int, activityID string, start, end time.Time) (PlanView, error) {
	if err := requireActor(actor); err != nil {
		return PlanView{}, err
	}
	start, end = start.UTC().Truncate(time.Second), end.UTC().Truncate(time.Second)
	if !end.After(start) {
		return PlanView{}, invalid("end must be after start")
	}
	return p.edit(ctx, actor, planID, version, func(plan *domain.Plan) (string, string, error) {
		a, ok := plan.Activity(activityID)
		if !ok {
			return "", "", fmt.Errorf("activity %s: %w", activityID, domain.ErrNotFound)
		}
		if a.Locked {
			return "", "", fmt.Errorf("%w: activity %s is already committed on board", domain.ErrInvalidState, a.ID)
		}
		detail := fmt.Sprintf("%s %s: %s–%s → %s–%s", a.ID, a.Type,
			a.Start.Format("15:04:05"), a.End.Format("15:04:05"), start.Format("15:04:05"), end.Format("15:04:05"))
		a.Start, a.End = start, end
		return "activity_moved", detail, nil
	})
}

// DeleteActivity removes an activity from a draft.
func (p *Planner) DeleteActivity(ctx context.Context, actor, planID string, version int, activityID string) (PlanView, error) {
	if err := requireActor(actor); err != nil {
		return PlanView{}, err
	}
	return p.edit(ctx, actor, planID, version, func(plan *domain.Plan) (string, string, error) {
		i := slices.IndexFunc(plan.Activities, func(a domain.Activity) bool { return a.ID == activityID })
		if i < 0 {
			return "", "", fmt.Errorf("activity %s: %w", activityID, domain.ErrNotFound)
		}
		removed := plan.Activities[i]
		if removed.Locked {
			return "", "", fmt.Errorf("%w: activity %s is already committed on board", domain.ErrInvalidState, removed.ID)
		}
		plan.Activities = slices.Delete(plan.Activities, i, i+1)
		return "activity_deleted", describe([]domain.Activity{removed}), nil
	})
}

func (p *Planner) edit(ctx context.Context, actor, planID string, version int, fn func(*domain.Plan) (action, detail string, err error)) (PlanView, error) {
	now := p.now().UTC()
	updated, err := p.plans.Update(ctx, planID, version, func(plan *domain.Plan) error {
		if err := plan.RequireDraft(); err != nil {
			return err
		}
		action, detail, err := fn(plan)
		if err != nil {
			return err
		}
		plan.SortActivities()
		plan.Touch(actor, now, action, detail)
		return nil
	})
	if err != nil {
		return PlanView{}, err
	}
	return p.view(ctx, updated)
}

func describe(acts []domain.Activity) string {
	parts := make([]string, len(acts))
	for i, a := range acts {
		what := a.TargetID
		if a.IsGroundContact() {
			what = a.StationID
		}
		parts[i] = fmt.Sprintf("%s %s sat %d %s %s", a.ID, a.Type, a.SatelliteID, what, a.Start.Format("15:04:05Z"))
	}
	return strings.Join(parts, "; ")
}

func requireActor(actor string) error {
	if strings.TrimSpace(actor) == "" {
		return invalid("operator name is required (X-Operator header)")
	}
	return nil
}

// --- automation --------------------------------------------------------------

// Proposal is a suggested activity with the reason it was suggested.
// Proposals are never applied automatically: the operator reviews them and
// accepts them through AddActivities.
type Proposal struct {
	Activity domain.Activity
	Reason   string
}

// ProposeContacts books the ground contacts a plan needs and returns them
// as proposals (nothing is applied):
//
//  1. Downlinks. In contact order, each satellite with data on board gets
//     the next free antenna for just long enough to empty its recorder.
//  2. Uplinks. Every activity whose commands no uplink delivers in time gets
//     the latest feasible commanding pass before its deadline, so the batch
//     is as fresh as possible.
//
// Both steps avoid slew conflicts, antenna conflicts and station outages.
func (p *Planner) ProposeContacts(ctx context.Context, planID string) ([]Proposal, error) {
	plan, err := p.plans.Get(ctx, planID)
	if err != nil {
		return nil, err
	}
	if err := plan.RequireDraft(); err != nil {
		return nil, err
	}
	in, err := p.validationInput(ctx, plan)
	if err != nil {
		return nil, err
	}
	lim := p.limits
	earliest := in.Now.Add(lim.CommandLeadTime)
	const edge = 30 * time.Second // keep away from the elevation mask where the link is weakest

	work := plan.Clone()
	external := make([]domain.Activity, len(in.External))
	for i, x := range in.External {
		external[i] = x.Activity
	}
	busy := func() []domain.Activity { return append(slices.Clone(work.Activities), external...) }
	add := func(a domain.Activity) {
		work.Activities = append(work.Activities, a)
		work.SortActivities()
	}
	var proposals []Proposal

	// 1. Downlinks.
	for _, c := range in.Contacts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start, end := c.AOS.Add(edge), c.LOS.Add(-edge)
		if start.Before(earliest) || end.Sub(start) < lim.MinDownlink {
			continue
		}
		in.Plan = work
		stored := storageAt(domain.Validate(in).Storage, c.SatelliteID, start)
		if stored <= 0 {
			continue
		}
		need := time.Duration((stored/lim.DownlinkRateMBps)*float64(time.Second)) + 20*time.Second
		end = minTime(end, start.Add(max(need, lim.MinDownlink)))
		cand := domain.Activity{ID: p.newID(), Type: domain.ActivityDownlink, SatelliteID: c.SatelliteID, StationID: c.StationID, Start: start, End: end.Truncate(time.Second)}
		if conflicts(busy(), cand, lim.SlewMargin, in.Outages) {
			continue
		}
		add(cand)
		proposals = append(proposals, Proposal{
			Activity: cand,
			Reason:   fmt.Sprintf("drains %.1f GB from %s via %s (max el %.0f°)", min(stored, lim.DownlinkRateMBps*cand.Duration().Seconds())/1000, c.SatelliteName, c.StationName, c.MaxElevationDeg),
		})
	}

	// 2. Uplinks.
	uplinkLen := lim.MinUplink + 30*time.Second
	impossible := map[string]bool{}
	for guard := 0; guard < 500; guard++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var target *domain.Activity
		for _, a := range domain.UncoveredActivities(work.Activities, lim.UplinkMargin) {
			if !impossible[a.ID] {
				a := a
				target = &a
				break
			}
		}
		if target == nil {
			break
		}
		deadline := domain.FirstCommandTime(*target).Add(-lim.UplinkMargin)
		var chosen *domain.Activity
		var via domain.Pass
		// Latest contact first: the freshest batch that still makes the deadline.
		for i := len(in.Contacts) - 1; i >= 0; i-- {
			c := in.Contacts[i]
			if c.SatelliteID != target.SatelliteID {
				continue
			}
			lo, hi := c.AOS.Add(edge), minTime(c.LOS.Add(-edge), deadline)
			if lo.Before(earliest) {
				lo = earliest
			}
			if hi.Sub(lo) < uplinkLen {
				continue
			}
			cand := domain.Activity{ID: p.newID(), Type: domain.ActivityUplink, SatelliteID: c.SatelliteID, StationID: c.StationID,
				Start: hi.Add(-uplinkLen).Truncate(time.Second), End: hi.Truncate(time.Second)}
			if conflicts(busy(), cand, lim.SlewMargin, in.Outages) {
				continue
			}
			chosen, via = &cand, c
			break
		}
		if chosen == nil {
			impossible[target.ID] = true
			continue
		}
		add(*chosen)
		n := 0
		for _, a := range work.Activities {
			if domain.NeedsCommands(a) && domain.CarryingUplink(work.Activities, a, lim.UplinkMargin) == chosen.ID {
				n++
			}
		}
		proposals = append(proposals, Proposal{
			Activity: *chosen,
			Reason: fmt.Sprintf("commands %d activit%s on %s via %s; must be on board by %s", n, map[bool]string{true: "y", false: "ies"}[n == 1],
				via.SatelliteName, via.StationName, deadline.Format("15:04:05Z")),
		})
	}
	return proposals, nil
}

func conflicts(acts []domain.Activity, cand domain.Activity, slew time.Duration, outages []domain.Outage, faults ...domain.Fault) bool {
	// Avoid contacts that a known fault will spoil.
	for _, k := range []domain.FaultKind{domain.FaultSafeMode, domain.FaultUplinkLoss, domain.FaultSCSOutage, domain.FaultDownlinkDegraded} {
		if k == domain.FaultUplinkLoss || k == domain.FaultSCSOutage {
			if cand.Type != domain.ActivityUplink {
				continue
			}
		}
		if k == domain.FaultDownlinkDegraded && cand.Type != domain.ActivityDownlink {
			continue
		}
		if _, hit := domain.FaultsDuring(faults, k, cand.SatelliteID, cand.StationID, cand.Start, cand.End); hit {
			return true
		}
	}
	for _, a := range acts {
		if a.SatelliteID == cand.SatelliteID && !domain.CanShareTime(a, cand) && a.Overlaps(cand, slew) {
			return true
		}
		if a.IsGroundContact() && a.StationID == cand.StationID && a.SatelliteID != cand.SatelliteID && a.Overlaps(cand, 0) {
			return true
		}
	}
	for _, o := range outages {
		if o.Covers(cand.StationID, cand.Start, cand.End) {
			return true
		}
	}
	return false
}

// storageAt returns stored data at t from the simulated profile, using the
// last point at or before t. Points sit at activity edges, so this is exact
// at contact starts, which is where it is used.
func storageAt(profiles []domain.StorageProfile, satID int, t time.Time) float64 {
	for _, sp := range profiles {
		if sp.SatelliteID != satID {
			continue
		}
		v := 0.0
		for _, pt := range sp.Points {
			if pt.Time.After(t) {
				break
			}
			v = pt.UsedMB
		}
		return v
	}
	return 0
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// --- approval, registration, revisions ---------------------------------------

// Approve validates the plan at the given version, generates its command
// sequence and freezes it. The approver must not have edited this revision.
func (p *Planner) Approve(ctx context.Context, actor, planID string, version int) (PlanView, error) {
	if err := requireActor(actor); err != nil {
		return PlanView{}, err
	}
	plan, err := p.plans.Get(ctx, planID)
	if err != nil {
		return PlanView{}, err
	}
	if plan.Version != version {
		return PlanView{}, domain.ErrVersionConflict
	}
	in, err := p.validationInput(ctx, plan)
	if err != nil {
		return PlanView{}, err
	}
	report := domain.Validate(in)
	cmds, sum := domain.GenerateCommands(plan, in.Targets, in.Stations, p.limits)
	// Update re-checks the version, so a concurrent edit between validation
	// and approval cannot slip through unvalidated.
	updated, err := p.plans.Update(ctx, planID, version, func(pl *domain.Plan) error {
		return pl.Approve(actor, p.now().UTC(), report, cmds, sum)
	})
	if err != nil {
		return PlanView{}, err
	}
	return p.view(ctx, updated)
}

// Register sends the approved command sequence to the satellite control
// system. When a revision is registered, the plan it replaces is marked
// superseded.
//
// Registrations are serialised. Checking a plan against the other registered
// plans and committing it must be one atomic step; otherwise two
// conflicting plans can both pass the check while the first is still talking
// to the control system. A test with a slow control system showed exactly
// that before this lock. Here a process-wide lock does it. With several
// instances it would be a database lock (pg_advisory_xact_lock) or an
// exclusion constraint on the reserved satellite and antenna intervals. The
// control system also rejects colliding sequences, as the last line of defence.
//
// The intent is written to the plan (an outbox entry) before the control
// system is called, so a crash or outage never leaves commands on the
// spacecraft that the plan store does not know about.
func (p *Planner) Register(ctx context.Context, actor, planID string, version int) (PlanView, error) {
	if err := requireActor(actor); err != nil {
		return PlanView{}, err
	}
	p.commit.Lock()
	defer p.commit.Unlock()

	plan, err := p.plans.Get(ctx, planID)
	if err != nil {
		return PlanView{}, err
	}
	if plan.Version != version {
		return PlanView{}, domain.ErrVersionConflict
	}
	if plan.Status != domain.PlanApproved {
		return PlanView{}, fmt.Errorf("%w: only approved plans can be registered (plan is %s)", domain.ErrInvalidState, plan.Status)
	}
	if plan.Pending != nil {
		v, err := p.view(ctx, plan)
		if err != nil {
			return PlanView{}, err
		}
		return v, fmt.Errorf("%w: already queued since %s; it is retried automatically", domain.ErrRegistrationQueued, plan.Pending.RequestedAt.Format("15:04:05Z"))
	}
	if err := p.preRegistrationChecks(ctx, plan); err != nil {
		return PlanView{}, err
	}
	now := p.now().UTC()
	plan, err = p.plans.Update(ctx, planID, version, func(pl *domain.Plan) error {
		pl.Pending = &domain.PendingRegistration{Checksum: pl.CommandChecksum, RequestedBy: actor, RequestedAt: now}
		return nil
	})
	if err != nil {
		return PlanView{}, err
	}
	return p.deliver(ctx, plan)
}

// preRegistrationChecks re-checks an approved plan against what is true now.
func (p *Planner) preRegistrationChecks(ctx context.Context, plan domain.Plan) error {
	// Re-check integrity: the commands about to leave must be the approved ones.
	if domain.Checksum(plan.Commands) != plan.CommandChecksum {
		return errors.New("command checksum mismatch; refusing to register")
	}
	now := p.now().UTC()
	if by := plan.RegisterBy(); !by.IsZero() && now.After(by) {
		return fmt.Errorf("%w at %s: the first uplink pass starts at %s, too soon to load the sequence; create a revision to re-plan",
			domain.ErrRegistrationWindowClosed, by.Format("15:04:05Z"), by.Add(domain.RegistrationLead).Format("15:04:05Z"))
	}
	// Another plan may have been registered since approval, or orbit data,
	// station status and faults may have changed.
	in, err := p.validationInput(ctx, plan)
	if err != nil {
		return err
	}
	if rep := domain.Validate(in); rep.Count(domain.SeverityError) > 0 {
		return &domain.RegistrationBlockedError{Issues: rep.Issues}
	}
	return nil
}

// Revise starts a new draft revision of an approved or registered plan. The
// revision keeps activity IDs so the diff shows exactly what changed.
func (p *Planner) Revise(ctx context.Context, actor, planID string) (PlanView, error) {
	if err := requireActor(actor); err != nil {
		return PlanView{}, err
	}
	src, err := p.plans.Get(ctx, planID)
	if err != nil {
		return PlanView{}, err
	}
	if src.Status != domain.PlanApproved && src.Status != domain.PlanRegistered {
		return PlanView{}, fmt.Errorf("%w: only approved or registered plans can be revised (plan is %s)", domain.ErrInvalidState, src.Status)
	}
	now := p.now().UTC()
	acts, locked, dropped, err := p.rollForward(ctx, src, now)
	if err != nil {
		return PlanView{}, err
	}
	detail := fmt.Sprintf("revision %d of %s", src.Revision+1, src.ID)
	if locked > 0 || len(dropped) > 0 {
		detail += fmt.Sprintf("; %d committed activit(ies) locked", locked)
	}
	if len(dropped) > 0 {
		detail += "; dropped (did not happen): " + strings.Join(dropped, ", ")
	}
	rev := domain.Plan{
		Name: src.Name, ParentID: src.ID, Revision: src.Revision + 1,
		Start: src.Start, End: src.End, Status: domain.PlanDraft, Version: 1,
		Activities: acts,
		CreatedBy:  actor, CreatedAt: now, UpdatedBy: actor, UpdatedAt: now, Contributors: []string{actor},
		Audit: []domain.AuditEntry{{Time: now, Actor: actor, Action: "created", Detail: detail, Version: 1}},
	}
	created, err := p.plans.Create(ctx, rev)
	if err != nil {
		return PlanView{}, err
	}
	return p.view(ctx, created)
}

// Diff compares a revision with its parent.
func (p *Planner) Diff(ctx context.Context, planID string) (parentID string, changes []domain.Change, err error) {
	plan, err := p.plans.Get(ctx, planID)
	if err != nil {
		return "", nil, err
	}
	if plan.ParentID == "" {
		return "", nil, nil
	}
	parent, err := p.plans.Get(ctx, plan.ParentID)
	if err != nil {
		return "", nil, err
	}
	return parent.ID, domain.DiffActivities(parent.Activities, plan.Activities), nil
}

// Commands returns the frozen command sequence of an approved plan, or a
// preview generated from the current draft.
func (p *Planner) Commands(ctx context.Context, planID string) (cmds []domain.Command, checksum string, preview bool, err error) {
	plan, err := p.plans.Get(ctx, planID)
	if err != nil {
		return nil, "", false, err
	}
	if plan.Status != domain.PlanDraft {
		return plan.Commands, plan.CommandChecksum, false, nil
	}
	in, err := p.validationInput(ctx, plan)
	if err != nil {
		return nil, "", false, err
	}
	cmds, sum := domain.GenerateCommands(plan, in.Targets, in.Stations, p.limits)
	return cmds, sum, true, nil
}
