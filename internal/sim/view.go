package sim

import (
	"math"
	"strings"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
)

// ViewMode selects the canvas projection — which world axes map to
// canvas X+ and Y+. v0.6.4+. World-level state so the orbit screen
// and the maneuver-planner mini-canvas share the same camera angle
// without per-screen coordination.
//
// Nine values, but two different shapes (issue #348 §4 / ADR 0043).
// Seven are pure projections, cycled by the `v` key
// (ProjectionViewModes): the follow view (the zero-value
// default, ADR 0079), the v0.10.6 perspective-tilt view, four hard-coded cardinal views (Top, Right,
// Bottom, Left), and the orbit-flat view that projects onto the
// active craft's orbit plane regardless of inclination — for these,
// per the Camera Contract (ADR 0021), a ViewMode never picks the
// camera's center or zoom, only which projection. The other two —
// ViewLaunch and ViewProximity — are scenes, not projections: each is
// reached by its own toggling jump key (V, o) rather than the `v`
// cycle, and each re-centres and re-scales the camera on entry as its
// own Framing Event. The v0.17.3 ViewTarget and v0.18.0 ViewSOIPass
// auto-framing views are retired (ADR 0021 D) — reading an encounter
// is "focus the pass Body", and the Local-to-Body arc draws the
// capture curve there.
type ViewMode int

const (
	// ViewFollow (ADR 0079) is the zero value, so a new World opens in it
	// (bar the very first game, OpenFreshGame): the camera sits above the
	// active vessel, centred on it, looking down from 35 degrees above its orbit,
	// riding round the body with it so the ground streams beneath it. The orbit runs
	// left to right with its north side up, at the same angle all the way round
	// (landed: north up, east right), and the { } keys turn it (World.FollowYaw).
	// Camera Contract (ADR 0021): only the projection, never the centre or
	// zoom. Falls back to the travel direction near a pole and to ViewTop's
	// axes with no vessel.
	ViewFollow ViewMode = iota
	// ViewTilted (v0.10.6+) renders the active craft's perifocal basis
	// with a polar tilt θ + yaw φ (sourced from World.ViewTilt). When
	// the active craft has no valid orbit (Landed / hyperbolic /
	// degenerate / no craft) the basis falls back to a tilted world-
	// axis basis so the depth cue stays alive on the pad. Was the
	// zero-value default from v0.10.6 until ADR 0079 put ViewFollow
	// ahead of it. Saved by name, not ordinal (#1135).
	ViewTilted
	// ViewTop is the pre-v0.6.4 default: drop world Z, project onto
	// world (X, Y). Equatorial orbits read as ellipses; inclined
	// orbits foreshorten.
	ViewTop
	// ViewRight looks at the system from world +X toward origin:
	// canvas X+ = world Y+, canvas Y+ = world Z+. An equatorial
	// orbit appears edge-on as a horizontal line passing through
	// the body's silhouette — useful for "watch the craft swing
	// around the back of the planet" geometry that Top hides.
	ViewRight
	// ViewBottom mirrors ViewTop vertically — looking up from -Z.
	// Same world-axes projection as Top with canvas Y inverted, so
	// the same orbit reads with N / S flipped. Useful when the
	// player wants the moon "below" the apsidal line for spatial
	// orientation.
	ViewBottom
	// ViewLeft mirrors ViewRight horizontally — looking from -X
	// toward origin. Canvas X+ = world Y-, canvas Y+ = world Z+.
	ViewLeft
	// ViewOrbitFlat projects onto the active craft's orbit plane
	// via the perifocal (x̂, ŷ) basis. Inclined orbits render as
	// clean ellipses with no foreshortening — the geometry the
	// other views can't reveal because they're tied to world axes.
	// Falls back to ViewTop's basis when the orbit is degenerate
	// (no craft, e ≥ 1, a ≤ 0). Useful for reading the orbit's
	// actual shape as if i = 0.
	ViewOrbitFlat
	// ViewLaunch (v0.11.0+) is the chase-cam launch scene — a
	// human-scale side view with the rocket centred, the horizon
	// curving below in Body.SurfaceColor, and a body-fixed pad
	// marker + breadcrumb trail. Routed into automatically on
	// active-slot Landed-false→true transitions (a named Camera
	// Contract carve-out — it answers the player's launch command);
	// also entered and left manually by the toggling `V` jump key
	// (issue #348 §4, ToggleLaunchView) — press to enter with a fresh
	// altitude-derived Framing Event, press again to return to the
	// map exactly as it was left. NOT a `v`-cycle stop (see
	// ProjectionViewModes) — ADR 0021 D's retired apoapsis-floor
	// auto-release means no ambient sim state moves the camera either
	// way. Placed after the projections so ViewFollow stays the
	// zero-value default. ADR-0002 captures the rationale for shipping
	// this as a distinct ViewMode instead of extending ViewTilted.
	ViewLaunch
	// ViewProximity (ADR 0043) is the target-relative close-range view:
	// the Target sits at the canvas centre in LVLH orientation (its
	// orbital prograde screen-right, the primary screen-down) and the
	// active vessel is drawn at its true relative position and scale.
	// The one ViewMode that is NOT a pure projection of the world frame —
	// it re-centres and re-orients on the Target — which is precisely why
	// the world-frame views cannot substitute for it: at docking range
	// both vessels sweep the canvas at orbital speed while the metres
	// between them stay sub-pixel.
	//
	// Target-gated: reachable only while the Target is a vessel or a
	// remote player's ghost (see World.ProximityAvailable). Entered and
	// left by the toggling `o` jump key only — NOT a `v`-cycle stop
	// (issue #348 §4; see ProjectionViewModes). Placed after ViewLaunch
	// so ViewFollow stays the zero-value default.
	ViewProximity
	// ViewChase (ADR 0080 decision 4) is the perspective scene behind and above
	// the active vessel, looking along its travel: the ground runs to a curved
	// horizon, with your own orbit ahead and the other vessels in it. Entered and
	// left by F4 only, like the two scenes above.
	ViewChase
)

// String returns a short human label for the view mode.
func (m ViewMode) String() string {
	switch m {
	case ViewFollow:
		return "follow"
	case ViewTilted:
		return "tilted"
	case ViewTop:
		return "top"
	case ViewRight:
		return "right"
	case ViewBottom:
		return "bottom"
	case ViewLeft:
		return "left"
	case ViewOrbitFlat:
		return "orbit-flat"
	case ViewLaunch:
		return "launch"
	case ViewProximity:
		return "proximity"
	case ViewChase:
		return "chase"
	}
	return "?"
}

// Label is the player-facing name of the view mode: String() title-cased.
// Display layers use this; String() stays the lowercase identifier.
func (m ViewMode) Label() string {
	s := m.String()
	if s == "" || s == "?" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// AllViewModes enumerates EVERY ViewMode value, Launch and Proximity
// included — used for completeness checks (String() distinctness and
// the like), never for the `v`-key cycle. That cycle is
// ProjectionViewModes below (issue #348 §4): Launch and Proximity are
// scenes reached by their own toggling jump keys, not cycle stops.
var AllViewModes = [...]ViewMode{
	ViewFollow,
	ViewTilted,
	ViewTop,
	ViewRight,
	ViewBottom,
	ViewLeft,
	ViewOrbitFlat,
	ViewLaunch,
	ViewProximity,
	ViewChase,
}

// ProjectionViewModes enumerates the SEVEN map projections the `v` key
// cycles, in canonical order: Follow → Tilted → Top → Right → Bottom → Left →
// OrbitFlat, then wraps. The follow view (ADR 0079) opens the cycle as the
// zero-value default, the v0.10.6+ tilt is one press on, the four cardinal cameras follow (each rotates
// 90° around the system), and orbit-flat lands as punctuation before
// the wrap.
//
// Issue #348 §4 (ADR 0043) removed ViewLaunch and ViewProximity from
// this cycle — each is now reached only by its own toggling jump key
// (`V`, `o`) — so unlike the old AllViewModes-based cycle, these seven
// values are NOT the full ViewMode enumeration. They do stay
// contiguous 0..6 in this order, though, so CycleViewMode can still
// advance by modular arithmetic on the ordinal rather than an index
// lookup.
var ProjectionViewModes = [...]ViewMode{
	ViewFollow,
	ViewTilted,
	ViewTop,
	ViewRight,
	ViewBottom,
	ViewLeft,
	ViewOrbitFlat,
}

// baseProjection resolves the map projection CycleViewMode should treat
// as m's position in the seven-stop cycle. For a plain projection this is
// m itself. For ViewLaunch / ViewProximity — issue #348 §4 took both out
// of the cycle, so pressing `v` from inside one has to anchor on
// something — it's the return address the toggle key would restore
// (PrevViewMode / ProxReturnView), unwound across a stacked jump (e.g.
// jumping to Proximity FROM Launch, which ProxReturnView's own doc
// comment anticipates) until it lands on a real projection. Bounded to a
// few hops and defaults to ViewFollow if it somehow doesn't resolve —
// PrevViewMode/ProxReturnView are only ever seeded from a prior ViewMode,
// so a chain this long should never happen, but CycleViewMode must never
// spin on a corrupted chain.
func (w *World) baseProjection(m ViewMode) ViewMode {
	for i := 0; i < 4; i++ {
		switch m {
		case ViewLaunch:
			m = w.PrevViewMode
		case ViewProximity:
			m = w.ProxReturnView
		case ViewChase:
			m = w.ChaseReturnView
		default:
			return m
		}
	}
	return ViewFollow
}

// sceneReturn is the view the jump key of a scene entered now goes back to: the
// current one, or the map under it when the current one would itself come back
// here. Two scenes that were each other's way out would trap the player between
// their keys.
func (w *World) sceneReturn(entering ViewMode) ViewMode {
	for m, i := w.ViewMode, 0; i < 4; i++ {
		switch m {
		case entering:
			return w.baseProjection(w.ViewMode)
		case ViewProximity:
			m = w.ProxReturnView
		case ViewChase:
			m = w.ChaseReturnView
		default: // the launch view only ever returns to a map
			return w.ViewMode
		}
	}
	return w.baseProjection(w.ViewMode)
}

// leaveScene puts the view back to back, a scene's return address.
func (w *World) leaveScene(back ViewMode) {
	if back == ViewLaunch && !w.LaunchSessionActive {
		// The chase-cam we jumped from has since been released (an
		// active-vessel switch onto a flying vessel, or a `v` cycle out
		// of the stack). Restoring ViewLaunch anyway would drop the
		// player into a scene with no session behind it — T+ frozen at
		// zero, no trail, no max-Q — which reads as a broken view
		// rather than a return. Fall through to the map underneath it.
		back = w.baseProjection(ViewLaunch)
	}
	w.ViewMode = back
}

// ToggleChaseView is F4: into the chase view, and back to the view it was
// pressed in. refusal is non-empty only when entry was refused.
func (w *World) ToggleChaseView() (entered bool, refusal string) {
	if w.ViewMode == ViewChase {
		w.leaveScene(w.ChaseReturnView)
		w.recordRow("chase: off")
		return false, ""
	}
	if w.ActiveCraft() == nil {
		return false, "no vessel to follow"
	}
	if !w.CraftVisibleHere() {
		return false, "your vessel is in another system"
	}
	w.ChaseReturnView = w.sceneReturn(ViewChase)
	w.ViewMode = ViewChase
	w.recordRow("chase: on")
	return true, ""
}

// ChaseLiftDefaultDeg is how far above the vessel the chase camera starts.
const ChaseLiftDefaultDeg = 14

// ChaseLiftDeg is how far (degrees) the chase camera sits above the vessel's own
// level: 90 straight overhead, below 0 under it.
func (w *World) ChaseLiftDeg() float64 { return ChaseLiftDefaultDeg + w.ChaseLift }

// NudgeChaseLift raises (delta > 0) or lowers the chase camera by delta degrees,
// held between -90 and 90. Returns the new lift.
func (w *World) NudgeChaseLift(deltaDeg float64) float64 {
	lift := math.Max(-90, math.Min(90, w.ChaseLiftDeg()+deltaDeg))
	w.ChaseLift = lift - ChaseLiftDefaultDeg
	return lift
}

// NudgeChaseYaw swings the chase camera round the vessel by delta degrees,
// wrapping into [0, 360). Returns the new value.
func (w *World) NudgeChaseYaw(deltaDeg float64) float64 {
	w.ChaseYaw = math.Mod(w.ChaseYaw+deltaDeg+360, 360)
	return w.ChaseYaw
}

// CycleViewMode advances ViewMode to the next of the seven map
// projections (ProjectionViewModes), wrapping around. Launch and
// Proximity are no longer cycle stops (issue #348 §4) — pressing `v`
// from inside either one ends that toggle session and advances from the
// projection it would have returned to (baseProjection), so `v` always
// lands on a projection regardless of where it was pressed from.
//
// A ViewMode change is a Framing Event (ADR 0021 A): the orbit screen
// refits the canvas once in response, then leaves the camera alone.
func (w *World) CycleViewMode() {
	if w.ViewMode == ViewLaunch {
		w.LaunchSessionActive = false
	}
	anchor := w.baseProjection(w.ViewMode)
	w.ViewMode = (anchor + 1) % ViewMode(len(ProjectionViewModes))
	w.CentreOnYourVesselInFollow()
}

// CentreOnYourVesselInFollow puts the camera's centre on the active vessel
// when the view is Follow: Follow follows your vessel (Jason, 2026-12-14). The
// view's own choice is otherwise only the projection (ADR 0021); f / F still
// move the focus once you are in it. Called on arriving in Follow and when a
// session opens, which is always in Follow.
func (w *World) CentreOnYourVesselInFollow() {
	if w.ViewMode == ViewFollow && w.ActiveCraft() != nil {
		w.Focus = Focus{Kind: FocusCraft}
	}
}

// FollowAnchor is the direction from the active vessel's primary that
// ViewFollow looks down along: straight above the vessel, wherever it is, so
// the camera rides round the body with it and the ground streams beneath it
// (ADR 0079 amendment 8). ok is false with no vessel or a vessel at the centre.
func (w *World) FollowAnchor() (dir orbital.Vec3, ok bool) {
	c := w.ActiveCraft()
	if c == nil || c.State.R.Norm() == 0 {
		return orbital.Vec3{}, false
	}
	return c.State.R.Unit(), true
}

// ViewTilt holds the polar tilt θ and yaw φ (degrees) that
// ViewTilted applies to the projection basis. v0.10.6+. Per-session
// UI state — not persisted to save (same convention as ViewMode and
// InstantSAS). Theta is player-tunable via shift+up / shift+down at
// the orbit screen; Phi is player-tunable via { / } (ADR 0021 G,
// completing the "adjust angles" half of the KSP map-view intent).
type ViewTilt struct {
	Theta float64
	Phi   float64
}

// DefaultViewTilt returns the starting (Theta, Phi) for a freshly
// constructed World. 25° polar tilt, 0° yaw — KSP defaults to ~30°
// but the terminal canvas's 2:4 braille aspect makes foreshortening
// read stronger than a graphical UI, so a touch less keeps inclined
// orbits from looking squashed. Tune in flight (shift+up / shift+down).
func DefaultViewTilt() ViewTilt {
	return ViewTilt{Theta: 25, Phi: 0}
}

// ViewTiltThetaMinDeg / ViewTiltThetaMaxDeg clamp the player's
// shift+up / shift+down nudges. 0° collapses the tilt back to the
// world-axis ViewTop projection (identity rotation); 60° pushes
// foreshortening to where the orbit ellipse starts to read as a
// horizontal cigar. Step is 5° per press.
const (
	ViewTiltThetaMinDeg = 0.0
	ViewTiltThetaMaxDeg = 60.0
	ViewTiltThetaStep   = 5.0
)

// NudgeViewTiltTheta adds delta degrees to ViewTilt.Theta and clamps
// to [ViewTiltThetaMinDeg, ViewTiltThetaMaxDeg]. v0.10.6+. Returns
// the resulting Theta so the caller can stamp it into a status flash.
func (w *World) NudgeViewTiltTheta(deltaDeg float64) float64 {
	w.ViewTilt.Theta += deltaDeg
	if w.ViewTilt.Theta < ViewTiltThetaMinDeg {
		w.ViewTilt.Theta = ViewTiltThetaMinDeg
	}
	if w.ViewTilt.Theta > ViewTiltThetaMaxDeg {
		w.ViewTilt.Theta = ViewTiltThetaMaxDeg
	}
	return w.ViewTilt.Theta
}

// ViewTiltPhiStep is the per-press yaw nudge for the shift+←/→ keys.
// Unlike Theta there is no min/max — yaw is a full turn around the
// orbit, so the nudge wraps at 360° instead of clamping (ADR 0021 G).
const ViewTiltPhiStep = 5.0

// NudgeViewTiltPhi adds delta degrees to ViewTilt.Phi and wraps the
// result into [0°, 360°) — spinning past either end keeps rotating
// rather than pinning, unlike Theta's clamp. Returns the resulting
// Phi so the caller can stamp it into a status flash. ADR 0021 G.
func (w *World) NudgeViewTiltPhi(deltaDeg float64) float64 {
	w.ViewTilt.Phi = math.Mod(w.ViewTilt.Phi+deltaDeg, 360)
	if w.ViewTilt.Phi < 0 {
		w.ViewTilt.Phi += 360
	}
	return w.ViewTilt.Phi
}

// FollowLiftDefaultDeg is how far ViewFollow's camera starts above the orbit
// plane (ADR 0079 amendment 4): enough to open the ring into a curve.
const FollowLiftDefaultDeg = 35

// FollowLiftDeg is how far (degrees) ViewFollow's camera sits above the orbit
// plane: 0 looks straight down at the ground under the vessel, 90 straight
// down on the orbit, below 0 up from under it to -90.
func (w *World) FollowLiftDeg() float64 { return FollowLiftDefaultDeg + w.FollowLift }

// NudgeFollowLift raises (delta > 0) or lowers the follow camera by delta
// degrees, held between -90 and 90 (Jason, 2026-12-14; below the orbit
// 2026-12-15). Returns the new lift.
func (w *World) NudgeFollowLift(deltaDeg float64) float64 {
	lift := math.Max(-90, math.Min(90, w.FollowLiftDeg()+deltaDeg))
	w.FollowLift = lift - FollowLiftDefaultDeg
	return lift
}

// NudgeFollowYaw adds delta degrees to World.FollowYaw, the follow view's own
// turn about its depth axis (ADR 0079), wrapping into [0, 360). Separate from
// ViewTilt.Phi so the two views keep their own angles. Returns the new value.
func (w *World) NudgeFollowYaw(deltaDeg float64) float64 {
	w.FollowYaw = math.Mod(w.FollowYaw+deltaDeg, 360)
	if w.FollowYaw < 0 {
		w.FollowYaw += 360
	}
	return w.FollowYaw
}

// What a save remembers about the camera (#1135): the view and the zooms.
// Turn, tilt and pan are not saved.

// ZoomSlot names one remembered zoom (ADR 0042): the map's is (system, focus),
// Proximity View's and the chase view's are (system, target).
type ZoomSlot struct {
	SystemIdx int
	Focus     Focus  // the map
	Target    Target // Proximity View, or the vessel the chase view follows
	Proximity bool
	Chase     bool
}

// ZoomEntry is the multiplier over the fit the player last set at a slot.
type ZoomEntry struct {
	Slot ZoomSlot
	Zoom float64
}

// Zoom returns the multiplier last set at slot.
func (w *World) Zoom(slot ZoomSlot) (float64, bool) {
	for _, e := range w.Zooms {
		if e.Slot == slot {
			return e.Zoom, true
		}
	}
	return 0, false
}

// SetZoom remembers z at slot.
func (w *World) SetZoom(slot ZoomSlot, z float64) {
	for i, e := range w.Zooms {
		if e.Slot == slot {
			w.Zooms[i].Zoom = z
			return
		}
	}
	w.Zooms = append(w.Zooms, ZoomEntry{slot, z})
}

// MapView is the map projection the player is on, or the one under the scene.
func (w *World) MapView() ViewMode { return w.baseProjection(w.ViewMode) }

// RestoreView opens a loaded world in the view it was saved in (view and
// mapView are ViewMode.String names). Every scene key leads back to mapView,
// and a view that cannot open falls back to it.
func (w *World) RestoreView(view, mapView string) {
	w.ViewSaved = true
	under := w.baseProjection(viewNamed(mapView))
	w.ViewMode, w.PrevViewMode, w.ProxReturnView, w.ChaseReturnView = under, under, under, under
	if w.Focus.Kind == FocusGhost { // the save does not say whose
		w.Focus = w.ownCraftFocus()
	}
	c := w.ActiveCraft()
	if c != nil {
		// Seeded so the first tick does not take a vessel on its pad for one
		// that has just arrived there and pull the camera into the launch view.
		w.lastActiveCraft, w.wasActiveLanded = c, c.Landed
	}
	switch v := viewNamed(view); v {
	case ViewLaunch:
		if c != nil {
			w.routeToLaunchView()
		}
	case ViewProximity:
		if w.ProximityAvailable() {
			w.ViewMode = v
		}
	case ViewChase:
		if c != nil && w.CraftVisibleHere() {
			w.ViewMode = v
		}
	default:
		w.ViewMode = v
	}
}

// viewNamed is String's inverse; an unknown name is Follow.
func viewNamed(name string) ViewMode {
	for _, m := range AllViewModes {
		if m.String() == name {
			return m
		}
	}
	return ViewFollow
}
