// Package screens implements the individual tea.Model screens composed by
// tui.App: OrbitView (C8), BodyInfo (C9), Maneuver (C20), Help (C9).
package screens

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// Theme is the subset of styles OrbitView needs. Passed in from tui.App.
type Theme struct {
	Primary, Warning, Alert, Dim, HUDBox, Footer, Title lipgloss.Style
}

// OrbitView renders the system's bodies, orbit lines, and a right-side HUD.
// Phase 0 — no spacecraft yet; C16 will add a glyph + augmented HUD.
type OrbitView struct {
	canvas *widgets.Canvas
	theme  Theme

	// lastSystemIdx + lastFocus + lastViewMode track the framing context
	// the canvas was last fit to, so we re-FitTo only at a Framing Event
	// (ADR 0021 A: Focus change, ViewMode change, System switch — plus a
	// resize, which invalidates the pixel geometry). Ambient sim-state
	// changes (a pass appearing or vanishing, an approach closing) never
	// move the camera. Per-frame center *tracking* of the focused object
	// continues below — that is what Focus means — but the fit is written
	// exactly once per event, then owned by the player.
	//
	// Render also diffs these against the incoming World state to tell a
	// real Framing Event (one of these fields actually changed) apart from
	// a bare resize (none of them changed, only !fitted is true) — Zoom
	// Memory (ADR 0042) only restores/resets userZoom on the former; a
	// resize refits baseScale but always keeps the multiplier.
	lastSystemIdx int
	lastFocus     sim.Focus
	lastViewMode  sim.ViewMode
	fitted        bool

	// lastCraftHere completes the framing context (#310). Losing the craft
	// you are focused on changes the framing as surely as changing focus
	// does, but Focus.Kind stays FocusCraft, so none of the fields above
	// move: the centre — recomputed every frame — snapped to the system
	// origin while the scale stayed at the craft's old alt×3 fit, which in
	// Sol is the Sun at hard magnification with no explanation. Tracking
	// craft visibility makes losing (or regaining) it a Framing Event, so
	// FocusZoomRadius' system-wide fall-through actually runs.
	lastCraftHere bool

	// The Centerline scope (ADR 0055 A1): cl is the disc's canvas, clStepM
	// the width step it ranged to (0 = re-range on the next frame).
	cl      *widgets.Canvas
	clStepM float64

	// The landing view's OVERHEAD inset (ADR 0067 P17): ov is its canvas, ovAlong
	// / ovAcross the ladder indexes it ranged to (-1 = re-range on the next frame).
	ov                *widgets.Canvas
	ovAlong, ovAcross int
	ovRanged          bool

	// baseScale is the auto-fit pixels-per-meter the Framing-Event fit
	// last computed (FocusZoomRadius). userZoom is the player's manual
	// `+`/`-` multiplier on top of it: the on-screen scale is
	// baseScale × userZoom, re-applied every frame (v0.18.2 mechanism).
	// baseScale only changes at a Framing Event, so on a steady focus
	// manual zoom persists indefinitely. Per Zoom Memory (ADR 0042,
	// amending ADR 0021's original "userZoom resets to 1.0 at every
	// Framing Event" rule): a real Framing Event restores the multiplier
	// this focus target last used (or 1.0 on a first visit), and a bare
	// resize never touches userZoom at all — see zoomMemory below and the
	// contextChanged guard in Render.
	baseScale float64
	userZoom  float64
	// hulls draws the turned hulls (ADR 0080).
	hulls hullPainter
	// openScale, when set, is the scale (pixels per metre) the next
	// Framing Event opens at instead of its fit; used once (OpenAtScale).
	openScale float64

	// zoomMemory persists the manual zoom multiplier the player last set
	// at each focus target visited this session (ADR 0042). Keyed by
	// zoomMemoryKey — sim.Focus is already the comparable identity the
	// Framing-Event guard above uses (lastFocus), extended with SystemIdx
	// because Focus.BodyIdx is only unique within one system's Bodies
	// slice (index 3 in Sol and index 3 in Lumen are different bodies).
	// Session-only: never persisted to the save file, never bumps the
	// save schema. Written by setUserZoom, read at each real Framing
	// Event (not a bare resize) in Render.
	zoomMemory map[zoomMemoryKey]float64

	// zoomSlot is the Zoom Memory slot currently on screen — the map's
	// (system, focus) or Proximity View's (system, target). Written by
	// whichever Framing-Event block ran; read by setUserZoom so a `+`/`-`
	// press records against the thing the player is actually looking at.
	zoomSlot zoomMemoryKey

	// mapPanOffset / mapPanSaved park the map's Pan across a jump into
	// Proximity View (ADR 0043). The jump key is a TOGGLE — press again
	// and the map must come back exactly as it was left — but a ViewMode
	// change is a Framing Event, and Framing Events clear the pan. Zoom
	// survives the round trip on its own (Proximity keeps a separate Zoom
	// Memory namespace, so the map's multiplier is simply restored from
	// its own slot); pan has no memory map to restore from, so it is
	// stashed here on the way in and put back on the way out.
	mapPanOffset orbital.Vec3
	mapPanSaved  bool

	// The chase view's direction of travel: the bearing (radians from north) it
	// last looked along for chaseCraft, and whether that came from real travel.
	// See chaseHeading.
	chaseCraft     *spacecraft.Spacecraft
	chaseBearing   float64
	chaseTravelled bool

	// proxOwnSpriteShown / proxTargetSpriteShown latch the Proximity
	// View glyph→hull-sprite transition (issue #348 §1) per vessel, so
	// the picture doesn't flicker between the two right at the switch
	// point: entering the sprite state takes a taller silhouette than
	// leaving it holds onto (see proximitySpriteVisible's hysteresis
	// band, orbit_proximity.go). Kept separate per vessel because a
	// small ghost/craft and a large stack at different ranges don't
	// cross the band together. Session-only render state, reset
	// alongside v.fitted/burnFrozenCenter at every Framing Event so a
	// newly targeted vessel starts from its own measured height rather
	// than inheriting the previous target's latch.
	proxOwnSpriteShown    bool
	proxTargetSpriteShown bool

	// stopArc is this frame's powered-stop arc, set by the landing scene so
	// the OVERHEAD inset reuses it instead of tracing the stop a second time
	// (review-2 L6); stopArcFresh is false until the scene has drawn this frame.
	stopArc      sim.LandingArc
	stopArcOK    bool
	stopArcFresh bool

	// panOffset (ADR 0042, CONTEXT.md "Pan") is the player's ↑↓←→ view
	// offset from the tracked Focus, in world units. Render adds it to
	// FocusPosition() every frame — so the camera keeps tracking a moving
	// Focus, just displaced — and it is purely view state: it never
	// touches Focus or Target. Like userZoom/zoomMemory above, it resets
	// only on a real Framing Event (contextChanged) — a bare resize keeps
	// it, same reasoning as Zoom Memory's resize carve-out: resize isn't a
	// refocus. So `g` (ResetPan) or any refocus snaps the view back onto the tracked
	// object, but resizing the terminal does not.
	panOffset orbital.Vec3

	// burnFrozenCenter pins the canvas center for the duration of an
	// active burn. Captured when ActiveBurn becomes non-nil, cleared
	// when it returns to nil. v0.6.3 fix: focus-on-craft tracks the
	// craft's live position every tick, and during a burn the craft
	// is sweeping through periapsis at km/s — every other element
	// (the selected-body cross, body disks, the live orbit ellipse,
	// apsidal markers) sweeps the opposite direction in screen space,
	// reading as the world rotating around the player. Holding the
	// camera lets the player watch the burn modify the orbit instead.
	burnFrozenCenter *orbital.Vec3

	// burnFrozen{Legs,Arcs,Rings} snapshot the predicted-trajectory LINE
	// geometry — the dashed post-burn orbit (drawNodes legs), the purple
	// SOI-pass arc, and its dotted SOI ring(s) (drawSOIPass) — captured on
	// the last coasting frame and replayed steady while a finite burn fires
	// so the "where am I heading" purple preview doesn't vanish at ignition.
	// It otherwise would: executeDueNodesFor pops the firing node out of
	// c.Nodes (so PredictedLegs / PlannedSOIPass go empty), and a live
	// recompute off the mutating orbit whirls the geometry around the orbit
	// (the original "crosshair circles the orbit and beyond" bug). Holding
	// the pre-burn snapshot keeps the target on-screen — the player watches
	// the live solid ellipse grow to meet it — without reviving the whirl.
	// Markers (Δ node crosshairs, Perilune / SOI Entry-Exit) are NOT frozen:
	// the crosshair whirl was the bug's subject and marker click/label state
	// goes stale once the node is popped. Reset each coasting frame in
	// drawNodes (the first overlay pass), repopulated by both overlay
	// functions. Mirrors burnFrozenCenter's camera pin.
	burnFrozenLegs  []predictLegDraw
	burnFrozenArcs  []frozenArcLine
	burnFrozenRings []bodies.CelestialBody

	// titleBar tracks the column ranges of the right-aligned [Menu]
	// and [Missions] click targets in the title bar (row 0). Set on
	// each Render so HitAt-style hit-tests stay accurate after
	// terminal resizes. v0.7.4+.
	menuColStart, menuColEnd         int
	missionsColStart, missionsColEnd int
	// burnColStart/End track the [»Burn] Auto-Warp button (v0.16 / ADR
	// 0016), set alongside the others each Render.
	burnColStart, burnColEnd int
	// apsisBtns are NAVIGATION's [»] Ap / Pe warp buttons ([0] Ap, [1]
	// Pe) as cell spans inside the box's Ap/Pe content row, set by the
	// last buildNavigationBox; colEnd 0 means no button this frame.
	apsisBtns [2]struct{ colStart, colEnd int }

	// ascentTrend caches last-frame apoapsis for the active craft so
	// the LAUNCH HUD can show a `(climbing)` / `(falling)` / `(steady)`
	// tag — the launch-flight equivalent of v0.9.3's signed
	// closing-rate readout in the TARGET HUD. Re-baselined whenever
	// the active craft pointer changes (ie spawn, cycle, or fuse), so
	// stale entries can't bleed across crafts. v0.9.4+.
	ascentTrendCraft *spacecraft.Spacecraft
	ascentTrendApoM  float64
	ascentTrendTime  time.Time
	// ascentTrendLast is the trend glyph decided for ascentTrendTime,
	// returned as-is by a repeat sample at that same instant instead of
	// being recomputed against dt=0 (review finding 3, 2026-09-25; see
	// navigationApPeCells' doc comment).
	ascentTrendLast string

	// navSub* is a sticky copy of the navball sub-observer (nose
	// direction) point. SAS holding an attitude leaves the resolved
	// nose direction dithering by a fraction of a degree every frame;
	// feeding that raw into NavballString made the whole disk — and
	// every prograde/normal/radial marker on it — jump a cell between
	// frames (the markers "flicker"). We hold the last value and only
	// adopt the new one when the sub-observer point has moved past a
	// great-circle dead-band, so jitter is absorbed while real
	// attitude changes still track within a sub-cell lag. Also
	// subsumes the older equator-flicker fix (horizon cells no longer
	// flip blue↔orange on jitter, since the input no longer jitters).
	// v0.9.6-polish.
	navSubLatDeg, navSubLonDeg float64
	navSubValid                bool

	// navballControls holds the absolute screen-cell hit boxes for
	// the framed navball panel's clickable controls (mode + axis
	// buttons), recomputed each Render. Empty when the panel isn't
	// shown. App-side mouse routing maps a click through
	// HitNavballControl; the dispatch into SAS-hold / NavMode is the
	// follow-up wiring. v0.9.6-polish.
	navballControls []navballControlBox

	// chipRects records the absolute screen-cell rectangle of each Chip
	// composited onto the canvas this frame, so the orbit screen's mouse
	// dispatch can route a click on a Chip (the Nodes chip opens the
	// maneuver screen, ADR 0010). Recomputed every composeChips call.
	chipRects []chipRect

	// nameLabels / nameDropped record the body names the wide-map pass
	// placed or dropped this frame (orbit_names.go); tests and captures read them.
	nameLabels  []nameLabel
	nameDropped []string

	// nameReplays counts chip-layout replays the name pass has run (tests
	// read it to prove the layout cache hits).
	nameReplays int
	// blockedCache* memoise the instrument rectangles the name pass avoids
	// (orbit_names.go blockedByInstruments), keyed on the chip layout shape.
	blockedCache     []cellRect
	blockedCacheKey  uint64
	blockedCacheDecl bool
	blockedCacheOK   bool

	// settings holds the player's per-Chip default-visibility
	// preferences (ADR 0010, v0.13). Defaults to all-on so the screen
	// behaves exactly as pre-0010 until SetSettings pushes a loaded
	// settings.json. Read by the chip render rule (enabled && relevant
	// && !declutter). The launch screen shares this OrbitView as its
	// hudSource, so it inherits the same preferences.
	settings settings.Settings

	// declutter is the transient F2 "hide all overlays" state (slice 4
	// wires the keybinding). While true the chip render rule suppresses
	// every Chip; the slim HUD column is never affected. Not persisted.
	declutter bool

	// predictCache memoizes the inertial node-marker + dashed-leg
	// geometry drawNodes plots, so the SOI-fidelity predictors (ADR 0017,
	// v0.17.2) don't re-run every render frame — the flip to
	// defaultPredictTuning raised the site-A cost to ~10 ms/call and
	// drawNodes ran it per leg per frame. For a coasting craft (drawNodes
	// returns early during a burn) the geometry is a pure function of
	// (active craft, planted nodes, clock); predictRenderKeyAt buckets the
	// clock to a small fraction of the live orbital period, so a paused or
	// low-warp coast reuses the prediction while a high-warp leap busts the
	// bucket each tick. Re-projection / zoom-skip happen at plot time, so
	// camera moves need no recompute. predictCacheComputes counts misses (a
	// test hook). ADR 0017 decision C.
	predictCache         predictRenderCache
	predictCacheComputes int

	// soiPassCache memoizes the live SOI Pass (ADR 0019) the same way
	// predictCache memoizes the node legs: the forward prediction is a
	// pure function of the live craft + clock bucket (node-independent —
	// the Pass is the *unburned* path), so a coast computes it once per
	// quantized-element/clock-bucket change instead of every frame. The
	// apoapsis-reach guard inside LiveSOIPass keeps a stable LEO's miss
	// path cheap; this keeps a real pass off the per-frame hot path.
	soiPassCache         soiPassRenderCache
	soiPassCacheComputes int

	// blinkNow overrides the wall clock behind the vessel blink (tests).
	blinkNow func() time.Time

	// modeBlinkUntil: ENGINE's mode: cell blinks until then (BlinkEngineMode).
	modeBlinkUntil time.Time

	// descentStopCache / descentStopCacheComputes: the predict-on-change
	// cache for the descent corridor's integrated stop-burn forecast and
	// "burn at" search (issue #377), following the same discipline as
	// predictCache / soiPassCache above. Moved here from LaunchView (ADR
	// 0051 decision 12's build note: "the powered-stop forecast cache must
	// move to the shared view so both views read one cache") so slice 2's
	// NAVIGATION builder (which both the map and LaunchView draw from)
	// can read it too; LaunchView keeps reading it via its hudSource
	// pointer, so nothing visible changes in this slice. See
	// launch_descent_cache.go for the receiver.
	descentStopCache         descentStopRenderCache
	descentStopCacheComputes int

	// inspectables is the set of identity-bearing entities THIS frame
	// drew, in draw order — rebuilt from scratch at the top of every
	// Render by the draw sites themselves (ADR 0041 §3; see
	// orbit_inspect.go). Building it at the draw sites rather than from
	// world state is what makes "if it isn't on screen, it isn't
	// inspectable" true by construction instead of by a parallel
	// visibility test that could drift from the renderer.
	//
	// drawnOwners is the wider index behind the same identities: every
	// entity that INKED this frame, keyed by InspectRef.OwnerKey, whether
	// or not its own marker landed on the canvas. It is deliberately a
	// superset of inspectables — an entity can be off-canvas while a long
	// arc of its orbit crosses the view, and a click on that arc still has
	// to answer "whose line is this?" (and still has to NOT fall through to
	// stage-a-burn). The `[j]` cycle keeps using the narrower on-canvas set,
	// because a cycle stop with nothing visible to flare would be a dead
	// press.
	//
	// inspectRef is the entity currently flaring, held ACROSS frames by
	// identity (not by index into the slice above) so the highlight
	// stays on the same vessel while the map redraws and the vessel
	// moves. Transient screen state: cleared at every Framing Event,
	// never persisted, never mirrored into the world.
	inspectables []inspectable
	drawnOwners  map[string]inspectable
	inspectRef   InspectRef

	// diskRasterCache memoizes the per-pixel rasterized textured-disk
	// grid, keyed per body, under the same ADR 0017 predict-on-change
	// discipline as predictCache / soiPassCache above (#363). At idle
	// this turns the per-tick per-pixel texture-closure evaluation
	// (trig + feature-polygon tests) into a cache-key comparison plus a
	// slice read; zoom, camera moves, focus switches, high warp, and
	// lighting changes all move the quantized key and still force a
	// real re-raster. diskRasterCacheHits / …Computes are test hooks.
	// See orbit_disk_cache.go.
	diskRasterCache map[string]*diskRasterEntry
	// navDisk memoizes the navball's ball (see cachedNavballPanelDisk).
	navDisk                 navballDiskMemo
	navDiskComputes         int
	diskRasterCacheHits     int
	diskRasterCacheComputes int
	// linkedCache is the linked-now overlay's cell list per body (see
	// orbit_disk_cache.go); …Hits / …Computes are test hooks.
	linkedCache map[string]*linkedEntry
	// LapCov holds the whole-body lap results by body id (ADR 0078 decision
	// 5); the App owns and fills it. lapTint caches the tint's cells.
	LapCov              map[string]*sim.CoverageLap
	lapTint             map[string]*lapTintEntry
	lapTintComputes     int
	linkedCacheHits     int
	linkedCacheComputes int

	// smallBodies lists the bodies drawn this frame at smallBodyMaxR dots or
	// less, refilled every Render, so markers can step off them (GM Q2).
	smallBodies []smallBodyDisk
	// impactMarks are this frame's ⊗ (ADR 0078 decision 3), noted by the
	// path draw sites and stamped last, so a node ◇/◆ or ✕ that lands in the
	// same cell does not hide where the path ends.
	impactMarks []impactMark

	// rendezvousPicker holds the Rendezvous Planner picker's UI navigation state
	// (ADR 0045 S6, #399): a walkable chip on the orbit map, not a
	// separate screen, so it lives here alongside the other interactive-
	// but-not-screen-swapping state (declutter, chipRects) rather than as
	// a tui.App-owned form like Spawn/Saves/Session. tui.App owns every
	// call into World (RecommendRendezvousLadder / PlanRendezvousBurn) — this
	// struct is pure navigation, never touches World itself. See
	// orbit_rendezvous_picker.go.
	rendezvousPicker rendezvousPickerState
	// spacingPicker is L's comsat spacing list (#1169), kept the same way.
	spacingPicker spacingPickerState
	// circularizePicker is C's CIRCULARIZE card (#1167), kept the same way.
	circularizePicker circularizePickerState
}

// navballSubObserverDeadbandDeg is the great-circle angle the nose
// direction must move before the sticky navball sub-observer adopts
// the new value. The 12×6 navball has pxR=12 dots → cell pitch is
// ~8–15° depending on disk position, so a 2° dead-band sits well
// below visible motion granularity while comfortably exceeding the
// sub-degree SAS hold jitter that caused the marker flicker.
const navballSubObserverDeadbandDeg = 2.0

// navballPoleRoseStepDeg is how far the pinned pad rose must turn before the
// sticky sub-observer follows it (a quarter degree: below one braille dot).
const navballPoleRoseStepDeg = 0.25

// wrapDeg180 folds an angle difference into (-180, 180].
func wrapDeg180(d float64) float64 {
	d = math.Mod(d, 360)
	if d > 180 {
		d -= 360
	} else if d <= -180 {
		d += 360
	}
	return d
}

// stickyNavballSubObserver applies the great-circle dead-band to the
// raw (lat, lon) sub-observer point and returns the stabilised value
// the painter should use. Stateful on the OrbitView so it persists
// across frames; handles longitude wrap and the pole degeneracy
// implicitly by comparing the actual unit vectors, not the angles.
func (v *OrbitView) stickyNavballSubObserver(rawLatDeg, rawLonDeg float64) (latDeg, lonDeg float64) {
	if !v.navSubValid {
		v.navSubLatDeg, v.navSubLonDeg = rawLatDeg, rawLonDeg
		v.navSubValid = true
		return v.navSubLatDeg, v.navSubLonDeg
	}
	if latLonAngularSepDeg(v.navSubLatDeg, v.navSubLonDeg, rawLatDeg, rawLonDeg) > navballSubObserverDeadbandDeg {
		v.navSubLatDeg, v.navSubLonDeg = rawLatDeg, rawLonDeg
	} else if rawLatDeg >= sim.NavballPolePinDeg && v.navSubLatDeg >= sim.NavballPolePinDeg &&
		math.Abs(wrapDeg180(rawLonDeg-v.navSubLonDeg)) > navballPoleRoseStepDeg {
		// Pad rose (G8 Q5): at the pole the longitude is the commanded
		// heading (noise-free, see sim.NavballSubObserver), but a heading
		// trim moves only the longitude, which the great-circle dead-band
		// cannot see. Adopt it so the rose turns when the heading keys are
		// pressed.
		v.navSubLatDeg, v.navSubLonDeg = rawLatDeg, rawLonDeg
	}
	return v.navSubLatDeg, v.navSubLonDeg
}

// latLonAngularSepDeg returns the great-circle angle in degrees
// between two (lat, lon) points on the unit sphere. Used for the
// navball sub-observer dead-band; wrap- and pole-safe because it
// works on the Cartesian directions, not raw angle differences.
func latLonAngularSepDeg(lat1, lon1, lat2, lon2 float64) float64 {
	const d2r = math.Pi / 180.0
	p1, l1 := lat1*d2r, lon1*d2r
	p2, l2 := lat2*d2r, lon2*d2r
	x1, y1, z1 := math.Cos(p1)*math.Cos(l1), math.Cos(p1)*math.Sin(l1), math.Sin(p1)
	x2, y2, z2 := math.Cos(p2)*math.Cos(l2), math.Cos(p2)*math.Sin(l2), math.Sin(p2)
	dot := x1*x2 + y1*y2 + z1*z2
	if dot > 1 {
		dot = 1
	} else if dot < -1 {
		dot = -1
	}
	return math.Acos(dot) * 180.0 / math.Pi
}

// hudNodeMarker is the visible click-affordance prefix on the Nodes
// chip's next-node line (ADR 0010). The marker signals the chip is
// clickable; the click routes to the maneuver screen via HitChip.
const hudNodeMarker = "▸"

// minOrbitPixels is the projected apoapsis size below which an orbit
// (live or planted-leg) is suppressed at render time. v0.6.1: at
// heliocentric zoom a 200-km LEO ellipse projects to a sub-cell
// extent and every dotted sample piles onto a single cell, painting
// a misleading blob on top of the parent body. Six pixels is just
// large enough that ~6 evenly-spaced ellipse dots can resolve into
// a recognisable shape; below that, hide the orbit and let the
// vessel chevron / node markers carry the visual.
const minOrbitPixels = 6.0

// hintStripText is the Hint Strip (grilled 2026-09-04, #425;
// CONTEXT.md §"Hint Strip"): the orbit map's fixed legend, painted on
// the canvas's last row to the right of the "view:" label. Content is
// fixed — it never rotates, is never phase-gated by Flight School, and
// never disappears once Flight School is passed or switched off;
// step-by-step instruction is the Mission chip's job, not this row's.
const hintStripText = "[F1] help · [t] target · [m] plan · [n] new vessel · [./,] warp · [tab] system"

// hintStripGap is the blank column count between the end of the
// "view:"-style label and the start of the Hint Strip, so the strip can
// never visually run into the label even at its longest form
// ("view: Tilted 30°/anchor").
const hintStripGap = 2

// inspectHintStripText replaces the Hint Strip while Inspect is live
// (item-3 UX batch, features finding 14): the hover→commit contract's
// commit half — Enter targets, Esc exits — was otherwise invisible
// unless the player already knew F1. It's still fixed text, painted in
// the same row the generic strip uses, just swapped for the duration
// of the highlight.
const inspectHintStripText = "[enter] target · [esc] exit inspect"

// paintHintStrip stamps text onto the canvas's last row, starting
// hintStripGap columns after labelRunes (the rune-length of the
// left-hand label already painted at column 0 on that row) — so it can
// never overwrite that label. Shared by the map (Render, above) and the
// Proximity View (orbit_proximity.go's proximityLabel), which paint the
// same last canvas row with a different left-hand label. Below the
// Design Size (140×40) it clips on the right via SetCellLabelColored's
// own out-of-bounds skip — the strip is a legend, not a numeric field,
// so right-clipping is safe (CONTEXT.md).
func (v *OrbitView) paintHintStrip(labelRunes int, text string) {
	v.canvas.SetCellLabelColored(labelRunes+hintStripGap, v.canvas.Rows()-1, text, v.theme.Dim.GetForeground())
}

// NewOrbitView constructs the screen with an initially-small canvas; a
// Resize call from the root model sizes it to the terminal.
func NewOrbitView(th Theme) *OrbitView {
	return &OrbitView{
		canvas:        widgets.NewCanvas(80, 24),
		theme:         th,
		lastSystemIdx: -1,
		userZoom:      1,
		settings:      settings.Default(),
	}
}

// SetSettings replaces the per-Chip visibility preferences this screen
// renders with. tui.New pushes the loaded settings.json at startup and
// the Settings screen (v0.13 slice 3) pushes live edits. The launch
// screen shares this OrbitView as its hudSource, so a single push
// updates both screens' chip visibility.
func (v *OrbitView) SetSettings(s settings.Settings) {
	v.settings = s
	// The map canvas follows the player's Look (ADR 0072); the launch view and
	// the Proximity inset canvases read it at draw time.
	v.canvas.SetLook(canvasLook(s))
}

// crossArmMasks are the pixels of your vessel's cross arms for a vessel on
// canvas pixel (px, py): two pixels each, as thin as an orbit line. The side
// arms run along the vessel's own pixel row and the up and down arms along its
// own column, so they lie on the orbit line through it. Masks use the braille
// bit layout (left column rows 0-3: 1, 2, 4, 0x40; right column 8, 0x10, 0x20, 0x80).
func crossArmMasks(px, py int) (across, above, below uint8) {
	bit := [2][4]uint8{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}
	col, row := px%2, py%4
	return bit[0][row] | bit[1][row], bit[col][2] | bit[col][3], bit[col][0] | bit[col][1]
}

// crossArmGlyph draws an arm the way the look draws your orbit line: braille
// dots, or the solid look's block for the same pixels.
func crossArmGlyph(look widgets.Look, mask uint8) rune {
	if block := widgets.SolidBlock(look); block != nil {
		r, _, _ := block(mask, "", "")
		return r
	}
	return 0x2800 + rune(mask)
}

// vesselBlinkMs is how long the player's own vessel mark holds your orbit's
// yellow, then pink, on the wall clock (so warp and pause do not change it).
const vesselBlinkMs = 1000

// SetBlinkClock replaces the wall clock behind the vessel blink; tests pass a
// fixed one so the arrow holds a known colour.
func (v *OrbitView) SetBlinkClock(now func() time.Time) { v.blinkNow = now }

// blinkVesselColor is the vessel mark's colour this instant: your orbit
// line's yellow for a second, then pink for a second (Jason, 2026-12-14), whatever
// colour the vessel carries. On the yellow half the cross shape, not the colour,
// sets it apart from its own orbit line.
func (v *OrbitView) blinkVesselColor() render.Color {
	if !v.blinkSecondHalf() {
		return render.ColorCurrentOrbit
	}
	return vesselBlinkPink
}

// blinkSecondHalf is true in the odd 1 s slices of the wall clock, the
// pink half of the vessel blink. The navball's locked marker blinks on the
// same clock: the rung segment shows in this half, the marker in the other.
func (v *OrbitView) blinkSecondHalf() bool {
	return v.blinkClock().UnixMilli()/vesselBlinkMs%2 != 0
}

func (v *OrbitView) blinkClock() time.Time {
	if v.blinkNow != nil {
		return v.blinkNow()
	}
	return time.Now()
}

// vesselBlinkPink is the pink half of the blink (Jason, 2026-12-14). A light
// pink-magenta: it keeps 3:1 on every Landing View sky
// (TestLandingSkyKeepsTheMarksAtThreeToOne; hot magenta fell to 1.6:1), and
// its nearest map colour is the fourth player pink at dE 16.
const vesselBlinkPink = render.Color("#FFA6FF")

// canvasLook is the canvas Look a player's setting asks for.
func canvasLook(s settings.Settings) widgets.Look {
	switch s.LookMode() {
	case settings.LookSolidCoarse:
		return widgets.LookSolidCoarse
	case settings.LookSolidFine:
		return widgets.LookSolidFine
	}
	return widgets.LookDots
}

// Settings returns the current per-Chip visibility preferences, so the
// Settings screen can read the live state before toggling.
func (v *OrbitView) Settings() settings.Settings {
	return v.settings
}

// SetDeclutter sets the transient F2 hide-all-overlays state (slice 4).
// While true every Chip and the navball are suppressed; the slim HUD
// column is unaffected.
func (v *OrbitView) SetDeclutter(on bool) {
	v.declutter = on
}

// Declutter reports the current transient hide-all-overlays state.
func (v *OrbitView) Declutter() bool {
	return v.declutter
}

// Resize forwards terminal dimensions to the canvas. v0.13 playtest move:
// VESSEL/PROPELLANT became a pinned canvas chip, so there is no HUD column
// — the orbit map spans the full terminal width, less the 2 cols its
// rounded border occupies. 3 rows are reserved: the title row plus the
// canvas's top and bottom border. The keybind cheat-sheet footer was
// dropped (the `?` overlay is the source of truth), giving its row to the
// map; transient status / confirm lines now ride the bottom border.
func (v *OrbitView) Resize(totalCols, totalRows int) {
	canvasCols := totalCols - 2
	if canvasCols < 20 {
		canvasCols = 20
	}
	v.canvas.Resize(canvasCols, totalRows-3)
	v.fitted = false // force refit after resize
}

// ZoomIn / ZoomOut are thin wrappers for App to call on +/-. They nudge the
// manual-zoom multiplier (applied over the Framing-Event base scale in
// Render): scale = baseScale × userZoom, so the player's zoom persists
// indefinitely on a steady focus and, per Zoom Memory (ADR 0042), is
// restored rather than reset the next time the player returns to this
// focus target. Clamped to a wide but finite range so a held key can't
// drive the scale to a degenerate value.
// OpenAtScale makes the next Framing Event open at pxPerMeter rather than
// its fit, once, and remembers it as that focus's zoom (a new game's first
// view).
func (v *OrbitView) OpenAtScale(pxPerMeter float64) { v.openScale = pxPerMeter }

func (v *OrbitView) ZoomIn()  { v.setUserZoom(v.userZoom * 1.25) }
func (v *OrbitView) ZoomOut() { v.setUserZoom(v.userZoom / 1.25) }

// zoomMemoryKey identifies a focus target for Zoom Memory (ADR 0042).
// sim.Focus is already the comparable identity Render's Framing-Event
// guard uses (lastFocus) — bodies by index, the active craft by kind
// alone (there is no per-craft field on Focus, so a dock/undock that
// swaps which craft is active shares the one FocusCraft slot, same as
// the Framing-Event guard already treats it), ghosts by owner+craft ID.
// SystemIdx is added because Focus.BodyIdx is only unique within one
// system's Bodies slice — body index 3 in Sol and body index 3 in Lumen
// are different bodies and must not share a remembered zoom.
//
// Proximity View (ADR 0043) shares the map — the same OrbitView, the same
// canvas, the same `+`/`-` keys — so it needs its own namespace in this
// map or the two would overwrite each other's multiplier and the map
// would come back from the jump at the wrong scale. Its camera is pinned
// to the TARGET rather than the Focus, so the target is what it remembers
// against: fly out to a partner, zoom the close-range picture the way you
// like it, and coming back to that same partner restores it. The
// proximity flag keeps the two namespaces disjoint even when a Focus and
// a Target happen to be zero values of each other.
type zoomMemoryKey struct {
	systemIdx int
	focus     sim.Focus  // the remembered slot on the map
	target    sim.Target // the remembered slot in Proximity View
	proximity bool
	chase     bool // the chase view's slot: target is the vessel it follows
}

// mapZoomSlot / proximityZoomSlot name the Zoom Memory slot each view
// remembers against. Kept as constructors rather than inline literals so
// the "map keys on Focus, Proximity keys on Target" rule lives in exactly
// one place.
func mapZoomSlot(w *sim.World) zoomMemoryKey {
	return zoomMemoryKey{systemIdx: w.SystemIdx, focus: w.Focus}
}

func proximityZoomSlot(w *sim.World) zoomMemoryKey {
	return zoomMemoryKey{systemIdx: w.SystemIdx, target: w.Target, proximity: true}
}

// zoomMemoryFor returns the multiplier the player last set at the given
// slot, or 1 (fresh fit) when the slot has no recorded visit this
// session — ADR 0042 "first visit fits fresh."
func (v *OrbitView) zoomMemoryFor(slot zoomMemoryKey) float64 {
	if z, ok := v.zoomMemory[slot]; ok {
		return z
	}
	return 1
}

// vesselClosestMPerDot is the map's closest zoom on a vessel, in metres a dot,
// wherever its orbit put the opening fit (ADR 0080).
const vesselClosestMPerDot = 0.15

func (v *OrbitView) setUserZoom(z float64) {
	// maxZoom 1e5 puts every rocky body at or under 21.5 m a cell (the LZ
	// circle threshold, sim.LZCirclesOnMap): Earth is 106 m a cell at 1e4.
	const minZoom = 1e-4
	maxZoom := 1e5
	if !v.zoomSlot.proximity && !v.zoomSlot.chase && v.zoomSlot.focus.Kind == sim.FocusCraft && v.baseScale > 0 {
		maxZoom = 1 / (vesselClosestMPerDot * v.baseScale)
	}
	if v.zoomSlot.chase {
		maxZoom = 1 / (chaseClosestMPerDot * v.baseScale)
	}
	if z < minZoom {
		z = minZoom
	}
	if z > maxZoom {
		z = maxZoom
	}
	v.userZoom = z
	// Zoom Memory (ADR 0042): record against the slot the last Framing
	// Event fit to, so returning to it later restores this value instead
	// of the ADR 0021-era reset to 1×. zoomSlot is written only by the
	// Framing-Event blocks (map and Proximity), so this always keys
	// against whatever is currently on screen.
	if v.zoomMemory == nil {
		v.zoomMemory = make(map[zoomMemoryKey]float64)
	}
	v.zoomMemory[v.zoomSlot] = z
}

// panStepFraction is the fraction of the viewport's extent along an axis
// that a single ↑↓←→ press slides panOffset by (ADR 0042). Expressed as a
// screen-space fraction and converted to world units through the canvas's
// current scale (baseScale × userZoom) each call, so a press feels like the
// same-sized nudge on screen whether the player is zoomed to a body's
// surface or the whole system — a fixed *world* step would vanish at high
// zoom and fly off-screen at low zoom.
const panStepFraction = 0.1

// PanLeft / PanRight / PanUp / PanDown are thin wrappers for App to call on
// the plain ↑↓←→ keys. They nudge panOffset — the Pan view-offset from
// Focus (CONTEXT.md "Pan") — by panStepFraction of the viewport along the
// canvas's current projection basis, so the step direction always matches
// what's on screen even under a tilted or perifocal basis. Purely view
// state: never touches Focus or Target, and Render zeroes panOffset again
// at the next Framing Event.
// ResetPan drops the Pan (`g`), leaving Focus and zoom as they are. It
// doesn't wait for a Framing Event: with Focus unchanged there is none,
// which is why the old `g` (now alt+g, focus: system) left the pan alone
// when the camera was already on the whole system.
func (v *OrbitView) ResetPan() { v.panOffset = orbital.Vec3{} }

func (v *OrbitView) PanLeft()  { v.pan(-1, 0) }
func (v *OrbitView) PanRight() { v.pan(1, 0) }
func (v *OrbitView) PanUp()    { v.pan(0, 1) }
func (v *OrbitView) PanDown()  { v.pan(0, -1) }

// pan converts a unit (dx, dy) screen-space direction into a world-space
// nudge along the canvas's current basis vectors and accumulates it onto
// panOffset. dx/dy are ∈ {-1, 0, 1}; basis.Y already points screen-up (see
// Canvas.Project), so PanUp adds +basis.Y and PanDown adds -basis.Y with no
// extra sign flip needed.
func (v *OrbitView) pan(dx, dy int) {
	scale := v.canvas.Scale()
	if scale <= 0 {
		return
	}
	basis := v.canvas.Basis()
	stepX := panStepFraction * float64(v.canvas.Cols()*2) / scale
	stepY := panStepFraction * float64(v.canvas.Rows()*4) / scale
	v.panOffset = v.panOffset.
		Add(basis.X.Scale(float64(dx) * stepX)).
		Add(basis.Y.Scale(float64(dy) * stepY))
}

// HitAt translates a screen-space mouse coordinate (col, row) into a
// CellTag from the orbit canvas. The orbit screen renders title (1
// row) + canvasPanel (rounded border = 1 row top, 1 col left)
// before the canvas content, so we offset (col-1, row-2). Returns a
// zero-value CellTag when the click lands outside the canvas
// content area, which the caller treats as "no hit." v0.6.4+.
// OnCanvas reports whether a world point projects inside the canvas at
// the frame's current camera — the same question every inspectable draw
// site asks before making an entity a `[j]` cycle stop. Exported so the
// App layer can distinguish "the entity is in frame" from "only its orbit
// line is", which are different click contracts (see InspectByOwner).
func (v *OrbitView) OnCanvas(p orbital.Vec3) bool {
	_, _, ok := v.canvas.Project(p)
	return ok
}

func (v *OrbitView) HitAt(screenCol, screenRow int) widgets.CellTag {
	return v.canvas.HitAt(screenCol-1, screenRow-2)
}

// IsCanvasClick reports whether a screen-space (col, row) lands
// inside the canvas content area (i.e. between the rounded-border
// edges). v0.6.4 mouse dispatch uses this to distinguish "click on
// orbit canvas" from "click on HUD" when no body / vessel / node
// hit lands.
func (v *OrbitView) IsCanvasClick(col, row int) bool {
	return col >= 1 && col <= v.canvas.Cols() && row >= 2 && row <= v.canvas.Rows()+1
}

// IsHudClick reports whether a screen-space col lands on the HUD
// panel (right of the canvas + its border).
func (v *OrbitView) IsHudClick(col int) bool {
	return col > v.canvas.Cols()+1
}

// ProjectToOrbit maps a screen-space click to the time-of-flight at
// which the active craft reaches the orbit point nearest the click.
// Used by the v0.6.4 empty-canvas mouse path to stage a new burn at
// "this point along my orbit."
//
// Algorithm: sample 360 true-anomalies on the live craft orbit,
// project each to canvas pixels, take the smallest screen distance
// to the click pixel; convert that ν to a time-of-flight via
// orbital.TimeToTrueAnomaly. ok=false for hyperbolic / no-craft
// states or when no sample lands on-canvas.
func (v *OrbitView) ProjectToOrbit(w *sim.World, screenCol, screenRow int) (time.Duration, bool) {
	if w.ActiveCraft() == nil || w.ViewMode == sim.ViewChase { // the chase view is no map to pick a point on
		return 0, false
	}
	mu := w.ActiveCraft().Primary.GravitationalParameter()
	el := orbital.ElementsFromState(w.ActiveCraft().State.R, w.ActiveCraft().State.V, mu)
	if el.A <= 0 || el.E >= 1 || math.IsNaN(el.A) || math.IsInf(el.A, 0) {
		return 0, false
	}
	currentNu := orbital.TrueAnomalyFromState(w.ActiveCraft().State.R, w.ActiveCraft().State.V, mu, el)
	primaryPos := w.BodyPosition(w.ActiveCraft().Primary)

	clickCanvasCol := screenCol - 1 // strip border / title offsets
	clickCanvasRow := screenRow - 2
	bestNu := 0.0
	bestDist := math.MaxFloat64
	const samples = 360
	for i := 0; i < samples; i++ {
		nu := 2 * math.Pi * float64(i) / float64(samples)
		p := primaryPos.Add(orbital.PositionAtTrueAnomaly(el, nu))
		px, py, ok := v.canvas.Project(p)
		if !ok {
			continue
		}
		col, row := px/2, py/4
		dx := float64(col - clickCanvasCol)
		dy := float64(row - clickCanvasRow)
		d := dx*dx + dy*dy
		if d < bestDist {
			bestDist = d
			bestNu = nu
		}
	}
	if bestDist == math.MaxFloat64 {
		return 0, false
	}
	dtSecs := orbital.TimeToTrueAnomaly(currentNu, bestNu, el.A, el.E, mu)
	if dtSecs < 0 {
		return 0, false
	}
	return time.Duration(dtSecs * float64(time.Second)), true
}

// Render composes the frame: canvas on the left, HUD on the right.
// selectedIdx is the index of the cursor-selected body in system.Bodies.
func (v *OrbitView) Render(w *sim.World, selectedIdx int, totalCols, totalRows int) string {
	// Proximity View (ADR 0043) is a ViewMode, not a screen — same
	// OrbitView, same chips, same navball, same flight keys — but the
	// canvas holds a target-centred LVLH scene instead of the world-frame
	// map, so it draws through its own body and rejoins the shared tail
	// (navball / chips / title bar) in renderProximity.
	if w.ViewMode == sim.ViewProximity {
		return v.renderProximity(w, totalCols, totalRows)
	}
	if w.ViewMode == sim.ViewChase {
		return v.renderChase(w, totalCols, totalRows)
	}
	sys := w.System()

	// Framing Event resolution (ADR 0021 A): fit the canvas exactly once
	// per Framing Event — a Focus change, ViewMode change, or System
	// switch (plus resize, which clears v.fitted). FocusZoomRadius is the
	// single fit-value resolution; it may read sim state (the
	// encounter-aware ~1.3× parent-relative SOI fit, ADR 0021 F) but it
	// runs only here, never per frame — a pass appearing or vanishing
	// mid-coast leaves center + scale untouched. When focused on a moving
	// target (body or craft) we still re-center every frame below; this
	// path only fires when the framing *context* changes, not when the
	// target moves.
	//
	// contextChanged distinguishes a real Framing Event from a bare
	// resize: a resize leaves SystemIdx/Focus/ViewMode/craftHere all
	// unchanged and only clears v.fitted. Zoom Memory (ADR 0042) restores
	// or resets userZoom solely on contextChanged — a resize refits
	// baseScale below but always keeps the player's current multiplier.
	craftHere := w.CraftVisibleHere()
	contextChanged := v.lastSystemIdx != w.SystemIdx || v.lastFocus != w.Focus ||
		v.lastViewMode != w.ViewMode || v.lastCraftHere != craftHere
	// The view we are arriving FROM, captured before the block below
	// overwrites it: returning from a Proximity jump is the one Framing
	// Event that restores pan instead of clearing it (ADR 0043).
	arrivingFrom := v.lastViewMode
	if contextChanged || !v.fitted {
		v.lastSystemIdx = w.SystemIdx
		v.lastFocus = w.Focus
		v.lastViewMode = w.ViewMode
		v.lastCraftHere = craftHere
		v.zoomSlot = mapZoomSlot(w)
		v.fitted = true
		v.canvas.FitTo(w.FocusZoomRadius())
		// ADR 0024: a body focused for surface viewing must be zoomed
		// enough to render its texture, not the flat placeholder disk.
		// The default fit for a planet-with-moons frames its SOI, which
		// leaves the planet sub-pixel; bump the scale so the body's
		// pixel radius clears the texture threshold (with margin). An
		// active SOI-pass encounter wants the wide framing, so skip it.
		if b, ok := w.FocusedBody(); ok && !w.FocusIsEncounterFramed() {
			if br := b.RadiusMeters(); br > 0 {
				// W2 (ADR 0051): a planet with moons (fit to its SOI, so
				// sub-pixel) gets a floor that grows with canvas height,
				// unchanged at the Design Size. A terminal body already
				// fit to 8x its radius keeps the fixed floor.
				floorPx := render.BodyTextureMinRadius
				if bodyHasChildren(w.System().Bodies, b) {
					floorPx = heightScaledCells(floorPx, v.canvas.Rows())
				}
				minScale := float64(floorPx) / br
				if v.canvas.Scale() < minScale {
					v.canvas.SetScale(minScale)
				}
			}
		}
		v.baseScale = v.canvas.Scale()
		if contextChanged {
			// Zoom Memory (ADR 0042): a real Framing Event restores the
			// multiplier this focus target last used, or starts fresh at
			// 1× on a first visit — amending ADR 0021's unconditional
			// reset. A bare resize (contextChanged false) falls through
			// this branch and leaves userZoom exactly as the player left
			// it.
			v.userZoom = v.zoomMemoryFor(v.zoomSlot)
			// Pan (ADR 0042): a real Framing Event snaps the view back onto
			// the tracked object, same as it restores userZoom above.
			// alt+g (FocusReset) changes w.Focus, which is itself a Framing
			// Event, so it needs no separate handling here; `g` (ResetPan)
			// clears the pan directly. A bare resize
			// (contextChanged false) is deliberately excluded — resizing
			// the terminal isn't a refocus, so it keeps both the zoom
			// multiplier and the pan offset exactly as the player left them.
			v.panOffset = orbital.Vec3{}
			// ADR 0043's one exception: coming back from a Proximity jump
			// is a return, not a refocus. The toggle promises the map
			// exactly as it was left, so the parked pan is restored rather
			// than cleared. Consumed on use — a later genuine refocus
			// clears the pan normally.
			if isScene(arrivingFrom) && v.mapPanSaved {
				v.panOffset = v.mapPanOffset
				v.mapPanSaved = false
			}
			// Inspect (ADR 0041 §3) is bound to the frame the player is
			// looking at, so a Framing Event ends it — refocusing or
			// switching view is a change of subject, and carrying a
			// highlight across it would leave a flare on something the
			// player is no longer looking for.
			v.InspectClear()
		}
		if v.openScale > 0 {
			v.setUserZoom(v.openScale / v.baseScale)
			v.openScale = 0
		}
		// A Framing Event mid-burn re-frames once, then re-freezes: drop
		// the frozen-center snapshot so the burn guard below re-captures
		// it at the new focus center (ADR 0021 watch-point).
		v.burnFrozenCenter = nil
	}

	v.canvas.Clear()
	// Inspect (ADR 0041 §3): the inspectable set is a property of the
	// frame, so it is emptied here and refilled by the draw sites below.
	v.resetInspectables()
	v.smallBodies = v.smallBodies[:0]
	v.impactMarks = v.impactMarks[:0]
	v.canvas.SetBasis(viewBasis(w))
	center := w.FocusPosition()
	// Burn-frozen camera: hold the center steady while a burn is live so
	// the navball-anchored view doesn't drift. Guarded on a non-nil
	// active craft — after end-flight clears the last vessel the orbit
	// view still renders (a vessel-less system/home-body view), and
	// FocusPosition() already falls through to a body/system center.
	// Not once the hull is drawn: at that zoom a held center loses the vessel
	// in a second, so the camera rides along and centers the hull's middle.
	hullCentred := false
	if w.Focus.Kind == sim.FocusCraft && w.CraftVisibleHere() {
		c := w.ActiveCraft()
		if h, ok := turnedHullAt(c, v.baseScale*v.userZoom, 1); ok {
			if ax, side, _, ok := hullAxes(c); ok {
				hullCentred = true
				m := h.middle()
				center = center.Add(ax.Scale(m.X)).Add(side.Scale(m.Y))
			}
		}
	}
	if c := w.ActiveCraft(); c != nil && c.ActiveBurn != nil && !hullCentred {
		if v.burnFrozenCenter == nil {
			snapshot := center
			v.burnFrozenCenter = &snapshot
		}
		center = *v.burnFrozenCenter
	} else if v.burnFrozenCenter != nil {
		v.burnFrozenCenter = nil
	}
	// Pan (ADR 0042): displace the tracked center by the player's ↑↓←→
	// offset. Applied after the burn-freeze resolution above (so panning
	// still works while a burn holds the frozen center) and every frame
	// regardless of Focus motion — this is what keeps center tracking
	// "continuing, just displaced" rather than snapshotting the offset once.
	center = center.Add(v.panOffset)
	// Compose the player's manual `+`/`-` zoom over the Framing-Event base
	// scale, every frame: scale = baseScale × userZoom (v0.18.2 mechanism,
	// ADR 0021 A). baseScale is frozen between Framing Events, so on a
	// steady focus this is the identity until the player zooms — and the
	// player's zoom persists until the next event resets userZoom. The
	// landed/primary zoom cap below still clamps the result.
	v.canvas.SetScale(v.baseScale * v.userZoom)
	v.canvas.Center(center)

	// Dotted (Scenery-class, ADR 0041 §2) orbit ellipses for each body
	// with a nonzero semimajor axis — KSP-aligned quiet backdrop in the
	// dedicated dim-grey ColorBodyOrbit. bodyPxR=0 skips disk occlusion;
	// the system primary at origin doesn't meaningfully occlude body
	// orbits at heliocentric zoom.
	for i := range sys.Bodies {
		b := sys.Bodies[i]
		if b.SemimajorAxis == 0 {
			continue
		}
		el := orbital.ElementsFromBody(b)
		// Inspect (ADR 0041 §3): a body's orbit line carries the body's
		// own identity, so clicking the dotted track answers with the
		// body — and inspecting the body flares its track. The body
		// itself joins the inspectable set at its disk below, where its
		// on-canvas test lives.
		bodyRef := InspectRef{Kind: InspectBody, BodyID: b.ID}
		v.canvas.DrawEllipseClassCachedTagged(bodyRef.OwnerKey(), el, orbital.Vec3{}, 360, widgets.ClassScenery, orbital.Vec3{}, 0,
			widgets.CellTag{Color: v.inspectLineColor(bodyRef, render.ColorBodyOrbit), Owner: bodyRef.OwnerKey()})
		// The track is now tagged, so it can be clicked even when the body
		// itself is off-canvas — register the owner here, separately from
		// the cycle stop the disk adds below when it IS on-canvas.
		v.registerDrawnOwner(bodyRef, inspectBodyName(b.EnglishName), w.BodyPosition(b), i > 0)
	}

	// Plot each body at its perceived-size disk. System primary (index 0)
	// gets a hollow ring + filled center to distinguish it from planets.
	// Body pixels are tagged with the body's palette color (v0.5.10) —
	// per-pixel tagging keeps the color confined to the body's actual
	// disk, so orbit lines and craft glyphs sharing nearby cells stay
	// default-colored.
	// See BodyPixelRadius for the size-tier logic.
	canvasReach := v.canvas.Cols()*2 + v.canvas.Rows()*4
	scale := v.canvas.Scale()
	for i := range sys.Bodies {
		b := sys.Bodies[i]
		pos := w.BodyPosition(b)
		r := drawnBodyRadius(&sys, i, pos, w, scale, canvasReach)
		v.recordSmallBody(b.ID, pos, r)
		// A disk drawn at the body's true size is a sphere and gets the Sun's
		// shading; one drawn bigger than true (a tier icon) stays flat.
		trueSizeDisk := int(math.Round(b.RadiusMeters()*scale)) >= r
		color := render.ColorFor(b)
		// v0.6.4: tag body pixels with BodyID so HitAt resolves
		// mouse clicks back to the body for click-to-focus.
		// ADR 0041 §3 adds the Inspect Owner alongside it: BodyID keeps
		// driving the existing click action (move the body Cursor),
		// Owner additionally drives the identity highlight, so bodies
		// integrate with Inspect instead of getting a second, parallel
		// selection mechanism.
		bodyRef := InspectRef{Kind: InspectBody, BodyID: b.ID}
		bodyTag := widgets.CellTag{Color: color, BodyID: b.ID, Owner: bodyRef.OwnerKey(), Backdrop: true}
		// Only a body actually on the canvas is inspectable. The system
		// primary is deliberately included in the cycle (it is a thing on
		// the map with a name) but not targetable — SetTargetBody rejects
		// index 0, and silently CLEARING the target would be a nastier
		// surprise than a refusal.
		if _, _, onCanvas := v.canvas.Project(pos); onCanvas {
			v.addInspectable(bodyRef, inspectBodyName(b.EnglishName), pos, i > 0)
		}
		// v0.8.5.7+: compute view-aware sub-observer point per body
		// per frame. Camera direction comes from the canvas's
		// current ViewMode; body axis tilt + sim-time rotation
		// drive the (lat, lon) at the visible center. Screen-up is
		// body-north projected into the canvas basis (ADR 0003), the
		// same for locked bodies (ADR 0079).
		subLat, subLon, upX, upY := v.bodyFace(w, &sys, b, pos)
		// v0.9.6: day/night terminator + eclipse dimming. The Sun is
		// the light source (exempt). The sub-solar point reuses the
		// exact projection path as the camera one — same model lon 0,
		// same epoch offset — so the (lon − ssLon) difference in
		// SolarLight.FactorAt stays frame-consistent. Sun sits at the
		// inertial origin, so body→Sun is simply −pos;
		// SubObserverPointDeg re-normalizes internally.
		light := v.bodyLight(w, &sys, b, pos)
		// #363 review fix: skip the disk fill (and any raster-cache
		// allocation) entirely when the disk's screen-space bounding
		// box doesn't intersect the canvas. At the default view most
		// bodies in a system are off-canvas; before this check every
		// one of them still built (and retained) a full raster grid
		// that painted nothing — measured ~70x the idle retained heap
		// at default zoom. FillTexturedDiskTagged/FillColoredDiskTagged
		// already no-op per off-canvas pixel, so skipping the whole
		// call draws identically (nothing) while skipping the setup.
		// Past the textured disk's cap (v0.8.5 clamped the zoom there so a
		// landed craft never floated off a shrunken disk) the ground is
		// drawn at its true radius as a flat fill, clipped to the canvas
		// row by row, so the surface stays under the craft and the LZ
		// circles at any zoom.
		if groundPx := b.RadiusMeters() * scale; groundPx > float64(canvasReach) {
			// Solid looks (ADR 0075): the lit surface under each pixel, from
			// the same shader as the disc; dots keeps the flat fill.
			var gtex render.BodyTexture
			if v.canvas.Look() != widgets.LookDots && v.canvas.DiskIntersectsCanvas(pos, int(groundPx)) {
				gtex = render.DiskShader(b, int(groundPx), subLat, subLon, upX, upY, light, true) // the ground is always true size
			}
			if gtex != nil {
				gr := int(groundPx)
				v.canvas.FillGroundTexturedTagged(pos, groundPx, bodyTag, func(dx, dy int) render.Color {
					return gtex(dx, dy, gr)
				})
			} else {
				v.canvas.FillGroundTagged(pos, groundPx, bodyTag)
			}
		} else if v.canvas.DiskIntersectsCanvas(pos, r) {
			if tex := render.DiskShader(b, r, subLat, subLon, upX, upY, light, trueSizeDisk); tex != nil {
				pxR := r
				// #363: serve the cached raster grid on a quantized-key
				// hit instead of re-evaluating tex per pixel every tick.
				cached := v.texturedDiskRaster(w.SystemIdx, b, pxR, subLat, subLon, upX, upY, light, tex)
				v.canvas.FillTexturedDiskTagged(pos, r, func(dx, dy int) render.Color {
					return cached(dx, dy, pxR)
				}, bodyTag)
				if pxR >= render.BodyTextureMinRadius && v.linkedNowWanted(w, b.ID) {
					v.drawLinkedNow(w, b, pos, pxR, subLat, subLon, upX, upY)
				}
				if pxR >= render.BodyTextureMinRadius && v.lapTintWanted(w, b.ID) {
					v.drawLapTint(w, b, pos, pxR, subLat, subLon, upX, upY)
				}
			} else {
				v.canvas.FillColoredDiskTagged(pos, r, bodyTag)
			}
		}
		// v0.8.5.7+: stars get a faint two-ring corona halo so the
		// disk reads as "this is a luminous body" instead of a
		// generic colored circle. Replaces the i == 0 crosshair-
		// style ring + center dot the orbit screen used pre-v0.8.5.7.
		if b.BodyType == "Star" {
			for _, cpx := range coronaRingRadii(r, canvasReach, innermostOrbitPx(&sys, b, i == 0, scale)) {
				v.canvas.RingColoredOutlineTagged(pos, cpx, widgets.CellTag{Color: render.ColorSunCorona, Backdrop: true})
			}
		}
		// Draw rings for ringed bodies (v0.5.11). World-scale ring
		// radii project to pixel radii via the canvas scale; only
		// draw when the outer ring would visibly clear the body's
		// rendered disk. v0.5.15: skip if outerPx is beyond a sane
		// canvas multiple — at extreme zoom the ring projects to
		// millions of pixels and is entirely off-canvas anyway.
		// v0.8.5.7+: ring lies in the body's equatorial plane, not
		// the screen plane (foreshortens per camera direction +
		// AxialTilt) AND splits into per-band annuli (Saturn's C /
		// B / A / F rings with the Cassini Division as a visible
		// gap), drawn as filled concentric outlines through each
		// band so the band reads as a coherent surface rather than
		// a single perimeter.
		if bands := render.BodyRingBands(b.ID); len(bands) > 0 {
			_, outerR, _ := render.BodyRings(b.ID)
			outerPx := int(outerR * scale)
			if outerPx > r && outerPx < canvasReach {
				e1, e2 := render.BodyRingBasisWorld(b)
				oe1 := vec3FromRender(e1)
				oe2 := vec3FromRender(e2)
				// #369 review F5: curveIDs are stable strings, so mint
				// them from a memoized table instead of fmt.Sprintf per
				// outline per frame (up to ~140 outlines/frame measured
				// at deep zoom) — see ringCurveIDsFor.
				ringIDs := ringCurveIDsFor(b.ID, len(bands))
				for bandIdx, band := range bands {
					// Fill each band by drawing concentric outlines
					// at 1-pixel-screen-spacing radii. Cap per-band
					// outline count so a deeply-zoomed ring system
					// doesn't blow the loop budget; the canvas
					// already caps samples-per-outline.
					widthPx := int((band.OuterR - band.InnerR) * scale)
					if widthPx < 1 {
						widthPx = 1
					}
					n := widthPx
					if n > ringOutlineCap {
						n = ringOutlineCap
					}
					for i := 0; i < n; i++ {
						t := (float64(i) + 0.5) / float64(n)
						bandR := band.InnerR + t*(band.OuterR-band.InnerR)
						// #369: curveID is a stable per-outline cache
						// identity (bodyID + band index + concentric
						// index), NOT an Inspect owner key — ring bands
						// aren't in the Inspect click-hit set, unlike
						// the ellipse cache's four call sites which
						// reuse bodyRef.OwnerKey() for exactly that
						// reason.
						v.canvas.RingTiltedOutlineCachedTagged(ringIDs[bandIdx][i], pos, oe1, oe2, bandR, widgets.CellTag{Color: band.Color, Backdrop: true})
					}
				}
			}
		}
		// The air is the haze on the disk's edge (render.limbTint), in every
		// look; there is no ring outside the body (#1077).
		// Body-identity glyph overlay (v0.5.12). Skip the system
		// primary — it already has the ring+dot draw style and a
		// glyph would clash. Other bodies get ☉ / ◉ / ● / ○ based on
		// type so they read distinctly even at small pixel radius.
		// Also skip when the body has a per-pixel texture rendering
		// (v0.7.2.1+) — the glyph would blot the centre of the
		// continent/cloud detail it's meant to highlight.
		// GM Q3 (#591): from 3 dots up the day/night shading says "body" and
		// the glyph goes; it stays on the 1- and 2-dot disks where shading
		// cannot show, on a tier icon drawn bigger than true size (Jupiter at
		// the whole-system view), and on a star (never shaded).
		if i != 0 && !render.BodyHasTexture(b, r) && (r < render.FlatLitMinRadius || !trueSizeDisk || b.BodyType == "Star") && !foldsIntoParent(&sys, b, pos, w, scale) {
			if g := render.GlyphFor(b); g != 0 {
				v.canvas.SetCellOverlay(pos, g)
			}
		}
		if i == selectedIdx {
			v.plotCluster(pos, r+4)
		}
	}

	// v0.9.3 polish: vessel position trail no longer renders by
	// default. With multiple craft + the v0.9.3 target-orbit
	// highlight, trails read as clutter in the multi-orbit views.
	// `World.CraftTrail()` still ticks behind the scenes — fast
	// reintroduction as a toggle is trivial if it turns out players
	// miss the breadcrumb cue.

	// Spacecraft current-orbit ellipse + glyph. Orbit is the craft's
	// live Keplerian ellipse in its home primary's frame, translated
	// into the system frame so it renders alongside planet orbits.
	// Only bound orbits (a > 0) render; hyperbolic escape trajectories
	// are shown by the maneuver-preview SOI-segmented trace when nodes
	// are planted, and by the in-SOI residence pass arc (#157) on a
	// node-free escape — drawSOIPass covers the no-node flyby that used
	// to draw nothing here.
	//
	// v0.6.1: orbits whose apoapsis projects to fewer than
	// minOrbitPixels (≈ a body's pixel-tier diameter) are skipped at
	// render time — at heliocentric zoom a 200-km LEO would otherwise
	// pile every dotted sample onto a single cell, painting a bright
	// blob over the parent body that doesn't read as an orbit. The
	// vessel chevron stays drawn so the craft's presence is still
	// communicated.
	// v0.27 S5 (ADR 0034): Kepler ghosts — other players' craft,
	// already evaluated at this world's sim-time and gated to this
	// system by the serve layer. Dim marker + glyph + handle label,
	// drawn before own craft so a shared cell always shows the real
	// vessel. Display only: no hit-test tag, no orbit ellipse — the
	// marker is the rendezvous cue, the track is the owner's business.
	// v0.28 S2 (ADR 0034 addendum): each ghost also draws its orbit
	// as a dim ellipse via the own-craft pipeline. The ghost's retained
	// primary-relative state (RelPos, Vel) feeds ElementsFromState with
	// the ghost's own mu, offset onto the ghost's primary. Bound orbits
	// only (a > 0); hyperbolic ghosts stay glyph-only (conic-arc path
	// deferred). Reuses the minOrbitPixels gate and the far-side-dashed
	// + primary-occluded ellipse renderer, so a ghost track reads like a
	// local craft's but dim. Targeting a ghost promotes its ellipse to
	// the TARGET green with denser sampling, mirroring the non-active-
	// craft target treatment below. Drawn before the marker so the
	// marker wins its cell; no camera re-fit (ADR 0021: drawn geometry
	// never triggers a fit).
	tgtGhost, _, ghostTargeted := w.ResolveTargetGhost()
	v.drawSurfaceMarks(w, scale, canvasReach)
	for _, g := range w.Ghosts {
		ghostColor := render.Color(render.ColorDim)
		isTarget := ghostTargeted && g.Owner == tgtGhost.Owner && g.CraftID == tgtGhost.CraftID
		if g.Landed && !isTarget && v.landedGhostHidden(w, g, scale, canvasReach) {
			continue
		}
		// Inspect (ADR 0041 §3): ghosts are the entities the ADR's
		// "whose line is whose" diagnosis is really about — every ghost
		// draws in the same ColorDim, so two other players are
		// indistinguishable by construction, and Inspect is the chosen
		// answer instead of giving each a hue.
		ghostRef := InspectRef{Kind: InspectGhost, Owner: g.Owner, CraftID: g.CraftID}
		if _, _, onCanvas := v.canvas.Project(g.Pos); onCanvas {
			v.addInspectable(ghostRef, inspectGhostName(g.Handle, g.Name), g.Pos, true)
		}
		gPrimaryIdx := -1
		for i := range sys.Bodies {
			if sys.Bodies[i].ID == g.PrimaryID {
				gPrimaryIdx = i
				break
			}
		}
		if gPrimaryIdx >= 0 {
			gp := sys.Bodies[gPrimaryIdx]
			el := orbital.ElementsFromState(g.RelPos, g.Vel, gp.GravitationalParameter())
			orbitVisible := el.A > 0 && !math.IsNaN(el.A) && !math.IsInf(el.A, 0) && el.Apoapsis()*scale >= minOrbitPixels
			if orbitVisible {
				gPrimaryPos := w.BodyPosition(gp)
				gPxR := mapOcclusionPixelRadius(gp, false, scale, canvasReach)
				// Real class (ADR 0041 §2): a ghost's orbit is solid dim
				// like any other real craft's, promoted to TARGET green —
				// same pattern, not a denser one — when targeted.
				orbitColor := render.Color(render.ColorDim)
				if isTarget {
					orbitColor = render.ColorTarget
				}
				v.canvas.DrawEllipseClassCachedTagged(ghostRef.OwnerKey(), el, gPrimaryPos, 180, widgets.ClassReal, gPrimaryPos, gPxR,
					widgets.CellTag{Color: v.inspectLineColor(ghostRef, orbitColor), Owner: ghostRef.OwnerKey()})
				// Owner-only registration: a click on this track resolves
				// to the ghost even when the ghost itself is off-canvas.
				v.registerDrawnOwner(ghostRef, inspectGhostName(g.Handle, g.Name), g.Pos, true)
				if isTarget {
					// Target's Ap/Pe (ADR 0020 / #346): the targeted
					// ghost's own apsides, dimmed via MarkerCounterfactual
					// — the same brightness convention the SOI Pass
					// counterfactual arc uses (nominal = "yours", dim =
					// "someone/something else's") — so the active craft's
					// own Ap/Pe (drawn nominal below) stay the visually
					// dominant pair.
					peri := gPrimaryPos.Add(orbital.PositionAtTrueAnomaly(el, 0))
					apo := gPrimaryPos.Add(orbital.PositionAtTrueAnomaly(el, math.Pi))
					if !v.canvas.IsBehindBody(peri, gPrimaryPos, gPxR) {
						v.drawMarkerClear(peri, render.MarkerPeriapsis, render.MarkerCounterfactual, "", widgets.CellTag{})
					}
					if !v.canvas.IsBehindBody(apo, gPrimaryPos, gPxR) {
						v.drawMarkerClear(apo, render.MarkerApoapsis, render.MarkerCounterfactual, "", widgets.CellTag{})
					}
				}
			}
		}
		if isTarget {
			ghostColor = render.ColorTarget
		}
		ghostColor = v.inspectLineColor(ghostRef, ghostColor)
		v.canvas.PlotColoredTagged(g.Pos, widgets.CellTag{Color: ghostColor, Owner: ghostRef.OwnerKey()})
		if gl := []rune(g.Glyph); len(gl) > 0 {
			v.canvas.SetCellOverlayColored(g.Pos, gl[0], lipgloss.Color(string(ghostColor)))
		}
		if g.Handle != "" {
			// Project yields pixel coords; braille cells are 2×4 px.
			if px, py, ok := v.canvas.Project(g.Pos); ok {
				v.canvas.SetCellLabelColored(px/2+2, py/4, g.Handle, lipgloss.Color(string(ghostColor)))
			}
		}
	}

	if w.CraftVisibleHere() {
		c := w.ActiveCraft()
		muCraft := c.Primary.GravitationalParameter()
		el := orbital.ElementsFromState(c.State.R, c.State.V, muCraft)
		primaryPos := w.BodyPosition(c.Primary)
		scale := v.canvas.Scale()
		// #375: a Landed craft's (R, ω×R) state resolves to a valid-
		// looking degenerate ellipse (periapsis a few metres from the
		// primary's centre) — craftHasOrbit excludes it so the map
		// draws no needle through the body for a parked vessel.
		orbitVisible := craftHasOrbit(c) && el.A > 0 && !math.IsNaN(el.A) && !math.IsInf(el.A, 0) && el.Apoapsis()*scale >= minOrbitPixels
		// v0.6.4: in side views, the spacecraft orbit can pass behind
		// the primary body. The canvas's IsBehindBody / occluded-
		// ellipse helpers skip back-half samples that fall inside
		// the primary's projected disk — since the body disk has
		// already been drawn (line ~115), the gap reads as natural
		// occlusion. Apo / peri markers + the craft chevron use the
		// same check.
		primaryPxR := mapOcclusionPixelRadius(c.Primary, false, scale, canvasReach)
		// Inspect (ADR 0041 §3): your own vessel is in the cycle — "which
		// of these is me" is a real question on a crowded map — but it is
		// not targetable, since a vessel cannot be its own Target.
		activeRef := InspectRef{Kind: InspectVessel, CraftID: c.ID}
		if orbitVisible {
			// Real class, bright (ADR 0041 §2): the active vessel's live
			// orbit — solid, contiguous ink.
			// A path that meets the ground ends there in ⊗ (ADR 0078
			// decision 3): the below-ground rest of the ellipse is not drawn.
			ea0, ea1, fallAt, falls := v.ownPathWindow(w, c, el, primaryPos)
			v.canvas.DrawEllipseArcClassCachedTagged(activeRef.OwnerKey(), el, ea0, ea1, primaryPos, 360, widgets.ClassReal, primaryPos, primaryPxR,
				widgets.CellTag{Color: v.inspectLineColor(activeRef, render.ColorCurrentOrbit), Owner: activeRef.OwnerKey(), OwnLine: true})
			peri := primaryPos.Add(orbital.PositionAtTrueAnomaly(el, 0))
			apo := primaryPos.Add(orbital.PositionAtTrueAnomaly(el, math.Pi))
			if falls {
				v.noteImpact(w, c.Primary.ID, fallAt, render.MarkerNominal)
			}
			// Unified single-glyph markers (ADR 0020): ▼ periapsis / ▲
			// apoapsis in their type colours, replacing the chunky FillDisk
			// blobs. Occlusion behind the primary still hides them; a
			// periapsis under the ground is not on the drawn path.
			if !v.canvas.IsBehindBody(peri, primaryPos, primaryPxR) && el.Periapsis() >= c.Primary.RadiusMeters() {
				v.drawMarkerClear(peri, render.MarkerPeriapsis, render.MarkerNominal, "", widgets.CellTag{})
			}
			if !v.canvas.IsBehindBody(apo, primaryPos, primaryPxR) {
				v.drawMarkerClear(apo, render.MarkerApoapsis, render.MarkerNominal, "", widgets.CellTag{})
			}
		}
		craftInertial := w.CraftInertial()
		if c.ID != 0 {
			// A craft with no stamped ID has no stable identity to hold a
			// highlight on across frames; EnsureCraftIDs stamps every live
			// craft at world construction and load, so this only skips a
			// hand-built one.
			if _, _, onCanvas := v.canvas.Project(craftInertial); onCanvas {
				v.addInspectable(activeRef, c.Name, craftInertial, false)
			} else if orbitVisible {
				// Zoomed in on a stretch of your own track with the vessel
				// itself off-frame: the line is still yours, and the App
				// reads that to keep click-to-stage-a-burn working there.
				v.registerDrawnOwner(activeRef, c.Name, craftInertial, false)
			}
		}
		// v0.8.3+: engine-firing flame trail behind the active craft
		// when an ActiveBurn or main-engine ManualBurn is firing.
		// flameStep = 5 / scale puts each step in a cell adjacent
		// to (or beyond) the craft glyph cell — the glyph's
		// SetCellOverlay covers a 2x4 sub-pixel cell, so a 5-px
		// offset crosses the boundary regardless of velocity
		// direction.
		// A turned hull draws its own flame.
		_, ownHull := turnedHullAt(c, scale, 1)
		if !ownHull && (c.ActiveBurn != nil || (c.ManualBurn != nil && c.EngineMode != spacecraft.EngineRCS && c.EffectiveThrottle() > 0)) {
			vMag := c.State.V.Norm()
			if vMag > 0 && scale > 0 {
				vHat := c.State.V.Scale(1 / vMag)
				flameStep := 5.0 / scale
				for i := 1; i <= 3; i++ {
					p := craftInertial.Sub(vHat.Scale(float64(i) * flameStep))
					if v.canvas.IsBehindBody(p, primaryPos, primaryPxR) {
						continue
					}
					v.canvas.PlotColored(p, render.ColorFlame)
				}
			}
		}
		// The active craft glyph is stamped AFTER the non-active craft
		// loop below (search "active craft wins its cell") so a just-
		// jettisoned stage sharing the cell can't overdraw it.

		// v0.8.3+: per-thruster RCS puff visual. Each pulse stamps a
		// small fading marker offset along the exhaust direction
		// (anti-thrust), with a short trail stretching that way to
		// signal "puff in this direction." Replaces the v0.8.0
		// placeholder centered dot.
		for _, p := range w.RCSPuffs() {
			if p.AgeFrac >= 0.75 {
				continue // late-stage puffs invisible — keep canvas tidy
			}
			if scale <= 0 {
				continue
			}
			// Canvas cells are 2 sub-pixels wide × 4 tall (braille
			// rendering). The craft glyph's SetCellOverlay covers
			// the whole cell, so puff sub-pixels in the same cell
			// as the glyph are invisible. Step needs to be ≥4 px
			// for vertical exhaust to land in an adjacent cell;
			// 5 px works for any direction (5·sin(45°) ≈ 3.5 < 4
			// for pure 45° but still visible because the
			// horizontal component of 5·cos(45°) ≈ 3.5 ≥ 2 px =
			// crosses horizontal cell boundary). v0.8.3+.
			puffStep := 5.0 / scale
			origin := p.Inertial.Add(p.Exhaust.Scale(puffStep))
			tip := p.Inertial.Add(p.Exhaust.Scale(2 * puffStep))
			if !v.canvas.IsBehindBody(origin, primaryPos, primaryPxR) {
				v.canvas.PlotColored(origin, render.ColorRCSPuffOrigin)
			}
			if !v.canvas.IsBehindBody(tip, primaryPos, primaryPxR) {
				v.canvas.PlotColored(tip, render.ColorRCSPuffTip)
			}
		}

		// Non-active craft: per-loadout glyph, orbit and arrow in ColorDim
		// (#1020, ADR 0041 d1); the active vessel keeps its own colour.
		targetCraftIdx := -1
		if _, idx, ok := w.ResolveTargetCraft(); ok {
			targetCraftIdx = idx
		}
		for i, other := range w.Crafts {
			if i == w.ActiveCraftIdx || other == nil {
				continue
			}
			otherPrimaryPos := w.BodyPosition(other.Primary)
			otherPxR := mapOcclusionPixelRadius(other.Primary, false, scale, canvasReach)
			otherInertial := otherPrimaryPos.Add(other.State.R)
			if v.surfaceVesselHidden(w, i, other) {
				continue
			}
			otherEl := orbital.ElementsFromState(other.State.R, other.State.V, other.Primary.GravitationalParameter())
			// #375: same craftHasOrbit exclusion as the active vessel above
			// — every other landed vessel on the map loses its needle too.
			otherOrbitVisible := craftHasOrbit(other) && otherEl.A > 0 && !math.IsNaN(otherEl.A) && !math.IsInf(otherEl.A, 0) && otherEl.Apoapsis()*scale >= minOrbitPixels
			isTarget := i == targetCraftIdx
			// ADR 0041 d1 (#1020): a vessel you are not flying is solid
			// dim, never its own colour (every catalogue vessel is the
			// same yellow as your orbit).
			otherColor := render.Color(render.ColorDim)
			if isTarget {
				// v0.9.3 polish: target's orbit + glyph render in the
				// dedicated TARGET green so the player can pick out
				// which non-active craft is the bound target at a
				// glance, even with multiple craft sharing the view.
				otherColor = render.ColorTarget
			}
			otherRef := InspectRef{Kind: InspectVessel, CraftID: other.ID}
			if other.ID != 0 {
				if _, _, onCanvas := v.canvas.Project(otherInertial); onCanvas {
					v.addInspectable(otherRef, other.Name, otherInertial, true)
				} else if otherOrbitVisible {
					// The vessel is off-frame but its track crosses the view.
					// Owner-only, so `[j]` doesn't stop on something invisible
					// — but a click on that track still names it, and still
					// doesn't plant a burn on YOUR orbit.
					v.registerDrawnOwner(otherRef, other.Name, otherInertial, true)
				}
			}
			otherColor = v.inspectLineColor(otherRef, otherColor)
			if otherOrbitVisible {
				// Real class (ADR 0041 §2): another craft's orbit is solid
				// like the active vessel's — the TARGET promotion above is
				// a color change, not a denser pattern.
				v.canvas.DrawEllipseClassCachedTagged(otherRef.OwnerKey(), otherEl, otherPrimaryPos, 180, widgets.ClassReal, otherPrimaryPos, otherPxR,
					// A dim orbit goes under yours where they meet; the target's
					// green gives way only on the pixels yours holds, and an
					// inspected white line still draws over it.
					widgets.CellTag{Color: otherColor, Owner: otherRef.OwnerKey(), Under: otherColor == render.ColorDim,
						Yield: otherColor == render.ColorTarget})
				if isTarget {
					// Target's Ap/Pe (ADR 0020 / #346): the targeted
					// craft's own apsides, dimmed via MarkerCounterfactual
					// — same brightness convention as the ghost target
					// above and the SOI Pass counterfactual arc (nominal
					// = "yours", dim = "someone else's") — so the active
					// craft's own Ap/Pe stay the visually dominant pair.
					peri := otherPrimaryPos.Add(orbital.PositionAtTrueAnomaly(otherEl, 0))
					apo := otherPrimaryPos.Add(orbital.PositionAtTrueAnomaly(otherEl, math.Pi))
					if !v.canvas.IsBehindBody(peri, otherPrimaryPos, otherPxR) {
						v.drawMarkerClear(peri, render.MarkerPeriapsis, render.MarkerCounterfactual, "", widgets.CellTag{})
					}
					if !v.canvas.IsBehindBody(apo, otherPrimaryPos, otherPxR) {
						v.drawMarkerClear(apo, render.MarkerApoapsis, render.MarkerCounterfactual, "", widgets.CellTag{})
					}
				}
			}
			if !v.canvas.IsBehindBody(otherInertial, otherPrimaryPos, otherPxR) && !v.drawTurnedHull(w, other, otherInertial, otherRef) {
				v.canvas.PlotColoredTagged(otherInertial, widgets.CellTag{Color: otherColor, Owner: otherRef.OwnerKey()})
				if other.Glyph != "" {
					if g := []rune(other.Glyph); len(g) > 0 {
						// Pin the glyph color (see active-craft note below)
						// so non-active vessels keep it over a body disk.
						v.canvas.SetCellOverlayColored(otherInertial, g[0], lipgloss.Color(string(otherColor)))
					}
				}
			}
		}

		// Active craft wins its cell. Stamped here, after every non-active
		// craft, so a craft sharing the active craft's cell can't overdraw
		// it — the case that motivated this is staging in orbit: the
		// jettisoned stage spawns ~60 m away (sub-pixel at orbital zoom), so
		// its glyph landed in the same cell and the active vessel vanished
		// under the dropped stage. The colored dot underneath also carries
		// the click-on-vessel hit-test tag, so the active craft owns it too.
		if !v.canvas.IsBehindBody(craftInertial, primaryPos, primaryPxR) && !v.drawTurnedHull(w, c, craftInertial, activeRef) {
			activeColor := v.blinkVesselColor()
			if v.isInspected(activeRef) {
				activeColor = render.ColorInspect
			}
			v.canvas.FillColoredDiskTagged(craftInertial, 1,
				widgets.CellTag{Color: activeColor, IsVessel: true, Owner: activeRef.OwnerKey()})
			if g := []rune(c.Glyph); len(g) > 0 {
				// Pin the glyph color so it stays the vessel's own color
				// instead of flipping to the body's color when the marker
				// overlaps a body disk (e.g. low orbit over Earth).
				v.canvas.SetCellOverlayColored(craftInertial, g[0], lipgloss.Color(string(activeColor)))
			}
			// Arms around the arrow, blinking with it, so your vessel stands
			// out at any zoom (Jason, 2026-12-14: a ring was too big). An arm
			// never covers a mark already in its cell.
			if px, py, ok := v.canvas.Project(craftInertial); ok {
				across, above, below := crossArmMasks(px, py)
				for _, arm := range []struct {
					dCol, dRow int
					mask       uint8
				}{{-1, 0, across}, {1, 0, across}, {0, -1, above}, {0, 1, below}} {
					v.canvas.SetCellOverlayOffsetColored(craftInertial, arm.dCol, arm.dRow, crossArmGlyph(v.canvas.Look(), arm.mask), lipgloss.Color(string(activeColor)), true)
				}
			}
		}
	}

	// Planned maneuver nodes — cluster glyph at each node's inertial
	// position, plus a dashed predicted trajectory from the first node's
	// post-burn state. Only meaningful when the craft is visible here.
	if w.CraftVisibleHere() {
		v.drawNodes(w)
		// Live SOI Pass (ADR 0019): the upcoming foreign-SOI encounter of
		// the *unburned* trajectory, drawn ahead of arrival with a Perilune
		// marker — always-on, independent of the Target slot.
		v.drawSOIPass(w)
		// CommNet relay sightline (ADR 0027 / C2-7): the active probe's link
		// chain to a ground station, when connected. Map-layer content like
		// the node trajectory — drawn regardless of declutter (only the COMMS
		// chip declutters); no-op for a manned or disconnected craft.
		v.drawCommPath(w)
		// Closest-Approach ✕ + target-plane ◇/◆ nodes (ADR 0020 / #346):
		// both are no-ops without a bound craft/ghost target sharing the
		// active craft's primary.
		v.drawClosestApproachMarker(w)
		v.drawTargetPlaneNodes(w)
		for _, m := range v.impactMarks {
			v.drawMarkerClear(m.pos, render.MarkerImpact, m.state, "", widgets.CellTag{})
		}
	}

	// Stamp the active projection in the canvas's bottom-left corner
	// so the indicator stays attached to the view it describes (was a
	// HUD line under FOCUS until v0.7.4 — see orbit.go's renderHUD).
	// v0.9.6-polish moved it left so it no longer sits under the
	// bottom-right navball panel. It's immediately followed on the same
	// row by the Hint Strip (paintHintStrip, below).
	viewLabel := "view: " + w.ViewMode.Label()
	if w.ViewMode == sim.ViewTilted {
		// v0.10.6+: surface θ in degrees when the player has nudged it
		// off the default via shift+↑/↓. Plain "view: Tilted" stays
		// the at-default form; "view: Tilted 30°" cues that the value
		// is non-default (useful when triaging player reports of
		// "the angle is wrong").
		//
		// v0.10.7+: append "/anchor" when the launch-anchor is active
		// (apoAlt ≤ 200 km), and always show θ in that form
		// ("view: Tilted 25°/anchor") so the player has a visible
		// readout of both axes during launch.
		el, ok := activeCraftElements(w)
		_, anchored := sim.LaunchAnchorPhi(w.ActiveCraft(), el, ok)
		switch {
		case anchored:
			viewLabel = fmt.Sprintf("view: Tilted %g°/anchor", w.ViewTilt.Theta)
		case w.ViewTilt.Theta != sim.DefaultViewTilt().Theta:
			viewLabel = fmt.Sprintf("view: Tilted %g°", w.ViewTilt.Theta)
		}
	}
	// decision 6 (grilled 2026-09-06): "declutter is named in two places
	// while it is on" — appended after every other conditional above so
	// it always trails whatever the label already says (e.g. "view:
	// Tilted 30°/anchor · declutter"). Gone the instant F2 clears
	// v.declutter.
	if v.declutter {
		viewLabel += " · declutter"
	}
	// Inspect flare (ADR 0041 §3), stamped after every map layer so the
	// one entity the player asked about is never painted over. The
	// entity's own ink was already promoted at its draw site above; this
	// is the halo, and the only flare the line-less kinds (nodes, the
	// closest-approach pair) get.
	v.drawInspectFlare()

	v.canvas.SetCellLabelColored(0, v.canvas.Rows()-1, viewLabel, v.theme.Primary.GetForeground())
	// B11 / G9 Q7: which way north points and how the orbit plane is seen,
	// above the label (the maneuver planner mirrors both).
	v.stampOrientationCue(w)
	strip := hintStripText
	if v.Inspecting() {
		strip = inspectHintStripText
	}
	v.paintHintStrip(utf8.RuneCountInString(viewLabel), strip)
	// #602: the scale bar, right-aligned on the same row. Orthographic
	// projections keep one horizontal scale at every depth, so
	// canvas.Scale() is the truth in all six views. With F2 declutter the
	// navball is gone, so a too-full row may drop the bar one row up.
	fbRow := -1
	if v.declutter {
		fbRow = v.canvas.Rows() - 2
	}
	v.paintScaleBar(utf8.RuneCountInString(viewLabel)+hintStripGap+utf8.RuneCountInString(strip), fbRow, -1)
	// v0.13: the "focus:" indicator moved to the title bar (renderTitleBar)
	// — the canvas top-left corner is now home to the pinned VESSEL chip,
	// and "focus: <craft>" was redundant with the chip's vessel name.

	// Body names (G7 / #506): after every map layer, before the canvas is
	// built. The chips are assembled here, once, and reused by the real
	// composition below; the pass replays their layout to keep names clear.
	chips := v.assembleChips(w)
	v.paintBodyNames(w, chips, scale, canvasReach)

	canvasStr := v.canvas.String()

	// Framed navball panel, composited into the bottom-right corner
	// of the canvas (v0.9.6-polish). Gated on an active craft with a
	// defined nose direction and a canvas big enough that the opaque
	// panel doesn't crowd out the map. Lifted one row off the bottom
	// so the canvas's right-aligned "view:" label on the last row
	// stays visible underneath it. The sub-observer keeps the sticky
	// dead-band that killed the marker flicker.
	v.navballControls = v.navballControls[:0]
	cCols, cRows := v.canvas.Cols(), v.canvas.Rows()
	// Declutter (F2) hides the navball alongside every Chip (CONTEXT.md
	// §Declutter); the slim HUD column is the only thing it never hides.
	if !v.declutter {
		canvasStr = v.composeNavballOverlay(w, canvasStr, cCols, cRows, true)
	}
	// v0.13 (ADR 0010): every contextual block is now a Chip composited
	// onto a canvas corner instead of a row in a tall HUD column. Canvas
	// content sits 1 col in and 2 rows down (rounded border + title row),
	// so the recorded chip rects carry those screen offsets for mouse
	// routing (HitChip). Chips paint after the navball so the bottom-right
	// Nodes chip can stack above it (navballReservedRows).
	navballReserved := v.navballReservedRows(w, cCols, cRows)
	canvasStr = v.composeChips(canvasStr, cCols, cRows, navballReserved, 1, 2, chips)
	// Inspect's name chip paints last — after the navball and every
	// corner Chip — because it is the direct answer to a question the
	// player just asked, and a covered answer is no answer. It is also
	// the one chip that isn't corner-anchored: it sits beside the entity
	// it names. Declutter doesn't suppress it: F2 hides STANDING overlays,
	// and Inspect is on-demand by construction (nothing is inspected
	// unless the player asked this second).
	canvasStr = v.composeInspectChip(canvasStr, cCols, cRows)

	canvasPanel := frameExact(canvasStr, cCols, v.theme.Primary.GetForeground())

	// ADR 0051 decision 6: the map title always names the active vessel
	// (retiring the VESSEL box), whatever the camera is looking at, the
	// pre-ADR-0051 title showed a bare "VESSEL n/m" index only with more
	// than one craft in the slate, and said nothing at all about which
	// vessel with exactly one, or with the camera on a body. `focus:`
	// (appended by renderTitleBar) still names what the CAMERA follows,
	// which can differ from the active vessel.
	craftChip := ""
	if n := len(w.Crafts); n > 1 {
		craftChip = fmt.Sprintf(" · VESSEL %d/%d", w.ActiveCraftIdx+1, n)
	}
	title := v.renderTitleBar(sys.Name+craftChip, w, totalCols)

	// v0.13 playtest move: VESSEL/PROPELLANT became a pinned canvas chip,
	// so there is no right-hand column any more — the orbit map spans the
	// full terminal width. The keybind cheat-sheet footer was dropped too
	// (the `?` overlay is the source of truth), so the map claims that row;
	// transient status / confirm lines ride the canvas bottom border.
	out := title + "\n" + canvasPanel
	return out
}

// declutterTagText is the title bar's `[F2 declutter]` tag (decision 6,
// grilled 2026-09-06: "Declutter is named in two places while it is on"):
// Dim, beside the warp readout, visible only while v.declutter is true —
// gone the instant F2 is pressed again. Returns a plain (unstyled, for
// width math) and a rendered form; an empty plain form carries no
// leading gap, so it costs nothing in the width sums that use it when
// declutter is off.
func (v *OrbitView) declutterTagText() (plain, rendered string) {
	if !v.declutter {
		return "", ""
	}
	const tag = "  [F2 declutter]"
	return tag, v.theme.Dim.Render(tag)
}

// renderTitleBar composes the orbit-screen title row: the existing
// "terminal-space-program — vX — System" left-aligned, plus
// right-aligned `[Menu]` and `[Missions]` clickable buttons. Stores
// the cell ranges of each button so HitMenuButton / HitMissionsButton
// can map subsequent clicks back to a screen action. v0.7.4+.
// warpRateText renders the live warp readout — the exact field the map
// title bar's clock chip carries (v0.10.3+ / ADR 0016), factored out so
// the launch view's title bar (#427 / ADR 0048 §3) can show the same
// number rather than hiding it: pre-#427 LAUNCH — <vessel> dropped warp
// entirely, so `.`/`,` kept working on the pad with nothing on screen to
// show for it (one reviewer warped ten sim-days by idly tapping `.`).
// While Auto-Warp is engaged this morphs to "AUTO →<effective>x
// <time-to-target>"; otherwise "warp <requested>x", or
// "warp <requested>x→<effective>x" when the integrator clamps the
// requested rate (e.g. ≤10x during a burn) so the player sees the actual
// propagation speed. Does not include the "T+<date>" prefix the map
// title bar prepends — callers that want it add their own.
func warpRateText(w *sim.World) string {
	if secs, ok := w.AutoWarpSecondsToTarget(); ok {
		dur := time.Duration(secs * float64(time.Second))
		// R4 #3: Duration is days-and-hours with no upper unit, so a node
		// years out would outgrow warpFieldWidth. Past 999 days the exact
		// figure is noise; cap it.
		eta := readout.Duration(dur)
		if dur >= 1000*24*time.Hour {
			eta = ">999d"
		}
		return fmt.Sprintf("AUTO →%.0fx  %s", w.EffectiveWarp(), eta)
	}
	reqWarp := w.Clock.Warp()
	if eff := w.EffectiveWarp(); eff < reqWarp {
		return fmt.Sprintf("warp %.0fx→%.0fx", reqWarp, eff)
	}
	return fmt.Sprintf("warp %.0fx", reqWarp)
}

// warpFieldWidth is the fixed cell width reserved for the warp readout in
// a title bar (#499). The widest common forms ("warp 100000x→100000x",
// "AUTO →100000x  3d05h") are 20 cells; two more leave room for a
// three-digit day count. warpRateText caps the AUTO countdown at ">999d"
// so the widest real form (22 cells) always fits.
const warpFieldWidth = 22

// warpField is warpRateText right-padded with spaces to warpFieldWidth
// display cells, so the title bar elements beside it do not slide when the
// warp rate gains or loses a digit. Pads by lipgloss.Width, never by byte
// count (the → glyph is multi-byte).
func warpField(w *sim.World) string {
	t := warpRateText(w)
	if gap := warpFieldWidth - lipgloss.Width(t); gap > 0 {
		t += strings.Repeat(" ", gap)
	}
	return t
}

func (v *OrbitView) renderTitleBar(systemName string, w *sim.World, totalCols int) string {
	// B11 / G9: the shared Title Row (chrome.go). The map names the system
	// and the focus; there is no screen name on the map itself.
	// v0.13: the "focus:" readout moved here from the canvas top-left
	// corner (now home to the pinned VESSEL chip). It still says what the
	// camera follows, a body or the whole system, not just your vessel.
	parts := []string{systemName}
	// #1019: FocusCraft is the camera on the vessel you fly (it carries no
	// craft index), and the title already names that vessel, so no focus:.
	onActive := w.Focus.Kind == sim.FocusCraft && w.ActiveCraft() != nil
	if fn := w.FocusName(); fn != "" && !onActive {
		parts = append(parts, "focus: "+fn)
	}
	return v.flightTitleRow(w, totalCols, parts...)
}

// flightTitleRow renders the flight Title Row (map, Proximity and the
// launch view): the wordmark, the given parts, the clock, and the
// [»Burn] [Menu] [Missions] buttons, recording their hit-test spans on
// the OrbitView. The » / ■ runes are East-Asian ambiguous width, so
// columns are measured with lipgloss.Width (the package convention).
func (v *OrbitView) flightTitleRow(w *sim.World, totalCols int, parts ...string) string {
	// v0.16 / ADR 0016: the [»Burn] Auto-Warp button. [■Burn] highlighted
	// while engaged, dimmed when no burn is eligible.
	burnLabel := "[»Burn]"
	if w.AutoWarpEngaged() {
		burnLabel = "[■Burn]"
	}
	burnRendered := v.theme.Primary.Render(burnLabel)
	switch {
	case w.AutoWarpEngaged():
		burnRendered = v.theme.Warning.Render(burnLabel) // amber: a time mode is on
	case !w.AutoWarpEligible():
		burnRendered = v.theme.Dim.Render(burnLabel)
	}
	// decision 6 (grilled 2026-09-06): the `[F2 declutter]` tag, beside the
	// warp/clock readout. Can be empty.
	declutterPlain, declutterRendered := v.declutterTagText()
	// The active vessel's name follows the first part (system + VESSEL n/m),
	// with `+N docked` for a composite (ADR 0074 decision 6, settled 1).
	left, fit := titleLeft(parts...), (func(int) string)(nil)
	if c := w.ActiveCraft(); c != nil && len(parts) > 0 {
		head := titleLeft(parts[0]) + titleSep
		var tail string
		for _, p := range parts[1:] {
			if p != "" {
				tail += titleSep + p
			}
		}
		n := spacecraft.DockedCount(c.DockedComponents) // vessels docked in flight, not a stack's own parts
		left, fit = dockedTitleName(head, c.Name, n, tail)
	}
	lay := renderTitleRow(v.theme, titleSpec{
		left:          left,
		fit:           fit,
		w:             w,
		extraPlain:    declutterPlain,
		extraRendered: declutterRendered,
		buttons: []titleButton{
			{label: burnLabel, rendered: burnRendered},
			{label: "[Menu]", rendered: v.theme.Primary.Render("[Menu]")},
			{label: "[Missions]", rendered: v.theme.Primary.Render("[Missions]")},
		},
	}, totalCols)
	v.burnColStart, v.burnColEnd = lay.starts[0], lay.end[0]
	v.menuColStart, v.menuColEnd = lay.starts[1], lay.end[1]
	v.missionsColStart, v.missionsColEnd = lay.starts[2], lay.end[2]
	return lay.row
}

// HitMenuButton reports whether a click at (col, row) lands on the
// title bar's `[Menu]` button. Title bar lives on row 0 of the
// rendered orbit view. v0.7.4+.
func (v *OrbitView) HitMenuButton(col, row int) bool {
	return row == 0 && col >= v.menuColStart && col < v.menuColEnd
}

// HitMissionsButton reports whether a click at (col, row) lands on
// the title bar's `[Missions]` button. v0.7.4+.
func (v *OrbitView) HitMissionsButton(col, row int) bool {
	return row == 0 && col >= v.missionsColStart && col < v.missionsColEnd
}

// HitBurnButton reports whether a click at (col, row) lands on the
// title bar's `[»Burn]` Auto-Warp button. v0.16 / ADR 0016.
func (v *OrbitView) HitBurnButton(col, row int) bool {
	return row == 0 && col >= v.burnColStart && col < v.burnColEnd
}

// HitNavballControl maps a screen-space click to a navball-panel
// control, returning navballControlNone (ok=false) on a miss. Hit
// boxes are recomputed every Render in absolute screen coordinates.
// The app's mouse handler calls this; the dispatch from each control
// id into the NavMode cycle / SAS-hold intent is the follow-up
// wiring step (the panel layout intentionally reserves the room).
// v0.9.6-polish.
func (v *OrbitView) HitNavballControl(col, row int) (NavballControlID, bool) {
	for _, b := range v.navballControls {
		if row == b.row && col >= b.colStart && col < b.colEnd {
			return b.id, true
		}
	}
	return navballControlNone, false
}

// BodyPixelRadius returns the body's render radius in pixels. When the
// canvas is zoomed in enough that the body's true radius projects to
// at least trueSizeThreshold pixels, render at true size — so the
// rendered disk represents real surface, and a periapsis marker
// inside it visually reads as a collision. When zoomed out, fall back
// to a tier bucket so the body stays visible (true would be sub-pixel
// at system-wide zoom).
//
// Pass scale=0 to force the tier-bucket path (used when projection
// metadata isn't available).
//
// The `isPrimary` flag promotes a small body to star tier in the
// fallback path so the system primary always renders bigger than its
// planets even when its physical radius wouldn't otherwise put it
// there.
func BodyPixelRadius(b bodies.CelestialBody, isPrimary bool, scale float64, maxPx int) int {
	const trueSizeThreshold = 4
	// v0.8.4: cap is now passed in. Render callers thread canvas
	// reach so the body disk can grow to fill the canvas at close
	// zoom — without that, an altitude-0 craft renders visibly
	// outside the disk, contradicting the HUD altitude readout.
	// maxPx ≤ 0 falls back to a safe legacy default for tests and
	// non-render callers (hit-test math).
	cap := 512
	if maxPx > 0 {
		cap = maxPx
	}
	r := b.RadiusMeters()
	truePx := 0
	if scale > 0 && r > 0 {
		truePx = int(math.Round(r * scale))
		if truePx >= trueSizeThreshold {
			if truePx > cap {
				truePx = cap
			}
			return truePx
		}
	}
	tier := 1
	switch {
	case isPrimary, r >= 1e8: // star-class
		tier = 6
	case r >= 2e7: // gas giant
		tier = 4
	case r >= 3e6: // terrestrial
		tier = 2
	}
	// Never smaller than true size (GM, #591): a moon at 2 to 3.9 dots of
	// true radius used to draw at 1 until it reached 4, then jump to 4.
	// Below the threshold the tier is a floor, not a replacement, so
	// zooming in grows a small body a dot at a time.
	if truePx > tier {
		return truePx
	}
	return tier
}

// vec3FromRender adapts a render.Vec3 to an orbital.Vec3 for code
// that crosses the package boundary (the canvas widget operates
// on orbital.Vec3; render computes its own Vec3 to stay free of
// orbital imports). Both types share the same {X, Y, Z float64}
// shape; this is just a name-change hop.
func vec3FromRender(v render.Vec3) orbital.Vec3 {
	return orbital.Vec3{X: v.X, Y: v.Y, Z: v.Z}
}

// ringOutlineCap is the per-band concentric-outline cap the ring-band
// draw loop uses (also ringCacheCap's derivation in
// canvas_ring_cache.go — 4 Saturn bands × this cap is the exact worst
// case for the ring cache's LRU bound, not an estimate).
const ringOutlineCap = 64

// ringCurveIDCache memoizes the #369 ring-cache identity strings
// ("ring:<bodyID>:<bandIdx>:<outlineIdx>") per body (#369 review F5): the
// ring-band draw loop below used to fmt.Sprintf a fresh string per
// outline per frame — up to ~140 measured at deep zoom, all of them
// redundant, since (bodyID, bandIdx, outlineIdx) → string is invariant
// for the process's lifetime (BodyRingBands is a static compiled-in
// table, never mutated at runtime). Rendering runs on Bubble Tea's single
// Update/View goroutine, so this needs no locking.
var ringCurveIDCache = map[string][][]string{}

// ringCurveIDsFor returns bodyID's full curveID table — [bandIdx][i] —
// computing and caching it the first time a given (bodyID, numBands)
// shape is seen. Sized to ringOutlineCap columns regardless of how many
// outlines the CURRENT frame actually draws (a shrunk zoom draws fewer
// than ringOutlineCap outlines per band), so a later frame at a deeper
// zoom always finds its string already computed rather than growing the
// table repeatedly.
func ringCurveIDsFor(bodyID string, numBands int) [][]string {
	if table, ok := ringCurveIDCache[bodyID]; ok && len(table) == numBands {
		return table
	}
	table := make([][]string, numBands)
	for bandIdx := range table {
		row := make([]string, ringOutlineCap)
		for i := range row {
			row[i] = fmt.Sprintf("ring:%s:%d:%d", bodyID, bandIdx, i)
		}
		table[bandIdx] = row
	}
	ringCurveIDCache[bodyID] = table
	return table
}

// bodyLight is how the Sun lights body b at pos; nil for a star.
func (v *OrbitView) bodyLight(w *sim.World, sys *bodies.System, b bodies.CelestialBody, pos orbital.Vec3) *render.SolarLight {
	if b.BodyType == "Star" || pos == (orbital.Vec3{}) {
		return nil
	}
	ssLat, ssLon := render.SubObserverPointDeg(b, w.Clock.RotationTime, render.Vec3{X: -pos.X, Y: -pos.Y, Z: -pos.Z}, render.Vec3{})
	light := &render.SolarLight{SubSolarLatDeg: ssLat, SubSolarLonDeg: ssLon, EclipseFactor: 1.0}
	if v.canvas.Look() != widgets.LookDots {
		light.NightFloor, light.Detail, light.Time = render.NightFloorSolid, true, w.Clock.RotationTime
		g := v.settings.GroundMode()
		light.NoRelief, light.NoClouds = !g.Relief(), !g.Clouds()
	}
	// Phase B: a body inside its parent's umbra/penumbra (lunar-eclipse
	// geometry) dims globally on top of the per-pixel terminator.
	if parent := sys.ParentOf(b); parent != nil && parent.ID != b.ID {
		var sunR float64
		for i := range sys.Bodies {
			if sys.Bodies[i].BodyType == "Star" {
				sunR = sys.Bodies[i].RadiusMeters()
				break
			}
		}
		pPos := w.BodyPosition(*parent)
		light.EclipseFactor = render.EclipseFactor(
			render.Vec3{X: pos.X, Y: pos.Y, Z: pos.Z},
			render.Vec3{X: pPos.X, Y: pPos.Y, Z: pPos.Z},
			b.RadiusMeters(), parent.RadiusMeters(), sunR)
	}
	return light
}

// bodyFace is the face a body's disk shows: the sub-observer point and the
// screen-up of body-north, both read off the view's camera direction. A
// tidally locked body is drawn like any other (ADR 0079), from the model's own
// lon 0 (the derived epoch offset faces the parent, #1142), the same one the
// marks and landed vessels use, so texture and ground agree by construction.
func (v *OrbitView) bodyFace(w *sim.World, sys *bodies.System, b bodies.CelestialBody, pos orbital.Vec3) (subLat, subLon, upX, upY float64) {
	camDir := v.cameraDirForView(w.ViewMode)
	// Looking exactly down the spin axis (the Moon in Top: no tilt), longitude
	// and screen-up are both undefined. Lean the camera 0.1 deg away from the
	// screen-up side so the axis projects to screen-up and the meridians agree
	// with it, which the renderer's own pole-on fallback does not.
	n := render.BodyRotationAxisWorld(b)
	if d := n.X*camDir.X + n.Y*camDir.Y + n.Z*camDir.Z; 1-d*d < 1e-5 {
		by, s := v.canvas.Basis().Y, math.Copysign(1.8e-3, d)
		camDir = render.Vec3{X: camDir.X - s*by.X, Y: camDir.Y - s*by.Y, Z: camDir.Z - s*by.Z}
	}
	subLat, subLon = render.SubObserverPointDeg(b, w.Clock.RotationTime, camDir, render.Vec3{})
	// Pole-on (n parallel to camDir) collapses to (0, 1): longitude is undefined there.
	upX, upY = 0.0, 1.0
	{
		nDotCam := n.X*camDir.X + n.Y*camDir.Y + n.Z*camDir.Z
		nPerp := render.Vec3{
			X: n.X - nDotCam*camDir.X,
			Y: n.Y - nDotCam*camDir.Y,
			Z: n.Z - nDotCam*camDir.Z,
		}
		mag := math.Sqrt(nPerp.X*nPerp.X + nPerp.Y*nPerp.Y + nPerp.Z*nPerp.Z)
		if mag > 1e-6 {
			inv := 1.0 / mag
			bx := v.canvas.Basis().X
			by := v.canvas.Basis().Y
			upX = (nPerp.X*bx.X + nPerp.Y*bx.Y + nPerp.Z*bx.Z) * inv
			upY = (nPerp.X*by.X + nPerp.Y*by.Y + nPerp.Z*by.Z) * inv
			// Re-normalise inside the canvas plane (basis vectors
			// are orthonormal so |(upX, upY)| should already be 1
			// to FP precision, but guard against rounding).
			m2 := math.Sqrt(upX*upX + upY*upY)
			if m2 > 1e-9 {
				upX /= m2
				upY /= m2
			} else {
				upX, upY = 0, 1
			}
		}
	}
	return subLat, subLon, upX, upY
}

// cameraDirForView maps a sim.ViewMode to the world-frame body-to-
// camera direction the texture pipeline uses to compute the
// sub-observer point. For the cardinal views the direction is a
// fixed world-axis unit vector; for ViewOrbitFlat it's the
// canvas's current depth axis — i.e. the active craft's orbit-
// plane normal that the canvas already configured for the orbit-
// flat projection. v0.8.5.7+: orbit-flat now picks up the
// dynamically-computed camera direction instead of falling back
// to top.
func (v *OrbitView) cameraDirForView(view sim.ViewMode) render.Vec3 {
	switch view {
	case sim.ViewTop:
		return render.CameraDirTop
	case sim.ViewBottom:
		return render.CameraDirBottom
	case sim.ViewRight:
		return render.CameraDirRight
	case sim.ViewLeft:
		return render.CameraDirLeft
	case sim.ViewFollow, sim.ViewTilted, sim.ViewOrbitFlat:
		// ViewFollow reads the same way: its basis already turns with
		// the vessel, so the disk shows the ground under the view.
		// Depth axis points out of screen toward the camera, which
		// is exactly the body-to-camera direction the sub-observer
		// math wants. For ViewOrbitFlat on a near-equatorial orbit
		// this is approximately +Z; for inclined orbits it tips
		// accordingly. ViewTilted (v0.10.6+) feeds through the same
		// path because viewBasis has already encoded the θ/φ tilt
		// into the canvas basis — the texture pipeline just reads
		// whatever depth axis came out.
		d := v.canvas.Basis().DepthAxis()
		return render.Vec3{X: d.X, Y: d.Y, Z: d.Z}
	}
	return render.CameraDirTop
}

// plotCluster dots a cross of size n around a world point — useful for
// highlighting a body or spacecraft on the sparse braille grid.
func (v *OrbitView) plotCluster(center orbital.Vec3, n int) {
	step := 1.0 / v.canvas.Scale()
	for i := -n / 2; i <= n/2; i++ {
		v.canvas.Plot(center.Add(orbital.Vec3{X: float64(i) * step}))
		v.canvas.Plot(center.Add(orbital.Vec3{Y: float64(i) * step}))
	}
}

// drawMarker stamps a single unified orbital marker (ADR 0020) at an
// inertial point: one glyph rune whose colour encodes the marker type and
// whose brightness encodes its state, drawn through SetCellOverlayColored
// the same way Vessels and Bodies collapse to a glyph. When tag carries
// hit-test metadata (a NodeIdx for maneuver nodes, a vessel/body flag), a
// single tagged pixel is plotted under the glyph so a click on the cell
// still resolves to the sim object — the glyph overlay then paints over
// it, so the pixel is invisible but selectable. base supplies the
// positional colour for MarkerManeuver and is ignored for every other
// type. Occlusion is the caller's call: apsis markers gate on
// IsBehindBody before calling; maneuver markers do not.
func drawMarker(canvas *widgets.Canvas, pos orbital.Vec3, t render.MarkerType, state render.MarkerState, base render.Color, tag widgets.CellTag) {
	drawMarkerAt(canvas, pos, pos, t, state, base, tag)
}

// drawMarkerAt is drawMarker with the glyph drawn at glyphPos. Normally the
// click-target pixel sits under the glyph. When the glyph stepped off a small
// body into another cell (GM Q2), the target steps with it (review #629 M2):
// the glyph is what the player sees, so it is what they click, and the cell
// the marker left belongs to the body again, so a click on the small body
// focuses the body rather than opening the marker's node.
func drawMarkerAt(canvas *widgets.Canvas, pos, glyphPos orbital.Vec3, t render.MarkerType, state render.MarkerState, base render.Color, tag widgets.CellTag) {
	color := render.MarkerColor(t, state, base)
	if tag.NodeIdx != 0 || tag.IsVessel || tag.BodyID != "" || tag.Owner != "" {
		tag.Color = color
		canvas.PlotColoredTagged(glyphPos, tag)
	}
	canvas.SetCellOverlayColored(glyphPos, render.MarkerGlyph(t), lipgloss.Color(string(color)))
}

// drawNodes plots every planned maneuver node at its projected inertial
// position and draws the post-burn predicted trajectory starting from
// the first node. The trajectory is segmented by SOI: samples inside
// the craft's home SOI use stride-2 (dashed); samples that cross into
// another body's SOI use stride-1 (solid) so the crossing is visually
// distinct at a glance.
// predictRenderCache holds the last computed dashed-orbit geometry and
// the key it was computed for (ADR 0017 decision C — predict-on-change).
type predictRenderCache struct {
	has  bool
	key  predictRenderKey
	data predictRenderData
}

// soiPassRenderCache memoizes the dual-arc SOI Pass result (ADR 0019 D)
// under the predict-on-change discipline.
type soiPassRenderCache struct {
	has bool
	key soiPassKey
	arc soiDualArc
}

// soiDualArc is the per-frame SOI Pass geometry the canvas + chip share.
// With no node planted, only `counterfactual` is populated (it equals the
// live pass) and is drawn bright. With a node planted, `counterfactual` is
// the no-burn path (capped at the first node, drawn dim) and `planned` is
// the node-modified path's pass (drawn as a bright Perilune marker over the
// node legs) — the dual arc.
type soiDualArc struct {
	counterfactual sim.SOIPass
	cfOK           bool
	planned        sim.SOIPass
	plOK           bool
	hasNodes       bool
	// cfSegs is the counterfactual arc line (its SOI segments plus the in-SOI
	// continuation) cut at the ground; cfHit marks that it ends there.
	cfSegs []sim.SOISegment
	cfHit  bool
}

// soiPassKey fingerprints what the dual-arc SOI Pass depends on: the active
// craft, its primary, the clock (bucketed), the live orbital elements
// (quantized), and the planted-node fingerprint. The node fingerprint is
// included because the *planned* (node-modified) arc depends on the nodes
// (ADR 0019 D) — the no-burn counterfactual is also capped at the first
// node, so a node edit legitimately busts this cache.
type soiPassKey struct {
	craftID     uint64
	primaryID   string
	nodeFinger  uint64
	clockBucket int64
	aQ          int64
	eQ          int64
	iQ          int64
	omegaQ      int64
	argQ        int64
}

// cachedSOIPass returns the dual-arc SOI Pass for the active craft,
// recomputing (the forward predictor + apoapsis-reach guard) only when the
// key changes — ADR 0019 / ADR 0017 C.
func (v *OrbitView) cachedSOIPass(w *sim.World) soiDualArc {
	if w.ActiveCraft() == nil {
		return soiDualArc{}
	}
	key := v.soiPassKeyAt(w, w.Clock.SimTime)
	if v.soiPassCache.has && v.soiPassCache.key == key {
		return v.soiPassCache.arc
	}
	var arc soiDualArc
	arc.hasNodes = len(w.ActiveCraft().Nodes) > 0
	arc.counterfactual, arc.cfOK = w.CounterfactualSOIPass()
	if arc.cfOK {
		arc.cfSegs, arc.cfHit = w.ClipSegmentsAtGround(append(append([]sim.SOISegment{}, arc.counterfactual.ArcSegments...), arc.counterfactual.OnwardSegments...))
	}
	if arc.hasNodes {
		arc.planned, arc.plOK = w.PlannedSOIPass()
	}
	v.soiPassCache = soiPassRenderCache{has: true, key: key, arc: arc}
	v.soiPassCacheComputes++
	return arc
}

// soiPassKeyAt builds the SOI-pass cache key for the active craft at clock t.
func (v *OrbitView) soiPassKeyAt(w *sim.World, t time.Time) soiPassKey {
	c := w.ActiveCraft()
	key := soiPassKey{
		craftID:     c.ID,
		primaryID:   c.Primary.ID,
		nodeFinger:  nodeFingerprint(c.Nodes),
		clockBucket: t.UnixNano() / v.predictClockBucketNanos(w),
	}
	if el, ok := activeCraftElements(w); ok {
		key.aQ = quantize(el.A, 1000)
		key.eQ = quantize(el.E, 1e-4)
		key.iQ = quantize(el.I, 1e-4)
		key.omegaQ = quantize(el.Omega, 1e-4)
		key.argQ = quantize(el.Arg, 1e-4)
	}
	return key
}

// predictRenderKey is the cheap fingerprint of everything the predicted
// node markers + dashed legs depend on for a coasting craft: which craft,
// its primary, the planted nodes, the clock (bucketed), and the live
// orbital elements (quantized). The elements are conserved under
// ballistic coast but change the instant any thrust — a manual main burn,
// an RCS pulse, a firing planted node — alters the orbit; folding them in
// busts the cache on thrust (whose R/V deltas are NOT clock-derived and so
// aren't captured by clockBucket alone) without enumerating every thrust
// source. All fields comparable, so a cache check is a single struct ==.
type predictRenderKey struct {
	craftID     uint64
	primaryID   string
	nodeFinger  uint64
	clockBucket int64
	aQ          int64 // semimajor axis, 1 km quanta
	eQ          int64 // eccentricity, 1e-4 quanta
	iQ          int64 // inclination, ~0.006° quanta
	omegaQ      int64 // RAAN Ω
	argQ        int64 // argument of periapsis ω
}

// predictRenderData is the projection-independent geometry to plot:
// inertial node markers and per-leg colored SOI segments. Re-projected
// and zoom-skipped at plot time every frame, so camera / zoom changes
// need no recompute.
type predictRenderData struct {
	markers []predictMarker
	legs    []predictLegDraw
}

type predictMarker struct {
	// rel is the burn point relative to primary; the draw adds primary's
	// live position so the cached marker rides the body (#911).
	rel     orbital.Vec3
	primary bodies.CelestialBody
	tag     widgets.CellTag
}

type predictLegDraw struct {
	segs  []sim.SOISegment
	color render.Color
	// apoapsisM > 0 ⇒ apply the minOrbitPixels zoom-skip at plot time;
	// ≤ 0 (hyperbolic / a≤0 / non-finite) ⇒ always draw.
	apoapsisM float64
	// hit: the leg's last segment ends on the ground (World.ClipSegmentsAtGround),
	// and plotPredictedLegs closes it with ⊗ (ADR 0078 decision 3).
	hit bool
}

const (
	// predictBucketPeriodFrac sizes the cache's clock bucket at 0.3 % of
	// the live orbital period — ~1° of arc, below visible granularity —
	// so a low-warp coast reuses the dashed line for a bounded window.
	// predictBucketMin/Max clamp it: Max bounds worst-case staleness to
	// ~1 min regardless of orbit (long-period / hyperbolic / escape legs,
	// where 0.3 % of the period would be many minutes).
	predictBucketPeriodFrac = 0.003
	predictBucketMin        = int64(time.Second)
	predictBucketMax        = int64(60 * time.Second)
)

// predictClockBucketNanos is the cache's staleness-tolerance window in
// nanoseconds: a small fraction of the live orbital period, clamped. An
// unbound (a ≤ 0 / non-finite) orbit evolves slowly relative to a frame,
// so it gets the generous max.
func (v *OrbitView) predictClockBucketNanos(w *sim.World) int64 {
	c := w.ActiveCraft()
	if c == nil {
		return predictBucketMax
	}
	el, ok := activeCraftElements(w)
	if !ok || el.A <= 0 || math.IsNaN(el.A) || math.IsInf(el.A, 0) {
		return predictBucketMax
	}
	mu := c.Primary.GravitationalParameter()
	period := 2 * math.Pi * math.Sqrt(el.A*el.A*el.A/mu)
	b := int64(period * predictBucketPeriodFrac * float64(time.Second))
	if b < predictBucketMin {
		b = predictBucketMin
	}
	if b > predictBucketMax {
		b = predictBucketMax
	}
	return b
}

// predictRenderKeyAt builds the cache key for the active craft at clock t.
func (v *OrbitView) predictRenderKeyAt(w *sim.World, t time.Time) predictRenderKey {
	c := w.ActiveCraft()
	key := predictRenderKey{
		craftID:     c.ID,
		primaryID:   c.Primary.ID,
		nodeFinger:  nodeFingerprint(c.Nodes),
		clockBucket: t.UnixNano() / v.predictClockBucketNanos(w),
	}
	// Quantize the live orbital elements (coast-invariant; thrust-sensitive
	// — see predictRenderKey). Non-finite reads quantize to 0 (stable
	// across a frame), so a degenerate orbit just falls back to clock-only.
	if el, ok := activeCraftElements(w); ok {
		key.aQ = quantize(el.A, 1000)
		key.eQ = quantize(el.E, 1e-4)
		key.iQ = quantize(el.I, 1e-4)
		key.omegaQ = quantize(el.Omega, 1e-4)
		key.argQ = quantize(el.Arg, 1e-4)
	}
	return key
}

// quantize rounds x to integer multiples of step, returning 0 for a
// non-finite x (keeps the cache key deterministic and comparable).
func quantize(x, step float64) int64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return int64(math.Round(x / step))
}

// nodeFingerprint folds every planted-node field the predicted trajectory
// depends on into one comparable hash (FNV-1a), so any edit — Δv, timing,
// mode, target, plane angle, fused-burn direction — busts the cache while
// a pure clock advance does not.
func nodeFingerprint(nodes []spacecraft.ManeuverNode) uint64 {
	h := uint64(14695981039346656037)
	h = mixU64(h, uint64(len(nodes)))
	for _, n := range nodes {
		h = mixU64(h, n.ID)
		h = mixU64(h, uint64(n.TriggerTime.UnixNano()))
		h = mixU64(h, uint64(n.Mode))
		h = mixU64(h, math.Float64bits(n.DV))
		h = mixU64(h, uint64(n.Duration))
		h = mixStr(h, n.PrimaryID)
		h = mixU64(h, uint64(n.Event))
		h = mixU64(h, math.Float64bits(n.Throttle))
		h = mixU64(h, n.TargetCraftID)
		h = mixStr(h, n.TargetGhostOwner) // v0.28 S4: ghost ref distinguishes a remote target
		h = mixU64(h, math.Float64bits(n.PlaneChangeRad))
		h = mixU64(h, math.Float64bits(n.BurnDirUnit.X))
		h = mixU64(h, math.Float64bits(n.BurnDirUnit.Y))
		h = mixU64(h, math.Float64bits(n.BurnDirUnit.Z))
	}
	return h
}

func mixU64(h, val uint64) uint64 { return (h ^ val) * 1099511628211 }

func mixStr(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h = mixU64(h, uint64(s[i]))
	}
	return h
}

// cachedPredictedRender returns the dashed-orbit geometry for the active
// craft, recomputing (the SOI-fidelity predictors) only when the cache key
// changes — ADR 0017 decision C. Callers (drawNodes) must already have
// ruled out the no-craft / no-nodes / active-burn cases.
func (v *OrbitView) cachedPredictedRender(w *sim.World) predictRenderData {
	key := v.predictRenderKeyAt(w, w.Clock.SimTime)
	if v.predictCache.has && v.predictCache.key == key {
		return v.predictCache.data
	}
	data := v.computePredictedRender(w)
	v.predictCache = predictRenderCache{has: true, key: key, data: data}
	v.predictCacheComputes++
	return data
}

// computePredictedRender runs the expensive node-marker + dashed-leg
// predictions — the cache-miss path. Mirrors the old inline drawNodes
// loops but returns plot-ready geometry instead of plotting.
func (v *OrbitView) computePredictedRender(w *sim.World) predictRenderData {
	c := w.ActiveCraft()
	var data predictRenderData

	for i, n := range c.Nodes {
		// v0.6.1: each node's marker matches the color of its resulting
		// orbit leg, so the glyph and the post-burn dashed orbit read as a
		// matched pair. ADR 0020: a single Δ glyph, drawn at plot time;
		// the per-leg colour rides on the tag.
		rel, primary := w.NodePrimaryRelativePosition(n)
		data.markers = append(data.markers, predictMarker{
			rel:     rel,
			primary: primary,
			tag: widgets.CellTag{
				Color:   render.ManeuverSegmentColor(i),
				NodeIdx: i + 1, // 0 = none; planted node i is 1+i in the tag.
			},
		})
	}

	// v0.6.1: render each post-maneuver leg in its own color so the player
	// can read which orbit belongs to which planted burn. PredictedLegs
	// walks all resolved nodes, rebasing each into the node's intended
	// frame (e.g. Hohmann arrival in Mars frame).
	for _, leg := range w.PredictedLegs() {
		legMu := leg.Primary.GravitationalParameter()
		legEl := orbital.ElementsFromState(leg.State.R, leg.State.V, legMu)
		// apoapsisM drives the plot-time minOrbitPixels skip; -1 marks a
		// hyperbolic / a≤0 / non-finite leg that always renders (its
		// trajectory covers meaningful distance regardless of orbit size).
		apo := -1.0
		if legEl.A > 0 && !math.IsNaN(legEl.A) && !math.IsInf(legEl.A, 0) {
			apo = legEl.Apoapsis()
		}
		// Sample budget is adaptive (v0.10.3): ~96 points per orbital
		// period the leg's horizon spans, so a long inter-node horizon at
		// high warp no longer smears the dashed orbit.
		// Densify foreign-SOI segments analytically so a sharp planted-leg
		// perilune reads as a smooth curve, not equal-time facets (ADR 0023
		// D); home/parent segments pass through unchanged. A leg that meets
		// the ground stops there.
		segs, hit := w.ClipSegmentsAtGround(w.DensifyForeignArcs(w.PredictedSegmentsFrom(leg.State, leg.Primary, leg.StartClock, leg.HorizonSecs, leg.Samples)))
		data.legs = append(data.legs, predictLegDraw{
			segs:      segs,
			color:     render.ManeuverSegmentColor(leg.NodeIndex),
			apoapsisM: apo,
			hit:       hit,
		})
	}
	return data
}

type impactMark struct {
	pos   orbital.Vec3
	state render.MarkerState
}

// noteImpact queues a ⊗ at pos, a point on the surface of body bodyID, unless
// it is on the far side of the body's drawn disk (it would paint over the near
// face).
func (v *OrbitView) noteImpact(w *sim.World, bodyID string, pos orbital.Vec3, state render.MarkerState) {
	if v.groundMarkerVisible(w, bodyID, pos) {
		v.impactMarks = append(v.impactMarks, impactMark{pos, state})
	}
}

// groundMarkerVisible is false when pos, a point on the surface of body
// bodyID, is on the far side of its drawn disk: a ⊗ there would paint over
// the near face. An unknown body is visible.
func (v *OrbitView) groundMarkerVisible(w *sim.World, bodyID string, pos orbital.Vec3) bool {
	for _, b := range w.System().Bodies {
		if b.ID == bodyID {
			reach := v.canvas.Cols()*2 + v.canvas.Rows()*4
			// A point on the rim edge-on to the camera (an equatorial path seen
			// from above) has depth 0 up to rounding, whose sign differs by
			// arch (FMA): lift it half a pixel toward the camera, as the arc
			// drawer's behind-threshold does, so only a point truly behind hides.
			if sc := v.canvas.Scale(); sc > 0 {
				pos = pos.Add(viewBasis(w).DepthAxis().Scale(0.5 / sc))
			}
			return !v.canvas.IsBehindBody(pos, w.BodyPosition(b), mapOcclusionPixelRadius(b, false, v.canvas.Scale(), reach))
		}
	}
	return true
}

// ownPathWindow is the eccentric-anomaly window of the active vessel's own
// ellipse that is drawn, and where its path meets the ground. A periapsis
// under the surface ends the path at the ellipse's ground crossing; on a body
// with air the drag-included forecast (World.ActiveImpactPoint) wins when
// the orbit reaches the atmosphere, so the line stops where the mark is.
// The whole 0..2π with falls == false when the path never meets the ground.
func (v *OrbitView) ownPathWindow(w *sim.World, c *spacecraft.Spacecraft, el orbital.Elements, primaryPos orbital.Vec3) (ea0, ea1 float64, fallAt orbital.Vec3, falls bool) {
	groundR := c.Primary.RadiusMeters()
	span := orbital.EllipseGroundSpan(el, groundR)
	ea0, ea1 = span.From, span.To
	if span.Clipped {
		fallAt, falls = primaryPos.Add(orbital.PositionAtTrueAnomaly(el, orbital.TrueAnomaly(span.To, el.E))), true
	}
	if atm := c.Primary.Atmosphere; atm != nil && el.Periapsis() < groundR+atm.CutoffAltitude {
		if p, ok := w.ActiveImpactPoint(); ok {
			end := orbital.EccentricAnomalyAt(el, p)
			if span.Clipped {
				ea1 = math.Max(span.From, math.Min(span.To, end))
			} else {
				ea0, ea1 = end-2*math.Pi, end
			}
			fallAt, falls = primaryPos.Add(p), true
		}
	}
	return ea0, ea1, fallAt, falls
}

// frozenArcLine is one captured SOI-pass arc line: the segments, the
// anchor body ID to rebase them against (Local-to-Body, ADR 0021 B —
// with the #157 root substitution already applied), and the colour they
// were drawn in (bright or dim, per ADR 0020 B). Replayed steady during a
// burn by drawSOIPass; see burnFrozenArcs.
type frozenArcLine struct {
	segs   []sim.SOISegment
	anchor string
	color  render.Color
}

func (v *OrbitView) drawNodes(w *sim.World) {
	c := w.ActiveCraft()
	if c == nil {
		v.clearBurnFrozenLines()
		return
	}
	// While a finite burn fires, replay the dashed post-burn orbit frozen
	// from the last coasting frame instead of suppressing it (the v0.10.1
	// behaviour). The firing node is popped from c.Nodes at ignition
	// (executeDueNodesFor) and PredictedLegs short-circuits to nil under an
	// ActiveBurn, so a live recompute is empty; the older inline recompute
	// instead whirled the markers around the orbit. Holding the snapshot
	// steady keeps the purple preview on-screen without reviving the whirl.
	// Only the LEGS replay — the Δ node crosshairs stay off (they were the
	// whirl's subject and carry click tags the burn has already popped).
	if c.ActiveBurn != nil {
		v.plotPredictedLegs(w, v.burnFrozenLegs)
		return
	}
	// Coasting: drawNodes runs first in the overlay pass (orbit.go ~865), so
	// reset the whole frozen-lines snapshot here; drawSOIPass repopulates the
	// arc + rings after us.
	v.clearBurnFrozenLines()
	if len(c.Nodes) == 0 {
		return
	}

	// The node markers + dashed legs are a pure function of (craft, nodes,
	// clock) for a coasting craft; cachedPredictedRender recomputes them
	// only when that changes (ADR 0017 decision C). Projection and the
	// zoom-skip run every frame from the cached inertial geometry.
	data := v.cachedPredictedRender(w)

	for _, m := range data.markers {
		pos := w.BodyPosition(m.primary).Add(m.rel)
		// Unified marker (ADR 0020): a single Δ glyph in the node's
		// per-leg colour (the documented positional-colour exception),
		// over a tagged pixel that carries NodeIdx so a click still
		// resolves to the planted node. Maneuver markers are not
		// occlusion-culled (a node behind the body still shows), so we
		// don't gate on IsBehindBody here.
		//
		// ADR 0041 §3: the same pixel also carries the Inspect Owner, so
		// a planted node can be inspected ("Node 2") as well as clicked
		// open. NodeIdx keeps driving the click-to-edit action.
		tag := m.tag
		nodeRef := InspectRef{Kind: InspectNode, NodeIdx: tag.NodeIdx}
		if tag.NodeIdx > 0 {
			tag.Owner = nodeRef.OwnerKey()
			if _, _, onCanvas := v.canvas.Project(pos); onCanvas {
				// A node is a plan, not a place to aim at — the Target
				// slot has no node kind, so Enter refuses rather than
				// pretending.
				v.addInspectable(nodeRef, inspectNodeName(tag.NodeIdx), pos, false)
			}
		}
		markerColor := tag.Color
		if v.isInspected(nodeRef) {
			markerColor = render.ColorInspect
		}
		v.drawMarkerClear(pos, render.MarkerManeuver, render.MarkerNominal, markerColor, tag)
	}
	v.plotPredictedLegs(w, data.legs)
	// Snapshot the dashed legs so an imminent ignition can keep them visible
	// (replayed above). data.legs is cache-owned and not recomputed during a
	// burn (drawNodes returns early before cachedPredictedRender), so holding
	// the slice header is safe.
	v.burnFrozenLegs = data.legs
}

// plotPredictedLegs plots the dashed post-burn legs onto the canvas: home-SOI
// samples at their inertial positions, foreign-SOI samples rebased
// Local-to-Body (ADR 0021 B). Shared by the live coasting path and the frozen
// burn-time replay.
func (v *OrbitView) plotPredictedLegs(w *sim.World, legs []predictLegDraw) {
	if w.ActiveCraft() == nil {
		return
	}
	scale := v.canvas.Scale()
	for _, leg := range legs {
		// Skip legs whose orbit projects too small to convey shape
		// (heliocentric view of a planet-frame leg) — same rule as the
		// live ellipse, keeping the canvas from painting a blob on top of
		// the parent body. apoapsisM ≤ 0 marks a hyperbolic / a≤0 leg that
		// always renders.
		if leg.apoapsisM > 0 && leg.apoapsisM*scale < minOrbitPixels {
			continue
		}
		for si, seg := range leg.segs {
			// Every segment — home and foreign alike — inks as one
			// phase-continuous DASHED polyline (Planned class, ADR 0041
			// §2): a plan's before-it-fires consequence. The home transfer
			// leg used to be scattered stride-2 dots on the theory that
			// joining it up read as a stray line shooting past the
			// encounter; that disconnect is really the
			// inertial-leg-vs-rebased-arc gap at the SOI boundary (the leg
			// aims at the body's FUTURE position, the encounter arc is
			// rebased to its CURRENT one), and dotting the leg only hid it
			// by making the leg unreadable when zoomed in. Fill stays
			// within a segment, so an SOI transition is still never
			// bridged.
			pts := w.PlannedSegmentDrawPoints(seg)
			v.canvas.PlotPolylineClass(pts, leg.color, widgets.ClassPlanned)
			if leg.hit && si == len(leg.segs)-1 && len(pts) > 0 {
				v.noteImpact(w, seg.PrimaryID, pts[len(pts)-1], render.MarkerNominal)
			}
		}
	}
}

// drawCommPath draws the active probe's CommNet relay sightline — the chain
// from the probe through any relay hops to a ground station — as a sparse
// teal dotted beam (step 3) on the canvas (ADR 0027 / C2-7). A no-op unless
// the active craft is a connected probe (a manned or out-of-contact craft
// returns no path). The chain points are absolute world positions — the same
// frame the canvas projects bodies and craft in (body position + state) — so
// no rebasing is needed. Every link is guaranteed unoccluded by a body in 3D
// (the comm graph only links nodes with clear line of sight), so a straight
// chord per segment is physically faithful.
func (v *OrbitView) drawCommPath(w *sim.World) {
	pts, _, connected := w.ActiveCommPath()
	if !connected {
		return
	}
	for i := 0; i+1 < len(pts); i++ {
		// Force-bridge: a relay link is a real straight sightline, so it must
		// draw all the way toward its (often off-screen) far endpoint — a
		// Moon→Earth hop spans far more than the canvas. The guarded variant
		// would dot-only such a hop (the orbit-arc rule); the forced variant
		// clips to the canvas and draws the visible run (C2-7 follow-up).
		v.canvas.PlotDenseLineForcedColored(pts[i], pts[i+1], render.ColorCommLink, 3)
	}
}

// plotArcLine plots one captured SOI-pass arc line (purple), rebasing its
// segments Local-to-Body against the stored anchor. Shared by the live
// coasting path and the frozen burn-time replay.
func (v *OrbitView) plotArcLine(w *sim.World, line frozenArcLine) {
	for _, seg := range line.segs {
		// Planned class (ADR 0041 §2): an encounter arc is a predicted
		// consequence like a node leg, so it dashes the same way. Fill
		// stays within a segment, so an SOI-transition boundary isn't
		// bridged by a chord.
		v.canvas.PlotPolylineClass(w.SegmentDrawPoints(seg, line.anchor), line.color, widgets.ClassPlanned)
	}
}

// clearBurnFrozenLines drops the frozen trajectory-line snapshot. Called at
// the top of the coasting overlay pass (drawNodes) and whenever there's no
// active craft, so a stale preview can't replay into the next burn.
func (v *OrbitView) clearBurnFrozenLines() {
	v.burnFrozenLegs = nil
	v.burnFrozenArcs = v.burnFrozenArcs[:0]
	v.burnFrozenRings = v.burnFrozenRings[:0]
}

// soiCounterfactualDim scales the no-burn arc's colour when a node is
// planted, so the dim counterfactual reads as visibly secondary to the
// bright node-modified path drawn in the same SOI (ADR 0019 D / ADR 0020 B).
const soiCounterfactualDim = 0.5

// soiRingDim scales the foreign-SOI hue for the SOI Ring (ADR 0021 C) —
// dimmer than the counterfactual arc's 0.5, so the dotted boundary reads
// as a quiet backdrop under both the bright pass arc and the dim no-burn
// arc that cross it.
const soiRingDim = 0.4

// soiRingMinPixels skips the SOI Ring when its projected radius is too
// small to read as a boundary (heliocentric zoom) — a handful of dots on
// top of the body's own disk would smear, not inform.
const soiRingMinPixels = 4

// drawSOIRing draws the dim dotted SOI Ring around a pass Body (ADR 0021
// C): a screen-space circle at the body's parent-relative SOI radius
// (issue #143), anchored at the Body's CURRENT position — the same anchor
// SegmentDrawPoints rebases the Local-to-Body Arc onto, so the arc
// visibly enters and exits on the ring and the hyperbola gets scale.
// Quiet bodies (no active pass) never reach here: drawSOIPass calls this
// only for bodies a live / counterfactual / planned pass crosses.
func (v *OrbitView) drawSOIRing(w *sim.World, b bodies.CelestialBody) {
	soi := w.BodySOIRadius(b)
	if soi <= 0 {
		return
	}
	pxR := int(math.Round(soi * v.canvas.Scale()))
	if pxR < soiRingMinPixels {
		return
	}
	v.canvas.RingDottedColored(w.BodyPosition(b), pxR, render.Shade(render.ColorForeignSOI, soiRingDim))
}

// drawSOIPass renders the live trajectory's upcoming SOI Pass (ADR 0019):
// the foreign-SOI arc as a single bright solid leg, plus a Perilune ⊕
// marker at closest approach — or, when perilune dips below the surface,
// the arc ends at the ground in an Impact ⊗ (ADR 0078 decision 3). Always-on and
// independent of the Target slot; the apoapsis-reach guard inside the
// cached predictor keeps a stable orbit that reaches no SOI free.
func (v *OrbitView) drawSOIPass(w *sim.World) {
	// While a finite burn fires, replay the purple SOI-pass arc + its dotted
	// SOI ring(s) frozen from the last coasting frame (lines only — no
	// Perilune / Entry / Exit markers). Same rationale as drawNodes: the live
	// pass is recomputed from the mutating orbit (and the planted node is
	// gone), so it would vanish or jump; the frozen line keeps the encounter
	// preview steady through the burn. drawNodes (the prior overlay pass) has
	// already reset the snapshot on coasting frames.
	if c := w.ActiveCraft(); c != nil && c.ActiveBurn != nil {
		for _, b := range v.burnFrozenRings {
			v.drawSOIRing(w, b)
		}
		for _, line := range v.burnFrozenArcs {
			v.plotArcLine(w, line)
		}
		return
	}

	arc := v.cachedSOIPass(w)

	// SOI Ring (ADR 0021 C): every body with an active pass — and only
	// those — wears its dotted boundary, drawn first so the arcs and
	// marker glyphs paint over the ring's dots.
	if arc.cfOK {
		v.drawSOIRing(w, arc.counterfactual.Body)
		v.burnFrozenRings = append(v.burnFrozenRings, arc.counterfactual.Body)
	}
	if arc.plOK && (!arc.cfOK || arc.planned.Body.ID != arc.counterfactual.Body.ID) {
		v.drawSOIRing(w, arc.planned.Body)
		v.burnFrozenRings = append(v.burnFrozenRings, arc.planned.Body)
	}

	// The no-burn arc. With no node planted it IS the live pass, drawn
	// bright; with a node planted it's the counterfactual ("what you'll hit
	// if you don't burn"), drawn dim and capped at the node so it never
	// trails past the burn (ADR 0019 D). brightness = state (ADR 0020 B).
	if arc.cfOK {
		arcColor := render.ColorForeignSOI
		markerState := render.MarkerNominal
		if arc.hasNodes {
			arcColor = render.Shade(render.ColorForeignSOI, soiCounterfactualDim)
			markerState = render.MarkerCounterfactual
		}
		// The arc and its Perilune marker draw Local-to-Body (ADR 0021 B):
		// body-relative samples anchored at the pass Body's current
		// position — the same rebase the planted-node legs get, so the dim
		// counterfactual and the bright planned ink at one body agree.
		//
		// homeID trap (#157): for the in-SOI residence pass the pass Body
		// IS the craft's primary, so the arc segments carry PrimaryID ==
		// Primary.ID — and SegmentDrawPoints short-circuits home segments
		// to their inertial sample positions, which would reintroduce the
		// #147 smear for exactly this arc. Anchoring against the system
		// root instead rebases the in-SOI leg at the Body's current
		// position. A sibling pass never triggers the substitution — its
		// Body is a sibling of the primary, not the primary itself.
		homeID := w.ActiveCraft().Primary.ID
		if arc.counterfactual.Body.ID == homeID {
			homeID = w.System().Bodies[0].ID
		}
		// The arc line + its in-SOI residence continuation (#157): the whole
		// onward path the craft will fly, drawn in one colour/brightness.
		// Foreign (parent-frame) segments rebase Local-to-Body; root-frame
		// segments draw at their inertial samples. Captured as one frozen line
		// so a burn replays the same geometry steady.
		line := frozenArcLine{
			segs:   arc.cfSegs,
			anchor: homeID,
			color:  arcColor,
		}
		v.plotArcLine(w, line)
		v.burnFrozenArcs = append(v.burnFrozenArcs, line)
		// A pass that meets the ground ends there in ⊗ (ADR 0078 decision 3),
		// dim like the rest of the no-burn path; no ⊕ under the ground. At the
		// craft's own primary the own path's ⊗ is that mark already.
		if arc.cfHit && len(arc.cfSegs) > 0 && arc.counterfactual.Body.ID != w.ActiveCraft().Primary.ID {
			last := arc.cfSegs[len(arc.cfSegs)-1]
			if pts := w.SegmentDrawPoints(last, homeID); len(pts) > 0 {
				v.noteImpact(w, last.PrimaryID, pts[len(pts)-1], markerState)
			}
		}
		if arc.counterfactual.HasPerilunePt && !arc.counterfactual.Impact {
			v.drawMarkerClear(w.PerilunePosition(arc.counterfactual), render.MarkerPerilune, markerState, "", widgets.CellTag{})
		}
		// SOI Entry / Exit glyphs at the arc's ring crossings (ADR 0021 C),
		// in the same brightness=state vocabulary as the Perilune: dim when
		// this arc is the counterfactual under a planted node, bright when
		// it IS the live path. No Exit when the arc never leaves the SOI
		// (impact / horizon-truncated / node-capped).
		if arc.counterfactual.HasEntry {
			v.drawMarkerClear(w.EntryPosition(arc.counterfactual), render.MarkerSOIEntry, markerState, "", widgets.CellTag{})
		}
		if arc.counterfactual.HasExit {
			v.drawMarkerClear(w.ExitPosition(arc.counterfactual), render.MarkerSOIExit, markerState, "", widgets.CellTag{})
		}
	}

	// The planned (node-modified) path's markers, drawn bright over the
	// node legs (which drawNodes already paints): the Perilune — the safe
	// periapsis the burn produces, against the dim no-burn Impact (ADR
	// 0019 D) — plus its own SOI Entry / Exit ring crossings. Drawn after
	// the counterfactual so the bright planned glyph wins a shared cell.
	if arc.plOK {
		if arc.planned.HasPerilunePt && !arc.planned.Impact {
			v.drawMarkerClear(w.PerilunePosition(arc.planned), render.MarkerPerilune, render.MarkerNominal, "", widgets.CellTag{})
		}
		if arc.planned.HasEntry {
			v.drawMarkerClear(w.EntryPosition(arc.planned), render.MarkerSOIEntry, render.MarkerNominal, "", widgets.CellTag{})
		}
		if arc.planned.HasExit {
			v.drawMarkerClear(w.ExitPosition(arc.planned), render.MarkerSOIExit, render.MarkerNominal, "", widgets.CellTag{})
		}
	}
}

// composeNavballOverlay paints the framed navball into the bottom-
// right corner of canvasStr and returns the modified string.
// recordControls=true also captures the panel's clickable hit
// boxes into v.navballControls for the orbit screen's mouse
// dispatch (the launch screen doesn't take navball clicks, so it
// passes false). When the active craft has no defined nose
// direction, or the canvas is too small to hold the panel, the
// canvas is returned unchanged.
//
// Extracted from orbit.Render in v0.11.4+ so the LaunchView can
// composite the same panel in its bottom-right (sub-scope 6).
func (v *OrbitView) composeNavballOverlay(w *sim.World, canvasStr string, cCols, cRows int, recordControls bool) string {
	g := navballGeometry(cCols, cRows)
	if !w.CraftVisibleHere() ||
		cCols < g.panelW+2 || cRows < g.panelH+2 {
		return canvasStr
	}
	rawLat, rawLon, ok := w.NavballSubObserver()
	if !ok {
		return canvasStr
	}
	subLat, subLon := v.stickyNavballSubObserver(rawLat, rawLon)
	disk := v.cachedNavballPanelDisk(g, w, subLat, subLon, canvasLook(v.settings), v.blinkSecondHalf())
	_, hdg, hdgOK := w.NavballNoseReading()
	panel, boxes := v.buildNavballPanel(g, disk, w.NavMode, w.InstantSAS, w.RCSActive(), v.navballNoseLine(w), hdg, hdgOK)
	atCol := cCols - g.panelW
	atRow := cRows - g.panelH - 1
	lines := strings.Split(canvasStr, "\n")
	lines = overlayStyledBlock(lines, panel, atRow, atCol, cCols)
	out := strings.Join(lines, "\n")
	if recordControls {
		for _, b := range boxes {
			v.navballControls = append(v.navballControls, navballControlBox{
				id:       b.id,
				colStart: atCol + b.colStart + 1,
				colEnd:   atCol + b.colEnd + 1,
				row:      atRow + b.row + 2,
			})
		}
	}
	return out
}

// ComposeNavballOverlay is the exported entry the LaunchView calls
// to drop the same bottom-right navball panel into its canvas
// (sub-scope 6 / v0.11.4+). recordControls is forced false — the
// launch screen doesn't take navball clicks; the orbit-screen
// path keeps its hit-box capture by going through the private
// helper directly.
func (v *OrbitView) ComposeNavballOverlay(w *sim.World, canvasStr string, cCols, cRows int) string {
	return v.composeNavballOverlay(w, canvasStr, cCols, cRows, false)
}

// craftHasOrbit is the single "does this vessel have a real orbit"
// predicate (issue #375). integrateLanded (internal/sim/landed.go)
// deliberately feeds a parked craft V = ω × R — surface co-rotation
// velocity, correct physics for a future liftoff — but that state
// happens to satisfy ElementsFromState as a valid-looking ellipse
// (apoapsis pinned at the vessel, periapsis a few metres from the
// primary's centre, sign-flipping at the display quantum every tick).
// Nothing about the physics is wrong; a Landed craft simply isn't
// orbiting, so every surface that would otherwise read its elements —
// the map's ellipse + apsis markers, the ORBIT/TARGET chips, and the
// TARGET chip's closest-approach TCA/CA prediction + ✕ marker (the
// batched-review follow-up: NextClosestApproach(Positions) Kepler-
// propagates the same pseudo-orbit if fed a landed target's state) —
// gates on this instead of re-deriving "is this real" from Landed each
// time. A relayed ghost can be landed too (ADR 0066): it carries
// Ghost.Landed rather than a Spacecraft, so the ghost readers (TARGET's
// targetGhostCells, the Proximity and K guards) test that field instead of
// calling this.
func craftHasOrbit(c *spacecraft.Spacecraft) bool {
	return c != nil && !c.Landed
}

// shouldShowChuteHUD gates the v0.12 Slice 3 CHUTE block: shown for any
// chute-bearing vessel (HasParachute mirror true) that is still in
// flight — not Landed (the descent is over) and not Crashed (no chute
// could save it). Independent of the LAUNCH / DESCENT atmosphere gates;
// the chute readout is relevant for the whole descent, and STOWED state
// reminds the player they can still arm it.
func shouldShowChuteHUD(c *spacecraft.Spacecraft) bool {
	if c == nil {
		return false
	}
	return c.HasParachute && !c.Landed && !c.Crashed
}

// isSubOrbitalClimb reports whether the active craft is climbing away from
// its primary with periapsis still below the surface (ADR 0051 decision
// 10, correction C4: "periapsis below the surface and climbing"). Renamed
// from isAirlessAscent (slice 2): that name was wrong on its own terms,
// since the predicate carries no atmosphere test of its own and reads an
// Earth ascent exactly the same as a Moon ascent (deliberately: it is
// body-agnostic by design, not by omission). Slice 2 pairs it with the
// airless (Atmosphere == nil) gate at its call site to close #454's gap:
// today shouldShowLaunchHUD's atmosphere test forces deriveFlightPhase to
// read PhaseDescent for every airless ascent (audit C74), so no predicate
// answers "is this an ascent" correctly on an airless world.
//
// "Climbing" is vUp >= 0 (not strictly > 0), matching deriveFlightPhase's
// own ascent branch: at the exact instant of apoapsis on a low ellipse
// (vUp == 0) the craft hasn't started descending yet, and C4's "it is the
// same situation" throughout the climb includes that peak. A stable
// circular orbit has vUp == 0 at every point, so the periapsis-below-
// surface test (not the vUp test) is what correctly reads that case
// false. A Landed vessel is never ascending regardless of its state
// vector (co-rotation velocity can otherwise look like a valid orbit,
// issue #375, see craftHasOrbit above).
//
// Hyperbolic/degenerate states (E >= 1 or A <= 0) are handled by the same
// Periapsis() formula (a(1-e), which is also the correct periapsis
// distance for a hyperbola) rather than a special-cased branch: no
// atmosphere-based altitude clamp is available here the way
// shouldShowLaunchHUD has one, and this predicate has no consumer yet, so
// a defensible default (don't panic, don't special-case) is enough for
// this slice; slice 2 revisits it if a real consumer needs otherwise.
//
// No consumer yet (carried from ADR 0051 slice 1 groundwork, renamed in
// slice 2): deriveFlightPhase and shouldShowLaunchHUD are unchanged.
func isSubOrbitalClimb(c *spacecraft.Spacecraft) bool {
	if c == nil || c.Landed {
		return false
	}
	var vUp float64
	if r := c.State.R; r.Norm() > 0 {
		vUp = c.State.V.Dot(r.Unit())
	}
	if vUp < 0 || c.Altitude() >= sim.AscentAltitudeBoundM(c) { // far from the pad is no ascent (#1067)
		return false
	}
	mu := c.Primary.GravitationalParameter()
	if mu == 0 {
		return false
	}
	el := orbital.ElementsFromState(c.State.R, c.State.V, mu)
	periAlt := el.Periapsis() - c.Primary.RadiusMeters()
	return periAlt < 0
}

// viewBasis returns the canvas projection basis for the world's
// current ViewMode. Seven cases — ViewFollow (ADR 0079 default), ViewTilted (v0.10.6+;
// perifocal tilt with TiltedWorldBasis fallback), four cardinals
// (Top XY-drop, Right YZ, Bottom XY mirrored, Left YZ mirrored),
// and orbit-flat (perifocal x̂/ŷ for a clean ellipse regardless
// of inclination). Orbit-flat falls back to Top's basis when the
// orbit is degenerate (no craft, Landed, e ≥ 1, a ≤ 0); ViewTilted
// falls back to TiltedWorldBasis in the same cases so the depth
// cue stays alive on the pad.
//
// Single-craft today; multi-craft will need an active-craft selector
// to disambiguate "the active orbit" (state-of-game.md §2 backlog).
func viewBasis(w *sim.World) widgets.Basis {
	switch w.ViewMode {
	case sim.ViewFollow:
		return followBasis(w)
	case sim.ViewTilted:
		thetaRad := w.ViewTilt.Theta * math.Pi / 180
		phiRad := w.ViewTilt.Phi * math.Pi / 180
		el, ok := activeCraftElements(w)
		// v0.10.7+: launch-anchor overrides φ with local-vertical while
		// the active craft is in the launch band (apoAlt ≤ 200 km).
		// Render-computed on-read — World.ViewTilt.Phi stays at the
		// player's value (currently always 0; player-φ controls deferred
		// to a post-playtest signal) so future shift+←→ wiring won't
		// collide with per-tick anchor writes.
		if anchorPhi, active := sim.LaunchAnchorPhi(w.ActiveCraft(), el, ok); active {
			phiRad = anchorPhi
		}
		if !ok {
			return widgets.TiltedWorldBasis(thetaRad, phiRad)
		}
		return widgets.TiltedPerifocalBasis(el, thetaRad, phiRad)
	case sim.ViewRight:
		return widgets.Basis{
			X: orbital.Vec3{Y: 1},
			Y: orbital.Vec3{Z: 1},
		}
	case sim.ViewBottom:
		return widgets.Basis{
			X: orbital.Vec3{X: 1},
			Y: orbital.Vec3{Y: -1},
		}
	case sim.ViewLeft:
		return widgets.Basis{
			X: orbital.Vec3{Y: -1},
			Y: orbital.Vec3{Z: 1},
		}
	case sim.ViewOrbitFlat:
		el, ok := activeCraftElements(w)
		if !ok {
			return widgets.DefaultBasis()
		}
		xHat, yHat := orbital.PerifocalBasis(el)
		return widgets.Basis{X: xHat, Y: yHat}
	}
	return widgets.DefaultBasis() // ViewTop or any future mode
}

// followBasis is ViewFollow's projection (ADR 0079, decision 2 as amended):
// the camera looks straight down at the ground, so the depth axis is r-hat,
// the aim point's direction from the primary's centre (World.FollowAnchor:
// held still while the vessel crosses beneath it, re-aimed over the vessel
// when it nears the edge).
// In orbit, screen-right is the way the orbit runs under the aim point and
// screen-up its north side (ADR 0079 amendment 5), so the orbit lies at the same
// angle wherever you are on it; for an equatorial prograde orbit that is east
// right, north up. Landed (or with no trustworthy orbit plane) screen-right is
// local east (n x r-hat, n the primary's spin axis), screen-up north, so it
// reads like a map. Near a pole east is undefined (sin of the
// colatitude below followDegenerateRel), so screen-right is the travel direction
// along the local horizontal instead; Top's axes if that is degenerate too or there is no
// vessel. The player's yaw (World.FollowYaw, the { } keys) turns it about the
// depth axis.
func followBasis(w *sim.World) widgets.Basis {
	up, ok := w.FollowAnchor()
	if !ok {
		return widgets.DefaultBasis()
	}
	c := w.ActiveCraft()
	// Lift the camera FollowLiftDeg off the orbit plane toward the orbit's
	// north side, so the ring reads as a curve and not an edge-on line, and
	// lay the orbit left to right (h x up is the way it runs under the aim
	// point), so it sits at the same angle wherever you are on it. A landed
	// vessel has no ring to show and keeps looking straight down at the map;
	// a near-radial velocity has no trustworthy orbit plane.
	var x orbital.Vec3
	if h := c.State.R.Cross(c.State.V); !c.Landed && h.Norm() > followDegenerateRel*c.State.R.Norm()*c.State.V.Norm() {
		if hp := h.Sub(up.Scale(h.Dot(up))); hp.Norm() > followDegenerateRel*h.Norm() {
			t := w.FollowLiftDeg() * math.Pi / 180
			up = up.Scale(math.Cos(t)).Add(hp.Unit().Scale(math.Sin(t)))
			x = h.Cross(up)
		}
	}
	if x.Norm() == 0 {
		n := render.BodyRotationAxisWorld(c.Primary)
		x = orbital.Vec3{X: n.X, Y: n.Y, Z: n.Z}.Cross(up)
	}
	if x.Norm() < followDegenerateRel {
		v := c.State.V
		x = v.Sub(up.Scale(v.Dot(up)))
		if v.Norm() == 0 || x.Norm() < followDegenerateRel*v.Norm() || x.Norm() < 1e-6 {
			return widgets.DefaultBasis()
		}
	}
	x = x.Unit()
	y := up.Cross(x)
	if phi := w.FollowYaw * math.Pi / 180; phi != 0 {
		cs, sn := math.Cos(phi), math.Sin(phi)
		x, y = x.Scale(cs).Sub(y.Scale(sn)), y.Scale(cs).Add(x.Scale(sn))
	}
	return widgets.Basis{X: x, Y: y}
}

// followDegenerateRel is how small the relative size of a cross product may
// get before the follow view stops trusting its direction (about 0.06 degrees).
const followDegenerateRel = 1e-3

// activeCraftElements returns the active craft's heliocentric-or-
// primary-centric Keplerian elements when they're meaningful for
// basis selection, and ok=false when the perifocal basis is
// undefined: no active craft, Landed (co-rotating "orbit" would
// lock the camera to the body and freeze the surface texture),
// hyperbolic (e ≥ 1), or degenerate (a ≤ 0 / NaN / Inf). Shared by
// ViewTilted's perifocal-vs-world fallback and ViewOrbitFlat's
// perifocal-vs-DefaultBasis fallback so both modes apply the same
// "is the orbit basis usable?" rule. v0.10.6+.
func activeCraftElements(w *sim.World) (orbital.Elements, bool) {
	c := w.ActiveCraft()
	if c == nil {
		return orbital.Elements{}, false
	}
	if c.Landed {
		return orbital.Elements{}, false
	}
	mu := c.Primary.GravitationalParameter()
	if mu <= 0 {
		return orbital.Elements{}, false
	}
	el := orbital.ElementsFromState(c.State.R, c.State.V, mu)
	if el.A <= 0 || el.E >= 1 || math.IsNaN(el.A) || math.IsInf(el.A, 0) {
		return orbital.Elements{}, false
	}
	return el, true
}

// mapBodyPixelRadius is BodyPixelRadius as the orbit map draws it. Identical
// except for stars (G7 Q1, #506): the tier fallback's 6 px star swallows the
// whole inner system at the "g" fit (Earth's entire orbit is ~2 px across),
// so a star below the true-size threshold draws at its honest size with a 2
// px floor.
func mapBodyPixelRadius(b bodies.CelestialBody, isPrimary bool, scale float64, maxPx int) int {
	if b.BodyType == "Star" && scale > 0 {
		if r := b.RadiusMeters(); r > 0 {
			if truePx := int(math.Round(r * scale)); truePx < 4 {
				if truePx < 2 {
					truePx = 2
				}
				return truePx
			}
		}
	}
	r := BodyPixelRadius(b, isPrimary, scale, maxPx)
	if r < minBodyDrawnRadius {
		r = minBodyDrawnRadius
	}
	return r
}

// mapOcclusionPixelRadius is the radius that hides things behind a body. Past
// the disk's cap the ground is filled at its true radius (the groundPx branch
// in the body loop), so the cut must use that too: capped, it cut nothing
// zoomed in and the far half of an orbit drew across the planet.
func mapOcclusionPixelRadius(b bodies.CelestialBody, isPrimary bool, scale float64, canvasReach int) int {
	if groundPx := b.RadiusMeters() * scale; groundPx > float64(canvasReach) {
		return int(math.Round(groundPx))
	}
	return mapBodyPixelRadius(b, isPrimary, scale, canvasReach)
}

// minBodyDrawnRadius is the smallest disk any body draws on the map, in
// braille dots (GM Q1, #591): about 3 cells by 2 rows, enough to see a moon
// you framed under its own glyph. A moon inside its planet's drawn disk is
// exempt (drawnBodyRadius).
const minBodyDrawnRadius = 2

// coronaRingRadii returns the pixel radii of the star's corona rings (1.4x
// and 1.8x the drawn radius r). A ring is dropped when it would reach the
// innermost orbit around the star (innerOrbitPx, the smallest periapsis on
// screen; <= 0 means no orbit to clear). Orbits are drawn tilted, so only
// half the periapsis distance is counted as guaranteed clear. G7 Q1 / fix 2:
// a corona over the inner orbits is the knot the wide map used to show, and
// zooming in must not bring it back while an orbit is inside it.
func coronaRingRadii(r, canvasReach int, innerOrbitPx float64) []int {
	var out []int
	for _, mult := range []float64{1.4, 1.8} {
		cpx := int(float64(r) * mult)
		if cpx <= r || cpx >= canvasReach {
			continue
		}
		if innerOrbitPx > 0 && float64(cpx) >= innerOrbitPx*0.5 {
			continue
		}
		out = append(out, cpx)
	}
	return out
}

// innermostOrbitPx is the smallest periapsis, in screen pixels at scale, of
// any body orbiting the given star (ParentID empty for the system primary,
// else the star's own ID). 0 when nothing orbits it.
func innermostOrbitPx(sys *bodies.System, star bodies.CelestialBody, isPrimary bool, scale float64) float64 {
	best := 0.0
	for i := range sys.Bodies {
		b := sys.Bodies[i]
		if b.ID == star.ID || b.SemimajorAxis == 0 {
			continue
		}
		if !(b.ParentID == star.ID || (isPrimary && b.ParentID == "")) {
			continue
		}
		px := b.SemimajorAxisMeters() * (1 - b.Eccentricity) * scale
		if best == 0 || px < best {
			best = px
		}
	}
	return best
}

// foldsIntoParent reports whether a moon sits within a pixel of its (non-
// primary) planet on screen. Such a moon shares the planet's cell, and since
// moons draw after their planet its glyph used to overwrite the planet's:
// Jupiter and Mars read as hollow moon circles at the "g" fit (G7 fix 1,
// #506). The planet keeps the cell's glyph; the moon's 1 px disk still draws.
func foldsIntoParent(sys *bodies.System, b bodies.CelestialBody, pos orbital.Vec3, w *sim.World, scale float64) bool {
	if b.ParentID == "" {
		return false
	}
	parent := sys.ParentOf(b)
	if parent == nil || parent.ID == b.ID || parent.ID == sys.Primary().ID {
		return false
	}
	return pos.Sub(w.BodyPosition(*parent)).Norm()*scale < 1
}
