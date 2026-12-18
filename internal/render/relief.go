package render

import (
	"image"
	"math"
	"sync"
)

// Relief (ADR 0080 decision 8): the ground's real heights shade it, lit on the
// side facing the Sun. A picture only: the ground stays a ball. The heights
// become slopes once a map; a dot reads them between four texels and lights
// the tilted ground with a dot product.

const (
	reliefExag = 1    // true heights
	reliefLow  = 0.25 // the Sun's height (its cosine) below which a slope's light stops growing
	reliefTop  = 1.5  // the brightest a slope facing a low Sun gets
	reliefDark = 0.3  // and the darkest one facing away
)

// reliefMap is a height map at its own size and at each halving of it: a dot
// reads the level whose texel is about its own size, so far out it sees the
// big walls, not one texel's roughness. Slopes are worked out as read: stored,
// they cost 20 MB a body.
type reliefMap struct {
	levels []reliefLevel
}

// reliefLevel is one size of the heights in metres: the map's own bytes
// times step at the finest, averages after.
type reliefLevel struct {
	w, h   int
	pix    []uint8 // the finest level: img.Pix, read in place
	stride int
	step   float64
	hs     []float32 // the others
}

func (l *reliefLevel) at(x, y int) float64 {
	x, y = (x%l.w+l.w)%l.w, min(max(y, 0), l.h-1)
	if l.pix != nil {
		return float64(l.pix[y*l.stride+x]) * l.step
	}
	return float64(l.hs[y*l.w+x])
}

var (
	reliefMu    sync.Mutex
	reliefCache = map[*image.Gray]*reliefMap{}
)

// reliefFor is img's levels at step metres a grey level, built once per map.
func reliefFor(img *image.Gray, step float64) *reliefMap {
	reliefMu.Lock()
	defer reliefMu.Unlock()
	if m := reliefCache[img]; m != nil {
		return m
	}
	l := reliefLevel{w: img.Bounds().Dx(), h: img.Bounds().Dy(), pix: img.Pix, stride: img.Stride, step: step}
	m := &reliefMap{levels: []reliefLevel{l}}
	for l.w >= 64 {
		w, h := l.w/2, l.h/2
		hs := make([]float32, w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				hs[y*w+x] = float32((l.at(2*x, 2*y) + l.at(2*x+1, 2*y) + l.at(2*x, 2*y+1) + l.at(2*x+1, 2*y+1)) / 4)
			}
		}
		l = reliefLevel{w: w, h: h, hs: hs}
		m.levels = append(m.levels, l)
	}
	reliefCache[img] = m
	return m
}

// grad is the rise east and north at texel (x, y), metres per radian.
func (l *reliefLevel) grad(x, y int) (float64, float64) {
	dLat := math.Pi / float64(l.h) // radians a texel
	cosLat := math.Max(math.Cos((0.5-(float64(min(max(y, 0), l.h-1))+0.5)/float64(l.h))*math.Pi), 0.02)
	return (l.at(x+1, y) - l.at(x-1, y)) / (2 * dLat * cosLat), (l.at(x, y-1) - l.at(x, y+1)) / (2 * dLat)
}

// slope is the rise east and north at (lat, lon) in degrees, metres per
// radian, read between the four nearest texels.
func (l *reliefLevel) slope(lat, lon float64) (float64, float64) {
	u := (lon+180)/360*float64(l.w) - 0.5
	v := (90-lat)/180*float64(l.h) - 0.5
	fu, fv := math.Floor(u), math.Floor(v)
	tu, tv := u-fu, v-fv
	x, y := int(fu), int(fv)
	ax, ay := l.grad(x, y)
	bx, by := l.grad(x+1, y)
	cx, cy := l.grad(x, y+1)
	dx, dy := l.grad(x+1, y+1)
	mix := func(a, b, c, d float64) float64 { return (a*(1-tu)+b*tu)*(1-tv) + (c*(1-tu)+d*tu)*tv }
	return mix(ax, bx, cx, dx), mix(ay, by, cy, dy)
}

// light is the brightness the slope at body-fixed unit vector (x, y, z) =
// (lat, lon) on a body of radiusM, seen at mPerDot metres a dot, adds, as a
// factor about 1: brighter facing sun (body-fixed unit vector), darker facing
// away, nothing at night or on flat ground.
func (m *reliefMap) light(x, y, z, lat, lon float64, sun Vec3, radiusM, mPerDot float64) float64 {
	c := math.Sqrt(x*x + y*y)
	su := sun.X*x + sun.Y*y + sun.Z*z
	day := Daylight(su)
	if c < 1e-6 || day == 0 {
		return 1
	}
	se := (-sun.X*y + sun.Y*x) / c           // the Sun's pull east
	sn := (-sun.X*z*x-sun.Y*z*y)/c + sun.Z*c // and north
	gx, gy := m.levels[m.level(radiusM, mPerDot)].slope(lat, lon)
	gx, gy = gx*reliefExag/radiusM, gy*reliefExag/radiusM
	tilted := (su - gx*se - gy*sn) / math.Sqrt(1+gx*gx+gy*gy)
	f := min(max(tilted/math.Max(su, reliefLow), reliefDark), reliefTop) // Lambert, against flat ground
	return 1 + day*(f-1)
}

// level is the coarsest level whose texel (north to south) is no bigger than
// a dot of mPerDot on a body of radiusM; the finest when the dot is smaller.
func (m *reliefMap) level(radiusM, mPerDot float64) int {
	texel := math.Pi * radiusM / float64(m.levels[0].h)
	i := 0
	for i+1 < len(m.levels) && texel*2 <= mPerDot {
		i, texel = i+1, texel*2
	}
	return i
}
