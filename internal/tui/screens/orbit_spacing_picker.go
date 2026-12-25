package screens

import (
	"fmt"
	"strings"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// The comsat spacing list (#1169), alt+l on an ordinary engine: the Rendezvous
// Planner picker's twin. ←/→ changes the satellite count, ↑/↓ walks the laps,
// Enter plans, Esc closes. tui.App owns every call into World; this is the
// selection and the chip's lines.
type spacingPickerState struct {
	open   bool
	rowIdx int
	list   sim.SpacingList
}

// OpenSpacingPicker opens the list on its first row that can be flown.
func (v *OrbitView) OpenSpacingPicker(list sim.SpacingList) {
	v.spacingPicker = spacingPickerState{open: true, list: list}
	for i, r := range list.Rows {
		if r.Reason == "" {
			v.spacingPicker.rowIdx = i
			break
		}
	}
}

// SetSpacingList replaces the rows after a new satellite count; the selected
// lap count stays.
func (v *OrbitView) SetSpacingList(list sim.SpacingList) { v.spacingPicker.list = list }

// CloseSpacingPicker closes the list and plans nothing.
func (v *OrbitView) CloseSpacingPicker() { v.spacingPicker = spacingPickerState{} }

// SpacingPickerOpen reports whether the list is up and holds the keys.
func (v *OrbitView) SpacingPickerOpen() bool { return v.spacingPicker.open }

// MoveSpacingRow walks the laps by d rows, clamped at the ends like K's ladder.
func (v *OrbitView) MoveSpacingRow(d int) {
	p := &v.spacingPicker
	p.rowIdx = max(0, min(p.rowIdx+d, len(p.list.Rows)-1))
}

// SpacingSelection is the satellite count and the laps of the selected row.
func (v *OrbitView) SpacingSelection() (satellites, laps int) {
	p := v.spacingPicker
	return p.list.Satellites, p.list.Rows[p.rowIdx].Laps
}

func secondsPeriod(sec float64) string { return readout.Period(secondsToDuration(sec)) }

// buildSpacingPickerChip renders the list; nil when closed. A row that cannot
// be flown is dimmed with its reason, as in K's ladder.
func (v *OrbitView) buildSpacingPickerChip() []string {
	p := v.spacingPicker
	if !p.open {
		return nil
	}
	lines := []string{
		v.theme.Primary.Render("COMSAT SPACING") + "  period " + secondsPeriod(p.list.PeriodSec),
		fmt.Sprintf("  ← %d satellites, %s apart →", p.list.Satellites, readout.Angle(360/float64(p.list.Satellites))),
		"  laps  phasing period        Δv     time",
	}
	for i, r := range p.list.Rows {
		marker := " "
		if i == p.rowIdx {
			marker = ">"
		}
		tail := readout.Duration(r.Time.Truncate(time.Second))
		if r.Reason != "" {
			tail = "(" + r.Reason + ")"
		}
		dv, unit, _ := strings.Cut(readout.DeltaV(r.DV), " ")
		body := fmt.Sprintf("%s %4d  %s %6s %s  %s", marker, r.Laps, padRightCells(secondsPeriod(r.PeriodSec), 14), dv, unit, tail)
		switch {
		case i == p.rowIdx:
			body = v.theme.Primary.Render(body)
		case r.Reason != "":
			body = v.theme.Dim.Render(body)
		}
		lines = append(lines, body)
	}
	all := p.list.Rows[p.rowIdx].DV * float64(p.list.Satellites-1)
	return append(lines, "  "+readout.DeltaV(all)+" in all")
}
