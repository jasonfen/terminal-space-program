package render

import (
	"math"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// Solar lighting (v0.9.6). Every textured body except the Sun gets a
// day/night terminator: pixels facing the Sun keep their real color,
// pixels on the far side fade toward a dim floor across a smooth
// terminator band. Phase B (eclipse.go) layers a global umbra/penumbra
// dim factor on top so a moon inside its parent's shadow goes "blood
// moon" dark.
//
// The model deliberately reuses the existing projection pipeline: the
// sub-solar point is computed by calling SubObserverPointDeg with the
// Sun direction instead of the camera direction (see orbit.go), so the
// pixel→(lat,lon) inverse (projectPixelToLatLon) and the sub-solar
// point share one frame — including the per-body epoch longitude
// offset, which cancels in the (lon − ssLon) difference below.
const (
	// nightFloor is the minimum illumination on the anti-solar side.
	// Non-zero so the dark hemisphere stays a dim version of the
	// body's real color (disk outline + identity stay readable)
	// rather than collapsing to black. 0.40 since GM Q4 (#591): at
	// 0.18 an airless body's night half (Io: rgb(42,39,12)) read as
	// nothing on a black terminal and the far half of an orbit seemed
	// to stop in empty space instead of going behind something.
	nightFloor = 0.40
	// NightFloorSolid is the floor in the solid looks (ADR 0075): a solid
	// cell is about four times brighter than a braille dot for the same
	// colour, so 0.40 reads as dusk there.
	NightFloorSolid = 0.20
	// terminatorSoft is the half-width of the terminator band in
	// cosΘ units. ~0.15 gives a band a few px wide on a 32px disk —
	// visibly soft without washing the day/night line out.
	terminatorSoft = 0.15
	// umbraFloor is the floor applied once the eclipse factor is
	// folded in (Phase B). Darker than nightFloor so a fully
	// eclipsed body reads as distinctly dimmer than its own night
	// side, not merely "night".
	umbraFloor = 0.10
)

// SolarLight carries the per-body lighting state the texture wrapper
// needs. SubSolar{Lat,Lon}Deg is the sub-solar point in the same
// (lat,lon) frame projectPixelToLatLon produces. EclipseFactor is the
// Phase-B global dim multiplier (1.0 = no eclipse).
type SolarLight struct {
	SubSolarLatDeg, SubSolarLonDeg float64
	EclipseFactor                  float64
	// NightFloor is the anti-solar illumination; 0 means the dots floor.
	NightFloor float64
	// Detail draws the ground detail of ADR 0080, the solid looks only:
	// Earth's invented pattern up close and the relief from real heights on
	// a body with a relief map.
	Detail bool
	// NoRelief and NoClouds turn those two off under Detail (F6, ADR 0080
	// decision 9); Earth's close-up pattern stays.
	NoRelief, NoClouds bool
	// Time is the game time, for the drifting clouds.
	Time time.Time
}

// FactorAt returns the illumination factor for the pixel at (dx,dy)
// on a disk of radius r, given the camera sub-observer point
// (subLatDeg, subLonDeg) the shader used to paint it. The result is
// the smooth day/night term times EclipseFactor, clamped to
// [umbraFloor, 1].
//
// subLatDeg/subLonDeg MUST be the camera sub-observer values passed
// to the shader (not the sub-solar ones): projectPixelToLatLon then
// yields the pixel's (lat,lon) in the same frame as SubSolar*, so the
// spherical-cosine angular distance below is frame-consistent and the
// epoch offset cancels.
func (s *SolarLight) FactorAt(dx, dy, r int, subLatDeg, subLonDeg, screenUpX, screenUpY float64) float64 {
	lat, lon, ok := projectPixelToLatLon(dx, dy, r, subLatDeg, subLonDeg, screenUpX, screenUpY)
	sun := s.sun()
	return sun.factor(lat, lon, ok)
}

// litSun is a SolarLight with the sub-solar point's sine and cosine worked out
// once, for a shader that lights many pixels (#1118).
type litSun struct {
	light                  *SolarLight
	sinLat, cosLat, ssLonR float64
}

func (s *SolarLight) sun() litSun {
	ssLatR := s.SubSolarLatDeg * math.Pi / 180.0
	return litSun{light: s, sinLat: math.Sin(ssLatR), cosLat: math.Cos(ssLatR), ssLonR: s.SubSolarLonDeg * math.Pi / 180.0}
}

// factor is FactorAt for a pixel already placed at (lat, lon, ok) by
// projectPixelToLatLon, so a shader that needs the place for the surface colour
// too projects each pixel once.
func (l *litSun) factor(lat, lon float64, ok bool) float64 {
	s := l.light
	if !ok && (lat == 0 && lon == 0) {
		// Degenerate radius (r < 1). No meaningful geometry — treat
		// as fully lit so we never darken a body to nothing on a
		// pathological frame. (The pole case also returns ok=false
		// but with a valid lat; the cos(lat) term zeroes the lon
		// contribution there so the formula stays correct.)
		return clampF(1*s.eclipse(), umbraFloor, 1)
	}

	latR := lat * math.Pi / 180.0
	lonR := lon * math.Pi / 180.0
	ssLonR := l.ssLonR

	// Angular distance from the sub-solar point (spherical law of
	// cosines). cosΘ: +1 = sub-solar (noon), 0 = terminator,
	// −1 = anti-solar (midnight). The (lonR − ssLonR) difference
	// cancels the per-body epoch longitude offset that
	// SubObserverPointDeg bakes into both lon and ssLon.
	cosTheta := math.Sin(latR)*l.sinLat +
		math.Cos(latR)*l.cosLat*math.Cos(lonR-ssLonR)

	return l.at(cosTheta)
}

// Daylight is how much of the day there is where the Sun stands at cosTheta from
// overhead: 1 by day, 0 by night, a smoothstep across the terminator band.
func Daylight(cosTheta float64) float64 {
	t := clampF((cosTheta+terminatorSoft)/(2*terminatorSoft), 0, 1)
	return t * t * (3 - 2*t)
}

// at is the illumination where the Sun stands at cosTheta from overhead: Daylight
// lifted onto [nightFloor, 1].
func (l *litSun) at(cosTheta float64) float64 {
	s := l.light
	smooth := Daylight(cosTheta)
	floor := s.NightFloor
	if floor <= 0 {
		floor = nightFloor
	}
	f := floor + (1-floor)*smooth

	return clampF(f*s.eclipse(), umbraFloor, 1)
}

// eclipse returns EclipseFactor, defaulting a zero value to 1.0 so a
// SolarLight built without Phase B still behaves (no eclipse).
func (s *SolarLight) eclipse() float64 {
	if s.EclipseFactor <= 0 {
		return 1.0
	}
	return s.EclipseFactor
}

// Shade multiplies an "#RRGGBB" lipgloss color's RGB channels by f
// (clamped to [0,1]) and returns the darkened color. Malformed or
// non-hex input is returned unchanged — render-path code must never
// panic, and an un-darkened pixel is a far better failure mode than a
// crash mid-frame.
func Shade(c lipgloss.Color, f float64) lipgloss.Color { return shadeReuse(c, f, "") }

// shadeReuse is Shade that hands back prev itself when prev is the answer, so a
// run of pixels that shade to one colour shares one string: nothing to allocate,
// and the canvas sees the same colour again without comparing bytes (#1118).
func shadeReuse(c lipgloss.Color, f float64, prev lipgloss.Color) lipgloss.Color {
	f = clampF(f, 0, 1)
	s := string(c)
	if len(s) != 7 || s[0] != '#' {
		return c
	}
	// By hand, no strconv or fmt: this runs once per pixel of every textured
	// disk, and the two were half of a close-up frame.
	var out [7]byte
	out[0] = '#'
	for i := 1; i < 7; i += 2 {
		hi, lo := hexVal[s[i]], hexVal[s[i+1]]
		if hi < 0 || lo < 0 {
			return c
		}
		v := int(math.Round(float64(int(hi)<<4|int(lo)) * f))
		if v < 0 {
			v = 0
		} else if v > 255 {
			v = 255
		}
		out[i], out[i+1] = hexUpper[v>>4], hexUpper[v&15]
	}
	if string(out[:]) == string(prev) {
		return prev
	}
	return lipgloss.Color(out[:])
}

const hexUpper = "0123456789ABCDEF"

// hexVal is a hex digit's value, -1 for any other byte.
var hexVal = func() (t [256]int8) {
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < 16; i++ {
		t[hexUpper[i]] = int8(i)
	}
	for i := 10; i < 16; i++ {
		t['a'+i-10] = int8(i)
	}
	return t
}()

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Add sums two "#RRGGBB" colours channel by channel, each capped at 255: c
// lit by a coloured light. Malformed input returns c unchanged, as in Shade.
func Add(c, light lipgloss.Color) lipgloss.Color {
	a, b := string(c), string(light)
	if len(a) != 7 || a[0] != '#' || len(b) != 7 || b[0] != '#' {
		return c
	}
	const digits = "0123456789ABCDEF"
	out := []byte("#000000")
	for i := 1; i < 7; i++ {
		x, y := nibble(a[i]), nibble(b[i])
		if x < 0 || y < 0 {
			return c
		}
		if i%2 == 0 {
			continue
		}
		v := min(16*(x+y)+nibble(a[i+1])+nibble(b[i+1]), 255)
		out[i], out[i+1] = digits[v>>4], digits[v&15]
	}
	return lipgloss.Color(out)
}

// nibble is a hex digit's value, -1 for any other byte.
func nibble(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
