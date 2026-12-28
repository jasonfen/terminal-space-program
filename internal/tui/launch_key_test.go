package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
	"github.com/jasonfen/terminal-space-program/internal/tui/screens"
)

func pressV(a *App) { a.Update(keytest.Runes([]rune{'V'})) }

// TestLaunchKeyTogglesAndAnnounces drives the real keyboard dispatch:
// `V` enters the launch/surface view and `V` again returns to the map,
// and BOTH halves say so — same discipline TestProximityKeyTogglesAndAnnounces
// pins for the sibling toggle key `o`.
func TestLaunchKeyTogglesAndAnnounces(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.ViewMode = sim.ViewTop

	pressV(a)
	if a.world.ViewMode != sim.ViewLaunch {
		t.Fatalf("after [V]: ViewMode = %s, want launch", a.world.ViewMode)
	}
	if !strings.Contains(a.statusMsg, "launch view") {
		t.Errorf("entering said %q, want a launch-view toast", a.statusMsg)
	}

	pressV(a)
	if a.world.ViewMode != sim.ViewTop {
		t.Errorf("after the second [V]: ViewMode = %s, want top (the view we jumped from)", a.world.ViewMode)
	}
}

// TestLaunchKeyRefusalIsVisible: pressed with no active vessel, the key
// must explain itself and leave the view alone. Silent no-ops read as
// broken keys (the same lesson ProximityView's refusal already applies).
func TestLaunchKeyRefusalIsVisible(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.Crafts = nil
	a.world.ActiveCraftIdx = 0
	a.world.ViewMode = sim.ViewTilted

	pressV(a)
	if a.world.ViewMode != sim.ViewTilted {
		t.Errorf("a refused jump moved the camera: ViewMode = %s", a.world.ViewMode)
	}
	if a.statusMsg == "" {
		t.Fatal("refusal produced no toast")
	}
	if !strings.Contains(a.statusMsg, "no vessel") {
		t.Errorf("refusal toast %q doesn't name the missing thing", a.statusMsg)
	}
}

// TestLaunchKeyIsOrbitScreenOnly: `V` is a map-screen binding; on
// another screen it must not reach through and change the ViewMode
// underneath — mirrors TestProximityKeyIsOrbitScreenOnly.
func TestLaunchKeyIsOrbitScreenOnly(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.ViewMode = sim.ViewTilted
	a.active = screenMissions

	pressV(a)
	if a.world.ViewMode != sim.ViewTilted {
		t.Errorf("[V] on the missions screen changed the ViewMode to %s", a.world.ViewMode)
	}
}

// TestLaunchKeyReturnsFromAutoRoute drives the real dispatch for the
// "auto-route-on-liftoff still works, and the toggle key returns from
// it" requirement: a launchpad spawn routes into ViewLaunch on the next
// Tick with no key press at all, and `V` still works as the way back out
// even though it didn't open that session itself.
func TestLaunchKeyReturnsFromAutoRoute(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	priorView := a.world.ViewMode

	if _, err := a.world.SpawnCraft(sim.SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft (launchpad): %v", err)
	}
	a.world.Tick()
	if a.world.ViewMode != sim.ViewLaunch {
		t.Fatalf("precondition: auto-route did not fire, ViewMode = %s", a.world.ViewMode)
	}

	pressV(a)
	if a.world.ViewMode != priorView {
		t.Errorf("ViewMode = %s, want %s (the view the auto-route entered from)", a.world.ViewMode, priorView)
	}
}

// TestLaunchAndProximityToggleRenderAtMinTerminalSize: both toggling
// jump keys must render cleanly at the floor size the game actually
// supports (104×24, screens.MinTerminalWidth/Height) — the round trip
// touches OrbitView's, LaunchView's and Proximity's Framing-Event/canvas
// machinery, and a panic or a garbled frame there would only show up
// below the sizes developers usually run at.
func TestLaunchAndProximityToggleRenderAtMinTerminalSize(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var m tea.Model = a
	m, _ = m.Update(tea.WindowSizeMsg{Width: screens.MinTerminalWidth, Height: screens.MinTerminalHeight})

	if _, err := a.world.SpawnSisterCraft(); err != nil {
		t.Fatalf("SpawnSisterCraft: %v", err)
	}
	a.world.ActiveCraftIdx = 0
	a.world.SetTargetCraft(1)

	pressV(a)
	_ = m.View()
	pressV(a)
	_ = m.View()

	pressO(a)
	_ = m.View()
	pressO(a)
	_ = m.View()

	if a.world.ViewMode == sim.ViewLaunch || a.world.ViewMode == sim.ViewProximity {
		t.Errorf("ended the round trip still inside a jump view: %s", a.world.ViewMode)
	}
}

// TestManualLaunchToggleFlashNamesOnlyTheView (#468): a manual [V] out of
// the launch view says which view you are back on and nothing about orbit:
// ORBIT READY belongs to NAVIGATION's title at the Orbit Floor, not to a
// view toggle on the pad or after a crash.
func TestManualLaunchToggleFlashNamesOnlyTheView(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.ViewMode = sim.ViewTop
	pressV(a)
	pressV(a)
	a.Update(sim.TickMsg{})
	if strings.Contains(strings.ToUpper(a.statusMsg), "ORBIT READY") {
		t.Errorf("manual [V] flashed %q, must not claim ORBIT READY", a.statusMsg)
	}
	if !strings.Contains(a.statusMsg, "Top") {
		t.Errorf("manual [V] flash %q should name the view returned to (Top)", a.statusMsg)
	}
}

// The V view keeps the zoom set on a vessel through leaving the view and
// switching away; another vessel has its own, and g goes back to automatic.
func TestLaunchViewZoomIsRememberedPerVessel(t *testing.T) {
	a := newChromeApp(t, 140, 40)
	if _, err := a.world.SpawnSisterCraft(); err != nil {
		t.Fatal(err)
	}
	a.world.ActiveCraftIdx = 0
	scale := func() float64 { a.View(); return a.launchView.CurrentScale(a.world) }
	press := func(keys string) {
		for _, k := range keys {
			pressKey(a, k)
			a.world.Tick()
		}
	}
	press("V")
	auto := scale()
	press("+++")
	mine := scale()
	if mine >= auto {
		t.Fatalf("setup: + left the scale at %v (auto %v)", mine, auto)
	}
	press("VV")
	if got := scale(); got != mine {
		t.Errorf("after leaving V and coming back: scale %v, want %v", got, mine)
	}
	press("]")
	if got := scale(); got == mine {
		t.Errorf("the other vessel opened on this one's zoom %v", got)
	}
	press("[")
	if got := scale(); got != mine {
		t.Errorf("after switching away and back: scale %v, want %v", got, mine)
	}
	press("g")
	if got := scale(); got <= mine || a.world.ActiveCraft().LaunchZoom != 0 {
		t.Errorf("g: scale %v, pinned %v, want automatic", got, a.world.ActiveCraft().LaunchZoom)
	}
}
