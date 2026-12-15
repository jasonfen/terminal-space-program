package screens

import (
	"math"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// Basic "render path doesn't panic and produces non-empty output" smoke test.
// Covers the critical integration that real tests (TTY-only) can't exercise:
// that Canvas.String()/Project()/HUD lipgloss panels compose into a real frame.
func TestOrbitViewRendersAllSystems(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	v.Resize(120, 40)

	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	for i := 0; i < len(w.Systems); i++ {
		out := v.Render(w, 0, 120, 40)
		if len(out) == 0 {
			t.Errorf("system %d (%s): empty render", i, w.System().Name)
		}
		if !strings.Contains(out, w.System().Name) {
			t.Errorf("system %d: expected system name %q in render", i, w.System().Name)
		}
		w.CycleSystem()
	}
}

// TestOrbitViewRendersWithNoActiveVessel: ending the flight of the
// last vessel empties the craft slate (ActiveCraft() == nil) and parks
// the camera on the body the vessel was orbiting. The orbit view must
// render that body-focused frame without panicking — regression for the
// nil-pointer crash where Render dereferenced ActiveCraft().ActiveBurn
// unconditionally (orbit.go burn-frozen-center check).
func TestOrbitViewRendersWithNoActiveVessel(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	v.Resize(120, 40)

	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// Crash + end-flight the only vessel so the slate empties.
	c := w.ActiveCraft()
	c.Crashed = true
	if !w.EndFlightActive() {
		t.Fatal("EndFlightActive: false on lone Crashed vessel; want true")
	}
	if w.ActiveCraft() != nil {
		t.Fatalf("precondition: ActiveCraft = %+v, want nil after end-flight", w.ActiveCraft())
	}
	// Must not panic, must produce a frame, and must show the system name.
	out := v.Render(w, 0, 120, 40)
	if len(out) == 0 {
		t.Error("empty render with no active vessel")
	}
	if !strings.Contains(out, w.System().Name) {
		t.Errorf("expected system name %q in vessel-less render", w.System().Name)
	}
}

// TestOrbitHUDRendersVesselAndPropellantSideBySide: at sufficiently
// wide terminals the VESSEL and PROPELLANT block headers share a row
// so the right-hand HUD doesn't get tall enough to push the layout
// off-screen. Below the threshold (v0.10.3+: half-column < 24 cols)
// the blocks fall back to stacked rendering. v0.7.5+ height-saving
// change; threshold bumped in v0.10.3+ to avoid content wrap.
// TestCanvasFullWidthAndCoreTelemetryBoxes: v0.13 playtest move, core
// telemetry left the right-hand column to become pinned canvas chips, so
// the canvas spans the full terminal width (less its 2-col border). ADR
// 0051 retires the single VESSEL chip (its identity content moves to the
// title bar / instrument boxes); the core telemetry it used to carry
// (fuel, mass, Δv) is PROPELLANT's now, and engine state is ENGINE's.
func TestCanvasFullWidthAndCoreTelemetryBoxes(t *testing.T) {
	v := NewOrbitView(Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	})
	v.Resize(240, 40)
	if got, want := v.canvas.Cols(), 240-2; got != want {
		t.Errorf("canvas width = %d, want %d (full width minus border)", got, want)
	}
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	engine := strings.Join(v.buildEngineBox(w), "\n")
	if !strings.Contains(engine, "ENGINE") {
		t.Errorf("ENGINE box missing its title:\n%s", engine)
	}
	propellant := strings.Join(v.buildPropellantBox(w), "\n")
	if !strings.Contains(propellant, "PROPELLANT") {
		t.Errorf("PROPELLANT box missing its title:\n%s", propellant)
	}
}

// TestNavigationBoxShowsApPeInAscentAndOrbit: ADR 0051 retires the
// SURFACE/ORBIT chip split (and its suppression logic) in favour of one
// NAVIGATION box whose Ap:/Pe:/period: cells read the live orbit in
// EVERY phase (decision 2: rows never come or go). A sub-orbital ascent
// arc and a stable circular orbit are both real ellipses, so both must
// show real Ap/Pe/period figures on the same NAVIGATION box, not a
// SURFACE-vs-ORBIT-vs-suppressed split.
func TestNavigationBoxShowsApPeInAscentAndOrbit(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	v.Resize(200, 60)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// Force a sub-orbital ascent arc (periapsis below the atmosphere) so
	// the ascent readouts show.
	c := w.ActiveCraft()
	c.Landed = false
	mu := c.Primary.GravitationalParameter()
	primaryR := c.Primary.RadiusMeters()
	rApo := primaryR + 250e3
	rPeri := primaryR - 100e3
	a := (rPeri + rApo) / 2
	vAtPeri := math.Sqrt(mu * (2/rPeri - 1/a))
	c.State.R.X, c.State.R.Y, c.State.R.Z = rPeri, 0, 0
	c.State.V.X, c.State.V.Y, c.State.V.Z = 0, vAtPeri, 0

	out := v.Render(w, 0, 200, 60)
	if !strings.Contains(out, "NAVIGATION") || !strings.Contains(out, "GUIDANCE") {
		t.Fatalf("expected the NAVIGATION and GUIDANCE boxes on screen during ascent.\nrender:\n%s", out)
	}
	if !strings.Contains(out, "Ap:") || !strings.Contains(out, "hold:") {
		t.Errorf("expected NAVIGATION's Ap: row and GUIDANCE's hold: row during ascent.\nrender:\n%s", out)
	}
	if !strings.Contains(out, "period:") {
		t.Errorf("expected NAVIGATION's period: row during a sub-orbital ascent too (decision 2: rows never come or go).\nrender:\n%s", out)
	}

	// Circularise into a stable 300 km orbit: the same NAVIGATION box,
	// same rows, now reading a stable ellipse instead of a sub-orbital
	// one (decision 2: nothing about the box itself changes with phase).
	rCirc := primaryR + 300e3
	vCirc := math.Sqrt(mu / rCirc)
	c.State.R.X, c.State.R.Y, c.State.R.Z = rCirc, 0, 0
	c.State.V.X, c.State.V.Y, c.State.V.Z = 0, vCirc, 0

	out = v.Render(w, 0, 200, 60)
	if !strings.Contains(out, "Ap:") {
		t.Errorf("expected NAVIGATION's apoapsis row in stable orbit.\nrender:\n%s", out)
	}
}

// TestNavigationBoxShowsApCountdownAndPeriod: NAVIGATION's Ap: cell
// carries a T- countdown to apoapsis alongside the altitude (folded onto
// one cell, decision 10/12, the retired ORBIT chip's separate apo:/
// peri: rows are gone, readout.LabelApo/LabelPeri no longer print).
// period: sits alongside it so a comsat placement can be tuned to a
// target period.
func TestNavigationBoxShowsApCountdownAndPeriod(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	v.Resize(200, 60)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Landed = false
	mu := c.Primary.GravitationalParameter()
	primaryR := c.Primary.RadiusMeters()
	// Eccentric orbit well clear of the atmosphere (so the LAUNCH chip
	// stays hidden and the ORBIT chip renders), placed at periapsis.
	rPeri := primaryR + 300e3
	rApo := primaryR + 1200e3
	a := (rPeri + rApo) / 2
	vAtPeri := math.Sqrt(mu * (2/rPeri - 1/a))
	c.State.R.X, c.State.R.Y, c.State.R.Z = rPeri, 0, 0
	c.State.V.X, c.State.V.Y, c.State.V.Z = 0, vAtPeri, 0

	out := v.Render(w, 0, 200, 60)
	if !strings.Contains(out, "Ap:") {
		t.Fatalf("expected NAVIGATION's Ap: cell.\nrender:\n%s", out)
	}
	if !strings.Contains(out, "T-") {
		t.Errorf("expected a T- countdown folded onto the Ap: cell.\nrender:\n%s", out)
	}
	// The orbital period sits alongside the apsis readouts so a comsat
	// placement can be tuned to a target period (e.g. synchronous).
	if !strings.Contains(out, "period:") {
		t.Errorf("expected NAVIGATION's period: row.\nrender:\n%s", out)
	}
}

// TestTitleBarShowsClockAndWarp: v0.10.3+ moved the CLOCK block from
// the HUD into the title bar. The title row must show T+date and the
// current warp rate; the HUD must no longer carry a `CLOCK` header.
func TestTitleBarShowsClockAndWarp(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	v.Resize(200, 40)
	out := v.Render(w, 0, 200, 40)
	titleRow := strings.Split(out, "\n")[0]
	if !strings.Contains(titleRow, w.Clock.SimTime.Format("2006-01-02")) {
		t.Errorf("expected the sim date on title row; got %q", titleRow)
	}
	if !strings.Contains(titleRow, "warp ") {
		t.Errorf("expected `warp Nx` on title row; got %q", titleRow)
	}
	if strings.Contains(out, "CLOCK") {
		t.Errorf("expected no CLOCK header in HUD after move to title bar; render:\n%s", out)
	}
}

// TestFocusLabelOverlaidOnCanvas: v0.10.3+ moved the FOCUS block from
// the HUD into the canvas's top-left corner via SetCellLabel. The
// rendered output must contain `focus: <name>` and no longer a FOCUS
// section header in the HUD.
func TestFocusLabelOverlaidOnCanvas(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.Focus = sim.Focus{Kind: sim.FocusSystem} // #1019: no focus: with the camera on your own vessel
	v.Resize(160, 40)
	out := v.Render(w, 0, 160, 40)
	if !strings.Contains(out, "focus: ") {
		t.Errorf("expected `focus:` overlay on canvas; render:\n%s", out)
	}
	// Ensure FOCUS HUD header is gone (the old "FOCUS" was an exact
	// section header line; check the trailing newline pattern that
	// distinguishes it from any other use of the word).
	if strings.Contains(out, "\nFOCUS\n") {
		t.Errorf("expected FOCUS HUD section to be gone after move to canvas; render:\n%s", out)
	}
}

// TestViewTiltedLandedFallback (v0.10.6+): when the active craft
// is Landed (Launchpad spawn, pre-ignition) the perifocal basis is
// undefined — co-rotating "(r, v)" describes a body-fixed point,
// not a meaningful orbit. ViewTilted must route through the
// TiltedWorldBasis fallback rather than crashing or defaulting to
// flat ViewTop; otherwise the headline feature dies on the pad,
// which is the very view where the planet looms largest and the
// depth cue matters most. activeCraftElements is the shared gate.
func TestViewTiltedLandedFallback(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	if c == nil {
		t.Fatal("expected starter craft")
	}
	w.ViewMode = sim.ViewTilted
	c.Landed = true
	if _, ok := activeCraftElements(w); ok {
		t.Errorf("activeCraftElements should report ok=false for a Landed craft (forces TiltedWorldBasis fallback)")
	}
	// And confirm the render path doesn't panic in this state.
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	v.Resize(120, 40)
	out := v.Render(w, 0, 120, 40)
	if !strings.Contains(out, "view: Tilted") {
		t.Errorf("Landed + ViewTilted should still render the tilted label; render:\n%s", out)
	}
}

// TestLaunchAnchorGuard (v0.10.7+): the launch-anchor must only
// apply under ViewTilted. A player who explicitly picks one of the
// cardinal views (Top / Right / Bottom / Left) or ViewOrbitFlat
// gets inertial geometry — the anchor's predicate may be true (craft
// is in the launch band) but viewBasis must not consult it. The
// guard lives in viewBasis's `case sim.ViewTilted` arm; this test
// uses ViewTop and confirms the basis is DefaultBasis regardless of
// what the anchor would say.
func TestLaunchAnchorGuard(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{
		ParentBodyID: "earth",
		Launchpad:    true,
	})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	if !c.Landed {
		t.Fatal("setup: launchpad spawn should set Landed=true")
	}
	// Sanity: anchor predicate fires for this craft (apoAlt ≈ 0).
	el, ok := activeCraftElements(w)
	if _, active := sim.LaunchAnchorPhi(c, el, ok); !active {
		t.Fatal("setup: anchor predicate should fire on the pad")
	}
	// Switch off ViewTilted; viewBasis must stay inertial (DefaultBasis
	// for ViewTop) and ignore the anchor.
	w.ViewMode = sim.ViewTop
	got := viewBasis(w)
	want := widgets.DefaultBasis()
	if got != want {
		t.Errorf("ViewTop must return DefaultBasis even when anchor predicate fires; got %+v, want %+v", got, want)
	}
}

// TestViewFollowIsDefaultRenderedLabel (ADR 0079): a freshly
// constructed World opens in ViewFollow, so the bottom-left view
// label reads "view: Follow" with no degrees segment (that is
// Tilted's).
func TestViewFollowIsDefaultRenderedLabel(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	v.Resize(160, 40)
	out := v.Render(w, 0, 160, 40)
	if !strings.Contains(out, "view: Follow") {
		t.Errorf("expected `view: Follow` overlay (the default); render:\n%s", out)
	}
	if strings.Contains(out, "view: Follow 2") {
		t.Errorf("Follow must not carry Tilted's degrees segment; render:\n%s", out)
	}
}

// TestViewTiltedHUDDegreesAfterNudge (v0.10.6+): nudging θ off the
// 25° default surfaces the degrees segment in the HUD label —
// "view: Tilted 30°". Catches a regression where the off-default
// branch fails to fire (sloppy float comparison).
func TestViewTiltedHUDDegreesAfterNudge(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.ViewMode = sim.ViewTilted
	w.NudgeViewTiltTheta(sim.ViewTiltThetaStep) // 25 → 30
	v.Resize(160, 40)
	out := v.Render(w, 0, 160, 40)
	if !strings.Contains(out, "view: Tilted 30°") {
		t.Errorf("expected `view: Tilted 30°` after one shift+↑ nudge; render:\n%s", out)
	}
}

// TestOrbitTitleBarButtonHits: after rendering, the title-bar
// hit-test ranges line up with the right-aligned [Menu] /
// [Missions] buttons. Pre-render hits return false (col ranges are
// zero); a wide-terminal render places both buttons at the right
// edge so HitMenuButton / HitMissionsButton resolve there.
func TestOrbitTitleBarButtonHits(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	v.Resize(180, 40)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	_ = v.Render(w, 0, 180, 40)

	// Buttons live on row 0; the right-aligned group ends at the
	// rightmost column. Hit somewhere inside each range.
	if !v.HitMenuButton((v.menuColStart+v.menuColEnd)/2, 0) {
		t.Errorf("expected center of [Menu] range to register a hit")
	}
	if v.HitMenuButton(0, 0) {
		t.Errorf("expected col 0 (left-aligned title text) to miss [Menu]")
	}
	if !v.HitMissionsButton((v.missionsColStart+v.missionsColEnd)/2, 0) {
		t.Errorf("expected center of [Missions] range to register a hit")
	}
	if v.HitMissionsButton((v.menuColStart+v.menuColEnd)/2, 0) {
		t.Errorf("expected [Menu]'s range to miss [Missions]")
	}
	// Row 1 should miss both — buttons are row-0 only.
	if v.HitMenuButton((v.menuColStart+v.menuColEnd)/2, 1) {
		t.Errorf("expected row 1 to miss [Menu]")
	}
}

// TestBodyPixelRadiusMonotonic: perceived-size bucketing is monotonic
// in physical radius. Tier 1 (small) < tier 2 (terrestrial) < tier 4
// (gas giant) < tier 6 (star). System-primary flag promotes to star
// even for small primaries (e.g. a dwarf star that would otherwise
// bucket lower).
func TestBodyPixelRadiusMonotonic(t *testing.T) {
	cases := []struct {
		name   string
		radius float64
		want   int
	}{
		{"tiny moon 500 km", 5e5, 1},
		{"terrestrial Earth 6378 km", 6.378e6, 2},
		{"gas giant Jupiter 69911 km", 6.9911e7, 4},
		{"star Sun 696000 km", 6.96e8, 6},
	}
	prev := 0
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := bodies.CelestialBody{MeanRadius: c.radius / 1000} // Radius field is in km
			got := BodyPixelRadius(b, false, 0, 0)                 // scale=0 → tier path; cap=0 → default
			if got != c.want {
				t.Errorf("got pxRadius=%d, want %d (radius %.0f km)",
					got, c.want, c.radius/1000)
			}
			if got < prev {
				t.Errorf("non-monotonic: %s got %d after previous %d",
					c.name, got, prev)
			}
			prev = got
		})
	}
}

// TestBodyPixelRadiusAdaptive: when scale × radius produces ≥ 4 px,
// the function switches to true-size rendering (so a periapsis marker
// inside the rendered Earth disk reads as a surface collision instead
// of being hidden by tier bucketing).
func TestBodyPixelRadiusAdaptive(t *testing.T) {
	earth := bodies.CelestialBody{MeanRadius: 6378} // km

	// Sol-wide zoom: 6378 km × ~1e-12 px/m → way below threshold,
	// stays at terrestrial tier (2 px).
	if got := BodyPixelRadius(earth, false, 1e-12, 0); got != 2 {
		t.Errorf("system zoom: got %d px, want 2 (tier)", got)
	}
	// FocusCraft-style zoom: scale ~2e-6 px/m → 6.378e6 m × 2e-6 ≈
	// 13 px, well past the 4 px threshold. Should render true.
	if got := BodyPixelRadius(earth, false, 2e-6, 0); got < 8 {
		t.Errorf("close zoom: got %d px, want true-size ≥ 8", got)
	}
	// Extreme zoom-in with default cap (maxPx=0 → 512).
	if got := BodyPixelRadius(earth, false, 1, 0); got != 512 {
		t.Errorf("absurd zoom default cap: got %d px, want 512", got)
	}
	// Render-side cap (passed in by callers) overrides the default.
	// v0.8.4: render call sites thread canvas reach so the body
	// disk grows to the canvas edge — fixes the visual lie where an
	// altitude-0 craft floated outside a clamped-small disk.
	if got := BodyPixelRadius(earth, false, 1, 1024); got != 1024 {
		t.Errorf("absurd zoom canvas cap: got %d px, want 1024", got)
	}
}

// TestBodyPixelRadiusPrimaryFlag: even a sub-star-sized body rendered
// as system primary gets the star tier so the rendering distinguishes
// it from planets.
func TestBodyPixelRadiusPrimaryFlag(t *testing.T) {
	small := bodies.CelestialBody{MeanRadius: 1000} // 1000 km = terrestrial
	nonPrim := BodyPixelRadius(small, false, 0, 0)
	prim := BodyPixelRadius(small, true, 0, 0)
	if prim <= nonPrim {
		t.Errorf("primary flag should promote size: non-primary=%d primary=%d",
			nonPrim, prim)
	}
}

func TestOrbitViewZoom(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(80, 24)
	w, _ := sim.NewWorld()
	v.Render(w, 0, 80, 24) // triggers autoFit
	before := v.canvas.Scale()
	v.ZoomIn()
	v.Render(w, 0, 80, 24) // manual zoom composes over the base scale on the next frame
	if v.canvas.Scale() <= before {
		t.Errorf("ZoomIn did not increase scale (before=%.3e after=%.3e)",
			before, v.canvas.Scale())
	}
}

// TestOrbitRendersNavballPanel: the framed KSP-style navball panel
// composites into the frame for a fresh LEO craft — no "NAVBALL"
// label, the RCS toggle, the prograde marker glyph, the target-
// minus glyph from the left column, and recorded hit boxes.
// v0.9.6-polish moved the navball into a bottom-right canvas panel.
func TestOrbitRendersNavballPanel(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	v.Resize(160, 48)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	out := v.Render(w, 0, 160, 48)
	if strings.Contains(out, "NAVBALL") {
		t.Errorf("NAVBALL label should be gone from render output")
	}
	if !strings.Contains(out, "RCS") {
		t.Errorf("expected RCS toggle in navball panel")
	}
	if !strings.ContainsRune(out, '⊕') {
		t.Errorf("expected prograde glyph ⊕ in navball panel")
	}
	if !strings.ContainsRune(out, '◌') {
		t.Errorf("expected anti-target glyph ◌ in the left SAS column")
	}
	if len(v.navballControls) == 0 {
		t.Errorf("expected navball control hit boxes to be recorded")
	}
}

// TestZoomMemoryFirstVisitFitsFresh: ADR 0042 — the first Render at a
// focus target that has no recorded zoom starts at 1× (the pre-0042
// behavior), not some stale carry-over from another target.
func TestZoomMemoryFirstVisitFitsFresh(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(80, 24)
	w, _ := sim.NewWorld()
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: 1}

	v.Render(w, 0, 80, 24)

	if v.userZoom != 1 {
		t.Errorf("first visit userZoom = %v, want 1 (fresh fit)", v.userZoom)
	}
}

// TestZoomMemoryReturnRestoresMultiplier: ADR 0042's headline behavior —
// zoom in on a focus, look away at a different focus (which resets to a
// fresh 1x, per first-visit), then come back: the original focus's
// multiplier is restored rather than reset again.
func TestZoomMemoryReturnRestoresMultiplier(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(80, 24)
	w, _ := sim.NewWorld()
	bodyA := sim.Focus{Kind: sim.FocusBody, BodyIdx: 1}
	bodyB := sim.Focus{Kind: sim.FocusBody, BodyIdx: 2}

	w.Focus = bodyA
	v.Render(w, 0, 80, 24)
	v.ZoomIn()
	v.ZoomIn()
	want := v.userZoom
	if want == 1 {
		t.Fatalf("setup: ZoomIn twice left userZoom at 1, test can't distinguish restore from reset")
	}

	w.Focus = bodyB
	v.Render(w, 0, 80, 24)
	if v.userZoom != 1 {
		t.Fatalf("switching to a never-visited focus: userZoom = %v, want 1 (fresh fit)", v.userZoom)
	}

	w.Focus = bodyA
	v.Render(w, 0, 80, 24)
	if v.userZoom != want {
		t.Errorf("returning to bodyA: userZoom = %v, want restored %v", v.userZoom, want)
	}
}

// TestZoomMemoryResizeKeepsMultiplier: ADR 0042 rule 2 — a terminal
// resize refits baseScale to the new canvas dimensions but must never
// reset the player's zoom multiplier, unlike every other Framing Event.
// Uses FocusSystem rather than a small terminal body: a body focus can
// hit the ADR 0024 body-texture minScale clamp, which is a pure function
// of the body's radius and would make baseScale identical across canvas
// sizes for a reason unrelated to what this test checks.
func TestZoomMemoryResizeKeepsMultiplier(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(80, 24)
	w, _ := sim.NewWorld()
	w.Focus = sim.Focus{Kind: sim.FocusSystem}

	v.Render(w, 0, 80, 24)
	v.ZoomIn()
	want := v.userZoom
	baseBefore := v.baseScale

	v.Resize(160, 48) // same focus context, different canvas
	v.Render(w, 0, 160, 48)

	if v.userZoom != want {
		t.Errorf("resize changed userZoom: got %v, want kept %v", v.userZoom, want)
	}
	if v.baseScale == baseBefore {
		t.Errorf("resize did not refit baseScale to the new canvas dimensions")
	}
}

// TestZoomMemoryKeyedPerFocus: the multiplier map holds one entry per
// focus target, not a single scalar — zooming differently on two bodies
// and bouncing between them must not clobber either entry.
func TestZoomMemoryKeyedPerFocus(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(80, 24)
	w, _ := sim.NewWorld()
	bodyA := sim.Focus{Kind: sim.FocusBody, BodyIdx: 1}
	bodyB := sim.Focus{Kind: sim.FocusBody, BodyIdx: 2}

	w.Focus = bodyA
	v.Render(w, 0, 80, 24)
	v.ZoomIn()
	zoomA := v.userZoom

	w.Focus = bodyB
	v.Render(w, 0, 80, 24)
	v.ZoomOut()
	zoomB := v.userZoom

	if zoomA == zoomB {
		t.Fatalf("setup: zoomA (%v) and zoomB (%v) must differ to prove per-key storage", zoomA, zoomB)
	}

	w.Focus = bodyA
	v.Render(w, 0, 80, 24)
	if v.userZoom != zoomA {
		t.Errorf("bodyA restore after visiting bodyB: got %v, want %v", v.userZoom, zoomA)
	}

	w.Focus = bodyB
	v.Render(w, 0, 80, 24)
	if v.userZoom != zoomB {
		t.Errorf("bodyB restore after revisiting bodyA: got %v, want %v", v.userZoom, zoomB)
	}
}

// TestZoomMemoryDisambiguatesAcrossSystems: sim.Focus.BodyIdx is only
// unique within one system's Bodies slice, so the same BodyIdx in two
// different systems (Sol vs. a second system reached via CycleSystem)
// must not share a remembered zoom — the zoomMemoryKey includes
// SystemIdx precisely to guard this.
func TestZoomMemoryDisambiguatesAcrossSystems(t *testing.T) {
	v := NewOrbitView(Theme{HUDBox: lipgloss.NewStyle()})
	v.Resize(80, 24)
	w, _ := sim.NewWorld()
	if len(w.Systems) < 2 {
		t.Skip("need at least two systems to test cross-system disambiguation")
	}
	body := sim.Focus{Kind: sim.FocusBody, BodyIdx: 1}

	w.Focus = body
	v.Render(w, 0, 80, 24)
	v.ZoomIn()
	zoomSolBody1 := v.userZoom

	w.CycleSystem()
	v.Render(w, 0, 80, 24) // System switch is a Framing Event: same Focus value, new system
	if v.userZoom != 1 {
		t.Errorf("body index 1 in the new system: userZoom = %v, want 1 (fresh fit, not Sol's leftover zoom)", v.userZoom)
	}
	if v.userZoom == zoomSolBody1 {
		t.Errorf("new system's fresh fit accidentally matched Sol's remembered zoom (%v); systems are not disambiguated", zoomSolBody1)
	}
}

// #1020 / ADR 0041 d1: a local vessel you are not flying draws solid DIM, in
// its orbit and arrow, whatever colour the catalogue gave it. Every catalogue
// vessel is the same yellow as your own orbit, so its own colour reads as you.
// CountColor reads the per-cell tag, so no lipgloss profile is involved.
func TestOtherVesselDrawsDimNotOwnColour(t *testing.T) {
	for _, own := range []string{"#FFD93D", "#FF00FF"} {
		v := NewOrbitView(ghostTestTheme())
		v.Resize(200, 60)
		v.blinkNow = func() time.Time { return time.UnixMilli(1000) } // magenta half of the blink
		w, ownR, _ := leoWorld(t)
		a := w.ActiveCraft()
		a.Color = "#FFD93D"
		o := *a
		o.ID = a.ID + 1
		o.Name = "other"
		o.Color = own
		r := ownR.Norm() * 1.6
		o.State.R = orbital.Vec3{X: r}
		o.State.V = orbital.Vec3{Y: math.Sqrt(a.Primary.GravitationalParameter() / r)}
		w.Crafts = append(w.Crafts, &o)

		dim, yellow := lipgloss.Color(render.ColorDim), lipgloss.Color("#FFD93D")
		v.Render(w, 0, 200, 60)
		if n := v.canvas.CountColor(dim); n < 15 {
			t.Errorf("other vessel colour %s: %d dim cells, want its orbit and arrow dim", own, n)
		}
		y1 := v.canvas.CountColor(yellow)
		if y1 < 15 {
			t.Errorf("own orbit lost its yellow: %d cells", y1)
		}
		if own == "#FF00FF" && v.canvas.CountColor(lipgloss.Color(own)) != 0 {
			t.Errorf("other vessel still inked in its own colour %s", own)
		}
		// the arrow glyph is an overlay, which CountColor does not see
		if own == "#FF00FF" && v.canvas.CountOverlayColor(lipgloss.Color(own)) != 0 {
			t.Errorf("other vessel's arrow still inked in its own colour %s", own)
		}

		// Boundary: flying the other vessel swaps which orbit is yellow.
		w.SetActiveCraftIdx(1)
		v.Render(w, 0, 200, 60)
		if n := v.canvas.CountColor(dim); n < 15 {
			t.Errorf("after swap, %d dim cells: the first vessel should now be dim", n)
		}
		if v.canvas.CountOverlayColor(vesselBlinkPink) == 0 {
			t.Errorf("after swap the flown vessel's arrow is not blink pink")
		}
	}
}

// ADR 0072: the map canvas follows the player's Look, set through the same
// SetSettings push every other preference uses.
func TestOrbitViewCanvasFollowsTheLookSetting(t *testing.T) {
	v := NewOrbitView(Theme{})
	if v.canvas.Look() != widgets.LookDots {
		t.Fatal("a fresh map is not on dots")
	}
	s := settings.Default()
	for set, want := range map[settings.Look]widgets.Look{settings.LookSolidCoarse: widgets.LookSolidCoarse, settings.LookSolidFine: widgets.LookSolidFine} {
		s.SetLook(set)
		v.SetSettings(s)
		if v.canvas.Look() != want {
			t.Errorf("the canvas did not follow %q", set)
		}
	}
	v.SetSettings(settings.Default())
	if v.canvas.Look() != widgets.LookDots {
		t.Error("the canvas did not return to dots")
	}
}

// ADR 0072 slice 3: the Proximity scope and the OVERHEAD inset canvases are
// made lazily, so they read the player's Look when asked for, not at creation.
func TestInsetCanvasesFollowTheLookSetting(t *testing.T) {
	v := NewOrbitView(Theme{})
	s := settings.Default()
	s.SetLook(settings.LookSolidFine)
	v.SetSettings(s)
	if v.centerlineCanvas().Look() != widgets.LookSolidFine || v.overheadCanvas().Look() != widgets.LookSolidFine {
		t.Error("an inset canvas did not follow the solid look")
	}
	v.SetSettings(settings.Default())
	if v.centerlineCanvas().Look() != widgets.LookDots || v.overheadCanvas().Look() != widgets.LookDots {
		t.Error("an inset canvas did not return to dots")
	}
}

// #1077: your own vessel's arrow is white for half a second, then pink
// (#FFA6FF, whatever colour the vessel carries; not the yellow of its own orbit) for half a second, on the wall
// clock (the test holds the clock: no sleeping), and the frame that reaches the
// terminal changes with it, so no cache on the way hides the blink. The
// boundary instants are included. A near-white vessel (#E8E8E8, as F9-S1 and
// the Side Boosters carry) blinks just the same, and an inspected vessel keeps
// the inspect colour instead of blinking.
func TestOwnVesselArrowBlinksYellowAndPinkWhateverItsColour(t *testing.T) {
	ambient := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(ambient) })

	for _, carried := range []string{"#FF00FF", "#E8E8E8", "#FFD93D", ""} {
		v := NewOrbitView(ghostTestTheme())
		v.Resize(200, 60)
		w, _, _ := leoWorld(t)
		w.Clock.Paused = true
		w.ActiveCraft().Color = carried
		yellow, magenta := render.ColorCurrentOrbit, vesselBlinkPink
		const cross = 5 // the arrow and its four arms
		base := time.Unix(1000, 0)
		frames := map[time.Duration]string{}
		for _, c := range []struct {
			at       time.Duration
			wantMag  int
			wantWhit int
		}{
			{0, 0, cross}, {999 * time.Millisecond, 0, cross}, {1000 * time.Millisecond, cross, 0},
			{1999 * time.Millisecond, cross, 0}, {2000 * time.Millisecond, 0, cross},
		} {
			now := base.Add(c.at)
			v.blinkNow = func() time.Time { return now }
			frames[c.at] = v.Render(w, 0, 200, 60)
			if got := v.canvas.CountOverlayColor(magenta); got != c.wantMag {
				t.Errorf("vessel colour %q t+%v: %d pink cross cells, want %d", carried, c.at, got, c.wantMag)
			}
			if got := v.canvas.CountOverlayColor(yellow); got != c.wantWhit {
				t.Errorf("vessel colour %q t+%v: %d orbit-yellow cross cells, want %d", carried, c.at, got, c.wantWhit)
			}
		}
		if frames[0] == frames[1000*time.Millisecond] {
			t.Errorf("vessel colour %q: the rendered frame did not change between the yellow and pink phases", carried)
		}
		if frames[0] != frames[2000*time.Millisecond] {
			t.Errorf("vessel colour %q: the frame a full blink later differs from the first", carried)
		}
	}
}

// The cross's side arms run along the vessel's own dot row and its up and
// down arms along its own dot column, so they sit on the orbit line through
// the vessel, not a dot above it (Jason, 2026-12-14). Every row, both columns.
func TestVesselCrossArmsSitOnTheVesselsDot(t *testing.T) {
	rowBits := [4][2]uint8{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}
	for py := 8; py < 12; py++ {
		for px := 6; px < 8; px++ {
			col, row := px%2, py%4
			across, above, below := crossArmMasks(px, py)
			if want := rowBits[row][0] | rowBits[row][1]; across != want {
				t.Errorf("vessel dot (%d,%d): side arm %#x, want row %d (%#x)", px, py, across, row, want)
			}
			if want := rowBits[2][col] | rowBits[3][col]; above != want {
				t.Errorf("vessel dot (%d,%d): arm above %#x, want column %d's lower half (%#x)", px, py, above, col, want)
			}
			if want := rowBits[0][col] | rowBits[1][col]; below != want {
				t.Errorf("vessel dot (%d,%d): arm below %#x, want column %d's upper half (%#x)", px, py, below, col, want)
			}
		}
	}
}

// Your vessel's cross arms are drawn the way the look draws your orbit line:
// braille dots in the dots look, blocks in both solid looks (Jason,
// 2026-12-14: braille made no sense in solid).
func TestVesselCrossArmsFollowTheLook(t *testing.T) {
	ambient := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(ambient) })
	sgr := regexp.MustCompile(`^\x1b\[([0-9;]*)m`)
	for _, look := range []widgets.Look{widgets.LookDots, widgets.LookSolidCoarse, widgets.LookSolidFine} {
		v := NewOrbitView(ghostTestTheme())
		v.Resize(200, 60)
		v.canvas.SetLook(look)
		v.blinkNow = func() time.Time { return time.UnixMilli(1000) } // pink half
		w, _, _ := leoWorld(t)
		w.Clock.Paused = true
		// the glyphs printed in the blink pink: the arrow and its four arms
		var pink []rune
		for _, line := range strings.Split(v.Render(w, 0, 200, 60), "\n") {
			on := false
			for len(line) > 0 {
				if m := sgr.FindStringSubmatch(line); m != nil {
					if strings.Contains(m[1], "38;2;") || m[1] == "" || m[1] == "0" || m[1] == "39" {
						on = strings.Contains(m[1], "38;2;255;166;255")
					}
					line = line[len(m[0]):]
					continue
				}
				r, n := utf8.DecodeRuneInString(line)
				if on && r != ' ' {
					pink = append(pink, r)
				}
				line = line[n:]
			}
		}
		braille := 0
		for _, g := range pink {
			if g >= 0x2800 && g <= 0x28FF {
				braille++
			}
		}
		want := 0
		if look == widgets.LookDots {
			want = 4
		}
		if len(pink) != 5 || braille != want {
			t.Errorf("look %v: pink cells %q, %d of them braille, want 5 cells with %d braille arms", look, string(pink), braille, want)
		}
	}
}

// #1077: F8 while paused redraws the whole map in the new look, both ways,
// through every cache on the way: a view that has already drawn a frame in
// another look gives the same frame as a fresh view in the look it is
// switched to, with the clock paused so nothing else moves (the blink is
// held). Red if a cache serves the old look's far side.
func TestLookChangeWhilePausedMatchesAFreshViewInThatLook(t *testing.T) {
	ambient := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(ambient) })

	frame := func(v *OrbitView, w *sim.World, l settings.Look) string {
		s := settings.Default()
		s.SetLook(l)
		v.SetSettings(s)
		v.blinkNow = func() time.Time { return time.UnixMilli(1000) }
		return v.Render(w, 0, 200, 60)
	}
	w, _, _ := leoWorld(t)
	w.Clock.Paused = true
	warm := NewOrbitView(ghostTestTheme())
	warm.Resize(200, 60)
	seen := map[string]string{}
	for _, l := range []settings.Look{settings.LookDots, settings.LookSolidFine, settings.LookDots, settings.LookSolidCoarse, settings.LookSolidFine} {
		got := frame(warm, w, l)
		cold := NewOrbitView(ghostTestTheme())
		cold.Resize(200, 60)
		if want := frame(cold, w, l); got != want {
			t.Fatalf("after switching to %q the frame differs from a fresh view in that look", l)
		}
		if prev, ok := seen[string(l)]; ok && prev != got {
			t.Fatalf("look %q drew differently the second time round", l)
		}
		seen[string(l)] = got
	}
	if seen["dots"] == seen["solid-fine"] || seen["solid-fine"] == seen["solid-coarse"] {
		t.Fatal("control: two looks drew the same frame, so the comparison cannot tell them apart")
	}
}

// #1077: the air on the map is the haze on the disk's edge, in every look. No
// ring is drawn outside the body (it was an Atmosphere.Color dotted circle).
// The ring was this colour, and no disk pixel is (the limb tint and the
// shading both differ), so any of it on the canvas is ring ink.
func TestMapDrawsNoAtmosphereRingInAnyLook(t *testing.T) {
	w := lowOrbitTargetingSeed(t)
	ringInk := render.AtmosphereHazeColor(w.ActiveCraft().Primary)
	for _, look := range []settings.Look{settings.LookDots, settings.LookSolidCoarse, settings.LookSolidFine} {
		v := NewOrbitView(launchThemeForTest())
		s := settings.Default()
		s.SetLook(look)
		v.SetSettings(s)
		v.Resize(DesignWidth, DesignHeight)
		for i := 0; i < 6; i++ {
			v.ZoomIn()
		}
		v.Render(w, 0, DesignWidth, DesignHeight)
		if n := v.canvas.CountColor(ringInk); n != 0 {
			t.Errorf("%s: %d cells in the atmosphere ring colour %s, want 0", look, n, ringInk)
		}
	}
}

// A vessel you aren't flying, in practically your orbit (a spent upper stage
// 0.4% higher), draws its dim orbit under yours: every cell your orbit fills
// on its own stays your colour (Jason 2026-12-04: the orbit read grey, not
// yellow).
func TestOwnOrbitStaysYellowOverADimOrbitBesideIt(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.SpawnCraft(sim.SpawnSpec{AltitudeM: 400e3}); err != nil {
		t.Fatal(err)
	}
	w.ActiveCraftIdx = 0
	own, stage := w.Crafts[0], w.Crafts[1]
	render1 := func() *OrbitView {
		v := newProximityTestView(t, 140, 40)
		v.Render(w, 0, 140, 40)
		return v
	}
	w.Crafts = w.Crafts[:1] // your orbit alone
	alone := render1()
	w.Crafts = append(w.Crafts, stage)
	stage.Primary = own.Primary
	stage.State.R = own.State.R.Scale(1.004)
	stage.State.V = own.State.V.Scale(math.Sqrt(1 / 1.004))
	v := render1()
	cells, lost := 0, 0
	for col := 0; col < v.canvas.Cols(); col++ {
		for row := 0; row < v.canvas.Rows(); row++ {
			if alone.canvas.CountColorIn(render.ColorCurrentOrbit, col, row, col, row) == 0 || alone.canvas.HitAt(col, row).IsVessel || v.canvas.HitAt(col, row).IsVessel {
				continue
			}
			cells++
			if v.canvas.CountColorIn(render.ColorCurrentOrbit, col, row, col, row) == 0 {
				lost++
			}
		}
	}
	if cells < 10 {
		t.Fatalf("fixture: your orbit drew %d cells", cells)
	}
	if lost != 0 {
		t.Errorf("%d of your orbit's %d cells lost your colour to the stage's dim orbit", lost, cells)
	}
}

// Zoomed in close (past the disk cap), the far half of your own orbit is hidden
// behind the planet in every look, not drawn across its disk.
func TestFarSideOrbitIsHiddenBehindTheZoomedInPlanet(t *testing.T) {
	for _, look := range []settings.Look{settings.LookDots, settings.LookSolidCoarse, settings.LookSolidFine} {
		for _, steps := range []int{12, 16} {
			w, err := sim.NewWorld()
			if err != nil {
				t.Fatal(err)
			}
			w.ViewMode = sim.ViewTop
			v := newProximityTestView(t, 140, 40)
			s := settings.Default()
			s.LookName = string(look)
			v.SetSettings(s)
			v.Render(w, 0, 140, 40) // the framing event
			for i := 0; i < steps; i++ {
				v.ZoomIn()
			}
			v.Render(w, 0, 140, 40)

			c := w.ActiveCraft()
			el := orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter())
			body := w.BodyPosition(c.Primary)
			cv := v.canvas
			bx, by, _ := cv.Project(body)
			truePx := c.Primary.RadiusMeters() * cv.Scale()
			depth := cv.Basis().DepthAxis()
			type cell struct{ c, r int }
			near, far := map[cell]bool{}, map[cell]bool{}
			for i := 0; i < 3600; i++ {
				p := orbital.PositionAtTrueAnomaly(el, 2*math.Pi*float64(i)/3600)
				px, py, ok := cv.Project(body.Add(p))
				if !ok {
					continue
				}
				if p.X*depth.X+p.Y*depth.Y+p.Z*depth.Z >= 0 {
					for dc := -1; dc <= 1; dc++ {
						for dr := -1; dr <= 1; dr++ {
							near[cell{px/2 + dc, py/4 + dr}] = true
						}
					}
					continue
				}
				if dx, dy := float64(px-bx), float64(py-by); dx*dx+dy*dy < (truePx-4)*(truePx-4) {
					far[cell{px / 2, py / 4}] = true
				}
			}
			total, shown := 0, 0
			for k := range far {
				if near[k] {
					continue
				}
				total++
				if cv.CountColorIn(render.ColorCurrentOrbit, k.c, k.r, k.c, k.r) > 0 {
					shown++
				}
			}
			t.Logf("%-12s %2d zoom steps: planet radius %.0f px, %d hidden-far-side cells inside the disk, %d show your orbit", look, steps, truePx, total, shown)
			if total < 10 {
				t.Fatalf("fixture: only %d far-side cells in the disk", total)
			}
			if shown*10 > total {
				t.Errorf("%s at %d steps: %d of %d cells that should be hidden behind the planet show your orbit", look, steps, shown, total)
			}
		}
	}
}

// Your own orbit keeps its colour beside a co-orbital vessel (a dropped stage,
// or a partner you target): the ring stays your colour in the cells it fills
// on its own.
func TestOwnOrbitKeepsItsColourBesideACoOrbitalVessel(t *testing.T) {
	for _, look := range []settings.Look{settings.LookDots, settings.LookSolidCoarse, settings.LookSolidFine} {
		for _, targeted := range []bool{false, true} {
			w, err := sim.NewWorld()
			if err != nil {
				t.Fatal(err)
			}
			w.ViewMode = sim.ViewTop
			if _, err := w.SpawnCraft(sim.SpawnSpec{AltitudeM: 400e3}); err != nil {
				t.Fatal(err)
			}
			w.ActiveCraftIdx = 0
			own, other := w.Crafts[0], w.Crafts[1]
			s := settings.Default()
			s.LookName = string(look)
			render1 := func() *OrbitView {
				v := newProximityTestView(t, 140, 40)
				v.SetSettings(s)
				v.Render(w, 0, 140, 40)
				for i := 0; i < 3; i++ {
					v.ZoomIn()
				}
				v.Render(w, 0, 140, 40)
				return v
			}
			w.Crafts = w.Crafts[:1]
			alone := render1()
			w.Crafts = append(w.Crafts, other)
			other.Primary = own.Primary
			other.State = own.State // a stage that has just left you: same orbit
			if targeted {
				w.SetTargetCraft(1)
			}
			v := render1()
			cells, lost := 0, 0
			for col := 0; col < v.canvas.Cols(); col++ {
				for row := 0; row < v.canvas.Rows(); row++ {
					if alone.canvas.CountColorIn(render.ColorCurrentOrbit, col, row, col, row) == 0 || alone.canvas.HitAt(col, row).IsVessel || v.canvas.HitAt(col, row).IsVessel {
						continue
					}
					cells++
					if v.canvas.CountColorIn(render.ColorCurrentOrbit, col, row, col, row) == 0 {
						lost++
					}
				}
			}
			t.Logf("look %-11s targeted=%-5v: %d of %d cells of your orbit lost your colour", look, targeted, lost, cells)
			if cells < 10 {
				t.Fatalf("fixture: your orbit drew %d cells", cells)
			}
			if lost != 0 {
				t.Errorf("%s targeted=%v: %d of your orbit's %d cells lost your colour to the other vessel's orbit", look, targeted, lost, cells)
			}
		}
	}
}

// followScreen is where a world-frame direction lands on the follow screen:
// (right, up, toward the camera).
func followScreen(b widgets.Basis, d orbital.Vec3) (x, y, z float64) {
	return d.Dot(b.X), d.Dot(b.Y), d.Dot(b.DepthAxis())
}

// TestViewFollowBasis (ADR 0079 decision 2, amendments 2, 4, 5 and 6): the
// camera looks down at the vessel from above its orbit plane, on the orbit's
// north side (a landed vessel: straight down), 35 degrees whatever the orbit. Your orbit runs left to
// right at the same angle wherever you are on it (amendment 5, Jason
// 2026-12-14: a tilted orbit swung from climbing to level to falling as the
// view moved on), with its north side up: so a 45 degree orbit travels straight
// right at the node, at its most northerly point and on the way down, as an
// equatorial one does. A vessel on the pad (the equal case, a velocity that is
// only the spin) has no orbit and keeps the map: east right, north up.
func TestViewFollowBasis(t *testing.T) {
	for _, tc := range []struct {
		name         string
		spec         sim.SpawnSpec
		at           float64 // degrees past the ascending node, for a tilted orbit
		wantX, wantY float64 // the velocity's unit direction on screen
	}{
		{"equatorial orbit", sim.SpawnSpec{ParentBodyID: "earth", AltitudeM: 400e3}, 0, 1, 0},
		{"45 deg orbit at the ascending node", sim.SpawnSpec{ParentBodyID: "earth", AltitudeM: 400e3, Inclination: 45}, 0, 1, 0},
		{"45 deg orbit 60 deg on", sim.SpawnSpec{ParentBodyID: "earth", AltitudeM: 400e3, Inclination: 45}, 60, 1, 0},
		{"45 deg orbit at its most northerly point", sim.SpawnSpec{ParentBodyID: "earth", AltitudeM: 400e3, Inclination: 45}, 90, 1, 0},
		{"45 deg orbit heading south", sim.SpawnSpec{ParentBodyID: "earth", AltitudeM: 400e3, Inclination: 45}, 150, 1, 0},
		{"landed", sim.SpawnSpec{ParentBodyID: "earth", Launchpad: true, Latitude: 28}, 0, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := sim.NewWorld()
			if err != nil {
				t.Fatalf("NewWorld: %v", err)
			}
			c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: tc.spec.LoadoutID, ParentBodyID: tc.spec.ParentBodyID,
				AltitudeM: tc.spec.AltitudeM, Inclination: tc.spec.Inclination, Launchpad: tc.spec.Launchpad, Latitude: tc.spec.Latitude})
			if err != nil {
				t.Fatalf("SpawnCraft: %v", err)
			}
			if tc.spec.Inclination != 0 {
				// Move the vessel tc.at degrees past the ascending node (at the
				// node the track is inclined to east by the full angle, at 90
				// it runs due east).
				nn := render.BodyRotationAxisWorld(c.Primary)
				axis := orbital.Vec3{X: nn.X, Y: nn.Y, Z: nn.Z}
				h := c.State.R.Cross(c.State.V).Unit()
				node := axis.Cross(h).Unit()
				u := tc.at * math.Pi / 180
				p := node.Scale(math.Cos(u)).Add(h.Cross(node).Scale(math.Sin(u)))
				r, v := c.State.R.Norm(), c.State.V.Norm()
				c.State.R, c.State.V = p.Scale(r), h.Cross(p).Scale(v)
			}
			w.ViewMode = sim.ViewFollow
			b := viewBasis(w)
			lift := 35 * math.Pi / 180 // ADR 0079 amendment 4
			if c.Landed {
				lift = 0
			}
			d, h := b.DepthAxis(), c.State.R.Cross(c.State.V).Unit()
			if got := d.Dot(c.State.R.Unit()); math.Abs(got-math.Cos(lift)) > 1e-9 {
				t.Errorf("depth . up = %.9f, want %.9f", got, math.Cos(lift))
			}
			if got := d.Dot(h); math.Abs(got-math.Sin(lift)) > 1e-9 {
				t.Errorf("depth . orbit normal = %.9f, want %.9f (camera on the orbit's north side)", got, math.Sin(lift))
			}
			if !c.Landed && b.Y.Dot(h) <= 0 {
				t.Errorf("screen-up . orbit normal = %.9f, want > 0 (the orbit's north side up)", b.Y.Dot(h))
			}
			x, y, _ := followScreen(b, c.State.V.Unit())
			if math.Abs(x-tc.wantX) > 1e-3 || math.Abs(y-tc.wantY) > 1e-3 {
				t.Errorf("travel on screen = (%.4f, %.4f), want (%.4f, %.4f)", x, y, tc.wantX, tc.wantY)
			}
		})
	}
}

// TestFollowRidesRoundWithYourVessel (ADR 0079 amendment 8): Follow follows
// your vessel round the body (Jason, 2026-12-14): wherever it is on its orbit
// the camera looks down at it from 35 degrees above the orbit, so it is always
// on the near side of the body and drawn. Every 30 degrees of a full orbit.
func TestFollowRidesRoundWithYourVessel(t *testing.T) {
	ambient := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(ambient) })
	for _, tc := range []struct {
		body string
		altM float64
	}{{"earth", 400e3}, {"moon", 50e3}} {
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatalf("NewWorld: %v", err)
		}
		c, err := w.SpawnCraft(sim.SpawnSpec{ParentBodyID: tc.body, AltitudeM: tc.altM, Inclination: 28})
		if err != nil {
			t.Fatalf("SpawnCraft: %v", err)
		}
		w.ViewMode = sim.ViewFollow
		w.Tick() // a held aim (the old Follow) would be taken here
		w.Clock.Paused = true
		r0, v0 := c.State.R, c.State.V
		h := r0.Cross(v0).Unit()
		v := NewOrbitView(ghostTestTheme())
		v.Resize(200, 60)
		v.blinkNow = func() time.Time { return time.UnixMilli(1000) } // pink half
		for deg := 0.0; deg < 360; deg += 30 {
			c.State.R, c.State.V = orbital.Rotate(r0, h, deg*math.Pi/180), orbital.Rotate(v0, h, deg*math.Pi/180)
			d := viewBasis(w).DepthAxis()
			if got := d.Dot(c.State.R.Unit()); math.Abs(got-math.Cos(35*math.Pi/180)) > 1e-9 {
				t.Errorf("%s %.0f km, %g deg on: depth . up = %.9f, want cos 35 (the camera rides over you)", tc.body, tc.altM/1e3, deg, got)
			}
			v.Render(w, 0, 200, 60)
			if got := v.canvas.CountOverlayColor(vesselBlinkPink); got == 0 {
				t.Errorf("%s %.0f km, %g deg on: your vessel is not drawn", tc.body, tc.altM/1e3, deg)
			}
		}
	}
}

// TestViewFollowBasisPoleFallback: at a pole east is undefined, so screen-right is
// the travel direction along the local horizontal; vertical motion there has no
// direction at all and reads as Top. Perturbations of 1e-9 must not move it.
func TestViewFollowBasisPoleFallback(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	w.ViewMode = sim.ViewFollow
	n := render.BodyRotationAxisWorld(c.Primary)
	axis := orbital.Vec3{X: n.X, Y: n.Y, Z: n.Z}
	r := c.State.R.Norm()
	e1 := axis.Cross(orbital.Vec3{X: 1}).Unit()
	e2 := axis.Cross(e1)
	c.State.R = axis.Scale(r) // exactly over the pole
	var first widgets.Basis
	for i, d := range []orbital.Vec3{{}, e1.Scale(1e-9), e1.Scale(-1e-9), e2.Scale(1e-9), e2.Scale(-1e-9)} {
		c.State.V = e1.Scale(7000).Add(d)
		b := viewBasis(w)
		if i == 0 {
			first = b
			if x := b.X.Dot(e1); math.Abs(x) < 1-1e-9 {
				t.Fatalf("pole: screen-right . travel = %.9f, want +-1 (travel runs across the screen)", x)
			}
		}
		if b.X.Dot(first.X) < 1-1e-9 || b.Y.Dot(first.Y) < 1-1e-9 || b.DepthAxis().Dot(first.DepthAxis()) < 1-1e-9 {
			t.Errorf("perturbation %d moved the pole basis: %+v vs %+v", i, b, first)
		}
	}
	c.State.V = axis.Scale(120) // straight up at the pole
	if got, want := viewBasis(w), widgets.DefaultBasis(); got != want {
		t.Errorf("vertical at the pole: basis = %+v, want Top's", got)
	}
}

// TestViewFollowBasisSteadyOnRadialVelocity: east does not depend on the
// velocity at all away from the poles, so a vertical climb with 1e-9 jitter
// keeps the same axes.
func TestViewFollowBasisSteadyOnRadialVelocity(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{ParentBodyID: "earth", AltitudeM: 400e3, Inclination: 40})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	w.ViewMode = sim.ViewFollow
	up := c.State.R.Unit()
	e1 := up.Cross(orbital.Vec3{Z: 1}).Unit()
	e2 := up.Cross(e1)
	var first widgets.Basis
	for i, d := range []orbital.Vec3{{}, e1.Scale(1e-9), e1.Scale(-1e-9), e2.Scale(1e-9), e2.Scale(-1e-9)} {
		c.State.V = up.Scale(120).Add(d)
		b := viewBasis(w)
		if i == 0 {
			first = b
		}
		if b.X.Dot(first.X) < 1-1e-9 || b.Y.Dot(first.Y) < 1-1e-9 {
			t.Errorf("perturbation %d: axes moved (X.X0 %.12f, Y.Y0 %.12f)", i, b.X.Dot(first.X), b.Y.Dot(first.Y))
		}
	}
}

// TestFollowLiftMovesTheCamera: the follow camera sits FollowLiftDeg above the
// orbit, so raising it to 55 looks down at the vessel from 55.
func TestFollowLiftMovesTheCamera(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.ViewMode = sim.ViewFollow
	w.NudgeFollowLift(20)
	c := w.ActiveCraft()
	if got := viewBasis(w).DepthAxis().Dot(c.State.R.Unit()); math.Abs(got-math.Cos(55*math.Pi/180)) > 1e-9 {
		t.Errorf("lift 55: depth . up = %.9f, want cos 55", got)
	}
	// below the orbit the camera looks from the other side of the plane
	h := c.State.R.Cross(c.State.V).Unit()
	above := viewBasis(w).DepthAxis().Dot(h)
	w.NudgeFollowLift(-75)
	if got := viewBasis(w).DepthAxis().Dot(c.State.R.Unit()); math.Abs(got-math.Cos(20*math.Pi/180)) > 1e-9 {
		t.Errorf("lift -20: depth . up = %.9f, want cos 20", got)
	}
	if below := viewBasis(w).DepthAxis().Dot(h); math.Abs(below+math.Sin(20*math.Pi/180)*above/math.Sin(55*math.Pi/180)) > 1e-9 {
		t.Errorf("lift -20: depth . h = %.9f, want -sin 20 on the other side from lift 55's %.9f", below, above)
	}
}

// TestViewFollowYawTurnsTheScreen: FollowYaw turns the view about the depth
// axis by that many degrees and nothing else.
func TestViewFollowYawTurnsTheScreen(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.ViewMode = sim.ViewFollow
	b0 := viewBasis(w)
	w.NudgeFollowYaw(30)
	b := viewBasis(w)
	if d := b.Y.Dot(b0.Y); math.Abs(d-math.Cos(30*math.Pi/180)) > 1e-9 {
		t.Errorf("yaw 30: Y . Y0 = %.9f, want cos 30", d)
	}
	if d := b.DepthAxis().Dot(b0.DepthAxis()); d < 1-1e-9 {
		t.Errorf("yaw moved the depth axis: %.9f", d)
	}
	if w.ViewTilt.Phi != 0 {
		t.Errorf("follow yaw leaked into Tilted's Phi: %v", w.ViewTilt.Phi)
	}
}

// TestViewFollowBasisFallsBackToTop: with no active vessel there is no
// primary to follow, so the view reads as Top.
func TestViewFollowBasisFallsBackToTop(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.Crafts = nil
	w.ViewMode = sim.ViewFollow
	if got, want := viewBasis(w), widgets.DefaultBasis(); got != want {
		t.Errorf("no vessel: basis = %+v, want Top's %+v", got, want)
	}
}
