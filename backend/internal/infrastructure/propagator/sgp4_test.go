package propagator

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

func mustSat(t *testing.T, name, l1, l2 string) domain.Satellite {
	t.Helper()
	sat, err := domain.ParseTLE(name, l1, l2)
	if err != nil {
		t.Fatal(err)
	}
	return sat
}

// Vallado et al., "Revisiting Spacetrack Report #3" (2006): the reference
// test case for satellite 00005 at tsince = 0 has
// r = (7022.46529266, -1400.08296755, 0.03995155) km.
func TestSGP4MatchesValladoReference(t *testing.T) {
	sat := mustSat(t, "VANGUARD 1",
		"1 00005U 58002B   00179.78495062  .00000023  00000-0  28098-4 0  4753",
		"2 00005  34.2682 348.7242 1859667 331.7664  19.3264 10.82419157413667")
	o, err := SGP4{}.Prepare(sat)
	if err != nil {
		t.Fatal(err)
	}
	// The library stores the epoch and propagates with whole-second
	// resolution (it truncates). Truncating here gives tsince = 0.
	pos, _, err := o.(orbit).eci(sat.Epoch.Truncate(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	want := [3]float64{7022.46529266, -1400.08296755, 0.03995155}
	d := math.Sqrt(sq(pos.X-want[0]) + sq(pos.Y-want[1]) + sq(pos.Z-want[2]))
	if d > 5 {
		t.Errorf("position %v differs from reference by %.2f km", pos, d)
	}
}

func TestStateAtLowEarthOrbit(t *testing.T) {
	sat := mustSat(t, "SAR-DEMO-1",
		"1 99001U 26001A   26333.50000000  .00001200  00000-0  60000-4 0  9993",
		"2 99001  97.6000  30.0000 0001200  90.0000   0.0000 15.01912283  1001")
	o, err := SGP4{}.Prepare(sat)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		st, err := o.StateAt(sat.Epoch.Add(time.Duration(i) * 7 * time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		p := st.Position
		if p.AltKm < 540 || p.AltKm > 600 {
			t.Fatalf("altitude %.1f km outside expected ~560 km band", p.AltKm)
		}
		if math.Abs(p.LatDeg) > 82.5 { // inclination 97.6° → max |lat| 82.4°
			t.Fatalf("latitude %.2f exceeds inclination limit", p.LatDeg)
		}
		if p.LonDeg < -180 || p.LonDeg >= 180 {
			t.Fatalf("longitude %.2f not normalised", p.LonDeg)
		}
		if st.SpeedKmS < 7.4 || st.SpeedKmS > 7.8 {
			t.Fatalf("speed %.3f km/s unrealistic for LEO", st.SpeedKmS)
		}
	}
}

func TestLookAnglesOverheadAndBelowHorizon(t *testing.T) {
	sat := mustSat(t, "SAR-DEMO-1",
		"1 99001U 26001A   26333.50000000  .00001200  00000-0  60000-4 0  9993",
		"2 99001  97.6000  30.0000 0001200  90.0000   0.0000 15.01912283  1001")
	o, _ := SGP4{}.Prepare(sat)
	at := sat.Epoch.Add(42 * time.Minute)
	st, _ := o.StateAt(at)

	below := domain.GroundStation{Location: domain.Geodetic{LatDeg: st.Position.LatDeg, LonDeg: st.Position.LonDeg}}
	la, err := o.LookAnglesAt(at, below)
	if err != nil {
		t.Fatal(err)
	}
	if la.ElevationDeg < 85 {
		t.Errorf("station under the satellite sees elevation %.2f°, want ~90°", la.ElevationDeg)
	}
	// The library models the observer on a spherical Earth while the
	// altitude is ellipsoidal, so allow ~20 km of difference at high latitude.
	if math.Abs(la.RangeKm-st.Position.AltKm) > 25 {
		t.Errorf("range %.1f km should be close to altitude %.1f km", la.RangeKm, st.Position.AltKm)
	}

	antipode := domain.GroundStation{Location: domain.Geodetic{LatDeg: -st.Position.LatDeg, LonDeg: NormalizeLonDeg(st.Position.LonDeg + 180)}}
	la, _ = o.LookAnglesAt(at, antipode)
	if la.ElevationDeg > -60 {
		t.Errorf("antipodal station elevation %.2f°, want far below horizon", la.ElevationDeg)
	}
}

func TestOrbitIsSafeForConcurrentUse(t *testing.T) {
	sat := mustSat(t, "SAR-DEMO-1",
		"1 99001U 26001A   26333.50000000  .00001200  00000-0  60000-4 0  9993",
		"2 99001  97.6000  30.0000 0001200  90.0000   0.0000 15.01912283  1001")
	o, _ := SGP4{}.Prepare(sat)
	ref, _ := o.StateAt(sat.Epoch.Add(time.Hour))

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				o.StateAt(sat.Epoch.Add(time.Duration(i) * time.Minute))
			}
			if got, _ := o.StateAt(sat.Epoch.Add(time.Hour)); got != ref {
				t.Errorf("concurrent result differs: %+v vs %+v", got, ref)
			}
		}()
	}
	wg.Wait()
}

func TestNormalizeLonDeg(t *testing.T) {
	cases := map[float64]float64{0: 0, 180: -180, -180: -180, 190: -170, -190: 170, 540: -180, 359.5: -0.5, -721: -1}
	for in, want := range cases {
		if got := NormalizeLonDeg(in); math.Abs(got-want) > 1e-9 {
			t.Errorf("NormalizeLonDeg(%v) = %v, want %v", in, got, want)
		}
	}
}

func sq(x float64) float64 { return x * x }
