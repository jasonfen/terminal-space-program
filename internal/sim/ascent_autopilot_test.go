package sim

// One-line reason for a new file: ascent_autopilot.go is a new production file.

import (
	"fmt"
	"math"
	"slices"
	"strings"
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

// flyAscent ticks to first cutoff: c's autopilot off or coasting, or limit sim
// time passed.
func flyAscent(w *World, c *spacecraft.Spacecraft, limit time.Duration) {
	for t0 := w.Clock.SimTime; c.Ascent.Flying() && w.Clock.SimTime.Sub(t0) < limit; {
		w.Tick()
	}
}

// finishAscent flies the coast and the finishing burn at 100x and checks the
// round orbit, its flash and what is left behind.
func finishAscent(t *testing.T, w *World, c *spacecraft.Spacecraft, altKm float64) {
	t.Helper()
	warp := w.Clock.WarpIdx
	w.Clock.WarpIdx = 2
	for t0 := w.Clock.SimTime; c.Ascent != nil && w.Clock.SimTime.Sub(t0) < 3*time.Hour; {
		w.Tick()
	}
	w.Clock.WarpIdx = warp
	pe, ap := orbitKm(c)
	if c.Ascent != nil || c.ActiveBurn != nil || len(c.Nodes) != 0 || c.AttitudeMode != spacecraft.BurnPrograde ||
		math.Abs(pe-altKm) > 3 || math.Abs(ap-altKm) > 3 {
		t.Errorf("finished: ascent %v, %d nodes, hold %v, orbit %.1f x %.1f km, want off, 0, prograde, %.0f round", c.Ascent != nil, len(c.Nodes), c.AttitudeMode, pe, ap, altKm)
	}
	want := fmt.Sprintf("%s: cutoff  %.0f x %.0f km", c.Name, pe, ap)
	if n := len(w.PendingRaiseEvents); n == 0 || w.PendingRaiseEvents[n-1].Text != want {
		t.Errorf("flashes %v, want last %q", w.PendingRaiseEvents, want)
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
	round := gotAp-gotPe <= ascentRoundM/1000
	if c.Ascent.Flying() || (c.Ascent == nil) != round || (!round && len(c.Nodes) != 1) ||
		c.ManualBurn != nil || c.AttitudeMode != spacecraft.BurnPrograde || c.PitchTrim != 0 || c.HeadingTrim != 0 {
		t.Errorf("after cutoff: ascent %+v, %d nodes, burn %v, hold %v, trims %v %v, want coasting (off when round), out, prograde, 0 0", c.Ascent, len(c.Nodes), c.ManualBurn != nil, c.AttitudeMode, c.PitchTrim, c.HeadingTrim)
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
// (6,343 m/s, 200 x 202). Since 2026-12-23 (F9 first stage 22.2 t, was 25.6) the
// drop is at 71 km, not 64: 6,351 m/s to 209 x 400, 6,277 m/s to 200.
func TestAscentFalconUpperStageFliesAloneFromTheDrop(t *testing.T) {
	slowTest(t)
	for _, tc := range []struct{ alt, pe, dv, apTol float64 }{
		{400e3, 209.25, 6351, 0.05},
		{200e3, 199, 6277, 0.5}, // a round orbit cuts on the low point, the high one is already past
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
			finishAscent(t, w, c, 400) // still on the booster: the burn fires unwatched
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
		if c.Ascent.Flying() || c.ManualBurn != nil || math.Abs(pe-tc.pe) > 2 || math.Abs(ap-tc.ap) > 1 || planeErrDeg(plane, c) > 0.05 {
			t.Errorf("moon %.0f km: %.2f x %.2f km, plane %.3f deg, want %.0f x %.0f and off", tc.alt/1000, pe, ap, planeErrDeg(plane, c), tc.pe, tc.ap)
		}
		finishAscent(t, w, c, tc.alt/1000)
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
	// engaged late: the speed made short of the orbit, or a state the profile
	// fit loses. Each of these ran dry, escaped or cut on the surface.
	for _, x := range []struct {
		id                        string
		hKm, vt, vr, typed, apMax float64
	}{
		{"Apollo-TLI", 175, 7400, 300, 400, 420},
		{"Apollo-TLI", 175, 6500, -400, 400, 420},
		{"ICPS", 175, 7400, 0, 400, 420},
		{"Apollo-TLI", 150, 7000, 0, 400, 420},
		{"Apollo-TLI", 300, 6000, 0, 200, 220},
		{"Lander-Crewed", 10, 1500, 0, 100, 120},
		{"Lander-Crewed", 10, 1600, 0, 100, 200}, // the nose cannot keep up: any safe orbit, after 90 s
	} {
		var w *World
		var c *spacecraft.Spacecraft
		if x.id == "Lander-Crewed" {
			w, c = moonAscent(t)
		} else {
			w, c = climbing(t, x.id, x.vt, x.vr)
		}
		up := c.State.R.Unit()
		along := c.State.V.Sub(up.Scale(c.State.V.Dot(up))).Unit()
		c.State.R = up.Scale(c.Primary.RadiusMeters() + x.hKm*1000)
		c.State.V = along.Scale(x.vt).Add(up.Scale(x.vr))
		if err := w.EngageAscent(x.typed * 1000); err != nil {
			t.Fatal(err)
		}
		w.Clock.WarpIdx = 1
		flyAscent(w, c, 40*time.Minute)
		safeKm := 10.0
		if atm := c.Primary.Atmosphere; atm != nil {
			safeKm = atm.CutoffAltitude / 1000
		}
		pe, ap := orbitKm(c)
		flash := c.Name + ": cutoff  "
		if c.Ascent.Flying() || pe < safeKm-0.5 || ap > x.apMax || ap < 0 || len(w.PendingRaiseEvents) != 1 || !strings.HasPrefix(w.PendingRaiseEvents[0].Text, flash) {
			t.Errorf("%s %.0f km %.0f/%.0f typed %.0f: %.0f x %.0f km, flying %v, %v", x.id, x.hKm, x.vt, x.vr, x.typed, pe, ap, c.Ascent.Flying(), w.PendingRaiseEvents)
		}
	}
}

// L landed with no air (slice 3): straight up for 10 s, then the law, from the
// equator to high latitude on sloped headings, whole and on the ascent stage
// alone. The grill's ascent stage: 1,841 m/s to 30 x 102 km.
func TestAscentLiftsOffWithNoAir(t *testing.T) {
	for _, tc := range []struct {
		lat, headingDeg float64
		space           bool // the descent stage left on the ground first
		dv              float64
	}{{0, 0, false, 1879}, {45, -45, true, 1841}, {75, 30, false, 1883}} {
		w := mustWorld(t)
		w.Crafts, w.ActiveCraftIdx = nil, -1
		c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Lander-Crewed", ParentBodyID: "moon", Launchpad: true, Latitude: tc.lat})
		if err != nil {
			t.Fatal(err)
		}
		w.RecomputeCommGraph()
		if tc.space {
			if _, _, err := w.StageActive(w.ActiveCraftIdx); err != nil {
				t.Fatal(err)
			}
		}
		c.Throttle, c.HeadingTrim = 1, tc.headingDeg*math.Pi/180
		stages, dv0 := len(c.Stages), c.RemainingDeltaV()
		if err := w.EngageAscent(100e3); err != nil {
			t.Fatal(err)
		}
		plane := c.Ascent.Normal
		if h := w.AscentHeadingDeg(c); math.Abs(math.Remainder(h-90-tc.headingDeg, 360)) > 0.5 {
			t.Errorf("lat %.0f: plane bearing %.1f, want the commanded %.0f", tc.lat, h, 90+tc.headingDeg)
		}
		t0 := w.Clock.SimTime
		for w.Clock.SimTime.Sub(t0) < 9*time.Second {
			w.Tick()
		}
		up := c.State.R.Unit()
		if AscentHoldLabel(c) != "Ascent rise" || c.Landed || c.CurrentAttitudeDir.Unit().Dot(up) < 0.999 {
			t.Errorf("lat %.0f at T+9: %q landed %v nose %.3f off up, want rising straight", tc.lat, AscentHoldLabel(c), c.Landed, c.CurrentAttitudeDir.Unit().Dot(up))
		}
		for w.Clock.SimTime.Sub(t0) < 12*time.Second {
			w.Tick()
		}
		if AscentHoldLabel(c) != "Ascent insertion" {
			t.Errorf("lat %.0f at T+12: %q", tc.lat, AscentHoldLabel(c))
		}
		w.Clock.WarpIdx = 1
		flyAscent(w, c, 30*time.Minute)
		pe, ap := orbitKm(c)
		if spent := dv0 - c.RemainingDeltaV(); c.Crashed || len(c.Stages) != stages || math.Abs(pe-30) > 1 || math.Abs(ap-100) > 0.05 ||
			math.Abs(spent-tc.dv) > 30 || planeErrDeg(plane, c) > 0.05 {
			t.Errorf("lat %.0f: %.2f x %.2f km, spent %.0f (want %.0f), plane %.3f, stages %d", tc.lat, pe, ap, spent, tc.dv, planeErrDeg(plane, c), len(c.Stages))
		}
		finishAscent(t, w, c, 100)
	}
}

// Under its own weight it sits on the ground burning, the autopilot still on,
// and the 10 s rise starts when it leaves.
func TestAscentWaitsOnThePadUntilItLifts(t *testing.T) {
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Lander-Crewed", ParentBodyID: "moon", Launchpad: true})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	c.Throttle = 0.5 // TWR 0.9 whole
	if err := w.EngageAscent(100e3); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		w.Tick()
	}
	if !c.Landed || c.Ascent == nil || !c.Ascent.RiseUntil.IsZero() || AscentHoldLabel(c) != "Ascent rise" {
		t.Fatalf("on the pad: landed %v ascent %+v", c.Landed, c.Ascent)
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
	if d := planeErrDeg(turned, c); c.Ascent.Flying() || d > 0.2 {
		t.Errorf("ascent %v, %.3f deg off the turned plane", c.Ascent != nil, d)
	}
}

// In the coast: Stop removes the planted burn; a hold key and z x leave it (as
// N's deorbit burn stays) and only turn the autopilot off; a deleted node turns
// it off. A tank dry in the coast or in the burn says what it got.
func TestAscentCoast(t *testing.T) {
	coast := func() (*World, *spacecraft.Spacecraft) {
		w, c := climbing(t, "Apollo-TLI", 5500, 300)
		w.Clock.WarpIdx = 1
		if err := w.EngageAscent(400e3); err != nil {
			t.Fatal(err)
		}
		flyAscent(w, c, 40*time.Minute)
		if c.Ascent == nil || !c.Ascent.Coast || len(c.Nodes) != 1 || AscentHoldLabel(c) != "Ascent coast" || len(w.AscentStatuses()) != 0 {
			t.Fatalf("no coast: %+v, %d nodes", c.Ascent, len(c.Nodes))
		}
		return w, c
	}
	for _, tc := range []struct {
		name  string
		do    func(*World, *spacecraft.Spacecraft)
		nodes int
	}{
		{"L stop", func(w *World, _ *spacecraft.Spacecraft) { w.StopAscent() }, 0},
		{"hold key", func(w *World, _ *spacecraft.Spacecraft) { w.SetAttitudeMode(spacecraft.BurnRadialOut) }, 1},
		{"z x", func(w *World, _ *spacecraft.Spacecraft) { w.LandingHandOverThrottle() }, 1},
		{"node deleted", func(w *World, _ *spacecraft.Spacecraft) { w.DeleteNode(0); w.Tick() }, 0},
	} {
		w, c := coast()
		tc.do(w, c)
		if c.Ascent != nil || len(c.Nodes) != tc.nodes {
			t.Errorf("%s: ascent %v, %d nodes, want off and %d", tc.name, c.Ascent != nil, len(c.Nodes), tc.nodes)
		}
	}
	for _, burning := range []bool{false, true} {
		w, c := coast()
		if burning {
			w.Clock.WarpIdx = 2
			for t0 := w.Clock.SimTime; c.ActiveBurn == nil && w.Clock.SimTime.Sub(t0) < 2*time.Hour; {
				w.Tick()
			}
			w.Tick()
			if c.ActiveBurn == nil || AscentHoldLabel(c) != "Ascent insertion" {
				t.Fatalf("no finishing burn: %v", c.ActiveBurn)
			}
			w.StopAscent()
			if c.ActiveBurn != nil || c.Ascent != nil {
				t.Error("Stop left the finishing burn firing")
			}
			continue
		}
		c.Stages[0].FuelMass = 0
		c.SyncFields()
		w.Clock.WarpIdx = 2
		for t0 := w.Clock.SimTime; c.Ascent != nil && w.Clock.SimTime.Sub(t0) < 2*time.Hour; {
			w.Tick()
		}
		n := len(w.PendingRaiseEvents)
		if c.Ascent != nil || len(c.Nodes) != 0 && c.ActiveBurn != nil || !strings.HasPrefix(w.PendingRaiseEvents[n-1].Text, c.Name+": propellant depleted  ") {
			t.Errorf("dry in the coast: ascent %v, %d nodes, flashes %v", c.Ascent != nil, len(c.Nodes), w.PendingRaiseEvents)
		}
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

// A planted burn that fires mid-climb takes the vessel: the engine is not left
// lit behind it, and it is said.
func TestAscentEndsOnAPlantedBurn(t *testing.T) {
	w, c := climbing(t, "S-IVB-1", 3000, 600)
	if err := w.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	w.Tick()
	if _, err := w.PlanCircularizeAtApoapsis(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20000 && c.Ascent != nil; i++ {
		w.Tick()
	}
	want := c.Name + ": ascent off, planted burn"
	if c.Ascent != nil || c.ManualBurn != nil || c.ActiveBurn == nil || len(w.PendingRaiseEvents) == 0 || w.PendingRaiseEvents[len(w.PendingRaiseEvents)-1].Text != want {
		t.Errorf("ascent %v, engine lit %v, planted %v, %v, want off, out, firing, %q", c.Ascent != nil, c.ManualBurn != nil, c.ActiveBurn != nil, w.PendingRaiseEvents, want)
	}
}

// With no signal the ascent takes no command, as a hold key is refused.
func TestAscentNoSignalTakesNoCommand(t *testing.T) {
	for name, do := range map[string]func(*World){
		"z x":    func(w *World) { w.LandingHandOverThrottle() },
		"b":      func(w *World) { w.LandingTakeEngine(); w.ToggleManualBurn() },
		"L stop": func(w *World) { w.StopAscent() },
		"arrow":  func(w *World) { w.AscentTurn(spacecraft.HeadingTrimStepRad) },
	} {
		w, c := climbing(t, "S-IVB-1", 3000, 600)
		if err := w.EngageAscent(400e3); err != nil {
			t.Fatal(err)
		}
		w.Tick()
		c.Controllable = false
		plane := c.Ascent.Normal
		do(w)
		if c.Ascent == nil || c.ManualBurn == nil || c.Ascent.Normal != plane {
			t.Errorf("%s: ascent %v lit %v turned %v, want untouched", name, c.Ascent != nil, c.ManualBurn != nil, c.Ascent != nil && c.Ascent.Normal != plane)
		}
		if _, blocked := w.CommBlockedFlash(); !blocked {
			t.Errorf("%s: no NO SIGNAL flash", name)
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
	floor := OrbitFloorForCraft(c)
	if got := refuse(w, floor); got != "" {
		t.Errorf("typed at the Orbit Floor refused: %q", got)
	}
	if got := refuse(w, floor-1000); got != "ascent: 174 km is below the 175 km floor" {
		t.Errorf("got %q", got)
	}
	w, c = climbing(t, "S-IVB-1", 3000, 600)
	c.Stages[0].FuelMass = 0
	c.SyncFields()
	if got := refuse(w, 400e3); got != "ascent: no engine" {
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

// What the autopilot may drop, for every loadout (ADR 0081 decision 5): the
// stages it can leave behind, bottom first, and the engine it then stops on. A
// new loadout has no row and fails here until someone decides.
func TestAscentStagingTableEveryLoadout(t *testing.T) {
	want := map[string]string{
		"Apollo-TLI": "|S-IVB", "S-IVB-1": "|S-IVB", "ICPS": "|ICPS", "RCS-tug": "|RCS Tug",
		"Lander": "Descent|Ascent", "Lander-Crewed": "Descent|Ascent",
		"Saturn-V": "S-IC,S-II|S-IVB", "Apollo-Stack": "S-IC,S-II|S-IVB",
		"SLS-Block1": "SRBs,Core|ICPS", "SLS-Orion": "SRBs,Core|ICPS", "Orion": "|ESM",
		"Falcon-9": "F9-S1|F9-S2", "Falcon-9-Dragon": "F9-S1|F9-S2", "Falcon-9-Cargo-Dragon": "F9-S1|F9-S2", "Falcon-9-Starlink-24": "F9-S1|F9-S2",
		"Falcon-Heavy": "Side Boosters,F9-S1|F9-S2", "Falcon-Heavy-Gateway": "Side Boosters,F9-S1|F9-S2", "Falcon-Heavy-Europa-Clipper": "Side Boosters,F9-S1|F9-S2",
		"Capsule": "|Capsule", "Dragon": "|Dragon", "Cargo-Dragon": "|Cargo Dragon",
		"Kern-Stack": "Boost|Transfer", "Vector-V": "Vector-1,Vector-2|Buffer", "Raster-LS": "Raster SRBs,Raster Core|Spool", "Packet-9": "Packet-1|Packet-2",
		"Buffer": "|Buffer", "Spool": "|Spool", "Socket-Lander": "Descent|Ascent", "Token-Pod": "|Pod",
		"Relay-Tug": "|NTR Tug", "Gateway": "|PPE", "Station-Keeper": "|Ion Keeper", "Deep-Space-Relay": "|Deep-Space Relay",
		"Relay-Comsat": "|Relay Comsat", "Ground-Station-Lander": "|Ground Station", "Science-Probe": "|Science Probe",
		"Comsat-Carrier-3": "|NTR Tug", "Lunar-Relay-Carrier-3": "|NTR Tug", "Survey-Pack": "|NTR Tug", "Europa-Clipper": "|Europa Clipper",
		"Probe-Sat": "|Probe Sat", "Nudge-Tug": "|Nudge Tug", "Thread-Relay": "|Thread Relay", "Heartbeat-Keeper": "|Heartbeat Keeper",
		"Uplink-Relay": "|Uplink Relay", "Relay-Node": "|Relay Node", "Endpoint-Station": "|Endpoint Station", "Scalar-Probe": "|Scalar Probe",
		"Node-Carrier-3": "|Thread Relay", "Scan-Pack": "|Thread Relay",
	}
	for _, id := range spacecraft.LoadoutOrder {
		c := spacecraft.NewFromLoadout(id)
		stages, plan := c.Stages, c.DecouplePlan
		var dropped []string
		for {
			n := 1
			if len(plan) > 0 {
				n, plan = plan[0], plan[1:]
			}
			if !ascentMayLight(stages, n) {
				break
			}
			for _, s := range stages[:n] {
				dropped = append(dropped, s.Name)
			}
			stages = stages[n:]
		}
		got := strings.Join(dropped, ",") + "|" + stages[spacecraft.LitStageIdx(stages)].Name
		if got != want[id] {
			t.Errorf("%s: drops and stops on %q, table says %q", id, got, want[id])
		}
	}
	// a VAB stage has no tier: 10 kN is the smallest engine flown on, equal included
	for thrust, ok := range map[float64]bool{ascentMinThrustN: true, ascentMinThrustN - 1: false} {
		st := []spacecraft.Stage{{Name: "A S1", Thrust: 1e6}, {Name: "A S2", Thrust: thrust}}
		if ascentMayLight(st, 1) != ok {
			t.Errorf("unnamed stage of %.0f N: %v, want %v", thrust, !ok, ok)
		}
	}
}

// Falcon Heavy + Gateway from the pad, L on the side boosters at 51 km and no
// key after it, the pilot gone to a booster before the core is spent: both
// drops, the core and boosters recovered, a low point at 200 km (the stages to
// come counted: without them it levelled at 253), then the round 400.
func TestAscentStagesItselfFromThePad(t *testing.T) {
	slowTest(t)
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	stages := spacecraft.NewFromLoadout("Falcon-Heavy-Gateway").Stages
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Falcon-Heavy-Gateway", ParentBodyID: "earth", Launchpad: true,
		Latitude: DefaultLaunchpadLatitude, LongitudeOffset: DefaultLaunchpadLongitudeEast,
		Recover: w.defaultRecoverFor(stages, "earth", DefaultLaunchpadLatitude, -80.6)})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	c.Throttle, c.EngineMode, c.AttitudeMode = 1, spacecraft.EngineMain, spacecraft.BurnRadialOut
	w.StartManualBurn()
	for t0 := w.Clock.SimTime; c.Altitude() < 51_100; {
		switch el := w.Clock.SimTime.Sub(t0).Seconds(); {
		case el > 8 && el < 14:
			c.PitchTrim = 0.015
		case el >= 14 && c.AttitudeMode == spacecraft.BurnRadialOut:
			c.PitchTrim, c.AttitudeMode = 0, spacecraft.BurnSurfacePrograde
		}
		w.Tick()
		if w.Clock.SimTime.Sub(t0) > 5*time.Minute {
			t.Fatal("never reached 51 km")
		}
	}
	if err := w.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	w.Clock.WarpIdx = 1
	for len(w.Crafts) < 3 && c.Ascent.Flying() {
		w.Tick()
	}
	w.SetActiveCraftIdx(1) // a side booster
	flyAscent(w, c, 30*time.Minute)
	pe, ap := orbitKm(c)
	if len(w.Crafts) != 4 || len(c.Stages) != 3 || c.Stages[0].Name != "F9-S2" || math.Abs(pe-200) > 2 || math.Abs(ap-400) > 1 {
		t.Errorf("%d vessels, %q %d stages, %.1f x %.1f, want 4, F9-S2 with 3, 200 x 400", len(w.Crafts), c.Stages[0].Name, len(c.Stages), pe, ap)
	}
	var texts []string
	for _, e := range w.PendingRaiseEvents {
		texts = append(texts, e.Text)
	}
	for _, want := range []string{c.Name + ": dropped Side Boosters, 4 stages left", c.Name + ": dropped F9-S1, 3 stages left"} {
		if !slices.Contains(texts, want) {
			t.Errorf("flashes %v, want %q", texts, want)
		}
	}
	flyDown(w, w.Crafts[1:]...)
	for _, b := range w.Crafts[1:] {
		if !b.Landed || b.Crashed {
			t.Errorf("%s: landed %v crashed %v", b.Name, b.Landed, b.Crashed)
		}
	}
	finishAscent(t, w, c, 400)
}

// The stage going to orbit is never dropped; a stage that is spent in the coast
// or in the finishing burn hands the burn to the next launcher stage; L on a
// spent first stage drops it first; by hand nothing drops.
func TestAscentStagingEdges(t *testing.T) {
	drain := func(c *spacecraft.Spacecraft) {
		c.Stages[0].FuelMass = 0
		c.SyncFields()
	}
	// Falcon 9 + Dragon on its second stage, dry: the Dragon's engine stays unlit
	w, c := climbing(t, "Falcon-9-Dragon", 5500, 300)
	if _, _, err := w.StageActive(0); err != nil {
		t.Fatal(err)
	}
	if err := w.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	drain(c)
	w.Tick()
	w.Tick()
	if c.Ascent != nil || len(c.Stages) != 3 || !strings.HasPrefix(w.PendingRaiseEvents[0].Text, c.Name+": propellant depleted") {
		t.Errorf("dry orbit stage: ascent %v, %d stages, %v", c.Ascent != nil, len(c.Stages), w.PendingRaiseEvents)
	}
	// by hand a spent stage stays until space
	w, c = climbing(t, "Falcon-9", 3000, 600)
	drain(c)
	w.Tick()
	w.Tick()
	if len(c.Stages) != 2 {
		t.Errorf("by hand: %d stages", len(c.Stages))
	}
	// L on that spent stage drops it and lights the next
	if err := w.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	if len(c.Stages) != 1 || c.ManualBurn == nil || c.Ascent == nil {
		t.Errorf("L on a spent stage: %d stages, lit %v", len(c.Stages), c.ManualBurn != nil)
	}
	// a tank burnt dry under the autopilot on a vessel nobody flies: dropped, next lit
	w, c = climbing(t, "Falcon-9", 3000, 600)
	c.Stages[0].FuelMass = 3000
	c.SyncFields()
	if _, err := w.SpawnCraft(SpawnSpec{LoadoutID: "ICPS", ParentBodyID: "earth", AltitudeM: 600e3}); err != nil {
		t.Fatal(err)
	}
	w.ActiveCraftIdx = 0
	if err := w.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	w.SetActiveCraftIdx(1)
	for range 200 {
		w.Tick()
	}
	if len(c.Stages) != 1 || c.ManualBurn == nil || c.Ascent == nil {
		t.Errorf("unwatched dry stage: %d stages, lit %v, ascent %v", len(c.Stages), c.ManualBurn != nil, c.Ascent != nil)
	}
	// SLS: the Core spent in the coast, or in the finishing burn, and the ICPS flies it
	for _, inBurn := range []bool{false, true} {
		w, c = climbing(t, "SLS-Block1", 5500, 300)
		w.Clock.WarpIdx = 1
		if _, _, err := w.StageActive(0); err != nil { // the boosters
			t.Fatal(err)
		}
		if err := w.EngageAscent(400e3); err != nil {
			t.Fatal(err)
		}
		flyAscent(w, c, 30*time.Minute)
		if c.Ascent == nil || c.Stages[0].Name != "Core" {
			t.Fatalf("no coast on the Core: %q %+v", c.Stages[0].Name, c.Ascent)
		}
		if inBurn {
			w.Clock.WarpIdx = 2
			for t0 := w.Clock.SimTime; c.ActiveBurn == nil && w.Clock.SimTime.Sub(t0) < 2*time.Hour; {
				w.Tick()
			}
		}
		drain(c)
		finishAscent(t, w, c, 400)
		if c.Stages[0].Name != "ICPS" {
			t.Errorf("in burn %v: on %q, want the ICPS", inBurn, c.Stages[0].Name)
		}
	}
}

// Side boosters and core that run dry on the same tick (a Falcon Heavy with
// nothing held for a landing) are both dropped, and the upper stage flies on.
func TestAscentDropsTwoSpentStagesAtOnce(t *testing.T) {
	w, c := climbing(t, "Falcon-Heavy", 2500, 800)
	if err := w.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	w.Tick()
	upper := c.Stages[2].Name
	c.Stages[0].FuelMass, c.Stages[1].FuelMass = 0, 0
	c.SyncFields()
	w.Tick()
	w.Tick()
	if c.Ascent == nil || c.ManualBurn == nil || c.Stages[0].Name != upper {
		t.Errorf("ascent %v, lit %v, flying %s; want on, lit, %s", c.Ascent != nil, c.ManualBurn != nil, c.Stages[0].Name, upper)
	}
}
