package render

import (
	"fmt"
	"image"
	"math"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// Data-driven body-texture engine (ADR 0024). A single generic shader
// consumes a bodies.Texture spec, replacing the per-body Go functions
// dispatched by `switch b.ID` in the old bodyTextureBase. PR1 renders the
// ellipse kinds (continents / craters / spots) and bands over a base
// color; mask / limb-tint / star kinds are carried in the schema but
// not yet drawn (ADR 0024 rollout PR3).
//
// The spec is compiled once per body per frame (hex → lipgloss.Color,
// ellipses → the render-package continentEllipse type) so the per-pixel
// closure does no parsing.

// craterDefaultBright is the floor/rim color a crater falls back to
// when its spec carries neither color nor rim — keeps a rayed crater
// visible against any base rather than rendering invisibly.
const craterDefaultBright = lipgloss.Color("#EFEAE0")

// craterRimInner is the normalized elliptical radius (0=center, 1=edge)
// above which a crater paints its rim color instead of its floor. Only
// applies when the crater carries a rim.
const craterRimInner = 0.55

type compiledBand struct {
	latMin, latMax float64
	color          lipgloss.Color
}

type compiledCrater struct {
	c      continentEllipse // center + semi-axes; color is the floor
	rim    lipgloss.Color
	hasRim bool
}

// limbTintThreshold is the squared normalized disk radius beyond which
// a limb-tint color paints the atmospheric-halo ring (matches Earth's
// r2 > 0.92 atmosphere band).
const limbTintThreshold = 0.92

type compiledRegion struct {
	verts [][2]float64 // (lat, lon) polygon, ray-cast point-in-polygon
	color lipgloss.Color
}

type compiledStar struct {
	core, surface, limb lipgloss.Color
	spots               []continentEllipse // sunspot positions, color baked in
	granulation         float64
	seed                int64
}

type compiledTexture struct {
	base        lipgloss.Color
	bands       []compiledBand
	mask        []compiledRegion
	continents  []continentEllipse
	spots       []continentEllipse
	craters     []compiledCrater
	limbTint    lipgloss.Color
	hasLimbTint bool
	star        *compiledStar
	mapImg      *image.Paletted  // equirectangular surface map (ADR 0076), nil for the shape kinds
	mapColors   []lipgloss.Color // mapImg's palette as hex colours
	pattern     bool             // the invented ground up close (ADR 0080), map bodies only
	relief      *reliefMap       // slopes from real heights (ADR 0080), nil for none
	clouds      bool             // drifting clouds (ADR 0080), map bodies only
}

// compileTexture turns a JSON texture spec into a per-pixel-ready form.
// fallbackBase is used when the spec's base color is empty (the body's
// display Color); if both are empty the engine still renders, defaulting
// to a neutral disk. Zero-radius ellipses are dropped (defensive — the
// loader validates user overlays, but embedded data or future kinds
// shouldn't be able to divide by zero).
func compileTexture(t *bodies.Texture, fallbackBase string) *compiledTexture {
	ct := &compiledTexture{base: parseColor(t.Base, parseColor(fallbackBase, ColorMoonHighland))}
	if t.MapImg != nil {
		ct.mapImg, ct.pattern, ct.clouds = t.MapImg, t.Pattern, t.Clouds
		if t.ReliefImg != nil {
			ct.relief = reliefFor(t.ReliefImg, t.ReliefStep)
		}
		for _, c := range t.MapImg.Palette {
			r, g, b, _ := c.RGBA()
			ct.mapColors = append(ct.mapColors, lipgloss.Color(fmt.Sprintf("#%02X%02X%02X", r>>8, g>>8, b>>8)))
		}
	}
	for _, b := range t.Bands {
		ct.bands = append(ct.bands, compiledBand{
			latMin: b.LatMin, latMax: b.LatMax,
			color: parseColor(b.Color, ct.base),
		})
	}
	for _, e := range t.Continents {
		if e.LatR <= 0 || e.LonR <= 0 {
			continue
		}
		ct.continents = append(ct.continents, toEllipse(e, ct.base))
	}
	for _, e := range t.Spots {
		if e.LatR <= 0 || e.LonR <= 0 {
			continue
		}
		ct.spots = append(ct.spots, toEllipse(e, ct.base))
	}
	for _, e := range t.Craters {
		if e.LatR <= 0 || e.LonR <= 0 {
			continue
		}
		floor := e.Color
		if floor == "" && e.Rim == "" {
			cr := compiledCrater{c: toEllipseColor(e, craterDefaultBright)}
			ct.craters = append(ct.craters, cr)
			continue
		}
		cr := compiledCrater{c: toEllipseColor(e, parseColor(floor, craterDefaultBright))}
		if e.Rim != "" {
			cr.rim = parseColor(e.Rim, cr.c.color)
			cr.hasRim = true
		}
		ct.craters = append(ct.craters, cr)
	}
	if t.Mask != nil {
		for _, region := range t.Mask.Polys {
			if len(region.Vertices) < 3 {
				continue
			}
			verts := make([][2]float64, len(region.Vertices))
			for i, v := range region.Vertices {
				verts[i] = [2]float64{v.Lat, v.Lon}
			}
			ct.mask = append(ct.mask, compiledRegion{
				verts: verts,
				color: parseColor(t.Mask.Biomes[region.Kind], ct.base),
			})
		}
	}
	if t.LimbTint != "" {
		ct.limbTint = lipgloss.Color(t.LimbTint)
		ct.hasLimbTint = true
	}
	if t.Star != nil {
		surface := parseColor(t.Star.Surface, ct.base)
		cs := &compiledStar{
			core:        parseColor(t.Star.Core, surface),
			surface:     surface,
			limb:        parseColor(t.Star.Limb, Shade(surface, 0.7)),
			granulation: t.Star.Granulation,
			seed:        t.Star.Seed,
		}
		spotColor := parseColor(t.Star.Spot, Shade(surface, 0.55))
		for _, e := range t.Spots {
			if e.LatR <= 0 || e.LonR <= 0 {
				continue
			}
			cs.spots = append(cs.spots, toEllipseColor(e, parseColor(e.Color, spotColor)))
		}
		ct.star = cs
	}
	return ct
}

func toEllipse(e bodies.TextureEllipse, fallback lipgloss.Color) continentEllipse {
	return toEllipseColor(e, parseColor(e.Color, fallback))
}

func toEllipseColor(e bodies.TextureEllipse, color lipgloss.Color) continentEllipse {
	return continentEllipse{lat: e.Lat, lon: e.Lon, aLat: e.LatR, aLon: e.LonR, color: color}
}

// parseColor returns the hex string as a lipgloss.Color, or fallback
// when empty. The loader validates user-overlay hex; embedded data is
// covered by tests, so no per-pixel validation is needed here.
func parseColor(hex string, fallback lipgloss.Color) lipgloss.Color {
	if hex == "" {
		return fallback
	}
	return lipgloss.Color(hex)
}

// colorAt is the per-pixel shader. Mirrors the resolution order of the
// hand-written shaders: base → band (by latitude) → continents (last
// wins) → spots (last wins) → craters (top). Bands are applied off the
// latitude alone (valid even at a pole-on view, matching JupiterPixel-
// Color); the ellipse kinds are gated on a valid longitude.
func (ct *compiledTexture) colorAt(dx, dy, pxRadius int, subLatDeg, subLonDeg, screenUpX, screenUpY float64) lipgloss.Color {
	// A star is self-luminous: it ignores the surface kinds (and the
	// caller's day/night shading is suppressed in TextureFor).
	if ct.star != nil {
		return ct.star.colorAt(dx, dy, pxRadius, subLatDeg, subLonDeg, screenUpX, screenUpY)
	}
	lat, lon, ok := projectPixelToLatLon(dx, dy, pxRadius, subLatDeg, subLonDeg, screenUpX, screenUpY)
	return ct.surfaceAt(lat, lon, ok, dx, dy, pxRadius)
}

// surfaceAt is colorAt for a pixel already placed at (lat, lon, ok) by
// projectPixelToLatLon; not for a star, which colorAt handles itself.
func (ct *compiledTexture) surfaceAt(lat, lon float64, ok bool, dx, dy, pxRadius int) lipgloss.Color {
	color := ct.base
	for _, b := range ct.bands {
		if lat >= b.latMin && lat < b.latMax {
			color = b.color
			break
		}
	}
	if !ok {
		if ct.mapImg != nil { // a pole: latitude is exact, longitude is whatever
			color = ct.mapAt(lat, 0)
		}
		// A boundary pixel the projection cannot place keeps its haze (#1077).
		if ct.hasLimbTint && inLimbRing(dx, dy, pxRadius) {
			return ct.limbTint
		}
		return color
	}
	if ct.mapImg != nil {
		color = ct.mapAt(lat, lon)
	}
	for _, region := range ct.mask {
		if pointInLatLonPolygon(lat, lon, region.verts) {
			color = region.color
		}
	}
	for _, c := range ct.continents {
		if inEllipse(lat, lon, c) {
			color = c.color
		}
	}
	for _, s := range ct.spots {
		if inEllipse(lat, lon, s) {
			color = s.color
		}
	}
	for _, cr := range ct.craters {
		if rr := ellipseNorm(lat, lon, cr.c); rr < 1.0 {
			if cr.hasRim && rr > craterRimInner {
				color = cr.rim
			} else {
				color = cr.c.color
			}
		}
	}
	if ct.hasLimbTint {
		if inLimbRing(dx, dy, pxRadius) {
			color = ct.limbTint
		}
	}
	return color
}

// inLimbRing reports whether disk pixel (dx, dy) lies in the outer ring the
// haze is painted on: the outer 8% of r squared (about 0.04 r thick), but never
// thinner than one pixel, so the haze is one continuous edge on a small disk
// too (#1077). Every in-disk pixel with a neighbour outside the disk is in it.
func inLimbRing(dx, dy, pxRadius int) bool {
	r := float64(pxRadius)
	inner := r * math.Sqrt(limbTintThreshold)
	if r-inner < 1 {
		inner = r - 1
	}
	return float64(dx*dx+dy*dy) > inner*inner
}

// colorAt shades a star surface: concentric limb darkening (core →
// surface → limb by disk radius) with optional sunspots and granulation
// mottling on the mid band. Mirrors SunPixelColor's band structure but
// is fully data-driven.
func (cs *compiledStar) colorAt(dx, dy, pxRadius int, subLatDeg, subLonDeg, screenUpX, screenUpY float64) lipgloss.Color {
	nx := float64(dx) / float64(pxRadius)
	ny := float64(dy) / float64(pxRadius)
	r2 := nx*nx + ny*ny
	switch {
	case r2 > 0.85:
		return cs.limb
	case r2 > 0.45:
		lat, lon, ok := projectPixelToLatLon(dx, dy, pxRadius, subLatDeg, subLonDeg, screenUpX, screenUpY)
		if !ok {
			return cs.surface
		}
		for _, s := range cs.spots {
			if inEllipse(lat, lon, s) {
				return s.color
			}
		}
		if cs.granulation > 0 {
			return Shade(cs.surface, 1-cs.granulation*granuleNoise(lat, lon, cs.seed))
		}
		return cs.surface
	default:
		return cs.core
	}
}

// granuleNoise returns a deterministic value in [0,1) for a lat/lon
// cell, used to mottle a star's surface. Quantizing to ~6° cells gives
// granule-sized blobs; the integer hash keeps it reproducible (no RNG)
// and seedable per body.
func granuleNoise(lat, lon float64, seed int64) float64 {
	x := uint64(int64(math.Floor(lat / 6.0)))
	y := uint64(int64(math.Floor(lon / 6.0)))
	h := x*73856093 ^ y*19349663 ^ uint64(seed)*83492791
	h = (h ^ (h >> 13)) * 0x5bd1e995
	h ^= h >> 15
	return float64(h&0xffff) / 65536.0
}

// ellipseNorm returns the squared normalized elliptical radius of
// (lat, lon) relative to ellipse c: < 1 inside, == 1 on the edge. Same
// metric inEllipse thresholds at 1.0, exposed so craters can shade an
// inner floor vs. outer rim.
func ellipseNorm(lat, lon float64, c continentEllipse) float64 {
	dlat := lat - c.lat
	dlon := lon - c.lon
	for dlon > 180 {
		dlon -= 360
	}
	for dlon < -180 {
		dlon += 360
	}
	return (dlat/c.aLat)*(dlat/c.aLat) + (dlon/c.aLon)*(dlon/c.aLon)
}

// mapAt is the map kind's sampler (ADR 0076): the palette colour of the texel
// holding (lat, lon). Longitude wraps at the date line; latitude clamps at the
// poles. A texel owns its west and north edge, so -180 and 180 are both column
// 0 and 90 is row 0.
func (ct *compiledTexture) mapAt(lat, lon float64) lipgloss.Color {
	b := ct.mapImg.Bounds()
	w, h := b.Dx(), b.Dy()
	x := int(math.Floor((lon+180)/360*float64(w))) % w
	if x < 0 {
		x += w
	}
	y := min(max(int(math.Floor((90-lat)/180*float64(h))), 0), h-1)
	return ct.mapColors[ct.mapImg.ColorIndexAt(b.Min.X+x, b.Min.Y+y)]
}
