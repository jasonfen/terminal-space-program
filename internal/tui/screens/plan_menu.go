package screens

import (
	"strings"

	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// The plan menu (`p`): every plan on one card, each with its own letter, in
// the order of a flight. A row that would refuse now is dim; picking it says
// why, through the same refusal the plan itself gives.

// Plan menu row IDs: the row's letter.
const (
	PlanAscent        = "l"
	PlanCircularize   = "c"
	PlanPlaneMatch    = "i"
	PlanTransfer      = "h"
	PlanPorkchop      = "p"
	PlanRefine        = "r"
	PlanRendezvous    = "k"
	PlanOrbitAltitude = "o"
	PlanLand          = "n"
	PlanDeorbitOnly   = "b"
)

// NewPlanMenu builds the card for the active vessel, with the ▸ on the first
// row that can act.
func NewPlanMenu(th Theme, w *sim.World) *Card {
	visible := w.CraftVisibleHere()
	c := w.ActiveCraft()
	_, _, vesselTarget := w.ResolveTargetCraft()
	_, _, porkchop := w.PorkchopTarget() // #502: the TARGET body
	site := visible && w.DeorbitPreflight() == nil
	altitude, altitudeOK := "comsat spacing", false
	if c != nil {
		if sim.KeepsRaise(c) {
			altitude, altitudeOK = "orbit altitude", true
		} else {
			_, err := w.ComsatSpacing(0)
			altitudeOK = err == nil
		}
	}
	var rows []CardRow
	open := -1
	for _, r := range []struct {
		id, label string
		ok        bool
	}{
		{PlanAscent, "ascent to orbit", visible && c != nil && (c.Ascent != nil || w.AscentRefusal() == nil)},
		{PlanCircularize, "circularize", visible && c != nil && !c.Landed},
		{PlanPlaneMatch, "plane match", visible && c != nil && !c.Landed},
		{PlanTransfer, "transfer to target body", visible && w.Target.Kind == sim.TargetBody},
		{PlanPorkchop, "porkchop plot", visible && porkchop},
		{PlanRefine, "refine transfer", visible && w.HasRefinablePlan()},
		{PlanRendezvous, "rendezvous with target", visible && vesselTarget},
		{PlanOrbitAltitude, altitude, visible && altitudeOK},
		{PlanLand, "land on target site", site},
		{PlanDeorbitOnly, "deorbit burn only", site},
	} {
		if r.ok && open < 0 {
			open = len(rows)
		}
		rows = append(rows, CardRow{ID: r.id, Label: r.label, Key: r.id, Letters: []string{r.id, strings.ToUpper(r.id)}, Dim: !r.ok})
	}
	card := NewCard(th, "Plan", "", rows, open)
	card.legend = "[↑/↓] pick  [enter] plan  [esc] back"
	return card
}
