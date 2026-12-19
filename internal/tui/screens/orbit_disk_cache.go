package screens

import (
	"math"
	"strconv"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// #363: idle CPU on the orbit screen was dominated by re-rasterizing the
// focused body's textured disk every 20 Hz tick — per-pixel lat/lon
// projection, trig, and feature-polygon tests via the render.BodyTexture
// closure — even though at a steady warp the visible picture is
// essentially unchanged frame to frame. This mirrors the ADR 0017
// predict-on-change discipline (see predictCache / soiPassCache above):
// memoize the rasterized disk, keyed on everything the picture actually
// depends on, and blit the cached grid on a key hit instead of calling
// the texture closure per pixel.
//
// diskRasterQuantDeg is the angular quantum (degrees) used to bucket
// every lat/lon-shaped input to the raster: the camera sub-observer
// point, the light source's sub-solar point, and the screen-up
// orientation (folded to an angle via atan2). It must be coarse enough
// that a steady warp-1× idle frame (sub-observer longitude drifts
// ~0.0002°/tick) keeps landing in the same bucket for many consecutive
// ticks, and fine enough that one bucket step never moves a rendered
// pixel — i.e. it must stay well under one pixel of arc at the limb of
// the largest disk the game actually draws.
//
// arc_px ≈ pxRadius × quantum(rad) = pxRadius × quantum(deg) × π/180.
// At the extreme end of the zoom range the focused body can fill a
// large fraction of a big terminal — call it pxRadius ≈ 300 px, well
// past anything a real playthrough sits at. 300 × 0.02 × π/180 ≈ 0.10
// px: under half a pixel even at that extreme, and BodyTextureMinRadius
// (12 px) floors the ratio from the other side. 0.02° is also 250×
// coarser than the ~0.0002°/tick idle drift, so consecutive idle ticks
// land in the same bucket for ~2.5 s (50 ticks) before a real miss.
const diskRasterQuantDeg = 0.02

// diskRasterQuantEclipse is the quantum for SolarLight.EclipseFactor
// (range [0, 1]). Shade() rounds the shaded color to 8-bit channels, so
// any factor step smaller than 1/255 can never change the rendered
// color; 1/512 stays comfortably under that with margin to spare.
const diskRasterQuantEclipse = 1.0 / 512.0

// diskRasterKey fingerprints everything a body's textured-disk raster
// depends on. Two frames with an equal key are guaranteed to paint the
// identical grid of pixel colors (up to sub-pixel drift smaller than the
// quantum, per the derivation above), so a key hit can blit the cached
// grid instead of re-running the texture closure.
type diskRasterKey struct {
	systemIdx int
	bodyID    string
	pxRadius  int
	subLatQ   int64
	subLonQ   int64
	upAngleQ  int64
	hasLight  bool
	lightLatQ int64
	lightLonQ int64
	eclipseQ  int64
	nightFlr  float64
	detail    bool
	cloudQ    int64 // the clouds move: ten game minutes a step
	noRelief  bool
	noClouds  bool
}

// diskRasterEntry holds the last rasterized grid for one body and the
// key it was computed for. grid is (2r+1)×(2r+1), indexed
// (dy+r)*(2r+1)+(dx+r) — the same (dx, dy) offsets FillTexturedDiskTagged
// feeds the texture closure.
type diskRasterEntry struct {
	key  diskRasterKey
	r    int
	grid []lipgloss.Color
}

// texturedDiskRaster wraps tex (the freshly-built per-frame BodyTexture
// closure for body b) with the #363 raster cache. On a key hit it
// returns a closure that reads the cached grid — no trig, no
// feature-polygon tests, no Shade() hex parsing. On a miss it returns a
// closure that calls tex as before AND records each result into a fresh
// grid, so the cache is populated for free during the very pass that
// draws the frame (no duplicated raster work on a miss).
//
// Bodies are cached independently (keyed by ID) rather than in one
// single-slot cache, so a frame that textures more than one body (e.g.
// the Sun plus the focused planet) doesn't thrash a shared slot.
// systemIdx rides along in the key (not just the map's b.ID key) because
// user-overlay catalogs can reuse a body ID across systems (review
// finding) — without it, switching systems could serve one system's
// cached colors onto another system's body of the same ID. Including it
// in diskRasterKey is enough: an equal-ID, different-systemIdx entry
// simply compares unequal and is correctly treated as a miss.
func (v *OrbitView) texturedDiskRaster(systemIdx int, b bodies.CelestialBody, r int, subLat, subLon, upX, upY float64, light *render.SolarLight, tex render.BodyTexture) render.BodyTexture {
	if tex == nil {
		return nil
	}
	key := diskRasterKey{
		systemIdx: systemIdx,
		bodyID:    b.ID,
		pxRadius:  r,
		subLatQ:   quantize(subLat, diskRasterQuantDeg),
		subLonQ:   quantize(subLon, diskRasterQuantDeg),
		upAngleQ:  quantize(math.Atan2(upY, upX)*180.0/math.Pi, diskRasterQuantDeg),
	}
	if light != nil {
		key.hasLight = true
		key.lightLatQ = quantize(light.SubSolarLatDeg, diskRasterQuantDeg)
		key.lightLonQ = quantize(light.SubSolarLonDeg, diskRasterQuantDeg)
		key.eclipseQ = quantize(light.EclipseFactor, diskRasterQuantEclipse)
		key.nightFlr, key.detail, key.cloudQ = light.NightFloor, light.Detail, light.Time.Unix()/600
		key.noRelief, key.noClouds = light.NoRelief, light.NoClouds
	}

	if v.diskRasterCache == nil {
		v.diskRasterCache = make(map[string]*diskRasterEntry)
	}
	side := 2*r + 1

	if entry, ok := v.diskRasterCache[b.ID]; ok && entry.key == key && entry.r == r {
		v.diskRasterCacheHits++
		grid := entry.grid
		// Self-healing hit path (fix for a viewport-clip bug caught in
		// review): FillTexturedDiskTagged never calls this closure for
		// an off-canvas offset (it clips BEFORE calling texture()), so
		// a grid built on one frame is only guaranteed complete for the
		// offsets that were actually on-canvas THAT frame. A later
		// identical-key frame — same body/radius/lighting, but panned
		// or resized so a previously-clipped offset is now on-canvas —
		// would otherwise read the zero value (lipgloss.Color(""))
		// for that offset and paint an uncolored cell. Since an equal
		// key guarantees identical colors regardless of when an offset
		// is first requested, it's always correct to lazily fill any
		// gap on the hit path too: the grid converges to the union of
		// every window this key has ever drawn.
		return func(dx, dy, rr int) lipgloss.Color {
			idx := (dy+r)*side + (dx + r)
			if idx < 0 || idx >= len(grid) {
				// Defensive: should be unreachable since the caller
				// always uses the same (r, mask) that built the grid.
				return tex(dx, dy, rr)
			}
			if c := grid[idx]; c != "" {
				return c
			}
			c := tex(dx, dy, rr)
			grid[idx] = c
			return c
		}
	}

	var grid []lipgloss.Color
	if old, ok := v.diskRasterCache[b.ID]; ok && len(old.grid) == side*side {
		grid = old.grid // under warp the key changes every frame: reuse, not megabytes of garbage
		clear(grid)
	} else {
		grid = make([]lipgloss.Color, side*side)
	}
	v.diskRasterCache[b.ID] = &diskRasterEntry{key: key, r: r, grid: grid}
	v.diskRasterCacheComputes++
	return func(dx, dy, rr int) lipgloss.Color {
		c := tex(dx, dy, rr)
		idx := (dy+r)*side + (dx + r)
		if idx >= 0 && idx < len(grid) {
			grid[idx] = c
		}
		return c
	}
}

// Linked-now overlay (ADR 0066 decision 12, #863): while the COVERAGE notice
// is up, the notice's body is tinted, cell by cell, where the ground sees the
// live network this instant. The result is a list of cells, cached on a key
// that carries everything it depends on: the disk's screen position (cells are
// screen-aligned, the v0.36.1 lesson), the camera, and the network members'
// body-fixed directions quantised like the raster's.

// linkedTintFactor darkens TARGET green into a background that sits behind the
// texture without reading as night side.
const linkedTintFactor = 0.22

type linkedKey struct {
	systemIdx, r, cx, cy       int
	bodyID                     string
	subLatQ, subLonQ, upAngleQ int64
	blanket                    bool
	srcs                       string
}

type linkedEntry struct {
	key   linkedKey
	cells [][2]int
}

// linkedSrcsKey fingerprints the network members: direction at the raster
// quantum, centre distance to the km, range.
func linkedSrcsKey(srcs []sim.LinkedSource) string {
	b := make([]byte, 0, 40*len(srcs))
	for _, s := range srcs {
		lat := math.Asin(s.Dir.Z) * 180 / math.Pi
		lon := math.Atan2(s.Dir.Y, s.Dir.X) * 180 / math.Pi
		b = strconv.AppendInt(b, quantize(lat, diskRasterQuantDeg), 10)
		b = append(b, '/')
		b = strconv.AppendInt(b, quantize(lon, diskRasterQuantDeg), 10)
		b = append(b, '/')
		b = strconv.AppendInt(b, int64(math.Round(s.DistM/1000)), 10)
		b = append(b, '/')
		b = strconv.AppendInt(b, int64(math.Round(s.RangeM/1000)), 10)
		b = append(b, ',')
	}
	return string(b)
}

// linkedNowWanted: the card row is on, F2 has not cleared the overlays, and
// this is the tint's body (CoverageSourceBody).
func (v *OrbitView) linkedNowWanted(w *sim.World, bodyID string) bool {
	if v.declutter || v.settings.CoverageLap || !v.settings.ChipEnabled(settings.ChipCoverageNow) {
		return false
	}
	id, ok := CoverageSourceBody(w)
	return ok && id == bodyID
}

// drawLinkedNow tints the cells of the textured disk of b (centre pos, radius
// r px, camera subLat/subLon, screen-up upX/upY) that see the live network.
func (v *OrbitView) drawLinkedNow(w *sim.World, b bodies.CelestialBody, pos orbital.Vec3, r int, subLat, subLon, upX, upY float64) {
	srcs, blanket, ok := w.LinkedNow(b.ID)
	if !ok {
		return
	}
	cx, cy, _ := v.canvas.Project(pos)
	key := linkedKey{
		systemIdx: w.SystemIdx, r: r, cx: cx, cy: cy, bodyID: b.ID, blanket: blanket,
		subLatQ:  quantize(subLat, diskRasterQuantDeg),
		subLonQ:  quantize(subLon, diskRasterQuantDeg),
		upAngleQ: quantize(math.Atan2(upY, upX)*180.0/math.Pi, diskRasterQuantDeg),
		srcs:     linkedSrcsKey(srcs),
	}
	if v.linkedCache == nil {
		v.linkedCache = map[string]*linkedEntry{}
	}
	e := v.linkedCache[b.ID]
	if e != nil && e.key == key {
		v.linkedCacheHits++
	} else {
		e = &linkedEntry{key: key}
		R := b.RadiusMeters()
		r2 := float64(r * r)
		for col := (cx - r) / 2; col <= (cx+r)/2+1; col++ {
			for row := (cy - r) / 4; row <= (cy+r)/4+1; row++ {
				dx := float64(2*col) + 0.5 - float64(cx)
				dy := float64(4*row) + 1.5 - float64(cy)
				if dx*dx+dy*dy > r2 {
					continue
				}
				if !blanket {
					x, y, z := render.PixelBodyVec(dx, dy, r, subLat, subLon, upX, upY)
					if !sim.Linked(srcs, R, x, y, z) {
						continue
					}
				}
				e.cells = append(e.cells, [2]int{col, row})
			}
		}
		v.linkedCache[b.ID] = e
		v.linkedCacheComputes++
	}
	tint := render.Shade(render.ColorTarget, linkedTintFactor)
	for _, c := range e.cells {
		v.canvas.SetCellTint(c[0], c[1], tint)
	}
}

// Lap tint (ADR 0078 decision 5): with the `y` row on "over a lap", the
// notice's body is tinted three levels, always / part / never linked over the
// lap, from the lap grid. Same cell-background route and cache lessons as the
// now-tint; the two never draw together (linkedNowWanted steps aside).

// Tint strengths of TARGET green behind the texture: always, part, never.
var lapTintFactors = [3]float64{lapNeverTint, 0.16, 0.30}

// lapNeverTint is the faintest level, a dark hint so "never" still reads as a level.
const lapNeverTint = 0.06

type lapTintKey struct {
	systemIdx, r, cx, cy       int
	bodyID                     string
	subLatQ, subLonQ, upAngleQ int64
	res                        *sim.CoverageLap
}

type lapTintEntry struct {
	key   lapTintKey
	cells [][3]int // col, row, level
}

// lapTintWanted: the row is on "over a lap", F2 has not cleared the overlays,
// this is the tint's body, it still has relays and a grid has landed.
func (v *OrbitView) lapTintWanted(w *sim.World, bodyID string) bool {
	if v.declutter || !v.settings.CoverageLap || v.LapCov[bodyID] == nil {
		return false
	}
	id, ok := CoverageSourceBody(w)
	return ok && id == bodyID && w.CoverageLapKey(bodyID) != ""
}

// drawLapTint tints the cells of the textured disk of b by their lap level.
func (v *OrbitView) drawLapTint(w *sim.World, b bodies.CelestialBody, pos orbital.Vec3, r int, subLat, subLon, upX, upY float64) {
	res := v.LapCov[b.ID]
	cx, cy, _ := v.canvas.Project(pos)
	key := lapTintKey{
		systemIdx: w.SystemIdx, r: r, cx: cx, cy: cy, bodyID: b.ID, res: res,
		subLatQ:  quantize(subLat, diskRasterQuantDeg),
		subLonQ:  quantize(subLon, diskRasterQuantDeg),
		upAngleQ: quantize(math.Atan2(upY, upX)*180.0/math.Pi, diskRasterQuantDeg),
	}
	if v.lapTint == nil {
		v.lapTint = map[string]*lapTintEntry{}
	}
	e := v.lapTint[b.ID]
	if e == nil || e.key != key {
		e = &lapTintEntry{key: key}
		r2 := float64(r * r)
		for col := (cx - r) / 2; col <= (cx+r)/2+1; col++ {
			for row := (cy - r) / 4; row <= (cy+r)/4+1; row++ {
				dx := float64(2*col) + 0.5 - float64(cx)
				dy := float64(4*row) + 1.5 - float64(cy)
				if dx*dx+dy*dy > r2 {
					continue
				}
				x, y, z := render.PixelBodyVec(dx, dy, r, subLat, subLon, upX, upY)
				lat := math.Asin(math.Max(-1, math.Min(1, z))) * 180 / math.Pi
				lon := math.Atan2(y, x) * 180 / math.Pi
				e.cells = append(e.cells, [3]int{col, row, int(res.LapLevelAt(lat, lon))})
			}
		}
		v.lapTint[b.ID] = e
		v.lapTintComputes++
	}
	var tints [3]lipgloss.Color
	for i, f := range lapTintFactors {
		tints[i] = render.Shade(render.ColorTarget, f)
	}
	for _, c := range e.cells {
		v.canvas.SetCellTint(c[0], c[1], tints[c[2]])
	}
}
