package render

import (
	"math"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// Earth's clouds (ADR 0080 decision 7, reshaped in #1195): invented, not
// weather, but laid out like it: a wet belt on the equator, clear desert belts,
// stormy fifties, streaks that lean toward the poles, and a few swirls. Value
// noise on the body-fixed point; the layer turns east as a whole (so years of
// warp never shear it) and changes shape by blending two time slices. The map
// fades them out close in, so they never hide the ground you fly to; the chase
// view keeps them.

const (
	cloudWaveM    = 1200e3 // the longest wave
	cloudOctaves  = 6
	cloudDriftMS  = 10             // east, at the equator
	cloudChange   = 12 * time.Hour // one shape to the next
	cloudLow      = 0.45           // noise below this is clear sky
	cloudFull     = 0.72           // and above this full cloud, thin between
	cloudGoneM    = 5e3            // the map shows none closer than this a dot
	cloudFullM    = 15e3           // and all from this out
	cloudMost     = 0.9            // the thickest still lets a little ground through
	cloudAlphas   = 6              // cover steps, for the colour table
	cloudStretch  = 1.7            // how much longer east-west than north-south
	cloudLean     = 1.2            // radians the pattern turns from equator to pole
	cloudBend     = 0.35           // how far the bending noise moves a place, in radii
	cloudBendM    = 2500e3         // the bending noise's wave
	cloudStorms   = 8              // swirls, half in each hemisphere
	cloudStormCos = 0.97           // a swirl's edge: about 14 degrees out
	cloudTurn     = 3.5            // radians a swirl's middle is wound, at most
	cloudColor    = lipgloss.Color("#F2F4F7")
)

var cloudEpoch = time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC)

// cloudBelts is what latitude adds to the noise, by sine of latitude from -1 to 1.
var cloudBelts = func() (b [129]float64) {
	for i := range b {
		lat := math.Asin(float64(i)/64-1) * 180 / math.Pi
		for _, g := range [][3]float64{{0.09, 6, 9}, {-0.09, 24, 10}, {-0.09, -22, 11}, {0.08, 55, 16}, {0.10, -56, 15}} { // amount, middle, width
			d := (lat - g[1]) / g[2]
			b[i] += g[0] * math.Exp(-d*d)
		}
	}
	return b
}()

// cloudLayer is the clouds of one body at one moment, ready to sample.
type cloudLayer struct {
	rM         float64
	sin, cos   float64 // the drift east
	mix, scale float64 // the blend of the two time slices
	slices     [2]cloudSlice
}

type cloudSlice struct {
	off    Vec3 // each slice is somewhere else in the noise
	storms [cloudStorms]cloudStorm
}

type cloudStorm struct {
	at   Vec3
	turn float64 // radians at the middle, by hemisphere
}

func newCloudLayer(radiusM float64, t time.Time) *cloudLayer {
	s := t.Sub(cloudEpoch).Seconds()
	l := &cloudLayer{rM: radiusM}
	l.sin, l.cos = math.Sincos(-s * cloudDriftMS / radiusM) // turned east: look back west
	k := math.Floor(s / cloudChange.Seconds())
	f := s/cloudChange.Seconds() - k
	l.mix = f * f * (3 - 2*f)
	// Scaled back up: a blend of two is flatter than either, and the cover
	// would thin out between shapes.
	l.scale = 1 / math.Hypot(1-l.mix, l.mix)
	for i := range l.slices {
		n := k + float64(i)
		sl := &l.slices[i]
		sl.off = Vec3{n * 31.7, n * -17.3, n * 11.9}
		for j := range sl.storms {
			h := func(c int64) float64 { return latticeHash(int64(n), int64(j), c) }
			lat, turn := (35+25*h(1))*math.Pi/180, -cloudTurn*(0.6+0.4*h(3))
			if j%2 == 1 {
				lat, turn = -lat, -turn
			}
			sinLat, cosLat := math.Sincos(lat)
			sinLon, cosLon := math.Sincos(2 * math.Pi * (float64(j/2) + 0.8*h(2)) / (cloudStorms / 2))
			sl.storms[j] = cloudStorm{Vec3{cosLat * cosLon, cosLat * sinLon, sinLat}, turn}
		}
	}
	return l
}

// cover is the cloud over body-fixed unit vector (x, y, z) seen at mPerDot
// metres a dot: 0 clear, 1 full. Waves under 2 dots are left out, fading in
// from 4: finer than the ground pattern's, for ragged edges.
func (l *cloudLayer) cover(x, y, z, mPerDot float64) float64 {
	x, y = x*l.cos-y*l.sin, x*l.sin+y*l.cos
	b := (clampF(z, -1, 1) + 1) * 64
	i := min(int(b), len(cloudBelts)-2)
	n := 0.5 + cloudBelts[i] + (cloudBelts[i+1]-cloudBelts[i])*(b-float64(i))
	f := l.rM / cloudBendM
	bend := Vec3{
		cloudBend * (valueNoise(x*f+50, y*f, z*f) - 0.5),
		cloudBend * (valueNoise(x*f, y*f+50, z*f) - 0.5),
		cloudBend / 2 * (valueNoise(x*f, y*f, z*f+50) - 0.5),
	}
	sin, cos := math.Sincos(cloudLean * math.Abs(z))
	for i, w := range [2]float64{1 - l.mix, l.mix} {
		if w > 0 {
			n += w * l.scale * (l.slices[i].noise(x, y, z, sin, cos, bend, l.rM, mPerDot) - 0.5)
		}
	}
	c := clampF((n-cloudLow)/(cloudFull-cloudLow), 0, 1)
	return cloudMost * c * c * (3 - 2*c)
}

// noise is one time slice's, about 0.5.
func (sl *cloudSlice) noise(x, y, z, sin, cos float64, bend Vec3, radiusM, mPerDot float64) float64 {
	more := 0.0
	for i := range sl.storms {
		st := &sl.storms[i]
		d := x*st.at.X + y*st.at.Y + z*st.at.Z
		if d <= cloudStormCos {
			continue
		}
		in := (d - cloudStormCos) / (1 - cloudStormCos) // 0 at the edge, 1 in the middle
		p := rotateAbout(Vec3{x, y, z}, st.at, st.turn*in*in)
		x, y, z = p.X, p.Y, p.Z
		more += 0.10 * in
	}
	x, y, z = x*cos+y*sin+bend.X, y*cos-x*sin+bend.Y, (z+bend.Z)*cloudStretch
	f, w, a, s, tot := radiusM/cloudWaveM, cloudWaveM, 1.0, 0.0, 0.0
	for i := range cloudOctaves {
		e := 1.0
		if i > 0 { // the longest wave always shows
			if e = clampF(w/(2*mPerDot)-1, 0, 1); e == 0 {
				break
			}
		}
		s += a * e * valueNoise(x*f+sl.off.X+3.1, y*f+sl.off.Y+7.7, z*f+sl.off.Z+1.3)
		tot += a * e
		a, f, w = a*0.62, f*2.1, w/2.1
	}
	return s/tot + more
}

// rotateAbout is p turned by a radians about unit axis u.
func rotateAbout(p, u Vec3, a float64) Vec3 {
	s, c := math.Sincos(a)
	cr := Vec3{u.Y*p.Z - u.Z*p.Y, u.Z*p.X - u.X*p.Z, u.X*p.Y - u.Y*p.X}
	return add(add(scale(p, c), scale(cr, s)), scale(u, dot(u, p)*(1-c)))
}

// cloudFade is how much of the cloud the map shows at mPerDot metres a dot.
func cloudFade(mPerDot float64) float64 {
	return clampF((mPerDot-cloudGoneM)/(cloudFullM-cloudGoneM), 0, 1)
}

// mixHex is a toward b by f in [0, 1].
func mixHex(a, b lipgloss.Color, f float64) lipgloss.Color {
	sa, sb := string(a), string(b)
	if len(sa) != 7 || len(sb) != 7 {
		return a
	}
	out := []byte("#000000")
	for i := 1; i < 7; i += 2 {
		va := float64(int(hexVal[sa[i]])<<4 | int(hexVal[sa[i+1]]))
		vb := float64(int(hexVal[sb[i]])<<4 | int(hexVal[sb[i+1]]))
		v := int(math.Round(va + (vb-va)*f))
		out[i], out[i+1] = hexUpper[v>>4], hexUpper[v&15]
	}
	return lipgloss.Color(out)
}
