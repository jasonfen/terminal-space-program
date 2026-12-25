package screens

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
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

// BenchmarkOrbitViewRenderHull is the frame with a turned hull on it and the
// view moving (ADR 0080 budget: 5 ms at 140x40): a vessel that fills the frame,
// and the same one at the closest zoom, where every dot is hull.
func BenchmarkOrbitViewRenderHull(b *testing.B) {
	for _, look := range []settings.Look{settings.LookSteps[0], settings.LookSteps[len(settings.LookSteps)-1]} {
		for _, id := range []string{spacecraft.LoadoutSaturnVID, "Falcon-Heavy", "Gateway"} {
			for _, m := range []float64{0, 0.4, vesselClosestMPerDot} {
				b.Run(fmt.Sprintf("%s/%s/%v", look, id, m), func(b *testing.B) {
					v := NewOrbitView(plainTheme())
					v.SetSettings(settings.Settings{LookName: string(look)})
					v.Resize(140, 40)
					w, err := sim.NewWorld()
					if err != nil {
						b.Fatalf("NewWorld: %v", err)
					}
					if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3}); err != nil {
						b.Fatalf("SpawnCraft: %v", err)
					}
					w.ViewMode = sim.ViewFollow
					w.CentreOnYourVesselInFollow()
					v.Render(w, 0, 140, 40)
					if m > 0 { // 0 is the opening view, with no hull: the cost to compare with
						v.setUserZoom(1 / m / v.baseScale)
					}
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						w.Tick()
						v.Render(w, 0, 140, 40)
					}
				})
			}
		}
	}
}

// closeZoomPlace is the ground a close-zoom frame looks down on: a point on
// Earth and where the Sun stands there (1 noon, 0 the day and night line, -1
// midnight).
type closeZoomPlace struct {
	name     string
	lat, lon float64
	sun      float64
}

var (
	closeZoomSea   = closeZoomPlace{"sea-noon", 0, -150, 1}
	closeZoomCoast = closeZoomPlace{"coast-noon", 38, 25, 1} // the Aegean
	closeZoomEdge  = closeZoomPlace{"sea-edge", 0, -150, 0}
)

// gameTheme is tui.DefaultTheme, which this package cannot import: the HUD's
// colours and borders are part of what a frame costs.
func gameTheme() Theme {
	cyan, gray := render.Color("#5FD7FF"), render.Color("#5F5F5F")
	return Theme{
		Primary: lipgloss.NewStyle().Foreground(lipgloss.Color(cyan)),
		Warning: lipgloss.NewStyle().Foreground(lipgloss.Color("#FFAF00")),
		Alert:   lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5F5F")),
		Dim:     lipgloss.NewStyle().Foreground(lipgloss.Color(gray)),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(cyan)).Padding(0, 1),
		Footer:  lipgloss.NewStyle().Foreground(lipgloss.Color(gray)).Italic(true),
		Title:   lipgloss.NewStyle().Foreground(lipgloss.Color(cyan)).Bold(true),
	}
}

// closeZoomFrame is a Falcon 9 400 km over p, heading east, in the Follow view
// zoomed in presses steps from the fit (22 is 2.25 km a dot, past the textured
// disc's cap), at 140x40 in the game's theme. Earth is turned so p sees the Sun
// as p.sun asks. The vessel's blink is held still.
func closeZoomFrame(tb testing.TB, look settings.Look, p closeZoomPlace, presses int) (*OrbitView, *sim.World) {
	tb.Helper()
	v := NewOrbitView(gameTheme())
	v.blinkNow = func() time.Time { return time.Unix(1000, 0) }
	v.SetSettings(settings.Settings{LookName: string(look)})
	v.Resize(140, 40)
	w, err := sim.NewWorld()
	if err != nil {
		tb.Fatalf("NewWorld: %v", err)
	}
	if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Falcon-9-Dragon", ParentBodyID: "earth", AltitudeM: 400e3}); err != nil {
		tb.Fatalf("SpawnCraft: %v", err)
	}
	w.CentreOnYourVesselInFollow()
	c := w.ActiveCraft()
	b := c.Primary
	pos := w.BodyPosition(b)
	sunDir := pos.Scale(-1).Unit()
	up := func(t time.Time) orbital.Vec3 {
		u := render.BodyFixedToWorld(b, p.lat, p.lon, t)
		return orbital.Vec3{X: u.X, Y: u.Y, Z: u.Z}
	}
	best, miss := w.Clock.RotationTime, math.Inf(1)
	for m := 0; m < 24*60; m++ { // the minute of the day that puts the Sun where p.sun asks
		t := w.Clock.RotationTime.Add(time.Duration(m) * time.Minute)
		d := up(t).Dot(sunDir)
		if p.sun != 0 {
			d = 1 - p.sun*d
		}
		if math.Abs(d) < miss {
			best, miss = t, math.Abs(d)
		}
	}
	w.Clock.RotationTime = best
	n := render.BodyRotationAxisWorld(b)
	r := b.RadiusMeters() + 400e3
	c.State.R = up(best).Scale(r)
	c.State.V = orbital.Vec3{X: n.X, Y: n.Y, Z: n.Z}.Cross(c.State.R).Unit().Scale(math.Sqrt(b.GravitationalParameter() / r))
	v.Render(w, 0, 140, 40)
	for i := 0; i < presses; i++ {
		v.ZoomIn()
	}
	return v, w
}

// stepAlongOrbit turns the active vessel deg round its orbit, as a tick would
// (0.00325 deg is one 20 Hz tick 400 km over Earth, 385 m of ground), without
// the cost of the tick.
func stepAlongOrbit(w *sim.World, deg float64) {
	c := w.ActiveCraft()
	h := c.State.R.Cross(c.State.V).Unit()
	s, k := math.Sincos(deg * math.Pi / 180)
	turn := func(v orbital.Vec3) orbital.Vec3 { // v is in the orbit plane
		return v.Scale(k).Add(h.Cross(v).Scale(s))
	}
	c.State.R, c.State.V = turn(c.State.R), turn(c.State.V)
}

// BenchmarkOrbitViewRenderCloseZoomMoving is a close-zoom frame as the game
// draws it, against ADR 0080's cap of 5 ms a frame: truecolor (go test is
// colourless by default, and the colour escapes are a third of a frame), the
// game's theme, and the view moving as it does at 1x. Three grounds: open sea
// at noon (one colour), a coast, and the day and night line, where no two dots
// share a colour. BenchmarkOrbitViewRenderCloseZoom above stands still on the
// pad at noon in one colour with no escapes written, which hid all of #1118.
func BenchmarkOrbitViewRenderCloseZoomMoving(b *testing.B) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	for _, p := range []closeZoomPlace{closeZoomSea, closeZoomCoast, closeZoomEdge} {
		for _, look := range settings.LookSteps {
			b.Run(p.name+"/"+string(look), func(b *testing.B) {
				v, w := closeZoomFrame(b, look, p, 22)
				c := w.ActiveCraft()
				r0, v0 := c.State.R, c.State.V
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if i%100 == 0 { // stay over the same ground
						c.State.R, c.State.V = r0, v0
					}
					stepAlongOrbit(w, 0.00325)
					v.Render(w, 0, 140, 40)
				}
			})
		}
	}
}

// BenchmarkReliefMoving is a frame over relief (ADR 0080 decision 8), and on
// Earth its pattern and clouds, with the view moving, against decision 10's
// 5 ms: the chase view and the map zoomed 12 and 20 steps in, 150 km over the
// Moon, Mars and Earth with the Sun 80 degrees from overhead. Above the air: in
// it the title bar's landing prediction costs more than the picture (#1180).
// earth/warp is Earth filling the map under fast warp: ten game minutes a
// frame, so the Sun and the clouds move and the disk is drawn anew each frame.
func BenchmarkReliefMoving(b *testing.B) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	for _, body := range []string{"moon", "mars", "earth"} {
		for _, zoom := range []int{-1, 12, 20} {
			name := fmt.Sprintf("%s/map+%d", body, zoom)
			if zoom < 0 {
				name = body + "/chase"
			}
			b.Run(name, func(b *testing.B) {
				w, v, c := chaseWorld(b, "Orion", body, 150e3, 80)
				if zoom >= 0 {
					w.ViewMode = sim.ViewFollow
					w.CentreOnYourVesselInFollow()
					v.Render(w, 0, 140, 40)
					for range zoom {
						v.ZoomIn()
					}
				}
				h := c.State.R.Cross(c.State.V).Unit()
				for b.Loop() {
					c.State.R, c.State.V = orbital.Rotate(c.State.R, h, 5.7e-5), orbital.Rotate(c.State.V, h, 5.7e-5)
					v.Render(w, 0, 140, 40)
				}
			})
		}
	}
	b.Run("earth/warp", func(b *testing.B) {
		w, v, c := chaseWorld(b, "Orion", "earth", 400e3, 60)
		w.ViewMode = sim.ViewFollow
		w.CentreOnYourVesselInFollow()
		v.Render(w, 0, 140, 40)
		for range 12 {
			v.ZoomIn()
		}
		h := c.State.R.Cross(c.State.V).Unit()
		for b.Loop() {
			w.Clock.RotationTime = w.Clock.RotationTime.Add(10 * time.Minute)
			c.State.R, c.State.V = orbital.Rotate(c.State.R, h, 1e-3), orbital.Rotate(c.State.V, h, 1e-3)
			v.Render(w, 0, 140, 40)
		}
	})
}
