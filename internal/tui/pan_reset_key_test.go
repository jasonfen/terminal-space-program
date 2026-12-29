package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// g drops the Pan and keeps Focus and zoom (Jason 2026-10-10: "there
// should be a reset key for the pan camera function ... make it g, move the
// reset to system view alt+g"). Before, g was the jump to the whole
// system, which cleared the pan only as a side effect of refocusing.
func TestGSnapsThePanBackAndKeepsFocus(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.active = screenOrbit
	a.orbitView.SetBlinkClock(func() time.Time { return time.UnixMilli(0) }) // two views are compared below
	a.world.Focus = sim.Focus{Kind: sim.FocusCraft}
	before := a.View().Content
	focus := a.world.Focus

	a.Update(keytest.Code(tea.KeyLeft, tea.ModShift))
	a.Update(keytest.Code(tea.KeyUp, tea.ModShift))
	if panned := a.View().Content; panned == before {
		t.Fatal("setup: shift+arrows did not move the view")
	}

	a.Update(keytest.Runes([]rune{'g'}))
	if a.world.Focus != focus {
		t.Errorf("g changed Focus to %+v; it should only drop the pan", a.world.Focus)
	}
	if after := a.View().Content; after != before {
		t.Error("after g the view is not back where it was before panning")
	}
}

// alt+v (was alt+g until alt+g became the apsis warp, 2026-11-03): the
// camera on the whole system.
func TestAltVFocusesTheWholeSystem(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.active = screenOrbit
	a.world.Focus = sim.Focus{Kind: sim.FocusCraft}
	a.Update(keytest.Alt(keytest.Runes([]rune{'s'})))
	if a.world.Focus.Kind != sim.FocusCraft {
		t.Errorf("alt+s still moves the camera: %+v", a.world.Focus)
	}
	a.Update(keytest.Alt(keytest.Runes([]rune{'v'})))
	if a.world.Focus.Kind != sim.FocusSystem {
		t.Errorf("alt+v left Focus at %+v, want the whole system", a.world.Focus)
	}
}
