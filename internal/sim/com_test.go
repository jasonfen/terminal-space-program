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

// Each stage's mass at its middle, the first row's middle being State.R.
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

// A 180 degree turn in a coast leaves the center of mass's path where a twin
// that never turned flies it, and the engine end moves twice the offset.
func TestCoastTurnKeepsCenterOfMassPath(t *testing.T) {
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
			twin.State.R = c.State.R.Add(comRel(c)).Sub(comRel(twin)) // same center of mass
			c.AttitudeMode = spacecraft.BurnRetrograde
			w.Clock.WarpIdx, twinW.Clock.WarpIdx = tc.warp, tc.warp
			start := c.State.R
			startCom := c.State.R.Add(comRel(c))
			d := comRel(c).Norm()
			for n := 0; n < 3 || w.Clock.SimTime.Sub(twinW.Clock.SimTime) != 0 || c.CurrentAttitudeDir.Sub(twin.CurrentAttitudeDir).Norm() > 1e-6; n++ {
				if n > 1000 {
					t.Fatal("never finished the turn")
				}
				w.Tick()
				twinW.Tick()
			}
			drift := c.State.R.Add(comRel(c)).Sub(twin.State.R.Add(comRel(twin))).Norm()
			// What the engine end did that the center of mass did not.
			moved := c.State.R.Sub(start).Sub(c.State.R.Add(comRel(c)).Sub(startCom)).Norm()
			t.Logf("warp %.0fx: offset %.2f m, engine end moved %.2f m about it, path error %.6f m", w.Clock.Warp(), d, moved, drift)
			if d < 10 {
				t.Fatalf("offset %.2f m, expected a long vessel", d)
			}
			if drift > 0.01 {
				t.Errorf("center of mass path error %.4f m", drift)
			}
			// The hold turns with the orbit while the nose slews, so 2d within 2 %.
			if w.Clock.Warp() == 1 && !near(moved, 2*d, 0.04*d) {
				t.Errorf("engine end moved %.2f m, want %.2f", moved, 2*d)
			}
		})
	}
}

// stillHull ticks once and fails if any vessel's engine end moved other than
// by its own velocity.
func stillHull(t *testing.T, w *World, what string) {
	t.Helper()
	before := map[uint64]physics.StateVector{}
	for _, c := range w.Crafts {
		before[c.ID] = c.State
	}
	at := w.Clock.SimTime
	w.Tick()
	dt := w.Clock.SimTime.Sub(at).Seconds()
	for _, c := range w.Crafts {
		b, ok := before[c.ID]
		if !ok {
			continue
		}
		if j := c.State.R.Sub(b.R.Add(b.V.Add(c.State.V).Scale(dt / 2))).Norm(); j > 0.02 {
			t.Errorf("%s: %s jumped %.3f m", what, c.Name, j)
		}
	}
}

func TestPropellantStagingDockAndUndockNeverMoveTheHull(t *testing.T) {
	w, c := orbiter(t, "Falcon-9", spacecraft.BurnPrograde)
	stillHull(t, w, "coast")
	drain(c, 0.3)
	stillHull(t, w, "propellant gone")

	// A burn: the engine end's path is its velocity's, though the offset moves.
	c.Throttle, c.EngineMode = 1, spacecraft.EngineMain
	w.StartManualBurn()
	stillHull(t, w, "burn start")
	c.SlewRateDegPerSec = 1e-9 // an inertial nose: a turning hold swings the engine end
	d0, r0, at := comPlane(c).U, c.State.R, w.Clock.SimTime
	var path orbital.Vec3
	for w.Clock.SimTime.Sub(at) < 30*time.Second {
		v, t0 := c.State.V, w.Clock.SimTime
		w.Tick()
		path = path.Add(v.Add(c.State.V).Scale(w.Clock.SimTime.Sub(t0).Seconds() / 2))
	}
	shift := comPlane(c).U - d0
	off := c.State.R.Sub(r0).Sub(path).Norm()
	t.Logf("30 s burn: center of mass moved %.2f m in the hull, engine end off its velocity path by %.3f m", shift, off)
	if math.Abs(shift) < 0.5 {
		t.Fatalf("the burn moved the center of mass only %.2f m: nothing is tested", shift)
	}
	if off > 0.1 {
		t.Errorf("engine end left its velocity path by %.3f m during a burn", off)
	}
	w.StopManualBurn()

	if _, _, err := w.StageActive(0); err != nil {
		t.Fatal(err)
	}
	for _, v := range w.Crafts {
		v.SlewRateDegPerSec = 1e-9 // no turn: only the op may move a hull
	}
	stillHull(t, w, "staging")

	p := newPortPair(t, "rcs-tug", "ntr-tug", 0.3, 0, 0)
	p.w.DockCrafts(0, 1)
	stillHull(t, p.w, "dock")
	if !p.w.Undock(0) {
		t.Fatal("undock refused")
	}
	stillHull(t, p.w, "undock")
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
	if g := VesselPortGeometry(c); g.ComRel() != (orbital.Vec3{}) {
		t.Errorf("a landed vessel pivots at %v, want the engine end", g.ComRel())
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

	// Touchdown: the engine end meets the ground, not the center of mass.
	w.StopManualBurn()
	lat, lon := c.SurfaceLatLon()
	r, vg := surfacePointState(c.Primary, lat, lon, w.Clock.SimTime)
	up := r.Unit()
	c.State.R, c.State.V = r.Add(up.Scale(3)), vg.Sub(up.Scale(2))
	c.CurrentAttitudeDir = up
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

// Inside the tick State.R is already the center of mass, so asking for the
// orbit state there must not add the offset a second time.
func TestOrbitStateIsTheSameInsideAndOutsideTheTick(t *testing.T) {
	_, c := orbiter(t, "Falcon-9", spacecraft.BurnPrograde)
	out := OrbitState(c)
	if d := out.R.Sub(c.State.R).Norm(); d < 10 {
		t.Fatalf("center of mass %.3f m from the engine end: nothing to double", d)
	}
	back := c.RideCenter(comRel(c))
	in := OrbitState(c)
	back(comRel(c))
	if d := in.R.Sub(out.R).Norm(); d > 1e-6 {
		t.Errorf("orbit state moved %.3f m inside the tick", d)
	}
}
