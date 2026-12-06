package sim

import (
	"math"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// NavballBasis is the orthonormal world-frame basis the navball is
// painted in: the local-horizon sphere (KSP's navball), the same in every
// NavMode. The ball's "lat = 0, lon = 0" point lies along EX (local
// north); "lat = +90" (sky pole) along EZ (local up); "lon = +90, lat = 0"
// is local east (SubObserver negates the EY component, EY = -local east).
//
// The nav mode does not move the ball. It only picks which velocity the
// prograde / retrograde markers measure (surface, orbital, target-relative);
// see NavballMarkers.
type NavballBasis struct {
	EX, EY, EZ orbital.Vec3
}

// NavballBasis returns the local-horizon basis for the active craft:
// blue = sky (away from the body), brown = ground, the horizon is lat 0,
// pitch = degrees above it. It is velocity-independent, so it is valid on
// the launchpad (a nose pointing radial-out reads at the sky pole) and
// for v = 0.
//
//   - EZ (lat +90, sky pole): local up = r̂
//   - EX (lon 0):             local north
//   - EY = EZ × EX            (= −local east; SubObserver negates its
//     lon so the longitude is +bearing)
//
// ok=false only when the craft has zero r. North is undefined at a
// geographic pole or on a non-rotating primary: the basis falls back to
// any horizontal axis (world +Z projected off up, else +X) rather than
// blanking the navball.
func (w *World) NavballBasis() (NavballBasis, bool) {
	active := w.ActiveCraft()
	if active == nil {
		return NavballBasis{}, false
	}
	r := active.State.R
	rN := r.Norm()
	if rN == 0 {
		return NavballBasis{}, false
	}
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
	return NavballBasis{EX: north, EY: up.Cross(north), EZ: up}, true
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
	// Negated: EY is west, and the ball must read like a compass tape,
	// higher headings to the right, so lon = +bearing (east is lon +90).
	lonDeg = -math.Atan2(y, x) * 180.0 / math.Pi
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
	// G8 Q5: on the pad the nose sits on the ball's sky pole, where
	// the longitude (the compass rose's rotation) is atan2 of near-zero
	// components, i.e. float noise that also snaps at pitch-over. Within a
	// degree of vertical, pin the rose to the COMMANDED heading instead:
	// sub-observer longitude is the bearing (lon 0 is north, lon +90 is
	// east), so due east puts the E tick straight below the centre. Off the pole the real longitude takes over and
	// matches (the steer-to-heading trim keeps the nose on the commanded
	// bearing), so there is no jump at pitch-over.
	if lat >= NavballPolePinDeg {
		lon = wrapLonDeg(w.poleHeadingDeg(active, basis.EX, basis.EY.Scale(-1), basis.EZ))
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
// projected to (lat, lon) in the local-horizon basis (the same in every
// mode; the mode only picks the velocity the markers measure) — the painter only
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
		// bound but doesn't resolve — matching the orbit-prograde hold the SAS
		// falls back to, and attitudeContext's resolve-ok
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
		headingDeg = w.poleHeadingDeg(active, north, east, up)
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

// poleHeadingDeg is the bearing reported while the nose is within a degree of
// straight up, where its own bearing is undefined. On the pad (SURF) it is the
// commanded launch heading, so the rose turns with the heading keys. Anywhere
// else it is the heading of the horizontal velocity, the meridian a radial-out
// hold climbs, so the ball does not turn as the nose arrives at the pole
// (review L4 F4); with no horizontal velocity it falls back to the commanded one.
func (w *World) poleHeadingDeg(active *spacecraft.Spacecraft, north, east, up orbital.Vec3) float64 {
	if w.NavMode != NavSurface {
		v := active.State.V
		h := v.Sub(up.Scale(v.Dot(up)))
		if h.Norm() > 1e-6*v.Norm() {
			return math.Atan2(h.Dot(east), h.Dot(north)) * 180 / math.Pi
		}
	}
	return (spacecraft.HeadingTrimDueEastRad + active.HeadingTrim) * 180 / math.Pi
}
