package render

import (
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// channelSum parses "#RRGGBB" and returns R+G+B (0..765). Test-only
// brightness proxy for "is this color darker".
func channelSum(t *testing.T, c lipgloss.Color) int {
	t.Helper()
	s := string(c)
	if len(s) != 7 || s[0] != '#' {
		t.Fatalf("not a hex color: %q", s)
	}
	r, _ := strconv.ParseUint(s[1:3], 16, 8)
	g, _ := strconv.ParseUint(s[3:5], 16, 8)
	b, _ := strconv.ParseUint(s[5:7], 16, 8)
	return int(r) + int(g) + int(b)
}

func TestShade(t *testing.T) {
	cases := []struct {
		in   lipgloss.Color
		f    float64
		want lipgloss.Color
	}{
		{"#808080", 0.5, "#404040"},
		{"#FFFFFF", 1, "#FFFFFF"},
		{"#ABCDEF", 0, "#000000"},
		{"#80FF40", 2, "#80FF40"},   // f clamped to 1 → identity
		{"#102030", -1, "#000000"},  // f clamped to 0
		{"red", 0.5, "red"},         // non-hex → unchanged
		{"#GGGGGG", 0.5, "#GGGGGG"}, // malformed hex → unchanged
		{"#FFF", 0.5, "#FFF"},       // wrong length → unchanged
	}
	for _, tc := range cases {
		if got := Shade(tc.in, tc.f); got != tc.want {
			t.Errorf("Shade(%q, %v) = %q, want %q", tc.in, tc.f, got, tc.want)
		}
	}
}

func TestSolarLightSubSolarFull(t *testing.T) {
	// Camera and Sun both looking at (lat0, lon0); the disk-center
	// pixel is the sub-solar point → full illumination (factor 1).
	l := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 0}
	got := l.FactorAt(0, 0, 32, 0, 0, 0, 1)
	if math.Abs(got-1) > 1e-6 {
		t.Errorf("sub-solar pixel factor = %v, want 1", got)
	}
}

func TestSolarLightAntiSolarFloor(t *testing.T) {
	// Sun on the far side (sub-solar lon 180°); the camera-center
	// pixel is the anti-solar point → night floor.
	l := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 180}
	got := l.FactorAt(0, 0, 32, 0, 0, 0, 1)
	if math.Abs(got-nightFloor) > 1e-6 {
		t.Errorf("anti-solar pixel factor = %v, want nightFloor %v", got, nightFloor)
	}
}

// ADR 0075: the solid looks carry their own, darker floor; the zero value is
// the dots floor. Both ends of the same geometry in one test.
func TestSolarLightNightFloorPerLook(t *testing.T) {
	dots := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 180}
	solid := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 180, NightFloor: NightFloorSolid}
	if got := dots.FactorAt(0, 0, 32, 0, 0, 0, 1); math.Abs(got-0.40) > 1e-6 {
		t.Errorf("dots night factor = %v, want 0.40", got)
	}
	if got := solid.FactorAt(0, 0, 32, 0, 0, 0, 1); math.Abs(got-0.20) > 1e-6 {
		t.Errorf("solid night factor = %v, want 0.20", got)
	}
	// Sub-solar pixel is full light under either floor (equal case).
	day := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 0, NightFloor: NightFloorSolid}
	if got := day.FactorAt(0, 0, 32, 0, 0, 0, 1); math.Abs(got-1) > 1e-6 {
		t.Errorf("solid sub-solar factor = %v, want 1", got)
	}
}

// The Sun's latitude counts (#1118): every case above has it over the equator.
// The disk centre is the point under the camera, so the Sun's height there is
// plain arithmetic: 90 degrees less the angle between the two latitudes.
func TestSolarLightUsesTheSunsLatitude(t *testing.T) {
	mid := nightFloor + (1-nightFloor)*0.5 // on the terminator exactly
	for _, tc := range []struct{ sunLat, camLat, want float64 }{
		{60, -30, mid}, {-60, 30, mid}, {20, -70, mid},
		{60, 60, 1}, {60, -60, nightFloor}, {-60, 60, nightFloor},
	} {
		l := &SolarLight{SubSolarLatDeg: tc.sunLat, SubSolarLonDeg: 40}
		if got := l.FactorAt(0, 0, 3000, tc.camLat, 40, 0, 1); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("sun over %v, camera over %v: factor %v, want %v", tc.sunLat, tc.camLat, got, tc.want)
		}
	}
}

func TestSolarLightTerminatorMonotonic(t *testing.T) {
	// Sub-solar at the +x limb (lon 90°). Sweeping dx from −r..+r at
	// dy=0 walks lon −90°..+90°, i.e. night → day. Factor must be
	// monotonically non-decreasing — catches sign flips / mirrored
	// terminators.
	const r = 32
	l := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 90}
	prev := -1.0
	for dx := -r; dx <= r; dx++ {
		f := l.FactorAt(dx, 0, r, 0, 0, 0, 1)
		if f < prev-1e-9 {
			t.Fatalf("factor not monotonic at dx=%d: %v < prev %v", dx, f, prev)
		}
		prev = f
	}
}

func TestSolarLightFactorRange(t *testing.T) {
	const r = 32
	l := &SolarLight{SubSolarLatDeg: 12, SubSolarLonDeg: -47, EclipseFactor: 1}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 500; i++ {
		dx := rng.Intn(2*r+1) - r
		dy := rng.Intn(2*r+1) - r
		if dx*dx+dy*dy > r*r {
			continue
		}
		f := l.FactorAt(dx, dy, r, 0, 0, 0, 1)
		if f < umbraFloor-1e-9 || f > 1+1e-9 {
			t.Fatalf("factor out of [%v,1] at (%d,%d): %v", umbraFloor, dx, dy, f)
		}
	}
}

func TestSolarLightEclipseMultiplies(t *testing.T) {
	// A non-trivial eclipse factor must pull every pixel at or below
	// its no-eclipse value (clamped to umbraFloor).
	const r = 32
	lit := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 0, EclipseFactor: 1}
	ecl := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 0, EclipseFactor: 0.1}
	for _, dx := range []int{-20, -8, 0, 8, 20} {
		a := lit.FactorAt(dx, 0, r, 0, 0, 0, 1)
		b := ecl.FactorAt(dx, 0, r, 0, 0, 0, 1)
		if b > a+1e-9 {
			t.Errorf("eclipsed factor %v > lit %v at dx=%d", b, a, dx)
		}
		if b < umbraFloor-1e-9 {
			t.Errorf("eclipsed factor %v below umbraFloor at dx=%d", b, dx)
		}
	}
}

// litTestBody is a minimal textured world (base + one continent) for
// exercising the day/night shading wrapper independent of any specific
// catalog body (ADR 0024 PR4).
func litTestBody() bodies.CelestialBody {
	return bodies.CelestialBody{
		ID:    "litworld",
		Color: "#4080C0",
		Texture: &bodies.Texture{
			Base:       "#4080C0",
			Continents: []bodies.TextureEllipse{{Lat: 0, Lon: 0, LatR: 40, LonR: 40, Color: "#40A040"}},
		},
	}
}

func TestTextureForShadesNightSide(t *testing.T) {
	body := litTestBody()
	const r = 32
	// Sub-solar on the far side → the camera-center pixel is night.
	light := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 180, EclipseFactor: 1}
	shaded := TextureFor(body, r, 0, 0, 0, 1, light)
	bare := TextureFor(body, r, 0, 0, 0, 1, nil)
	if shaded == nil || bare == nil {
		t.Fatal("texture nil")
	}
	got := shaded(0, 0, r)
	if channelSum(t, got) >= channelSum(t, bare(0, 0, r)) {
		t.Errorf("night-side pixel %q not darker than unshaded %q", got, bare(0, 0, r))
	}
}

func TestTextureForSunExempt(t *testing.T) {
	// A star-kind body is the light source — never shaded, even with a
	// near-total eclipse factor.
	sun := bodies.CelestialBody{ID: "sun", BodyType: "Star", Texture: &bodies.Texture{
		Star: &bodies.TextureStar{Core: "#FFF6C8", Surface: "#FFD050", Limb: "#E89020"},
	}}
	const r = 32
	light := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 180, EclipseFactor: 0.1}
	lit := TextureFor(sun, r, 0, 0, 0, 1, light)
	bare := TextureFor(sun, r, 0, 0, 0, 1, nil)
	if lit == nil || bare == nil {
		t.Fatal("sun texture nil")
	}
	for _, p := range [][2]int{{0, 0}, {8, -4}, {-10, 6}} {
		if got, want := lit(p[0], p[1], r), bare(p[0], p[1], r); got != want {
			t.Errorf("sun pixel (%d,%d) shaded: got %q want %q (should be exempt)", p[0], p[1], got, want)
		}
	}
}

func TestTextureForNilLightUnshaded(t *testing.T) {
	body := litTestBody()
	const r = 32
	nilTex := TextureFor(body, r, 0, 0, 0, 1, nil)
	// Full light with the sub-solar point at the disk center → factor 1
	// at center, so the center pixel equals the unshaded color.
	full := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 0, EclipseFactor: 1}
	litTex := TextureFor(body, r, 0, 0, 0, 1, full)
	if nilTex == nil || litTex == nil {
		t.Fatal("texture nil")
	}
	if got, want := litTex(0, 0, r), nilTex(0, 0, r); got != want {
		t.Errorf("sub-solar center pixel: got %q want unshaded %q", got, want)
	}
}

// The night side is a dim version of the body, not black (GM Q4, #591): at
// 18% an airless body's night half measured rgb(42,39,12) for Io and read as
// nothing on a black terminal. The floor is a number Jason chose, so the test
// states the number rather than the constant.
func TestNightSideStaysAboveFloor(t *testing.T) {
	night := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 180}
	if got := night.FactorAt(0, 0, 32, 0, 0, 0, 1); got < 0.40-1e-6 {
		t.Errorf("anti-solar pixel factor = %.3f, want at least 0.40", got)
	}
	// Positive control: the same light still reaches full day on the far side.
	day := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 0}
	if got := day.FactorAt(0, 0, 32, 0, 0, 0, 1); got < 0.999 {
		t.Fatalf("setup: sub-solar factor = %.3f, want 1", got)
	}
	// The eclipse floor stays darker than any night side.
	eclipsed := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 0, EclipseFactor: 0.1}
	if got := eclipsed.FactorAt(0, 0, 32, 0, 0, 0, 1); got > 0.15 {
		t.Errorf("a fully eclipsed pixel factor = %.3f, want the 10%% umbra floor (darker than night)", got)
	}
}

// Add caps each channel at 255 (the equal case included) and leaves bad input alone.
func TestAddSumsAndCaps(t *testing.T) {
	for _, c := range []struct{ a, b, want lipgloss.Color }{
		{"#6B8E4E", "#102030", "#7BAE7E"},
		{"#F0F0F0", "#0F1000", "#FFFFF0"}, // F0+0F is exactly FF; F0+10 caps
		{"#f0a0b0", "#010203", "#F1A2B3"},
		{"#6B8E4E", "#10203G", "#6B8E4E"},
		{"6B8E4E", "#102030", "6B8E4E"},
	} {
		if got := Add(c.a, c.b); got != c.want {
			t.Errorf("Add(%s, %s) = %s, want %s", c.a, c.b, got, c.want)
		}
	}
}

// shadeRef is Shade as it was before the by-hand hex path (strconv + fmt);
// the optimised Shade must return the same string for every input.
func shadeRef(c lipgloss.Color, f float64) lipgloss.Color {
	f = clampF(f, 0, 1)
	s := string(c)
	if len(s) != 7 || s[0] != '#' {
		return c
	}
	rv, errR := strconv.ParseUint(s[1:3], 16, 8)
	gv, errG := strconv.ParseUint(s[3:5], 16, 8)
	bv, errB := strconv.ParseUint(s[5:7], 16, 8)
	if errR != nil || errG != nil || errB != nil {
		return c
	}
	sc := func(v uint64) int {
		out := int(math.Round(float64(v) * f)) // int(NaN) is 0 on arm64, MinInt64 on amd64; both clamp to 0
		if out < 0 {
			out = 0
		} else if out > 255 {
			out = 255
		}
		return out
	}
	return lipgloss.Color(fmt.Sprintf("#%02X%02X%02X", sc(rv), sc(gv), sc(bv)))
}

func TestShadeMatchesReference(t *testing.T) {
	factors := []float64{0, 1, 0.5, 0.25, 0.123456, 0.999999, 0.5000001, 1e-9, 2, -1, math.NaN(), math.Inf(1), math.Inf(-1)}
	for i := 0; i < 1000; i++ {
		factors = append(factors, float64(i)/999)
	}
	hexd := "0123456789abcdefABCDEF"
	for v := 0; v < 256; v++ {
		for _, tpl := range []string{"#%02X%02X%02X", "#%02x%02x%02x", "#%02X%02x%02X"} {
			c := lipgloss.Color(fmt.Sprintf(tpl, v, 255-v, (v*7)%256))
			for _, f := range factors {
				if got, want := Shade(c, f), shadeRef(c, f); got != want {
					t.Fatalf("Shade(%q, %v) = %q, want %q", c, f, got, want)
				}
			}
		}
	}
	for _, c := range []lipgloss.Color{"", "#", "#12345", "#1234567", "123456", "#12345G", "#GG0000", "#12 456", "#+12345", "red", "#ﬀ1234"} {
		for _, f := range factors {
			if Shade(c, f) != shadeRef(c, f) {
				t.Fatalf("malformed %q f=%v: %q vs %q", c, f, Shade(c, f), shadeRef(c, f))
			}
		}
	}
	for _, a := range hexd {
		for _, b := range hexd {
			c := lipgloss.Color("#" + string(a) + string(b) + "8080")
			if Shade(c, 0.37) != shadeRef(c, 0.37) {
				t.Fatalf("digit pair %c%c differs", a, b)
			}
		}
	}
}

var shadeSink lipgloss.Color

// #1118: shadeReuse is Shade whatever colour it is offered to reuse, and it
// hands the offered string back, allocating nothing, exactly when that string
// is the answer; offered any other colour it must make a new one.
func TestShadeReuseIsShadeAndReusesOnlyTheAnswer(t *testing.T) {
	for _, c := range []lipgloss.Color{"#1F5F94", "#c8a06a", "#FFFFFF", "bad"} {
		for _, f := range []float64{0, 0.2, 0.5, 1} {
			want := Shade(c, f)
			for _, prev := range []lipgloss.Color{"", "#000000", want} {
				if got := shadeReuse(c, f, prev); got != want {
					t.Errorf("shadeReuse(%q, %v, %q) = %q, want Shade's %q", c, f, prev, got, want)
				}
			}
		}
	}
	answer := Shade("#1F5F94", 0.5)
	if n := testing.AllocsPerRun(200, func() { shadeSink = shadeReuse("#1F5F94", 0.5, answer) }); n != 0 {
		t.Errorf("offered the answer, shadeReuse allocated %v times a call, want 0", n)
	}
	if n := testing.AllocsPerRun(200, func() { shadeSink = shadeReuse("#1F5F94", 0.5, "#0F2F49") }); n != 1 {
		t.Errorf("offered another colour, shadeReuse allocated %v times a call, want 1 (the new string)", n)
	}
}
