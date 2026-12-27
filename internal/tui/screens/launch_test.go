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
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
	"github.com/jasonfen/terminal-space-program/internal/version"
)

// launchThemeForTest returns a minimal Theme with non-nil styles that
// the launch view's chrome paths read. Shared by the Slice 2 tower /
// SOI tests below.
func launchThemeForTest() Theme {
	return Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
}

// spawnSaturnVOnPad spawns a Saturn V at KSC LC-39A on Earth's
// launchpad and returns the world + the spawned craft (now active).
// Mirrors landed_test.go's pad-spawn pattern.
func spawnSaturnVOnPad(t testing.TB) (*sim.World, *spacecraft.Spacecraft) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{
		LoadoutID:       spacecraft.LoadoutSaturnVID,
		ParentBodyID:    "earth",
		Launchpad:       true,
		Latitude:        28.6083,
		LongitudeOffset: -80.604,
	})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	if !c.Landed {
		t.Fatal("launchpad spawn should set Landed=true")
	}
	// A crewed Saturn V: these launch-view tests exercise rendering and
	// flight physics, not the comms command gate (ADR 0027). Without a
	// command source the unmanned-default stack would refuse ignition / RCS.
	c.Stages[len(c.Stages)-1].CommandSource = spacecraft.CommandCrewed
	c.SyncFields()
	return w, c
}

// formatLaunchHUD renders the LaunchView readout strip overlaid on
// the bottom braille row of the chase-cam canvas. Format re-pinned twice
// for ADR 0049 stage A2's gate-review follow-ups:
//
//   - F9 (second gate review): decision 1's "title-bar mission stopwatch
//     (T+ 00:00:02)" carve-out names a stopwatch that does not exist on
//     the title bar (it prints a calendar date); the launch strip was
//     the only HH:MM:SS clock on main, so the ADR named the right object
//     and mislocated it. The first A2 pass removed this clock reading
//     that mislocation as license to drop it, leaving the game with NO
//     clock-style readout, which decision 1 explicitly did not want.
//     T+ HH:MM:SS is restored verbatim.
//   - F14 (second gate review): vert/downrange gain the colon Q: already
//     had (decision 6), and the "(max ...)" parenthetical drops its
//     repeated unit per decision 6's own worked example
//     ("Q: 0.0 kPa (max 0.0)", not "(max 0.0 kPa)").
//
// ADR 0051 slice 4 item 2: `vert:` is gone (NAVIGATION carries it, one
// derivation, decision 3), and the strip gains the ORBIT READY cue
// (decision 3's own worked mock: `T+ ...  downrange: ...  Q: ...
// (max ...)  ● ORBIT READY [C]`), passed in pre-rendered so this stays a
// pure, plain-string-testable formatter; composeHUDLine decides whether
// the badge string is empty.
//
// downrange/Q: themselves still route through internal/tui/readout like
// every other flight readout.
func TestFormatLaunchHUD(t *testing.T) {
	cases := []struct {
		name      string
		t         time.Duration
		downrange float64
		q, qMax   float64
		cue, want string
	}{
		{"tracer bullet", 2*time.Minute + 34*time.Second, 15_400, 18_345, 24_500, "",
			"T+ 00:02:34  downrange: 15.40 km  Q: 18.34 kPa (max 24.50)"},
		// At T+0 with the rocket still on the pad: zeros, no cue.
		{"pad idle", 0, 0, 0, 0, "",
			"T+ 00:00:00  downrange: 0 m  Q: 0.000 kPa (max 0.000)"},
		// T+ above the hour boundary rolls cleanly past HH.
		{"across the hour boundary", time.Hour + 9*time.Minute + 5*time.Second, 300_000, 0, 500, "",
			"T+ 01:09:05  downrange: 300.0 km  Q: 0.000 kPa (max 0.500)"},
		// A non-empty badge appends after Q's max with the strip's two-space
		// gap; same numbers as the tracer bullet, so only the badge differs.
		{"orbit ready badge", 2*time.Minute + 34*time.Second, 15_400, 18_345, 24_500, "● ORBIT READY [C]",
			"T+ 00:02:34  downrange: 15.40 km  Q: 18.34 kPa (max 24.50)  ● ORBIT READY [C]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := formatLaunchHUD(c.t, c.downrange, c.q, c.qMax, c.cue); got != c.want {
				t.Errorf("\n got: %q\nwant: %q", got, c.want)
			}
		})
	}
}

// Pad marker depth-cull: the launch pad is body-fixed and the camera
// rotates with the rocket as it ascends. When the pad sits on the near
// hemisphere (positive dot product with the camera position vector from
// body centre) it must render; on the far hemisphere it must cull,
// otherwise it draws on top of the body from behind (v0.11 Slice 1 grill
// resolution). On the limb (exactly orthogonal to the camera direction)
// the cull is a tie: pick "visible" so the horizon-edge marker is drawn
// rather than disappearing as the body rotates.
func TestPadMarkerHemisphereCull(t *testing.T) {
	cam := orbital.Vec3{X: 6.5e6}
	cases := []struct {
		name    string
		pad     orbital.Vec3
		visible bool
	}{
		{"near hemisphere", orbital.Vec3{X: 6.371e6}, true},
		{"far hemisphere (antipode)", orbital.Vec3{X: -6.371e6}, false},
		{"limb (tie is visible)", orbital.Vec3{Y: 6.371e6}, true},
	}
	for _, c := range cases {
		if got := isNearHemisphere(c.pad, cam); got != c.visible {
			t.Errorf("%s: visible = %v, want %v", c.name, got, c.visible)
		}
	}
}

// stripLine pulls the one rendered line that carries the launch strip
// out of a full LaunchView render, keyed on "downrange:" (unique to the
// strip: the navball's own "◉ T+" legend entry also contains "T+ ", so
// matching on that alone picks up the wrong line), so an assertion
// about the strip specifically can't be satisfied by NAVIGATION's own
// rows (which sit elsewhere in the same frame and can carry similar
// text, e.g. their own "● ORBIT READY [C]" title badge) or the navball.
func stripLine(t *testing.T, rendered string) string {
	t.Helper()
	for _, line := range strings.Split(stripANSI(rendered), "\n") {
		// T+ and the (max ...) Q suffix are the strip's own; downrange: is
		// absent for a vessel with no launch site (#611).
		if strings.Contains(line, "T+ ") && strings.Contains(line, "(max ") {
			return line
		}
	}
	t.Fatal("no launch strip line (containing \"T+ \" and \"(max \") found in the render")
	return ""
}

// TestLaunchStripHasNoVert (ADR 0051 slice 4 item 2): the strip's own
// `vert:` reading is retired, NAVIGATION carries the only one now
// (decision 3, "one derivation").
func TestLaunchStripHasNoVert(t *testing.T) {
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	w, c := spawnSaturnVOnPad(t)
	// Off the pad: composeHUDLine's Landed-with-no-burn branch replaces
	// the whole strip with an ignite hint, which carries no
	// "downrange:" for stripLine to find.
	c.Landed = false
	rHat := c.State.R.Scale(1 / c.State.R.Norm())
	c.State.R = rHat.Scale(c.Primary.RadiusMeters() + 1_000)
	c.State.V = rHat.Scale(50)

	line := stripLine(t, v.Render(w, 200, 60))
	if strings.Contains(line, "vert:") {
		t.Errorf("launch strip still carries its own vert: reading: %q", line)
	}
}

// TestLaunchStripOrbitReadyThreshold (ADR 0051 slice 4 item 2, re-grill
// Q6): the strip's cue uses the same gate as NAVIGATION's title badge
// (sim.OrbitFloorForCraft), so it lights at the same threshold: Ap
// 185 km on Earth (above the 175 km Orbit Floor) lights it, Ap 165 km
// (below) does not. Mirrors orbit_launch_hud_test.go's
// TestLaunchHUDRendersOrbitReadyOnApAboveFloor's own construction (a
// sub-orbital arc, periapsis -100 km so the craft is genuinely still
// climbing to that apoapsis).
func TestLaunchStripOrbitReadyThreshold(t *testing.T) {
	render := func(t *testing.T, apoAltM float64) string {
		t.Helper()
		th := launchThemeForTest()
		v := NewLaunchView(th, NewOrbitView(th))
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatalf("NewWorld: %v", err)
		}
		c := w.ActiveCraft()
		c.Landed = false
		c.Throttle = 0
		c.AttitudeMode = spacecraft.BurnPrograde
		mu := c.Primary.GravitationalParameter()
		primaryR := c.Primary.RadiusMeters()
		rApo := primaryR + apoAltM
		rPeri := primaryR - 100e3
		a := (rPeri + rApo) / 2
		vAtPeri := math.Sqrt(mu * (2/rPeri - 1/a))
		c.State.R.X, c.State.R.Y, c.State.R.Z = rPeri, 0, 0
		c.State.V.X, c.State.V.Y, c.State.V.Z = 0, vAtPeri, 0
		return stripLine(t, v.Render(w, 200, 60))
	}

	lit := render(t, 185_000)
	if !strings.Contains(lit, "ORBIT READY") {
		t.Errorf("Ap 185 km on Earth (above the 175 km Orbit Floor): strip did not light ORBIT READY: %q", lit)
	}
	dark := render(t, 165_000)
	if strings.Contains(dark, "ORBIT READY") {
		t.Errorf("Ap 165 km on Earth (below the 175 km Orbit Floor): strip lit ORBIT READY: %q", dark)
	}
}

// Auto-scale formula from plan: when the player hasn't pinned a zoom
// (LaunchZoom == 0), scale = max(1.0, altitude / (rows - rows/3))
// metres per cell — keeps the rocket centred while the horizon stays
// visible across the pad → 200 km altitude range.
func TestLaunchViewAutoScale(t *testing.T) {
	// Pad-low (altitude tiny → falls to 1.0 floor): rows=30 → denom=20.
	if got := launchAutoScale(0, 30); got != 1.0 {
		t.Errorf("pad: got %g, want 1.0 floor", got)
	}
	// Mid-ascent: altitude 20 km, rows 30, denom 20 → 1000 m/cell.
	if got := launchAutoScale(20_000, 30); got != 1000 {
		t.Errorf("20km: got %g, want 1000", got)
	}
	// Approaching the launch mission floor (200 km), rows 30, denom 20
	// → 10_000 m/cell (10 km/cell, body still visible).
	if got := launchAutoScale(200_000, 30); got != 10000 {
		t.Errorf("200km: got %g, want 10000", got)
	}
	// Tiny rows (degenerate canvas): denominator must clamp ≥ 1 so the
	// scale doesn't divide by zero.
	if got := launchAutoScale(50_000, 1); got <= 0 {
		t.Errorf("tiny canvas: got %g, want positive", got)
	}
}

// LaunchView.Render produces a non-empty frame whose title names the
// LAUNCH view and the active craft. Footer carries the ViewLaunch-
// specific key hints (+/- zoom, v cycle).
//
// The version is pinned: the wordmark carries version.Version, and a build
// that stamps a release version via ldflags (nixpkgs does, tests included)
// lengthens the title enough at 120 cols to truncate the craft name.
func TestLaunchViewRenderTitle(t *testing.T) {
	defer func(v string) { version.Version = v }(version.Version)
	version.Version = "dev"
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	v.Resize(120, 40)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	out := v.Render(w, 120, 40)
	if len(out) == 0 {
		t.Fatal("empty render")
	}
	if !strings.Contains(out, "Terminal Space Program") || !strings.Contains(out, "Launch") {
		t.Errorf("expected the wordmark and 'Launch' in the Title Row, got:\n%s", out)
	}
	if c := w.ActiveCraft(); c != nil && !strings.Contains(out, c.Name) {
		t.Errorf("expected craft name %q in title, got:\n%s", c.Name, out)
	}
	// v0.14+: the keybind cheat-sheet footer was dropped (the `?` overlay
	// is the keybinding reference) and its row given to the scene.
	if strings.Contains(out, "[?]help") {
		t.Errorf("expected no keybind footer after its removal, got:\n%s", out)
	}
}

// TestLaunchViewTitleShowsWarpRate — #427 / ADR 0048 §3: the launch view's
// title bar used to hold only "LAUNCH — <vessel>", so the warp keys
// (`.`/`,`) stayed live with nothing on screen to show for it. The title
// must now carry the same warp field the map title bar's clock chip
// shows (warpRateText), and it must track a live warp change made while
// the launch view is up — not just whatever the default was at spawn.
func TestLaunchViewTitleShowsWarpRate(t *testing.T) {
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	v.Resize(140, 40)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}

	out := v.Render(w, 140, 40)
	if !strings.Contains(out, "warp 1x") {
		t.Errorf("expected the default 'warp 1x' in the launch title, got:\n%s", out)
	}

	// Drive the same warp-up key the pad leaves live (`.`), then confirm
	// the title's warp field actually moved — not just present once.
	for i := 0; i < 3; i++ {
		w.Clock.WarpUp()
	}
	out = v.Render(w, 140, 40)
	got := w.Clock.Warp()
	if got <= 1 {
		t.Fatalf("WarpUp x3 left Clock.Warp() = %v, want > 1", got)
	}
	wantSubstr := fmt.Sprintf("warp %.0fx", got)
	if !strings.Contains(out, wantSubstr) {
		t.Errorf("launch title didn't track the live warp change: want %q in:\n%s", wantSubstr, out)
	}
	if strings.Contains(out, "warp 1x") {
		t.Errorf("launch title still showed the stale 'warp 1x' after WarpUp:\n%s", out)
	}
}

// TestLaunchViewTitleShowsBurnButton — a player who lifts off auto-routes
// into this screen (ViewLaunch auto-route) and can coast for real minutes
// with no visible way to warp to a planted node: the `[»Burn]` Auto-Warp
// button existed only in orbit.go's title bar, one screen away. `G` (and
// the click-equivalent on the map) already worked here since App's key
// switch isn't screen-gated — this was a missing readout, not a missing
// control. Mirrors auto_warp_titlebar_test.go's coverage for the map.
func TestLaunchViewTitleShowsBurnButton(t *testing.T) {
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	v.Resize(140, 40)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}

	idle := v.Render(w, 140, 40)
	if !strings.Contains(idle, "[»Burn]") {
		t.Errorf("launch title missing [»Burn] button with no burn planted, got:\n%s", idle)
	}

	w.PlanNode(sim.ManeuverNode{TriggerTime: w.Clock.SimTime.Add(2 * time.Hour), DV: 10, Mode: spacecraft.BurnPrograde})
	eligible := v.Render(w, 140, 40)
	if !strings.Contains(eligible, "[»Burn]") {
		t.Errorf("launch title missing [»Burn] button with an eligible burn planted, got:\n%s", eligible)
	}

	if !w.EngageAutoWarp() {
		t.Fatal("EngageAutoWarp failed with an eligible burn planted")
	}
	engaged := v.Render(w, 140, 40)
	if !strings.Contains(engaged, "[■Burn]") {
		t.Errorf("launch title missing [■Burn] label once Auto-Warp engaged, got:\n%s", engaged)
	}
	if strings.Contains(engaged, "[»Burn]") {
		t.Errorf("launch title still showed idle [»Burn] once Auto-Warp engaged:\n%s", engaged)
	}
}

// TestLaunchHUDLineShowsIgnitionHintOnPad — #427 / ADR 0048 §3: the pad's
// call to action. While Landed with the engine off, the status-area line
// (bottom border, normally T+/vert/downrange/Q) becomes the ignite/stage/
// throttle hint instead — the review's own finding was that nothing on
// screen told a first-time player to press `b`. The moment the engine
// lights, the line reverts to real telemetry.
func TestLaunchHUDLineShowsIgnitionHintOnPad(t *testing.T) {
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	v.Resize(140, 40)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{
		LoadoutID:       spacecraft.LoadoutSaturnVID,
		ParentBodyID:    "earth",
		Launchpad:       true,
		Latitude:        sim.DefaultLaunchpadLatitude,
		LongitudeOffset: sim.DefaultLaunchpadLongitudeEast,
	})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	if !c.Landed {
		t.Fatal("setup: spawned pad craft is not Landed")
	}

	hud := v.composeHUDLine(w, c)
	const want = "[b] ignite · [space] stage · [z/x] throttle"
	if !strings.Contains(hud, want) {
		t.Errorf("composeHUDLine on the pad = %q, want it to contain %q", hud, want)
	}
	if strings.Contains(hud, "T+") {
		t.Errorf("pad HUD line still showed the zeroed T+/vert/downrange telemetry: %q", hud)
	}

	// Full Render must carry the hint too (through overlayHUDStrip).
	out := v.Render(w, 140, 40)
	if !strings.Contains(out, want) {
		t.Errorf("full Render on the pad missing the ignition hint:\n%s", out)
	}

	// Ignite: the hint must disappear, replaced by real telemetry.
	w.ToggleManualBurn()
	if c.ManualBurn == nil {
		t.Fatal("setup: ToggleManualBurn did not arm ManualBurn")
	}
	hud = v.composeHUDLine(w, c)
	if strings.Contains(hud, "ignite") {
		t.Errorf("ignition hint lingered after ignition: %q", hud)
	}
	if !strings.Contains(hud, "T+") {
		t.Errorf("post-ignition HUD line lost the T+ telemetry: %q", hud)
	}
}

// v0.11.3 Slice 4 regression: at pad spawn the loadout sets
// craft.Throttle to 1.0 (the loadout-default engine power setting),
// but the engine isn't actually firing — there's no ManualBurn and
// no ActiveBurn. The composed-rocket render must NOT draw flame in
// that state; otherwise amber flame cells paint into the body fill
// before the player has touched anything. Pinned by the v0.11.3
// playtest verify.
//
// Flame-unique characters used by the v0.11.3 flame palette: '░' and
// '▒'. Neither appears in stage sprites, the LUT, body braille
// textures, or any HUD glyph, so their absence is proof no flame
// rendered. (At throttle 1.0 the 3-row flame would include both,
// across frame A and frame B, so checking either is sufficient and
// the wall-clock frame index doesn't matter.)
func TestLaunchSpriteNoFlamePreIgnition(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	if c.ManualBurn != nil || c.ActiveBurn != nil {
		t.Fatalf("setup: pad spawn should not have an active burn; ManualBurn=%v ActiveBurn=%v",
			c.ManualBurn, c.ActiveBurn)
	}
	if c.Throttle == 0 {
		t.Fatalf("setup: pad spawn should carry loadout-default Throttle (the bug the test pins), got 0")
	}

	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	out := v.Render(w, 120, 40)

	for _, flameRune := range []string{"░", "▒"} {
		if strings.Contains(out, flameRune) {
			t.Errorf("pre-ignition render contains flame rune %q — flame predicate must gate on ManualBurn/ActiveBurn, not Throttle; render:\n%s",
				flameRune, out)
		}
	}
}

// v0.11.1 Slice 2 tracer bullet: with a Saturn V on the launchpad, the
// LaunchView draws the tower: ink in its colour, which nothing else uses.
// Rendered at the Design Size (ADR 0046/0051): at 120 columns (below the
// 140-column Design Size floor), ADR 0051's eight instrument boxes are
// wide enough to paint over the pad scene where the tower sprite draws.
func TestLaunchTowerRendersAtPad(t *testing.T) {
	w, _ := spawnSaturnVOnPad(t)
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	out := v.Render(w, DesignWidth, DesignHeight)
	if n := towerInk(v, 0, 1<<20); n < 10 {
		t.Errorf("%d cells of tower at the pad, want at least 10:\n%s", n, out)
	}
}

// towerInk counts the launch tower's cells in the canvas rows row0..row1.
func towerInk(v *LaunchView, row0, row1 int) int {
	return hullInkRows(v.canvas, launchTowerColor, row0, row1)
}

// v0.11.1 Slice 2: a second craft sharing the active craft's SOI
// renders in the scene with its own glyph (so dropped stages /
// neighbouring vessels become visible during the launch session).
// Spawn the sister craft `Alongside` — that places it ~25 m east of
// the active craft in the same primary. The launch view's SOI walk
// must call drawSOICraft on it, which routes through the composed-
// sprite path (no panic, non-empty render).
//
// v0.11.3 Slice 4 post-pivot: with braille-pixel rendering there's
// no per-craft glyph sentinel we can pin into the render output, so
// this test asserts the smoke-level invariant (Render returns
// non-empty output with both crafts in the slate). Detailed
// visibility is covered by the ComposeLaunchSprite unit tests.
func TestSiblingCraftInSOIRenders(t *testing.T) {
	w, active := spawnSaturnVOnPad(t)
	_, err := w.SpawnCraft(sim.SpawnSpec{Alongside: true})
	if err != nil {
		t.Fatalf("SpawnCraft sister: %v", err)
	}
	// SpawnCraft set the sister active; switch back to the launchpad
	// craft so the camera frames the pad scene.
	for i, c := range w.Crafts {
		if c == active {
			w.SetActiveCraftIdx(i)
			break
		}
	}
	if w.ActiveCraft() != active {
		t.Fatalf("setup: active not restored to launchpad craft")
	}
	if len(w.Crafts) < 2 {
		t.Fatalf("setup: slate has %d craft, want ≥ 2", len(w.Crafts))
	}

	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	out := v.Render(w, 120, 40)
	if len(out) == 0 {
		t.Fatal("empty render with sister in SOI")
	}
}

// Dropped stages: staging spawns a passive Spacecraft in `World.Crafts`
// at the active's offset (R, V); the launch view's SOI walk must
// route the dropped craft through drawSOICraft, which now uses the
// composed-sprite path (no panic, no regression in the render).
//
// v0.11.3 Slice 4 post-pivot: braille rendering removed per-glyph
// sentinels, so this test asserts the smoke-level invariant. The
// staging path's data correctness (slate population, fuel transfer,
// retrograde offset) is fully covered by staging_test.go; the
// dropped-stage cmd inheritance is pinned by
// TestStageActiveOnSaturnVPopsBottomStage (internal/sim).
func TestDroppedStageVisibleAfterDecouple(t *testing.T) {
	w, active := spawnSaturnVOnPad(t)
	if len(active.Stages) < 2 {
		t.Skipf("Saturn V loadout has %d stages, need >= 2 to decouple", len(active.Stages))
	}
	active.Landed = false
	// v0.23 / ADR 0027: this test exercises the decouple/render path, not
	// comms — crew-tend the stack so staging isn't comms-gated (a probe on
	// the KSC pad has no DSN line-of-sight).
	if len(active.Stages) > 0 {
		active.Stages[len(active.Stages)-1].CommandSource = spacecraft.CommandCrewed
		active.SyncFields()
	}
	rNorm := active.State.R.Norm()
	active.State.R = active.State.R.Scale((rNorm + 1000) / rNorm)

	newActiveIdx, jettIdx, err := w.StageActive(w.ActiveCraftIdx)
	if err != nil {
		t.Fatalf("StageActive: %v", err)
	}
	if jettIdx < 0 || jettIdx >= len(w.Crafts) {
		t.Fatalf("jettisonedIdx %d out of range (slate=%d)", jettIdx, len(w.Crafts))
	}
	w.SetActiveCraftIdx(newActiveIdx)
	if w.Crafts[jettIdx] == nil {
		t.Fatalf("dropped stage at slate idx %d is nil", jettIdx)
	}

	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	out := v.Render(w, 120, 40)
	if len(out) == 0 {
		t.Fatal("empty render after StageActive")
	}
}

// A craft bound to a different primary must not render in the active
// craft's launch scene — the SOI filter (`c.Primary == active.Primary`)
// keeps cross-SOI vessels out of frame. Spawn a launchpad craft on
// Earth, add a sister, then re-bind the sister to Luna; its sentinel
// glyph must NOT appear in the render.
func TestCraftInDifferentSOIDoesNotRender(t *testing.T) {
	w, active := spawnSaturnVOnPad(t)
	sister, err := w.SpawnCraft(sim.SpawnSpec{Alongside: true})
	if err != nil {
		t.Fatalf("SpawnCraft sister: %v", err)
	}
	sister.Glyph = "Ω"
	// Re-bind sister to a different body in the same system.
	sys := w.System()
	moon := sys.FindBody("Moon")
	if moon == nil {
		t.Fatal("setup: Moon not found in default system")
	}
	sister.Primary = *moon
	// Restore active to the launchpad craft.
	for i, c := range w.Crafts {
		if c == active {
			w.SetActiveCraftIdx(i)
			break
		}
	}

	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	out := v.Render(w, 120, 40)
	if strings.Contains(out, "Ω") {
		t.Errorf("expected sister-in-Luna-SOI to be culled, got:\n%s", out)
	}
}

// brakingDescentCraft builds a Luna descent scenario matching issue
// #378's measured repro: 20 km altitude, 400 m/s surface-relative
// horizontal speed, 40 m/s descent rate. R sits along body-frame X so
// "horizontal" here is the Y axis; V's X component is the (radially
// inward) descent rate and Y is the horizontal speed. attitudeRetro
// selects which way the nose points — surface-retrograde (braking,
// opposing the horizontal velocity) when true, surface-prograde
// (opposing the braking, i.e. pointing with travel) when false — so
// callers can flip attitude at a fixed velocity without touching
// anything else.
func brakingDescentCraft(t *testing.T, attitudeRetro bool) (*spacecraft.Spacecraft, bodies.CelestialBody) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	sys := w.System()
	moon := sys.FindBody("Moon")
	if moon == nil {
		t.Fatal("setup: Moon not found in default system")
	}
	c := w.ActiveCraft()
	if c == nil {
		t.Fatal("setup: NewWorld should produce an active craft")
	}
	c.Primary = *moon
	c.Landed = false
	c.Crashed = false
	c.State.R = orbital.Vec3{X: moon.RadiusMeters() + 20_000}
	c.State.V = orbital.Vec3{X: -40, Y: 400}
	c.State.M = c.TotalMass()
	vRel := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary)
	if attitudeRetro {
		c.CurrentAttitudeDir = vRel.Scale(-1.0 / vRel.Norm()) // surface-retrograde: braking
	} else {
		c.CurrentAttitudeDir = vRel.Scale(1.0 / vRel.Norm()) // surface-prograde
	}
	return c, *moon
}

// horizVelUnit returns the unit vector of the surface-relative
// horizontal velocity component (the same quantity chaseHorizontalAxis
// is now supposed to track), computed independently of
// chaseHorizontalAxis so the test isn't just re-deriving the
// production formula and comparing it to itself.
func horizVelUnit(c *spacecraft.Spacecraft, localUp orbital.Vec3) orbital.Vec3 {
	vRel := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary)
	horiz := vRel.Sub(localUp.Scale(vRel.Dot(localUp)))
	return horiz.Scale(1.0 / horiz.Norm())
}

// TestChaseHAxisAlignsWithHorizVelocityDuringBraking pins issue #378's
// measurement, inverted: on a braking (surface-retrograde) descent,
// the old attitude-derived axis measured hAxis·v̂_horiz = -1.000 exactly
// (the scene mirrored, not skewed). The fixed axis must measure
// strictly positive — screen-right is the way the vessel is going,
// even while the nose points backwards to brake.
func TestChaseHAxisAlignsWithHorizVelocityDuringBraking(t *testing.T) {
	c, moon := brakingDescentCraft(t, true /* retrograde: braking */)
	camFromBody := c.State.R
	localUp := camFromBody.Scale(1.0 / camFromBody.Norm())

	hAxis := chaseHorizontalAxis(c, moon, camFromBody, localUp)
	vHat := horizVelUnit(c, localUp)

	dot := hAxis.Dot(vHat)
	if dot <= 0 {
		t.Fatalf("braking descent: hAxis·v̂_horiz = %.4f (want > 0; the issue #378 "+
			"measurement was exactly -1.000 — screen-right pointed against travel)", dot)
	}
	if dot < 0.999 {
		t.Errorf("braking descent: hAxis·v̂_horiz = %.4f (want ~1.0 — hAxis should be "+
			"the horizontal-velocity direction itself, not merely same-signed)", dot)
	}
}

// TestChaseHAxisSenseStableAcrossAttitudeFlip: acceptance criterion —
// switching the pilot's commanded attitude between surface-prograde and
// surface-retrograde at a fixed velocity must not change which way the
// camera's horizontal axis points. Attitude no longer has any say in
// this axis; only velocity does.
func TestChaseHAxisSenseStableAcrossAttitudeFlip(t *testing.T) {
	cRetro, moon := brakingDescentCraft(t, true)
	camFromBody := cRetro.State.R
	localUp := camFromBody.Scale(1.0 / camFromBody.Norm())
	hAxisRetro := chaseHorizontalAxis(cRetro, moon, camFromBody, localUp)

	cPro, _ := brakingDescentCraft(t, false)
	hAxisPro := chaseHorizontalAxis(cPro, moon, camFromBody, localUp)

	if dot := hAxisRetro.Dot(hAxisPro); dot < 0.999 {
		t.Errorf("chase axis changed when attitude flipped prograde<->retrograde at a "+
			"fixed velocity: hAxisRetro·hAxisPro = %.4f (want ~1.0 — pointing the nose "+
			"around must not mirror the world)", dot)
	}
}

// TestChaseHAxisFallsBackToEastBelowSpeedFloor: acceptance criterion —
// a pad-bound vessel (zero *surface-relative* velocity) must still get
// surface-frame east, unchanged from before this fix. Uses the same
// pad-spawn helper the vertical-climb regression test below relies on,
// but asserts the floor directly on a Landed, unignited craft rather
// than mid-ascent.
//
// Note: c.State.V (inertial) is NOT zero here — a landed craft
// co-rotates with the body, so it carries the body's rotational
// velocity at that latitude (~408 m/s at KSC's 28.6°N). It's the
// *air-relative* velocity (physics.AirRelativeVelocity, what
// chaseHorizontalAxis actually uses) that's ~0 for a vessel sitting
// still on the ground — that's the quantity this test's floor check
// is really about.
func TestChaseHAxisFallsBackToEastBelowSpeedFloor(t *testing.T) {
	_, c := spawnSaturnVOnPad(t)
	if got := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary).Norm(); got > chaseHorizSpeedFloorMps {
		t.Fatalf("setup: pad-bound craft should be at rest relative to the ground, "+
			"got |v_rel|=%.6f m/s (>= floor %.2f)", got, chaseHorizSpeedFloorMps)
	}

	camFromBody := c.State.R
	localUp := camFromBody.Scale(1.0 / camFromBody.Norm())
	hAxis := chaseHorizontalAxis(c, c.Primary, camFromBody, localUp)

	rR := render.Vec3{X: c.State.R.X, Y: c.State.R.Y, Z: c.State.R.Z}
	eastR := render.BodyFrameEast(c.Primary, rR)
	eastV := orbital.Vec3{X: eastR.X, Y: eastR.Y, Z: eastR.Z}
	if dot := hAxis.Dot(eastV); dot < 0.999 {
		t.Errorf("pad-bound vessel (V=0): hAxis·east = %.4f (want ~1.0 — a stationary "+
			"vessel has no direction of travel, so the axis must fall back to "+
			"surface-frame east, matching pre-fix behaviour)", dot)
	}
}

// TestDescentArcAheadTrailBehindOnScreen — acceptance criterion: the
// descent arc/impact point projects to screen-right (ahead, ok=true
// side of centre) and a trail breadcrumb behind the vessel projects to
// screen-left, using the real DescentCorridorFor forecast and the real
// LaunchView.Render pipeline (not a hand-rolled projection), on the
// same braking-descent scenario as the dot-product tests above.
func TestDescentArcAheadTrailBehindOnScreen(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	sys := w.System()
	moon := sys.FindBody("Moon")
	if moon == nil {
		t.Fatal("setup: Moon not found in default system")
	}
	c := w.ActiveCraft()
	c.Primary = *moon
	c.Landed = false
	c.Crashed = false
	c.State.R = orbital.Vec3{X: moon.RadiusMeters() + 20_000}
	c.State.V = orbital.Vec3{X: -40, Y: 400}
	c.State.M = c.TotalMass()
	vRel := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary)
	c.CurrentAttitudeDir = vRel.Scale(-1.0 / vRel.Norm()) // braking: nose backwards

	// A trail breadcrumb ~60s behind the current position (roughly
	// along -V — good enough for a directional check over a short
	// baseline), stored body-fixed the way maybeSampleLaunchTrail does.
	pastWorld := c.State.R.Sub(c.State.V.Scale(60))
	pastUnit := pastWorld.Scale(1.0 / pastWorld.Norm())
	pastAlt := pastWorld.Norm() - moon.RadiusMeters()
	pastLat, pastLon := render.WorldToBodyFixed(*moon, render.Vec3{X: pastUnit.X, Y: pastUnit.Y, Z: pastUnit.Z}, w.Clock.SimTime)
	w.LaunchTrail = []sim.TrailPoint{{LatDeg: pastLat, LonDeg: pastLon, AltM: pastAlt, SampledAt: w.Clock.SimTime}}

	corridor, descending := sim.DescentCorridorFor(c, sim.DescentPredictHorizon)
	if !descending {
		t.Fatal("setup: expected the scenario to gate as descending")
	}
	if len(corridor.Impact.Path) < 2 {
		t.Fatal("setup: expected a forecast impact path")
	}

	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	v.Render(w, 80, 24)

	pxCenter := v.canvas.Cols()                               // canvas pxW = cols*2, so pxW/2 == cols
	impactPx, _, _ := v.canvas.Project(corridor.Impact.Point) // body-relative; bodyCentre is the origin
	if impactPx <= pxCenter {
		t.Errorf("descent impact point projected at px=%d, canvas centre=%d — want strictly "+
			"right of centre (ahead, in the direction of travel)", impactPx, pxCenter)
	}

	trailWorld := render.BodyFixedToWorld(*moon, pastLat, pastLon, w.Clock.SimTime)
	trailPt := orbital.Vec3{X: trailWorld.X, Y: trailWorld.Y, Z: trailWorld.Z}.Scale(moon.RadiusMeters() + pastAlt)
	trailPx, _, _ := v.canvas.Project(trailPt)
	if trailPx >= pxCenter {
		t.Errorf("trail breadcrumb projected at px=%d, canvas centre=%d — want strictly "+
			"left of centre (behind, opposite the direction of travel)", trailPx, pxCenter)
	}
}

// setAirRelativeFlareVelocity sets c.State.V so that
// physics.AirRelativeVelocity(c.State.R, c.State.V, moon) — the
// quantity chaseHorizontalAxis/chaseHAxis actually consume — comes out
// to exactly {X: radialMps, Z: horizZMps}. The Moon is tidally locked,
// so a fixed body-frame position still co-rotates with it at a
// non-trivial rate (~4.6 m/s at low lunar altitude); setting c.State.V
// (inertial) directly, as an earlier version of these tests did, lets
// that co-rotation term leak into the "horizontal" component and
// silently invalidates a floor/sign-reversal test built around a
// specific air-relative magnitude. Adding back the co-rotation term
// (physics.AtmosphereOmega(moon).Cross(r)) cancels it out.
func setAirRelativeFlareVelocity(c *spacecraft.Spacecraft, moon bodies.CelestialBody, radialMps, horizZMps float64) {
	omegaCrossR := physics.AtmosphereOmega(moon).Cross(c.State.R)
	c.State.V = orbital.Vec3{X: radialMps, Z: horizZMps}.Add(omegaCrossR)
}

// touchdownFlareCraft builds a low-altitude Moon craft with a
// horizontal velocity component along body-frame Z — deliberately NOT
// aligned with body-frame east (which sits along Y for a position on
// the X axis; see render.BodyFrameEast) — so a latch test can tell
// "held the prior axis" apart from "snapped to the east fallback" by
// dot product instead of the two directions being coincidentally
// close. horizZMps is the horizontal (Z) component of AIR-RELATIVE
// velocity; the radial (X) component is a small fixed descent rate.
func touchdownFlareCraft(t *testing.T, horizZMps float64) (*spacecraft.Spacecraft, bodies.CelestialBody, orbital.Vec3, orbital.Vec3) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	sys := w.System()
	moon := sys.FindBody("Moon")
	if moon == nil {
		t.Fatal("setup: Moon not found in default system")
	}
	c := w.ActiveCraft()
	c.Primary = *moon
	c.Landed = false
	c.Crashed = false
	c.State.R = orbital.Vec3{X: moon.RadiusMeters() + 500}
	setAirRelativeFlareVelocity(c, *moon, -2, horizZMps)
	c.State.M = c.TotalMass()
	camFromBody := c.State.R
	localUp := camFromBody.Scale(1.0 / camFromBody.Norm())
	return c, *moon, camFromBody, localUp
}

// TestChaseHAxisLatchesThroughSpeedFloorAtTouchdown — issue #380 review
// finding: chaseHorizontalAxis was stateless in horizontal velocity, so
// the final flare before touchdown (the pilot deliberately nulling
// horizontal speed) crosses chaseHorizSpeedFloorMps and would snap the
// whole scene to an unrelated surface-frame-east default at exactly the
// moment it costs the pilot most. LaunchView.chaseHAxis must instead
// hold the last velocity-derived axis through that dip.
func TestChaseHAxisLatchesThroughSpeedFloorAtTouchdown(t *testing.T) {
	// 5 m/s horizontal — comfortably above chaseHorizSpeedFloorMps
	// (0.1) — establishes a real latch.
	c, moon, camFromBody, localUp := touchdownFlareCraft(t, 5.0)
	v := NewLaunchView(launchThemeForTest(), NewOrbitView(launchThemeForTest()))
	axisBefore := v.chaseHAxis(c, moon, camFromBody, localUp)

	// Final flare: horizontal speed nulled to 0.01 m/s, well under the
	// floor. Same craft pointer, same LaunchView — this is what
	// consecutive frames during touchdown look like.
	setAirRelativeFlareVelocity(c, moon, -2, 0.01)
	axisAfter := v.chaseHAxis(c, moon, camFromBody, localUp)

	if dot := axisBefore.Dot(axisAfter); dot < 0.999 {
		t.Errorf("axis moved across the speed-floor dip at touchdown: "+
			"before·after = %.4f (want ~1.0 — should hold, not recompute)", dot)
	}

	// Prove it didn't merely coincide with holding — check it did NOT
	// snap to the (deliberately different) surface-frame-east fallback.
	eastV := chaseSurfaceEastAxis(moon, camFromBody)
	if dot := axisAfter.Dot(eastV); dot > 0.5 {
		t.Errorf("axis after the dip aligned with surface-frame east (dot=%.4f) — "+
			"looks like it snapped to the fallback instead of latching", dot)
	}
}

// TestChaseHAxisLatchStaysLevelAsTheBodyTurns (2026-11-03): an LM landed
// in the session keeps its touchdown latch while parked, but the Moon turns
// it with the surface. Warping 2 h turned the latched axis ~0.7° out of
// level, and the ground circle (which assumes a level axis) drew ~130 m
// below the LM. The latch must stay perpendicular to the current local up.
func TestChaseHAxisLatchStaysLevelAsTheBodyTurns(t *testing.T) {
	c, moon, camFromBody, localUp := touchdownFlareCraft(t, 5.0)
	v := NewLaunchView(launchThemeForTest(), NewOrbitView(launchThemeForTest()))
	latched := v.chaseHAxis(c, moon, camFromBody, localUp)

	// Landed, parked, and turned 1° with the surface (about the axis the
	// latch lies along would leave it level, so turn about local up × it).
	c.Landed = true
	turn := localUp.Cross(latched)
	turn = turn.Scale(1 / turn.Norm())
	ang := 1.0 * math.Pi / 180
	r := camFromBody.Scale(math.Cos(ang)).Add(turn.Cross(camFromBody).Scale(math.Sin(ang)))
	c.State.R = r
	c.State.V = physics.AtmosphereOmega(moon).Cross(r)
	up := r.Scale(1 / r.Norm())

	axis := v.chaseHAxis(c, moon, r, up)
	if d := math.Abs(axis.Dot(up)); d > 1e-9 {
		t.Errorf("latched axis is %.4f° out of level after a 1° turn, want level", math.Asin(d)*180/math.Pi)
	}
	if n := axis.Norm(); math.Abs(n-1) > 1e-9 {
		t.Errorf("latched axis has length %.6f, want 1", n)
	}
	if d := axis.Dot(latched); d < 0.999 {
		t.Errorf("latched axis swung away from the touchdown heading: dot %.4f", d)
	}
}

// TestChaseHAxisDoesNotFlipOnSignReversalOvershoot — issue #380 review
// finding: a braking overshoot that carries horizontal velocity through
// zero to the opposite sign, while staying inside the
// chaseHorizSpeedFloorMps dead zone the whole time, must not flip the
// chase-cam 180°. The latch should hold across the sign change as long
// as the magnitude never re-clears the floor.
func TestChaseHAxisDoesNotFlipOnSignReversalOvershoot(t *testing.T) {
	// +5 m/s horizontal (above floor) establishes the latch.
	c, moon, camFromBody, localUp := touchdownFlareCraft(t, 5.0)
	v := NewLaunchView(launchThemeForTest(), NewOrbitView(launchThemeForTest()))
	axisBefore := v.chaseHAxis(c, moon, camFromBody, localUp)

	// Overshoot: horizontal component reverses sign to -0.05 m/s —
	// magnitude 0.05 < chaseHorizSpeedFloorMps (0.1), so this is still
	// inside the dead zone despite crossing zero.
	setAirRelativeFlareVelocity(c, moon, -2, -0.05)
	axisAfter := v.chaseHAxis(c, moon, camFromBody, localUp)

	if dot := axisBefore.Dot(axisAfter); dot < 0.999 {
		t.Errorf("axis flipped across a sub-floor sign reversal: "+
			"before·after = %.4f (want ~1.0, not ~-1.0)", dot)
	}
}

// TestChaseHAxisResetsOnLiftoffAfterTouchdownLatch — issue #380 review,
// second round: the touchdown latch is right to hold WHILE a vessel
// sits parked (the scene is static, nothing visibly moves), but wrong
// once the SAME vessel relaunches. The early vertical climb's
// horizontal speed stays under chaseHorizSpeedFloorMps for seconds, not
// one tick (TestChaseHAxisStaysEastDuringVerticalClimb measures ~0.014
// m/s there), so without an explicit reset the latch would hold the
// heading from whenever the vessel touched down — an arbitrary
// direction from a previous flight, unrelated to the new ascent — for
// that whole window instead of the surface-frame-east a fresh pad spawn
// shows.
//
// End-to-end sequence pinned here: land travelling in a distinct
// non-east horizontal direction, confirm the latch holds through
// touchdown itself (Landed false->true must NOT reset it — that would
// reintroduce the touchdown mirroring this latch exists to prevent),
// then lift off (Landed true->false) and confirm the still-near-zero
// early-climb horizontal speed now renders surface-frame east rather
// than the stale touchdown heading.
func TestChaseHAxisResetsOnLiftoffAfterTouchdownLatch(t *testing.T) {
	// Distinct, non-east horizontal direction: air-relative velocity
	// along body-frame Z (east sits along Y here — see
	// touchdownFlareCraft's doc comment). 5 m/s, comfortably above the
	// floor, establishes a real latch while still descending.
	c, moon, camFromBody, localUp := touchdownFlareCraft(t, 5.0)
	v := NewLaunchView(launchThemeForTest(), NewOrbitView(launchThemeForTest()))

	axisDescending := v.chaseHAxis(c, moon, camFromBody, localUp)
	eastV := chaseSurfaceEastAxis(moon, camFromBody)
	if dot := axisDescending.Dot(eastV); dot > 0.5 {
		t.Fatalf("setup: descending axis should not already be east-ish (dot=%.4f) — "+
			"the test needs a heading clearly distinguishable from the fallback", dot)
	}

	// Touchdown: Landed flips false -> true (applySurfaceArrival,
	// internal/sim/lifecycle.go). Horizontal air-relative velocity
	// nulls to co-rotating (~0), as a real soft landing leaves it.
	c.Landed = true
	setAirRelativeFlareVelocity(c, moon, 0, 0)
	axisLanded := v.chaseHAxis(c, moon, camFromBody, localUp)
	if dot := axisDescending.Dot(axisLanded); dot < 0.999 {
		t.Errorf("axis moved across touchdown itself: descending·landed = %.4f "+
			"(want ~1.0 — the latch must hold through landing, not reset there)", dot)
	}

	// Liftoff: Landed flips true -> false (StartManualBurn /
	// planted-node ignition, internal/sim/maneuver.go). Horizontal
	// speed during the early vertical climb is integrator noise, well
	// under the floor — same order of magnitude as
	// TestChaseHAxisStaysEastDuringVerticalClimb's ~0.014 m/s and a
	// fresh pad spawn's early frames.
	c.Landed = false
	setAirRelativeFlareVelocity(c, moon, -2, 0.01)
	axisAscending := v.chaseHAxis(c, moon, camFromBody, localUp)

	if dot := axisAscending.Dot(eastV); dot < 0.999 {
		t.Errorf("post-liftoff axis is not surface-frame east: dot(ascending,east) = %.4f "+
			"(want ~1.0 — a relaunch should start from the same fallback a fresh pad "+
			"spawn gets)", dot)
	}
	if dot := axisAscending.Dot(axisLanded); dot > 0.5 {
		t.Errorf("post-liftoff axis still resembles the stale touchdown heading: "+
			"dot(ascending,landed) = %.4f (want small — liftoff should have cleared "+
			"the touchdown latch)", dot)
	}
}

// During vertical climb (Radial+, no pitch trim), the chase-cam's
// horizontal axis must remain body-frame east. v0.11.0 ships with
// epsilon = 1e-9 in chaseHorizontalAxis, which is below the per-tick
// slew lag between CurrentAttitudeDir (snapped to last tick's commanded
// direction) and localUp (= r̂_craft after this tick's integration).
// At Earth's rotation rate, one 50 ms tick separates the two by
// ω·Δt ≈ 3.6e-6 rad — six orders of magnitude above the epsilon — so
// the projection picks up that lag and flips hAxis to the slew-lag
// direction (≈ west during eastward body rotation). Visually, the
// chase-cam reverses east↔west during the first seconds of liftoff
// until the player applies pitch trim. Asserts the bug: hAxis after
// one engine-on tick should still align with body-frame east, not
// some lag-driven horizontal.
func TestChaseHAxisStaysEastDuringVerticalClimb(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	// Engine on. StartManualBurn clears Landed, the integrator takes
	// over, slew advances CurrentAttitudeDir each tick.
	w.StartManualBurn()
	if c.Landed {
		t.Fatal("setup: StartManualBurn did not clear Landed")
	}
	// Advance one physics tick (50 ms base step). The integrator
	// will move r̂_craft slightly east relative to the snapped
	// CurrentAttitudeDir.
	for i := 0; i < 20; i++ { // ~1 sim-second
		w.Tick()
	}

	camFromBody := c.State.R
	localUp := camFromBody.Scale(1.0 / camFromBody.Norm())
	hAxis := chaseHorizontalAxis(c, c.Primary, camFromBody, localUp)

	rR := render.Vec3{X: c.State.R.X, Y: c.State.R.Y, Z: c.State.R.Z}
	eastR := render.BodyFrameEast(c.Primary, rR)
	eastV := orbital.Vec3{X: eastR.X, Y: eastR.Y, Z: eastR.Z}

	dotEast := hAxis.Dot(eastV)
	if dotEast < 0.5 {
		t.Errorf("chase hAxis drifted off body-frame east during vertical climb: "+
			"hAxis·east = %.4f (want > 0.5; negative = the axis flipped west)", dotEast)
	}
}

// LUT sprite stride: the 9-row mobile-launcher must still be visible
// after a few seconds of vertical climb. Slice-2-as-shipped sized each
// sprite cell by `scaleMPerCell` in world (label says "metres per
// cell"), but `scaleMPerCell` is actually m-per-pixel — the canvas
// stores 4 pixels per terminal row × 2 pixels per terminal column.
// At altitude ≥ a few metres the 9-row sprite collapsed into ~2 cells
// of screen Y and disappeared entirely once the rocket climbed past
// it (verified live: Saturn V on KSC, altitude 4 m → zero LUT glyphs
// in the rendered canvas). Regression: just off the pad the tower still stands
// at its 60 m, 15 rows at the opening zoom.
func TestLaunchTowerStaysVisibleDuringEarlyAscent(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	// Simulate ~3 m altitude without going through engine ignition
	// (avoids slew + Q + thrust noise muddying the test). Bypass
	// Landed and lift the craft ~3 m radially.
	c.Landed = false
	rNorm := c.State.R.Norm()
	c.State.R = c.State.R.Scale((rNorm + 3.0) / rNorm)

	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	v.Render(w, 200, 50)

	rows := 0
	for r := range v.canvas.Rows() {
		if towerInk(v, r, r) > 0 {
			rows++
		}
	}
	if rows < 14 || rows > 16 {
		t.Errorf("the tower covers %d canvas rows at 3 m, want about 15 (60 m at 1 m a dot)", rows)
	}
}

// TestLaunchTowerRecedesAsRocketClimbs — v0.11.3 playtest fix: the
// original LUT row-stride was `scaleMPerPx · canvasCellPxH`, so the
// LUT's world height scaled with the chase-cam autozoom. As the
// rocket gained altitude, scaleMPerPx grew proportionally, the LUT
// grew with it, and the rocket could never clear the tower — the
// rocket-top-altitude < LUT-top-altitude inequality always held
// (LUT-top = 4/3 × rocket-altitude). The user reported "rocket
// doesn't exceed the LUT top until 1000 m or more."
//
// Fixed by pinning the LUT cell stride to a real-world metres
// constant (towerHeightM = 60 m, stylised from LC-39A's ~135 m crawler tower). Regression
// assertion: at altitude 200 m the rocket is clearly above the
// LUT: the tower is drawn, all of it below the canvas's middle row.
func TestLaunchTowerRecedesAsRocketClimbs(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	// Lift the craft to 200 m altitude (well above the 60 m LUT
	// top). Bypass Landed so the chase-cam sees an in-flight craft.
	c.Landed = false
	rNorm := c.State.R.Norm()
	c.State.R = c.State.R.Scale((rNorm + 200) / rNorm)

	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	width, height := 120, 40
	out := v.Render(w, width, height)

	mid := v.canvas.Rows() / 2
	if n := towerInk(v, 0, mid-1); n != 0 {
		t.Errorf("%d cells of tower above the rocket's middle at 200 m:\n%s", n, out)
	}
	if towerInk(v, mid, 1<<20) == 0 {
		t.Errorf("no tower below the rocket at 200 m:\n%s", out)
	}
}

// Counterpoint to the slew-lag fix: the threshold must remain low
// enough that a real player-applied pitch trim still steers the
// chase-cam. One `>` press = 5° east pitch trim, which puts a 0.087
// east component on commanded attitude (sin 5°) — well above any
// sane slew-lag noise. Assert that with PitchTrim = one step the chase
// hAxis points east, not the fallback default.
func TestChaseHAxisFollowsPitchTrimAfterCommand(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	c.PitchTrim = spacecraft.PitchTrimStepRad // 5° east
	w.StartManualBurn()
	// One tick is enough for slew to advance CurrentAttitudeDir
	// toward the trimmed direction (slew rate is degrees/sec; 1s of
	// ticks covers a full step).
	for i := 0; i < 20; i++ {
		w.Tick()
	}

	camFromBody := c.State.R
	localUp := camFromBody.Scale(1.0 / camFromBody.Norm())
	hAxis := chaseHorizontalAxis(c, c.Primary, camFromBody, localUp)

	rR := render.Vec3{X: c.State.R.X, Y: c.State.R.Y, Z: c.State.R.Z}
	eastR := render.BodyFrameEast(c.Primary, rR)
	eastV := orbital.Vec3{X: eastR.X, Y: eastR.Y, Z: eastR.Z}
	if dotEast := hAxis.Dot(eastV); dotEast < 0.5 {
		t.Errorf("with +5° pitch trim, hAxis should still align with east-ish: "+
			"hAxis·east = %.4f (want > 0.5)", dotEast)
	}
}

// Tower depth-cull: when the camera is on the far hemisphere from the
// launch site, every tower cell sits behind the body and must not
// render. Lift the craft off the pad (Landed=false) and place the
// camera at the antipode of the launch site so the near-hemisphere
// check evaluates negative for every LUT cell. The LUT-unique crown
// glyph must be absent: no ink in the tower's colour.
func TestLaunchTowerCulledOnFarHemisphere(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	c.Landed = false // freeze in place — integrator won't re-snap R
	// Camera at the antipode of the launch site, body-relative.
	// Take whatever R the spawn set up (= padFromBody at simTime 0),
	// negate it so the camera points at the far hemisphere.
	c.State.R = c.State.R.Scale(-1)

	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	w.LaunchZoom = 2e5 // far enough out to have the pad's side of the planet in view
	out := v.Render(w, 120, 40)
	if n := towerInk(v, 0, 1<<20); n != 0 {
		t.Errorf("%d cells of tower from the far side of the planet:\n%s", n, out)
	}
}

// TestRocketSpriteShrinksAsAltitudeGrows (v0.11.5-followup): the
// original v0.11.3 cut passed the autozoom m/cell value through as the
// launch-sprite sub-pixel stride, so the rocket occupied the same
// canvas area regardless of altitude — playtester reported "the
// rocket stays super huge as I zoom out". Fix mirrors the LUT
// precedent (commit b73c54b): pin the sub-pixel stride to
// vesselSubPixelM real-world metres. Regression: at altitude 10 km
// (autozoom ≈ 370 m/cell) the rocket sprite must occupy strictly
// fewer canvas-cell rows than it did on the pad. We can't easily count
// rendered sprite pixels, so this test compares a low-zoom render to
// a high-zoom render and asserts the rendered string differs (a
// sprite that doesn't shrink would render identically in the same
// chase-cam frame regardless of altitude).
func TestRocketSpriteShrinksAsAltitudeGrows(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	c.Landed = false
	rNorm := c.State.R.Norm()
	// Low-zoom: 100 m altitude.
	c.State.R = c.State.R.Scale((rNorm + 100) / rNorm)
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	low := v.Render(w, 120, 40)

	// High-zoom: 10 km altitude.
	rNorm = c.State.R.Norm()
	c.State.R = c.State.R.Scale((rNorm + 9900) / rNorm)
	high := v.Render(w, 120, 40)

	if low == high {
		t.Errorf("rocket sprite must shrink (or otherwise differ) between low-zoom and high-zoom — pre-followup bug had identical render at any altitude")
	}
}

// TestLaunchViewRendersRCSPuffs (v0.11.5 sub-scope 5): firing an RCS
// pulse on the active craft must produce a visible change in the
// LaunchView render — i.e. the chase-cam scene picks up the puff
// pixels in the new white two-shade palette. Compares two renders
// (before vs after a pulse); they must differ.
func TestLaunchViewRendersRCSPuffs(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	before := v.Render(w, 120, 40)

	// Switch to RCS mode and fire a prograde pulse.
	c.EngineMode = spacecraft.EngineRCS
	if !w.FireRCSPulse(spacecraft.BurnPrograde) {
		t.Fatalf("FireRCSPulse(prograde) returned false; setup precondition broken")
	}
	if len(w.RCSPuffs()) == 0 {
		t.Fatalf("after FireRCSPulse, w.RCSPuffs() is empty")
	}
	after := v.Render(w, 120, 40)
	if before == after {
		t.Errorf("LaunchView render unchanged after RCS pulse; expected puff pixels to land in scene")
	}
}

// The launch / landing chase-cam must draw the active craft's
// current-orbit ellipse the same way the orbit-map screens do
// (drawOrbitPath → DrawEllipseClass, Real class). The view is built
// with a nil hudSource so the side chips (which echo velocity /
// apoapsis / inclination and would differ on V alone) are suppressed —
// the orbit ellipse on the canvas becomes the only V-dependent output
// (above the atmosphere the HUD strip's Q / vz / downrange are equal).
// With R fixed and only V flipped bound→hyperbolic, the bound render
// (ellipse drawn) must differ from the hyperbolic one (el.A < 0 fails
// the gate, no ellipse).
func TestLaunchViewRendersCurrentOrbit(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	mu := c.Primary.GravitationalParameter()
	r := c.Primary.RadiusMeters() + 400_000.0 // 400 km LEO, above atmosphere
	vCirc := math.Sqrt(mu / r)

	// Lift the craft off the pad into a clean circular orbit.
	c.Landed = false
	c.State.R = orbital.Vec3{X: r}
	c.State.V = orbital.Vec3{Y: vCirc}

	th := launchThemeForTest()
	v := NewLaunchView(th, nil) // nil hud → isolate the canvas ellipse
	bound := v.Render(w, 120, 40)

	// Same position, but escape-speed velocity → hyperbolic, no
	// bound ellipse to render.
	c.State.V = orbital.Vec3{Y: 2 * vCirc}
	hyperbolic := v.Render(w, 120, 40)

	if bound == hyperbolic {
		t.Error("LaunchView render identical for bound vs hyperbolic trajectory; current-orbit ellipse not drawn")
	}
}

// A landed craft must not draw its orbit, mirroring the orbit screen's
// activeCraftElements ok=false on Landed. A vessel co-rotating with the
// surface has a degenerate ellipse (apoapsis ≈ body radius) that clears
// the pixel gate at launch zoom, so without the Landed skip it would
// paint a phantom arc. Give a landed craft a genuine bound LEO orbit
// vector and confirm flipping that orbit hyperbolic changes nothing —
// the Landed gate suppresses the ellipse either way. nil hudSource
// suppresses the side chips so the canvas ellipse is the only thing
// that could differ.
func TestLaunchViewLandedOrbitNotDrawn(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	if !c.Landed {
		t.Fatal("setup: pad craft should be Landed")
	}
	mu := c.Primary.GravitationalParameter()
	// Place the (still-Landed) craft above the atmosphere so the HUD
	// strip's dynamic-pressure readout reads Q=0 for both velocities.
	r := c.Primary.RadiusMeters() + 400_000.0
	rHat := c.State.R.Scale(1 / c.State.R.Norm())
	c.State.R = rHat.Scale(r)
	vCirc := math.Sqrt(mu / r)
	// A horizontal velocity at this point → bound orbit if the gate
	// didn't skip Landed craft.
	tangent := orbital.Vec3{Z: 1}.Cross(rHat)
	c.State.V = tangent.Scale(vCirc / tangent.Norm())

	th := launchThemeForTest()
	v := NewLaunchView(th, nil) // nil hud → isolate the canvas ellipse
	bound := v.Render(w, 120, 40)

	c.State.V = tangent.Scale(2 * vCirc / tangent.Norm()) // hyperbolic
	hyper := v.Render(w, 120, 40)

	if bound != hyper {
		t.Error("landed-craft scene changed with orbit shape; orbit drawn despite Landed (phantom arc)")
	}
}

// (TestLaunchOrbitSamplesScalesWithProjectedSize retired with
// launchOrbitSamples — ADR 0042 §3 folded the chase-cam's private sample
// budget into the canvas's shared adaptive flattening. The behaviour it
// guarded is now covered by TestLaunchViewOrbitRendersAsLine below plus
// the widgets-level density tests in arc_test.go.)

// End-to-end: the magnified chase-cam must paint a current-orbit ellipse
// that reads as a dotted line, not just the apo/peri markers. Render a
// low circular orbit (nil hud to isolate the canvas) and confirm the
// orbit colour lands on many distinct cells — far more than the marker
// discs alone (a FillDisk-2 + FillDisk-3 cover only a handful of cells).
func TestLaunchViewOrbitRendersAsLine(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	mu := c.Primary.GravitationalParameter()
	r := c.Primary.RadiusMeters() + 200_000.0 // 200 km LEO
	c.Landed = false
	c.State.R = orbital.Vec3{X: r}
	c.State.V = orbital.Vec3{Y: math.Sqrt(mu / r)}

	th := launchThemeForTest()
	v := NewLaunchView(th, nil)
	v.Render(w, 120, 40)

	cells := v.canvas.CountColor(render.ColorCurrentOrbit)
	if cells < 40 {
		t.Errorf("orbit rendered on only %d cells; expected a dotted line (>=40), not just the apsis markers", cells)
	}
}

// Jason 2026-11-11: while the descent forecast is on screen the orbit is the
// lesser line, so it drops to the faint dotted backdrop style; climbing or in
// orbit (TestLaunchViewOrbitRendersAsLine) it stays bright yellow.
func TestLaunchViewOrbitFaintWhileDescending(t *testing.T) {
	w, c := spawnSaturnVOnPad(t)
	mu := c.Primary.GravitationalParameter()
	r := c.Primary.RadiusMeters() + 200_000.0
	c.Landed = false
	c.State.R = orbital.Vec3{X: r}
	c.State.V = orbital.Vec3{X: -150, Y: 0.97 * math.Sqrt(mu/r)}
	if dc, ok := sim.DescentCorridorFor(c, sim.DescentPredictHorizon); !ok || len(dc.Impact.GroundPath) < 2 {
		t.Fatalf("setup: not a descent with a forecast (ok=%v, %d points)", ok, len(dc.Impact.GroundPath))
	}
	v := NewLaunchView(launchThemeForTest(), nil)
	v.Render(w, 120, 40)
	if cells := v.canvas.CountColor(render.ColorCurrentOrbit); cells > 4 {
		t.Errorf("orbit still bright yellow on %d cells while descending; want the faint backdrop style", cells)
	}
	if v.canvas.CountColor(render.ColorDim) == 0 {
		t.Error("no faint ink at all: the orbit was dropped instead of dimmed")
	}
}

// TestLaunchViewRendersDescentWithNilHud (ADR 0051 slice 1 fix-up): a
// bare test fixture with no OrbitView (NewLaunchView(th, nil), the same
// nil hudSource pattern the tests above use to isolate the canvas) must
// not panic when it renders a descending vessel. Render's descending
// branch reaches v.hudSource.cachedDescentStop; without a guard that is
// a nil pointer dereference the moment a test (or, later, a screen) hits
// this path with no hud wired up. Production always passes a real
// OrbitView (app.go), so this never fires today, but slices 2 and 4 add
// tests that render a descending vessel through fixtures like this one.
func TestLaunchViewRendersDescentWithNilHud(t *testing.T) {
	w := descendingMoonCraft(t, 20_000, 120)
	th := launchThemeForTest()
	v := NewLaunchView(th, nil)
	v.Render(w, 200, 60)
}

// #611: a negative downrange means no launch site; the field is left out and
// the rest of the strip is unchanged.
func TestFormatLaunchHUDOmitsDownrangeWithoutALaunchSite(t *testing.T) {
	got := formatLaunchHUD(0, -1, 0, 0, "")
	want := "T+ 00:00:00  Q: 0.000 kPa (max 0.000)"
	if got != want {
		t.Errorf("\n got: %q\nwant: %q", got, want)
	}
}

// #611: the strip of an orbit-spawned vessel carries T+ and Q but no
// downrange; the same vessel with a launch site (and off its pad) shows one.
func TestLaunchStripDownrangeFollowsHasLaunchSite(t *testing.T) {
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	c.Landed = false
	if c.HasLaunchSite {
		t.Fatal("setup: the seed vessel was spawned in orbit and has no launch site")
	}
	hud := v.composeHUDLine(w, c)
	if !strings.Contains(hud, "T+ ") || !strings.Contains(hud, "Q:") || strings.Contains(hud, "downrange") {
		t.Errorf("orbit-spawn strip = %q, want T+ and Q: with no downrange", hud)
	}
	c.HasLaunchSite = true
	if hud := v.composeHUDLine(w, c); !strings.Contains(hud, "downrange:") {
		t.Errorf("strip with a launch site = %q, want a downrange field", hud)
	}
}

// chaseHorizontalAxis computes the projection-plane horizontal axis
// STATELESSLY: the surface-relative velocity's horizontal component,
// normalised, falling back to surface-frame east at the craft's
// surface point when that horizontal speed is near zero (rocket on
// the pad / a pure vertical climb or drop).
//
// Issue #378: this used to derive X from CurrentAttitudeDir — the
// *commanded* attitude — projected onto the local horizontal. That is
// the same instruction as "align with travel" during an ascent's
// gravity turn (nose and velocity point the same way), but on a
// braking descent the pilot points surface-retrograde, so the old
// rule pointed screen-right *against* travel: an exact -1.000 dot
// product between the old axis and horizontal velocity, i.e. the
// whole surface view mirrored rather than merely skewed. Orienting by
// velocity instead gives one rule for both halves of the surface view
// and makes screen-right "the way the vessel is going," always — the
// nose can then draw pointing left during a braking burn instead of
// the world flipping to keep it pointing right.
//
// Uses physics.AirRelativeVelocity (not the raw inertial V) to match
// descentKinematics — the surface view is a ground-relative
// instrument, and a fast-rotating primary would otherwise reintroduce
// a smaller version of the same disagreement between the camera axis
// and what the ground actually does underneath the craft.
//
// Speed floor: chaseHorizSpeedFloorMps. Below it the horizontal
// velocity is noise (numerical residue at rest on the pad, or the
// per-tick integrator wobble during a near-vertical climb — the same
// class of noise v0.11.1's chaseHorizEpsilon threshold used to guard
// against on the attitude vector) rather than a meaningful direction
// of travel, so the axis falls back to surface-frame east.
//
// Test-only reference: the stateless rule the production scene used to
// call directly, composed from chaseHorizVelocityAxis and
// chaseSurfaceEastAxis, which the dot-product tests pin. The render path
// goes through the stateful LaunchView.chaseHAxis in launch.go, which
// latches so this fallback isn't reached at every touchdown (#380).
func chaseHorizontalAxis(c *spacecraft.Spacecraft, body bodies.CelestialBody, camFromBody, localUp orbital.Vec3) orbital.Vec3 {
	if axis, ok := chaseHorizVelocityAxis(c, body, camFromBody, localUp); ok {
		return axis
	}
	return chaseSurfaceEastAxis(body, camFromBody)
}

// shipV renders the V view with the aimed site of the given kind and the
// vessel altM straight above it, in forced truecolor (an unforced colour
// assertion is vacuous). It returns the raw frame and the canvas's bottom-row
// ground background.
func shipV(t *testing.T, kind sim.SiteKind, altM float64) (frame string, ground render.Color) {
	frame, v, _ := shipVView(t, kind, altM)
	return frame, v.canvas.CellBackground(v.canvas.Cols()/2, v.canvas.Rows()-1)
}

func shipVView(t *testing.T, kind sim.SiteKind, altM float64) (string, *LaunchView, *sim.World) {
	t.Helper()
	forceTrueColor(t)
	w := moonSiteDescentWorld(t, false)
	w.Sites[0].Kind = kind
	st, ok := w.ProximityState()
	if !ok {
		t.Fatal("no proximity state on a site")
	}
	c := w.ActiveCraft()
	up := st.TargetWorld.Sub(w.BodyPosition(c.Primary)).Unit()
	c.State.R = up.Scale(c.Primary.RadiusMeters() + altM)
	c.State.V = orbital.Vec3{}
	v := NewLaunchView(launchThemeForTest(), NewOrbitView(launchThemeForTest()))
	return v.Render(w, DesignWidth, DesignHeight), v, w
}

// Close up the ship is its real 91 m deck, its top level with the ground the
// vessel stands on, instead of the three-cell mark.
func TestLaunchViewDeckToScale(t *testing.T) {
	frame, v, w := shipVView(t, sim.SitePoint, 0)
	if strings.Contains(ansi.Strip(frame), "▄⚑") {
		t.Error("the ▄⚑▄ mark is drawn over the deck")
	}
	c := w.ActiveCraft()
	v.hulls.drawn = dotBox{}
	v.drawTargetSiteMarks(w, orbital.Vec3{}, c.State.R)
	deck := v.hulls.drawn
	if got, want := float64(deck.x1-deck.x0), 91*v.canvas.Scale(); math.Abs(got-want) > 2 {
		t.Errorf("deck is %v dots wide, want %.1f", got, want)
	}
	_, ground, _ := v.canvas.Project(c.State.R.Unit().Scale(c.Primary.RadiusMeters()))
	if d := deck.y0 - ground; d < -1 || d > 1 {
		t.Errorf("deck top is at dot row %d, the ground at %d", deck.y0, ground)
	}
}

// #1034: coming down onto a drone ship the V view's ground is the ocean and
// the ship is a ▄⚑▄ deck; a land LZ, or a ship still far off (a climb whose LZ
// is a ship downrange), keeps the land look.
func TestLaunchViewShipSeaAndDeckNearTheShip(t *testing.T) {
	sea := darkenHex(string(render.ColorEarthOcean), groundTintDarkenFrac)
	frame, ground := shipV(t, sim.SitePoint, 3000)
	if ground != sea {
		t.Errorf("near a ship: ground bg = %q, want ocean %q", ground, sea)
	}
	if !strings.Contains(ansi.Strip(frame), "▄⚑▄") {
		t.Errorf("near a ship: no ▄⚑▄ deck in the frame")
	}
	for name, c := range map[string]struct {
		kind sim.SiteKind
		alt  float64
	}{"land LZ near": {sim.SiteFlag, 3000}, "ship far": {sim.SitePoint, 100000}} {
		frame, ground := shipV(t, c.kind, c.alt)
		if ground == sea {
			t.Errorf("%s: ground is ocean", name)
		}
		if strings.Contains(ansi.Strip(frame), "▄⚑▄") {
			t.Errorf("%s: deck drawn", name)
		}
	}
}

// The near distance is the flag-reveal range, the boundary included.
func TestShipSeaNearBoundary(t *testing.T) {
	for _, c := range []struct {
		onShip bool
		rng    float64
		want   bool
	}{
		{true, sim.SiteRevealRangeM, true},
		{true, sim.SiteRevealRangeM + 1, false},
		{false, 0, false},
	} {
		if got := shipSeaNear(c.onShip, c.rng); got != c.want {
			t.Errorf("shipSeaNear(%v, %g) = %v, want %v", c.onShip, c.rng, got, c.want)
		}
	}
}

// ADR 0072 slice 3: the launch view's canvas follows the player's Look, read
// from the OrbitView it shares settings with.
func TestLaunchViewCanvasFollowsTheLookSetting(t *testing.T) {
	th := launchThemeForTest()
	hud := NewOrbitView(th)
	v := NewLaunchView(th, hud)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	for set, want := range map[settings.Look]widgets.Look{
		settings.LookSolidCoarse: widgets.LookSolidCoarse,
		settings.LookSolidFine:   widgets.LookSolidFine,
		settings.LookDots:        widgets.LookDots,
	} {
		s := settings.Default()
		s.SetLook(set)
		hud.SetSettings(s)
		v.Render(w, 120, 40)
		if got := v.canvas.Look(); got != want {
			t.Errorf("%s: launch canvas look %d, want %d", set, got, want)
		}
	}
}

// frameExact must draw the same rounded border as lipgloss does round a block
// whose lines are all innerCols wide, in every colour profile.
func TestFrameExactMatchesLipgloss(t *testing.T) {
	for _, prof := range []termenv.Profile{termenv.Ascii, termenv.ANSI256, termenv.TrueColor} {
		lipgloss.SetColorProfile(prof)
		for _, fg := range []lipgloss.TerminalColor{lipgloss.Color("4"), lipgloss.Color("#1F5F93"), lipgloss.NoColor{}} {
			for _, rows := range []int{1, 3, 25} {
				var lines []string
				for r := 0; r < rows; r++ {
					lines = append(lines, "⠀⣿"+lipgloss.NewStyle().Foreground(lipgloss.Color("#FFD93D")).Render("➤")+strings.Repeat("▚", 6)+string(rune(0x2800+r))+"│")
				}
				content := strings.Join(lines, "\n")
				inner := lipgloss.Width(lines[0])
				want := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(fg).Render(content)
				if got := frameExact(content, inner, fg); got != want {
					t.Fatalf("profile %v fg %v rows %d:\n got %q\nwant %q", prof, fg, rows, got, want)
				}
			}
		}
	}
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
}

// A parked rocket stands on the ground, not in it: at the closest zoom its
// lowest dot is at the ground line, where a Falcon's legs end too.
func TestLaunchViewHullStandsOnTheGround(t *testing.T) {
	w, v := fhOnPad(t, settings.LookDots, 1, false)
	c := w.ActiveCraft()
	for _, stages := range [][]spacecraft.Stage{c.Stages, stagesOf(t, "f9-s1")} {
		c.Stages = stages
		w.LaunchZoom = sim.LaunchClosestMPerDot
		v.Render(w, 140, 40)
		v.canvas.Clear()
		ground := c.State.R
		v.canvas.Center(ground)
		h := buildTurnedHull(c)
		if !v.drawHull(&h, c, ground, ground.Unit()) {
			t.Fatal("no hull")
		}
		_, want, _ := v.canvas.Project(ground)
		low := 0
		for y := range v.canvas.Rows() * 4 {
			for x := range v.canvas.Cols() * 2 {
				if v.canvas.SubPixelSet(x, y) {
					low = y
				}
			}
		}
		if low < want-1 || low > want+1 {
			t.Errorf("%s: lowest dot on row %d, the ground is row %d", c.Stages[0].Name, low, want)
		}
	}
}

// A vessel parked at the pad draws the same scene every time while the planet
// turns under it: no cell between the rocket and the tower flips (#1163).
func TestLaunchViewParkedSceneHoldsStill(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	for _, look := range settings.LookSteps {
		for _, tc := range []struct {
			id   string
			zoom float64
		}{{"Falcon-Heavy", 0}, {"Falcon-Heavy", 0.2}, {"Falcon-9-Dragon", 0}, {"SLS-Orion", 0}} {
			zoom := tc.zoom
			w, v := fhOnPad(t, look, 1, false)
			if tc.id != "Falcon-Heavy" { // the Falcon 9 puts the ground on exactly half a dot
				w.Crafts = nil
				if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: tc.id, ParentBodyID: "earth", Launchpad: true, Latitude: 28.6083, LongitudeOffset: -80.604}); err != nil {
					t.Fatal(err)
				}
				w.SetActiveCraftIdx(0)
				w.ViewMode = sim.ViewLaunch
			}
			v.hudSource.declutter = true
			w.LaunchZoom = zoom
			scene := func() string {
				v.Render(w, 140, 40)
				return v.canvas.String()
			}
			first := scene()
			for i := range 200 {
				w.Tick()
				if got := scene(); got != first {
					a, b := strings.Split(first, "\n"), strings.Split(got, "\n")
					for y := range a {
						if a[y] != b[y] {
							t.Fatalf("%s, %s at zoom %v, tick %d: canvas row %d changed\n%s\n%s", tc.id, look, zoom, i, y, a[y], b[y])
						}
					}
				}
			}
		}
	}
}

// The tower stands clear of the rocket beside it: sky between them in every
// row, for the two widest vessels (#1163: they used to share cells).
func TestLaunchTowerStandsClearOfTheRocket(t *testing.T) {
	_, sat := spawnSaturnVOnPad(t)
	fh, _ := fhOnPad(t, settings.LookDots, 1, false)
	for _, stages := range [][]spacecraft.Stage{sat.Stages, fh.ActiveCraft().Stages} {
		hi := buildTurnedHull(&spacecraft.Spacecraft{Stages: stages, CurrentAttitudeDir: orbital.Vec3{X: 1}}).hi
		for _, r := range launchTower.rounds {
			if gap := math.Min(r.base.Y, r.base.Y+r.axis.Y*r.lenM) - hi.Y; gap < 2 {
				t.Fatalf("%s: the tower is %.1f m from the hull, want at least 2 m, a cell at the opening zoom", stages[0].Name, gap)
			}
		}
	}
}

// Your Target keeps a green glyph over its hull, and a deployed chute is drawn
// over the vessel under it.
func TestLaunchViewHullKeepsTargetGlyphAndCanopy(t *testing.T) {
	w, v := fhOnPad(t, settings.LookDots, 1, false)
	ownIdx := w.ActiveCraftIdx
	if _, err := w.SpawnCraft(sim.SpawnSpec{Alongside: true, LoadoutID: spacecraft.LoadoutSaturnVID}); err != nil {
		t.Fatal(err)
	}
	own, other := w.Crafts[ownIdx], w.Crafts[len(w.Crafts)-1]
	other.State, other.CurrentAttitudeDir = own.State, own.CurrentAttitudeDir
	w.SetActiveCraftIdx(ownIdx)
	w.ViewMode = sim.ViewLaunch
	v.Render(w, 140, 40)
	if n := v.canvas.CountOverlayColor(render.ColorTarget); n != 0 {
		t.Fatalf("setup: %d green glyphs with no target", n)
	}
	w.SetTargetCraft(len(w.Crafts) - 1)
	v.Render(w, 140, 40)
	if n := v.canvas.CountOverlayColor(render.ColorTarget); n != 1 {
		t.Errorf("%d green glyphs on the target's hull, want 1", n)
	}
	if strings.Contains(v.canvas.String(), "+") {
		t.Error("the pad's cross shows through the rocket standing on it")
	}
	if n := hullInkRows(v.canvas, canopyColor, 0, 1<<20); n != 0 {
		t.Fatalf("setup: %d canopy cells with the chute packed", n)
	}
	w.ActiveCraft().ChuteState = spacecraft.ChuteDeployed
	v.Render(w, 140, 40)
	if hullInkRows(v.canvas, canopyColor, 0, 1<<20) == 0 {
		t.Error("no canopy over a vessel with its chute out")
	}
}

// The air scale never writes on the rocket: a label or a tick the hull covers is
// left out, and the rest of the scale stays.
func TestLaunchViewAirScaleStaysOffTheHull(t *testing.T) {
	for _, zoom := range []float64{0, 0.2} {
		w, c := spawnSaturnVOnPad(t)
		w.StartManualBurn()
		c.Throttle = 1
		for range 20 {
			w.Tick()
		}
		w.LaunchZoom = zoom
		th := launchThemeForTest()
		v := NewLaunchView(th, NewOrbitView(th))
		v.hudSource.declutter = true
		v.Render(w, 140, 40)
		h := buildTurnedHull(c)
		scene := v.canvas.String()
		halfCols := int(h.hi.Y*v.canvas.Scale()/2) - 1 // inside the narrowest barrel's edge
		if halfCols < 1 {
			t.Fatal("setup: the hull is under two cells wide")
		}
		mid, rows := v.canvas.Cols()/2, v.canvas.Rows()
		for r := rows/2 - 3; r < rows; r++ { // S-II and S-IC, 10 m wide, from here down
			for col := mid - halfCols; col <= mid+halfCols; col++ {
				if g := canvasCellRuneAt(t, scene, r, col); strings.ContainsRune("▶│┴kmQ0123456789", g) {
					t.Errorf("zoom %v: %q on the hull at column %d, row %d", zoom, g, col, r)
				}
			}
		}
		if zoom == 0 && !strings.Contains(scene, "▶") {
			t.Error("the scale lost your altitude's mark beside the rocket")
		}
	}
}
