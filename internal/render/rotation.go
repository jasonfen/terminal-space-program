package render

import (
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// rotationEpoch is the reference instant for sub-observer-longitude
// math. Picked as J2000 (2000-01-01 12:00:00 TT, ≈ UTC for sim
// purposes) so the same secondsSinceEpoch math works across saves
// and so per-body epoch offsets express "where the prime meridian
// sat at J2000" — a stable astronomical convention rather than
// sim-time-zero (which drifts as the player picks new start dates).
var rotationEpoch = time.Date(2000, time.January, 1, 12, 0, 0, 0, time.UTC)

// bodyEpochOffsetDeg is the per-body sub-observer longitude at
// rotationEpoch for the canonical reference view (camera in the
// equatorial plane along the body's x-axis direction). Picked so
// common bodies render with their iconic face at the visible disk
// centre under that view. Bodies missing here default to 0.
//
// v0.8.5.7+: view-aware projection composes this with the camera
// direction to compute the actual sub-observer (lat, lon) per
// render.
//
// v0.11.2+ (ADR 0003): same semantics under the unified rotation
// convention. The renderer and BodyFixedToWorld agree that
// (lat = visible-disk-centre, lon = bodyEpochOffsetDeg) maps to
// world +X at epoch under the canonical view (test:
// TestBodyFixedToWorldEpochOffsetCentersIconicFace). Re-tuning was
// considered as part of the unification sweep and found unnecessary
// — iconic-face placement was already calibrated on the canonical
// ViewRight, which the unification preserves.
var bodyEpochOffsetDeg = map[string]float64{
	"earth":   -30.0, // Americas + Atlantic + W. Europe + Africa visible
	"mars":    -45.0, // prime meridian centered, Syrtis Major on right limb
	"jupiter": 25.0,  // Great Red Spot visible
	"saturn":  0.0,   // banded; polar hexagon at ~78°N regardless of lon0
	"neptune": 30.0,  // Great Dark Spot near visible center at epoch
	"uranus":  0.0,   // featureless banding; offset doesn't matter much
	"sun":     0.0,   // sunspot layout doesn't pick a special "iconic" face
}

// LockedEpochOffsetDeg, set by package sim (which owns the ephemeris), returns
// the epoch offset that puts a tidally locked body's lon 0 on its parent at
// rotationEpoch. Nil (render used alone) or ok=false reads as 0.
var LockedEpochOffsetDeg func(b bodies.CelestialBody) (deg float64, ok bool)

// RotationEpoch is the instant the phase model starts from.
func RotationEpoch() time.Time { return rotationEpoch }

// NearSideOffsetDeg is the epoch offset that makes bodyX at rotationEpoch the
// equatorial projection of parentDir (body to parent, world frame): the phase
// model's reference axis is rotated by -offset, so offset = -angle of parentDir.
func NearSideOffsetDeg(b bodies.CelestialBody, parentDir Vec3) float64 {
	n := BodyRotationAxisWorld(b)
	x0, _ := BodyRingBasisWorld(b)
	y0 := cross(n, x0)
	return -math.Atan2(dot(parentDir, y0), dot(parentDir, x0)) * 180.0 / math.Pi
}

// epochOffsetDeg is the body's lon-0 offset: derived for a locked body, the
// hand-set table otherwise.
func epochOffsetDeg(b bodies.CelestialBody) float64 {
	if b.TidallyLocked && LockedEpochOffsetDeg != nil {
		if d, ok := LockedEpochOffsetDeg(b); ok {
			return d
		}
	}
	return bodyEpochOffsetDeg[b.ID]
}

// Vec3 is the render package's local 3-element inertial-frame
// vector. Defined here rather than imported from orbital to keep
// the render package free of physics-package dependencies (render
// stays a pure leaf). Same convention as orbital.Vec3.
type Vec3 struct{ X, Y, Z float64 }

// CameraDirTop is the world-frame body-to-camera direction for
// the canvas's "top" view (looking down system Z-axis from +Z).
// Defined here so the tui orbit screen can hand the texture
// pipeline a stable camera direction without round-tripping
// through sim.ViewMode and avoiding an import cycle.
var (
	CameraDirTop    = Vec3{0, 0, +1}
	CameraDirBottom = Vec3{0, 0, -1}
	CameraDirRight  = Vec3{+1, 0, 0}
	CameraDirLeft   = Vec3{-1, 0, 0}
)

// SubObserverPointDeg returns the (lat, lon) on body b — in body-
// fixed degrees — that sits at the visible disk center for an
// observer at the world-frame direction camDir, at simTime.
//
// camDir is the unit vector pointing from the body to the camera
// in the world inertial frame; the canvas's "top" view passes
// CameraDirTop, etc. The orbit-flat view passes the active
// orbit-plane normal.
//
// primMerDir is an optional override for the body's prime
// meridian direction in the world frame. When non-zero, it
// supersedes the rotation-phase model — used for tidally-locked
// moons, where the prime meridian (lon=0) always points at the
// parent body. Caller passes the unit vector from the moon
// toward its parent at simTime; the function projects this onto
// the equatorial plane to get the body x-axis. When primMerDir
// is the zero vector, the function falls back to the inertial-
// frame rotation-phase model (correct for free bodies and for
// tidally-locked bodies whose parent isn't tracked here).
//
// The body's spin axis is modelled as lying in the world X-Z
// plane (azimuth 0 in the inertial frame): n = (sin(tilt), 0,
// cos(tilt)). v0.8.5.7+ replaces the v0.8.5 "always equator-on"
// lon0 formulation with full view-aware geometry. ViewTop on a
// tilted body now reveals polar regions; Uranus's 97° tilt makes
// it roll pole-on along its orbit; tidally-locked moons keep the
// same face pointed at the parent regardless of orbit phase.
func SubObserverPointDeg(b bodies.CelestialBody, simTime time.Time, camDir Vec3, primMerDir Vec3) (subLatDeg, subLonDeg float64) {
	camDir = normalize(camDir)
	// Body axis in world frame (picks up AxialTilt + AxialAzimuth).
	n := BodyRotationAxisWorld(b)

	// subLat: angle between camera direction and equatorial plane,
	// signed positive when camera is on the body's northern side.
	cz := dot(camDir, n)
	if cz > 1 {
		cz = 1
	} else if cz < -1 {
		cz = -1
	}
	subLatDeg = math.Asin(cz) * 180.0 / math.Pi

	// Body x-axis (lon=0 meridian) in world frame at simTime.
	// Two paths:
	//   1. Caller-supplied primMerDir → project onto equatorial
	//      plane (the supplied direction may have a component along
	//      the spin axis we need to discard). This is the correct
	//      model for tidally-locked bodies — primMerDir comes from
	//      the moon → parent direction, so the lon=0 meridian
	//      always points at the parent.
	//   2. Default → rotate the body's reference x-axis (projection
	//      of world +X onto the equatorial plane, fallback +Y for
	//      degenerate cases) by the rotation phase since
	//      rotationEpoch. Correct for free bodies; defensible (but
	//      inertial-frame-fixed) for tidally-locked bodies without
	//      parent info.
	var xt Vec3
	locked := primMerDirNonzero(primMerDir)
	if locked {
		dirN := normalize(primMerDir)
		proj := add(dirN, scale(n, -dot(dirN, n)))
		if dot(proj, proj) < 1e-12 {
			xt = bodyXAxisAtPhase(b, n, rotationPhaseRad(b, simTime))
		} else {
			xt = normalize(proj)
		}
	} else {
		xt = bodyXAxisAtPhase(b, n, rotationPhaseRad(b, simTime))
	}
	yt := cross(n, xt)

	// Sub-observer longitude is the angle between the camera
	// direction's projection onto the equatorial plane and the
	// body x-axis at time t.
	cx := dot(camDir, xt)
	cy := dot(camDir, yt)
	// v0.8.6+: pole-on degeneracy guard (defensive). When camDir is
	// exactly parallel to the spin axis — e.g. orbit-flat view over
	// a body-equatorial orbit if camDir lands on n with zero float
	// residue — cx and cy are both 0 and Go's atan2(0, 0) returns 0.
	// subLon would then be a constant (epoch offset only) and the
	// polar texture would show no rotation at all. Substitute a
	// phase-driven fallback in that exact-pole-on case so the
	// rendered polar view rotates with the body's spin period.
	//
	// In practice the orbit-flat case rarely lands on exact zero —
	// camDir comes from PerifocalBasis cross products with ε-level
	// residue, and once ElementsFromState's circular-orbit ω-snap
	// (kepler.go circularTol) keeps that residue stable per frame,
	// atan2(ε·cos(φ−γ), ε'·cos(φ−γ')) is itself smooth in φ. So this
	// guard is belt-and-braces — the actual fix for the
	// user-reported orbit-flat jitter is the ω-snap. Kept because
	// future code paths (e.g. an explicit polar-view mode) might
	// hand us a camDir that *is* exactly the spin axis.
	const poleOnTol = 1e-6 // |equatorial projection|² threshold
	if cx*cx+cy*cy < poleOnTol {
		// Fallback: project the body x-axis at epoch (x0) onto the
		// rotated equatorial basis (xt, yt). dot(x0, xt) = cos(phase),
		// dot(x0, yt) = -sin(phase), so atan2 returns -phase —
		// linearly advancing with simTime.
		x0, _ := BodyRingBasisWorld(b)
		cx = dot(x0, xt)
		cy = dot(x0, yt)
	}
	subLonDeg = math.Atan2(cy, cx) * 180.0 / math.Pi

	// Apply per-body epoch offset (post-rotation) so iconic features
	// land at the visible centre for the canonical reference view.
	// A caller-supplied prime meridian already is lon 0: no epoch offset.
	if !locked {
		subLonDeg = wrapDeg180(subLonDeg + epochOffsetDeg(b))
	}
	return subLatDeg, subLonDeg
}

// BodyAxesWorld is body b's own frame at simTime as world unit vectors: toward
// lon 0 on the equator, toward lon 90 E, and the north pole. A direction's place
// in it is the (lat, lon) SubObserverPointDeg gives it.
func BodyAxesWorld(b bodies.CelestialBody, simTime time.Time) (x, y, pole Vec3) {
	pole = BodyRotationAxisWorld(b)
	x = bodyXAxisAtPhase(b, pole, rotationPhaseRad(b, simTime)-epochOffsetDeg(b)*math.Pi/180)
	return x, cross(pole, x), pole
}

// bodyXAxisAtPhase returns the body x-axis (lon=0 meridian) in
// world frame for a given rotation phase θ — used when the caller
// hasn't supplied a primary-meridian direction. The reference
// x-axis at θ=0 is the projection of world +X onto the equatorial
// plane (or +Y when the axis is too close to +X to safely project
// from). It rotates counterclockwise around n at the body's
// sidereal rate (or orbital rate for tidally-locked).
func bodyXAxisAtPhase(b bodies.CelestialBody, n Vec3, phase float64) Vec3 {
	x0, _ := BodyRingBasisWorld(b)
	y0 := cross(n, x0)
	sP := math.Sin(phase)
	cP := math.Cos(phase)
	return add(scale(x0, cP), scale(y0, sP))
}

// primMerDirNonzero reports whether the supplied direction has
// non-trivial magnitude. Helper for the optional-arg pattern.
func primMerDirNonzero(v Vec3) bool {
	return v.X*v.X+v.Y*v.Y+v.Z*v.Z > 1e-12
}

// BodyRotationAxisWorld returns the body's spin axis as a unit
// vector in the world inertial frame, derived from AxialTilt and
// AxialAzimuth. The axis is
//
//	n = (sin(tilt)·cos(azimuth), sin(tilt)·sin(azimuth), cos(tilt))
//
// where tilt is the obliquity to the world Z-axis (orbital-plane
// normal) and azimuth is the longitude of the axis's projection
// onto the X-Y plane. With AxialAzimuth = 0 (the default for all
// bodies populated through v0.8.5.7) this collapses to the
// X-Z-plane convention `(sin(tilt), 0, cos(tilt))` the earlier
// v0.8.5.7 work used.
func BodyRotationAxisWorld(b bodies.CelestialBody) Vec3 {
	tiltRad := b.AxialTilt * math.Pi / 180.0
	azRad := b.AxialAzimuth * math.Pi / 180.0
	sinT := math.Sin(tiltRad)
	cosT := math.Cos(tiltRad)
	return Vec3{sinT * math.Cos(azRad), sinT * math.Sin(azRad), cosT}
}

// BodyRingBasisWorld returns two orthonormal basis vectors that
// span the body's equatorial plane (perpendicular to its spin
// axis), expressed in the world inertial frame. Caller can sample
// a circular ring as
//
//	ringPoint(θ) = R·(ê1·cos(θ) + ê2·sin(θ))
//
// and project each sample through the canvas to draw the ring as
// an ellipse that correctly foreshortens for the current view.
// Built directly from the spin-axis vector via Gram-Schmidt
// against world +X (or +Y when degenerate), so it picks up
// AxialAzimuth automatically. At AxialTilt = 90° aligned with
// world +X the convention degenerates and we fall back to
// (ê1, ê2) = (world +Y, world +Z).
func BodyRingBasisWorld(b bodies.CelestialBody) (Vec3, Vec3) {
	n := BodyRotationAxisWorld(b)
	// Pick a reference vector that's not parallel to n — world +X
	// works for almost every body; fall back to world +Y when the
	// spin axis is too close to +X (high-tilt + azimuth-0 bodies).
	ref := Vec3{1, 0, 0}
	if math.Abs(dot(n, ref)) > 0.999 {
		ref = Vec3{0, 1, 0}
	}
	// Gram-Schmidt: project ref onto equatorial plane and normalise.
	e1 := add(ref, scale(n, -dot(n, ref)))
	if dot(e1, e1) < 1e-12 {
		// Catastrophically degenerate (shouldn't happen given the
		// fallback above) — emit a sensible default so the ring
		// rendering doesn't crash on a NaN.
		return Vec3{0, 1, 0}, Vec3{0, 0, 1}
	}
	e1 = normalize(e1)
	e2 := cross(n, e1)
	return e1, e2
}

// rotationPhaseRad returns the body's spin angle (radians) at
// simTime, signed for prograde (+) / retrograde (-) rotation.
// Tidally-locked bodies use their orbital period.
func rotationPhaseRad(b bodies.CelestialBody, simTime time.Time) float64 {
	period := rotationPeriodSeconds(b)
	if period == 0 {
		return 0
	}
	dt := simTime.Sub(rotationEpoch).Seconds()
	return 2 * math.Pi * dt / period
}

// BodyFixedToWorld converts body-fixed (lat, lon) to a unit
// world-frame vector that points AT the (lat, lon) cell on body b
// at simTime. v0.11.2+ (ADR 0003): pure rotation about the body's
// physical spin axis (BodyRotationAxisWorld), view-independent.
//
// At simTime t the body-fixed basis in world coords is:
//
//	bodyX(t) = body lon=0, lat=0 meridian direction in world frame
//	bodyY(t) = body lon=+90, lat=0  (= cross(n, bodyX))
//	n       = BodyRotationAxisWorld(b)         (lon=any, lat=+90)
//
// (lat, lon) → world: cosφ·cosλ·bodyX + cosφ·sinλ·bodyY + sinφ·n.
//
// bodyX(t) is the world +X reference (or +Y when degenerate)
// rotated about n by (rotationPhase(t) − epochOffset). The
// per-body epochOffset is the offset between the body's lon=0
// meridian and the reference direction at rotationEpoch — chosen
// so iconic features land at the visible disk centre for the
// canonical reference view.
//
// Latitude in degrees north positive. Longitude in degrees east
// positive (real-Earth-style). Multiply the returned unit vector
// by primary radius for surface position.
//
// Pre-v0.11.2 this used a Snyder-at-ViewTop construction that
// rotated about world +Z instead of the physical spin axis,
// diverging from BodySpinOmegaWorld by the body's tilt (32.6° for
// Earth). See ADR 0003 for the full diagnosis and the alternatives
// considered.
func BodyFixedToWorld(b bodies.CelestialBody, latDeg, lonDeg float64, simTime time.Time) Vec3 {
	n := BodyRotationAxisWorld(b)
	phase := rotationPhaseRad(b, simTime)
	epochRad := epochOffsetDeg(b) * math.Pi / 180.0
	bodyX := bodyXAxisAtPhase(b, n, phase-epochRad)
	bodyY := cross(n, bodyX)

	phi := latDeg * math.Pi / 180.0
	lam := lonDeg * math.Pi / 180.0
	cP, sP := math.Cos(phi), math.Sin(phi)
	cL, sL := math.Cos(lam), math.Sin(lam)

	return add(add(scale(bodyX, cP*cL), scale(bodyY, cP*sL)), scale(n, sP))
}

// WorldToBodyFixed is the inverse of BodyFixedToWorld: given a unit
// world-frame vector representing a point on (or above) the body at
// simTime, recover the body-fixed (lat, lon) of that direction.
// v0.11.0+. v0.11.2+ (ADR 0003): rewritten alongside BodyFixedToWorld
// as a projection onto the body-fixed basis at simTime; view-
// independent.
//
// Caller is responsible for normalising the input (only the direction
// matters) and for computing altitude separately as |R| − mean radius.
//
// Algebra: BodyFixedToWorld writes v = cosφ·cosλ·bodyX + cosφ·sinλ·bodyY
// + sinφ·n with (bodyX, bodyY, n) orthonormal. So
//   sinφ        = v · n
//   cosφ·cosλ   = v · bodyX
//   cosφ·sinλ   = v · bodyY
//   λ           = atan2(v·bodyY, v·bodyX)
//
// Output longitude is wrapped to (-180, 180].
func WorldToBodyFixed(b bodies.CelestialBody, vWorld Vec3, simTime time.Time) (latDeg, lonDeg float64) {
	n := BodyRotationAxisWorld(b)
	phase := rotationPhaseRad(b, simTime)
	epochRad := epochOffsetDeg(b) * math.Pi / 180.0
	bodyX := bodyXAxisAtPhase(b, n, phase-epochRad)
	bodyY := cross(n, bodyX)

	sP := dot(vWorld, n)
	if sP > 1 {
		sP = 1
	} else if sP < -1 {
		sP = -1
	}
	phi := math.Asin(sP)
	lam := math.Atan2(dot(vWorld, bodyY), dot(vWorld, bodyX))

	latDeg = phi * 180.0 / math.Pi
	lonDeg = lam * 180.0 / math.Pi
	lonDeg = math.Mod(lonDeg+540, 360) - 180
	return latDeg, lonDeg
}

// BodySpinOmegaWorld returns the body's spin angular-velocity
// vector in the world frame: ω = (2π/period) · n_hat. Direction
// matches BodyRotationAxisWorld (tilted, picks up AxialTilt +
// AxialAzimuth). Returns the zero vector when the body has no
// rotation period set. v0.9.2+. Used by sim's launchpad spawn
// (surface co-rotation velocity = ω × r) and landed-craft
// integration (rotates R about the tilted axis per tick).
//
// v0.11.2+ (ADR 0003): physics.AtmosphereOmega returns the same
// vector — the renderer, integrator, and drag model all share one
// rotation convention. Pre-v0.11.2 the drag path used a Z-aligned
// approximation that diverged from this for tilted bodies.
func BodySpinOmegaWorld(b bodies.CelestialBody) Vec3 {
	period := rotationPeriodSeconds(b)
	if period == 0 {
		return Vec3{}
	}
	mag := 2 * math.Pi / period
	n := BodyRotationAxisWorld(b)
	return Vec3{X: mag * n.X, Y: mag * n.Y, Z: mag * n.Z}
}

// rotationPeriodSeconds picks the period that drives the body's
// visible face: orbital period for tidally-locked moons, sidereal
// rotation period otherwise. Returns 0 when neither is set.
func rotationPeriodSeconds(b bodies.CelestialBody) float64 {
	if b.TidallyLocked {
		return b.SideralOrbitSeconds()
	}
	return b.SideralRotationSeconds()
}

// wrapDeg180 wraps a longitude into (-180, 180] using the same
// convention as the per-body texture tables. Stable across very
// large positive or negative inputs (high-warp accumulation).
func wrapDeg180(deg float64) float64 {
	deg = math.Mod(deg, 360.0)
	if deg > 180 {
		deg -= 360
	} else if deg <= -180 {
		deg += 360
	}
	return deg
}

// Tiny vector helpers — kept package-local so the render package
// stays free of orbital imports.

func dot(a, b Vec3) float64 { return a.X*b.X + a.Y*b.Y + a.Z*b.Z }
func add(a, b Vec3) Vec3    { return Vec3{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func scale(a Vec3, s float64) Vec3 {
	return Vec3{a.X * s, a.Y * s, a.Z * s}
}
func cross(a, b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}
func normalize(v Vec3) Vec3 {
	n := math.Sqrt(v.X*v.X + v.Y*v.Y + v.Z*v.Z)
	if n < 1e-12 {
		return Vec3{0, 0, 1}
	}
	return Vec3{v.X / n, v.Y / n, v.Z / n}
}
