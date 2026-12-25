package tui

// New file, one-line reason: app_test.go is over 600 lines and this is the one
// U-card case for the S-IVB row.

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// The U list carries "S-IVB only" under the fused row for a CSM docked to an LM
// still on its S-IVB; choosing it parts the stage and leaves the CSM and LM
// docked. Redundant with: none.
func TestUndockListOffersTheSIVBAlone(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	w := a.world
	w.Crafts, w.ActiveCraftIdx = nil, -1
	lm, _ := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Apollo-Stack", ParentBodyID: "earth", AltitudeM: 400e3})
	csm, _ := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Apollo-Stack", ParentBodyID: "earth", AltitudeM: 400e3})
	n := len(lm.Stages)
	lm.Stages = append(lm.Stages[:0:0], lm.Stages[2:n-2]...)
	lm.DockedComponents, lm.DecouplePlan, lm.Name = nil, nil, "S-IVB"
	csm.Stages = append(csm.Stages[:0:0], csm.Stages[n-2:]...)
	csm.DockedComponents, csm.DecouplePlan, csm.Name = nil, nil, "CSM"
	lm.SyncFields()
	csm.SyncFields()
	csm.State = lm.State
	csm.State.M = csm.TotalMass()
	w.SetActiveCraftIdx(1)
	w.DockCrafts(1, 0)
	if len(w.Crafts) != 1 {
		t.Fatal("setup: no dock")
	}
	a, _ = pressUndock(t, a)
	if a.card == nil || a.card.kind != cardUndockList {
		t.Fatal("U raised no list")
	}
	r := a.card.Render()
	if !strings.Contains(r, "S-IVB  axial 1") || !strings.Contains(r, "S-IVB only  axial 1") {
		t.Fatalf("list lacks the fused row and the S-IVB row:\n%s", r)
	}
	pressMsg(a, keytest.Code(tea.KeyDown))
	pressMsg(a, keytest.Code(tea.KeyEnter))
	if len(w.Crafts) != 2 || len(w.Crafts[0].DockedComponents) != 2 || w.Crafts[1].Name != "S-IVB-1" || a.statusMsg != "S-IVB released" {
		t.Errorf("down, enter: %d vessels, flash %q, want the S-IVB out and the CSM and LM still docked", len(w.Crafts), a.statusMsg)
	}
}
