package screens

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TestApsisMarkersRenderAsUnifiedGlyphs locks the ADR 0020 conversion:
// the live orbit's apoapsis/periapsis render as the ▲/▼ glyphs (via
// SetCellOverlayColored), not the retired FillDisk blobs.
func TestApsisMarkersRenderAsUnifiedGlyphs(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Landed = false
	mu := c.Primary.GravitationalParameter()
	primaryR := c.Primary.RadiusMeters()
	// A roomy eccentric orbit so both apsides project clear of the body
	// disk and above the minOrbitPixels zoom-skip, placed at periapsis.
	rPeri := primaryR + 400e3
	rApo := primaryR + 4000e3
	// Place the craft at true anomaly 90° (on the minor axis) with the
	// line of apsides along ±X, so the vessel glyph doesn't sit on top of
	// — and overdraw — either apsis marker cell.
	e := (rApo - rPeri) / (rApo + rPeri)
	p := rPeri * (1 + e) // semi-latus rectum
	vScale := math.Sqrt(mu / p)
	c.State.R.X, c.State.R.Y, c.State.R.Z = 0, p, 0
	c.State.V.X, c.State.V.Y, c.State.V.Z = -vScale, vScale*e, 0

	out := v.Render(w, 0, 200, 60)
	if !strings.ContainsRune(out, render.MarkerGlyph(render.MarkerApoapsis)) {
		t.Errorf("apoapsis glyph %q not found in orbit render", render.MarkerGlyph(render.MarkerApoapsis))
	}
	if !strings.ContainsRune(out, render.MarkerGlyph(render.MarkerPeriapsis)) {
		t.Errorf("periapsis glyph %q not found in orbit render", render.MarkerGlyph(render.MarkerPeriapsis))
	}
	// The vessel renders as the unified VesselGlyph (ADR 0020) — never a
	// marker shape, so it can't be confused with an apsis.
	vesselGlyph := []rune(spacecraft.VesselGlyph)[0]
	if !strings.ContainsRune(out, vesselGlyph) {
		t.Errorf("vessel glyph %q not found in orbit render", spacecraft.VesselGlyph)
	}
}

// TestManeuverMarkerRendersGlyphAndKeepsClickTag verifies that the
// maneuver marker is a single Δ glyph (ADR 0020) while still carrying the
// NodeIdx hit tag so a click on its cell resolves to the planted node.
func TestManeuverMarkerRendersGlyphAndKeepsClickTag(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	if c == nil {
		t.Fatal("expected an active craft from NewWorld")
	}
	c.Nodes = append(c.Nodes,
		spacecraft.ManeuverNode{DV: 100, TriggerTime: w.Clock.SimTime.Add(15 * time.Minute)},
		spacecraft.ManeuverNode{DV: 100, TriggerTime: w.Clock.SimTime.Add(45 * time.Minute)},
	)

	out := v.Render(w, 0, 200, 60)
	if !strings.ContainsRune(out, render.MarkerGlyph(render.MarkerManeuver)) {
		t.Errorf("maneuver glyph %q not found in orbit render", render.MarkerGlyph(render.MarkerManeuver))
	}
	// Click tag preserved (same assertion path HitHudNode routes through).
	if countNodeTaggedCells(v) == 0 {
		t.Error("maneuver markers carry no NodeIdx hit tag — node clicks would not resolve")
	}
}

// fallingMoonView parks the active craft in an equatorial ellipse round the
// Moon (periapsis perigeeM above the surface, negative = under it, apoapsis
// 1500 km up), at apoapsis so the vessel is well above the ground, and renders the map from above where the Moon is a disk and every
// ground-level point projects onto its rim.
func fallingMoonView(t *testing.T, periM float64) (v *OrbitView, w *sim.World, out string, moon bodies.CelestialBody, el orbital.Elements) {
	t.Helper()
	v = newSOIPassTestView()
	var err error
	if w, err = sim.NewWorld(); err != nil {
		t.Fatal(err)
	}
	_, moon, _ = setupHyperbolicInMoonSOI(t, w)
	mu := moon.GravitationalParameter()
	rp, ra := moon.RadiusMeters()+periM, moon.RadiusMeters()+1500e3
	e := (ra - rp) / (ra + rp)
	p := rp * (1 + e)
	c := w.ActiveCraft()
	c.State.R = orbital.Vec3{X: -ra}
	c.State.V = orbital.Vec3{Y: -math.Sqrt(mu*p) / ra}
	w.ViewMode = sim.ViewTop
	out = v.Render(w, 0, 200, 60)
	return v, w, out, moon, orbital.ElementsFromState(c.State.R, c.State.V, mu)
}

// ownLineCellsInsideDisk counts the cells of the active vessel's own path whose
// centre lies inside the Moon's drawn disk by more than a cell: from above, an
// equatorial path there is under the ground.
func ownLineCellsInsideDisk(v *OrbitView, w *sim.World, moon bodies.CelestialBody) (inside, total int) {
	own := InspectRef{Kind: InspectVessel, CraftID: w.ActiveCraft().ID}.OwnerKey()
	cx, cy, _ := v.canvas.Project(w.BodyPosition(moon))
	rpx := moon.RadiusMeters() * v.canvas.Scale()
	for col := 0; col < v.canvas.Cols(); col++ {
		for row := 0; row < v.canvas.Rows(); row++ {
			tag := v.canvas.HitAt(col, row)
			if tag.Owner != own {
				continue
			}
			total++
			dx, dy := float64(col*2+1-cx), float64(row*4+2-cy)
			if math.Hypot(dx, dy) < rpx-4 {
				inside++
			}
		}
	}
	return inside, total
}

// TestFallingPathStopsAtGround (ADR 0078 decision 3): an ellipse whose
// periapsis is under the surface draws only down to the ground, ends in ⊗
// on the rim where the vessel would meet it, and a path that clears the
// ground (the other side of the boundary) has no ⊗ and keeps its whole
// ellipse.
func TestFallingPathStopsAtGround(t *testing.T) {
	impact := string(render.MarkerGlyph(render.MarkerImpact))
	peri := string(render.MarkerGlyph(render.MarkerPeriapsis))

	v, w, out, moon, el := fallingMoonView(t, -1500e3)
	if !strings.Contains(out, impact) {
		t.Fatalf("a path that meets the ground has no %s on the map", impact)
	}
	periAt := func(v *OrbitView, w *sim.World, out string, moon bodies.CelestialBody, el orbital.Elements) rune {
		px, py, _ := v.canvas.Project(w.BodyPosition(moon).Add(orbital.PositionAtTrueAnomaly(el, 0)))
		return []rune(strings.Split(ansi.Strip(out), "\n")[py/4+2])[px/2+1]
	}
	if got := periAt(v, w, out, moon, el); string(got) == peri {
		t.Errorf("the periapsis %s under the ground is still drawn", peri)
	}
	if in, total := ownLineCellsInsideDisk(v, w, moon); total == 0 || in != 0 {
		t.Errorf("own path: %d of %d cells run inside the Moon's disk, want none", in, total)
	}
	// the mark sits on the path's last drawn cell: the ground crossing.
	span := orbital.EllipseGroundSpan(el, moon.RadiusMeters())
	cross := w.BodyPosition(moon).Add(orbital.PositionAtTrueAnomaly(el, orbital.TrueAnomaly(span.To, el.E)))
	px, py, _ := v.canvas.Project(cross)
	rows := strings.Split(ansi.Strip(out), "\n")
	row := []rune(rows[py/4+2])
	if got := row[px/2+1]; string(got) != impact {
		t.Errorf("cell at the ground crossing reads %q, want %s", got, impact)
	}

	// boundary: periapsis a metre above the ground draws as before.
	v, w, out, moon, el = fallingMoonView(t, 1)
	if strings.Contains(out, impact) {
		t.Errorf("a path that clears the ground by 1 m has a %s", impact)
	}
	if in, total := ownLineCellsInsideDisk(v, w, moon); total == 0 || in != 0 {
		t.Errorf("grazing path: %d of %d cells inside the disk", in, total)
	}
	if got := periAt(v, w, out, moon, el); string(got) != peri {
		t.Errorf("a path that clears the ground lost its periapsis %s (cell reads %q)", peri, got)
	}
}

// TestPlannedLegAndEncounterEndAtGround: the planted deorbit burn's dashed
// leg stops at the ground in a ⊗ (and the plain 100 km circle shows none),
// and a foreign-body pass whose perilune is under the surface ends in a ⊗,
// not the red ⊕, dim while a node is planted.
func TestPlannedLegAndEncounterEndAtGround(t *testing.T) {
	impact := string(render.MarkerGlyph(render.MarkerImpact))
	v := newSOIPassTestView()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	_, moon, _ := setupHyperbolicInMoonSOI(t, w)
	c := w.ActiveCraft()
	rr := moon.RadiusMeters() + 100e3
	vc := math.Sqrt(moon.GravitationalParameter() / rr)
	c.State.R, c.State.V = orbital.Vec3{X: rr}, orbital.Vec3{Y: vc}
	w.ViewMode = sim.ViewTop
	if out := v.Render(w, 0, 200, 60); strings.Contains(out, impact) {
		t.Fatalf("a circular 100 km orbit already shows a %s", impact)
	}
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode: spacecraft.BurnRetrograde, DV: 700, TriggerTime: w.Clock.SimTime.Add(10 * time.Minute), PrimaryID: moon.ID,
	})
	out := v.Render(w, 0, 200, 60)
	if !strings.Contains(out, impact) {
		t.Errorf("a planted deorbit burn's leg has no %s where it meets the ground", impact)
		legs := w.PredictedLegs()
		t.Logf("DIAG legs=%d marks=%v predictCache.has=%v", len(legs), v.impactMarks, v.predictCache.has)
		for _, l := range v.predictCache.data.legs {
			t.Logf("DIAG leg hit=%v apo=%g segs=%d", l.hit, l.apoapsisM, len(l.segs))
			for _, sg := range l.segs {
				mn := math.Inf(1)
				for _, r := range sg.RelPoints {
					mn = math.Min(mn, r.Norm())
				}
				t.Logf("DIAG seg %s n=%d minR=%.3f moonR=%.3f", sg.PrimaryID, len(sg.RelPoints), mn, moon.RadiusMeters())
			}
		}
	}
}

// TestEncounterArcEndsAtGroundInDimImpact: a pass by another body whose perilune
// is under its surface ends in ⊗ on the map, bright with nothing planted and
// dim (the no-burn path) once a node is planted, and the red below-ground ⊕
// is gone.
func TestEncounterArcEndsAtGroundInDimImpact(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
	impact := string(render.MarkerGlyph(render.MarkerImpact))
	colorBefore := func(out string, c lipgloss.Color) bool {
		r, g, b := hexRGB(t, c)
		return strings.Contains(out, fmt.Sprintf("38;2;%d;%d;%dm%s", r, g, b, impact))
	}
	v := newSOIPassTestView()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	moonIdx := setupMoonCoast(t, w)
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: moonIdx}
	c := w.ActiveCraft()
	c.State.V = c.State.V.Scale(1.0002) // perilune 0.8e6 m: under the surface
	if p, ok := w.CounterfactualSOIPass(); !ok || !p.Impact {
		t.Fatalf("fixture: pass ok=%v impact=%v, want an impact", ok, p.Impact)
	}
	out := v.Render(w, 0, 200, 60)
	if !colorBefore(out, render.MarkerColor(render.MarkerImpact, render.MarkerNominal, "")) {
		t.Errorf("no bright %s ends the encounter arc", impact)
	}
	if strings.Contains(out, "38;2;255;"+"0;0m"+string(render.MarkerGlyph(render.MarkerPerilune))) {
		t.Errorf("the red below-ground perilune is still drawn")
	}
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode: spacecraft.BurnPrograde, DV: 0.01, TriggerTime: w.Clock.SimTime.Add(125 * time.Hour), PrimaryID: c.Primary.ID,
	})
	out = v.Render(w, 0, 200, 60)
	if !colorBefore(out, render.MarkerColor(render.MarkerImpact, render.MarkerCounterfactual, "")) {
		t.Errorf("the no-burn path's %s is not dim once a node is planted", impact)
	}
	if colorBefore(out, render.MarkerColor(render.MarkerImpact, render.MarkerNominal, "")) {
		t.Errorf("a bright %s is drawn on the no-burn path", impact)
	}
}

// TestFallingPathEndsAtDragImpactOnAWorldWithAir: round Earth the mark is the
// drag-included impact (World.ActiveImpactPoint) and the line is cut at the
// sample nearest it, so the last drawn cell touches the ⊗; F2 declutter keeps
// the mark like every other map marker.
func TestFallingPathEndsAtDragImpactOnAWorldWithAir(t *testing.T) {
	for _, periM := range []float64{-2000e3, 30e3} { // under the ground; above it but in the air
		fallingPathEndsAtDragImpact(t, periM)
	}
}

func fallingPathEndsAtDragImpact(t *testing.T, periM float64) {
	impact := string(render.MarkerGlyph(render.MarkerImpact))
	v := newSOIPassTestView()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	c.Landed, c.Nodes = false, nil
	R := c.Primary.RadiusMeters()
	rp, ra := R+periM, R+3000e3
	e := (ra - rp) / (ra + rp)
	p := rp * (1 + e)
	mu := c.Primary.GravitationalParameter()
	nu := 225 * math.Pi / 180 // inbound, ~10 minutes above the ground crossing
	r := p / (1 + e*math.Cos(nu))
	vr, vt := mu/math.Sqrt(mu*p)*e*math.Sin(nu), mu/math.Sqrt(mu*p)*(1+e*math.Cos(nu))
	c.State.R = orbital.Vec3{X: r * math.Cos(nu), Y: r * math.Sin(nu)}
	c.State.V = orbital.Vec3{X: vr*math.Cos(nu) - vt*math.Sin(nu), Y: vr*math.Sin(nu) + vt*math.Cos(nu)}
	w.ViewMode = sim.ViewTop
	if c.Primary.Atmosphere == nil {
		t.Skip("fixture primary has no atmosphere")
	}
	imp, ok := w.ActiveImpactPoint()
	if !ok {
		t.Fatalf("no drag-included impact for periapsis %.0f km", periM/1e3)
	}
	// The drawn window is a whole lap ending at the mark's anomaly (a closed
	// loop: no jump, nothing re-phased) when the Kepler path never touches the
	// ground, and its last point is within the ellipse's height over the ground
	// there of the mark: drag, not the line, accounts for that gap.
	el := orbital.ElementsFromState(c.State.R, c.State.V, mu)
	ea0, ea1, fallAt, falls := v.ownPathWindow(w, c, el, orbital.Vec3{})
	if !falls || fallAt != imp {
		t.Errorf("peri %.0f km: ownPathWindow falls=%v at %v, want the drag impact %v", periM/1e3, falls, fallAt, imp)
	}
	at := func(ea float64) orbital.Vec3 { return orbital.PositionAtTrueAnomaly(el, orbital.TrueAnomaly(ea, el.E)) }
	if periM > 0 {
		if math.Abs((ea1-ea0)-2*math.Pi) > 1e-9 || at(ea0).Sub(at(ea1)).Norm() > 1 {
			t.Errorf("peri %.0f km: window %.4f..%.4f is not one closed lap", periM/1e3, ea0, ea1)
		}
	}
	if gap := at(ea1).Sub(imp).Norm(); gap > 150e3 {
		t.Errorf("peri %.0f km: the path ends %.0f km from the mark", periM/1e3, gap/1e3)
	}
	for _, declutter := range []bool{false, true} {
		v.SetDeclutter(declutter)
		out := v.Render(w, 0, 200, 60)
		px, py, _ := v.canvas.Project(w.BodyPosition(c.Primary).Add(imp))
		row := []rune(strings.Split(ansi.Strip(out), "\n")[py/4+2])
		if got := row[px/2+1]; string(got) != impact {
			t.Errorf("peri %.0f km, declutter=%v: cell at the drag impact reads %q, want %s", periM/1e3, declutter, got, impact)
		}
		own := InspectRef{Kind: InspectVessel, CraftID: c.ID}.OwnerKey()
		touches := false
		for dc := -1; dc <= 1; dc++ {
			for dr := -1; dr <= 1; dr++ {
				touches = touches || v.canvas.HitAt(px/2+dc, py/4+dr).Owner == own
			}
		}
		if !touches {
			t.Errorf("peri %.0f km, declutter=%v: the path's last cell does not meet the %s", periM/1e3, declutter, impact)
		}
	}
}

// TestImpactMarkIsStampedOverNodeAndApproachMarks: a target-plane node ◇/◆
// in the cell where the path meets the ground does not hide the ⊗ (found live:
// a ◇ covered the ⊗ in the Tranquility Base deorbit capture). The target's
// plane is turned about the pole until the line of nodes passes through the
// crossing cell.
func TestImpactMarkIsStampedOverNodeAndApproachMarks(t *testing.T) {
	impact := string(render.MarkerGlyph(render.MarkerImpact))
	v, w, _, moon, el := fallingMoonView(t, -1500e3)
	span := orbital.EllipseGroundSpan(el, moon.RadiusMeters())
	cross := w.BodyPosition(moon).Add(orbital.PositionAtTrueAnomaly(el, orbital.TrueAnomaly(span.To, el.E)))
	if _, err := w.SpawnCraft(sim.SpawnSpec{AltitudeM: 100e3}); err != nil {
		t.Fatal(err)
	}
	target := w.Crafts[len(w.Crafts)-1]
	r := moon.RadiusMeters() + 400e3
	vc := math.Sqrt(moon.GravitationalParameter() / r)
	target.Landed, target.Primary = false, moon
	w.ActiveCraftIdx = 0
	w.SetTargetCraft(len(w.Crafts) - 1)
	z := orbital.Vec3{Z: 1}
	found := false
	for deg := 0; deg < 360 && !found; deg++ {
		phi := float64(deg) * math.Pi / 180
		a := orbital.Vec3{X: math.Cos(phi), Y: math.Sin(phi)}
		b := z.Cross(a).Scale(math.Cos(0.5)).Add(z.Scale(math.Sin(0.5)))
		target.State.R, target.State.V = a.Scale(r), b.Scale(vc)
		an, dn, hasAN, hasDN := w.TargetPlaneNodePositions()
		found = (hasAN && v.canvas.SameCell(an, cross)) || (hasDN && v.canvas.SameCell(dn, cross))
	}
	if !found {
		t.Fatal("fixture: no target plane puts a node in the ground-crossing cell")
	}
	out := v.Render(w, 0, 200, 60)
	px, py, _ := v.canvas.Project(cross)
	if got := []rune(strings.Split(ansi.Strip(out), "\n")[py/4+2])[px/2+1]; string(got) != impact {
		t.Errorf("the cell where the path meets the ground reads %q under a node marker, want %s", got, impact)
	}
}

// TestGroundMarkerVisibleOnTheEdgeOnRim: a ground point at depth 0 up to
// rounding (the rim, seen edge-on) is visible whichever side of 0 the rounding
// lands (amd64 and arm64 differ), a point well behind the body is not.
func TestGroundMarkerVisibleOnTheEdgeOnRim(t *testing.T) {
	v, w, _, moon, _ := fallingMoonView(t, -300e3) // ViewTop: depth axis is Z
	centre := w.BodyPosition(moon)
	R := moon.RadiusMeters()
	for _, dz := range []float64{0, 1e-9, -1e-9, -1e-3} {
		if !v.groundMarkerVisible(w, moon.ID, centre.Add(orbital.Vec3{X: R * 0.3, Y: R * 0.3, Z: dz})) {
			t.Errorf("a ground point %g m behind the edge-on plane is hidden", dz)
		}
	}
	if v.groundMarkerVisible(w, moon.ID, centre.Add(orbital.Vec3{X: R * 0.3, Y: R * 0.3, Z: -R * 0.9})) {
		t.Error("a ground point on the far side is shown")
	}
}
