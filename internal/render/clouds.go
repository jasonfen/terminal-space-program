package render

import (
	"math"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// Earth's clouds (ADR 0080 decision 7): invented, not weather. Value noise on
// the body-fixed point; the layer turns east as a whole (so years of warp
// never shear it into streaks) and changes shape by blending two time slices.
// The map fades them out close in, so they never hide the ground you fly to;
// the chase view keeps them.

const (
	cloudWaveM   = 1200e3 // the longest wave
	cloudOctaves = 5
	cloudDriftMS = 10             // east, at the equator
	cloudChange  = 12 * time.Hour // one shape to the next
	cloudLow     = 0.47           // noise below this is clear sky
	cloudFull    = 0.61           // and above this full cloud
	cloudGoneM   = 5e3            // the map shows none closer than this a dot
	cloudFullM   = 15e3           // and all from this out
	cloudMost    = 0.9            // the thickest still lets a little ground through
	cloudAlphas  = 6              // cover steps, for the colour table
	cloudColor   = lipgloss.Color("#F2F4F7")
)

var cloudEpoch = time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC)

// cloud is the cover over body-fixed unit vector (x, y, z) on a body of radiusM
// at t, seen at mPerDot metres a dot: 0 clear, 1 full. Waves under 3 dots are
// left out, fading in from 6, as the ground pattern's are.
func cloud(x, y, z, radiusM, mPerDot float64, t time.Time) float64 {
	s := t.Sub(cloudEpoch).Seconds()
	a := -s * cloudDriftMS / radiusM // the layer has turned east: look back west
	sa, ca := math.Sincos(a)
	x, y = x*ca-y*sa, x*sa+y*ca
	k := math.Floor(s / cloudChange.Seconds())
	f := s/cloudChange.Seconds() - k
	f = f * f * (3 - 2*f)
	// Scaled back up: a blend of two is flatter than either, and the cover
	// would thin out between shapes.
	n := 0.5 + ((cloudSum(x, y, z, radiusM, mPerDot, k)-0.5)*(1-f)+(cloudSum(x, y, z, radiusM, mPerDot, k+1)-0.5)*f)/math.Hypot(1-f, f)
	c := clampF((n-cloudLow)/(cloudFull-cloudLow), 0, 1)
	return cloudMost * c * c * (3 - 2*c)
}

// cloudSum is time slice k's noise, about 0.5.
func cloudSum(x, y, z, radiusM, mPerDot, k float64) float64 {
	f, w, a, s, tot := radiusM/cloudWaveM, cloudWaveM, 1.0, 0.0, 0.0
	ox, oy, oz := k*31.7, k*-17.3, k*11.9 // each slice somewhere else in the noise
	for i := range cloudOctaves {
		e := 1.0
		if i > 0 { // the longest wave always shows
			if e = clampF(w/(3*mPerDot)-1, 0, 1); e == 0 {
				break
			}
		}
		s += a * e * valueNoise(x*f+ox+3.1, y*f+oy+7.7, z*f+oz+1.3)
		tot += a * e
		a, f, w = a*0.6, f*2.1, w/2.1
	}
	return s / tot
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
