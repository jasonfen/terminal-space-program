package screens

import (
	"math"
	"slices"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// The turned hull (ADR 0080 decisions 1 and 2): a vessel as a solid shape at
// true size, seen from the camera's angle.

// hullMinDots is how long a hull must be on screen before it replaces the arrow.
const hullMinDots = 6

// boosterGapM is the space between a core and its side boosters: three 3.66 m
// Falcon Heavy cores span a published 12.2 m.
const boosterGapM = 0.6

// jointMinGapDots is how many dots the gap between docked hulls must cover
// before its green joint wins every cell it touches. Under that it would cost
// more hull than the gap it marks.
const jointMinGapDots = 1.4

// hullRound is a cylinder or cone. Positions are in the vessel's own frame, in
// metres from the vessel position: X along the nose, Y toward side-a, Z across.
type hullRound struct {
	base, axis   orbital.Vec3 // middle of the r0 end; unit direction to the r1 end
	lenM, r0, r1 float64
	color        render.Color
	mouth        render.Color // the r0 end's own colour (a nozzle seen from behind); "" = color
	glow         bool         // a flame or a dock joint: no shading
	thin         bool         // never narrower than a dot (a leg)
}

// hullPlate is a flat panel: its middle and two half-spans.
type hullPlate struct {
	mid, u, v orbital.Vec3
	color     render.Color
	facesSun  bool // a solar wing: it turns about its boom to the Sun, and is drawn fully lit
	panels    int  // how many panels a solar wing unfolds into, from hull to tip
}

type turnedHull struct {
	rounds []hullRound
	plates []hullPlate
	// The hull's extent in the nose and side-a plane, without legs, wings and
	// nozzles.
	lo, hi orbital.Vec3
}

func (h *turnedHull) lengthM() float64     { return math.Max(h.hi.X-h.lo.X, h.hi.Y-h.lo.Y) }
func (h *turnedHull) middle() orbital.Vec3 { return h.lo.Add(h.hi).Scale(0.5) }

// hullBlock is one stack of stages in the vessel's frame.
type hullBlock struct {
	tail, ax, side orbital.Vec3
}

// at is the point z metres up the block, r metres out at azimuth az.
func (b hullBlock) at(z, r, az float64) orbital.Vec3 {
	return b.tail.Add(b.ax.Scale(z)).Add(b.out(az).Scale(r))
}

func (b hullBlock) out(az float64) orbital.Vec3 {
	s, c := math.Sincos(az)
	return b.side.Scale(c).Add(b.ax.Cross(b.side).Scale(s))
}

// buildTurnedHull lays the vessel's parts out where the sim has them: the same
// rows the docking port is measured on, and DockLayout for a docked vessel.
func buildTurnedHull(c *spacecraft.Spacecraft) turnedHull { return buildBurningHull(c, 1) }

// buildBurningHull is buildTurnedHull with the flames at a share of their length.
func buildBurningHull(c *spacecraft.Spacecraft, flame float64) (h turnedHull) {
	inf := math.Inf(1)
	h.lo, h.hi = orbital.Vec3{X: inf, Y: inf}, orbital.Vec3{X: -inf, Y: -inf}
	throttle := stageFlames(c)
	for i := range throttle {
		throttle[i] *= flame
	}
	if c.ChuteState == spacecraft.ChuteDeployed {
		h.addCanopy(c.Stages)
	}
	defer h.shift(sim.HullBase(c)) // laid out from the engine end, drawn from the vessel position
	lay, docked := sim.DockLayout(c)
	if !docked {
		h.addStack(c, c.Stages, 0, hullBlock{orbital.Vec3{X: -sim.DockPortTipInsetM()}, orbital.Vec3{X: 1}, orbital.Vec3{Y: 1}}, false, throttle)
		return h
	}
	first := 0
	for k, p := range lay {
		d := c.DockedComponents[k]
		stages := d.Stages
		// A payload still on the carrier it was launched with, not a visitor.
		carried := k > 0 && d.Mate == nil && d.LoadoutID == c.DockedComponents[0].LoadoutID
		h.addStack(c, stages, first, hullBlock{
			orbital.Vec3{X: p.Bottom.U, Y: p.Bottom.L}, orbital.Vec3{X: p.Axis.U, Y: p.Axis.L}, orbital.Vec3{X: -p.Axis.L, Y: p.Axis.U}}, carried, throttle)
		first += len(stages)
	}
	for _, s := range sim.DockSeamPlaces(c, lay) {
		ax := orbital.Vec3{X: s.FaceU, Y: s.FaceL}
		r := s.WidthM / 2 // right across the hull: the joint has to show
		h.rounds = append(h.rounds, hullRound{base: orbital.Vec3{X: s.PointU, Y: s.PointL}.Sub(ax.Scale(sim.DockSeamGapM / 2)), axis: ax, lenM: sim.DockSeamGapM, r0: r, r1: r, color: dockSeamColor(), glow: true})
	}
	return h
}

// shift moves every part u along the nose and l toward side-a.
func (h *turnedHull) shift(u, l float64) {
	d := orbital.Vec3{X: u, Y: l}
	for i := range h.rounds {
		h.rounds[i].base = h.rounds[i].base.Add(d)
	}
	for i := range h.plates {
		h.plates[i].mid = h.plates[i].mid.Add(d)
	}
	h.lo, h.hi = h.lo.Add(d), h.hi.Add(d)
}

// stageFlames is the throttle of every burning stage, by its index in c.Stages.
func stageFlames(c *spacecraft.Spacecraft) map[int]float64 {
	if c.ActiveBurn == nil && (c.ManualBurn == nil || c.EngineMode == spacecraft.EngineRCS) {
		return nil
	}
	c = c.AsFlown()
	out := map[int]float64{}
	for _, i := range spacecraft.LitStages(c.Stages) {
		if c.Stages[i].FuelMass <= 0 {
			continue
		}
		out[i] = c.EffectiveThrottle()
		if i == 0 && boosterPairAt(c.Stages, 0) {
			out[i] = boosterFlameThrottle(c)
		}
	}
	return out
}

func (h *turnedHull) addStack(c *spacecraft.Spacecraft, stages []spacecraft.Stage, first int, b hullBlock, carried bool, throttle map[int]float64) {
	rects := launchStackLayout(stages)
	top := 0.0 // where the last body ended, and its radius there
	topR := 0.0
	for n, r := range rects {
		z := r.tailRows() * vesselSubPixelM
		l := float64(r.rows) * vesselSubPixelM
		s := stages[r.stage]
		rad := stageHullWidthM(s) / 2
		switch r.kind {
		case rectTaper, rectSeparator:
			// The gap up to the next body is one cone, in the rects' colours.
			next := n + 1
			for next < len(rects) && rects[next].kind != rectBody {
				next++
			}
			if next == len(rects) {
				continue
			}
			up := rects[next]
			footZ, footR := hullFoot(stages[up.stage])
			end := up.tailRows() * vesselSubPixelM
			// The last piece runs on to where the upper part's skin starts.
			stop := z + l
			if n+1 == next {
				stop = end + footZ*float64(up.rows)*vesselSubPixelM
			}
			end += footZ * float64(up.rows) * vesselSubPixelM
			at := func(z float64) float64 { return topR + (footR-topR)*(z-top)/(end-top) }
			h.rounds = append(h.rounds, hullRound{base: b.at(z, 0, 0), axis: b.ax, lenM: stop - z, r0: at(z), r1: at(stop), color: r.color})
		case rectSide:
			if s.DiameterM <= 0 {
				rad = float64(boosterColumnWidthPx(s)) * vesselSubPixelM / 2
			}
			off := stageHullWidthM(stages[r.stage+1])/2 + rad + boosterGapM
			az := 0.0
			if r.xOffset < 0 {
				az = math.Pi
			}
			h.addPart(c, s, hullBlock{b.at(z, off, az), b.ax, b.side}, l, rad, r.color, !carried, throttle[first+r.stage])
		case rectBody:
			h.addPart(c, s, hullBlock{b.at(z, 0, 0), b.ax, b.side}, l, rad, r.color, r.rowBase == 0 && !carried, throttle[first+r.stage])
			top, topR = z+l, hullTop(s)
		}
	}
}

// hullTop is a part's radius where the next part sits on it.
func hullTop(s spacecraft.Stage) float64 {
	k := 1.0
	if o := spacecraft.PartShapes[s.Shape].Outline; len(o) > 0 {
		k = o[len(o)-1][1]
	}
	return k * stageHullWidthM(s) / 2
}

// hullFoot is where the fairing from the part below meets this part's skin, as
// a fraction of its length, and the skin's radius there: past a nozzle or a
// rounded heat shield, at the widest point of its lower half.
func hullFoot(s spacecraft.Stage) (z, r float64) {
	r = 1
	if o := spacecraft.PartShapes[s.Shape].Outline; len(o) > 0 {
		z, r = o[0][0], o[0][1]
		for _, p := range o {
			if p[0] <= 0.5 && p[1] > r {
				z, r = p[0], p[1]
			}
		}
	}
	return z, r * stageHullWidthM(s) / 2
}

// addPart draws one part: its outline (a plain cylinder when it has none), its
// pieces, and its flame. bottom is false for a part that rides on another, whose
// wings and legs are still folded.
func (h *turnedHull) addPart(c *spacecraft.Spacecraft, s spacecraft.Stage, b hullBlock, lenM, rad float64, color render.Color, bottom bool, throttle float64) {
	for _, z := range []float64{0, lenM} {
		for _, x := range []float64{-rad, rad} {
			p := b.at(z, x, 0)
			h.lo.X, h.lo.Y = math.Min(h.lo.X, p.X), math.Min(h.lo.Y, p.Y)
			h.hi.X, h.hi.Y = math.Max(h.hi.X, p.X), math.Max(h.hi.Y, p.Y)
		}
	}
	sh := spacecraft.PartShapes[s.Shape]
	outline := sh.Outline
	if len(outline) == 0 {
		outline = [][2]float64{{0, 1}, {1, 1}}
	}
	cuts := make([]float64, 0, 2*len(sh.Bands))
	for _, bd := range sh.Bands {
		cuts = append(cuts, bd.From, bd.To)
	}
	slices.Sort(cuts)
	for i := 1; i < len(outline); i++ {
		lo, hi := outline[i-1], outline[i]
		if hi[0] <= lo[0] {
			continue // a flat step: the ends of the cones either side close it
		}
		at := func(z float64) float64 { return (lo[1] + (hi[1]-lo[1])*(z-lo[0])/(hi[0]-lo[0])) * rad }
		for z0 := lo[0]; z0 < hi[0]; {
			z1 := hi[0]
			for _, cut := range cuts {
				if cut > z0 && cut < z1 {
					z1 = cut
				}
			}
			col := color
			for _, bd := range sh.Bands {
				if mid := (z0 + z1) / 2; mid > bd.From && mid < bd.To {
					col = render.Color(bd.Color)
				}
			}
			h.rounds = append(h.rounds, hullRound{base: b.at(z0*lenM, 0, 0), axis: b.ax, lenM: (z1 - z0) * lenM, r0: at(z0), r1: at(z1), color: col})
			z0 = z1
		}
	}

	flameZ, flameR := 0.0, rad*0.5 // where the flame starts when the part has no nozzle
	engines := false
	for _, p := range sh.Pieces {
		if p.Deploy && !bottom || p.Landed && !(c.Landed && len(c.Stages) == 1) {
			continue
		}
		z := p.Z0 * lenM
		l := (p.Z1 - p.Z0) * lenM
		col := render.Color(p.Color)
		for k := range max(1, p.Count) {
			az := (p.AzDeg + 360*float64(k)/float64(max(1, p.Count))) * math.Pi / 180
			switch p.Kind {
			case spacecraft.PiecePlate:
				v := b.ax
				if p.Across {
					v = b.ax.Cross(b.out(az))
				}
				h.plates = append(h.plates, hullPlate{mid: b.at(z, (p.InM+p.OutM)/2, az), u: b.out(az).Scale((p.OutM - p.InM) / 2), v: v.Scale(p.ChordM / 2), color: col, facesSun: p.Deploy, panels: p.Panels})
			case spacecraft.PieceRound:
				r := hullRound{base: b.at(z, p.OutM, az), axis: b.ax, lenM: l, r0: p.R0M, r1: p.R1M, color: col}
				if p.Engine {
					r.mouth = shadeHex(col, 0.6)
					if !engines {
						flameZ, flameR, engines = z, 0, true
					}
					flameZ = math.Min(flameZ, z)
					flameR = math.Max(flameR, p.OutM+p.R0M)
				}
				h.rounds = append(h.rounds, r)
			case spacecraft.PieceStrut:
				from, to := b.at(z, p.InM, az), b.at(p.Z1*lenM, p.OutM, az)
				d := to.Sub(from)
				h.rounds = append(h.rounds, hullRound{base: from, axis: d.Unit(), lenM: d.Norm(), r0: p.R0M, r1: p.R1M, color: col, thin: true})
			}
		}
	}
	if throttle > 0 {
		// A steady cone, so a still vessel draws the same frame: a hot core,
		// then the fuel's colour.
		back := b.ax.Scale(-1)
		l := 8 * flameR * throttle
		h.rounds = append(h.rounds,
			hullRound{base: b.at(flameZ, 0, 0), axis: back, lenM: l * 0.35, r0: flameR * 0.9, r1: flameR * 0.75, color: flameCoreColor, glow: true},
			hullRound{base: b.at(flameZ-l*0.35, 0, 0), axis: back, lenM: l * 0.65, r0: flameR, r1: 0, color: flameColorForFuelType(s.FuelType), glow: true})
	}
}

// addCanopy puts an open parachute over the top of the stack, in the launch
// view's canopy sizes.
func (h *turnedHull) addCanopy(stages []spacecraft.Stage) {
	if len(stages) == 0 {
		return
	}
	topR := stageHullWidthM(stages[len(stages)-1]) / 2
	top := float64(composedStackRows(stages))*vesselSubPixelM - sim.DockPortTipInsetM()
	skirt := top + canopyGapRows*vesselSubPixelM
	r := math.Max(canopyMinWidth, math.Min(canopyMaxWidth, 4*topR/vesselSubPixelM+3)) * vesselSubPixelM / 2
	for i, k := range [canopyRows][2]float64{{1, 0.9}, {0.9, 0.65}, {0.65, 0.2}} {
		h.rounds = append(h.rounds, hullRound{base: orbital.Vec3{X: skirt + float64(i)*vesselSubPixelM}, axis: orbital.Vec3{X: 1}, lenM: vesselSubPixelM, r0: k[0] * r, r1: k[1] * r, color: canopyColor})
	}
	for _, side := range []orbital.Vec3{{Y: 1}, {Y: -1}, {Z: 1}, {Z: -1}} {
		from := orbital.Vec3{X: top}.Add(side.Scale(topR / 2))
		d := orbital.Vec3{X: skirt}.Add(side.Scale(r)).Sub(from)
		h.rounds = append(h.rounds, hullRound{base: from, axis: d.Unit(), lenM: d.Norm(), color: canopyColor, thin: true})
	}
}

// hullAxes is the vessel's frame in world directions: the nose, side-a (the
// direction the sim's side ports use), and across. ok is false when the vessel
// has no direction at all.
func hullAxes(c *spacecraft.Spacecraft) (ax, side, across orbital.Vec3, ok bool) {
	ax = c.CurrentAttitudeDir
	if ax.Norm() == 0 {
		ax = c.State.V
	}
	if ax.Norm() == 0 {
		return ax, side, across, false
	}
	ax = ax.Unit()
	side = sim.SideDir(ax, c.State.R, c.State.V)
	return ax, side, ax.Cross(side), true
}

// turnedHullAt is the vessel's hull when it is at least hullMinDots long at
// scale (dots per metre), its flames at the given share of their length; ok is
// false while it is still an arrow.
func turnedHullAt(c *spacecraft.Spacecraft, scale, flame float64) (h turnedHull, ok bool) {
	// The stacked length is never shorter than the laid-out one: the cheap test first.
	if c == nil || float64(composedStackRows(c.Stages))*vesselSubPixelM*scale < hullMinDots {
		return h, false
	}
	h = buildBurningHull(c, flame)
	return h, h.lengthM()*scale >= hullMinDots
}

// drawTurnedHull draws c at pos on the map as a hull. False when it is too
// small there, or has no direction to point: the arrow stays.
func (v *OrbitView) drawTurnedHull(w *sim.World, c *spacecraft.Spacecraft, pos orbital.Vec3, ref InspectRef) bool {
	h, ok := turnedHullAt(c, v.canvas.Scale(), 1)
	// The star sits at the origin, so the way to it is simply -pos.
	return ok && v.hulls.vessel(v.canvas, &h, c, pos, pos.Scale(-1),
		widgets.CellTag{IsVessel: c == w.ActiveCraft(), Owner: ref.OwnerKey(), Area: true})
}

// Sampling each dot slightly off its middle keeps a joint that falls exactly on
// a row of dots from flipping between frames (the mock did).
const (
	hullSampleX = 0.013
	hullSampleY = 0.017
)

// dotsHullInk is a hull colour as the dots look draws it. A dot is a fraction
// of its cell, so dark paint and the shadow side vanished against the sky and
// the ground: a colour under brightness 160 is lifted toward white, the darker
// the more, never past one that was brighter (brightness b reads 112 + 0.3b).
func dotsHullInk(c render.Color) render.Color {
	r, g, b, ok := parseHexColor(string(c))
	if !ok {
		return c
	}
	l := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
	if l >= 160 {
		return c
	}
	return blendHex(string(c), 255, 255, 255, (112+0.3*l-l)/(255-l))
}

// hullDotsBackShade is how far toward black the dots look draws the
// background of a hull's cells.
const hullDotsBackShade = 0.2

// hullShades is how many brightness steps a hull's shading has.
const hullShades = 6

// hullPainter draws turned hulls on a canvas, and keeps its buffers between
// frames.
type hullPainter struct {
	depth  []float64
	color  []render.Color
	rounds []screenRound
	plates []screenPlate
	drawn  dotBox // where the last hull drawn can be: see covers
	// fill is a side the light must reach at least a little (sunToward), zero
	// for the plain Sun. Shading only: solar wings still turn to the Sun.
	fill orbital.Vec3
	// open is a frame to see through (the launch tower): drawn as it is in the
	// dots look too.
	open bool
	// flames are this draw's glowing colours: light, drawn as they are.
	flames []render.Color
}

// seamInCell reports whether dot (x, y) shares its cell with a dock joint,
// which keeps the cell from a solar wing's rib.
func (hp *hullPainter) seamInCell(w, x, y int) bool {
	b := hp.drawn
	for cy := max(b.y0, y&^3); cy < min(b.y1, y&^3+4); cy++ {
		for cx := max(b.x0, x&^1); cx < min(b.x1, x&^1+2); cx++ {
			if i := cy*w + cx; hp.color[i] == dockSeamColor() && !math.IsInf(hp.depth[i], -1) {
				return true
			}
		}
	}
	return false
}

// covers reports whether the last hull drawn has a dot in canvas row row,
// columns col0 to col1.
func (hp *hullPainter) covers(cv *widgets.Canvas, row, col0, col1 int) bool {
	b := hp.drawn
	for y := max(b.y0, row*4); y < min(b.y1, row*4+4); y++ {
		for x := max(b.x0, col0*2); x < min(b.x1, col1*2+2); x++ {
			if !math.IsInf(hp.depth[y*cv.Cols()*2+x], -1) {
				return true
			}
		}
	}
	return false
}

// vessel draws c's hull h at pos, lit from the direction sun. False when the
// vessel has no direction to point.
func (hp *hullPainter) vessel(cv *widgets.Canvas, h *turnedHull, c *spacecraft.Spacecraft, pos, sun orbital.Vec3, tag widgets.CellTag) bool {
	ax, side, across, ok := hullAxes(c)
	if !ok {
		return false
	}
	hp.draw(cv, h, pos, ax, side, across, sun.Unit(), tag)
	return true
}

// dotBox is the dots a piece can touch: x0 <= px < x1, y0 <= py < y1.
type dotBox struct{ x0, x1, y0, y1 int }

// screenRound and screenPlate are a piece in dots: X right, Y up from the top
// row, Z toward the eye.
type screenRound struct {
	dotBox
	base, axis  orbital.Vec3
	l, r0, r1   float64
	body, mouth [hullShades + 1]render.Color
	glow        bool
}

type screenPlate struct {
	dotBox
	mid, n orbital.Vec3
	u, v   orbital.Vec3 // half-spans over their length squared: |p.u| <= 1 is inside
	color  render.Color
	// A solar wing's ribs: how many gaps there are between the ones drawn, and
	// how many dots apart they are. 0 when there are none to draw.
	gaps, gap float64
}

// rib reports whether the wing has a rib at d, a point on it: a line one dot
// wide across each joint between its panels, and across both ends.
func (s *screenPlate) rib(d orbital.Vec3) bool {
	if s.gaps == 0 {
		return false
	}
	t := (d.Dot(s.u) + 1) / 2 * s.gaps // 0 at the hull end, gaps at the tip
	if math.Min(t, s.gaps-t)*s.gap < 1 {
		return true
	}
	off := (t - math.Round(t)) * s.gap
	return off >= -0.5 && off < 0.5
}

// wingRibColor is the frame between a solar wing's panels; wingRibMinDots is
// how far apart the ribs must be: closer, they are all you would see, so only
// every second one is drawn, then every fourth.
const (
	wingRibColor   = render.Color("#7F8DB8")
	wingRibMinDots = 4.0
	// wingRibMinWide is how wide the wing itself must look. Nearly edge on, its
	// ribs would run along it, not across.
	wingRibMinWide = 6.0
)

// sunwardChord turns a solar wing about its boom, as the real drives do, until
// its face is as square to the Sun as it gets. A boom that points at the Sun
// leaves it as built.
func sunwardChord(boom, chord, sun orbital.Vec3) orbital.Vec3 {
	c := sun.Cross(boom.Unit())
	if c.Norm() < 0.01 {
		return chord
	}
	return c.Unit().Scale(chord.Norm())
}

// hullShade is how bright a surface facing n is: the sunlit side full, the far
// side still visible, in hullShades steps.
func hullShade(n, sun orbital.Vec3) int {
	return int(math.Round((0.38 + 0.62*math.Max(0, n.Dot(sun))) * hullShades))
}

func hullTones(c render.Color) (t [hullShades + 1]render.Color) {
	for i := range t {
		t[i] = shadeHex(c, 1-float64(i)/hullShades)
	}
	return t
}

// draw paints h at pos, lit from sun (a unit vector toward it). One ray per
// dot, each piece only over the box it covers; the surface nearest the eye wins.
func (hp *hullPainter) draw(cv *widgets.Canvas, h *turnedHull, pos, ax, side, across, sun orbital.Vec3, tag widgets.CellTag) {
	basis, scale := cv.Basis(), cv.Scale()
	toEye := basis.DepthAxis()
	w, ht := cv.Cols()*2, cv.Rows()*4
	if len(hp.depth) != w*ht {
		hp.depth, hp.color = make([]float64, w*ht), make([]render.Color, w*ht)
	}
	cam := func(p orbital.Vec3) orbital.Vec3 {
		return orbital.Vec3{X: p.Dot(basis.X), Y: p.Dot(basis.Y), Z: p.Dot(toEye)}
	}
	cx, cy, cz := cam(ax), cam(side), cam(across)
	turn := func(p orbital.Vec3) orbital.Vec3 {
		return cx.Scale(p.X).Add(cy.Scale(p.Y)).Add(cz.Scale(p.Z))
	}
	// Dot (px, py) is the point (px, -py) here, as Canvas.Project rounds it.
	origin := cam(pos.Sub(cv.CenterWorld())).Scale(scale).Add(orbital.Vec3{X: float64(w/2) - hullSampleX, Y: -float64(ht/2) - hullSampleY})
	light := cam(sunToward(sun, hp.fill))

	all := dotBox{w, 0, ht, 0}
	box := func(ex, ey float64, ps ...orbital.Vec3) (dotBox, bool) {
		minX, maxX, minY, maxY := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
		for _, p := range ps {
			minX, maxX = math.Min(minX, p.X), math.Max(maxX, p.X)
			minY, maxY = math.Min(minY, p.Y), math.Max(maxY, p.Y)
		}
		clip := func(f float64, hi int) int { return int(math.Max(0, math.Min(float64(hi), f))) }
		b := dotBox{clip(math.Ceil(minX-ex), w), clip(math.Floor(maxX+ex)+1, w), clip(math.Ceil(-maxY-ey), ht), clip(math.Floor(-minY+ey)+1, ht)}
		if b.x0 >= b.x1 || b.y0 >= b.y1 {
			return b, false
		}
		all = dotBox{min(all.x0, b.x0), max(all.x1, b.x1), min(all.y0, b.y0), max(all.y1, b.y1)}
		return b, true
	}
	hp.rounds, hp.plates, hp.flames = hp.rounds[:0], hp.plates[:0], hp.flames[:0]
	addRound := func(r hullRound) {
		s := screenRound{base: origin.Add(turn(r.base).Scale(scale)), axis: turn(r.axis), l: r.lenM * scale, r0: r.r0 * scale, r1: r.r1 * scale, glow: r.glow}
		if r.thin { // a leg narrower than a dot would come and go between dots
			s.r0, s.r1 = math.Max(s.r0, 0.6), math.Max(s.r1, 0.6)
		}
		big := math.Max(s.r0, s.r1)
		var ok bool
		if s.dotBox, ok = box(big*math.Sqrt(math.Max(0, 1-s.axis.X*s.axis.X)), big*math.Sqrt(math.Max(0, 1-s.axis.Y*s.axis.Y)), s.base, s.base.Add(s.axis.Scale(s.l))); !ok {
			return
		}
		s.body = hullTones(r.color)
		if r.glow {
			hp.flames = append(hp.flames, s.body[hullShades])
		}
		s.mouth = s.body
		if r.mouth != "" {
			s.mouth = hullTones(r.mouth)
		}
		hp.rounds = append(hp.rounds, s)
	}
	for _, r := range h.rounds {
		addRound(r)
	}
	toSun := orbital.Vec3{X: sun.Dot(ax), Y: sun.Dot(side), Z: sun.Dot(across)}
	for _, p := range h.plates {
		if p.facesSun {
			p.v = sunwardChord(p.u, p.v, toSun)
		}
		u, v := turn(p.u).Scale(scale), turn(p.v).Scale(scale)
		grow := func(d orbital.Vec3) orbital.Vec3 { return d.Scale(math.Max(1, 0.6/math.Max(1e-9, d.Norm()))) }
		u, v = grow(u), grow(v)
		s := screenPlate{mid: origin.Add(turn(p.mid).Scale(scale)), n: u.Cross(v).Unit()}
		long := p.u
		if math.Hypot(v.X, v.Y) > math.Hypot(u.X, u.Y) {
			long = p.v
		}
		if flat := turn(long).Scale(scale); math.Abs(s.n.Z) < 1e-6 || u.Cross(v).Norm()*math.Abs(s.n.Z) < 0.6*math.Hypot(flat.X, flat.Y) {
			// Edge on it is thinner than a dot: draw its edge as a line.
			edge := p.color
			if p.facesSun {
				edge = wingRibColor // a wing on edge is all frame
			}
			addRound(hullRound{base: p.mid.Sub(long), axis: long.Unit(), lenM: 2 * long.Norm(), color: edge, thin: true, glow: p.facesSun})
			continue
		}
		var ok bool
		if s.dotBox, ok = box(math.Abs(u.X)+math.Abs(v.X), math.Abs(u.Y)+math.Abs(v.Y), s.mid); !ok {
			continue
		}
		s.u, s.v = u.Scale(1/u.Dot(u)), v.Scale(1/v.Dot(v))
		n := s.n
		if n.Dot(light) < 0 {
			n = n.Scale(-1) // a panel is thin: both faces take the light
		}
		shade := hullShade(n, light)
		if p.facesSun {
			shade = hullShades
		}
		s.color = hullTones(p.color)[shade]
		// How fast a point's place along the boom changes from dot to dot.
		along := math.Hypot(s.u.X-s.u.Z*s.n.X/s.n.Z, s.u.Y-s.u.Z*s.n.Y/s.n.Z)
		wide := 2 * u.Cross(v).Norm() * math.Abs(s.n.Z) / math.Max(math.Hypot(u.X, u.Y), math.Hypot(v.X, v.Y))
		for g := float64(p.panels); g > 1 && wide >= wingRibMinWide-1e-9; g /= 2 {
			if gap := 2 / (g * along); gap >= wingRibMinDots {
				s.gaps, s.gap = g, gap
				break
			}
		}
		hp.plates = append(hp.plates, s)
	}

	hp.drawn = all
	for y := all.y0; y < all.y1; y++ {
		for x := all.x0; x < all.x1; x++ {
			hp.depth[y*w+x] = math.Inf(-1)
		}
	}
	for i := range hp.rounds {
		hp.round(&hp.rounds[i], w, light)
	}
	for i := range hp.plates {
		s := &hp.plates[i]
		for y := s.y0; y < s.y1; y++ {
			for x := s.x0; x < s.x1; x++ {
				d := orbital.Vec3{X: float64(x) - s.mid.X, Y: float64(-y) - s.mid.Y}
				d.Z = -(d.X*s.n.X + d.Y*s.n.Y) / s.n.Z
				if math.Abs(d.Dot(s.u)) <= 1 && math.Abs(d.Dot(s.v)) <= 1 && s.mid.Z+d.Z > hp.depth[y*w+x] {
					hp.depth[y*w+x], hp.color[y*w+x] = s.mid.Z+d.Z, s.color
					if s.rib(d) {
						hp.color[y*w+x] = wingRibColor
					}
				}
			}
		}
	}
	joints := sim.DockSeamGapM*scale >= jointMinGapDots
	dots := cv.Look() == widgets.LookDots
	for y := all.y0; y < all.y1; y++ {
		for x := all.x0; x < all.x1; x++ {
			if !math.IsInf(hp.depth[y*w+x], -1) {
				tag.Color = hp.color[y*w+x]
				tag.Joint = joints && tag.Color == dockSeamColor() || tag.Color == wingRibColor && !hp.seamInCell(w, x, y)
				if dots && !tag.Joint && !hp.open && !slices.Contains(hp.flames, tag.Color) {
					tag.Color = dotsHullInk(tag.Color)
				}
				cv.SetAreaDot(x, y, tag)
			}
		}
	}
	if dots && !hp.open {
		hp.backCells(cv, all, w)
	}
}

// backCells gives each cell that is all hull a dark background of
// its commonest hull colour, in the dots look: thin dots alone were lost on
// the sky and the ground, and the cell is drawn as a shape behind them.
func (hp *hullPainter) backCells(cv *widgets.Canvas, b dotBox, w int) {
	for cy := b.y0 / 4; cy*4 < b.y1; cy++ {
		for cx := b.x0 / 2; cx*2 < b.x1; cx++ {
			var cols [8]render.Color
			var cnt [8]int
			n, kinds := 0, 0
			for y := cy * 4; y < cy*4+4; y++ {
				for x := cx * 2; x < cx*2+2; x++ {
					// only this draw's box was cleared: outside it is an old frame
					if x < b.x0 || x >= b.x1 || y < b.y0 || y >= b.y1 || math.IsInf(hp.depth[y*w+x], -1) {
						continue
					}
					n++
					c, k := hp.color[y*w+x], 0
					for k < kinds && cols[k] != c {
						k++
					}
					if k == kinds {
						cols[k], kinds = c, kinds+1
					}
					cnt[k]++
				}
			}
			if n < 8 {
				continue
			}
			best := 0
			for k := 1; k < kinds; k++ {
				if cnt[k] > cnt[best] {
					best = k
				}
			}
			cv.SetCellBackground(cx, cy, shadeHex(cols[best], hullDotsBackShade))
		}
	}
}

// round casts a ray per dot at one cylinder or cone and its two ends.
func (hp *hullPainter) round(s *screenRound, w int, light orbital.Vec3) {
	k := (s.r1 - s.r0) / s.l
	A := s.axis
	qa := 1 - A.Z*A.Z*(1+k*k)
	ends := [2]struct {
		h, r2 float64
		col   render.Color
	}{
		{0, s.r0 * s.r0, s.mouth[hullShade(A.Scale(-1), light)]},
		{s.l, s.r1 * s.r1, s.body[hullShade(A, light)]},
	}
	if s.glow {
		ends[0].col, ends[1].col = s.body[hullShades], s.body[hullShades]
	}
	for y := s.y0; y < s.y1; y++ {
		for x := s.x0; x < s.x1; x++ {
			at := y*w + x
			q := orbital.Vec3{X: float64(x) - s.base.X, Y: float64(-y) - s.base.Y, Z: -s.base.Z}
			h0 := q.X*A.X + q.Y*A.Y + q.Z*A.Z
			r := s.r0 + k*h0
			qb := q.Z - h0*A.Z - k*A.Z*r
			q2 := q.X*q.X + q.Y*q.Y + q.Z*q.Z
			if disc := qb*qb - qa*(q2-h0*h0-r*r); disc >= 0 && math.Abs(qa) > 1e-12 {
				root := math.Sqrt(disc)
				for _, t := range [2]float64{(-qb + root) / qa, (-qb - root) / qa} {
					h := h0 + A.Z*t
					if t <= hp.depth[at] || h < 0 || h > s.l {
						continue
					}
					hp.depth[at] = t
					if s.glow {
						hp.color[at] = s.body[hullShades]
						continue
					}
					// Outward from the axis, tipped by the cone's slope.
					n := orbital.Vec3{X: q.X - A.X*h, Y: q.Y - A.Y*h, Z: q.Z + t - A.Z*h}.Unit().Sub(A.Scale(k)).Unit()
					hp.color[at] = s.body[hullShade(n, light)]
				}
			}
			if math.Abs(A.Z) < 1e-9 {
				continue
			}
			for _, e := range ends {
				t := (e.h - h0) / A.Z
				if t <= hp.depth[at] {
					continue
				}
				if q2+2*q.Z*t+t*t-e.h*e.h <= e.r2 {
					hp.depth[at], hp.color[at] = t, e.col
				}
			}
		}
	}
}
