package screens

import (
	"math"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// chaseWorld is one vessel in a circular orbit, nose along its travel, in the
// chase view, sunDeg from the point under the Sun.
func chaseWorld(t testing.TB, id, body string, altM, sunDeg float64) (*sim.World, *OrbitView, *spacecraft.Spacecraft) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = nil, -1
	c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: body, AltitudeM: altM, Inclination: 28})
	if err != nil {
		t.Fatal(err)
	}
	// The spawn will not go this low: put it there.
	c.State.R = c.State.R.Unit().Scale(c.Primary.RadiusMeters() + altM)
	c.State.V = c.State.V.Unit().Scale(math.Sqrt(c.Primary.GravitationalParameter() / c.State.R.Norm()))
	sun := w.BodyPosition(c.Primary).Scale(-1).Unit()
	ax := c.State.R.Cross(sun).Unit()
	turn := math.Acos(c.State.R.Unit().Dot(sun)) - sunDeg*math.Pi/180
	c.State.R, c.State.V = orbital.Rotate(c.State.R, ax, turn), orbital.Rotate(c.State.V, ax, turn)
	c.CurrentAttitudeDir = c.State.V.Unit()
	w.ViewMode = sim.ViewChase
	v := NewOrbitView(plainTheme())
	v.SetSettings(settings.Settings{LookName: "solid-fine"})
	v.Resize(140, 40)
	return w, v, c
}

// chaseScene renders once and gives back the camera, on a cleared canvas set up
// for it, so a test can draw one layer alone.
func chaseScene(w *sim.World, v *OrbitView, c *spacecraft.Spacecraft) chaseCamera {
	v.Render(w, 0, 140, 40)
	v.canvas.Clear()
	return v.chaseCameraFor(w, c)
}

func TestChaseViewHoldsStill(t *testing.T) {
	for _, look := range []string{"dots", "solid-coarse", "solid-fine"} {
		w, v, _ := chaseWorld(t, "Orion", "earth", 400e3, 80)
		v.SetSettings(settings.Settings{LookName: look})
		a := v.Render(w, 0, 140, 40)
		if b := v.Render(w, 0, 140, 40); a != b {
			t.Errorf("%s: two frames of a vessel that did not move differ", look)
		}
	}
}

// The horizon sits where the camera's height puts it: the dip below level is
// acos(R / (R + h)).
func TestChaseHorizonIsWhereTheDipPutsIt(t *testing.T) {
	for _, alt := range []float64{5e3, 50e3, 200e3} {
		w, v, c := chaseWorld(t, "Orion", "moon", alt, 30)
		k := chaseScene(w, v, c)
		v.drawChaseBackdrop(w, c.Primary, &k)
		dip := math.Acos(k.radius / k.at.Norm())
		want := k.midY + k.focal*math.Tan(dip-sim.ChaseLiftDefaultDeg*math.Pi/180)
		got := 0
		for !v.canvas.SubPixelSet(int(k.midX), got) && got < 200 {
			got++
		}
		if math.Abs(float64(got)-want) > 1 {
			t.Errorf("%v m up: the ground starts at row %d, want %.1f", alt, got, want)
		}
	}
}

// The air: blue by day from inside it and along the horizon from above, none at
// night, none on the Moon.
func TestChaseSky(t *testing.T) {
	tone := func(body string, altM, sunDeg, upDeg float64) string {
		w, v, c := chaseWorld(t, "Orion", body, altM, sunDeg)
		k := chaseScene(w, v, c)
		sky := chaseSky(c.Primary, &k)
		if sky == nil {
			return "airless"
		}
		up := k.at.Unit()
		level := k.look.Sub(up.Scale(k.look.Dot(up))).Unit()
		a := upDeg * math.Pi / 180
		return string(sky(level.Scale(math.Cos(a)).Add(up.Scale(math.Sin(a)))))
	}
	blue := func(hex string) int { _, _, b, _ := parseHexColor(hex); return b }
	if level, high := blue(tone("earth", 1e3, 20, 1)), blue(tone("earth", 1e3, 20, 60)); level < 200 || high >= level || high == 0 {
		t.Errorf("by day near the ground: blue %d level, %d high up; want bright, then darker", level, high)
	}
	dip := -math.Acos(6371.0/6771.0) * 180 / math.Pi
	if got := blue(tone("earth", 400e3, 20, dip+0.3)); got < 100 {
		t.Errorf("from orbit the air on the horizon is %d blue, want a lit band", got)
	}
	if got := tone("earth", 400e3, 20, 0); got != "" {
		t.Errorf("from orbit straight ahead there is air: %s", got)
	}
	if got := tone("earth", 1e3, 150, 1); got != "" {
		t.Errorf("at night the sky is %s", got)
	}
	if got := tone("moon", 1e3, 20, 1); got != "airless" {
		t.Errorf("the Moon has a sky: %s", got)
	}
}

// The camera looks along the travel over the ground when low and round the orbit
// when high. Slow, it keeps the way it last went; on the pad, or with nothing to
// keep, it looks along the vessel's heading.
func TestChaseHeading(t *testing.T) {
	_, v, c := chaseWorld(t, "Orion", "earth", 400e3, 30)
	frame := func() (east, north orbital.Vec3) {
		e := chaseSurfaceEastAxis(c.Primary, c.State.R)
		return e, c.State.R.Unit().Cross(e)
	}
	at := func(altM, e, n float64, overGround bool) {
		c.State.R = c.State.R.Unit().Scale(c.Primary.RadiusMeters() + altM)
		east, north := frame()
		c.State.V = east.Scale(e).Add(north.Scale(n)).Add(c.State.R.Unit().Scale(-40))
		if overGround {
			c.State.V = c.State.V.Add(physics.AtmosphereOmega(c.Primary).Cross(c.State.R))
		}
	}
	want := func(what string, deg float64) {
		t.Helper()
		east, north := frame()
		f := v.chaseHeading(c)
		got := math.Mod(math.Atan2(f.Dot(east), f.Dot(north))*180/math.Pi+360, 360)
		if math.Abs(got-deg) > 0.5 {
			t.Errorf("%s: looks along %.1f, want %.1f", what, got, deg)
		}
	}
	c.HeadingTrim = -45 * math.Pi / 180 // heading 045
	at(0, 0, 0, true)
	want("falling straight down, never travelled", 45)
	at(2, chaseTravelFloorMps-1e-6, 0, true)
	want("just under the floor", 45)
	fresh := *c
	c = &fresh
	at(2, 0, -chaseTravelFloorMps-1e-6, true)
	want("just over the floor", 180)
	fresh2 := *c
	c = &fresh2
	at(5e3, 0.5, -0.5, true)
	want("climbing straight up at 5 km", 45)
	at(2, 0, -100, true)
	want("flying south, low", 180)
	at(2, 0, 2, true)
	want("slowed to a hover", 180)
	c.Landed = true
	at(0, 0, 0, true)
	want("landed", 180)
	c.OnPad = true
	want("on the pad", 45)
	c.Landed, c.OnPad = false, false
	at(35786e3, 0, -3000, false)
	want("high up, round the orbit", 180)
	at(400e3, -7000, 0, false)
	want("westward orbit", 270)
	other := *c
	c = &other
	at(2, 0, 0, true)
	want("switched to a vessel that is not moving", 45)
}

func TestChaseCameraStaysOutOfTheGround(t *testing.T) {
	for _, lift := range []float64{14, -30, -90} {
		w, v, c := chaseWorld(t, "Orion", "moon", 3, 30)
		w.NudgeChaseLift(lift - sim.ChaseLiftDefaultDeg)
		k := chaseScene(w, v, c)
		if h := k.at.Norm() - k.radius; h < chaseCameraMinAltM-1e-3 {
			t.Errorf("lift %v: the camera is %.2f m above the ground, want at least %v", lift, h, chaseCameraMinAltM)
		}
		if d := k.at.Sub(k.focus).Norm(); math.Abs(d-k.dist) > 1e-3 {
			t.Errorf("lift %v: the camera is %.1f m from the vessel, want %.1f", lift, d, k.dist)
		}
	}
}

// The vessel's own path runs ahead of it and ends where the ground hides it,
// and behind it on toward the camera and off the bottom of the picture; none
// once landed. Swung 20 degrees, so the two legs are apart.
func TestChaseOrbitRunsAheadToTheHorizonAndBehind(t *testing.T) {
	lit := func(v *OrbitView) (dots [][2]int) {
		for y := 0; y < v.canvas.Rows()*4; y++ {
			for x := 0; x < v.canvas.Cols()*2; x++ {
				if v.canvas.SubPixelSet(x, y) {
					dots = append(dots, [2]int{x, y})
				}
			}
		}
		return
	}
	w, v, c := chaseWorld(t, "Orion", "earth", 400e3, 30)
	w.NudgeChaseYaw(20)
	k := chaseScene(w, v, c)
	v.drawChaseOrbit(c, &k)
	high, end, behind := false, [2]int{-1, -1}, false
	for _, d := range lit(v) {
		high = high || float64(d[1]) < k.midY-30
		if float64(d[0]) > k.midX+4 && d[1] > end[1] { // the far leg, coming down to the ground
			end = d
		}
		behind = behind || d[1] >= v.canvas.Rows()*4-2 && float64(d[0]) < k.midX
	}
	if !high {
		t.Error("the path does not rise ahead of the vessel")
	}
	_, below := k.ground(k.ray(float64(end[0]), float64(end[1]+3)))
	_, into := k.ground(k.ray(float64(end[0]), float64(end[1]-3)))
	if end[1] < 0 || !below || into {
		t.Errorf("the path ahead ends at %v: ground 3 dots below %v, 3 above %v; want it to end at the horizon", end, below, into)
	}
	if !behind {
		t.Error("the path behind the vessel does not reach the bottom of the picture")
	}
	c.Landed = true
	v.canvas.Clear()
	v.drawChaseOrbit(c, &k)
	if n := len(lit(v)); n != 0 {
		t.Errorf("a landed vessel has %d dots of path", n)
	}
}

// Another vessel is drawn at the size its own distance gives it, and not at all
// behind the planet or behind the camera.
func TestChaseOtherVesselsInPerspective(t *testing.T) {
	width := func(aheadM, sideM float64) int {
		w, v, c := chaseWorld(t, "Orion", "earth", 400e3, 30)
		o, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		w.SetActiveCraftIdx(0)
		k := chaseScene(w, v, c)
		count := func() (box [2]int) {
			v.canvas.Clear()
			v.canvas.SetBasis(widgets.Basis{X: k.right, Y: k.up})
			v.canvas.Center(k.world.Add(k.focus))
			v.drawChaseVessels(w, c, &k)
			box = [2]int{1 << 30, -1}
			for x := int(k.midX) + 40; x < v.canvas.Cols()*2; x++ { // right of the Orion
				for y := 0; y < v.canvas.Rows()*4; y++ {
					if v.canvas.SubPixelSet(x, y) {
						box = [2]int{min(box[0], x), max(box[1], x)}
					}
				}
			}
			return box
		}
		h := c.State.R.Cross(c.State.V).Unit()
		turn := aheadM / c.State.R.Norm()
		o.State.R = orbital.Rotate(c.State.R, h, turn).Sub(h.Scale(sideM))
		o.State.V = orbital.Rotate(c.State.V, h, turn)
		o.CurrentAttitudeDir = h // across the view
		b := count()
		return max(0, b[1]-b[0]+1)
	}
	near, far := width(60, 40), width(140, 70)
	if near == 0 || far == 0 {
		t.Fatalf("setup: %d and %d dots wide", near, far)
	}
	// The Orion opens about 21 m from the camera: 81 m against 161 m.
	if r := float64(near) / float64(far); r < 1.7 || r > 2.3 {
		t.Errorf("at twice the distance a vessel is %d dots wide against %d: ratio %.2f, want about 2", far, near, r)
	}
	if n := width(-60, 10); n != 0 {
		t.Errorf("a vessel behind the camera shows %d dots", n)
	}
	if n := width(50*math.Pi/180*6771e3, 1.6e6); n != 0 { // in the frame, under the horizon
		t.Errorf("a vessel behind the planet shows %d dots", n)
	}
}

// The scale bar's scale is the vessel's: a hull end to end measures its length.
func TestChaseScaleIsTheVesselsOwn(t *testing.T) {
	w, v, c := chaseWorld(t, "Orion", "earth", 400e3, 30)
	w.NudgeChaseLift(90) // straight down on it: its whole length shows
	k := chaseScene(w, v, c)
	v.canvas.SetBasis(widgets.Basis{X: k.right, Y: k.up})
	v.canvas.Center(k.world.Add(k.focus))
	v.drawChaseVessels(w, c, &k)
	h := buildTurnedHull(c)
	got := float64(v.hulls.drawn.y1-v.hulls.drawn.y0) / v.canvas.Scale()
	if dots := 2 / v.canvas.Scale(); got < h.lengthM()-dots || got > h.lengthM()+3 { // and its nozzle
		t.Errorf("the hull measures %.1f m by the scale bar, want %.1f to %.1f", got, h.lengthM(), h.lengthM()+3)
	}
}

// The light added from the camera's side shades a hull; it must not turn its
// solar wings, which face the real Sun.
func TestChaseFillLightLeavesTheWingsAlone(t *testing.T) {
	_, h := hullOf(t, "Orion")
	s := sideOnScene(0.1)
	s.sun = orbital.Vec3{X: 0.5, Y: -0.2, Z: -0.8}.Unit()
	draw := func(fill orbital.Vec3) (dots map[[2]int]bool, bright int) {
		cv := widgets.NewCanvas(s.cols, s.rows)
		cv.SetBasis(s.basis)
		cv.Center(s.center)
		cv.SetScale(1 / s.mPerDot)
		hp := hullPainter{fill: fill}
		hp.draw(cv, &h, s.pos, s.ax, s.side, s.ax.Cross(s.side), s.sun, widgets.CellTag{Area: true})
		dots = map[[2]int]bool{}
		for y := 0; y < s.rows*4; y++ {
			for x := 0; x < s.cols*2; x++ {
				if cv.SubPixelSet(x, y) {
					dots[[2]int{x, y}] = true
					r, g, b, _ := parseHexColor(string(hp.color[y*s.cols*2+x]))
					bright += r + g + b
				}
			}
		}
		return
	}
	plain, dark := draw(orbital.Vec3{})
	filled, light := draw(s.basis.DepthAxis())
	if light <= dark {
		t.Errorf("the fill light does not brighten a hull seen on its dark side: %d against %d", light, dark)
	}
	if len(plain) != len(filled) {
		t.Fatalf("the fill light changed the picture's shape: %d dots against %d", len(filled), len(plain))
	}
	for p := range plain {
		if !filled[p] {
			t.Fatalf("the fill light moved the dot at %v", p)
		}
	}
}

// F4 and back gives the map its zoom and pan, whichever scene came between.
func TestChaseReturnsTheMapAsItWas(t *testing.T) {
	w := proximityWorld(t, orbital.Vec3{X: 1000})
	v := NewOrbitView(plainTheme())
	v.Resize(140, 40)
	w.ViewMode = sim.ViewTop
	show := func() { v.Render(w, 0, 140, 40) }
	show()
	v.ZoomIn()
	v.ZoomIn()
	v.PanLeft()
	zoom, pan := v.userZoom, v.panOffset
	for _, path := range [][]func(){
		{func() { w.ToggleChaseView() }, func() { w.ToggleChaseView() }},
		{func() { w.ToggleChaseView() }, func() { w.ToggleProximityView() }, func() { w.ToggleProximityView() }, func() { w.ToggleChaseView() }},
		{func() { w.ToggleProximityView() }, func() { w.ToggleChaseView() }, func() { w.ToggleChaseView() }, func() { w.ToggleProximityView() }},
	} {
		for i, press := range path {
			press()
			show()
			if i == 0 {
				v.ZoomOut()
			}
		}
		if w.ViewMode != sim.ViewTop || v.userZoom != zoom || v.panOffset != pan {
			t.Fatalf("back on %s at zoom %v pan %v, want top, %v, %v", w.ViewMode, v.userZoom, v.panOffset, zoom, pan)
		}
	}
}

// With no vessel in the system on screen there is no scene, only the way back;
// a click in the chase view never plans a burn.
func TestChaseWithoutAVessel(t *testing.T) {
	w, v, c := chaseWorld(t, "Orion", "earth", 400e3, 30)
	v.Render(w, 0, 140, 40)
	v.setUserZoom(1e-4) // far enough back for the orbit to be under the click
	v.Render(w, 0, 140, 40)
	if _, ok := v.ProjectToOrbit(w, 70, 10); ok {
		t.Error("a click in the chase view picked a point on the orbit")
	}
	c.SystemIdx++
	if f := v.Render(w, 0, 140, 40); !strings.Contains(f, "no vessel here") || !strings.Contains(f, "[F4] back") {
		t.Error("the empty scene does not say why, or how to leave")
	}
	if v.canvas.CountColor(render.ColorCurrentOrbit) != 0 {
		t.Error("the empty scene draws an orbit")
	}
}

// Zoom narrows the lens as well as closing the camera (#1184): the backdrop
// magnifies, the vessel's scale does not change, and at zoom 1 and wider the
// camera is the old one.
func TestChaseZoomNarrowsTheLens(t *testing.T) {
	w, v, c := chaseWorld(t, "Orion", "moon", 50e3, 30)
	v.Render(w, 0, 140, 40)
	width := float64(v.canvas.Cols() * 2)
	at := func(z float64) chaseCamera { v.userZoom = z; return v.chaseCameraFor(w, c) }
	clampZ := chaseLensMax * chaseLensMax
	for _, z := range []float64{0.01, 0.5, 1, 1 + 1e-9} {
		k := at(z)
		if want := chaseFocal * width * math.Max(1, math.Sqrt(z)); math.Abs(k.focal-want) > 1e-9*want {
			t.Errorf("zoom %v: focal %v, want %v", z, k.focal, want)
		}
		if z <= 1 && (k.focal != chaseFocal*width || k.dist != chaseFocal*width/(v.baseScale*z)) {
			t.Errorf("zoom %v: focal %v dist %v, not the old camera", z, k.focal, k.dist)
		}
	}
	if below, above := at(clampZ*0.99).focal, at(clampZ*1.01).focal; !(below < chaseLensMax*chaseFocal*width && above == chaseLensMax*chaseFocal*width) {
		t.Errorf("clamp: focal %v just below, %v just above, want the second to be %v", below, above, chaseLensMax*chaseFocal*width)
	}
	prev := math.Inf(1)
	for _, z := range []float64{0.5, 1, 2, 4, 8, 9, 12, 30, 100} {
		k := at(z)
		if got := k.focal / k.dist; math.Abs(got-v.baseScale*z) > 1e-9*got {
			t.Errorf("zoom %v: the vessel's scale is %v, want %v", z, got, v.baseScale*z)
		}
		if k.dist >= prev {
			t.Errorf("zoom %v: camera is %v m away, not closer than %v", z, k.dist, prev)
		}
		prev = k.dist
	}
	// Two fixed directions on the horizon, 10 degrees apart, are further apart on
	// the canvas when zoomed in; and the ground starts further below the middle.
	spread := func(z float64) float64 {
		k := at(z)
		x := func(deg float64) float64 {
			d := orbital.Rotate(k.look, k.up, deg*math.Pi/180)
			return k.focal * d.Dot(k.right) / d.Dot(k.look)
		}
		return math.Abs(x(5) - x(-5))
	}
	if wide, narrow := spread(1), spread(6); narrow < 1.5*wide {
		t.Errorf("10 degrees covers %.1f dots at zoom 1 and %.1f at zoom 6, want a clear gain", wide, narrow)
	}
	groundRow := func(z float64) int {
		v.userZoom = z
		v.canvas.Clear()
		k := v.chaseCameraFor(w, c)
		v.drawChaseBackdrop(w, c.Primary, &k)
		row := 0
		for !v.canvas.SubPixelSet(int(k.midX), row) && row < 200 {
			row++
		}
		return row - int(k.midY)
	}
	if a, b := groundRow(1), groundRow(6); math.Abs(float64(b)) <= math.Abs(float64(a)) {
		t.Errorf("the horizon is %d rows from the middle zoomed in and %d at zoom 1, want further", b, a)
	}
}

// The camera cannot go closer than chaseClosestMPerDot.
func TestChaseClosestZoom(t *testing.T) {
	w, v, _ := chaseWorld(t, "Orion", "earth", 400e3, 30)
	v.Render(w, 0, 140, 40)
	for range 60 {
		v.ZoomIn()
	}
	v.Render(w, 0, 140, 40)
	if got := 1 / v.canvas.Scale(); math.Abs(got-chaseClosestMPerDot) > 1e-9 {
		t.Errorf("closest zoom is %v m a dot, want %v", got, chaseClosestMPerDot)
	}
}

// BenchmarkChaseView is a frame with the view moving (ADR 0080 decision 10: 5 ms
// at 140x40): low over the day and night line, the dearest case, in each look.
func BenchmarkChaseView(b *testing.B) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	for _, look := range []string{"dots", "solid-coarse", "solid-fine"} {
		b.Run(look, func(b *testing.B) {
			w, v, c := chaseWorld(b, "Orion", "earth", 2e3, 85)
			v.SetSettings(settings.Settings{LookName: look})
			h := c.State.R.Cross(c.State.V).Unit()
			for b.Loop() {
				c.State.R, c.State.V = orbital.Rotate(c.State.R, h, 5.7e-5), orbital.Rotate(c.State.V, h, 5.7e-5)
				v.Render(w, 0, 140, 40)
			}
		})
	}
}
