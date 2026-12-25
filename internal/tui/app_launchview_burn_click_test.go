package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// findHitCol scans row 0's columns [0, width) for the first one where
// hit reports true, for click tests that need a real column rather
// than a hardcoded guess at a screen's current layout.
func findHitCol(width int, hit func(col, row int) bool) (int, bool) {
	for col := 0; col < width; col++ {
		if hit(col, 0) {
			return col, true
		}
	}
	return 0, false
}

// TestLaunchViewBurnButtonClickTogglesAutoWarpNotMissions (#456): a
// click on the Launch View's own [»Burn] button used to fall through
// to the shared OrbitView's Menu/Missions/Burn hit-test columns, which
// LaunchView.Render never updates — they stay frozen at whatever the
// orbit MAP's own, differently-laid-out title bar last computed. Since
// the map's rightmost title-bar button is [Missions], a click on the
// launch view's [»Burn] button (which sits at a different column than
// the map's own burn button) could land inside the map's stale
// [Missions] range instead, sending the player to the Missions screen.
//
// Reproduces the exact bug shape: render the orbit map once first (the
// realistic case — the player was on the map before this launch, or
// will cycle back to it), THEN render Launch View, THEN click where
// Launch View's own [»Burn] button visually sits.
func TestLaunchViewBurnButtonClickTogglesAutoWarpNotMissions(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})

	// Render the orbit map once — seeds a.orbitView's title-bar hit-test
	// fields with the MAP's own layout.
	a.View()

	// Now switch to Launch View and plant an eligible burn so a
	// successful dispatch to toggleAutoWarpBurn is observable (engages
	// Auto-Warp), not just "nothing happened".
	c := a.world.ActiveCraft()
	if c == nil {
		t.Fatal("fresh world has no active craft")
	}
	a.world.PlanNode(sim.ManeuverNode{
		DV:          10,
		Mode:        spacecraft.BurnPrograde,
		TriggerTime: a.world.Clock.SimTime.Add(2 * time.Hour),
	})
	a.world.ViewMode = sim.ViewLaunch
	a.View() // render Launch View — sets a.launchView's own hit-test range

	col, ok := findHitCol(140, a.launchView.HitBurnButton)
	if !ok {
		t.Fatal("test setup: LaunchView never computed a [»Burn] hit-test range")
	}

	a.Update(tea.MouseMsg{X: col, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})

	if a.active == screenMissions {
		t.Fatalf("clicking Launch View's [»Burn] button navigated to Missions (stale map hit-test), want it to stay on the flight screen")
	}
	if a.active == screenMenu {
		t.Fatalf("clicking Launch View's [»Burn] button opened the Menu (stale map hit-test), want it to stay on the flight screen")
	}
	if !a.world.AutoWarpEngaged() {
		t.Errorf("clicking Launch View's [»Burn] button did not engage Auto-Warp")
	}
}

// TestLaunchViewTitleRowButtonsOpenMenuAndMissions (B11 / G9 Q1, replaces
// the #456 TestLaunchViewIgnoresStaleMapMissionsHit): the launch view now
// carries [Menu] and [Missions] on its own Title Row, so a click on them
// is routed through LaunchView's own hit-test ranges (never the map's
// stale ones) and opens the matching screen.
func TestLaunchViewTitleRowButtonsOpenMenuAndMissions(t *testing.T) {
	for _, tc := range []struct {
		name string
		want screenID
		hit  func(a *App) func(col, row int) bool
	}{
		{"menu", screenMenu, func(a *App) func(int, int) bool { return a.launchView.HitMenuButton }},
		{"missions", screenMissions, func(a *App) func(int, int) bool { return a.launchView.HitMissionsButton }},
	} {
		a, err := New(nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
		a.world.ViewMode = sim.ViewLaunch
		a.View() // the launch render computes ITS ranges
		col, ok := findHitCol(140, tc.hit(a))
		if !ok {
			t.Fatalf("%s: launch view never computed a hit-test range", tc.name)
		}
		a.Update(tea.MouseMsg{X: col, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		if a.active != tc.want {
			t.Errorf("%s: click on the launch Title Row button left screen %v, want %v", tc.name, a.active, tc.want)
		}
	}
}

// TestLaunchViewNodesChipClickStillOpensManeuverScreen (#457 review
// finding 1): unlike the title-bar buttons and the navball, LaunchView
// composites its chips through the SAME shared OrbitView
// (hudSource.composeChips), which rewrites chipRects in absolute
// screen coordinates every frame regardless of which screen called
// it — so a.orbitView.HitChip is live and correct on Launch View, not
// stale, and clicking the NODES chip already routed to the maneuver
// screen before the #456 fix. An earlier version of that fix swallowed
// every non-burn click unconditionally, silently regressing this. It
// must keep working.
func TestLaunchViewNodesChipClickStillOpensManeuverScreen(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})

	a.world.PlanNode(sim.ManeuverNode{
		DV:          10,
		Mode:        spacecraft.BurnPrograde,
		TriggerTime: a.world.Clock.SimTime.Add(2 * time.Hour),
	})
	a.world.ViewMode = sim.ViewLaunch
	a.View() // Launch View writes chipRects through the shared OrbitView

	col, row, ok := findChipHitCell(a, settings.ChipNodes)
	if !ok {
		t.Fatal("test setup: NODES chip not found on Launch View with a node planted")
	}

	a.Update(tea.MouseMsg{X: col, Y: row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})

	if a.active != screenManeuver {
		t.Errorf("clicking the NODES chip on Launch View did not open the maneuver screen: active = %v", a.active)
	}
}

// findChipHitCell scans the whole frame for a cell where HitChip
// reports the given chip id.
func findChipHitCell(a *App, want settings.Chip) (col, row int, ok bool) {
	for r := 0; r < a.height; r++ {
		for c := 0; c < a.width; c++ {
			if id, hit := a.orbitView.HitChip(c, r); hit && id == want {
				return c, r, true
			}
		}
	}
	return 0, 0, false
}

// TestApsisWarpButtonsClick: at Design Size, a click on the » after
// NAVIGATION's Ap countdown warps to the apoapsis, one on Pe's (or its
// countdown) switches the chase to the periapsis, and a second click on
// the engaged ■ cancels.
func TestApsisWarpButtonsClick(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	c := a.world.ActiveCraft()
	c.Landed = false
	// Faster and climbing: eccentric, and away from both apsides.
	c.State.V = c.State.V.Scale(1.05).Add(c.State.R.Unit().Scale(200))

	// glyphs returns the screen cells of the Ap/Pe row's » / ■ buttons and
	// the cell of the "T" that opens Pe's countdown.
	glyphs := func() (row int, cols []int, peT int) {
		for y, l := range strings.Split(a.View(), "\n") {
			plain := ansi.Strip(l)
			if !strings.Contains(plain, "Ap:") || !strings.Contains(plain, "Pe:") {
				continue
			}
			pe := strings.Index(plain, "Pe:")
			for i, r := range plain {
				if r == '»' || r == '■' {
					cols = append(cols, lipgloss.Width(plain[:i]))
				}
			}
			return y, cols, lipgloss.Width(plain[:pe+strings.Index(plain[pe:], "T")])
		}
		t.Fatal("no Ap:/Pe: row on screen")
		return
	}
	click := func(x, y int) {
		a.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	}
	row, cols, peT := glyphs()
	if len(cols) != 2 {
		t.Fatalf("want two apsis buttons on the Ap/Pe row, got %d", len(cols))
	}
	click(cols[0], row)
	if !a.world.ApsisWarpEngaged(true) {
		t.Fatal("clicking the » after Ap did not warp to the apoapsis")
	}
	click(peT, row)
	if !a.world.ApsisWarpEngaged(false) {
		t.Fatal("clicking Pe's countdown did not switch the chase to the periapsis")
	}
	row, cols, _ = glyphs()
	click(cols[1], row)
	if a.world.AutoWarpEngaged() {
		t.Error("clicking the engaged ■ after Pe did not cancel")
	}
}

// TestAltGWarpsToAnApsis: alt+g is the key for NAVIGATION's » buttons
// (sim.CycleApsisWarp pins the nearer / other / off order).
func TestAltGWarpsToAnApsis(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.active = screenOrbit
	c := a.world.ActiveCraft()
	c.Landed = false
	c.State.V = c.State.V.Scale(1.05).Add(c.State.R.Unit().Scale(200))
	a.Update(keytest.Alt(keytest.Runes([]rune{'g'})))
	if !a.world.ApsisWarpEngaged(true) && !a.world.ApsisWarpEngaged(false) {
		t.Error("alt+g did not start an apsis warp")
	}
}
