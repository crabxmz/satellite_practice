package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Param is a command argument. A slice keeps the order deterministic,
// which a map would not.
type Param struct{ Key, Value string }

// Command is one time-tagged telecommand. The satellite stores it and runs
// it at Time without ground contact.
type Command struct {
	Seq         int // per-satellite sequence number
	Time        time.Time
	SatelliteID int
	ActivityID  string
	// UplinkID is the uplink pass that carries this command to the satellite.
	UplinkID string
	Opcode   string
	Params   []Param
}

func (c Command) canonical() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%s|%s|%s|%s", c.SatelliteID, c.Seq, c.Time.UTC().Format(time.RFC3339), c.ActivityID, c.UplinkID, c.Opcode)
	for _, p := range c.Params {
		fmt.Fprintf(&b, "|%s=%s", p.Key, p.Value)
	}
	return b.String()
}

// Timings of the command templates, relative to activity start and end. All
// preparation fits inside SpacecraftLimits.SlewMargin, so commands of
// neighbouring activities never interleave.
const (
	slewLead     = 50 * time.Second
	payloadLead  = 20 * time.Second
	txLead       = 10 * time.Second
	afterwardGap = 5 * time.Second
)

// GenerateCommands expands each activity into its command template and
// numbers the commands per satellite in time order. The same plan always
// produces the same sequence and checksum, so a reviewer can verify that
// what is uplinked is what was approved.
func GenerateCommands(p Plan, targets map[string]Target, stations map[string]GroundStation, limits SpacecraftLimits) ([]Command, string) {
	var cmds []Command
	for _, a := range p.Activities {
		if !NeedsCommands(a) {
			continue // uplinks are ground-driven; locked activities were commanded earlier
		}
		uplink := CarryingUplink(p.Activities, a, limits.UplinkMargin)
		add := func(t time.Time, op string, params ...Param) {
			cmds = append(cmds, Command{Time: t.UTC(), SatelliteID: a.SatelliteID, ActivityID: a.ID, UplinkID: uplink, Opcode: op, Params: params})
		}
		switch a.Type {
		case ActivityImaging:
			t := targets[a.TargetID]
			mode := string(modeOrDefault(a.Mode))
			add(a.Start.Add(-slewLead), "ATT_SLEW",
				Param{"pointing", "TARGET"}, Param{"lat", fmt.Sprintf("%.4f", t.Location.LatDeg)}, Param{"lon", fmt.Sprintf("%.4f", t.Location.LonDeg)})
			add(a.Start.Add(-payloadLead), "SAR_PWR_ON", Param{"mode", strings.ToUpper(mode)})
			add(a.Start, "SAR_ACQ_START", Param{"order", a.TargetID}, Param{"mode", strings.ToUpper(mode)}, Param{"duration_s", fmt.Sprintf("%.0f", a.Duration().Seconds())})
			add(a.End, "SAR_ACQ_STOP")
			add(a.End.Add(afterwardGap), "SAR_PWR_OFF")
			add(a.End.Add(afterwardGap), "ATT_SLEW", Param{"pointing", "NADIR"})
		case ActivityDownlink:
			add(a.Start.Add(-slewLead), "ATT_SLEW", Param{"pointing", "STATION"}, Param{"station", a.StationID})
			add(a.Start.Add(-txLead), "XBAND_TX_ON", Param{"rate_mbps", fmt.Sprintf("%.0f", limits.DownlinkRateMBps*8)})
			add(a.Start, "DL_START", Param{"queue", "FIFO"}, Param{"station", stations[a.StationID].ID})
			add(a.End, "DL_STOP")
			add(a.End.Add(afterwardGap), "XBAND_TX_OFF")
			add(a.End.Add(afterwardGap), "ATT_SLEW", Param{"pointing", "NADIR"})
		}
	}

	slices.SortStableFunc(cmds, func(a, b Command) int {
		if a.SatelliteID != b.SatelliteID {
			return a.SatelliteID - b.SatelliteID
		}
		return a.Time.Compare(b.Time)
	})
	seq := map[int]int{}
	for i := range cmds {
		seq[cmds[i].SatelliteID]++
		cmds[i].Seq = seq[cmds[i].SatelliteID]
	}
	return cmds, Checksum(cmds)
}

// UplinkBatch is the set of commands one uplink pass delivers.
type UplinkBatch struct {
	UplinkID    string
	SatelliteID int
	StationID   string
	Start, End  time.Time
	Commands    int
}

// Batches groups commands by the uplink that carries them, in uplink order.
func Batches(p Plan, cmds []Command) []UplinkBatch {
	count := map[string]int{}
	for _, c := range cmds {
		count[c.UplinkID]++
	}
	var out []UplinkBatch
	for _, a := range p.Activities {
		if a.Type == ActivityUplink && !a.Locked {
			out = append(out, UplinkBatch{UplinkID: a.ID, SatelliteID: a.SatelliteID, StationID: a.StationID, Start: a.Start, End: a.End, Commands: count[a.ID]})
		}
	}
	slices.SortFunc(out, func(x, y UplinkBatch) int { return x.End.Compare(y.End) })
	return out
}

// Checksum is the SHA-256 of the canonical command list.
func Checksum(cmds []Command) string {
	h := sha256.New()
	for _, c := range cmds {
		h.Write([]byte(c.canonical()))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ChangeKind classifies a difference between two plan revisions.
type ChangeKind string

const (
	ChangeAdded    ChangeKind = "added"
	ChangeRemoved  ChangeKind = "removed"
	ChangeModified ChangeKind = "modified"
)

// Change is one activity-level difference between revisions.
type Change struct {
	Kind       ChangeKind
	ActivityID string
	Before     *Activity
	After      *Activity
	Fields     []string
}

// DiffActivities compares two revisions by activity ID. Revisions keep the
// IDs of the activities they inherit, so "moved by 30 s" shows up as a
// modification and not as a remove plus an add.
func DiffActivities(before, after []Activity) []Change {
	old := map[string]Activity{}
	for _, a := range before {
		old[a.ID] = a
	}
	var out []Change
	seen := map[string]bool{}
	for _, a := range after {
		seen[a.ID] = true
		b, ok := old[a.ID]
		if !ok {
			a := a
			out = append(out, Change{Kind: ChangeAdded, ActivityID: a.ID, After: &a})
			continue
		}
		var fields []string
		if !a.Start.Equal(b.Start) {
			fields = append(fields, "start")
		}
		if !a.End.Equal(b.End) {
			fields = append(fields, "end")
		}
		if a.SatelliteID != b.SatelliteID {
			fields = append(fields, "satellite")
		}
		if a.TargetID != b.TargetID {
			fields = append(fields, "target")
		}
		if a.StationID != b.StationID {
			fields = append(fields, "station")
		}
		if a.Mode != b.Mode {
			fields = append(fields, "mode")
		}
		if len(fields) > 0 {
			a, b := a, b
			out = append(out, Change{Kind: ChangeModified, ActivityID: a.ID, Before: &b, After: &a, Fields: fields})
		}
	}
	for _, b := range before {
		if !seen[b.ID] {
			b := b
			out = append(out, Change{Kind: ChangeRemoved, ActivityID: b.ID, Before: &b})
		}
	}
	slices.SortStableFunc(out, func(x, y Change) int {
		tx, ty := changeTime(x), changeTime(y)
		return tx.Compare(ty)
	})
	return out
}

func changeTime(c Change) time.Time {
	if c.After != nil {
		return c.After.Start
	}
	return c.Before.Start
}
