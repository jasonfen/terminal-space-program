package screens

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TestLandedZoomCapStableAcrossTicks is the regression test for #376:
// a landed vessel's altitude is signed float noise around zero —
// integrateLanded rebuilds R = radius * unit(lat, lon) every tick, so
// |R| - radius is zero to float precision but flips sign tick to
// tick — and orbit.go:786 gated the surface zoom cap on
// `c.Altitude() <= 0`, a coin flip on that noise. At a zoom past the
// point where the cap actually binds, this made the canvas scale (and
// with it every drawn line) flip between two values roughly every
// other frame. The fix additionally gates on `c.Landed`, which is
// stable regardless of the sign noise.
//
// Zoomed to setUserZoom's max so the assertion binds — per the issue, at
// wide zoom scale stability holds even with the bug present, which would
// make this test pass vacuously. The v0.8.5 landed cap that #376 was
// about is gone (the ground now draws at true size past the textured
// disk), so the scale must also be the unclamped one: a cap back in
// place would show as scale != baseScale * userZoom.
func TestLandedZoomCapStableAcrossTicks(t *testing.T) {
	v := NewOrbitView(plainTheme())
	v.Resize(80, 24)

	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	moonIdx := moonIdxOf(t, w)
	moonID := w.System().Bodies[moonIdx].ID

	c, err := w.SpawnCraft(sim.SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: moonID,
		Launchpad:    true,
		Latitude:     10,
	})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	if !c.Landed {
		t.Fatal("setup: launchpad spawn should set Landed=true")
	}
	if w.Focus.Kind != sim.FocusCraft {
		t.Fatalf("setup: expected FocusCraft after a launchpad spawn, got %v", w.Focus.Kind)
	}

	// Fit once, then zoom in to the manual-zoom ceiling so the surface
	// cap (canvasReach / primary radius) is well and truly binding.
	v.Render(w, 0, 80, 24)
	for i := 0; i < 60; i++ {
		v.ZoomIn()
	}

	const frames = 12
	var scales [frames]float64
	for i := 0; i < frames; i++ {
		v.Render(w, 0, 80, 24)
		scales[i] = v.canvas.Scale()
		w.Tick()
	}

	// Relative 1e-9, not exact: the landed R is rebuilt from lat/lon each tick, so
	// the fit radius moves by an ulp with the pad's longitude.
	if want := v.baseScale * v.userZoom; math.Abs(scales[0]-want) > 1e-9*want {
		t.Fatalf("landed vessel's scale %.6e is not the unclamped %.6e: a surface zoom cap is back", scales[0], want)
	}
	for i := 1; i < frames; i++ {
		if math.Abs(scales[i]-scales[0]) > 1e-9*scales[0] {
			t.Fatalf("canvas scale not stable across idle frames on a landed vessel: frame 0 scale=%.9e, frame %d scale=%.9e (zoom-cap flip from Altitude() sign noise — #376)",
				scales[0], i, scales[i])
		}
	}
}

// mapMetresPerCell renders the map and reads how many metres one cell spans.
func mapMetresPerCell(v *OrbitView, w *sim.World) float64 {
	v.Render(w, 0, DesignWidth, DesignHeight)
	return 2 / v.canvas.Scale()
}

// Max map zoom on a body reaches the LZ-circle scale (21.5 m a cell, ADR 0068
// decision 8) on every rocky body with a surface: at the old 1e4 cap Earth
// read 106 m a cell, Mars 56 and the Moon 29.
func TestMaxZoomReachesLZCircleScale(t *testing.T) {
	for _, name := range []string{"Earth", "Mars", "Moon"} {
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatal(err)
		}
		for i, b := range w.System().Bodies {
			if b.EnglishName == name {
				w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: i}
			}
		}
		v := NewOrbitView(Theme{})
		v.Resize(DesignWidth, DesignHeight)
		v.Render(w, 0, DesignWidth, DesignHeight)
		v.setUserZoom(1e9)
		if m := mapMetresPerCell(v, w); m > 21.5 {
			t.Errorf("%s at max zoom is %.1f m a cell, want 21.5 or finer", name, m)
		}
	}
}

// A vessel landed on a shipped zone zooms to the circle scale, the circles
// draw about their LZs, and the ground fills the canvas under them (a full
// block in every edge cell). Old landed cap: LC-13 stopped at 30 km a cell.
func TestLandedVesselZoomsToLZCircles(t *testing.T) {
	// The closest zoom goes on to the vessel itself (ADR 0080), past the circles.
	const circleZoom = 2 // times the scale the circles appear at
	for _, tc := range []struct{ zone, body string }{{"LC-13", "earth"}, {"Tranquility Base", "moon"}} {
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatal(err)
		}
		var zone sim.Site
		for _, z := range w.ShippedZones() {
			if z.Name == tc.zone {
				zone = z
			}
		}
		c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: spacecraft.LoadoutSaturnVID, ParentBodyID: tc.body,
			Launchpad: true, Latitude: zone.LatDeg, LongitudeOffset: zone.LonDeg})
		if err != nil || !c.Landed {
			t.Fatalf("%s: spawn landed: %v landed=%v", tc.zone, err, c != nil && c.Landed)
		}
		w.ClearTarget()
		hidden := NewOrbitView(Theme{})
		st := hidden.settings
		st.SetChip(settings.ChipMarksFlags, false)
		hidden.SetSettings(st)
		_, base := lzMapCells(t, hidden, w, zone, circleZoom)
		v := NewOrbitView(Theme{})
		_, ink := lzMapCells(t, v, w, zone, circleZoom)
		if m := 2 / v.canvas.Scale(); m > 21.5 {
			t.Fatalf("%s: landed at circle zoom is %.1f m a cell, want 21.5 or finer", tc.zone, m)
		}
		if a, b := newInk(ink[1], base[1]), newInk(ink[2], base[2]); a+b < 2 {
			t.Errorf("%s: landed at circle zoom, circles inked %d + %d points of 16", tc.zone, a, b)
		}
		rows := strings.Split(ansi.Strip(v.canvas.String()), "\n")
		last := len(rows) - 1
		for _, p := range [][2]int{{0, 0}, {0, last / 2}, {len([]rune(rows[0])) - 1, 0}, {len([]rune(rows[last])) - 1, last}} {
			if got := []rune(rows[p[1]])[p[0]]; got != '\u28ff' {
				t.Errorf("%s: edge cell (%d,%d) is %q, want the ground's full block", tc.zone, p[0], p[1], got)
			}
		}
	}
}

// closeZoomEarth renders the map zoomed onto a Mercury launchpad past the
// textured disc's cap (the flat-ground path, #1102) in the given look and
// (Mercury has no texture, so only the light varies) and returns how often each 24-bit colour appears in the frame. lipgloss is
// colourless under go test, so the profile is forced to TrueColor.
func closeZoomEarth(t *testing.T, look settings.Look, view sim.ViewMode) map[string]int {
	t.Helper()
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
	v := NewOrbitView(plainTheme())
	v.SetSettings(settings.Settings{LookName: string(look)})
	v.Resize(140, 40)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.ViewMode = view
	if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: spacecraft.LoadoutSaturnVID, ParentBodyID: "mercury", Launchpad: true, Latitude: 10}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	v.Render(w, 0, 140, 40)
	for i := 0; i < 60; i++ {
		v.ZoomIn()
	}
	out := v.Render(w, 0, 140, 40)
	got := map[string]int{}
	for _, m := range closeZoomSGR.FindAllStringSubmatch(out, -1) {
		got[m[1]]++
	}
	return got
}

var closeZoomSGR = regexp.MustCompile(`[34]8;2;(\d+;\d+;\d+)`)

func rgbKey(c lipgloss.Color) string {
	var r, g, b int
	fmt.Sscanf(string(c), "#%02x%02x%02x", &r, &g, &b)
	return fmt.Sprintf("%d;%d;%d", r, g, b)
}

// #1102: past the disc cap the solid looks fill with the lit surface under
// each pixel (the Sun side differs from the far side); dots keeps the flat map colour.
func TestCloseZoomGroundLitInSolidLooks(t *testing.T) {
	sys, _ := bodies.LoadAll()
	var flat string
	for _, s := range sys {
		for _, b := range s.Bodies {
			if b.ID == "mercury" {
				flat = rgbKey(render.ColorFor(b))
			}
		}
	}
	if flat == "" || flat == "0;0;0" {
		t.Fatal("setup: no luna map colour")
	}
	dominant := func(m map[string]int) string {
		var best string
		for c, n := range m {
			if n > m[best] {
				best = c
			}
		}
		return best
	}
	dots := closeZoomEarth(t, settings.LookDots, sim.ViewLeft)
	if dominant(dots) != flat {
		t.Fatalf("dots close zoom: dominant colour %s (%v), want the flat map colour %s", dominant(dots), dots, flat)
	}
	for _, look := range []settings.Look{settings.LookSolidCoarse, settings.LookSolidFine} {
		day := closeZoomEarth(t, look, sim.ViewLeft)
		night := closeZoomEarth(t, look, sim.ViewRight)
		if len(day) == 0 || len(night) == 0 {
			t.Fatalf("%s: no Earth cells at close zoom (day %v, night %v)", look, day, night)
		}
		if dominant(day) == flat {
			t.Errorf("%s: day close zoom is still the flat map colour %s: %v", look, flat, day)
		}
		if dominant(day) == dominant(night) {
			t.Errorf("%s: day and night fill the same colour %s", look, dominant(day))
		}
	}
}

// Earth's ground pattern and clouds and the relief on the Moon and Earth (ADR
// 0080) are the solid looks': the dots look draws the same frame with them on
// or off, in the map at every zoom and in the chase view; a solid look does
// not (else this saw nothing).
func TestGroundDetailLeavesTheDotsLookAlone(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	frames := func(look settings.Look, on bool) []string {
		var out []string
		for _, presses := range []int{14, 22, 30} {
			v, w := closeZoomFrame(t, look, closeZoomCoast, presses)
			setDetail(t, w, on)
			out = append(out, v.Render(w, 0, 140, 40))
		}
		for _, body := range []string{"earth", "moon"} {
			w, v, _ := chaseWorld(t, "Orion", body, 20e3, 80)
			v.blinkNow = func() time.Time { return time.Unix(1000, 0) } // the vessel's blink held still
			v.SetSettings(settings.Settings{LookName: string(look)})
			setDetail(t, w, on)
			out = append(out, v.Render(w, 0, 140, 40))
			w.ViewMode = sim.ViewFollow
			w.CentreOnYourVesselInFollow()
			v.Render(w, 0, 140, 40)
			for range 12 {
				v.ZoomIn()
			}
			out = append(out, v.Render(w, 0, 140, 40))
		}
		return out
	}
	on, off := frames(settings.LookDots, true), frames(settings.LookDots, false)
	for i := range on {
		if on[i] != off[i] {
			t.Errorf("dots frame %d changes with the ground detail", i)
		}
	}
	on, off = frames(settings.LookSolidFine, true), frames(settings.LookSolidFine, false)
	for i := range on {
		if on[i] == off[i] {
			t.Errorf("solid-fine frame %d is the same with the ground detail off", i)
		}
	}
}

// setDetail turns Earth's pattern and clouds and every body's relief on or off, until the
// test ends (the catalog may be shared by the package's worlds).
func setDetail(t *testing.T, w *sim.World, on bool) {
	t.Helper()
	for _, b := range w.System().Bodies {
		tx := b.Texture
		if tx == nil {
			continue
		}
		pattern, relief, clouds := tx.Pattern, tx.ReliefImg, tx.Clouds
		t.Cleanup(func() { tx.Pattern, tx.ReliefImg, tx.Clouds = pattern, relief, clouds })
		if b.ID == "earth" {
			tx.Pattern, tx.Clouds = on, on
		}
		if !on {
			tx.ReliefImg = nil
		}
	}
}

// The clouds move with the game's clock (ADR 0080 decision 7): the light a
// solid look draws by carries it; dots has no clouds to move.
func TestBodyLightCarriesTheCloudClock(t *testing.T) {
	w, v, c := chaseWorld(t, "Orion", "earth", 400e3, 60)
	w.Clock.RotationTime = w.Clock.RotationTime.Add(37 * time.Hour)
	sys := w.System()
	if l := v.bodyLight(w, &sys, c.Primary, w.BodyPosition(c.Primary)); !l.Detail || !l.Time.Equal(w.Clock.RotationTime) {
		t.Errorf("solid-fine light: detail %v, time %v; want true and the game's %v", l.Detail, l.Time, w.Clock.RotationTime)
	}
	// F6 (ADR 0080 decision 9): each step turns relief and clouds on or off.
	for _, g := range settings.GroundSteps {
		v.SetSettings(settings.Settings{LookName: string(settings.LookSolidFine), GroundName: string(g)})
		if l := v.bodyLight(w, &sys, c.Primary, w.BodyPosition(c.Primary)); l.NoRelief == g.Relief() || l.NoClouds == g.Clouds() {
			t.Errorf("ground %q: light without relief %v, without clouds %v", g, l.NoRelief, l.NoClouds)
		}
	}
	v.SetSettings(settings.Settings{LookName: string(settings.LookDots)})
	if l := v.bodyLight(w, &sys, c.Primary, w.BodyPosition(c.Primary)); l.Detail {
		t.Error("the dots look's light draws ground detail")
	}
}

// F6 (ADR 0080 decision 9) redraws the globe at once: with nothing else
// moving, the frame after a press matches a fresh view on that step.
func TestF6RedrawsTheGlobeAtOnce(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	view := func(g settings.Ground) (*OrbitView, *sim.World) {
		w, v, _ := chaseWorld(t, "Orion", "earth", 400e3, 60)
		v.blinkNow = func() time.Time { return time.Unix(1000, 0) }
		v.SetSettings(settings.Settings{LookName: string(settings.LookSolidFine), GroundName: string(g)})
		w.ViewMode = sim.ViewFollow
		w.CentreOnYourVesselInFollow()
		v.Render(w, 0, 140, 40)
		for range 6 {
			v.ZoomIn()
		}
		return v, w
	}
	v, w := view(settings.GroundAll)
	before := v.Render(w, 0, 140, 40)
	for _, g := range settings.GroundSteps[1:] {
		v.SetSettings(settings.Settings{LookName: string(settings.LookSolidFine), GroundName: string(g)})
		got := v.Render(w, 0, 140, 40)
		fresh, fw := view(g)
		if got == before || got != fresh.Render(fw, 0, 140, 40) {
			t.Errorf("after F6 to %q the globe is not redrawn (same as before: %v)", g, got == before)
		}
		before = got
	}
}
