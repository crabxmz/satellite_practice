package domain

import (
	"bufio"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const tleLineLength = 69

// ParseTLE validates a two-line element set and builds a Satellite from it.
//
// Validation is strict on purpose: the line length, line numbers, catalog
// numbers and checksums are all checked, and every numeric field the SGP4
// model reads is parsed here first. Bad input is rejected before it reaches
// the orbit model.
func ParseTLE(name, line1, line2 string) (Satellite, error) {
	line1 = strings.TrimRight(line1, " \r\n")
	line2 = strings.TrimRight(line2, " \r\n")

	if len(line1) != tleLineLength || len(line2) != tleLineLength {
		return Satellite{}, fmt.Errorf("%w: lines must be %d characters", ErrInvalidTLE, tleLineLength)
	}
	if line1[0] != '1' || line2[0] != '2' {
		return Satellite{}, fmt.Errorf("%w: unexpected line numbers", ErrInvalidTLE)
	}
	for i, l := range []string{line1, line2} {
		if err := verifyChecksum(l); err != nil {
			return Satellite{}, fmt.Errorf("%w: line %d: %v", ErrInvalidTLE, i+1, err)
		}
	}

	num1, err := strconv.Atoi(strings.TrimSpace(line1[2:7]))
	if err != nil {
		return Satellite{}, fmt.Errorf("%w: catalog number: %v", ErrInvalidTLE, err)
	}
	num2, err := strconv.Atoi(strings.TrimSpace(line2[2:7]))
	if err != nil || num1 != num2 {
		return Satellite{}, fmt.Errorf("%w: catalog numbers do not match", ErrInvalidTLE)
	}

	epoch, err := parseEpoch(line1[18:32])
	if err != nil {
		return Satellite{}, fmt.Errorf("%w: epoch: %v", ErrInvalidTLE, err)
	}

	// Fields read by the SGP4 implementation. Parsing them here means the
	// third-party parser never sees malformed numbers.
	numeric := []struct {
		name  string
		value string
	}{
		{"mean motion derivative", strings.ReplaceAll(line1[33:43], " ", "")},
		{"mean motion 2nd derivative", strings.ReplaceAll(line1[44:45]+"."+line1[45:50]+"e"+line1[50:52], " ", "")},
		{"bstar", strings.ReplaceAll(line1[53:54]+"."+line1[54:59]+"e"+line1[59:61], " ", "")},
		{"inclination", strings.TrimSpace(line2[8:16])},
		{"raan", strings.TrimSpace(line2[17:25])},
		{"eccentricity", "." + line2[26:33]},
		{"argument of perigee", strings.TrimSpace(line2[34:42])},
		{"mean anomaly", strings.TrimSpace(line2[43:51])},
		{"mean motion", strings.TrimSpace(line2[52:63])},
	}
	values := make(map[string]float64, len(numeric))
	for _, f := range numeric {
		v, err := strconv.ParseFloat(f.value, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return Satellite{}, fmt.Errorf("%w: %s %q", ErrInvalidTLE, f.name, f.value)
		}
		values[f.name] = v
	}
	if values["mean motion"] <= 0 {
		return Satellite{}, fmt.Errorf("%w: mean motion must be positive", ErrInvalidTLE)
	}

	name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "0 "))
	if name == "" {
		name = fmt.Sprintf("NORAD %d", num1)
	}

	return Satellite{
		NoradID:             num1,
		Name:                name,
		TLE:                 TLE{Name: name, Line1: line1, Line2: line2},
		Epoch:               epoch,
		InclinationDeg:      values["inclination"],
		MeanMotionRevPerDay: values["mean motion"],
	}, nil
}

// ParseTLEText parses a block of TLEs in either 2-line or 3-line (named)
// format, the format served by CelesTrak with FORMAT=TLE.
func ParseTLEText(text string) ([]Satellite, error) {
	var lines []string
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		if l := strings.TrimRight(sc.Text(), " \r"); strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}

	var sats []Satellite
	for i := 0; i < len(lines); {
		name := ""
		if !strings.HasPrefix(lines[i], "1 ") {
			name = lines[i]
			i++
		}
		if i+1 >= len(lines) {
			return nil, fmt.Errorf("%w: incomplete element set near line %d", ErrInvalidTLE, i+1)
		}
		sat, err := ParseTLE(name, lines[i], lines[i+1])
		if err != nil {
			return nil, fmt.Errorf("element set near line %d: %w", i+1, err)
		}
		sats = append(sats, sat)
		i += 2
	}
	return sats, nil
}

// TLEChecksum computes the modulo-10 checksum of the first 68 characters:
// digits count as their value, '-' counts as 1, everything else as 0.
func TLEChecksum(line string) int {
	sum := 0
	for _, c := range line[:min(len(line), tleLineLength-1)] {
		switch {
		case c >= '0' && c <= '9':
			sum += int(c - '0')
		case c == '-':
			sum++
		}
	}
	return sum % 10
}

func verifyChecksum(line string) error {
	want := int(line[tleLineLength-1] - '0')
	if want < 0 || want > 9 {
		return fmt.Errorf("checksum character %q is not a digit", line[tleLineLength-1])
	}
	if got := TLEChecksum(line); got != want {
		return fmt.Errorf("checksum mismatch: got %d want %d", got, want)
	}
	return nil
}

// parseEpoch converts the TLE "YYDDD.DDDDDDDD" epoch into a UTC time.
func parseEpoch(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if len(s) < 5 {
		return time.Time{}, fmt.Errorf("too short")
	}
	yy, err := strconv.Atoi(s[:2])
	if err != nil {
		return time.Time{}, err
	}
	doy, err := strconv.ParseFloat(s[2:], 64)
	if err != nil {
		return time.Time{}, err
	}
	if doy < 1 || doy >= 367 {
		return time.Time{}, fmt.Errorf("day of year %v out of range", doy)
	}
	year := 1900 + yy
	if yy < 57 { // NORAD convention: 57-99 → 1957-1999, 00-56 → 2000-2056
		year = 2000 + yy
	}
	start := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	return start.Add(time.Duration((doy - 1) * float64(24*time.Hour))).Round(time.Millisecond), nil
}

// ShiftAlongTrack returns the satellite with new elements that place it
// shiftSec seconds further along its orbit (negative: behind). This is how a
// fresh orbit determination typically differs from older elements: mostly
// along-track timing, which moves every contact and access window by the
// same amount. Used to simulate an orbit update in training scenarios.
func ShiftAlongTrack(sat Satellite, shiftSec float64) (Satellite, error) {
	l2 := sat.TLE.Line2
	if len(l2) != tleLineLength {
		return Satellite{}, fmt.Errorf("%w: line 2 length", ErrInvalidTLE)
	}
	m, err := strconv.ParseFloat(strings.TrimSpace(l2[43:51]), 64)
	if err != nil {
		return Satellite{}, fmt.Errorf("%w: mean anomaly", ErrInvalidTLE)
	}
	degPerSec := sat.MeanMotionRevPerDay * 360 / 86400
	m = math.Mod(m+degPerSec*shiftSec, 360)
	if m < 0 {
		m += 360
	}
	line := l2[:43] + fmt.Sprintf("%8.4f", m) + l2[51:68]
	line += strconv.Itoa(TLEChecksum(line + "0"))
	return ParseTLE(sat.Name, sat.TLE.Line1, line)
}
