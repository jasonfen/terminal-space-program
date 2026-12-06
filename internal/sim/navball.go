package sim

import (
	"math"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// NavballBasis is the orthonormal world-frame basis the navball is
// painted in. The ball's "lat = 0, lon = 0" point lies along EX;
// "lat = +90" (north pole) along EZ; "lon = +90, lat = 0" along EY
// (right-handed completion).
//
// EX is always the active NavMode's prograde direction so that when
// the craft's nose points along prograde, the prograde marker sits
// at the disk centre — matching KSP's "ball rotates so prograde stays
// in front of you" behaviour.
//
// EZ is the orbital normal in all modes (KSP convention: even in
// surface mode the navball's "north" stays orbital, since the local
// "up" is already covered by the radial-out marker).
//
// v0.9.5+.
type NavballBasis struct {
	EX, EY, EZ orbital.Vec3
}

// NavballBasis returns the orthonormal basis for the active craft +
// current NavMode. ok=false when the basis is degenerate — zero
// velocity (NavOrbit), zero surface velocity (NavSurface, e.g.
// stationary on the launchpad before liftoff), missing or coincident
// target velocity (NavTarget), or a craft state with zero r / a
// rectilinear orbit (no defined orbital plane).
//
// NavOrbit / NavTarget are velocity-framed (the sphere's pole is the
// orbital normal):
//
//   - EX (lat 0, lon 0): +v̂ (orbit) or +(v_active − v_target)̂ (target)
//   - EZ (lat +90):      orbital normal (r × v)̂, re-orthogonalised
//     against EX (target-prograde isn't generally ⟂ the orbit plane)
//   - EY = EZ × EX
//
// NavSurface is a **local-horizon** sphere (KSP surface navball): the
// pole is the local vertical so the sky/ground hemispheres read true.
// This is velocity-independent, so it is well-defined on the launchpad
// (a craft sitting on the pad pointing radial-out reads at the sky
// pole, not the horizon band):
//
//   - EZ (lat +90, sky pole): local up = r̂
//   - EX (lon 0):             local north
//   - EY = EZ × EX            (= −local east)
//
// so radial-out → lat +90 (zenith / sky), the horizon → lat 0, and
// the N/E/S/W compass ticks ring the lat-0 equator at their bearings.
func (w *World) NavballBasis() (NavballBasis, bool) {
	active := w.ActiveCraft()
	if active == nil {
		return NavballBasis{}, false
	}
	r := active.State.R
	v := active.State.V
	if r.Norm() == 0 {
		return NavballBasis{}, false
	}

	nav := w.NavMode
	if nav == NavTarget && !w.HasRelativeTarget() {
		nav = NavOrbit
	}
	// NavSite (ADR 0067): the landing frame shows the local-horizon sphere.
	if nav == NavSite {
		nav = NavSurface
	}
	// NavPort (ADR 0053): the ball is framed on the target's relative
	// velocity exactly as in NavTarget, so the sphere does not lurch when
	// the pilot steps from TGT to PORT; a vanished port degrades to orbit.
	if nav == NavPort {
		if w.TargetHasPort() {
			nav = NavTarget
		} else {
			nav = NavOrbit
		}
	}

	// NavSurface: local-horizon sphere — pole = local up (r̂),
	// lon-0 = local north. Velocity-independent so it is valid on
	// the launchpad: the craft pointing radial-out reads at the sky
	// pole (lat +90), not the horizon. North is undefined at a
	// geographic pole or on a non-rotating primary — fall back to
	// any horizontal axis (world +Z projected off up, else +X) so
	// the basis stays defined rather than blanking the navball.
	if nav == NavSurface {
		rN := r.Norm()
		up := r.Scale(1 / rN)
		spinR := render.BodyRotationAxisWorld(active.Primary)
		spinAxis := orbital.Vec3{X: spinR.X, Y: spinR.Y, Z: spinR.Z}
		var north orbital.Vec3
		east := spinAxis.Cross(up)
		if spinAxis.Norm() > 0 && east.Norm() > 1e-12 {
			east = east.Scale(1 / east.Norm())
			north = up.Cross(east)
		} else {
			ref := orbital.Vec3{Z: 1}
			horiz := ref.Sub(up.Scale(up.Dot(ref)))
			if horiz.Norm() < 1e-9 {
				ref = orbital.Vec3{X: 1}
				horiz = ref.Sub(up.Scale(up.Dot(ref)))
			}
			north = horiz.Scale(1 / horiz.Norm())
		}
		eX := north
		eZ := up
		eY := eZ.Cross(eX)
		return NavballBasis{EX: eX, EY: eY, EZ: eZ}, true
	}

	h := r.Cross(v)
	hN := h.Norm()
	if hN == 0 {
		return NavballBasis{}, false
	}
	eZ := h.Scale(1 / hN)

	var eX orbital.Vec3
	switch nav {
	case NavTarget:
		if _, vT, ok := w.TargetStateRelativeToActivePrimary(); ok {
			// KSP convention: target-prograde = unit(v_active − v_target),
			// the direction of motion relative to the target. The navball
			// re-centres on that axis so when SAS holds target-prograde
			// the marker sits at the disk centre.
			dv := v.Sub(vT)
			if n := dv.Norm(); n != 0 {
				eX = dv.Scale(1 / n)
				break
			}
		}
		// #294 review round 3 (finding H): a persisted NavTarget mode
		// whose target-relative state doesn't resolve — most visibly a
		// TargetGhost ref still mid re-latch after a reconnect, or one
		// with no live session at all to re-latch it — used to blank the
		// WHOLE navball (return ok=false here), not just the target-
		// relative markers, for as long as the gap lasted: indefinitely,
		// for a solo-loaded save. HasRelativeTarget() deliberately keeps
		// NavMode at NavTarget through a resolve gap (see its doc), so
		// this can't fall back to NavOrbit above — it has to fall back
		// HERE, to the same orbit-frame prograde basis the default case
		// below computes, so the ball is never simply blank. The
		// degenerate dv.Norm()==0 case (target resolved, but with
		// exactly matched velocity) falls through the same way.
		fallthrough
	default:
		vN := v.Norm()
		if vN == 0 {
			return NavballBasis{}, false
		}
		eX = v.Scale(1 / vN)
	}

	// Orthogonalise eZ against eX. Required because surface-prograde
	// and target-prograde aren't generally perpendicular to the orbital
	// normal, so the raw (h, eX) pair isn't an orthogonal basis.
	d := eZ.Dot(eX)
	eZ = eZ.Sub(eX.Scale(d))
	zN := eZ.Norm()
	if zN < 1e-9 {
		// eX is parallel to orbital normal — physically odd (would
		// require the craft's surface or relative velocity to coincide
		// with the orbit normal). Fall back to undefined basis; caller
		// degrades gracefully.
		return NavballBasis{}, false
	}
	eZ = eZ.Scale(1 / zN)
	eY := eZ.Cross(eX)
	return NavballBasis{EX: eX, EY: eY, EZ: eZ}, true
}

// SubObserver projects a unit world-frame direction onto the basis
// and returns its (lat, lon) on the navball sphere in degrees. The
// painter's sub-observer point is the active craft's nose direction
// projected this way; markers compute their position via the same
// transform.
//
// The input is assumed unit-length; minor float drift is clamped.
func (b NavballBasis) SubObserver(dir orbital.Vec3) (latDeg, lonDeg float64) {
	x := dir.Dot(b.EX)
	y := dir.Dot(b.EY)
	z := dir.Dot(b.EZ)
	if z > 1 {
		z = 1
	} else if z < -1 {
		z = -1
	}
	latDeg = math.Asin(z) * 180.0 / math.Pi
	lonDeg = math.Atan2(y, x) * 180.0 / math.Pi
	return latDeg, lonDeg
}

// NavballSubObserver returns (lat, lon, ok) on the navball for the
// active craft's nose direction (s.AttitudeMode → world-frame unit
// vector via BurnDirectionWithTarget) projected into the active
// NavMode's basis.
//
// ok=false when the basis is degenerate or the craft has no defined
// nose direction (e.g. surface-prograde before liftoff). Caller
// degrades to a static / blank navball.
func (w *World) NavballSubObserver() (latDeg, lonDeg float64, ok bool) {
	active := w.ActiveCraft()
	if active == nil {
		return 0, 0, false
	}
	basis, basisOK := w.NavballBasis()
	if !basisOK {
		return 0, 0, false
	}
	// v0.10.0: in slew mode the disk centre is the craft's PHYSICAL
	// nose (CurrentAttitudeDir) so it animates as the craft slews;
	// the cardinal/node markers (NavballMarkers) stay on the
	// commanded directions, so nose vs targets visibly diverge during
	// a slew. Pre-first-tick (CurrentAttitudeDir still zero) or under
	// InstantSAS, fall back to the commanded direction.
	var dir orbital.Vec3
	if !w.InstantSAS && active.CurrentAttitudeDir.Norm() != 0 {
		dir = active.CurrentAttitudeDir
	} else {
		rT, vT, _ := w.TargetStateRelativeToActivePrimary()
		aT, _ := w.TargetPortAxis()
		dir = active.BurnDirectionWithTargetAtt(active.AttitudeMode, rT, vT, aT)
	}
	if dir.Norm() == 0 {
		return 0, 0, false
	}
	lat, lon := basis.SubObserver(dir)
	// G8 Q5: on the pad the nose sits on the surface ball's pole, where
	// the longitude (the compass rose's rotation) is atan2 of near-zero
	// components, i.e. float noise that also snaps at pitch-over. Within a
	// degree of vertical, pin the rose to the COMMANDED heading instead:
	// sub-observer longitude is minus the bearing (the basis' lon-0 is
	// north and its lon-90 is west), so due east puts the E tick straight
	// below the centre. Off the pole the real longitude takes over and
	// matches (the steer-to-heading trim keeps the nose on the commanded
	// bearing), so there is no jump at pitch-over.
	if w.NavMode == NavSurface && lat >= NavballPolePinDeg {
		beta := (spacecraft.HeadingTrimDueEastRad + active.HeadingTrim) * 180 / math.Pi
		lon = wrapLonDeg(-beta)
	}
	return lat, lon, true
}

// NavballPolePinDeg is the sub-observer latitude at or above which the
// surface ball's rotation is held to the commanded heading (within a
// degree of straight up).
const NavballPolePinDeg = render.RungPoleHideDeg

// wrapLonDeg folds a longitude into (-180, 180].
func wrapLonDeg(d float64) float64 {
	d = math.Mod(d, 360)
	if d > 180 {
		d -= 360
	} else if d <= -180 {
		d += 360
	}
	return d
}

// Navball glyphs. Mirroring KSP's symbol vocabulary so muscle memory
// transfers. Single-cell unicode chars from the Geometric Shapes
// block, picked to read distinctly at small disk sizes.
const (
	NavballGlyphPrograde    = '⊕'
	NavballGlyphRetrograde  = '⊖'
	NavballGlyphNormalPlus  = '△'
	NavballGlyphNormalMinus = '▽'
	NavballGlyphRadialOut   = '◇'
	NavballGlyphRadialIn    = '◆'
	NavballGlyphTarget      = '◉'
	NavballGlyphAntiTarget  = '◌'
	NavballGlyphNode        = '◎' // planted maneuver node burn direction
)

// NavballMarkers returns the marker set the painter should overlay
// for the active craft + current NavMode. Each marker is already
// projected to (lat, lon) in the active basis — the painter only
// needs to forward-project to (dx, dy) and skip back-hemisphere
// hits.
//
// Each marker direction is the unit vector that pressing that
// axis key would steer toward, resolved via ResolveAttitudeIntent +
// BurnDirectionWithTarget. So:
//
//	NavOrbit   — orbit-frame prograde / retrograde / normal± / radial±
//	             (six cardinals using the radial-diamond glyphs ◇ ◆)
//	NavSurface — prograde / retrograde swap to surface-relative
//	             velocity; normal± / radial± stay orbit-frame
//	             (matches ResolveAttitudeIntent's NavSurface fallthrough)
//	NavTarget  — prograde / retrograde swap to target-relative velocity;
//	             radial+ / radial- swap to BurnTarget / BurnAntiTarget
//	             (toward / away from target) and use the target glyphs
//	             ◉ ◌ in target color so the swap is visible at a glance
//
// Each glyph marks the hold direction BEFORE the player's pitch/heading
// trim (G8 Q6, KSP style); the disk centre is the nose, which carries the
// trim. With no trim, pressing the prograde key and letting the SAS settle
// puts the prograde glyph on the disk centre; with a trim the gap between
// them is the trim, readable against the 10° pitch rungs, and `|` closes it.
//
// Returns nil when the basis is unavailable. Individual markers are
// dropped when their direction is degenerate (zero surface velocity
// in NavSurface, coincident target velocity in NavTarget, etc.).
//
// v0.9.5+.
func (w *World) NavballMarkers() []render.NavballMarker {
	active := w.ActiveCraft()
	if active == nil {
		return nil
	}
	basis, ok := w.NavballBasis()
	if !ok {
		return nil
	}
	rT, vT, targetOK := w.TargetStateRelativeToActivePrimary()

	// Per-mode glyph + color per intent. Only the radial pair
	// re-skins per mode — prograde / retrograde / normal± keep their
	// glyphs since the direction-vector resolution already handles the
	// frame swap.
	type entry struct {
		intent AttitudeIntent
		glyph  rune
		color  lipgloss.Color
	}
	// targetRelevant is when ResolveAttitudeIntent rebinds
	// Prograde/Retrograde/RadialOut/RadialIn to a target-relative BurnMode
	// (mirrors its own NavTarget case). HasRelativeTarget() is true
	// whenever a craft/ghost target is BOUND, independent of whether it
	// currently RESOLVES — a persisted TargetGhost ref mid re-latch after
	// a reconnect, or one with nobody live to re-latch it, is bound but
	// unresolved. targetOK is the resolve itself.
	targetRelevant := w.NavMode == NavTarget && w.HasRelativeTarget()
	// ADR 0053 decision 7: in PORT the radial pair is the in/out pair, so
	// it wears the Target glyphs (q = toward the port, e = away), and the
	// other four keys point across the port face, where the prograde /
	// normal glyphs would lie about what they mark: they are not drawn.
	portRelevant := w.NavMode == NavPort && w.TargetHasPort()
	if portRelevant {
		targetRelevant = true
	}
	radialOutGlyph := NavballGlyphRadialOut
	radialInGlyph := NavballGlyphRadialIn
	radialColor := render.ColorNavballMarkerRadial
	if targetRelevant {
		radialOutGlyph = NavballGlyphTarget
		radialInGlyph = NavballGlyphAntiTarget
		radialColor = render.ColorNavballMarkerTarget
	}
	entries := []entry{
		{IntentPrograde, NavballGlyphPrograde, render.ColorNavballMarkerPrograde},
		{IntentRetrograde, NavballGlyphRetrograde, render.ColorNavballMarkerPrograde},
		{IntentNormalPlus, NavballGlyphNormalPlus, render.ColorNavballMarkerNormal},
		{IntentNormalMinus, NavballGlyphNormalMinus, render.ColorNavballMarkerNormal},
		{IntentRadialOut, radialOutGlyph, radialColor},
		{IntentRadialIn, radialInGlyph, radialColor},
	}

	out := make([]render.NavballMarker, 0, len(entries)+len(active.Nodes))
	for _, e := range entries {
		// Suppress the four target-relative cardinals when the target is
		// bound but doesn't resolve — matching NavballBasis's own fallback
		// to an orbit-prograde frame, and attitudeContext's resolve-ok
		// guard (world.go). Without this, DirectionUnitTarget's BurnTarget
		// case degrades (rT, vT)=(0, 0) to unit(0 − rA): a genuine unit
		// vector pointing at the primary's centre, so the toward-target
		// glyph would draw confidently there while SAS actually holds
		// prograde.
		if portRelevant && e.intent != IntentRadialOut && e.intent != IntentRadialIn {
			continue
		}
		if targetRelevant && !targetOK &&
			(e.intent == IntentPrograde || e.intent == IntentRetrograde ||
				e.intent == IntentRadialOut || e.intent == IntentRadialIn) {
			continue
		}
		mode := w.ResolveAttitudeIntent(e.intent)
		// G8 Q6 (KSP style): the glyph marks the true hold direction,
		// before the player's pitch/heading trim. The nose (disk centre)
		// carries the trim, so the gap between the nose and a glyph reads
		// the trim against the pitch rungs.
		aT, _ := w.TargetPortAxis()
		dir := active.BurnDirectionUntrimmedWithTargetAtt(mode, rT, vT, aT)
		if dir.Norm() == 0 {
			continue
		}
		lat, lon := basis.SubObserver(dir)
		out = append(out, render.NavballMarker{
			LatDeg: lat,
			LonDeg: lon,
			Glyph:  e.glyph,
			Color:  e.color,
			Held:   mode == active.AttitudeMode, // the hold's own marker blinks on a rung
		})
	}

	// Surface compass ticks (N / E / S / W) — only in NavSurface, where
	// the player is thinking in surface-frame heading terms during
	// ascent. The four ticks are fixed-direction unit vectors in the
	// craft's local-horizon frame:
	//
	//   up    = +r̂                      (local vertical)
	//   east  = unit(spinAxis × up)      (local east on the rotating body)
	//   north = up × east                (right-handed completion)
	//
	// Painted with the grid color so they read as structural reference
	// labels, distinct from the bright SAS-axis cardinals. Skipped at
	// the poles (east undefined) or on a non-rotating primary.
	if w.NavMode == NavSurface {
		spinR := render.BodyRotationAxisWorld(active.Primary)
		spinAxis := orbital.Vec3{X: spinR.X, Y: spinR.Y, Z: spinR.Z}
		rN := active.State.R.Norm()
		if spinAxis.Norm() > 0 && rN > 0 {
			up := active.State.R.Scale(1 / rN)
			east := spinAxis.Cross(up)
			if eN := east.Norm(); eN > 0 {
				east = east.Scale(1 / eN)
				north := up.Cross(east)
				pushCompass := func(dir orbital.Vec3, glyph rune) {
					lat, lon := basis.SubObserver(dir)
					out = append(out, render.NavballMarker{
						LatDeg: lat,
						LonDeg: lon,
						Glyph:  glyph,
						Color:  render.ColorNavballGrid,
					})
				}
				pushCompass(north, 'N')
				pushCompass(east, 'E')
				pushCompass(north.Scale(-1), 'S')
				pushCompass(east.Scale(-1), 'W')
			}
		}
	}

	// Maneuver-node markers — one per planted node, using the per-leg
	// trajectory palette (render.ManeuverSegmentColor) so the navball
	// glyph matches the predicted-orbit leg color the orbit screen
	// already paints. The burn direction is computed in the craft's
	// CURRENT state (BurnDirectionWithTarget) so the marker tracks
	// where the SAS hold would aim if the player switched to the
	// node's burn mode now. For non-impulsive / future nodes this
	// drifts as the orbit advances — same drift KSP shows.
	//
	// Target-relative nodes resolve their target via the captured
	// n.TargetCraftID (same path as executeDueNodesFor, ADR 0012) — a
	// target switch or slate shift between plant and fire doesn't
	// retarget the marker. Stale bindings (removed craft, target on a
	// different primary) produce zero direction and silently skip.
	for i, n := range active.Nodes {
		nrT, nvT := rT, vT
		if n.IsTargetRelative() {
			// v0.28 S4: local craft ref or remote ghost ref (ghost slate).
			var resolved bool
			nrT, nvT, resolved = w.nodeTargetRelState(n.TargetGhostOwner, n.TargetCraftID, active.Primary)
			// Stale / unbound target-relative node: skip the marker
			// rather than letting DirectionUnitTarget's degenerate
			// fall-through math (e.g. unit(rT - rA) with rT=0 →
			// inward-radial direction) paint a misleading glyph.
			if !resolved {
				continue
			}
		}
		dir := active.BurnDirectionPlantedAtt(n.Mode, nrT, nvT, orbital.Vec3{}, n.PlaneChangeRad, orbital.Vec3{}) // the burn flies untrimmed (#1037)
		if dir.Norm() == 0 {
			continue
		}
		lat, lon := basis.SubObserver(dir)
		out = append(out, render.NavballMarker{
			LatDeg: lat,
			LonDeg: lon,
			Glyph:  NavballGlyphNode,
			Color:  render.ManeuverSegmentColor(i),
		})
	}
	return out
}

// NavballNoseReading is the measured attitude of the slewed nose against
// the local horizon, true in every NavMode (G8 Q3, #507): pitchDeg is the
// elevation above the horizon (+90 straight up) and headingDeg the compass
// bearing (000 north, 090 east, clockwise from above). It reads the raw
// slewed nose (not the ball's sticky 2° dead-band) so it updates as the
// nose moves. Straight up has no bearing, so within a degree of vertical
// the heading falls back to the commanded one, the same bearing the pad
// rose is pinned to. ok=false when there is no craft, no nose, or no
// defined east (a pole).
func (w *World) NavballNoseReading() (pitchDeg, headingDeg float64, ok bool) {
	active := w.ActiveCraft()
	if active == nil || active.State.R.Norm() == 0 {
		return 0, 0, false
	}
	var dir orbital.Vec3
	if !w.InstantSAS && active.CurrentAttitudeDir.Norm() != 0 {
		dir = active.CurrentAttitudeDir
	} else {
		rT, vT, _ := w.TargetStateRelativeToActivePrimary()
		aT, _ := w.TargetPortAxis()
		dir = active.BurnDirectionWithTargetAtt(active.AttitudeMode, rT, vT, aT)
	}
	if n := dir.Norm(); n == 0 {
		return 0, 0, false
	} else {
		dir = dir.Scale(1 / n)
	}
	spinR := render.BodyRotationAxisWorld(active.Primary)
	spin := orbital.Vec3{X: spinR.X, Y: spinR.Y, Z: spinR.Z}
	if spin.Norm() == 0 {
		spin = orbital.Vec3{Z: 1}
	}
	up := active.State.R.Scale(1 / active.State.R.Norm())
	east := spin.Cross(up)
	eN := east.Norm()
	if eN == 0 {
		return 0, 0, false
	}
	east = east.Scale(1 / eN)
	north := up.Cross(east)

	u := math.Max(-1, math.Min(1, dir.Dot(up)))
	pitchDeg = math.Asin(u) * 180 / math.Pi
	e, n := dir.Dot(east), dir.Dot(north)
	if math.Hypot(e, n) < math.Sin(navballHeadingFallbackDeg*math.Pi/180) {
		headingDeg = (spacecraft.HeadingTrimDueEastRad + active.HeadingTrim) * 180 / math.Pi
	} else {
		headingDeg = math.Atan2(e, n) * 180 / math.Pi
	}
	headingDeg = math.Mod(headingDeg, 360)
	if headingDeg < 0 {
		headingDeg += 360
	}
	return pitchDeg, headingDeg, true
}

// navballHeadingFallbackDeg is how close to vertical (degrees) the nose
// must be before its own bearing is too ill-defined to report.
const navballHeadingFallbackDeg = 1.0
