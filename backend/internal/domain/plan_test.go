package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	pStart = time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	pNow   = pStart.Add(-time.Hour)
)

func fixture() ValidationInput {
	return ValidationInput{
		Plan:   Plan{ID: "P1", Start: pStart, End: pStart.Add(24 * time.Hour), Status: PlanDraft},
		Now:    pNow,
		Limits: DefaultLimits(),
		Satellites: map[int]Satellite{
			1: {NoradID: 1, Name: "SAT-1", MeanMotionRevPerDay: 15, Epoch: pNow}, // 96 min period
			2: {NoradID: 2, Name: "SAT-2", MeanMotionRevPerDay: 15, Epoch: pNow},
		},
		Stations: map[string]GroundStation{"svb": {ID: "svb", Name: "Svalbard"}, "tky": {ID: "tky", Name: "Tokyo"}},
		Targets:  map[string]Target{"T1": {ID: "T1", Name: "Tokyo Bay", Location: Geodetic{LatDeg: 35.6, LonDeg: 139.8}}},
		Contacts: []Pass{
			{SatelliteID: 1, StationID: "tky", AOS: at(10), LOS: at(18)},
			{SatelliteID: 2, StationID: "tky", AOS: at(12), LOS: at(20)},
			{SatelliteID: 1, StationID: "svb", AOS: at(60), LOS: at(70)},
			{SatelliteID: 2, StationID: "svb", AOS: at(62), LOS: at(72)},
			{SatelliteID: 1, StationID: "tky", AOS: at(200), LOS: at(208)},
		},
		Incidence: map[string]IncidenceRange{},
	}
}

// at returns plan start + m minutes.
func at(m float64) time.Time { return pStart.Add(time.Duration(m * float64(time.Minute))) }

func imaging(id string, sat int, startMin, durSec float64, inc IncidenceRange, in *ValidationInput) Activity {
	a := Activity{ID: id, Type: ActivityImaging, SatelliteID: sat, TargetID: "T1", Mode: ModeStripmap,
		Start: at(startMin), End: at(startMin).Add(time.Duration(durSec * float64(time.Second)))}
	in.Incidence[id] = inc
	return a
}

func downlink(id string, sat int, station string, startMin, endMin float64) Activity {
	return Activity{ID: id, Type: ActivityDownlink, SatelliteID: sat, StationID: station, Start: at(startMin), End: at(endMin)}
}

func uplink(id string, sat int, station string, startMin, endMin float64) Activity {
	return Activity{ID: id, Type: ActivityUplink, SatelliteID: sat, StationID: station, Start: at(startMin), End: at(endMin)}
}

var good = IncidenceRange{MinDeg: 25, MaxDeg: 32, Visible: true}

func codes(r ValidationReport) []string {
	var out []string
	for _, i := range r.Issues {
		out = append(out, string(i.Severity)+":"+i.Code)
	}
	return out
}

func TestValidPlanHasNoIssues(t *testing.T) {
	in := fixture()
	in.Plan.Activities = []Activity{
		uplink("U", 1, "tky", 12, 14),
		imaging("A", 1, 30, 30, good, &in),
		downlink("B", 1, "svb", 61, 69),
	}
	r := Validate(in)
	if len(r.Issues) != 0 {
		t.Fatalf("unexpected issues: %v", codes(r))
	}
	// 30 s × 200 MB/s = 6 GB, then fully drained by an 8-minute downlink.
	sp := r.Storage[0]
	if max := slices.MaxFunc(sp.Points, func(a, b StoragePoint) int { return int(a.UsedMB - b.UsedMB) }); max.UsedMB != 6000 {
		t.Errorf("peak storage %.0f MB, want 6000", max.UsedMB)
	}
	if last := sp.Points[len(sp.Points)-1]; last.UsedMB != 0 {
		t.Errorf("storage at end %.0f MB, want 0", last.UsedMB)
	}
}

func TestValidationRules(t *testing.T) {
	cases := []struct {
		name  string
		build func(in *ValidationInput) []Activity
		want  string
	}{
		{"downlink outside contact", func(in *ValidationInput) []Activity {
			return []Activity{downlink("D", 1, "svb", 65, 75)} // contact ends at 70
		}, "error:no_contact"},
		{"downlink to station the satellite never sees", func(in *ValidationInput) []Activity {
			return []Activity{downlink("D", 2, "tky", 200, 205)}
		}, "error:no_contact"},
		{"antenna conflict", func(in *ValidationInput) []Activity {
			return []Activity{downlink("D1", 1, "svb", 62, 68), downlink("D2", 2, "svb", 64, 70)}
		}, "error:antenna_conflict"},
		{"overlap on one satellite", func(in *ValidationInput) []Activity {
			return []Activity{imaging("I", 1, 61, 30, good, in), downlink("D", 1, "svb", 61, 69)}
		}, "error:activity_overlap"},
		{"insufficient slew time", func(in *ValidationInput) []Activity {
			return []Activity{imaging("I", 1, 60, 30, good, in), downlink("D", 1, "svb", 61, 69)} // 30 s gap < 60 s
		}, "error:insufficient_slew_time"},
		{"incidence too steep", func(in *ValidationInput) []Activity {
			return []Activity{imaging("I", 1, 30, 30, IncidenceRange{MinDeg: 5, MaxDeg: 12, Visible: true}, in)}
		}, "error:incidence_out_of_range"},
		{"target not visible", func(in *ValidationInput) []Activity {
			return []Activity{imaging("I", 1, 30, 30, IncidenceRange{}, in)}
		}, "error:target_not_visible"},
		{"imaging too long", func(in *ValidationInput) []Activity {
			return []Activity{imaging("I", 1, 30, 90, good, in)}
		}, "error:imaging_duration"},
		{"duty cycle", func(in *ValidationInput) []Activity {
			return []Activity{imaging("I1", 1, 10, 50, good, in), imaging("I2", 1, 30, 50, good, in), imaging("I3", 1, 50, 50, good, in)}
		}, "error:duty_cycle_exceeded"},
		{"too late to command", func(in *ValidationInput) []Activity {
			in.Now = at(25)
			return []Activity{imaging("I", 1, 30, 30, good, in)}
		}, "error:too_late_to_command"},
		{"outside plan window", func(in *ValidationInput) []Activity {
			return []Activity{imaging("I", 1, 24*60+5, 30, good, in)}
		}, "error:outside_plan_window"},
		{"data never downlinked", func(in *ValidationInput) []Activity {
			return []Activity{imaging("I", 1, 30, 30, good, in)}
		}, "warning:data_not_downlinked"},
		{"empty downlink", func(in *ValidationInput) []Activity {
			return []Activity{downlink("D", 1, "svb", 61, 69)}
		}, "warning:empty_downlink"},
		{"stale orbit data", func(in *ValidationInput) []Activity {
			sat := in.Satellites[1]
			sat.Epoch = pNow.Add(-5 * 24 * time.Hour)
			in.Satellites[1] = sat
			return []Activity{imaging("I", 1, 30, 30, good, in), downlink("D", 1, "svb", 61, 69)}
		}, "warning:stale_orbit_data"},
		{"unknown target", func(in *ValidationInput) []Activity {
			a := imaging("I", 1, 30, 30, good, in)
			a.TargetID = "nope"
			return []Activity{a}
		}, "error:unknown_target"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := fixture()
			in.Plan.Activities = c.build(&in)
			got := codes(Validate(in))
			if !slices.Contains(got, c.want) {
				t.Errorf("issues = %v, want %s", got, c.want)
			}
		})
	}
}

func TestStorageOverflow(t *testing.T) {
	in := fixture()
	in.Limits.MaxImagingSecPerOrbit = 1e9 // isolate the storage rule
	for i := 0; i < 6; i++ {
		in.Plan.Activities = append(in.Plan.Activities, imaging(string(rune('A'+i)), 1, float64(300+i*100), 60, good, &in))
	}
	// 6 × 60 s × 200 MB/s = 72 GB > 64 GB.
	r := Validate(in)
	var overflow *Issue
	for i := range r.Issues {
		if r.Issues[i].Code == "storage_overflow" {
			overflow = &r.Issues[i]
		}
	}
	if overflow == nil || overflow.ActivityIDs[0] != "F" {
		t.Fatalf("expected overflow on the 6th acquisition, got %v", codes(r))
	}
	if r.Issues[0].Severity != SeverityError {
		t.Error("errors must be sorted before warnings")
	}
}

func TestPlanLifecycle(t *testing.T) {
	p := Plan{Status: PlanDraft, Activities: []Activity{{ID: "A"}}}
	p.Touch("alice", pNow, "edited", "")
	if p.Version != 1 || p.UpdatedBy != "alice" {
		t.Fatalf("touch did not record edit: %+v", p)
	}

	ok := ValidationReport{}
	cmds, sum := []Command{{Opcode: "X"}}, strings.Repeat("a", 64)

	if err := p.Approve("alice", pNow, ok, cmds, sum); !errors.Is(err, ErrFourEyes) {
		t.Errorf("author approving own plan: err = %v, want ErrFourEyes", err)
	}
	blocked := ValidationReport{Issues: []Issue{{Severity: SeverityError, Code: "x"}}}
	var be *ApprovalBlockedError
	if err := p.Approve("bob", pNow, blocked, cmds, sum); !errors.As(err, &be) {
		t.Errorf("approving with errors: err = %v, want ApprovalBlockedError", err)
	}
	if err := p.MarkRegistered("bob", pNow, "R1"); !errors.Is(err, ErrInvalidState) {
		t.Errorf("registering a draft: err = %v", err)
	}
	if err := p.Approve("bob", pNow, ok, cmds, sum); err != nil {
		t.Fatalf("valid approval failed: %v", err)
	}
	if p.Status != PlanApproved || p.Version != 2 || len(p.Commands) != 1 {
		t.Errorf("after approval: %+v", p)
	}
	if err := p.RequireDraft(); !errors.Is(err, ErrInvalidState) {
		t.Error("approved plan must be frozen")
	}
	if err := p.MarkRegistered("carol", pNow, "R1"); err != nil || p.Status != PlanRegistered {
		t.Errorf("register: %v %s", err, p.Status)
	}
	if got := len(p.Audit); got != 3 {
		t.Errorf("audit has %d entries, want 3", got)
	}
}

func TestCloneIsDeep(t *testing.T) {
	p := Plan{Activities: []Activity{{ID: "A"}}, Commands: []Command{{Params: []Param{{"k", "v"}}}}}
	c := p.Clone()
	c.Activities[0].ID = "changed"
	c.Commands[0].Params[0].Value = "changed"
	if p.Activities[0].ID != "A" || p.Commands[0].Params[0].Value != "v" {
		t.Error("Clone shares memory with the original")
	}
}

func TestGenerateCommandsIsDeterministicAndOrdered(t *testing.T) {
	in := fixture()
	p := in.Plan
	p.Activities = []Activity{
		downlink("D", 1, "svb", 61, 69),
		imaging("I", 1, 30, 30, good, &in),
		imaging("J", 2, 40, 20, good, &in),
	}
	cmds, sum := GenerateCommands(p, in.Targets, in.Stations, in.Limits)
	if len(cmds) != 18 {
		t.Fatalf("got %d commands, want 18 (6 per activity)", len(cmds))
	}
	seq := map[int]int{}
	var prev Command
	for i, c := range cmds {
		seq[c.SatelliteID]++
		if c.Seq != seq[c.SatelliteID] {
			t.Fatalf("command %d has seq %d, want %d", i, c.Seq, seq[c.SatelliteID])
		}
		if i > 0 && c.SatelliteID == prev.SatelliteID && c.Time.Before(prev.Time) {
			t.Fatalf("commands out of time order at %d", i)
		}
		prev = c
	}
	if cmds[0].Opcode != "ATT_SLEW" || cmds[2].Opcode != "SAR_ACQ_START" {
		t.Errorf("unexpected template order: %s, %s", cmds[0].Opcode, cmds[2].Opcode)
	}

	slices.Reverse(p.Activities)
	_, sum2 := GenerateCommands(p, in.Targets, in.Stations, in.Limits)
	if sum != sum2 {
		t.Error("checksum depends on activity order")
	}
	p.Activities[0].End = p.Activities[0].End.Add(time.Second)
	if _, sum3 := GenerateCommands(p, in.Targets, in.Stations, in.Limits); sum3 == sum {
		t.Error("checksum did not change when the plan changed")
	}
}

func TestDiffActivities(t *testing.T) {
	before := []Activity{
		{ID: "A", Start: at(10), End: at(11)},
		{ID: "B", Start: at(20), End: at(21)},
		{ID: "C", Start: at(30), End: at(31)},
	}
	after := []Activity{
		{ID: "A", Start: at(10), End: at(11)},                 // unchanged
		{ID: "B", Start: at(20.5), End: at(21.5)},             // moved
		{ID: "D", Start: at(40), End: at(41), StationID: "x"}, // added
	}
	changes := DiffActivities(before, after)
	got := map[string]ChangeKind{}
	for _, c := range changes {
		got[c.ActivityID] = c.Kind
	}
	want := map[string]ChangeKind{"B": ChangeModified, "C": ChangeRemoved, "D": ChangeAdded}
	if len(got) != len(want) {
		t.Fatalf("changes = %v", got)
	}
	for id, k := range want {
		if got[id] != k {
			t.Errorf("%s: %s, want %s", id, got[id], k)
		}
	}
	for _, c := range changes {
		if c.ActivityID == "B" && !slices.Equal(c.Fields, []string{"start", "end"}) {
			t.Errorf("modified fields = %v", c.Fields)
		}
	}
}

func TestUplinkRules(t *testing.T) {
	t.Run("commands need an uplink that ends in time", func(t *testing.T) {
		in := fixture()
		in.Plan.Activities = []Activity{uplink("U", 1, "tky", 12, 14), imaging("I", 1, 15, 30, good, &in)}
		// First command at 14:10, deadline 12:10, but the uplink ends at 14:00.
		got := codes(Validate(in))
		if !slices.Contains(got, "error:no_uplink") || !slices.Contains(got, "warning:empty_uplink") {
			t.Errorf("issues = %v", got)
		}
	})
	t.Run("uplink and downlink may share a pass at the same station", func(t *testing.T) {
		in := fixture()
		in.Plan.Activities = []Activity{
			uplink("U0", 1, "tky", 10.5, 12.5),
			imaging("I", 1, 30, 30, good, &in),
			downlink("D", 1, "svb", 61, 69),
			uplink("U1", 1, "svb", 62, 64), // same pass as D: allowed
			imaging("J", 1, 120, 20, good, &in),
		}
		if got := Validate(in); got.Count(SeverityError) != 0 {
			t.Errorf("issues = %v", got)
		}
	})
	t.Run("antenna conflict applies to uplinks of different satellites", func(t *testing.T) {
		in := fixture()
		in.Plan.Activities = []Activity{uplink("U1", 1, "tky", 12, 14), uplink("U2", 2, "tky", 13, 15)}
		if got := codes(Validate(in)); !slices.Contains(got, "error:antenna_conflict") {
			t.Errorf("issues = %v", got)
		}
	})
	t.Run("short uplink", func(t *testing.T) {
		in := fixture()
		in.Plan.Activities = []Activity{uplink("U", 1, "tky", 12, 12.5)}
		if got := codes(Validate(in)); !slices.Contains(got, "error:short_uplink") {
			t.Errorf("issues = %v", got)
		}
	})
	t.Run("station outage", func(t *testing.T) {
		in := fixture()
		in.Outages = []Outage{{StationID: "tky", From: at(0), To: at(60), Reason: "antenna maintenance"}}
		in.Plan.Activities = []Activity{uplink("U", 1, "tky", 12, 14), imaging("I", 1, 30, 30, good, &in)}
		if got := codes(Validate(in)); !slices.Contains(got, "error:station_outage") {
			t.Errorf("issues = %v", got)
		}
	})
	t.Run("a committed contact in an outage is a warning, not an error", func(t *testing.T) {
		in := fixture()
		in.Outages = []Outage{{StationID: "svb", From: at(55), To: at(80), Reason: "storm"}}
		d := downlink("D", 1, "svb", 61, 69)
		d.Locked = true
		in.Plan.Activities = []Activity{d}
		got := codes(Validate(in))
		if !slices.Contains(got, "warning:committed_contact_at_risk") || slices.Contains(got, "error:station_outage") {
			t.Errorf("issues = %v", got)
		}
	})
	t.Run("locked activities need no new uplink and ignore lead time", func(t *testing.T) {
		in := fixture()
		in.Now = at(29)
		a := imaging("I", 1, 30, 30, good, &in)
		a.Locked = true
		in.Plan.Activities = []Activity{a}
		if got := Validate(in); got.Count(SeverityError) != 0 {
			t.Errorf("issues = %v", got)
		}
	})
	t.Run("frozen plans are not judged on lead time", func(t *testing.T) {
		in := fixture()
		in.Now = at(29)
		in.Plan.Status = PlanRegistered
		in.Plan.Activities = []Activity{uplink("U", 1, "tky", 12, 14), imaging("I", 1, 30, 30, good, &in)}
		if got := codes(Validate(in)); slices.Contains(got, "error:too_late_to_command") {
			t.Errorf("issues = %v", got)
		}
	})
}

func TestCommandsAreAssignedToTheLatestUplink(t *testing.T) {
	in := fixture()
	p := in.Plan
	p.Activities = []Activity{
		uplink("U1", 1, "tky", 10.5, 12.5),
		imaging("I", 1, 30, 30, good, &in),
		uplink("U2", 1, "svb", 60, 62),
		downlink("D", 1, "svb", 61, 69), // first command 60:10, before U2 ends → carried by U1
		imaging("J", 1, 120, 20, good, &in),
	}
	locked := imaging("L", 1, 5, 20, good, &in)
	locked.Locked = true
	p.Activities = append(p.Activities, locked)

	cmds, _ := GenerateCommands(p, in.Targets, in.Stations, in.Limits)
	by := map[string]string{}
	for _, c := range cmds {
		by[c.ActivityID] = c.UplinkID
	}
	want := map[string]string{"I": "U1", "D": "U1", "J": "U2"}
	for id, u := range want {
		if by[id] != u {
			t.Errorf("%s carried by %q, want %q", id, by[id], u)
		}
	}
	if _, ok := by["L"]; ok {
		t.Error("locked activity must not be commanded again")
	}
	batches := Batches(p, cmds)
	if len(batches) != 2 || batches[0].UplinkID != "U1" || batches[0].Commands != 12 || batches[1].Commands != 6 {
		t.Errorf("batches = %+v", batches)
	}
}
