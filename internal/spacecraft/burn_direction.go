package spacecraft

import (
	"math"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
)

// BurnDirection returns the unit thrust direction for the active
// craft given a burn mode, taking into account:
//
//   - Surface-relative modes (BurnSurfacePrograde / Retrograde)
//     which need the craft's primary spin axis (ω) to compute the
//     surface-relative velocity v - ω × r. Pre-launch (zero
//     surface velocity) returns the zero vector; the caller
//     interprets that as "no defined direction" — the burn is a
//     no-op until the craft is moving relative to the ground.
//   - PitchTrim (v0.9.2+) — a player-set ± rotation about the
//     local-north axis applied to the mode's natural direction, for
//     ascent gravity-turn manual flight.
//   - HeadingTrim (v0.42+): the player-commanded absolute launch
//     bearing, applied AFTER pitch (v0.42.1: corrected from the
//     original heading-first order, item4-B review finding 1) as a
//     re-aim of the pitched direction's horizontal component onto the
//     commanded bearing, preserving the elevation pitch produced.
//
// Live-craft call sites (RCS pulse, manual burn, ActiveBurn fire)
// use this method instead of the bare DirectionUnit so surface
// modes + trim feed through. Predictor / speculative call sites
// without a *Spacecraft in scope keep using DirectionUnit; surface
// modes there return zero (degraded — predictor doesn't simulate
// future v_surface).
//
// v0.9.2+. v0.9.3+: target-relative modes added; this wrapper passes
// zero target state, so the four target modes degrade to no-op here —
// callers with a target use BurnDirectionWithTarget.
func (s *Spacecraft) BurnDirection(mode BurnMode) orbital.Vec3 {
	return s.BurnDirectionWithTarget(mode, orbital.Vec3{}, orbital.Vec3{})
}

// BurnDirectionWithTarget is BurnDirection with a target snapshot in
// the same frame as Spacecraft.State (primary-relative when both
// share a primary, fully inertial otherwise — caller resolves the
// frame via World.targetStateRelativeToActivePrimary).
//
// The four target-relative modes (BurnTargetPrograde / Retrograde /
// BurnTarget / AntiTarget) consume (rT, vT); other modes ignore it
// and behave identically to BurnDirection.
//
// v0.9.3+.
func (s *Spacecraft) BurnDirectionWithTarget(mode BurnMode, rT, vT orbital.Vec3) orbital.Vec3 {
	return s.BurnDirectionWithTargetAtt(mode, rT, vT, orbital.Vec3{})
}

// BurnDirectionWithTargetAtt is BurnDirectionWithTarget with the target's
// attitude (its nose direction) for the six PORT-frame modes (ADR 0053
// decision 7). aT is ignored by every other mode.
func (s *Spacecraft) BurnDirectionWithTargetAtt(mode BurnMode, rT, vT, aT orbital.Vec3) orbital.Vec3 {
	return s.burnDirectionAtt(mode, rT, vT, aT, true)
}

// burnDirectionAtt is BurnDirectionWithTargetAtt with the pitch / heading
// trims optional: a planted burn passes false (#1037).
func (s *Spacecraft) burnDirectionAtt(mode BurnMode, rT, vT, aT orbital.Vec3, trims bool) orbital.Vec3 {
	dir := s.BurnDirectionUntrimmedWithTargetAtt(mode, rT, vT, aT)
	if dir.Norm() == 0 || mode == BurnInertial || mode.IsSitePulse() || (mode == BurnSite && s.Landing.Owns()) {
		return dir // Inertial: the nose itself, a trim would turn it every tick; Site+ auto: the autopilot's (the q hold takes trims, P33)
	}
	if trims {
		dir = s.applyTrims(dir)
	}
	return s.PortLean(dir, rT, vT, aT)
}

// PortLean tips dir across the port face by the port trim pair (ADR 0055
// decision 4): toward the face's up by PortPitchTrim, then toward its right
// by PortYawTrim, in PortFaceBasis(aT) of the frame portDirection reads for
// the PORT pulses. A vector lean, so a combined up+left lean reads right on
// both axes. No-op when both trims are zero or there is no port axis.
func (s *Spacecraft) PortLean(dir, rT, vT, aT orbital.Vec3) orbital.Vec3 {
	return PortLean(dir, rT, vT, aT, s.PortPitchTrim, s.PortYawTrim)
}

// PortLean is the free-function form (the InstantSAS closure captures the
// pair and the target snapshot).
func PortLean(dir, rT, vT, aT orbital.Vec3, pitchRad, yawRad float64) orbital.Vec3 {
	if (pitchRad == 0 && yawRad == 0) || dir.Norm() == 0 || aT.Norm() == 0 {
		return dir
	}
	frame, ok := orbital.LVLHBasis(rT, vT)
	if !ok {
		return dir
	}
	up, right, ok := orbital.PortFaceBasis(aT.Unit(), frame)
	if !ok {
		return dir
	}
	d := dir.Unit()
	if pitchRad != 0 {
		d = leanToward(d, up, pitchRad)
	}
	if yawRad != 0 {
		d = leanToward(d, right, yawRad)
	}
	return d
}

// leanToward rotates unit d toward unit t by ang (negative: away), in the
// plane they span. No-op when t is parallel to d (no plane).
func leanToward(d, t orbital.Vec3, ang float64) orbital.Vec3 {
	perp := t.Sub(d.Scale(t.Dot(d)))
	n := perp.Norm()
	if n < 1e-12 {
		return d
	}
	return d.Scale(math.Cos(ang)).Add(perp.Scale(math.Sin(ang) / n)).Unit()
}

// BurnDirectionUntrimmedWithTargetAtt is BurnDirectionWithTargetAtt before
// the player's PitchTrim / HeadingTrim are folded in: the pure hold direction
// ("where prograde IS"). The navball's hold glyphs mark these (G8 Q6, #507,
// KSP style) while the nose carries the trim, so the gap between the nose
// and a glyph reads the trim against the pitch rungs. Zero vector when the
// mode has no defined direction (e.g. surface-prograde on the pad). Takes the
// target's attitude for the PORT-frame modes.
func (s *Spacecraft) BurnDirectionUntrimmedWithTargetAtt(mode BurnMode, rT, vT, aT orbital.Vec3) orbital.Vec3 {
	// Body's tilted spin axis — shared with the launchpad spawn
	// frame, the landed integrator, and physics.AtmosphereOmega
	// (v0.11.2+ unification, ADR 0003). One ω across the codebase.
	omegaR := render.BodySpinOmegaWorld(s.Primary)
	omega := orbital.Vec3{X: omegaR.X, Y: omegaR.Y, Z: omegaR.Z}

	var dir orbital.Vec3
	switch mode {
	case BurnInertial:
		dir = s.InertialHold()
	case BurnSite:
		dir = s.SiteHold()
	case BurnSurfacePrograde, BurnSurfaceRetrograde:
		vSurf := s.State.V.Sub(omega.Cross(s.State.R))
		n := vSurf.Norm()
		if n == 0 {
			return orbital.Vec3{}
		}
		dir = vSurf.Scale(1 / n)
		if mode == BurnSurfaceRetrograde {
			dir = dir.Scale(-1)
		}
	case BurnTargetPrograde, BurnTargetRetrograde, BurnTarget, BurnAntiTarget,
		BurnPortIn, BurnPortOut, BurnPortUp, BurnPortDown, BurnPortLeft, BurnPortRight,
		BurnSiteFwd, BurnSiteBack, BurnSiteUp, BurnSiteDown, BurnSiteLeft, BurnSiteRight:
		dir = DirectionUnitTargetAtt(mode, s.State.R, s.State.V, rT, vT, aT)
	default:
		dir = DirectionUnit(mode, s.State.R, s.State.V)
	}
	return dir
}

// applyTrims folds the player's HeadingTrim and PitchTrim into dir (see
// ApplyTrims).
func (s *Spacecraft) applyTrims(dir orbital.Vec3) orbital.Vec3 {
	axisR := render.BodyRotationAxisWorld(s.Primary)
	spinAxis := orbital.Vec3{X: axisR.X, Y: axisR.Y, Z: axisR.Z}
	return ApplyTrims(dir, s.State.R, spinAxis, s.PitchTrim, s.HeadingTrim)
}

// SeedHeadingTrim gives an airborne vessel with no heading set (a zero
// HeadingTrim steers nothing) a heading where its nose already points, so
// the first ↑/↓ turns 5° from the track instead of steering the thrust to
// due east, which flying west is nearly backwards. A nose leaned back from
// due east keeps its direction: the heading turns round and the lean flips
// sign. The pad keeps due east (and whatever G set).
func (s *Spacecraft) SeedHeadingTrim() {
	if s.Landed || s.HeadingTrim != 0 {
		return
	}
	axisR := render.BodyRotationAxisWorld(s.Primary)
	east, _, north, ok := localHorizonFrame(s.State.R, orbital.Vec3{X: axisR.X, Y: axisR.Y, Z: axisR.Z})
	if !ok {
		return
	}
	e, n := s.CurrentAttitudeDir.Dot(east), s.CurrentAttitudeDir.Dot(north)
	if math.Hypot(e, n) < headingTrimHorizEpsilon {
		return
	}
	bearing := math.Mod(math.Atan2(e, n)+2*math.Pi, 2*math.Pi)
	s.HeadingTrim = bearing - HeadingTrimDueEastRad
	if e < 0 {
		s.PitchTrim = -s.PitchTrim
	}
	if s.AttitudeMode == BurnSite {
		s.SiteTrimBack = e < 0
	}
}

// NudgePitchTrim is one →(+) / ←(-) press. The brake points the nose back
// along the flight, so seeding a heading there turns it round; the keys keep
// the sense they had before that (#1130), or the same key lowers the nose and
// then raises it. The heading itself must stay the nose's: ApplyHeadingTrim
// steers the hold onto it, and the track's bearing would light the brake forward.
func (s *Spacecraft) NudgePitchTrim(step float64) {
	if s.AttitudeMode == BurnSite && s.HeadingTrim != 0 && s.SiteTrimBack {
		step = -step
	}
	s.PitchTrim += step
}

// ApplyTrims is the one place both thrust paths (BurnDirection and the
// InstantSAS closure in ThrustAccelFnAtWithTarget) fold the two trims
// into a hold's direction: HeadingTrim first steers dir's horizontal
// component onto the commanded bearing (ApplyHeadingTrim), then PitchTrim
// leans the result within that bearing's vertical plane, positive
// downrange (toward the bearing, →) and negative back (away from it, ←).
// At the default due-east heading the lean is a rotation about local north.
//
// Item4-B review round 1 (findings 1-2) had pitch first, about local
// north, then heading as a steer: heading-before-pitch-about-north was a
// no-op on a vertical hold (the pad's), which is why. But a steer applied
// last also re-aimed ←'s westward lean onto the commanded bearing, so off
// due east ← tipped the same way as → (Jason 2026-10-09, a 045° launch
// window). Leaning in the heading's own plane after the steer keeps the
// vertical-hold case (the steer no-ops, the lean carries the bearing) and
// gives ← its own direction back.
func ApplyTrims(dir, r, spinAxis orbital.Vec3, pitchRad, headingOffsetRad float64) orbital.Vec3 {
	if headingOffsetRad != 0 {
		dir = ApplyHeadingTrim(dir, r, spinAxis, headingOffsetRad)
	}
	if pitchRad == 0 {
		return dir
	}
	east, up, north, ok := localHorizonFrame(r, spinAxis)
	if !ok {
		return dir
	}
	beta := HeadingTrimDueEastRad + headingOffsetRad
	downrange := east.Scale(math.Sin(beta)).Add(north.Scale(math.Cos(beta)))
	return leanAlong(dir, downrange, up, pitchRad)
}

// BurnDirectionPlaneAware resolves a burn direction like
// BurnDirectionWithTarget, additionally handling BurnPlaneChange via
// the supplied signed plane-change angle (radians). planeRad is
// ignored for every other mode. The planted-node and active-burn
// paths use this wrapper because the rotation angle rides on the
// ManeuverNode / ActiveBurn — a BurnMode alone can't decode it.
//
// v0.10.4+.
func (s *Spacecraft) BurnDirectionPlaneAware(mode BurnMode, rT, vT orbital.Vec3, planeRad float64) orbital.Vec3 {
	return s.BurnDirectionPlaneAwareAtt(mode, rT, vT, orbital.Vec3{}, planeRad)
}

// BurnDirectionPlaneAwareAtt is BurnDirectionPlaneAware with the target's
// attitude for the PORT-frame modes.
func (s *Spacecraft) BurnDirectionPlaneAwareAtt(mode BurnMode, rT, vT, aT orbital.Vec3, planeRad float64) orbital.Vec3 {
	if mode == BurnPlaneChange {
		return planeChangeDirection(s.State.R, s.State.V, planeRad)
	}
	return s.BurnDirectionWithTargetAtt(mode, rT, vT, aT)
}

// BurnDirectionForBurn resolves a planted / in-flight burn's unit thrust
// direction, additionally handling BurnVector (v0.12.x+) via the captured
// fixed-inertial burnDir — a direction a BurnMode alone can't decode, just
// like BurnPlaneChange's planeRad. BurnVector ignores (rT, vT, planeRad)
// and craft state; every other mode delegates to BurnDirectionPlaneAware.
// The firing/slew path (sim) uses this wrapper because the captured vector
// rides on the ManeuverNode / ActiveBurn.
//
// v0.12.x+.
func (s *Spacecraft) BurnDirectionForBurn(mode BurnMode, rT, vT orbital.Vec3, planeRad float64, burnDir orbital.Vec3) orbital.Vec3 {
	return s.BurnDirectionForBurnAtt(mode, rT, vT, orbital.Vec3{}, planeRad, burnDir)
}

// BurnDirectionForBurnAtt is BurnDirectionForBurn with the target's
// attitude for the PORT-frame modes (the live SAS hold path).
func (s *Spacecraft) BurnDirectionForBurnAtt(mode BurnMode, rT, vT, aT orbital.Vec3, planeRad float64, burnDir orbital.Vec3) orbital.Vec3 {
	if mode == BurnVector {
		return burnDir.Unit()
	}
	return s.BurnDirectionPlaneAwareAtt(mode, rT, vT, aT, planeRad)
}

// BurnDirectionPlantedAtt is BurnDirectionForBurnAtt for a planted node's
// burn (its pre-slew, its flight, its navball marker): the node's own
// direction, without the player's pitch / heading trims (#1037). Trims keep
// steering manual burns, RCS pulses and plain holds.
func (s *Spacecraft) BurnDirectionPlantedAtt(mode BurnMode, rT, vT, aT orbital.Vec3, planeRad float64, burnDir orbital.Vec3) orbital.Vec3 {
	switch mode {
	case BurnVector:
		return burnDir.Unit()
	case BurnPlaneChange:
		return planeChangeDirection(s.State.R, s.State.V, planeRad)
	}
	return s.burnDirectionAtt(mode, rT, vT, aT, false)
}

// localHorizonFrame builds the (east, up, north) local frame at
// position r on a body spinning about spinAxis. Shared by
// ApplyTrims and ApplyHeadingTrim so the two trims always agree on
// which way is east.
//
// Frame:
//
//	up    = r̂                          (local vertical)
//	east  = unit(spinAxis × up)         (local east on the body)
//	north = up × east                   (right-handed local frame)
//
// ok is false at r == 0 (no defined position) or at a pole (where
// spinAxis × up vanishes and east is undefined) — callers no-op the
// trim in that case rather than divide by zero.
//
// spinAxis is the body's true spin axis in world coordinates (tilted
// per AxialTilt + AxialAzimuth, matching render.BodyRotationAxisWorld).
// Pass orbital.Vec3{Z: 1} for an un-tilted body to get the legacy
// pre-v0.9.4 behaviour.
func localHorizonFrame(r, spinAxis orbital.Vec3) (east, up, north orbital.Vec3, ok bool) {
	rN := r.Norm()
	if rN == 0 {
		return orbital.Vec3{}, orbital.Vec3{}, orbital.Vec3{}, false
	}
	up = r.Scale(1 / rN)
	// east = spinAxis × up, normalised. Falls back to the Z-aligned
	// approximation if the caller passed a zero spin axis (e.g. a
	// body with no rotation period).
	axis := spinAxis
	if axis.Norm() == 0 {
		axis = orbital.Vec3{Z: 1}
	}
	east = axis.Cross(up)
	eN := east.Norm()
	if eN == 0 {
		// Pole — no defined east.
		return orbital.Vec3{}, orbital.Vec3{}, orbital.Vec3{}, false
	}
	east = east.Scale(1 / eN)
	north = up.Cross(east)
	return east, up, north, true
}

// PitchTrimNoseDownSign is +1 when positive PitchTrim (→) lowers the
// nose against hold and -1 when it raises it, so a readout can say the
// lean as up or down against the hold (Jason 2026-10-09). ApplyTrims
// leans → toward the commanded bearing, which lowers a nose facing that
// way (a prograde climb) and raises one facing back (a retrograde hold).
// A vertical hold (the pad) or no hold at all counts as facing downrange:
// a rocket on the pad faces its heading, so → tips it down toward it.
func PitchTrimNoseDownSign(hold, r, spinAxis orbital.Vec3, headingOffsetRad float64) float64 {
	east, _, north, ok := localHorizonFrame(r, spinAxis)
	if !ok || hold.Norm() == 0 {
		return 1
	}
	if headingOffsetRad != 0 {
		hold = ApplyHeadingTrim(hold, r, spinAxis, headingOffsetRad)
	}
	beta := HeadingTrimDueEastRad + headingOffsetRad
	downrange := east.Scale(math.Sin(beta)).Add(north.Scale(math.Cos(beta)))
	if hold.X*downrange.X+hold.Y*downrange.Y+hold.Z*downrange.Z < -1e-9*hold.Norm() {
		return -1
	}
	return 1
}

// leanAlong rotates dir within the vertical plane spanned by the unit
// horizontal fwd and up, by pitchRad toward fwd, leaving the component
// across that plane untouched: fwd = east at the default heading, the
// commanded bearing in ApplyTrims.
func leanAlong(dir, fwd, up orbital.Vec3, pitchRad float64) orbital.Vec3 {
	f := dir.X*fwd.X + dir.Y*fwd.Y + dir.Z*fwd.Z
	u := dir.X*up.X + dir.Y*up.Y + dir.Z*up.Z
	across := dir.Sub(fwd.Scale(f)).Sub(up.Scale(u))

	cosA, sinA := math.Cos(pitchRad), math.Sin(pitchRad)
	fNew := f*cosA + u*sinA
	uNew := -f*sinA + u*cosA

	return fwd.Scale(fNew).Add(up.Scale(uNew)).Add(across)
}

// ApplyHeadingTrim sets the horizontal component of dir to lie on the
// commanded ABSOLUTE compass bearing (HeadingTrimDueEastRad +
// headingOffsetRad), preserving dir's vertical (up) component and its
// horizontal magnitude exactly, so dir's elevation above (or below) the
// local horizon is unchanged. Sibling of the pitch lean: where pitch
// tilts a direction's vertical component, heading re-aims its
// horizontal component at a fixed compass bearing. Public so tests can
// exercise the rotation math directly.
//
// This is a STEER-TO-AND-HOLD operation, not a relative rotation
// (item4-B review finding 4, maintainer ruling): a vessel already
// flying the commanded bearing converges and holds rather than being
// pushed further off course by a standing offset every tick, matching
// ADR 0049 decision 9's own words ("the commanded heading") as an
// absolute bearing, unlike PitchTrim's relative angle-of-attack
// semantic. Earlier versions of this function rotated dir by
// headingOffsetRad relative to whatever bearing dir already had; that
// is wrong whenever dir isn't already due east (e.g. BurnSurfacePrograde
// flying some other bearing), since it keeps adding the same offset
// every call instead of converging.
//
// Bearing convention (matching the pad's compass display): 000° =
// north, 090° = east, 180° = south, 270° = west, measured clockwise
// looking down on the body from above its spin axis. A direction at
// bearing β decomposes in the (east, north) plane as
// sinβ·east + cosβ·north; this function replaces dir's (east, north)
// components with that decomposition at β = HeadingTrimDueEastRad +
// headingOffsetRad, scaled to dir's own horizontal magnitude, leaving
// the up component untouched. HeadingTrim itself keeps storing a
// signed offset from due east, not the absolute bearing (B1's
// zero-value deviation, see HeadingTrimDueEastRad's own doc comment);
// only this function's interpretation of that offset changed, not the
// stored representation or the save schema.
//
// If dir has (near) zero horizontal magnitude, there is no bearing to
// aim at: a BurnRadialOut hold with zero pitch trim points straight up,
// and straight up has no compass heading, so this is a clean no-op
// rather than a meaningless (or, for a formula that normalised the
// horizontal component first, divide-by-zero) direction.
//
// At the poles (where east/north are undefined) the rotation is a
// no-op, the same guard ApplyTrims uses via localHorizonFrame.
//
// v0.42+ (ADR 0049 decision 8, #453). v0.42.1: switched from a
// relative rotation to this absolute steer-and-hold (item4-B review
// finding 4).
func ApplyHeadingTrim(dir, r, spinAxis orbital.Vec3, headingOffsetRad float64) orbital.Vec3 {
	if headingOffsetRad == 0 {
		return dir
	}
	east, up, north, ok := localHorizonFrame(r, spinAxis)
	if !ok {
		return dir
	}

	// Decompose dir into the (east, up, north) local frame.
	e := dir.X*east.X + dir.Y*east.Y + dir.Z*east.Z
	u := dir.X*up.X + dir.Y*up.Y + dir.Z*up.Z
	n := dir.X*north.X + dir.Y*north.Y + dir.Z*north.Z

	horizMag := math.Sqrt(e*e + n*n)
	if horizMag < headingTrimHorizEpsilon {
		return dir
	}

	beta := HeadingTrimDueEastRad + headingOffsetRad
	eNew := horizMag * math.Sin(beta)
	nNew := horizMag * math.Cos(beta)

	return east.Scale(eNew).Add(up.Scale(u)).Add(north.Scale(nNew))
}

// headingTrimHorizEpsilon is the horizontal-magnitude floor below
// which ApplyHeadingTrim treats dir as having no defined bearing (see
// its doc comment) rather than aiming at one.
const headingTrimHorizEpsilon = 1e-9

// HeadingOrbitNormal returns the (unnormalised) orbital-plane normal
// (the specific angular momentum direction r × v) an ascent launched
// NOW from position r at the given commanded-heading offset (the same
// offset-from-due-east ApplyHeadingTrim consumes) would produce. It
// does not consult a Spacecraft's actual State.V: a Landed craft's real
// velocity is always the due-east surface co-rotation velocity
// regardless of HeadingTrim (ApplyHeadingTrim only rotates a *burn*
// direction, never the pre-ignition landed state), so a caller that
// wants "the plane this pad's commanded heading would leave" must ask
// this function rather than read the state vector directly.
//
// Used for two HUD entry points (ADR 0049 decisions 9-11): the pad's
// `incl:` row (via HeadingInclinationDeg below) and `Δincl:` (dotting
// the returned normal against a target's own orbit normal). ok is
// false at the same degenerate cases ApplyHeadingTrim no-ops on (zero
// r, a pole, or a resulting h that collapses to zero).
//
// v0.42+ (ADR 0049 decisions 9-11).
func HeadingOrbitNormal(r, spinAxis orbital.Vec3, headingOffsetRad float64) (orbital.Vec3, bool) {
	east, _, _, ok := localHorizonFrame(r, spinAxis)
	if !ok {
		return orbital.Vec3{}, false
	}
	dir := ApplyHeadingTrim(east, r, spinAxis, headingOffsetRad)
	h := r.Cross(dir)
	if h.Norm() == 0 {
		return orbital.Vec3{}, false
	}
	return h, true
}

// HeadingInclinationDeg returns the inclination (degrees, unfolded over
// the full 0-180 range: 090° reads the pad's floor, 270° reads its
// retrograde complement) that an ascent launched now from r at the
// given commanded-heading offset would reach, measured against
// spinAxis the same general way internal/orbital.ElementsFromState
// derives inclination from a state vector (acos of the angular
// momentum's angle to the reference axis), not a re-derivation of the
// closed form cos(i) = sin(beta)*cos(phi) from its own components. See
// TestHeadingInclinationDegMatchesIdentity, which pins this function
// against that closed form independently.
//
// ok is false wherever HeadingOrbitNormal is (pole / zero r) or where
// spinAxis itself is undefined (a primary with no defined rotation
// axis); the caller (the pad's `incl:` row) should fall back to "—"
// rather than print a misleading number.
//
// v0.42+ (ADR 0049 decisions 9-10).
func HeadingInclinationDeg(r, spinAxis orbital.Vec3, headingOffsetRad float64) (float64, bool) {
	h, ok := HeadingOrbitNormal(r, spinAxis, headingOffsetRad)
	if !ok {
		return 0, false
	}
	axisNorm := spinAxis.Norm()
	if axisNorm == 0 {
		return 0, false
	}
	cosI := h.Dot(spinAxis) / (h.Norm() * axisNorm)
	if cosI > 1 {
		cosI = 1
	} else if cosI < -1 {
		cosI = -1
	}
	return math.Acos(cosI) * 180 / math.Pi, true
}

// PitchTrimStepRad is the per-keypress pitch trim adjustment in
// radians. v0.16: 5° (= π/36) — finer control for the gravity turn.
// History: v0.9.2 shipped at 5°, v0.9.2.1 bumped to 10° because a
// Saturn V's gravity turn needed too many → taps to get going; the
// 5° step is restored per playtest preference (the smaller stripped-back
// Lumen vehicles steer better with finer granularity, and held →
// ramps continuously at the terminal key-repeat rate for big pitch-overs).
const PitchTrimStepRad = math.Pi / 36

// PortTrimStepRad / PortTrimFineStepRad are the arrows' steps while NavMode
// is PORT (ADR 0055 decision 4): 1° plain, 0.25° with alt, against the 4°
// gate, in the port face's own frame.
const (
	PortTrimStepRad     = math.Pi / 180
	PortTrimFineStepRad = math.Pi / 720
)

// HeadingTrimDueEastRad is the absolute compass bearing (000°=north,
// 090°=east, 180°=south, 270°=west) that a zero Spacecraft.HeadingTrim
// offset resolves to: due east. It is NOT the field's default value —
// HeadingTrim stores a signed offset from this bearing (zero = no
// trim, PitchTrim's own shape), so a fresh vessel needs no explicit
// initialisation. This constant exists for code that needs the
// resulting absolute bearing, i.e. HeadingTrimDueEastRad +
// Spacecraft.HeadingTrim (ADR 0049 decision 8).
const HeadingTrimDueEastRad = math.Pi / 2

// HeadingTrimStepRad is the per-keypress heading trim adjustment in
// radians, 5° (= π/36) — the same step size and idiom as
// PitchTrimStepRad (ADR 0049 decision 8/9: "↑ / ↓ nudge the
// commanded heading ±5°... with the pitch-trim idiom").
const HeadingTrimStepRad = math.Pi / 36

// PitchTrimFineStepRad / HeadingTrimFineStepRad are the alt-modified
// ("fine") trim steps: 1° (= π/180) per press, so a launch heading named
// to the degree on the pad's plan: row can be commanded exactly
// (#460, G6 Q6b; ADR 0052 amendment: alt makes any trim fine).
const (
	PitchTrimFineStepRad   = math.Pi / 180
	HeadingTrimFineStepRad = math.Pi / 180
)
