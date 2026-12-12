package domain

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Severity of a validation issue. Errors block approval. Warnings must be
// seen by the approver but do not block.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Issue is one constraint violation, linked to the activities that cause it
// so the UI can highlight them.
type Issue struct {
	Severity    Severity
	Code        string
	Message     string
	ActivityIDs []string
}

// SpacecraftLimits are the resource and geometry limits plans must respect.
// The values are illustrative for a ~100 kg-class SAR smallsat.
type SpacecraftLimits struct {
	StorageCapacityMB     float64
	ImagingDataRateMBps   map[ImagingMode]float64
	DownlinkRateMBps      float64
	MaxImagingSecPerOrbit float64 // power/thermal duty-cycle limit
	MinIncidenceDeg       float64
	MaxIncidenceDeg       float64
	SlewMargin            time.Duration // minimum gap between activities
	MinImaging            time.Duration
	MaxImaging            time.Duration
	MinDownlink           time.Duration
	MinUplink             time.Duration // command load + verification
	UplinkMargin          time.Duration // batch must be on board this long before its first command
	CommandLeadTime       time.Duration // commands must be uplinked this long before execution
	TLEWarnAge            time.Duration // elements this old: predictions are degrading
	MaxTLEAge             time.Duration // older elements make geometry checks unreliable
	// CommandTableSlots is the size of the on-board time-tagged command
	// table. Commands occupy a slot from the end of the uplink that loads
	// them until they execute.
	CommandTableSlots int
	// PrepassCheck is how long before an uplink pass the go/no-go check runs.
	PrepassCheck time.Duration
}

// DefaultLimits returns the demo spacecraft's limits.
func DefaultLimits() SpacecraftLimits {
	return SpacecraftLimits{
		StorageCapacityMB:     64_000,
		ImagingDataRateMBps:   map[ImagingMode]float64{ModeStripmap: 200, ModeSpotlight: 300},
		DownlinkRateMBps:      100, // ~800 Mbit/s X-band
		MaxImagingSecPerOrbit: 120,
		MinIncidenceDeg:       15,
		MaxIncidenceDeg:       45,
		SlewMargin:            60 * time.Second,
		MinImaging:            10 * time.Second,
		MaxImaging:            60 * time.Second,
		MinDownlink:           60 * time.Second,
		MinUplink:             90 * time.Second,
		UplinkMargin:          2 * time.Minute,
		CommandLeadTime:       10 * time.Minute,
		TLEWarnAge:            24 * time.Hour,
		MaxTLEAge:             72 * time.Hour,
		CommandTableSlots:     120,
		PrepassCheck:          10 * time.Minute,
	}
}

// IncidenceRange is the range of radar incidence angles over an imaging
// activity. Visible is false if the target dropped below the horizon.
type IncidenceRange struct {
	MinDeg, MaxDeg float64
	Visible        bool
}

// ValidationInput is everything the rules need. The use case computes the
// orbit-dependent parts (contacts, incidence) so the rules stay pure and
// easy to test.
type ValidationInput struct {
	Plan       Plan
	Now        time.Time
	Limits     SpacecraftLimits
	Satellites map[int]Satellite
	Stations   map[string]GroundStation
	Targets    map[string]Target
	Contacts   []Pass
	Incidence  map[string]IncidenceRange // by imaging activity ID
	Outages    []Outage
	// External are activities of other registered plans: commitments this
	// plan must not collide with (same satellite or same antenna).
	External []ExternalActivity
	// Faults are known anomalies (active or announced). Validation marks
	// every activity they will affect.
	Faults []Fault
	// InitialStorageMB is the recorder fill reported by telemetry. A plan
	// that starts now inherits it instead of assuming an empty recorder, so
	// data left by a failed or degraded downlink gets planned for.
	InitialStorageMB map[int]float64
	// StorageAsOf is when InitialStorageMB was measured. Acquisitions that
	// ended and downlinks that started before it are already reflected in
	// the telemetry, so they are not played again.
	StorageAsOf time.Time
}

// ExternalActivity is an activity owned by another registered plan.
type ExternalActivity struct {
	PlanID string
	Activity
}

// Outage is a period when a ground station cannot be used (maintenance,
// weather, equipment failure).
type Outage struct {
	ID        string
	StationID string
	From, To  time.Time
	Reason    string
	CreatedBy string
}

// Covers reports whether the outage overlaps [from, to].
func (o Outage) Covers(stationID string, from, to time.Time) bool {
	return o.StationID == stationID && from.Before(o.To) && o.From.Before(to)
}

// StoragePoint is the onboard storage use at a moment.
type StoragePoint struct {
	Time   time.Time
	UsedMB float64
}

// StorageProfile is one satellite's simulated storage over the plan.
type StorageProfile struct {
	SatelliteID int
	CapacityMB  float64
	Points      []StoragePoint
}

// ValidationReport is the result of checking a plan.
type ValidationReport struct {
	Issues  []Issue
	Storage []StorageProfile
}

// Count returns how many issues have the given severity.
func (r ValidationReport) Count(s Severity) int {
	n := 0
	for _, i := range r.Issues {
		if i.Severity == s {
			n++
		}
	}
	return n
}

// Validate runs every rule and returns the issues sorted with errors first.
func Validate(in ValidationInput) ValidationReport {
	v := &validator{in: in}
	acts := slices.Clone(in.Plan.Activities)
	slices.SortFunc(acts, func(a, b Activity) int { return a.Start.Compare(b.Start) })

	for _, a := range acts {
		v.checkShape(a)
	}
	v.checkOrbitDataAge(acts)
	v.checkOutages(acts)
	v.checkFaults(acts)
	v.checkExternal(acts)
	v.checkUplinkCoverage(acts)
	v.checkLostUplinks(acts)
	v.checkCommandTable()
	v.checkOverlaps(acts)
	v.checkAntennaConflicts(acts)
	v.checkDutyCycle(acts)
	storage := v.simulateStorage(acts)

	slices.SortStableFunc(v.issues, func(a, b Issue) int {
		if a.Severity != b.Severity {
			if a.Severity == SeverityError {
				return -1
			}
			return 1
		}
		return 0
	})
	return ValidationReport{Issues: v.issues, Storage: storage}
}

type validator struct {
	in     ValidationInput
	issues []Issue
}

func (v *validator) add(sev Severity, code string, ids []string, format string, args ...any) {
	v.issues = append(v.issues, Issue{Severity: sev, Code: code, Message: fmt.Sprintf(format, args...), ActivityIDs: ids})
}

// checkShape validates a single activity on its own.
func (v *validator) checkShape(a Activity) {
	ids := []string{a.ID}
	lim := v.in.Limits
	sat, ok := v.in.Satellites[a.SatelliteID]
	if !ok {
		v.add(SeverityError, "unknown_satellite", ids, "satellite %d is not in the fleet", a.SatelliteID)
		return
	}
	if !a.End.After(a.Start) {
		v.add(SeverityError, "bad_time_range", ids, "%s on %s ends before it starts", a.Type, sat.Name)
		return
	}
	if a.Start.Before(v.in.Plan.Start) || a.End.After(v.in.Plan.End) {
		v.add(SeverityError, "outside_plan_window", ids, "%s on %s is outside the plan window", a.Type, sat.Name)
	}
	// Lead time only matters while commands can still be changed: for new
	// activities in a draft. Locked activities and frozen plans are already
	// committed, and their execution is tracked separately.
	if !a.Locked && v.in.Plan.Status == PlanDraft && a.Start.Before(v.in.Now.Add(lim.CommandLeadTime)) {
		v.add(SeverityError, "too_late_to_command", ids,
			"%s on %s starts at %s, less than %s from now; commands cannot be uplinked in time",
			a.Type, sat.Name, a.Start.Format("15:04:05Z"), lim.CommandLeadTime)
	}

	switch a.Type {
	case ActivityImaging:
		t, ok := v.in.Targets[a.TargetID]
		if !ok {
			v.add(SeverityError, "unknown_target", ids, "imaging references unknown order %q", a.TargetID)
			return
		}
		if d := a.Duration(); d < lim.MinImaging || d > lim.MaxImaging {
			v.add(SeverityError, "imaging_duration", ids, "imaging of %s lasts %s; allowed %s–%s", t.Name, d, lim.MinImaging, lim.MaxImaging)
		}
		inc, ok := v.in.Incidence[a.ID]
		switch {
		case !ok || !inc.Visible:
			v.add(SeverityError, "target_not_visible", ids, "%s cannot see %s during the whole acquisition", sat.Name, t.Name)
		case inc.MinDeg < lim.MinIncidenceDeg || inc.MaxDeg > lim.MaxIncidenceDeg:
			v.add(SeverityError, "incidence_out_of_range", ids,
				"incidence angle on %s varies %.1f°–%.1f°; SAR needs %.0f°–%.0f°",
				t.Name, inc.MinDeg, inc.MaxDeg, lim.MinIncidenceDeg, lim.MaxIncidenceDeg)
		}
	case ActivityUplink:
		st, ok := v.in.Stations[a.StationID]
		if !ok {
			v.add(SeverityError, "unknown_station", ids, "uplink references unknown station %q", a.StationID)
			return
		}
		if a.Duration() < lim.MinUplink {
			v.add(SeverityError, "short_uplink", ids, "uplink via %s lasts %s; loading and verifying a command batch needs %s", st.Name, a.Duration(), lim.MinUplink)
		}
		if !v.insideContact(a) {
			v.add(SeverityError, "no_contact", ids, "%s is not visible from %s for the whole uplink %s–%s",
				sat.Name, st.Name, a.Start.Format("15:04:05Z"), a.End.Format("15:04:05Z"))
		}
	case ActivityDownlink:
		st, ok := v.in.Stations[a.StationID]
		if !ok {
			v.add(SeverityError, "unknown_station", ids, "downlink references unknown station %q", a.StationID)
			return
		}
		if a.Duration() < lim.MinDownlink {
			v.add(SeverityWarning, "short_downlink", ids, "downlink to %s is only %s; link setup overhead dominates", st.Name, a.Duration())
		}
		if !v.insideContact(a) {
			v.add(SeverityError, "no_contact", ids, "%s is not visible from %s for the whole downlink %s–%s",
				sat.Name, st.Name, a.Start.Format("15:04:05Z"), a.End.Format("15:04:05Z"))
		}
	default:
		v.add(SeverityError, "unknown_type", ids, "unknown activity type %q", a.Type)
	}
}

func (v *validator) insideContact(a Activity) bool {
	for _, c := range v.in.Contacts {
		if c.SatelliteID == a.SatelliteID && c.StationID == a.StationID &&
			!a.Start.Before(c.AOS) && !a.End.After(c.LOS) {
			return true
		}
	}
	return false
}

// checkOrbitDataAge warns when a satellite's elements are old. Contact
// windows and incidence angles then drift by seconds to minutes, which can
// put an approved plan outside its real geometry.
func (v *validator) checkOrbitDataAge(acts []Activity) {
	bySat := map[int][]string{}
	for _, a := range acts {
		bySat[a.SatelliteID] = append(bySat[a.SatelliteID], a.ID)
	}
	ids := make([]int, 0, len(bySat))
	for id := range bySat {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		sat, ok := v.in.Satellites[id]
		if !ok || v.in.Limits.MaxTLEAge == 0 {
			continue
		}
		switch age := v.in.Now.Sub(sat.Epoch); {
		case age > v.in.Limits.MaxTLEAge:
			v.add(SeverityWarning, "stale_orbit_data", bySat[id],
				"%s orbit elements are %.1f days old; refresh them before approving", sat.Name, age.Hours()/24)
		case v.in.Limits.TLEWarnAge > 0 && age > v.in.Limits.TLEWarnAge:
			v.add(SeverityWarning, "aging_orbit_data", bySat[id],
				"%s orbit elements are %.0f h old; acquisition timing and contact windows may be off by seconds", sat.Name, age.Hours())
		}
	}
}

// checkExternal: another registered plan already commands the satellite or
// books the antenna. Without this check two plans could both be approved and
// registered, and the spacecraft would receive conflicting commands.
func (v *validator) checkExternal(acts []Activity) {
	for _, a := range acts {
		if a.Locked {
			continue
		}
		for _, x := range v.in.External {
			b := x.Activity
			switch {
			case b.SatelliteID == a.SatelliteID && !CanShareTime(a, b) && a.Overlaps(b, v.in.Limits.SlewMargin):
				v.add(SeverityError, "conflicts_with_registered_plan", []string{a.ID},
					"%s already has a %s at %s–%s in registered plan %s", v.in.Satellites[a.SatelliteID].Name, b.Type,
					b.Start.Format("15:04:05Z"), b.End.Format("15:04:05Z"), x.PlanID)
			case a.IsGroundContact() && b.IsGroundContact() && a.StationID == b.StationID && a.SatelliteID != b.SatelliteID && a.Overlaps(b, 0):
				v.add(SeverityError, "antenna_booked", []string{a.ID},
					"%s antenna is booked %s–%s for %s by registered plan %s", v.in.Stations[a.StationID].Name,
					b.Start.Format("15:04:05Z"), b.End.Format("15:04:05Z"), v.in.Satellites[b.SatelliteID].Name, x.PlanID)
			default:
				continue
			}
			break
		}
	}
}

// checkFaults marks every activity that a known fault will affect, using
// the same codes the Operations view shows. New work gets an error (or a
// warning for degradations). Committed work, which can no longer change,
// gets a warning so a replacement can be planned.
func (v *validator) checkFaults(acts []Activity) {
	satName := func(id int) string { return v.in.Satellites[id].Name }
	for _, a := range acts {
		hit := func(kind FaultKind, station string) (Fault, bool) {
			return FaultsDuring(v.in.Faults, kind, a.SatelliteID, station, a.Start, a.End)
		}
		report := func(sev Severity, code string, f Fault, format string, args ...any) {
			if a.Locked {
				sev, code = SeverityWarning, "committed_activity_at_risk"
				format = "committed " + format + "; it cannot be changed, plan a replacement"
			}
			// The fault window tells the planner whether moving the activity helps.
			details := []string{FaultWindow(f)}
			if f.Reason != "" {
				details = append([]string{f.Reason}, details...)
			}
			msg := fmt.Sprintf(format, args...) + " (" + strings.Join(details, "; ") + ")"
			v.add(sev, code, []string{a.ID}, "%s", msg)
		}
		if f, ok := hit(FaultSafeMode, ""); ok {
			report(SeverityError, "satellite_safe_mode", f, "%s on %s falls in a safe-mode period: commanding is rejected and the timeline is flushed",
				a.Type, satName(a.SatelliteID))
			continue
		}
		switch a.Type {
		case ActivityImaging:
			if f, ok := hit(FaultPayload, ""); ok {
				report(SeverityError, "payload_unavailable", f, "acquisition on %s during a payload fault will fail", satName(a.SatelliteID))
			}
			if f, ok := hit(FaultClockDrift, ""); ok && math.Abs(f.Magnitude) > 1 {
				report(SeverityWarning, "clock_offset", f, "acquisition on %s would run %+.1f s off (on-board clock offset, ~%.0f km along track); synchronise the clock first",
					satName(a.SatelliteID), f.Magnitude, math.Abs(f.Magnitude)*7.5)
			}
		case ActivityUplink:
			if f, ok := hit(FaultSCSOutage, ""); ok {
				report(SeverityError, "control_system_unavailable", f, "uplink via %s falls in a control system outage: the batch cannot be sent", v.in.Stations[a.StationID].Name)
			}
			if f, ok := hit(FaultUplinkLoss, a.StationID); ok {
				report(SeverityError, "uplink_link_loss", f, "uplink via %s falls in a link-loss period: it will not be acknowledged", v.in.Stations[a.StationID].Name)
			}
			if f, ok := FaultsDuring(v.in.Faults, FaultPartialUplink, a.SatelliteID, "", a.Start, a.End); ok {
				report(SeverityWarning, "partial_uplink_risk", f, "uplink to %s may lose ~%.0f%% of its commands; schedule a redundant uplink", satName(a.SatelliteID), 100*f.Magnitude)
			}
		case ActivityDownlink:
			if f, ok := hit(FaultDownlinkDegraded, a.StationID); ok {
				report(SeverityWarning, "downlink_degraded", f, "downlink via %s will run at %.0f%% throughput", v.in.Stations[a.StationID].Name, 100*f.Magnitude)
			}
		}
	}
}

// checkOutages: a ground contact during a station outage will not happen.
func (v *validator) checkOutages(acts []Activity) {
	for _, a := range acts {
		if !a.IsGroundContact() {
			continue
		}
		for _, o := range v.in.Outages {
			if !o.Covers(a.StationID, a.Start, a.End) {
				continue
			}
			if a.Locked {
				// Already on board: it cannot be re-planned in this revision,
				// but the operator must know it will fail.
				v.add(SeverityWarning, "committed_contact_at_risk", []string{a.ID},
					"committed %s at %s falls in a station outage (%s) and will fail; plan a replacement contact",
					a.Type, v.in.Stations[a.StationID].Name, o.Reason)
			} else {
				v.add(SeverityError, "station_outage", []string{a.ID}, "%s at %s is during a station outage (%s, %s–%s)",
					a.Type, v.in.Stations[a.StationID].Name, o.Reason, o.From.Format("15:04Z"), o.To.Format("15:04Z"))
			}
			break
		}
	}
}

// checkUplinkCoverage: time-tagged commands only run if they reached the
// satellite in an uplink pass that ended, with margin, before the first
// command. "Registered" is not "on board".
func (v *validator) checkUplinkCoverage(acts []Activity) {
	for _, a := range UncoveredActivities(acts, v.in.Limits.UplinkMargin) {
		deadline := FirstCommandTime(a).Add(-v.in.Limits.UplinkMargin)
		v.add(SeverityError, "no_uplink", []string{a.ID},
			"commands for %s on %s must be uplinked by %s; no uplink of this satellite ends before then",
			a.Type, v.in.Satellites[a.SatelliteID].Name, deadline.Format("15:04:05Z"))
	}
	for _, u := range acts {
		if u.Type != ActivityUplink || u.Locked {
			continue
		}
		used := false
		for _, a := range acts {
			if a.SatelliteID == u.SatelliteID && NeedsCommands(a) && CarryingUplink(acts, a, v.in.Limits.UplinkMargin) == u.ID {
				used = true
				break
			}
		}
		if !used {
			v.add(SeverityWarning, "empty_uplink", []string{u.ID}, "uplink via %s carries no commands; the contact could be released",
				v.in.Stations[u.StationID].Name)
		}
	}
}

// checkLostUplinks: an uplink that a fault will kill delivers nothing, so
// every activity whose commands it carries fails too. Flagging them makes
// the real size of the problem visible when revising.
func (v *validator) checkLostUplinks(acts []Activity) {
	dead := map[string]string{} // uplink ID -> why
	for _, is := range v.issues {
		switch is.Code {
		case "station_outage", "uplink_link_loss", "control_system_unavailable", "satellite_safe_mode":
			for _, id := range is.ActivityIDs {
				if _, ok := dead[id]; !ok {
					dead[id] = is.Code
				}
			}
		}
	}
	if len(dead) == 0 {
		return
	}
	byID := map[string]Activity{}
	for _, a := range acts {
		byID[a.ID] = a
	}
	for _, a := range acts {
		if !NeedsCommands(a) {
			continue
		}
		up := CarryingUplink(acts, a, v.in.Limits.UplinkMargin)
		why, ok := dead[up]
		if !ok || byID[up].Type != ActivityUplink {
			continue
		}
		if _, own := dead[a.ID]; own {
			continue // already flagged by the fault itself
		}
		u := byID[up]
		v.add(SeverityError, "uplink_lost", []string{a.ID},
			"%s on %s depends on the uplink via %s at %s, which will fail (%s): its commands will not be delivered. Delete that uplink and auto-schedule contacts to pick another",
			a.Type, v.in.Satellites[a.SatelliteID].Name, v.in.Stations[u.StationID].Name, u.Start.Format("15:04Z"), strings.ReplaceAll(why, "_", " "))
	}
}

// checkCommandTable checks that the on-board time-tagged command table never
// overflows. A command takes a slot from the end of the uplink that loads
// it until it executes. Commands of locked activities are already on board
// from an earlier registration, so they take a slot from the start.
func (v *validator) checkCommandTable() {
	slots := v.in.Limits.CommandTableSlots
	if slots <= 0 {
		return
	}
	all := slices.Clone(v.in.Plan.Activities)
	locked := map[string]bool{}
	uplinks := map[string]Activity{}
	for i := range all {
		if all[i].Locked {
			locked[all[i].ID] = true
		}
		all[i].Locked = false
		if all[i].Type == ActivityUplink {
			uplinks[all[i].ID] = all[i]
		}
	}
	p := v.in.Plan
	p.Activities = all
	cmds, _ := GenerateCommands(p, v.in.Targets, v.in.Stations, v.in.Limits)
	type slot struct {
		loaded, executes time.Time
		sat              int
	}
	var held []slot
	for _, c := range cmds {
		if locked[c.ActivityID] {
			held = append(held, slot{loaded: time.Time{}, executes: c.Time, sat: c.SatelliteID})
		} else if u, ok := uplinks[c.UplinkID]; ok {
			held = append(held, slot{loaded: u.End, executes: c.Time, sat: c.SatelliteID})
		}
	}
	ids := make([]string, 0, len(uplinks))
	for id := range uplinks {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int { return uplinks[a].End.Compare(uplinks[b].End) })
	for _, id := range ids {
		u := uplinks[id]
		if locked[u.ID] {
			continue // already sent; the spacecraft is the authority now
		}
		n := 0
		for _, h := range held {
			if h.sat == u.SatelliteID && !h.loaded.After(u.End) && h.executes.After(u.End) {
				n++
			}
		}
		if n > slots {
			v.add(SeverityError, "command_table_full", []string{u.ID},
				"after the uplink via %s at %s, %s would hold %d time-tagged commands; the on-board table has %d slots. Book a later uplink so later activities load after earlier ones have executed",
				v.in.Stations[u.StationID].Name, u.End.Format("15:04:05Z"), v.in.Satellites[u.SatelliteID].Name, n, slots)
		}
	}
}

// NeedsCommands reports whether an activity produces on-board commands that
// must still be uplinked. Uplinks are ground-driven, and locked activities
// were commanded by an earlier registration.
func NeedsCommands(a Activity) bool {
	return a.Type != ActivityUplink && !a.Locked
}

// FirstCommandTime is when the earliest command of an activity runs.
func FirstCommandTime(a Activity) time.Time { return a.Start.Add(-slewLead) }

// CarryingUplink returns the ID of the uplink that delivers a's commands:
// the latest uncommitted uplink of the same satellite that ends at least
// margin before a's first command. It returns "" if there is none.
func CarryingUplink(acts []Activity, a Activity, margin time.Duration) string {
	deadline := FirstCommandTime(a).Add(-margin)
	best := ""
	var bestEnd time.Time
	for _, u := range acts {
		if u.Type != ActivityUplink || u.Locked || u.SatelliteID != a.SatelliteID || u.End.After(deadline) {
			continue
		}
		if best == "" || u.End.After(bestEnd) {
			best, bestEnd = u.ID, u.End
		}
	}
	return best
}

// UncoveredActivities lists activities whose commands no uplink delivers in time.
func UncoveredActivities(acts []Activity, margin time.Duration) []Activity {
	var out []Activity
	for _, a := range acts {
		if NeedsCommands(a) && CarryingUplink(acts, a, margin) == "" {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(x, y Activity) int { return x.Start.Compare(y.Start) })
	return out
}

// checkOverlaps: a satellite does one thing at a time and needs time to
// slew between activities.
func (v *validator) checkOverlaps(acts []Activity) {
	for i := range acts {
		for j := i + 1; j < len(acts); j++ {
			a, b := acts[i], acts[j]
			if a.SatelliteID != b.SatelliteID {
				continue
			}
			if b.Start.After(a.End.Add(v.in.Limits.SlewMargin)) {
				break // sorted by start: nothing later can overlap a
			}
			if CanShareTime(a, b) {
				continue
			}
			if a.Overlaps(b, v.in.Limits.SlewMargin) {
				name := v.in.Satellites[a.SatelliteID].Name
				if a.Overlaps(b, 0) {
					v.add(SeverityError, "activity_overlap", []string{a.ID, b.ID}, "%s has overlapping %s and %s activities", name, a.Type, b.Type)
				} else {
					v.add(SeverityError, "insufficient_slew_time", []string{a.ID, b.ID},
						"%s needs at least %s between %s and %s to re-point", name, v.in.Limits.SlewMargin, a.Type, b.Type)
				}
			}
		}
	}
}

// checkAntennaConflicts: one antenna can track one satellite at a time.
func (v *validator) checkAntennaConflicts(acts []Activity) {
	for i := range acts {
		for j := i + 1; j < len(acts); j++ {
			a, b := acts[i], acts[j]
			if !a.IsGroundContact() || !b.IsGroundContact() || a.StationID != b.StationID || a.SatelliteID == b.SatelliteID {
				continue
			}
			if a.Overlaps(b, 0) {
				v.add(SeverityError, "antenna_conflict", []string{a.ID, b.ID}, "%s antenna is booked by %s and %s at the same time",
					v.in.Stations[a.StationID].Name, v.in.Satellites[a.SatelliteID].Name, v.in.Satellites[b.SatelliteID].Name)
			}
		}
	}
}

// checkDutyCycle: SAR imaging draws far more power than solar panels supply
// and heats the payload, so imaging time per orbit is capped.
func (v *validator) checkDutyCycle(acts []Activity) {
	limit := v.in.Limits.MaxImagingSecPerOrbit
	reported := map[string]bool{}
	for _, a := range acts {
		if a.Type != ActivityImaging {
			continue
		}
		sat, ok := v.in.Satellites[a.SatelliteID]
		if !ok {
			continue
		}
		period := sat.OrbitalPeriod()
		windowStart := a.End.Add(-period)
		total := 0.0
		var ids []string
		for _, b := range acts {
			if b.Type == ActivityImaging && b.SatelliteID == a.SatelliteID && b.End.After(windowStart) && !b.Start.After(a.End) {
				total += b.Duration().Seconds()
				ids = append(ids, b.ID)
			}
		}
		key := fmt.Sprint(ids)
		if total > limit && !reported[key] {
			reported[key] = true
			v.add(SeverityError, "duty_cycle_exceeded", ids,
				"%s images %.0f s within one orbit (%.0f min); power/thermal limit is %.0f s",
				sat.Name, total, period.Minutes(), limit)
		}
	}
}

// simulateStorage plays activities forward per satellite: imaging fills the
// recorder and downlinks drain it. Storage starts at the telemetry fill
// (StorageAsOf) when there is one, otherwise empty at the plan start.
func (v *validator) simulateStorage(acts []Activity) []StorageProfile {
	lim := v.in.Limits
	asOf := v.in.StorageAsOf
	start := v.in.Plan.Start
	if asOf.After(start) {
		start = asOf
	}
	// alreadyCounted: the telemetry fill already includes this activity.
	// An acquisition adds its data when it ends, so one still running is
	// counted here; a downlink already started is not, which errs towards
	// a fuller recorder.
	alreadyCounted := func(a Activity) bool {
		if asOf.IsZero() {
			return false
		}
		if a.Type == ActivityImaging {
			return !a.End.After(asOf)
		}
		return a.Start.Before(asOf)
	}
	bySat := map[int][]Activity{}
	for _, a := range acts {
		bySat[a.SatelliteID] = append(bySat[a.SatelliteID], a)
	}
	ids := make([]int, 0, len(v.in.Satellites))
	for id := range v.in.Satellites {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	var out []StorageProfile
	for _, id := range ids {
		sat := v.in.Satellites[id]
		used := v.in.InitialStorageMB[id]
		pts := []StoragePoint{{Time: start, UsedMB: used}}
		var pending []string // imaging activities whose data is still on board
		if used > 0 {
			pending = append(pending, "")
		}
		for _, a := range bySat[id] {
			if a.Type == ActivityUplink || alreadyCounted(a) {
				continue
			}
			pts = append(pts, StoragePoint{Time: a.Start, UsedMB: used})
			switch a.Type {
			case ActivityImaging:
				used += lim.ImagingDataRateMBps[modeOrDefault(a.Mode)] * a.Duration().Seconds()
				pending = append(pending, a.ID)
				pts = append(pts, StoragePoint{Time: a.End, UsedMB: used})
				capMB := lim.StorageCapacityMB
				if f, ok := FaultsAt(v.in.Faults, FaultRecorderDegraded, id, "", a.Start); ok {
					capMB *= f.Magnitude
				}
				if used > capMB && a.Locked {
					// Committed: it can't be changed, but its data will be lost.
					v.add(SeverityWarning, "committed_activity_at_risk", []string{a.ID},
						"committed acquisition on %s would overflow the recorder (%.1f GB of %.0f GB usable); plan a downlink before it or accept the loss",
						sat.Name, used/1000, capMB/1000)
				} else if used > capMB {
					v.add(SeverityError, "storage_overflow", []string{a.ID},
						"%s recorder would hold %.1f GB after this acquisition; usable capacity is %.0f GB — schedule a downlink first",
						sat.Name, used/1000, capMB/1000)
				} else if used > 0.8*capMB {
					v.add(SeverityWarning, "storage_high", []string{a.ID}, "%s recorder reaches %.0f%% after this acquisition", sat.Name, 100*used/capMB)
				}
			case ActivityDownlink:
				if used == 0 {
					v.add(SeverityWarning, "empty_downlink", []string{a.ID}, "downlink on %s transfers no data (recorder is empty)", sat.Name)
					pts = append(pts, StoragePoint{Time: a.End, UsedMB: 0})
					continue
				}
				rate := lim.DownlinkRateMBps
				if f, ok := FaultsDuring(v.in.Faults, FaultDownlinkDegraded, 0, a.StationID, a.Start, a.End); ok {
					rate *= f.Magnitude
				}
				capacity := rate * a.Duration().Seconds()
				if capacity >= used {
					empty := a.Start.Add(time.Duration(used / rate * float64(time.Second)))
					used = 0
					pending = nil
					pts = append(pts, StoragePoint{Time: empty, UsedMB: 0}, StoragePoint{Time: a.End, UsedMB: 0})
				} else {
					used -= capacity
					pts = append(pts, StoragePoint{Time: a.End, UsedMB: used})
				}
			}
		}
		pts = append(pts, StoragePoint{Time: v.in.Plan.End, UsedMB: used})
		pending = slices.DeleteFunc(pending, func(s string) bool { return s == "" })
		if used > 0 && (len(pending) > 0 || v.in.InitialStorageMB[id] > 0) {
			v.add(SeverityWarning, "data_not_downlinked", pending,
				"%.1f GB imaged by %s is still on board at plan end; customers will not receive it", used/1000, sat.Name)
		}
		for i := range pts {
			pts[i].UsedMB = math.Round(pts[i].UsedMB)
		}
		out = append(out, StorageProfile{SatelliteID: id, CapacityMB: lim.StorageCapacityMB, Points: pts})
	}
	return out
}

func modeOrDefault(m ImagingMode) ImagingMode {
	if m == "" {
		return ModeStripmap
	}
	return m
}
