package render

import (
	"math"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// Earth-surface palette. v0.8.5.7 polish pass nudges the colors
// toward the iconic "blue marble" look — deeper, slightly more
// saturated ocean; biome-split land (boreal taiga / temperate /
// tropical jungle) so high-latitude continents read browner and
// equatorial ones read deeper green; warmer Sahara-tan desert;
// bluer ice. ColorEarthLand is the temperate default — code
// shifts to boreal / tropical based on the pixel's latitude when
// rendering. The existing public palette entry (#5BB3FF) stays
// the HUD-label face.
const (
	ColorEarthOcean         = lipgloss.Color("#1F5F94") // deeper saturated blue
	ColorEarthLand          = lipgloss.Color("#5C8C4A") // temperate green (default land)
	ColorEarthLandTropical  = lipgloss.Color("#3E7A35") // tropical jungle, deeper / saturated
	ColorEarthLandBoreal    = lipgloss.Color("#6B7A56") // boreal taiga, browner / drabber
	ColorEarthDesert        = lipgloss.Color("#C8A06A") // brighter Sahara tan
	ColorEarthIce           = lipgloss.Color("#E5EEF6") // slightly bluer ice
	ColorEarthCloud         = lipgloss.Color("#F2F5FA")
	ColorEarthAtmosphere    = lipgloss.Color("#6FA8D6") // atmospheric limb tint
)

// BodyTextureMinRadius is the minimum body pixel radius at which the
// per-pixel body textures render. Below this, the body falls back to
// a solid-color disk because (a) the disk has too few cells to read
// a continent / mare shape, and (b) the textured fill is more
// expensive per pixel than a plain disk.
const BodyTextureMinRadius = 12

// EarthTextureMinRadius is the legacy name for BodyTextureMinRadius,
// preserved for callers / tests that referenced the Earth-specific
// constant. Drop in v0.8 alongside other v0.7 cleanup.
const EarthTextureMinRadius = BodyTextureMinRadius

// BodyTexture returns the per-pixel surface color for a textured
// body. Implementations live in body-specific files (earth.go,
// moon.go, ...) and assume the caller has already gated the pixel
// to inside the disk; for points within 1 px of the limb the
// projection clamps cleanly. The closure returned by TextureFor
// bakes the body's sub-observer longitude (lon0) in, so the canvas
// painter doesn't need to thread sim time through every pixel call.
type BodyTexture func(dx, dy, pxRadius int) lipgloss.Color

// EarthCenterLonEpoch is the sub-observer longitude at J2000 — the
// longitude that sat dead-center on the visible hemisphere when
// Earth was rendered statically (v0.7.6 — v0.8.4). Now the epoch
// reference for SubObserverLongitudeDeg ("Earth at sim-time-zero
// looks the same as it did pre-rotation"). v0.8.5+ threads sim-time
// rotation through the lon0 parameter; this constant is just the
// epoch offset.
const EarthCenterLonEpoch = -30.0

// continentEllipse approximates a land mass as a lat/lon-axis-aligned
// ellipse. v0.7.6+: continents are decomposed into multiple ellipses
// so shapes read as recognisable rather than amorphous blobs. Color
// lets each ellipse pick land / desert / ice independently.
type continentEllipse struct {
	lat, lon float64        // ellipse center, degrees
	aLat     float64        // semi-axis along latitude, degrees
	aLon     float64        // semi-axis along longitude, degrees
	color    lipgloss.Color // fill color (land / desert / ice / etc.)
}

// earthContinents (the v0.7.6 ellipse-table approximation) was
// retired in v0.8.5.7's grid-rasteriser pass — the polygon list
// in earth_grid.go produces a recognisable continental outline at
// the rendering resolution and is the new source of truth for
// land / desert / ice classification.

func inEllipse(lat, lon float64, c continentEllipse) bool {
	dlat := lat - c.lat
	dlon := lon - c.lon
	// Wrap dlon to (-180, 180] so a continent straddling the
	// dateline (none today, but cheap to handle) reads correctly.
	for dlon > 180 {
		dlon -= 360
	}
	for dlon < -180 {
		dlon += 360
	}
	return (dlat/c.aLat)*(dlat/c.aLat)+(dlon/c.aLon)*(dlon/c.aLon) < 1.0
}

// TextureFor returns the per-pixel texture function for the given
// body, or nil if the body should render as a solid disk (small
// radius, unsupported body). The dispatch hook for body-specific
// surface rendering — Mars caps, Jupiter banding, Saturn cloud
// bands plug in via additional cases here.
//
// v0.8.5.7+ takes the full sub-observer point (subLatDeg,
// subLonDeg) and bakes it into the returned closure, so the
// canvas painter calls a 3-arg BodyTexture without threading view
// + sim time through each pixel. Callers should compute the
// sub-observer point via SubObserverPointDeg(b, simTime, camDir)
// once per body per frame.
//
// v0.9.6+ takes an optional light: when non-nil and the body is not
// the Sun, every pixel is darkened by light.FactorAt to paint the
// day/night terminator (+ eclipse dimming). nil disables shading and
// is the back-compat path (e.g. BodyHasTexture). The Sun is always
// exempt — it is the light source and keeps its own limb darkening.
//
// v0.11.2+ (ADR 0003): adds (screenUpX, screenUpY) — the canvas-frame
// unit vector in the direction body-local-north at the sub-observer
// projects on screen. Caller computes it once per body per frame
// from BodyRotationAxisWorld, the canvas basis, and camDir; for the
// pre-v0.11.2 "north is canvas-up" assumption pass (0, 1).
func TextureFor(b bodies.CelestialBody, pxRadius int, subLatDeg, subLonDeg, screenUpX, screenUpY float64, light *SolarLight) BodyTexture {
	if pxRadius < BodyTextureMinRadius {
		return nil
	}
	ct := compileBodyTexture(b)
	if ct == nil {
		return nil
	}
	// Stars are the light source — exempt from day/night shading. The
	// hardcoded "sun" stays; a data-driven body declaring a star kind
	// (ADR 0024 PR3, e.g. Lumen) is exempt the same way.
	isStar := b.ID == "sun" || (b.Texture != nil && b.Texture.Star != nil)
	if isStar || light == nil {
		return func(dx, dy, r int) lipgloss.Color {
			return ct.colorAt(dx, dy, r, subLatDeg, subLonDeg, screenUpX, screenUpY)
		}
	}
	// One projection a pixel serves the surface colour and the light (#1118).
	proj := newPixelProj(subLatDeg, subLonDeg, screenUpX, screenUpY)
	sun := light.sun()
	var last lipgloss.Color
	pat := newGroundPattern(ct, b.RadiusMeters(), light)
	if pat != nil {
		pat.fade = true // the map hides clouds close in
	}
	if pat != nil && pat.adds(b.RadiusMeters()/float64(pxRadius)) {
		mPerDot := b.RadiusMeters() / float64(pxRadius)
		var bl *blocks
		return func(dx, dy, r int) lipgloss.Color {
			if r < 1 {
				r = 1
			}
			x, y, z := proj.bodyVec(float64(dx), float64(dy), r)
			lat, lon, ok := bodyVecToLatLon(x, y, z)
			c := ct.surfaceAt(lat, lon, ok, dx, dy, r)
			class := pat.classOf(c)
			if class < 0 {
				last = shadeReuse(c, sun.factor(lat, lon, ok), last)
				return last
			}
			if bl == nil {
				bl = new(blocks)
			}
			d := bl.get(dx>>1, dy>>1, func() detail {
				x, y, z := proj.bodyVec(float64(dx&^1), float64(dy&^1), r)
				lat, lon, ok := bodyVecToLatLon(x, y, z)
				return pat.sample(x, y, z, lat, lon, mPerDot, sun.factor(lat, lon, ok))
			})
			return pat.tone(c, class, d)
		}
	}
	return func(dx, dy, r int) lipgloss.Color {
		lat, lon, ok := proj.latLon(dx, dy, r)
		last = shadeReuse(ct.surfaceAt(lat, lon, ok, dx, dy, r), sun.factor(lat, lon, ok), last)
		return last
	}
}

// SurfaceShader colours body b's ground by place, for a camera that is not
// looking at a disk: n is the unit vector in the world frame from the body's
// middle to the point. The same surface and light as DiskShader, without the
// haze on the disk's edge. mPerDot is how much ground the dot covers, for the
// ground pattern's finest wave.
func SurfaceShader(b bodies.CelestialBody, simTime time.Time, light *SolarLight) func(n Vec3, mPerDot float64) lipgloss.Color {
	ct := compileBodyTexture(b)
	if light == nil || ct != nil && ct.star != nil {
		return func(Vec3, float64) lipgloss.Color { return ColorFor(b) }
	}
	pat := newGroundPattern(ct, b.RadiusMeters(), light)
	ax, ay, az := BodyAxesWorld(b, simTime)
	lat, lon := light.SubSolarLatDeg*math.Pi/180, light.SubSolarLonDeg*math.Pi/180
	toSun := add(add(scale(ax, math.Cos(lat)*math.Cos(lon)), scale(ay, math.Cos(lat)*math.Sin(lon))), scale(az, math.Sin(lat)))
	sun := light.sun()
	base := ColorFor(b)
	var last lipgloss.Color
	return func(n Vec3, mPerDot float64) lipgloss.Color {
		c, lit := base, sun.at(dot(n, toSun))
		if ct != nil {
			x, y, z := dot(n, ax), dot(n, ay), dot(n, az)
			lat, lon, ok := bodyVecToLatLon(x, y, z)
			c = ct.surfaceAt(lat, lon, ok, 0, 0, 1)
			if pat != nil {
				if p, ok := pat.color(c, x, y, z, lat, lon, mPerDot, lit); ok {
					return p
				}
			}
		}
		last = shadeReuse(c, lit, last)
		return last
	}
}

// compileBodyTexture is the body's surface data ready to shade, nil when it
// has none.
//
// ADR 0024: textures are fully data-driven. A body carrying a Texture
// spec (every textured body in the embedded catalog, plus user
// overlays) is rendered by the generic engine; bodies with no spec
// render as a flat solid disk. The pre-0024 hardcoded `switch b.ID`
// dispatch to per-body Go shaders was retired in PR4.
func compileBodyTexture(b bodies.CelestialBody) *compiledTexture {
	if b.Texture == nil {
		return nil
	}
	ct := compileTexture(b.Texture, b.Color)
	if !ct.hasLimbTint && b.Atmosphere != nil {
		// A body with air and no limbTint of its own (a user overlay) still
		// shows its air: the haze colour, on the same outer ring (#1077).
		ct.limbTint, ct.hasLimbTint = AtmosphereHazeColor(b), true
	}
	return ct
}

// BodyHasTexture reports whether TextureFor would return non-nil.
// Convenience wrapper for callers that just need the boolean
// (e.g. "should I suppress the body-identity glyph?"). The
// sub-observer point doesn't affect the gate, so the boolean form
// omits it.
func BodyHasTexture(b bodies.CelestialBody, pxRadius int) bool {
	return TextureFor(b, pxRadius, 0, 0, 0, 1, nil) != nil
}

// FlatLitMinRadius is the smallest disk radius, in dots, at which a body
// without surface texture is lit by the Sun (GM Q3, #591). Below it the disk
// is 5 to 13 pixels and shading cannot show.
const FlatLitMinRadius = 3

// DiskShader returns the per-pixel colour function for a body's disk, or nil
// when the disk is one flat colour. A body with surface data and a disk of
// BodyTextureMinRadius or more gets its texture (TextureFor). Any other
// non-star body, from FlatLitMinRadius up, gets its flat colour lit by the
// Sun like the textured ones, so a small moon reads as a sphere with a day
// side and a night side instead of a coin. light nil, a star, and tiny disks
// return nil: the caller fills them flat. litFlat says the disk is drawn at
// the body's true size: a disk drawn bigger than true (a gas giant's 4-dot
// icon at the whole-system view) is a marker for the body, not a sphere, and
// stays flat.
func DiskShader(b bodies.CelestialBody, pxRadius int, subLatDeg, subLonDeg, screenUpX, screenUpY float64, light *SolarLight, litFlat bool) BodyTexture {
	if tex := TextureFor(b, pxRadius, subLatDeg, subLonDeg, screenUpX, screenUpY, light); tex != nil {
		return tex
	}
	isStar := b.ID == "sun" || b.BodyType == "Star" || (b.Texture != nil && b.Texture.Star != nil)
	if light == nil || isStar || !litFlat || pxRadius < FlatLitMinRadius {
		return nil
	}
	base := ColorFor(b)
	haze := AtmosphereHazeColor(b)
	if b.Texture != nil && b.Texture.LimbTint != "" && b.Atmosphere != nil {
		haze = lipgloss.Color(b.Texture.LimbTint)
	}
	proj := newPixelProj(subLatDeg, subLonDeg, screenUpX, screenUpY)
	sun := light.sun()
	var last lipgloss.Color
	return func(dx, dy, r int) lipgloss.Color {
		c := base
		// A small disk with air keeps its haze on the edge (#1077).
		if haze != "" && inLimbRing(dx, dy, r) {
			c = haze
		}
		last = shadeReuse(c, sun.factor(proj.latLon(dx, dy, r)), last)
		return last
	}
}
