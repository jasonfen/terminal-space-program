package screens

// The landing view (ADR 0067 decision 8): Proximity View on ground. One-line
// reason for a new file: the surface branch's drawing and chip, as
// orbit_proximity_ports.go is the ports'.

import (
	"fmt"
	"math"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

const (
	// landingSiteHintStripText is the strip under the Site+ hold (the q nose
	// hold: the arrows trim there, as on s, so no aim legend).
	landingSiteHintStripText = "[o] map · [F1] help · [t] target · [./,] warp"
	// landingAimHintStripText is the strip under Site+ auto (N): the arrows move
	// the aim (ADR 0067 decision 6).
	landingAimHintStripText = "[←→↑↓] move aim · [|] re-aim · [o] map · [F1] help · [./,] warp"
	// landingStopGlyph is where the powered stop ends on the ground.
	landingStopGlyph = '⊙'
	// computerSiteGlyph is the computer's landing site (ADR 0067 decision 4).
	computerSiteGlyph = '⌖'
	// landingGroundSegments is how many edges the ground arc is drawn with.
	landingGroundSegments = 96
)

// landingAirThin is the rule between the two ways the Landing View shows air
// (#1077): air under one cell tall (airM * scale pixels < one cell, 4) is too
// thin to tint, so the ground line is drawn in the haze colour instead; from
// exactly one cell up it is tinted cells and the line stays grey.
func landingAirThin(airM, scale float64) bool { return airM*scale < canvasCellPxH }

// airMinToneSum is the darkest tint worth drawing, as R+G+B: below it the cell
// would be darker than a dark terminal's own background and read as a hole.
const airMinToneSum = 48

// landingAirScale dims the Landing View's sky to this share of the launch
// view's: the stop arc, the vessel and the target mark each reach 3:1 (WCAG)
// against every tone the sky can show over any shipped atmosphere. The
// brightest scale that does: at 0.55 the target green on Earth's ground tone
// falls under 3:1 (#1077).
const landingAirScale = 0.54

// landingAirTone is one tint of the Landing View's air, u the share of the way
// up to the cutoff (or to the canvas top when stretched): the launch view's
// tone (skyTone) at landingAirScale, black at the cutoff, "" when darker than
// airMinToneSum.
func landingAirTone(r, g, b int, u float64, stretched bool) render.Color {
	fade := 1 - u  // haze at the ground, black at the cutoff
	if stretched { // the air is taller than the canvas: fade to the launch view's top tone
		fade = 1
	}
	tone := skyTone(r, g, b, u, fade*landingAirScale)
	if tr, tg, tb, _ := parseHexColor(string(tone)); tr+tg+tb < airMinToneSum {
		return ""
	}
	return tone
}

// fillLandingAir tints the air of a side picture by real height above the
// ground line (#1077): the launch view's haze at the ground fading to black at
// the atmosphere's cutoff altitude, nothing above it or below the ground,
// nothing over an airless body, and no cell darker than airMinToneSum. It does
// not depend on the vessel's own altitude, so the air shows on the way in from
// above it.
func (v *OrbitView) fillLandingAir(body bodies.CelestialBody, centre orbital.Vec3, radius float64) {
	atmo := body.Atmosphere
	if atmo == nil || atmo.CutoffAltitude <= 0 || landingAirThin(atmo.CutoffAltitude, v.canvas.Scale()) {
		return
	}
	r, g, b, ok := parseHexColor(hazeHex(body))
	if !ok {
		return
	}
	v.canvas.FillAirByHeight(centre, radius, atmo.CutoffAltitude, func(u float64, stretched bool) render.Color {
		return landingAirTone(r, g, b, u, stretched)
	})
}

// landingGroundDarken takes the ground under the line further toward black than
// the launch view's (0.45), so the stop arc, the vessel and the target mark
// reach 3:1 on every shipped body, as on the sky.
const landingGroundDarken = 0.55

// fillLandingGround paints the body below the ground line: its own ground
// colour, or the globe's ocean under a drone ship. The bottom row stays clear
// for the legend and the scale.
func (v *OrbitView) fillLandingGround(body bodies.CelestialBody, centre orbital.Vec3, radius float64, sea bool) {
	surface := body.SurfaceColorHex()
	if sea {
		surface = string(render.ColorEarthOcean)
	}
	v.canvas.FillHorizonBackdrop(centre, radius, darkenHex(surface, landingGroundDarken), nil)
	for col := 0; col < v.canvas.Cols(); col++ {
		v.canvas.SetCellBackground(col, v.canvas.Rows()-1, "")
	}
}

// landingSiteMark is the glyph at the aimed ground point: a flag for a site,
// the target diamond for a landed vessel or ghost.
func landingSiteMark(w *sim.World) rune {
	if w.Target.Kind == sim.TargetSite {
		return flagGlyph
	}
	return '◆'
}

// landingOnShip says the aimed site is a drone ship (site kind point, which
// only stationShip creates, old saves included; ADR 0071 amendment 2026-11-27).
// It reads the site, not any stage's recover mode, so it holds whichever vessel
// you fly.
func landingOnShip(w *sim.World) bool {
	s, _, ok := w.ActiveLandingLZ()
	return ok && s.Kind == sim.SitePoint
}

// landingDeckGlyph is one cell of a ship's deck either side of the ⚑ (ADR 0071
// decision 9: no outline, the 86 m circle is the deck).
const landingDeckGlyph = '▄'

// computerSiteWorld is where the computer is flying to: the real point shifted
// by its navigation error and the pilot's aim (a modern vessel's ⌖ sits under
// the ⚑).
func computerSiteWorld(st sim.ProximityState) orbital.Vec3 {
	if st.ComputerWorld.Norm() == 0 {
		return st.TargetWorld
	}
	return st.ComputerWorld
}

// flagRevealed is the reveal rule (ADR 0067 decision 4): when the computer's site
// differs from the flag, the ⚑ is drawn only inside SiteRevealRangeM (the
// boundary included); when they agree it is always drawn.
func flagRevealed(differs bool, rangeM float64) bool {
	return !differs || rangeM <= sim.SiteRevealRangeM
}

// drawLandingScene draws the ground, the powered-stop arc, the marks and the
// vessel. The canvas basis is (track, up) with the site at the centre.
func (v *OrbitView) drawLandingScene(w *sim.World, st sim.ProximityState) {
	c := w.ActiveCraft()
	scale := v.canvas.Scale()
	if c == nil || scale <= 0 {
		return
	}
	// The ground: the body's mean radius as an arc in the (track, up) plane
	// through the site, as far as the canvas reaches.
	radius := c.Primary.RadiusMeters()
	centre := st.TargetWorld.Sub(st.Frame.RadialOut.Scale(radius))
	reach := (float64(v.canvas.Cols()*2) + float64(v.canvas.Rows()*4)) / scale
	half := reach / radius
	if half > 1.5 {
		half = 1.5
	}
	pts := make([]orbital.Vec3, 0, 2*landingGroundSegments+1)
	for i := -landingGroundSegments; i <= landingGroundSegments; i++ {
		phi := half * float64(i) / landingGroundSegments
		pts = append(pts, centre.Add(st.Frame.RadialOut.Scale(radius*math.Cos(phi))).Add(st.Frame.AlongTrack.Scale(radius*math.Sin(phi))))
	}
	ship := landingOnShip(w)
	groundCol := render.ColorDim
	if ship { // a drone ship floats: the line is the globe's ocean
		groundCol = render.ColorEarthOcean
	} else if atmo := c.Primary.Atmosphere; atmo != nil && landingAirThin(atmo.CutoffAltitude, scale) {
		groundCol = render.Color(hazeHex(c.Primary)) // air too thin to tint: the line says there is air
	}
	v.fillLandingGround(c.Primary, centre, radius, ship)
	v.fillLandingAir(c.Primary, centre, radius)
	v.canvas.PlotPolylineClass(pts, groundCol, widgets.ClassReal)

	arc, ok := w.LandingStopArc()
	v.stopArc, v.stopArcOK, v.stopArcFresh = arc, ok, true
	if ok {
		v.canvas.PlotPolylineClass(arc.Points, render.ColorPredictedPath, widgets.ClassPlanned)
		if arc.Stopped {
			v.canvas.SetCellOverlayColored(arc.Points[len(arc.Points)-1], landingStopGlyph, lipgloss.Color(string(render.ColorPredictedPath)))
		}
	}
	// ⌖ first, ⚑ over it: with no nav error they share a cell and only ⚑ shows.
	// When the two differ the ⚑ is drawn only inside SiteRevealRangeM.
	cs := computerSiteWorld(st)
	differs := cs.Sub(st.TargetWorld).Norm() > 0.5
	if ship && flagRevealed(differs, st.RangeM) {
		cell := 2 / scale // one cell is two dots wide
		for _, d := range []float64{-cell, cell} {
			v.canvas.SetCellOverlayColored(st.TargetWorld.Add(st.Frame.AlongTrack.Scale(d)), landingDeckGlyph, lipgloss.Color(string(render.ColorTarget)))
		}
	}
	v.canvas.SetCellOverlayColored(cs, computerSiteGlyph, lipgloss.Color(string(render.ColorTarget))) // any surface target: the error reads for a landed vessel too
	if flagRevealed(differs, st.RangeM) {
		v.canvas.SetCellOverlayColored(st.TargetWorld, landingSiteMark(w), lipgloss.Color(string(render.ColorTarget)))
	}
	v.drawProximityOwnVessel(w, st)
}

// landingLatVel is the lateral speed over the ground with the side it drifts
// to, cross:'s own convention (R / L of the track); dead still has no side.
func landingLatVel(mps float64) string {
	s := readout.Speed(math.Abs(mps))
	switch {
	case s == readout.Speed(0): // rounds to nothing: no side
		return s
	case mps > 0:
		return s + " R"
	}
	return s + " L"
}

// landingChipRows is the LANDING chip (ADR 0067 decision 8): PROXIMITY's slot,
// 41 cells wide, the rows a lander pilot reads, one reading per row (the
// mock's paired rows overflowed the 39 cells at three-digit rates). The
// throttle, rcs and monoprop rows and the hold: row are PROXIMITY's own
// builders, so the two cannot drift.
func (v *OrbitView) landingChipRows(w *sim.World, st sim.ProximityState) []string {
	lb, _ := w.LandBesideReading()
	c := w.ActiveCraft()
	lpd := "—"
	if lb.LPDOK {
		lpd = fmt.Sprintf("%.0f°", lb.LPDDeg)
	}
	aim := readout.Distance(0)
	if c != nil && c.Landing != nil {
		aim = landAimLabel(c.Landing.AimAlongM, c.Landing.AimAcrossM)
	}
	_, stop := v.navigationImpactStopCells(w, c) // NAVIGATION's own stop: cell, so the two cannot drift
	rows := []string{
		v.theme.Primary.Render("LANDING") + "  " + truncateCells(st.TargetName, proximityChipInnerWidth-9),
		chipRow("range:", readout.Distance(st.RangeM)),
		chipRow("alt:", readout.Distance(st.AltM)),
		chipRow("alt rate:", readout.SignedSpeed(st.AltRateMS)+v.landingSpeedNeed(c)),
		chipRow("stop:", truncateCells(stop, proximityChipInnerWidth-chipValueCol)),
		chipRow("fwd vel:", readout.Speed(st.FwdVelMS)),
		chipRow("lat vel:", landingLatVel(st.LatVelMS)),
		chipRow("lpd:", lpd),
		chipRow("miss:", landMissLabel(lb)),
		chipRow("cross:", landCrossLabel(lb)),
		chipRow("aim:", aim),
	}
	if c != nil && c.HasParachute { // ADR 0069 decision 9: 17 rows on a vessel with a chute, 16 without
		rows = append(rows, chipRow("chute:", c.ChuteState.String()))
	}
	return append(rows,
		proximityHoldRow(w),
		v.landingEngineRow(w),
		chipRow("twr:", engineTWRValue(c)), // ENGINE's figure (P36)
		v.proximityRCSRow(w),
		proximityMonopropRow(w),
	)
}

// landingSpeedNeed is "  (need < 10)" in the Alert colour when the vessel,
// inside 100 m, would crash on contact by speed (sim.ContactSpeedCrashes, the
// crash's own test); empty otherwise.
func (v *OrbitView) landingSpeedNeed(c *spacecraft.Spacecraft) string {
	if c == nil || !sim.ContactSpeedCrashes(c) {
		return ""
	}
	return v.theme.Alert.Render(fmt.Sprintf("  (need < %.0f)", sim.CrashVCritMps))
}

// landingEngineRow is proximityEngineRow in the cells a landing leaves it: a
// landing burns for minutes, so the burn clock (the ENGINE box's) and the
// FIRING word (hold: names the phase) give way to a lit ● and the Δv pair, which
// otherwise outgrow the 39 cells and widen the chip. The tank's state still shows.
func (v *OrbitView) landingEngineRow(w *sim.World) string {
	c := w.ActiveCraft()
	if c == nil {
		return chipRow("throttle:", "—")
	}
	label, throttle := engineThrottleTarget(c)
	val := fmt.Sprintf("%.0f%%", throttle*100)
	switch {
	case sim.StackDryArmed(c):
		val += " " + v.theme.Warning.Render("✕")
	case sim.StackMidBurn(c):
		val += " " + v.theme.Warning.Render("●")
	}
	return chipRow(label, val+"  Δv "+deltaVReadout(c))
}

// landingChipCompact is the LANDING chip's Compact Form: name, range, the
// altitude pair and the hold, the readings a descent is flown on.
func (v *OrbitView) landingChipCompact(w *sim.World, st sim.ProximityState) []string {
	return []string{
		v.theme.Primary.Render("LANDING") + "  " + truncateCells(st.TargetName, proximityChipInnerWidth-9),
		chipRow("range:", readout.Distance(st.RangeM)),
		chipRow("alt:", readout.Distance(st.AltM)),
		chipRow("alt rate:", readout.SignedSpeed(st.AltRateMS)),
		proximityHoldRow(w),
	}
}
