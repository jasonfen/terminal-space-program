package screens

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// spawnLandedOnMoon spawns a Saturn V landed on the Moon — an airless
// body, so shouldShowLaunchHUD's Atmosphere==nil gate never fires and
// (pre-#375) the ORBIT chip / map ellipse took over instead of the
// LAUNCH chip, reading the co-rotation pseudo-orbit as a real one.
func spawnLandedOnMoon(t *testing.T, lat, lonOffset float64) (*sim.World, *spacecraft.Spacecraft) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{
		LoadoutID:       spacecraft.LoadoutSaturnVID,
		ParentBodyID:    "moon",
		Launchpad:       true,
		Latitude:        lat,
		LongitudeOffset: lonOffset,
	})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	if !c.Landed {
		t.Fatal("setup: launchpad spawn should set Landed=true")
	}
	if c.Primary.Atmosphere != nil {
		t.Fatalf("setup: Moon should have no atmosphere; got %+v", c.Primary.Atmosphere)
	}
	w.ViewMode = sim.ViewTilted // fixture predates the Follow default (ADR 0079)
	return w, c
}

// TestLandedActiveVesselDrawsNoEllipseOrApsisMarkers (#375, site
// orbit.go:1164): a Landed active vessel's (R, ω×R) state resolves
// through ElementsFromState to a valid-looking ellipse (periapsis a
// few metres from the Moon's centre) — the map must draw no needle
// and no ▲/▼ apsis markers for it, while still keeping the vessel
// glyph on the canvas.
//
// "Nothing is drawn" is vacuous by default; this test was verified to
// actually fail when the craftHasOrbit guard at orbit.go's active-craft
// orbitVisible line was sabotaged back to the pre-fix condition (see
// PR description).
func TestLandedActiveVesselDrawsNoEllipseOrApsisMarkers(t *testing.T) {
	v := NewOrbitView(chipTestTheme())
	v.Resize(80, 24)
	w, _ := spawnLandedOnMoon(t, 10, 0)

	v.Render(w, 0, 80, 24)

	if got := v.canvas.CountColor(render.ColorCurrentOrbit); got != 0 {
		t.Errorf("landed active vessel drew %d cell(s) of the current-orbit ellipse color, want 0", got)
	}
	apoColor := render.MarkerColor(render.MarkerApoapsis, render.MarkerNominal, "")
	periColor := render.MarkerColor(render.MarkerPeriapsis, render.MarkerNominal, "")
	if got := v.canvas.CountOverlayColor(apoColor); got != 0 {
		t.Errorf("landed active vessel drew %d apoapsis marker(s), want 0", got)
	}
	if got := v.canvas.CountOverlayColor(periColor); got != 0 {
		t.Errorf("landed active vessel drew %d periapsis marker(s), want 0", got)
	}
}

// TestLandedVesselKeepsGlyphAndInspectRegistration (#375 fix item 2):
// suppressing the ellipse/apsis markers must not take the vessel itself
// off the map — "Keep the glyph, the label, and inspect/click
// registration — the vessel is still there, it just has no track."
//
// The active-vessel test above uses lat 10°/lon 0°, which IsBehindBody
// occludes for the launch-anchored camera (confirmed by direct render:
// no glyph in the output at that lat/lon) — a happy accident for the
// ellipse-only test, but it means nothing exercises this half of the
// fix, and a glyph assertion added there would be vacuous by
// occlusion, not by a real guard. Lat 30°N is verified by direct render
// (every longitude at 30°N, and 60°N, all render the glyph — the
// anchor recenters on the vessel regardless of longitude) to be
// camera-facing, so the glyph assertion below is meaningful, and the
// ellipse/marker assertions repeated at the end of this test are the
// non-vacuous witness at THIS SAME lat/lon (see sabotage results in the
// PR description — reverting the craftHasOrbit guard at these
// coordinates still fails the ellipse/marker checks, and blanking the
// glyph draw still fails the glyph check).
// Rendered at the Design Size (ADR 0046/0051): at 80x24 (below the
// floor), ADR 0051's eight instrument boxes are wide enough to paint
// over the landed vessel's on-screen glyph position in this fixture's
// tight surface-facing camera framing.
func TestLandedVesselKeepsGlyphAndInspectRegistration(t *testing.T) {
	v := NewOrbitView(chipTestTheme())
	v.Resize(DesignWidth, DesignHeight)
	w, c := spawnLandedOnMoon(t, 30, 0) // 30°N — camera-facing, verified above

	out := v.Render(w, 0, DesignWidth, DesignHeight)

	vesselGlyph := []rune(spacecraft.VesselGlyph)[0]
	if !strings.ContainsRune(out, vesselGlyph) {
		t.Errorf("landed vessel glyph missing from render at a camera-facing lat/lon:\n%s", out)
	}

	// "The label" + "inspect/click registration": addInspectable records
	// both the [j]-cycle stop (with the name its flare chip would show)
	// and the click-resolution entry (drawnOwners) in one call, so a
	// vessel that vanished from either would vanish from both.
	wantRef := InspectRef{Kind: InspectVessel, CraftID: c.ID}
	found := false
	for _, it := range v.inspectables {
		if it.ref == wantRef {
			found = true
			if it.name != c.Name {
				t.Errorf("inspect entry name = %q, want %q", it.name, c.Name)
			}
		}
	}
	if !found {
		t.Errorf("landed vessel not registered in the inspect/[j] cycle at a camera-facing lat/lon")
	}
	if _, ok := v.drawnOwners[wantRef.OwnerKey()]; !ok {
		t.Errorf("landed vessel not registered for click resolution (drawnOwners) at a camera-facing lat/lon")
	}

	// Same guard as TestLandedActiveVesselDrawsNoEllipseOrApsisMarkers,
	// repeated at THIS lat/lon: still no ellipse, still no apsis markers.
	// Your orbit shares your vessel's yellow (2026-10-10), and since lines
	// and vessels win their cells over a body's disk the vessel's own dot
	// shows here (up to the 2x2 cells a 1-px disk can touch); an ellipse
	// would be dozens of cells.
	if got := v.canvas.CountColor(render.ColorCurrentOrbit); got > 4 {
		t.Errorf("landed vessel at camera-facing lat/lon drew %d cell(s) of the current-orbit ellipse color, want at most the vessel's own dot (4)", got)
	}
	apoColor := render.MarkerColor(render.MarkerApoapsis, render.MarkerNominal, "")
	periColor := render.MarkerColor(render.MarkerPeriapsis, render.MarkerNominal, "")
	if got := v.canvas.CountOverlayColor(apoColor); got != 0 {
		t.Errorf("landed vessel at camera-facing lat/lon drew %d apoapsis marker(s), want 0", got)
	}
	if got := v.canvas.CountOverlayColor(periColor); got != 0 {
		t.Errorf("landed vessel at camera-facing lat/lon drew %d periapsis marker(s), want 0", got)
	}
}

// TestLandedOtherVesselDrawsNoEllipse (#375, site orbit.go:1283): a
// second, non-active landed vessel on the same map must also draw no
// track — "every other landed vessel on the map draws its own needle"
// per the issue repro. The active vessel here has a real, visible
// orbit so the test also proves the guard is landed-specific, not a
// blanket "no ellipses" regression.
func TestLandedOtherVesselDrawsNoEllipse(t *testing.T) {
	v := NewOrbitView(chipTestTheme())
	v.Resize(80, 24)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	active := w.ActiveCraft()
	if active == nil {
		t.Fatal("expected an active craft from NewWorld")
	}
	active.Landed = false // active vessel has a real orbit (sanity anchor)

	// Same primary as the active craft (Earth, NewWorld's default LEO
	// seed) so the pseudo-orbit's scale actually lands in the visible
	// map/apoapsis-pixel-threshold range — a landed vessel on a
	// different body/primary wouldn't draw here regardless of the
	// Landed guard, which would make this assertion vacuous.
	other, err := w.SpawnCraft(sim.SpawnSpec{
		LoadoutID:       spacecraft.LoadoutSaturnVID,
		ParentBodyID:    active.Primary.ID,
		Launchpad:       true,
		Latitude:        -20,
		LongitudeOffset: 15,
	})
	if err != nil {
		t.Fatalf("SpawnCraft(other): %v", err)
	}
	if !other.Landed {
		t.Fatal("setup: other vessel should be Landed")
	}
	// A distinctive color unused elsewhere on the canvas, so the ellipse
	// count below can't be confused with dim UI chrome / RCS trails that
	// also default to render.ColorDim.
	const otherColor = lipgloss.Color("#123456")
	other.Color = string(otherColor)
	// SpawnCraft made `other` active; restore the real-orbit craft as
	// active so this exercises the "every OTHER landed vessel" path.
	w.ActiveCraftIdx = 0

	v.Render(w, 0, 80, 24)
	if got := v.canvas.CountColor(otherColor); got != 0 {
		t.Errorf("other landed vessel drew %d cell(s) of its own orbit color, want 0", got)
	}
}

// TestNavigationBoxShowsSurfaceFactsWhenLanded (#375, migrated from the
// retired ORBIT chip / buildLandedOrbitChip onto NAVIGATION): a Landed
// vessel on an airless body must not have its box vanish (a box that
// disappears reads as broken) and must not show Ap/Pe/period computed
// from the co-rotation pseudo-orbit — it shows the facts that ARE true
// on the ground instead. ADR 0051 decision 9 moves "body:"/"landed at:"
// onto NAVIGATION's own title (primary + "landed lat, lon") and renames
// "co-rotation:" to "speed:" (13d) rather than keeping them as rows, so
// this checks the title and the speed: cell instead of those labels.
func TestNavigationBoxShowsSurfaceFactsWhenLanded(t *testing.T) {
	v := NewOrbitView(chipTestTheme())
	v.Resize(80, 24)
	w, _ := spawnLandedOnMoon(t, 10, 0)

	lines := v.buildNavigationBox(w)
	if lines == nil {
		t.Fatal("NAVIGATION vanished for a landed vessel, want surface facts instead")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(lines[0], "Moon") || !strings.Contains(lines[0], "landed") {
		t.Errorf("NAVIGATION title missing the primary/landed-site badge: %q", lines[0])
	}
	for _, want := range []string{"altitude:", "speed:"} {
		if !strings.Contains(joined, want) {
			t.Errorf("landed NAVIGATION box missing %q:\n%s", want, joined)
		}
	}
	if regexp.MustCompile(`\bAp:\s+[0-9]`).MatchString(joined) || regexp.MustCompile(`\bPe:\s+[0-9-]`).MatchString(joined) || regexp.MustCompile(`period:\s+[0-9]`).MatchString(joined) {
		t.Errorf("landed NAVIGATION box still shows an orbital readout value, want dash cells instead:\n%s", joined)
	}
}

// TestTargetChipLandedTargetShowsNoApPe (#375, site
// orbit_chip_builders.go:1533): a landed TARGET keeps range / closing /
// rel speed (still meaningful relative-state math) but swaps its Ap/Pe/
// inclin. for the landing site, since those numbers came from the same
// co-rotation pseudo-orbit as the ORBIT chip's.
func TestTargetChipLandedTargetShowsNoApPe(t *testing.T) {
	v := NewOrbitView(chipTestTheme())
	v.Resize(80, 24)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	active := w.ActiveCraft()
	if active == nil {
		t.Fatal("expected an active craft from NewWorld")
	}
	active.Landed = false

	targetCraft, err := w.SpawnCraft(sim.SpawnSpec{
		LoadoutID:       spacecraft.LoadoutSaturnVID,
		ParentBodyID:    active.Primary.ID,
		Launchpad:       true,
		Latitude:        5,
		LongitudeOffset: 5,
	})
	if err != nil {
		t.Fatalf("SpawnCraft(target): %v", err)
	}
	if !targetCraft.Landed {
		t.Fatal("setup: target vessel should be Landed")
	}
	w.ActiveCraftIdx = 0 // restore the orbiting craft as active
	w.SetTargetCraft(1)  // target the landed vessel

	lines := v.buildTargetBox(w)
	if lines == nil {
		t.Fatal("TARGET box returned nil for a landed target")
	}
	joined := strings.Join(lines, "\n")
	// ADR 0051's flattened TARGET box has no "landed at:" cell to swap
	// in (the retired chip's own row for this branch, not reproduced,
	// its fixed 10-cell schema has no slot for it); Ap:/Pe:/incl: simply
	// dash for a landed target instead.
	// [^Δ]incl:, not \bincl:, so this doesn't false-match inside "Δincl:"
	// (Δ isn't a Go regexp \w character, so \b alone sits on both sides
	// of it), Δincl legitimately carries a real due-east value here.
	if regexp.MustCompile(`\bAp:\s+[0-9]`).MatchString(joined) || regexp.MustCompile(`\bPe:\s+[0-9-]`).MatchString(joined) || regexp.MustCompile(`[^Δ]incl:\s+[0-9]`).MatchString(joined) {
		t.Errorf("landed target's TARGET box still shows a real Ap/Pe/incl value, want dash cells:\n%s", joined)
	}
	for _, want := range []string{"range:", "rel:", "close:"} {
		if !strings.Contains(joined, want) {
			t.Errorf("landed target's TARGET box missing %q:\n%s", want, joined)
		}
	}
}

// TestLandedVesselNeverPrintsNegativeZero (#375 acceptance): the
// original bug's Ap/Pe/altitude sign-flipped between "0.0" and "-0.0"
// every tick because ω×R sits the craft exactly at the pseudo-orbit's
// apoapsis. A single-frame check can pass by luck (the flip is
// per-tick), so this drives 200 physics ticks and checks the ORBIT
// chip on every one of them.
func TestLandedVesselNeverPrintsNegativeZero(t *testing.T) {
	v := NewOrbitView(chipTestTheme())
	v.Resize(80, 24)
	w, _ := spawnLandedOnMoon(t, 10, 0)

	for i := 0; i < 200; i++ {
		w.Tick()
		lines := v.buildNavigationBox(w)
		for _, l := range lines {
			if strings.Contains(l, "-0.0") || strings.Contains(l, "-0 ") {
				t.Fatalf("tick %d: landed NAVIGATION box printed a negative zero: %q\nfull box:\n%s",
					i, l, strings.Join(lines, "\n"))
			}
		}
	}
}

// TestLandedTargetHasNoClosestApproachPrediction (#375 batched-review
// follow-up): craftHasOrbit correctly gates the TARGET chip's Ap/Pe and
// the map's ellipse/apsis markers, but closestApproachRows (the TCA/CA
// chip rows) and drawClosestApproachMarker (the map's ✕ marker) both
// feed the target's raw (R, V) straight into
// planner.NextClosestApproach(Positions) — bypassing craftHasOrbit
// entirely. For a landed target that Kepler-propagates the same
// co-rotation pseudo-orbit the rest of #375 suppresses and reports a
// TCA/CA pair (plus a ✕ on the map) for a phantom trajectory diving
// through the body.
//
// Range/closing/rel speed stay meaningful for a landed target (plain
// relative-state math, not propagation) so only the predicted-encounter
// rows and marker are gated — the chip must not blank those either.
//
// Same primary as the active craft (Earth) and the same camera-facing
// lat/lon pattern as TestLandedVesselKeepsGlyphAndInspectRegistration
// (30°N) — a different-primary or occluded target would make the
// marker assertion pass vacuously regardless of the guard, the same
// trap TestLandedOtherVesselDrawsNoEllipse hit on the first pass.
func TestLandedTargetHasNoClosestApproachPrediction(t *testing.T) {
	v := NewOrbitView(chipTestTheme())
	v.Resize(80, 24)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	active := w.ActiveCraft()
	if active == nil {
		t.Fatal("expected an active craft from NewWorld")
	}
	active.Landed = false

	target, err := w.SpawnCraft(sim.SpawnSpec{
		LoadoutID:       spacecraft.LoadoutSaturnVID,
		ParentBodyID:    active.Primary.ID, // same primary as the active craft
		Launchpad:       true,
		Latitude:        30, // camera-facing, per TestLandedVesselKeepsGlyphAndInspectRegistration
		LongitudeOffset: 0,
	})
	if err != nil {
		t.Fatalf("SpawnCraft(target): %v", err)
	}
	if !target.Landed {
		t.Fatal("setup: target vessel should be Landed")
	}
	w.ActiveCraftIdx = 0 // restore the orbiting craft as active
	w.SetTargetCraft(1)  // target the landed vessel

	lines := v.buildTargetBox(w)
	if lines == nil {
		t.Fatal("TARGET box returned nil for a landed target")
	}
	joined := strings.Join(lines, "\n")
	// a TCA: beside a (pass) cross is the next pass over the ground point (ADR 0078), not a propagated approach
	if (regexp.MustCompile(`\bTCA:\s+[0-9T]`).MatchString(joined) && !strings.Contains(joined, "(pass)")) || regexp.MustCompile(`\bapproach:\s+[0-9]`).MatchString(joined) {
		t.Errorf("landed target's TARGET box still shows a real TCA/approach value (a propagated closest-approach prediction), want dash cells:\n%s", joined)
	}
	for _, want := range []string{"range:", "rel:", "close:"} {
		if !strings.Contains(joined, want) {
			t.Errorf("landed target's TARGET box lost %q — only the propagated TCA/approach prediction should be gated, not the whole cell group:\n%s", want, joined)
		}
	}

	v.Render(w, 0, 80, 24)
	caColor := render.MarkerColor(render.MarkerClosestApproach, render.MarkerNominal, "")
	if got := v.canvas.CountOverlayColor(caColor); got != 0 {
		t.Errorf("landed target drew %d closest-approach ✕ marker(s), want 0 — the marker plots the same propagated pseudo-orbit as the chip rows", got)
	}
}

// The #375 item-6 fix this used to pin (TestFormatChipKmSnapsNegativeZero,
// pre-ADR-0049: the km formatter shared by the ORBIT/TARGET chips'
// altitude/Ap/Pe rows must never print a "-0.0" for a magnitude that
// rounds to zero at its display precision) now lives on internal/tui/
// readout's own TestDistance: formatChipKm is deleted, every screens/
// call site routes through readout.Distance instead, which snaps the
// same way at whichever ladder rung a value lands on (ADR 0049 stage A2).
