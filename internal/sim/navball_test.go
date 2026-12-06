package sim

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

const navballEps = 1e-6

// vec3Eq returns true when two vectors agree to within navballEps in
// each component.
func vec3Eq(a, b orbital.Vec3) bool {
	return math.Abs(a.X-b.X) < navballEps &&
		math.Abs(a.Y-b.Y) < navballEps &&
		math.Abs(a.Z-b.Z) < navballEps
}

// TestNavballBasisOrthonormal checks the spawn-state LEO basis is
// orthonormal and right-handed: EX·EX = EY·EY = EZ·EZ = 1, off-
// diagonals zero, EZ = EX × EY.
func TestNavballBasisOrthonormal(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	basis, ok := w.NavballBasis()
	if !ok {
		t.Fatal("NavballBasis: ok=false on a fresh LEO craft")
	}
	for name, pair := range map[string][2]orbital.Vec3{
		"EX·EX": {basis.EX, basis.EX},
		"EY·EY": {basis.EY, basis.EY},
		"EZ·EZ": {basis.EZ, basis.EZ},
	} {
		if d := pair[0].Dot(pair[1]); math.Abs(d-1) > navballEps {
			t.Errorf("%s = %g, want 1", name, d)
		}
	}
	for name, pair := range map[string][2]orbital.Vec3{
		"EX·EY": {basis.EX, basis.EY},
		"EX·EZ": {basis.EX, basis.EZ},
		"EY·EZ": {basis.EY, basis.EZ},
	} {
		if d := pair[0].Dot(pair[1]); math.Abs(d) > navballEps {
			t.Errorf("%s = %g, want 0", name, d)
		}
	}
	cross := basis.EX.Cross(basis.EY)
	if !vec3Eq(cross, basis.EZ) {
		t.Errorf("EX × EY = %v, want EZ = %v", cross, basis.EZ)
	}
}

// TestNavballBasisOrbitMode checks NavOrbit is the local-horizon ball
// (KSP): EZ = local up r̂, EX = a horizontal axis (local north), and the
// basis does not depend on the velocity.
func TestNavballBasisOrbitMode(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavOrbit
	c := w.ActiveCraft()
	basis, ok := w.NavballBasis()
	if !ok {
		t.Fatal("NavballBasis: ok=false")
	}
	up := c.State.R.Scale(1 / c.State.R.Norm())
	if !vec3Eq(basis.EZ, up) {
		t.Errorf("EZ = %v, want local up %v", basis.EZ, up)
	}
	if d := basis.EX.Dot(up); math.Abs(d) > navballEps {
		t.Errorf("EX·up = %g, want 0 (EX is horizontal)", d)
	}
	c.State.V = c.State.V.Scale(-1)
	if flipped, _ := w.NavballBasis(); !vec3Eq(flipped.EX, basis.EX) || !vec3Eq(flipped.EZ, basis.EZ) {
		t.Errorf("basis moved when the velocity flipped: %v vs %v", flipped, basis)
	}
}

// TestNavballSubObserverProjectsCardinals checks the cardinal-axis
// projection on the local-horizon ball in NavOrbit, for the spawn-state
// (circular) LEO orbit: radial+ at the sky pole, radial- at the nadir,
// prograde / retrograde / normal± on the horizon (lat 0), retrograde
// antipodal to prograde in lon, normal± 90 deg of lon from prograde.
func TestNavballSubObserverProjectsCardinals(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	basis, ok := w.NavballBasis()
	if !ok {
		t.Fatal("NavballBasis: ok=false")
	}
	dir := func(m spacecraft.BurnMode) orbital.Vec3 {
		return spacecraft.DirectionUnit(m, c.State.R, c.State.V)
	}
	_, progLon := basis.SubObserver(dir(spacecraft.BurnPrograde))
	lonDiff := func(a, b float64) float64 { return math.Abs(wrapLonDeg(a - b)) }

	checks := []struct {
		name    string
		mode    spacecraft.BurnMode
		wantLat float64
		lonOff  float64 // |lon - prograde lon|; <0 = lon undefined (pole)
	}{
		{"prograde", spacecraft.BurnPrograde, 0, 0},
		{"retrograde", spacecraft.BurnRetrograde, 0, 180},
		{"normal+", spacecraft.BurnNormalPlus, 0, 90},
		{"normal-", spacecraft.BurnNormalMinus, 0, 90},
		{"radial+ (sky pole)", spacecraft.BurnRadialOut, 90, -1},
		{"radial- (nadir)", spacecraft.BurnRadialIn, -90, -1},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			lat, lon := basis.SubObserver(dir(tc.mode))
			if math.Abs(lat-tc.wantLat) > 1e-3 {
				t.Errorf("lat = %g, want %g", lat, tc.wantLat)
			}
			if tc.lonOff >= 0 && math.Abs(lonDiff(lon, progLon)-tc.lonOff) > 1e-3 {
				t.Errorf("lon %g is %g from prograde %g, want %g", lon, lonDiff(lon, progLon), progLon, tc.lonOff)
			}
		})
	}
	// normal+ and normal- sit on opposite sides of the horizon (antipodal lon).
	_, lonP := basis.SubObserver(dir(spacecraft.BurnNormalPlus))
	_, lonM := basis.SubObserver(dir(spacecraft.BurnNormalMinus))
	if math.Abs(lonDiff(lonP, lonM)-180) > 1e-3 {
		t.Errorf("normal+ and normal- lons %g, %g: want 180 apart", lonP, lonM)
	}
}

// TestNavballSubObserverNoseDirection: when the craft's AttitudeMode
// is BurnPrograde in NavOrbit, NavballSubObserver returns the horizon
// (lat 0) at the nose's own heading; the ball is the local horizon, not
// re-centred on prograde.
func TestNavballSubObserverNoseDirection(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavOrbit
	w.ActiveCraft().AttitudeMode = spacecraft.BurnPrograde
	lat, lon, ok := w.NavballSubObserver()
	if !ok {
		t.Fatal("NavballSubObserver: ok=false")
	}
	// Prograde in a circular orbit is on the horizon, at the heading the
	// readout gives (the ball's lon is the bearing: lon 0 is north,
	// lon +90 is east).
	pitch, hdg, _ := w.NavballNoseReading()
	if math.Abs(lat) > 1e-4 || math.Abs(lat-pitch) > 1e-4 || math.Abs(wrapLonDeg(lon-hdg)) > 1e-4 {
		t.Errorf("nose pointing prograde: ball (%g, %g), readout pitch %g hdg %g; want pitch 0 and lon = +hdg", lat, lon, pitch, hdg)
	}
}

// TestNavballSubObserverNoseRetrograde: when the craft holds
// retrograde, the nose maps to the horizon, 180 deg of lon from prograde.
func TestNavballSubObserverNoseRetrograde(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavOrbit
	w.ActiveCraft().AttitudeMode = spacecraft.BurnRetrograde
	lat, lon, ok := w.NavballSubObserver()
	if !ok {
		t.Fatal("NavballSubObserver: ok=false")
	}
	if math.Abs(lat) > 1e-4 {
		t.Errorf("retrograde lat = %g, want 0", lat)
	}
	w.ActiveCraft().AttitudeMode = spacecraft.BurnPrograde
	_, progLon, _ := w.NavballSubObserver()
	if d := math.Abs(wrapLonDeg(lon - progLon)); math.Abs(d-180) > 1e-4 {
		t.Errorf("retrograde lon %g is %g from prograde %g, want 180", lon, d, progLon)
	}
}

// TestNavballBasisDegenerateZeroV: the local-horizon basis needs no
// velocity, so a zero-velocity craft (launchpad spawn, a hover) still has
// one; only r = 0 has none.
func TestNavballBasisDegenerateZeroV(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.ActiveCraft().State.V = orbital.Vec3{}
	if _, ok := w.NavballBasis(); !ok {
		t.Error("NavballBasis: want ok=true for a zero-velocity craft (horizon basis)")
	}
	w.ActiveCraft().State.R = orbital.Vec3{}
	if _, ok := w.NavballBasis(); ok {
		t.Error("NavballBasis: want ok=false for r = 0")
	}
}

// TestNavballMarkersOrbitMode: a fresh LEO craft in NavOrbit produces
// six markers (prograde, retrograde, normal±, radial±) at the
// expected (lat, lon) cardinals.
func TestNavballMarkersOrbitMode(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavOrbit
	got := w.NavballMarkers()
	if len(got) != 6 {
		t.Fatalf("orbit-mode marker count = %d, want 6", len(got))
	}
	byGlyph := map[rune]int{}
	for i, m := range got {
		byGlyph[m.Glyph] = i
	}
	// Local-horizon ball: radial+ at the sky pole, radial- at the nadir,
	// the other four on the horizon (circular spawn orbit).
	checks := []struct {
		glyph   rune
		wantLat float64
	}{
		{NavballGlyphPrograde, 0},
		{NavballGlyphRetrograde, 0},
		{NavballGlyphNormalPlus, 0},
		{NavballGlyphNormalMinus, 0},
		{NavballGlyphRadialOut, 90},
		{NavballGlyphRadialIn, -90},
	}
	for _, c := range checks {
		idx, ok := byGlyph[c.glyph]
		if !ok {
			t.Errorf("missing marker glyph %c", c.glyph)
			continue
		}
		if m := got[idx]; math.Abs(m.LatDeg-c.wantLat) > 1e-3 {
			t.Errorf("%c lat = %g, want %g", c.glyph, m.LatDeg, c.wantLat)
		}
	}
	// retrograde is antipodal to prograde in lon.
	prog, retro := got[byGlyph[NavballGlyphPrograde]], got[byGlyph[NavballGlyphRetrograde]]
	if d := math.Abs(wrapLonDeg(retro.LonDeg - prog.LonDeg)); math.Abs(d-180) > 1e-3 {
		t.Errorf("retrograde lon %g is %g from prograde %g, want 180", retro.LonDeg, d, prog.LonDeg)
	}
}

// TestNavballMarkersTargetModeRadialSwapsToTarget: when a craft
// target is bound and NavMode is NavTarget, the marker set is still
// six cardinals — but the radial+ / radial- pair swaps to target /
// anti-target glyphs (◉ ◌) and points along the line-to-target
// instead of along the orbit-frame radial. This matches
// ResolveAttitudeIntent's NavTarget remap (radial keys → BurnTarget /
// BurnAntiTarget) so each navball glyph sits at the direction its
// axis key would aim.
func TestNavballMarkersTargetModeRadialSwapsToTarget(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	active := w.ActiveCraft()
	target := *active
	target.State.R = active.State.R.Add(orbital.Vec3{X: 1000, Y: 0, Z: 0})
	target.State.V = active.State.V.Add(orbital.Vec3{X: 0, Y: 1, Z: 0})
	target.Name = "target-test"
	target.ID = 0 // shallow copy inherited active's ID; mint a fresh one
	w.Crafts = append(w.Crafts, &target)
	w.stampCraftID(&target)
	w.Target.Kind = TargetCraft
	w.Target.CraftID = target.ID
	w.NavMode = NavTarget

	got := w.NavballMarkers()
	if len(got) != 6 {
		t.Fatalf("target-mode marker count = %d, want 6", len(got))
	}
	byGlyph := map[rune]render.NavballMarker{}
	for _, m := range got {
		byGlyph[m.Glyph] = m
	}
	if _, ok := byGlyph[NavballGlyphTarget]; !ok {
		t.Errorf("missing target glyph %c (radial+ swap)", NavballGlyphTarget)
	}
	if _, ok := byGlyph[NavballGlyphAntiTarget]; !ok {
		t.Errorf("missing anti-target glyph %c (radial- swap)", NavballGlyphAntiTarget)
	}
	// The radial-diamond glyphs should NOT be in target-mode output.
	if _, ok := byGlyph[NavballGlyphRadialOut]; ok {
		t.Errorf("orbit-frame radial+ glyph %c should not appear in target mode", NavballGlyphRadialOut)
	}
	if _, ok := byGlyph[NavballGlyphRadialIn]; ok {
		t.Errorf("orbit-frame radial- glyph %c should not appear in target mode", NavballGlyphRadialIn)
	}
}

// TestNavballMarkersTargetModeProgradeMatchesTargetVelocity: in
// NavTarget mode the prograde marker is the target-relative velocity
// direction, placed on the local-horizon ball: its latitude is that
// direction's elevation above the horizon.
func TestNavballMarkersTargetModeProgradeIsTargetRelative(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	active := w.ActiveCraft()
	target := *active
	target.State.R = active.State.R.Add(orbital.Vec3{X: 1000, Y: 0, Z: 0})
	target.State.V = active.State.V.Add(orbital.Vec3{X: 0, Y: 1, Z: 0})
	target.Name = "target-test"
	target.ID = 0 // shallow copy inherited active's ID; mint a fresh one
	w.Crafts = append(w.Crafts, &target)
	w.stampCraftID(&target)
	w.Target.Kind = TargetCraft
	w.Target.CraftID = target.ID
	w.NavMode = NavTarget

	for _, m := range w.NavballMarkers() {
		if m.Glyph != NavballGlyphPrograde {
			continue
		}
		// target V - active V = (0,1,0), so prograde = unit(v_active - v_target) = -Y.
		up := active.State.R.Scale(1 / active.State.R.Norm())
		want := math.Asin(-up.Y) * 180 / math.Pi
		if math.Abs(m.LatDeg-want) > 1e-4 {
			t.Errorf("target-mode prograde lat %g, want %g (elevation of -Y over the horizon)", m.LatDeg, want)
		}
		return
	}
	t.Errorf("missing prograde marker in target mode")
}

// TestNavballMarkersSurfaceModeLocalHorizon: NavSurface is a local-
// horizon sphere (sky pole = local up). Radial-out must read at the
// sky pole (lat +90), radial-in at the nadir (lat −90), and surface-
// prograde on the horizon band (lat ≈ 0) — not re-centred on prograde
// the way the pre-v0.10 orbital-normal-pole basis did. This is the
// "launching shows the sky, not the horizon" fix.
func TestNavballMarkersSurfaceModeLocalHorizon(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavSurface
	got := w.NavballMarkers()

	find := func(glyph rune) (render.NavballMarker, bool) {
		for _, m := range got {
			if m.Glyph == glyph {
				return m, true
			}
		}
		return render.NavballMarker{}, false
	}

	if m, ok := find(NavballGlyphRadialOut); !ok {
		t.Error("missing radial-out marker in surface mode")
	} else if math.Abs(m.LatDeg-90) > 1e-3 {
		t.Errorf("radial-out should sit at the sky pole (lat +90); got lat=%g", m.LatDeg)
	}

	if m, ok := find(NavballGlyphRadialIn); !ok {
		t.Error("missing radial-in marker in surface mode")
	} else if math.Abs(m.LatDeg+90) > 1e-3 {
		t.Errorf("radial-in should sit at the nadir (lat −90); got lat=%g", m.LatDeg)
	}

	if m, ok := find(NavballGlyphPrograde); !ok {
		t.Error("missing prograde marker in surface mode")
	} else if math.Abs(m.LatDeg) > 1.0 {
		t.Errorf("surface-prograde should ride the horizon (lat ≈ 0); got lat=%g", m.LatDeg)
	}
}

// TestNavballMarkersIncludeNode: a planted BurnPrograde node adds
// one extra marker (◎) to the cardinal set, projected to the same
// (lat, lon) as the prograde marker (same burn direction).
func TestNavballMarkersIncludeNode(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavOrbit
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode: spacecraft.BurnPrograde,
		DV:   100,
	})
	got := w.NavballMarkers()
	var node *render.NavballMarker
	for i := range got {
		if got[i].Glyph == NavballGlyphNode {
			node = &got[i]
			break
		}
	}
	if node == nil {
		t.Fatalf("expected node marker %c in output", NavballGlyphNode)
	}
	for _, m := range got {
		if m.Glyph == NavballGlyphPrograde &&
			(math.Abs(node.LatDeg-m.LatDeg) > 1e-4 || math.Abs(wrapLonDeg(node.LonDeg-m.LonDeg)) > 1e-4) {
			t.Errorf("BurnPrograde node (%g, %g) should sit on the prograde marker (%g, %g)", node.LatDeg, node.LonDeg, m.LatDeg, m.LonDeg)
		}
	}
}

// TestNavballMarkersSurfaceCompassTicks: in NavSurface mode the
// marker set includes four compass ticks (N / E / S / W) painted in
// the grid color, in addition to the cardinal SAS markers. NavOrbit
// mode produces no compass ticks.
func TestNavballMarkersSurfaceCompassTicks(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavSurface
	got := w.NavballMarkers()
	have := map[rune]bool{}
	for _, m := range got {
		have[m.Glyph] = true
	}
	for _, c := range []rune{'N', 'E', 'S', 'W'} {
		if !have[c] {
			t.Errorf("surface mode missing compass tick %c", c)
		}
	}

	// NavOrbit must not paint compass ticks.
	w.NavMode = NavOrbit
	for _, m := range w.NavballMarkers() {
		switch m.Glyph {
		case 'N', 'E', 'S', 'W':
			t.Errorf("orbit mode should not paint compass tick %c", m.Glyph)
		}
	}
}

// TestNavballMarkersStaleTargetNodeSkips: a target-relative node
// whose target binding is empty produces no direction (BurnDirection
// returns zero) and is silently skipped from the marker set.
func TestNavballMarkersStaleTargetNodeSkips(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavOrbit
	c := w.ActiveCraft()
	// Target node without a target bound at the world level — the
	// node's BurnDirectionWithTarget call will see zero rT, vT and
	// return zero. Marker is skipped.
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode: spacecraft.BurnTarget,
		DV:   50,
	})
	for _, m := range w.NavballMarkers() {
		if m.Glyph == NavballGlyphNode {
			t.Errorf("stale target-mode node should not produce marker; got %v", m)
		}
	}
}

// TestNavballMarkersDegenerateReturnsNil: r = 0 craft → no basis →
// nil markers (callers degrade to a static / blank navball).
func TestNavballMarkersDegenerateReturnsNil(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.ActiveCraft().State.R = orbital.Vec3{}
	if got := w.NavballMarkers(); got != nil {
		t.Errorf("degenerate basis should produce nil markers, got %d", len(got))
	}
}

// TestNavballBasisTargetMissingFallsBackToOrbit: NavTarget without a
// craft target has the same basis as NavOrbit (the ball is the local horizon in every mode) (per
// the same self-healing contract as ResolveAttitudeIntent + the SAS
// hold path).
func TestNavballBasisTargetMissingFallsBackToOrbit(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavTarget
	// No craft target set → reconcileNavMode hasn't been called yet,
	// but NavballBasis still has to handle the inconsistent state
	// without panicking and produce the orbit basis.
	w.Target.Kind = TargetNone
	basis, ok := w.NavballBasis()
	if !ok {
		t.Fatal("NavballBasis: ok=false despite NavOrbit fallback")
	}
	c := w.ActiveCraft()
	_ = c
	w.NavMode = NavOrbit
	if orbitBasis, _ := w.NavballBasis(); !vec3Eq(basis.EX, orbitBasis.EX) || !vec3Eq(basis.EZ, orbitBasis.EZ) {
		t.Errorf("basis %v, want the NavOrbit basis %v (the ball is the same in every mode)", basis, orbitBasis)
	}
}

// TestNavballBasisGhostTargetUnresolvedFallsBackToOrbit — #294 review
// round 3 finding H. A persisted NavTarget mode whose ghost ref hasn't
// (yet) re-latched — mid reconnect, or with no live session at all —
// resolves via HasRelativeTarget() to TargetGhost (which deliberately
// stays "relative" through a resolve gap; see HasRelativeTarget's own
// doc), so nav never demotes to NavOrbit above. But
// TargetStateRelativeToActivePrimary itself has nothing to show. The
// basis (the local horizon, the same in every mode) must stay defined here
// instead of returning ok=false and blanking the WHOLE navball — not just the
// target-relative markers — for as long as the gap lasts (indefinitely,
// for a solo-loaded save).
func TestNavballBasisGhostTargetUnresolvedFallsBackToOrbit(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavTarget
	w.SetTargetGhost("SHA256:peer", 99)
	w.Ghosts = nil // never latched — the reconnect / no-session case

	basis, ok := w.NavballBasis()
	if !ok {
		t.Fatal("NavballBasis: ok=false for an unresolved ghost target — want the horizon basis")
	}
	c := w.ActiveCraft()
	_ = c
	w.NavMode = NavOrbit
	if orbitBasis, _ := w.NavballBasis(); !vec3Eq(basis.EX, orbitBasis.EX) || !vec3Eq(basis.EZ, orbitBasis.EZ) {
		t.Errorf("basis %v, want the NavOrbit basis %v (the ball is the same in every mode)", basis, orbitBasis)
	}
}

// TestNavballBasisGhostTargetResolvesUsesTargetRelative — the flip
// side of the fallback above: once the ghost resolves, the basis goes
// back to target-relative prograde, proving the fallback is a hold, not
// a permanent demotion to orbit mode.
func TestNavballBasisGhostTargetResolvesUsesTargetRelative(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	w.NavMode = NavTarget
	w.SetTargetGhost("SHA256:peer", 99)
	// Ghost velocity (primary-relative, same frame as c.State.V here
	// since they share a primary) deliberately set to 2x the active
	// craft's own velocity, so target-relative dv = v - vT = -v: exactly
	// retrograde, unmistakably different from plain orbit prograde.
	w.Ghosts = []Ghost{{
		Owner: "SHA256:peer", CraftID: 99, PrimaryID: c.Primary.ID,
		Pos: w.BodyPosition(c.Primary).Add(c.State.R),
		Vel: c.State.V.Scale(2),
	}}

	basis, ok := w.NavballBasis()
	if !ok {
		t.Fatal("NavballBasis: ok=false for a resolved ghost target")
	}
	// The ball is the local horizon in every mode: same basis as ORBIT. The
	// target-relative prograde marker (dv = -v) sits antipodal to the orbit one.
	w.NavMode = NavOrbit
	orbitBasis, _ := w.NavballBasis()
	if !vec3Eq(basis.EX, orbitBasis.EX) || !vec3Eq(basis.EZ, orbitBasis.EZ) {
		t.Errorf("basis %v, want the NavOrbit basis %v", basis, orbitBasis)
	}
	pLat, pLon := basis.SubObserver(c.State.V.Scale(1 / c.State.V.Norm()))
	w.NavMode = NavTarget
	for _, m := range w.NavballMarkers() {
		if m.Glyph == NavballGlyphPrograde {
			if math.Abs(m.LatDeg+pLat) > 1e-4 || math.Abs(math.Abs(wrapLonDeg(m.LonDeg-pLon))-180) > 1e-4 {
				t.Errorf("target prograde (%g, %g), want the antipode of orbit prograde (%g, %g)", m.LatDeg, m.LonDeg, pLat, pLon)
			}
			return
		}
	}
	t.Error("no prograde marker once the ghost resolves")
}

// TestNavballMarkersUnresolvedGhostTargetSuppressesTargetRelative —
// review finding following #294 review finding H and the node-marker /
// nodeLeadActive resolve-ok guards from this same PR. NavballMarkers used
// to discard TargetStateRelativeToActivePrimary's ok, so an unresolved
// ghost target (bound via HasRelativeTarget — which deliberately stays
// "relative" through a resolve gap — but with nothing in the ghost slate
// to resolve against) fed zero (rT, vT) into BurnDirectionWithTarget. For
// BurnTarget that degrades to unit(0 − rA): a genuine unit vector
// pointing at the primary's centre, so the toward-target glyph drew
// confidently there while SAS (attitudeContext, which DOES check ok) was
// actually holding prograde — the glyph and the held attitude disagreed.
// The four target-relative cardinals (prograde/retrograde/radial±) must
// be suppressed entirely when the target doesn't resolve, matching
// NavballBasis's own fallback; normal+/- are target-independent and must
// still draw.
func TestNavballMarkersUnresolvedGhostTargetSuppressesTargetRelative(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavTarget
	w.SetTargetGhost("SHA256:peer", 99)
	w.Ghosts = nil // never latched — the reconnect / no-session case

	got := w.NavballMarkers()
	if got == nil {
		t.Fatal("NavballMarkers returned nil — want the orbit-fallback basis markers (normal+/-), not a blank navball")
	}
	byGlyph := map[rune]bool{}
	for _, m := range got {
		byGlyph[m.Glyph] = true
	}
	if byGlyph[NavballGlyphTarget] || byGlyph[NavballGlyphAntiTarget] {
		t.Errorf("target glyph present despite an unresolved target: %+v", got)
	}
	if byGlyph[NavballGlyphPrograde] || byGlyph[NavballGlyphRetrograde] {
		t.Errorf("prograde/retrograde marker present despite an unresolved target-relative NavMode: %+v", got)
	}
	if !byGlyph[NavballGlyphNormalPlus] || !byGlyph[NavballGlyphNormalMinus] {
		t.Errorf("target-independent normal+/- markers missing: %+v", got)
	}
	if len(got) != 2 {
		t.Errorf("marker count = %d, want 2 (normal+/- only): %+v", len(got), got)
	}
}

// TestNavballMarkersGhostTargetResolvesKeepsTargetRelative — the flip
// side: once the ghost resolves, the target-relative cardinals draw
// normally, proving the suppression above is a hold, not a permanent
// demotion.
func TestNavballMarkersGhostTargetResolvesKeepsTargetRelative(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	w.NavMode = NavTarget
	w.SetTargetGhost("SHA256:peer", 99)
	w.Ghosts = []Ghost{{
		Owner: "SHA256:peer", CraftID: 99, PrimaryID: c.Primary.ID,
		Pos: w.BodyPosition(c.Primary).Add(c.State.R).Add(orbital.Vec3{X: 1e6}),
		Vel: c.State.V.Scale(2),
	}}

	got := w.NavballMarkers()
	byGlyph := map[rune]bool{}
	for _, m := range got {
		byGlyph[m.Glyph] = true
	}
	if !byGlyph[NavballGlyphTarget] || !byGlyph[NavballGlyphAntiTarget] {
		t.Errorf("target/anti-target markers missing once the target resolves: %+v", got)
	}
	if len(got) != 6 {
		t.Errorf("marker count = %d, want 6 (all six cardinals) once the target resolves: %+v", len(got), got)
	}
}

// TestNavballMarkersFlagTheHeldOne: exactly the marker of the vessel's
// attitude hold is Held (the one that blinks on a rung); a hold with no
// marker (Inertial) holds none, and node markers never are. In NavTarget the
// hold's marker is the target-relative one.
func TestNavballMarkersFlagTheHeldOne(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.NavMode = NavOrbit
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{Mode: spacecraft.BurnPrograde, DV: 100})
	held := func() []rune {
		var g []rune
		for _, m := range w.NavballMarkers() {
			if m.Held {
				g = append(g, m.Glyph)
			}
		}
		return g
	}
	for mode, want := range map[spacecraft.BurnMode]rune{
		spacecraft.BurnPrograde:    NavballGlyphPrograde,
		spacecraft.BurnRetrograde:  NavballGlyphRetrograde,
		spacecraft.BurnNormalPlus:  NavballGlyphNormalPlus,
		spacecraft.BurnNormalMinus: NavballGlyphNormalMinus,
		spacecraft.BurnRadialOut:   NavballGlyphRadialOut,
		spacecraft.BurnRadialIn:    NavballGlyphRadialIn,
	} {
		c.AttitudeMode = mode
		if got := held(); len(got) != 1 || got[0] != want {
			t.Errorf("hold %v: held markers %q, want only %q", mode, string(got), string(want))
		}
	}
	c.AttitudeMode = spacecraft.BurnInertial
	if got := held(); len(got) != 0 {
		t.Errorf("Inertial hold has no marker, but %q is held", string(got))
	}
}

// TestNavballIsLocalHorizonInEveryMode (KSP model, #1082): the ball is the
// local horizon in ORBIT, TGT, PORT and SURF. The same nose gives the same
// (pitch, heading) sub-observer as NavballNoseReading, whatever the mode;
// radial-out reads pitch +90; in a circular orbit prograde and the orbit
// normal sit on the horizon (pitch 0).
func TestNavballIsLocalHorizonInEveryMode(t *testing.T) {
	w := portPairWorld(t)
	a := w.ActiveCraft()
	w.InstantSAS = false // the nose is CurrentAttitudeDir, not the hold
	up := a.State.R.Scale(1 / a.State.R.Norm())
	vUnit := a.State.V.Scale(1 / a.State.V.Norm())
	h := a.State.R.Cross(a.State.V)
	hUnit := h.Scale(1 / h.Norm())

	// pitch 0 and pitch 90 are the boundary cases; 30 and 60 are off them.
	noses := map[string]orbital.Vec3{
		"prograde": vUnit,
		"normal":   hUnit,
		"radial":   up,
		"30 up":    vUnit.Scale(math.Cos(math.Pi / 6)).Add(up.Scale(math.Sin(math.Pi / 6))),
		"60 down":  vUnit.Scale(math.Cos(math.Pi / 3)).Sub(up.Scale(math.Sin(math.Pi / 3))),
	}
	a.CurrentAttitudeDir = vUnit
	_, trackHdg, _ := w.NavballNoseReading()
	for _, mode := range []NavMode{NavOrbit, NavTarget, NavPort, NavSurface} {
		w.NavMode = mode
		for name, nose := range noses {
			a.CurrentAttitudeDir = nose
			lat, lon, ok := w.NavballSubObserver()
			if !ok {
				t.Fatalf("%v %s: no sub-observer", mode, name)
			}
			pitch, hdg, ok := w.NavballNoseReading()
			if !ok {
				t.Fatalf("%v %s: no reading", mode, name)
			}
			// 1e-4: at the pole asin turns amd64 FMA noise into 1e-6 degrees
			if math.Abs(lat-pitch) > 1e-4 {
				t.Errorf("%v %s: ball lat %g, readout pitch %g", mode, name, lat, pitch)
			}
			if lat < NavballPolePinDeg && math.Abs(wrapLonDeg(lon-hdg)) > 1e-6 {
				t.Errorf("%v %s: ball lon %g, readout hdg %g (want lon = +hdg)", mode, name, lon, hdg)
			}
			switch name {
			case "radial":
				// asin at the pole turns a 1e-12 float difference (amd64 FMA) into 1e-6 degrees
				if math.Abs(lat-90) > 1e-4 {
					t.Errorf("%v: radial-out reads pitch %g, want +90", mode, lat)
				}
				// the pole pin: the commanded heading on the pad (SURF), the
				// track heading elsewhere, so a radial-out climb along the
				// track does not turn the ball (review L4 F4); the readout's
				// heading agrees with the ball
				pin := trackHdg
				if mode == NavSurface {
					pin = wrapLonDeg((spacecraft.HeadingTrimDueEastRad + a.HeadingTrim) * 180 / math.Pi)
				}
				if math.Abs(wrapLonDeg(lon-pin)) > 1e-6 || math.Abs(wrapLonDeg(hdg-pin)) > 1e-6 {
					t.Errorf("%v: radial-out lon %g, readout hdg %g, want the pin %g", mode, lon, hdg, pin)
				}
			case "prograde", "normal":
				// the spawn orbit is circular: prograde and normal are horizontal
				if math.Abs(lat) > 1e-3 {
					t.Errorf("%v %s: pitch %g, want 0 on the horizon", mode, name, lat)
				}
			}
		}
	}
}
