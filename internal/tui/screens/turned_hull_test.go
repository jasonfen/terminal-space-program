package screens

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// hullScene is a vessel seen by a camera: everything draw needs, so a test can
// turn the whole scene together.
type hullScene struct {
	basis         widgets.Basis
	pos, ax, side orbital.Vec3
	sun           orbital.Vec3
	center        orbital.Vec3
	mPerDot       float64
	cols, rows    int
}

func sideOnScene(mPerDot float64) hullScene {
	pos := orbital.Vec3{X: 1.496e11, Y: 3e9, Z: 7e6}
	return hullScene{basis: widgets.DefaultBasis(), pos: pos, center: pos, ax: orbital.Vec3{X: 1}, side: orbital.Vec3{Y: 1},
		sun: orbital.Vec3{Y: 1}, mPerDot: mPerDot, cols: 100, rows: 30}
}

func (s hullScene) turned(axis orbital.Vec3, rad float64) hullScene {
	r := func(p orbital.Vec3) orbital.Vec3 { return orbital.Rotate(p, axis, rad) }
	s.basis = widgets.Basis{X: r(s.basis.X), Y: r(s.basis.Y)}
	s.pos, s.center, s.ax, s.side, s.sun = r(s.pos), r(s.center), r(s.ax), r(s.side), r(s.sun)
	return s
}

// dots draws h and returns the colour of every dot, "" for none.
func (s hullScene) dots(h *turnedHull) [][]lipgloss.Color {
	cv := widgets.NewCanvas(s.cols, s.rows)
	cv.SetBasis(s.basis)
	cv.Center(s.center)
	cv.SetScale(1 / s.mPerDot)
	var hp hullPainter
	hp.draw(cv, h, s.pos, s.ax, s.side, s.ax.Cross(s.side), s.sun, widgets.CellTag{Area: true})
	out := make([][]lipgloss.Color, s.rows*4)
	for y := range out {
		out[y] = make([]lipgloss.Color, s.cols*2)
		for x := range out[y] {
			if cv.SubPixelSet(x, y) {
				out[y][x] = hp.color[y*s.cols*2+x]
			}
		}
	}
	return out
}

func dotExtent(d [][]lipgloss.Color) (w, h int) {
	x0, x1, y0, y1 := math.MaxInt, -1, math.MaxInt, -1
	for y := range d {
		for x := range d[y] {
			if d[y][x] != "" {
				x0, x1, y0, y1 = min(x0, x), max(x1, x), min(y0, y), max(y1, y)
			}
		}
	}
	return x1 - x0 + 1, y1 - y0 + 1
}

func hullOf(t *testing.T, id string) (*spacecraft.Spacecraft, turnedHull) {
	t.Helper()
	c := hullCraft(t, id)
	return c, buildTurnedHull(c)
}

func hullCraft(t *testing.T, id string) *spacecraft.Spacecraft {
	t.Helper()
	w := hullInOrbit(t, id, 400e3)
	return w.ActiveCraft()
}

func hullInOrbit(t *testing.T, id string, altM float64) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: altM, Inclination: 28})
	if err != nil {
		t.Fatal(err)
	}
	c.CurrentAttitudeDir = c.State.V.Unit()
	w.ViewMode = sim.ViewFollow
	w.CentreOnYourVesselInFollow()
	return w
}

// A vessel that does not move on screen draws the same dots, however the camera
// and the vessel are turned together: the noise in the last digits of a world
// position must not flip a dot. At 0.75 m a dot every joint of the 1.5 m rows
// falls exactly on a row of dots.
func TestTurnedHullDrawsTheSameFrameWhenStill(t *testing.T) {
	for _, id := range []string{spacecraft.LoadoutFalcon9ID, "Gateway", "Lander", "Falcon-Heavy"} {
		_, h := hullOf(t, id)
		s := sideOnScene(0.75)
		want := s.dots(&h)
		for i := 1; i <= 24; i++ {
			got := s.turned(orbital.Vec3{X: 0.3, Y: -0.5, Z: 0.8}.Unit(), 0.013*float64(i)).dots(&h)
			n := 0
			for y := range got {
				for x := range got[y] {
					if got[y][x] != want[y][x] {
						n++
					}
				}
			}
			if n != 0 {
				t.Fatalf("%s: turned scene %d differs in %d dots from the same picture", id, i, n)
			}
		}
	}
}

// The hull's roll is the sim's side direction, so wings and side ports hold
// still when the nose points straight up, where nose x up is only noise.
func TestTurnedHullKeepsItsRollNoseUp(t *testing.T) {
	c := hullCraft(t, "Gateway")
	up := c.State.R.Unit()
	var first orbital.Vec3
	for i := range 20 {
		a := float64(i)
		c.CurrentAttitudeDir = up.Add(orbital.Vec3{X: math.Sin(a), Y: math.Cos(a), Z: math.Sin(2 * a)}.Scale(1e-9)).Unit()
		_, side, across, ok := hullAxes(c)
		if !ok || math.Abs(side.Norm()-1) > 1e-9 || math.Abs(across.Norm()-1) > 1e-9 {
			t.Fatalf("no frame nose up: side %v across %v ok %v", side, across, ok)
		}
		if i == 0 {
			first = side
		} else if side.Dot(first) < 0.999999 {
			t.Fatalf("nose up, sample %d: the side direction swung to %v from %v", i, side, first)
		}
	}
}

func TestTurnedHullIsShorterFromBehindAndLitTowardTheSun(t *testing.T) {
	_, h := hullOf(t, spacecraft.LoadoutFalcon9ID)
	s := sideOnScene(0.75)
	w, ht := dotExtent(s.dots(&h))
	if want := h.lengthM() / s.mPerDot; math.Abs(float64(w)-want) > 4 {
		t.Errorf("side on: %d dots long, want about %.0f", w, want)
	}
	if want := 3.7 / s.mPerDot; float64(ht) < want-1 {
		t.Errorf("side on: %d dots across, want at least %.0f", ht, want)
	}
	behind := s
	behind.ax, behind.side = orbital.Vec3{Z: -1}, orbital.Vec3{Y: 1} // the eye is at +Z
	bw, _ := dotExtent(behind.dots(&h))
	if bw*3 > w {
		t.Errorf("from behind the hull is %d dots long, side on %d", bw, w)
	}
	quarter := s
	quarter.ax = orbital.Vec3{X: 0.5, Z: -math.Sqrt(3) / 2}
	if qw, _ := dotExtent(quarter.dots(&h)); qw >= w || qw <= bw {
		t.Errorf("60 degrees off side on: %d dots long, want between %d and %d", qw, bw, w)
	}
	for _, sunY := range []float64{1, -1} {
		s.sun = orbital.Vec3{Y: sunY}
		d := s.dots(&h)
		top, bottom := 0, 0
		mid := s.rows * 2
		for y := range d {
			for x := range d[y] {
				if d[y][x] == "" {
					continue
				}
				var r, g, b int
				if _, err := fmt.Sscanf(string(d[y][x]), "#%02X%02X%02X", &r, &g, &b); err != nil {
					t.Fatalf("colour %q: %v", d[y][x], err)
				}
				if y < mid {
					top += r + g + b
				} else if y > mid {
					bottom += r + g + b
				}
			}
		}
		if (top > bottom) != (sunY > 0) {
			t.Errorf("sun at Y %+.0f: top half brightness %d, bottom %d", sunY, top, bottom)
		}
	}
}

// The picture moves nothing: every docking port the sim measures from sits on
// the end or the side of the drawn hull.
func TestTurnedHullPortsSitOnTheHull(t *testing.T) {
	const tip = 0.75 // half a row: the sim's port is that far inside the hull's end
	n := 0
	for _, id := range spacecraft.LoadoutOrder {
		w := hullInOrbit(t, id, 400e3)
		c := w.ActiveCraft()
		h := buildTurnedHull(c)
		for _, p := range sim.VesselPortGeometry(c).Ports {
			n++
			d := math.Inf(1)
			for _, r := range h.rounds { // the nearest end or side of a piece of hull
				z := p.OffsetM - r.base.X
				if r.axis.X < 0 {
					z = -z
				}
				z, off := math.Max(-z, z-r.lenM), math.Abs(p.LateralM-r.base.Y)
				switch {
				case z <= 0: // beside it
					d = math.Min(d, math.Abs(off-math.Max(r.r0, r.r1)))
				case off <= math.Max(r.r0, r.r1):
					d = math.Min(d, z)
				}
				if off <= math.Max(r.r0, r.r1) && z > -tip-1e-9 {
					d = math.Min(d, math.Abs(z))
				}
			}
			if d > tip+1e-9 {
				t.Errorf("%s: %s port at (%.2f, %.2f) is %.2f m off the drawn hull (%v to %v)", id, p.End, p.OffsetM, p.LateralM, d, h.lo, h.hi)
			}
		}
	}
	if n < 10 {
		t.Fatalf("only %d ports checked", n)
	}
}

// The arrow holds until the hull is 6 dots long, the equal case drawing the
// hull, in dots and in the solid looks.
func TestMapDrawsTheHullFromSixDots(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	for _, look := range settings.LookSteps {
		w := hullInOrbit(t, "Gateway", 400e3)
		c := w.ActiveCraft()
		v := NewOrbitView(plainTheme())
		v.SetSettings(settings.Settings{LookName: string(look)})
		v.Resize(140, 40)
		v.Render(w, 0, 140, 40)
		h := buildTurnedHull(c)
		glyph := []rune(c.Glyph)[0]
		for _, tc := range []struct {
			dots float64
			hull bool
		}{{5.99, false}, {6, true}, {60, true}} {
			v.setUserZoom(tc.dots / h.lengthM() / v.baseScale * (1 + 1e-12))
			out := v.Render(w, 0, 140, 40)
			if got := !strings.ContainsRune(out, glyph); got != tc.hull {
				t.Errorf("%s: at %v dots hull = %v, want %v", look, tc.dots, got, tc.hull)
			}
			if n := v.canvas.CountColor(lipgloss.Color(hullTones(stageSpriteColor(c.Stages[0]))[2])); tc.dots == 60 && n == 0 {
				t.Errorf("%s: none of the hull's shaded side on the map", look)
			}
		}
	}
}

func TestMapZoomsToTheSameClosestPointOnAnyVessel(t *testing.T) {
	for _, alt := range []float64{200e3, 400e3, 35786e3, 300000e3} {
		w := hullInOrbit(t, "Gateway", alt)
		v := NewOrbitView(plainTheme())
		v.Resize(140, 40)
		v.Render(w, 0, 140, 40)
		v.setUserZoom(1e30)
		v.Render(w, 0, 140, 40)
		if got := 1 / v.canvas.Scale(); math.Abs(got-vesselClosestMPerDot) > 1e-9 {
			t.Errorf("%.0f km up: closest zoom %.3f m a dot, want %.2f", alt/1e3, got, vesselClosestMPerDot)
		}
	}
}

// Zoomed onto the hull, a planted burn does not hold the camera in place: the
// vessel would leave the frame in the first tenth of a second.
func TestBurnKeepsTheHullInFrame(t *testing.T) {
	w := hullInOrbit(t, "Gateway", 400e3)
	c := w.ActiveCraft()
	v := NewOrbitView(plainTheme())
	v.Resize(140, 40)
	v.Render(w, 0, 140, 40)
	v.setUserZoom(1 / 0.5 / v.baseScale)
	c.ActiveBurn = &spacecraft.ActiveBurn{}
	for range 2 {
		v.Render(w, 0, 140, 40)
		if d := v.canvas.CenterWorld().Sub(w.CraftInertial()).Norm(); d > 20 {
			t.Fatalf("the camera is %.0f m from the vessel during a burn", d)
		}
		c.State.R = c.State.R.Add(c.State.V)
	}
}

// A lit engine has its flame behind the hull; an idle one has none.
func TestTurnedHullFlameLeavesTheTail(t *testing.T) {
	c := hullCraft(t, spacecraft.LoadoutFalcon9ID)
	tail := func() float64 {
		lo := 0.0
		for _, r := range buildTurnedHull(c).rounds {
			if r.glow {
				lo = math.Min(lo, r.base.Add(r.axis.Scale(r.lenM)).X)
			}
		}
		return lo
	}
	if d := tail(); d != 0 {
		t.Errorf("engine off: a flame reaches %.1f m", d)
	}
	c.Throttle = 1
	c.ManualBurn = &spacecraft.ManualBurn{}
	if d := tail(); d > -5 {
		t.Errorf("engine on: the flame ends %.1f m from the vessel position, want behind the tail", d)
	}
	c.Stages[0].FuelMass = 0
	if d := tail(); d != 0 {
		t.Errorf("tank dry: a flame reaches %.1f m", d)
	}
}

// Wings and legs are folded while the part rides on another, out on its own.
func TestTurnedHullWingsFoldWhileStacked(t *testing.T) {
	_, alone := hullOf(t, "Relay-Comsat")
	_, carried := hullOf(t, "Comsat-Carrier-3")
	if len(alone.plates) == 0 {
		t.Error("a comsat on its own shows no solar wings")
	}
	if n := len(carried.plates); n != 0 {
		t.Errorf("comsats still on the carrier show %d wings", n)
	}
	// A Falcon's legs: folded on the pad and in flight, out under a landed booster.
	c := hullCraft(t, spacecraft.LoadoutFalcon9ID)
	legs := func() (n int) {
		for _, r := range buildTurnedHull(c).rounds {
			if r.thin {
				n++
			}
		}
		return n
	}
	whole := c.Stages
	for _, tc := range []struct {
		stages []spacecraft.Stage
		landed bool
		want   int
	}{{whole, true, 0}, {whole[:1], false, 0}, {whole[:1], true, 8}} {
		c.Stages, c.Landed = tc.stages, tc.landed
		if n := legs(); n != tc.want {
			t.Errorf("%d stages, landed %v: %d leg struts out, want %d", len(tc.stages), tc.landed, n, tc.want)
		}
	}
}

// A solar wing turns about its boom to face the Sun, whichever way the vessel
// points; with the boom at the Sun it stays as built.
func TestSolarWingsFaceTheSun(t *testing.T) {
	boom, built := orbital.Vec3{Z: 7}, orbital.Vec3{X: 1.5}
	for i := range 12 {
		a := float64(i) * math.Pi / 6
		sun := orbital.Vec3{X: math.Cos(a), Y: math.Sin(a), Z: 0.5}.Unit()
		c := sunwardChord(boom, built, sun)
		if math.Abs(c.Norm()-1.5) > 1e-9 || math.Abs(c.Dot(boom)) > 1e-9 {
			t.Fatalf("chord %v is not the same wing on the same boom", c)
		}
		face := boom.Cross(c).Unit()
		if best := math.Sqrt(1 - sun.Z*sun.Z); math.Abs(math.Abs(face.Dot(sun))-best) > 1e-9 {
			t.Errorf("sun %v: the wing catches %.3f of it, want %.3f", sun, math.Abs(face.Dot(sun)), best)
		}
	}
	if c := sunwardChord(boom, built, orbital.Vec3{Z: 1}); c != built {
		t.Errorf("boom at the Sun: chord %v, want it as built (%v)", c, built)
	}
	// And it reaches the picture: side on, the Orion's wings are panels with the
	// Sun behind the eye and thin lines with the Sun ahead of the nose.
	_, h := hullOf(t, "Orion")
	wingDots := func(sun orbital.Vec3) (n int) {
		s := sideOnScene(0.15)
		s.sun = sun
		for _, row := range s.dots(&h) {
			for _, c := range row {
				if c == hullTones("#3557A8")[hullShades] {
					n++
				}
			}
		}
		return n
	}
	if behindEye, ahead := wingDots(orbital.Vec3{Z: 1}), wingDots(orbital.Vec3{X: 1}); ahead == 0 || behindEye < 3*ahead {
		t.Errorf("Orion's wings cover %d dots with the Sun behind the eye, %d with it ahead", behindEye, ahead)
	}
}
