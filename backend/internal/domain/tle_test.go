package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Public ISS element set (2008), the classic example from Wikipedia.
const (
	issName  = "ISS (ZARYA)"
	issLine1 = "1 25544U 98067A   08264.51782528 -.00002182  00000-0 -11606-4 0  2927"
	issLine2 = "2 25544  51.6416 247.4627 0006703 130.5360 325.0288 15.72125391563537"
)

func TestParseTLE(t *testing.T) {
	sat, err := ParseTLE(issName, issLine1, issLine2)
	if err != nil {
		t.Fatalf("ParseTLE: %v", err)
	}
	if sat.NoradID != 25544 {
		t.Errorf("NoradID = %d, want 25544", sat.NoradID)
	}
	if sat.Name != issName {
		t.Errorf("Name = %q", sat.Name)
	}
	if sat.InclinationDeg != 51.6416 {
		t.Errorf("InclinationDeg = %v", sat.InclinationDeg)
	}
	// Day 264.51782528 of 2008 = 20 Sep 2008 12:25:40.104 UTC.
	want := time.Date(2008, 9, 20, 12, 25, 40, 104_000_000, time.UTC)
	if d := sat.Epoch.Sub(want); d > time.Millisecond || d < -time.Millisecond {
		t.Errorf("Epoch = %v, want %v", sat.Epoch, want)
	}
	if p := sat.OrbitalPeriod(); p < 91*time.Minute || p > 92*time.Minute {
		t.Errorf("OrbitalPeriod = %v, want ~91.6 min", p)
	}
}

func TestParseTLERejectsBadInput(t *testing.T) {
	corrupt := []byte(issLine2)
	corrupt[10] = '9' // change inclination digit without fixing checksum

	cases := map[string][2]string{
		"short line":        {issLine1[:60], issLine2},
		"swapped lines":     {issLine2, issLine1},
		"bad checksum":      {issLine1, string(corrupt)},
		"mismatched number": {issLine1, fixChecksum(strings.Replace(issLine2, "25544", "25545", 1))},
		"garbage field":     {issLine1, fixChecksum(issLine2[:52] + "15.7x125391" + issLine2[63:])},
	}
	for name, lines := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseTLE("x", lines[0], lines[1])
			if !errors.Is(err, ErrInvalidTLE) {
				t.Fatalf("err = %v, want ErrInvalidTLE", err)
			}
		})
	}
}

func TestParseTLEText(t *testing.T) {
	text := issName + "\n" + issLine1 + "\n" + issLine2 + "\n\n" + issLine1 + "\r\n" + issLine2 + "\n"
	sats, err := ParseTLEText(text)
	if err != nil {
		t.Fatalf("ParseTLEText: %v", err)
	}
	if len(sats) != 2 {
		t.Fatalf("got %d satellites, want 2", len(sats))
	}
	if sats[1].Name != "NORAD 25544" {
		t.Errorf("unnamed set got name %q", sats[1].Name)
	}

	if _, err := ParseTLEText(issName + "\n" + issLine1 + "\n"); err == nil {
		t.Error("expected error for incomplete set")
	}
}

func fixChecksum(line string) string {
	return line[:68] + string(rune('0'+TLEChecksum(line)))
}

func TestShiftAlongTrack(t *testing.T) {
	sat, _ := ParseTLE(issName, issLine1, issLine2)
	moved, err := ShiftAlongTrack(sat, 30)
	if err != nil {
		t.Fatal(err)
	}
	// 15.72 rev/day = 0.06550 deg/s → +1.9652° of mean anomaly.
	if moved.TLE.Line2[43:51] != "326.9940" {
		t.Errorf("mean anomaly field = %q", moved.TLE.Line2[43:51])
	}
	if moved.TLE.Line1 != sat.TLE.Line1 || moved.Epoch != sat.Epoch {
		t.Error("only the mean anomaly may change")
	}
	back, _ := ShiftAlongTrack(moved, -30)
	if back.TLE.Line2[43:51] != sat.TLE.Line2[43:51] {
		t.Errorf("round trip = %q", back.TLE.Line2[43:51])
	}
}
