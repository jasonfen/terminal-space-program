package widgets

// New file: canvas_look.go is a new prod file (ADR 0072 slice 1), and every
// test here is about it.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
)

const (
	bodyHex = "#6B8E4E"
	lineHex = "#E8C547"
	tintHex = "#3DDC84"
)

// styledCell is one cell of a rendered frame with the colours in force.
type styledCell struct {
	r      rune
	fg, bg string // "r;g;b" or ""
}

// parseCells reads a String() frame (24-bit SGR) into rows of cells. A
// reader of the escapes rather than a regexp, so a cell's foreground and
// background are told apart.
func parseCells(out string) [][]styledCell {
	var rows [][]styledCell
	var cur []styledCell
	var fg, bg string
	rs := []rune(out)
	for i := 0; i < len(rs); i++ {
		switch {
		case rs[i] == '\n':
			rows, cur = append(rows, cur), nil
		case rs[i] == 0x1b && i+1 < len(rs) && rs[i+1] == '[':
			j := i + 2
			for rs[j] != 'm' {
				j++
			}
			p := strings.Split(string(rs[i+2:j]), ";")
			if len(p) == 1 && p[0] == "0" {
				fg, bg = "", ""
			}
			for k := 0; k+4 < len(p); k++ {
				if (p[k] == "38" || p[k] == "48") && p[k+1] == "2" {
					v := strings.Join(p[k+2:k+5], ";")
					if p[k] == "38" {
						fg = v
					} else {
						bg = v
					}
				}
			}
			i = j
		default:
			cur = append(cur, styledCell{rs[i], fg, bg})
		}
	}
	return append(rows, cur)
}

// rgb is a hex colour as parseCells prints it.
func rgb(hex string) string {
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "#%02X%02X%02X", &r, &g, &b); err != nil {
		panic(err)
	}
	return fmt.Sprintf("%d;%d;%d", r, g, b)
}

// solidLooks are the looks that draw filled areas as blocks.
var solidLooks = []Look{LookSolidCoarse, LookSolidFine}

// planetScene is a body disk with one solid orbit line drawn across it.
func planetScene(l Look) *Canvas {
	c := NewCanvas(40, 12)
	c.SetLook(l)
	c.SetScale(1)
	c.Clear()
	c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 9, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
	c.PlotDenseLineColored(orbital.Vec3{X: -30, Y: 3}, orbital.Vec3{X: 30, Y: -5}, lineHex, 1)
	return c
}

// Guard: a solid line across a body keeps the body behind it. Red on the dots
// rule, which knocks the body out of the line's cells.
func TestSolidLookLineOverBodyKeepsBodyBehind(t *testing.T) {
	trueColour(t)
	for _, l := range solidLooks {
		n := 0
		for _, row := range parseCells(planetScene(l).String()) {
			for _, cell := range row {
				if cell.fg == rgb(lineHex) && cell.bg == rgb(bodyHex) {
					n++
				}
			}
		}
		if n == 0 {
			t.Fatalf("look %d: no cell has the line as foreground over the body as background", l)
		}
	}
	dots := 0
	for _, row := range parseCells(planetScene(LookDots).String()) {
		for _, cell := range row {
			if cell.bg != "" {
				dots++
			}
		}
	}
	if dots != 0 {
		t.Errorf("dots look has %d cells with a background; it must knock the body out as before", dots)
	}
}

// Guard: a cell at a body's edge draws the body's exact pixels. The scene has
// no line, so every lit pixel is the disk's.
func TestSolidLookEdgeCellIsTheDisksOwnPixels(t *testing.T) {
	trueColour(t)
	for _, l := range solidLooks {
		testEdgeCellIsTheDisksOwnPixels(t, l)
	}
}

func testEdgeCellIsTheDisksOwnPixels(t *testing.T, l Look) {
	t.Helper()
	c := NewCanvas(40, 12)
	c.SetLook(l)
	c.SetScale(1)
	c.Clear()
	c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 9, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
	rows := parseCells(c.String())
	edges := 0
	for y, row := range rows {
		for x, cell := range row {
			lit := c.dc.cells[y*c.dc.stride()+x]
			if lit == 0 || lit == 0xFF {
				continue
			}
			edges++
			want, _, _ := solidGlyph(lit, bodyHex, "")
			if l == LookSolidCoarse {
				want, _, _ = coarseGlyph(lit, bodyHex, "")
			}
			if cell.r != want {
				t.Errorf("look %d: edge cell (%d,%d) lit %08b drew %U, want %U", l, x, y, lit, cell.r, want)
			}
		}
	}
	if edges < 8 {
		t.Fatalf("look %d: only %d edge cells; the fixture does not exercise the rule", l, edges)
	}
}

// Guard: a dotted or dashed line over a body is not drawn there, in each look.
func TestDottedLineOverBodyIsNotDrawnInAnyLook(t *testing.T) {
	trueColour(t)
	acrossBody := []orbital.Vec3{{X: -18, Y: 0}, {X: -2, Y: 0}}
	for _, class := range []LineClass{ClassScenery, ClassPlanned} {
		testDottedOverBody(t, acrossBody, class)
	}
}

func testDottedOverBody(t *testing.T, acrossBody []orbital.Vec3, class LineClass) {
	t.Helper()
	for _, l := range []Look{LookDots, LookSolidCoarse, LookSolidFine} {
		c := NewCanvas(40, 12)
		c.SetLook(l)
		c.SetScale(1)
		c.Clear()
		c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 9, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
		c.PlotPolylineClass(acrossBody, lineHex, class)
		out := c.String()
		if strings.Contains(out, rgb(lineHex)) {
			t.Errorf("look %d: the dotted ring's colour shows over the body", l)
		}
		if !strings.Contains(out, rgb(bodyHex)) {
			t.Fatalf("look %d: no body drawn; the control is blind", l)
		}
	}
	// Positive control: the same line in open space is drawn.
	c := NewCanvas(40, 12)
	c.SetScale(1)
	c.Clear()
	c.PlotPolylineClass(acrossBody, lineHex, class)
	if !strings.Contains(c.String(), rgb(lineHex)) {
		t.Fatal("positive control: a dotted line in open space is not seen")
	}
}

// edgeCell builds one cell: the line on the top row, `body` pixels of body
// below it, the rest empty, and reports whether the body fills the cell's
// background.
func edgeCell(t *testing.T, l Look, bodyPx [][2]int) bool {
	t.Helper()
	c := NewCanvas(4, 4)
	c.SetLook(l)
	c.Clear()
	for _, p := range bodyPx {
		c.dc.Set(p[0], p[1])
		c.pixelTags.setArea(p[0], p[1], CellTag{Color: bodyHex, Backdrop: true})
	}
	for px := 0; px < 2; px++ {
		c.dc.Set(px, 0)
		c.pixelTags.set(px, 0, CellTag{Color: lineHex})
	}
	cell := parseCells(c.String())[0][0]
	if cell.fg != rgb(lineHex) {
		t.Fatalf("the line is not the cell's foreground: %+v", cell)
	}
	return cell.bg == rgb(bodyHex)
}

// Guard: the edge-cell majority rule, with the equal case. A line takes the
// top row (2 pixels); body vs empty share the other 6.
func TestSolidLookEdgeCellMajorityRule(t *testing.T) {
	trueColour(t)
	cases := []struct {
		name string
		body [][2]int
		want bool
	}{
		{"body 2, empty 4: dropped", [][2]int{{0, 1}, {1, 1}}, false},
		{"body 3, empty 3: equal, kept", [][2]int{{0, 1}, {1, 1}, {0, 2}}, true},
		{"body 4, empty 2: kept", [][2]int{{0, 1}, {1, 1}, {0, 2}, {1, 2}}, true},
	}
	for _, l := range solidLooks {
		for _, tc := range cases {
			if got := edgeCell(t, l, tc.body); got != tc.want {
				t.Errorf("look %d, %s: body behind the line = %v, want %v", l, tc.name, got, tc.want)
			}
		}
	}
}

// Guard: no frame emits a corner piece or a middle pair, and every block
// measures one cell. Every one of the 256 masks is drawn, as an edge cell
// (no background) and with a background (a line over a body).
func TestSolidLookNeverEmitsTheLateBlocksAndEveryBlockIsOneCell(t *testing.T) {
	trueColour(t)
	forbidden := map[rune]bool{0x1CEA0: true, 0x1CEA3: true, 0x1CEA8: true, 0x1CEAB: true, 0x1FBE6: true, 0x1FBE7: true}
	for _, withBG := range []bool{false, true} {
		c := NewCanvas(16, 16)
		c.SetLook(LookSolidFine)
		c.Clear()
		for m := 0; m < 256; m++ {
			cx, cy := m%16, m/16
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					bit := uint8(brailleDotBit[dy][dx])
					px, py := cx*2+dx, cy*4+dy
					switch {
					case withBG:
						c.dc.Set(px, py)
						c.pixelTags.setArea(px, py, CellTag{Color: bodyHex, Backdrop: true})
						if uint8(m)&bit != 0 {
							c.pixelTags.set(px, py, CellTag{Color: lineHex})
						}
					case uint8(m)&bit != 0:
						c.dc.Set(px, py)
						c.pixelTags.setArea(px, py, CellTag{Color: bodyHex, Backdrop: true})
					}
				}
			}
		}
		seenOctant := false
		for _, row := range parseCells(c.String()) {
			for _, cell := range row {
				if forbidden[cell.r] {
					t.Errorf("withBG=%v: emitted %U", withBG, cell.r)
				}
				if cell.r >= 0x1CD00 && cell.r <= 0x1CDE5 {
					seenOctant = true
				}
				if w := lipgloss.Width(string(cell.r)); w != 1 {
					t.Errorf("withBG=%v: %U measures %d cells", withBG, cell.r, w)
				}
			}
		}
		if !seenOctant {
			t.Errorf("withBG=%v: no octant drawn; the check is blind", withBG)
		}
	}
	if lipgloss.Width("世") != 2 {
		t.Fatal("positive control: lipgloss does not measure a wide character as 2")
	}
	for r := range forbidden {
		if octantRune[0] == r {
			t.Fatal("table sanity")
		}
	}
}

// Guard: the dots look pays no memory for the under layer, and the look can
// be switched back with nothing left behind.
func TestDotsLookKeepsNoUnderLayer(t *testing.T) {
	c := NewCanvas(40, 12)
	if c.pixelTags.under != nil {
		t.Fatal("a fresh canvas has an under layer")
	}
	c.SetLook(LookSolidFine)
	if len(c.pixelTags.under) != c.pxW*c.pxH {
		t.Fatalf("solid look under layer is %d, want %d", len(c.pixelTags.under), c.pxW*c.pxH)
	}
	c.Resize(60, 20)
	if len(c.pixelTags.under) != 120*80 {
		t.Fatalf("after Resize under layer is %d, want %d", len(c.pixelTags.under), 120*80)
	}
	c.SetLook(LookDots)
	if c.pixelTags.under != nil {
		t.Fatal("dots look still holds an under layer")
	}
}

// Guard: a marker glyph over a solid body sits on the body's colour, not on a
// black square. The cell is in the body's interior.
func TestSolidLookMarkerOverBodyTakesBodyBackground(t *testing.T) {
	trueColour(t)
	for _, l := range []Look{LookDots, LookSolidCoarse, LookSolidFine} {
		c := NewCanvas(40, 12)
		c.SetLook(l)
		c.SetScale(1)
		c.Clear()
		c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 9, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
		c.SetCellLabelColored(15, 5, "@", lipgloss.Color(tintHex))
		cell := parseCells(c.String())[5][15]
		if cell.r != '@' {
			t.Fatalf("look %d: marker not at the cell: %q", l, cell.r)
		}
		wantBG := ""
		if l != LookDots {
			wantBG = rgb(bodyHex)
		}
		if cell.bg != wantBG {
			t.Errorf("look %d: marker background %q, want %q", l, cell.bg, wantBG)
		}
	}
}

// Review A2: a body's own identity glyph is unpinned, so its foreground is the
// cell's majority colour, the body colour. It must not also get that colour as
// its background.
func TestSolidLookUnpinnedGlyphOverItsOwnBodyStaysVisible(t *testing.T) {
	trueColour(t)
	for _, l := range []Look{LookSolidCoarse, LookSolidFine} {
		c := NewCanvas(40, 12)
		c.SetLook(l)
		c.SetScale(1)
		c.Clear()
		c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 9, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
		c.SetCellLabel(15, 5, "@")
		cell := parseCells(c.String())[5][15]
		if cell.r != '@' {
			t.Fatalf("look %d: glyph not at the cell: %q", l, cell.r)
		}
		if cell.fg != "" && cell.fg == cell.bg {
			t.Errorf("look %d: glyph invisible, fg == bg == %q", l, cell.fg)
		}
	}
}

// Guard (checkpoint 1 defect): a vessel mark is dot ink, never an area. The
// active vessel is a 3x3 disk tagged IsVessel plus a pinned glyph overlay; in
// solid fine the glyph must keep its rune and the vessel colour, on a
// background that is not the vessel colour (none in open space, the body's
// over a body). In open space the cells around it stay braille. The disk is
// tried at every sub-cell offset: how many of its pixels land in the glyph's
// cell depends on the alignment, and 4 or more is what used to fill it.
func TestSolidLookVesselGlyphKeepsItsLookInOpenSpaceAndOverABody(t *testing.T) {
	trueColour(t)
	for _, look := range solidLooks {
		testVesselGlyph(t, look)
	}
}

func testVesselGlyph(t *testing.T, look Look) {
	t.Helper()
	body := orbital.Vec3{X: -10}
	for _, tc := range []struct {
		name   string
		x      float64
		wantBG string
		limb   bool // body edge plus an atmosphere ring; neighbours must equal the no-vessel frame
	}{
		{"open space", 25, "", false},
		{"over a body", -10, rgb(bodyHex), false},
		{"on the limb", -1, "", true},
		{"on the atmosphere ring", 1, "", true},
	} {
		for dx := 0.0; dx < 2; dx++ {
			for dy := 0.0; dy < 4; dy++ {
				at := orbital.Vec3{X: tc.x + dx, Y: dy}
				draw := func(vessel bool) [][]styledCell {
					c := NewCanvas(40, 12)
					c.SetLook(look)
					c.SetScale(1)
					c.Clear()
					c.FillColoredDiskTagged(body, 9, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
					if tc.limb {
						c.RingColoredOutlineTagged(body, 11, CellTag{Color: tintHex, Backdrop: true})
					}
					if vessel {
						c.FillColoredDiskTagged(at, 1, CellTag{Color: lineHex, IsVessel: true})
						c.SetCellOverlayColored(at, '▲', lipgloss.Color(lineHex))
					}
					return parseCells(c.String())
				}
				rows, ref := draw(true), draw(false)
				found := false
				for y, row := range rows {
					for x, cell := range row {
						if cell.r != '▲' {
							continue
						}
						found = true
						if cell.fg != rgb(lineHex) || (!tc.limb && cell.bg != tc.wantBG) {
							t.Errorf("%s %v: glyph fg %q bg %q, want fg %q bg %q", tc.name, at, cell.fg, cell.bg, rgb(lineHex), tc.wantBG)
						}
						if tc.limb {
							for ny := range rows {
								for nx := range rows[ny] {
									if (nx != x || ny != y) && rows[ny][nx] != ref[ny][nx] {
										t.Errorf("%s %v: cell (%d,%d) is %+v, want the no-vessel %+v", tc.name, at, nx, ny, rows[ny][nx], ref[ny][nx])
									}
								}
							}
						}
						if tc.wantBG != "" || tc.limb {
							continue
						}
						for ny := y - 1; ny <= y+1; ny++ {
							for nx := x - 1; nx <= x+1; nx++ {
								if n := rows[ny][nx]; (nx != x || ny != y) && (n.r < 0x2800 || n.r > 0x28FF || n.bg != "") {
									t.Errorf("%s %v: neighbour (%d,%d) is %U bg %q, want braille", tc.name, at, nx, ny, n.r, n.bg)
								}
							}
						}
					}
				}
				if !found {
					t.Errorf("%s %v: the glyph rune is not in the frame", tc.name, at)
				}
			}
		}
	}
}

// Guard: the sextant table is Unicode's (checked by name, "SEXTANT-<cells>",
// cells numbered 1 2 / 3 4 / 5 6), and the coarse look folds pixel rows 0,
// 1 or 2, 3 onto sextant rows 0, 1, 2 with every block one cell wide and no
// octant anywhere in the frame.
func TestSolidCoarseSextantTableRowFoldAndNoOctants(t *testing.T) {
	trueColour(t)
	want := [64]rune{0x20, 0x1FB00, 0x1FB01, 0x1FB02, 0x1FB03, 0x1FB04, 0x1FB05, 0x1FB06, 0x1FB07, 0x1FB08, 0x1FB09, 0x1FB0A, 0x1FB0B, 0x1FB0C, 0x1FB0D, 0x1FB0E, 0x1FB0F, 0x1FB10, 0x1FB11, 0x1FB12, 0x1FB13, 0x258C, 0x1FB14, 0x1FB15, 0x1FB16, 0x1FB17, 0x1FB18, 0x1FB19, 0x1FB1A, 0x1FB1B, 0x1FB1C, 0x1FB1D, 0x1FB1E, 0x1FB1F, 0x1FB20, 0x1FB21, 0x1FB22, 0x1FB23, 0x1FB24, 0x1FB25, 0x1FB26, 0x1FB27, 0x2590, 0x1FB28, 0x1FB29, 0x1FB2A, 0x1FB2B, 0x1FB2C, 0x1FB2D, 0x1FB2E, 0x1FB2F, 0x1FB30, 0x1FB31, 0x1FB32, 0x1FB33, 0x1FB34, 0x1FB35, 0x1FB36, 0x1FB37, 0x1FB38, 0x1FB39, 0x1FB3A, 0x1FB3B, 0x2588}
	for m := range want {
		if got := sextantRune(uint8(m)); got != want[m] {
			t.Errorf("sextant pattern %06b = %U, want %U", m, got, want[m])
		}
	}
	// Row fold: a lone lit pixel on row 0 is sextant cell 1 (left) / 2, rows 1
	// and 2 both light the middle row, row 3 the bottom.
	for dy, wantRow := range []int{0, 1, 1, 2} {
		for dx := 0; dx < 2; dx++ {
			r, _, _ := coarseGlyph(uint8(brailleDotBit[dy][dx]), bodyHex, "")
			if exp := sextantRune(1 << (wantRow*2 + dx)); r != exp {
				t.Errorf("pixel row %d col %d drew %U, want %U", dy, dx, r, exp)
			}
		}
	}
	c := NewCanvas(16, 16)
	c.SetLook(LookSolidCoarse)
	c.Clear()
	for m := 0; m < 256; m++ {
		for dy := 0; dy < 4; dy++ {
			for dx := 0; dx < 2; dx++ {
				if uint8(m)&uint8(brailleDotBit[dy][dx]) != 0 {
					px, py := (m%16)*2+dx, (m/16)*4+dy
					c.dc.Set(px, py)
					c.pixelTags.setArea(px, py, CellTag{Color: bodyHex, Backdrop: true})
				}
			}
		}
	}
	seen := false
	for _, row := range parseCells(c.String()) {
		for _, cell := range row {
			if cell.r >= 0x1CD00 && cell.r <= 0x1CEFF || cell.r == 0x1FBE6 || cell.r == 0x1FBE7 {
				t.Errorf("coarse frame emitted the octant-range character %U", cell.r)
			}
			if cell.r >= 0x1FB00 && cell.r <= 0x1FB3B {
				seen = true
			}
			if w := lipgloss.Width(string(cell.r)); w != 1 {
				t.Errorf("%U measures %d cells", cell.r, w)
			}
		}
	}
	if !seen {
		t.Error("no sextant drawn; the check is blind")
	}
}

// Guard (ADR 0072 slice 3): a hull is a filled area in the solid looks (a
// full block in the hull's colour, whether it is stamped as a rectangle or
// as scanlines) and dot ink in the dots look; a Backdrop-and-Sparse scenery
// line (the Proximity V-bar) is never an area, so it stays braille.
func TestSolidLookHullIsAnAreaButSceneryLinesAreNot(t *testing.T) {
	trueColour(t)
	const hullHex = "#C04040"
	hullAt := func(c *Canvas, scan bool) {
		if scan {
			for py := 4; py < 12; py++ {
				c.PlotDenseLineTagged(orbital.Vec3{X: 0, Y: -float64(py)}, orbital.Vec3{X: 7, Y: -float64(py)}, CellTag{Color: hullHex, IsVessel: true, Area: true})
			}
			return
		}
		c.FillRectAnchored(orbital.Vec3{}, orbital.Vec3{X: 4, Y: -8}, 8, 8, hullHex)
	}
	for _, scan := range []bool{false, true} {
		for _, l := range []Look{LookDots, LookSolidCoarse, LookSolidFine} {
			c := NewCanvas(20, 8)
			c.SetLook(l)
			c.SetScale(1)
			c.Clear()
			hullAt(c, scan)
			c.PlotPolylineClass([]orbital.Vec3{{X: -30, Y: 8}, {X: 30, Y: 8}}, lipgloss.Color(lineHex), ClassScenery)
			full, hullBraille, sceneryBlocks, sceneryDots := 0, 0, 0, 0
			for _, row := range parseCells(c.String()) {
				for _, cell := range row {
					switch {
					case cell.fg == rgb(hullHex) && cell.r == 0x2588:
						full++
					case cell.fg == rgb(hullHex) && cell.r >= 0x2800 && cell.r <= 0x28FF:
						hullBraille++
					case cell.fg == rgb(lineHex) && !(cell.r >= 0x2800 && cell.r <= 0x28FF):
						sceneryBlocks++
					case cell.fg == rgb(lineHex):
						sceneryDots++
					}
				}
			}
			if sceneryBlocks != 0 {
				t.Errorf("scan=%v look %d: %d scenery cells drew as blocks", scan, l, sceneryBlocks)
			}
			if sceneryDots+sceneryBlocks == 0 {
				t.Fatalf("scan=%v look %d: the scenery line is not on the canvas; the control is blind", scan, l)
			}
			if l == LookDots && (full != 0 || hullBraille == 0) {
				t.Errorf("scan=%v dots: hull full blocks %d braille %d, want braille only", scan, full, hullBraille)
			}
			if l != LookDots && full == 0 {
				t.Errorf("scan=%v look %d: the hull drew no full block", scan, l)
			}
		}
	}
}
