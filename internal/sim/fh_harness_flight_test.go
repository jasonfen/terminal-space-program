package sim

// ADR 0073 S5: the two Falcon Heavy stacks flown through the real World.Tick from the
// Cape pad, due east, to the injections the real launches were held to (decision 10).
// New file because the flight helpers are new. Every floor below is the measured figure
// of the run recorded in the ADR's "As flown" section, less 1%; nothing is computed
// from the ADR's table.

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

type fhFlightProfile struct {
	kick      float64 // pitch kick in rad, held from 8 s to 14 s after liftoff
	coreSide  float64 // core throttle while the side boosters burn
	apoStopKm float64 // end the departure burn at this apogee; 0 burns the F9-S2 tank dry
	parkingKm float64 // parking orbit perigee the F9-S2 climb holds before the departure burn
}

type fhFlightResult struct {
	parkApoKm, parkPeriKm                float64 // orbit when the climb ends
	apoKm, periKm                        float64 // orbit when the departure burn ends
	c3                                   float64 // km^2/s^2 at the end of the departure burn
	s2Left                               float64 // F9-S2 propellant left, kg
	boosterDropS, coreDropS, parkS, endS float64
	incDeg                               float64
	failed                               bool
}

func fhOrbit(c *spacecraft.Spacecraft) (apoKm, periKm, c3 float64) {
	mu, R := c.Primary.GravitationalParameter(), c.Primary.RadiusMeters()
	r, v := c.State.R, c.State.V
	E := v.Dot(v)/2 - mu/r.Norm()
	c3 = 2 * E / 1e6
	if E >= 0 {
		return math.Inf(1), 0, c3
	}
	h := r.Cross(v).Norm()
	a := -mu / (2 * E)
	e := math.Sqrt(math.Max(0, 1+2*E*h*h/(mu*mu)))
	return (a*(1+e) - R) / 1e3, (a*(1-e) - R) / 1e3, c3
}

// flyFalconHeavy: all engines at liftoff, core held to coreSide while the boosters burn,
// boosters dropped dry, core to 100% and burned dry and dropped, F9-S2 climbs to a parking
// perigee, then burns prograde until apoStopKm or dry.
func flyFalconHeavy(t *testing.T, loadout string, p fhFlightProfile) fhFlightResult {
	t.Helper()
	var res fhFlightResult
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: loadout, ParentBodyID: "earth", Launchpad: true,
		Latitude: DefaultLaunchpadLatitude, LongitudeOffset: DefaultLaunchpadLongitudeEast})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	c.Throttle, c.EngineMode, c.AttitudeMode = 1, spacecraft.EngineMain, spacecraft.BurnRadialOut
	w.StartManualBurn()
	writeThrottle(c, ThrottleCore, p.coreSide)
	t0 := w.Clock.SimTime
	el := func() float64 { return w.Clock.SimTime.Sub(t0).Seconds() }
	// boosters burn dry (stage 0), then the core (stage 0 after the drop)
	for phase := 0; phase < 2; phase++ {
		for i := 0; i < 100000 && c.Stages[0].FuelMass > 0; i++ {
			switch e := el(); {
			case e > 8 && e < 14:
				c.PitchTrim = p.kick
			case e >= 14 && c.AttitudeMode == spacecraft.BurnRadialOut:
				c.PitchTrim, c.AttitudeMode = 0, spacecraft.BurnSurfacePrograde
			}
			w.Tick()
		}
		if c.Stages[0].FuelMass > 0 {
			res.failed = true
			return res
		}
		if phase == 0 {
			res.boosterDropS = el()
		} else {
			res.coreDropS = el()
		}
		if _, _, err := w.StageActive(w.ActiveCraftIdx); err != nil {
			t.Fatal(err)
		}
		if phase == 0 {
			writeThrottle(c, ThrottleCore, 1)
			w.StartManualBurn()
		}
	}
	// F9-S2: climb to the parking perigee (same hold as the ADR 0069 harness)
	c.AttitudeMode, c.PitchTrim = spacecraft.BurnPrograde, 0
	w.StartManualBurn()
	n := len(c.Stages)
	mu := c.Primary.GravitationalParameter()
	for i := 0; i < 400000 && c.ActiveStageFuel() > 0 && len(c.Stages) == n && !c.Crashed; i++ {
		if _, pk, _ := fhOrbit(c); pk >= p.parkingKm {
			break
		}
		r := c.State.R.Norm()
		up := c.State.R.Unit()
		vr := c.State.V.Dot(up)
		vh := c.State.V.Sub(up.Scale(vr)).Norm()
		vrT := math.Max(-100, math.Min(300, (p.parkingKm*1e3-c.Altitude())/60))
		need := (vrT-vr)/20 + mu/(r*r) - vh*vh/r
		th := math.Asin(math.Max(-0.3, math.Min(0.95, need/(c.Thrust/c.TotalMass()))))
		c.PitchTrim = -th
		w.Tick()
	}
	c.PitchTrim = 0
	res.parkApoKm, res.parkPeriKm, _ = fhOrbit(c)
	res.parkS = el()
	res.s2Left = c.ActiveStageFuel()
	// departure burn: prograde, from the parking orbit
	for i := 0; i < 400000 && c.ActiveStageFuel() > 0 && len(c.Stages) == n && !c.Crashed; i++ {
		if a, _, _ := fhOrbit(c); p.apoStopKm > 0 && a >= p.apoStopKm {
			break
		}
		w.Tick()
	}
	w.StopManualBurn()
	res.apoKm, res.periKm, res.c3 = fhOrbit(c)
	res.s2Left = c.ActiveStageFuel()
	res.endS = el()
	h := c.State.R.Cross(c.State.V)
	res.incDeg = math.Acos(h.Z/h.Norm()) * 180 / math.Pi
	return res
}

// fhKick is the one hand number: pitch trim from 8 s to 14 s, then surface prograde.
// The orbit's inclination falls as the kick grows. Since 2026-12-23 (F9 cores 22.2 t
// empty, was 25.6) it is 0.026 rad (was 0.025): the lighter stack climbs faster, and at
// 0.025 the F9-S2 parked 3,900 km high (Gateway) instead of 1,900, under both floors.
// The floors are unchanged. Flown at 0.026: Gateway 28.31 degrees and 3,916 kg left,
// Clipper 28.06 and C3 47.52 (0.027 bends the Clipper to 27.90, under the floor).
// Both flights assert fhIncFloorDeg.
const fhKick = 0.026

// fhIncFloorDeg: under the lowest flown inclination (28.06; 28.46 before the 22.2 t cores), so a kick that bends the
// plane south (0.032 flies 27.3 to 27.4) fails instead of passing on borrowed energy.
const fhIncFloorDeg = 28.0

func TestFalconHeavyGatewayFlight(t *testing.T) {
	r := flyFalconHeavy(t, "Falcon-Heavy-Gateway", fhFlightProfile{kick: fhKick, coreSide: 0.6, apoStopKm: 33900, parkingKm: 200})
	t.Logf("%+v", r)
	if r.failed || r.apoKm < 33900 {
		t.Fatalf("apogee %.0f km at an empty or stopped tank, want 33,900 km (failed=%v)", r.apoKm, r.failed)
	}
	if r.periKm < 200 {
		t.Errorf("perigee %.0f km, want at least 200 km", r.periKm)
	}
	if r.incDeg < fhIncFloorDeg {
		t.Errorf("inclination %.2f deg, floor %.2f", r.incDeg, fhIncFloorDeg)
	}
	// floor: 1% under the measured F9-S2 propellant left at a 33,900 km apogee (measured 2026-12-01: 3887.0 kg, 0.99 x = 3848)
	const floor = 3848.0
	if r.s2Left < floor {
		t.Errorf("F9-S2 propellant left at 33,900 km apogee: %.0f kg, floor %.0f kg", r.s2Left, floor)
	}
}

func TestFalconHeavyClipperFlight(t *testing.T) {
	r := flyFalconHeavy(t, "Falcon-Heavy-Europa-Clipper", fhFlightProfile{kick: fhKick, coreSide: 0.6, parkingKm: 200})
	t.Logf("%+v", r)
	if r.failed || r.s2Left > 0 {
		t.Fatalf("flight did not burn the F9-S2 dry (failed=%v, left %.0f kg)", r.failed, r.s2Left)
	}
	if r.incDeg < fhIncFloorDeg {
		t.Errorf("inclination %.2f deg, floor %.2f", r.incDeg, fhIncFloorDeg)
	}
	// floor: 1% under the measured C3 at an empty F9-S2 tank (measured 2026-12-01: 47.49, 0.99 x = 47.02)
	const floor = 47.02
	if r.c3 < floor {
		t.Errorf("C3 at an empty tank: %.2f km2/s2, floor %.2f", r.c3, floor)
	}
}
