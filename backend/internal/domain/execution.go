package domain

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// CommandState is what the control system knows about one command.
type CommandState string

const (
	CmdPending   CommandState = "pending"   // registered, not yet uplinked
	CmdOnBoard   CommandState = "on_board"  // uplink acknowledged, waiting for its time tag
	CmdExecuted  CommandState = "executed"  // execution report received
	CmdFailed    CommandState = "failed"    // executed with an error
	CmdSkipped   CommandState = "skipped"   // time tag passed but the command never reached the satellite
	CmdCancelled CommandState = "cancelled" // removed by a later registration
	CmdDegraded  CommandState = "degraded"  // executed, but not as intended (late, reduced throughput)
)

// BatchState is the state of one uplink pass.
type BatchState string

const (
	BatchScheduled BatchState = "scheduled"
	BatchOnBoard   BatchState = "on_board"
	BatchFailed    BatchState = "failed"
	BatchCancelled BatchState = "cancelled"
	BatchPartial   BatchState = "partial" // acknowledged, but some commands failed load verification
)

// CommandStatus is a command plus its reported state.
type CommandStatus struct {
	Command
	State  CommandState
	Detail string
}

// BatchStatus is an uplink pass plus its reported state.
type BatchStatus struct {
	UplinkBatch
	State  BatchState
	Detail string
}

// ExecEvent is one entry in the operations event log (acks, execution
// reports, anomalies), the way it would arrive from telemetry.
type ExecEvent struct {
	Time           time.Time
	RegistrationID string
	SatelliteID    int
	ActivityID     string
	Kind           string
	Severity       Severity // "" for info
	Message        string
}

// ExecutionStatus is everything the control system reports for one
// registration, as of AsOf.
type ExecutionStatus struct {
	RegistrationID string
	AsOf           time.Time
	Commands       []CommandStatus
	Batches        []BatchStatus
	Events         []ExecEvent
	// Stale is set while the control system is unreachable: the snapshot is
	// the last one received, as of StaleSince.
	Stale      bool
	StaleSince time.Time
}

// ActivityState is the reconciled, operator-facing state of an activity.
type ActivityState string

const (
	ActPlanned    ActivityState = "planned"     // commands registered, not yet on board
	ActOnBoard    ActivityState = "on_board"    // commands on board, waiting
	ActInProgress ActivityState = "in_progress" // partly executed
	ActCompleted  ActivityState = "completed"
	ActFailed     ActivityState = "failed"
	ActMissed     ActivityState = "missed" // never executed: commands were not on board
	ActCancelled  ActivityState = "cancelled"
	ActDegraded   ActivityState = "degraded" // ran, but the result is impaired
	ActUnknown    ActivityState = "unknown"  // no data from the control system
)

// Attention is something an operator must look at, and what to do about it.
type Attention struct {
	Severity    Severity
	Code        string
	Message     string
	ActivityIDs []string
	// Action is the suggested next step: "revise" (create a recovery
	// revision), "resolve_fault" (close FaultID once the runbook is done) or
	// "" (information only).
	Action  string
	FaultID string
	Runbook []string
}

// ReconcileInput is everything Reconcile needs.
type ReconcileInput struct {
	Plan       Plan
	Statuses   []ExecutionStatus // newest registration first
	Validation ValidationReport
	Targets    map[string]Target
	Stations   map[string]GroundStation
	Satellites map[int]Satellite
	Faults     []Fault
	Now        time.Time
	// PrepassCheck is how long before an uplink pass the go/no-go check
	// runs (default 10 min).
	PrepassCheck time.Duration
}

// ExecutionReport is the plan reconciled with what actually happened.
type ExecutionReport struct {
	States    map[string]ActivityState
	Attention []Attention
	Summary   map[ActivityState]int
}

// Reconcile compares a plan with execution reports from one or more
// registrations (newest first: a revision, then the plan it replaced). Each
// activity takes its state from the newest registration that commanded it.
// That is how locked activities, commanded by a parent registration, still
// get their true state in a revision.
func Reconcile(p Plan, statuses []ExecutionStatus, validation ValidationReport, targets map[string]Target, stations map[string]GroundStation, sats map[int]Satellite, now time.Time) ExecutionReport {
	return ReconcileFull(ReconcileInput{Plan: p, Statuses: statuses, Validation: validation, Targets: targets, Stations: stations, Satellites: sats, Now: now})
}

// ReconcileFull is Reconcile with fault context: active faults that touch
// the plan's satellites or stations become attention items with their
// runbook, ahead of the symptoms they cause.
func ReconcileFull(in ReconcileInput) ExecutionReport {
	p, statuses, validation, targets, stations, sats, now := in.Plan, in.Statuses, in.Validation, in.Targets, in.Stations, in.Satellites, in.Now
	if stations == nil {
		stations = map[string]GroundStation{}
	}
	rep := ExecutionReport{States: map[string]ActivityState{}, Summary: map[ActivityState]int{}}
	satName := func(id int) string {
		if s, ok := sats[id]; ok {
			return s.Name
		}
		return fmt.Sprint(id)
	}
	what := func(a Activity) string {
		switch a.Type {
		case ActivityImaging:
			if t, ok := targets[a.TargetID]; ok {
				return "acquisition of " + t.Name
			}
			return "acquisition " + a.ID
		case ActivityDownlink:
			return "downlink via " + stations[a.StationID].Name
		default:
			return "uplink via " + stations[a.StationID].Name
		}
	}

	stationName := func(id string) string {
		if s, ok := stations[id]; ok && s.Name != "" {
			return s.Name
		}
		return id
	}

	// Root causes first: faults affecting this plan's satellites or stations.
	usedSat, usedStation := map[int]bool{}, map[string]bool{}
	for _, a := range p.Activities {
		usedSat[a.SatelliteID] = true
		if a.StationID != "" {
			usedStation[a.StationID] = true
		}
	}
	for _, f := range in.Faults {
		spec, ok := Spec(f.Kind)
		if !ok {
			continue
		}
		relevant := spec.Scope == ScopeSystem || usedSat[f.SatelliteID] || usedStation[f.StationID]
		if !relevant {
			continue
		}
		var active bool
		if spec.Instant {
			active = now.Sub(f.From) < 3*time.Hour && !f.From.After(now)
		} else {
			active = f.Overlaps(now, p.End) && f.ResolvedAt.IsZero()
		}
		if !active {
			continue
		}
		when := "since " + f.From.Format("15:04Z")
		if f.From.After(now) {
			when = "from " + f.From.Format("15:04Z")
		}
		if end := f.End(); !end.IsZero() && !spec.Instant {
			when += " until " + end.Format("15:04Z")
		}
		var ids []string
		for _, a := range p.Activities {
			if f.Hits(a) {
				ids = append(ids, a.ID)
			}
		}
		// Activities whose commands a dead uplink was to deliver are lost too.
		direct := len(ids)
		if f.KillsUplinks() {
			for _, c := range p.Commands {
				if slices.Contains(ids[:direct], c.UplinkID) && !slices.Contains(ids, c.ActivityID) {
					ids = append(ids, c.ActivityID)
				}
			}
		}
		// A fault that touches none of this plan's activities is not this
		// plan's problem (an orbit update is still worth a note).
		if len(ids) == 0 && !spec.Instant {
			continue
		}
		knock := ""
		if n := len(ids) - direct; n > 0 {
			knock = fmt.Sprintf(" %d more activit%s depend on its uplinks and will not run.", n, plural(n, "y", "ies"))
		}
		reason := ""
		if f.Reason != "" {
			reason = " (" + f.Reason + ")"
		}
		action := "resolve_fault"
		if spec.Instant {
			action = ""
		}
		rep.Attention = append(rep.Attention, Attention{
			Severity: spec.Severity, Code: string(f.Kind), FaultID: f.ID, Action: action, Runbook: spec.Runbook, ActivityIDs: ids,
			Message: fmt.Sprintf("%s %s%s. %s%s", f.Describe(satName, stationName), when, reason, spec.Effect, knock),
		})
	}
	for _, st := range statuses {
		if st.Stale {
			rep.Attention = append(rep.Attention, Attention{
				Severity: SeverityWarning, Code: "telemetry_stale",
				Message: fmt.Sprintf("No telemetry since %s: the control system is unreachable. States shown may be out of date; do not assume success.", st.StaleSince.Format("15:04:05Z")),
			})
			break
		}
	}

	for _, a := range p.Activities {
		st := activityState(a, statuses, now)
		rep.States[a.ID] = st
		rep.Summary[st]++

		switch st {
		case ActFailed:
			if a.Type == ActivityUplink {
				affected := activitiesInBatch(a.ID, statuses)
				rep.Attention = append(rep.Attention, Attention{
					Severity: SeverityError, Code: "uplink_failed", Action: "revise",
					ActivityIDs: append([]string{a.ID}, affected...),
					Message: fmt.Sprintf("%s on %s failed (%s). %d upcoming activit%s will not run unless re-uplinked in an earlier pass.",
						capitalize(what(a)), satName(a.SatelliteID), batchDetail(a.ID, statuses), len(affected), plural(len(affected), "y", "ies")),
				})
			} else {
				rep.Attention = append(rep.Attention, Attention{
					Severity: SeverityError, Code: a.Type.failCode(), ActivityIDs: []string{a.ID}, Action: "revise",
					Message: fmt.Sprintf("%s on %s failed: %s. %s", capitalize(what(a)), satName(a.SatelliteID), commandDetail(a.ID, statuses), a.Type.consequence()),
				})
			}
		case ActDegraded:
			if a.Type == ActivityUplink {
				affected := activitiesInBatch(a.ID, statuses)
				rep.Attention = append(rep.Attention, Attention{
					Severity: SeverityError, Code: "uplink_partial", Action: "revise", ActivityIDs: append([]string{a.ID}, affected...),
					Message: fmt.Sprintf("%s on %s loaded only partly (%s). %d activit%s are missing commands and must be re-uplinked.",
						capitalize(what(a)), satName(a.SatelliteID), batchDetail(a.ID, statuses), len(affected), plural(len(affected), "y", "ies")),
				})
			} else {
				rep.Attention = append(rep.Attention, Attention{
					Severity: SeverityWarning, Code: string(a.Type) + "_degraded", ActivityIDs: []string{a.ID}, Action: "revise",
					Message: fmt.Sprintf("%s on %s ran degraded: %s. %s", capitalize(what(a)), satName(a.SatelliteID), commandDetailState(a.ID, statuses, CmdDegraded), a.Type.degradedConsequence()),
				})
			}
		case ActMissed:
			rep.Attention = append(rep.Attention, Attention{
				Severity: SeverityError, Code: "activity_missed", ActivityIDs: []string{a.ID}, Action: "revise",
				Message: fmt.Sprintf("%s on %s did not run: its commands never reached the satellite. %s", capitalize(what(a)), satName(a.SatelliteID), a.Type.consequence()),
			})
		case ActPlanned:
			// Commands should be on board by now but aren't (uplink still pending
			// or failed): flag it before the activity is missed.
			if a.Type != ActivityUplink && FirstCommandTime(a).Before(now.Add(15*time.Minute)) && batchFailedFor(a.ID, statuses) {
				rep.Attention = append(rep.Attention, Attention{
					Severity: SeverityWarning, Code: "at_risk", ActivityIDs: []string{a.ID}, Action: "revise",
					Message: fmt.Sprintf("%s on %s starts at %s but its commands are not on board.", capitalize(what(a)), satName(a.SatelliteID), a.Start.Format("15:04:05Z")),
				})
			}
		}
	}

	// Constraint errors against current data (new orbit elements, station
	// outages) on activities that have not happened yet.
	// Issues a fault item above already explains are not repeated: the
	// operator sees the root cause once, with its runbook.
	explained := map[string]bool{}
	for _, at := range rep.Attention {
		if at.FaultID != "" {
			for _, id := range at.ActivityIDs {
				explained[id] = true
			}
		}
	}
	faultCodes := map[string]bool{"satellite_safe_mode": true, "payload_unavailable": true, "uplink_link_loss": true,
		"control_system_unavailable": true, "station_outage": true, "clock_offset": true, "downlink_degraded": true, "partial_uplink_risk": true, "uplink_lost": true}
	var invalid, reasons []string
	for _, is := range validation.Issues {
		if is.Severity != SeverityError {
			continue
		}
		byFault := faultCodes[is.Code] && !slices.ContainsFunc(is.ActivityIDs, func(id string) bool { return !explained[id] })
		hit := false
		for _, id := range is.ActivityIDs {
			if s := rep.States[id]; s == ActPlanned || s == ActOnBoard {
				hit = true
				if !slices.Contains(invalid, id) {
					invalid = append(invalid, id)
				}
			}
		}
		if hit && !byFault && !slices.Contains(reasons, is.Message) {
			reasons = append(reasons, is.Message)
		}
	}
	// Pre-pass go/no-go: shortly before each uplink, re-check what it is
	// about to load against the latest telemetry and orbit data. A load that
	// will fail on board (recorder full, command table full, geometry gone)
	// is caught while there is still time to revise, not after the fact.
	window := in.PrepassCheck
	if window <= 0 {
		window = 10 * time.Minute
	}
	carried := map[string][]string{} // uplink ID -> activity IDs it loads
	for _, c := range p.Commands {
		if !slices.Contains(carried[c.UplinkID], c.ActivityID) {
			carried[c.UplinkID] = append(carried[c.UplinkID], c.ActivityID)
		}
	}
	seenBatch := map[string]bool{}
	for _, st := range statuses {
		for _, b := range st.Batches {
			if seenBatch[b.UplinkID] {
				continue
			}
			seenBatch[b.UplinkID] = true
			if b.State != BatchScheduled || !b.Start.After(now) || b.Start.After(now.Add(window)) {
				continue
			}
			loads := append([]string{b.UplinkID}, carried[b.UplinkID]...)
			var hits, why []string
			for _, is := range validation.Issues {
				if is.Severity != SeverityError {
					continue
				}
				if faultCodes[is.Code] && !slices.ContainsFunc(is.ActivityIDs, func(id string) bool { return !explained[id] }) {
					continue // the fault item already says it
				}
				hit := false
				for _, id := range is.ActivityIDs {
					if slices.Contains(loads, id) {
						hit = true
						if !slices.Contains(hits, id) {
							hits = append(hits, id)
						}
					}
				}
				if hit && !slices.Contains(why, is.Message) {
					why = append(why, is.Message)
				}
			}
			if len(hits) == 0 {
				continue
			}
			reason := strings.Join(why[:min(2, len(why))], "; ")
			if len(why) > 2 {
				reason += fmt.Sprintf("; and %d more", len(why)-2)
			}
			ids := append([]string{b.UplinkID}, slices.DeleteFunc(hits, func(id string) bool { return id == b.UplinkID })...)
			rep.Attention = append(rep.Attention, Attention{
				Severity: SeverityError, Code: "uplink_no_go", ActivityIDs: ids, Action: "revise",
				Message: fmt.Sprintf("Pre-pass check NO-GO: uplink via %s to %s at %s (in %d min) would load commands that will fail on board: %s.",
					stationName(b.StationID), satName(b.SatelliteID), b.Start.Format("15:04:05Z"), int(math.Ceil(b.Start.Sub(now).Minutes())), reason),
				Runbook: []string{
					"Read the failed checks above: they use the latest telemetry (recorder fill, command table) and orbit data.",
					"Create a recovery revision. Committed work stays locked; fix or drop the failing activities (for example, book a downlink before the acquisition, or a later uplink).",
					"Approve and register the revision before the pass's registration cut-off, 2 min before it starts. It replaces the pending load.",
					"No time left: let the pass go, accept the failed activity, and record it in the shift log.",
				},
			})
		}
	}

	// Committed work that current data says will fail: it can no longer be
	// changed, but a replacement can be planned before it happens.
	for _, is := range validation.Issues {
		if is.Code != "committed_contact_at_risk" && is.Code != "committed_activity_at_risk" {
			continue
		}
		if is.Code == "committed_activity_at_risk" && explained[is.ActivityIDs[0]] {
			continue
		}
		if s := rep.States[is.ActivityIDs[0]]; s == ActPlanned || s == ActOnBoard {
			rep.Attention = append(rep.Attention, Attention{Severity: SeverityWarning, Code: is.Code, ActivityIDs: is.ActivityIDs, Action: "revise", Message: capitalize(is.Message) + "."})
		}
	}
	if len(invalid) > 0 {
		why := strings.Join(reasons[:min(2, len(reasons))], "; ")
		if len(reasons) > 2 {
			why += fmt.Sprintf("; and %d more", len(reasons)-2)
		}
		if why == "" {
			why = "the open faults above make them fail; create a recovery revision to re-plan them"
		}
		rep.Attention = append(rep.Attention, Attention{
			Severity: SeverityError, Code: "plan_invalidated", ActivityIDs: invalid, Action: "revise",
			Message: fmt.Sprintf("%d upcoming activit%s no longer pass validation against current orbit data and ground status: %s.",
				len(invalid), plural(len(invalid), "y", "ies"), why),
		})
	}

	slices.SortStableFunc(rep.Attention, func(a, b Attention) int {
		if a.Severity != b.Severity {
			if a.Severity == SeverityError {
				return -1
			}
			return 1
		}
		return 0
	})
	return rep
}

func activityState(a Activity, statuses []ExecutionStatus, now time.Time) ActivityState {
	for _, st := range statuses {
		if a.Type == ActivityUplink {
			for _, b := range st.Batches {
				if b.UplinkID != a.ID {
					continue
				}
				switch b.State {
				case BatchOnBoard:
					return ActCompleted
				case BatchPartial:
					return ActDegraded
				case BatchFailed:
					return ActFailed
				case BatchCancelled:
					return ActCancelled
				}
				if !now.Before(a.Start) {
					return ActInProgress
				}
				return ActPlanned
			}
			continue
		}
		var states []CommandState
		for _, c := range st.Commands {
			if c.ActivityID == a.ID {
				states = append(states, c.State)
			}
		}
		if len(states) == 0 {
			continue
		}
		count := func(s CommandState) int {
			n := 0
			for _, x := range states {
				if x == s {
					n++
				}
			}
			return n
		}
		done := count(CmdExecuted) + count(CmdDegraded)
		switch {
		case count(CmdFailed) > 0:
			return ActFailed
		case count(CmdSkipped) > 0:
			return ActMissed
		case count(CmdCancelled) == len(states):
			return ActCancelled
		case done == len(states) && count(CmdDegraded) > 0:
			return ActDegraded
		case count(CmdExecuted) == len(states):
			return ActCompleted
		case done > 0:
			return ActInProgress
		case count(CmdOnBoard) == len(states):
			return ActOnBoard
		default:
			return ActPlanned
		}
	}
	return ActUnknown
}

// activitiesInBatch lists activities whose commands were in the batch and have not run.
func activitiesInBatch(uplinkID string, statuses []ExecutionStatus) []string {
	var out []string
	for _, st := range statuses {
		for _, c := range st.Commands {
			if c.UplinkID == uplinkID && (c.State == CmdPending || c.State == CmdSkipped) && !slices.Contains(out, c.ActivityID) {
				out = append(out, c.ActivityID)
			}
		}
	}
	return out
}

func batchFailedFor(activityID string, statuses []ExecutionStatus) bool {
	for _, st := range statuses {
		for _, c := range st.Commands {
			if c.ActivityID != activityID {
				continue
			}
			for _, b := range st.Batches {
				if b.UplinkID == c.UplinkID {
					return b.State == BatchFailed
				}
			}
		}
	}
	return false
}

func batchDetail(uplinkID string, statuses []ExecutionStatus) string {
	for _, st := range statuses {
		for _, b := range st.Batches {
			if b.UplinkID == uplinkID && b.Detail != "" {
				return b.Detail
			}
		}
	}
	return "no acknowledgement"
}

func commandDetail(activityID string, statuses []ExecutionStatus) string {
	for _, st := range statuses {
		for _, c := range st.Commands {
			if c.ActivityID == activityID && c.State == CmdFailed {
				return fmt.Sprintf("%s reported %q", c.Opcode, c.Detail)
			}
		}
	}
	return "execution error"
}

func commandDetailState(activityID string, statuses []ExecutionStatus, state CommandState) string {
	for _, st := range statuses {
		for _, c := range st.Commands {
			if c.ActivityID == activityID && c.State == state && c.Detail != "" {
				return c.Detail
			}
		}
	}
	return "impaired execution"
}

func (t ActivityType) degradedConsequence() string {
	switch t {
	case ActivityImaging:
		return "Check product quality; re-task the order if it is unusable."
	case ActivityDownlink:
		return "Data is left on board; book an extra downlink before the recorder fills."
	}
	return ""
}

func (t ActivityType) failCode() string { return string(t) + "_failed" }

func (t ActivityType) consequence() string {
	switch t {
	case ActivityImaging:
		return "The customer order is not fulfilled; re-task it in the next opportunity."
	case ActivityDownlink:
		return "The data is still on board; book another downlink before the recorder fills."
	}
	return ""
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
