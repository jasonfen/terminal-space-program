package render

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// AtmosphereHazeColor returns the haze tint for the body: the edge haze a body
// with air shows on its disk when its texture names no limbTint of its own
// (#1077). It is Atmosphere.Color, or ColorFor(b) when that is empty. Empty
// for a body with no atmosphere.
func AtmosphereHazeColor(b bodies.CelestialBody) lipgloss.Color {
	atm := b.Atmosphere
	if atm == nil {
		return lipgloss.Color("")
	}
	if atm.Color != "" {
		return lipgloss.Color(atm.Color)
	}
	return ColorFor(b)
}
