package screens

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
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
func (s hullScene) dots(h *turnedHull) [][]render.Color {
	cv := widgets.NewCanvas(s.cols, s.rows)
	cv.SetBasis(s.basis)
	cv.Center(s.center)
	cv.SetScale(1 / s.mPerDot)
	var hp hullPainter
	hp.draw(cv, h, s.pos, s.ax, s.side, s.ax.Cross(s.side), s.sun, widgets.CellTag{Area: true})
	out := make([][]render.Color, s.rows*4)
	for y := range out {
		out[y] = make([]render.Color, s.cols*2)
		for x := range out[y] {
			if cv.SubPixelSet(x, y) {
				out[y][x] = hp.color[y*s.cols*2+x]
			}
		}
	}
	return out
}

func dotExtent(d [][]render.Color) (w, h int) {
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
			shaded := hullTones(stageSpriteColor(c.Stages[0]))[2]
			if n := v.canvas.CountColor(shaded) + v.canvas.CountColor(dotsHullInk(shaded)); tc.dots == 60 && n == 0 {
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
	full := tail()
	// #1138: a planted burn flies its own throttle, so its flame shows with the
	// hand throttle cut.
	c.Throttle, c.ManualBurn = 0, nil
	c.ActiveBurn = &spacecraft.ActiveBurn{DVRemaining: 100, Throttle: 1}
	if d := tail(); d != full {
		t.Errorf("planted burn at 100%% with the hand throttle cut: the flame ends at %.1f m, want %.1f", d, full)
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
				if c == "#1E2C5E" || c == wingRibColor {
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

func haloLikeStage(t *testing.T) spacecraft.Stage {
	t.Helper()
	st, ok := spacecraft.BuildStage("rcs-tug")
	if !ok {
		t.Fatal("no rcs-tug")
	}
	st.DiameterM = 3
	st.PartPorts = []spacecraft.PartPort{{End: "top"}, {End: "bottom"}, {End: "side-a"}, {End: "side-b"}}
	return st
}

func matedStation(t *testing.T, mates ...spacecraft.DockMate) *spacecraft.Spacecraft {
	t.Helper()
	tug, _ := spacecraft.BuildStage("rcs-tug")
	comps := []spacecraft.DockedComponent{{Name: "Station", Stages: []spacecraft.Stage{haloLikeStage(t)}}}
	for i := range mates {
		m := mates[i]
		comps = append(comps, spacecraft.DockedComponent{Name: "V", Stages: []spacecraft.Stage{tug}, Mate: &m})
	}
	c := &spacecraft.Spacecraft{DockedComponents: comps, CurrentAttitudeDir: orbital.Vec3{Y: 1}}
	c.State.R, c.State.V = orbital.Vec3{X: 1}, orbital.Vec3{Y: -1} // the sim's side-a direction is then +X
	for _, k := range comps {
		c.Stages = append(c.Stages, k.Stages...)
	}
	return c
}

// Hand counted: the station hull runs -0.75..5.25 along the nose; a visitor
// docked by its nose on the station's bottom end lies 0.6 m below it,
// -7.35..-1.35, and the joint fills that gap.
func TestTurnedHullPlacesAVisitorBelowTheStation(t *testing.T) {
	h := buildTurnedHull(matedStation(t, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "bottom"}))
	span := func(r hullRound) (lo, hi float64) {
		a, b := r.base.X, r.base.Add(r.axis.Scale(r.lenM)).X
		return math.Min(a, b), math.Max(a, b)
	}
	want := [][2]float64{{-0.75, 5.25}, {-7.35, -1.35}, {-1.35, -0.75}}
	if len(h.rounds) != len(want) {
		t.Fatalf("%d pieces, want the station, the visitor and the joint", len(h.rounds))
	}
	for i, r := range h.rounds {
		if lo, hi := span(r); math.Abs(lo-want[i][0]) > 1e-9 || math.Abs(hi-want[i][1]) > 1e-9 {
			t.Errorf("piece %d (%s) spans %.3f..%.3f, want %.3f..%.3f", i, r.color, lo, hi, want[i][0], want[i][1])
		}
	}
}

// A visitor on each radial port stands out sideways: the lit width across the
// station's middle is the hull plus 2 x (0.6 m gap + 6 m visitor), 16.2 m,
// where the station alone is 3 m. Both visitors are drawn, on both sides.
func TestMatedHullDrawsBothRadialVisitors(t *testing.T) {
	const scale = 8.0
	width := func(c *spacecraft.Spacecraft) float64 {
		v := newProximityTestView(t, 104, 30)
		frame := orbital.LVLHFrame{AlongTrack: orbital.Vec3{X: 1}, RadialOut: orbital.Vec3{Y: 1}, CrossTrack: orbital.Vec3{Z: 1}}
		v.canvas.SetBasis(widgets.Basis{X: frame.AlongTrack, Y: frame.RadialOut})
		v.canvas.SetScale(scale)
		v.canvas.Center(orbital.Vec3{})
		shown := false
		if !v.drawProximityHull(&shown, c, orbital.Vec3{}) {
			t.Fatal("drawProximityHull refused")
		}
		_, py, _ := v.canvas.Project(orbital.Vec3{})
		mid := py - int(2.25*scale)
		return float64(litExtentAcross(v, mid-1, mid+1)) / scale
	}
	alone := width(matedStation(t, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "top"})) // one on the nose only: width at mid is the station's
	both := width(matedStation(t, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-a"}, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-b"}))
	if math.Abs(alone-3) > 0.7 {
		t.Errorf("station alone drawn %.2f m wide, want about 3", alone)
	}
	if math.Abs(both-16.2) > 0.8 {
		t.Errorf("two radial visitors drawn %.2f m wide, want about 16.2", both)
	}
}

// One radial visitor on side-a goes to the side the sim's SideDir points
// (here screen right), not the other: the picture and the aim share the one
// direction. Nothing is lit to the left of the hull at the middle row.
func TestMatedHullPutsSideAOnTheSimsSide(t *testing.T) {
	const scale = 8.0
	for _, side := range []float64{1, -1} {
		v := newProximityTestView(t, 104, 30)
		frame := orbital.LVLHFrame{AlongTrack: orbital.Vec3{X: 1}, RadialOut: orbital.Vec3{Y: 1}, CrossTrack: orbital.Vec3{Z: 1}}
		v.canvas.SetBasis(widgets.Basis{X: frame.AlongTrack, Y: frame.RadialOut})
		v.canvas.SetScale(scale)
		v.canvas.Center(orbital.Vec3{})
		shown := false
		c := matedStation(t, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-a"})
		c.State.V.Y = -side
		if !v.drawProximityHull(&shown, c, orbital.Vec3{}) {
			t.Fatal("refused")
		}
		px, py, _ := v.canvas.Project(orbital.Vec3{})
		mid := py - int(2.25*scale)
		left, right := 0, 0
		for x := 0; x < v.canvas.Cols()*2; x++ {
			if v.canvas.SubPixelSet(x, mid) {
				if x < px-int(2*scale) {
					left++
				}
				if x > px+int(2*scale) {
					right++
				}
			}
		}
		if (side > 0 && (right == 0 || left != 0)) || (side < 0 && (left == 0 || right != 0)) {
			t.Errorf("SideDir x=%+.0f: lit left %d right %d of the hull", side, left, right)
		}
	}
}

// twoDocked is a vessel of one-stage components docked nose to nose in a chain.
func twoDocked(blocks ...[]spacecraft.Stage) *spacecraft.Spacecraft {
	c := &spacecraft.Spacecraft{CurrentAttitudeDir: orbital.Vec3{Y: 1}}
	for _, b := range blocks {
		c.DockedComponents = append(c.DockedComponents, spacecraft.DockedComponent{Name: "V", Stages: b})
		c.Stages = append(c.Stages, b...)
	}
	return c
}

// roundSpan is where along the nose the piece in colour col lies.
func roundSpan(t *testing.T, h turnedHull, col render.Color) (lo, hi float64) {
	t.Helper()
	for _, r := range h.rounds {
		if r.color == col {
			a, b := r.base.X, r.base.Add(r.axis.Scale(r.lenM)).X
			return math.Min(a, b), math.Max(a, b)
		}
	}
	t.Fatalf("no %s piece", col)
	return 0, 0
}

// A docked composite draws its docked block nose to the seam.
func TestProximityHullFlipsDockedBlock(t *testing.T) {
	a := spacecraft.Stage{LaunchSpriteRowsPx: 4, Color: "#FF0000"}
	b := spacecraft.Stage{LaunchSpriteRowsPx: 6, Color: "#00FF00"}
	c := spacecraft.Stage{LaunchSpriteRowsPx: 4, Color: "#0000FF"}
	plain := buildTurnedHull(&spacecraft.Spacecraft{Stages: []spacecraft.Stage{a, b, c}, CurrentAttitudeDir: orbital.Vec3{Y: 1}})
	bLo, _ := roundSpan(t, plain, "#00FF00")
	if cLo, _ := roundSpan(t, plain, "#0000FF"); bLo >= cLo {
		t.Fatal("control: unflipped stack should run B below C")
	}
	flipped := buildTurnedHull(twoDocked([]spacecraft.Stage{a}, []spacecraft.Stage{b, c}))
	bLo, _ = roundSpan(t, flipped, "#00FF00")
	if cLo, _ := roundSpan(t, flipped, "#0000FF"); cLo >= bLo {
		t.Errorf("C should sit below B (nose to the seam), got C %.1f B %.1f", cLo, bLo)
	}
}

// The joint between docked hulls fills the 0.6 m gap between them and no more,
// for a one-row seam (4 rows) and a taper-plus-separator one (6).
func TestProximityDockSeamFillsTheGap(t *testing.T) {
	for _, rows := range []int{4, 6} {
		h := buildTurnedHull(twoDocked([]spacecraft.Stage{{LaunchSpriteRowsPx: rows, Color: "#FF0000"}}, []spacecraft.Stage{{LaunchSpriteRowsPx: rows, Color: "#00FF00"}}))
		_, lowHead := roundSpan(t, h, "#FF0000")
		highTail, _ := roundSpan(t, h, "#00FF00")
		if gap := highTail - lowHead; math.Abs(gap-0.6) > 1e-9 {
			t.Errorf("%d rows: gap between the hulls = %.3f m, want 0.6", rows, gap)
		}
		if lo, hi := roundSpan(t, h, dockSeamColor()); math.Abs(lo-lowHead) > 1e-9 || math.Abs(hi-highTail) > 1e-9 {
			t.Errorf("%d rows: joint %.3f..%.3f m, want %.3f..%.3f", rows, lo, hi, lowHead, highTail)
		}
	}
}

// A solar wing shows a rib at each end and between its panels, at the panel
// count in shapes.json; ribs under wingRibMinDots apart thin to every second
// one, at exactly that distance they all show, and a speck has none.
func TestSolarWingsShowTheirPanels(t *testing.T) {
	ribs := func(panels int, mPerDot float64) (n int) {
		h := turnedHull{plates: []hullPlate{{u: orbital.Vec3{X: 10}, v: orbital.Vec3{Z: 2}, color: "#1E2C5E", facesSun: true, panels: panels}}}
		s := sideOnScene(mPerDot)
		s.sun = orbital.Vec3{Z: 1}
		d := s.dots(&h)
		row := d[len(d)/2] // along the boom
		for x := 1; x < len(row); x++ {
			if row[x] == wingRibColor && row[x-1] != wingRibColor {
				n++
			}
		}
		return n
	}
	for _, c := range []struct {
		panels  int
		mPerDot float64
		want    int
	}{
		{5, 0.15, 6},
		{3, 0.15, 4},
		{0, 0.15, 0},   // no published count
		{20, 0.25, 21}, // 4 dots apart: all
		{20, 0.26, 11}, // 3.8 dots: every second
		{20, 0.6, 6},   // 1.7 dots: every fourth
		{5, 6, 0},      // the whole wing is 3 dots
	} {
		if got := ribs(c.panels, c.mPerDot); got != c.want {
			t.Errorf("%d panels at %v m a dot: %d ribs, want %d", c.panels, c.mPerDot, got, c.want)
		}
	}
	// Nearly edge on, a slanted wing under wingRibMinWide dots wide has none:
	// they would run along it, not across.
	narrow := func(chord float64) int {
		h := turnedHull{plates: []hullPlate{{u: orbital.Vec3{X: 10, Z: 3}, v: orbital.Vec3{Y: chord}, color: "#1E2C5E", facesSun: true, panels: 5}}}
		s := sideOnScene(0.25)
		s.sun = orbital.Vec3{X: -3, Z: 10}.Unit()
		n := 0
		for _, row := range s.dots(&h) {
			for _, c := range row {
				if c == wingRibColor {
					n++
				}
			}
		}
		return n
	}
	if at, under := narrow(wingRibMinWide*0.25/2), narrow(wingRibMinWide*0.25/2-0.01); at == 0 || under != 0 {
		t.Errorf("a wing exactly %v dots wide has %d rib dots, one just under it %d; want some and none", wingRibMinWide, at, under)
	}
	_, h := hullOf(t, "Orion")
	wings := 0
	for _, p := range h.plates {
		if p.facesSun && p.panels == 3 {
			wings++
		}
	}
	if wings != 4 {
		t.Errorf("%d of Orion's wings have their 3 panels, want 4", wings)
	}
	for id, want := range map[string]int{"orion-esm": 3, "ppe": 22, "europa-clipper": 5, "dawn": 5, "tdrs": 3, "iridium-next": 2, "starlink": 0} {
		for _, p := range spacecraft.PartShapes[id].Pieces {
			if p.Kind == spacecraft.PiecePlate && p.Deploy && p.Panels != want {
				t.Errorf("%s: %d panels a wing, want %d", id, p.Panels, want)
			}
		}
	}
}

// In the dots look a hull's dark paint is drawn lighter, never past a brighter
// one, and bright paint as it is; and each cell that
// is all hull has a dark background of it: thin dark dots were lost on the sky
// and the ground (playtest 2026-12-18). A cell only partly hull, and every
// cell of an open frame (the launch tower), keep what is behind them.
func TestHullReadsInTheDotsLook(t *testing.T) {
	_, h := hullOf(t, "Falcon-9-Dragon")
	s := sideOnScene(0.25)
	draw := func(look widgets.Look, open bool) (*widgets.Canvas, hullPainter) {
		cv := widgets.NewCanvas(s.cols, s.rows)
		cv.SetLook(look)
		cv.SetBasis(s.basis)
		cv.Center(s.center)
		cv.SetScale(1 / s.mPerDot)
		hp := hullPainter{open: open}
		hp.draw(cv, &h, s.pos, s.ax, s.side, s.ax.Cross(s.side), s.sun, widgets.CellTag{Area: true})
		return cv, hp
	}
	lum := func(c render.Color) int { r, g, b, _ := parseHexColor(string(c)); return r + g + b }
	cv, hp := draw(widgets.LookDots, false)
	full, part := 0, 0
	for row := range s.rows {
		for col := range s.cols {
			n := 0
			for y := row * 4; y < row*4+4; y++ {
				for x := col * 2; x < col*2+2; x++ {
					if cv.SubPixelSet(x, y) {
						n++
					}
				}
			}
			bg := cv.CellBackground(col, row)
			switch {
			case n == 8:
				full++
				var top render.Color // darker than the brightest dot drawn over it
				for i := range 8 {
					if dot := dotsHullInk(hp.color[(row*4+i/2)*s.cols*2+col*2+i%2]); top == "" || lum(dot) > lum(top) {
						top = dot
					}
				}
				if bg == "" || lum(bg) >= lum(top) {
					t.Fatalf("cell (%d,%d) is all hull, background %q under dots up to %q", col, row, bg, top)
				}
			case n > 0:
				part++
				if bg != "" {
					t.Fatalf("cell (%d,%d) is %d dots of hull and has a background %q", col, row, n, bg)
				}
			}
		}
	}
	if full == 0 || part == 0 {
		t.Fatalf("setup: %d full cells, %d part cells", full, part)
	}
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	frame := cv.String()
	var paints []render.Color // of cells all one paint: a cell shows one colour
	for row := range s.rows {
		for col := range s.cols {
			c, same := hp.color[row*4*s.cols*2+col*2], true
			for i := range 8 {
				x, y := col*2+i%2, row*4+i/2
				same = same && cv.SubPixelSet(x, y) && hp.color[y*s.cols*2+x] == c
			}
			if same && !slices.Contains(paints, c) {
				paints = append(paints, c)
			}
		}
	}
	if len(paints) < 2 {
		t.Fatalf("setup: %d paints in whole cells", len(paints))
	}
	for _, paint := range paints {
		r, g, b, _ := parseHexColor(string(dotsHullInk(paint)))
		if paint == "" || !strings.Contains(frame, fmt.Sprintf("38;2;%d;%d;%dm", r, g, b)) && !strings.Contains(frame, fmt.Sprintf("38;2;%d;%d;%d;48", r, g, b)) {
			t.Errorf("paint %q is not drawn as %q in the dots look", paint, dotsHullInk(paint))
		}
	}
	lumOf := func(c render.Color) float64 {
		r, g, b, _ := parseHexColor(string(c))
		return 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
	}
	prev := -1.0
	for v := 0; v <= 255; v++ {
		c := render.Color(fmt.Sprintf("#%02X%02X%02X", v, v, v))
		got := lumOf(dotsHullInk(c))
		if got < prev-0.5 || got < float64(v)-0.5 || v >= 160 && dotsHullInk(c) != c { // the equal case, 160, is kept
			t.Fatalf("grey %d is drawn at brightness %.1f, after %.1f for the one below", v, got, prev)
		}
		prev = got
	}
	if open, _ := draw(widgets.LookDots, true); func() bool {
		for row := range s.rows {
			for col := range s.cols {
				if open.CellBackground(col, row) != "" {
					return true
				}
			}
		}
		return false
	}() {
		t.Error("an open frame has cell backgrounds in the dots look")
	}
}
