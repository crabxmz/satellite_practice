// Package controlsystem simulates the satellite control system, the ground
// network and the spacecraft behind it. It accepts registered command
// sequences, uplinks each batch during its pass, executes time-tagged
// commands against a shared per-satellite state (recorder fill, mode, clock),
// and reports acknowledgements, execution results and anomalies.
//
// The simulation is lazy and deterministic. Nothing runs in the background:
// every call advances one global cursor to "now" and processes fault onsets,
// uplink pass ends and command time tags from all registrations in time
// order, because they share the same spacecraft. Random failures come from a
// hash of (registration, item), so results are reproducible.
//
// Faults come from a fault source (the operations fault log). Each of the
// ten catalog fault kinds has a concrete effect here:
//
//	station_outage        uplinks fail, downlinks get no lock
//	uplink_link_loss      passes at the station are not acknowledged
//	downlink_degraded     downlinks drain the recorder at reduced throughput
//	partial_uplink        a fraction of each batch fails load verification
//	clock_drift           acquisitions start off-time: executed but degraded
//	ephemeris_error       (geometry only: affects planning, not execution)
//	control_system_outage no uplinks; telemetry frozen; registration refused
//	payload_fault         acquisition start fails
//	recorder_degraded     usable capacity shrinks; acquisitions fail when full
//	safe_mode             timeline flushed; uplinks rejected until resolved
package controlsystem

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// FaultSource provides the fault log.
type FaultSource interface {
	List(ctx context.Context) ([]domain.Fault, error)
}

// Config tunes the simulated behaviour.
type Config struct {
	Now func() time.Time
	// UplinkFailRate is the background chance that a pass is not acknowledged.
	UplinkFailRate float64
	// PayloadFailRate is the background chance that an acquisition start fails.
	PayloadFailRate float64
	Faults          FaultSource
	Limits          domain.SpacecraftLimits
}

type registration struct {
	id, planID, checksum string
	cmds                 []domain.CommandStatus
	batches              []domain.BatchStatus
	events               []domain.ExecEvent
}

type acquisition struct{ dataMB float64 }

type downlinkRun struct {
	start   time.Time
	factor  float64
	station string
}

// craft is the simulated state of one spacecraft.
type craft struct {
	storageMB float64
	acq       map[string]acquisition
	dl        map[string]downlinkRun
}

// Simulated implements usecase.ControlSystem.
type Simulated struct {
	cfg   Config
	mu    sync.Mutex
	seq   int
	regs  map[string]*registration
	byKey map[string]string
	order []string

	cursor    time.Time
	craft     map[int]*craft
	sysEvents []domain.ExecEvent
	started   map[string]bool // fault onsets processed
	ended     map[string]bool // fault ends processed
}

var _ usecase.ControlSystem = (*Simulated)(nil)

// NewSimulated returns a simulator with the given behaviour.
func NewSimulated(cfg Config) *Simulated {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Limits.StorageCapacityMB == 0 {
		cfg.Limits = domain.DefaultLimits()
	}
	return &Simulated{
		cfg: cfg, regs: map[string]*registration{}, byKey: map[string]string{},
		cursor: cfg.Now().UTC(), craft: map[int]*craft{}, started: map[string]bool{}, ended: map[string]bool{},
	}
}

func (s *Simulated) faults(ctx context.Context) []domain.Fault {
	if s.cfg.Faults == nil {
		return nil
	}
	f, _ := s.cfg.Faults.List(ctx)
	return f
}

// scsDown returns the control-system outage active at t, if any.
func scsDown(faults []domain.Fault, t time.Time) (domain.Fault, bool) {
	return domain.FaultsAt(faults, domain.FaultSCSOutage, 0, "", t)
}

// Register validates and queues a command sequence. It is idempotent per
// (plan, checksum). As the authority over the on-board timeline, it refuses
// sequences that collide with live commands of other registrations: this is
// the last line of defence against double-commanding when several planning
// instances or operators race.
func (s *Simulated) Register(ctx context.Context, req usecase.RegistrationRequest) (string, error) {
	if domain.Checksum(req.Commands) != req.Checksum {
		return "", errors.New("checksum mismatch: sequence corrupted in transit")
	}
	if len(req.Commands) == 0 && req.Replaces == "" {
		return "", errors.New("empty command sequence")
	}
	key := req.PlanID + "/" + req.Checksum

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now().UTC()
	faults := s.faults(ctx)
	if f, down := scsDown(faults, now); down {
		return "", fmt.Errorf("%w since %s (%s)", domain.ErrControlSystemUnavailable, f.From.Format("15:04:05Z"), f.Reason)
	}
	if id, ok := s.byKey[key]; ok {
		return id, nil // retry of an accepted sequence (e.g. after a timeout)
	}
	s.advance(ctx, now, faults)

	uplinks := map[string]domain.UplinkBatch{}
	for _, u := range req.Uplinks {
		uplinks[u.UplinkID] = u
		if !u.End.After(now) {
			return "", fmt.Errorf("uplink %s ended at %s, before registration", u.UplinkID, u.End.Format(time.RFC3339))
		}
	}
	for _, c := range req.Commands {
		if !c.Time.After(now) {
			return "", fmt.Errorf("command %d (%s) for satellite %d is scheduled in the past at %s", c.Seq, c.Opcode, c.SatelliteID, c.Time.Format(time.RFC3339))
		}
		u, ok := uplinks[c.UplinkID]
		if !ok {
			return "", fmt.Errorf("command %d (%s) for satellite %d has no uplink pass", c.Seq, c.Opcode, c.SatelliteID)
		}
		if !u.End.Before(c.Time) {
			return "", fmt.Errorf("command %d (%s) runs before its uplink %s completes", c.Seq, c.Opcode, u.UplinkID)
		}
	}
	if err := s.checkCollisions(req); err != nil {
		return "", err
	}

	s.seq++
	id := fmt.Sprintf("SCS-%s-%04d", now.Format("20060102"), s.seq)
	r := &registration{id: id, planID: req.PlanID, checksum: req.Checksum}
	for _, c := range req.Commands {
		r.cmds = append(r.cmds, domain.CommandStatus{Command: c, State: domain.CmdPending})
	}
	for _, u := range req.Uplinks {
		r.batches = append(r.batches, domain.BatchStatus{UplinkBatch: u, State: domain.BatchScheduled})
	}
	r.event(now, 0, "", "registered", "", fmt.Sprintf("Plan %s registered: %d commands in %d uplink batch(es)", req.PlanID, len(req.Commands), len(req.Uplinks)))

	if req.Replaces != "" {
		parent, ok := s.regs[req.Replaces]
		if !ok {
			return "", fmt.Errorf("registration %s to replace: %w", req.Replaces, domain.ErrNotFound)
		}
		s.supersede(parent, id, req.KeepActivities, now)
	}
	s.regs[id] = r
	s.byKey[key] = id
	s.order = append(s.order, id)
	return id, nil
}

type span struct {
	sat        int
	activity   string
	reg        string
	start, end time.Time
}

// checkCollisions rejects a sequence whose activities overlap live
// (pending or on-board) activities of other registrations on the same
// satellite, or whose uplink passes double-book an antenna.
func (s *Simulated) checkCollisions(req usecase.RegistrationRequest) error {
	spans := func(cmds []domain.CommandStatus, reg string, live func(domain.CommandStatus) bool) map[string]*span {
		out := map[string]*span{}
		for _, c := range cmds {
			if !live(c) {
				continue
			}
			sp, ok := out[c.ActivityID]
			if !ok {
				sp = &span{sat: c.SatelliteID, activity: c.ActivityID, reg: reg, start: c.Time, end: c.Time}
				out[c.ActivityID] = sp
			}
			if c.Time.Before(sp.start) {
				sp.start = c.Time
			}
			if c.Time.After(sp.end) {
				sp.end = c.Time
			}
		}
		return out
	}
	fresh := make([]domain.CommandStatus, len(req.Commands))
	for i, c := range req.Commands {
		fresh[i] = domain.CommandStatus{Command: c, State: domain.CmdPending}
	}
	mine := spans(fresh, "", func(domain.CommandStatus) bool { return true })

	for _, id := range s.order {
		r := s.regs[id]
		replaced := id == req.Replaces
		live := func(c domain.CommandStatus) bool {
			if c.State != domain.CmdPending && c.State != domain.CmdOnBoard {
				return false
			}
			// Commands of the registration being replaced are cancelled
			// by this registration, except committed activities it keeps.
			return !replaced || slices.Contains(req.KeepActivities, c.ActivityID)
		}
		for _, theirs := range spans(r.cmds, id, live) {
			for _, m := range mine {
				if m.sat == theirs.sat && m.start.Before(theirs.end) && theirs.start.Before(m.end) {
					return fmt.Errorf("%w: activity %s on satellite %d overlaps %s of %s (plan %s) already on the timeline",
						domain.ErrScheduleConflict, m.activity, m.sat, theirs.activity, id, r.planID)
				}
			}
		}
		if replaced {
			continue
		}
		for _, b := range r.batches {
			if b.State != domain.BatchScheduled {
				continue
			}
			for _, u := range req.Uplinks {
				if u.StationID == b.StationID && u.SatelliteID != b.SatelliteID && u.Start.Before(b.End) && b.Start.Before(u.End) {
					return fmt.Errorf("%w: uplink %s needs the %s antenna while %s of %s is using it",
						domain.ErrScheduleConflict, u.UplinkID, u.StationID, b.UplinkID, id)
				}
			}
		}
	}
	return nil
}

// supersede cancels everything of the parent that has not run yet, except
// activities the revision keeps (they are committed and already on board).
func (s *Simulated) supersede(parent *registration, by string, keep []string, now time.Time) {
	n := 0
	for i := range parent.cmds {
		c := &parent.cmds[i]
		if (c.State == domain.CmdPending || c.State == domain.CmdOnBoard) && !slices.Contains(keep, c.ActivityID) {
			c.State, c.Detail = domain.CmdCancelled, "superseded by "+by
			n++
		}
	}
	for i := range parent.batches {
		b := &parent.batches[i]
		if b.State != domain.BatchScheduled {
			continue
		}
		live := false
		for _, c := range parent.cmds {
			live = live || (c.UplinkID == b.UplinkID && c.State != domain.CmdCancelled)
		}
		if !live {
			b.State, b.Detail = domain.BatchCancelled, "superseded by "+by
		}
	}
	parent.event(now, 0, "", "superseded", "", fmt.Sprintf("Superseded by %s: %d pending command(s) cancelled, %d committed activit(ies) kept", by, n, len(keep)))
}

// Status returns the registration's state. While the control system is
// down, it returns the last state the ground received, marked stale; the
// spacecraft keeps executing, and the gap is caught up after recovery.
func (s *Simulated) Status(ctx context.Context, id string) (domain.ExecutionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.regs[id]
	if !ok {
		return domain.ExecutionStatus{}, fmt.Errorf("registration %s: %w", id, domain.ErrNotFound)
	}
	now := s.cfg.Now().UTC()
	faults := s.faults(ctx)
	asOf, stale, since := now, false, time.Time{}
	if f, down := scsDown(faults, now); down {
		asOf, stale, since = f.From, true, f.From
	}
	s.advance(ctx, asOf, faults)
	events := slices.Clone(r.events)
	for _, e := range s.sysEvents {
		if !e.Time.After(asOf) {
			events = append(events, e)
		}
	}
	return domain.ExecutionStatus{
		RegistrationID: r.id, AsOf: asOf, Stale: stale, StaleSince: since,
		Commands: slices.Clone(r.cmds), Batches: slices.Clone(r.batches), Events: events,
	}, nil
}

// Lookup finds the registration for a plan and checksum. The planning
// subsystem uses it to recover from crashes between calling Register and
// recording the result.
func (s *Simulated) Lookup(ctx context.Context, planID, checksum string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, down := scsDown(s.faults(ctx), s.cfg.Now().UTC()); down {
		return "", false, fmt.Errorf("%w since %s", domain.ErrControlSystemUnavailable, f.From.Format("15:04:05Z"))
	}
	id, ok := s.byKey[planID+"/"+checksum]
	return id, ok, nil
}

// Spacecraft reports each satellite's telemetry summary.
func (s *Simulated) Spacecraft(ctx context.Context, satellites []int) ([]domain.SpacecraftState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now().UTC()
	faults := s.faults(ctx)
	asOf, stale := now, false
	if f, down := scsDown(faults, now); down {
		asOf, stale = f.From, true
	}
	s.advance(ctx, asOf, faults)
	out := make([]domain.SpacecraftState, 0, len(satellites))
	for _, id := range satellites {
		st := domain.SpacecraftState{SatelliteID: id, Mode: "NOMINAL", CapacityMB: s.cfg.Limits.StorageCapacityMB, PayloadOK: true, AsOf: asOf, Stale: stale}
		if c, ok := s.craft[id]; ok {
			st.StorageMB = math.Round(c.storageMB)
		}
		st.CommandsOnBoard, st.CommandSlots = s.commandsOnBoard(id), s.cfg.Limits.CommandTableSlots
		if _, ok := domain.FaultsAt(faults, domain.FaultSafeMode, id, "", asOf); ok {
			st.Mode = "SAFE"
		}
		if f, ok := domain.FaultsAt(faults, domain.FaultClockDrift, id, "", asOf); ok {
			st.ClockOffsetSec = f.Magnitude
		}
		if f, ok := domain.FaultsAt(faults, domain.FaultRecorderDegraded, id, "", asOf); ok {
			st.CapacityMB *= f.Magnitude
		}
		if _, ok := domain.FaultsAt(faults, domain.FaultPayload, id, "", asOf); ok {
			st.PayloadOK = false
		}
		out = append(out, st)
	}
	return out, nil
}

// --- processing ------------------------------------------------------------------

const (
	kindFaultStart = iota
	kindBatch
	kindCommand
	kindFaultEnd
)

type happening struct {
	at    time.Time
	kind  int
	reg   *registration
	index int
	fault domain.Fault
}

func (s *Simulated) craftOf(id int) *craft {
	c, ok := s.craft[id]
	if !ok {
		c = &craft{acq: map[string]acquisition{}, dl: map[string]downlinkRun{}}
		s.craft[id] = c
	}
	return c
}

// advance processes everything in (cursor, until] in time order.
func (s *Simulated) advance(_ context.Context, until time.Time, faults []domain.Fault) {
	if !until.After(s.cursor) {
		return
	}
	in := func(t time.Time) bool { return t.After(s.cursor) && !t.After(until) }
	var hs []happening
	for _, f := range faults {
		if !s.started[f.ID] && !f.From.After(until) {
			at := f.From
			if !at.After(s.cursor) {
				at = s.cursor.Add(time.Nanosecond) // injected "from now": process at the next step
			}
			hs = append(hs, happening{at: at, kind: kindFaultStart, fault: f})
		}
		if end := f.End(); !end.IsZero() && !s.ended[f.ID] && !end.After(until) {
			hs = append(hs, happening{at: maxTime(end, s.cursor.Add(time.Nanosecond)), kind: kindFaultEnd, fault: f})
		}
	}
	for _, id := range s.order {
		r := s.regs[id]
		for i, b := range r.batches {
			if b.State == domain.BatchScheduled && in(b.End) {
				hs = append(hs, happening{at: b.End, kind: kindBatch, reg: r, index: i})
			}
		}
		for i, c := range r.cmds {
			if (c.State == domain.CmdPending || c.State == domain.CmdOnBoard) && in(c.Time) {
				hs = append(hs, happening{at: c.Time, kind: kindCommand, reg: r, index: i})
			}
		}
	}
	slices.SortStableFunc(hs, func(a, b happening) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return a.kind - b.kind
	})

	skipped := map[string]bool{}
	for _, h := range hs {
		switch h.kind {
		case kindFaultStart:
			s.started[h.fault.ID] = true
			s.onFaultStart(h.fault, h.at)
		case kindFaultEnd:
			s.ended[h.fault.ID] = true
			s.onFaultEnd(h.fault, h.at)
		case kindBatch:
			s.resolveUplink(h.reg, &h.reg.batches[h.index], faults)
		case kindCommand:
			s.runCommand(h.reg, &h.reg.cmds[h.index], faults, skipped)
		}
	}
	s.cursor = until
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (s *Simulated) sysEvent(t time.Time, sat int, kind string, sev domain.Severity, msg string) {
	s.sysEvents = append(s.sysEvents, domain.ExecEvent{Time: t, RegistrationID: "GROUND", SatelliteID: sat, Kind: kind, Severity: sev, Message: msg})
}

func (s *Simulated) onFaultStart(f domain.Fault, at time.Time) {
	spec, _ := domain.Spec(f.Kind)
	where := ""
	switch spec.Scope {
	case domain.ScopeStation:
		where = " at " + f.StationID
	}
	reason := ""
	if f.Reason != "" {
		reason = ": " + f.Reason
	}
	switch f.Kind {
	case domain.FaultSafeMode:
		n := 0
		for _, id := range s.order {
			r := s.regs[id]
			for i := range r.cmds {
				c := &r.cmds[i]
				if c.SatelliteID == f.SatelliteID && c.State == domain.CmdOnBoard {
					c.State, c.Detail = domain.CmdSkipped, "flushed from the on-board timeline: spacecraft entered safe mode at "+f.From.Format("15:04:05Z")
					n++
				}
			}
		}
		s.sysEvent(at, f.SatelliteID, "safe_mode_entered", domain.SeverityError,
			fmt.Sprintf("SAFE MODE%s%s. Payload off, sun-pointing; %d on-board command(s) flushed", where, reason, n))
	case domain.FaultEphemeris:
		s.sysEvent(at, f.SatelliteID, "orbit_update", domain.SeverityWarning, fmt.Sprintf("New orbit determination%s: %+.0f s along track", where, f.Magnitude))
	case domain.FaultSCSOutage:
		s.sysEvent(at, 0, "control_system_down", domain.SeverityError, "Control system unavailable"+reason+"; uplinks cannot be sent, telemetry not received")
	default:
		s.sysEvent(at, f.SatelliteID, string(f.Kind), spec.Severity, spec.Title+" detected"+where+reason)
	}
}

func (s *Simulated) onFaultEnd(f domain.Fault, at time.Time) {
	spec, _ := domain.Spec(f.Kind)
	if spec.Instant {
		return
	}
	switch f.Kind {
	case domain.FaultSafeMode:
		s.sysEvent(at, f.SatelliteID, "safe_mode_exit", "", "Spacecraft back to NOMINAL. The on-board timeline is empty: re-uplink required")
	case domain.FaultSCSOutage:
		s.sysEvent(at, 0, "control_system_restored", "", "Control system restored; telemetry caught up")
	default:
		s.sysEvent(at, f.SatelliteID, string(f.Kind)+"_cleared", "", spec.Title+" cleared")
	}
}

func (s *Simulated) resolveUplink(r *registration, b *domain.BatchStatus, faults []domain.Fault) {
	fail := func(detail string) {
		b.State, b.Detail = domain.BatchFailed, detail
		r.event(b.End, b.SatelliteID, b.UplinkID, "uplink_failed", domain.SeverityError, fmt.Sprintf("Uplink via %s failed: %s", b.StationID, detail))
	}
	if f, ok := domain.FaultsDuring(faults, domain.FaultSCSOutage, 0, "", b.Start, b.End); ok {
		fail("ground control system unavailable during the pass (" + f.Reason + ")")
		return
	}
	if o, ok := domain.FaultsDuring(faults, domain.FaultStationOutage, 0, b.StationID, b.Start, b.End); ok {
		fail(fmt.Sprintf("station %s unavailable: %s", b.StationID, o.Reason))
		return
	}
	if _, ok := domain.FaultsDuring(faults, domain.FaultSafeMode, b.SatelliteID, "", b.Start, b.End); ok {
		fail("telecommand rejected: spacecraft in safe mode")
		return
	}
	if f, ok := domain.FaultsDuring(faults, domain.FaultUplinkLoss, 0, b.StationID, b.Start, b.End); ok {
		fail("no acknowledgement from spacecraft (RF link loss" + reasonSuffix(f) + ")")
		return
	}
	if roll(r.id, "uplink/"+b.UplinkID) < s.cfg.UplinkFailRate {
		fail("no acknowledgement from spacecraft (RF link lost)")
		return
	}
	// The spacecraft rejects a load that does not fit its command table.
	if slots := s.cfg.Limits.CommandTableSlots; slots > 0 {
		need := 0
		for _, c := range r.cmds {
			if c.UplinkID == b.UplinkID && c.State == domain.CmdPending {
				need++
			}
		}
		if used := s.commandsOnBoard(b.SatelliteID); used+need > slots {
			fail(fmt.Sprintf("load rejected: command table full (%d of %d slots in use, load needs %d)", used, slots, need))
			return
		}
	}
	partial, hasPartial := domain.FaultsAt(faults, domain.FaultPartialUplink, b.SatelliteID, "", b.End)
	loaded, lost := 0, 0
	for i := range r.cmds {
		c := &r.cmds[i]
		if c.UplinkID != b.UplinkID || c.State != domain.CmdPending {
			continue
		}
		if hasPartial && roll(r.id, "partial/"+b.UplinkID+"/"+strconv.Itoa(c.Seq)) < partial.Magnitude {
			c.Detail = "failed load verification (CRC error)"
			lost++
			continue
		}
		c.State = domain.CmdOnBoard
		loaded++
	}
	switch {
	case lost > 0 && loaded == 0:
		b.State, b.Detail = domain.BatchFailed, fmt.Sprintf("all %d commands failed load verification (CRC errors)", lost)
		r.event(b.End, b.SatelliteID, b.UplinkID, "uplink_failed", domain.SeverityError, "Uplink via "+b.StationID+" failed: "+b.Detail)
	case lost > 0:
		b.State, b.Detail = domain.BatchPartial, fmt.Sprintf("%d of %d commands loaded, %d failed verification (CRC errors)", loaded, loaded+lost, lost)
		r.event(b.End, b.SatelliteID, b.UplinkID, "uplink_partial", domain.SeverityError, "Uplink via "+b.StationID+" partial: "+b.Detail)
	default:
		b.State = domain.BatchOnBoard
		r.event(b.End, b.SatelliteID, b.UplinkID, "uplink_ack", "", fmt.Sprintf("Uplink via %s acknowledged: %d commands loaded and verified", b.StationID, loaded))
	}
}

// commandsOnBoard counts the commands waiting in a satellite's on-board table.
func (s *Simulated) commandsOnBoard(sat int) int {
	n := 0
	for _, id := range s.order {
		for _, c := range s.regs[id].cmds {
			if c.SatelliteID == sat && c.State == domain.CmdOnBoard {
				n++
			}
		}
	}
	return n
}

var milestones = map[string]string{
	"SAR_ACQ_START": "Acquisition started",
	"SAR_ACQ_STOP":  "Acquisition complete",
	"DL_START":      "Downlink started",
}

func param(c domain.Command, key string) string {
	for _, p := range c.Params {
		if p.Key == key {
			return p.Value
		}
	}
	return ""
}

func (s *Simulated) runCommand(r *registration, c *domain.CommandStatus, faults []domain.Fault, skipped map[string]bool) {
	if c.State == domain.CmdPending {
		reason := "not on board"
		for _, b := range r.batches {
			if b.UplinkID == c.UplinkID && b.Detail != "" {
				reason = "not on board: uplink " + b.UplinkID + " " + strings.TrimPrefix(b.Detail, "failed: ")
			}
		}
		if c.Detail != "" {
			reason = "not on board: " + c.Detail
		}
		c.State, c.Detail = domain.CmdSkipped, reason
		if !skipped[c.ActivityID] {
			skipped[c.ActivityID] = true
			r.event(c.Time, c.SatelliteID, c.ActivityID, "not_executed", domain.SeverityError, fmt.Sprintf("%s (%s): %s; activity will not run", c.ActivityID, c.Opcode, reason))
		}
		return
	}
	if _, ok := domain.FaultsAt(faults, domain.FaultSafeMode, c.SatelliteID, "", c.Time); ok {
		c.State, c.Detail = domain.CmdSkipped, "flushed: spacecraft in safe mode"
		return
	}
	lim := s.cfg.Limits
	sc := s.craftOf(c.SatelliteID)
	failed := func(detail string) {
		c.State, c.Detail = domain.CmdFailed, detail
		r.event(c.Time, c.SatelliteID, c.ActivityID, "command_failed", domain.SeverityError, fmt.Sprintf("%s failed: %s", c.Opcode, detail))
	}
	c.State = domain.CmdExecuted

	switch c.Opcode {
	case "SAR_ACQ_START":
		if f, ok := domain.FaultsAt(faults, domain.FaultPayload, c.SatelliteID, "", c.Time); ok {
			failed("payload fault: SAR transmitter built-in test failed" + reasonSuffix(f))
			return
		}
		if roll(r.id, fmt.Sprintf("cmd/%d/%d", c.SatelliteID, c.Seq)) < s.cfg.PayloadFailRate {
			failed("payload fault: SAR transmitter did not reach nominal power")
			return
		}
		dur, _ := strconv.ParseFloat(param(c.Command, "duration_s"), 64)
		need := lim.ImagingDataRateMBps[domain.ImagingMode(strings.ToLower(param(c.Command, "mode")))] * dur
		capMB := lim.StorageCapacityMB
		if f, ok := domain.FaultsAt(faults, domain.FaultRecorderDegraded, c.SatelliteID, "", c.Time); ok {
			capMB *= f.Magnitude
		}
		if sc.storageMB+need > capMB {
			failed(fmt.Sprintf("recorder full: %.1f GB used of %.1f GB usable, acquisition needs %.1f GB", sc.storageMB/1000, capMB/1000, need/1000))
			return
		}
		sc.acq[c.ActivityID] = acquisition{dataMB: need}
		if f, ok := domain.FaultsAt(faults, domain.FaultClockDrift, c.SatelliteID, "", c.Time); ok && math.Abs(f.Magnitude) > 1 {
			c.State = domain.CmdDegraded
			c.Detail = fmt.Sprintf("started %+.1f s off nominal (on-board clock offset): image displaced ~%.0f km along track", f.Magnitude, math.Abs(f.Magnitude)*7.5)
			r.event(c.Time, c.SatelliteID, c.ActivityID, "acquisition_degraded", domain.SeverityWarning, "Acquisition "+c.Detail)
			return
		}
	case "SAR_ACQ_STOP":
		if a, ok := sc.acq[c.ActivityID]; ok {
			sc.storageMB += a.dataMB
			delete(sc.acq, c.ActivityID)
		}
	case "DL_START":
		station := param(c.Command, "station")
		if o, ok := domain.FaultsDuring(faults, domain.FaultStationOutage, 0, station, c.Time, c.Time.Add(time.Minute)); ok {
			failed(fmt.Sprintf("no ground lock at %s (%s)", station, o.Reason))
			return
		}
		factor := 1.0
		if f, ok := domain.FaultsAt(faults, domain.FaultDownlinkDegraded, 0, station, c.Time); ok {
			factor = f.Magnitude
		}
		sc.dl[c.ActivityID] = downlinkRun{start: c.Time, factor: factor, station: station}
	case "DL_STOP":
		run, ok := sc.dl[c.ActivityID]
		if !ok {
			break
		}
		delete(sc.dl, c.ActivityID)
		drained := math.Min(sc.storageMB, lim.DownlinkRateMBps*run.factor*c.Time.Sub(run.start).Seconds())
		sc.storageMB -= drained
		if run.factor < 1 && sc.storageMB > 0 {
			c.State = domain.CmdDegraded
			c.Detail = fmt.Sprintf("rain fade at %s: %.0f%% throughput, %.1f GB received, %.1f GB left on board", run.station, 100*run.factor, drained/1000, sc.storageMB/1000)
			r.event(c.Time, c.SatelliteID, c.ActivityID, "downlink_degraded", domain.SeverityWarning, "Downlink "+c.Detail)
			return
		}
		r.event(c.Time, c.SatelliteID, c.ActivityID, "executed", "", fmt.Sprintf("Downlink complete: %.1f GB received", drained/1000))
		return
	}
	if m, ok := milestones[c.Opcode]; ok {
		r.event(c.Time, c.SatelliteID, c.ActivityID, "executed", "", m)
	}
}

func reasonSuffix(f domain.Fault) string {
	if f.Reason == "" {
		return ""
	}
	return ": " + f.Reason
}

func (r *registration) event(t time.Time, sat int, activity, kind string, sev domain.Severity, msg string) {
	r.events = append(r.events, domain.ExecEvent{Time: t, RegistrationID: r.id, SatelliteID: sat, ActivityID: activity, Kind: kind, Severity: sev, Message: msg})
}

// roll returns a deterministic pseudo-random number in [0, 1).
func roll(parts ...string) float64 {
	h := fnv.New64a()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return float64(h.Sum64()%1_000_000) / 1_000_000
}

// Registrations returns the IDs of all registrations in order.
func (s *Simulated) Registrations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.order)
}
