package render

import (
	"math"
	"testing"
	"time"
)

// A wall lit by a low Sun is brighter than flat ground when it faces the Sun
// and darker when it faces away; flip the Sun and the two swap. At night and
// with relief off it is flat ground (ADR 0080 decision 8). The wall is the
// steepest east- or west-facing slope near the Moon's equator, read from the
// height map itself.
func TestReliefLightsTheWallFacingTheSun(t *testing.T) {
	b := solCatalogBody(t, "moon")
	img := b.Texture.ReliefImg
	if img == nil {
		t.Fatal("setup: the Moon has no relief")
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	rise := func(x, y int) int { return int(img.Pix[y*img.Stride+(x+1)%w]) - int(img.Pix[y*img.Stride+(x+w-1)%w]) }
	best, bx, by := 0, 0, 0
	for y := h/2 - h/12; y < h/2+h/12; y++ {
		for x := 0; x < w; x++ {
			if g := rise(x, y); max(g, -g) > best {
				best, bx, by = max(g, -g), x, y
			}
		}
	}
	lat, lon := 90-(float64(by)+0.5)*180/float64(h), (float64(bx)+0.5)*360/float64(w)-180
	faces := 1.0 // east, when the ground falls toward the east
	if rise(bx, by) > 0 {
		faces = -1
	}
	at := time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC)
	ax, ay, az := BodyAxesWorld(b, at)
	la, lo := lat*math.Pi/180, lon*math.Pi/180
	n := add(add(scale(ax, math.Cos(la)*math.Cos(lo)), scale(ay, math.Cos(la)*math.Sin(lo))), scale(az, math.Sin(la)))
	tone := func(sunLon float64, relief bool, off ...bool) float64 {
		c := string(SurfaceShader(b, at, &SolarLight{SubSolarLatDeg: lat, SubSolarLonDeg: sunLon, EclipseFactor: 1, NightFloor: NightFloorSolid, Detail: relief, NoRelief: len(off) > 0})(n, 100))
		return float64(int(hexVal[c[1]])<<4 | int(hexVal[c[2]]) + int(hexVal[c[3]])<<4 | int(hexVal[c[4]]) + int(hexVal[c[5]])<<4 | int(hexVal[c[6]]))
	}
	for _, low := range []float64{10, 30} { // the Sun's height
		toward, away := lon+faces*(90-low), lon-faces*(90-low)
		flatT, flatA := tone(toward, false), tone(away, false)
		if lit, dark := tone(toward, true), tone(away, true); lit <= flatT || dark >= flatA {
			t.Errorf("Sun %v deg up: the wall at %.1f, %.1f facing it %.0f (flat %.0f), facing away %.0f (flat %.0f)", low, lat, lon, lit, flatT, dark, flatA)
		}
	}
	night := lon + 180
	if got, flat := tone(night, true), tone(night, false); got != flat {
		t.Errorf("at midnight the wall is %.0f, flat ground %.0f", got, flat)
	}
	// F6 without relief (ADR 0080 decision 9): the lit wall is flat ground.
	if got, flat := tone(lon+faces*80, true, true), tone(lon+faces*80, false); got != flat {
		t.Errorf("relief off: the wall is %.0f, flat ground %.0f", got, flat)
	}
}

// Far out a dot reads the level of the slopes whose texel is its own size, so
// it sees the big walls, not one texel's roughness; up close the finest.
func TestReliefReadsTheLevelOfTheDotsSize(t *testing.T) {
	b := solCatalogBody(t, "moon")
	m, r := compileBodyTexture(b).relief, b.RadiusMeters()
	texel := math.Pi * r / float64(m.levels[0].h) // 2.8 km
	if n := len(m.levels); n < 5 || m.levels[n-1].w >= 64 || m.levels[0].pix == nil {
		t.Fatalf("%d levels, the last %d wide", n, m.levels[n-1].w)
	}
	for _, c := range []struct {
		mPerDot float64
		want    int
	}{{1, 0}, {texel, 0}, {texel * 1.99, 0}, {texel * 2, 1}, {texel * 3.99, 1}, {texel * 4, 2}, {texel * 8, 3}, {1e9, len(m.levels) - 1}} {
		if got := m.level(r, c.mPerDot); got != c.want {
			t.Errorf("%.0f m a dot reads level %d, want %d", c.mPerDot, got, c.want)
		}
	}
	// And the light uses it: dots 8 texels apart along the equator at dawn
	// change less from one to the next seen at that size than at 1 m a dot.
	sun := Vec3{0, 1, 0} // overhead at 90E: dawn at 10E
	step := texel * 8
	swing := func(mPerDot float64) float64 {
		sum, prev := 0.0, -1.0
		for i := range 400 {
			lon := 10 + float64(i)*step/r*180/math.Pi
			lo := lon * math.Pi / 180
			l := m.light(math.Cos(lo), math.Sin(lo), 0, 0, lon, sun, r, mPerDot)
			if prev >= 0 {
				sum += math.Abs(l - prev)
			}
			prev = l
		}
		return sum
	}
	if far, near := swing(step), swing(1); far >= near*0.8 {
		t.Errorf("light swings %.2f between dots seen at their size, %.2f at 1 m a dot: want under 80%%", far, near)
	}
}
