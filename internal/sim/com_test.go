package sim

// #1176: a vessel turns about its center of mass. A new file for com.go, a new
// prod file; dockport_test.go is already over 600 lines.

import (
	"math"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// orbiter is a world holding only loadout on a circular 500 km orbit, nose set.
func orbiter(t *testing.T, loadout string, mode spacecraft.BurnMode) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w := mustWorld(t)
	earth := *w.Systems[0].FindBody("Earth")
	c := spacecraft.NewFromLoadout(loadout)
	c.Primary = earth
	r := orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	c.State = physics.StateVector{R: r, V: orbital.Vec3{Y: math.Sqrt(earth.GravitationalParameter() / r.Norm())}, M: c.TotalMass()}
	c.AttitudeMode = mode
	c.CurrentAttitudeDir = w.commandedDirFor(c)
	w.Crafts, w.ActiveCraftIdx = []*spacecraft.Spacecraft{c}, 0
	w.stampCraftID(c)
	return w, c
}

func drain(c *spacecraft.Spacecraft, keep float64) {
	for i := range c.Stages {
		c.Stages[i].FuelMass *= keep
	}
	c.SyncFields()
	c.State.M = c.TotalMass()
}

// Each stage's mass at its middle, the first row's middle being the engine end.
func TestCenterOfMassOfStacks(t *testing.T) {
	mid := func(base, rows int) float64 { return (float64(base)+float64(rows)/2)*DockStrideM - dockPortTipInsetM }
	mass := func(s spacecraft.Stage) float64 {
		return s.DryMass + s.FuelMass + s.MonopropMass + s.CargoKg + s.HoldKg
	}

	f9 := spacecraft.NewFromLoadout("Falcon-9")
	f9.CurrentAttitudeDir = orbital.Vec3{X: 1}
	s0, s1 := f9.Stages[0], f9.Stages[1]
	up := StackRows(f9.Stages) - s1.LaunchSpriteRowsPx
	want := (mass(s0)*mid(0, s0.LaunchSpriteRowsPx) + mass(s1)*mid(up, s1.LaunchSpriteRowsPx)) / (mass(s0) + mass(s1))
	full := comPlane(f9)
	if !near(full.U, want, 1e-6) || full.L != 0 {
		t.Errorf("full Falcon 9 center of mass = %+v, want U %.3f", full, want)
	}
	drain(f9, 0)
	t.Logf("Falcon 9 length %.1f m: center of mass %.2f m full, %.2f m empty", StackLengthM(f9.Stages, nil), full.U, comPlane(f9).U)

	// Two identical tugs nose to nose: the center is in the seam between them.
	lead, drop := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")}), spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")})
	pair := composite(compOf("a", lead.Stages[0]), compOf("b", drop.Stages[0]))
	nose := float64(StackRows(lead.Stages))*DockStrideM - dockPortTipInsetM
	if got := comPlane(pair); !near(got.U, nose+DockSeamGapM/2, 1e-6) {
		t.Errorf("tug pair center = %+v, want U %.3f (the seam)", got, nose+DockSeamGapM/2)
	}

	// A visitor on a side port pulls the center off the axis, toward it.
	st := composite(compOf("stn", stageOf(t, "rcs-tug")), compOf("vis", stageOf(t, "rcs-tug")))
	st.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: spacecraft.PortEndSideA}
	if got := comPlane(st); got.L <= 0.5 {
		t.Errorf("side visitor: center = %+v, want L toward side-a", got)
	}

	// Side boosters stand beside the core from the same base.
	fh := spacecraft.NewFromLoadout("Falcon-Heavy")
	if !boosterPair(fh.Stages, 0) {
		t.Fatal("Falcon Heavy stage 0 is not a booster pair")
	}
	var sum, m float64
	for i, s := range fh.Stages {
		base := 0
		if i > 1 {
			base = StackRows(fh.Stages[:i]) + seamGapRows(fh.Stages, i)
		}
		sum, m = sum+mass(s)*mid(base, s.LaunchSpriteRowsPx), m+mass(s)
	}
	if got := comPlane(fh); !near(got.U, sum/m, 1e-6) {
		t.Errorf("Falcon Heavy center = %.3f, want %.3f", got.U, sum/m)
	}
}

// A 180 degree turn in a coast leaves the orbit where a twin that never turned
// flies it, and swings both ends of the hull about the center of mass.
func TestCoastTurnKeepsTheOrbitAndSwingsBothEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		warp int // Clock.WarpIdx
		keep float64
	}{{"1x full", 0, 1}, {"1x empty", 0, 0}, {"10x", 1, 1}, {"100x", 2, 1}, {"1000x", 3, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			w, c := orbiter(t, "Falcon-9", spacecraft.BurnPrograde)
			twinW, twin := orbiter(t, "Falcon-9", spacecraft.BurnRetrograde)
			drain(c, tc.keep)
			drain(twin, tc.keep)
			c.AttitudeMode = spacecraft.BurnRetrograde
			w.Clock.WarpIdx, twinW.Clock.WarpIdx = tc.warp, tc.warp
			ends := func() (tail, nose orbital.Vec3) {
				h := hullSegs(c)[0]
				return h.p0.Sub(c.State.R), h.p1.Sub(c.State.R)
			}
			tail0, nose0 := ends()
			mu := c.Primary.GravitationalParameter()
			for n := 0; n < 3 || c.CurrentAttitudeDir.Sub(twin.CurrentAttitudeDir).Norm() > 1e-6; n++ {
				if n > 1000 {
					t.Fatal("never finished the turn")
				}
				w.Tick()
				twinW.Tick()
			}
			if d := c.State.R.Sub(twin.State.R).Norm(); d > 1e-6 {
				t.Errorf("the turn moved the vessel %.6f m off its orbit", d)
			}
			a, b := orbital.ElementsFromState(c.State.R, c.State.V, mu), orbital.ElementsFromState(twin.State.R, twin.State.V, mu)
			if math.Abs(a.Apoapsis()-b.Apoapsis()) > 1e-3 || math.Abs(a.Periapsis()-b.Periapsis()) > 1e-3 {
				t.Errorf("the turn moved Ap by %.4f m, Pe by %.4f m", a.Apoapsis()-b.Apoapsis(), a.Periapsis()-b.Periapsis())
			}
			tail1, nose1 := ends()
			t.Logf("tail swung %.1f m, nose %.1f m", tail1.Sub(tail0).Norm(), nose1.Sub(nose0).Norm())
			d, l := comPlane(c).U+dockPortTipInsetM, VesselPortGeometry(c).NoseM
			// The hold turns with the orbit while the nose slews, so 2 %.
			if w.Clock.Warp() == 1 && (!near(tail1.Sub(tail0).Norm(), 2*d, 0.04*d) || !near(nose1.Sub(nose0).Norm(), 2*(l-d), 0.04*(l-d))) {
				t.Errorf("tail moved %.2f m and nose %.2f m, want %.2f and %.2f", tail1.Sub(tail0).Norm(), nose1.Sub(nose0).Norm(), 2*d, 2*(l-d))
			}
		})
	}
}

// hullsAt is every hull in the world as its segment ends. The dock's own block
// of a piece keeps its ends whichever vessel it belongs to.
func hullsAt(w *World) (out []orbital.Vec3) {
	for _, c := range w.Crafts {
		g := VesselPortGeometry(c)
		if len(g.Blocks) == 0 {
			s := hullSegs(c)[0]
			out = append(out, s.p0, s.p1)
		}
		for _, b := range g.Blocks {
			out = append(out, c.State.R.Add(b.P0), c.State.R.Add(b.P1))
		}
	}
	return out
}

// Propellant, cargo, staging, a dock and an undock move the center of mass and
// never the hull that stays.
func TestMassChangesNeverMoveTheHull(t *testing.T) {
	still := func(what string, before, after []orbital.Vec3) {
		t.Helper()
		if len(before) != len(after) || len(before) == 0 {
			t.Fatalf("%s: %d hull ends, then %d", what, len(before), len(after))
		}
		for i := range before {
			if d := after[i].Sub(before[i]).Norm(); d > 1e-6 {
				t.Errorf("%s: hull end %d moved %.4f m", what, i, d)
			}
		}
	}
	for _, tc := range []struct {
		name string
		do   func(*spacecraft.Spacecraft)
	}{
		{"propellant", func(c *spacecraft.Spacecraft) { c.Stages[0].FuelMass *= 0.3; c.SyncFields() }},
		{"cargo", func(c *spacecraft.Spacecraft) { c.Stages[1].CargoKg += 20000; c.SyncFields() }},
	} {
		w, c := orbiter(t, "Falcon-9", spacecraft.BurnPrograde)
		before, r0 := hullsAt(w), c.State.R
		Recenter(c)
		tc.do(c)
		Recenter(c)
		still(tc.name, before, hullsAt(w))
		if d := c.State.R.Sub(r0).Norm(); d < 0.5 {
			t.Errorf("%s: the center of mass moved only %.2f m: nothing is tested", tc.name, d)
		}
	}

	w, c := orbiter(t, "Falcon-9", spacecraft.BurnPrograde)
	Recenter(c)
	nose := hullsAt(w)[1]
	end := c.EngineEnd()
	if _, _, err := w.StageActive(0); err != nil {
		t.Fatal(err)
	}
	still("staging, the nose", []orbital.Vec3{nose}, hullsAt(w)[1:2])
	if d := w.Crafts[1].EngineEnd().Sub(end).Norm(); !near(d, stagingSeparationM, 1e-6) {
		t.Errorf("the dropped stage starts %.2f m behind where it stood, want %.0f", d, stagingSeparationM)
	}

	p := newPortPair(t, "rcs-tug", "ntr-tug", DockSeamGapM, 0, 0)
	apart := hullsAt(p.w)
	p.w.DockCrafts(0, 1)
	docked := hullsAt(p.w)
	still("dock", apart[:2], docked[:2]) // the lead's block; the drop is snapped onto the seam
}

// A burn moves the center of mass in the hull tick by tick: the engine end's
// path is its velocity's, and no tick's shift shows in the orbit readout.
func TestBurnMovesTheHullOnlyAtItsVelocity(t *testing.T) {
	w, c := orbiter(t, "Falcon-9", spacecraft.BurnPrograde)
	w.Tick()
	c.Throttle, c.EngineMode, c.SlewRateDegPerSec = 1, spacecraft.EngineMain, 1e-9
	w.StartManualBurn()
	mu := c.Primary.GravitationalParameter()
	d0, r0, at := c.Com.U, c.EngineEnd(), w.Clock.SimTime
	var path orbital.Vec3
	worst := 0.0
	for w.Clock.SimTime.Sub(at) < 60*time.Second {
		v, t0 := c.State.V, w.Clock.SimTime
		w.Tick()
		path = path.Add(v.Add(c.State.V).Scale(w.Clock.SimTime.Sub(t0).Seconds() / 2))
		was := orbital.ElementsFromState(c.State.R, c.State.V, mu)
		Recenter(c)
		now := orbital.ElementsFromState(c.State.R, c.State.V, mu)
		worst = math.Max(worst, math.Max(math.Abs(now.Apoapsis()-was.Apoapsis()), math.Abs(now.Periapsis()-was.Periapsis())))
	}
	off := c.EngineEnd().Sub(r0).Sub(path).Norm()
	t.Logf("60 s burn: center of mass moved %.2f m in the hull, engine end off its velocity path by %.3f m, Ap / Pe shifted at most %.3f m a tick", c.Com.U-d0, off, worst)
	if math.Abs(c.Com.U-d0) < 0.5 {
		t.Fatal("the center of mass hardly moved: nothing is tested")
	}
	if off > 0.1 || worst > 1 {
		t.Errorf("engine end %.3f m off its path, readout shift %.3f m a tick", off, worst)
	}
}

// An undock leaves both pieces where the docked picture drew them.
func TestUndockLeavesBothHulls(t *testing.T) {
	p := newPortPair(t, "rcs-tug", "ntr-tug", DockSeamGapM, 0, 0)
	p.w.DockCrafts(0, 1)
	docked := hullsAt(p.w)
	if !p.w.Undock(0) {
		t.Fatal("undock refused")
	}
	for i, e := range hullsAt(p.w) {
		if d := e.Sub(docked[i]).Norm(); d > 1e-6 {
			t.Errorf("hull end %d moved %.4f m on undock", i, d)
		}
	}
}

// Converting twice is converting once, in both directions, and a vessel put on
// the ground has no offset left to add.
func TestEngineEndConversionCannotApplyTwice(t *testing.T) {
	_, c := orbiter(t, "Apollo-TLI", spacecraft.BurnNormalPlus)
	Recenter(c)
	r, e := c.State.R, c.EngineEnd()
	if d := r.Sub(e).Norm(); d < 10 {
		t.Fatalf("offset %.2f m: nothing to double", d)
	}
	for i := 0; i < 3; i++ {
		Recenter(c)
		PlaceEngineEnd(c, c.EngineEnd())
	}
	if d := c.State.R.Sub(r).Norm(); d > 1e-6 {
		t.Errorf("repeated conversion moved the vessel %.4f m", d)
	}
	c.Landed = true
	PlaceEngineEnd(c, e)
	Recenter(c)
	if c.State.R != e || c.EngineEnd() != e {
		t.Errorf("landed: position %v, engine end %v, want both %v", c.State.R, c.EngineEnd(), e)
	}
}

// An orbit that passes the airless ground closer than the engine end can hang
// below the center of mass is stepped with the contact test, not analytically.
func TestLowPeriapsisWithinTheHullIsNotSteppedAnalytically(t *testing.T) {
	w, c := orbiter(t, "Apollo-TLI", spacecraft.BurnPrograde)
	c.Primary = bodyForTest(t, w, "moon")
	mu, radius := c.Primary.GravitationalParameter(), c.Primary.RadiusMeters()
	Recenter(c)
	at := func(periM float64) bool {
		rp, ra := radius+periM, radius+50e3
		c.State.R, c.State.V = orbital.Vec3{X: ra}, orbital.Vec3{Y: math.Sqrt(2 * mu * rp / (ra * (ra + rp)))}
		return w.canKeplerStep(c, time.Second)
	}
	if reach := comReach(c); at(reach-1) || !at(reach+1) {
		t.Errorf("Kepler at reach-1: %v, reach+1: %v, want false, true (reach %.1f m)", at(reach-1), at(reach+1), reach)
	}
}

// The port velocity the gate, chip and ring read is the rate of change of the
// port's position while the vessel turns.
func TestPortVelocityDuringATurnMatchesThePortsPath(t *testing.T) {
	w, c := orbiter(t, "Falcon-9", spacecraft.BurnPrograde)
	c.Stages[len(c.Stages)-1] = stageOf(t, "rcs-tug") // a ported nose on a long stack
	c.SyncFields()
	c.AttitudeMode = spacecraft.BurnRadialOut
	for i := 0; i < 20; i++ {
		w.Tick()
	}
	port := func() (p, v orbital.Vec3) {
		g := VesselPortGeometry(c)
		return g.PortPoint(c.State.R, 0), portPointVelocity(c.State.V, c.AttitudeRate, g, 0)
	}
	p0, v0 := port()
	at := w.Clock.SimTime
	w.Tick()
	p1, v1 := port()
	fd := p1.Sub(p0).Scale(1 / w.Clock.SimTime.Sub(at).Seconds())
	want := v0.Add(v1).Scale(0.5)
	turning := c.AttitudeRate.Norm() * VesselPortGeometry(c).NoseM
	if turning < 1 {
		t.Fatalf("not turning: %.3f m/s at the nose", turning)
	}
	if e := fd.Sub(want).Norm(); e > 0.01 {
		t.Errorf("port velocity off its path by %.3f m/s (turn term %.2f m/s)", e, turning)
	}
}

// On the ground nothing turns about anything, and leaving or meeting it moves
// the engine end only as fast as it was going.
func TestLandedStaysPutAndLiftoffAndTouchdownDoNotJump(t *testing.T) {
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Falcon-9", ParentBodyID: "earth", Launchpad: true, Latitude: DefaultLaunchpadLatitude})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	for i := 0; i < 40; i++ {
		w.Tick()
		lat, lon := c.SurfaceLatLon()
		r, _ := surfacePointState(c.Primary, lat, lon, w.Clock.SimTime)
		if c.State.R != r {
			t.Fatalf("landed vessel moved %.3f m off the pad", c.State.R.Sub(r).Norm())
		}
	}
	if g := VesselPortGeometry(c); g.Base != (v2{}) || !near(c.Altitude(), 0, 1e-6) {
		t.Errorf("a landed vessel is drawn %v off its surface point, altitude %v", g.Base, c.Altitude())
	}
	alt := c.Altitude()
	c.Throttle, c.EngineMode, c.AttitudeMode = 1, spacecraft.EngineMain, spacecraft.BurnRadialOut
	w.StartManualBurn()
	for i := 0; i < 40; i++ {
		w.Tick()
		if d := math.Abs(c.Altitude() - alt); d > 1 {
			t.Fatalf("tick %d after ignition: altitude jumped %.2f m", i, d)
		}
		alt = c.Altitude()
	}
	if c.Landed {
		t.Fatal("never lifted off")
	}
	if d := c.State.R.Norm() - c.Primary.RadiusMeters() - c.Altitude(); d < 15 {
		t.Fatalf("in flight the position is %.2f m over the engine end, want the center of mass", d)
	}

	// Touchdown: the engine end meets the ground, not the center of mass.
	w.StopManualBurn()
	lat, lon := c.SurfaceLatLon()
	r, vg := surfacePointState(c.Primary, lat, lon, w.Clock.SimTime)
	up := r.Unit()
	c.CurrentAttitudeDir = up
	PlaceEngineEnd(c, r.Add(up.Scale(3)))
	c.State.V = vg.Sub(up.Scale(2))
	alt = c.Altitude()
	for i := 0; !c.Landed; i++ {
		if i > 100 {
			t.Fatalf("never touched down, altitude %.2f, crashed %v", c.Altitude(), c.Crashed)
		}
		prev := alt
		w.Tick()
		alt = c.Altitude()
		if c.Crashed || alt < -0.01 || prev-alt > 0.6 {
			t.Fatalf("touchdown: altitude %.3f then %.3f (landed %v crashed %v)", prev, alt, c.Landed, c.Crashed)
		}
	}
}
