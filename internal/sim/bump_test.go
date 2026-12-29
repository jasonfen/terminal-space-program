package sim

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// bumpWorld returns a world with two S-IVB-1 hulls in a 500 km Earth orbit,
// both pointing along +Y (side by side, so a +X approach misses the noses),
// B sitting gapM metres along +X of A. rel is B's velocity relative to A
// along X (negative = B closing on A). Warp is 1x.
func bumpWorld(t *testing.T, gapM, relX float64) (*World, *spacecraft.Spacecraft, *spacecraft.Spacecraft) {
	t.Helper()
	w, _ := NewWorld()
	earth := w.Systems[0].FindBody("Earth")
	a := useBareStage(w) // hull geometry below is the 18 m S-IVB
	a.State.R = orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	a.State.V = orbital.Vec3{Y: math.Sqrt(earth.GravitationalParameter() / a.State.R.Norm())}
	a.CurrentAttitudeDir = orbital.Vec3{Y: 1}
	b := spacecraft.NewFromLoadout("S-IVB-1")
	b.Primary = *earth
	b.SystemIdx = a.SystemIdx
	b.State = physics.StateVector{
		R: a.State.R.Add(orbital.Vec3{X: gapM}),
		V: a.State.V.Add(orbital.Vec3{X: relX}),
		M: b.TotalMass(),
	}
	b.CurrentAttitudeDir = orbital.Vec3{Y: 1}
	b.ID = a.ID + 100
	w.Crafts = append(w.Crafts, b)
	w.Clock.WarpIdx = 0
	return w, a, b
}

// opening is how fast B moves away from A along +X (positive = parting).
func opening(a, b *spacecraft.Spacecraft) float64 {
	return b.State.V.Sub(a.State.V).X
}

// ADR 0053 tests table: "1 m/s approach missing the cone leaves the pair
// opening at 0.5 m/s with the caption stamped". Measured, not implied: the
// opening speed after the contact tick is read off the two velocity vectors.
func TestBumpOneMetrePerSecondMissLeavesPairOpeningAtHalf(t *testing.T) {
	w, a, b := bumpWorld(t, 30, -1.0)
	bumped := 0
	for i := 0; i < 2000 && bumped == 0; i++ {
		w.Tick()
		if w.LastBumpEvent != nil {
			bumped++
		}
	}
	if bumped == 0 {
		t.Fatalf("hulls passed through each other: no bump (gap now %.2f m)", b.State.R.Sub(a.State.R).X)
	}
	if got := opening(a, b); math.Abs(got-0.5) > 0.02 {
		t.Errorf("opening speed after the bump = %.3f m/s, want 0.5", got)
	}
	e := w.LastBumpEvent
	if e.PartnerName != b.Name && e.PartnerName != a.Name {
		t.Errorf("caption names %q, want one of the pair", e.PartnerName)
	}
	if math.Abs(e.SpeedMS-1.0) > 0.05 {
		t.Errorf("caption speed = %.3f, want the 1 m/s contact speed", e.SpeedMS)
	}
}

// Momentum is conserved: the pair's mass-weighted velocity is unchanged.
func TestBumpConservesMomentum(t *testing.T) {
	w, a, b := bumpWorld(t, 30, -1.0)
	b.DryMass *= 3
	b.State.M = b.TotalMass()
	for i := 0; i < 2000 && w.LastBumpEvent == nil; i++ {
		w.Tick()
	}
	if w.LastBumpEvent == nil {
		t.Fatal("no bump")
	}
	if got := opening(a, b); math.Abs(got-0.5) > 0.02 {
		t.Errorf("opening = %.3f, want 0.5 with unequal masses", got)
	}
	// The lighter hull took the bigger kick: |dV_a| > |dV_b| when m_a < m_b.
	if a.TotalMass() >= b.TotalMass() {
		t.Fatal("fixture: A should be lighter")
	}
	cm := a.State.V.Scale(a.TotalMass()).Add(b.State.V.Scale(b.TotalMass())).Scale(1 / (a.TotalMass() + b.TotalMass()))
	if math.Abs(a.State.V.Sub(cm).X) <= math.Abs(b.State.V.Sub(cm).X) {
		t.Errorf("lighter hull should move faster relative to the centre of mass")
	}
}

// "No second bump while still overlapping": one caption per contact, however
// many ticks the hulls stay inside each other; a fresh contact bumps again.
func TestBumpIsEdgeTriggeredWhileOverlapping(t *testing.T) {
	w, a, b := bumpWorld(t, 30, -1.0)
	count := 0
	for i := 0; i < 2000 && count == 0; i++ {
		w.Tick()
		if w.LastBumpEvent != nil {
			count++
		}
	}
	if count != 1 {
		t.Fatal("fixture: no first bump")
	}
	// Shove B deep into A's hull and drive it at A again, 60 ticks running.
	b.State.R = a.State.R.Add(orbital.Vec3{X: 3})
	b.State.V = a.State.V.Add(orbital.Vec3{X: -1})
	overlapped := 0
	for i := 0; i < 60; i++ {
		w.LastBumpEvent = nil
		w.Tick()
		if w.LastBumpEvent != nil {
			count++
		}
		if math.Abs(b.State.R.Sub(a.State.R).X) < 6 {
			overlapped++
		}
	}
	if overlapped < 40 {
		t.Fatalf("fixture: hulls were only overlapping %d of 60 ticks", overlapped)
	}
	if count != 1 {
		t.Fatalf("bumps while overlapping = %d, want exactly 1", count)
	}
	// Separate fully, then close again: a new contact bumps again.
	b.State.R = a.State.R.Add(orbital.Vec3{X: 30})
	b.State.V = a.State.V.Add(orbital.Vec3{X: -1})
	for i := 0; i < 2000 && count < 2; i++ {
		w.LastBumpEvent = nil
		w.Tick()
		if w.LastBumpEvent != nil {
			count++
		}
	}
	if count != 2 {
		t.Errorf("a fresh contact after separating should bump again, count = %d", count)
	}
}

// A pair that would pass the dock gate is left to checkBumps' gate hook:
// today the 50 m / 0.1 m/s click, so a 0.05 m/s touch does not bump.
func TestBumpSkipsPairInDockingGate(t *testing.T) {
	// Two RCS tugs, noses pointed at each other along X, the noses
	// overlapping by 0.2 m (hulls touching), closing at 0.05 m/s: port
	// range 0.2 m, aligned, slow, so the port gate holds and the dock
	// takes the touch.
	w, a, _ := bumpWorld(t, 30, 0)
	w.Crafts = w.Crafts[:1]
	mk := func(id uint64, r orbital.Vec3, att orbital.Vec3, v orbital.Vec3) *spacecraft.Spacecraft {
		c := spacecraft.NewFromLoadout("RCS-tug")
		c.Primary = a.Primary
		c.SystemIdx = a.SystemIdx
		c.ID = id
		c.CurrentAttitudeDir = att
		c.State = physics.StateVector{R: r, V: v, M: c.TotalMass()}
		return c
	}
	base := a.State.R.Add(orbital.Vec3{Y: 1000})
	ta := mk(a.ID+200, base, orbital.Vec3{X: 1}, a.State.V)
	ga := VesselPortGeometry(ta)
	tipA := ga.PortPoint(ta.State.R, 0)
	tb := mk(a.ID+201, orbital.Vec3{}, orbital.Vec3{X: -1}, a.State.V.Add(orbital.Vec3{X: -0.05}))
	gb := VesselPortGeometry(tb)
	// Place B so its port sits 0.2 m short of A's port along +X (overlap).
	offB := gb.PortPoint(orbital.Vec3{}, 0) // B's port relative to its R
	tb.State.R = tipA.Add(orbital.Vec3{X: -0.2}).Sub(offB)
	w.Crafts = append(w.Crafts, ta, tb)

	if _, rng, _, _ := dockPairGate(ta, tb); rng > DockPortRangeM {
		t.Fatalf("fixture: port range %.2f m, want <= %.2f", rng, DockPortRangeM)
	}
	if !bumpPairInGate(w, ta, tb) {
		t.Fatal("fixture: the aligned, slow, 0.2 m pair must be inside the port gate")
	}
	w.checkBumps()
	if w.LastBumpEvent != nil {
		t.Error("a pair inside the port gate bumped")
	}
	// The same touch with a re-arm latch up IS a bump: the gate refuses it.
	w.localReArms = append(w.localReArms, localReArm{idA: ta.ID, idB: tb.ID})
	w.checkBumps()
	if w.LastBumpEvent == nil {
		t.Error("a latched (gate-refused) pair should bump on contact")
	} else if !w.LastBumpEvent.Latched {
		t.Error("the bump of a latched pair that met the whole gate must say the latch refused it (#794)")
	}
}

// A magnet pull on the pair also takes the touch, even when the gate's
// terms have lapsed mid-pull (the magnet decides whether to let go).
func TestBumpSkipsPairWhileMagnetPulls(t *testing.T) {
	w, a, b := bumpWorld(t, 4, -0.05) // port-less S-IVBs: the gate never holds
	if bumpPairInGate(w, a, b) {
		t.Fatal("fixture: port-less pair must be outside the gate")
	}
	w.dockMagnet = &dockMagnet{pullerID: b.ID, otherID: a.ID}
	if !bumpPairInGate(w, a, b) {
		t.Error("a pair under a magnet pull must count as in the gate")
	}
	w.dockMagnet = &dockMagnet{pullerID: b.ID, otherID: a.ID + 999}
	if bumpPairInGate(w, a, b) {
		t.Error("a magnet on a different pair must not cover this one")
	}
}

// Opening hulls (a freshly staged stage sitting on its parent) never bump,
// and debris never bumps debris, and Landed vessels never bump.
func TestBumpIgnoresOpeningDebrisAndLanded(t *testing.T) {
	w, a, b := bumpWorld(t, 3, +1.0) // overlapping but parting
	w.checkBumps()
	if w.LastBumpEvent != nil {
		t.Error("parting hulls bumped")
	}
	b.State.V = a.State.V.Add(orbital.Vec3{X: -1})
	a.Role, b.Role = spacecraft.RoleJettisonedStage, spacecraft.RoleJettisonedStage
	w.checkBumps()
	if w.LastBumpEvent != nil {
		t.Error("debris bumped debris")
	}
	a.Role, b.Role = "", ""
	a.Landed, b.Landed = true, true
	w.checkBumps()
	if w.LastBumpEvent != nil {
		t.Error("two Landed vessels bumped")
	}
	a.Landed, b.Landed = false, false
	w.checkBumps()
	if w.LastBumpEvent == nil {
		t.Error("control: the same overlap closing at 1 m/s between flying vessels must bump")
	}
}

// Nose-on-nose contact is still a bump today (no gate holds at 1 m/s), and
// the segment test sees hull LENGTH: a hull end-on at 10 m centre-to-centre
// touches because the S-IVB is 18 m long (centres 18 m apart).
func TestBumpContactUsesHullLengthNotCentres(t *testing.T) {
	w, a, b := bumpWorld(t, 40, 0)
	// B ahead of A along +Y (A's nose axis), 25 m up, closing 1 m/s: centres
	// are 25 m apart but A's hull reaches ~17 m up and B's starts at its own R.
	b.State.R = a.State.R.Add(orbital.Vec3{Y: 25})
	b.State.V = a.State.V.Add(orbital.Vec3{Y: -1})
	for i := 0; i < 400 && w.LastBumpEvent == nil; i++ {
		w.Tick()
	}
	if w.LastBumpEvent == nil {
		t.Fatal("end-on hulls never bumped")
	}
	// A's nose is 17.25 m up and B's tail 0.75 m under its R, flat ends: they
	// touch when the nose meets the tail, at a centre distance of 18 m (a
	// capsule would say 24 m, a test from the centres alone 6 m).
	if d := b.State.R.Sub(a.State.R).Norm(); d < 17.8 || d > 18.2 {
		t.Errorf("end-on contact at centre distance %.2f m, want about 18 m", d)
	}
}

// ADR 0053 tests table: "warp selected 100x inside 50 m of another hull
// steps at 10x".
func TestWarpCapsAtTenInsideFiftyMetresOfAnotherHull(t *testing.T) {
	w, a, b := bumpWorld(t, 30, 0)
	w.Clock.WarpIdx = 2 // 100x
	if got := w.EffectiveWarp(); got != 10 {
		t.Errorf("100x selected, 30 m from another hull: effective warp = %v, want 10", got)
	}
	b.State.R = a.State.R.Add(orbital.Vec3{X: 80})
	if got := w.EffectiveWarp(); got != 100 {
		t.Errorf("80 m apart: effective warp = %v, want the selected 100", got)
	}
	// Actually steps at 10x: sim time advances 10 base steps in one tick.
	b.State.R = a.State.R.Add(orbital.Vec3{X: 30})
	before := w.Clock.SimTime
	w.Tick()
	if got := w.Clock.SimTime.Sub(before); got != 10*w.Clock.BaseStep {
		t.Errorf("one tick advanced %v, want 10 base steps (%v)", got, 10*w.Clock.BaseStep)
	}
}

func TestWarpCapIgnoresDebrisPairsAndOtherPrimaries(t *testing.T) {
	w, a, b := bumpWorld(t, 30, 0)
	w.Clock.WarpIdx = 2
	b.Role = spacecraft.RoleJettisonedStage
	if got := w.EffectiveWarp(); got != 100 {
		t.Errorf("ADR 0053 decision 8 says another NON-debris hull: a shed stage 30 m off must not cap, got %v", got)
	}
	a.Role = spacecraft.RoleJettisonedStage
	b.Role = ""
	if got := w.EffectiveWarp(); got != 10 {
		t.Errorf("a shed stage flown next to a real vessel caps: got %v, want 10", got)
	}
	a.Role = ""
	b.Role = ""
	b.Landed = true
	if got := w.EffectiveWarp(); got != 100 {
		t.Errorf("a Landed neighbour must not cap: got %v, want 100", got)
	}
}

// Staging must not read as a bump: the shed stage spawns 60 m back and
// opening, so a normal stage separation never stamps a caption.
func TestBumpNotTriggeredByStaging(t *testing.T) {
	w, _ := NewWorld()
	w.Crafts[0].Stages = nil
	for _, id := range []string{"s-ic", "s-ii"} {
		st, ok := spacecraft.BuildStage(id)
		if !ok {
			t.Fatalf("no part %s", id)
		}
		w.Crafts[0].Stages = append(w.Crafts[0].Stages, st)
	}
	w.Crafts[0].CurrentAttitudeDir = orbital.Vec3{Y: 1}
	if _, _, err := w.StageActive(0); err != nil {
		t.Skipf("staging fixture refused: %v", err)
	}
	for i := 0; i < 400; i++ {
		w.Tick()
		if w.LastBumpEvent != nil {
			t.Fatalf("staging produced a bump caption on tick %d", i)
		}
	}
}

// Measures (and logs, for the PR): the bump's feel at 10x with a 1 m/s approach
// (ADR 0053 "Not verified"). Logs the overlap in ticks and in sim seconds
// at 1x and 10x so the PR can quote it.
func TestBumpFeelAtTenTimesStaysShallow(t *testing.T) {
	for _, idx := range []int{0, 1} {
		w, a, b := bumpWorld(t, 30, -1.0)
		w.Clock.WarpIdx = idx
		bumps, overlapTicks, deepest := 0, 0, 0.0
		var simAtBump, simLeave float64
		start := w.Clock.SimTime
		for i := 0; i < 4000; i++ {
			w.LastBumpEvent = nil
			w.Tick()
			gap := b.State.R.Sub(a.State.R).X
			if w.LastBumpEvent != nil {
				bumps++
				simAtBump = w.Clock.SimTime.Sub(start).Seconds()
			}
			if bumps > 0 && gap < 6 {
				overlapTicks++
				simLeave = w.Clock.SimTime.Sub(start).Seconds()
				if 6-gap > deepest {
					deepest = 6 - gap
				}
			}
			if bumps > 0 && gap > 8 {
				break
			}
		}
		t.Logf("warp %vx: bumps=%d ticks overlapping after the bump=%d, deepest penetration=%.2f m, bump at sim %.2fs, clear at sim %.2fs, opening=%.3f m/s",
			w.Clock.Warp(), bumps, overlapTicks, deepest, simAtBump, simLeave, opening(a, b))
		// The cap is enough at a 1 m/s approach: one bump, a deepest push
		// into the 6 m contact radius under a metre, gone within 3 ticks.
		if bumps != 1 || deepest > 1.0 || overlapTicks > 3 {
			t.Errorf("warp %vx: bumps=%d deepest=%.2f m overlapTicks=%d, want 1 bump, <1 m, <=3 ticks", w.Clock.Warp(), bumps, deepest, overlapTicks)
		}
	}
}

// ---- flat-ended hull contact (PR #643 fix) --------------------------------

// Hulls are flat-ended cylinders, not capsules: radius W/2 applies alongside
// a hull, and two noses touch only when they actually meet axially. S-IVB
// hulls here: 17.25 m + 0.75 m tail, 6.6 m wide (ADR 0061).
func hullPair(t *testing.T, offX, noseGap float64) (a0, a1, b0, b1 orbital.Vec3, wa, wb float64) {
	t.Helper()
	sa := spacecraft.NewFromLoadout("S-IVB-1")
	sa.CurrentAttitudeDir = orbital.Vec3{Y: 1}
	PlaceEngineEnd(sa, orbital.Vec3{})
	a0, a1, wa, _ = hullSegment(sa)
	sb := spacecraft.NewFromLoadout("S-IVB-1")
	sb.CurrentAttitudeDir = orbital.Vec3{Y: -1}
	// B hangs above A, nose down: its nose sits noseGap above A's nose.
	PlaceEngineEnd(sb, orbital.Vec3{X: offX, Y: a1.Y + noseGap + 17.25})
	b0, b1, wb, _ = hullSegment(sb)
	return
}

func TestHullsCoaxialNosesDoNotTouchAtAnyPositiveGap(t *testing.T) {
	for _, gap := range []float64{5, 2, 1, 0.5, 0.25, 0.1, 0.05} {
		a0, a1, b0, b1, wa, wb := hullPair(t, 0, gap)
		if touch, _ := hullsTouch(a0, a1, wa, b0, b1, wb); touch {
			t.Errorf("coaxial noses %.2f m apart read as touching", gap)
		}
	}
}

func TestHullsPassingNosePastNoseOnlyTouchWithAxialOverlap(t *testing.T) {
	_, _, _, _, wa0, wb0 := hullPair(t, 0, 0)
	rsum := (wa0 + wb0) / 2
	if !near(rsum, 6.6, 1e-9) {
		t.Fatalf("radii sum = %g, want 6.6 (S-IVB diameter)", rsum)
	}
	// Equal case: offset exactly the radii sum with 1 m axial overlap. The
	// contact test is strict (n.Norm() >= rsum is a miss, bump.go:182), so
	// hulls exactly rsum apart do NOT touch.
	a0, a1, b0, b1, wa, wb := hullPair(t, rsum, -1)
	if touch, _ := hullsTouch(a0, a1, wa, b0, b1, wb); touch {
		t.Error("hulls offset exactly the radii sum touched (contact is strict, <)")
	}
	// Just inside the radii sum: touch.
	a0, a1, b0, b1, wa, wb = hullPair(t, rsum-1e-6, -1)
	if touch, _ := hullsTouch(a0, a1, wa, b0, b1, wb); !touch {
		t.Error("hulls 1 micrometre inside the radii sum did not touch")
	}
	// Noses level (gap 0) and offset sideways beyond the radii: miss.
	a0, a1, b0, b1, wa, wb = hullPair(t, rsum+0.5, -1) // 1 m axial overlap
	if touch, _ := hullsTouch(a0, a1, wa, b0, b1, wb); touch {
		t.Error("hulls offset 7.1 m sideways touched")
	}
	// Offset inside the radii, with axial overlap: touch.
	a0, a1, b0, b1, wa, wb = hullPair(t, rsum-1, -1)
	if touch, _ := hullsTouch(a0, a1, wa, b0, b1, wb); !touch {
		t.Error("hulls 5 m apart sideways with 1 m axial overlap did not touch")
	}
	// Offset inside the radii but a positive nose gap: noses have not met.
	a0, a1, b0, b1, wa, wb = hullPair(t, rsum-1, 1)
	if touch, _ := hullsTouch(a0, a1, wa, b0, b1, wb); touch {
		t.Error("offset noses 1 m apart axially touched")
	}
}

func TestHullsSideOnHitStillTouchesAtTheSurface(t *testing.T) {
	// A is a vertical hull on the origin; B lies horizontal, its nose pointing
	// into A's flank, 8 m up the hull.
	sa := spacecraft.NewFromLoadout("S-IVB-1")
	sa.CurrentAttitudeDir = orbital.Vec3{Y: 1}
	PlaceEngineEnd(sa, orbital.Vec3{})
	a0, a1, wa, _ := hullSegment(sa) // wa = 6.6 m: radii sum of two S-IVBs
	for _, c := range []struct {
		x     float64
		touch bool
	}{{wa + 0.5, false}, {wa - 0.5, true}} {
		sb := spacecraft.NewFromLoadout("S-IVB-1")
		sb.CurrentAttitudeDir = orbital.Vec3{X: -1}
		// B's nose is 17.25 m from its engine end along -X.
		PlaceEngineEnd(sb, orbital.Vec3{X: c.x + 17.25, Y: 8})
		b0, b1, wb, _ := hullSegment(sb)
		if touch, _ := hullsTouch(a0, a1, wa, b0, b1, wb); touch != c.touch {
			t.Errorf("flank hit with nose %.1f m from the axis: touch = %v, want %v", c.x, touch, c.touch)
		}
	}
}

// Nose to nose at 1 m/s, outside any gate (the latch stands in for B's
// gate): the noses meet and the pair bounces, opening at 0.5 m/s.
func TestBumpNoseToNoseHeadOnOpensAtHalf(t *testing.T) {
	w, a, b := bumpWorld(t, 0, 0)
	b.CurrentAttitudeDir = orbital.Vec3{Y: -1}
	Recenter(a)
	PlaceEngineEnd(b, a.EngineEnd().Add(orbital.Vec3{Y: 60}))
	b.State.V = a.State.V.Add(orbital.Vec3{Y: -1})
	w.localReArms = append(w.localReArms, localReArm{idA: a.ID, idB: b.ID})
	var gapAtBump float64
	// Stepped by hand: World.Tick would re-point both hulls prograde (their
	// attitude mode), which is a different fixture. Positions move at the
	// relative velocity, 50 ms a step, and the contact test runs each step.
	for i := 0; i < 3000 && w.LastBumpEvent == nil; i++ {
		a.State.R = a.State.R.Add(a.State.V.Scale(0.05))
		b.State.R = b.State.R.Add(b.State.V.Scale(0.05))
		w.checkBumps()
	}
	if w.LastBumpEvent == nil {
		t.Fatal("nose-to-nose hulls passed through each other")
	}
	// A's nose is 17.25 m over its engine end; B's as far under its own (it points down).
	gapAtBump = (b.EngineEnd().Y - 17.25) - (a.EngineEnd().Y + 17.25)
	if gapAtBump > 0.1 || gapAtBump < -0.3 {
		t.Errorf("bumped with the noses %.2f m apart (negative = interpenetrating), want the moment they meet", gapAtBump)
	}
	if got := b.State.V.Sub(a.State.V).Y; math.Abs(got-0.5) > 0.03 {
		t.Errorf("opening after the nose-to-nose bump = %.3f m/s, want 0.5", got)
	}
}

// Feel of the nose-to-nose bump (flat ends): the noses meet and interpenetrate
// by at most one step of travel (1 m/s x 0.05 s at 1x, x10 at 10x) before the
// bump opens the pair. Stepped by hand as in the head-on test above.
func TestBumpNoseToNoseFeelAtTenTimesStaysShallow(t *testing.T) {
	for _, step := range []float64{0.05, 0.5} {
		w, a, b := bumpWorld(t, 0, 0)
		b.CurrentAttitudeDir = orbital.Vec3{Y: -1}
		Recenter(a)
		PlaceEngineEnd(b, a.EngineEnd().Add(orbital.Vec3{Y: 60.23}))
		b.State.V = a.State.V.Add(orbital.Vec3{Y: -1})
		w.localReArms = append(w.localReArms, localReArm{idA: a.ID, idB: b.ID})
		bumps, ticksIn, deepest := 0, 0, 0.0
		for i := 0; i < 3000; i++ {
			a.State.R = a.State.R.Add(a.State.V.Scale(step))
			b.State.R = b.State.R.Add(b.State.V.Scale(step))
			w.LastBumpEvent = nil
			w.checkBumps()
			if w.LastBumpEvent != nil {
				bumps++
			}
			gap := (b.EngineEnd().Y - 17.25) - (a.EngineEnd().Y + 17.25)
			if bumps > 0 && gap < 0 {
				ticksIn++
				deepest = math.Max(deepest, -gap)
			}
			if bumps > 0 && gap > 2 {
				break
			}
		}
		t.Logf("step %.2f s (%vx): bumps=%d steps interpenetrating=%d deepest=%.2f m opening=%.3f m/s", step, step/0.05, bumps, ticksIn, deepest, b.State.V.Sub(a.State.V).Y)
		if bumps != 1 || deepest > 1.0 {
			t.Errorf("step %.2f: bumps=%d deepest=%.2f m, want 1 bump and < 1 m", step, bumps, deepest)
		}
	}
}

// A slow touch outside the port gate is a bump: under the old 50 m /
// 0.1 m/s click any slow pair within 50 m counted as docking, so two
// port-less stages drifting into each other at 0.05 m/s passed through.
func TestBumpSlowTouchOutsidePortGateBumps(t *testing.T) {
	w, a, b := bumpWorld(t, 4, -0.05) // port-less S-IVBs side by side, 4 m apart, closing
	if bumpPairInGate(w, a, b) {
		t.Fatal("fixture: a port-less pair must be outside the gate")
	}
	w.checkBumps()
	if w.LastBumpEvent == nil {
		t.Fatal("a slow touch between port-less hulls must bump")
	}
	if got := opening(a, b); got < 0.05-1e-9 {
		t.Errorf("opening after a 0.05 m/s touch = %.3f m/s, want the 0.05 m/s floor", got)
	}
}

// The batch's own pieces do not hold the 10x clamp on each other for one orbit
// after the release (ADR 0059 decision 6, guard 16). Foreign hulls still do,
// the window is a stored instant, and the clamp is back the tick the clock
// reaches it. The save round trip of the instant is pinned in
// internal/save (TestBatchTagCountersAndRaiseOrderRoundTrip).
func TestBatchClampExemptionLastsOneOrbit(t *testing.T) {
	w, idx, _, sats := releasedFan(t, 90, true)
	lead := w.Crafts[idx]
	top := WarpFactors[len(WarpFactors)-1]
	w.Clock.WarpIdx = len(WarpFactors) - 1
	until := sats[0].BatchClampExemptUntil
	if d := craftHullDistanceM(lead, sats[0]); d > DockingDistM {
		t.Fatalf("fixture: sat 1 is %.1f m off, want inside the clamp zone", d)
	}

	if got := w.clampedWarp(); got != top {
		t.Errorf("warp the tick after a radial release = %v, want the top factor %v (the sats are inside 50 m)", got, top)
	}

	// A foreign (non-batch) hull 30 m off still clamps.
	foreign := spacecraft.NewFromLoadout("S-IVB-1")
	foreign.Primary, foreign.SystemIdx = lead.Primary, lead.SystemIdx
	foreign.CurrentAttitudeDir = lead.CurrentAttitudeDir
	foreign.State = physics.StateVector{R: lead.State.R.Add(orbital.Vec3{Z: 30}), V: lead.State.V, M: foreign.TotalMass()}
	w.Crafts = append(w.Crafts, foreign)
	if got := w.clampedWarp(); got != burnWarpCap {
		t.Errorf("warp with a foreign hull at 30 m = %v, want %v", got, burnWarpCap)
	}
	w.Crafts = w.Crafts[:len(w.Crafts)-1]

	// One period later (the window is half open: the instant itself clamps).
	w.Clock.SimTime = until.Add(-time.Second)
	if got := w.clampedWarp(); got != top {
		t.Errorf("warp a second before the window ends = %v, want %v", got, top)
	}
	w.Clock.SimTime = until
	if got := w.clampedWarp(); got != burnWarpCap {
		t.Errorf("warp at the end of the window with sat 1 inside 50 m = %v, want %v", got, burnWarpCap)
	}

	// With every piece past 50 m (sat 1 at 70 m, the rest a long way off) the
	// top factor is back.
	axis := stackAxis(lead)
	for i, s := range sats {
		off := 5000.0 + 10*float64(i)
		if i == 0 {
			off = 70
		}
		s.State.R = lead.State.R.Add(axis.Scale(off))
	}
	if got := w.clampedWarp(); got != top {
		t.Errorf("warp one period on with sat 1 at 70 m = %v, want %v", got, top)
	}
}

// standingWorld is bumpWorld with B standing (Landed) and both hulls upright
// (nose along local up, +X here): A sits gapM metres along +Y, a horizontal
// offset, closing on B at closeMS. Returns the world, the mover A, the
// standing B.
func standingWorld(t *testing.T, gapM, closeMS float64) (*World, *spacecraft.Spacecraft, *spacecraft.Spacecraft) {
	t.Helper()
	w, a, b := bumpWorld(t, 0, 0)
	up := orbital.Vec3{X: 1}
	a.CurrentAttitudeDir, b.CurrentAttitudeDir = up, up
	b.Name, b.Landed = "Lander-1", true
	b.State.V = orbital.Vec3{}
	a.State.R = b.State.R.Add(orbital.Vec3{Y: gapM})
	a.State.V = orbital.Vec3{Y: -closeMS}
	return w, a, b
}

// ADR 0068 decision 10 / guard 4: drifting into a standing vessel at 1 m/s
// leaves at 0.5 m/s, the standing one does not move, momentum is not shared.
func TestBumpAgainstStandingVesselMoverBouncesStandingStays(t *testing.T) {
	w, a, b := standingWorld(t, 3, 1)
	w.checkBumps()
	if w.LastBumpEvent == nil || w.LastBumpEvent.PartnerName != "Lander-1" || math.Abs(w.LastBumpEvent.SpeedMS-1) > 1e-9 {
		t.Fatalf("event = %+v, want a 1.0 m/s bump against Lander-1", w.LastBumpEvent)
	}
	if got := a.State.V.Y; math.Abs(got-0.5) > 1e-9 {
		t.Errorf("mover leaves at %v m/s, want 0.5", got)
	}
	if b.State.V.Norm() != 0 {
		t.Errorf("standing vessel took velocity %v", b.State.V)
	}
}

// The standing vessel ahead of two flyers in the slate: the far flyer's pair
// must not swap the outer vessel, or the touching flyer is tested against the
// far one instead of the standing hull and never bounces.
func TestBumpAgainstStandingVesselFirstInSlateStillBumpsLaterFlyer(t *testing.T) {
	w, a, b := standingWorld(t, 3, 1)
	far := *a
	far.Name = "Far"
	far.State.R = b.State.R.Add(orbital.Vec3{Y: 5000})
	w.Crafts = []*spacecraft.Spacecraft{b, &far, a}
	w.checkBumps()
	if got := a.State.V.Y; math.Abs(got-0.5) > 1e-9 {
		t.Errorf("touching flyer leaves at %v m/s, want 0.5", got)
	}
}

// Guard 4: the standing contact is not latched, so each tick still closing is
// pushed again; and a pair that is parting (equal case: exactly zero closing)
// is left alone.
func TestBumpAgainstStandingVesselIsNotLatchedAndSkipsParting(t *testing.T) {
	w, a, _ := standingWorld(t, 3, 1)
	w.checkBumps()
	a.State.V = orbital.Vec3{Y: -0.4} // pushed back in, still overlapping
	w.LastBumpEvent = nil
	w.checkBumps()
	if w.LastBumpEvent == nil || a.State.V.Y <= 0 {
		t.Errorf("second closing tick: event %+v, V.Y %v, want pushed again", w.LastBumpEvent, a.State.V.Y)
	}
	a.State.V = orbital.Vec3{}
	w.LastBumpEvent = nil
	w.checkBumps()
	if w.LastBumpEvent != nil {
		t.Error("zero closing speed bumped")
	}
}

// Straight down onto the roof: the mover is on the standing hull's axis, so
// the horizontal normal is undefined and the push is straight up.
func TestBumpAgainstStandingVesselOnAxisPushesUp(t *testing.T) {
	w, a, b := standingWorld(t, 0, 0)
	a.State.R = b.State.R.Add(orbital.Vec3{X: 10}) // tail inside B's 18 m hull
	a.State.V = orbital.Vec3{X: -1}
	w.checkBumps()
	if w.LastBumpEvent == nil || a.State.V.X < 0.49 || a.State.V.X > 0.51 {
		t.Errorf("event %+v, V.X %v, want a bounce up at 0.5", w.LastBumpEvent, a.State.V.X)
	}
}

// Guard 5 (second half): a touchdown inside half the two widths of a landed
// hull's axis is moved out to exactly that distance, along the same line, and
// the stored lat/lon lands there; outside it, or at it, stays.
func TestSetDownBesideMovesTouchdownClearOfStandingHull(t *testing.T) {
	w, _ := NewWorld()
	earth := w.Systems[0].FindBody("Earth")
	mk := func(lat, lon float64) *spacecraft.Spacecraft {
		c := spacecraft.NewFromLoadout("S-IVB-1")
		c.Primary, c.SystemIdx = *earth, w.Crafts[0].SystemIdx
		c.CurrentAttitudeDir = orbital.Vec3{X: 1}
		c.ID = uint64(len(w.Crafts) + 50)
		c.LandedLatDeg, c.LandedLonDeg = lat, lon
		return c
	}
	st := mk(10, 20)
	st.Landed = true
	st.State.R, _ = surfacePointState(*earth, 10, 20, w.Clock.SimTime)
	w.Crafts = append(w.Crafts, st)
	clear := VesselPortGeometry(st).WidthM // same hull both: (w+w)/2
	up := st.State.R.Unit()
	east := up.Cross(orbital.Vec3{Z: 1}).Unit()
	for _, tc := range []struct {
		name string
		off  float64
	}{{"inside by 1 mm", clear - 1e-3}, {"on the axis", 0}, {"at half the widths", clear}, {"outside by 1 mm", clear + 1e-3}} {
		c := mk(0, 0)
		c.State.R = st.State.R.Add(east.Scale(tc.off)).Unit().Scale(earth.RadiusMeters())
		u := c.State.R.Unit()
		lat0, lon0 := render.WorldToBodyFixed(*earth, render.Vec3{X: u.X, Y: u.Y, Z: u.Z}, w.Clock.SimTime)
		lat, lon := w.setDownBeside(c, lat0, lon0)
		p, _ := surfacePointState(*earth, lat, lon, w.Clock.SimTime)
		d := p.Sub(st.State.R)
		got := d.Sub(up.Scale(d.Dot(up))).Norm()
		if want := math.Max(tc.off, clear); math.Abs(got-want) > 1e-3 {
			t.Errorf("%s: pinned %.4f m from the axis, want %.4f", tc.name, got, want)
		}
	}
	// Wired into touchdown: applySurfaceArrival pins at the moved point.
	c := mk(0, 0)
	c.State.R = st.State.R.Add(east.Scale(1)).Unit().Scale(earth.RadiusMeters())
	w.applySurfaceArrival(c, c.State, outcomeLanded, 10, 20)
	p, _ := surfacePointState(*earth, c.LandedLatDeg, c.LandedLonDeg, w.Clock.SimTime)
	d := p.Sub(st.State.R)
	if got := d.Sub(up.Scale(d.Dot(up))).Norm(); got < clear-1e-3 {
		t.Errorf("touchdown pinned %.3f m from the standing hull, want >= %.3f", got, clear)
	}
}

// ADR 0074 decision 9: a visitor on a radial port is a hull of its own in the
// bump test, so a third vessel cannot pass through it. The third vessel's hull
// sits across the radial block's tip; the main hull is nowhere near. Just
// inside the half-width sum touches, just outside does not; with the side
// segment removed the same vessel passes through. Redundant with: none.
func TestBumpSeesAVisitorOnARadialPort(t *testing.T) {
	w, st := stationOf(t,
		fixComp{"PPE", "ppe", nil, true}, fixComp{"HALO", "halo", mt(0, "top"), false},
		fixComp{"Tug", "s-ivb-1", mt(1, "side-a"), false})
	st.CurrentAttitudeDir = orbital.Vec3{Y: 1}
	segs := hullSegs(st)
	if len(segs) != 2 {
		t.Fatalf("%d hull segments, want the straight stack as one and the radial block", len(segs))
	}
	rad := segs[1]
	dir := rad.p0.Sub(rad.p1).Unit() // a block docked nose first lies with its tail outward
	if math.Abs(dir.Dot(st.CurrentAttitudeDir.Unit())) > 0.1 {
		t.Fatalf("the radial block lies along the stack axis (%v)", dir)
	}
	third := spacecraft.NewFromLoadout("RCS-tug")
	third.Primary, third.SystemIdx, third.ID = st.Primary, st.SystemIdx, st.ID+500
	third.CurrentAttitudeDir = st.CurrentAttitudeDir
	third.State = st.State
	g3 := VesselPortGeometry(third)
	rsum := g3.WidthM / 2 // the radial block's flat tip against the third vessel's flank: its half-width, not the capsule radii sum
	place := func(d float64) {
		mid := rad.p0.Add(dir.Scale(d))
		third.State.R = mid.Sub(third.CurrentAttitudeDir.Unit().Scale(g3.NoseM/2 - dockPortTipInsetM))
	}
	for _, c := range []struct {
		d     float64
		touch bool
	}{{rsum - 0.01, true}, {rsum + 0.01, false}} {
		place(c.d)
		if p0, p1, w3, ok := hullSegmentOf(third.State.R, VesselPortGeometry(third)); ok {
			for _, main := range segs[:1] {
				if tc, _ := hullContact(main.p0, main.p1, main.w, p0, p1, w3); tc {
					t.Fatalf("setup: the third vessel touches the axial hull at d=%.2f", c.d)
				}
			}
		}
		if got, _, ok := vesselHullsTouch(st, third); !ok || got != c.touch {
			t.Errorf("d = %.2f (half-width sum %.2f): touch %v, want %v", c.d, rsum, got, c.touch)
		}
	}
	_ = w
}

// layoutExtentU is how far along the vessel's axis its drawn blocks reach (the
// vessel position is 0), counting a cross-axis block's drawn half-width when radial.
func layoutExtentU(g PortGeometry, radial bool) float64 {
	hi := math.Inf(-1)
	for _, b := range g.Blocks {
		d := b.P1.Sub(b.P0)
		off := math.Abs(d.Dot(g.Side)) > 0.5
		if off && !radial {
			continue
		}
		for _, p := range []orbital.Vec3{b.P0, b.P1} {
			u := p.Dot(g.Axis)
			if off {
				u += b.W / 2 // a cross-axis block: its drawn flank
			}
			hi = math.Max(hi, u)
		}
	}
	return hi
}

// A third vessel flying coaxially past the drawn end of a laid-out vessel does
// not bump: empty space between the drawn blocks and the straight-stack length
// is not solid. Equal case: bottom 0.01 m inside the drawn end touches, 0.01 m
// beyond does not. Two shapes: a station with a tug on a radial port (axial
// blocks end the hull), and a tug leading with the station across its axis
// (the cross-axis block ends the hull). Redundant with: none.
func TestBumpPastTheDrawnEndOfALaidOutVesselIsEmptySpace(t *testing.T) {
	for _, tc := range []struct {
		name   string
		comps  []fixComp
		radial bool
	}{
		{"station with a side visitor", []fixComp{{"PPE", "ppe", nil, true}, {"HALO", "halo", mt(0, "top"), false}, {"Tug", "s-ivb-1", mt(1, "side-a"), false}}, false},
		{"visitor leads, station across its axis", []fixComp{{"Tug", "s-ivb-1", nil, true}, {"HALO", "halo", &spacecraft.DockMate{End: "side-a", Host: 0, HostEnd: "top"}, false}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, st := stationOf(t, tc.comps...)
			st.CurrentAttitudeDir = orbital.Vec3{Y: 1}
			g := VesselPortGeometry(st)
			if len(g.Blocks) != len(tc.comps) {
				t.Fatalf("%d blocks, want %d", len(g.Blocks), len(tc.comps))
			}
			hi := layoutExtentU(g, tc.radial)
			if straight := StackLengthM(st.Stages, DockSeams(st)); straight < hi+1 {
				t.Fatalf("setup: straight-stack length %.2f is not past the drawn end %.2f", straight, hi)
			}
			third := spacecraft.NewFromLoadout("RCS-tug")
			third.Primary, third.SystemIdx, third.ID = st.Primary, st.SystemIdx, st.ID+500
			third.CurrentAttitudeDir = st.CurrentAttitudeDir
			third.State = st.State
			for _, c := range []struct {
				e     float64
				touch bool
			}{{-0.01, true}, {0.01, false}} {
				PlaceEngineEnd(third, st.State.R.Add(g.Axis.Scale(hi+dockPortTipInsetM+c.e)))
				if got, _, ok := vesselHullsTouch(st, third); !ok || got != c.touch {
					t.Errorf("third bottom %+.2f m from the drawn end: touch %v, want %v", c.e, got, c.touch)
				}
				// the same cut feeds the 50 m zone: a gap past the drawn end, not the straight length
				if c.e > 0 && tc.radial { // case A's gap is set by the side visitor's own width, not the end
					if d := craftHullDistanceM(st, third); d < 0.005 || d > 0.05 {
						t.Errorf("hull gap %.3f m at 0.01 m past the drawn end, want about 0.01", d)
					}
				}
			}
		})
	}
}

// A vessel with no mates reads one straight hull exactly as before.
// Redundant with: none.
func TestHullOfAVesselWithNoMatesIsTheOneStraightSegment(t *testing.T) {
	_, a, _ := bumpWorld(t, 30, 0)
	g := VesselPortGeometry(a)
	segs := hullSegs(a)
	p0, p1, wd, _ := hullSegment(a)
	if len(g.Blocks) != 0 || len(segs) != 1 || segs[0].p0 != p0 || segs[0].p1 != p1 || segs[0].w != wd {
		t.Errorf("a mateless vessel drew %d blocks and %d segments", len(g.Blocks), len(segs))
	}
}

// radialApproach puts a tug square on to one of Gateway's ports, its nose
// `out` metres from the port along the port's face and `lat` metres across the
// face (out of the stack's plane), at rest against the station. It returns the
// world, the station and the tug.
func radialApproach(t *testing.T, key string, out, lat float64) (*World, *spacecraft.Spacecraft, *spacecraft.Spacecraft) {
	t.Helper()
	w, g := spawnGateway(t, "Gateway", false)
	tug, err := w.SpawnCraft(SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	gg := VesselPortGeometry(g)
	pi := portIndexByKey(gg, key)
	face, pt := gg.PortDir(pi), gg.PortPoint(g.State.R, pi)
	tug.CurrentAttitudeDir = face.Scale(-1)
	tug.State.V = g.State.V
	tip := VesselPortGeometry(tug).PortPoint(tug.State.R, 0).Sub(tug.State.R)
	tug.State.R = pt.Add(face.Scale(out)).Add(gg.Axis.Cross(gg.Side).Scale(lat)).Sub(tip)
	tug.HoldInertial() // an inertial hold keeps the nose still against the stars for the whole approach
	g.HoldInertial()
	w.SetActiveCraftIdx(1)
	w.SetTargetCraft(0)
	w.SetTargetPort(key)
	return w, g, tug
}

// A nose going into a flank touches at the DRAWN flat end: the flank's
// surface, not half the nose's width in front of it (the capsule rounding).
// At each radial port and each sideways offset, the hulls do not touch while
// the nose is outside the port plane (0.01 m out) and do touch 0.01 m inside
// it (the equal case sits between). Redundant with: none.
func TestBumpNoseIntoAFlankTouchesAtTheDrawnFace(t *testing.T) {
	for _, key := range []string{"1:side-a", "1:side-b"} {
		for _, lat := range []float64{0, 0.1, 0.3, 0.49} {
			for _, c := range []struct {
				out   float64
				touch bool
			}{{0.01, false}, {-0.01, true}} {
				_, g, tug := radialApproach(t, key, c.out, lat)
				if got, _, ok := vesselHullsTouch(tug, g); !ok || got != c.touch {
					t.Errorf("%s, %.2f m off, nose %+.2f m from the port plane: touch %v, want %v", key, lat, c.out, got, c.touch)
				}
				if c.out > 0 && craftHullDistanceM(tug, g) > c.out+0.02 {
					t.Errorf("%s, %.2f m off: hull gap %.3f m at %.2f m out", key, lat, craftHullDistanceM(tug, g), c.out)
				}
			}
		}
	}
}

// Flying a tug at 0.05 m/s into each radial port, square and 0.1, 0.3 and
// 0.49 m off centre, docks without a bump: the 0.5 m gate holds before the
// hulls touch. Redundant with: none.
func TestApproachToARadialPortDocksWithoutABump(t *testing.T) {
	for _, key := range []string{"1:side-a", "1:side-b"} {
		for _, lat := range []float64{0, 0.1, 0.3, 0.49} {
			w, g, tug := radialApproach(t, key, 2, lat)
			gg := VesselPortGeometry(g)
			face := gg.PortDir(portIndexByKey(gg, key))
			tug.State.V = g.State.V.Add(face.Scale(-0.05))
			docked := false
			for i := 0; i < 1500 && !docked; i++ {
				w.Tick()
				if w.LastBumpEvent != nil {
					t.Fatalf("%s, %.2f m off: bumped at %s, %.2f m/s", key, lat, w.Clock.SimTime.Format("15:04:05"), w.LastBumpEvent.SpeedMS)
				}
				docked = len(w.Crafts) == 1
			}
			if !docked {
				t.Errorf("%s, %.2f m off: no dock after the approach", key, lat)
			}
		}
	}
}

// A nose that reaches the flank away from any port still bumps, with a normal
// pointing out of the flank and the vessels opening afterwards. Redundant
// with: none.
func TestNoseIntoAFlankAwayFromAPortStillBumps(t *testing.T) {
	w, g, tug := radialApproach(t, "1:side-a", 1, 0)
	gg := VesselPortGeometry(g)
	face := gg.PortDir(portIndexByKey(gg, "1:side-a"))
	tug.State.R = tug.State.R.Add(gg.Axis.Scale(2.4)) // 2.4 m along the HALO block: beyond the 0.5 m gate
	tug.State.V = g.State.V.Add(face.Scale(-0.3))
	if got, _, _ := vesselHullsTouch(tug, g); got {
		t.Fatal("setup: already touching")
	}
	for i := 0; i < 400 && w.LastBumpEvent == nil; i++ {
		w.Tick()
	}
	if w.LastBumpEvent == nil {
		t.Fatal("the nose reached the flank and passed through: no bump")
	}
	if open := tug.State.V.Sub(g.State.V).Dot(face); open <= 0 {
		t.Errorf("after the bump the tug still closes at %.3f m/s along the face", -open)
	}
	touch, n, _ := vesselHullsTouch(tug, g)
	_ = touch
	if n.Norm() > 0 && n.Unit().Dot(face) < 0.9 {
		t.Errorf("contact normal %v is not out of the flank (%v)", n.Unit(), face)
	}
}

// ramDepthM is how far inside a drawn block of c the point p sits (0 outside),
// measured across the block and along it to the nearer end.
func ramDepthM(c *spacecraft.Spacecraft, p orbital.Vec3) float64 {
	best := 0.0
	for _, s := range hullSegs(c) {
		ax := s.p1.Sub(s.p0)
		l, u := ax.Norm(), ax.Unit()
		t := p.Sub(s.p0).Dot(u)
		if t < 0 || t > l {
			continue
		}
		d := p.Sub(s.p0).Sub(u.Scale(t)).Norm()
		best = math.Max(best, math.Min(s.w/2-d, math.Min(t, l-t)))
	}
	return best
}

// ramStation is the Gateway pair, plus `visitors` tugs docked on its side
// ports ("1:side-a", "2:side-b"). It returns the world and the station.
func ramStation(t *testing.T, visitors int) (*World, *spacecraft.Spacecraft) {
	w, g := spawnGateway(t, "Gateway", false)
	for k := 0; k < visitors; k++ {
		v, err := w.SpawnCraft(SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		v.State.V = g.State.V
		PlaceEngineEnd(v, g.EngineEnd())
		vi := len(w.Crafts) - 1
		w.SetActiveCraftIdx(vi)
		w.SetTargetCraft(0)
		w.SetTargetPort([]string{"1:side-a", "2:side-b"}[k])
		w.DockCrafts(vi, 0)
		g = w.Crafts[0]
	}
	return w, g
}

// ramInto flies a tug nose first at the station along a line at angle
// angDeg to the station axis (heading toward the HALO end), aimed at axis position aimU, and returns the
// bumps it took and the deepest the nose got inside a drawn block.
func ramInto(t *testing.T, visitors int, angDeg, speed, aimU float64) (bumps int, deepest float64, vessels int) {
	w, g := ramStation(t, visitors)
	tug, err := w.SpawnCraft(SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	w.SetActiveCraftIdx(len(w.Crafts) - 1)
	gg := VesselPortGeometry(g)
	th := angDeg * math.Pi / 180
	nose := gg.Axis.Scale(-math.Cos(th)).Add(gg.Side.Scale(-math.Sin(th)))
	tug.CurrentAttitudeDir = nose
	tug.HoldInertial()
	g.HoldInertial()
	tip := VesselPortGeometry(tug).PortPoint(tug.State.R, 0).Sub(tug.State.R)
	dist := math.Max(6, speed*2)
	tug.State.R = g.EngineEnd().Add(gg.Axis.Scale(aimU)).Sub(nose.Scale(dist)).Sub(tip)
	tug.State.V = g.State.V.Add(nose.Scale(speed))
	if craftHullDistanceM(tug, g) < 0.5 {
		return -1, 0, 0 // the start line begins inside a side visitor: not a ram
	}
	for i, n := 0, int((dist/speed+6)/0.05)+1; i < n; i++ {
		v := tug.State.V.Sub(g.State.V)
		w.Tick()
		if dv := tug.State.V.Sub(g.State.V).Sub(v).Norm(); dv > 0.04 {
			bumps++
		}
		deepest = math.Max(deepest, ramDepthM(g, tug.State.R.Add(tip)))
	}
	return bumps, deepest, len(w.Crafts)
}

// A tug rammed into a straight stack near its joint bounces and never gets
// the nose more than 0.3 m inside the hull, at the speeds and angles where
// the nose met the end of one block and slid into the other (found after
// 7f2f998 split the stack into one segment per block).
func TestRamNearAJointBouncesAndStaysOutside(t *testing.T) {
	for _, visitors := range []int{0, 1, 2} {
		for _, ang := range []float64{40, 42, 44, 45} {
			for _, speed := range []float64{2, 5} {
				for _, aimU := range []float64{3.0, 5.4} {
					bumps, deep, n := ramInto(t, visitors, ang, speed, aimU)
					if bumps < 0 {
						continue
					}
					// One 5 m/s tick is 0.25 m, so a nose is seen up to that far in; a
					// corner beside a visitor adds a few cm.
					if bumps < 1 || n != 2 || deep > 0.3+0.1*float64(min(visitors, 1)) {
						t.Errorf("%d visitors, %v deg, %v m/s, aim U %v: bumps %d, deepest %.2f m, vessels %d", visitors, ang, speed, aimU, bumps, deep, n)
					}
				}
			}
		}
	}
}

// At 0.3 m/s the pair bumps once per ram, not twice or three times as the
// per-block latches of 7f2f998 allowed near a joint.
func TestSlowRamAtAJointBumpsOnce(t *testing.T) {
	for _, ang := range []float64{40, 42, 44, 45} {
		if bumps, _, _ := ramInto(t, 0, ang, 0.3, 3.0); bumps != 1 {
			t.Errorf("%v deg: %d bumps, want 1", ang, bumps)
		}
	}
}

// #1145: the pair-scan prefilter. beyondReach may skip a pair only when the
// full test could not have acted on it. Random pairs of different shapes (a
// stack, a Gateway with free ports, a tug) at random attitudes and distances
// swept across the 50 m ring and the 0.5 m port range: whenever it says
// "beyond reach", the hull gap is past the ring and the port range past the gate.
func TestBeyondReachNeverSkipsAPairTheFullTestWouldAct(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	earth := *w.Systems[0].FindBody("Earth")
	gw, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	mk := []func() *spacecraft.Spacecraft{
		func() *spacecraft.Spacecraft { c := *gw; return &c },
		func() *spacecraft.Spacecraft { return spacecraft.NewFromLoadout("S-IVB-1") },
		func() *spacecraft.Spacecraft {
			return spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")})
		},
	}
	rng := rand.New(rand.NewSource(1145))
	randDir := func() orbital.Vec3 {
		return orbital.Vec3{X: rng.NormFloat64(), Y: rng.NormFloat64(), Z: rng.NormFloat64()}.Unit()
	}
	skipped, kept := 0, 0
	for n := 0; n < 3000; n++ {
		a, b := mk[rng.Intn(len(mk))](), mk[rng.Intn(len(mk))]()
		for _, c := range []*spacecraft.Spacecraft{a, b} {
			c.Primary = earth
			c.CurrentAttitudeDir = randDir()
			c.State.V = orbital.Vec3{Y: 7600}
		}
		a.State.R = orbital.Vec3{X: earth.RadiusMeters() + 400e3}
		b.State.R = a.State.R.Add(randDir().Scale(rng.Float64() * 140))
		la, lb := layoutOf(a), layoutOf(b)
		if beyondReach(a, b, la, lb, DockingDistM) {
			skipped++
			if gap := craftHullDistanceM(a, b); gap <= DockingDistM {
				t.Fatalf("pair %d skipped at the ring but the hull gap is %.3f m", n, gap)
			}
		} else {
			kept++
		}
		if beyondReach(a, b, la, lb, DockPortRangeM) {
			if has, rangeM, _, _ := dockPairGate(a, b); has && rangeM <= DockPortRangeM {
				t.Fatalf("pair %d skipped at the gate but the port range is %.3f m", n, rangeM)
			}
		}
	}
	if skipped == 0 || kept == 0 {
		t.Fatalf("instrument cannot fail one way: skipped %d, kept %d", skipped, kept)
	}
}

// The equal case: anchors exactly reachA+reachB+limit apart are not skipped,
// and one metre past (beyond the float slack) is.
func TestBeyondReachThresholdIsNotSkipped(t *testing.T) {
	a := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")})
	b := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")})
	a.CurrentAttitudeDir, b.CurrentAttitudeDir = orbital.Vec3{Y: 1}, orbital.Vec3{Y: 1}
	a.State.R = orbital.Vec3{X: 7e6}
	la, lb := layoutOf(a), layoutOf(b)
	if la.reach <= 0 {
		t.Fatal("no reach: instrument is blind")
	}
	for _, c := range []struct {
		extra float64
		skip  bool
	}{{0, false}, {prefilterSlackM / 2, false}, {1, true}} {
		b.State.R = a.State.R.Add(orbital.Vec3{X: la.reach + lb.reach + DockingDistM + c.extra})
		if got := beyondReach(a, b, la, lb, DockingDistM); got != c.skip {
			t.Errorf("anchors %.4g m past the bound: skipped=%v, want %v", c.extra, got, c.skip)
		}
	}
}

// BenchmarkTickFleet is World.Tick with n coasting vessels spread round LEO
// (nothing near anything): the cost of the pair scans alone (#1145).
func BenchmarkTickFleet(b *testing.B) {
	for _, n := range []int{12, 60, 120} {
		b.Run(fmt.Sprintf("vessels=%d", n), func(b *testing.B) {
			w, err := NewWorld()
			if err != nil {
				b.Fatal(err)
			}
			sys := w.System()
			e := *sys.FindBody("earth")
			w.Crafts = nil
			r := e.RadiusMeters() + 550e3
			v := math.Sqrt(e.GravitationalParameter() / r)
			inc := 53 * math.Pi / 180
			for i := 0; i < n; i++ {
				ph := 2*math.Pi*float64(i)/float64(n) + 0.3
				node := 2*math.Pi*float64(i%6)/6 + 0.7123
				p := orbital.Vec3{X: math.Cos(node), Y: math.Sin(node)}
				q := orbital.Vec3{X: -math.Sin(node) * math.Cos(inc), Y: math.Cos(node) * math.Cos(inc), Z: math.Sin(inc)}
				c := spacecraft.NewFromLoadout("Relay-Tug")
				c.Primary = e
				c.State.R = p.Scale(r * math.Cos(ph)).Add(q.Scale(r * math.Sin(ph)))
				c.State.V = p.Scale(-v * math.Sin(ph)).Add(q.Scale(v * math.Cos(ph)))
				w.Crafts = append(w.Crafts, c)
			}
			w.EnsureCraftIDs()
			w.ActiveCraftIdx = 0
			w.Tick()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w.Tick()
			}
		})
	}
}

// BenchmarkTickCluster is World.Tick just after a batch release: n vessels in
// a row 3 m apart, all inside each other's ring (the prefilter cannot skip them).
func BenchmarkTickCluster(b *testing.B) {
	for _, n := range []int{12, 60} {
		b.Run(fmt.Sprintf("vessels=%d", n), func(b *testing.B) {
			w, err := NewWorld()
			if err != nil {
				b.Fatal(err)
			}
			sys := w.System()
			e := *sys.FindBody("earth")
			w.Crafts = nil
			r := e.RadiusMeters() + 550e3
			v := math.Sqrt(e.GravitationalParameter() / r)
			for i := 0; i < n; i++ {
				c := spacecraft.NewFromLoadout("Relay-Tug")
				c.Primary = e
				off := float64(i-n/2) * 3
				c.State.R = orbital.Vec3{X: r, Z: off}
				c.State.V = orbital.Vec3{Y: v, Z: off * 0.01}
				c.CurrentAttitudeDir = orbital.Vec3{Y: 1}
				w.Crafts = append(w.Crafts, c)
			}
			w.EnsureCraftIDs()
			w.ActiveCraftIdx = 0
			w.Tick()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w.Tick()
			}
		})
	}
}
