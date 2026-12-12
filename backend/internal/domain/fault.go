package domain

import (
	"fmt"
	"time"
)

// FaultKind identifies one of the fault types operations teams handle most
// often. The catalog below is ordered roughly by how often each occurs on a
// LEO smallsat constellation: ground-segment problems dominate, spacecraft
// anomalies are rarer but costlier.
type FaultKind string

const (
	FaultStationOutage    FaultKind = "station_outage"        // antenna, power, weather, maintenance
	FaultUplinkLoss       FaultKind = "uplink_link_loss"      // passes not acknowledged (RF interference, pointing)
	FaultDownlinkDegraded FaultKind = "downlink_degraded"     // rain fade, low elevation: reduced throughput
	FaultPartialUplink    FaultKind = "partial_uplink"        // CRC errors: part of a batch not loaded
	FaultClockDrift       FaultKind = "clock_drift"           // on-board time offset: commands run late or early
	FaultEphemeris        FaultKind = "ephemeris_error"       // orbit differs from prediction: geometry moved
	FaultSCSOutage        FaultKind = "control_system_outage" // ground software or network down
	FaultPayload          FaultKind = "payload_fault"         // SAR transmitter or receiver failure
	FaultRecorderDegraded FaultKind = "recorder_degraded"     // memory blocks lost: less storage
	FaultSafeMode         FaultKind = "safe_mode"             // spacecraft protects itself: timeline flushed
)

// FaultScope is what a fault applies to.
type FaultScope string

const (
	ScopeStation   FaultScope = "station"
	ScopeSatellite FaultScope = "satellite"
	ScopeSystem    FaultScope = "system"
)

// FaultSpec describes a fault type for operators: how it shows up, what it
// does and the runbook to follow.
type FaultSpec struct {
	Kind      FaultKind
	Title     string
	Category  string // ground segment, spacecraft, ground software, flight dynamics
	Scope     FaultScope
	Severity  Severity
	Detection string
	Effect    string
	Runbook   []string
	// Magnitude describes the fault's numeric parameter, if it has one.
	MagnitudeLabel   string
	MagnitudeUnit    string
	MagnitudeDefault float64
	MagnitudeMin     float64
	MagnitudeMax     float64
	// Instant faults happen once (an orbit update); the others have a duration.
	Instant bool
}

// FaultCatalog lists the supported fault types, most frequent first.
var FaultCatalog = []FaultSpec{
	{
		Kind: FaultStationOutage, Title: "Ground station outage", Category: "Ground segment", Scope: ScopeStation, Severity: SeverityError,
		Detection: "Station monitoring reports the antenna unavailable; passes fail with no lock.",
		Effect:    "Uplinks and downlinks through the station fail: commands are not delivered, data stays on board.",
		Runbook: []string{
			"Confirm the outage window with the station operator.",
			"Create a recovery revision; committed work stays locked.",
			"Delete contacts flagged station_outage and auto-schedule contacts at other stations.",
			"Get the revision approved and register it before the next uplink deadline.",
		},
	},
	{
		Kind: FaultUplinkLoss, Title: "Uplink link loss", Category: "Ground segment", Scope: ScopeStation, Severity: SeverityError,
		Detection: "Command batch not acknowledged by the spacecraft at the end of the pass.",
		Effect:    "The batch is not on board. Its activities will be missed unless re-uplinked.",
		Runbook: []string{
			"Check station RF logs for interference or pointing errors.",
			"Create a recovery revision; the affected activities become editable again.",
			"Auto-schedule contacts to re-uplink in an earlier pass at another station.",
			"Approve and register; verify the next acknowledgement.",
		},
	},
	{
		Kind: FaultDownlinkDegraded, Title: "Downlink degraded (rain fade)", Category: "Ground segment", Scope: ScopeStation, Severity: SeverityWarning,
		Detection: "Received data rate below nominal; frame error rate rising.",
		Effect:    "Only part of the recorder is emptied; the rest stays on board and fills later passes.",
		Runbook: []string{
			"Check the weather at the station; prefer other stations until it clears.",
			"Create a revision: the plan starts from the real recorder level from telemetry.",
			"Auto-schedule contacts to book extra downlinks for the leftover data.",
		},
		MagnitudeLabel: "throughput", MagnitudeUnit: "× nominal", MagnitudeDefault: 0.4, MagnitudeMin: 0.05, MagnitudeMax: 0.95,
	},
	{
		Kind: FaultPartialUplink, Title: "Partial uplink (CRC errors)", Category: "Ground segment", Scope: ScopeSatellite, Severity: SeverityWarning,
		Detection: "Load verification reports fewer commands on board than sent.",
		Effect:    "Some commands are missing; their activities will not run.",
		Runbook: []string{
			"Compare the load report with the sent batch to find the missing commands.",
			"Create a recovery revision: loaded work stays locked, missing work is re-commanded.",
			"Auto-schedule an extra uplink before the first missing command.",
		},
		MagnitudeLabel: "commands lost", MagnitudeUnit: "fraction", MagnitudeDefault: 0.5, MagnitudeMin: 0.05, MagnitudeMax: 1,
	},
	{
		Kind: FaultClockDrift, Title: "On-board clock drift", Category: "Spacecraft", Scope: ScopeSatellite, Severity: SeverityWarning,
		Detection: "Time telemetry differs from ground time beyond tolerance.",
		Effect:    "Time-tagged commands run late; acquisitions are displaced along track (~7.5 km per second).",
		Runbook: []string{
			"Uplink a time synchronisation command at the next pass.",
			"Mark the fault resolved once time telemetry is back within tolerance.",
			"Re-task acquisitions that ran while the clock was off.",
		},
		MagnitudeLabel: "offset", MagnitudeUnit: "s", MagnitudeDefault: 4, MagnitudeMin: -120, MagnitudeMax: 120,
	},
	{
		Kind: FaultEphemeris, Title: "Ephemeris error (orbit update)", Category: "Flight dynamics", Scope: ScopeSatellite, Severity: SeverityError,
		Detection: "New orbit determination differs from the elements used for planning.",
		Effect:    "Contact and access windows move; approved geometry may no longer hold.",
		Runbook: []string{
			"Review the plan validation against the new elements.",
			"Create a revision and move or replace acquisitions outside their access window.",
			"Re-check contacts; automation books replacements.",
		},
		MagnitudeLabel: "along-track shift", MagnitudeUnit: "s", MagnitudeDefault: 120, MagnitudeMin: -600, MagnitudeMax: 600,
		Instant: true,
	},
	{
		Kind: FaultSCSOutage, Title: "Control system outage", Category: "Ground software", Scope: ScopeSystem, Severity: SeverityError,
		Detection: "Control system API unreachable; telemetry stops updating.",
		Effect:    "No uplinks can be sent and telemetry is stale; registrations are queued and retried.",
		Runbook: []string{
			"Escalate to ground software on-call.",
			"Do not assume success: telemetry shown is stale until the system is back.",
			"Queued registrations are retried automatically (idempotent); check them after recovery.",
			"After recovery, review uplinks that were due during the outage.",
		},
	},
	{
		Kind: FaultPayload, Title: "Payload fault", Category: "Spacecraft", Scope: ScopeSatellite, Severity: SeverityError,
		Detection: "Payload built-in test failure; acquisition start reports an error.",
		Effect:    "Acquisitions on the satellite fail; customer orders are not fulfilled.",
		Runbook: []string{
			"Notify the spacecraft team; collect payload housekeeping telemetry.",
			"Re-task affected orders to other satellites with a recovery revision.",
			"Resolve the fault only after a successful payload self-test.",
		},
	},
	{
		Kind: FaultRecorderDegraded, Title: "Recorder degraded", Category: "Spacecraft", Scope: ScopeSatellite, Severity: SeverityWarning,
		Detection: "Mass-memory health telemetry reports failed blocks.",
		Effect:    "Less storage is available; acquisitions fail with recorder full unless data is downlinked sooner.",
		Runbook: []string{
			"Check the usable capacity reported by telemetry.",
			"Create a revision: storage checks use the reduced capacity.",
			"Downlink before each acquisition, or drop low-priority orders.",
		},
		MagnitudeLabel: "usable capacity", MagnitudeUnit: "fraction", MagnitudeDefault: 0.25, MagnitudeMin: 0.05, MagnitudeMax: 0.95,
	},
	{
		Kind: FaultSafeMode, Title: "Spacecraft safe mode", Category: "Spacecraft", Scope: ScopeSatellite, Severity: SeverityError,
		Detection: "Mode telemetry reports SAFE; payload off; sun-pointing attitude.",
		Effect:    "The on-board timeline is flushed and commanding is rejected until the spacecraft returns to nominal.",
		Runbook: []string{
			"Page the spacecraft engineer on duty; preserve telemetry for the investigation.",
			"Do not uplink until the spacecraft team commands it back to nominal.",
			"Mark the fault resolved when mode telemetry reports NOMINAL.",
			"Create a recovery revision; flushed activities must be re-commanded.",
		},
	},
}

// Spec returns the catalog entry for a fault kind.
func Spec(k FaultKind) (FaultSpec, bool) {
	for _, s := range FaultCatalog {
		if s.Kind == k {
			return s, true
		}
	}
	return FaultSpec{}, false
}

// Fault is one occurrence of a fault type.
type Fault struct {
	ID          string
	Kind        FaultKind
	SatelliteID int    // satellite-scope faults
	StationID   string // station-scope faults
	From        time.Time
	// To is the expected end. Zero means open-ended until resolved.
	To         time.Time
	Magnitude  float64
	Reason     string
	CreatedBy  string
	ResolvedAt time.Time
	ResolvedBy string
}

// End returns when the fault stops having an effect (zero: still open).
func (f Fault) End() time.Time {
	switch {
	case !f.ResolvedAt.IsZero() && (f.To.IsZero() || f.ResolvedAt.Before(f.To)):
		return f.ResolvedAt
	default:
		return f.To
	}
}

// ActiveAt reports whether the fault has an effect at t.
func (f Fault) ActiveAt(t time.Time) bool {
	if t.Before(f.From) {
		return false
	}
	end := f.End()
	return end.IsZero() || t.Before(end)
}

// Overlaps reports whether the fault has an effect anywhere in [from, to].
func (f Fault) Overlaps(from, to time.Time) bool {
	end := f.End()
	return f.From.Before(to) && (end.IsZero() || from.Before(end))
}

// Affects reports whether the fault applies to a satellite or station.
// System faults apply to everything.
func (f Fault) Affects(satID int, stationID string) bool {
	spec, _ := Spec(f.Kind)
	switch spec.Scope {
	case ScopeSystem:
		return true
	case ScopeStation:
		return stationID != "" && f.StationID == stationID
	default:
		return satID != 0 && f.SatelliteID == satID
	}
}

// Hits reports whether the fault spoils this activity directly: the right
// satellite or station, an activity type the fault acts on, and overlapping
// in time. (Activities that depend on a spoiled uplink are found separately.)
func (f Fault) Hits(a Activity) bool {
	spec, _ := Spec(f.Kind)
	if spec.Instant || !f.Affects(a.SatelliteID, a.StationID) || !f.Overlaps(a.Start, a.End) {
		return false
	}
	switch f.Kind {
	case FaultSCSOutage, FaultUplinkLoss, FaultPartialUplink:
		return a.Type == ActivityUplink
	case FaultDownlinkDegraded:
		return a.Type == ActivityDownlink
	case FaultPayload, FaultClockDrift:
		return a.Type == ActivityImaging
	case FaultRecorderDegraded:
		return a.Type != ActivityUplink
	}
	return true // station outage, safe mode
}

// KillsUplinks reports whether an uplink hit by this fault delivers nothing.
func (f Fault) KillsUplinks() bool {
	switch f.Kind {
	case FaultStationOutage, FaultUplinkLoss, FaultSCSOutage, FaultSafeMode:
		return true
	}
	return false
}

// Describe is a short human label, e.g. "Safe mode · SAR-DEMO-2".
func (f Fault) Describe(satName func(int) string, stationName func(string) string) string {
	spec, _ := Spec(f.Kind)
	switch spec.Scope {
	case ScopeStation:
		return fmt.Sprintf("%s · %s", spec.Title, stationName(f.StationID))
	case ScopeSatellite:
		return fmt.Sprintf("%s · %s", spec.Title, satName(f.SatelliteID))
	}
	return spec.Title
}

// FaultsAt returns faults of the kind affecting the satellite or station at t.
func FaultsAt(faults []Fault, kind FaultKind, satID int, stationID string, t time.Time) (Fault, bool) {
	for _, f := range faults {
		if f.Kind == kind && f.Affects(satID, stationID) && f.ActiveAt(t) {
			return f, true
		}
	}
	return Fault{}, false
}

// FaultsDuring returns the first fault of the kind affecting the satellite or
// station anywhere in [from, to].
func FaultsDuring(faults []Fault, kind FaultKind, satID int, stationID string, from, to time.Time) (Fault, bool) {
	for _, f := range faults {
		if f.Kind == kind && f.Affects(satID, stationID) && f.Overlaps(from, to) {
			return f, true
		}
	}
	return Fault{}, false
}

// OutagesOf converts station-outage faults to the Outage type that the
// validation rules and the simulator use.
func OutagesOf(faults []Fault) []Outage {
	var out []Outage
	for _, f := range faults {
		if f.Kind != FaultStationOutage {
			continue
		}
		to := f.End()
		if to.IsZero() {
			to = f.From.Add(100 * 365 * 24 * time.Hour)
		}
		out = append(out, Outage{ID: f.ID, StationID: f.StationID, From: f.From, To: to, Reason: f.Reason, CreatedBy: f.CreatedBy})
	}
	return out
}

// SpacecraftState is the latest telemetry summary for one satellite.
type SpacecraftState struct {
	SatelliteID    int
	Mode           string // NOMINAL or SAFE
	StorageMB      float64
	CapacityMB     float64
	ClockOffsetSec float64
	PayloadOK      bool
	// CommandsOnBoard is how many time-tagged commands wait in the
	// on-board table, which has CommandSlots slots.
	CommandsOnBoard int
	CommandSlots    int
	AsOf            time.Time
	Stale           bool
}

// FaultWindow is a fault's time window for messages: "10:30–11:30Z", or
// "from 10:30Z, no end time yet" for an open fault.
func FaultWindow(f Fault) string {
	if f.End().IsZero() {
		return "from " + f.From.UTC().Format("15:04Z") + ", no end time yet"
	}
	return f.From.UTC().Format("15:04") + "–" + f.End().UTC().Format("15:04Z")
}
