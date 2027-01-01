package widgets

import (
	"math/bits"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/render"
)

// Look is how a Canvas turns a cell's 2x4 pixels into a character (ADR 0072).
type Look uint8

const (
	// LookDots is braille, exactly as before: the look that draws in any
	// terminal, and the default.
	LookDots Look = iota
	// LookSolidCoarse draws the same cells as sextant blocks, 3 rows a cell
	// (a cell's pixel rows 0, 1 or 2, 3 become one each).
	LookSolidCoarse
	// LookSolidFine draws a cell that holds part of a filled area (a body's
	// disk) as an octant block, two colours a cell. Every other cell stays
	// braille, so lines stay dots, except the player's own orbit line.
	LookSolidFine
)

// SetLook switches the look. The under layer exists only in a solid look.
func (c *Canvas) SetLook(l Look) {
	c.look = l
	c.pixelTags.trackUnder(l != LookDots)
}

// SetColors256 makes the canvas pick its own 256-colour numbers, for a terminal
// without 24-bit colour: the library's rounding turned dusk land olive (#1005).
func (c *Canvas) SetColors256(on bool) {
	if c.ink.colors256 != on {
		c.ink.colors256, c.ink.sgr = on, nil
	}
}

// Look reports the canvas's look.
func (c *Canvas) Look() Look { return c.look }

// SolidBlock is the cell-to-block function of a solid look, for pictures that
// draw their own cells (the navball); nil for the dots look.
func SolidBlock(l Look) func(mask uint8, fg, bg render.Color) (rune, render.Color, render.Color) {
	switch l {
	case LookSolidCoarse:
		return coarseGlyph
	case LookSolidFine:
		return solidGlyph
	}
	return nil
}

// solidGlyph is the block for a mask of lit pixels. The four corner pieces
// and the two middle pairs landed after the octant range and some terminals
// lack them (ADR 0072 routine calls), so they are never emitted: with a
// background the cell is drawn as its complement with the colours swapped,
// without one as the braille dot.
func solidGlyph(mask uint8, fg, bg render.Color) (rune, render.Color, render.Color) {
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

// offDiscMask is the mask of the nearest piece every terminal has for a mask
// whose own piece is one some lack (the four corners and the two middle
// pairs): the original pixels plus one pixel that shares an edge with them, in
// the same column so a vertical line stays vertical, and mirror images match.
// A line keeps its pixels, a little thicker, where there is no background to
// swap with. Bits: left column rows 0-3 are 1, 2, 4, 0x40; right column 8,
// 0x10, 0x20, 0x80.
var offDiscMask = func() (t [256]uint8) {
	for m := range t {
		t[m] = uint8(m)
	}
	t[0x01], t[0x08] = 0x03, 0x18 // top corners take the pixel below
	t[0x40], t[0x80] = 0x44, 0xA0 // bottom corners take the pixel above
	t[0x06], t[0x30] = 0x07, 0x38 // middle pairs take the pixel above
	return
}()

// solidCell resolves one cell in a solid look. ch, fg, bg, hasColor are what
// the dots path chose; solid reports that the cell was redrawn as a block.
//
// A cell shows two colours at most (ADR 0072 decision 3):
//   - a solid line over a body: the line's own pixels, the body behind it as
//     the background, no knockout;
//   - a ring or atmosphere line over a cell that is all body: the line's
//     pixels over the body;
//   - a cell of hull and body: each in its own commonest colour, so a hull's
//     outline is exact and the body never shows through it (ADR 0080);
//   - a cell that is all body: its two commonest texture colours, a third
//     drawn as the closer of them;
//   - a cell at a body's edge: the body's exact outline in one colour, rings
//     and the atmosphere dropped;
//   - a solid line through an edge cell: the line's pixels, and the body
//     fills the rest only if it has at least as many of the pixels the line
//     leaves as empty space does;
//   - the player's own orbit line off every disc: its pixels as blocks, the
//     way it looks over a body (#1077).
//
// Dotted and dashed ink still yields to a body. An overlay glyph (a marker, a
// vessel mark) over a body takes the body's colour as its background. With
// tinted, bg is a tint (SetCellTint) and the body's colours are lifted by it.
func (c *Canvas) solidCell(s *inkScratch, cx, cy int, isOverlay, tinted bool, ch rune, fg termColor, bg render.Color, hasColor bool) (rune, termColor, render.Color, bool, bool) {
	g := &c.pixelTags
	var areaMask, hullMask, strongMask, lineMask, ownMask uint8
	var area, strong, line, own colorTally
	var pxID [8]uint16
	var pxBit, pxAt [8]uint8 // pxAt: the pixel's place in the cell, dy*2+dx
	n := 0
	lit := c.dc.cells[cy*c.dc.stride()+cx]
	// Most cells of a close-zoom canvas are one colour of one area with nothing
	// drawn over them: what the loop below would find is 8 pixels of one id and
	// no line, so it is skipped (#1118).
	u, plain := g.plainAreaCell(cx, cy)
	if plain = plain && int(u) <= len(s.tagColor); plain {
		areaMask = 0xFF
		area.id[0], area.cnt[0], area.n = s.tagColor[u-1], 8, 1
	}
	for dy := 0; dy < 4 && !plain; dy++ {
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
				if !s.tagBack[u] {
					hullMask |= bit
				}
				area.add(s.tagColor[u])
				pxID[n], pxBit[n], pxAt[n] = s.tagColor[u], bit, uint8(dy*2+dx)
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
				if s.tagOwn[t] {
					ownMask |= bit
					own.add(s.tagColor[t])
				}
			case s.tagBack[t] && !g.tags[t].Sparse:
				lineMask |= bit
				line.add(s.tagColor[t])
			}
		}
	}
	// The player's own orbit line (#1077) is the cell's ink wherever it has a
	// pixel: its pixels only, in its colour, as blocks and never a braille
	// dot. Another line's or ring's pixels in the same cell give way to it.
	if ownMask != 0 {
		f := s.palette[own.dominant(s.palette)]
		if areaMask == 0 {
			if c.look == LookSolidCoarse {
				r, f, _ := coarseGlyph(ownMask, f, "")
				return r, lipgloss.Color(string(f)), bg, true, true
			}
			return octantRune[offDiscMask[ownMask]], lipgloss.Color(string(f)), bg, true, true
		}
		strongMask, strong = ownMask, own
	}
	if areaMask == 0 {
		return ch, fg, bg, hasColor, false
	}
	a, b := topTwo(&area, s.palette)
	if isOverlay {
		// Not when the glyph is already the body colour (an unpinned body
		// identity glyph), or it would vanish into its own background.
		if bits.OnesCount8(areaMask) >= 4 && fg != lipgloss.Color(string(s.palette[a])) {
			bg = s.palette[a]
		}
		return ch, fg, bg, hasColor, false
	}
	var mask uint8
	var f, k render.Color // foreground, background
	fBody := true         // f is the body's colour, not a line's
	empty := ^(areaMask | strongMask)
	full := areaMask|strongMask == 0xFF
	switch {
	case strongMask != 0:
		mask, f, fBody = strongMask, s.palette[strong.dominant(s.palette)], false
		if full || bits.OnesCount8(areaMask&^strongMask) >= bits.OnesCount8(empty) {
			k = s.palette[a]
		}
	case !full:
		// An edge cell is one block in one colour, so the haze, a ring one pixel
		// thick, would lose to the body whenever it is the minority of the cell.
		// The cell takes the colour of the pixels that touch its empty side, the
		// disk's own outermost ones (#1077); the shape stays the area's.
		mask, f = areaMask, s.palette[a]
		var edgeTally colorTally // area pixels with an empty neighbour (the disk's outline)
		for i := 0; i < n; i++ {
			if g.areaEdge(cx*2+int(pxAt[i]&1), cy*4+int(pxAt[i]>>1)) {
				edgeTally.add(pxID[i])
			}
		}
		if edgeTally.n > 0 {
			f = s.palette[edgeTally.dominant(s.palette)]
		}
	case hullMask != 0 && hullMask != 0xFF:
		var hull, back colorTally
		for i := 0; i < n; i++ {
			if pxBit[i]&hullMask != 0 {
				hull.add(pxID[i])
			} else {
				back.add(pxID[i])
			}
		}
		mask, f, k = hullMask, s.palette[hull.dominant(s.palette)], s.palette[back.dominant(s.palette)]
	case lineMask != 0:
		mask, f, k, fBody = lineMask, s.palette[line.dominant(s.palette)], s.palette[a], false
	case b == 0:
		mask, f = 0xFF, s.palette[a]
	default:
		for i := 0; i < n; i++ {
			// A third colour goes with the closer of the two.
			if id := pxID[i]; id == a || id != b && nearer(s.palette[id], s.palette[a], s.palette[b]) {
				mask |= pxBit[i]
			}
		}
		f, k = s.palette[a], s.palette[b]
	}
	if tinted && bg != "" {
		if fBody {
			f = render.Add(f, bg)
		}
		if k != "" {
			k = render.Add(k, bg)
		}
	}
	var r rune
	if c.look == LookSolidCoarse {
		r, f, k = coarseGlyph(mask, f, k)
	} else if ownMask != 0 && k == "" {
		r = octantRune[offDiscMask[mask]]
	} else {
		r, f, k = solidGlyph(mask, f, k)
	}
	if k != "" {
		bg = k
	}
	return r, lipgloss.Color(string(f)), bg, f != "", true
}

// nearer reports whether c is closer to a than to b ("#RRGGBB" colours).
func nearer(c, a, b render.Color) bool {
	dist := func(p, q render.Color) (d int64) {
		x, _ := strconv.ParseInt(strings.TrimPrefix(string(p), "#"), 16, 64)
		y, _ := strconv.ParseInt(strings.TrimPrefix(string(q), "#"), 16, 64)
		for i := 0; i < 24; i += 8 {
			e := x>>i&0xFF - y>>i&0xFF
			d += e * e
		}
		return d
	}
	return dist(c, a) < dist(c, b)
}

// topTwo is the two most frequent colours of a tally (b is 0 if there is
// only one), ties broken on the colour string like dominant.
func topTwo(t *colorTally, palette []render.Color) (a, b uint16) {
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

// sextantFold maps each braille bit to its sextant bit: pixel rows 0, 1 or 2,
// 3 become sextant rows 0, 1, 2 (ADR 0072 routine call), bit = row*2+column.
var sextantFold = func() (t [8]uint8) {
	rows := [4]int{0, 1, 1, 2}
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			t[bits.TrailingZeros8(uint8(brailleDotBit[dy][dx]))] = 1 << (rows[dy]*2 + dx)
		}
	}
	return
}()

// sextantRune is the block with the given 2x3 pattern lit. Unicode skips the
// four patterns older blocks already cover: empty, the left and right halves,
// and full.
func sextantRune(m uint8) rune {
	switch m {
	case 0:
		return ' '
	case 21:
		return 0x258C
	case 42:
		return 0x2590
	case 63:
		return 0x2588
	}
	r := rune(m) - 1
	if m > 21 {
		r--
	}
	if m > 42 {
		r--
	}
	return 0x1FB00 + r
}

// coarseGlyph is solidGlyph for the coarse look: a sextant lights if any of
// its pixel rows is lit. Sextants have no late corner pieces to avoid.
func coarseGlyph(mask uint8, fg, bg render.Color) (rune, render.Color, render.Color) {
	var m uint8
	for i := 0; i < 8; i++ {
		if mask&(1<<i) != 0 {
			m |= sextantFold[i]
		}
	}
	return sextantRune(m), fg, bg
}

// plainAreaCell reports whether all 8 pixels of cell (cx, cy) hold one area tag
// with no other ink over it, and that tag's 1-based index.
func (g *pixelTagGrid) plainAreaCell(cx, cy int) (int32, bool) {
	px, py := cx*2, cy*4
	if px+1 >= g.w || py+3 >= g.h {
		return 0, false
	}
	i := py*g.w + px
	u := g.under[i]
	for end := i + 4*g.w; u != 0 && i < end; i += g.w {
		if g.under[i] != u || g.under[i+1] != u || g.tagIdx[i] != u || g.tagIdx[i+1] != u {
			return 0, false
		}
	}
	return u, u != 0
}

// areaEdge reports whether the area pixel (px, py) has a 4-neighbour that is not
// area (or lies off the grid): a pixel of the area's outline.
func (g *pixelTagGrid) areaEdge(px, py int) bool {
	for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
		x, y := px+d[0], py+d[1]
		if x < 0 || y < 0 || x >= g.w || y >= g.h || g.under[y*g.w+x] == 0 {
			return true
		}
	}
	return false
}
