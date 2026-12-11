// Package controlsystem simulates the satellite control system and the
// spacecraft behind it: it accepts registered command sequences, uplinks
// each batch during its scheduled pass, executes time-tagged commands and
// reports acknowledgements, execution results and anomalies.
//
// The simulation is lazy and deterministic. Nothing runs in the background.
// Each Status call advances a registration from its last processed time to
// "now", handling uplinks and commands in time order. Random failures come
// from a hash of (registration, item), so asking twice gives the same
// answer and tests are reproducible.
package controlsystem

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"sync"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
	"github.com/crabxmz/stallite_practice/backend/internal/usecase"
)

// Config tunes the simulated failure behaviour.
type Config struct {
	Now func() time.Time
	// UplinkFailRate is the chance that an uplink pass is not acknowledged
	// (RF link lost, spacecraft busy, ...).
	UplinkFailRate float64
	// PayloadFailRate is the chance that a SAR acquisition start fails on board.
	PayloadFailRate float64
	// Outages lets the simulator know when stations are down.
	Outages usecase.OutageRepository
}

type registration struct {
	id, planID, checksum string
	cmds                 []domain.CommandStatus
	batches              []domain.BatchStatus
	events               []domain.ExecEvent
	cursor               time.Time
	stations             map[string]bool // stations used, for event wording
}

// Simulated implements usecase.ControlSystem.
type Simulated struct {
	cfg   Config
	mu    sync.Mutex
	seq   int
	regs  map[string]*registration
	byKey map[string]string
	order []string
}

var _ usecase.ControlSystem = (*Simulated)(nil)

// NewSimulated returns a simulator with the given behaviour.
func NewSimulated(cfg Config) *Simulated {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Simulated{cfg: cfg, regs: map[string]*registration{}, byKey: map[string]string{}}
}

// Register validates and queues a command sequence. It is idempotent: the
// same plan and checksum always map to the same registration.
func (s *Simulated) Register(ctx context.Context, req usecase.RegistrationRequest) (string, error) {
	if domain.Checksum(req.Commands) != req.Checksum {
		return "", errors.New("checksum mismatch: sequence corrupted in transit")
	}
	if len(req.Commands) == 0 && req.Replaces == "" {
		return "", errors.New("empty command sequence")
	}
	key := req.PlanID + "/" + req.Checksum
	s.mu.Lock()
	if id, ok := s.byKey[key]; ok {
		s.mu.Unlock()
		return id, nil // retry of an accepted sequence (e.g. after a timeout)
	}
	s.mu.Unlock()

	now := s.cfg.Now().UTC()
	uplinks := map[string]domain.UplinkBatch{}
	for _, u := range req.Uplinks {
		uplinks[u.UplinkID] = u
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
	for _, u := range req.Uplinks {
		if !u.End.After(now) {
			return "", fmt.Errorf("uplink %s ended at %s, before registration", u.UplinkID, u.End.Format(time.RFC3339))
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.byKey[key]; ok {
		return id, nil
	}

	s.seq++
	id := fmt.Sprintf("SCS-%s-%04d", now.Format("20060102"), s.seq)
	r := &registration{id: id, planID: req.PlanID, checksum: req.Checksum, cursor: now, stations: map[string]bool{}}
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
		s.advance(ctx, parent, now)
		s.supersede(parent, id, req.KeepActivities, now)
	}

	s.regs[id] = r
	s.byKey[key] = id
	s.order = append(s.order, id)
	return id, nil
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

// Status advances the registration to now and returns a snapshot.
func (s *Simulated) Status(ctx context.Context, id string) (domain.ExecutionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.regs[id]
	if !ok {
		return domain.ExecutionStatus{}, fmt.Errorf("registration %s: %w", id, domain.ErrNotFound)
	}
	now := s.cfg.Now().UTC()
	s.advance(ctx, r, now)
	return domain.ExecutionStatus{
		RegistrationID: r.id, AsOf: now,
		Commands: slices.Clone(r.cmds), Batches: slices.Clone(r.batches), Events: slices.Clone(r.events),
	}, nil
}

type happening struct {
	at    time.Time
	batch int // index or -1
	cmd   int // index or -1
}

// advance processes every uplink end and command time tag in (cursor, now].
func (s *Simulated) advance(ctx context.Context, r *registration, now time.Time) {
	if !now.After(r.cursor) {
		return
	}
	var hs []happening
	for i, b := range r.batches {
		if b.State == domain.BatchScheduled && b.End.After(r.cursor) && !b.End.After(now) {
			hs = append(hs, happening{at: b.End, batch: i, cmd: -1})
		}
	}
	for i, c := range r.cmds {
		if (c.State == domain.CmdPending || c.State == domain.CmdOnBoard) && c.Time.After(r.cursor) && !c.Time.After(now) {
			hs = append(hs, happening{at: c.Time, batch: -1, cmd: i})
		}
	}
	// Time order. At equal times, uplinks complete before commands run.
	slices.SortStableFunc(hs, func(a, b happening) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return b.batch - a.batch
	})

	outages, _ := s.outages(ctx)
	skippedActivity := map[string]bool{}
	for _, h := range hs {
		if h.batch >= 0 {
			s.resolveUplink(r, &r.batches[h.batch], outages)
		} else {
			s.runCommand(r, &r.cmds[h.cmd], outages, skippedActivity)
		}
	}
	r.cursor = now
}

func (s *Simulated) outages(ctx context.Context) ([]domain.Outage, error) {
	if s.cfg.Outages == nil {
		return nil, nil
	}
	return s.cfg.Outages.List(ctx)
}

func stationDown(outages []domain.Outage, station string, from, to time.Time) (domain.Outage, bool) {
	for _, o := range outages {
		if o.Covers(station, from, to) {
			return o, true
		}
	}
	return domain.Outage{}, false
}

func (s *Simulated) resolveUplink(r *registration, b *domain.BatchStatus, outages []domain.Outage) {
	switch o, down := stationDown(outages, b.StationID, b.Start, b.End); {
	case down:
		b.State, b.Detail = domain.BatchFailed, fmt.Sprintf("station %s unavailable: %s", b.StationID, o.Reason)
	case roll(r.id, "uplink/"+b.UplinkID) < s.cfg.UplinkFailRate:
		b.State, b.Detail = domain.BatchFailed, "no acknowledgement from spacecraft (RF link lost)"
	default:
		b.State = domain.BatchOnBoard
		n := 0
		for i := range r.cmds {
			if r.cmds[i].UplinkID == b.UplinkID && r.cmds[i].State == domain.CmdPending {
				r.cmds[i].State = domain.CmdOnBoard
				n++
			}
		}
		r.event(b.End, b.SatelliteID, b.UplinkID, "uplink_ack", "", fmt.Sprintf("Uplink via %s acknowledged: %d commands loaded and verified", b.StationID, n))
		return
	}
	r.event(b.End, b.SatelliteID, b.UplinkID, "uplink_failed", domain.SeverityError, fmt.Sprintf("Uplink via %s failed: %s", b.StationID, b.Detail))
}

var milestones = map[string]string{
	"SAR_ACQ_START": "Acquisition started",
	"SAR_ACQ_STOP":  "Acquisition complete",
	"DL_START":      "Downlink started",
	"DL_STOP":       "Downlink complete",
}

func (s *Simulated) runCommand(r *registration, c *domain.CommandStatus, outages []domain.Outage, skipped map[string]bool) {
	if c.State == domain.CmdPending {
		c.State, c.Detail = domain.CmdSkipped, "not on board: uplink "+c.UplinkID+" did not complete"
		if !skipped[c.ActivityID] {
			skipped[c.ActivityID] = true
			r.event(c.Time, c.SatelliteID, c.ActivityID, "not_executed", domain.SeverityError, fmt.Sprintf("%s (%s): commands not on board, activity will not run", c.ActivityID, c.Opcode))
		}
		return
	}
	station := ""
	for _, p := range c.Params {
		if p.Key == "station" {
			station = p.Value
		}
	}
	switch {
	case c.Opcode == "DL_START" && station != "":
		if o, down := stationDown(outages, station, c.Time, c.Time.Add(time.Minute)); down {
			c.State, c.Detail = domain.CmdFailed, fmt.Sprintf("no ground lock at %s (%s)", station, o.Reason)
		}
	case c.Opcode == "SAR_ACQ_START" && roll(r.id, fmt.Sprintf("cmd/%d/%d", c.SatelliteID, c.Seq)) < s.cfg.PayloadFailRate:
		c.State, c.Detail = domain.CmdFailed, "payload fault: SAR transmitter did not reach nominal power"
	}
	if c.State == domain.CmdFailed {
		r.event(c.Time, c.SatelliteID, c.ActivityID, "command_failed", domain.SeverityError, fmt.Sprintf("%s failed: %s", c.Opcode, c.Detail))
		return
	}
	c.State = domain.CmdExecuted
	if m, ok := milestones[c.Opcode]; ok {
		r.event(c.Time, c.SatelliteID, c.ActivityID, "executed", "", m)
	}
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
