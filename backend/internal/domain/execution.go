package domain

import (
	"fmt"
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
)

// BatchState is the state of one uplink pass.
type BatchState string

const (
	BatchScheduled BatchState = "scheduled"
	BatchOnBoard   BatchState = "on_board"
	BatchFailed    BatchState = "failed"
	BatchCancelled BatchState = "cancelled"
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
	ActUnknown    ActivityState = "unknown" // no data from the control system
)

// Attention is something an operator must look at, and what to do about it.
type Attention struct {
	Severity    Severity
	Code        string
	Message     string
	ActivityIDs []string
	// Action is the suggested next step: "revise" (create a recovery
	// revision) or "" (information only).
	Action string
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
	var invalid, reasons []string
	for _, is := range validation.Issues {
		if is.Severity != SeverityError {
			continue
		}
		hit := false
		for _, id := range is.ActivityIDs {
			if s := rep.States[id]; s == ActPlanned || s == ActOnBoard {
				hit = true
				if !slices.Contains(invalid, id) {
					invalid = append(invalid, id)
				}
			}
		}
		if hit && !slices.Contains(reasons, is.Message) {
			reasons = append(reasons, is.Message)
		}
	}
	// Committed work that current data says will fail: it can no longer be
	// changed, but a replacement can be planned before it happens.
	for _, is := range validation.Issues {
		if is.Code != "committed_contact_at_risk" {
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
		switch {
		case count(CmdFailed) > 0:
			return ActFailed
		case count(CmdSkipped) > 0:
			return ActMissed
		case count(CmdCancelled) == len(states):
			return ActCancelled
		case count(CmdExecuted) == len(states):
			return ActCompleted
		case count(CmdExecuted) > 0:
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
