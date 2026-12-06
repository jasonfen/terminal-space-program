package sim

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// ADR 0055 decision 4 / "Settled here" 2: one trim pair is live at a time.
// Stepping onto PORT zeroes the surface pair; leaving PORT (by `;` or by
// reconcileNavMode dropping it) zeroes the port pair. Sabotage: both pairs
// live (no zeroing) fails every case.
func TestEnteringPortZeroesSurfacePairLeavingZeroesPortPair(t *testing.T) {
	w := portPairWorld(t)
	c := w.ActiveCraft()
	w.NavMode = NavTarget
	c.PitchTrim, c.HeadingTrim = 0.1, -0.2
	if got := w.CycleNavMode(); got != NavPort {
		t.Fatalf("Target -> %v, want PORT", got)
	}
	if c.PitchTrim != 0 || c.HeadingTrim != 0 {
		t.Errorf("entering PORT left the surface pair live: (%v, %v)", c.PitchTrim, c.HeadingTrim)
	}
	if c.PortPitchTrim != 0 || c.PortYawTrim != 0 {
		t.Errorf("entering PORT: port pair = (%v, %v), want 0", c.PortPitchTrim, c.PortYawTrim)
	}

	c.PortPitchTrim, c.PortYawTrim = 0.05, -0.03
	if got := w.CycleNavMode(); got != NavSurface {
		t.Fatalf("Port -> %v, want SURF", got)
	}
	if c.PortPitchTrim != 0 || c.PortYawTrim != 0 {
		t.Errorf("leaving PORT by ; left the port pair live: (%v, %v)", c.PortPitchTrim, c.PortYawTrim)
	}
}

// On the pad the surface pair is the launch heading G set: one ; cycle with
// a ported target passed through PORT and erased it, and an LM launched off
// the CSM's plane (a 292 m/s plane change). A landed vessel's nose doesn't
// steer, so stepping onto PORT there keeps the pair.
func TestEnteringPortOnThePadKeepsTheLaunchHeading(t *testing.T) {
	w := portPairWorld(t)
	c := w.ActiveCraft()
	c.Landed = true
	w.NavMode = NavTarget
	c.PitchTrim, c.HeadingTrim = 0.1, 190*math.Pi/180
	if got := w.CycleNavMode(); got != NavPort {
		t.Fatalf("Target -> %v, want PORT", got)
	}
	if c.PitchTrim != 0.1 || c.HeadingTrim != 190*math.Pi/180 {
		t.Errorf("entering PORT on the pad changed the surface pair to (%v, %v)", c.PitchTrim, c.HeadingTrim)
	}
}

func TestReconcileDroppingPortZeroesPortPair(t *testing.T) {
	w := portPairWorld(t)
	c := w.ActiveCraft()
	w.NavMode = NavPort
	c.PortPitchTrim, c.PortYawTrim = 0.05, -0.03
	// The target loses its port (not its identity): reconcileNavMode alone drops PORT.
	w.Crafts[1].Stages = []spacecraft.Stage{stageOf(t, "s-ivb-1")}
	w.Crafts[1].SyncFields()
	w.reconcileNavMode()
	if w.NavMode == NavPort {
		t.Fatal("PORT survived losing the target")
	}
	if c.PortPitchTrim != 0 || c.PortYawTrim != 0 {
		t.Errorf("PORT dropped but the port pair is (%v, %v)", c.PortPitchTrim, c.PortYawTrim)
	}
}

// A trim set in one hold's frame must not follow the player to another
// target while PORT stays up.
func TestPortPairDoesNotSurviveATargetChange(t *testing.T) {
	w := portPairWorld(t)
	c := w.ActiveCraft()
	w.NavMode = NavPort
	c.PortPitchTrim = 0.05
	w.SetTargetCraft(1) // same target: nothing changes
	if c.PortPitchTrim != 0.05 {
		t.Fatalf("re-selecting the same target zeroed the trim: %v", c.PortPitchTrim)
	}
	third := *w.Crafts[1] // a second ported vessel to retarget onto
	third.ID = 0
	w.Crafts = append(w.Crafts, &third)
	w.stampCraftID(&third)
	w.SetTargetCraft(2)
	if w.NavMode != NavPort {
		t.Fatalf("fixture: retargeting dropped PORT (%v), the test would pass for the wrong reason", w.NavMode)
	}
	if c.PortPitchTrim != 0 {
		t.Errorf("target changed but port pair = %v", c.PortPitchTrim)
	}
}

// ADR 0055 "Not verified": the magnet ignores the trim pair. A pull begun
// with a lean on the pair still lands the nose exactly on -axis; sabotage:
// let the slew chase the leaned hold during the pull (the old behaviour of
// any attitude command) and a residual lean stays on the nose.
func TestDockMagnetIgnoresPortTrimPair(t *testing.T) {
	p := newPortPair(t, "rcs-tug", "rcs-tug", 0.4, 0.05, 2)
	p.w.SetTargetCraft(1)
	p.w.NavMode = NavPort
	p.a.AttitudeMode = spacecraft.BurnPortIn
	p.a.PortPitchTrim = 1 * math.Pi / 180
	p.a.PortYawTrim = -1 * math.Pi / 180
	tickFor(p.w, 0.5)
	if p.w.dockMagnet == nil {
		t.Skip("gate did not hold with the lean on; fixture needs a smaller lean")
	}
	tickFor(p.w, 4.0)
	if p.w.dockMagnet == nil {
		t.Fatal("magnet let go: the trim pair pulled the pair out of the gate")
	}
	st, ok := p.w.ProximityState()
	if !ok {
		t.Fatal("no proximity state mid-pull")
	}
	if st.AlignDeg > 0.2 {
		t.Errorf("4.5 s into the pull the noses are %.3f deg apart; the pull should have closed it (the trim pair must not fight it)", st.AlignDeg)
	}
	tickFor(p.w, 1.0)
	if len(p.w.Crafts) != 1 {
		t.Errorf("slate = %d, want the dock to complete with the trim pair set", len(p.w.Crafts))
	}
}

// #689: a candidate the cycle skips must have no side effects. ORBIT with no
// ported target skips PORT and lands on SURF; the surface trims stay.
func TestCycleSkippingPortKeepsSurfaceTrims(t *testing.T) {
	w := portPairWorld(t)
	c := w.ActiveCraft()
	w.ClearTarget() // no craft target: TARGET and PORT both skipped
	w.NavMode = NavOrbit
	c.PitchTrim, c.HeadingTrim = 0.1, -0.2
	if got := w.CycleNavMode(); got != NavSurface {
		t.Fatalf("ORBIT without a ported target -> %v, want SURF", got)
	}
	if c.PitchTrim != 0.1 || c.HeadingTrim != -0.2 {
		t.Errorf("skipped PORT zeroed the surface trims: (%v, %v)", c.PitchTrim, c.HeadingTrim)
	}
}

// #689: ORBIT with a ported target walks through TARGET (its own pair, zero
// on first entry) and then reaches PORT (surface pair zeroed as designed).
func TestCycleReachingPortStillZeroesSurfacePair(t *testing.T) {
	w := portPairWorld(t)
	c := w.ActiveCraft()
	w.NavMode = NavOrbit
	c.PitchTrim, c.HeadingTrim = 0.1, -0.2
	if got := w.CycleNavMode(); got != NavTarget {
		t.Fatalf("ORBIT -> %v, want TARGET", got)
	}
	if c.PitchTrim != 0 || c.HeadingTrim != 0 {
		t.Errorf("TARGET entry carried ORBIT's trims: (%v, %v), want its own zero pair", c.PitchTrim, c.HeadingTrim)
	}
	c.PitchTrim, c.HeadingTrim = 0.1, -0.2 // a TGT lean, so PORT entry has a pair to zero
	if got := w.CycleNavMode(); got != NavPort {
		t.Fatalf("TARGET -> %v, want PORT", got)
	}
	if c.PitchTrim != 0 || c.HeadingTrim != 0 {
		t.Errorf("entering PORT left surface pair: (%v, %v)", c.PitchTrim, c.HeadingTrim)
	}
}

// Leaving PORT through a skipped TARGET-less cycle still zeroes the port pair.
func TestCycleLeavingPortWithSkipsZeroesPortPair(t *testing.T) {
	w := portPairWorld(t)
	c := w.ActiveCraft()
	w.NavMode = NavPort
	c.PortPitchTrim, c.PortYawTrim = 0.05, -0.03
	if got := w.CycleNavMode(); got != NavSurface {
		t.Fatalf("PORT -> %v, want SURF", got)
	}
	if c.PortPitchTrim != 0 || c.PortYawTrim != 0 {
		t.Errorf("port pair survived leaving PORT: (%v, %v)", c.PortPitchTrim, c.PortYawTrim)
	}
}
