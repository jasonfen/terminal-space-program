package screens

import (
	"fmt"
	"image/color"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// LaunchView (v0.11.0+) is the ViewLaunch chase-cam screen — a sibling
// of OrbitView, not an extension. ADR-0002 covers the call. Minimal
// chrome: title, canvas with the chase-cam scene, footer with key
// hints; no sidepanel (the orbit screen's body list / target panel
// are irrelevant during a launch). The HUD launch-readout strip is
// overlaid on the bottom braille row of the canvas (same precedent as
// the orbit screen's status overlay).
type LaunchView struct {
	canvas    *widgets.Canvas
	theme     Theme
	hudSource *OrbitView // reused for the side-HUD chrome (v0.11.0+)

	// hAxisCraft/hAxisLatched/hAxisValue cache the chase-cam's
	// horizontal axis across renders (issue #380 review, following
	// #378). The axis is derived from surface-relative horizontal
	// velocity, which crosses chaseHorizSpeedFloorMps on every
	// touchdown — the pilot is deliberately nulling it there — and can
	// even reverse sign on a braking overshoot. Recomputing from
	// scratch at that crossing would snap to an unrelated
	// surface-frame-east default, or flip 180°: the same whole-scene
	// mirroring #378 removed from burn start, reappearing at touchdown
	// instead. chaseHAxis latches the last velocity-derived axis
	// through that dead zone. Re-keyed on active-craft change so
	// switching vessels doesn't inherit a stale heading.
	//
	// hAxisWasLanded is the same craft's Landed value as of the
	// previous chaseHAxis call, used to detect the true→false
	// (liftoff) edge — a second #380-review-round finding: a
	// touchdown-latched axis is otherwise still sitting on
	// hAxisValue when the vessel relaunches, and the early vertical
	// climb's horizontal speed (~0.01-0.1 m/s of integrator noise,
	// TestChaseHAxisStaysEastDuringVerticalClimb) stays under the
	// floor for seconds, not one tick — long enough for the stale
	// touchdown heading (an arbitrary direction from a previous
	// flight, possibly minutes earlier) to visibly hold instead of
	// the surface-frame-east a fresh pad spawn would show. Clearing
	// on false→true (touchdown itself) would reintroduce the
	// touchdown-mirroring this latch exists to prevent, so the reset
	// has to sit on the liftoff edge specifically, not on landing.
	hAxisCraft     *spacecraft.Spacecraft
	hAxisLatched   bool
	hAxisValue     orbital.Vec3
	hAxisWasLanded bool

	// hulls draws the vessels and the tower as turned hulls (ADR 0080).
	hulls hullPainter

	// burnColStart/burnColEnd track this screen's OWN [»Burn] button
	// (#456 fix): PR #445 added the button's rendering here but never
	// gave the click a hit-test of its own, so app.go's mouse dispatch
	// fell through to the shared OrbitView's burnColStart/menuColStart/
	// missionsColStart — fields this screen never writes, left stale at
	// whatever the map's last actual render computed for ITS entirely
	// different title layout. A click on this screen's visually-correct
	// [»Burn] button could land inside the map's stale [Missions] range
	// instead. See Render's title-bar block for where these are set.
	burnColStart, burnColEnd         int
	menuColStart, menuColEnd         int
	missionsColStart, missionsColEnd int
}

// NewLaunchView constructs the chase-cam screen, paired with the
// supplied OrbitView so the right-side HUD column (VESSEL /
// PROPELLANT / ATTITUDE / LAUNCH / NAVBALL) reuses the OrbitView's
// renderers verbatim. Playtest (Slice 1.6) showed the no-sidepanel
// experiment from the original plan dropped too many readouts
// (altitude, stage fuel, horizontal velocity) for the launch view to
// stay flyable; reusing the orbit HUD keeps the chrome legible.
func NewLaunchView(th Theme, hudSource *OrbitView) *LaunchView {
	return &LaunchView{
		canvas:    widgets.NewCanvas(80, 24),
		theme:     th,
		hudSource: hudSource,
	}
}

// Resize sizes the canvas to span the full terminal width (mirrors
// OrbitView so the two screens line up when cycling). Reserve 3 rows: the
// title plus the canvas's top and bottom border. The keybind footer was
// dropped (matching the orbit screen), giving its row to the scene.
func (v *LaunchView) Resize(totalCols, totalRows int) {
	// v0.13: full-width canvas (no side HUD column) — the launch readouts
	// are canvas chips now, matching the orbit screen. 2 cols for the
	// rounded border, 3 rows for the title + top/bottom border.
	canvasCols := totalCols - 2
	if canvasCols < 20 {
		canvasCols = 20
	}
	v.canvas.Resize(canvasCols, totalRows-3)
}

// CurrentScale returns the metres-per-cell scale the chase-cam is
// currently rendering at — either the vessel's pinned LaunchZoom
// (when non-zero) or the auto-altitude-driven default sized to this
// view's canvas. Callers (App's `+/-` handler) pass it to
// World.NudgeLaunchZoom so the first nudge from auto pins the
// pre-render scale rather than a hardcoded constant.
func (v *LaunchView) CurrentScale(w *sim.World) float64 {
	c := w.ActiveCraft()
	if c == nil {
		return 1.0
	}
	if c.LaunchZoom > 0 {
		return c.LaunchZoom
	}
	return launchAutoScale(c.Altitude(), v.canvas.Rows())
}

// launchAutoScale returns the auto-altitude-driven scale (metres per
// cell) the chase-cam uses when the player hasn't pinned a zoom via
// `+/-`. Formula from plan: scale = max(1.0, altitude / denom), where
// denom is rows minus rows/3 (the bottom third reserved for horizon
// + ground fill). Clamps denom ≥ 1 so a degenerate small canvas
// doesn't divide by zero.
func launchAutoScale(altitudeM float64, rows int) float64 {
	denom := rows - rows/3
	if denom < 1 {
		denom = 1
	}
	s := altitudeM / float64(denom)
	if s < 1.0 {
		return 1.0
	}
	return s
}

// formatLaunchHUD renders the v0.11 Slice 1 launch-readout strip
// overlaid on the chase-cam canvas's bottom braille row. Format:
//
//	T+4m19s  vert 12.30 m/s | downrange 15.40 km  Q: 18.30 kPa (max 24.50 kPa)
//
// tPlus is elapsed time since THIS ascent's liftoff (w.LaunchT0), a
// distinct clock from the title-bar mission stopwatch (which counts
// sim-time since the whole flight began), not the same readout twice.
// Decision 1's "only clock-style readout" carve-out is that stopwatch's
// HH:MM:SS clock face specifically; every other elapsed reading,
// including this one, uses the standard two-unit Duration form instead
// of a second clock face. The sign is still "T+" (decision 2: T+ means
// since the event) because liftoff has already happened by the time this
// line renders at all.
//
// ADR 0051 slice 4 item 2: `vert:` is retired from this strip (decision
// 3, "one derivation": NAVIGATION's own vert: row, shared by both
// views, is the only one left) and the strip gains the ORBIT READY cue
// (decision 3's worked mock; the cue only while it applies, decision
// 10). orbitReadyBadge is the pre-rendered badge string (already styled
// by the caller, which has the theme) or "" when the cue does not apply
// this frame, so formatLaunchHUD stays a pure, plain-string-testable
// formatter with no theme dependency of its own.
//
// Inputs in SI units: downrangeM m (negative = no launch site, field omitted), q / qMaxPa Pa.
func formatLaunchHUD(tPlus time.Duration, downrangeM, qPa, qMaxPa float64, orbitReadyBadge string) string {
	if tPlus < 0 {
		tPlus = 0
	}
	// F9 (gate review addendum): decision 1 carves out "the title-bar
	// mission stopwatch (T+ 00:00:02)" as the game's one clock-style
	// readout, but no such title-bar stopwatch exists: the title bar
	// prints a calendar date (orbit.go's clockChip), never HH:MM:SS.
	// This launch strip was the only HH:MM:SS clock on main; the ADR
	// named the right object and mislocated it. Removing this clock (as
	// the first A2 pass did, reading "a distinct clock from the title-bar
	// stopwatch" as license to drop it rather than to keep it) left the
	// game with no clock-style readout at all, which decision 1
	// explicitly did not want. Restored verbatim; every other field on
	// this line stays on the two-unit/SI-ladder contract.
	secs := int(tPlus.Seconds())
	h := secs / 3600
	m := (secs / 60) % 60
	s := secs % 60
	// F14 (gate review): colons throughout (downrange:, matching Q:'s own
	// rename-table colon), and the "(max ...)" parenthetical drops its
	// repeated unit per decision 6's own worked example ("Q: 0.0 kPa
	// (max 0.0)", not "(max 0.0 kPa)").
	qMaxNum, _, _ := strings.Cut(readout.Pressure(qMaxPa), " ")
	// #611: a negative downrange means the vessel has no launch site (an
	// orbit spawn), so the field is left out rather than measured from
	// lat 0, lon 0.
	downrangeField := ""
	if downrangeM >= 0 {
		downrangeField = "downrange: " + readout.Distance(downrangeM) + "  "
	}
	line := fmt.Sprintf(
		"T+ %02d:%02d:%02d  %s%s %s (max %s)",
		h, m, s,
		downrangeField,
		readout.LabelQ,
		readout.Pressure(qPa),
		qMaxNum,
	)
	if orbitReadyBadge != "" {
		line += "  " + orbitReadyBadge
	}
	return line
}

// isNearHemisphere reports whether a body-relative point lies on the
// camera-facing hemisphere of its primary body, used by the ViewLaunch
// scene to depth-cull body-fixed markers (pad, trail dots) that the
// body's own surface would otherwise occlude. Both inputs are
// positions relative to the body centre. Ties (the limb) render as
// near-side so an edge marker doesn't flicker out as the body rotates
// the launch site across the horizon.
func isNearHemisphere(pointFromBody, cameraFromBody orbital.Vec3) bool {
	return pointFromBody.Dot(cameraFromBody) >= 0
}

// Render builds the chase-cam frame for the current world state.
// Slice 1 chrome: title + canvas + footer; the canvas carries the
// horizon curve + SurfaceColor fill + pad marker + breadcrumb trail
// + active-vessel glyph; the HUD launch-readout strip is overlaid on
// the bottom braille row.
func (v *LaunchView) Render(w *sim.World, totalCols, totalRows int) string {
	v.Resize(totalCols, totalRows)
	if v.hudSource != nil {
		v.canvas.SetLook(canvasLook(v.hudSource.settings))
		v.canvas.SetColors256(v.hudSource.colors256)
	}
	v.canvas.Clear()

	craft := w.ActiveCraft()
	craftName := ""
	if craft != nil {
		craftName = craft.Name
	}
	// #427 / ADR 0048 §3: carry the warp rate into the launch title bar,
	// right-aligned the same way the map title bar's clock chip sits —
	// warpRateText is the exact field renderTitleBar uses, so the number
	// can never drift between the two screens. Pre-#427 this title held
	// only the vessel name, so `.`/`,` kept warping with no on-screen
	// change at all (one reviewer lost ten sim-days tapping `.` on the
	// pad before noticing on the map).
	//
	// The `[»Burn]` Auto-Warp-to-next-burn button (orbit.go's
	// renderTitleBar, v0.16 / ADR 0016) never got its launch-view
	// counterpart: a player who lifts off auto-routes straight into this
	// screen (ViewLaunch auto-route) and can coast for real minutes with
	// no visible way to warp to the node they just planted with `C` — the
	// button that answers exactly that is one screen away. `G` already
	// works here (App's key switch isn't screen-gated), so this is a
	// rendering-only parity fix, same color rules as orbit.go: Warning
	// while engaged, dimmed when no burn is eligible, Primary otherwise.
	burnLabel := "[»Burn]"
	if w.AutoWarpEngaged() {
		burnLabel = "[■Burn]"
	}
	// decision 6 (grilled 2026-09-06): the same `[F2 declutter]` tag the
	// orbit map's title bar carries, via v.hudSource (the shared
	// OrbitView) so a player flying decluttered gets the same cue here.
	// Nil-safe: hudSource is only ever nil in a bare test fixture that
	// doesn't wire one up.
	declutterPlain, declutterRendered := "", ""
	if v.hudSource != nil {
		declutterPlain, declutterRendered = v.hudSource.declutterTagText()
	}
	burnRendered := v.theme.Primary.Render(burnLabel)
	switch {
	case w.AutoWarpEngaged():
		burnRendered = v.theme.Warning.Render(burnLabel)
	case !w.AutoWarpEligible():
		burnRendered = v.theme.Dim.Render(burnLabel)
	}
	// B11 / G9 Q1: the launch view wears the same Title Row as the map
	// (clock, PAUSED, [»Burn] [Menu] [Missions]); G, M and esc already
	// worked here, now the buttons do too.
	lay := renderTitleRow(v.theme, titleSpec{
		left:          titleLeft("Launch", craftName),
		w:             w,
		extraPlain:    declutterPlain,
		extraRendered: declutterRendered,
		buttons: []titleButton{
			{label: burnLabel, rendered: burnRendered},
			{label: "[Menu]", rendered: v.theme.Primary.Render("[Menu]")},
			{label: "[Missions]", rendered: v.theme.Primary.Render("[Missions]")},
		},
	}, totalCols)
	title := lay.row
	// #456 fix: this screen's own button hit-tests, computed from the
	// exact same layout the render above just used.
	v.burnColStart, v.burnColEnd = lay.starts[0], lay.end[0]
	v.menuColStart, v.menuColEnd = lay.starts[1], lay.end[1]
	v.missionsColStart, v.missionsColEnd = lay.starts[2], lay.end[2]

	// The descent half (ADR 0043 §3): one forecast per frame, shared by
	// the scene (dashed arc + ground marker) and the corridor chip, so
	// the picture and the numbers can never disagree about where this
	// trajectory lands. Ballistic-from-now, so an active burn walks it
	// live — see sim.PredictImpact.
	corridor, descending := sim.DescentCorridorFor(craft, sim.DescentPredictHorizon)
	// The expensive half (issue #377): the integrated stop-burn forecast
	// and "burn at" cue, CACHED (unlike the cheap half above, which is
	// fine to redo every frame) — see cachedDescentStop's doc comment for
	// why. Only merged in while actually descending; DescentCorridorFor's
	// own gate already governs whether this block renders at all. The
	// cache now lives on the shared OrbitView (v.hudSource), which a bare
	// test fixture can leave nil (see the other v.hudSource != nil guards
	// in this file); with no hud there is nowhere to keep the forecast,
	// so the corridor's stop fields stay at their zero value, same as if
	// nothing had been computed yet.
	if descending && v.hudSource != nil {
		stopDat := v.hudSource.cachedDescentStop(w, craft)
		corridor.Stop = stopDat.stop
		corridor.StopOK = stopDat.stopOK
		corridor.BurnAt = stopDat.burnAt
		corridor.HasBurnAt = stopDat.hasBurnAt
		corridor.Margin = sim.DeriveMarginState(stopDat.stop, stopDat.stopOK, corridor.AltitudeM, stopDat.burnAt, stopDat.hasBurnAt)
	}
	// The ascent half (ADR 0043 §3 / issue #348): the mirror-image gate —
	// climbing, not falling — so exactly one of the two instrument sets is
	// ever live for a given state (sim.AscentCueFor's doc comment; pinned
	// by TestAscentCueForGatingMatrix). Bundles the nose/prograde vectors,
	// the predicted path ahead, and the atmosphere/Q band behind one call
	// for the same reason the descent corridor is one call: the scene and
	// the chip must never disagree.
	ascent, ascending := sim.AscentCueFor(w, craft, sim.AscentPredictHorizon)

	if craft != nil && craft.Primary.MeanRadius > 0 {
		v.renderScene(w, craft, corridor, descending, ascent, ascending)
	} else if craft == nil {
		// v0.11.4+ (sub-scope 5): the end-flight path can leave the
		// slate empty mid-session (the player removes the only
		// vessel and stays in ViewLaunch). Without a craft the scene
		// pipeline has nothing to anchor on — the pre-v0.11.4 path
		// rendered an empty canvas with a blank-name title, which
		// reads as a bug. Drop a centered dim message on the canvas
		// instead so the empty state is honest.
		v.renderNoActiveVesselMessage()
	}

	canvasStr := v.canvas.String()
	// v0.11.4+ (sub-scope 6): mini-navball in the bottom-right
	// mirrors its OrbitView placement so the player has heading +
	// roll readout during launch / landing chase-cam — pitch alone
	// (visible via the sprite lean) isn't enough nav info. Reuses
	// the OrbitView's navball widget; no new render path. Composed
	// before the HUD strip overlay so the strip's last-row swap
	// preserves the navball above it.
	if v.hudSource != nil {
		// Declutter (F2, shared via the OrbitView) hides the navball and
		// every chip here too; the slim column stays.
		cCols, cRows := v.canvas.Cols(), v.canvas.Rows()
		nbReserved := 0
		if !v.hudSource.Declutter() {
			canvasStr = v.hudSource.ComposeNavballOverlay(w, canvasStr, cCols, cRows)
			nbReserved = v.hudSource.navballReservedRows(w, cCols, cRows)
		}
		// v0.13 (ADR 0010): the contextual blocks are Chips now, so the
		// launch screen composites the same relevant chips (LAUNCH /
		// STAGES / ATTITUDE / BURNS …) onto its own canvas — the side
		// column is just the slim telemetry block. Canvas content sits 1
		// col / 2 rows in (border + title), matching the orbit screen.
		chips := v.hudSource.assembleChips(w)
		// ADR 0051 retires the standalone DESCENT chip (its altitude/
		// vert/horiz/fpa rows fold into NAVIGATION/GUIDANCE, always
		// drawn) and with it the drop that used to stand it down here in
		// favour of DESCENT CORRIDOR: there is nothing left in
		// assembleChips' output for that id, so the drop is gone rather
		// than kept as a no-op.
		//
		// ADR 0051 slice 4 item 1 retires the LAUNCH view's own two
		// appends here: DESCENT CORRIDOR (decision 12 already put its
		// impact:/stop: numbers and the title alarm on NAVIGATION, shared
		// by both views) and ATMOSPHERE as a box (decision 8 draws the
		// same air-column reading into the horizon picture instead, item
		// 3). Appending either on top of assembleChips' own Core-tier
		// NAVIGATION + TARGET boxes could push the right column's exact
		// 17-of-17 budget over the edge, so the drop phase then took
		// TARGET's row along with the append's own, surfacing a
		// "▸ +N hidden" stub with TARGET missing entirely during an
		// ordinary Earth ascent
		// (ux-reviews/20260913-readout-overlap/adr0051-slice2b/04-burn-map.txt).
		canvasStr = v.hudSource.composeChips(canvasStr, cCols, cRows, nbReserved, 1, 2, chips)
	}
	canvasStr = overlayHUDStrip(canvasStr, v.withScaleBar(v.composeHUDLine(w, craft)))

	// Manual rounded-border wrapping. lipgloss.Border().Render() over
	// a string with embedded per-cell ANSI escapes (the case here —
	// FillProjectedSphere tags thousands of cells with SurfaceColor)
	// miscounts visible width and inflates each row ~22×, pushing
	// the side HUD off the right of the terminal. Manual borders
	// give us exact control: use lipgloss.Width per line for the
	// pad math, which strips ANSI before measuring.
	canvasPanel := wrapBorder(canvasStr, v.canvas.Cols(), v.theme.Primary.GetForeground())

	// v0.13 playtest move: the launch-relevant readouts (VESSEL core,
	// LAUNCH, STAGES, ATTITUDE) are all canvas Chips now, composited above,
	// so there's no side HUD column — the launch view spans the full width
	// like the orbit screen. The keybind footer was dropped too, so the
	// scene claims that row (the `?` overlay is the keybinding reference).
	return title + "\n" + canvasPanel
}

// wrapBorder draws a rounded-border frame around a multi-line content
// block. `innerCols` is the visible cell width each content row should
// occupy. Built manually rather than via lipgloss.NewStyle().Border()
// because lipgloss's bordering mis-measures width on strings densely
// embedded with per-cell ANSI escapes (the FillProjectedSphere case),
// inflating rows ~22×.
func wrapBorder(content string, innerCols int, borderFg color.Color) string {
	lines := strings.Split(content, "\n")
	borderStyle := lipgloss.NewStyle().Foreground(borderFg)
	top := borderStyle.Render("╭" + strings.Repeat("─", innerCols) + "╮")
	bottom := borderStyle.Render("╰" + strings.Repeat("─", innerCols) + "╯")
	leftEdge := borderStyle.Render("│")
	rightEdge := borderStyle.Render("│")
	rows := make([]string, 0, len(lines)+2)
	rows = append(rows, top)
	for _, line := range lines {
		pad := innerCols - displayWidth(line)
		if pad < 0 {
			pad = 0
		}
		rows = append(rows, leftEdge+line+strings.Repeat(" ", pad)+rightEdge)
	}
	rows = append(rows, bottom)
	return strings.Join(rows, "\n")
}

// ansiEscapeRE matches CSI / SGR escape sequences emitted by lipgloss
// (e.g. `\x1b[38;2;107;142;78m`). Used by displayWidth to strip ANSI
// before measuring terminal-cell width — lipgloss.Width works in
// isolation but mis-counted in the live launch render path (cause
// not fully diagnosed; manual strip is the safe fallback).
var ansiEscapeRE = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

// displayWidth returns the visible terminal-cell width of a string,
// stripping ANSI escapes and counting runes.
func displayWidth(s string) int {
	return utf8.RuneCountInString(ansiEscapeRE.ReplaceAllString(s, ""))
}

// HitBurnButton reports whether (col, row) lands on this screen's own
// [»Burn] button (#456 fix). Row-0 only, mirroring OrbitView's
// HitBurnButton — this screen's title bar is the only row-0 content it
// draws, so the same convention applies.
func (v *LaunchView) HitBurnButton(col, row int) bool {
	return row == 0 && col >= v.burnColStart && col < v.burnColEnd
}

// HitMenuButton / HitMissionsButton: the launch view's Title Row carries
// the same [Menu] and [Missions] buttons as the map (B11 / G9 Q1).
func (v *LaunchView) HitMenuButton(col, row int) bool {
	return row == 0 && col >= v.menuColStart && col < v.menuColEnd
}

func (v *LaunchView) HitMissionsButton(col, row int) bool {
	return row == 0 && col >= v.missionsColStart && col < v.missionsColEnd
}

// renderNoActiveVesselMessage stamps a centered "no active vessel"
// message into v.canvas when the active slot is empty (sub-scope 5).
// Reachable today via the end-flight path (sub-scope 3) — removing
// the only vessel from the slate empties ActiveCraft while leaving
// the player parked in ViewLaunch. Pre-v0.11.4 this rendered a
// blank canvas with the unhelpful title `LAUNCH — `; the centered
// message keeps the empty state honest. v0.11.4+.
func (v *LaunchView) renderNoActiveVesselMessage() {
	const msg = "no active vessel"
	rows := v.canvas.Rows()
	cols := v.canvas.Cols()
	if rows <= 0 || cols <= 0 {
		return
	}
	row := rows / 2
	col := (cols - len(msg)) / 2
	if col < 0 {
		col = 0
	}
	v.canvas.SetCellLabel(col, row, msg)
}

// renderScene draws the horizon, surface fill, pad marker, trail dots,
// and active-vessel glyph into v.canvas. Caller guarantees craft is
// non-nil and craft.Primary has a non-zero radius.
//
// Camera basis (per ADR-0002 + plan, amended by issue #378): X =
// h_axis (surface-relative horizontal velocity, latched through
// touchdown/near-zero-speed dips per v.chaseHAxis, falling back to
// surface-frame east only when nothing has latched yet); Y = local-up
// (radial from body centre). Depth axis points laterally — useful for
// hemisphere culling. ViewTilt.Theta is suppressed inside ViewLaunch
// per ADR-0002.
func (v *LaunchView) renderScene(w *sim.World, craft *spacecraft.Spacecraft, corridor sim.DescentCorridor, descending bool, ascent sim.AscentCue, ascending bool) {
	body := craft.Primary
	// craft.State.R is primary-relative (Earth-centred for a LEO craft,
	// Moon-centred for a Luna-orbiting craft, etc.). The render layer
	// works in a primary-centred frame so we keep the body at the
	// origin — heliocentric BodyPosition isn't needed here. v0.11.0
	// verification surfaced a mix-up where camWorld was treated as
	// world-frame and subtracted from BodyPosition, producing the
	// craft's offset from the Sun instead of from Earth.
	camFromBody := craft.State.R
	camDist := camFromBody.Norm()
	if camDist <= 0 {
		return
	}
	bodyCentre := orbital.Vec3{}
	camWorld := camFromBody
	localUp := camFromBody.Scale(1.0 / camDist)
	hAxis := v.chaseHAxis(craft, body, camFromBody, localUp)

	basis := widgets.Basis{X: hAxis, Y: localUp}
	v.canvas.SetBasis(basis)

	rows := v.canvas.Rows()
	altitudeM := craft.Altitude()
	scale := craft.LaunchZoom
	if scale <= 0 {
		scale = launchAutoScale(altitudeM, rows)
	}
	// Canvas takes pixels-per-metre; launchAutoScale / LaunchZoom are
	// metres-per-cell. The OrbitView precedent treats scale as a
	// scalar (1/m/cell) without the 4x braille-row correction —
	// matching that keeps `+/-` zoom multipliers symmetric with the
	// orbit screen's behaviour, and the body fills the right cell-band.
	v.canvas.SetScale(1.0 / scale)

	// The middle of the hull is the middle of the picture: a tall rocket fits
	// the opening zoom, and the closest zoom is not all engine and ground.
	hull, isHull := turnedHullAt(craft, v.canvas.Scale(), launchFlamePulse())
	centre := camWorld
	if ax, side, _, ok := hullAxes(craft); ok && isHull {
		m := hull.middle()
		centre = centre.Add(ax.Scale(m.X)).Add(side.Scale(m.Y))
	}
	if craft.Landed {
		// On the ground the picture stands on a whole dot: at a half, the last
		// decimal of the turning planet's position moved the horizon a dot and back.
		up := centre.Dot(localUp) / scale
		centre = centre.Add(localUp.Scale((math.Floor(up+0.5+1e-6) - up) * scale))
	}
	v.canvas.Center(centre)
	sun := launchSun(w, craft, localUp)

	// Horizon band + two-step sky above (v0.40 / #424).
	v.drawHorizonAndFill(body, bodyCentre, altitudeM, vShipSea(w))

	// Current-orbit ellipse, rendered exactly as the orbit-map screens
	// do (same DrawEllipseClass Real-class path + apo/peri markers).
	// Drawn after the body fill so the near arc paints over the disk and
	// the far arc is depth-culled behind it; drawn before the surface
	// markers + rocket so those layer on top. v0.14+.
	// While the descent forecast is on screen the orbit is the lesser line:
	// faint dotted backdrop (Jason 2026-11-11), bright again climbing or in orbit.
	v.drawOrbitPath(craft, bodyCentre, descending && len(corridor.Impact.GroundPath) >= 2)
	v.drawTargetOrbitPath(w, craft, bodyCentre)

	// Descent half (ADR 0043 §3): the dashed arc down to the ground and
	// the impact point where it lands. Drawn after the orbit ellipse (a
	// descent arc is the near-term detail of that same orbit and should
	// win where they overlap) and before the surface markers + rocket, so
	// the pad, the tower and the vessel still layer on top.
	//
	// Ascent half (ADR 0043 §3 / issue #348): the dashed path ahead of a
	// climbing vessel, same layering rule. descending/ascending are
	// mutually exclusive (sim.AscentCueFor's doc comment), so at most one
	// of these ever draws.
	if descending {
		v.drawDescentArc(bodyCentre, camFromBody, corridor)
	} else if ascending {
		v.drawAscentArc(bodyCentre, ascent.Arc)
	}

	// Pad marker at the active craft's launch site, depth-culled.
	if towerHeightM/scale < padMarkerTowerDots {
		v.drawPadMarker(w, craft, bodyCentre, camFromBody)
	}
	v.drawTargetSiteMarks(w, bodyCentre, camFromBody)

	v.drawLaunchTower(w, craft, bodyCentre, sun)

	// Breadcrumb trail: each TrailPoint re-projected via
	// BodyFixedToWorld so the trace rotates with the body.
	v.drawTrail(w, body, bodyCentre, camFromBody)

	// Sibling vessels in the active craft's SOI (Slice 2): dropped
	// stages, sister crafts, anything sharing the primary. Drawn
	// after the trail so an exact-overlap stage glyph wins over a
	// trail dot.
	v.drawSOICraft(w, craft, bodyCentre, camFromBody, sun)

	// Your vessel: its turned hull (ADR 0080), or its glyph while that is too
	// small or nothing in the stack is drawn.
	v.hulls.drawn = dotBox{}
	isHull = isHull && v.drawHull(&hull, craft, camWorld, sun)

	// The air scale (ADR 0051 decision 8, slice 4 item 3): only on
	// worlds with an atmosphere, only while still below its top, exactly
	// ascent.HasQBand's own gate, the same one the retired
	// ATMOSPHERE box used (an airless-body ascent gets the arc and the
	// attitude markers but has no air column to chart). Drawn onto the
	// canvas here, before composeChips runs, so a box painted afterward
	// always wins any column it happens to share. After the hull, which it
	// is left out behind.
	if ascending && ascent.HasQBand {
		col := v.airScaleColumnBound(w, v.canvas.Cols())
		v.drawAscentAirScale(ascent.QBand, col, 1, v.airScaleLabelLeftBound(w))
	}

	if !isHull {
		glyph := '+'
		if craft.Glyph != "" {
			for _, r := range craft.Glyph {
				glyph = r
				break
			}
		}
		v.canvas.SetCellOverlay(camWorld, glyph)
	}

	// Ascent half (ADR 0043 §3 / issue #348): nose-vs-prograde vector
	// stubs anchored right on the sprite, drawn after the rocket so they
	// read against it rather than under it. Only meaningful while
	// ascending — HasAttitude is additionally false pre-first-tick or
	// while sitting dead still on the pad (AttitudeVectorsFor).
	if ascending && ascent.HasAttitude {
		v.drawAscentAttitudeMarkers(ascent.Attitude, camWorld, scale)
	}

	// RCS puffs (v0.11.5 sub-scope 5): visible in the chase-cam so
	// the player reads thruster activity inside the launch view, not
	// just OrbitView. Same renderer shape as orbit.go — bright-white
	// origin + dim-grey tip — but translated from world-inertial to
	// the LaunchView's body-relative frame (body at origin).
	drawRCSPuffs(v.canvas, w, craft, bodyCentre)
}

// drawRCSPuffs paints the active world's recent RCS puffs into the
// launch and chase scenes as a bright-white origin pixel + dim-grey tip,
// matching the OrbitView render. Puff.Inertial sits in world-inertial
// coords (primary's BodyPosition + craft.State.R); the LaunchView's
// canvas is body-relative (body at orbital.Vec3{}), so we subtract
// the primary's BodyPosition to land each puff in the right frame.
// v0.11.5 sub-scope 5.
func drawRCSPuffs(cv *widgets.Canvas, w *sim.World, active *spacecraft.Spacecraft, bodyPos orbital.Vec3) {
	if cv.Scale() <= 0 {
		return
	}
	primaryWorld := w.BodyPosition(active.Primary)
	puffStep := 5.0 / cv.Scale()
	for _, p := range w.RCSPuffs() {
		if p.AgeFrac >= 0.75 {
			continue
		}
		bodyRel := p.Inertial.Sub(primaryWorld).Add(bodyPos)
		origin := bodyRel.Add(p.Exhaust.Scale(puffStep))
		tip := bodyRel.Add(p.Exhaust.Scale(2 * puffStep))
		cv.PlotColored(origin, render.ColorRCSPuffOrigin)
		cv.PlotColored(tip, render.ColorRCSPuffTip)
	}
}

// drawHull draws c's hull h with its tail at pos, so it stands on the ground. A
// stack is laid out from half a sprite row under the vessel's position, where
// the docking ports are measured from; at 0.2 m a dot that is 4 dots of rocket
// in the ground.
func (v *LaunchView) drawHull(h *turnedHull, c *spacecraft.Spacecraft, pos, sun orbital.Vec3) bool {
	tail := c.CurrentAttitudeDir.Unit().Scale(sim.DockPortTipInsetM())
	return v.hulls.vessel(v.canvas, h, c, pos.Add(tail), sun, widgets.CellTag{Area: true})
}

// launchFlamePulse is the flames' length this frame: two steps that swap every
// flameFrameMs of real time, so warp does not change the beat.
func launchFlamePulse() float64 {
	if time.Now().UnixMilli()/flameFrameMs%2 == 0 {
		return 1
	}
	return 0.88
}

// launchSun is the direction the hulls are lit from. The picture's sky is
// always a day sky, so the Sun never stands lower than launchSunMinUp.
func launchSun(w *sim.World, c *spacecraft.Spacecraft, up orbital.Vec3) orbital.Vec3 {
	return sunToward(w.BodyPosition(c.Primary).Add(c.State.R).Scale(-1).Unit(), up)
}

// sunToward is sun, turned until it stands at least launchSunMinUp toward dir,
// so a hull is never all shadow there.
func sunToward(sun, dir orbital.Vec3) orbital.Vec3 {
	if low := launchSunMinUp - sun.Dot(dir); low > 0 && dir != (orbital.Vec3{}) {
		sun = sun.Add(dir.Scale(low)).Unit()
	}
	return sun
}

const launchSunMinUp = 0.3

// drawComposedRocket is the flat picture the turned hull replaced (ADR 0080
// decision 3), kept with the Compose functions until the hull has been flown.
// It plots a vessel's composed-from-stages launch
// sprite + flame at anchorWorld via the launch-render basis and
// scale (v0.11.3 Slice 4). Returns false when no stage carries a
// LaunchSprite — caller falls back to the legacy single-glyph
// render. Flame frame index derives from wall-clock for a stable
// ~100 ms pulse cadence regardless of sim warp.
//
// Per-sub-pixel stride is FIXED real-world metres (vesselSubPixelM),
// not zoom-scaled — same precedent as drawLaunchTower's
// lutRowHeightM / lutColWidthM (v0.11.5-followup). The original v0.11.3
// cut passed `scaleMPerPx` (the autozoom m/cell) through as the
// sub-pixel stride, so the sprite occupied the same canvas area
// regardless of altitude. Pinning the stride to vesselSubPixelM lets
// the rocket shrink on screen as the autozoom grows.
//
// Flame gating: Throttle is the loadout-default engine-power setting
// (typically 1.0 on a pad-spawned vessel), NOT a sign that the
// engine is firing. Flame renders only when the vessel has an
// active burn — either a player-engaged ManualBurn or a planted
// ActiveBurn — so a pad-spawned rocket doesn't paint amber flame
// into the body fill before the player presses `b`.
func (v *LaunchView) drawComposedRocket(craft *spacecraft.Spacecraft, anchorWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64) bool {
	// v0.16: floor the vessel at its glyph. The sprite stride is fixed
	// real-world metres (vesselSubPixelM), so as the chase-cam autozoom
	// grows the silhouette shrinks on screen; past the point where the
	// whole sprite would fit inside a single terminal cell it degrades to
	// one or two lit braille dots — illegible. Below that floor, return
	// false so the caller paints the glyph cell overlay instead, and a
	// distant vessel always reads as at least its glyph, never a bare dot.
	if vesselSpriteBelowCellFloor(craft.Stages, scaleMPerPx) {
		return false
	}
	compose := ComposeLaunchSprite
	if v.canvas.Look() != widgets.LookDots {
		compose = ComposeLaunchSpriteBanded // #1103: stage bands in the solid looks only
	}
	sprite := compose(craft.Stages, craft.CurrentAttitudeDir, basis, vesselSubPixelM, sim.DockSeams(craft)...)
	if sprite == nil {
		return false
	}
	flameThrottle := 0.0
	if craft.ManualBurn != nil || craft.ActiveBurn != nil {
		flameThrottle = craft.EffectiveThrottle()
	}
	frameIdx := int(time.Now().UnixMilli()/flameFrameMs) % 2
	// A marked booster stage draws as two columns beside the core (ADR 0058
	// decision 10): the bell and core flame belong to the core, and each
	// booster column has its own flame following its own group.
	core := coreStages(craft.Stages)
	bellWidth := EngineBellWidth(core)
	bell := ComposeEngineBell(core, craft.CurrentAttitudeDir, basis, vesselSubPixelM)
	legs := ComposeLegs(core, craft.CurrentAttitudeDir, basis, vesselSubPixelM)
	flame := ComposeFlame(core, craft.CurrentAttitudeDir, basis, vesselSubPixelM, flameThrottle, frameIdx, bellWidth)
	if craft.ManualBurn != nil || craft.ActiveBurn != nil {
		flame = append(flame, ComposeBoosterFlames(craft.Stages, craft.CurrentAttitudeDir, basis, vesselSubPixelM, boosterFlameThrottle(craft), frameIdx)...)
	}
	// v0.12 Slice 3 (ADR 0008): a deployed parachute paints a canopy
	// above the top stage, giving the chute a visual identity for the
	// Shift+V manual jump and the test-lob cases.
	var canopy []SpritePixel
	if craft.ChuteState == spacecraft.ChuteDeployed {
		canopy = ComposeCanopy(craft.Stages, craft.CurrentAttitudeDir, basis, vesselSubPixelM)
	}
	// Fill each sample as its own vesselSubPixelM x vesselSubPixelM tile
	// via FillRectAnchored (#424 second follow-up), NOT a single plotted
	// point (PlotColoredAnchored): ComposeLaunchSprite emits one sample
	// per vesselSubPixelM (1.5 m) step, but the chase-cam's actual
	// sub-pixel PITCH at a given zoom has no fixed relationship to that
	// stride — on the pad the pitch is FINER than 1.5 m, so plotting one
	// point per sample left every other sub-pixel row dark (a periodic
	// "half-lit stripe", distinct from the column-tie-flipping bug
	// PlotColoredAnchored/tieBreakBias fixed first). Adjacent samples are
	// spaced exactly vesselSubPixelM apart by construction (emitRect
	// steps col/rowAbove by exactly 1 unit), so filling each as its own
	// full-stride tile reconstructs the stage's true solid rectangle at
	// ANY zoom — see FillRectAnchored's doc comment for why adjacent
	// tiles are guaranteed to abut with no gap and no overlap.
	//
	// No SetCellOverlay glyph: braille dots are direction-agnostic, so a
	// tilted rocket renders smoothly at any pitch — the gravity-turn
	// smear the v0.11.3 ASCII first-cut produced is gone. ClearCellOverlay
	// after each fill removes the LUT's body-fixed overlay glyphs in
	// cells the rocket occupies, so the braille dots show through at the
	// pad (otherwise the LUT's SetCellOverlay `║ ╤ █` would mask the
	// rocket) — cell-granularity, so per-sample floating-point noise can
	// never shift it to the wrong cell.
	for _, p := range sprite {
		v.canvas.FillRectAnchored(anchorWorld, p.OffsetWorld, vesselSubPixelM, vesselSubPixelM, p.Color)
		v.canvas.ClearCellOverlay(anchorWorld.Add(p.OffsetWorld))
	}
	for _, p := range bell {
		v.canvas.FillRectAnchored(anchorWorld, p.OffsetWorld, vesselSubPixelM, vesselSubPixelM, p.Color)
		v.canvas.ClearCellOverlay(anchorWorld.Add(p.OffsetWorld))
	}
	for _, p := range legs {
		v.canvas.FillRectAnchored(anchorWorld, p.OffsetWorld, vesselSubPixelM, vesselSubPixelM, p.Color)
		v.canvas.ClearCellOverlay(anchorWorld.Add(p.OffsetWorld))
	}
	for _, p := range flame {
		v.canvas.FillRectAnchored(anchorWorld, p.OffsetWorld, vesselSubPixelM, vesselSubPixelM, p.Color)
		v.canvas.ClearCellOverlay(anchorWorld.Add(p.OffsetWorld))
	}
	for _, p := range canopy {
		v.canvas.FillRectAnchored(anchorWorld, p.OffsetWorld, vesselSubPixelM, vesselSubPixelM, p.Color)
		v.canvas.ClearCellOverlay(anchorWorld.Add(p.OffsetWorld))
	}
	return true
}

// flameFrameMs is the wall-clock period (ms) per flame animation
// frame. Two frames swap at this cadence → full pulse cycle is
// 2 × flameFrameMs (~200 ms). Tied to wall-clock so warp doesn't
// speed up or slow down the visual pulse.
const flameFrameMs = 100

// chaseHorizVelocityAxis is chaseHorizontalAxis's raw half: the
// surface-relative velocity's horizontal component, normalised, and
// whether its magnitude clears chaseHorizSpeedFloorMps. ok=false means
// "no meaningful direction of travel this frame" (rocket on the pad, a
// pure vertical climb/drop, or a pilot flaring through zero horizontal
// speed at touchdown) — the axis returned in that case is the zero
// vector and callers must not use it directly.
//
// Split out from chaseHorizontalAxis so LaunchView.chaseHAxis can
// latch on ok=true and hold through ok=false instead of recomputing a
// fallback from scratch every frame (issue #380 review, following
// #378's whole-scene-mirror fix — see chaseHAxis's doc comment).
func chaseHorizVelocityAxis(c *spacecraft.Spacecraft, body bodies.CelestialBody, camFromBody, localUp orbital.Vec3) (orbital.Vec3, bool) {
	vRel := physics.AirRelativeVelocity(camFromBody, c.State.V, body)
	vVert := vRel.Dot(localUp)
	horiz := vRel.Sub(localUp.Scale(vVert))
	if n := horiz.Norm(); n > chaseHorizSpeedFloorMps {
		return horiz.Scale(1.0 / n), true
	}
	return orbital.Vec3{}, false
}

// chaseSurfaceEastAxis returns the surface-frame-east unit vector at
// camFromBody, as an orbital.Vec3. Small wrapper so both
// chaseHorizontalAxis and LaunchView.chaseHAxis share the exact same
// fallback computation.
func chaseSurfaceEastAxis(body bodies.CelestialBody, camFromBody orbital.Vec3) orbital.Vec3 {
	east := render.BodyFrameEast(body, render.Vec3{X: camFromBody.X, Y: camFromBody.Y, Z: camFromBody.Z})
	return orbital.Vec3{X: east.X, Y: east.Y, Z: east.Z}
}

// chaseHAxis is renderScene's actual horizontal-axis call: a stateful,
// per-LaunchView wrapper around chaseHorizVelocityAxis that latches the
// last velocity-derived axis instead of recomputing a fallback from
// scratch every frame (issue #380 review of #378).
//
// Why this matters: the axis is stateless-by-velocity, so horizontal speed
// crosses chaseHorizSpeedFloorMps exactly when a pilot deliberately
// nulls horizontal speed for touchdown — the moment it costs the most
// to get wrong. Recomputing surface-frame east at that crossing snaps
// the whole scene (impact marker, pad, tower, trail, rocket lean) to
// an unrelated direction; a braking overshoot that carries the
// horizontal component through zero to the opposite sign would instead
// flip the scene 180°. Either way it's the same whole-scene mirroring
// #378 set out to remove, relocated from burn start to touchdown. The
// old attitude-derived rule had its own version of this (the v0.11.0
// east/west flip during vertical climb, "fixed" by raising an
// epsilon) — raising thresholds doesn't close the class, latching
// does.
//
// LaunchView owns this state, not the spacecraft: screens read from
// the shared world and don't mutate it (see the package doc comment on
// World/screens), and "which way the camera happens to be facing right
// now" is a rendering concern, not simulation state. Re-keyed on
// active-craft change so switching vessels can't inherit a stale
// heading from a different craft, and a fresh
// LaunchView (or a craft that's never had a valid velocity-derived
// axis — the pad-spawn case the floor was originally for) has nothing
// to latch, so it still falls back to surface-frame east.
//
// Second #380-review-round finding: holding the latch is right while a
// vessel sits parked after touchdown (the scene is static; nothing
// visibly moves), but wrong once the SAME vessel relaunches — the early
// climb's horizontal speed stays under chaseHorizSpeedFloorMps for
// seconds (TestChaseHAxisStaysEastDuringVerticalClimb measures ~0.014
// m/s there, ~7x under the 0.1 m/s floor), long enough for a stale
// touchdown heading from a previous flight to visibly hold instead of
// the surface-frame-east a fresh pad spawn would show. Clearing the
// latch belongs on LIFTOFF (Landed true→false), not on touchdown
// (Landed false→true) — clearing on touchdown would snap the axis to
// east at the exact instant of landing, reintroducing the mirroring
// this latch exists to prevent. c.Landed flips false→true exactly at
// ground contact (applySurfaceArrival, internal/sim/lifecycle.go) and
// true→false exactly at engine ignition on a parked craft
// (StartManualBurn / planted-node ignition, internal/sim/maneuver.go)
// — so hAxisWasLanded tracks the previous call's Landed value per craft
// and the latch clears only on the true→false edge.
func (v *LaunchView) chaseHAxis(c *spacecraft.Spacecraft, body bodies.CelestialBody, camFromBody, localUp orbital.Vec3) orbital.Vec3 {
	if v.hAxisCraft != c {
		v.hAxisCraft = c
		v.hAxisLatched = false
	} else if v.hAxisWasLanded && !c.Landed {
		// Liftoff: don't let a touchdown heading from a previous
		// flight (or minutes-ago landing) bleed into the new ascent.
		v.hAxisLatched = false
	}
	v.hAxisWasLanded = c.Landed
	if axis, ok := chaseHorizVelocityAxis(c, body, camFromBody, localUp); ok {
		v.hAxisValue = axis
		v.hAxisLatched = true
		return axis
	}
	if v.hAxisLatched {
		// The latch is inertial but a parked vessel turns with its body, so
		// re-level it against today's local up (2026-11-03: 2 h of warp left it
		// 0.7° tilted and the ground circle, which assumes a level axis, drew
		// 130 m under a landed LM).
		level := v.hAxisValue.Sub(localUp.Scale(v.hAxisValue.Dot(localUp)))
		if n := level.Norm(); n > 1e-6 {
			v.hAxisValue = level.Scale(1 / n)
			return v.hAxisValue
		}
	}
	return chaseSurfaceEastAxis(body, camFromBody)
}

// chaseHorizSpeedFloorMps is the surface-relative horizontal speed
// (m/s) below which chaseHorizontalAxis treats the direction of
// travel as undefined and falls back to surface-frame east. Measured
// (TestChaseHAxisStaysEastDuringVerticalClimb's scenario) at ~0.014
// m/s of horizontal drift from per-tick integrator noise during a
// vertical climb with zero pitch trim; set an order of magnitude
// above that and below sim.fpaSpeedFloorMps's 1.0 m/s convention for
// "is this vessel usefully moving" so a real, if gentle, sideways
// drift still steers the camera.
const chaseHorizSpeedFloorMps = 0.1

// Launch-view backdrop (issue #639, reversing #424's "draw less"). The sky
// and the ground are a TINT, a per-cell background colour on the canvas that
// fills the whole view (Canvas.FillHorizonBackdrop); every dot (rocket,
// tower, dashed climb and descent paths, orbit lines, markers) draws on top
// unchanged. Only the lit apron line stays as dots, exactly at the horizon,
// so the horizon reads crisply: groundApronRows sub-pixel rows (half a cell).
// #424's finding was a flat green wall with no horizon; the apron line and
// the sky gradient carry the horizon now.
const (
	groundApronRows = canvasCellPxH / 2 // half a cell: a thin lit line at the horizon
)

// groundApronLightenFrac / groundTintDarkenFrac / skyTopDarkenFrac (0..1) are
// how far each colour blends toward white/black from the body's single
// authored SurfaceColor / atmosphere haze colour: the apron line lightens the
// surface colour, the ground tint darkens it, the sky fades from the haze at
// the horizon to a darkened haze overhead. One hex per body, no hand-authored
// palette for every body in the catalog.
const (
	groundApronLightenFrac = 0.35
	groundTintDarkenFrac   = 0.45
	skyTopDarkenFrac       = 0.75
)

// skyGradientExp shapes the sky's rise from haze to deep blue: the height
// fraction (0 at the horizon, 1 at the top of the canvas) raised to this, so
// the colour leaves the haze quickly and settles into the deep tone overhead.
// skyRampSteps is how many colours the gradient is quantised to; a canvas
// has far fewer cell rows than that, so no band is visible.
const (
	skyGradientExp = 0.7
	skyRampSteps   = 64
)

// drawHorizonAndFill paints the launch view's backdrop: ground below the
// horizon, sky above it. In the chase-cam basis (h_axis, local_up) the body
// sphere projects orthographically to a circle of radius bodyRadius centred
// at the body's projected position; its upper edge IS the horizon (naturally
// flat at low altitude, naturally curved at altitude, because the canvas
// window slices a chord of a large circle). FillHorizonBackdrop tints every
// cell by which side of that edge it sits on; FillHorizonBands then draws the
// lit apron line as dots right on the edge.
//
// Ground is always drawn (every body has a SurfaceColor). Sky only draws for
// bodies with an Atmosphere: an airless body (the Moon) keeps a black sky at
// any altitude, which is physically correct and needs no special case.
// altitudeM fades the whole sky to black by the atmosphere's CutoffAltitude.
func (v *LaunchView) drawHorizonAndFill(body bodies.CelestialBody, bodyPos orbital.Vec3, altitudeM float64, sea bool) {
	surface := body.SurfaceColorHex()
	if sea { // a drone ship floats: the ground is the globe's ocean (#1034)
		surface = string(render.ColorEarthOcean)
	}
	apron := []widgets.HorizonBand{
		{Color: lightenHex(surface, groundApronLightenFrac), Rows: groundApronRows},
	}

	ramp := skyRampFor(body, altitudeM)
	v.canvas.FillHorizonBackdrop(bodyPos, body.RadiusMeters(), darkenHex(surface, groundTintDarkenFrac), ramp)
	v.canvas.FillHorizonBands(bodyPos, body.RadiusMeters(), apron, nil)
}

// skyRampFor is the sky a body shows to a vessel at altitudeM: its haze fading
// to black by the atmosphere's CutoffAltitude (the cutoff itself is already
// black), nil for an airless body. The launch view and the landing view both
// draw it (#1077).
func skyRampFor(body bodies.CelestialBody, altitudeM float64) []render.Color {
	atmo := body.Atmosphere
	if atmo == nil {
		return nil
	}
	frac := 1.0
	if atmo.CutoffAltitude > 0 {
		frac = 1.0 - altitudeM/atmo.CutoffAltitude
	}
	if frac <= 0 {
		return nil
	}
	if frac > 1 {
		frac = 1
	}
	return skyRamp(hazeHex(body), frac)
}

// skyRamp is the sky's colours from the horizon (index 0) to the top of the
// canvas (last): haze lerped to a darkened haze along the height fraction
// raised to skyGradientExp, the whole thing blended toward black by
// (1 - fade). fade is 1 on the ground and falls to 0 at the atmosphere's
// cutoff altitude. Malformed haze hex falls back to the unblended input
// through blendHex, so the ramp is never empty.
func skyRamp(haze string, fade float64) []render.Color {
	ramp := make([]render.Color, skyRampSteps)
	r, g, b, ok := parseHexColor(haze)
	if !ok {
		for i := range ramp {
			ramp[i] = render.Color(haze)
		}
		return ramp
	}
	for i := range ramp {
		ramp[i] = skyTone(r, g, b, math.Pow(float64(i)/float64(skyRampSteps-1), skyGradientExp), fade)
	}
	return ramp
}

// skyTone is one colour of the sky: the haze (r, g, b) lerped to the darkened
// haze by up (0 at the horizon, 1 overhead), then blended toward black by
// (1 - fade). skyRamp's every entry and the landing view's air use it, so the
// two skies are one function (#1077).
func skyTone(r, g, b int, up, fade float64) render.Color {
	top := 1 - skyTopDarkenFrac
	k := (1 + (top-1)*up) * fade // haze -> darkened haze, then toward black
	return render.Color(fmt.Sprintf("#%02X%02X%02X",
		int(math.Round(float64(r)*k)), int(math.Round(float64(g)*k)), int(math.Round(float64(b)*k))))
}

// hazeHex is the colour of a body's air: Atmosphere.Color, or the body's own.
func hazeHex(body bodies.CelestialBody) string {
	if body.Atmosphere != nil && body.Atmosphere.Color != "" {
		return body.Atmosphere.Color
	}
	return body.Color
}

// lightenHex / darkenHex blend a "#RRGGBB" colour toward white / black
// by frac (0..1) — deriving the horizon-band palette from a body's
// single authored SurfaceColor / atmosphere haze colour (issue #424).
// Malformed input (wrong length, non-hex digits) returns it unchanged:
// this is cosmetic-only and never worth a panic over catalog data.
func lightenHex(hex string, frac float64) render.Color {
	return blendHex(hex, 255, 255, 255, frac)
}

func darkenHex(hex string, frac float64) render.Color {
	return blendHex(hex, 0, 0, 0, frac)
}

func blendHex(hex string, tr, tg, tb int, frac float64) render.Color {
	r, g, b, ok := parseHexColor(hex)
	if !ok {
		return render.Color(hex)
	}
	mix := func(c, t int) int {
		v := int(math.Round(float64(c) + (float64(t)-float64(c))*frac))
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		return v
	}
	return render.Color(fmt.Sprintf("#%02X%02X%02X", mix(r, tr), mix(g, tg), mix(b, tb)))
}

func parseHexColor(hex string) (r, g, b int, ok bool) {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return 0, 0, 0, false
	}
	rv, err1 := strconv.ParseInt(hex[0:2], 16, 32)
	gv, err2 := strconv.ParseInt(hex[2:4], 16, 32)
	bv, err3 := strconv.ParseInt(hex[4:6], 16, 32)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return int(rv), int(gv), int(bv), true
}

// drawOrbitPath plots the active craft's live Keplerian ellipse into
// the chase-cam scene, matching the orbit-map screens' render so the
// orbit reads identically whether the player is in ViewLaunch or a
// cardinal/tilted orbit view. The launch canvas already works in the
// primary-relative frame (body at bodyCentre = origin, craft at
// craft.State.R), and `el` is derived from the same primary-relative
// state vectors, so the offset is bodyCentre and the body-occlusion
// anchor is bodyCentre too — identical to orbit.go's primary-frame
// call once that screen translates into the system frame.
//
// Gating mirrors orbit.go: only bound (a > 0), numerically valid
// orbits whose apoapsis projects to ≥ minOrbitPixels render, and the
// Landed skip matches the orbit screen's activeCraftElements ok=false
// — a vessel co-rotating with the surface has a degenerate ellipse
// (apoapsis ≈ body radius) that clears the pixel gate at launch zoom
// and would paint a phantom arc through the planet. The orbit fades in
// as the ascent builds real orbital velocity and persists through a
// descent until touchdown clears it, the same as the map view shows.
// drawTargetOrbitPath draws the targeted vessel's orbit in TARGET green when
// it shares the active vessel's primary, the launch view's twin of the map's
// target ellipse (playtest 2026-10-07: in the launch view the target's orbit
// was not drawn at all). Real class like your own orbit; the colour is what
// tells them apart.
func (v *LaunchView) drawTargetOrbitPath(w *sim.World, craft *spacecraft.Spacecraft, bodyCentre orbital.Vec3) {
	tgt, _, ok := w.ResolveTargetCraft()
	if !ok || tgt == nil || tgt == craft || tgt.Landed || tgt.Primary.ID != craft.Primary.ID {
		return
	}
	el := orbital.ElementsFromState(tgt.State.R, tgt.State.V, tgt.Primary.GravitationalParameter())
	scale := v.canvas.Scale()
	if !(el.A > 0) || el.E >= 1 || math.IsNaN(el.A) || math.IsInf(el.A, 0) || el.Apoapsis()*scale < minOrbitPixels {
		return
	}
	v.canvas.DrawEllipseClass(el, bodyCentre, 360, widgets.ClassReal, bodyCentre, launchOcclusionPxR(tgt.Primary, scale), render.ColorTarget)
}

// launchOcclusionPxR is the body's TRUE pixel radius, the size the launch
// view's ground and sky (FillHorizonBands) are drawn at, for hiding an
// orbit's far side behind it. BodyPixelRadius caps at the canvas reach,
// which is right for the map's disk fill but here left a ring of far-side
// arc between the cap and the real horizon; the ground's colour used to
// outvote it, and once lines won their cells over the ground (2026-10-10)
// the target's far side showed through the ground as a dotted line.
func launchOcclusionPxR(b bodies.CelestialBody, scale float64) int {
	return int(math.Round(b.RadiusMeters() * scale))
}

func (v *LaunchView) drawOrbitPath(craft *spacecraft.Spacecraft, bodyCentre orbital.Vec3, faint bool) {
	if craft.Landed {
		return
	}
	mu := craft.Primary.GravitationalParameter()
	el := orbital.ElementsFromState(craft.State.R, craft.State.V, mu)
	scale := v.canvas.Scale()
	if !(el.A > 0) || math.IsNaN(el.A) || math.IsInf(el.A, 0) || el.Apoapsis()*scale < minOrbitPixels {
		return
	}
	primaryPxR := launchOcclusionPxR(craft.Primary, scale)
	// Real class, bright (ADR 0041 §2) — same treatment as the orbit map's
	// own-craft ellipse.
	class, col := widgets.ClassReal, render.ColorCurrentOrbit
	if faint {
		class, col = widgets.ClassScenery, render.ColorDim
	}
	v.canvas.DrawEllipseClass(el, bodyCentre, 360, class, bodyCentre, primaryPxR, col)
	peri := bodyCentre.Add(orbital.PositionAtTrueAnomaly(el, 0))
	apo := bodyCentre.Add(orbital.PositionAtTrueAnomaly(el, math.Pi))
	// Unified single-glyph apsis markers (ADR 0020) — same ▼/▲ as the
	// orbit map, replacing the FillDisk blobs.
	if !v.canvas.IsBehindBody(peri, bodyCentre, primaryPxR) {
		drawMarker(v.canvas, peri, render.MarkerPeriapsis, render.MarkerNominal, "", widgets.CellTag{})
	}
	if !v.canvas.IsBehindBody(apo, bodyCentre, primaryPxR) {
		drawMarker(v.canvas, apo, render.MarkerApoapsis, render.MarkerNominal, "", widgets.CellTag{})
	}
}

// drawDescentArc inks the predicted path down to the ground plus the
// impact point where it lands (ADR 0043 §3 / issue #348).
//
// The arc is ClassPlanned — dashed — because it is a PLAN, not a live
// orbit: the consequence of flying the current state without further
// input (ADR 0041 §2's line-style vocabulary, PR #353). Colour is the
// separate, semantic axis: planned-cyan normally, alert-red once the
// burn margin says this descent can no longer be stopped, so the whole
// line carries the alarm rather than only the four-character label in
// the corridor chip.
//
// The impact marker is depth-culled by the same near-hemisphere test the
// pad and tower use — a contact point on the far side of the body would
// otherwise draw straight through the planet.
func (v *LaunchView) drawDescentArc(bodyCentre, camFromBody orbital.Vec3, dc sim.DescentCorridor) {
	if len(dc.Impact.GroundPath) < 2 {
		return
	}
	alarm := dc.Margin.State == sim.MarginInsufficient
	arcColor := render.ColorPredictedPath
	if alarm {
		arcColor = render.ColorAlert
	}
	pts := make([]orbital.Vec3, len(dc.Impact.GroundPath))
	for i, p := range dc.Impact.GroundPath {
		pts[i] = bodyCentre.Add(p)
	}
	v.canvas.PlotPolylineClass(pts, arcColor, widgets.ClassPlanned)

	if !isNearHemisphere(dc.Impact.GroundPoint, camFromBody) {
		return
	}
	state := render.MarkerNominal
	if alarm {
		state = render.MarkerAlarm
	}
	drawMarker(v.canvas, bodyCentre.Add(dc.Impact.GroundPoint), render.MarkerImpact, state, "", widgets.CellTag{})
}

// secondsToDuration converts a float64 seconds reading (sim.BurnAtCue /
// sim.PoweredStopPrediction both use float64 seconds, not time.Duration,
// since they're arithmetic results from an integration loop) into a
// time.Duration for the readout package's duration formatters.
func secondsToDuration(s float64) time.Duration {
	if s < 0 {
		s = 0
	}
	return time.Duration(s * float64(time.Second))
}

// drawAscentArc inks the predicted path ahead of a climbing vessel (ADR
// 0043 §3 / issue #348) — the ascent mirror of drawDescentArc. ClassPlanned
// (dashed): a PLAN, not a live orbit (ADR 0041 §2, PR #353), same
// treatment as the descent arc. Unlike the descent arc there's no
// alarm/margin state to promote the colour with — an ascent has nothing
// analogous to "can this stop in time" — so the arc is always the plain
// planned-cyan.
//
// Nothing here needs to detect "the path exits the view" or "the vessel
// reaches orbit" explicitly: the canvas's own segment clipping
// (walkPixelDashSegment / clipSegmentToCanvas) already bounds the drawn
// run to what's on-screen, and sim.PredictAscentPath already returns a
// path capped to the ascent horizon whether or not it ever finds ground
// contact.
func (v *LaunchView) drawAscentArc(bodyCentre orbital.Vec3, arc sim.AscentPath) {
	if len(arc.GroundPath) < 2 {
		return
	}
	pts := make([]orbital.Vec3, len(arc.GroundPath))
	for i, p := range arc.GroundPath {
		pts[i] = bodyCentre.Add(p)
	}
	v.canvas.PlotPolylineClass(pts, render.ColorPredictedPath, widgets.ClassPlanned)
}

// ascentMarkerStubPx is the stub length, in canvas sub-pixels, each
// attitude vector extends from the sprite (issue #348 §3). In the same
// units drawRCSPuffs uses for its own short direction indicators
// (puffStep = 5 sub-pixels) — bumped slightly so the nose/prograde
// divergence during a gravity turn reads as two separated stubs rather
// than overlapping dots at small pitch angles.
const ascentMarkerStubPx = 6.0

// drawAscentAttitudeMarkers plots the nose and prograde vector stubs from
// the active vessel's screen position (ADR 0043 §3 / issue #348): a
// gravity turn is exactly the story of these two directions drifting
// apart and then converging again near MECO, and putting them right on
// the sprite makes that story readable without reading the corner
// navball. Colors reuse the navball's own vocabulary
// (render.ColorNavballMarkerNoseFront / ColorNavballMarkerPrograde) so
// "nose" and "prograde" mean the same hue everywhere in the UI.
func (v *LaunchView) drawAscentAttitudeMarkers(vec sim.AttitudeVectors, anchorWorld orbital.Vec3, scaleMPerPx float64) {
	if scaleMPerPx <= 0 || vec.NoseDir.Norm() == 0 || vec.ProgradeDir.Norm() == 0 {
		return
	}
	step := ascentMarkerStubPx * scaleMPerPx
	v.canvas.PlotDenseLineColored(anchorWorld, anchorWorld.Add(vec.NoseDir.Scale(step)), render.ColorNavballMarkerNoseFront, 1)
	v.canvas.PlotDenseLineColored(anchorWorld, anchorWorld.Add(vec.ProgradeDir.Scale(step)), render.ColorNavballMarkerPrograde, 1)
}

// airScaleRows is the number of altitude bands the air scale divides the
// atmosphere into (ADR 0051 decision 8, slice 4 item 3). The retired
// ATMOSPHERE box used 6 (all it had room for); drawn into the picture
// instead of a box there is no such ceiling, so this matches the ADR
// audit's own historical measurement of the in-picture ladder (P-11,
// P-14: "a 16-row scale") for the same reason: enough rows to place the
// current-altitude and max-Q marks distinctly with headroom to spare.
const airScaleRows = 16

// Glyphs for the air scale: the vessel's current band, the band the
// peak-Q-so-far was measured in, and a bare tick for every other band.
// Single-cell, no wide/combining runes (SetCellLabel writes one rune per
// cell, so a double-width glyph here would land half in the next cell).
const (
	ascentQBandCraftGlyph = "▶"
	ascentQBandMaxQGlyph  = "✕"
	ascentQBandTickGlyph  = "│"
)

// qBandRowIndex maps an altitude within [0, cutoffM] onto one of `rows`
// bands, top row 0 = cutoffM (the atmosphere's outer edge), bottom row
// rows-1 = the ground. Altitudes outside the range clamp to the nearest
// edge — a vessel already well clear of the atmosphere still reads at
// the top row rather than an undefined or out-of-range index.
func qBandRowIndex(altM, cutoffM float64, rows int) int {
	if cutoffM <= 0 || rows <= 0 {
		return 0
	}
	frac := altM / cutoffM
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	idx := int((1 - frac) * float64(rows))
	if idx >= rows {
		idx = rows - 1
	}
	if idx < 0 {
		idx = 0
	}
	return idx
}

// airScaleColumnBound returns the canvas column the air scale's own
// marker column must sit at or left of, so it never touches NAVIGATION
// or TARGET (ADR 0051 decision 8, item 3: "must not paint over the
// instrument boxes"). Each of those two boxes is independently
// right-aligned by composeChips (cornerTopRight, atCol = cCols-bw), and
// their widths vary by phase (NAVIGATION 51 to 73 columns; TARGET a
// steadier ~60), so the bound is measured fresh every frame against
// whichever is currently widest rather than a fixed historical column
// (the ADR audit's own "column 78" was measured against one 58-wide
// case, not the 71-to-73-wide range decision 15's plan: row can reach).
// Returns cCols-1 (effectively "no constraint") when hudSource is nil,
// since there is then nothing to measure against and nothing to protect
// (composeChips itself never runs).
func (v *LaunchView) airScaleColumnBound(w *sim.World, cCols int) int {
	if v.hudSource == nil {
		return cCols - 1
	}
	widest := 0
	for _, lines := range [][]string{v.hudSource.buildNavigationBox(w), v.hudSource.buildTargetBox(w)} {
		_, contentW := padChipBlock(lines)
		if bw := contentW + 2; bw > widest { // +2: the border padChipBlock's caller wraps every chip in
			widest = bw
		}
	}
	if w := chipTierRight.outerWidth(); w > widest { // composeChips draws the pair at the tier width (W1)
		widest = w
	}
	bound := cCols - widest - 1 // one column of clearance, matching the ADR's own "one column clear"
	if bound < 1 {
		bound = 1
	}
	return bound
}

// airScaleLabelLeftBound returns the leftmost column an air-scale label
// may start at without reaching into the left stack's own boxes (review
// finding 4, 2026-09-25). airScaleColumnBound above only ever cleared
// NAVIGATION and TARGET on the right; nothing cleared PROPELLANT or
// GUIDANCE on the left, so a 17-cell max-Q label ("10.00 km (max Q) ")
// starting close to a narrow marker column could begin well inside one
// of them. Measured the same way as the right bound: the widest of
// ENGINE, PROPELLANT and GUIDANCE (the boxes whose rows the scale's
// upper bands actually share at the Design Size), plus one column of
// clearance. Returns 0 (no constraint) when hudSource is nil, matching
// airScaleColumnBound's own nil-safety.
func (v *LaunchView) airScaleLabelLeftBound(w *sim.World) int {
	if v.hudSource == nil {
		return 0
	}
	widest := 0
	for _, lines := range [][]string{v.hudSource.buildEngineBox(w), v.hudSource.buildPropellantBox(w), v.hudSource.buildGuidanceBox(w)} {
		_, contentW := padChipBlock(lines)
		if bw := contentW + 2; bw > widest {
			widest = bw
		}
	}
	if w := chipTierTopLeft.outerWidth(); w > widest { // composeChips draws the top three at the tier width (W1)
		widest = w
	}
	return widest + 1
}

// drawAscentAirScale paints the atmosphere ladder directly into the
// horizon picture (ADR 0051 decision 8, slice 4 item 3), replacing the
// retired ATMOSPHERE box: a vertical scale along the right edge of the
// picture from the top of the air down to the ground, the vessel's own
// glyph tracking its current altitude, and a mark at the peak-Q altitude
// measured so far this session. Reuses qBandRowIndex's altitude-to-row
// mapping verbatim (the retired box's own row math), so a given altitude
// lands on the same row whether or not the box ever existed. See
// sim.AscentQBand's doc comment for why the mark is "the peak measured
// so far" rather than a forecast eventual peak.
//
// markerCol is the scale's own column (ticks/glyphs); labels are written
// to its left via SetCellLabel, ending one cell before markerCol so the
// text never collides with the marker itself. topRow is the screen row
// the scale's first (highest-altitude) band starts at.
func (v *LaunchView) drawAscentAirScale(qb sim.AscentQBand, markerCol, topRow, leftBound int) {
	if markerCol < 0 {
		return
	}
	curRow := qBandRowIndex(qb.CurrentAltM, qb.AtmosphereDepthM, airScaleRows)
	maxRow := -1
	if qb.HasMaxQ {
		maxRow = qBandRowIndex(qb.MaxQAltM, qb.AtmosphereDepthM, airScaleRows)
	}
	for i := 0; i < airScaleRows; i++ {
		row := topRow + i
		glyph, label := ascentQBandTickGlyph, ""
		switch {
		case i == curRow && i == maxRow:
			glyph, label = ascentQBandCraftGlyph, readout.Distance(qb.CurrentAltM)+" (max Q) "
		case i == curRow:
			glyph, label = ascentQBandCraftGlyph, readout.Distance(qb.CurrentAltM)+" "
		case i == maxRow:
			glyph, label = ascentQBandMaxQGlyph, readout.Distance(qb.MaxQAltM)+" (max Q) "
		case i == 0:
			glyph, label = "┬", readout.Distance(qb.AtmosphereDepthM)+" "
		case i == airScaleRows-1:
			glyph, label = "┴", "0 m "
		}
		if label != "" {
			label = fitAirScaleLabel(label, markerCol, leftBound)
		}
		if v.hulls.covers(v.canvas, row, markerCol, markerCol) {
			continue
		}
		if label != "" && !v.hulls.covers(v.canvas, row, markerCol-lipgloss.Width(label), markerCol) {
			v.canvas.SetCellLabel(markerCol-lipgloss.Width(label), row, label)
		}
		v.canvas.SetCellLabel(markerCol, row, glyph)
	}
}

// fitAirScaleLabel shortens or drops an air-scale row label that would
// otherwise start left of leftBound, reaching into the left instrument
// stack (review finding 4, 2026-09-25). The max-Q glyph on the scale
// itself already marks the row, so the altitude figure is the first
// thing to give up (it lives in the F1 glossary instead); the label
// drops entirely if even the bare "(max Q) " marker does not fit.
// leftBound == 0 means no constraint (hudSource is nil, nothing to
// protect), matching airScaleLabelLeftBound's own nil-safety.
func fitAirScaleLabel(label string, markerCol, leftBound int) string {
	if leftBound <= 0 || markerCol-lipgloss.Width(label) >= leftBound {
		return label
	}
	if strings.Contains(label, "(max Q)") {
		const short = "(max Q) "
		if markerCol-lipgloss.Width(short) >= leftBound {
			return short
		}
	}
	return ""
}

// (launchOrbitSamples retired by ADR 0042 §3.) The chase-cam used to size
// its own ellipse sample count from the projected orbit circumference,
// because the orbit map's fixed 360 samples scattered at most a handful of
// dots onto the magnified visible arc. That was a second sampling policy
// living beside the map's; the canvas now flattens every ellipse adaptively
// and inks it at a constant on-screen dot spacing, so the magnified view
// fills in from the shared path and drawOrbitPath just passes the map's own
// arguments.

// drawPadMarker plots the launch site as a `+` glyph in ColorAccent
// when the pad is on the camera-facing hemisphere.
func (v *LaunchView) drawPadMarker(w *sim.World, craft *spacecraft.Spacecraft, bodyPos, camFromBody orbital.Vec3) {
	body := craft.Primary
	dir := render.BodyFixedToWorld(body, craft.LaunchLatDeg, craft.LaunchLonDeg, w.Clock.SimTime)
	padFromBody := orbital.Vec3{X: dir.X, Y: dir.Y, Z: dir.Z}.Scale(body.RadiusMeters())
	if !isNearHemisphere(padFromBody, camFromBody) {
		return
	}
	padWorld := bodyPos.Add(padFromBody)
	// Pad accent: ColorPredictedPath (cyan, deliberately not the node colour) distinct from trail dim
	// grey + craft yellow + warning amber. Plan called for an
	// unnamed "ColorAccent"; the palette doesn't have one and
	// cyan reads as "neutral reference marker."
	v.canvas.PlotColored(padWorld, render.ColorPredictedPath)
	v.canvas.SetCellOverlay(padWorld, '+')
}

// vesselSubPixelM (v0.11.5-followup) pins the launch-sprite sub-pixel
// stride to a real-world metre value, so the rocket / bell / legs /
// flame shrink on screen as the chase-cam autozoom grows — same
// precedent as the LUT (lutRowHeightM / lutColWidthM, commit b73c54b).
//
// Pre-followup: drawComposedRocket passed `scale` (m/cell) into
// ComposeLaunchSprite as the per-sub-pixel stride. As altitude grew,
// the autozoom grew, so per-sub-pixel metres scaled with the canvas
// — sprite occupied the same canvas area regardless of zoom. The
// rocket "stayed super huge" through ascent. Pinning to 1.5 m/sub-pixel
// makes the Saturn V silhouette (~56 sub-pixel rows) read at ~84 m
// world height — close to the real Saturn V's 110 m — and the
// canvas projects that fixed world height through the autozoom
// (px/m = 1 / scale) so the rocket gets smaller as altitude grows.
const vesselSubPixelM = 1.5

// launchTowerColor is the launch tower's: a cool slate, apart in hue from every
// vessel body (issue #424 / ADR 0048 section 4).
const launchTowerColor = render.Color("#6E7C8C")

// The tower's size: the stylised 60 m by 8 m it has always had (half the real
// LC-39A's height), now standing towerGapM east of the pad, clear of a Saturn
// V's 9.6 m fins.
const (
	towerHeightM = 60.0
	towerWidthM  = 8.0
	towerGapM    = 12.0
	towerDeckM   = 7.5
	// padMarkerTowerDots is how small the tower gets before the pad's cross
	// takes over: two cells.
	padMarkerTowerDots = 8.0
)

// launchTower is the tower as a frame of two legs, a deck every towerDeckM and a
// cross brace between decks, so the sky shows through. X is up, Y east.
var launchTower = func() (h turnedHull) {
	bar := func(x0, y0, x1, y1 float64) {
		a := orbital.Vec3{X: x0, Y: towerGapM + y0}
		d := orbital.Vec3{X: x1, Y: towerGapM + y1}.Sub(a)
		h.rounds = append(h.rounds, hullRound{base: a, axis: d.Unit(), lenM: d.Norm(), r0: 0.3, r1: 0.3, color: launchTowerColor, thin: true})
	}
	bar(0, 0, towerHeightM, 0)
	bar(0, towerWidthM, towerHeightM, towerWidthM)
	for x, left := 0.0, true; x < towerHeightM; x, left = x+towerDeckM, !left {
		bar(x+towerDeckM, 0, x+towerDeckM, towerWidthM)
		if left {
			bar(x, 0, x+towerDeckM, towerWidthM)
		} else {
			bar(x, towerWidthM, x+towerDeckM, 0)
		}
	}
	return h
}()

// drawLaunchTower draws the tower beside the active vessel's launch site, fixed
// to the ground.
func (v *LaunchView) drawLaunchTower(w *sim.World, craft *spacecraft.Spacecraft, bodyPos, sun orbital.Vec3) {
	body := craft.Primary
	dir := render.BodyFixedToWorld(body, craft.LaunchLatDeg, craft.LaunchLonDeg, w.Clock.SimTime)
	up := orbital.Vec3{X: dir.X, Y: dir.Y, Z: dir.Z}
	pad := up.Scale(body.RadiusMeters())
	e := render.BodyFrameEast(body, render.Vec3{X: pad.X, Y: pad.Y, Z: pad.Z})
	east := orbital.Vec3{X: e.X, Y: e.Y, Z: e.Z}
	v.hulls.open = true
	v.hulls.draw(v.canvas, &launchTower, bodyPos.Add(pad), up, east, up.Cross(east), sun, widgets.CellTag{Area: true})
	v.hulls.open = false
}

// Canvas cell pixel dimensions — mirrors widgets.Canvas.Resize, which
// allocates `cols*2 × rows*4` braille pixels. Local copies so the
// screen layer doesn't reach into widgets for constants that don't
// shift release-to-release. If widgets changes its braille mapping,
// this constant changes with it.
const (
	canvasCellPxW = 2
	canvasCellPxH = 4
)

// drawSOICraft renders every craft in the active craft's SOI other
// than the active itself, so dropped stages (passive Spacecraft spawned
// on decouple, v0.9.1+) and sister vessels become visible during the
// launch session. Filter is `c.Primary == active.Primary`; depth-cull
// via the same near-hemisphere check the pad marker / tower use; canvas
// bounds handle the off-frame case via Project's ok=false return inside
// SetCellOverlay. No age or distance cull (Slice 2 grill resolution).
//
// Each is its turned hull like your own vessel, or its glyph while that is too
// small. Your Target keeps a green glyph over its nose, so it still reads in
// TARGET green (playtest 2026-10-07).
func (v *LaunchView) drawSOICraft(w *sim.World, active *spacecraft.Spacecraft, bodyPos, camFromBody, sun orbital.Vec3) {
	targetIdx := -1
	if _, idx, ok := w.ResolveTargetCraft(); ok {
		targetIdx = idx
	}
	for i, c := range w.Crafts {
		if c == nil || c == active {
			continue
		}
		// Bodies compare by value; the loaded catalog round-trips
		// pointer-equal copies, so a simple field comparison suffices.
		if c.Primary.ID != active.Primary.ID {
			continue
		}
		fromBody := c.State.R // primary-relative (same frame as camFromBody)
		if !isNearHemisphere(fromBody, camFromBody) {
			continue
		}
		cellWorld := bodyPos.Add(fromBody)
		glyph := '·'
		for _, r := range c.Glyph {
			glyph = r
			break
		}
		if h, ok := turnedHullAt(c, v.canvas.Scale(), launchFlamePulse()); ok && v.drawHull(&h, c, cellWorld, sun) {
			if i == targetIdx {
				ax, side, _, _ := hullAxes(c)
				nose := cellWorld.Add(ax.Scale(h.hi.X + targetGlyphGapDots/v.canvas.Scale())).Add(side.Scale(h.middle().Y))
				v.canvas.SetCellOverlayColored(nose, glyph, lipgloss.Color(string(render.ColorTarget)))
			}
			continue
		}
		if i == targetIdx {
			v.canvas.PlotColored(cellWorld, render.ColorTarget)
			v.canvas.SetCellOverlayColored(cellWorld, glyph, lipgloss.Color(string(render.ColorTarget)))
			continue
		}
		v.canvas.PlotColored(cellWorld, render.ColorDim)
		v.canvas.SetCellOverlay(cellWorld, glyph)
	}
}

// targetGlyphGapDots is how far over its nose a Target's green glyph stands.
const targetGlyphGapDots = 6

// drawTrail re-projects each TrailPoint via BodyFixedToWorld at the
// CURRENT sim-time so the trail visibly rotates with the body. Same
// near-hemisphere depth check as the pad marker.
func (v *LaunchView) drawTrail(w *sim.World, body bodies.CelestialBody, bodyPos, camFromBody orbital.Vec3) {
	radius := body.RadiusMeters()
	for _, p := range w.LaunchTrail {
		dir := render.BodyFixedToWorld(body, p.LatDeg, p.LonDeg, w.Clock.SimTime)
		rMag := radius + p.AltM
		ptFromBody := orbital.Vec3{X: dir.X, Y: dir.Y, Z: dir.Z}.Scale(rMag)
		if !isNearHemisphere(ptFromBody, camFromBody) {
			continue
		}
		v.canvas.PlotColored(bodyPos.Add(ptFromBody), render.ColorDim)
	}
}

// composeHUDLine assembles the launch-readout strip from the current
// world / craft state. Returns an empty string when there's no active
// craft (the overlay no-ops, leaving the canvas's bottom row alone).
func (v *LaunchView) composeHUDLine(w *sim.World, c *spacecraft.Spacecraft) string {
	if c == nil {
		return ""
	}
	// #427 / ADR 0048 §3: the pad's call to action. Landed with the
	// engine off is exactly the silent state the review found — no
	// ignite prompt, no mention of `b`, no countdown, no throttle cue
	// anywhere. Replaces the T+/vert/downrange/Q line rather than sitting
	// beside it: pre-ignition every one of those numbers reads a flat
	// zero (TestFormatLaunchHUDPadIdle), so the line was noise standing
	// in the way of the one thing that actually matters here. The
	// moment ignition clears Landed (StartManualBurn, synchronously —
	// no tick delay) this line reverts to the real telemetry.
	if c.Landed && c.ManualBurn == nil && c.ActiveBurn == nil {
		return v.theme.Primary.Render("[b] ignite · [space] stage · [z/x] throttle")
	}
	tPlus := time.Duration(0)
	if met, ok := w.MissionElapsed(); ok { // since liftoff, not since the view opened
		tPlus = met
	} else if w.LaunchSessionActive && !w.LaunchT0.IsZero() {
		tPlus = w.Clock.SimTime.Sub(w.LaunchT0)
	}
	downrange := -1.0 // no launch site: formatLaunchHUD omits the field (#611)
	if c.HasLaunchSite {
		downrange = greatCircleDistanceM(c.Primary, c.LaunchLatDeg, c.LaunchLonDeg, c, w.Clock.SimTime)
	}
	q := dynamicPressurePa(c)
	return formatLaunchHUD(tPlus, downrange, q, w.LaunchMaxQ, v.launchOrbitReadyBadge(c))
}

// launchOrbitReadyBadge (ADR 0051 slice 4 item 2, re-grill Q6): the same
// gate as NAVIGATION's title badge (isSubOrbitalClimb + apoapsis above
// sim.OrbitFloorForCraft), rendered in the identical style, so the map
// and the LAUNCH strip can never disagree about when the cue lights.
// Returns "" while the cue does not apply this frame.
func (v *LaunchView) launchOrbitReadyBadge(c *spacecraft.Spacecraft) string {
	if !OrbitReadyCue(c) {
		return ""
	}
	orbitReadyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#3DDC84")).Bold(true)
	return orbitReadyStyle.Render("● ORBIT READY [p c]")
}

// greatCircleDistanceM returns the great-circle distance over the
// body's surface from the launch site (lat0, lon0) to the craft's
// current sub-craft point. Requires `simTime` because WorldToBodyFixed
// is rotation-phase-aware: passing the zero-value time computes the
// sub-craft point at year 0001, which puts the rotation phase
// arbitrarily far from the real value (verification surfaced a
// ~4600 km phantom downrange from the J2000 epoch mismatch). Returns
// 0 when the craft has no valid sub-craft direction.
func greatCircleDistanceM(body bodies.CelestialBody, lat0Deg, lon0Deg float64, c *spacecraft.Spacecraft, simTime time.Time) float64 {
	if c == nil {
		return 0
	}
	r := c.State.R
	rNorm := r.Norm()
	if rNorm == 0 {
		return 0
	}
	rUnit := r.Scale(1.0 / rNorm)
	latDeg, lonDeg := render.WorldToBodyFixed(body, render.Vec3{X: rUnit.X, Y: rUnit.Y, Z: rUnit.Z}, simTime)
	lat0 := lat0Deg * math.Pi / 180.0
	lat1 := latDeg * math.Pi / 180.0
	dLon := (lonDeg - lon0Deg) * math.Pi / 180.0
	a := math.Sin((lat1-lat0)/2)*math.Sin((lat1-lat0)/2) +
		math.Cos(lat0)*math.Cos(lat1)*math.Sin(dLon/2)*math.Sin(dLon/2)
	c2 := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return body.RadiusMeters() * c2
}

// dynamicPressurePa returns 0.5·ρ·rel speed squared for the active craft using
// the body's atmosphere and the craft's air-relative velocity (same
// v_rel = v − ω × r the drag integrator uses, so a launchpad-co-
// rotating craft reads Q = 0 not the inertial-speed phantom). Returns
// 0 above the atmosphere cutoff or when the body has no atmosphere.
func dynamicPressurePa(c *spacecraft.Spacecraft) float64 {
	if c == nil || c.Primary.Atmosphere == nil {
		return 0
	}
	alt := c.Altitude()
	atm := c.Primary.Atmosphere
	if alt < 0 || alt > atm.CutoffAltitude {
		return 0
	}
	rho := atm.SurfaceDensity * math.Exp(-alt/atm.ScaleHeight)
	vRel := c.State.V.Sub(physics.AtmosphereOmega(c.Primary).Cross(c.State.R))
	vMag := vRel.Norm()
	return 0.5 * rho * vMag * vMag
}

// overlayHUDStrip replaces the final braille line of the canvas
// string with the HUD strip, preserving the rendered height. Compares
// RUNE counts (display widths), not byte lengths — a braille glyph is
// 3 UTF-8 bytes but one display cell, and padding by byte-length
// inflated the row by ~280 chars at canvas-width 140 (slice-1.7
// playtest bug; lipgloss then padded every other row to match,
// stretching the bordered panel to ~4× its intended width and
// pushing the side HUD off the right of the terminal).
func overlayHUDStrip(canvasStr, hud string) string {
	if hud == "" {
		return canvasStr
	}
	idx := strings.LastIndex(canvasStr, "\n")
	if idx < 0 {
		return hud
	}
	// displayWidth strips ANSI escape sequences before counting runes —
	// a fully-coloured canvas row is ~3000 raw chars but ~140 visible
	// cells, and the v0.11 slice-1.7 launch render's HUD strip was
	// getting padded to the inflated raw width, pushing every joined
	// row off the right of the terminal.
	tailWidth := displayWidth(canvasStr[idx+1:])
	// Width is measured with the ANSI stripped (#602): a styled scale bar
	// on this row would otherwise count its escapes as cells and be cut.
	hudRunes := []rune(hud)
	if hw := displayWidth(hud); hw < tailWidth {
		hud = hud + strings.Repeat(" ", tailWidth-hw)
	} else if hw > tailWidth {
		hud = string(hudRunes[:tailWidth])
	}
	return canvasStr[:idx+1] + hud
}

// drawTargetSiteMarks draws the targeted site in the chase view (ADR 0067 P26):
// the landing view's ⚑ (and ⌖ where the computer's site differs), in TARGET
// green, depth-culled like the pad. Nothing with no site targeted; other
// flags stay on the map.
func (v *LaunchView) drawTargetSiteMarks(w *sim.World, bodyPos, camFromBody orbital.Vec3) {
	if w.Target.Kind != sim.TargetSite {
		return
	}
	st, ok := w.ProximityState()
	if !ok || !st.Surface {
		return
	}
	primaryPos := w.BodyPosition(w.ActiveCraft().Primary)
	flag, cs := st.TargetWorld.Sub(primaryPos), computerSiteWorld(st).Sub(primaryPos)
	if !isNearHemisphere(flag, camFromBody) {
		return
	}
	differs := cs.Sub(flag).Norm() > 0.5
	if differs {
		v.canvas.SetCellOverlayColored(bodyPos.Add(cs), computerSiteGlyph, lipgloss.Color(string(render.ColorTarget)))
	}
	if flagRevealed(differs, st.RangeM) { // the landing view's reveal rule
		cell := v.canvas.Basis().X.Scale(2 / v.canvas.Scale())
		if vShipSea(w) && shipDeckM*v.canvas.Scale() > shipDeckMarkDots {
			up, toEye := flag.Unit(), v.canvas.Basis().DepthAxis()
			// Lit from the eye: in the Sun's light its side is black.
			v.hulls.draw(v.canvas, &shipDeck, bodyPos.Add(flag), up, v.canvas.Basis().X, toEye, toEye, widgets.CellTag{Area: true})
			flag = flag.Add(up.Scale(canvasCellPxH / 2 / v.canvas.Scale())) // the flag stands on the deck
		} else if vShipSea(w) { // too small: one cell either side of the flag along the screen's horizontal
			for _, d := range []orbital.Vec3{flag.Sub(cell), flag.Add(cell)} {
				v.canvas.SetCellOverlayColored(bodyPos.Add(d), landingDeckGlyph, lipgloss.Color(string(render.ColorTarget)))
			}
		}
		v.canvas.SetCellOverlayColored(bodyPos.Add(flag), flagGlyph, lipgloss.Color(string(render.ColorTarget)))
	}
}

// A drone ship's deck is about 91 by 52 m. The view is side on, so it is always
// the long side: a booster that counts as landed (43 m) stands on it. Its top is
// the ground the vessel stands on.
const (
	shipDeckM     = 91.0
	shipDeckHighM = 5.0
	// shipDeckMarkDots is the width of the ▄⚑▄ that stands for a deck no wider.
	shipDeckMarkDots = 6.0
	shipDeckColor    = render.Color("#59626D")
)

// shipDeck is the deck's side, facing the eye. X is up, Y along the screen.
var shipDeck = turnedHull{plates: []hullPlate{{
	mid:   orbital.Vec3{X: -shipDeckHighM / 2},
	u:     orbital.Vec3{Y: shipDeckM / 2},
	v:     orbital.Vec3{X: shipDeckHighM / 2},
	color: shipDeckColor,
}}}

// shipSeaNear is when the V view shows sea: the aimed site is a drone ship and
// the vessel is within the flag-reveal range of it (boundary included), the
// game's own "you are at the site" distance. A climb whose LZ is a ship sits
// 600+ km off, so the pad stays land.
func shipSeaNear(onShip bool, rangeM float64) bool {
	return onShip && rangeM <= sim.SiteRevealRangeM
}

// vShipSea reports shipSeaNear for the world's aimed site on the body you are over.
func vShipSea(w *sim.World) bool {
	st, ok := w.ProximityState()
	return ok && st.Surface && shipSeaNear(landingOnShip(w), st.RangeM)
}

// frameExact is the rounded border lipgloss draws round a block whose lines
// are all exactly innerCols cells wide (the canvas string: Canvas.String and
// overlayStyledBlock both guarantee it), without measuring any of them.
// lipgloss's Border().Render width-measures every cell through uniseg, which
// was 47% of an idle orbit frame.
func frameExact(content string, innerCols int, borderFg color.Color) string {
	st := lipgloss.NewStyle().Foreground(borderFg)
	edge := st.Render("│")
	var b strings.Builder
	b.Grow(len(content) + (strings.Count(content, "\n")+3)*(2*len(edge)+1) + 8*innerCols)
	b.WriteString(st.Render("╭" + strings.Repeat("─", innerCols) + "╮"))
	for len(content) > 0 || b.Len() == 0 {
		line := content
		if i := strings.IndexByte(content, '\n'); i >= 0 {
			line, content = content[:i], content[i+1:]
		} else {
			content = ""
		}
		b.WriteByte('\n')
		b.WriteString(edge)
		b.WriteString(line)
		b.WriteString(edge)
	}
	b.WriteByte('\n')
	b.WriteString(st.Render("╰" + strings.Repeat("─", innerCols) + "╯"))
	return b.String()
}
