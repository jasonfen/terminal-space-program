package screens

import (
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// BenchmarkOrbitViewRenderIdle exercises the whole per-tick OrbitView.Render
// path in the idle steady state (#363/#364 idle-CPU diagnosis): the world
// clock is never advanced between calls, so this is exactly the picture
// painted twice in a row between two 20 Hz ticks with warp paused / at rest.
//
// Useful with `-cpuprofile` for a repeatable, noise-free breakdown of where
// idle-frame CPU goes, independent of the live-CPU `ps -o %cpu` measurement
// (which also carries tea.Program / terminal I/O overhead this benchmark
// doesn't exercise):
//
//	go test ./internal/tui/screens/ -run '^$' -bench BenchmarkOrbitViewRenderIdle \
//	  -benchtime=3s -cpuprofile=/tmp/cpu.prof
//	go tool pprof -top /tmp/cpu.prof
func BenchmarkOrbitViewRenderIdle(b *testing.B) {
	// Per look (#1073 budget: solid within 15% of dots).
	for _, look := range settings.LookSteps {
		b.Run(string(look), func(b *testing.B) {
			v := NewOrbitView(plainTheme())
			v.SetSettings(settings.Settings{LookName: string(look)})
			v.Resize(120, 40)
			w, err := sim.NewWorld()
			if err != nil {
				b.Fatalf("NewWorld: %v", err)
			}
			v.Render(w, 0, 120, 40) // warm the Framing Event / zoom fit
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				v.Render(w, 0, 120, 40)
			}
		})
	}
}

// BenchmarkOrbitViewRenderCloseZoom is the idle frame zoomed onto an Earth
// launchpad past the textured disc's cap: the ground-fill path (#1102).
func BenchmarkOrbitViewRenderCloseZoom(b *testing.B) {
	for _, look := range settings.LookSteps {
		b.Run(string(look), func(b *testing.B) {
			v := NewOrbitView(plainTheme())
			v.SetSettings(settings.Settings{LookName: string(look)})
			v.Resize(140, 40)
			w, err := sim.NewWorld()
			if err != nil {
				b.Fatalf("NewWorld: %v", err)
			}
			if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: spacecraft.LoadoutSaturnVID, ParentBodyID: "earth", Launchpad: true, Latitude: 28}); err != nil {
				b.Fatalf("SpawnCraft: %v", err)
			}
			v.Render(w, 0, 140, 40)
			for i := 0; i < 60; i++ {
				v.ZoomIn()
			}
			v.Render(w, 0, 140, 40)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				v.Render(w, 0, 140, 40)
			}
		})
	}
}

// BenchmarkOrbitViewRenderByView compares the views a player can idle in at
// 1x warp (ADR 0079): "static" never ticks the world (the cache-friendly
// picture BenchmarkOrbitViewRenderIdle paints), "ticking" runs one world
// Tick between frames, which turns the Follow basis (and the Moon's face)
// the way a live second does.
func BenchmarkOrbitViewRenderByView(b *testing.B) {
	for _, mode := range []sim.ViewMode{sim.ViewFollow, sim.ViewTilted} {
		for _, ticking := range []bool{false, true} {
			name := mode.String() + "/static"
			if ticking {
				name = mode.String() + "/ticking"
			}
			b.Run(name, func(b *testing.B) {
				v := NewOrbitView(plainTheme())
				v.SetSettings(settings.Settings{LookName: string(settings.LookSteps[len(settings.LookSteps)-1])})
				v.Resize(140, 40)
				w, err := sim.NewWorld()
				if err != nil {
					b.Fatalf("NewWorld: %v", err)
				}
				if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: spacecraft.LoadoutLanderID, ParentBodyID: "moon", AltitudeM: 50e3}); err != nil {
					b.Fatalf("SpawnCraft: %v", err)
				}
				w.ViewMode = mode
				v.Render(w, 0, 140, 40)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if ticking {
						w.Tick()
					}
					v.Render(w, 0, 140, 40)
				}
			})
		}
	}
}
