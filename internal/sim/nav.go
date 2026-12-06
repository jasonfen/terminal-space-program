package sim

import (
	"fmt"
	"strings"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// NavMode selects the reference frame the SAS axis hotkeys
// (prograde / retrograde / normal±, radial±) interpret against.
// KSP-style: the player cycles a single mode and the same six axis
// keys reinterpret accordingly.
//
//	NavOrbit   — prograde ≡ +v̂ in the active craft's primary-relative
//	             frame (the v0.7.3+ default).
//	NavSurface — prograde ≡ +(v − ω×r), velocity relative to the
//	             rotating atmosphere; useful for ascent. Only prograde
//	             / retrograde rebind in this mode (KSP shows orbital
//	             normal/radial on the surface navball too).
//	NavTarget  — prograde ≡ unit(v_active − v_target), retrograde its
//	             flip; radial± rebinds to BurnTarget / BurnAntiTarget
//	             (toward / away from target). Only valid when
//	             World.Target.Kind == TargetCraft. v0.9.3+.
//	NavPort    — the TARGET's docking-port frame (ADR 0053 decision 7):
//	             q/e push in/out along the port's axis, w/s up/down and
//	             a/d left/right across its face. Offered by `;` only when
//	             the target has a port; the self-switch never enters it.
//	             Appended last: the numbers are persisted (`nav_mode`).
//	NavSite    — the landing frame (ADR 0067 decision 5): offered by `;`
//	             when a surface target is aimed and the vessel is off the
//	             ground; q engages the Site+ landing autopilot. The ball
//	             is the local-horizon sphere, as in NavSurface.
type NavMode int

const (
	NavOrbit NavMode = iota
	NavSurface
	NavTarget
	NavPort
	NavSite
)

// String returns a short HUD label. #478 A2 (one spelling of a frame
// everywhere): this used to spell out SURFACE/TARGET in full while
// GUIDANCE's hold: row tagged the same frames SURF/TGT, so a single
// glance could read the same frame two different ways on one row. Now
// both read the abbreviated form navModeLabel already used.
func (n NavMode) String() string { return n.Tag() }

// Tag is the one frame word the GUIDANCE box, the navball button and the
// Flight Recording's hold column all print.
func (n NavMode) Tag() string {
	switch n {
	case NavSurface:
		return "SURF"
	case NavTarget:
		return "TGT"
	case NavPort:
		return "PORT"
	case NavSite:
		return "SITE"
	}
	return "ORBIT"
}

// SiteRCSMode is the SITE-frame RCS translation a letter fires (ADR 0067
// decision 9): q / e along the track, w / s up / down, a / d left / right.
func SiteRCSMode(intent AttitudeIntent) spacecraft.BurnMode {
	switch intent {
	case IntentRadialOut:
		return spacecraft.BurnSiteFwd
	case IntentRadialIn:
		return spacecraft.BurnSiteBack
	case IntentPrograde:
		return spacecraft.BurnSiteUp
	case IntentRetrograde:
		return spacecraft.BurnSiteDown
	case IntentNormalPlus:
		return spacecraft.BurnSiteLeft
	}
	return spacecraft.BurnSiteRight
}

// ResolveKeyIntent is ResolveAttitudeIntent for a keypress: with RCS armed in
// a SITE frame the six letters pulse along the site axes instead of selecting
// holds (the one RCS-armed exception to "hold keys are never shortcuts").
func (w *World) ResolveKeyIntent(intent AttitudeIntent) spacecraft.BurnMode {
	if w.NavMode == NavSite && w.SiteFrameOffered() && w.RCSActive() {
		return SiteRCSMode(intent)
	}
	return w.ResolveAttitudeIntent(intent)
}

// AttitudeIntent is the input intent — which SAS axis the player
// pressed — independent of NavMode. The TUI maps w/s/a/d/q/e to the
// six intents; ResolveAttitudeIntent translates intent + NavMode to
// the concrete BurnMode the integrator + SAS hold consume. v0.9.3+.
type AttitudeIntent int

const (
	IntentPrograde AttitudeIntent = iota
	IntentRetrograde
	IntentNormalPlus
	IntentNormalMinus
	IntentRadialOut
	IntentRadialIn
)

// ResolveAttitudeIntent maps (intent, NavMode) → BurnMode. NavTarget
// silently falls back to NavOrbit when no craft target is bound — a
// stale NavTarget should never produce a zero-direction SAS hold.
// NavSurface only redefines prograde / retrograde (KSP behavior); the
// other axes stay orbit-relative.
func (w *World) ResolveAttitudeIntent(intent AttitudeIntent) spacecraft.BurnMode {
	nav := w.NavMode
	if nav == NavTarget && !w.HasRelativeTarget() {
		nav = NavOrbit
	}
	if nav == NavPort && !w.TargetHasPort() {
		nav = NavOrbit
	}
	if nav == NavSite && !w.SiteFrameOffered() {
		nav = NavOrbit
	}
	switch nav {
	case NavSite:
		// ADR 0067 decision 5: q is the landing autopilot's hold; the other
		// keys read as the surface frame the ball shows.
		switch intent {
		case IntentRadialOut:
			return spacecraft.BurnSite
		case IntentRadialIn:
			return spacecraft.BurnSiteOut // P10: e backs out, straight up
		case IntentPrograde:
			return spacecraft.BurnSurfacePrograde
		case IntentRetrograde:
			return spacecraft.BurnSurfaceRetrograde
		}
	case NavPort:
		// ADR 0053 decision 7: the six keys become the six port
		// directions. q pushes IN toward their port (your nose on this
		// is the docking attitude), e out, w/s up/down, a/d left/right.
		switch intent {
		case IntentRadialOut:
			return spacecraft.BurnPortIn
		case IntentRadialIn:
			return spacecraft.BurnPortOut
		case IntentPrograde:
			return spacecraft.BurnPortUp
		case IntentRetrograde:
			return spacecraft.BurnPortDown
		case IntentNormalPlus:
			return spacecraft.BurnPortLeft
		case IntentNormalMinus:
			return spacecraft.BurnPortRight
		}
	case NavTarget:
		switch intent {
		case IntentPrograde:
			return spacecraft.BurnTargetPrograde
		case IntentRetrograde:
			return spacecraft.BurnTargetRetrograde
		case IntentRadialOut:
			return spacecraft.BurnTarget
		case IntentRadialIn:
			return spacecraft.BurnAntiTarget
		}
	case NavSurface:
		switch intent {
		case IntentPrograde:
			return spacecraft.BurnSurfacePrograde
		case IntentRetrograde:
			return spacecraft.BurnSurfaceRetrograde
		}
	}
	switch intent {
	case IntentRetrograde:
		return spacecraft.BurnRetrograde
	case IntentNormalPlus:
		return spacecraft.BurnNormalPlus
	case IntentNormalMinus:
		return spacecraft.BurnNormalMinus
	case IntentRadialOut:
		return spacecraft.BurnRadialOut
	case IntentRadialIn:
		return spacecraft.BurnRadialIn
	}
	return spacecraft.BurnPrograde
}

// CycleNavMode advances World.NavMode through Surface → Orbit → Target
// → Port → Surface (Jason, 2026-10-08 for the first three; ADR 0053
// decision 7 appends Port). NavTarget is skipped when no craft target is
// bound, and NavPort unless the target has a docking port, so the player
// never lands on a mode that silently degrades back to orbit. The order
// lives in navModeNext rather than in the enum, because the enum's
// numbers are persisted (save `nav_mode`). Returns the new mode for the
// caller's HUD flash.
func (w *World) CycleNavMode() NavMode {
	// Not comms-gated (ADR 0027): NavMode is the navball reference frame —
	// a display / SAS-reference toggle (like the camera), not a new command
	// to the vessel. The gated attitude command is SetAttitudeMode.
	hasCraftTarget := w.HasRelativeTarget()
	hasPort := w.TargetHasPort()
	hasSite := w.SiteFrameOffered()
	// Walk the candidates without writing NavMode: a skipped mode must
	// have no side effects (setNavMode zeroes trims on PORT entry/exit), so
	// only the mode the cycle lands on goes through setNavMode (#689).
	next := w.NavMode
	for i := 0; i < 5; i++ {
		next = navModeNext(next)
		if next == NavTarget && !hasCraftTarget {
			continue
		}
		if next == NavPort && !hasPort {
			continue
		}
		if next == NavSite && !hasSite {
			continue
		}
		break
	}
	w.setNavMode(next)
	return w.NavMode
}

// navModeNext is the `;` cycle order: Surface → Orbit → Target → Port →
// Surface.
func navModeNext(m NavMode) NavMode {
	switch m {
	case NavSurface:
		return NavOrbit
	case NavOrbit:
		return NavTarget
	case NavTarget:
		return NavPort
	case NavPort:
		return NavSite
	default:
		return NavSurface
	}
}

// SiteFrameOffered: SITE is offered when a surface target is aimed on the
// active vessel's primary and the vessel is off the ground (ADR 0067
// decision 5), the way PORT is offered when the target has a port.
func (w *World) SiteFrameOffered() bool {
	c := w.ActiveCraft()
	if c == nil || c.Landed || c.Crashed {
		return false
	}
	_, _, ok := w.surfaceTargetLatLon(c)
	return ok
}

// reconcileNavMode forces NavTarget back to NavOrbit when the player
// drops or swaps off a craft target, and NavPort back to NavOrbit when
// the target changes to one without a port or loses its port. Called from
// every Target mutator (and once a tick, for a target that sheds its
// port) so NavMode stays self-consistent with what the HUD displays.
// v0.9.3+; Port ADR 0053.
func (w *World) reconcileNavMode() {
	w.syncPortAim() // every w.Target change ends here: the aim mark follows it (ADR 0074 decision 5)
	if w.NavMode == NavTarget && !w.HasRelativeTarget() {
		w.setNavMode(NavOrbit)
	}
	if w.NavMode == NavPort && !w.TargetHasPort() {
		w.setNavMode(NavOrbit)
		w.resetDanglingPortHold()
	}
	if w.NavMode == NavSite && !w.SiteFrameOffered() {
		w.setNavMode(NavOrbit) // the autopilot, if engaged, keeps flying its own target
	}
}

// navTrimSlot is the index into Spacecraft.NavTrimStash: SURF and ORBIT
// share slot 0, because the auto SURF<->ORBIT flip must keep the launch
// heading.
func navTrimSlot(m NavMode) int {
	switch m {
	case NavTarget:
		return 1
	case NavPort:
		return 2
	case NavSite:
		return 3
	}
	return 0
}

// setNavMode is the one writer of NavMode that moves between PORT and the
// other frames, and keeps one trim pair live (ADR 0055 decision 4): stepping
// onto PORT zeroes the active vessel's surface pair (a surface lean would go
// on tilting the hold invisibly under a (port) row), and leaving PORT zeroes
// the port pair. The port pair is session-only, so nothing else holds it.
// A landed vessel keeps its surface pair: its nose doesn't steer, and on
// the pad that pair is the launch heading G set, which one ; cycle past
// PORT would otherwise erase.
func (w *World) setNavMode(next NavMode) {
	prev := w.NavMode
	w.NavMode = next
	if prev == next {
		return
	}
	c := w.ActiveCraft()
	if c == nil {
		return
	}
	// Each nav mode keeps its own pitch trim + heading (SURF and ORBIT share
	// one pair): stash the live pair under the leaving slot, load the
	// entering slot's (zero the first time). A landed vessel entering PORT
	// keeps the pair live, its nose doesn't steer (ADR 0055 d4).
	if ps, ns := navTrimSlot(prev), navTrimSlot(next); ps != ns {
		c.NavTrimStash[ps] = [2]float64{c.PitchTrim, c.HeadingTrim}
		if next != NavPort || !c.Landed {
			c.PitchTrim, c.HeadingTrim = c.NavTrimStash[ns][0], c.NavTrimStash[ns][1]
		}
	}
	if next == NavPort {
		c.PortPitchTrim, c.PortYawTrim = 0, 0
	}
	if prev == NavPort {
		c.PortPitchTrim, c.PortYawTrim = 0, 0
	}
}

// resetDanglingPortHold sets a BurnPort* hold to Inertial when PORT drops
// (ADR 0063 §1, superseding ADR 0055's Prograde): a port hold resolves to the zero vector once
// there is no port, so it would go on being named by hold: while pointing
// nowhere. Any other hold is left alone.
func (w *World) resetDanglingPortHold() {
	c := w.ActiveCraft()
	if c == nil {
		return
	}
	switch c.AttitudeMode {
	case spacecraft.BurnPortIn, spacecraft.BurnPortOut, spacecraft.BurnPortUp,
		spacecraft.BurnPortDown, spacecraft.BurnPortLeft, spacecraft.BurnPortRight:
		c.HoldInertial()
	}
}

// AttitudeHoldParts is the held mode's display name and the frame it is
// held in (the frame of the MODE, never the live NavMode; see the tui
// attitudeHoldLabel comment for the rules).
func (w *World) AttitudeHoldParts(mode spacecraft.BurnMode) (string, NavMode) {
	return w.attitudeHoldPartsFor(w.ActiveCraft(), mode)
}

// attitudeHoldPartsFor is AttitudeHoldParts for a named vessel: the Site+
// phase word is that vessel's own, so a background row never reads the
// Active Vessel's autopilot.
func (w *World) attitudeHoldPartsFor(c *spacecraft.Spacecraft, mode spacecraft.BurnMode) (string, NavMode) {
	if w.NavMode == NavTarget && w.HasRelativeTarget() {
		switch mode {
		case spacecraft.BurnPrograde:
			mode = spacecraft.BurnTargetPrograde
		case spacecraft.BurnRetrograde:
			mode = spacecraft.BurnTargetRetrograde
		case spacecraft.BurnRadialOut:
			mode = spacecraft.BurnTarget
		case spacecraft.BurnRadialIn:
			mode = spacecraft.BurnAntiTarget
		}
	}
	frame := NavOrbit
	switch mode {
	case spacecraft.BurnSurfacePrograde, spacecraft.BurnSurfaceRetrograde:
		frame = NavSurface
	case spacecraft.BurnTarget, spacecraft.BurnAntiTarget, spacecraft.BurnTargetPrograde, spacecraft.BurnTargetRetrograde:
		frame = NavTarget
	case spacecraft.BurnPortIn, spacecraft.BurnPortOut, spacecraft.BurnPortUp,
		spacecraft.BurnPortDown, spacecraft.BurnPortLeft, spacecraft.BurnPortRight:
		// ADR 0053 decision 7: the six PORT modes are frame-locked to the
		// target's port, so they tag their OWN frame, never the live
		// NavMode (a hold of Port+ stays "Port+ (PORT)" after ; moves on).
		frame = NavPort
	case spacecraft.BurnSite, spacecraft.BurnSiteOut:
		frame = NavSite // ADR 0067: Site+ / Site- are frame-locked to the site
	case spacecraft.BurnRadialOut, spacecraft.BurnRadialIn:
		// Radial is the same direction in ORBIT and SURF: its tag follows the
		// vessel's navball between those two (Jason 2026-11-11).
		nav := w.NavMode
		if c != nil && c != w.ActiveCraft() {
			nav = NavMode(c.NavFrame)
		}
		if nav == NavSurface {
			frame = NavSurface
		}
	}
	// #478 A2: the bracket tag already names the frame, so a surface-
	// framed mode drops its own redundant "Surface " word ("Surface
	// Retrograde (SURF)" -> "Retrograde (SURF)"). The frame was being
	// named three times on the row otherwise: here, the tag, and (before
	// NavMode.String()'s own A2 fix) the nav: cell beside it.
	if mode == spacecraft.BurnSite {
		return w.siteHoldLabel(c), frame
	}
	return strings.TrimPrefix(mode.String(), "Surface "), frame
}

// siteHoldLabel is the Site+ hold's name with the autopilot's phase (ADR 0067
// decision 5): `Site+ wait`, `Site+ brake`, `Site+ approach`, `Site+ final`, and under ROD
// `Site+ ROD −1.0 m/s`. Armed and still coasting it is `Site+ wait`.
func (w *World) siteHoldLabel(c *spacecraft.Spacecraft) string {
	label := spacecraft.BurnSite.String()
	if c == nil || c.Landing == nil || !c.Landing.Engaged {
		return label
	}
	ap := c.Landing
	switch {
	case ap.ROD:
		sign := "\u2212"
		rate := -ap.RODRateMps
		if ap.RODRateMps > 0 {
			sign, rate = "+", ap.RODRateMps
		}
		return fmt.Sprintf("%s ROD %s%.1f m/s", label, sign, rate)
	}
	if ap.Nose {
		return label + " " + ap.Phase.Word()
	}
	if ap.Phase == spacecraft.PhaseCoast && c.WorksChute() {
		return label + " auto chute" // ADR 0069 decision 8: between wait and brake
	}
	return label + " auto " + ap.Phase.Word()
}
