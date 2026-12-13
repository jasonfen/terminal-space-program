package screens

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/planner"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// eccentricStateAtNu90 returns the (R, V) state of an eccentric orbit
// (periapsis rPeri, apoapsis rApo, gravitational parameter mu) at true
// anomaly 90°, given the orbit's periapsis direction pHat and its
// in-plane perpendicular qHat (= orbitNormal × pHat) — the standard
// perifocal parametrization R = r·Q̂, V = √(μ/p)·(−P̂ + e·Q̂) at ν=90°.
// Test-only helper so the two fixtures below don't hand-derive the same
// arithmetic twice.
func eccentricStateAtNu90(mu, rPeri, rApo float64, pHat, qHat orbital.Vec3) (r, v orbital.Vec3) {
	e := (rApo - rPeri) / (rApo + rPeri)
	p := rPeri * (1 + e) // semi-latus rectum
	vScale := math.Sqrt(mu / p)
	r = qHat.Scale(p)
	v = pHat.Scale(-vScale).Add(qHat.Scale(vScale * e))
	return r, v
}

// targetMarkerWorld builds a two-craft world (active idx0, target idx1)
// on distinct eccentric orbits around the same primary, each large
// enough to clear the minOrbitPixels zoom-skip. The two orbits differ in
// BOTH size and orientation (not just a 90° rotation of the same shape)
// so their Ap/Pe points and the ✕ closest-approach point don't land in
// the same rendered cell by geometric coincidence — mirrors
// TestApsisMarkersRenderAsUnifiedGlyphs' single-craft eccentric-orbit
// construction (orbit_markers_test.go), doubled for a craft target.
func targetMarkerWorld(t *testing.T) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.ViewMode = sim.ViewTilted // draws the orbit as an ellipse; Follow looks straight down it (ADR 0079)
	active := w.ActiveCraft()
	active.Landed = false
	mu := active.Primary.GravitationalParameter()
	primaryR := active.Primary.RadiusMeters()

	// Active: line of apsides along ±X.
	active.State.R, active.State.V = eccentricStateAtNu90(
		mu, primaryR+400e3, primaryR+4000e3,
		orbital.Vec3{X: 1}, orbital.Vec3{Y: 1},
	)

	if _, err := w.SpawnCraft(sim.SpawnSpec{AltitudeM: 500e3}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	target := w.Crafts[1]
	target.Landed = false
	target.Primary = active.Primary
	// Target: a differently-sized eccentric orbit, line of apsides along
	// ±Y (rotated 90° from the active craft's — qHat = orbitNormal(+Z) ×
	// pHat(0,1,0) = (-1,0,0)).
	target.State.R, target.State.V = eccentricStateAtNu90(
		mu, primaryR+900e3, primaryR+7000e3,
		orbital.Vec3{Y: 1}, orbital.Vec3{X: -1},
	)

	w.ActiveCraftIdx = 0
	w.SetTargetCraft(1)
	return w
}

// TestTargetApsisMarkersDimmerThanOwnApsis is the deliverable's brightness
// requirement (#346 §1.2): the targeted craft's Ap/Pe render dimmed
// (MarkerCounterfactual) while the active craft's own Ap/Pe stay bright
// (MarkerNominal) — both present, distinctly colored, via the same
// ADR 0020 state-encodes-brightness convention the SOI Pass
// counterfactual arc already uses (not a new styling invention).
func TestTargetApsisMarkersDimmerThanOwnApsis(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	w := targetMarkerWorld(t)

	v.Render(w, 0, 200, 60)

	ownApo := render.MarkerColor(render.MarkerApoapsis, render.MarkerNominal, "")
	ownPeri := render.MarkerColor(render.MarkerPeriapsis, render.MarkerNominal, "")
	targetApo := render.MarkerColor(render.MarkerApoapsis, render.MarkerCounterfactual, "")
	targetPeri := render.MarkerColor(render.MarkerPeriapsis, render.MarkerCounterfactual, "")

	if ownApo == targetApo || ownPeri == targetPeri {
		t.Fatalf("nominal and counterfactual marker colors must differ: apo %v vs %v, peri %v vs %v",
			ownApo, targetApo, ownPeri, targetPeri)
	}
	if got := v.canvas.CountOverlayColor(ownApo); got == 0 {
		t.Error("own craft's apoapsis did not render in the bright/nominal color")
	}
	if got := v.canvas.CountOverlayColor(ownPeri); got == 0 {
		t.Error("own craft's periapsis did not render in the bright/nominal color")
	}
	if got := v.canvas.CountOverlayColor(targetApo); got == 0 {
		t.Error("target's apoapsis did not render in the dimmed/counterfactual color")
	}
	if got := v.canvas.CountOverlayColor(targetPeri); got == 0 {
		t.Error("target's periapsis did not render in the dimmed/counterfactual color")
	}
}

// closestApproachTestWorld builds a two-craft world (active idx0, target
// idx1) on different-altitude circular LEO orbits sharing the active
// craft's primary — the default spawn geometry the sim package's own
// rendezvousTwoCraftWorld fixture uses for closest-approach tests. Unlike
// targetMarkerWorld's eccentric pair (tuned for well-separated Ap/Pe
// cells), this fixture's two craft pass close enough over the 4h horizon
// that the ✕ marker's two ends land several canvas cells apart at typical
// zoom — verified to hold at both 200×60 and 80×24 canvases.
func closestApproachTestWorld(t *testing.T) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if _, err := w.SpawnCraft(sim.SpawnSpec{AltitudeM: 600e3}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	w.ActiveCraftIdx = 0
	w.SetTargetCraft(1)
	return w
}

// TestClosestApproachMarkerRendersOnBothOrbits is deliverable #346 §1.1:
// the ✕ glyph must appear at least twice — once on the active craft's
// own orbit, once as its twin on the target's — when a craft target
// shares the active craft's primary.
func TestClosestApproachMarkerRendersOnBothOrbits(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	w := closestApproachTestWorld(t)

	out := v.Render(w, 0, 200, 60)
	glyph := render.MarkerGlyph(render.MarkerClosestApproach)
	if got := strings.Count(out, string(glyph)); got < 2 {
		t.Errorf("expected the ✕ marker at both ends of the encounter (>=2 occurrences), got %d in:\n%s", got, out)
	}
}

// TestClosestApproachMarkerAbsentWithoutTarget: no bound target means no
// defined encounter, so the ✕ marker must not appear at all — it's not a
// property of the active craft's own orbit alone.
func TestClosestApproachMarkerAbsentWithoutTarget(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}

	out := v.Render(w, 0, 200, 60)
	glyph := render.MarkerGlyph(render.MarkerClosestApproach)
	if strings.ContainsRune(out, glyph) {
		t.Errorf("✕ marker rendered with no target bound:\n%s", out)
	}
}

// TestClosestApproachMarkerAbsentCrossPrimary: a target on a different
// primary has no well-defined encounter in the active craft's frame
// (cross-SOI rendezvous is out of scope — CONTEXT.md's Rendezvous
// entry), so the ✕ marker must not appear.
func TestClosestApproachMarkerAbsentCrossPrimary(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	w := closestApproachTestWorld(t)
	sys := w.System()
	// Re-primary the target craft to any body that isn't the active
	// craft's primary.
	activePrimaryID := w.ActiveCraft().Primary.ID
	for _, b := range sys.Bodies {
		if b.ID != activePrimaryID {
			w.Crafts[1].Primary = b
			break
		}
	}

	out := v.Render(w, 0, 200, 60)
	glyph := render.MarkerGlyph(render.MarkerClosestApproach)
	if strings.ContainsRune(out, glyph) {
		t.Errorf("✕ marker rendered for a cross-primary target:\n%s", out)
	}
}

// tiltedPlaneWorld builds a two-craft world where the target orbits
// circularly in the primary's XY-plane and the active craft orbits the
// same circle tilted 30° about the +X axis — the line of nodes with the
// target's plane is exactly the X-axis (see the sim package's
// TestTargetPlaneNodePositions_TiltedAboutXAxis for the full derivation
// this mirrors at the screen level).
func tiltedPlaneWorld(t *testing.T) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	active := w.ActiveCraft()
	active.Landed = false
	mu := active.Primary.GravitationalParameter()
	const r = 6.771e6
	baseV := math.Sqrt(mu / r)

	if _, err := w.SpawnCraft(sim.SpawnSpec{AltitudeM: r - active.Primary.RadiusMeters()}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	target := w.Crafts[1]
	target.Landed = false
	target.Primary = active.Primary
	target.State.R = orbital.Vec3{X: r}
	target.State.V = orbital.Vec3{Y: baseV}

	preR := orbital.Vec3{Y: r}
	preV := orbital.Vec3{X: -baseV}
	theta := 30 * math.Pi / 180
	axis := orbital.Vec3{X: 1}
	rotate := func(v orbital.Vec3) orbital.Vec3 {
		cos, sin := math.Cos(theta), math.Sin(theta)
		return v.Scale(cos).Add(axis.Cross(v).Scale(sin)).Add(axis.Scale(axis.Dot(v) * (1 - cos)))
	}
	active.State.R = rotate(preR)
	active.State.V = rotate(preV)

	w.ActiveCraftIdx = 0
	w.SetTargetCraft(1)
	return w
}

// TestTargetPlaneNodesRenderDiamonds is deliverable #346 §1.3: the ◇/◆
// Ascending/Descending Node markers against the TARGET's plane must
// appear on the map when the two orbits are inclined relative to each
// other.
//
// Asserted via CountOverlayColor rather than a raw glyph search: '◇' is
// also used as a plain-text bullet for unrelated session-event chip rows
// (orbit_chip_builders.go — "joined" / "left" / "docked with" etc.), so a
// bare strings.ContainsRune check can pass for the wrong reason. The
// marker's pinned color (render.ColorMarkerAscendingNode /
// ColorMarkerDescendingNode via SetCellOverlayColored) is unique to the
// canvas glyph.
//
// Run at the roomy 200x60 canvas and at 80x24, the narrow-glyph size a
// past lesson flagged, so a cramped canvas can't silently drop the node
// markers (they need the tilted-plane fixture).
func TestTargetPlaneNodesRenderDiamonds(t *testing.T) {
	for _, size := range []struct{ w, h int }{{200, 60}, {80, 24}} {
		t.Run(fmt.Sprintf("%dx%d", size.w, size.h), func(t *testing.T) {
			v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
			v.Resize(size.w, size.h)
			w := tiltedPlaneWorld(t)

			v.Render(w, 0, size.w, size.h)
			anColor := render.MarkerColor(render.MarkerAscendingNode, render.MarkerNominal, "")
			dnColor := render.MarkerColor(render.MarkerDescendingNode, render.MarkerNominal, "")
			if got := v.canvas.CountOverlayColor(anColor); got == 0 {
				t.Error("ascending-node marker did not render")
			}
			if got := v.canvas.CountOverlayColor(dnColor); got == 0 {
				t.Error("descending-node marker did not render")
			}
		})
	}
}

// TestTargetPlaneNodesAbsentWhenCoplanar: two craft on the SAME orbital
// plane have no defined line of nodes, so neither ◇ nor ◆ should render.
func TestTargetPlaneNodesAbsentWhenCoplanar(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	active := w.ActiveCraft()
	if _, err := w.SpawnCraft(sim.SpawnSpec{AltitudeM: 500e3}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	target := w.Crafts[1]
	// Same orbital plane as the active craft (its own h axis), phase-
	// shifted 90° — coplanar, not identical, so it's still a distinct
	// craft target.
	h := active.State.R.Cross(active.State.V).Unit()
	angle := math.Pi / 2
	cos, sin := math.Cos(angle), math.Sin(angle)
	rotate := func(v orbital.Vec3) orbital.Vec3 {
		return v.Scale(cos).Add(h.Cross(v).Scale(sin)).Add(h.Scale(h.Dot(v) * (1 - cos)))
	}
	target.State.R = rotate(active.State.R)
	target.State.V = rotate(active.State.V)
	target.Primary = active.Primary

	w.ActiveCraftIdx = 0
	w.SetTargetCraft(1)

	v.Render(w, 0, 200, 60)
	anColor := render.MarkerColor(render.MarkerAscendingNode, render.MarkerNominal, "")
	dnColor := render.MarkerColor(render.MarkerDescendingNode, render.MarkerNominal, "")
	if got := v.canvas.CountOverlayColor(anColor); got != 0 {
		t.Errorf("ascending-node marker rendered for a coplanar target (no defined line of nodes), count=%d", got)
	}
	if got := v.canvas.CountOverlayColor(dnColor); got != 0 {
		t.Errorf("descending-node marker rendered for a coplanar target (no defined line of nodes), count=%d", got)
	}
}

// TestClosestApproachMarkerRendersAtNarrowCanvas and
// TestApsisMarkersRenderDimmedAtNarrowCanvas exercise the new marker
// kinds (✕, target Ap/Pe) at 80×24 — the terminal-minimum size a past
// lesson (project_v030/rendezvous fix cluster) flagged for narrow-glyph
// rendering — rather than only the roomy 200×60 canvas the other tests in
// this file use, so a cramped canvas / stride skip doesn't silently drop
// a marker kind at the sizes players actually run in.
func TestClosestApproachMarkerRendersAtNarrowCanvas(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(80, 24)
	w := closestApproachTestWorld(t)
	// This test is about marker glyph rendering at a narrow canvas, not
	// chip crowding: ADR 0051's eight instrument boxes (replacing the old
	// VESSEL/ATTITUDE/etc. chips) happen to land where this fixture's ✕
	// marker draws at 80x24, below the Design Size where they're allowed
	// to compact/drop. 2a has no per-box Settings id yet (slice 2b), so
	// declutter is the only lever available to clear every chip and
	// isolate what this test actually checks.
	v.SetDeclutter(true)

	out := v.Render(w, 0, 80, 24)
	caGlyph := render.MarkerGlyph(render.MarkerClosestApproach)
	if strings.Count(out, string(caGlyph)) < 2 {
		t.Errorf("expected both ✕ marker ends at 80x24, got render:\n%s", out)
	}
}

func TestApsisMarkersRenderDimmedAtNarrowCanvas(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(80, 24)
	w := targetMarkerWorld(t)

	v.Render(w, 0, 80, 24)
	targetApo := render.MarkerColor(render.MarkerApoapsis, render.MarkerCounterfactual, "")
	if got := v.canvas.CountOverlayColor(targetApo); got == 0 {
		t.Error("target apoapsis did not render dimmed at 80x24")
	}
}

// TestVesselWinsItsCellOverNodeMarker (#548 review line 122, B8 x B9): at
// the moment the vessel sits on a plane-crossing, the ◇/◆ marker landed on
// the vessel's own cell and overwrote its chevron. The vessel wins the cell.
func TestVesselWinsItsCellOverNodeMarker(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	v.blinkNow = func() time.Time { return time.UnixMilli(500) } // own-colour half of the blink
	w := inclinedCircularEarthOrbitCraft(t, 45, 500e3)
	w.ViewMode = sim.ViewTilted // draws the orbit as an ellipse; Follow looks straight down it (ADR 0079)
	for i, b := range w.System().Bodies {
		if b.ID == "moon" {
			w.SetTargetBody(i)
		}
	}
	c := w.ActiveCraft()
	vesselColor := render.ColorCraftMarker

	// Control: off the node, both markers and the vessel are drawn.
	v.Render(w, 0, 200, 60)
	an, dn, _ := markerCounts(v)
	if an == 0 || dn == 0 || v.canvas.CountOverlayColor(vesselColor) == 0 {
		t.Fatalf("control failed: AN=%d DN=%d vessel=%d", an, dn, v.canvas.CountOverlayColor(vesselColor))
	}

	// Park the vessel exactly on the ascending node, same plane and speed.
	anPos, _, hasAN, _ := w.TargetPlaneNodePositions()
	if !hasAN {
		t.Fatal("no ascending node")
	}
	h := c.State.R.Cross(c.State.V)
	speed := c.State.V.Norm()
	c.State.R = anPos.Sub(w.BodyPosition(c.Primary))
	c.State.V = h.Cross(c.State.R).Unit().Scale(speed)

	v.Render(w, 0, 200, 60)
	an, dn, _ = markerCounts(v)
	if v.canvas.CountOverlayColor(vesselColor) == 0 {
		t.Error("vessel glyph missing")
	}
	if an != 0 {
		t.Errorf("ascending-node marker overwrote the vessel on its own cell (AN=%d)", an)
	}
	if dn == 0 {
		t.Error("the other node marker vanished too")
	}
}

// TestClosestApproachMarkerAbsentWhenStillClosingAt4h: no ✕ at the search's
// far edge, where the "closest approach" is only the gap at 4 h.
func TestClosestApproachMarkerAbsentWhenStillClosingAt4h(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(200, 60)
	out := v.Render(stillClosingAt4hWorld(t), 0, 200, 60)
	if strings.ContainsRune(out, render.MarkerGlyph(render.MarkerClosestApproach)) {
		t.Errorf("✕ marker drawn at the 4 h search edge:\n%s", out)
	}
}

// #882: a targeted site's mark (⚑) wins its cell over the closest-approach ✕;
// the ✕ means nothing for a point on the ground. The fixture scans the site's
// longitude (west of the vessel: near side, off its own cell) until the ✕'s target end falls in the flag's cell at 140x40
// (the guard is vacuous if no longitude gets there, so that is asserted).
func TestSiteMarkWinsCellOverClosestApproachX(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(140, 40)
	w := moonSiteDescentWorld(t, false)
	c := w.ActiveCraft()
	site := &w.Sites[0]
	site.LatDeg = 0
	shared := 0
	for lon := -60.0; lon <= -10; lon += 0.05 { // west of the vessel: near side, clear of its own cell
		site.LonDeg = lon
		out := v.Render(w, 0, 140, 40)
		rT, vT, ok := w.TargetStateRelativeToActivePrimary()
		if !ok {
			t.Fatal("no target state")
		}
		_, _, _, posB, err := planner.NextClosestApproachPositions(
			orbital.Vec3State{R: c.State.R, V: c.State.V}, orbital.Vec3State{R: rT, V: vT},
			c.Primary.GravitationalParameter(), closestApproachHorizonSec)
		if err != nil {
			continue
		}
		sitePos, _, _ := w.SiteWorldPos(*site)
		if !v.canvas.SameCell(w.BodyPosition(c.Primary).Add(posB), sitePos) {
			continue
		}
		shared++
		px, py, _ := v.canvas.Project(sitePos)
		cell := []rune(ansi.Strip(strings.Split(v.canvas.String(), "\n")[py/4]))[px/2]
		if cell != '⚑' {
			t.Fatalf("lon %.2f: the flag's cell reads %q, want ⚑ (the ✕ hides it):\n%s", lon, cell, out)
		}
	}
	if shared == 0 {
		t.Fatal("no longitude put the ✕ under the flag; fixture does not reach the case")
	}
}
