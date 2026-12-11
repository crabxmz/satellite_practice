package domain

import (
	"slices"
	"strings"
	"testing"
)

func cmd(act, uplink string, seq int, state CommandState) CommandStatus {
	return CommandStatus{Command: Command{SatelliteID: 1, Seq: seq, ActivityID: act, UplinkID: uplink, Opcode: "X"}, State: state}
}

func TestReconcileStates(t *testing.T) {
	in := fixture()
	p := in.Plan
	p.Status = PlanRegistered
	p.Activities = []Activity{
		uplink("U", 1, "tky", 12, 14),
		imaging("DONE", 1, 30, 30, good, &in),
		imaging("HALF", 1, 40, 30, good, &in),
		imaging("WAIT", 1, 50, 30, good, &in),
		imaging("FAIL", 1, 60, 30, good, &in),
		imaging("GONE", 1, 70, 30, good, &in),
		imaging("NODATA", 1, 80, 30, good, &in),
	}
	st := ExecutionStatus{
		Batches: []BatchStatus{{UplinkBatch: UplinkBatch{UplinkID: "U"}, State: BatchOnBoard}},
		Commands: []CommandStatus{
			cmd("DONE", "U", 1, CmdExecuted), cmd("DONE", "U", 2, CmdExecuted),
			cmd("HALF", "U", 3, CmdExecuted), cmd("HALF", "U", 4, CmdOnBoard),
			cmd("WAIT", "U", 5, CmdOnBoard),
			cmd("FAIL", "U", 6, CmdExecuted), {Command: Command{ActivityID: "FAIL", Opcode: "SAR_ACQ_START"}, State: CmdFailed, Detail: "payload fault"},
			cmd("GONE", "U", 8, CmdCancelled),
			cmd("NODATA", "U", 9, CmdSkipped),
		},
	}
	rep := Reconcile(p, []ExecutionStatus{st}, ValidationReport{}, in.Targets, in.Stations, in.Satellites, at(65))
	want := map[string]ActivityState{"U": ActCompleted, "DONE": ActCompleted, "HALF": ActInProgress, "WAIT": ActOnBoard, "FAIL": ActFailed, "GONE": ActCancelled, "NODATA": ActMissed}
	for id, s := range want {
		if rep.States[id] != s {
			t.Errorf("%s = %s, want %s", id, rep.States[id], s)
		}
	}
	var codes []string
	for _, a := range rep.Attention {
		codes = append(codes, a.Code)
	}
	if !slices.Contains(codes, "imaging_failed") || !slices.Contains(codes, "activity_missed") {
		t.Errorf("attention = %v", codes)
	}
	for _, a := range rep.Attention {
		if a.Code == "imaging_failed" && !strings.Contains(a.Message, "payload fault") {
			t.Errorf("failure detail missing: %s", a.Message)
		}
	}
}

func TestReconcileUplinkFailureAndInvalidation(t *testing.T) {
	in := fixture()
	p := in.Plan
	p.Status = PlanRegistered
	p.Activities = []Activity{uplink("U", 1, "tky", 12, 14), imaging("I", 1, 30, 30, good, &in), imaging("J", 1, 50, 30, good, &in)}
	st := ExecutionStatus{
		Batches:  []BatchStatus{{UplinkBatch: UplinkBatch{UplinkID: "U"}, State: BatchFailed, Detail: "station down"}},
		Commands: []CommandStatus{cmd("I", "U", 1, CmdPending), cmd("J", "U", 2, CmdPending)},
	}
	val := ValidationReport{Issues: []Issue{{Severity: SeverityError, Code: "no_contact", ActivityIDs: []string{"J"}}}}
	rep := Reconcile(p, []ExecutionStatus{st}, val, in.Targets, in.Stations, in.Satellites, at(20))
	if rep.States["U"] != ActFailed || rep.Attention[0].Code != "uplink_failed" {
		t.Fatalf("attention = %+v", rep.Attention)
	}
	if got := rep.Attention[0].ActivityIDs; !slices.Equal(got, []string{"U", "I", "J"}) {
		t.Errorf("affected = %v", got)
	}
	if !strings.Contains(rep.Attention[0].Message, "station down") {
		t.Errorf("message = %s", rep.Attention[0].Message)
	}
	found := false
	for _, a := range rep.Attention {
		found = found || (a.Code == "plan_invalidated" && slices.Equal(a.ActivityIDs, []string{"J"}))
	}
	if !found {
		t.Errorf("plan_invalidated missing: %+v", rep.Attention)
	}
}

func TestReconcilePrefersNewestRegistration(t *testing.T) {
	in := fixture()
	p := in.Plan
	locked := imaging("L", 1, 30, 30, good, &in)
	locked.Locked = true
	p.Activities = []Activity{locked, imaging("N", 1, 60, 30, good, &in)}
	parent := ExecutionStatus{Commands: []CommandStatus{cmd("L", "U0", 1, CmdExecuted), cmd("N", "U0", 2, CmdCancelled)}}
	child := ExecutionStatus{Commands: []CommandStatus{cmd("N", "U1", 1, CmdOnBoard)}}
	rep := Reconcile(p, []ExecutionStatus{child, parent}, ValidationReport{}, in.Targets, in.Stations, in.Satellites, at(40))
	if rep.States["L"] != ActCompleted || rep.States["N"] != ActOnBoard {
		t.Errorf("states = %v", rep.States)
	}
}

func TestReconcileWarnsAboutCommittedWorkAtRisk(t *testing.T) {
	in := fixture()
	p := in.Plan
	d := downlink("D", 1, "svb", 61, 69)
	d.Locked = true
	p.Activities = []Activity{d}
	st := ExecutionStatus{Commands: []CommandStatus{cmd("D", "U", 1, CmdOnBoard)}}
	val := ValidationReport{Issues: []Issue{{Severity: SeverityWarning, Code: "committed_contact_at_risk", Message: "committed downlink at Svalbard falls in a station outage", ActivityIDs: []string{"D"}}}}
	rep := Reconcile(p, []ExecutionStatus{st}, val, in.Targets, in.Stations, in.Satellites, at(30))
	if len(rep.Attention) != 1 || rep.Attention[0].Severity != SeverityWarning || rep.Attention[0].Code != "committed_contact_at_risk" {
		t.Errorf("attention = %+v", rep.Attention)
	}
}
