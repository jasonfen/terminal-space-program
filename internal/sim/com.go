package sim

// Reading a vessel's center of mass from its stages (#1176). What State.R means
// and how it converts to the engine end is in spacecraft/com.go.

import (
	"math"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// comPlane is the center of mass measured from the engine end in the vessel's
// (U along the nose, L along side-a) plane, from the live masses. Zero when no
// hull is drawn.
//
// shortcut: each stage's whole mass sits at the middle of its drawn rows; real
// stages are engine-heavy when empty. Give stages a dry-mass station when the
// difference can be felt in flight.
func comPlane(c *spacecraft.Spacecraft) v2 {
	lay, _ := DockLayout(c)
	return comPlaneOf(c, lay)
}

// stageBaseRows is the row stage i's body stands on. A core stands on the same
// base as its booster pair.
func stageBaseRows(stages []spacecraft.Stage, i int) int {
	if i > 0 && boosterPair(stages, i-1) {
		i--
	}
	return StackRows(stages[:i]) + seamGapRows(stages, i)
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
			base := stageBaseRows(stages, i)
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

// comOffset is the offset State.R was placed with, zero on the ground. A vessel
// placed by hand reads its live one: State.R is taken as its center of mass.
func comOffset(c *spacecraft.Spacecraft) v2 {
	switch {
	case c.Landed || c.Crashed:
		return v2{}
	case c.Com.Set:
		return v2{c.Com.U, c.Com.L}
	}
	return comPlane(c)
}

// HullBase is the engine end measured from the vessel position, along the nose
// and along side-a: where a drawn hull starts.
func HullBase(c *spacecraft.Spacecraft) (u, l float64) {
	p := comOffset(c)
	return -p.U, -p.L
}

// Recenter re-reads the center of mass after the masses changed: State.R moves
// to it and the hull stays where it was. Running it again changes nothing. On
// the ground State.R is the surface point and the offset is zero.
func Recenter(c *spacecraft.Spacecraft) {
	if c.Landed || c.Crashed {
		c.Com = spacecraft.ComOffset{Set: true}
		return
	}
	p := comPlane(c)
	now := spacecraft.ComOffset{U: p.U, L: p.L, Set: true}
	if c.Com.Set && c.Com != now {
		c.SetEngineEnd(c.EngineEnd(), now)
	}
	c.Com = now
}

// PlaceEngineEnd puts the vessel's engine end at r, on the ground or in flight.
// Set the stages, the dock record and the nose first: the offset reads them.
func PlaceEngineEnd(c *spacecraft.Spacecraft, r orbital.Vec3) {
	p := v2{}
	if !c.Landed && !c.Crashed {
		p = comPlane(c)
	}
	c.SetEngineEnd(r, spacecraft.ComOffset{U: p.U, L: p.L, Set: true})
}

// comReach is how far the engine end can be below State.R, whatever the nose.
func comReach(c *spacecraft.Spacecraft) float64 {
	p := comOffset(c)
	return math.Hypot(p.U, p.L)
}

// groundRadius is how far from the primary's middle State.R stands when the
// engine end of a vessel upright on its engine touches the ground. The landing
// solvers fly State.R down to it: they assume the nose is up at the end.
func groundRadius(c *spacecraft.Spacecraft) float64 {
	return c.Primary.RadiusMeters() + comOffset(c).U
}
