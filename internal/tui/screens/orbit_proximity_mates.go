// Package screens - the Proximity picture of a vessel laid out from its mate
// tree (ADR 0074). One-line reason for a new file: orbit_proximity.go is over
// 900 lines and this is one new feature slice (the placed rects).

package screens

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// jointMinGapDots is how many canvas dots the 0.6 m joint gap must cover
// before its green line is drawn. The line is one dot thick and wins its whole
// cell, so below this it costs more hull than the gap it marks. At the
// docked first view (2.66 px/m) the gap is 1.6 dots; one press of - is 1.28,
// where the line already shortens a hull by up to three dot rows.
const jointMinGapDots = 1.4

// jointShows reports whether the joint line is drawn at this canvas scale
// (pixels per metre): by the gap's size in dots, so it does not depend on the
// window size.
func jointShows(pxPerMetre float64) bool {
	return sim.DockSeamGapM*pxPerMetre >= jointMinGapDots
}

// placedRect is one hull rectangle of a laid-out vessel: its centre line
// starts at (offU, offL) in the vessel's (nose, side-a) plane and runs along
// the unit direction (dirU, dirL); tailM/headM are measured along it.
type placedRect struct {
	offU, offL, dirU, dirL float64
	tailM, headM, widthM   float64
	color                  lipgloss.Color
	joint                  bool // a dock seam's line: wins its cell
}

// proximityMatedRects draws every component where the mate layout puts it:
// each component's own rects (the plain stack of its stages, true metres)
// carried to the block's place, plus one thin joint line per seam.
func proximityMatedRects(c *spacecraft.Spacecraft) []placedRect {
	lay, ok := sim.DockLayout(c)
	if !ok {
		return nil
	}
	var out []placedRect
	for k, b := range lay {
		side := [2]float64{-b.Axis.L, b.Axis.U} // the block's own side-a: the axis a quarter about the normal
		for _, h := range proximityHullRects(c.DockedComponents[k].Stages, nil) {
			t0, t1 := h.tailM+sim.DockPortTipInsetM(), h.headM+sim.DockPortTipInsetM() // body coordinates from the bottom edge
			out = append(out, placedRect{
				offU: b.Bottom.U + side[0]*h.acrossM, offL: b.Bottom.L + side[1]*h.acrossM,
				dirU: b.Axis.U, dirL: b.Axis.L, tailM: t0, headM: t1, widthM: h.widthM, color: h.color,
			})
		}
	}
	for _, s := range sim.DockSeamPlaces(c, lay) {
		out = append(out, placedRect{offU: s.PointU, offL: s.PointL, dirU: s.FaceU, dirL: s.FaceL, widthM: s.WidthM, color: dockSeamColor(), joint: true})
	}
	return out
}

// drawProximityMated is drawProximityHull for a vessel with mates: the same
// anchor and hysteresis, the rects from the layout, and the side direction
// the sim's SideDir gives (the one the gate and the aim read), projected into
// the screen plane. Returns false, latch cleared, when there is nothing to draw
// or the hull is under the sprite switch.
func (v *OrbitView) drawProximityMated(shown *bool, c *spacecraft.Spacecraft, side orbital.Vec3, anchorWorld orbital.Vec3, frame orbital.LVLHFrame) bool {
	heightCells := proximitySpriteHeightCells(c.Stages, v.canvas.Scale())
	*shown = proximitySpriteVisible(*shown, heightCells)
	rects := proximityMatedRects(c)
	if !*shown || len(rects) == 0 {
		*shown = false
		return false
	}
	basis := widgets.Basis{X: frame.AlongTrack, Y: frame.RadialOut}
	sx, sy := stackDirScreen(c.CurrentAttitudeDir, basis)
	along := basis.X.Scale(sx).Add(basis.Y.Scale(sy))
	across := basis.X.Scale(side.Dot(basis.X)).Add(basis.Y.Scale(side.Dot(basis.Y))).Unit()
	drawJoints := jointShows(v.canvas.Scale())
	for _, r := range rects {
		if r.joint && !drawJoints {
			continue
		}
		origin := anchorWorld.Add(along.Scale(r.offU)).Add(across.Scale(r.offL))
		axis := along.Scale(r.dirU).Add(across.Scale(r.dirL))
		perp := along.Scale(-r.dirL).Add(across.Scale(r.dirU))
		v.fillHullRect(origin, axis, perp, r.tailM, r.headM, r.widthM, widgets.CellTag{Color: r.color, IsVessel: true, Joint: r.joint})
	}
	return true
}
