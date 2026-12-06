package screens

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// Proximity View (ADR 0043) — the screen half. The canvas stops being a
// window on the world frame and becomes a window on the TARGET: the
// target sits at the centre, its orbital prograde runs screen-right and
// the primary lies screen-down (orbital.LVLHBasis owns that math), and
// the active vessel is drawn at its true relative position and scale.
//
// This is a ViewMode, not a screen. It reuses OrbitView's canvas,
// Framing-Event machinery, navball, chips and title bar, so every flight
// key and every readout behaves exactly as it does on the map — the
// picture changes, the cockpit does not.
//
// The core slice drew deliberately little: two glyphs, the V-bar / R-bar
// cross, and a readout chip. The drift path, range rings and dock gate
// followed as the cue slice; hull sprites at true relative scale are this
// slice. View seams (jump-key polish) are the one after.

// proximityHintStripText is the Proximity View's legend: the map's fixed
// strip, led by the arrow trims, which work here (ADR 0052 decision 2) but
// are the first thing a pilot reaching for the arrows to look around would
// not expect to steer the vessel.
const proximityHintStripText = "[←→↑↓] trim · [o] map · [F1] help · [t] target · [./,] warp"

// proximityFitMarginFrac is how much room past the current range the
// entry fit leaves. Canvas.FitTo frames a circle of the given radius at
// ~90% of the SHORTER pixel axis, and the terminal's shorter axis is the
// vertical one, so the multiplier here is what decides where the chaser
// lands in both directions: it sits at 0.45/margin of the half-height,
// and at the same pixel count horizontally.
//
// 2.25 was measured, not guessed. Fitting to the bare range (margin 1)
// puts the chaser at 90% of the half-height — against the edge for a
// radial offset — and 15 cells left of centre at 80 columns, which is
// underneath the pinned VESSEL chip, so on a textbook V-bar approach the
// player's own vessel was drawn where they could not see it. 2.25 lands
// it at ~40% of the half-height and ~8 cells from centre, clear of the
// chip at the minimum supported terminal, and leaves the room ahead of
// the chaser that the drift path and range rings need in the cue slice.
const proximityFitMarginFrac = 2.25

// proximityFitFloorM keeps the entry fit sane at contact range. Range
// goes to metres as a dock completes, and a scale derived from that would
// magnify sub-metre integrator jitter into a picture that shakes. 25 m is
// the hulls' floor (ADR 0055 B4): at 140x40 a 6 m tug is 4.0 cells tall, over
// the sprite switch, so both hulls draw on entry. The 50 m gate ring is
// clipped top and bottom at this fit, by design.
const proximityFitFloorM = 25.0

// proximityFitRadius resolves the Framing-Event fit for Proximity View:
// derived from the range at the moment of entry, never re-derived after.
// The Camera Contract (ADR 0021, unchanged by 0043) is what forbids the
// obvious-looking alternative of tracking range continuously — a camera
// that zooms itself as you close is a camera the player has stopped
// owning, and the picture would never hold still enough to read drift
// against.
func proximityFitRadius(st sim.ProximityState) float64 {
	if st.Surface { // ADR 0067 decision 8: the landing view's own fit
		return math.Max(st.RangeM*sim.LandingViewFitFrac, sim.LandingViewFitFloorM)
	}
	// Measured from the view centre (the target's port, #822): a chaser
	// behind a long stack's tail is farther from it than the anchor range.
	r := math.Max(st.RangeM, st.CraftWorld.Sub(proximityGateRingCentre(st)).Norm()) * proximityFitMarginFrac
	if r < proximityFitFloorM {
		r = proximityFitFloorM
	}
	return r
}

// renderProximity composes the close-range frame. Mirrors Render's shape:
// a Framing-Event block, the scene, then the shared overlay tail.
func (v *OrbitView) renderProximity(w *sim.World, totalCols, totalRows int) string {
	st, sceneOK := w.ProximityState()

	fullCols := v.canvas.Cols()
	rows := v.canvas.Rows()

	// Framing Event resolution (ADR 0021 A), Proximity's own context:
	// entering the view, changing system, or retargeting. Range closing is
	// pointedly NOT in this list — the fit is written once, on entry, and
	// then belongs to the player.
	slot := proximityZoomSlot(w)
	craftHere := w.CraftVisibleHere()
	arrivingFrom := v.lastViewMode
	contextChanged := v.lastSystemIdx != w.SystemIdx ||
		v.lastViewMode != sim.ViewProximity ||
		v.zoomSlot != slot ||
		v.lastCraftHere != craftHere
	if contextChanged || !v.fitted {
		if contextChanged && arrivingFrom != sim.ViewProximity {
			// Park the map's pan for the return leg (see mapPanOffset).
			v.mapPanOffset = v.panOffset
			v.mapPanSaved = true
		}
		v.lastSystemIdx = w.SystemIdx
		v.lastViewMode = sim.ViewProximity
		v.lastFocus = w.Focus
		v.lastCraftHere = craftHere
		v.zoomSlot = slot
		v.fitted = true
		if sceneOK {
			v.canvas.FitTo(proximityFitRadius(st))
			v.baseScale = v.canvas.Scale()
			v.clStepM = 0 // the scope re-ranges on entry (ADR 0055 A4)
			v.ovRanged = false
		}
		if contextChanged {
			v.userZoom = v.zoomMemoryFor(slot)
			v.panOffset = orbital.Vec3{}
			v.InspectClear()
		}
		v.burnFrozenCenter = nil
		v.proxOwnSpriteShown = false
		v.proxTargetSpriteShown = false
	}

	v.canvas.Clear()
	v.stopArcFresh = false
	// Inspect is a map affordance — it steps through what the map drew.
	// The proximity scene draws two glyphs the player already knows the
	// identity of, so the set stays empty and [j] is a no-op here rather
	// than a highlight with nothing to say.
	v.resetInspectables()

	if sceneOK {
		v.canvas.SetBasis(widgets.Basis{X: st.Frame.AlongTrack, Y: st.Frame.RadialOut})
		v.canvas.SetScale(v.baseScale * v.userZoom)
		// The target's port is the centre (#822), not a long stack's bottom.
		// Pan displaces the view exactly as it does on the map — the centre
		// keeps tracking, just offset.
		v.canvas.Center(proximityGateRingCentre(st).Add(v.panOffset))
		if st.Surface { // ground, not a vessel to fly beside (ADR 0067 decision 8)
			v.drawLandingScene(w, st)
		} else {
			v.drawProximityAxes(w, st)
			v.drawProximityRangeRings(w, st)
			if !st.Docked { // no gap to close: no gate ring, corridor or drift
				v.drawProximityDockGate(w, st)
				v.drawProximityCorridor(st)
				v.drawProximityDriftPath(w, st)
			}
			v.drawProximityVessels(w, st)
			v.drawProximityVelocityVector(st)
		}
	}
	// The no-target case draws nothing on the canvas on purpose: the
	// explanation and both ways out ride the PROXIMITY chip, which paints
	// an opaque block after everything else. A centred canvas label there
	// was measurably worse — the navball clipped it to "no vessel tar",
	// and a half-erased refusal reads as a bug rather than an answer.

	// The bottom-border label carries the axis legend as well as the view
	// name. The on-canvas ▴+R / +V▸ markers sit where the bars are, which
	// is where they read best — but corner chips and the navball can cover
	// any of them at 80×24, and an unlabelled frame is a frame whose
	// orientation the player has to guess. This row is the one place
	// nothing composites over.
	label := "view: Proximity"
	hintStrip := proximityHintStripText
	if sceneOK {
		who := st.TargetName
		if st.Docked {
			who = "docked with " + who
		}
		label += " — " + who + "   →+V prograde  ↓" + proximityPrimaryName(w)
		if st.Surface {
			label = "view: Landing — " + who + "   →track  ↑up"
			if c := w.ActiveCraft(); c != nil && c.AttitudeMode == spacecraft.BurnSite {
				hintStrip = landingSiteHintStripText
				if c.Landing.Owns() {
					hintStrip = landingAimHintStripText
				}
			}
		}
	}
	v.canvas.SetCellLabelColored(0, v.canvas.Rows()-1, label, v.theme.Primary.GetForeground())
	// The Proximity View shares the map's last canvas row for its own
	// label, so it carries the same Hint Strip (#425), right of whatever
	// this row's label ended up being (the fixed "view: Proximity" form,
	// or the longer sceneOK form with target name + axis legend).
	v.paintHintStrip(utf8.RuneCountInString(label), hintStrip)
	// #602: the scale bar, right-aligned on this row so the far target's
	// picture (identical at 2 km and 360 Mm) carries its own distance. A
	// long target name can fill the row: the bar then sits one row up at
	// the left, which nothing in this view composites over.
	if sceneOK {
		v.paintScaleBar(utf8.RuneCountInString(label)+hintStripGap+utf8.RuneCountInString(hintStrip), v.canvas.Rows()-2, 0)
	}

	canvasStr := v.canvas.String()

	// The shared overlay tail, identical to the map's: same navball, same
	// chips, same click routing. This is what "it's a view, not a screen"
	// means in code.
	v.navballControls = v.navballControls[:0]
	cCols, cRows := fullCols, rows
	if !v.declutter {
		canvasStr = v.composeNavballOverlay(w, canvasStr, cCols, cRows, true)
		canvasStr = v.composeCenterlineScope(w, canvasStr, cCols, cRows)
		canvasStr = v.composeOverheadInset(w, canvasStr, cCols, cRows)
	}
	navballReserved := v.navballReservedRows(w, cCols, cRows)
	canvasStr = v.composeChips(canvasStr, cCols, cRows, navballReserved, 1, 2, v.assembleChips(w))
	canvasStr = v.composeInspectChip(canvasStr, cCols, cRows)

	canvasPanel := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(v.theme.Primary.GetForeground()).
		Render(canvasStr)

	craftChip := ""
	if n := len(w.Crafts); n > 1 {
		craftChip = fmt.Sprintf(" · VESSEL %d/%d", w.ActiveCraftIdx+1, n)
	}
	title := v.renderTitleBar(w.System().Name+craftChip, w, totalCols)
	return title + "\n" + canvasPanel
}

// drawProximityAxes lays the V-bar / R-bar cross through the target and
// names its ends. Without it the frame is a claim the picture can't back
// up: two dots on a black field say nothing about which way is prograde.
// Drawn Scenery-class (dotted, faint) because it is backdrop — the
// vessels and, later, the drift path are the subject.
func (v *OrbitView) drawProximityAxes(w *sim.World, st sim.ProximityState) {
	scale := v.canvas.Scale()
	if scale <= 0 {
		return
	}
	// Reach past the canvas diagonal so the bars run edge to edge whatever
	// the pan offset is.
	reach := (float64(v.canvas.Cols()*2) + float64(v.canvas.Rows()*4)) / scale
	c := proximityGateRingCentre(st)
	v.canvas.PlotPolylineClass([]orbital.Vec3{
		c.Sub(st.Frame.AlongTrack.Scale(reach)),
		c.Add(st.Frame.AlongTrack.Scale(reach)),
	}, render.ColorDim, widgets.ClassScenery)
	v.canvas.PlotPolylineClass([]orbital.Vec3{
		c.Sub(st.Frame.RadialOut.Scale(reach)),
		c.Add(st.Frame.RadialOut.Scale(reach)),
	}, render.ColorDim, widgets.ClassScenery)

	// End labels, in the vocabulary a rendezvous pilot already has: +V is
	// ahead along the target's track, +R is up and away from the primary,
	// so the primary itself is named at the bottom of the R-bar.
	//
	// Placed HALFWAY between the target and each edge rather than at the
	// edges themselves: the corners belong to the chips, which composite
	// last and would simply erase an edge-anchored label. The bottom
	// border row carries a duplicate legend for the cases where even this
	// gets covered — see renderProximity.
	cols, rows := v.canvas.Cols(), v.canvas.Rows()
	tgtCol, tgtRow, _ := v.canvasCell(c)
	tgtCol = clampInt(tgtCol, 0, cols-1)
	tgtRow = clampInt(tgtRow, 0, rows-1)
	dim := v.theme.Dim.GetForeground()

	leftLabel, rightLabel := "◂−V", "+V▸"
	v.canvas.SetCellLabelColored(clampInt(tgtCol/2, 0, cols-1), tgtRow, leftLabel, dim)
	v.canvas.SetCellLabelColored(
		clampInt(tgtCol+(cols-tgtCol)/2, 0, cols-len([]rune(rightLabel))), tgtRow, rightLabel, dim)

	downLabel := "▾" + proximityPrimaryName(w)
	v.canvas.SetCellLabelColored(clampInt(tgtCol-1, 0, cols-3), clampInt(tgtRow/2, 0, rows-1), "▴+R", dim)
	v.canvas.SetCellLabelColored(
		clampInt(tgtCol-1, 0, cols-len([]rune(downLabel))),
		clampInt(tgtRow+(rows-tgtRow)/2, 0, rows-2), downLabel, dim)
}

// proximityPrimaryName is the body the R-bar points down at — the label
// that turns "screen-down" from a convention into a place.
func proximityPrimaryName(w *sim.World) string {
	if c := w.ActiveCraft(); c != nil {
		return c.Primary.EnglishName
	}
	return "primary"
}

// Cue slice (issue #348 §1, follow-up to the Proximity View core in PR
// #357): the drift path, range rings, dock gate, and v_rel vector stub.
// Hull sprites at true scale (also #348 §1) follow further down this file.

// proximityDriftHorizonFloorMps floors the relative speed
// proximityDriftHorizonFor divides by. A pair sitting almost exactly
// matched in velocity (the stable end-state of a good approach) would
// otherwise make "time to cross the framed radius" blow up toward +Inf;
// the floor just means that case takes the horizon ceiling instead of a
// division that has to be special-cased.
const proximityDriftHorizonFloorMps = 0.01

// proximityDriftHorizonFor picks how far ahead the no-burn drift path
// looks: enough time, at the CURRENT rel speed, to cross roughly the
// radius the Framing Event fitted — so a tight zoom (close range, small
// frame) gets a proportionally short forecast and a wide one gets a
// longer one, instead of a fixed window that either vanishes into a dot
// at wide zoom or rockets off-canvas at close range. Clamped to
// [ProximityDriftHorizonMin, ProximityDriftHorizonMax] (issue #348 §1's
// own words: "a few minutes to tens of minutes"). Stated here, not
// re-derived per call site, so the PR has exactly one place to point at
// for "why this horizon."
func proximityDriftHorizonFor(v *OrbitView, st sim.ProximityState) time.Duration {
	scale := v.canvas.Scale()
	if scale <= 0 {
		return sim.ProximityDriftHorizonMin
	}
	halfSpanPx := float64(v.canvas.Cols() * 2)
	if h := float64(v.canvas.Rows() * 4); h < halfSpanPx {
		halfSpanPx = h
	}
	halfSpanPx /= 2
	halfSpanM := halfSpanPx / scale

	speed := st.VRelMS
	if speed < proximityDriftHorizonFloorMps {
		speed = proximityDriftHorizonFloorMps
	}
	horizon := time.Duration(halfSpanM / speed * float64(time.Second))
	if horizon < sim.ProximityDriftHorizonMin {
		return sim.ProximityDriftHorizonMin
	}
	if horizon > sim.ProximityDriftHorizonMax {
		return sim.ProximityDriftHorizonMax
	}
	return horizon
}

// drawProximityDriftPath draws the no-burn forecast: where the active
// vessel drifts relative to the target over the next few minutes if
// nobody touches the throttle. ClassPlanned (dashed) — a plan, not a
// live orbit (ADR 0041 §2), the same vocabulary the ascent/descent arcs
// use for "what happens if flight continues exactly as it is now."
//
// sim.ProximityDriftPath hands back LVLH-LOCAL coordinates, each
// resolved in the TARGET's frame at that future instant (see its doc
// comment for why that matters). Re-anchoring every point at TODAY's
// target position using TODAY's frame axes is what turns "a series of
// co-rotating-frame offsets" into a single curve on the canvas Camera
// Contract holds fixed for this render — it's the same picture a pilot
// re-entering this view at each future instant would see, drawn as one
// continuous line from where they are now.
func (v *OrbitView) drawProximityDriftPath(w *sim.World, st sim.ProximityState) {
	horizon := proximityDriftHorizonFor(v, st)
	samples, ok := w.ProximityDriftPath(horizon)
	if !ok || len(samples) < 2 {
		return
	}
	pts := make([]orbital.Vec3, len(samples))
	for i, s := range samples {
		pts[i] = st.TargetWorld.
			Add(st.Frame.AlongTrack.Scale(s.Local.X)).
			Add(st.Frame.RadialOut.Scale(s.Local.Y)).
			Add(st.Frame.CrossTrack.Scale(s.Local.Z))
	}
	v.canvas.PlotPolylineClass(pts, render.ColorPredictedPath, widgets.ClassPlanned)
}

// proximityRingRadii are the log-spaced range rings issue #348 §1 asks
// for: 10 km, 1 km, 100 m — a coarse decade ladder a pilot can eyeball
// distance against without reading the range chip. The 50 m dock gate
// (sim.DockingDistM) is drawn separately by drawProximityDockGate: it
// isn't a fourth entry here because its colour is gated on rel speed too,
// not radius alone.
var proximityRingRadii = []float64{10_000, 1_000, 100}

// proximityRingSegments is how many straight edges approximate each
// ring. The braille canvas's own pixel grid (cols*2 × rows*4) is coarse
// enough at any terminal size this game actually supports that this many
// segments is indistinguishable from a true circle — unlike
// DrawEllipseClass's adaptive flattening, this never needs to scale with
// projected radius because a range ring is always a perfect circle in
// the LVLH plane, never foreshortened by a tilted orbit.
const proximityRingSegments = 96

// proximityRingMinPixels is the same floor drawSOIRing already uses
// (soiRingMinPixels, internal/tui/screens/orbit.go): below this a ring's
// outline degenerates into scattered noise rather than a readable
// circle, so it's skipped entirely rather than drawn wrong.
const proximityRingMinPixels = 4

// proximityRingPoints samples a closed circle of radiusM around center,
// in the plane spanned by e1/e2 (both unit length, mutually orthogonal)
// — the raw material PlotPolylineClass turns into a dotted or dashed
// ring via its own arc-length-stable dash machinery. Closed by repeating
// the first point.
func proximityRingPoints(center, e1, e2 orbital.Vec3, radiusM float64) []orbital.Vec3 {
	pts := make([]orbital.Vec3, 0, proximityRingSegments+1)
	for i := 0; i <= proximityRingSegments; i++ {
		theta := 2 * math.Pi * float64(i) / float64(proximityRingSegments)
		pts = append(pts, center.
			Add(e1.Scale(radiusM*math.Cos(theta))).
			Add(e2.Scale(radiusM*math.Sin(theta))))
	}
	return pts
}

// proximityRingVisible reports whether a ring of radiusM around
// the target's port (proximityGateRingCentre) would show at least a readable arc on the current
// canvas: O(1) on the projected radius against the viewport rectangle,
// so a ring far outside the current zoom never reaches the O(segments)
// polyline walk at all (the same budget-before-you-draw discipline
// drawSOIRing already uses for the SOI Ring).
//
// A ring is visible exactly when its CIRCUMFERENCE crosses the canvas
// rectangle — not merely when its bounding box overlaps it, which would
// wrongly call a ring "visible" when it has zoomed in so far past the
// canvas that the whole screen sits deep inside it and the drawn line
// never comes near a single pixel (the log rings are exactly the case
// this matters for: at close range the 10 km/1 km rings dwarf the framed
// view). The standard circle-vs-rectangle test: the circle crosses the
// rect iff the rect's NEAREST point to the centre is inside-or-on the
// circle and its FARTHEST point (always a corner) is outside-or-on it.
func (v *OrbitView) proximityRingVisible(st sim.ProximityState, radiusM float64) bool {
	return v.proximityRingVisibleAt(proximityGateRingCentre(st), radiusM)
}

// proximityRingVisibleAt is proximityRingVisible for a ring centred on
// center (the 50 m ring is centred on the target's port, not its base).
func (v *OrbitView) proximityRingVisibleAt(center orbital.Vec3, radiusM float64) bool {
	scale := v.canvas.Scale()
	if scale <= 0 {
		return false
	}
	pxR := radiusM * scale
	if pxR < proximityRingMinPixels {
		return false
	}
	cx, cy, _ := v.canvas.Project(center)
	fcx, fcy := float64(cx), float64(cy)
	pxW, pxH := float64(v.canvas.Cols()*2), float64(v.canvas.Rows()*4)

	nearX := math.Max(0, math.Min(fcx, pxW))
	nearY := math.Max(0, math.Min(fcy, pxH))
	if math.Hypot(nearX-fcx, nearY-fcy) > pxR {
		return false // the whole canvas lies outside the ring
	}
	farX := math.Max(fcx, pxW-fcx)
	farY := math.Max(fcy, pxH-fcy)
	if math.Hypot(farX, farY) < pxR {
		return false // the whole canvas lies inside the ring; the line never crosses it
	}
	return true
}

// drawProximityRangeRings draws the log-spaced range rings around the
// target, skipping any ring that doesn't clear proximityRingMinPixels or
// falls entirely outside the canvas at the current zoom. ClassScenery
// (dotted, faint) — backdrop distance cues, never the thing being flown.
// Each ring carries a narrow label at its +V-bar crossing so the faint
// ink still reads as a specific distance rather than an unlabeled
// decoration; on-canvas gated the same way the axis end labels are.
func (v *OrbitView) drawProximityRangeRings(w *sim.World, st sim.ProximityState) {
	dim := v.theme.Dim.GetForeground()
	for _, r := range proximityRingRadii {
		if !v.proximityRingVisible(st, r) {
			continue
		}
		pts := proximityRingPoints(proximityGateRingCentre(st), st.Frame.AlongTrack, st.Frame.RadialOut, r)
		v.canvas.PlotPolylineClass(pts, render.ColorDim, widgets.ClassScenery)
		labelPt := proximityGateRingCentre(st).Add(st.Frame.AlongTrack.Scale(r))
		if col, row, onCanvas := v.canvasCell(labelPt); onCanvas {
			v.canvas.SetCellLabelColored(col, row, readout.Distance(r), dim)
		}
	}
}

// drawProximityDockGate draws the 50 m ring (sim.DockingDistM). The ring is
// where the close picture starts, no longer "docked" (ADR 0053 decision 1);
// its COLOUR carries the capture state, in four states (proximityGateRingColor
// picks it):
//
//  1. dim: outside 50 m, or inside it and nothing to say.
//  2. render.ColorAlert (red, #421): inside 50 m with rel speed at or over
//     DockingVMS, the over-speed predicate the rel speed row's "(need < 0.10)"
//     reminder also keys on. Distinct from the latch below: over-speed is
//     something the PILOT can fix by braking; a latch is not.
//  3. amber (ColorWarning): the whole port gate holds but a same-World re-arm
//     latch (#343) is holding the pair apart (#372).
//  4. ColorTarget (green): exactly when sim.ProximityDockGateReady, the
//     predicate checkDocking starts the magnet on and the magnet keeps pulling
//     on, so the ring can never disagree with the dock (issue #348 §1, the
//     #421 rule). The gate is port range, rel speed and alignment, not the
//     50 m / 0.1 m/s pair that used to click. A pair with no port on either
//     side, or a ghost whose shape is unknown, never goes green.
func (v *OrbitView) drawProximityDockGate(w *sim.World, st sim.ProximityState) {
	const gateRadius = sim.DockingDistM
	centre := proximityGateRingCentre(st)
	if !v.proximityRingVisibleAt(centre, gateRadius) {
		return
	}
	pts := proximityRingPoints(centre, st.Frame.AlongTrack, st.Frame.RadialOut, gateRadius)
	v.canvas.PlotPolylineClass(pts, proximityGateRingColor(w, st), widgets.ClassScenery)
}

// proximityGateRingCentre is where the 50 m ring is drawn: on the target's
// docking port when it has one (the thing the approach is flown to), else on
// the middle of its hull, else on its anchor. It used to sit on the target's
// BASE, which for a 55 m stack is a circle around the engine bell with the
// port outside it (review finding 4); the zone itself is hull to hull
// (sim.HullDistanceM).
func proximityGateRingCentre(st sim.ProximityState) orbital.Vec3 {
	if st.Docked {
		// The newest seam as the own sprite draws it (the same screen-plane
		// projection the port marks use), not the raw 3-D axis.
		basis := widgets.Basis{X: st.Frame.AlongTrack, Y: st.Frame.RadialOut}
		c := proximityPortWorld(st.CraftWorld, st.Own.Axis, basis, st.SeamOffsetM)
		if st.SeamSideM != 0 { // a side seam: the same projection of the hull's side
			sx, sy := st.Own.Side.Dot(basis.X), st.Own.Side.Dot(basis.Y)
			if m := math.Hypot(sx, sy); m > 1e-9 {
				c = c.Add(basis.X.Scale(sx / m * st.SeamSideM)).Add(basis.Y.Scale(sy / m * st.SeamSideM))
			}
		}
		return c
	}
	g := st.Target
	switch {
	case g.Known && g.HasPort():
		return g.PortPoint(st.TargetWorld, st.TargetPort)
	case g.Known && g.NoseM > 0:
		return st.TargetWorld.Add(g.Axis.Scale(g.NoseM/2 - sim.DockStrideM/2))
	}
	return st.TargetWorld
}

// proximityGateRingColor is the ring's colour for a scene. Pure, so a test
// can read the state itself rather than infer it from canvas cells.
func proximityGateRingColor(w *sim.World, st sim.ProximityState) lipgloss.Color {
	switch {
	case w.ProximityDockGateReady(st):
		return render.ColorTarget
	case sim.PortGateTermsHold(st):
		// The whole gate holds yet it is not ready: held off by the #343
		// re-arm latch (the only way ProximityDockGateReady can say false
		// here; see its own doc comment).
		return render.ColorWarning
	case proximityOverSpeed(st):
		// Inside 50 m, but rel speed alone already meets or exceeds
		// DockingVMS: the gate's speed term is failing (#421).
		return render.ColorAlert
	}
	return render.ColorDim
}

// proximityVelocityStubPx is the v_rel vector stub's length in canvas
// sub-pixels — the same order of magnitude as the ascent view's
// nose/prograde stubs (ascentMarkerStubPx), long enough to read a
// direction at a glance without swamping the vessel glyph it's anchored
// to.
const proximityVelocityStubPx = 8.0

// proximityVelocityVectorEndpoint computes the world point the v_rel stub
// reaches from st.CraftWorld: the active vessel's velocity relative to
// the target (st.RelVel, world axes), unit-scaled to
// proximityVelocityStubPx worth of canvas pixels at the given
// pixels-per-metre scale. Split out from drawProximityVelocityVector as
// a pure function so the DIRECTION math — the part issue #348 §1's third
// cue is actually about — can be checked by a test without inspecting
// canvas pixels. ok is false for the two cases nothing sensible can be
// drawn: no relative motion (RelVel = 0, nothing to point at) or a
// non-positive scale.
func proximityVelocityVectorEndpoint(st sim.ProximityState, scale float64) (orbital.Vec3, bool) {
	n := st.RelVel.Norm()
	if n == 0 || scale <= 0 {
		return orbital.Vec3{}, false
	}
	dir := st.RelVel.Scale(1 / n)
	step := proximityVelocityStubPx / scale
	return st.CraftWorld.Add(dir.Scale(step)), true
}

// drawProximityVelocityVector draws a short stub from the active vessel
// in the direction of v_rel — issue #348 §1's third cue.
// render.ColorNavballMarkerPrograde: this is a "which way am I moving"
// marker, the same semantic role that colour already carries on the
// navball and the ascent attitude stubs (ADR 0041: colour is semantic,
// never identity, so it is NOT the active vessel's own marker colour
// here).
//
// A direction stub rather than a magnitude-scaled arrow: the range chip
// already gives the number, and at docking-relevant speeds (cm/s to a
// few m/s) a to-scale vector would be sub-pixel most of the time anyway.
func (v *OrbitView) drawProximityVelocityVector(st sim.ProximityState) {
	end, ok := proximityVelocityVectorEndpoint(st, v.canvas.Scale())
	if !ok {
		return
	}
	v.canvas.PlotDenseLineColored(st.CraftWorld, end, render.ColorNavballMarkerPrograde, 1)
}

// Hull-sprite slice (issue #348 §1, follow-up to the cue slice above):
// inside a few hundred meters both craft render as their real
// composed-from-stages silhouettes — the Launch-Sprite machinery
// launch.go / launch_sprite.go already own — at true relative scale and
// position; a glyph the rest of the time. View seams are the slice
// after this one.

// proximitySpriteEnterCells / proximitySpriteExitCells are the
// glyph→hull-sprite transition's hysteresis band, stated in terminal
// CELLS rather than metres — the metres a given cell count corresponds
// to fall out of the current zoom (ADR 0043 §1: "true relative scale
// and position"), not a fixed distance the picture has to chase. Below
// proximitySpriteExitCells tall the composed silhouette has collapsed
// to a smear a cell or two high — the same illegible-past-this-point
// failure vesselSpriteBelowCellFloor guards on the launch screen, just
// with headroom instead of a bare single-cell floor, so the switch
// happens while there's still a recognisable shape to switch to.
//
// EnterCells > ExitCells opens the same arm-high/release-low band
// proximityHintRangeM/proximityHintReleaseM already use for the CLOSE
// RANGE chip: growing UP through 3 cells tall switches a glyph to its
// sprite; shrinking back down, the sprite holds until it drops below 2.
// Without the gap, a vessel sitting (or drifting slowly) right at the
// switch point would repaint every frame.
const (
	proximitySpriteEnterCells = 3.0
	proximitySpriteExitCells  = 2.0
)

// proximitySpriteVisible applies the hysteresis band above to one
// vessel's measured sprite height. shown is that vessel's OWN latch
// from the previous frame — OrbitView.proxOwnSpriteShown /
// proxTargetSpriteShown are kept as two separate bools rather than one
// shared flag precisely so a small ghost/craft and a large stack at
// different ranges can cross the band independently.
func proximitySpriteVisible(shown bool, heightCells float64) bool {
	if shown {
		return heightCells >= proximitySpriteExitCells
	}
	return heightCells >= proximitySpriteEnterCells
}

// proximitySpriteHeightCells is the composed launch sprite's on-screen
// height in terminal CELLS at the Proximity canvas's current scale
// (pixels-per-metre): the same real-world stride (vesselSubPixelM) and
// row count (composedStackRows, launch_sprite.go) the launch screen's
// own cell floor already uses, converted against canvasCellPxH instead
// of launch's bare single-cell test (vesselSpriteBelowCellFloor). 0 for
// a stack with no composed rows (no LaunchSprite-catalogued stage) or a
// non-positive scale — both read as "no sprite, use the glyph."
func proximitySpriteHeightCells(stages []spacecraft.Stage, scale float64) float64 {
	rows := composedStackRows(stages)
	if rows <= 0 || scale <= 0 {
		return 0
	}
	heightPx := float64(rows) * vesselSubPixelM * scale
	return heightPx / canvasCellPxH
}

// proximityTargetHullInputs resolves what the TARGET side of the
// hull-sprite draw has to work with. A local vessel target carries its
// own Stages + CurrentAttitudeDir, exactly like any other craft the
// launch screen already composes (drawSOICraft's own precedent — a
// sibling vessel in view gets its own sprite, not a shared one). A
// multiplayer ghost carries neither: Ghost (ghost.go) is a name, a
// glyph and a Kepler-propagated state — nothing about how the vessel is
// built — so it falls back to the diamond-glyph path below rather than
// invent a class-default silhouette this slice has no data to justify
// (see the PR body for the explicit call).
func proximityTargetHullInputs(w *sim.World) ([]spacecraft.Stage, orbital.Vec3) {
	c, _, ok := w.ResolveTargetCraft()
	if !ok || c == nil {
		return nil, orbital.Vec3{}
	}
	return c.Stages, c.CurrentAttitudeDir
}

// stageHullWidthM is one stage's hull width in metres: its part's published
// diameter (ADR 0061), else the launch view's floored sprite px at one sprite
// row of metres, so the fallback matches sim.StackWidthM exactly.
func stageHullWidthM(s spacecraft.Stage) float64 {
	if s.DiameterM > 0 {
		return s.DiameterM
	}
	return float64(stageSpriteWidthPx(s)) * vesselSubPixelM
}

// hullRect is one filled rectangle of a Proximity hull in metres: tailM..headM
// along the stack axis (from the vessel position), widthM wide, its centre
// acrossM off the axis (booster columns only).
type hullRect struct {
	tailM, headM, widthM, acrossM float64
	color                         lipgloss.Color
	joint                         bool // the dock seam's line
}

// proximityHullRects lays a stack out at true metres from launchStackLayout:
// the same rects, rows and docked flips the launch view composes, with each
// stage at its hull width instead of the sprite lattice. Tapers and
// separators take the lower stage's width; a booster column sits against the
// core with one sprite column (vesselSubPixelM) of gap.
func proximityHullRects(stages []spacecraft.Stage, seams []int) []hullRect {
	var out []hullRect
	for _, r := range flipDockedBlocks(launchStackLayout(stages), seams) {
		tail := r.tailRows()*vesselSubPixelM - sim.DockPortTipInsetM()
		h := hullRect{tailM: tail, headM: tail + float64(r.rows)*vesselSubPixelM, widthM: stageHullWidthM(stages[r.stage]), color: r.color}
		if r.kind == rectSeam { // the joint: a zero-length line, one dot thick at any zoom
			h.tailM = r.seamLineRow() * vesselSubPixelM // a dot row, so no half-row edge inset
			h.headM = h.tailM
			h.joint = true
		}
		if r.kind == rectSide {
			if st := stages[r.stage]; st.DiameterM <= 0 {
				h.widthM = float64(boosterColumnWidthPx(st)) * vesselSubPixelM // the px rule, no 4-px floor
			}
			sign := 1.0
			if r.xOffset < 0 {
				sign = -1
			}
			h.acrossM = sign * (stageHullWidthM(stages[r.stage+1])/2 + h.widthM/2 + vesselSubPixelM)
		}
		out = append(out, h)
	}
	return out
}

// drawProximityHull attempts the composed-from-stages silhouette at
// anchorWorld, in the target-centred LVLH basis (screen-right =
// AlongTrack, screen-down = −RadialOut) that renderProximity already
// pinned as the canvas basis for this frame.
//
// True relative scale: ComposeLaunchSprite's per-dot stride is the
// FIXED real-world vesselSubPixelM (launch_sprite.go's own precedent —
// "the composed geometry is real metres, and it is the canvas's zoom
// that turns those metres into screen pixels"). Proximity's canvas
// already carries the LVLH pixels-per-metre scale the Framing Event
// fitted (renderProximity / proximityFitRadius), so reusing the launch
// composers here needs no scale translation of its own: a true 10 m
// vessel composes to true 10 m of canvas real-estate, whatever that
// happens to project to at the current zoom.
//
// Orientation: attitudeDir is projected into the screen plane exactly
// as the launch screen's gravity-turn lean already does
// (stackDirScreen, inside the Compose* functions) — a genuine
// continuous lean within the LVLH plane, not a snap to a fixed pose.
// What it can NOT do is rotate out of that plane: any attitude
// component along the frame's CrossTrack axis (toward/away from the
// camera) has no representation in a flat sprite, so a hull banking on
// that axis renders at its in-plane projection — the nearest pose the
// machinery supports, the same limitation the launch screen already
// lives with. Full 3-D rotation is deferred, not built here (ADR 0043
// §2: port-alignment gameplay, the feature that would actually need
// it, is visibility-only for now).
//
// shown is the caller's per-vessel hysteresis latch (proximitySpriteVisible);
// this updates it in place. Returns false — *shown left cleared —
// whenever there's nothing to compose or it doesn't clear the
// hysteresis band, so the caller's existing glyph fallback runs
// unchanged.
func (v *OrbitView) drawProximityHull(shown *bool, stages []spacecraft.Stage, attitudeDir orbital.Vec3, anchorWorld orbital.Vec3, frame orbital.LVLHFrame, seams ...int) bool {
	heightCells := proximitySpriteHeightCells(stages, v.canvas.Scale())
	*shown = proximitySpriteVisible(*shown, heightCells)
	if !*shown {
		return false
	}
	rects := proximityHullRects(stages, seams)
	if len(rects) == 0 {
		// Defensive: composedStackRows and launchStackLayout agree on what
		// counts as "no sprite", so heightCells should already have been 0
		// and *shown false above; this only guards a future drift.
		*shown = false
		return false
	}
	basis := widgets.Basis{X: frame.AlongTrack, Y: frame.RadialOut}
	sx, sy := stackDirScreen(attitudeDir, basis)
	along := basis.X.Scale(sx).Add(basis.Y.Scale(sy))
	across := basis.X.Scale(-sy).Add(basis.Y.Scale(sx))
	// Tagged IsVessel (not plain PlotColored): Proximity's click routing
	// resolves a vessel hit through HitAt/IsVessel (app.go), so the hull is
	// clickable across its whole silhouette. No bell, legs, flame or canopy:
	// the bell and legs were sized off the 4-px lattice throat and left the
	// view with it (ADR 0061 decision 3).
	drawJoints := jointShows(v.canvas.Scale())
	for _, r := range rects {
		if r.joint && !drawJoints {
			continue
		}
		v.fillHullRect(anchorWorld.Add(across.Scale(r.acrossM)), along, across, r.tailM, r.headM, r.widthM,
			widgets.CellTag{Color: r.color, IsVessel: true, Joint: r.joint})
	}
	return true
}

// drawProximityVessels stamps the two vessels: the target dead centre
// and the active vessel wherever the relative state puts it. Each side
// tries the true-scale hull sprite first (drawProximityHull) and falls
// back to the pre-existing disk-and-glyph marker exactly as before
// whenever there's no composable stack or the silhouette hasn't cleared
// the hysteresis band yet — "glyphs beyond" the ADR's own words for the
// far side of this same rule.
func (v *OrbitView) drawProximityVessels(w *sim.World, st sim.ProximityState) {
	// The port line goes down first so both hulls, drawn after, win any
	// pixel they share with it (ADR 0053 decision 6).
	v.drawProximityPortLine(w, st)

	if st.Docked {
		// Both hulls are the own composite sprite: no target hull to draw.
	} else if g, _, isGhost := w.ResolveTargetGhost(); isGhost {
		// A friend's vessel: one rectangle of the reported nose_m x width_m
		// (ADR 0053 decision 9), or the diamond when the report carries no
		// shape.
		drew := false
		if proximityHullBoxed(st) {
			drew = v.drawProximityHullBox(&v.proxTargetSpriteShown, ghostHullHeightCells(g, v.canvas.Scale()), st.TargetWorld, g.Attitude, st.Frame, st.Target, render.ColorDim)
		} else {
			drew = v.drawProximityGhostHull(&v.proxTargetSpriteShown, g, st.TargetWorld, st.Frame)
		}
		if drew {
			if st.Target.HasPort() {
				v.drawProximityPortMarks(st.TargetWorld, st.Target, g.Attitude, st.Frame, st.TargetPort, render.ColorTarget)
			}
		} else {
			v.canvas.FillColoredDiskTagged(st.TargetWorld, 1,
				widgets.CellTag{Color: render.ColorTarget, IsVessel: true})
			v.canvas.SetCellOverlayColored(st.TargetWorld, '◆', render.ColorTarget)
		}
	} else {
		targetStages, targetAttitude := proximityTargetHullInputs(w)
		var targetSeams []int
		if tc, _, ok := w.ResolveTargetCraft(); ok {
			targetSeams = sim.DockSeams(tc)
		}
		drew := false
		if proximityHullBoxed(st) {
			drew = v.drawProximityHullBox(&v.proxTargetSpriteShown, proximitySpriteHeightCells(targetStages, v.canvas.Scale()), st.TargetWorld, targetAttitude, st.Frame, st.Target, render.ColorTarget)
		} else if tc, _, ok := w.ResolveTargetCraft(); ok && sim.HasMates(tc) {
			drew = v.drawProximityMated(&v.proxTargetSpriteShown, tc, st.Target.Side, st.TargetWorld, st.Frame)
		} else {
			drew = v.drawProximityHull(&v.proxTargetSpriteShown, targetStages, targetAttitude, st.TargetWorld, st.Frame, targetSeams...)
		}
		if !drew {
			v.canvas.FillColoredDiskTagged(st.TargetWorld, 1,
				widgets.CellTag{Color: render.ColorTarget, IsVessel: true})
			v.canvas.SetCellOverlayColored(st.TargetWorld, '◆', render.ColorTarget)
		} else if st.Target.HasPort() {
			v.drawProximityPortMarks(st.TargetWorld, st.Target, targetAttitude, st.Frame, st.TargetPort, render.ColorTarget)
		}
	}

	v.drawProximityOwnVessel(w, st)
}

// drawProximityOwnVessel draws the active vessel at its true relative position:
// the hull sprite once it is big enough, else its glyph; or the off-frame note.
// Shared by the docking scene and the landing view.
func (v *OrbitView) drawProximityOwnVessel(w *sim.World, st sim.ProximityState) {
	activeColor := render.ColorCraftMarker
	glyph := '▲'
	active := w.ActiveCraft()
	if active != nil {
		if active.Color != "" {
			activeColor = lipgloss.Color(active.Color)
		}
		if g := []rune(active.Glyph); len(g) > 0 {
			glyph = g[0]
		}
	}
	_, _, onCanvas := v.canvasCell(st.CraftWorld)
	if onCanvas || (active != nil && v.hullReachesFrame(st.CraftWorld, active.Stages)) {
		var ownStages []spacecraft.Stage
		var ownAttitude orbital.Vec3
		if active != nil {
			ownStages = active.Stages
			ownAttitude = active.CurrentAttitudeDir
		}
		drawn := false
		if sim.HasMates(active) {
			drawn = v.drawProximityMated(&v.proxOwnSpriteShown, active, st.Own.Side, st.CraftWorld, st.Frame)
		} else {
			drawn = v.drawProximityHull(&v.proxOwnSpriteShown, ownStages, ownAttitude, st.CraftWorld, st.Frame, sim.DockSeams(active)...)
		}
		if drawn {
			if st.Own.HasPort() {
				v.drawProximityPortMarks(st.CraftWorld, st.Own, ownAttitude, st.Frame, st.OwnPort, activeColor)
			}
			return
		}
		if onCanvas {
			v.canvas.FillColoredDiskTagged(st.CraftWorld, 1,
				widgets.CellTag{Color: activeColor, IsVessel: true})
			v.canvas.SetCellOverlayColored(st.CraftWorld, glyph, activeColor)
			return
		}
	}
	// Zoomed past your own vessel. The entry fit can't produce this, but a
	// manual zoom-in can, and an empty frame with a live readout is the
	// kind of silent nothing that reads as broken — so say what happened
	// and which key undoes it.
	// Bottom left, above the view label: the top left sits under the box.
	v.canvas.SetCellLabelColored(1, v.canvas.Rows()-3, "your vessel is off frame — [-] zooms out",
		v.theme.Warning.GetForeground())
}

// hullReachesFrame reports whether a stack anchored (at its bottom) off frame
// could still reach into it: zoomed in on the port, a long stack's bottom
// leaves the frame while the rest of it fills the view. Its reach is every
// stage end to end plus every width, an upper bound for any docked layout.
func (v *OrbitView) hullReachesFrame(anchor orbital.Vec3, stages []spacecraft.Stage) bool {
	scale := v.canvas.Scale()
	if scale <= 0 {
		return false
	}
	reach := float64(composedStackRows(stages)) * vesselSubPixelM
	for _, s := range stages {
		reach += stageHullWidthM(s)
	}
	halfDiag := math.Hypot(float64(v.canvas.Cols()*2), float64(v.canvas.Rows()*4)) / 2 / scale
	return anchor.Sub(v.canvas.CenterWorld()).Norm() <= halfDiag+reach
}

// canvasCell projects a world point to its terminal CELL (not pixel)
// coordinate on the canvas, plus whether it landed on-canvas at all.
func (v *OrbitView) canvasCell(p orbital.Vec3) (col, row int, onCanvas bool) {
	px, py, ok := v.canvas.Project(p)
	return px / 2, py / 4, ok
}

func clampInt(x, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

// proximityOverSpeed reports whether the pair sits inside the distance
// gate (sim.DockingDistM) with rel speed at or over the velocity gate
// (sim.DockingVMS) — the EXACT predicate checkDocking's auto-fuse
// refuses on (see its dv.Norm() > DockingVMS check), not a narrower
// proxy. issue #421 (revised): an earlier version of this keyed off the
// CLOSING RATE (the radial component of v_rel) instead, which meant a
// pair sliding past laterally: closing 0.05 m/s but rel speed 0.50 m/s,
// sat inside the distance gate, never docked, and got no ring colour and
// no readout suffix at all: the exact silent failure #421 exists to fix,
// just missed on the lateral axis. Matching checkDocking's own
// (RangeM, VRelMS) predicate exactly means the ring and the readout can
// never disagree with the game's actual refusal, for any approach
// geometry.
func proximityOverSpeed(st sim.ProximityState) bool {
	return st.HullGapM < sim.DockingDistM && st.VRelMS >= sim.DockingVMS
}

// proximityOverSpeedSuffix returns the "(need < 0.10)" reminder for the
// rel speed: row exactly when proximityOverSpeed holds, empty otherwise,
// so the plain number stands alone the rest of the time. Reads
// sim.DockingVMS live rather than hard-coding it, so the readout can
// never drift from the gate checkDocking actually enforces.
//
// Deliberately NOT also applied to the closing: row: rel speed is the
// number literally being compared against DockingVMS, but closing can
// read well under 0.10 while docking still fails (the lateral-pass
// case above) — tagging closing: with the same reminder there would
// misname the reason the gate is holding.
func proximityOverSpeedSuffix(st sim.ProximityState) string {
	if !proximityOverSpeed(st) {
		return ""
	}
	return fmt.Sprintf("  (need < %.2f)", sim.DockingVMS)
}

// buildProximityChip is the readout block: the three numbers a pilot
// flies the last kilometres on. Only ever built inside Proximity View —
// on the map the TARGET chip already carries them, and two chips saying
// the same thing is exactly the clutter ADR 0010 split the HUD to avoid.
// Always-on (empty Settings id) because it is the view's own instrument
// panel; F2 declutter still clears it like any chip.
func (v *OrbitView) buildProximityChip(w *sim.World) []string {
	if w.ViewMode != sim.ViewProximity {
		return nil
	}
	st, ok := w.ProximityState()
	if !ok {
		// The in-view refusal lives here rather than on the canvas: a chip
		// paints an opaque block after everything else, so the explanation
		// can't be half-erased by the navball or a neighbouring chip.
		return []string{
			v.theme.Primary.Render("PROXIMITY"),
			"  " + w.ProximityRefusal(),
			"  [t] target a vessel · [o] back to the map",
		}
	}
	if st.Surface {
		return v.landingChipRows(w, st)
	}
	if st.Docked {
		return append(append([]string{
			v.proximityChipHeader(st),
			chipRow("range:", "docked"),
		}, v.dockedPortRows(w)...), []string{
			proximityHoldRow(w),
			proximityTrimRow(w),
			v.proximityEngineRow(w),
			v.proximityRCSRow(w),
			proximityMonopropRow(w),
		}...)
	}
	// Three rows, not four: the target's name rides the header rather than
	// a row of its own, because every row this chip spends is a row
	// admitChipsByBudget takes off the chip below it at 80×24.
	//
	// #421: rel speed: carries the gate itself ("0.50 m/s (need < 0.10)")
	// exactly when the pair is inside the distance gate but over the
	// velocity gate — the failure a textbook (or a lateral-pass) approach
	// can hit with no other on-screen explanation.
	rows := []string{
		v.proximityChipHeader(st),
		chipRow("range:", readout.HullGap(st.HullGapM)),
		v.proximityPortRow(st, proximityCapturing(w)),
	}
	if st.HasPort && st.ReArmLatched {
		// #794: standing for as long as the latch holds, so it never reads as
		// a dock that failed for no reason. Its own line: the port: value is
		// 26 cells and the number still has to show.
		rows = append(rows, proximityLatchedRow())
	}
	if st.HasPort {
		rows = append(rows, proximityAlignRow(st))
		if proximityInsideRing(st) {
			rows = append(rows, proximityOffAxisRow(st))
		}
	}
	return append(rows,
		chipRow(readout.LabelRelSpeed, readout.Speed(st.VRelMS)+proximityOverSpeedSuffix(st)),
		chipRow("closing:", readout.SignedSpeed(st.ClosingMS)),
		proximityHoldRow(w),
		proximityTrimRow(w),
		v.proximityEngineRow(w),
		v.proximityRCSRow(w),
		proximityMonopropRow(w),
	)
}

// proximityEngineRow is the main engine's throttle state (the ENGINE box's
// own label: idle, ● FIRING with its clock, ✕ DRY) and the Δv it has left
// (Jason, 2026-10-07: "add engine readouts too"; Proximity has no ENGINE or
// PROPELLANT box).
func (v *OrbitView) proximityEngineRow(w *sim.World) string {
	c := w.ActiveCraft()
	if c == nil {
		return chipRow("throttle:", "—")
	}
	label, throttle := engineThrottleTarget(c) // the keys act on the target here too (ADR 0052)
	return chipRow(label, v.engineThrottleLabelAt(w, c, throttle)+"  Δv "+deltaVReadout(c))
}

// proximityRCSRow says whether RCS is engaged and the Δv each translation
// key press fires (Jason's playtest 2026-10-07: Proximity had no readout of
// either; RCS on/off showed only as the navball button's colour, and the
// pulse step `p` cycles was shown nowhere). `r` toggles it, `p` steps it.
func (v *OrbitView) proximityRCSRow(w *sim.World) string {
	c := w.ActiveCraft()
	if c == nil {
		return chipRow("rcs:", "—")
	}
	step := strconv.FormatFloat(c.RCSPulseDV(), 'f', -1, 64) + " m/s"
	if !w.RCSActive() {
		return chipRow("rcs:", "off  "+v.theme.Dim.Render("[r] on, pulse "+step))
	}
	return chipRow("rcs:", v.theme.Warning.Render("on")+"  pulse "+step)
}

// proximityMonopropRow is the monoprop left and the RCS Δv it buys, the
// PROPELLANT box's row for a view that has no PROPELLANT box.
func proximityMonopropRow(w *sim.World) string {
	c := w.ActiveCraft()
	if c == nil || c.MonopropCapacity <= 0 {
		return chipRow("monoprop:", "—")
	}
	return chipRow("monoprop:", readout.Mass(c.Monoprop)+"  "+readout.DeltaV(c.RCSDeltaV()))
}

// proximityTrimRow is the pitch trim and heading the plain arrows move
// (ADR 0052 decision 2: the trims work in every flight view). Proximity has
// no GUIDANCE box, and without this row an arrow press here steered the
// vessel with nothing on the screen to show it (wave B review MEDIUM 3).
func proximityTrimRow(w *sim.World) string {
	c := w.ActiveCraft()
	if c == nil {
		return chipRow("trim:", "—")
	}
	if w.NavMode == sim.NavPort {
		return chipRow("trim:", portTrimText(c.PortPitchTrim, c.PortYawTrim))
	}
	pitchDeg := w.TrimNoseDownDeg(c)
	headingDeg := (spacecraft.HeadingTrimDueEastRad + c.HeadingTrim) * 180 / math.Pi
	return chipRow("trim:", readout.TrimAngle(pitchDeg)+"  hdg: "+readout.Heading(headingDeg))
}

// portTrimText is the PORT case of the trim: row (ADR 0055 decision 4): the
// lean across the port face as `1° up  2° left (port)`, only the axes that
// are set, to the quarter degree the alt step moves it. The pair is read
// the way the arrows move it: up / down, right / left. A pair that would
// overflow the chip's value field in quarter degrees (a lean far outside
// the 4° gate) falls back to whole degrees rather than lose the tag.
func portTrimText(pitchRad, yawRad float64) string {
	text := func(places float64) string {
		var parts []string
		axis := func(rad float64, pos, neg string) {
			deg := rad * 180 / math.Pi
			d := math.Round(math.Abs(deg)*places) / places
			if d == 0 {
				return
			}
			word := pos
			if rad < 0 {
				word = neg
			}
			parts = append(parts, strconv.FormatFloat(d, 'f', -1, 64)+"° "+word)
		}
		axis(pitchRad, "up", "down")
		axis(yawRad, "right", "left")
		if len(parts) == 0 {
			parts = []string{"0°"}
		}
		return strings.Join(parts, "  ") + " (port)"
	}
	if t := text(100); utf8.RuneCountInString(t) <= proximityChipInnerWidth-chipValueCol {
		return t
	}
	return text(1)
}

// buildProximityChipCompact is PROXIMITY's Compact Form (ADR 0046 /
// #422): name plus range only, dropping rel speed and closing, the single
// number "how far" is the one a pilot still needs even once this chip has
// shrunk (the map's TARGET chip carries the fuller relative-motion
// picture whenever it has room). The refusal branch keeps its "how to
// get out" row rather than dropping it: a chip that can't show the view
// it opened for must still leave a way out, shrunk or not.
//
// #421: the one exception to "rel speed drops in Compact Form" is the same
// gate the full chip carries — when the pair is inside the distance gate
// but over the velocity gate, that row survives the shrink too. A pilot
// at the Playable Floor is exactly as capable of blowing the approach as
// one at Design Size, and Graceful Shrink's own contract (CONTEXT.md) is
// "shrinks before it vanishes," not "safety-critical rows vanish first."
func (v *OrbitView) buildProximityChipCompact(w *sim.World) []string {
	if w.ViewMode != sim.ViewProximity {
		return nil
	}
	st, ok := w.ProximityState()
	if !ok {
		return []string{
			v.theme.Primary.Render("PROXIMITY") + "  " + w.ProximityRefusal(),
			"  [t] target a vessel · [o] back to the map",
		}
	}
	if st.Surface {
		return v.landingChipCompact(w, st)
	}
	if st.Docked {
		// ADR 0063 section 2: header, range: and hold: survive the shrink.
		lines := []string{v.proximityChipHeader(st), chipRow("range:", "docked"), proximityHoldRow(w)}
		if c := w.ActiveCraft(); c != nil && (c.PitchTrim != 0 || c.HeadingTrim != 0) {
			lines = append(lines, proximityTrimRow(w))
		}
		return lines
	}
	lines := []string{
		v.proximityChipHeader(st),
		chipRow("range:", readout.HullGap(st.HullGapM)),
	}
	// ADR 0053 decision 6: port: and misalign: survive the shrink, but only
	// inside 50 m and out of gate; lateral: is dropped in Compact Form.
	capturing := proximityCapturing(w)
	if proximityInsideRing(st) && (proximityPortOutOfGate(st) || capturing || st.ReArmLatched) {
		lines = append(lines, v.proximityPortRow(st, capturing))
		if st.HasPort && st.ReArmLatched {
			lines = append(lines, proximityLatchedRow())
		}
		if st.HasPort {
			lines = append(lines, proximityAlignRow(st))
		}
	}
	// ADR 0055 decision 2: hold: survives the shrink only while NavMode is
	// PORT and the hold is not Port+, the same "out of gate survives" rule:
	// a wrong hold is the one reading that says why the nose is not on the
	// port.
	if c := w.ActiveCraft(); c != nil && w.NavMode == sim.NavPort && c.AttitudeMode != spacecraft.BurnPortIn {
		lines = append(lines, proximityHoldRow(w))
	}
	// A trim that is on stays visible even in the Compact Form: it is the
	// one reading that says why the vessel is not holding its attitude.
	if c := w.ActiveCraft(); c != nil && (c.PitchTrim != 0 || c.HeadingTrim != 0 || (w.NavMode == sim.NavPort && (c.PortPitchTrim != 0 || c.PortYawTrim != 0))) {
		lines = append(lines, proximityTrimRow(w))
	}
	if suffix := proximityOverSpeedSuffix(st); suffix != "" {
		lines = append(lines, chipRow(readout.LabelRelSpeed, readout.Speed(st.VRelMS)+suffix))
	}
	return lines
}

// buildProximityHintChip tells the player the view exists at the one
// moment it starts being useful — crossing inside the range at which the
// game already considers two vessels to be flying together. The
// once-per-crossing discipline (and the hysteresis that protects it) lives
// in sim.World.ProximityHintActive; this is just the words.
func (v *OrbitView) buildProximityHintChip(w *sim.World) []string {
	if !w.ProximityHintActive() {
		return nil
	}
	// One line, not a block: the chip competes for corner space against
	// readouts the pilot is actually flying on, and a hint that pushes a
	// readout off the canvas has cost more than it taught.
	return []string{
		v.theme.Primary.Render("CLOSE RANGE") + " — [o] proximity view",
	}
}

// dockedPortRows is the docked box's port list (ADR 0074 Q7): one row per port,
// its name and the vessel docked there, or open.
func (v *OrbitView) dockedPortRows(w *sim.World) []string {
	var out []string
	rows := w.ActivePortRows()
	col := chipValueCol // one column for every row, wide enough for "HALO radial 1:"
	for _, p := range rows {
		col = max(col, lipgloss.Width("  "+p.Label+":")+1)
	}
	for _, p := range rows {
		val := v.theme.Dim.Render("open")
		if p.Docked != "" {
			val = p.Docked
		}
		out = append(out, chipRowAt(p.Label+":", val, col))
	}
	return out
}
