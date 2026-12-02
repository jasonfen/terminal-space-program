package widgets

import (
	"math/bits"

	"github.com/charmbracelet/lipgloss"
)

// Look is how a Canvas turns a cell's 2x4 pixels into a character (ADR 0072).
type Look uint8

const (
	// LookDots is braille, exactly as before: the look that draws in any
	// terminal, and the default.
	LookDots Look = iota
	// LookSolidFine draws a cell that holds part of a filled area (a body's
	// disk) as an octant block, two colours a cell. Every other cell stays
	// braille, so lines stay dots.
	LookSolidFine
)

// SetLook switches the look. The under layer exists only in a solid look.
func (c *Canvas) SetLook(l Look) {
	c.look = l
	c.pixelTags.trackUnder(l != LookDots)
}

// Look reports the canvas's look.
func (c *Canvas) Look() Look { return c.look }

// solidGlyph is the block for a mask of lit pixels. The four corner pieces
// and the two middle pairs landed after the octant range and some terminals
// lack them (ADR 0072 routine calls), so they are never emitted: with a
// background the cell is drawn as its complement with the colours swapped,
// without one as the braille dot.
func solidGlyph(mask uint8, fg, bg lipgloss.Color) (rune, lipgloss.Color, lipgloss.Color) {
	r := octantRune[mask]
	switch r {
	case 0x1CEA0, 0x1CEA3, 0x1CEA8, 0x1CEAB, 0x1FBE6, 0x1FBE7:
		if bg != "" {
			return octantRune[^mask], bg, fg
		}
		return 0x2800 + rune(mask), fg, bg
	}
	return r, fg, bg
}

// solidCell resolves one cell in a solid look. ch, fg, bg, hasColor are what
// the dots path chose; solid reports that the cell was redrawn as a block.
//
// A cell shows two colours at most (ADR 0072 decision 3):
//   - a solid line over a body: the line's own pixels, the body behind it as
//     the background, no knockout;
//   - a ring or atmosphere line over a cell that is all body: the line's
//     pixels over the body;
//   - a cell that is all body: its two commonest texture colours;
//   - a cell at a body's edge: the body's exact outline in one colour, rings
//     and the atmosphere dropped;
//   - a solid line through an edge cell: the line's pixels, and the body
//     fills the rest only if it has at least as many of the pixels the line
//     leaves as empty space does.
//
// Dotted and dashed ink still yields to a body. An overlay glyph (a marker, a
// vessel mark) over a body takes the body's colour as its background.
func (c *Canvas) solidCell(s *inkScratch, cx, cy int, isOverlay bool, ch rune, fg lipgloss.TerminalColor, bg lipgloss.Color, hasColor bool) (rune, lipgloss.TerminalColor, lipgloss.Color, bool, bool) {
	g := &c.pixelTags
	var areaMask, strongMask, lineMask uint8
	var area, strong, line colorTally
	var pxID [8]uint16
	var pxBit [8]uint8
	n := 0
	lit := c.dc.cells[cy*c.dc.stride()+cx]
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			bit := uint8(brailleDotBit[dy][dx])
			px, py := cx*2+dx, cy*4+dy
			if px >= g.w || py >= g.h {
				continue
			}
			pi := py*g.w + px
			u := g.under[pi] - 1
			if u >= 0 && int(u) < len(s.tagColor) {
				areaMask |= bit
				area.add(s.tagColor[u])
				pxID[n], pxBit[n] = s.tagColor[u], bit
				n++
			}
			if isOverlay || lit&bit == 0 {
				continue
			}
			t := g.tagIdx[pi] - 1
			if t < 0 || int(t) >= len(s.tagColor) || g.under[pi] == g.tagIdx[pi] {
				continue // untagged, or the area itself is the top ink here
			}
			switch {
			case s.tagStrong[t]:
				strongMask |= bit
				strong.add(s.tagColor[t])
			case s.tagBack[t] && !g.tags[t].Sparse:
				lineMask |= bit
				line.add(s.tagColor[t])
			}
		}
	}
	if areaMask == 0 {
		return ch, fg, bg, hasColor, false
	}
	a, b := topTwo(&area, s.palette)
	if isOverlay {
		if bits.OnesCount8(areaMask) >= 4 {
			bg = s.palette[a]
		}
		return ch, fg, bg, hasColor, false
	}
	var mask uint8
	var f, k lipgloss.Color // foreground, background
	empty := ^(areaMask | strongMask)
	full := areaMask|strongMask == 0xFF
	switch {
	case strongMask != 0:
		mask, f = strongMask, s.palette[strong.dominant(s.palette)]
		if full || bits.OnesCount8(areaMask&^strongMask) >= bits.OnesCount8(empty) {
			k = s.palette[a]
		}
	case !full:
		mask, f = areaMask, s.palette[a]
	case lineMask != 0:
		mask, f, k = lineMask, s.palette[line.dominant(s.palette)], s.palette[a]
	case b == 0:
		mask, f = 0xFF, s.palette[a]
	default:
		for i := 0; i < n; i++ {
			if pxID[i] == a {
				mask |= pxBit[i]
			}
		}
		f, k = s.palette[a], s.palette[b]
	}
	r, f, k := solidGlyph(mask, f, k)
	if k != "" {
		bg = k
	}
	return r, f, bg, f != "", true
}

// topTwo is the two most frequent colours of a tally (b is 0 if there is
// only one), ties broken on the colour string like dominant.
func topTwo(t *colorTally, palette []lipgloss.Color) (a, b uint16) {
	a = t.dominant(palette)
	var bn uint8
	for i := uint8(0); i < t.n; i++ {
		id, n := t.id[i], t.cnt[i]
		if id == a {
			continue
		}
		if n > bn || (n == bn && string(palette[id]) < string(palette[b])) {
			b, bn = id, n
		}
	}
	return a, b
}
