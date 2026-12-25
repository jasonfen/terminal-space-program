package screens

import (
	"fmt"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// buildAscentChip is the ASCENT notice (ADR 0081 decision 8): every ascent
// flying on a vessel the pilot is not on, gone at its cutoff.
func (v *OrbitView) buildAscentChip(w *sim.World) []string {
	var lines []string
	for _, s := range w.AscentStatuses() {
		phase := "insertion"
		switch {
		case s.Rising:
			phase = "rise"
		case s.Air:
			phase = "pitch"
		}
		lines = append(lines,
			v.theme.Primary.Render("ASCENT")+v.theme.Dim.Render(fmt.Sprintf("  %s → %s", s.Name, AltitudeKm(s.TargetAltM))),
			v.theme.Dim.Render(fmt.Sprintf("  %s · altitude %s · speed %s", phase, readout.Distance(s.AltM), readout.Speed(s.SpeedMps))),
			v.theme.Dim.Render(fmt.Sprintf("  Ap %s · Pe %s · cutoff in %s", readout.Distance(s.ApM), readout.Distance(s.PeM), readout.Duration(time.Duration(s.TGoSec*float64(time.Second))))),
		)
	}
	return lines
}
