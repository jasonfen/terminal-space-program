package sim

import (
	"math"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TestWorldSpawnsSpacecraft: NewWorld places the craft in a valid LEO
// around Earth with the expected altitude and speed.
func TestWorldSpawnsSpacecraft(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if w.ActiveCraft() == nil {
		t.Fatal("Craft is nil")
	}
	if w.ActiveCraft().Primary.EnglishName != "Earth" {
		t.Errorf("expected primary=Earth, got %s", w.ActiveCraft().Primary.EnglishName)
	}
	alt := w.ActiveCraft().Altitude()
	if math.Abs(alt-500e3) > 1 {
		t.Errorf("initial altitude %.1f m, want 500000 (v0.6.1+)", alt)
	}
}

// TestWorldIntegrationStableOverOrbits: the plan's C15 acceptance — 100
// orbits, SMA drift < 1%. Mirrors verlet_test but through the world-tick
// path, which is what the TUI exercises.
func TestWorldIntegrationStableOverOrbits(t *testing.T) {
	slowTest(t)
	w, _ := NewWorld()
	mu := w.ActiveCraft().Primary.GravitationalParameter()
	r0 := w.ActiveCraft().State.R.Norm()
	a0 := r0 // circular

	period := 2 * math.Pi * math.Sqrt(r0*r0*r0/mu)
	// Advance by 100 orbits of sim-time.
	// BaseStep=50ms, warp=1× means wall-tick ≈ sim-tick. Use a direct
	// test-only Advance path by calling Tick repeatedly with the clock
	// set to warp out enough per tick.
	w.Clock.WarpIdx = 2 // 100× — 5 s sim per tick
	totalSimSecs := 100 * period
	ticksNeeded := int(math.Ceil(totalSimSecs / (w.Clock.BaseStep.Seconds() * w.Clock.Warp())))

	for i := 0; i < ticksNeeded; i++ {
		w.Tick()
	}

	// Re-derive SMA from final state (vis-viva via physics package).
	vf := w.ActiveCraft().State.V.Norm()
	rf := w.ActiveCraft().State.R.Norm()
	eps := 0.5*vf*vf - mu/rf
	af := -mu / (2 * eps)

	drift := math.Abs(af-a0) / a0
	if drift > 0.01 {
		t.Errorf("SMA drift after 100 orbits via world.Tick: %.4f%% (>1%%)", drift*100)
	}
	t.Logf("world.Tick: 100 LEO orbits at 100× warp, Δa/a = %.3e", drift)
}

// findBody is a test helper — w.System() returns by value, so the
// pointer-receiver FindBody isn't directly callable.
func findBody(w *World, name string) *bodies_CelestialBody {
	sys := w.System()
	return sys.FindBody(name)
}

type bodies_CelestialBody = bodies.CelestialBody

// TestBodyPositionRecursesThroughHierarchy: v0.5.0 added moons with
// ParentID. Luna's BodyPosition must be Earth_position + Luna's
// position relative to Earth, not Luna_elements interpreted directly
// in heliocentric coords. A Moon at 384k km from Earth would otherwise
// render as 384k km from the Sun — closer than Mercury.
func TestBodyPositionRecursesThroughHierarchy(t *testing.T) {
	w, _ := NewWorld()
	moonPtr := findBody(w, "Moon")
	earthPtr := findBody(w, "Earth")
	if moonPtr == nil || earthPtr == nil {
		t.Skip("Moon or Earth missing from Sol")
	}
	rMoon := w.BodyPosition(*moonPtr)
	rEarth := w.BodyPosition(*earthPtr)
	dist := rMoon.Sub(rEarth).Norm()
	// Luna's semimajor is 384399 km. Allow ~7% for current eccentricity
	// (e=0.0549 → swing of ~21k km).
	if dist < 360e6 || dist > 410e6 {
		t.Errorf("Moon-Earth distance = %.1f km, want ~384k (semimajor)", dist/1000)
	}
	// Sanity: Moon's heliocentric distance ≈ Earth's, within Luna's
	// orbit radius. Catches the regression where BodyPosition treated
	// Luna's elements as heliocentric directly.
	if math.Abs(rMoon.Norm()-rEarth.Norm()) > 410e6 {
		t.Errorf("Moon's heliocentric |r| differs from Earth's by %.1f km > Luna's orbit",
			(rMoon.Norm()-rEarth.Norm())/1000)
	}
}

// TestFindPrimaryNestedSOIWalk: a craft inside Luna's SOI must be
// owned by Luna, not Earth. v0.5.0 SOIRadius now uses each body's
// actual parent (Luna→Earth, Earth→Sun) so Luna's SOI sizes
// correctly to ~66 000 km — large enough to dominate at close range.
// Pre-v0.5.0 Luna's SOI was computed against the Sun (~1.5e11 m
// semimajor times mass ratio), giving an absurd value.
func TestFindPrimaryNestedSOIWalk(t *testing.T) {
	w, _ := NewWorld()
	sys := w.System()
	moon := findBody(w, "Moon")
	if moon == nil {
		t.Skip("Moon missing from Sol")
	}
	moonPos := w.BodyPosition(*moon)

	// Place craft 5000 km from Luna (well inside Luna's ~66k km SOI,
	// well inside Earth's ~924k km SOI — Luna should win).
	craftInertial := moonPos.Add(orbital.Vec3{X: 5000e3})

	positions := make(map[string]orbital.Vec3, len(sys.Bodies))
	for _, b := range sys.Bodies {
		positions[b.ID] = w.BodyPosition(b)
	}
	prim := physics.FindPrimary(sys, craftInertial, positions)
	if prim.Body.EnglishName != "Moon" {
		t.Errorf("near-Luna craft primary = %s, want Moon", prim.Body.EnglishName)
	}
}

// TestFindPrimaryGalileanMultiMoon: Jupiter has four moons (Io,
// Europa, Ganymede, Callisto). FindPrimary near each must select
// the correct moon, not whichever appears first in iteration. A
// hierarchy-naive implementation that mis-sized Galilean SOIs
// against the Sun would either pick none or pick by iteration order.
func TestFindPrimaryGalileanMultiMoon(t *testing.T) {
	w, _ := NewWorld()
	sys := w.System()
	for _, name := range []string{"Io", "Europa", "Ganymede", "Callisto"} {
		moon := findBody(w, name)
		if moon == nil {
			t.Errorf("%s missing from Sol", name)
			continue
		}
		moonPos := w.BodyPosition(*moon)
		// 100 km from moon center — well inside any Galilean SOI.
		craftInertial := moonPos.Add(orbital.Vec3{X: 100e3})

		positions := make(map[string]orbital.Vec3, len(sys.Bodies))
		for _, b := range sys.Bodies {
			positions[b.ID] = w.BodyPosition(b)
		}
		prim := physics.FindPrimary(sys, craftInertial, positions)
		if prim.Body.EnglishName != name {
			t.Errorf("near-%s craft primary = %s, want %s", name, prim.Body.EnglishName, name)
		}
	}
}

// TestCraftTrailGrowsAndCaps: v0.5.2 — sampling at trailIntervalSec
// of sim time, not per tick. Ticks at warp=1 should sparsely add to
// the trail; once trailCap entries are recorded, the buffer stops
// growing and oldest entries get overwritten in FIFO order.
func TestCraftTrailGrowsAndCaps(t *testing.T) {
	w, _ := NewWorld()
	if got := len(w.CraftTrail()); got != 0 {
		t.Fatalf("fresh world trail = %d, want 0", got)
	}

	// Force a known sim-time advance per Tick. BaseStep=50ms × warp=1
	// gives 0.05 s per tick. Need 200 sim seconds per sample at the
	// default interval — i.e., 200 ticks for one sample.
	w.Clock.BaseStep = 1 * time.Second // sim-step 1s/tick at warp=1
	// 11 ticks × 1 s = 11 s ≥ trailIntervalSec (10) → 1 sample.
	for i := 0; i < 11; i++ {
		w.Tick()
	}
	if got := len(w.CraftTrail()); got != 1 {
		t.Errorf("after 11 sim seconds: trail = %d, want 1", got)
	}

	// Push past trailCap to verify the buffer caps and rotates.
	for i := 0; i < trailCap*15; i++ {
		w.Tick()
	}
	if got := len(w.CraftTrail()); got != trailCap {
		t.Errorf("after >>trailCap samples: trail = %d, want %d", got, trailCap)
	}

	// Newest sample (last in returned slice) should equal the live
	// craft inertial position within one sample's worth of motion —
	// the most recent recorded sample was taken at most trailIntervalSec
	// ago, so a small (sub-orbit-fraction) gap is expected for LEO.
	tr := w.CraftTrail()
	last := tr[len(tr)-1]
	live := w.CraftInertial()
	gap := last.Sub(live).Norm()
	// LEO speed ~7.78 km/s; 10 sim seconds covers ~78 km. Allow 2x.
	if gap > 200e3 {
		t.Errorf("newest trail sample too far from live craft: %.1f km", gap/1000)
	}
}

// TestCraftTrailFollowsPrimaryFrame: regression for the v0.5.4 fix.
// Pre-fix the trail stored heliocentric inertial samples; LEO trail
// samples taken minutes apart appeared displaced by Earth's motion
// (~30 km/s × elapsed sim time). Storing primary-relative R + re-
// translating via current BodyPosition keeps the trail aligned with
// the craft's apparent orbit around its primary.
//
// Test: run enough ticks for several samples to land, then verify
// that *every* sample's distance from current Earth position is
// within LEO orbit radius (a few ×10^6 m), not the AU-scale offsets
// produced by the heliocentric-trail bug.
func TestCraftTrailFollowsPrimaryFrame(t *testing.T) {
	w, _ := NewWorld()
	w.Clock.BaseStep = 60 * time.Second // 1 sample per tick (60s ≥ 10s interval)
	for i := 0; i < trailCap; i++ {
		w.Tick()
	}
	tr := w.CraftTrail()
	if len(tr) != trailCap {
		t.Fatalf("expected full trail (%d), got %d", trailCap, len(tr))
	}
	earthPos := w.BodyPosition(w.ActiveCraft().Primary)
	craftR := w.ActiveCraft().State.R.Norm()
	// Allow 2× LEO radius for trail spread over ticks; bug would
	// produce 1e8+ m displacements.
	maxAllowed := 2 * craftR
	for i, p := range tr {
		dist := p.Sub(earthPos).Norm()
		if dist > maxAllowed {
			t.Errorf("trail sample %d: distance from Earth %.3e m > %.3e m (heliocentric drift bug?)",
				i, dist, maxAllowed)
		}
	}
}

// TestTickAdvancesRotationTime: world.Tick must advance
// Clock.RotationTime alongside SimTime so planet-rotation
// animation actually moves under live ticking. Pre-v0.8.5.7
// regression: the world's bespoke SimTime mutation skipped
// Clock.Advance, so RotationTime stayed pinned at NewClock's
// initial value and planet textures never rotated.
func TestTickAdvancesRotationTime(t *testing.T) {
	w, _ := NewWorld()
	w.Clock.BaseStep = 50 * time.Millisecond
	w.Clock.WarpIdx = 1 // 10× warp — well below RotationCapWarp
	rotT0 := w.Clock.RotationTime
	simT0 := w.Clock.SimTime
	for i := 0; i < 10; i++ {
		w.Tick()
	}
	if w.Clock.RotationTime.Equal(rotT0) {
		t.Error("RotationTime did not advance after 10 ticks at warp 10×")
	}
	rotElapsed := w.Clock.RotationTime.Sub(rotT0)
	simElapsed := w.Clock.SimTime.Sub(simT0)
	if rotElapsed != simElapsed {
		t.Errorf("at warp ≤ cap, RotationTime should track SimTime: rot=%v sim=%v",
			rotElapsed, simElapsed)
	}
}

// TestTickRotationCapsAtHighWarp: above RotationCapWarp, SimTime
// races ahead at full warp but RotationTime advances at the cap.
func TestTickRotationCapsAtHighWarp(t *testing.T) {
	w, _ := NewWorld()
	w.Clock.BaseStep = 50 * time.Millisecond
	w.Clock.WarpIdx = 5 // 100000× — above the 10000× cap
	rotT0 := w.Clock.RotationTime
	simT0 := w.Clock.SimTime
	w.Tick()
	rotElapsed := w.Clock.RotationTime.Sub(rotT0)
	simElapsed := w.Clock.SimTime.Sub(simT0)
	if simElapsed <= rotElapsed {
		t.Errorf("at warp 100000×, SimTime should outpace RotationTime: sim=%v rot=%v",
			simElapsed, rotElapsed)
	}
	// RotationTime should grow at the cap rate.
	expectedRot := time.Duration(float64(w.Clock.BaseStep) * RotationCapWarp)
	// Allow slight slop from finite-burn clamping (no burn here, so
	// exact match expected).
	if rotElapsed != expectedRot {
		t.Errorf("RotationTime advance = %v, want %v (cap)",
			rotElapsed, expectedRot)
	}
}

// TestPausedTickDoesNothing: world.Clock.Paused must block both time
// advancement and physics stepping.
func TestPausedTickDoesNothing(t *testing.T) {
	w, _ := NewWorld()
	r0 := w.ActiveCraft().State.R
	t0 := w.Clock.SimTime
	w.Clock.Paused = true
	w.Clock.BaseStep = 50 * time.Millisecond
	for i := 0; i < 10; i++ {
		w.Tick()
	}
	if w.ActiveCraft().State.R != r0 {
		t.Errorf("paused: craft moved from %v to %v", r0, w.ActiveCraft().State.R)
	}
	if !w.Clock.SimTime.Equal(t0) {
		t.Errorf("paused: sim-time advanced from %v to %v", t0, w.Clock.SimTime)
	}
}

// TestTickPassesCircularizeAtTarget: pumping the craft into a perfect
// 1000 km circular Earth orbit and ticking once should mark the
// circularize mission Passed via the Tick → evaluateMissions path.
func TestTickPassesCircularizeAtTarget(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// Force the craft into an exact 1000 km circular orbit.
	mu := w.ActiveCraft().Primary.GravitationalParameter()
	r := w.ActiveCraft().Primary.RadiusMeters() + 1_000_000
	v := math.Sqrt(mu / r)
	w.ActiveCraft().State = physics.StateVector{
		R: orbital.Vec3{X: r},
		V: orbital.Vec3{Y: v},
		M: w.ActiveCraft().TotalMass(),
	}

	// Inject a single un-gated circularize mission so this exercises the
	// Tick → evaluateMissions → circularize-passes path directly. (The seeded
	// catalog's circularize rung is now requires-gated behind the tutorial —
	// ADR 0025 Slice 6 — so it deliberately won't latch out of order.)
	w.Missions = []missions.Mission{{
		ID:   "test-circ",
		Name: "Circularize",
		Objectives: []missions.Objective{{
			Kind: missions.KindCircularize,
			Params: missions.Params{
				PrimaryID:       w.ActiveCraft().Primary.ID,
				AltitudeM:       1_000_000,
				AltitudeTolPct:  0.05,
				EccentricityCap: 0.01,
			},
		}},
	}}

	w.Tick()

	if got := w.Missions[0].Status; got != missions.Passed {
		t.Errorf("circularize at 1000 km: got %v, want Passed", got)
	}
}

// TestActiveMissionPicksFirstInProgress: ActiveMission walks the
// mission slice in order and returns the first non-terminal entry.
func TestActiveMissionPicksFirstInProgress(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if len(w.Missions) < 2 {
		t.Skip("default catalog has fewer than 2 missions")
	}
	w.Missions[0].Status = missions.Passed
	got := w.ActiveMission()
	if got == nil {
		t.Fatal("ActiveMission returned nil with one InProgress mission left")
	}
	if got.ID != w.Missions[1].ID {
		t.Errorf("ActiveMission returned %q, want %q (first InProgress)", got.ID, w.Missions[1].ID)
	}
}

// What a freshly constructed World opens with. Each row pins one default a
// player sees from the first frame.
func TestNewWorldDefaults(t *testing.T) {
	cases := []struct {
		name  string
		check func(t *testing.T, w *World)
	}{
		// v0.10.6+: θ=25°, φ=0, the values the design pass and the grilled
		// spec committed to. Bumping these is a player-visible behaviour
		// change and should require updating this test deliberately.
		{"view tilt matches grilled spec", func(t *testing.T, w *World) {
			if w.ViewTilt.Theta != 25 {
				t.Errorf("Theta = %v, want 25", w.ViewTilt.Theta)
			}
			if w.ViewTilt.Phi != 0 {
				t.Errorf("Phi = %v, want 0", w.ViewTilt.Phi)
			}
			if w.ViewMode != ViewTilted {
				t.Errorf("ViewMode = %v, want ViewTilted (the new zero-value default)", w.ViewMode)
			}
		}},
		// v0.6.1: the camera starts focused on the craft so the live orbit +
		// maneuver previews are immediately in frame. Pre-v0.6.1 the default
		// was FocusSystem, which dropped the player into a heliocentric view
		// where the craft's LEO collapsed to a sub-pixel.
		{"focus is the craft", func(t *testing.T, w *World) {
			if w.Focus.Kind != FocusCraft {
				t.Errorf("default focus kind: got %v, want FocusCraft", w.Focus.Kind)
			}
		}},
		// C2-3: GroundStations come from the catalog, both home-body DSN rings.
		{"ground stations loaded", func(t *testing.T, w *World) {
			if len(w.GroundStations) != 6 {
				t.Errorf("World.GroundStations = %d, want 6 (Earth + Kern DSN rings)", len(w.GroundStations))
			}
		}},
		// Missions come from the embedded starter catalog, every one InProgress.
		{"missions seeded in progress", func(t *testing.T, w *World) {
			if len(w.Missions) == 0 {
				t.Fatal("NewWorld did not seed missions from default catalog")
			}
			for _, m := range w.Missions {
				if m.Status != missions.InProgress {
					t.Errorf("mission %q: expected InProgress at spawn, got %v", m.ID, m.Status)
				}
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.check(t, mustWorld(t)) })
	}
}

// ADR 0062 decision 2: the tick a pad vessel lifts off is stamped. Equal case
// (#716): thrust exactly equal to weight stays seated and unstamped; the very
// next representable thrust lifts and stamps.
func TestLiftoffStampsSimTime(t *testing.T) {
	w, c := padSaturn(t, 1)
	// the tick sets the engine for the pad's air (ADR 0070); do it first so the bisection below is what flies
	c.SetAmbient(physics.PressureRatio(c.Primary, c.Altitude()))
	// Bisect to adjacent float64s: lo cannot lift, hi can. That is TWR == 1.
	lo, hi := c.Thrust*0.5, c.Thrust*2
	for math.Nextafter(lo, hi) < hi {
		c.Thrust = lo + (hi-lo)/2
		if w.canLiftOff(c) {
			hi = c.Thrust
		} else {
			lo = c.Thrust
		}
	}
	c.Thrust = hi
	liftThrust := c.Thrust
	c.Thrust = math.Nextafter(liftThrust, 0)
	if w.canLiftOff(c) {
		t.Fatal("setup: one ulp below the flip still lifts")
	}
	r := c.State.R.Norm()
	core, restore := seatedThrottle(c)
	twr := c.Thrust * c.LitThrottle(core) / c.TotalMass() * c.CurrentAttitudeDir.Unit().Dot(c.State.R.Scale(1/r)) / (c.Primary.GravitationalParameter() / (r * r))
	restore()
	if math.Abs(twr-1) > 1e-6 {
		t.Fatalf("setup: boundary TWR = %v, want 1 (attitude not along up?)", twr)
	}

	w.StartManualBurn()
	w.integrateOneCraft(c, w.Clock.BaseStep)
	if !c.Landed || !c.OnPad || !c.LiftoffSimTime.IsZero() {
		t.Fatalf("TWR 1: Landed=%v OnPad=%v stamp=%v, want seated and zero", c.Landed, c.OnPad, c.LiftoffSimTime)
	}

	c.Thrust = liftThrust
	w.Tick()
	if c.Landed || c.OnPad {
		t.Fatalf("setup: did not lift: Landed=%v OnPad=%v", c.Landed, c.OnPad)
	}
	if !c.LiftoffSimTime.Equal(w.Clock.SimTime) {
		t.Errorf("LiftoffSimTime = %v, want the clock of the lifting tick %v", c.LiftoffSimTime, w.Clock.SimTime)
	}
}

// A coast through dense air lands at the same point at every warp: the entry
// does not depend on the tick (ADR 0069 slice 9). A Dragon with no chute
// falls from 200 km on an orbit whose periapsis is 5 km under the ground; at
// 1x it flies 0.05 s steps and at 10x and up 0.5 s ones, which landed it 1 km
// apart while the drag was read at a half-step velocity. 15 m is twice the
// 8 m the 0.5 s step still leaves.
func TestBallisticEntryLandsTheSameAtEveryWarp(t *testing.T) {
	var lat0, lon0 float64
	for idx, f := range WarpFactors[:4] {
		w, c := dragonFromOrbit(t, "earth", 200e3)
		noChute(c)
		grazing(c)
		w.Clock.WarpIdx = idx
		for i := 0; i < 4*3600*20 && !c.Landed && !c.Crashed; i++ {
			w.Tick()
		}
		if idx == 0 {
			lat0, lon0 = c.LandedLatDeg, c.LandedLonDeg
		}
		if d := HaversineM(c.LandedLatDeg, c.LandedLonDeg, lat0, lon0, c.Primary.RadiusMeters()); d > 15 { // equal case: 15 m is within
			t.Errorf("%vx: the ballistic entry lands %.1f m from the 1x one, want within 15 m", f, d)
		}
	}
}

// A planted burn spends the same propellant for its dv at every warp: a
// thrusting tick steps at most the 1x tick, because thrust acceleration is held
// at the step's start mass. N's 159 m/s deorbit burn on the SuperDracos used
// 0.5 % more propellant at 10x (0.5 s steps) than at 1x for the same dv, and the
// lighter vessel flew a different entry (48 m at the stop point).
func TestPlantedBurnSpendsTheSamePropellantAtEveryWarp(t *testing.T) {
	var used1 float64
	for idx := 0; idx < 2; idx++ {
		w, c := dragonFromOrbit(t, "earth", 200e3)
		noChute(c)
		if _, err := w.PlanDeorbitAndEngage(); err != nil {
			t.Fatal(err)
		}
		w.Clock.WarpIdx = idx
		fuel0, burning := c.ActiveStageFuel(), false
		for i := 0; i < 3600*20 && !(burning && c.ActiveBurn == nil); i++ {
			w.Tick()
			burning = burning || c.ActiveBurn != nil
		}
		used := fuel0 - c.ActiveStageFuel()
		if idx == 0 {
			used1 = used
		} else if math.Abs(used-used1)/used1 > 0.001 { // equal case: 0.1 % is within
			t.Errorf("%vx: the burn used %.1f kg, 1x used %.1f", WarpFactors[idx], used, used1)
		}
	}
}

// Warp held at max through a Dragon landing (ADR 0069): the descent used to sit
// at 1x for the air entry (30 s), 10x under the chute cap, and 1x again for the
// fall and the whole canopy (the drag-free conic said it landed in 18 s; it
// takes 225 s). 379 s on Earth and 160 s on Mars. The fall bound inside the air
// (alt over max(speed, terminal speed)) and a 1 s air-entry lead bring it to
// ~15 s. Budgets sit between the two with room for tuning: 40 s total, 20 s
// above the air, and over 100x under an Earth canopy from 1.7 km to 600 m
// (the bound there is 250 to 400x).
func TestDragonFlightRealTimeAtHeldWarp(t *testing.T) {
	for _, body := range []string{"earth", "mars"} {
		w, c := dragonFromOrbit(t, body, map[string]float64{"earth": 200e3, "mars": 150e3}[body])
		if _, err := w.PlanDeorbitAndEngage(); err != nil {
			t.Fatal(err)
		}
		w.Clock.WarpIdx = len(WarpFactors) - 1
		cutoff := c.Primary.Atmosphere.CutoffAltitude
		real, aboveAir, minCanopy := 0.0, 0.0, math.Inf(1)
		for i := 0; i < 6*3600*20 && !c.Landed && !c.Crashed; i++ {
			eff, alt := w.clampedWarp(), c.Altitude()
			real += w.Clock.BaseStep.Seconds()
			if alt >= cutoff {
				aboveAir += w.Clock.BaseStep.Seconds()
			}
			if body == "earth" && c.ChuteState == spacecraft.ChuteDeployed && alt < 1700 && alt > 600 && eff < minCanopy {
				minCanopy = eff
			}
			w.Tick()
		}
		t.Logf("%s: %.0f s real, %.0f s above the air, slowest canopy tick %.0fx", body, real, aboveAir, minCanopy)
		if !c.Landed || real >= 40 || aboveAir >= 20 {
			t.Errorf("%s: landed=%v in %.0f s real (want under 40), %.0f s above the air (want under 20)", body, c.Landed, real, aboveAir)
		}
		if body == "earth" && minCanopy <= 100 {
			t.Errorf("earth canopy ran at %.0fx at its slowest between 1.7 km and 600 m, want over 100x", minCanopy)
		}
	}
}

// ADR 0070: a first stage climbing out of the air gains Isp and thrust along a
// fixed mass flow; the integrator's fuel debit is that flow.
func TestFirstStageGainsIspAndThrustAsTheAirThins(t *testing.T) {
	w := mustWorld(t)
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Falcon-9", ParentBodyID: "earth", Launchpad: true,
		Latitude: DefaultLaunchpadLatitude, LongitudeOffset: DefaultLaunchpadLongitudeEast})
	if err != nil {
		t.Fatal(err)
	}
	w.ActiveCraftIdx = len(w.Crafts) - 1
	w.Tick()
	if math.Abs(c.Isp-282) > 1.5 { // the pad's air is 1.009 of Earth's sea level in the density model
		t.Fatalf("pad Isp = %v, want about 282", c.Isp)
	}
	flow := c.Thrust / (c.Isp * 9.80665)
	c.Stages[0].FuelMass = c.Stages[0].FuelCapacity * 0.5
	c.State.R = c.State.R.Unit().Scale(c.Primary.RadiusMeters() + 80000) // above the air
	c.Landed, c.OnPad = false, false
	w.integrateOneCraft(c, w.Clock.BaseStep)
	if math.Abs(c.Isp-311) > 0.05 || c.Thrust <= 7607000*1.09 {
		t.Errorf("above the air: %v s %v N, want 311 s and over 9 percent more thrust than the pad's", c.Isp, c.Thrust)
	}
	if got := c.Thrust / (c.Isp * 9.80665); math.Abs(got-flow) > 1e-6*flow {
		t.Errorf("mass flow %v, want the pad's %v", got, flow)
	}
}

// slowTest skips a >=1 s test under -short. nixpkgs builds with -short so
// internal/sim stays under Go's 10 min limit on Hydra; CI runs everything
// and fails on any skip.
func slowTest(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("slow; skipped under -short")
	}
}
