package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// Wave B review fix (REVIEW LOW 164): on "your orbit" the partner burns, and
// lowering rows are mostly unsafe by the periapsis gate. The Enter refusal on
// such a row must tell the pilot what to do from HERE: the generic "circularize
// [C] first" is about their own vessel, which is not the one burning.
func TestRendezvousPicker_YourOrbitUnsafeRow_RefusalPointsAtTheirOrbit(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := a.world.SpawnCraft(sim.SpawnSpec{AltitudeM: 900e3}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	a.world.ActiveCraftIdx = 0
	// The spawn is equatorial and the picker wants coplanar vessels; the
	// default seed is inclined (#566), so put the active vessel on the equator.
	makeActiveEquatorial(a.world)
	a.world.SetTargetCraft(1)
	pressPlan(a, 'k')
	if !a.orbitView.RendezvousPickerOpen() {
		t.Fatal("picker did not open")
	}
	a.Update(keytest.Code(tea.KeyRight)) // your orbit
	ladder := a.orbitView.RendezvousPickerLadder()
	for i := range ladder.Rows {
		if ladder.Rows[i].Reason == "burn drops periapsis unsafely" {
			for j := 0; j < i; j++ {
				a.Update(keytest.Code(tea.KeyDown))
			}
			a.Update(keytest.Code(tea.KeyEnter))
			msg := a.statusMsg
			if !strings.Contains(msg, "their orbit") {
				t.Errorf("refusal %q should point the pilot at [←] their orbit", msg)
			}
			if strings.Contains(msg, "[p c]") {
				t.Errorf("refusal %q names [p c], which is about the wrong vessel here", msg)
			}
			return
		}
	}
	t.Fatalf("fixture has no unsafe your-orbit row: %+v", ladder.Rows)
}

// Wave B review fix (REVIEW LOW 147): the picker-open flash was 118 cells, 20
// to spare at the 140 floor. Pin a ceiling through the real K path.
func TestRendezvousPicker_OpenFlashFitsTheDesignFloorWithRoom(t *testing.T) {
	a := rendezvousPickerPhaseMismatchApp(t)
	pressPlan(a, 'k')
	if !a.orbitView.RendezvousPickerOpen() {
		t.Fatal("picker did not open")
	}
	if w := lipgloss.Width(a.statusMsg); w > 108 {
		t.Errorf("open flash is %d cells, want <= 108 (%q)", w, a.statusMsg)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	// ADR 0082: the picker's own keys are in its card; [G] is what comes next.
	if !strings.Contains(a.statusMsg, "[;]") || strings.Contains(a.statusMsg, "Enter") {
		t.Errorf("open flash should name [;] and leave the picker keys to the card: %q", a.statusMsg)
	}
	view := ansi.Strip(a.View().Content)
	for _, want := range []string{"Rendezvous plan", "▸", "[←/→] orbit  [↑/↓] laps  [enter] plant  [esc] close"} {
		if !strings.Contains(view, want) {
			t.Errorf("picker card lacks %q:\n%s", want, view)
		}
	}
}

// Wave B review fix (REVIEW MEDIUM 2) through the production seam: K, Enter on
// a row, real ticks through the burn, then the rendered TARGET box reads the
// plan (plan: / miss:), not the closest-approach pair, before and after the
// node has fired.
func TestRendezvousPlan_TargetBoxReadsPlanBeforeAndAfterBurn(t *testing.T) {
	a := rendezvousPickerPhaseMismatchApp(t)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	c := a.world.ActiveCraft()
	pressPlan(a, 'k')
	if !a.orbitView.RendezvousPickerOpen() {
		t.Fatal("picker did not open")
	}
	a.Update(keytest.Code(tea.KeyEnter))
	if len(c.Nodes) != 1 {
		t.Fatalf("Enter planted %d nodes, want 1", len(c.Nodes))
	}
	n := c.Nodes[0]
	planned := func(when string) {
		t.Helper()
		v := ansi.Strip(a.View().Content)
		if !strings.Contains(v, "plan:") || !strings.Contains(v, "miss:") {
			t.Errorf("%s: TARGET box lacks the plan row", when)
		}
	}
	planned("planted")

	for i := 0; i < 2_000_000 && (len(c.Nodes) > 0 || c.ActiveBurn != nil || a.world.Clock.SimTime.Before(n.TriggerTime)); i++ {
		toTrig := n.TriggerTime.Sub(a.world.Clock.SimTime)
		switch {
		case toTrig > 1200*time.Second:
			a.world.Clock.WarpIdx = 3
		case toTrig > 150*time.Second:
			a.world.Clock.WarpIdx = 2
		default:
			a.world.Clock.WarpIdx = 0
		}
		a.Update(sim.TickMsg(time.Now()))
	}
	if len(c.Nodes) != 0 || c.ActiveBurn != nil {
		t.Fatal("burn never completed")
	}
	planned("after the burn")
}
