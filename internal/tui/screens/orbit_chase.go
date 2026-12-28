package screens

import (
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// The chase view (ADR 0080 decision 4): a perspective scene behind and above the
// active vessel, looking along its travel. Same screen, boxes and flight keys as
// the map.

const (
	// chaseFocal is the focal length in canvas widths: about 67 degrees across.
	chaseFocal = 0.75
	// chaseLensMax is the most the lens narrows, as a multiple of chaseFocal:
	// about 25 degrees across, reached at a zoom of its square.
	chaseLensMax = 3.007
	// chaseFitLengths is how many vessel lengths back the camera opens, and
	// chaseFitFloorM the shortest vessel it allows for.
	chaseFitLengths = 2.6
	chaseFitFloorM  = 8.0
	// chaseClosestMPerDot is the closest zoom, in metres a dot at the vessel.
	chaseClosestMPerDot = 0.05
	// chaseCameraMinAltM keeps the camera out of the ground.
	chaseCameraMinAltM = 1.0
	// chaseTravelFloorMps is the level speed under which the vessel has no
	// direction of travel to look along.
	chaseTravelFloorMps = 5.0
	// chaseAirlessTopM is where an airless body's ground stops being what travel
	// is measured against; a body with air uses its atmosphere's top.
	chaseAirlessTopM = 100e3

	chaseHintStripText = "[F4] back · [{ }] swing · [> <] higher, lower · [+ -] distance · [F1] help"
)

// chaseCamera is the perspective camera. Positions are from the primary's
// middle; world adds where the primary is.
type chaseCamera struct {
	world           orbital.Vec3 // the primary
	focus, at       orbital.Vec3 // what it looks at, and where it stands
	look, right, up orbital.Vec3
	focal, dist     float64 // dots; metres to focus
	midX, midY      float64
	radius          float64 // of the primary
}

// ray is the direction through canvas point (x, y), in dots. Not a unit vector.
func (k *chaseCamera) ray(x, y float64) orbital.Vec3 {
	return k.look.Scale(k.focal).Add(k.right.Scale(x - k.midX)).Add(k.up.Scale(k.midY - y))
}

// ground is where a ray meets the ground, as a unit vector from the primary's
// middle. ok is false for the sky.
func (k *chaseCamera) ground(d orbital.Vec3) (n orbital.Vec3, ok bool) {
	n, _, ok = k.groundDot(d)
	return n, ok
}

// groundDot is ground with how many metres of ground the dot along d covers,
// more where the ray grazes it.
func (k *chaseCamera) groundDot(d orbital.Vec3) (n orbital.Vec3, mPerDot float64, ok bool) {
	a, b, c := d.Dot(d), k.at.Dot(d), k.at.Dot(k.at)-k.radius*k.radius
	disc := b*b - a*c
	if b >= 0 || disc < 0 {
		return n, 0, false
	}
	// c/(...) rather than -b-sqrt: close to the ground that loses every digit.
	t := c / (math.Sqrt(disc) - b) // in lengths of d, which is about a dot across
	n = k.at.Add(d.Scale(t)).Scale(1 / k.radius)
	return n, t / math.Max(0.1, -n.Dot(d)/math.Sqrt(a)), true
}

// depth is how far in front of the camera p is, in metres.
func (k *chaseCamera) depth(p orbital.Vec3) float64 { return p.Sub(k.at).Dot(k.look) }

// seen reports whether p is in front of the camera with no ground in the way.
func (k *chaseCamera) seen(p orbital.Vec3) bool {
	return k.depth(p) > 0 && !physics.RaySphereIntersect(k.at, p, orbital.Vec3{}, k.radius)
}

// flat is the world point on the plane through the focus that p is seen at, so
// the canvas's own line drawing, at the focus's scale, puts it where the camera
// sees it.
func (k *chaseCamera) flat(p orbital.Vec3) orbital.Vec3 {
	q, f := p.Sub(k.at), k.dist/k.depth(p)
	return k.world.Add(k.focus).Add(k.right.Scale(q.Dot(k.right) * f)).Add(k.up.Scale(q.Dot(k.up) * f))
}

// chaseHeading is the level direction the chase view looks along: the vessel's
// travel, over the ground when low and round the orbit when high. A vessel with
// no level speed keeps the way it last went, so a hover or a touchdown does not
// spin the scene; on the pad, or with nothing to keep, it is the vessel's heading.
func (v *OrbitView) chaseHeading(c *spacecraft.Spacecraft) orbital.Vec3 {
	up := c.State.R.Unit()
	east := chaseSurfaceEastAxis(c.Primary, c.State.R)
	north := up.Cross(east)
	if v.chaseCraft != c || c.OnPad {
		v.chaseCraft, v.chaseTravelled = c, false
	}
	top := chaseAirlessTopM
	if a := c.Primary.Atmosphere; a != nil && a.CutoffAltitude > 0 {
		top = a.CutoffAltitude
	}
	level := func(v orbital.Vec3) (e, n float64) { return v.Dot(east), v.Dot(north) }
	spin := physics.AtmosphereOmega(c.Primary).Cross(c.State.R)
	overGround := math.Max(0, math.Min(1, 1-c.Altitude()/top))
	speed := math.Hypot(level(c.State.V))
	if overGround > 0 { // a rocket going straight up is not travelling east with the ground
		speed = math.Hypot(level(c.State.V.Sub(spin)))
	}
	if !c.Landed && speed > chaseTravelFloorMps {
		v.chaseBearing, v.chaseTravelled = math.Atan2(level(c.State.V.Sub(spin.Scale(overGround)))), true
	} else if !v.chaseTravelled {
		v.chaseBearing = spacecraft.HeadingTrimDueEastRad + c.HeadingTrim
	}
	return east.Scale(math.Sin(v.chaseBearing)).Add(north.Scale(math.Cos(v.chaseBearing)))
}

// chaseLens is the focal length in canvas widths at a zoom: chaseFocal at 1 and
// wider views, narrowing by the square root of the zoom up to chaseLensMax.
func chaseLens(userZoom float64) float64 {
	return chaseFocal * math.Max(1, math.Min(chaseLensMax, math.Sqrt(userZoom)))
}

// chaseCameraFor places the camera for the canvas's current size and zoom.
func (v *OrbitView) chaseCameraFor(w *sim.World, c *spacecraft.Spacecraft) chaseCamera {
	width, height := float64(v.canvas.Cols()*2), float64(v.canvas.Rows()*4)
	k := chaseCamera{world: w.BodyPosition(c.Primary), focus: c.State.R, focal: chaseLens(v.userZoom) * width,
		midX: math.Floor(width / 2), midY: math.Floor(height / 2), radius: c.Primary.RadiusMeters()}
	k.dist = k.focal / (v.baseScale * v.userZoom)
	up, fwd := c.State.R.Unit(), v.chaseHeading(c)
	if ax, side, _, ok := hullAxes(c); ok {
		h := buildTurnedHull(c)
		m := h.middle()
		k.focus = k.focus.Add(ax.Scale(m.X)).Add(side.Scale(m.Y))
	}
	fwd = orbital.Rotate(fwd, up, w.ChaseYaw*math.Pi/180)
	lift := math.Max(w.ChaseLiftDeg()*math.Pi/180,
		math.Asin(math.Max(-1, math.Min(1, (chaseCameraMinAltM-(k.focus.Norm()-k.radius))/k.dist))))
	k.look = fwd.Scale(math.Cos(lift)).Sub(up.Scale(math.Sin(lift)))
	k.right = fwd.Cross(up)
	k.up = k.right.Cross(k.look)
	k.at = k.focus.Sub(k.look.Scale(k.dist))
	return k
}

// isScene reports whether m is one of this screen's scenes rather than a map.
func isScene(m sim.ViewMode) bool { return m == sim.ViewProximity || m == sim.ViewChase }

// renderChase composes the chase view's frame, in Render's shape.
func (v *OrbitView) renderChase(w *sim.World, totalCols, totalRows int) string {
	c, here := w.ActiveCraft(), w.CraftVisibleHere()
	slot := sim.ZoomSlot{SystemIdx: w.SystemIdx, Chase: true}
	if here {
		slot.Target = sim.Target{Kind: sim.TargetCraft, CraftID: c.ID}
	}
	arrivingFrom := v.lastViewMode
	// A Framing Event (ADR 0021 A): entering the view, another vessel, another system.
	contextChanged := arrivingFrom != sim.ViewChase || v.zoomSlot != slot || v.lastCraftHere != here
	if contextChanged || !v.fitted {
		if contextChanged && !isScene(arrivingFrom) {
			v.mapPanOffset, v.mapPanSaved = v.panOffset, true
		}
		v.lastSystemIdx, v.lastViewMode, v.lastFocus, v.lastCraftHere = w.SystemIdx, sim.ViewChase, w.Focus, here
		v.zoomSlot, v.fitted = slot, true
		length := chaseFitFloorM
		if here {
			h := buildTurnedHull(c)
			length = math.Max(length, h.lengthM())
		}
		v.baseScale = chaseFocal * float64(v.canvas.Cols()*2) / (chaseFitLengths * length)
		if contextChanged {
			v.userZoom = v.zoomMemoryFor(slot)
			v.panOffset = orbital.Vec3{}
			v.InspectClear()
		}
		v.burnFrozenCenter = nil
	}

	v.canvas.Clear()
	v.resetInspectables()
	label := "view: Chase"
	if v.declutter {
		label += " · declutter"
	}
	strip := chaseHintStripText
	if here {
		v.drawChaseScene(w, c)
	} else {
		label += ": no vessel here"
	}
	v.canvas.SetCellLabelColored(0, v.canvas.Rows()-1, label, v.theme.Primary.GetForeground())
	v.paintHintStrip(utf8.RuneCountInString(label), strip)
	if here {
		fbRow := -1
		if v.declutter {
			fbRow = v.canvas.Rows() - 2
		}
		v.paintScaleBar(utf8.RuneCountInString(label)+hintStripGap+utf8.RuneCountInString(strip), fbRow, -1)
	}

	canvasStr := v.canvas.String()
	cols, rows := v.canvas.Cols(), v.canvas.Rows()
	v.navballControls = v.navballControls[:0]
	if !v.declutter {
		canvasStr = v.composeNavballOverlay(w, canvasStr, cols, rows, true)
	}
	canvasStr = v.composeChips(canvasStr, cols, rows, v.navballReservedRows(w, cols, rows), 1, 2, v.assembleChips(w))
	craftChip := ""
	if n := len(w.Crafts); n > 1 {
		craftChip = fmt.Sprintf(" · VESSEL %d/%d", w.ActiveCraftIdx+1, n)
	}
	return v.renderTitleBar(w.System().Name+craftChip, w, totalCols) + "\n" + frameExact(canvasStr, cols, v.theme.Primary.GetForeground())
}

func (v *OrbitView) drawChaseScene(w *sim.World, c *spacecraft.Spacecraft) {
	k := v.chaseCameraFor(w, c)
	v.canvas.SetBasis(widgets.Basis{X: k.right, Y: k.up})
	v.canvas.Center(k.world.Add(k.focus))
	v.canvas.SetScale(k.focal / k.dist)

	v.drawChaseBackdrop(w, c.Primary, &k)
	v.drawChaseOrbit(c, &k)
	v.drawChaseVessels(w, c, &k)
	drawRCSPuffs(v.canvas, w, c, k.world)
}

// drawChaseBackdrop shades the ground and the air dot by dot. In dots the air
// tints whole cells instead, as the launch view's does: a sky of dots would be
// what you look at.
func (v *OrbitView) drawChaseBackdrop(w *sim.World, b bodies.CelestialBody, k *chaseCamera) {
	sys := w.System()
	shade := render.SurfaceShader(b, w.Clock.RotationTime, v.bodyLight(w, &sys, b, k.world))
	sky := chaseSky(b, k)
	dots := v.canvas.Look() == widgets.LookDots
	// A solid cell shows two colours, one per half: the ground is shaded once
	// per 2x2 dots, at their middle, when that is ground too (decision 10).
	// The fill also samples block corners up to 16 dots past the edge.
	bw := v.canvas.Cols() + 9
	quad := make([]render.Color, bw*(v.canvas.Rows()*2+9))
	v.canvas.FillShadedTagged(widgets.CellTag{Backdrop: true}, func(px, py int) render.Color {
		d := k.ray(float64(px), float64(py))
		if _, _, ok := k.groundDot(d); ok {
			q := &quad[(py>>1)*bw+px>>1]
			if *q == "" {
				if n, m, ok := k.groundDot(k.ray(float64(px&^1)+0.5, float64(py&^1)+0.5)); ok && !dots {
					*q = shade(render.Vec3{X: n.X, Y: n.Y, Z: n.Z}, m)
				}
			}
			if *q != "" {
				return *q
			}
			n, m, _ := k.groundDot(d)
			return shade(render.Vec3{X: n.X, Y: n.Y, Z: n.Z}, m)
		}
		if sky == nil || dots {
			return ""
		}
		// A cell shows two colours, so the air has one for each half of it.
		return sky(k.ray(float64(px&^1)+0.5, float64(py&^1)+0.5))
	})
	if sky == nil || !dots {
		return
	}
	for row := 0; row < v.canvas.Rows(); row++ {
		for col := 0; col < v.canvas.Cols(); col++ {
			d := k.ray(float64(2*col)+0.5, float64(4*row)+1.5)
			if _, below := k.ground(d); below {
				continue
			}
			if tone := sky(d); tone != "" {
				v.canvas.SetCellBackground(col, row, tone)
			}
		}
	}
}

// chaseSky is the air's colour along a ray that misses the ground: the launch
// view's tones from inside the air, a band along the horizon from above it, dark
// where the Sun is down. "" where there is none to see; nil for an airless body.
func chaseSky(b bodies.CelestialBody, k *chaseCamera) func(d orbital.Vec3) render.Color {
	if b.Atmosphere == nil || b.Atmosphere.CutoffAltitude <= 0 {
		return nil
	}
	r, g, bl, ok := parseHexColor(hazeHex(b))
	if !ok {
		return nil
	}
	var tones [skyRampSteps]render.Color
	for i := 1; i < len(tones); i++ {
		tones[i] = skyTone(r, g, bl, 0, float64(i)/(skyRampSteps-1))
	}
	sun := k.world.Add(k.focus).Scale(-1).Unit()
	return func(d orbital.Vec3) render.Color {
		// The air is thickest where the ray comes closest to the ground: at the
		// camera when it climbs, ahead of it when it dips first.
		d = d.Unit()
		rise, p := k.at.Dot(d), k.at
		if rise < 0 {
			p = p.Sub(d.Scale(rise))
		}
		far := p.Norm()
		tone := math.Min(1, 1-(far-k.radius)/b.Atmosphere.CutoffAltitude)
		if tone <= 0 {
			return ""
		}
		tone *= tone // air thins faster than it runs out
		if rise > 0 {
			tone *= 1 - skyTopDarkenFrac*rise/far
		}
		return tones[int(math.Round(tone*render.Daylight(p.Dot(sun)/far)*(skyRampSteps-1)))]
	}
}

// drawChaseOrbit draws the vessel's own path both ways from it, where it is
// beyond the vessel, until the ground hides it.
// chaseNearM is how close to the camera, as a fraction of its distance to the
// vessel, the vessel's path is still drawn: behind the vessel it runs on toward
// the camera and off the bottom of the picture.
const chaseNearM = 0.2

func (v *OrbitView) drawChaseOrbit(c *spacecraft.Spacecraft, k *chaseCamera) {
	r0, h := sim.OrbitState(c).R.Norm(), sim.OrbitState(c).R.Cross(sim.OrbitState(c).V)
	if !craftHasOrbit(c) || h.Norm() == 0 {
		return
	}
	// The conic straight from the state, 1/r = a + b cos t - d sin t, so it
	// runs through the vessel exactly.
	a := c.Primary.GravitationalParameter() / h.Dot(h)
	b, d := 1/r0-a, sim.OrbitState(c).V.Dot(sim.OrbitState(c).R.Unit())/h.Norm()
	out := sim.OrbitState(c).R.Unit()
	along := h.Unit().Cross(out)
	tag := widgets.CellTag{Color: render.ColorCurrentOrbit, OwnLine: true}
	for _, way := range []float64{1, -1} {
		run := []orbital.Vec3{k.world.Add(c.State.R)}
		flush := func() {
			v.canvas.PlotPolylineClassTagged(run, tag, widgets.ClassReal)
			run = run[:0]
		}
		// Steps grow with the distance from the vessel: short beside it, where
		// the camera is close, up to a degree far round the orbit.
		for t := 0.1 * k.dist / r0; t < math.Pi; t += math.Max(0.1*k.dist/r0, math.Min(0.05*t, math.Pi/180)) {
			inv := a + b*math.Cos(t) - way*d*math.Sin(t)
			if inv <= 0 {
				break // never comes back
			}
			p := out.Scale(math.Cos(t) / inv).Add(along.Scale(way * math.Sin(t) / inv))
			if k.depth(p) < chaseNearM*k.dist || !k.seen(p) {
				flush()
				continue
			}
			run = append(run, k.flat(p))
		}
		flush()
	}
}

// drawChaseVessels draws every vessel round this primary, the farthest first,
// each at the size its own distance gives it.
func (v *OrbitView) drawChaseVessels(w *sim.World, c *spacecraft.Spacecraft, k *chaseCamera) {
	type seenVessel struct {
		depth float64
		draw  func()
	}
	var all []seenVessel
	add := func(rel orbital.Vec3, hull func(pos orbital.Vec3) bool, glyph string, color render.Color, name string) {
		if rel != c.State.R && !k.seen(rel) {
			return
		}
		depth := k.depth(rel)
		all = append(all, seenVessel{depth, func() {
			v.canvas.SetScale(k.focal / depth)
			pos := k.world.Add(rel)
			if hull(pos) {
				return
			}
			v.canvas.FillColoredDiskTagged(pos, 1, widgets.CellTag{Color: color})
			if g := []rune(glyph); len(g) > 0 {
				v.canvas.SetCellOverlayColored(pos, g[0], lipgloss.Color(string(color)))
			}
			if col, row, ok := v.canvasCell(pos); ok && name != "" {
				v.canvas.SetCellLabelColored(col+2, row, name, lipgloss.Color(string(color)))
			}
		}})
	}
	target := -1
	if _, i, ok := w.ResolveTargetCraft(); ok {
		target = i
	}
	for i, o := range w.Crafts {
		if o == nil || o.SystemIdx != c.SystemIdx || o.Primary.ID != c.Primary.ID {
			continue
		}
		color := render.Color(render.ColorDim)
		if o == c {
			color = v.blinkVesselColor()
		} else if i == target {
			color = render.ColorTarget
		}
		add(o.State.R, func(pos orbital.Vec3) bool { return v.drawTurnedHull(w, o, pos, InspectRef{}) }, o.Glyph, color, "")
	}
	tgtGhost, _, ghostTargeted := w.ResolveTargetGhost()
	for _, g := range w.Ghosts {
		if g.PrimaryID != c.Primary.ID {
			continue
		}
		color := render.Color(render.ColorDim)
		if ghostTargeted && g.Owner == tgtGhost.Owner && g.CraftID == tgtGhost.CraftID {
			color = render.ColorTarget
		}
		add(g.RelPos, func(pos orbital.Vec3) bool {
			shown := false
			return v.drawProximityGhostHull(&shown, g, pos)
		}, g.Glyph, color, g.Handle)
	}
	slices.SortStableFunc(all, func(a, b seenVessel) int {
		switch {
		case a.depth > b.depth:
			return -1
		case a.depth < b.depth:
			return 1
		}
		return 0
	})
	// Seen from behind, a vessel flying at the Sun would be all shadow.
	v.hulls.fill = k.look.Scale(-1)
	for _, s := range all {
		s.draw()
	}
	v.hulls.fill = orbital.Vec3{}
	v.canvas.SetScale(k.focal / k.dist)
}
