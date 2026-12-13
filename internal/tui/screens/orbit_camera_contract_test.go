package screens

import (
	"math"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// moonIdxOf returns the Moon's body index in the active system (skipping the
// test when absent) — shared lookup for the Camera Contract tests below.
func moonIdxOf(t *testing.T, w *sim.World) int {
	t.Helper()
	for i, b := range w.System().Bodies {
		if b.EnglishName == "Moon" {
			return i
		}
	}
	t.Skip("Moon not in loaded Sol system")
	return -1
}

// TestPassAppearingLeavesCameraUntouched pins the Camera Contract (ADR 0021
// A): a SOI Pass appearing mid-coast is ambient sim state, not a Framing
// Event — the canvas scale stays exactly where the last Framing Event put it,
// and the center keeps tracking the focused body (what Focus means) rather
// than jumping to any encounter geometry.
func TestPassAppearingLeavesCameraUntouched(t *testing.T) {
	v := newSOIPassTestView()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	moonIdx := moonIdxOf(t, w)
	moon := w.System().Bodies[moonIdx]

	// Steady focus on the Moon from a stable LEO — no pass anywhere.
	w.ViewMode = sim.ViewTilted
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: moonIdx}
	v.Render(w, 0, 200, 60)
	scaleBefore := v.canvas.Scale()

	// A pass appears mid-coast (setupMoonCoast drops the craft onto the
	// LEO→Moon coast; focus / view / system are untouched).
	setupMoonCoast(t, w)
	if _, ok := w.LiveSOIPass(); !ok {
		t.Fatal("precondition: no live SOI Pass after setupMoonCoast")
	}
	v.Render(w, 0, 200, 60)

	if got := v.canvas.Scale(); got != scaleBefore {
		t.Errorf("pass appearing moved the scale: %.6e -> %.6e (contract: ambient sim state never re-fits)", scaleBefore, got)
	}
	if d := v.canvas.CenterWorld().Sub(w.BodyPosition(moon)).Norm(); d > 1 {
		t.Errorf("center is %.0f km off the focused Moon — focus tracking broke or an encounter framer re-centered", d/1e3)
	}
}

// TestManualZoomPersistsOnSteadyFocus pins the player-owned zoom half of the
// contract: `+`/`-` compose over the Framing-Event base scale and hold
// indefinitely on a steady focus — across renders and across ambient
// sim-state changes (here the clock advancing under an active pass).
func TestManualZoomPersistsOnSteadyFocus(t *testing.T) {
	v := newSOIPassTestView()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	moonIdx := setupMoonCoast(t, w)
	w.ViewMode = sim.ViewTilted
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: moonIdx}
	v.Render(w, 0, 200, 60)
	base := v.canvas.Scale()

	v.ZoomIn()
	v.ZoomIn()
	v.Render(w, 0, 200, 60)
	zoomed := v.canvas.Scale()
	if zoomed <= base {
		t.Fatalf("ZoomIn did not increase scale (base=%.3e zoomed=%.3e)", base, zoomed)
	}

	// Holds across further renders and an ambient clock advance.
	v.Render(w, 0, 200, 60)
	w.Clock.SimTime = w.Clock.SimTime.Add(10 * time.Minute)
	v.Render(w, 0, 200, 60)
	if held := v.canvas.Scale(); math.Abs(held-zoomed) > zoomed*1e-9 {
		t.Errorf("manual zoom drifted on a steady focus: zoomed=%.3e held=%.3e", zoomed, held)
	}
}

// TestFramingEventZoomMemory pins the ADR 0042 amendment to the Camera
// Contract: a Framing Event still fits the canvas exactly once (ADR 0021
// A unchanged), but userZoom is no longer unconditionally dropped to 1 —
// it is restored per focus target. A Focus change to a target with no
// recorded visit fits fresh at 1x; a later Framing Event that returns to
// an already-zoomed target (here, a ViewMode change with the focus held
// steady) restores that target's multiplier instead of resetting it.
func TestFramingEventZoomMemory(t *testing.T) {
	v := newSOIPassTestView()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	moonIdx := moonIdxOf(t, w)
	w.ViewMode = sim.ViewTilted
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: moonIdx}
	v.Render(w, 0, 200, 60)

	v.ZoomIn()
	v.Render(w, 0, 200, 60)
	if v.userZoom == 1 {
		t.Fatal("precondition: userZoom should be off 1 after ZoomIn")
	}

	// Focus change to a never-visited target → Framing Event → fresh 1x.
	w.Focus = sim.Focus{Kind: sim.FocusCraft}
	v.Render(w, 0, 200, 60)
	if v.userZoom != 1 {
		t.Errorf("focus change to an unvisited target did not fit fresh: userZoom = %v, want 1", v.userZoom)
	}

	// Zoom on this (now-visited) FocusCraft target, then trigger a second
	// Framing Event — a ViewMode change — with the focus held steady.
	// Zoom Memory keys on focus, not on (focus, ViewMode), so this must
	// restore the multiplier just set rather than reset it to 1.
	v.ZoomIn()
	v.Render(w, 0, 200, 60)
	zoomed := v.userZoom
	if zoomed == 1 {
		t.Fatal("precondition: userZoom should be off 1 after the second ZoomIn")
	}
	w.CycleViewMode()
	v.Render(w, 0, 200, 60)
	if v.userZoom != zoomed {
		t.Errorf("view-mode change on a steady, already-zoomed focus did not restore the multiplier: got %v, want %v", v.userZoom, zoomed)
	}
}

// TestFocusBodyWithPassFitsToParentSOI is the screen-level pin for ADR 0021
// F: focusing a body with an active SOI Pass fits the canvas to ~1.3× its
// parent-relative SOI (ring + arc + markers in frame); the same focus with
// no pass keeps the ordinary terminal-body close-up (8× body radius).
func TestFocusBodyWithPassFitsToParentSOI(t *testing.T) {
	v := newSOIPassTestView()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	moonIdx := setupMoonCoast(t, w)
	moon := w.System().Bodies[moonIdx]
	moonParent := w.System().Bodies[0]
	for _, b := range w.System().Bodies {
		if b.ID == moon.ParentID {
			moonParent = b
		}
	}
	soi := physics.SOIRadius(moon, moonParent)

	w.ViewMode = sim.ViewTilted
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: moonIdx}
	v.Render(w, 0, 200, 60)
	got := v.canvas.Scale()
	v.canvas.FitTo(soi * 1.3)
	if want := v.canvas.Scale(); math.Abs(got-want) > want*1e-9 {
		t.Errorf("with active pass: scale %.6e, want the 1.3× parent-SOI fit %.6e", got, want)
	}

	// No pass: a fresh view + world focused on the same body keeps the
	// pre-existing terminal-body zoom rule.
	v2 := newSOIPassTestView()
	w2, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w2.ViewMode = sim.ViewTilted
	w2.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: moonIdx}
	v2.Render(w2, 0, 200, 60)
	got = v2.canvas.Scale()
	v2.canvas.FitTo(moon.RadiusMeters() * 8)
	if want := v2.canvas.Scale(); math.Abs(got-want) > want*1e-9 {
		t.Errorf("without pass: scale %.6e, want the 8×-radius close-up fit %.6e", got, want)
	}
}

// TestFocusBodyZoomsToTextureVisible pins the ADR 0024 surface-viewing
// floor: focusing a body (without an active SOI pass) zooms it in far
// enough that its disk renders the data-driven surface texture instead
// of the flat placeholder. A planet-with-moons previously framed its
// whole SOI, leaving the planet sub-pixel; the floor guarantees its
// pixel radius clears render.BodyTextureMinRadius.
func TestFocusBodyZoomsToTextureVisible(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// Earth has a moon (Luna), so the pre-0024 default fit framed its
	// SOI — the case that used to render the placeholder disk.
	earthIdx, earth := -1, w.System().Bodies[0]
	for i, b := range w.System().Bodies {
		if b.ID == "earth" {
			earthIdx, earth = i, b
		}
	}
	if earthIdx < 0 {
		t.Skip("Earth not in loaded Sol system")
	}
	v := newSOIPassTestView()
	w.ViewMode = sim.ViewTilted
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: earthIdx}
	v.Render(w, 0, 200, 60)
	pxR := int(math.Round(earth.RadiusMeters() * v.canvas.Scale()))
	if pxR < render.BodyTextureMinRadius {
		t.Errorf("focused Earth pixel radius %d < texture threshold %d — would render the placeholder disk", pxR, render.BodyTextureMinRadius)
	}
}

// TestFocusChangeMidBurnFitsOnceThenRefreezes pins the ADR 0021 watch-point:
// the burn-frozen center carve-out answers the player's ignition, and a
// Framing Event during the burn re-frames once — new fit, center re-captured
// at the new focus — then freezes again so the burn stays readable.
func TestFocusChangeMidBurnFitsOnceThenRefreezes(t *testing.T) {
	v := newSOIPassTestView()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	moonIdx := moonIdxOf(t, w)
	moon := w.System().Bodies[moonIdx]
	c := w.ActiveCraft()

	w.ViewMode = sim.ViewTilted
	w.Focus = sim.Focus{Kind: sim.FocusCraft}
	v.Render(w, 0, 200, 60)

	// Light the engine: the center freezes at the craft's position.
	c.ActiveBurn = &spacecraft.ActiveBurn{
		Mode:        spacecraft.BurnPrograde,
		DVRemaining: 500,
		EndTime:     w.Clock.SimTime.Add(time.Hour),
		PrimaryID:   c.Primary.ID,
		Throttle:    1,
	}
	v.Render(w, 0, 200, 60)
	frozen := v.canvas.CenterWorld()
	c.State.R = c.State.R.Add(orbital.Vec3{Y: 2e6}) // craft sweeps on
	v.Render(w, 0, 200, 60)
	if d := v.canvas.CenterWorld().Sub(frozen).Norm(); d > 1 {
		t.Fatalf("burn-frozen center moved %.0f km while the burn ran", d/1e3)
	}

	// Focus change mid-burn: one fit at the new focus...
	scaleBefore := v.canvas.Scale()
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: moonIdx}
	v.Render(w, 0, 200, 60)
	refrozen := v.canvas.CenterWorld()
	if d := refrozen.Sub(w.BodyPosition(moon)).Norm(); d > 1 {
		t.Errorf("mid-burn focus change did not re-center on the new focus (off by %.0f km)", d/1e3)
	}
	if v.canvas.Scale() == scaleBefore {
		t.Logf("note: pre- and post-event scales coincide; fit-once not discriminated by scale")
	}

	// ...then the center re-freezes: the Moon moves on, the camera doesn't.
	w.Clock.SimTime = w.Clock.SimTime.Add(12 * time.Hour)
	if moved := w.BodyPosition(moon).Sub(refrozen).Norm(); moved < 1e6 {
		t.Fatalf("precondition: Moon moved only %.0f km in 12h; cannot discriminate re-freeze", moved/1e3)
	}
	v.Render(w, 0, 200, 60)
	if d := v.canvas.CenterWorld().Sub(refrozen).Norm(); d > 1 {
		t.Errorf("center drifted %.0f km after the mid-burn Framing Event — burn freeze did not re-engage", d/1e3)
	}
}

// moonFaceView renders the Moon focused in the given view and returns the
// view, world, and the Moon (ADR 0079 decision 1: a locked body is drawn
// from the side the view looks at).
func moonFaceView(t *testing.T, mode sim.ViewMode) (*OrbitView, *sim.World, int) {
	return bodyFaceView(t, mode, "Moon")
}

func bodyFaceView(t *testing.T, mode sim.ViewMode, name string) (*OrbitView, *sim.World, int) {
	t.Helper()
	v := NewOrbitView(Theme{})
	v.Resize(140, 40)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	i := -1
	for k, b := range w.System().Bodies {
		if b.EnglishName == name {
			i = k
		}
	}
	if i < 0 {
		t.Skip(name + " not in loaded Sol system")
	}
	w.ViewMode = mode
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: i}
	v.Render(w, 0, 140, 40)
	for k := 0; k < 7; k++ { // a bigger disk: finer pixel-to-ground mapping
		v.ZoomIn()
	}
	v.Render(w, 0, 140, 40)
	return v, w, i
}

// ADR 0079 / #1134: the Moon's disk centre follows the view. Top looks down
// the spin axis (lat ~90, was 1.5); Right and Left look from opposite sides.
func TestLockedMoonFaceFollowsView(t *testing.T) {
	face := func(mode sim.ViewMode) (lat, lon float64) {
		v, w, i := moonFaceView(t, mode)
		sys := w.System()
		lat, lon, _, _, _ = v.bodyFace(w, &sys, sys.Bodies[i], w.BodyPosition(sys.Bodies[i]))
		return
	}
	if lat, _ := face(sim.ViewTop); lat < 80 {
		t.Errorf("Top: Moon disk centre lat %.1f, want about 90", lat)
	}
	_, rLon := face(sim.ViewRight)
	_, lLon := face(sim.ViewLeft)
	if d := math.Abs(math.Mod(rLon-lLon-180+540, 360) - 180); d > 20 {
		t.Errorf("Right lon %.1f vs Left lon %.1f: want opposite sides (180 apart), off by %.1f", rLon, lLon, d)
	}
}

// Marks line up with the ground (#1134): a site's projected canvas position,
// mapped back through the disk's pixel to lat/lon, lands on the site's own
// lat/lon in every view. Earth is the positive control for the instrument. The
// Moon's marks sit a constant ~143 deg of longitude off the near side (the sim's
// lon 0 is its phase model, not the parent direction; re-anchoring it moves
// every Moon landing fixture, so it is a separate change), so for the Moon the
// check is latitude exact and the longitude error the same in every view.
func TestMarksMatchGround(t *testing.T) {
	for _, name := range []string{"Earth", "Moon"} {
		first := math.NaN()
		for _, mode := range []sim.ViewMode{sim.ViewTop, sim.ViewTilted, sim.ViewRight} {
			for _, e := range marksLonErrors(t, name, mode) {
				if name == "Earth" {
					if math.Abs(e) > 6 {
						t.Errorf("Earth view %v: lon error %.1f", mode, e)
					}
					continue
				}
				if math.IsNaN(first) {
					first = e
				}
				if math.Abs(math.Mod(e-first+540, 360)-180) > 6 {
					t.Errorf("Moon view %v: lon error %.1f, but %.1f in the first view checked: the face moved against the ground", mode, e, first)
				}
			}
		}
	}
}

// marksLonErrors returns, per front-facing test site, the drawn-minus-true
// longitude (wrapped), and fails on a latitude miss or when nothing was checked.
func marksLonErrors(t *testing.T, name string, mode sim.ViewMode) (errs []float64) {
	t.Helper()
	v, w, i := bodyFaceView(t, mode, name)
	sys := w.System()
	body := sys.Bodies[i]
	pos := w.BodyPosition(body)
	r := int(math.Round(body.RadiusMeters() * v.canvas.Scale()))
	subLat, subLon, upX, upY, _ := v.bodyFace(w, &sys, body, pos)
	cx, cy, _ := v.canvas.Project(pos)
	sites := []sim.Site{{Body: name, System: sys.Name, LatDeg: 0.67, LonDeg: 23.47}} // Tranquility Base
	for la := -60.0; la <= 60; la += 30 {
		for lo := -180.0; lo < 180; lo += 45 {
			sites = append(sites, sim.Site{Body: name, System: sys.Name, LatDeg: la, LonDeg: lo})
		}
	}
	for _, s := range sites {
		sp, _, _ := w.SiteWorldPos(s)
		if c, n := v.cameraDirForView(mode), sp.Sub(pos); (n.X*c.X+n.Y*c.Y+n.Z*c.Z)/n.Norm() < 0.4 {
			continue // far side or near the limb: the inverse is ill-conditioned
		}
		px, py, _ := v.canvas.Project(sp)
		x, y, z := render.PixelBodyVec(float64(px-cx), float64(py-cy), r, subLat, subLon, upX, upY)
		lat := math.Asin(z) * 180 / math.Pi
		if math.Abs(lat-s.LatDeg) > 6 {
			t.Errorf("%s view %v site (%.1f,%.1f) drawn over latitude %.1f", name, mode, s.LatDeg, s.LonDeg, lat)
		}
		errs = append(errs, math.Mod(math.Atan2(y, x)*180/math.Pi-s.LonDeg+540, 360)-180)
	}
	if len(errs) == 0 {
		t.Errorf("%s view %v: no site faced the camera, the check never ran (r=%d)", name, mode, r)
	}
	return errs
}

// The equal case: an unlocked body's face is the view's sub-observer point
// with no parent override.
func TestUnlockedBodyFaceUnchanged(t *testing.T) {
	v, w, _ := moonFaceView(t, sim.ViewTop)
	sys := w.System()
	for _, b := range sys.Bodies {
		if b.EnglishName != "Earth" {
			continue
		}
		lat, lon, _, _, pm := v.bodyFace(w, &sys, b, w.BodyPosition(b))
		wl, wo := render.SubObserverPointDeg(b, w.Clock.RotationTime, render.CameraDirTop, render.Vec3{})
		if pm != (render.Vec3{}) || lat != wl || lon != wo {
			t.Errorf("Earth face (%.3f,%.3f) primMer %v, want (%.3f,%.3f) none", lat, lon, pm, wl, wo)
		}
		return
	}
	t.Skip("no Earth")
}
