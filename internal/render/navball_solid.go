package render

import (
	"math"
	"math/bits"

	"github.com/charmbracelet/lipgloss"
)

// NavballBlock turns a cell's lit pixels (a braille bit mask) into the block
// character that draws them, with the colours to draw it in. The widgets
// package supplies one per solid look (ADR 0072); nil means the dots look.
type NavballBlock func(mask uint8, fg, bg lipgloss.Color) (rune, lipgloss.Color, lipgloss.Color)

// navballGridDots marks the 30 degree grid as lines one pixel wide (ADR 0072
// decision 4): where two neighbouring in-disk pixels straddle a multiple of 30
// degrees, the nearer one is a grid pixel. The horizon (latitude 0) is the
// colour edge itself and the poles are points, so neither draws; meridians
// stop at 70 degrees latitude like the dots grid.
func navballGridDots(field []navDot, dotsW, dotsH int) []bool {
	grid := make([]bool, dotsW*dotsH)
	cross := func(x, y float64) (float64, bool) {
		fa, fb := math.Floor(x/30), math.Floor(y/30)
		if fa == fb {
			return 0, false
		}
		return 30 * math.Max(fa, fb), true
	}
	mark := func(i, j int) {
		a, b := field[i], field[j]
		if !a.in || !b.in {
			return
		}
		if l, ok := cross(a.lat, b.lat); ok && l != 0 && math.Abs(l) < 90 {
			if math.Abs(a.lat-l) <= math.Abs(b.lat-l) {
				grid[i] = true
			} else {
				grid[j] = true
			}
		}
		if math.Abs(a.lat) > 70 || math.Abs(b.lat) > 70 {
			return
		}
		if math.Abs(a.lon-b.lon) > 180 { // across the 180 degree meridian
			if math.Abs(a.lon) >= math.Abs(b.lon) {
				grid[i] = true
			} else {
				grid[j] = true
			}
		} else if l, ok := cross(a.lon, b.lon); ok {
			if math.Abs(a.lon-l) <= math.Abs(b.lon-l) {
				grid[i] = true
			} else {
				grid[j] = true
			}
		}
	}
	for y := 0; y < dotsH; y++ {
		for x := 0; x < dotsW; x++ {
			if x+1 < dotsW {
				mark(y*dotsW+x, y*dotsW+x+1)
			}
			if y+1 < dotsH {
				mark(y*dotsW+x, (y+1)*dotsW+x)
			}
		}
	}
	return grid
}

// navballSolidCell resolves one cell of the solid navball: the ball's own
// colours, two at most. A cell wholly inside the disk draws its sky and ground
// pixels exactly (the horizon is the sharp edge where they meet); one on a
// single hemisphere carries a grid line as the grid tint over the hemisphere
// colour; a cell on the horizon drops the grid. A cell at the limb is the
// disk's outline in the hemisphere that has most of it. back is the colour
// markers, rungs and the reticle sit on ("" for an empty cell).
func navballSolidCell(block NavballBlock, field []navDot, grid []bool, dotsW, row, col int) (cell string, back lipgloss.Color) {
	var inMask, skyMask, gridMask uint8
	for sx := 0; sx < 2; sx++ {
		for sy := 0; sy < 4; sy++ {
			idx := (row*4+sy)*dotsW + col*2 + sx
			if !field[idx].in {
				continue
			}
			bit := uint8(brailleBitForDot[sx][sy])
			inMask |= bit
			if field[idx].lat >= 0 {
				skyMask |= bit
			}
			if grid[idx] {
				gridMask |= bit
			}
		}
	}
	if inMask == 0 {
		return " ", ""
	}
	groundMask := inMask &^ skyMask
	sky, ground := bits.OnesCount8(skyMask), bits.OnesCount8(groundMask)
	domSky := sky >= ground
	hemi := func(isSky bool) lipgloss.Color {
		if isSky {
			return ColorNavballSky
		}
		return ColorNavballGround
	}
	var mask uint8
	var fg, bg lipgloss.Color
	switch {
	case inMask != 0xFF: // limb: the exact outline, one colour
		mask, fg = inMask, hemi(domSky)
	case sky > 0 && ground > 0: // horizon: the sharp edge, no grid
		if domSky {
			mask, fg, bg = skyMask, ColorNavballSky, ColorNavballGround
		} else {
			mask, fg, bg = groundMask, ColorNavballGround, ColorNavballSky
		}
	case gridMask != 0: // one hemisphere with a grid line across it
		tint := ColorNavballGroundGrid
		if domSky {
			tint = ColorNavballSkyGrid
		}
		mask, fg, bg = gridMask, tint, hemi(domSky)
	default:
		mask, fg = 0xFF, hemi(domSky)
	}
	r, f, k := block(mask, fg, bg)
	st := lipgloss.NewStyle().Foreground(f)
	if k != "" {
		st = st.Background(k)
	}
	return st.Render(string(r)), hemi(domSky)
}
