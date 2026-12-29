package spacecraft

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
)

// testEarth synthesises a minimal Earth-like body for tests that
// just need RadiusMeters / GravitationalParameter / SideralRotation.
func testEarth() bodies.CelestialBody {
	return bodies.CelestialBody{
		ID:              "earth",
		MeanRadius:      6371,                                    // km
		Mass:            bodies.Mass{Value: 5.972, Exponent: 24}, // kg
		SideralRotation: 23.9345,                                 // hours (sidereal day)
	}
}

// pitchAboutNorth is the review's WRONG pitch order (rotate about local
// north, after the heading steer), kept only so the order guards below can
// prove their inputs distinguish it from ApplyTrims.
func pitchAboutNorth(dir, r, spinAxis orbital.Vec3, pitchRad float64) orbital.Vec3 {
	east, up, _, ok := localHorizonFrame(r, spinAxis)
	if !ok || pitchRad == 0 {
		return dir
	}
	return leanAlong(dir, east, up, pitchRad)
}

// TestApplyHeadingTrimZeroIsNoop — zero offset (commanded heading ==
// due east) returns dir unchanged.
func TestApplyHeadingTrimZeroIsNoop(t *testing.T) {
	r := orbital.Vec3{X: 6.371e6}
	dir := orbital.Vec3{Y: 1}
	got := ApplyHeadingTrim(dir, r, orbital.Vec3{Z: 1}, 0)
	if got != dir {
		t.Errorf("zero heading offset altered dir: got %+v, want %+v", got, dir)
	}
}

// TestApplyHeadingTrimPoleIsNoop pins the pole no-op ApplyHeadingTrim
// inherits from the shared localHorizonFrame helper: at the pole (r
// parallel to spinAxis) east is undefined, so the rotation silently
// no-ops rather than dividing by zero, exactly like the pitch lean's
// own pole guard.
func TestApplyHeadingTrimPoleIsNoop(t *testing.T) {
	r := orbital.Vec3{Z: 6.371e6} // north pole, parallel to spinAxis.
	dir := orbital.Vec3{X: 1}
	got := ApplyHeadingTrim(dir, r, orbital.Vec3{Z: 1}, math.Pi/2)
	if got != dir {
		t.Errorf("pole heading trim altered dir: got %+v, want unchanged %+v", got, dir)
	}
}

// TestApplyHeadingTrimNorthOffsetTiltsToNorth and its south mirror below
// pin ApplyHeadingTrim's actual rotation direction, the same way
// TestBurnDirectionAppliesPitchTrim pins the pitch lean's. The
// inclination identity alone cannot: h_z = r×dir only picks up dir's
// EASTWARD component (sin β), so cos i = sin β · cos φ is provably
// insensitive to whether the north/south component rotates the right
// way — heading 000° and 180° both land on i = 90° by that formula
// regardless of which one a sign error swapped. At the equator on +X,
// this frame's north resolves to +Z (matching
// TestBurnDirectionAppliesPitchTrim's frame); commanding due north
// (offset -90° from east) must rotate the natural east direction (+Y)
// onto exactly +Z, not -Z.
func TestApplyHeadingTrimNorthOffsetTiltsToNorth(t *testing.T) {
	r := orbital.Vec3{X: 6.371e6}
	east := orbital.Vec3{Y: 1}
	got := ApplyHeadingTrim(east, r, orbital.Vec3{Z: 1}, -math.Pi/2) // commanded heading 000° (due north).
	if math.Abs(got.X) > 1e-9 || math.Abs(got.Y) > 1e-9 || math.Abs(got.Z-1) > 1e-9 {
		t.Errorf("heading 000° (offset -90° from due east): got %+v, want (0, 0, 1) (local north)", got)
	}
}

// TestApplyHeadingTrimSouthOffsetTiltsToSouth is the mirror: due south
// (offset +90°) must rotate east onto -Z, not +Z.
func TestApplyHeadingTrimSouthOffsetTiltsToSouth(t *testing.T) {
	r := orbital.Vec3{X: 6.371e6}
	east := orbital.Vec3{Y: 1}
	got := ApplyHeadingTrim(east, r, orbital.Vec3{Z: 1}, math.Pi/2) // commanded heading 180° (due south).
	if math.Abs(got.X) > 1e-9 || math.Abs(got.Y) > 1e-9 || math.Abs(got.Z+1) > 1e-9 {
		t.Errorf("heading 180° (offset +90° from due east): got %+v, want (0, 0, -1) (local south)", got)
	}
}

// TestApplyHeadingTrimInclinationIdentity pins ApplyHeadingTrim against
// the closed-form launch-azimuth identity cos(i) = sin(beta)*cos(phi):
// the inclination an ascent launched at compass bearing beta (000° =
// north, 090° = east, 180° = south, 270° = west) from geographic
// latitude phi reaches, given it harvests the planet's due-east
// surface-rotation velocity rotated onto the commanded heading. This
// is the identity ADR 0049 decision 8 and CONTEXT.md's Inclination
// Floor entry both cite; the 28.6° pad and the four headings (three
// plus the 270°/retrograde case) are the ADR's own worked examples.
//
// Expected inclinations are computed from the formula alone (sin/cos
// of beta and phi), independent of ApplyHeadingTrim. "got" is derived
// the same general way internal/orbital.ElementsFromState computes
// inclination from a state vector — cross r with the rotated
// direction and read the specific angular momentum's angle to the
// spin axis, h_z/|h| — rather than re-deriving sin(beta)*cos(phi) from
// the implementation's own components, which would prove nothing.
func TestApplyHeadingTrimInclinationIdentity(t *testing.T) {
	const padLatDeg = 28.6 // ADR 0049 decision 9/10's worked "28.6° pad" example.
	phi := padLatDeg * math.Pi / 180
	const radius = 6.371e6
	// On the pad's meridian (longitude 0, spinAxis = Z): up = r̂ =
	// (cos φ, 0, sin φ), so east = spinAxis × up resolves to exactly
	// (0, 1, 0) at any latitude on this meridian — the natural
	// due-east surface-rotation direction ApplyHeadingTrim rotates
	// away from.
	r := orbital.Vec3{X: math.Cos(phi) * radius, Z: math.Sin(phi) * radius}
	spinAxis := orbital.Vec3{Z: 1}
	east := orbital.Vec3{Y: 1}

	cases := []struct {
		name       string
		headingDeg float64 // commanded compass bearing (β).
	}{
		{"due east: the inclination floor", 90},
		{"due north: polar", 0},
		{"due south: polar", 180},
		{"due west (retrograde of due east)", 270},
	}
	const tolDeg = 1e-9
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			beta := c.headingDeg * math.Pi / 180
			wantIDeg := math.Acos(math.Sin(beta)*math.Cos(phi)) * 180 / math.Pi

			offset := beta - math.Pi/2 // ApplyHeadingTrim's offset-from-due-east parameter.
			dir := ApplyHeadingTrim(east, r, spinAxis, offset)

			h := r.Cross(dir)
			hNorm := h.Norm()
			if hNorm == 0 {
				t.Fatalf("degenerate angular momentum for heading %.0f°: dir=%+v", c.headingDeg, dir)
			}
			gotIDeg := math.Acos(h.Z/hNorm) * 180 / math.Pi

			if math.Abs(gotIDeg-wantIDeg) > tolDeg {
				t.Errorf("heading %.0f° from a %.1f° pad: inclination = %.10f°, want %.10f° (cos i = sin(%.0f°)·cos(%.1f°), tolerance %.0e°)",
					c.headingDeg, padLatDeg, gotIDeg, wantIDeg, c.headingDeg, padLatDeg, tolDeg)
			}
		})
	}
}

// TestBurnDirectionSurfacePrograde — once the craft has surface-
// relative velocity, BurnSurfacePrograde aligns to it.
func TestBurnDirectionSurfacePrograde(t *testing.T) {
	earth := testEarth()
	r := orbital.Vec3{X: earth.RadiusMeters()}
	v := orbital.Vec3{Y: 7800} // orbital-class east, in inertial frame
	s := &Spacecraft{Primary: earth}
	s.State.R = r
	s.State.V = v
	dir := s.BurnDirection(BurnSurfacePrograde)
	// v_surface = v - ω×r ≈ (0, 7335, 0). Direction = +Y.
	if math.Abs(dir.X) > 1e-6 || math.Abs(dir.Y-1) > 1e-6 || math.Abs(dir.Z) > 1e-6 {
		t.Errorf("surface prograde: got %+v, want ≈ (0, 1, 0)", dir)
	}
}

// TestBurnDirectionSurfaceProgradeAtRest — pre-launch, surface
// velocity is zero; surface prograde returns the zero vector so
// the burn no-ops until the player is moving.
func TestBurnDirectionSurfaceProgradeAtRest(t *testing.T) {
	earth := testEarth()
	r := orbital.Vec3{X: earth.RadiusMeters()}
	omega := physics.AtmosphereOmega(earth)
	v := omega.Cross(r) // exact surface co-rotation
	s := &Spacecraft{Primary: earth}
	s.State.R = r
	s.State.V = v
	dir := s.BurnDirection(BurnSurfacePrograde)
	if dir != (orbital.Vec3{}) {
		t.Errorf("surface prograde at rest: got %+v, want zero vector", dir)
	}
}

// TestBurnDirectionSurfaceRetrograde — flip of surface prograde.
func TestBurnDirectionSurfaceRetrograde(t *testing.T) {
	earth := testEarth()
	r := orbital.Vec3{X: earth.RadiusMeters()}
	v := orbital.Vec3{Y: 7800}
	s := &Spacecraft{Primary: earth}
	s.State.R = r
	s.State.V = v
	dir := s.BurnDirection(BurnSurfaceRetrograde)
	if math.Abs(dir.X) > 1e-6 || math.Abs(dir.Y-(-1)) > 1e-6 || math.Abs(dir.Z) > 1e-6 {
		t.Errorf("surface retrograde: got %+v, want ≈ (0, -1, 0)", dir)
	}
}

// TestBurnDirectionAppliesPitchTrim — trim feeds through any mode.
func TestBurnDirectionAppliesPitchTrim(t *testing.T) {
	earth := testEarth()
	r := orbital.Vec3{X: earth.RadiusMeters()}
	v := orbital.Vec3{Y: 100}
	s := &Spacecraft{Primary: earth}
	s.State.R = r
	s.State.V = v
	s.PitchTrim = 5 * math.Pi / 180
	got := s.BurnDirection(BurnRadialOut)
	// At the equator on +X, +5 deg east leans radial+ (X) toward east (+Y):
	// (cos 5, sin 5, 0). Analytic, so the oracle is not the code under test.
	want := orbital.Vec3{X: math.Cos(5 * math.Pi / 180), Y: math.Sin(5 * math.Pi / 180)}
	if math.Abs(got.X-want.X) > 1e-9 || math.Abs(got.Y-want.Y) > 1e-9 || math.Abs(got.Z-want.Z) > 1e-9 {
		t.Errorf("pitch trim on radial+: got %+v, want %+v", got, want)
	}
}

// TestBurnDirectionAppliesPitchBeforeHeading pins BurnDirectionWithTarget
// to ApplyTrims: steer to the heading, then lean in its plane. Item4-B
// review round 1 (findings 1-2) caught heading-then-pitch-about-north,
// which differs once the natural direction has both a radial and a
// horizontal component (an ascending BurnSurfacePrograde burn) and both
// trims are nonzero; the sanity check below keeps that input
// distinguishing. The name is historical: since 2026-10-09 pitch leans
// after the steer, in the heading's plane (see
// TestPitchTrimLeansAlongTheCommandedHeading for why).
func TestBurnDirectionAppliesPitchBeforeHeading(t *testing.T) {
	earth := testEarth()
	r := orbital.Vec3{X: earth.RadiusMeters()}
	v := orbital.Vec3{X: 100, Y: 8000} // climbing (radial) and moving east (surface-relative).
	s := &Spacecraft{Primary: earth}
	s.State.R = r
	s.State.V = v
	s.HeadingTrim = math.Pi // 180° offset from due east: commanded bearing 270° (west).
	s.PitchTrim = 10 * math.Pi / 180

	spinAxis := orbital.Vec3{Z: 1}
	omega := physics.AtmosphereOmega(earth)
	vSurf := v.Sub(omega.Cross(r))
	natural := vSurf.Scale(1 / vSurf.Norm())

	got := s.BurnDirection(BurnSurfacePrograde)

	headingFirst := pitchAboutNorth(ApplyHeadingTrim(natural, r, spinAxis, s.HeadingTrim), r, spinAxis, s.PitchTrim)
	want := ApplyTrims(natural, r, spinAxis, s.PitchTrim, s.HeadingTrim)

	if got.Sub(want).Norm() > 1e-9 {
		t.Errorf("BurnDirection = %+v, want ApplyTrims' %+v", got, want)
	}
	// Sanity: confirm this input distinguishes the review's wrong order,
	// so the assertion above is a real guard and not a coincidence.
	if headingFirst.Sub(want).Norm() < 1e-6 {
		t.Fatalf("test setup doesn't distinguish order: heading-then-pitch-about-north %+v ~= ApplyTrims %+v", headingFirst, want)
	}
}

// TestBurnDirectionRadialOutPitchThenHeadingSteersVertical is the
// vertical-hold case item4-B review finding 1 says every pre-existing
// test sat on the wrong side of: BurnRadialOut's natural direction is
// purely vertical (r̂, zero horizontal component), so the ORDER used
// to matter not at all under the shipped heading-before-pitch code
// (rotating a vertical vector about local up is an identity, so the
// heading pass silently vanished and pitch alone, about local north,
// always produced a due-east-plane tilt regardless of the commanded
// heading). Radial+ with PitchTrim=+10° and HeadingTrim=-90°
// (commanded bearing 000°, due north) must produce a thrust bearing of
// 000° at ~80° elevation, not 090°, the exact reproduction the review
// used.
func TestBurnDirectionRadialOutPitchThenHeadingSteersVertical(t *testing.T) {
	earth := testEarth()
	r := orbital.Vec3{X: earth.RadiusMeters()}
	s := &Spacecraft{Primary: earth}
	s.State.R = r
	// DirectionUnit's BurnRadialOut branch ignores V's direction (it
	// only uses r̂) but bails to the zero vector whenever V.Norm()==0,
	// so V must be nonzero even though its direction is irrelevant here.
	s.State.V = orbital.Vec3{Y: 1}
	s.PitchTrim = 10 * math.Pi / 180
	s.HeadingTrim = -math.Pi / 2 // commanded bearing 000° (due north).

	spinAxis := orbital.Vec3{Z: 1}
	east, up, north, ok := localHorizonFrame(r, spinAxis)
	if !ok {
		t.Fatal("setup: expected a defined local horizon frame")
	}

	got := s.BurnDirection(BurnRadialOut)

	e := got.X*east.X + got.Y*east.Y + got.Z*east.Z
	u := got.X*up.X + got.Y*up.Y + got.Z*up.Z
	n := got.X*north.X + got.Y*north.Y + got.Z*north.Z

	bearingDeg := math.Atan2(e, n) * 180 / math.Pi
	if bearingDeg < 0 {
		bearingDeg += 360
	}
	horizMag := math.Sqrt(e*e + n*n)
	elevDeg := math.Atan2(u, horizMag) * 180 / math.Pi

	if math.Abs(bearingDeg-0) > 1e-6 {
		t.Errorf("bearing = %.6f°, want 000° (due north); the shipped heading-before-pitch order would instead read 090° here (heading pass vanished on a vertical hold)", bearingDeg)
	}
	const wantElevDeg float64 = 80 // 90° (straight up) minus the 10° pitch trim.
	if math.Abs(elevDeg-wantElevDeg) > 1e-6 {
		t.Errorf("elevation = %.6f°, want %.0f°", elevDeg, wantElevDeg)
	}
}

// TestDirectionUnitTargetPrograde — target ahead in +Y, faster:
// KSP convention has target-prograde = unit(v_active − v_target),
// which here is −Y (active is the slower one).
func TestDirectionUnitTargetPrograde(t *testing.T) {
	rA := orbital.Vec3{X: 7e6}
	vA := orbital.Vec3{Y: 7500}
	rT := orbital.Vec3{X: 7e6, Y: 1000}
	vT := orbital.Vec3{Y: 7600}
	got := DirectionUnitTarget(BurnTargetPrograde, rA, vA, rT, vT)
	if math.Abs(got.X) > 1e-9 || math.Abs(got.Y-(-1)) > 1e-9 || math.Abs(got.Z) > 1e-9 {
		t.Errorf("target prograde: got %+v, want (0, -1, 0)", got)
	}
}

// TestDirectionUnitTargetRetrograde — flip of TargetPrograde: the
// closing / null-v_rel axis, unit(v_target − v_active) = +Y here.
func TestDirectionUnitTargetRetrograde(t *testing.T) {
	rA := orbital.Vec3{X: 7e6}
	vA := orbital.Vec3{Y: 7500}
	rT := orbital.Vec3{X: 7e6, Y: 1000}
	vT := orbital.Vec3{Y: 7600}
	got := DirectionUnitTarget(BurnTargetRetrograde, rA, vA, rT, vT)
	if math.Abs(got.X) > 1e-9 || math.Abs(got.Y-1) > 1e-9 || math.Abs(got.Z) > 1e-9 {
		t.Errorf("target retrograde: got %+v, want (0, 1, 0)", got)
	}
}

// TestDirectionUnitTargetPosition — target at +Y offset:
// r_target − r_active points +Y, so BurnTarget = +Y.
func TestDirectionUnitTargetPosition(t *testing.T) {
	rA := orbital.Vec3{X: 7e6}
	vA := orbital.Vec3{Y: 7500}
	rT := orbital.Vec3{X: 7e6, Y: 1000}
	vT := orbital.Vec3{Y: 7500}
	got := DirectionUnitTarget(BurnTarget, rA, vA, rT, vT)
	if math.Abs(got.X) > 1e-9 || math.Abs(got.Y-1) > 1e-9 || math.Abs(got.Z) > 1e-9 {
		t.Errorf("target position: got %+v, want (0, 1, 0)", got)
	}
}

// TestDirectionUnitAntiTarget — flip of BurnTarget.
func TestDirectionUnitAntiTarget(t *testing.T) {
	rA := orbital.Vec3{X: 7e6}
	vA := orbital.Vec3{Y: 7500}
	rT := orbital.Vec3{X: 7e6, Y: 1000}
	vT := orbital.Vec3{Y: 7500}
	got := DirectionUnitTarget(BurnAntiTarget, rA, vA, rT, vT)
	if math.Abs(got.X) > 1e-9 || math.Abs(got.Y-(-1)) > 1e-9 || math.Abs(got.Z) > 1e-9 {
		t.Errorf("anti-target: got %+v, want (0, -1, 0)", got)
	}
}

// TestDirectionUnitTargetCoVelocityDegrades — identical velocities
// collapse the relative-velocity vector to zero; BurnTargetPrograde
// returns zero so the burn no-ops (the caller's |v_rel| readout
// surfaces "already matched").
func TestDirectionUnitTargetCoVelocityDegrades(t *testing.T) {
	rA := orbital.Vec3{X: 7e6}
	vA := orbital.Vec3{Y: 7500}
	rT := orbital.Vec3{X: 7e6, Y: 1000}
	vT := orbital.Vec3{Y: 7500}
	got := DirectionUnitTarget(BurnTargetPrograde, rA, vA, rT, vT)
	if got != (orbital.Vec3{}) {
		t.Errorf("co-velocity TargetPrograde: got %+v, want zero", got)
	}
}

// TestDirectionUnitTargetFallsThroughToBaseModes — non-target modes
// passed to DirectionUnitTarget delegate to DirectionUnit so callers
// can use the target API uniformly.
func TestDirectionUnitTargetFallsThroughToBaseModes(t *testing.T) {
	rA := orbital.Vec3{X: 7e6}
	vA := orbital.Vec3{Y: 7500}
	rT := orbital.Vec3{X: 7e6, Y: 1000}
	vT := orbital.Vec3{Y: 7600}
	got := DirectionUnitTarget(BurnPrograde, rA, vA, rT, vT)
	want := DirectionUnit(BurnPrograde, rA, vA)
	if got != want {
		t.Errorf("non-target fallthrough: got %+v, want %+v", got, want)
	}
}

// TestHeadingInclinationDegMatchesIdentity: B2's HUD entry point
// (HeadingInclinationDeg) pins the exact same closed-form identity
// TestApplyHeadingTrimInclinationIdentity pins for ApplyHeadingTrim
// itself: cos(i) = sin(beta)*cos(phi), the 28.6° pad, the same four
// headings. "got" is independent of the closed form the same way,
// derived from HeadingOrbitNormal's h vector dotted with spinAxis, not
// a re-derivation of sin(beta)*cos(phi) from the implementation's own
// components. This is the entry point ADR 0049 decision 9/10's pad
// `incl:` row (and the item4-B captures at 090°/270°) route through, so
// it is pinned separately from the ApplyHeadingTrim-level identity test
// even though both ultimately rest on the same rotation.
func TestHeadingInclinationDegMatchesIdentity(t *testing.T) {
	const padLatDeg = 28.6
	phi := padLatDeg * math.Pi / 180
	const radius = 6.371e6
	r := orbital.Vec3{X: math.Cos(phi) * radius, Z: math.Sin(phi) * radius}
	spinAxis := orbital.Vec3{Z: 1}

	cases := []struct {
		name       string
		headingDeg float64
	}{
		{"due east: the inclination floor", 90},
		{"due north: polar", 0},
		{"due south: polar", 180},
		{"due west (retrograde of due east, the item4-B 270° capture)", 270},
	}
	const tolDeg = 1e-9
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			beta := c.headingDeg * math.Pi / 180
			wantIDeg := math.Acos(math.Sin(beta)*math.Cos(phi)) * 180 / math.Pi
			offset := beta - math.Pi/2

			gotIDeg, ok := HeadingInclinationDeg(r, spinAxis, offset)
			if !ok {
				t.Fatalf("heading %.0f°: HeadingInclinationDeg reported degenerate, want a value", c.headingDeg)
			}
			if math.Abs(gotIDeg-wantIDeg) > tolDeg {
				t.Errorf("heading %.0f° from a %.1f° pad: HeadingInclinationDeg = %.10f°, want %.10f° (cos i = sin(%.0f°)·cos(%.1f°))",
					c.headingDeg, padLatDeg, gotIDeg, wantIDeg, c.headingDeg, padLatDeg)
			}
		})
	}
}

// TestHeadingInclinationDegPoleIsDegenerate mirrors
// ApplyHeadingTrim's pole guard: at a pole, localHorizonFrame can't
// define east, so both HeadingOrbitNormal and HeadingInclinationDeg
// report ok=false rather than a misleading number.
func TestHeadingInclinationDegPoleIsDegenerate(t *testing.T) {
	pole := orbital.Vec3{Z: 6.371e6}
	spinAxis := orbital.Vec3{Z: 1}
	if _, ok := HeadingInclinationDeg(pole, spinAxis, math.Pi/4); ok {
		t.Error("expected HeadingInclinationDeg to report degenerate at a pole")
	}
	if _, ok := HeadingOrbitNormal(pole, spinAxis, math.Pi/4); ok {
		t.Error("expected HeadingOrbitNormal to report degenerate at a pole")
	}
}

// TestHeadingInclinationDegZeroSpinAxisIsDegenerate: a primary with
// no defined rotation axis (zero SpinAxis, e.g. a non-rotating body
// passed with the zero vector) has no equatorial reference to measure
// inclination against.
func TestHeadingInclinationDegZeroSpinAxisIsDegenerate(t *testing.T) {
	r := orbital.Vec3{X: 6.371e6}
	if _, ok := HeadingInclinationDeg(r, orbital.Vec3{}, math.Pi/4); ok {
		t.Error("expected HeadingInclinationDeg to report degenerate at a zero spin axis")
	}
}

// TestHeadingInclinationDegCapturePair pins the exact 090°/270° pair
// the item4-B captures read: 090° (due east, offset 0) at the pad
// floor, 270° (due west, retrograde of due east) at its complement.
//
// This is NOT the sign-swap sabotage witness, checked and rejected as
// one. A north/south rotation-direction sign flip in ApplyHeadingTrim
// (theta := headingOffsetRad instead of -headingOffsetRad, the exact
// bug B1's own sabotage round 2 tried) leaves this pair unchanged:
// offset=0 short-circuits ApplyHeadingTrim entirely (headingOffsetRad
// == 0 returns dir unmodified, no rotation math runs at all), and
// offset=+-pi is its own negation (sin(180°) == sin(-180°) == 0, so
// the rotation matrix a sign flip produces at 270° is identical either
// way): confirmed empirically by applying that exact sabotage and
// re-running this test, it stayed green. That sign risk is real but
// lives entirely inside ApplyHeadingTrim, which B1's own
// TestApplyHeadingTrimNorthOffsetTiltsToNorth /
// ...SouthOffsetTiltsToSouth already catch (both went red under the
// same sabotage). The {/} KEY-HANDLER sign, which key adds to
// HeadingTrim and which subtracts, is a different risk one layer up,
// in internal/tui/app.go, and is proven by
// TestHeadingTrimKeysNudgeTowardCorrectCompassDirection in that
// package (sabotaged by swapping the two case bodies; see that test's
// doc comment).
func TestHeadingInclinationDegCapturePair(t *testing.T) {
	const padLatDeg = 28.6
	phi := padLatDeg * math.Pi / 180
	const radius = 6.371e6
	r := orbital.Vec3{X: math.Cos(phi) * radius, Z: math.Sin(phi) * radius}
	spinAxis := orbital.Vec3{Z: 1}

	eastOffset := 0.0     // 090°, the floor.
	westOffset := math.Pi // 270°, retrograde of 090°.
	east, ok1 := HeadingInclinationDeg(r, spinAxis, eastOffset)
	west, ok2 := HeadingInclinationDeg(r, spinAxis, westOffset)
	if !ok1 || !ok2 {
		t.Fatalf("setup: expected both headings non-degenerate, got ok=%v/%v", ok1, ok2)
	}
	if math.Abs(east-28.6) > 0.05 {
		t.Errorf("090° inclination = %.4f°, want ≈28.6° (the pad floor)", east)
	}
	if math.Abs(west-151.4) > 0.05 {
		t.Errorf("270° inclination = %.4f°, want ≈151.4° (retrograde of the floor)", west)
	}
}

// TestApplyHeadingTrimVerticalDirectionNoOpNoNaN pins the still-
// degenerate case item4-B review finding 4 calls out explicitly: a
// direction with zero horizontal magnitude (BurnRadialOut with zero
// pitch trim, pointing straight up) has no compass bearing to aim at.
// ApplyHeadingTrim must leave it untouched, with no NaN or Inf leaking
// out, rather than trying to compute a meaningless azimuth. Checked at
// a nonzero heading offset so a naive implementation that normalises
// the horizontal component before scaling (dividing by a zero
// magnitude) would be caught here.
func TestApplyHeadingTrimVerticalDirectionNoOpNoNaN(t *testing.T) {
	r := orbital.Vec3{X: 6.371e6}
	up := orbital.Vec3{X: 1} // radial+, purely vertical at this position.
	got := ApplyHeadingTrim(up, r, orbital.Vec3{Z: 1}, math.Pi/2)
	if got != up {
		t.Errorf("vertical direction altered by heading trim: got %+v, want unchanged %+v", got, up)
	}
	if math.IsNaN(got.X) || math.IsNaN(got.Y) || math.IsNaN(got.Z) {
		t.Fatalf("heading trim on a vertical direction produced NaN: %+v", got)
	}
	if math.IsInf(got.X, 0) || math.IsInf(got.Y, 0) || math.IsInf(got.Z, 0) {
		t.Fatalf("heading trim on a vertical direction produced Inf: %+v", got)
	}
}

// TestApplyHeadingTrimConvergesAndHoldsAtCommandedBearing pins item4-B
// review finding 4 (maintainer ruling): HeadingTrim commands an
// ABSOLUTE bearing, so a direction already ON that bearing must be
// left unchanged (converged, not pushed further off by a standing
// offset). Direct unit-level check at the ApplyHeadingTrim layer,
// complementing TestBurnSurfaceProgradeHeadingConvergesAndHolds below,
// which drives the same claim through the full BurnSurfacePrograde
// mode.
func TestApplyHeadingTrimConvergesAndHoldsAtCommandedBearing(t *testing.T) {
	r := orbital.Vec3{X: 6.371e6}
	spinAxis := orbital.Vec3{Z: 1}
	east, _, north, ok := localHorizonFrame(r, spinAxis)
	if !ok {
		t.Fatal("setup: expected a defined local horizon frame")
	}

	const bearingDeg = 120.0
	betaRad := bearingDeg * math.Pi / 180
	dirAtBearing := east.Scale(math.Sin(betaRad)).Add(north.Scale(math.Cos(betaRad)))
	offset := betaRad - HeadingTrimDueEastRad // commanded bearing 120°.

	got := ApplyHeadingTrim(dirAtBearing, r, spinAxis, offset)
	if got.Sub(dirAtBearing).Norm() > 1e-9 {
		t.Errorf("direction already at the commanded bearing was moved: got %+v, want unchanged %+v", got, dirAtBearing)
	}
}

// TestBurnSurfaceProgradeHeadingConvergesAndHolds is the full-mode
// reproduction of item4-B review finding 4's own probe: a vessel
// already flying surface-prograde at bearing 120° with HeadingTrim
// commanding 120° (offset +30°) must hold at 120°, not be pushed to
// 150° by treating the offset as a standing relative rotation applied
// on top of the already-120°-bearing natural direction. The review's
// own reproduction (against the shipped relative-rotation
// ApplyHeadingTrim) read bearing=150.00 here; this test's sabotage
// below reproduces that exact number against the OLD algorithm before
// confirming the new one holds at 120.
func TestBurnSurfaceProgradeHeadingConvergesAndHolds(t *testing.T) {
	earth := testEarth()
	r := orbital.Vec3{X: earth.RadiusMeters()}
	omegaR := render.BodySpinOmegaWorld(earth)
	omega := orbital.Vec3{X: omegaR.X, Y: omegaR.Y, Z: omegaR.Z}
	axisR := render.BodyRotationAxisWorld(earth)
	spinAxis := orbital.Vec3{X: axisR.X, Y: axisR.Y, Z: axisR.Z}
	east, _, north, ok := localHorizonFrame(r, spinAxis)
	if !ok {
		t.Fatal("setup: expected a defined local horizon frame")
	}

	const bearingDeg = 120.0
	const speed = 1000.0
	betaRad := bearingDeg * math.Pi / 180
	vSurfDir := east.Scale(math.Sin(betaRad)).Add(north.Scale(math.Cos(betaRad)))
	vSurf := vSurfDir.Scale(speed)
	v := vSurf.Add(omega.Cross(r)) // so that V - ω×R == vSurf exactly, bearing 120°.

	s := &Spacecraft{Primary: earth}
	s.State.R = r
	s.State.V = v
	s.HeadingTrim = 30 * math.Pi / 180 // commanded bearing 120° (offset +30°).

	dir := s.BurnDirection(BurnSurfacePrograde)
	e := dir.X*east.X + dir.Y*east.Y + dir.Z*east.Z
	n := dir.X*north.X + dir.Y*north.Y + dir.Z*north.Z
	gotBearing := math.Atan2(e, n) * 180 / math.Pi
	if gotBearing < 0 {
		gotBearing += 360
	}

	if math.Abs(gotBearing-120) > 1e-6 {
		t.Errorf("bearing = %.6f°, want 120° (converged and held); a relative-offset implementation would instead read 150° here", gotBearing)
	}
}

// TestPitchTrimLeansAlongTheCommandedHeading pins what ←/→ do once the
// heading is trimmed off due east (Jason 2026-10-09, playtesting a 045°
// launch window: "I still launch and tip east with right arrow"): →
// leans the nose downrange, toward the commanded bearing, and ← leans it
// back, the opposite way, on both thrust paths (BurnDirection and the
// InstantSAS closure). Before the fix heading was a steer applied after
// pitch, so it re-aimed ←'s westward lean onto 045° as well: ← and →
// tipped the same way at any heading but 090°.
func TestPitchTrimLeansAlongTheCommandedHeading(t *testing.T) {
	earth := testEarth()
	mu := earth.GravitationalParameter()
	r := orbital.Vec3{X: earth.RadiusMeters()}
	spinAxis := orbital.Vec3{Z: 1}
	east, up, north, ok := localHorizonFrame(r, spinAxis)
	if !ok {
		t.Fatal("setup: expected a defined local horizon frame")
	}
	bearingElev := func(d orbital.Vec3) (float64, float64) {
		e := d.X*east.X + d.Y*east.Y + d.Z*east.Z
		u := d.X*up.X + d.Y*up.Y + d.Z*up.Z
		n := d.X*north.X + d.Y*north.Y + d.Z*north.Z
		b := math.Mod(math.Atan2(e, n)*180/math.Pi+360, 360)
		return b, math.Atan2(u, math.Hypot(e, n)) * 180 / math.Pi
	}
	for _, tc := range []struct {
		name               string
		headingDeg, pitchD float64
		wantBearing        float64
	}{
		{"due east, → leans east", 90, 10, 90},
		{"due east, ← leans west", 90, -10, 270},
		{"045°, → leans downrange", 45, 10, 45},
		{"045°, ← leans back", 45, -10, 225},
		{"270°, → leans downrange (west)", 270, 10, 270},
		{"270°, ← leans back (east)", 270, -10, 90},
	} {
		s := NewInLEO(earth) // a real engine, so the closure has thrust to aim.
		s.State.R = r
		s.State.V = orbital.Vec3{Y: 1} // radial-out ignores V's direction but needs it nonzero.
		s.HeadingTrim = (tc.headingDeg - 90) * math.Pi / 180
		s.PitchTrim = tc.pitchD * math.Pi / 180

		accel := s.ThrustAccelFnAtWithTarget(BurnRadialOut, mu, 1.0, orbital.Vec3{}, orbital.Vec3{})(r, s.State.V, 0)
		closure := accel.Sub(physics.Accel(r, mu))
		for path, d := range map[string]orbital.Vec3{"BurnDirection": s.BurnDirection(BurnRadialOut), "thrust closure": closure} {
			b, el := bearingElev(d)
			if math.Abs(math.Remainder(b-tc.wantBearing, 360)) > 1e-6 || math.Abs(el-80) > 1e-6 {
				t.Errorf("%s via %s: nose at %.1f° bearing, %.1f° elevation; want %.0f°, 80°", tc.name, path, b, el, tc.wantBearing)
			}
		}
	}
}

// TestPitchTrimNoseDownSign pins the up/down sense GUIDANCE's trim: reads
// (Jason 2026-10-09: "the trim should be up / down to reference if I am
// pointing my nose up or down in relation to prograde"): → lowers the nose
// against a hold that faces downrange (the pad's vertical hold, a prograde
// climb) and raises it against one facing back (a retrograde hold), and
// each sign is checked against the elevation ApplyTrims actually produces.
func TestPitchTrimNoseDownSign(t *testing.T) {
	r := orbital.Vec3{X: 6.4e6}
	spinAxis := orbital.Vec3{Z: 1}
	east, up, _, _ := localHorizonFrame(r, spinAxis)
	elev := func(d orbital.Vec3) float64 {
		u := d.X*up.X + d.Y*up.Y + d.Z*up.Z
		return math.Asin(u/d.Norm()) * 180 / math.Pi
	}
	climbEast := east.Scale(math.Cos(0.3)).Add(up.Scale(math.Sin(0.3)))
	for _, tc := range []struct {
		name       string
		hold       orbital.Vec3
		headingDeg float64
		want       float64
	}{
		{"pad, vertical hold", up, 90, +1},
		{"pad at 045°, vertical hold", up, 45, +1},
		{"prograde climbing east", climbEast, 90, +1},
		{"retrograde of an eastward descent", climbEast.Scale(-1), 90, -1},
		{"no hold yet (surface prograde standing still)", orbital.Vec3{}, 90, +1},
	} {
		off := (tc.headingDeg - 90) * math.Pi / 180
		got := PitchTrimNoseDownSign(tc.hold, r, spinAxis, off)
		if got != tc.want {
			t.Errorf("%s: sign %+.0f, want %+.0f", tc.name, got, tc.want)
		}
		if tc.hold.Norm() == 0 || tc.hold == up {
			continue // elevation can only fall from straight up; the sign there is by facing.
		}
		held := ApplyTrims(tc.hold, r, spinAxis, 0, off)
		trimmed := ApplyTrims(tc.hold, r, spinAxis, 5*math.Pi/180, off)
		if lowered := elev(trimmed) < elev(held); lowered != (tc.want > 0) {
			t.Errorf("%s: → moved the nose from %.1f° to %.1f° elevation, but the sign says %+.0f", tc.name, elev(held), elev(trimmed), tc.want)
		}
	}
}

// TestSeedHeadingTrim: in flight a zero heading takes the nose's bearing
// without moving the commanded direction (a westward back-lean turns the
// heading round and flips the lean); the pad, and a heading already set,
// are left alone.
func TestSeedHeadingTrim(t *testing.T) {
	earth := testEarth()
	lean := -75 * math.Pi / 180 // ← from due east: leaning west
	for _, tc := range []struct {
		name        string
		landed      bool
		heading     float64
		wantHeading float64 // offset from due east after the seed
		wantPitch   float64
	}{
		{"airborne west lean", false, 0, math.Pi, -lean},
		{"on the pad", true, 0, 0, lean},
		{"heading already set", false, 0.1, 0.1, lean},
	} {
		s := &Spacecraft{Primary: earth, Landed: tc.landed}
		s.State.R = orbital.Vec3{X: earth.RadiusMeters() + 10e3}
		s.State.V = orbital.Vec3{Y: -100}
		s.PitchTrim, s.HeadingTrim = lean, tc.heading
		before := s.BurnDirection(BurnRadialOut)
		s.CurrentAttitudeDir = before
		s.SeedHeadingTrim()
		if math.Abs(s.HeadingTrim-tc.wantHeading) > 1e-9 || math.Abs(s.PitchTrim-tc.wantPitch) > 1e-9 {
			t.Errorf("%s: heading %.4f pitch %.4f, want %.4f %.4f", tc.name, s.HeadingTrim, s.PitchTrim, tc.wantHeading, tc.wantPitch)
		}
		if d := s.BurnDirection(BurnRadialOut).Sub(before).Norm(); d > 1e-9 {
			t.Errorf("%s: seeding moved the commanded direction by %.2e", tc.name, d)
		}
	}
}

// #1130: under a SITE hold ← moves the nose the same way before and after the
// first ↑/↓ seeds the heading, flying east or west; other holds keep "back from
// the heading".
func TestNudgePitchTrimKeepsItsSenseUnderSite(t *testing.T) {
	earth := testEarth()
	for _, tc := range []struct {
		name  string
		mode  BurnMode
		noseE float64 // the hold's east component
		same  bool
	}{
		{"brake flying east", BurnSite, -1, true},
		{"brake flying west", BurnSite, 1, true},
		{"surface retrograde flying east", BurnSurfaceRetrograde, -1, false},
	} {
		s := &Spacecraft{Primary: earth, AttitudeMode: tc.mode}
		s.State.R = orbital.Vec3{X: earth.RadiusMeters() + 10e3}
		axis := render.BodyRotationAxisWorld(earth)
		east, up, _, _ := localHorizonFrame(s.State.R, orbital.Vec3{X: axis.X, Y: axis.Y, Z: axis.Z})
		omega := render.BodySpinOmegaWorld(earth)
		s.State.V = orbital.Vec3{X: omega.X, Y: omega.Y, Z: omega.Z}.Cross(s.State.R).Add(east.Scale(-1000 * tc.noseE))
		s.SiteDir = east.Scale(tc.noseE)
		elev := func() float64 { return s.BurnDirection(tc.mode).Unit().Dot(up) }
		press := func() float64 { a := elev(); s.NudgePitchTrim(-PitchTrimStepRad); return elev() - a }
		before := press()
		s.CurrentAttitudeDir = s.BurnDirection(tc.mode)
		s.SeedHeadingTrim()
		s.HeadingTrim -= HeadingTrimStepRad
		after := press()
		if math.Abs(before) < 1e-3 || math.Abs(after) < 1e-3 || (before*after > 0) != tc.same {
			t.Errorf("%s: ← moved the nose %+.3f, then %+.3f after ↑; same way = %v, want %v", tc.name, before, after, before*after > 0, tc.same)
		}
	}
	// The turned sense belongs to the SITE pair alone.
	s := &Spacecraft{Primary: earth, AttitudeMode: BurnSurfaceRetrograde, HeadingTrim: 1, SiteTrimBack: true}
	if s.NudgePitchTrim(0.1); s.PitchTrim != 0.1 {
		t.Errorf("another hold took the SITE sense: %v", s.PitchTrim)
	}
	s.State.R, s.HeadingTrim = orbital.Vec3{X: earth.RadiusMeters() + 10e3}, 0
	s.CurrentAttitudeDir = orbital.Vec3{Y: 1}
	if s.SeedHeadingTrim(); !s.SiteTrimBack {
		t.Error("a seed under another hold changed the SITE pair's sense")
	}
}
