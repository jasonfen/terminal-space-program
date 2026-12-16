package render

import (
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// center renders the disk-center pixel (dx=dy=0), which maps to the
// sub-observer point (subLat=subLon=0 → body lat/lon 0,0).
func centerColor(ct *compiledTexture) lipgloss.Color {
	return ct.colorAt(0, 0, 30, 0, 0, 0, 1)
}

func TestCompileTextureBaseFallback(t *testing.T) {
	// Empty base → falls back to the body Color passed to compile.
	ct := compileTexture(&bodies.Texture{}, "#445566")
	if got := centerColor(ct); got != lipgloss.Color("#445566") {
		t.Errorf("empty base: got %v, want body color #445566", got)
	}
	// Explicit base wins over body color.
	ct = compileTexture(&bodies.Texture{Base: "#112233"}, "#445566")
	if got := centerColor(ct); got != lipgloss.Color("#112233") {
		t.Errorf("explicit base: got %v, want #112233", got)
	}
}

func TestColorAtContinentFill(t *testing.T) {
	// A continent ellipse centered on the sub-observer point colors the
	// center pixel; a pixel well outside it keeps the base.
	ct := compileTexture(&bodies.Texture{
		Base:       "#101010",
		Continents: []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 20, LonR: 20, Color: "#20A020"}},
	}, "")
	if got := centerColor(ct); got != lipgloss.Color("#20A020") {
		t.Errorf("center inside continent: got %v, want #20A020", got)
	}
	// Pixel near the limb (far from lat/lon 0) should be base.
	if got := ct.colorAt(28, 0, 30, 0, 0, 0, 1); got != lipgloss.Color("#101010") {
		t.Errorf("limb pixel: got %v, want base #101010", got)
	}
}

func TestColorAtBandLookup(t *testing.T) {
	ct := compileTexture(&bodies.Texture{
		Base:  "#000000",
		Bands: []bodies.TextureBand{{LatMin: -10, LatMax: 10, Color: "#D7B98C"}},
	}, "")
	// Center is lat 0 → inside the equatorial band.
	if got := centerColor(ct); got != lipgloss.Color("#D7B98C") {
		t.Errorf("equatorial band: got %v, want #D7B98C", got)
	}
}

func TestColorAtCraterRim(t *testing.T) {
	// A crater with a rim: center pixel is the floor, a pixel in the
	// outer ring is the rim.
	ct := compileTexture(&bodies.Texture{
		Base:    "#202020",
		Craters: []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 30, LonR: 30, Color: "#404040", Rim: "#F0F0F0"}},
	}, "")
	if got := centerColor(ct); got != lipgloss.Color("#404040") {
		t.Errorf("crater floor: got %v, want #404040", got)
	}
	// A pixel offset toward the rim: dx chosen so the projected lat/lon
	// lands in the rim band (rr > craterRimInner) but still inside.
	got := ct.colorAt(0, 12, 30, 0, 0, 0, 1)
	if got != lipgloss.Color("#F0F0F0") {
		t.Errorf("crater rim: got %v, want rim #F0F0F0", got)
	}
}

func TestColorAtCraterDefaultBright(t *testing.T) {
	// Crater with neither color nor rim falls back to the bright default
	// so it stays visible.
	ct := compileTexture(&bodies.Texture{
		Base:    "#202020",
		Craters: []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 10, LonR: 10, Rays: true}},
	}, "")
	if got := centerColor(ct); got != craterDefaultBright {
		t.Errorf("rayed crater default: got %v, want %v", got, craterDefaultBright)
	}
}

// TestColorAtResolutionOrder confirms craters paint over continents,
// which paint over bands, which paint over base — all at the center.
func TestColorAtResolutionOrder(t *testing.T) {
	ct := compileTexture(&bodies.Texture{
		Base:       "#000000",
		Bands:      []bodies.TextureBand{{LatMin: -90, LatMax: 90, Color: "#111111"}},
		Continents: []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 50, LonR: 50, Color: "#222222"}},
		Craters:    []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 50, LonR: 50, Color: "#333333"}},
	}, "")
	if got := centerColor(ct); got != lipgloss.Color("#333333") {
		t.Errorf("resolution order: got %v, want crater #333333 on top", got)
	}
}

func TestCompileTextureDropsZeroRadius(t *testing.T) {
	ct := compileTexture(&bodies.Texture{
		Continents: []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 0, LonR: 5, Color: "#fff"}},
		Spots:      []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 5, LonR: 0, Color: "#fff"}},
	}, "#202020")
	if len(ct.continents) != 0 {
		t.Errorf("zero-latR continent not dropped: %d", len(ct.continents))
	}
	if len(ct.spots) != 0 {
		t.Errorf("zero-lonR spot not dropped: %d", len(ct.spots))
	}
}

func TestColorAtMask(t *testing.T) {
	// A mask region (a big polygon around lat/lon 0) colors the center;
	// outside it stays base.
	ct := compileTexture(&bodies.Texture{
		Base: "#1F5C82",
		Mask: &bodies.TextureMask{
			Biomes: map[string]string{"land": "#4E7A3A"},
			Polys: []bodies.TextureRegion{{
				Kind: "land",
				Vertices: []bodies.LatLonPair{
					{Lat: -20, Lon: -20}, {Lat: 20, Lon: -20},
					{Lat: 20, Lon: 20}, {Lat: -20, Lon: 20},
				},
			}},
		},
	}, "")
	if got := centerColor(ct); got != lipgloss.Color("#4E7A3A") {
		t.Errorf("center inside mask poly: got %v, want land #4E7A3A", got)
	}
	// Pixel projecting to a far longitude (outside the ±20 poly) → base.
	if got := ct.colorAt(20, 0, 30, 0, 0, 0, 1); got != lipgloss.Color("#1F5C82") {
		t.Errorf("pixel outside mask poly: got %v, want base #1F5C82", got)
	}
}

func TestColorAtLimbTint(t *testing.T) {
	ct := compileTexture(&bodies.Texture{Base: "#101010", LimbTint: "#9DC8FF"}, "")
	// Center is well inside → base.
	if got := centerColor(ct); got != lipgloss.Color("#101010") {
		t.Errorf("center: got %v, want base", got)
	}
	// A near-limb pixel (r2 = 0.946 > limbTintThreshold) → tint.
	if got := ct.colorAt(23, 4, 24, 0, 0, 0, 1); got != lipgloss.Color("#9DC8FF") {
		t.Errorf("limb pixel: got %v, want limb tint #9DC8FF", got)
	}
}

func TestStarConcentricBands(t *testing.T) {
	ct := compileTexture(&bodies.Texture{
		Star: &bodies.TextureStar{Core: "#FFF0C0", Surface: "#FFD27F", Limb: "#E89030"},
	}, "")
	if ct.star == nil {
		t.Fatal("star not compiled")
	}
	// Center → core; mid-disk → surface (no granulation); limb → limb.
	if got := ct.colorAt(0, 0, 24, 0, 0, 0, 1); got != lipgloss.Color("#FFF0C0") {
		t.Errorf("core: got %v, want #FFF0C0", got)
	}
	if got := ct.colorAt(0, 18, 24, 0, 0, 0, 1); got != lipgloss.Color("#FFD27F") {
		t.Errorf("surface (r2~0.56): got %v, want #FFD27F", got)
	}
	if got := ct.colorAt(0, 23, 24, 0, 0, 0, 1); got != lipgloss.Color("#E89030") {
		t.Errorf("limb (r2~0.92): got %v, want #E89030", got)
	}
}

func TestStarGranulationDeterministic(t *testing.T) {
	star := &bodies.TextureStar{Surface: "#FFD27F", Granulation: 0.2, Seed: 7}
	a := compileTexture(&bodies.Texture{Star: star}, "")
	b := compileTexture(&bodies.Texture{Star: star}, "")
	// Same seed → identical surface pixel (granulation is reproducible).
	pa := a.colorAt(2, 17, 24, 0, 0, 0, 1)
	pb := b.colorAt(2, 17, 24, 0, 0, 0, 1)
	if pa != pb {
		t.Errorf("granulation not deterministic: %v vs %v", pa, pb)
	}
}

func TestStarExemptFromShading(t *testing.T) {
	// A body declaring a star kind must not be day/night shaded even
	// when a light is supplied — it is the light source.
	b := bodies.CelestialBody{
		ID:      "lumen",
		Color:   "#FFD27F",
		Texture: &bodies.Texture{Star: &bodies.TextureStar{Core: "#FFF0C0", Surface: "#FFD27F", Limb: "#E89030"}},
	}
	light := &SolarLight{} // any non-nil light
	tex := TextureFor(b, 24, 0, 0, 0, 1, light)
	if tex == nil {
		t.Fatal("nil texture for star body")
	}
	// Core pixel should be the raw core color, not a Shade()-darkened one.
	if got := tex(0, 0, 24); got != lipgloss.Color("#FFF0C0") {
		t.Errorf("star core shaded: got %v, want raw #FFF0C0", got)
	}
}

// TestBodyTextureBaseUsesEngine confirms the unlit TextureFor fallthrough
// routes a body carrying a Texture spec through the generic engine
// (a non-Sol ID that would otherwise return nil).
func TestBodyTextureBaseUsesEngine(t *testing.T) {
	b := bodies.CelestialBody{
		ID:    "kern",
		Color: "#5C8C4A",
		Texture: &bodies.Texture{
			Base:       "#1F5F94",
			Continents: []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 30, LonR: 30, Color: "#5C8C4A"}},
		},
	}
	tex := TextureFor(b, BodyTextureMinRadius, 0, 0, 0, 1, nil)
	if tex == nil {
		t.Fatal("TextureFor returned nil for a body with a Texture spec")
	}
	if got := tex(0, 0, 30); got != lipgloss.Color("#5C8C4A") {
		t.Errorf("engine center: got %v, want continent #5C8C4A", got)
	}
	// A body without a texture and an unknown ID still returns nil.
	if TextureFor(bodies.CelestialBody{ID: "kern"}, BodyTextureMinRadius, 0, 0, 0, 1, nil) != nil {
		t.Error("untextured unknown body should return nil")
	}
}

// #1077: a body with air and no limbTint of its own (a user overlay) still
// shows its air, in the atmosphere's colour; an airless one does not.
func TestBodyWithAirAndNoLimbTintGetsTheAtmosphereHaze(t *testing.T) {
	air := bodyWithAtm("#9DC8FF")
	air.Texture = &bodies.Texture{Base: "#101010"}
	px := TextureFor(air, BodyTextureMinRadius, 0, 0, 0, 1, nil)
	if got := px(23, 4, 24); got != lipgloss.Color("#9DC8FF") {
		t.Errorf("limb of a body with air and no tint: got %v, want its atmosphere colour", got)
	}
	if got := px(0, 0, 24); got != lipgloss.Color("#101010") {
		t.Errorf("centre: got %v, want base", got)
	}
	// The ring starts between 23 and 24 of a 25 dot radius (0.92 of r squared).
	if inLimbRing(23, 0, 25) || !inLimbRing(24, 0, 25) {
		t.Error("the haze ring moved: 23/25 must be body, 24/25 must be haze")
	}
	moon := bodyAirless()
	moon.Texture = &bodies.Texture{Base: "#101010"}
	if got := TextureFor(moon, BodyTextureMinRadius, 0, 0, 0, 1, nil)(23, 4, 24); got != lipgloss.Color("#101010") {
		t.Errorf("airless limb: got %v, want base", got)
	}
}

// A small disk (3 dots up, below the textured size) with air keeps haze on its edge.
func TestSmallDiskWithAirKeepsItsHaze(t *testing.T) {
	b := bodyWithAtm("#9DC8FF")
	px := DiskShader(b, FlatLitMinRadius, 0, 0, 0, 1, &SolarLight{EclipseFactor: 1}, true)
	if px == nil {
		t.Fatal("no shader for a lit small disk")
	}
	light := &SolarLight{EclipseFactor: 1}
	r := FlatLitMinRadius
	if got, want := px(r, 0, r), Shade("#9DC8FF", light.FactorAt(r, 0, r, 0, 0, 0, 1)); got != want {
		t.Errorf("small disk edge %v, want the shaded haze %v", got, want)
	}
	if got, want := px(0, 0, r), Shade(ColorFor(b), light.FactorAt(0, 0, r, 0, 0, 0, 1)); got != want {
		t.Errorf("small disk centre %v, want the shaded body colour %v", got, want)
	}
}

// #1077: the haze is the map's only air mark, so it has to be one continuous
// edge at every size a disk is drawn: every in-disk pixel with a neighbour
// outside the disk (the boundary) carries the body's haze before shading, for
// every shipped body with air, flat disks (3, 6, 11) and textured ones alike.
func TestEveryAirBodyHasHazeOnEveryEdgePixelAtEverySize(t *testing.T) {
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	light := &SolarLight{EclipseFactor: 1}
	checked := 0
	for _, sys := range systems {
		for _, b := range sys.Bodies {
			if b.Atmosphere == nil {
				continue
			}
			for _, r := range []int{3, 6, 11, 12, 20, 40} {
				px := DiskShader(b, r, 0, 0, 0, 1, light, true)
				if px == nil {
					t.Fatalf("%s r=%d: no shader", b.ID, r)
				}
				in := func(x, y int) bool { return x*x+y*y <= r*r }
				for y := -r; y <= r; y++ {
					for x := -r; x <= r; x++ {
						if !in(x, y) || (in(x+1, y) && in(x-1, y) && in(x, y+1) && in(x, y-1)) {
							continue
						}
						checked++
						want := Shade(lipgloss.Color(b.Texture.LimbTint), light.FactorAt(x, y, r, 0, 0, 0, 1))
						if got := px(x, y, r); got != want {
							t.Fatalf("%s r=%d edge pixel (%d,%d): %v, want the shaded haze %v", b.ID, r, x, y, got, want)
						}
					}
				}
			}
		}
	}
	if checked < 1000 {
		t.Fatalf("only %d edge pixels checked: the check is not looking", checked)
	}
}

// The ring a large disk has is unchanged: from r = 25 up (0.04 r is a pixel
// or more) it is exactly the pixels past 0.92 of r squared; at 24 and below it
// is that plus whatever the one-pixel floor adds, never less.
func TestLimbRingIsUnchangedOnLargeDisks(t *testing.T) {
	count := func(r int, f func(dx, dy, r int) bool) (n int) {
		for y := -r; y <= r; y++ {
			for x := -r; x <= r; x++ {
				if x*x+y*y <= r*r && f(x, y, r) {
					n++
				}
			}
		}
		return n
	}
	old := func(dx, dy, r int) bool {
		nx, ny := float64(dx)/float64(r), float64(dy)/float64(r)
		return nx*nx+ny*ny > limbTintThreshold
	}
	for _, r := range []int{25, 26, 40, 100} {
		if got, want := count(r, inLimbRing), count(r, old); got != want {
			t.Errorf("r=%d: %d ring pixels, want the unchanged %d", r, got, want)
		}
	}
	for _, r := range []int{12, 20} {
		if got, was := count(r, inLimbRing), count(r, old); got <= was {
			t.Errorf("r=%d: %d ring pixels, want more than the old %d (the floor)", r, got, was)
		}
	}
	if got, was := count(24, inLimbRing), count(24, old); got < was { // 0.04 r is 0.98 px: the lattice gives the same pixels
		t.Errorf("r=24: %d ring pixels, fewer than the old %d", got, was)
	}
}

// Mars and Daemon had no haze before #1077; theirs has to read against the
// body's own lit colours. Measure: Euclidean RGB distance from the tint to every
// colour the texture paints (base, bands, features, biomes), threshold 55. The
// shipped values: Mars 60 (to its polar cap), Daemon 95.
func TestMarsAndDaemonHazeContrastsWithTheirLitColours(t *testing.T) {
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	const minDist = 55.0
	seen := 0
	for _, sys := range systems {
		for _, b := range sys.Bodies {
			if b.ID != "mars" && b.ID != "daemon" {
				continue
			}
			seen++
			tint := rgbOf(t, b.Texture.LimbTint)
			own := []string{b.Texture.Base}
			for _, x := range b.Texture.Bands {
				own = append(own, x.Color)
			}
			for _, list := range [][]bodies.TextureEllipse{b.Texture.Continents, b.Texture.Craters, b.Texture.Spots} {
				for _, e := range list {
					own = append(own, e.Color, e.Rim)
				}
			}
			if b.Texture.Mask != nil {
				for _, c := range b.Texture.Mask.Biomes {
					own = append(own, c)
				}
			}
			for _, c := range own {
				if c == "" {
					continue
				}
				o := rgbOf(t, c)
				if d := math.Sqrt(float64((tint[0]-o[0])*(tint[0]-o[0]) + (tint[1]-o[1])*(tint[1]-o[1]) + (tint[2]-o[2])*(tint[2]-o[2]))); d < minDist {
					t.Errorf("%s haze %s is %.0f from its own colour %s, want >= %.0f", b.ID, b.Texture.LimbTint, d, c, minDist)
				}
			}
		}
	}
	if seen != 2 {
		t.Fatalf("found %d of Mars and Daemon", seen)
	}
}

func rgbOf(t *testing.T, hex string) [3]int {
	t.Helper()
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err != nil {
		t.Fatalf("not a hex colour %q", hex)
	}
	return [3]int{r, g, b}
}

// ADR 0076 guards.

// textureFingerprint hashes the unlit colours of a body's disk over a fixed grid
// of pixels and four sub-observer views, so any change in how a body paints shows.
func textureFingerprint(b bodies.CelestialBody) string {
	h := fnv.New64a()
	const r = 20
	for _, v := range [][3]float64{{0, 0, 1}, {40, 100, 0.6}, {-60, -150, 0}, {85, 10, -1}} {
		tex := TextureFor(b, r, v[0], v[1], v[2], math.Sqrt(math.Max(0, 1-v[2]*v[2])), nil)
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				if dx*dx+dy*dy <= r*r {
					fmt.Fprint(h, string(tex(dx, dy, r)), ";")
				}
			}
		}
	}
	return fmt.Sprintf("%016x", h.Sum64())
}

// Every body except Earth, the Moon and Mars paints exactly as it did before maps,
// except Io, Europa, Ganymede and Callisto, redrawn on purpose (#1104, ADR 0075
// decision 3): their fingerprints are the redraw's.
func TestBodiesWithoutAMapPaintAsBefore(t *testing.T) {
	want := map[string]string{
		"Sol/sun": "8ae750da5bf99a7e",
		"Sol/jupiter": "17adaf9945e3907f",
		"Sol/saturn": "cb0717bfa8b4e89d",
		"Sol/uranus": "883ea9a915fd3546",
		"Sol/neptune": "31cd4d2176f15f9d",
		"Sol/io": "443f71bcca65f910",
		"Sol/europa": "38e9cc26edb4d0f4",
		"Sol/ganymede": "f9c696bbae7e722a",
		"Sol/callisto": "7677a0a344cb9457",
		"Lumen/lumen": "25e3ba16f3392cea",
		"Lumen/bit": "28d161957e86a37f",
		"Lumen/ember": "56760ad8eded84bb",
		"Lumen/kern": "ee535803156ae4f8",
		"Lumen/rust": "4c8ee6be393c6ad9",
		"Lumen/dash": "f32be647ab664133",
		"Lumen/daemon": "decaaf490b0a4fe6",
		"Lumen/cache": "d7a6301023d6aab3",
		"Lumen/cursor": "60b67ef0f69ad73e",
		"Lumen/glyph": "269a7316e00fc577",
		"Lumen/mote": "660e16d44298dbe1",
		"Lumen/flag": "22e84958e16828b6",
		"Lumen/shell": "2ae5352b55c4c635",
		"Lumen/pipe": "462b6af02ada7c47",
		"Lumen/fork": "3f8e7f64327c2ca8",
		"Lumen/byte": "36b962f57bf6c2f0",
		"Lumen/nib": "15bba7b1608bf8fa",
	}
	// amd64 CI paints these bodies with a different fingerprint than arm64
	// (float rounding on a boundary pixel), so each architecture's value is pinned.
	amd64 := map[string]string{
		"Lumen/lumen": "97b5130645509e8c",
	}
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, s := range systems {
		for _, b := range s.Bodies {
			if b.Texture == nil || b.Texture.Map != "" {
				continue
			}
			w, ok := want[s.Name+"/"+b.ID]
			if !ok {
				t.Errorf("%s/%s: textured body with no golden fingerprint", s.Name, b.ID)
				continue
			}
			seen++
			if got := textureFingerprint(b); got != w && got != amd64[s.Name+"/"+b.ID] {
				t.Errorf("%s/%s: paints differently from before maps: fingerprint %s, want %s", s.Name, b.ID, got, w)
			}
		}
	}
	if seen != len(want) {
		t.Errorf("checked %d bodies, golden table has %d", seen, len(want))
	}
}

// A body with a map paints the map's colour at a known place: the disk centre is
// the sub-observer point, so (lat, lon) is chosen by the view.
func TestMapBodiesPaintTheMapAtKnownPlaces(t *testing.T) {
	const (
		ocean, land, desert, ice = "#1F5F94", "#5C8C4A", "#C8A06A", "#E5EEF6"
		mare, highland           = "#4A4A55", "#BFB8AA"
	)
	for _, c := range []struct {
		body     string
		lat, lon float64
		want     string
		what     string
	}{
		{"earth", 0, -150, ocean, "mid Pacific"},
		{"earth", 0, 20, land, "Congo basin"},
		{"earth", 25, 15, desert, "Sahara"},
		{"earth", 40, -100, land, "US plains"},
		{"earth", -85, 0, ice, "Antarctica"},
		{"earth", 75, -40, ice, "Greenland"},
		{"moon", 8, 31, mare, "Mare Tranquillitatis"},
		{"moon", 0, 180, highland, "far side"},
		{"mars", 0, -150, "#B7553A", "Mars mid tone"},
	} {
		b := solCatalogBody(t, c.body)
		ct := compileTexture(b.Texture, b.Color)
		got := ct.colorAt(0, 0, 30, c.lat, c.lon, 0, 1)
		if got != lipgloss.Color(c.want) {
			t.Errorf("%s at %g,%g (%s): got %v, want %s", c.body, c.lat, c.lon, c.what, got, c.want)
		}
	}
}

// mapAt edges: longitude wraps at the date line, latitude clamps at the poles,
// and a texel boundary belongs to the texel on its east and south side.
func TestMapAtEdges(t *testing.T) {
	pal := color.Palette{color.RGBA{1, 0, 0, 255}, color.RGBA{2, 0, 0, 255}, color.RGBA{3, 0, 0, 255}, color.RGBA{4, 0, 0, 255}}
	img := image.NewPaletted(image.Rect(0, 0, 4, 2), pal)
	for i := range img.Pix { // row 0: 0 1 2 3, row 1: 3 2 1 0
		img.Pix[i] = uint8(i%4) ^ uint8(3*(i/4))
	}
	ct := compileTexture(&bodies.Texture{Map: "t.png", MapImg: img}, "")
	for _, c := range []struct {
		lat, lon float64
		want     uint8
	}{
		{90, -180, 1}, {90, 180, 1}, {-90, -180, 4}, {-90, 180, 4},
		{45, -90, 2}, {45, -90.001, 1}, {45, 179.999, 4}, {0, 0, 2}, {0.001, 0, 3}, {-0.001, 0, 2},
	} {
		got := ct.mapAt(c.lat, c.lon)
		want := lipgloss.Color(fmt.Sprintf("#%02X0000", c.want))
		if got != want {
			t.Errorf("mapAt(%g, %g) = %v, want %v", c.lat, c.lon, got, want)
		}
	}
}
