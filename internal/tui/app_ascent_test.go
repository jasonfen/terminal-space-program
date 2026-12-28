package tui

// One-line reason for a new file: the ascent's key, card, hold line and notice
// (ADR 0081); app_same_keys_test.go is far over 600 lines.

import (
	"math"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// climbingApp is a 140x40 App flying an Apollo S-IVB stack on a suborbital arc
// at 170 km.
func climbingApp(t *testing.T) (*App, *spacecraft.Spacecraft) {
	t.Helper()
	a, c := starlinkApp(t, 170e3)
	c.Stages = append([]spacecraft.Stage(nil), spacecraft.NewFromLoadout("Apollo-TLI").Stages...)
	c.Name = "S-IVB"
	c.SyncFields()
	c.State.M = c.TotalMass()
	c.State.V = orbital.Vec3{X: 300, Y: 5500}
	c.Throttle, c.EngineMode = 1, spacecraft.EngineMain
	a.View()
	return a, c
}

// L asks for the altitude, asks again with the plane and Δv, then flies; L
// while it flies asks to stop. In orbit L says so and alt+l is the raise.
func TestAscentKeyBoxCardAndStop(t *testing.T) {
	a, _ := starlinkApp(t, 290e3)
	a.Update(keyRunes("L"))
	if a.altBox.CapturingText() || a.statusMsg != "ascent: already in orbit" {
		t.Fatalf("L in orbit: box %v, flash %q", a.altBox.CapturingText(), a.statusMsg)
	}

	a, c := climbingApp(t)
	a.Update(keyRunes("L"))
	if view := ansi.Strip(a.View().Content); !strings.Contains(view, "ascent to:") || !strings.Contains(view, "175") {
		t.Fatalf("box lacks its label or the Orbit Floor default:\n%s", view)
	}
	for range 8 {
		a.Update(keyType(tea.KeyBackspace))
	}
	for _, r := range "400" {
		a.Update(keyRunes(string(r)))
	}
	a.Update(keyType(tea.KeyEnter))
	view := ansi.Strip(a.View().Content)
	for _, want := range []string{"Ascent to 400 km?", "heading ", " · incl ", "Δv aboard ", "ascent", "cancel"} {
		if !strings.Contains(view, want) {
			t.Fatalf("card lacks %q:\n%s", want, view)
		}
	}
	if c.ManualBurn != nil {
		t.Fatal("the engine lit before the card was answered")
	}
	a.Update(keyType(tea.KeyEnter))
	a.Update(sim.TickMsg{})
	if c.Ascent == nil || c.ManualBurn == nil {
		t.Fatalf("enter did not start the ascent: %q", a.statusMsg)
	}
	if view := ansi.Strip(a.View().Content); !strings.Contains(view, "Ascent insertion") {
		t.Fatalf("GUIDANCE lacks the hold:\n%s", view)
	}
	pitch, n := c.PitchTrim, c.Ascent.Normal
	a.Update(keyType(tea.KeyLeft))
	a.Update(keyType(tea.KeyRight))
	if c.PitchTrim != pitch || c.Ascent.Normal != n {
		t.Error("←/→ moved something while the autopilot owns the pitch")
	}
	a.Update(keyType(tea.KeyUp))
	if c.Ascent.Normal == n {
		t.Error("↑ did not turn the plane")
	}
	a.Update(keyRunes("L"))
	if view := ansi.Strip(a.View().Content); !strings.Contains(view, "Stop the ascent?") || !strings.Contains(view, "▸ keep flying") {
		t.Fatalf("L while flying:\n%s", view)
	}
	a.Update(keyRunes("n"))
	if a.card != nil || c.Ascent == nil {
		t.Fatal("n stopped the ascent")
	}
	a.Update(keyRunes("z"))
	if c.Ascent != nil || c.ManualBurn == nil || c.EffectiveThrottle() != 1 {
		t.Errorf("z: ascent %v, lit %v, throttle %v, want off, lit, 1", c.Ascent != nil, c.ManualBurn != nil, c.EffectiveThrottle())
	}
}

// The ASCENT notice stands only on another vessel, and F2 hides it; the cutoff
// flashes.
func TestAscentNoticeAndCutoffFlash(t *testing.T) {
	a, c := climbingApp(t)
	other := spacecraft.NewFromLoadout("Starlink-1")
	other.Primary, other.State, other.Name = c.Primary, c.State, "Watcher"
	other.State.R = orbital.Vec3{X: c.Primary.RadiusMeters() + 600e3}
	other.State.V = orbital.Vec3{Y: math.Sqrt(c.Primary.GravitationalParameter() / other.State.R.X)}
	a.world.Crafts = append(a.world.Crafts, other)
	a.world.EnsureCraftIDs()
	a.world.CommGraph.Connected[other.ID] = true
	if err := a.world.EngageAscent(400e3); err != nil {
		t.Fatal(err)
	}
	a.Update(sim.TickMsg{})
	if view := ansi.Strip(a.View().Content); strings.Contains(view, "ASCENT") {
		t.Fatalf("notice on the climbing vessel:\n%s", view)
	}
	a.world.SetActiveCraftIdx(1)
	view := ansi.Strip(a.View().Content)
	for _, want := range []string{"ASCENT", "S-IVB → 400 km", "insertion", "altitude", "speed", "Ap ", "Pe ", "cutoff in "} {
		if !strings.Contains(view, want) {
			t.Fatalf("notice lacks %q:\n%s", want, view)
		}
	}
	a.Update(keyType(tea.KeyF2))
	if view := ansi.Strip(a.View().Content); strings.Contains(view, "ASCENT") {
		t.Fatal("F2 did not hide the notice")
	}
	a.Update(keyType(tea.KeyF2))
	a.world.Clock.WarpIdx = 1
	for i := 0; i < 20000 && c.Ascent.Flying(); i++ {
		a.Update(sim.TickMsg{})
	}
	if view := ansi.Strip(a.View().Content); !strings.Contains(view, "S-IVB: cutoff  200 x 400 km") || strings.Contains(view, "ASCENT  ") {
		t.Fatalf("no cutoff flash, or the notice stayed:\n%s", view)
	}
	a.world.SetActiveCraftIdx(0)
	if view := ansi.Strip(a.View().Content); !strings.Contains(view, "Ascent coast") {
		t.Fatalf("no coast hold line:\n%s", view)
	}
	a.Update(keyRunes("L"))
	if view := ansi.Strip(a.View().Content); !strings.Contains(view, "Stop the ascent?") || !strings.Contains(view, "no finishing burn, S-IVB coasts") {
		t.Fatalf("coast stop card:\n%s", view)
	}
}

// From the pad: L, the altitude, enter, enter, and the engine lights; GUIDANCE
// and the notice name the rise and then the pitch program.
func TestAscentFromThePadKeys(t *testing.T) {
	a, _ := starlinkApp(t, 290e3)
	c, err := a.world.SpawnCraft(sim.SpawnSpec{LoadoutID: "Falcon-9-Dragon", ParentBodyID: "earth", Launchpad: true, Latitude: sim.DefaultLaunchpadLatitude})
	if err != nil {
		t.Fatal(err)
	}
	a.world.RecomputeCommGraph()
	c.Throttle = 1
	a.Update(keyRunes("L"))
	a.Update(keyType(tea.KeyEnter))
	a.Update(keyType(tea.KeyEnter))
	a.Update(sim.TickMsg{})
	if view := ansi.Strip(a.View().Content); c.ManualBurn == nil || !strings.Contains(view, "Ascent rise") {
		t.Fatalf("not lit or no rise hold (flash %q):\n%s", a.statusMsg, view)
	}
	other := func(phase string) {
		t.Helper()
		idx := a.world.ActiveCraftIdx
		a.world.SetActiveCraftIdx(0)
		if view := ansi.Strip(a.View().Content); !strings.Contains(view, "  "+phase+" · altitude") {
			t.Fatalf("notice lacks phase %q:\n%s", phase, view)
		}
		a.world.SetActiveCraftIdx(idx)
	}
	other("rise")
	a.world.Clock.WarpIdx = 1
	for i := 0; i < 200 && c.Ascent.Rising; i++ {
		a.Update(sim.TickMsg{})
	}
	if view := ansi.Strip(a.View().Content); !strings.Contains(view, "Ascent pitch") {
		t.Fatalf("no pitch hold:\n%s", view)
	}
	other("pitch")
}
