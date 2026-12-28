package sim

// The center of mass (#1176): a vessel in free flight turns about it, while
// State.R keeps meaning the engine end of the stack and State.V is the center
// of mass's velocity. Nothing is stored: every call re-derives it from the
// stages' live masses and where the stack draws them.

import (
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// comPlane is the center of mass measured from State.R in the vessel's (U
// along the nose, L along side-a) plane. Zero when no hull is drawn.
//
// shortcut: each stage's whole mass sits at the middle of its drawn rows; real
// stages are engine-heavy when empty. Give stages a dry-mass station when the
// difference can be felt in flight.
func comPlane(c *spacecraft.Spacecraft) v2 {
	if c == nil {
		return v2{}
	}
	lay, _ := DockLayout(c)
	return comPlaneOf(c, lay)
}

// comPlaneOf is comPlane for a vessel already laid out (nil for a lone one).
func comPlaneOf(c *spacecraft.Spacecraft, lay []BlockPlace) v2 {
	if StackRows(c.Stages) == 0 {
		return v2{}
	}
	var sum v2
	mass := 0.0
	add := func(stages []spacecraft.Stage, bottom, axis v2) {
		for i, s := range stages {
			j := i // a core stands on the same base as its booster pair
			if i > 0 && boosterPair(stages, i-1) {
				j = i - 1
			}
			base := StackRows(stages[:j]) + seamGapRows(stages, j)
			m := s.DryMass + s.FuelMass + s.MonopropMass + s.CargoKg + s.HoldKg
			sum = sum.add(bottom.add(axis.scale((float64(base) + float64(s.LaunchSpriteRowsPx)/2) * DockStrideM)).scale(m))
			mass += m
		}
	}
	if lay != nil {
		at := 0
		for k, b := range lay {
			n := len(c.DockedComponents[k].Stages)
			add(c.Stages[at:at+n], b.Bottom, b.Axis)
			at += n
		}
	} else {
		add(c.Stages, v2{-dockPortTipInsetM, 0}, v2{1, 0})
	}
	if mass <= 0 {
		return v2{}
	}
	return sum.scale(1 / mass)
}

// bodyToWorld turns a (U, L) point of c's plane into world axes at c's current
// attitude. Zero while the attitude is uninitialised.
func bodyToWorld(c *spacecraft.Spacecraft, p v2) orbital.Vec3 {
	a := c.CurrentAttitudeDir.Unit()
	if a == (orbital.Vec3{}) {
		return a
	}
	return a.Scale(p.U).Add(SideDir(a, c.State.R, c.State.V).Scale(p.L))
}

// comRel is the vector from State.R to the center of mass.
func comRel(c *spacecraft.Spacecraft) orbital.Vec3 { return bodyToWorld(c, comPlane(c)) }

// OrbitState is c's state on its orbit: R at the center of mass, the point
// that follows the orbit. Everything that computes an orbit, a coast, a
// forecast or a planned burn starts here; a height above the ground reads
// State.R, the engine end. Safe anywhere, inside the tick included.
func OrbitState(c *spacecraft.Spacecraft) physics.StateVector {
	s := c.State
	if !c.Centred() && !c.Landed && !c.Crashed {
		s.R = s.R.Add(comRel(c))
	}
	return s
}

// engineState is OrbitState's counterpart: R at the engine end.
func engineState(c *spacecraft.Spacecraft) physics.StateVector {
	s := c.State
	if c.Centred() && !c.Landed && !c.Crashed {
		s.R = s.R.Sub(comRel(c))
	}
	return s
}

// comHeight is how far the center of mass stands above the engine end of a
// vessel upright on its engine: what a forecast adds to the ground.
func comHeight(c *spacecraft.Spacecraft) float64 {
	if c.CurrentAttitudeDir.Norm() == 0 {
		return 0
	}
	return comPlane(c).U
}
