package render

import (
	"math"

	"github.com/charmbracelet/lipgloss"
)

// Earth's invented light and dark ground (ADR 0080 decision 6): value noise
// summed from a 60 km wave down to about 3 dots, taken on the body-fixed point
// so it stays put on the ground, the same in the map and the chase view. Land
// varies more than the sea. Brightness (pattern times light) comes in levels
// with their colours from a table, so no colour is built per dot (the 2026-12-16
// prototype measured 1.6 to 3.4 ms a frame this way, against 32 by strings).

const (
	patternWaveM   = 60e3 // the longest wave
	patternOctaves = 7
	patternLevels  = 48  // brightness steps of 3%
	patternTop     = 1.6 // the brightest step: the pattern lightens as well as darkens
	patternLandAmp = 0.14 // a quarter of the first 0.55: Jason, 2026-12-21, "too much black" at zoom
	patternSeaAmp  = 0.04 // the map's first class is the sea (tools/genmaps)
)

// groundPattern is one frame's ground detail for one body, the pattern and the
// relief; nil means neither.
type groundPattern struct {
	ct      *compiledTexture
	rM      float64
	pattern bool
	relief  *reliefMap
	sun     Vec3                            // toward the Sun, body-fixed
	tones   [][patternLevels]lipgloss.Color // per map class, filled as used
	clouds  *cloudLayer                                  // nil: none
	fade    bool                                         // the map's: no clouds close in
	cloudy  [][patternLevels][cloudAlphas]lipgloss.Color // per map class, step and cover, filled as used
}

func newGroundPattern(ct *compiledTexture, radiusM float64, light *SolarLight) *groundPattern {
	if ct == nil || ct.mapImg == nil || radiusM <= 0 || light == nil || !light.Detail {
		return nil
	}
	g := &groundPattern{ct: ct, rM: radiusM, pattern: ct.pattern, relief: ct.relief}
	if ct.clouds && !light.NoClouds {
		g.clouds = newCloudLayer(radiusM, light.Time)
	}
	if light.NoRelief {
		g.relief = nil
	}
	if !g.pattern && g.relief == nil && g.clouds == nil {
		return nil
	}
	la, lo := light.SubSolarLatDeg*math.Pi/180, light.SubSolarLonDeg*math.Pi/180
	g.sun = Vec3{math.Cos(la) * math.Cos(lo), math.Cos(la) * math.Sin(lo), math.Sin(la)}
	g.tones = make([][patternLevels]lipgloss.Color, len(ct.mapColors))
	return g
}

// value is the pattern at body-fixed unit vector (x, y, z) seen at mPerDot
// metres a dot: 0.5 is plain ground. A wave shorter than 6 dots fades out and
// one under 3 is left out, so zooming in adds detail without a pop.
func (g *groundPattern) value(x, y, z, mPerDot float64) float64 {
	f, w, a, s, tot, first := g.rM/patternWaveM, patternWaveM, 1.0, 0.0, 0.0, 0.0
	for i := 0; i < patternOctaves; i++ {
		k := clampF(w/(3*mPerDot)-1, 0, 1)
		if k == 0 {
			break
		}
		if i == 0 {
			first = k
		}
		s += a * k * valueNoise(x*f+17.3, y*f+5.1, z*f+9.7)
		tot += a * k
		a, f, w = a*0.62, f*2.1, w/2.1
	}
	if tot == 0 {
		return 0.5
	}
	return 0.5 + (s/tot-0.5)*first
}

// color is ground colour c (one of the map's classes) at body-fixed unit
// vector (x, y, z), which is (lat, lon), patterned, relief-shaded and lit; ok
// is false for any other colour (the haze on the disk's edge) and where there
// is nothing to add, which the caller shades as before.
func (g *groundPattern) color(c lipgloss.Color, x, y, z, lat, lon, mPerDot, lit float64) (lipgloss.Color, bool) {
	class := g.classOf(c)
	if class < 0 || !g.adds(mPerDot) {
		return c, false
	}
	return g.tone(c, class, g.sample(x, y, z, lat, lon, mPerDot, lit)), true
}

// classOf is c's map class, -1 for a colour that is not one.
func (g *groundPattern) classOf(c lipgloss.Color) int {
	for i, m := range g.ct.mapColors {
		if m == c {
			return i
		}
	}
	return -1
}

// adds says whether there is anything to draw at mPerDot metres a dot.
func (g *groundPattern) adds(mPerDot float64) bool {
	return g.relief != nil || g.pattern && mPerDot < patternWaveM/3 || // closer than the longest wave
		g.clouds != nil && (!g.fade || cloudFade(mPerDot) > 0)
}

// detail is the light on a place, apart from its map class: the pattern (0.5
// plain), the relief's factor, the Sun's, and the cloud over it.
type detail struct{ pattern, relief, lit, cloud float64 }

func (g *groundPattern) sample(x, y, z, lat, lon, mPerDot, lit float64) detail {
	d := detail{0.5, 1, lit, 0}
	if g.clouds != nil {
		fade := 1.0
		if g.fade {
			fade = cloudFade(mPerDot)
		}
		if fade > 0 {
			d.cloud = fade * g.clouds.cover(x, y, z, mPerDot)
		}
	}
	if g.pattern && mPerDot < patternWaveM/3 {
		d.pattern = g.value(x, y, z, mPerDot)
	}
	if g.relief != nil {
		d.relief = g.relief.light(x, y, z, lat, lon, g.sun, g.rM, mPerDot)
	}
	return d
}

// tone is class colour c under d.
func (g *groundPattern) tone(c lipgloss.Color, class int, d detail) lipgloss.Color {
	amp := patternLandAmp
	if class == 0 {
		amp = patternSeaAmp
	}
	b := d.lit * (1 + amp*2*(d.pattern-0.5)) * d.relief
	l := min(max(int(math.Round(b*(patternLevels/patternTop))), 0), patternLevels-1)
	t := &g.tones[class][l]
	if *t == "" {
		*t = scaleHex(c, float64(l)*(patternTop/patternLevels)) // whole steps: plain ground at full light stays its own colour
	}
	a := int(math.Round(d.cloud * cloudAlphas))
	if a == 0 {
		return *t
	}
	// Under cloud: the ground toward the cloud's colour in the same light. The
	// cloud takes the ground's step, pattern and relief in it too: invisible
	// under cover, and one table index fewer.
	if g.cloudy == nil {
		g.cloudy = make([][patternLevels][cloudAlphas]lipgloss.Color, len(g.ct.mapColors))
	}
	cc := &g.cloudy[class][l][a-1]
	if *cc == "" {
		*cc = mixHex(*t, scaleHex(cloudColor, min(float64(l)*(patternTop/patternLevels), 1)), float64(a)/cloudAlphas)
	}
	return *cc
}

// blocks keeps the light of 2x2-dot blocks for a disk shader: a solid cell
// shows one colour a half, so the light is worked out once a block, at its
// top-left dot, while each dot keeps its own map class (sharp coasts) (ADR
// 0080 decision 10). Direct-mapped: the fill visits a block's dots together.
type blocks struct {
	keys [4096]uint64
	vals [4096]detail
}

func (b *blocks) get(bx, by int, f func() detail) detail {
	k := uint64(uint32(bx))<<32 | uint64(uint32(by)) | 1<<63 // never the zero of an empty slot
	i := (uint32(bx)*73856093 ^ uint32(by)*19349663) & 4095
	if b.keys[i] != k {
		b.keys[i], b.vals[i] = k, f()
	}
	return b.vals[i]
}

// scaleHex is shadeReuse without its cap at 1: the pattern lightens too.
func scaleHex(c lipgloss.Color, f float64) lipgloss.Color {
	s := string(c)
	if len(s) != 7 || s[0] != '#' {
		return c
	}
	out := []byte("#000000")
	for i := 1; i < 7; i += 2 {
		v := int(math.Round(float64(int(hexVal[s[i]])<<4|int(hexVal[s[i+1]])) * f))
		v = min(max(v, 0), 255)
		out[i], out[i+1] = hexUpper[v>>4], hexUpper[v&15]
	}
	return lipgloss.Color(out)
}

// valueNoise is smooth 3D value noise in [0, 1] from a hash of the lattice.
func valueNoise(x, y, z float64) float64 {
	fx, fy, fz := math.Floor(x), math.Floor(y), math.Floor(z)
	ix, iy, iz := int64(fx), int64(fy), int64(fz)
	u, v, w := x-fx, y-fy, z-fz
	u, v, w = u*u*(3-2*u), v*v*(3-2*v), w*w*(3-2*w)
	a, b := latticeHash(ix, iy, iz), latticeHash(ix+1, iy, iz)
	c, d := latticeHash(ix, iy+1, iz), latticeHash(ix+1, iy+1, iz)
	e, f := latticeHash(ix, iy, iz+1), latticeHash(ix+1, iy, iz+1)
	g, h := latticeHash(ix, iy+1, iz+1), latticeHash(ix+1, iy+1, iz+1)
	ab, cd, ef, gh := a+(b-a)*u, c+(d-c)*u, e+(f-e)*u, g+(h-g)*u
	lo, hi := ab+(cd-ab)*v, ef+(gh-ef)*v
	return lo + (hi-lo)*w
}

func latticeHash(x, y, z int64) float64 {
	h := uint64(x)*0x9E3779B97F4A7C15 ^ uint64(y)*0xC2B2AE3D27D4EB4F ^ uint64(z)*0x165667B19E3779F9
	h ^= h >> 29
	h *= 0xBF58476D1CE4E5B9
	h ^= h >> 32
	return float64(h&0xffffff) * (1.0 / float64(0xffffff))
}
