package sim

// One-line reason for a new file: ascent_autopilot.go is a new production file.

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// orbitKm is c's low and high point above the surface, km.
func orbitKm(c *spacecraft.Spacecraft) (pe, ap float64) {
	el := orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter())
	r := c.Primary.RadiusMeters()
	return (el.A*(1-el.E) - r) / 1000, (el.A*(1+el.E) - r) / 1000
}

// planeOf is the unit normal of c's orbit.
func planeOf(c *spacecraft.Spacecraft) orbital.Vec3 { return c.State.R.Cross(c.State.V).Unit() }

// flyAscent ticks until c's autopilot is off or limit sim time passes.
func flyAscent(w *World, c *spacecraft.Spacecraft, limit time.Duration) {
	for t0 := w.Clock.SimTime; c.Ascent != nil && w.Clock.SimTime.Sub(t0) < limit; {
		w.Tick()
	}
}

// f9Drop is a Falcon 9 + Dragon flown to the drop with the upper stage relit.
func f9Drop(t *testing.T) (*World, *spacecraft.Spacecraft, *spacecraft.Spacecraft) {
	t.Helper()
	w, c := padClimb(t, "Falcon-9-Dragon", []RecoverPick{{Mode: spacecraft.RecoverLZ}}, 1)
	n := len(w.Crafts)
	if _, _, err := w.StageActive(w.ActiveCraftIdx); err != nil {
		t.Fatal(err)
	}
	return w, c, w.Crafts[n]
}

// moonAscent is the Crewed Lander's ascent stage, 10 s off the Moon by hand.
func moonAscent(t *testing.T) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Lander-Crewed", ParentBodyID: "moon", Launchpad: true, Latitude: 10})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	if _, _, err := w.StageActive(w.ActiveCraftIdx); err != nil {
		t.Fatal(err)
	}
	c.Throttle, c.EngineMode, c.AttitudeMode = 1, spacecraft.EngineMain, spacecraft.BurnRadialOut
	w.StartManualBurn()
	for t0 := w.Clock.SimTime; w.Clock.SimTime.Sub(t0) < 10*time.Second; {
		w.Tick()
	}
	return w, c
}

// climbing is loadout on a suborbital arc at 170 km.
func climbing(t *testing.T, loadout string, vt, vr float64) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: loadout, ParentBodyID: "earth", AltitudeM: 170e3, Inclination: 30})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	up := c.State.R.Unit()
	along := c.State.V.Sub(up.Scale(c.State.V.Dot(up))).Unit()
	c.State.V = along.Scale(vt).Add(up.Scale(vr))
	c.Throttle, c.EngineMode = 1, spacecraft.EngineMain
	return w, c
}

// planeErrDeg is the angle between the planned plane and the one c flies.
func planeErrDeg(plane orbital.Vec3, c *spacecraft.Spacecraft) float64 {
	return math.Acos(clampF(plane.Dot(planeOf(c)), -1, 1)) * 180 / math.Pi
}

// checkCutoff asserts the ascent ended at cutoff in a pe x ap orbit (km).
func checkCutoff(t *testing.T, w *World, c *spacecraft.Spacecraft, plane orbital.Vec3, pe, ap, apTol float64) {
	t.Helper()
	gotPe, gotAp := orbitKm(c)
	if c.Ascent != nil || c.ManualBurn != nil || c.AttitudeMode != spacecraft.BurnPrograde || c.PitchTrim != 0 || c.HeadingTrim != 0 {
		t.Errorf("after cutoff: ascent %v, burn %v, hold %v, trims %v %v, want off, out, prograde, 0 0", c.Ascent != nil, c.ManualBurn != nil, c.AttitudeMode, c.PitchTrim, c.HeadingTrim)
	}
	// apTol 0.05 km: a cut a whole 0.05 s sub-step late is a kilometre of apogee
	if math.Abs(gotAp-ap) > apTol || math.Abs(gotPe-pe) > 2 {
		t.Errorf("orbit %.2f x %.2f km, want %.0f x %.0f", gotPe, gotAp, pe, ap)
	}
	if d := planeErrDeg(plane, c); d > 0.05 {
		t.Errorf("plane off by %.3f deg", d)
	}
	want := fmt.Sprintf("%s: cutoff  %.0f x %.0f km", c.Name, gotPe, gotAp)
	n := 0
	for _, e := range w.PendingRaiseEvents {
		if e.Text == want {
			n++
		}
	}
	if n != 1 {
		t.Errorf("flashes %v, want one %q", w.PendingRaiseEvents, want)
	}
}

// Falcon 9 + Dragon from the drop, engaged on the upper stage, the pilot gone to
// the booster 3 s later: it cuts itself off and the booster still lands. 400 km
// is the ADR's flight (grill: 6,401 m/s, 200 x 403), 200 km the round one
// (6,343 m/s, 200 x 202).
func TestAscentFalconUpperStageFliesAloneFromTheDrop(t *testing.T) {
	slowTest(t)
	for _, tc := range []struct{ alt, pe, dv, apTol float64 }{
		{400e3, 201.8, 6400, 0.05},
		{200e3, 199, 6337, 0.5}, // a round orbit cuts on the low point, the high one is already past
	} {
		w, c, b := f9Drop(t)
		t0, dv0 := w.Clock.SimTime, c.RemainingDeltaV()
		if err := w.EngageAscent(tc.alt); err != nil {
			t.Fatal(err)
		}
		plane := c.Ascent.Normal
		for w.Clock.SimTime.Sub(t0) < 3*time.Second {
			w.Tick()
		}
		for i, x := range w.Crafts {
			if x == b {
				w.SetActiveCraftIdx(i)
			}
		}
		if w.ActiveCraft() != b || len(w.AscentStatuses()) != 1 {
			t.Fatalf("active %v, statuses %v, want the booster flown and one ascent reported", w.ActiveCraft().Name, w.AscentStatuses())
		}
		w.Clock.WarpIdx = 1
		flyAscent(w, c, 20*time.Minute)
		checkCutoff(t, w, c, plane, tc.pe, tc.alt/1000, tc.apTol)
		if spent := dv0 - c.RemainingDeltaV(); math.Abs(spent-tc.dv) > 60 {
			t.Errorf("%.0f km spent %.0f m/s, measured %.0f", tc.alt/1000, spent, tc.dv)
		}
		if len(w.AscentStatuses()) != 0 {
			t.Errorf("statuses %v after cutoff, want none", w.AscentStatuses())
		}
		if tc.alt == 400e3 {
			flyDown(w, b)
			if !b.Landed {
				t.Errorf("booster landed=%v crashed=%v", b.Landed, b.Crashed)
			}
		}
	}
}

// Moon ascent stage in flight, and low thrust (ICPS TWR 0.38, Apollo S-IVB 0.82)
// to the same orbit at 1x and 10x.
func TestAscentOrbitAcrossWorldsThrustAndWarp(t *testing.T) {
	for _, tc := range []struct{ alt, pe, ap float64 }{{30e3, 29, 30.71}, {100e3, 30, 100}} {
		w, c := moonAscent(t)
		if err := w.EngageAscent(tc.alt); err != nil {
			t.Fatal(err)
		}
		plane := c.Ascent.Normal
		flyAscent(w, c, 30*time.Minute)
		pe, ap := orbitKm(c)
		if c.Ascent != nil || c.ManualBurn != nil || math.Abs(pe-tc.pe) > 2 || math.Abs(ap-tc.ap) > 1 || planeErrDeg(plane, c) > 0.05 {
			t.Errorf("moon %.0f km: %.2f x %.2f km, plane %.3f deg, want %.0f x %.0f and off", tc.alt/1000, pe, ap, planeErrDeg(plane, c), tc.pe, tc.ap)
		}
	}
	for _, x := range []struct {
		id     string
		vt, vr float64
	}{{"ICPS", 6500, 300}, {"Apollo-TLI", 5500, 300}} {
		for _, warp := range []int{0, 1} {
			w, c := climbing(t, x.id, x.vt, x.vr)
			w.Clock.WarpIdx = warp
			if err := w.EngageAscent(400e3); err != nil {
				t.Fatal(err)
			}
			plane := c.Ascent.Normal
			flyAscent(w, c, 40*time.Minute)
			checkCutoff(t, w, c, plane, 200.4, 400, 0.05)
		}
	}
}

// A short tank flies to dry and says what it got; the arrows turn the plane by
// a compass bearing.
func TestAscentRunsDryAndTurns(t *testing.T) {
	w, c := climbing(t, "S-IVB-1", 3000, 600)
	c.Stages[0].FuelMass *= 0.3
	c.SyncFields()
	if err := w.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	h0 := w.AscentHeadingDeg(c)
	if !w.AscentTurn(spacecraft.HeadingTrimStepRad) {
		t.Fatal("turn not taken")
	}
	if d := w.AscentHeadingDeg(c) - h0; math.Abs(d-spacecraft.HeadingTrimStepRad*180/math.Pi) > 0.01 {
		t.Errorf("heading moved %.2f deg, want the step %.2f", d, spacecraft.HeadingTrimStepRad*180/math.Pi)
	}
	flyAscent(w, c, 30*time.Minute)
	pe, ap := orbitKm(c)
	want := fmt.Sprintf("%s: propellant depleted  %.0f x %.0f km", c.Name, pe, ap)
	if c.Ascent != nil || len(w.PendingRaiseEvents) != 1 || w.PendingRaiseEvents[0].Text != want || pe >= 0 {
		t.Errorf("ascent %v, flashes %v, want off and %q", c.Ascent != nil, w.PendingRaiseEvents, want)
	}
}

// An arrow mid-climb turns the plane and the law flies onto it: the pilot's
// heading change is in the orbit at cutoff, not only in the plan.
func TestAscentFliesTheTurnedPlane(t *testing.T) {
	w, c := climbing(t, "Apollo-TLI", 5500, 300)
	if err := w.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	before := c.Ascent.Normal
	w.AscentTurn(spacecraft.HeadingTrimStepRad)
	turned := c.Ascent.Normal
	flyAscent(w, c, 40*time.Minute)
	t.Logf("turn %.2f deg asked, %.3f deg off the turned plane at cutoff", math.Acos(before.Dot(turned))*180/math.Pi, planeErrDeg(turned, c))
	if d := planeErrDeg(turned, c); c.Ascent != nil || d > 0.2 {
		t.Errorf("ascent %v, %.3f deg off the turned plane", c.Ascent != nil, d)
	}
}

// A hold key, z, b and Stop the ascent take the vessel back; b cuts, the others
// leave the engine lit and the nose where it was.
func TestAscentHandBack(t *testing.T) {
	var earthSite uint64
	for _, s := range mustWorld(t).AllSites() {
		if s.Body == "Earth" {
			earthSite = s.ID
		}
	}
	for _, tc := range []struct {
		name string
		do   func(*World)
		lit  bool
		mode spacecraft.BurnMode
	}{
		{"hold key", func(w *World) { w.SetAttitudeMode(spacecraft.BurnRadialOut) }, true, spacecraft.BurnRadialOut},
		{"z x", func(w *World) { w.LandingHandOverThrottle(); w.SetThrottle(1) }, true, spacecraft.BurnInertial},
		{"q in SITE", func(w *World) {
			w.Target = spacecraft.Target{Kind: TargetSite, SiteID: earthSite}
			if err := w.EngageLandingNoseHold(); err != nil {
				panic(err)
			}
		}, true, spacecraft.BurnSite},
		{"b", func(w *World) { w.LandingTakeEngine(); w.ToggleManualBurn() }, false, spacecraft.BurnInertial},
		{"L stop", func(w *World) { w.StopAscent() }, false, spacecraft.BurnInertial},
	} {
		w, c := climbing(t, "S-IVB-1", 3000, 600)
		if err := w.EngageAscent(400e3); err != nil {
			t.Fatal(err)
		}
		w.Tick()
		nose := c.CurrentAttitudeDir.Unit()
		tc.do(w)
		for range 20 {
			w.Tick()
		}
		if c.Ascent != nil || (c.ManualBurn != nil) != tc.lit || c.AttitudeMode != tc.mode {
			t.Errorf("%s: ascent %v lit %v hold %v, want off, %v, %v", tc.name, c.Ascent != nil, c.ManualBurn != nil, c.AttitudeMode, tc.lit, tc.mode)
		}
		if tc.mode == spacecraft.BurnInertial && c.CurrentAttitudeDir.Unit().Dot(nose) < 0.999 {
			t.Errorf("%s: the nose moved", tc.name)
		}
	}
}

// Refusals are facts, and each limit takes the equal case.
func TestAscentRefusals(t *testing.T) {
	refuse := func(w *World, alt float64) string {
		if err := w.AscentAltRefusal(alt); err != nil {
			return err.Error()
		}
		return ""
	}
	w, c := climbing(t, "S-IVB-1", 3000, 600)
	if got := refuse(w, 150e3); got != "" {
		t.Errorf("typed at the atmosphere cutoff refused: %q", got)
	}
	if got := refuse(w, 149e3); got != "ascent: 149 km is inside the air" {
		t.Errorf("got %q", got)
	}
	for alt, want := range map[float64]string{51_000.001: "", 50e3: "ascent: below 51 km"} {
		c.State.R = c.State.R.Unit().Scale(c.Primary.RadiusMeters() + alt)
		if got := refuse(w, 400e3); got != want {
			t.Errorf("at %.0f m: %q, want %q", alt, got, want)
		}
	}
	w, c = climbing(t, "S-IVB-1", 3000, 600)
	c.Stages[0].FuelMass = 0
	c.SyncFields()
	if got := refuse(w, 400e3); got != "ascent: no engine" {
		t.Errorf("got %q", got)
	}
	w, c = climbing(t, "S-IVB-1", 3000, 600)
	c.Landed = true
	if got := refuse(w, 400e3); got != "ascent: landed" {
		t.Errorf("got %q", got)
	}
	w = mustWorld(t) // the default world starts in orbit
	if got := refuse(w, 400e3); got != "ascent: already in orbit" {
		t.Errorf("got %q", got)
	}
}

// The box's default: a targeted vessel's orbit altitude, else the Orbit Floor.
func TestAscentDefaultAlt(t *testing.T) {
	w, c := climbing(t, "S-IVB-1", 3000, 600)
	if got := w.AscentDefaultAltM(); got != OrbitFloorForCraft(c) {
		t.Errorf("no target: %.0f, want the floor %.0f", got, OrbitFloorForCraft(c))
	}
	o, err := w.SpawnCraft(SpawnSpec{LoadoutID: "ICPS", ParentBodyID: "earth", AltitudeM: 420e3})
	if err != nil {
		t.Fatal(err)
	}
	w.ActiveCraftIdx = 0
	w.Target = spacecraft.Target{Kind: TargetCraft, CraftID: o.ID}
	if got := w.AscentDefaultAltM(); math.Abs(got-420e3) > 1e3 {
		t.Errorf("targeted vessel at 420 km: %.0f", got)
	}
}

// `space` mid-ascent keeps it flying on the next stage; the dropped stage gets
// none of it. After a dry stage, `space` then L flies again.
func TestAscentStaging(t *testing.T) {
	for _, dry := range []bool{false, true} {
		w, c := climbing(t, "Apollo-TLI", 5500, 300)
		if err := w.EngageAscent(400e3); err != nil {
			t.Fatal(err)
		}
		w.Tick()
		if dry {
			c.Stages[0].FuelMass = 0
			c.SyncFields()
			w.Tick()
			w.Tick()
			if c.Ascent != nil {
				t.Fatal("dry stage: the autopilot is still on")
			}
		}
		n := len(w.Crafts)
		if _, _, err := w.StageActive(w.ActiveCraftIdx); err != nil {
			t.Fatal(err)
		}
		if dry {
			if err := w.EngageAscent(400e3); err != nil {
				t.Fatal(err)
			}
		}
		w.Tick()
		if c.Ascent == nil || c.ManualBurn == nil || len(w.Crafts) <= n || w.Crafts[n].Ascent != nil {
			t.Errorf("dry %v: flying %v lit %v", dry, c.Ascent != nil, c.ManualBurn != nil)
		}
	}
}
