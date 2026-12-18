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
	patternLandAmp = 0.55
	patternSeaAmp  = 0.16 // the map's first class is the sea (tools/genmaps)
)

// groundPattern is one frame's pattern for one body; nil means none.
type groundPattern struct {
	ct    *compiledTexture
	rM    float64
	tones [][patternLevels]lipgloss.Color // per map class, filled as used
}

func newGroundPattern(ct *compiledTexture, radiusM float64) *groundPattern {
	if ct == nil || !ct.pattern || ct.mapImg == nil || radiusM <= 0 {
		return nil
	}
	return &groundPattern{ct: ct, rM: radiusM, tones: make([][patternLevels]lipgloss.Color, len(ct.mapColors))}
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

// color is ground colour c (one of the map's classes) patterned and lit; ok is
// false for any other colour (the haze on the disk's edge), which the caller
// shades as before.
func (g *groundPattern) color(c lipgloss.Color, x, y, z, mPerDot, lit float64) (lipgloss.Color, bool) {
	class := -1
	for i, m := range g.ct.mapColors {
		if m == c {
			class = i
			break
		}
	}
	if class < 0 || mPerDot >= patternWaveM/3 { // too far out for even the longest wave
		return c, false
	}
	amp := patternLandAmp
	if class == 0 {
		amp = patternSeaAmp
	}
	b := lit * (1 + amp*2*(g.value(x, y, z, mPerDot)-0.5))
	l := min(max(int(math.Round(b*(patternLevels/patternTop))), 0), patternLevels-1)
	t := &g.tones[class][l]
	if *t == "" {
		*t = scaleHex(c, float64(l)*(patternTop/patternLevels)) // whole steps: plain ground at full light stays its own colour
	}
	return *t, true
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
