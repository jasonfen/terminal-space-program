package render

import (
	"image/color"
	"math"

	"github.com/charmbracelet/x/ansi"
)

// Color is one of the game's colours, "#RRGGBB" or a terminal colour number;
// "" means none. It is our own type because Lip Gloss v2 drops its string
// Color (#1199); convert with lipgloss.Color(c) where a style takes it.
type Color string

// palette256 is the 256-colour palette in OKLab. 0 to 15 are left out: every
// terminal theme paints those its own way.
var palette256 = func() (p [256][3]float64) {
	for i := 16; i < len(p); i++ {
		p[i] = okLab(ansi.IndexedColor(i))
	}
	return p
}()

// Nearest256 is the 256-colour palette entry closest to c by eye, for a terminal
// without 24-bit colour. A wrong hue counts four times a wrong lightness or
// strength, so dark land fades to grey at dusk, never to olive, and deserts stay
// tan (#1005; Jason picked this look). A palette number passes through.
func Nearest256(c color.Color) color.Color {
	switch c.(type) {
	case ansi.BasicColor, ansi.IndexedColor:
		return c
	}
	want := okLab(c)
	best, bestD := 16, math.Inf(1)
	for i := 16; i < len(palette256); i++ {
		p := palette256[i]
		dl, da, db := want[0]-p[0], want[1]-p[1], want[2]-p[2]
		dc := math.Hypot(want[1], want[2]) - math.Hypot(p[1], p[2])
		if d := dl*dl + dc*dc + 4*(da*da+db*db-dc*dc); d < bestD {
			best, bestD = i, d
		}
	}
	return ansi.IndexedColor(best)
}

// okLab is c in the OKLab space, where distance follows what the eye sees.
func okLab(c color.Color) [3]float64 {
	lin := func(v uint32) float64 {
		f := float64(v) / 0xFFFF
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	r16, g16, b16, _ := c.RGBA()
	r, g, b := lin(r16), lin(g16), lin(b16)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return [3]float64{
		0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
	}
}
