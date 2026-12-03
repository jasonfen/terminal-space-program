package render

import (
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

func bodyWithAtm(color string) bodies.CelestialBody {
	return bodies.CelestialBody{
		ID:         "earth",
		MeanRadius: 6371.0,
		Color:      "#5BB3FF",
		Atmosphere: &bodies.Atmosphere{
			ScaleHeight:    8500,
			SurfaceDensity: 1.225,
			CutoffAltitude: 150000,
			Color:          color,
		},
	}
}

func bodyAirless() bodies.CelestialBody {
	return bodies.CelestialBody{
		ID:         "moon",
		MeanRadius: 1737.4,
	}
}

func TestAtmosphereHazeColorPrefersAtmColor(t *testing.T) {
	b := bodyWithAtm("#9DC8FF")
	if got, want := string(AtmosphereHazeColor(b)), "#9DC8FF"; got != want {
		t.Errorf("haze color = %q, want %q", got, want)
	}
}

func TestAtmosphereHazeColorFallsBackToBodyColor(t *testing.T) {
	b := bodyWithAtm("")
	// b.Color is "#5BB3FF" — that's what ColorFor returns when no
	// override matches. Haze inherits it.
	got := string(AtmosphereHazeColor(b))
	if got != "#5BB3FF" {
		t.Errorf("haze fallback = %q, want body color %q", got, "#5BB3FF")
	}
}
