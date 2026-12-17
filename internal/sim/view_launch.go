// Package sim — v0.11.0+ ViewLaunch state machine.
//
// ViewLaunch is the chase-cam launch scene routed into automatically
// when an active vessel transitions Landed false→true (Launchpad
// spawn today; future Touchdown semantics will extend the trigger).
// Leaving the chase cam is the toggling `V` jump key (ToggleLaunchView,
// issue #348 §4) — ADR 0021 D retired the apoapsis-floor auto-release,
// the one camera change driven by ambient sim state, and #348 §4 later
// took ViewLaunch out of the `v` projection cycle entirely, so `V` is
// now the primary way out (CycleViewMode still works as a fallback
// escape hatch — see its own doc comment). (The ORBIT READY callout and
// the ViewTilted LaunchAnchor keep their own Orbit Floor gate,
// OrbitFloorForCraft, ADR 0051 decision 10; only the view restore
// went.) A switch onto another vessel while in the close view keeps it
// (#1018): `]` / `[` hand the session to the new vessel, flying or landed.
//
// This file owns the per-tick handler called from World.Tick and the
// session-open/close helpers. Render-side (the chase-cam scene
// itself) lives in internal/tui/screens/launch.go.
//
// Plan reference: designdocs/terminal-space-program/v0.11-plan.md → Slice v0.11.0.
// Architectural rationale: designdocs/terminal-space-program/adr/0002-launch-view-as-distinct-viewmode.md
// (auto-release clause superseded by adr/0021-player-owned-camera-local-to-body-arcs.md, decision D).
package sim

import (
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// tickLaunchView runs the per-tick route/release state machine for
// ViewLaunch. Called from World.Tick after integration so the
// authoritative post-tick Landed state is visible.
//
// Detects the Landed-false→true transition on the active craft and
// routes into ViewLaunch by opening a session; dispatches the
// active-switch handler on pointer changes; samples the breadcrumb
// trail while a session is open. There is no ambient release — ADR
// 0021 D retired the apoapsis-floor auto-release, so the session ends
// only on the `V` toggle (ToggleLaunchView), a manual `v` cycle
// (CycleViewMode, issue #348 §4's fallback escape hatch). A switch
// of active vessel does not end it (#1018).
func (w *World) tickLaunchView() {
	active := w.ActiveCraft()

	// 1. Switch detection. Pointer diff catches real active-vessel
	// changes; the lastActiveCraft != nil guard suppresses the
	// first-tick-after-init / first-tick-after-save-load case where
	// the shadow is unseeded — we don't want a phantom "switch" to
	// fire the handler on the bootstrap tick.
	if w.lastActiveCraft != nil && active != w.lastActiveCraft {
		w.handleActiveCraftSwitch(active)
		// Update wasActiveLanded eagerly so the post-switch Landed-
		// transition check (step 2) reads the new active's state, not
		// the prior active's.
		w.wasActiveLanded = active != nil && active.Landed
	}

	// 2. Landed-transition route. Uses the wasActiveLanded shadow so a
	// player who manually cycled out of ViewLaunch (cleared the
	// session) and remains on a Landed vessel does NOT trigger a
	// spurious re-route — wasActiveLanded stays true across the
	// cycle.
	//
	// v0.11.4+ (ADR 0004): gates on OnPad so a post-flight soft-
	// landing (which sets Landed=true but leaves OnPad=false since
	// OnPad was cleared on the original liftoff) does NOT auto-route
	// the player into ViewLaunch mid-touchdown. The Launchpad-spawn
	// path still triggers the route as before (spawn sets both
	// Landed and OnPad).
	if active != nil && active.Landed && active.OnPad && !w.wasActiveLanded {
		w.routeToLaunchView()
	}

	// 3. (Retired) Auto-release. Pre-ADR-0021 a session ended here when
	// the ascent went nearly orbital (apoapsis clear of the atmosphere
	// AND within a circularisation-Δv cap). ADR 0021 D retired it: the
	// chase cam stays until the player cycles `v` — no ambient sim
	// state moves the camera.

	// 4. Trail sampling — gated on LaunchSessionActive (no breadcrumbs
	// outside a real session).
	if w.LaunchSessionActive {
		w.maybeSampleLaunchTrail()
		w.updateLaunchMaxQ()
	}

	// 5. Shadow update for next tick.
	w.wasActiveLanded = active != nil && active.Landed
	w.lastActiveCraft = active
}

// handleActiveCraftSwitch dispatches the four-case switch handler.
// Called from tickLaunchView when the active-craft pointer changes
// (the lastActiveCraft != nil guard is the caller's job — this
// handler assumes a real switch).
//
// Quadrants (Locked decisions, designdocs/terminal-space-program/v0.11-plan.md):
//   - in-session × new Landed   → hand-off (keep session, re-stamp T0)
//   - in-session × new !Landed  → hand-off too (#1018; was end + restore)
//   - in-session × no vessel    → end (the last flight ended, #1042)
//   - !in-session × new Landed  → fresh inline session
//   - !in-session × new !Landed → no-op
//
// Slice 1 progressively implements quadrants as their tests land.
func (w *World) handleActiveCraftSwitch(newActive *spacecraft.Spacecraft) {
	// #1001: a vessel left in V resumes V, as a fresh session framed on it.
	if newActive != nil && newActive.LeftInLaunchView {
		newActive.LeftInLaunchView = false
		w.routeToLaunchView()
		return
	}
	inSession := w.LaunchSessionActive
	newLanded := newActive != nil && newActive.Landed
	// v0.11.4+ (ADR 0004): "fresh inline session" only opens on a pad
	// spawn (OnPad && Landed). A switch to a soft-landed vessel
	// (Landed && !OnPad) is the "post-flight wreckage / parked"
	// case — don't rip the player into a launch chase-cam for a
	// vessel that already flew.
	newOnPad := newActive != nil && newActive.OnPad

	switch {
	case inSession && newActive == nil:
		w.releaseLaunchSession() // the last flight ended: no vessel to follow (#1042)
	case inSession:
		// Hand-off (landed or flying target, #1018): keep session + view,
		// re-stamp T0 to the switch moment so T+ ticks from the player's
		// perspective of the new vessel.
		w.LaunchT0 = w.Clock.SimTime
		w.LaunchMaxQ = 0
		w.LaunchMaxQAltM = 0
		w.LaunchTrail = w.LaunchTrail[:0]
		w.LaunchZoom = 0
	case !inSession && newLanded && newOnPad:
		// Fresh inline session: player switched onto a fresh
		// launchpad-spawned vessel while not in a session. The
		// route handler can't pick this up on the same tick because
		// step 1's eager shadow update (post-switch) sets
		// wasActiveLanded=true, suppressing the Landed-transition
		// predicate. So the switch handler opens the session
		// directly — semantically identical to a route. This is
		// the quadrant the pre-grill design missed.
		//
		// v0.11.4+: OnPad-gated — switching to a soft-landed vessel
		// doesn't open a launch session (the vessel already flew;
		// there's nothing to launch).
		w.routeToLaunchView()
	}
	// Quadrant 4 (!inSession && !newLanded) is a no-op — the player
	// is moving between flying vessels with no launch state on either.
}

// LaunchReleaseEvent records a ViewLaunch session ending so the App's
// status flash can surface a `"launch view off, back on the <prev view> view"`
// toast. Same shape as LastDockEvent — App reads and clears.
type LaunchReleaseEvent struct {
	PrevView string
}

// releaseLaunchSession ends the current session: stamps the toast
// event with the restored ViewMode's label, restores ViewMode to
// PrevViewMode, clears the sentinel, and zeroes all session-scoped
// state so the next route handler entry sees a clean slate. Invoked
// from the active-switch handler when no vessel is left (ADR 0021 D retired
// the per-tick apoapsis-floor auto-release that used to call this).
func (w *World) releaseLaunchSession() {
	w.LastLaunchReleaseEvent = &LaunchReleaseEvent{PrevView: w.PrevViewMode.Label()}
	w.ViewMode = w.PrevViewMode
	w.LaunchSessionActive = false
	w.LaunchT0 = time.Time{}
	w.LaunchMaxQ = 0
	w.LaunchMaxQAltM = 0
	w.LaunchTrail = w.LaunchTrail[:0]
	w.LaunchZoom = 0
}

// ToggleLaunchView is the launch/surface jump key's whole behaviour
// (issue #348 §4): press to enter a fresh chase-cam session framed for
// the moment, press again to return to the map exactly as it was left.
// Mirrors ToggleProximityView's shape (proximity.go): entered reports
// which half fired; refusal is non-empty only when entry was refused —
// leaving never refuses, you can always get back to the map.
//
// Entry opens a session exactly like the auto-route-on-liftoff path
// (routeToLaunchView) — same altitude-derived scale, same fresh
// T0/trail/MaxQ — so a manual jump and an auto-route land on an
// identical session once you're in the view. Leaving reuses
// releaseLaunchSession, whose LastLaunchReleaseEvent already surfaces
// the "launch view off, back on the X view" toast on the next Tick (the same
// plumbing the switch-triggered release already uses), so this toggle
// only has to speak for entry and refusal.
func (w *World) ToggleLaunchView() (entered bool, refusal string) {
	if w.ViewMode == ViewLaunch {
		w.releaseLaunchSession()
		return false, ""
	}
	if w.ActiveCraft() == nil {
		// Pre-#348 the one-way `V` jump allowed this (sub-scope 5): no
		// active vessel wasn't a precondition, and the render path drew an
		// explanatory empty-canvas message instead. The toggle refuses at
		// the door instead — the same "a refused action tells you nothing"
		// discipline ToggleProximityView already follows for its own
		// target-gate. The empty-slate render path still exists and still
		// matters: end-flight can empty the slate out from under an
		// ALREADY-open session, and that case still has to render
		// something (renderNoActiveVesselMessage, launch.go).
		return false, "no vessel to fly"
	}
	w.routeToLaunchView()
	return true, ""
}

// updateLaunchMaxQ ratchets World.LaunchMaxQ with the active craft's
// instantaneous dynamic pressure each session-active tick. Q is
// 0.5·ρ·|v_rel|² using the same v_rel = v − ω × r the drag integrator
// uses (so a launchpad-co-rotating craft reads Q = 0, not a phantom
// inertial-speed reading). Returns 0 outside the atmosphere or when
// the body has no atmosphere.
func (w *World) updateLaunchMaxQ() {
	c := w.ActiveCraft()
	if c == nil || c.Primary.Atmosphere == nil {
		return
	}
	alt := c.Altitude()
	atm := c.Primary.Atmosphere
	if alt < 0 || alt > atm.CutoffAltitude {
		return
	}
	rho := atm.SurfaceDensity * math.Exp(-alt/atm.ScaleHeight)
	vRel := c.State.V.Sub(physics.AtmosphereOmega(c.Primary).Cross(c.State.R))
	vMag := vRel.Norm()
	q := 0.5 * rho * vMag * vMag
	if q > w.LaunchMaxQ {
		w.LaunchMaxQ = q
		w.LaunchMaxQAltM = alt
	}
}

// LaunchClosestMPerDot is the launch view's closest zoom, in metres a dot
// (#1162). The pad opens at 1.0.
const LaunchClosestMPerDot = 0.2

// NudgeLaunchZoom adjusts the player-pinned chase-cam scale in
// response to a `+/-` press. dir > 0 zooms in (×0.8), dir < 0 zooms
// out (×1.25), dir == 0 is a no-op. The first press from auto
// (LaunchZoom == 0) pins LaunchZoom to currentAutoScale BEFORE
// applying the multiplicative step — caller supplies the auto-scale
// because canvas-row knowledge lives in the screen layer, not the
// sim. Floor: LaunchClosestMPerDot. No-op when there's no active craft.
// v0.11.0+ Slice 1.
func (w *World) NudgeLaunchZoom(dir int, currentAutoScale float64) {
	if w.ActiveCraft() == nil || dir == 0 {
		return
	}
	if w.LaunchZoom <= 0 {
		if currentAutoScale > 0 {
			w.LaunchZoom = currentAutoScale
		} else {
			w.LaunchZoom = 1.0
		}
	}
	if dir > 0 {
		w.LaunchZoom *= 0.8
	} else {
		w.LaunchZoom *= 1.25
	}
	if w.LaunchZoom < LaunchClosestMPerDot {
		w.LaunchZoom = LaunchClosestMPerDot
	}
}

// routeToLaunchView opens a fresh ViewLaunch session. Stashes the
// current ViewMode in PrevViewMode so the switch-end release can
// later restore it, sets the sentinel, switches ViewMode, and seeds
// the rest of the session-scoped state: stamps LaunchT0 to current
// sim-time (HUD T+ anchor), zeroes LaunchMaxQ, clears the breadcrumb
// trail, resets LaunchZoom to auto. Idempotent guard lives in the
// caller (tickLaunchView checks !LaunchSessionActive).
//
// PrevViewMode is captured through baseProjection, so it always holds a
// MAP PROJECTION — never ViewLaunch, never ViewProximity. Two reasons,
// one old and one learned the hard way:
//
//   - Save-load (the original `ViewMode != ViewLaunch` guard): persisted
//     saves carry ViewMode but not LaunchSessionActive, so a save taken
//     mid-session reloads with ViewMode=ViewLaunch and
//     LaunchSessionActive=false. The first post-load tick re-fires this
//     handler on the already-Landed vessel; capturing ViewLaunch would
//     make the switch-end release "restore" to ViewLaunch, a no-op.
//
//   - The stacked jump keys (issue #348 §4). ViewProximity records its own
//     return address in ProxReturnView, which may legitimately be
//     ViewLaunch — the two toggles are documented to stack. If entering
//     Launch FROM Proximity also captured ViewProximity here, the two
//     return addresses would point at each other and neither `V` nor `o`
//     could reach the map again: V/o would ping-pong Launch↔Proximity
//     forever, with the launch session released and T+ frozen at 0.
//     baseProjection unwinds the stack to the projection underneath, so a
//     jump out of Proximity into Launch still returns to the map the
//     player actually came from.
func (w *World) routeToLaunchView() {
	if w.ViewMode != ViewLaunch {
		w.PrevViewMode = w.baseProjection(w.ViewMode)
	}
	w.LaunchSessionActive = true
	w.ViewMode = ViewLaunch
	w.LaunchT0 = w.Clock.SimTime
	w.LaunchMaxQ = 0
	w.LaunchMaxQAltM = 0
	w.LaunchTrail = w.LaunchTrail[:0]
	w.LaunchZoom = 0
}

// MissionElapsed is the active vessel's time since its liftoff (T+), which a
// dropped stage inherits from the vessel it left. ok=false for a vessel that
// never lifted off (spawned in orbit, or still on the pad).
func (w *World) MissionElapsed() (time.Duration, bool) {
	c := w.ActiveCraft()
	if c == nil || c.LiftoffSimTime.IsZero() {
		return 0, false
	}
	return w.Clock.SimTime.Sub(c.LiftoffSimTime), true
}
