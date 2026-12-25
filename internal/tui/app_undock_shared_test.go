package tui

// New file, one-line reason: app_test.go is over 600 lines and this is the one
// U-card case for a stack shared with a friend.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// sharedStationApp is an App flying a Gateway with an own tug on radial 1 and
// a friend's tug docked: the owner seat of a shared stack.
func sharedStationApp(t *testing.T) *App {
	t.Helper()
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	w := a.world
	w.Crafts, w.ActiveCraftIdx = nil, -1
	for _, id := range []string{"Gateway", "RCS-tug"} {
		c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		if len(w.Crafts) == 2 {
			c.State = w.Crafts[0].State
		}
	}
	w.SetActiveCraftIdx(1)
	w.SetTargetCraft(0)
	w.SetTargetPort("1:side-a")
	w.DockCrafts(1, 0)
	guest := spacecraft.NewFromLoadout("rcs-tug")
	guest.Primary = w.Crafts[0].Primary
	guest.ID = 700
	guest.State = w.Crafts[0].State
	if _, _, ok := w.DockGuestCraft(0, guest, "SHA256:friend"); !ok {
		t.Fatal("setup: guest dock refused")
	}
	return a
}

// ADR 0074 decision 4: U on the owner seat of a shared stack opens the same
// list; the friend's row releases through the ledger (ReleaseGuestMsg, what the
// single U did), an own vessel's row says what U said for it before. Redundant
// with: none.
func TestUndockListOnASharedStackReleasesTheFriendAndRefusesOwnRows(t *testing.T) {
	a := sharedStationApp(t)
	a, _ = pressUndock(t, a)
	if a.card == nil || a.card.kind != cardUndockList {
		t.Fatalf("U raised no list on a shared stack (status %q)", a.statusMsg)
	}
	if r := a.card.Render(); !strings.Contains(r, "RCS Tug-1") || !strings.Contains(r, "PPE") {
		t.Errorf("list lacks the rows:\n%s", r)
	}
	// the card opens on the friend's row: enter releases through the ledger
	_, cmd := a.Update(keytest.Code(tea.KeyEnter))
	if cmd == nil {
		t.Fatal("enter on the friend's row sent nothing")
	}
	if _, ok := cmd().(ReleaseGuestMsg); !ok {
		t.Errorf("enter on the friend's row sent %T, want ReleaseGuestMsg", cmd())
	}
	// an own vessel's row: up from the friend's, enter
	a = sharedStationApp(t)
	a, _ = pressUndock(t, a)
	pressMsg(a, keytest.Code(tea.KeyUp))
	_, cmd = a.Update(keytest.Code(tea.KeyEnter))
	if cmd != nil {
		if _, ok := cmd().(ReleaseGuestMsg); ok {
			t.Error("an own vessel's row released the friend")
		}
	}
	if !strings.Contains(a.statusMsg, "cross-player stack") {
		t.Errorf("flash %q, want the shipped cross-player refusal", a.statusMsg)
	}
}
