package render

import (
	"math"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// brightness of a ground colour against its plain class colour.
func toneOf(t *testing.T, c, plain lipgloss.Color) float64 {
	t.Helper()
	sum := func(c lipgloss.Color) float64 {
		s := string(c)
		v := 0
		for i := 1; i < 7; i += 2 {
			v += int(hexVal[s[i]])<<4 | int(hexVal[s[i+1]])
		}
		return float64(v)
	}
	return sum(c) / sum(plain)
}

// Earth's ground pattern (ADR 0080 decision 6): it is there up close, on land
// more than on the sea, centred on the plain colour, never near black, and gone
// from 20 km a dot.
func TestGroundPatternUpClose(t *testing.T) {
	b := solCatalogBody(t, "earth")
	at := time.Date(2000, 3, 20, 17, 0, 0, 0, time.UTC) // noon at 75W, over the Cape and the Atlantic
	light := &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: -75, EclipseFactor: 1, Detail: true, NoClouds: true} // the pattern, not the weather
	ground := SurfaceShader(b, at, light)
	ct := compileBodyTexture(b)
	ax, ay, az := BodyAxesWorld(b, at)
	place := func(lat, lon float64) Vec3 {
		la, lo := lat*math.Pi/180, lon*math.Pi/180
		return add(add(scale(ax, math.Cos(la)*math.Cos(lo)), scale(ay, math.Cos(la)*math.Sin(lo))), scale(az, math.Sin(la)))
	}
	spread := func(lat, lon, mPerDot float64) (lo, hi, mean float64, class lipgloss.Color) {
		lo, hi = math.Inf(1), math.Inf(-1)
		la, laN := ct.mapAt(lat, lon), 0
		n := 0
		for i := range 40 {
			for j := range 40 {
				step := max(2e3, mPerDot) // 40 dots across, at least 80 km: the longest waves are 60 km
				p, q := lat+float64(i-20)*step/111e3, lon+float64(j-20)*step/111e3/math.Cos(lat*math.Pi/180)
				if ct.mapAt(p, q) != la {
					continue
				}
				laN++
				v := toneOf(t, ground(place(p, q), mPerDot), shadeReuse(la, 1, ""))
				lo, hi, mean, n = math.Min(lo, v), math.Max(hi, v), mean+v, n+1
			}
		}
		if laN < 400 {
			t.Fatalf("setup: only %d dots of one class at %v,%v", laN, lat, lon)
		}
		return lo, hi, mean / float64(n), la
	}
	for _, m := range []float64{7e3, 2e3, 200} { // 7 km a dot: the 200 km scale bar
		lo, hi, mean, land := spread(32.5, -84, m) // inland Georgia
		if land == ct.mapColors[0] {
			t.Fatal("setup: the land sample is sea")
		}
		slo, shi, smean, sea := spread(30, -60, m) // open Atlantic
		if sea != ct.mapColors[0] {
			t.Fatal("setup: the sea sample is land")
		}
		// The sea's grain (4%) is under one 3% brightness step up close, so only
		// land is sure to show it; the sea never varies more than half as much.
		if hi-lo < 0.08 || shi-slo >= (hi-lo)/2 {
			t.Errorf("%v m a dot: land spans %.2f to %.2f, sea %.2f to %.2f; want land patterned, the sea under half as much", m, lo, hi, slo, shi)
		}
		// A faint grain, never near black (Jason, 2026-12-21: "too much black in
		// it at zoom" at 0.55 / 0.16).
		if lo < 0.8 || slo < 0.93 {
			t.Errorf("%v m a dot: land darkens to %.2f, sea to %.2f of plain; want no darker than 0.80 and 0.93", m, lo, slo)
		}
		if math.Abs(mean-1) > 0.08 || math.Abs(smean-1) > 0.05 {
			t.Errorf("%v m a dot: land averages %.3f, sea %.3f of their plain colour; want about 1", m, mean, smean)
		}
	}
	// From 20 km a dot (the equal case) the ground is the plain shade, by day and
	// in dusk light, which falls between two of the pattern's brightness steps.
	dusk := SurfaceShader(b, at, &SolarLight{SubSolarLatDeg: 0, SubSolarLonDeg: 2.6, EclipseFactor: 1, Detail: true}) // the Sun 3 degrees up
	for _, m := range []float64{patternWaveM / 3, 1e6} {
		for _, g := range []func(Vec3, float64) lipgloss.Color{ground, dusk} {
			p := place(32.5, -84)
			if got, plain := g(p, m), g(p, math.Inf(1)); got != plain {
				t.Errorf("%v m a dot: %s, want the plain %s", m, got, plain)
			}
		}
	}
}

// Zooming in adds detail without a jump: the pattern moves little between two
// zooms 2% apart, at every zoom from the first wave down to the last.
func TestGroundPatternGrowsWithoutAJump(t *testing.T) {
	g := newGroundPattern(compileBodyTexture(solCatalogBody(t, "earth")), 6371e3, &SolarLight{Detail: true})
	x, y, z := normalize(Vec3{0.3, -0.7, 0.5}).X, normalize(Vec3{0.3, -0.7, 0.5}).Y, normalize(Vec3{0.3, -0.7, 0.5}).Z
	if v := g.value(x, y, z, patternWaveM/3); v != 0.5 {
		t.Fatalf("at 20 km a dot the pattern is %v, want 0.5 (plain)", v)
	}
	for m := patternWaveM / 3; m > 1; m /= 1.02 {
		if d := math.Abs(g.value(x, y, z, m) - g.value(x, y, z, m/1.02)); d > 0.03 {
			t.Fatalf("from %.0f to %.0f m a dot the pattern jumps by %.3f", m, m/1.02, d)
		}
	}
}
