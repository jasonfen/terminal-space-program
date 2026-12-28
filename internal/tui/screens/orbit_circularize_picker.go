package screens

import (
	"fmt"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// The CIRCULARIZE card (#1167), C off the climb: high point or low point. A
// chip on the map like the Rendezvous Planner picker and L's spacing list;
// tui.App owns every call into World, this is the selection and the lines.
type circularizePickerState struct {
	open   bool
	rowIdx int
	card   sim.CircularizeCard
}

// OpenCircularizePicker opens the card on the point that comes next.
func (v *OrbitView) OpenCircularizePicker(card sim.CircularizeCard) {
	v.circularizePicker = circularizePickerState{open: true, card: card, rowIdx: card.Start}
}

// CloseCircularizePicker closes the card and plants nothing.
func (v *OrbitView) CloseCircularizePicker() { v.circularizePicker = circularizePickerState{} }

// CircularizePickerOpen reports whether the card is up and holds the keys.
func (v *OrbitView) CircularizePickerOpen() bool { return v.circularizePicker.open }

// MoveCircularizeRow moves the cursor to the other row that can be planted; with
// none to move to, it stays.
func (v *OrbitView) MoveCircularizeRow(d int) {
	p := &v.circularizePicker
	if i := p.rowIdx + d; i >= 0 && i < len(p.card.Rows) && p.card.Rows[i].Reason == "" {
		p.rowIdx = i
	}
}

// CircularizeSelection is whether the cursor row is the low point, and whether
// it can be planted at all.
func (v *OrbitView) CircularizeSelection() (low, ok bool) {
	p := v.circularizePicker
	r := p.card.Rows[p.rowIdx]
	return r.Low, r.Reason == ""
}

// buildCircularizePickerChip renders the card; nil when closed. A row that
// cannot be planted is dimmed with its reason in place of the numbers.
func (v *OrbitView) buildCircularizePickerChip() []string {
	p := v.circularizePicker
	if !p.open {
		return nil
	}
	head := fmt.Sprintf("%.0f x %.0f km", p.card.PeriAltM/1e3, p.card.ApoAltM/1e3)
	if p.card.Flyby {
		head = fmt.Sprintf("flyby, low point %.0f km", p.card.PeriAltM/1e3)
	}
	lines := []string{v.theme.Title.Render("Circularize") + "  " + head}
	for i, r := range p.card.Rows {
		name, sign := "high point", "+"
		if r.Low {
			name, sign = "low point ", "-"
		}
		tail := r.Reason
		if r.Reason == "" {
			tail = fmt.Sprintf("%.0f km  %-9s in %s", r.AltM/1e3, sign+readout.DeltaV(r.DV), readout.Duration(r.In.Truncate(time.Second)))
		}
		// A refused row is never under the cursor, unless both are refused.
		lines = append(lines, v.pickerRow(name+"  "+tail, i == p.rowIdx && r.Reason == "", r.Reason != ""))
	}
	keys := "[↑/↓] point  [enter] plant  [esc] close"
	if _, ok := v.CircularizeSelection(); !ok {
		keys = "[esc] close" // both rows refused
	}
	return v.pickerKeys(lines, keys)
}

// OrbitReadyCue reports whether the "● ORBIT READY [C]" cue is lit for c: the
// same gate as NAVIGATION's title and the LAUNCH strip.
func OrbitReadyCue(c *spacecraft.Spacecraft) bool {
	if !isSubOrbitalClimb(c) {
		return false
	}
	_, apoAltM, _, ok := craftLiveElements(c)
	return ok && apoAltM > sim.OrbitFloorForCraft(c)
}

// CircularizeAtOnce reports whether C plants the high-point burn without the
// card: on the climb, that is wherever the cue is lit, and in the launch view
// until the low point clears the orbit floor.
func CircularizeAtOnce(c *spacecraft.Spacecraft, launchView bool) bool {
	if OrbitReadyCue(c) {
		return true
	}
	_, _, periAltM, ok := craftLiveElements(c)
	return launchView && ok && periAltM < sim.OrbitFloorForCraft(c)
}
