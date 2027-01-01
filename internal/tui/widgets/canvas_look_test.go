package widgets

// New file: canvas_look.go is a new prod file (ADR 0072 slice 1), and every
// test here is about it.

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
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
			if len(p) == 1 && (p[0] == "0" || p[0] == "") {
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
			c.PlotPolylineClass([]orbital.Vec3{{X: -30, Y: 8}, {X: 30, Y: 8}}, render.Color(lineHex), ClassScenery)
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

// ---- #1077: the player's own orbit is solid in both solid looks ----

const (
	ownHex   = "#FFD93C"
	otherHex = "#FF5FAF"
	ringHex  = "#5FC9E8"
)

// maskOfRune is the lit pixels of an octant block (the table, run backwards).
func maskOfRune(r rune) (uint8, bool) {
	for m, o := range octantRune {
		if o == r {
			return uint8(m), true
		}
	}
	return 0, false
}

func isBraille(r rune) bool { return r >= 0x2800 && r <= 0x28FF }

// ownOrbitScene is a body disk of 14 px with the player's own orbit round it,
// tilted so one half passes in front of the disk and the other behind it, and
// wide enough to leave the disk. extra is drawn after the orbit.
func ownOrbitScene(l Look, own bool, extra func(c *Canvas)) *Canvas {
	c := NewCanvas(60, 20)
	c.SetLook(l)
	c.SetScale(1)
	c.Clear()
	c.FillColoredDiskTagged(orbital.Vec3{}, 14, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
	c.DrawEllipseClassCachedTagged("own", orbital.Elements{A: 30, I: 1.2}, orbital.Vec3{}, 360, ClassReal, orbital.Vec3{}, 14,
		CellTag{Color: ownHex, Owner: "own", OwnLine: own})
	if extra != nil {
		extra(c)
	}
	return c
}

// ownPixels lists the pixels whose top tag is the own orbit's.
func ownPixels(c *Canvas) (pts [][2]int, sparse int) {
	g := &c.pixelTags
	for i, idx := range g.tagIdx {
		if idx == 0 || !g.tags[idx-1].OwnLine {
			continue
		}
		pts = append(pts, [2]int{i % g.w, i / g.w})
		if g.tags[idx-1].Sparse {
			sparse++
		}
	}
	return pts, sparse
}

// litBy reports whether the cell's glyph lights pixel (px, py) in colour col.
func litBy(cells [][]styledCell, px, py int, col string) bool {
	cell := cells[py/4][px/2]
	m, ok := maskOfRune(cell.r)
	if !ok {
		return false
	}
	bit := uint8(brailleDotBit[py%4][px%2])
	switch {
	case cell.fg == col:
		return m&bit != 0
	case cell.bg == col:
		return m&bit == 0
	}
	return false
}

// Guard: in both solid looks the own orbit is solid ink all the way round (far
// side included, even off the disk), blocks only, no braille dot and no piece
// some terminals lack; every one of its pixels is lit in its colour. Red when
// OwnLine is off (the far side is dotted, the off-disk ink is braille).
func TestOwnOrbitIsSolidOffTheDiskInBothSolidLooks(t *testing.T) {
	forbidden := map[rune]bool{0x1CEA0: true, 0x1CEA3: true, 0x1CEA8: true, 0x1CEAB: true, 0x1FBE6: true, 0x1FBE7: true}
	for _, l := range solidLooks {
		c := ownOrbitScene(l, true, nil)
		pts, sparse := ownPixels(c)
		if len(pts) < 100 || sparse != 0 {
			t.Fatalf("look %d: %d own pixels, %d dotted; want a full solid circle", l, len(pts), sparse)
		}
		cells := parseCells(c.String())
		off := 0
		for _, row := range cells {
			for _, cell := range row {
				if cell.fg != rgb(ownHex) && cell.bg != rgb(ownHex) {
					continue
				}
				if isBraille(cell.r) || forbidden[cell.r] {
					t.Errorf("look %d: own line drew %U", l, cell.r)
				}
				if cell.bg == "" {
					off++
				}
			}
		}
		if off == 0 {
			t.Fatalf("look %d: no own-line cell off the disk; the check is blind", l)
		}
		if l == LookSolidFine {
			for _, p := range pts {
				if !litBy(cells, p[0], p[1], rgb(ownHex)) {
					t.Fatalf("look %d: own pixel %v is not lit in the line's colour", l, p)
				}
			}
		}
	}
	if _, sparse := ownPixels(ownOrbitScene(LookSolidFine, false, nil)); sparse != 0 {
		t.Log("control: without OwnLine the far side is dotted, as intended")
	}
	if pts, sparse := ownPixels(ownOrbitScene(LookSolidFine, false, nil)); len(pts) != 0 || sparse != 0 {
		t.Fatal("control: pixels counted as own with OwnLine off")
	}
}

// Guard: the far half is hidden where the disk covers it and drawn where it
// does not; the near half is never hidden. Every pixel over the disk must lie
// on one side of the centre line (the near arc), pixels of the other arc must
// exist off the disk, and the near arc has the same pixel count as in the dots
// look (the equal case: solid changes the far side only).
func TestOwnOrbitFarSideHiddenOnlyBehindTheDisk(t *testing.T) {
	cx, cy := 60, 40 // canvas centre, px
	inDisk := func(p [2]int) bool {
		dx, dy := p[0]-cx, p[1]-cy
		return dx*dx+dy*dy <= 14*14
	}
	sign := func(v int) int {
		switch {
		case v > 0:
			return 1
		case v < 0:
			return -1
		}
		return 0
	}
	// split returns the near side's sign and the pixel counts of both arcs
	// off the disk plus the count over it.
	split := func(l Look) (near, nearN, farOff, over int) {
		pts, _ := ownPixels(ownOrbitScene(l, true, nil))
		for _, p := range pts {
			if inDisk(p) {
				over++
				if s := sign(p[1] - cy); s != 0 {
					if near != 0 && s != near {
						t.Fatalf("look %d: own pixels over the disk on both sides of the centre line: the far side shows through", l)
					}
					near = s
				}
			}
		}
		for _, p := range pts {
			switch s := sign(p[1] - cy); {
			case s == near:
				nearN++
			case s == -near && !inDisk(p):
				farOff++
			}
		}
		return
	}
	_, dotsNear, _, _ := split(LookDots)
	for _, l := range solidLooks {
		near, nearN, farOff, over := split(l)
		if over == 0 || near == 0 {
			t.Fatalf("look %d: no own pixel over the disk; the near side is hidden or the check is blind", l)
		}
		if farOff == 0 {
			t.Fatalf("look %d: far side missing off the disk", l)
		}
		if nearN != dotsNear {
			t.Errorf("look %d: near arc has %d pixels, dots look %d", l, nearN, dotsNear)
		}
	}
	// Positive control: with no disk cut (bodyPxR 0) the far side does show
	// over the disk, so the one-sided result above is the cut at work.
	c := NewCanvas(60, 20)
	c.SetLook(LookSolidFine)
	c.SetScale(1)
	c.Clear()
	c.DrawEllipseClassCachedTagged("own", orbital.Elements{A: 30, I: 1.2}, orbital.Vec3{}, 360, ClassReal, orbital.Vec3{}, 0, CellTag{Color: ownHex, OwnLine: true})
	pts, _ := ownPixels(c)
	sides := map[int]bool{}
	for _, p := range pts {
		if inDisk(p) {
			sides[sign(p[1]-cy)] = true
		}
	}
	if !sides[1] || !sides[-1] {
		t.Fatalf("positive control: without the cut the orbit should cross the disk on both sides, got %v", sides)
	}
}

// Guard: a cell holding any pattern of the own line's pixels, over any pattern
// of disk pixels (none, a corner, a half, all), never draws a braille dot or a
// piece some terminals lack, and lights every own pixel in the line's colour.
// This is the lower edge of the disk: the cell with the line and only a little
// body used to fall back to U+2801. Red when the nearest-piece fallback is
// taken out (the corner masks come out as braille).
func TestOwnLineCellNeverBrailleAtTheDiskEdge(t *testing.T) {
	forbidden := map[rune]bool{0x1CEA0: true, 0x1CEA3: true, 0x1CEA8: true, 0x1CEAB: true, 0x1FBE6: true, 0x1FBE7: true}
	areas := []uint8{0x00, 0x01, 0x80, 0x0F, 0xF0, 0x55, 0xAA, 0x3C, 0xFE, 0xFF}
	for _, l := range solidLooks {
		c := NewCanvas(64, len(areas)*4)
		c.SetLook(l)
		c.Clear()
		for ai, a := range areas {
			for m := 1; m < 256; m++ {
				cx, cy := m%64+0, ai*4+m/64
				for dy := 0; dy < 4; dy++ {
					for dx := 0; dx < 2; dx++ {
						bit := uint8(brailleDotBit[dy][dx])
						px, py := cx*2+dx, cy*4+dy
						if a&bit != 0 {
							c.dc.Set(px, py)
							c.pixelTags.setArea(px, py, CellTag{Color: bodyHex, Backdrop: true})
						}
						if uint8(m)&bit != 0 {
							c.dc.Set(px, py)
							c.pixelTags.set(px, py, CellTag{Color: ownHex, OwnLine: true})
						}
					}
				}
			}
		}
		cells := parseCells(c.String())
		seen := 0
		for ai, a := range areas {
			for m := 1; m < 256; m++ {
				cx, cy := m%64, ai*4+m/64
				cell := cells[cy][cx]
				if isBraille(cell.r) || forbidden[cell.r] {
					t.Fatalf("look %d area %#02x own %#02x: drew %U", l, a, m, cell.r)
				}
				if cell.fg != rgb(ownHex) && cell.bg != rgb(ownHex) {
					t.Fatalf("look %d area %#02x own %#02x: no own colour in the cell (%U)", l, a, m, cell.r)
				}
				seen++
				if l == LookSolidFine {
					for dy := 0; dy < 4; dy++ {
						for dx := 0; dx < 2; dx++ {
							if uint8(m)&uint8(brailleDotBit[dy][dx]) != 0 && !litBy(cells, cx*2+dx, cy*4+dy, rgb(ownHex)) {
								t.Fatalf("look %d area %#02x own %#02x: pixel (%d,%d) not lit in the line's colour", l, a, m, dx, dy)
							}
						}
					}
				}
			}
		}
		if seen != len(areas)*255 {
			t.Fatalf("look %d: checked %d cells", l, seen)
		}
	}
}

// Guard: where the own line shares a cell with ring or dotted ink, or with
// another line, the own line is what the cell shows: its pixels, in its
// colour, as blocks, in either draw order. The other ink gives way in that
// cell. Red without the pixel-tag rule (ring ink takes the pixel) and without
// the own-first cell rule (another line's pixels turn the cell back to braille).
func TestOwnLineWinsASharedCell(t *testing.T) {
	own := [][2]int{{0, 0}, {1, 1}}
	other := [][2]int{{0, 2}, {1, 3}}
	kinds := []struct {
		name string
		tag  CellTag
	}{
		{"ring dots", CellTag{Color: ringHex, Backdrop: true, Sparse: true}},
		{"scenery line", CellTag{Color: ringHex, Backdrop: true}},
		{"another strong line", CellTag{Color: otherHex}},
	}
	for _, l := range solidLooks {
		for _, k := range kinds {
			for _, ownFirst := range []bool{true, false} {
				c := NewCanvas(4, 2)
				c.SetLook(l)
				c.Clear()
				put := func(pts [][2]int, tag CellTag) {
					for _, p := range pts {
						c.dc.Set(p[0], p[1])
						c.pixelTags.set(p[0], p[1], tag)
					}
				}
				ownTag := CellTag{Color: ownHex, OwnLine: true}
				other := other
				if k.tag.Backdrop || k.tag.Sparse {
					other = append([][2]int{{0, 0}}, other...) // ring ink on an own pixel
				}
				if ownFirst {
					put(own, ownTag)
					put(other, k.tag)
				} else {
					put(other, k.tag)
					put(own, ownTag)
				}
				cell := parseCells(c.String())[0][0]
				if isBraille(cell.r) || cell.fg != rgb(ownHex) {
					t.Errorf("look %d %s ownFirst=%v: cell is %U fg %q, want an own-colour block", l, k.name, ownFirst, cell.r, cell.fg)
				}
				if l == LookSolidFine {
					for _, p := range own {
						if !litBy(parseCells(c.String()), p[0], p[1], rgb(ownHex)) {
							t.Errorf("look %d %s ownFirst=%v: own pixel %v not lit", l, k.name, ownFirst, p)
						}
					}
				}
			}
		}
	}
}

// Guard: the dots look ignores the own-line flag: the same frame, byte for
// byte, with and without it, far side stipple included. Red if the flag changes
// the dots look's spacing or cells.
func TestOwnLineFlagChangesNothingInTheDotsLook(t *testing.T) {
	a := ownOrbitScene(LookDots, true, nil).String()
	b := ownOrbitScene(LookDots, false, nil).String()
	if a != b {
		t.Error("the dots look draws the own orbit differently with OwnLine set")
	}
	if _, sparse := ownPixels(ownOrbitScene(LookDots, true, nil)); sparse == 0 {
		t.Error("control: the dots look's far side should still be dotted")
	}
	// Other lines keep their stipple in the solid look: only OwnLine ink is
	// solid on the far side.
	c := ownOrbitScene(LookSolidFine, false, func(c *Canvas) {
		c.DrawEllipseClassCachedTagged("other", orbital.Elements{A: 30, I: 1.2}, orbital.Vec3{}, 360, ClassReal, orbital.Vec3{}, 14, CellTag{Color: otherHex, Owner: "other"})
	})
	sparse := 0
	g := &c.pixelTags
	for _, idx := range g.tagIdx {
		if idx != 0 && g.tags[idx-1].Color == otherHex && g.tags[idx-1].Sparse {
			sparse++
		}
	}
	if sparse == 0 {
		t.Error("another line's far side is no longer dotted in a solid look")
	}
}

// Guard: F8 while paused redraws the far side in the new look, both ways, from
// the curve cache. The key holds the far spacing, so the cached dotted far
// side is not replayed in a solid look, nor the solid one in dots. Red if the
// far spacing is left out of the cache key.
func TestOwnOrbitFarSideFollowsALookChangeThroughTheCurveCache(t *testing.T) {
	c := ownOrbitScene(LookDots, true, nil)
	dots := c.String()
	_, dotSparse := ownPixels(c)
	for _, l := range []Look{LookSolidFine, LookDots, LookSolidCoarse, LookDots} {
		c.SetLook(l)
		c.Clear()
		c.FillColoredDiskTagged(orbital.Vec3{}, 14, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
		c.DrawEllipseClassCachedTagged("own", orbital.Elements{A: 30, I: 1.2}, orbital.Vec3{}, 360, ClassReal, orbital.Vec3{}, 14,
			CellTag{Color: ownHex, Owner: "own", OwnLine: true})
		_, sparse := ownPixels(c)
		switch {
		case l != LookDots && sparse != 0:
			t.Fatalf("look %d after a change: far side still dotted (%d dotted pixels)", l, sparse)
		case l == LookDots && sparse != dotSparse:
			t.Fatalf("back in dots: %d dotted pixels, first frame had %d", sparse, dotSparse)
		}
		if l == LookDots && c.String() != dots {
			t.Fatal("back in dots the frame differs from the first dots frame")
		}
	}
	if dotSparse == 0 {
		t.Fatal("control: the dots frame has no dotted far side")
	}
}

// Guard: the nearest-piece table keeps every original pixel, adds only pixels
// that share an edge with an original pixel (never a square off the line), uses
// no piece some terminals lack, and is left/right symmetric (a line and its
// mirror image draw as mirror images). Red on the table that picked the lowest
// tied mask: 0x40 became 0x41 and 0x80 became 0x81, a corner plus the far top
// corner, and 0x30 became 0x31.
func TestOffDiscMaskAddsOnlyEdgeAdjacentPixelsAndIsSymmetric(t *testing.T) {
	forbidden := map[rune]bool{0x1CEA0: true, 0x1CEA3: true, 0x1CEA8: true, 0x1CEAB: true, 0x1FBE6: true, 0x1FBE7: true}
	type px struct{ x, y int }
	var at [8]px
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			at[bitsIndex(uint8(brailleDotBit[dy][dx]))] = px{dx, dy}
		}
	}
	mirror := func(m uint8) (o uint8) {
		for i := 0; i < 8; i++ {
			if m&(1<<i) != 0 {
				p := px{1 - at[i].x, at[i].y}
				for j := 0; j < 8; j++ {
					if at[j] == p {
						o |= 1 << j
					}
				}
			}
		}
		return o
	}
	changed := 0
	for m := 0; m < 256; m++ {
		o := offDiscMask[m]
		if o&uint8(m) != uint8(m) {
			t.Fatalf("mask %#02x: result %#02x drops an original pixel", m, o)
		}
		if forbidden[octantRune[o]] {
			t.Errorf("mask %#02x: result %#02x is a piece some terminals lack", m, o)
		}
		if int(o) != m {
			changed++
		}
		for i := 0; i < 8; i++ {
			if o&(1<<i) == 0 || uint8(m)&(1<<i) != 0 {
				continue
			}
			ok := false
			for j := 0; j < 8; j++ {
				d := abs8(at[i].x-at[j].x) + abs8(at[i].y-at[j].y)
				if uint8(m)&(1<<j) != 0 && d == 1 {
					ok = true
				}
			}
			if !ok {
				t.Errorf("mask %#02x -> %#02x: added pixel %v touches no original pixel by an edge", m, o, at[i])
			}
		}
		if mirror(offDiscMask[m]) != offDiscMask[mirror(uint8(m))] {
			t.Errorf("mask %#02x -> %#02x but its mirror %#02x -> %#02x", m, o, mirror(uint8(m)), offDiscMask[mirror(uint8(m))])
		}
	}
	if changed != 6 {
		t.Errorf("%d masks changed, want exactly the six pieces some terminals lack", changed)
	}
}

func bitsIndex(b uint8) int {
	for i := 0; i < 8; i++ {
		if b == 1<<i {
			return i
		}
	}
	panic("not a single bit")
}

func abs8(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// Guard: in the coarse look, off every disc, the own line lights exactly the
// sextants its pixels fall in: no stray square beside the line, none missing.
// Drawn through the canvas, so a table of extra pixels slipped into the coarse
// path shows. Red if the coarse path took the nearest-piece table.
func TestCoarseOwnLineLightsOnlySextantsHoldingItsPixels(t *testing.T) {
	c := NewCanvas(64, 4)
	c.SetLook(LookSolidCoarse)
	c.Clear()
	for m := 1; m < 256; m++ {
		cx, cy := m%64, m/64
		for dy := 0; dy < 4; dy++ {
			for dx := 0; dx < 2; dx++ {
				if uint8(m)&uint8(brailleDotBit[dy][dx]) != 0 {
					c.dc.Set(cx*2+dx, cy*4+dy)
					c.pixelTags.set(cx*2+dx, cy*4+dy, CellTag{Color: ownHex, OwnLine: true})
				}
			}
		}
	}
	cells := parseCells(c.String())
	for m := 1; m < 256; m++ {
		var want uint8
		for i := 0; i < 8; i++ {
			if m&(1<<i) != 0 {
				want |= sextantFold[i]
			}
		}
		if got := cells[m/64][m%64].r; got != sextantRune(want) {
			t.Fatalf("mask %#02x: coarse drew %U, want %U (the sextants of its own pixels only)", m, got, sextantRune(want))
		}
	}
}

// #1077: an edge cell is one block in one colour, so the haze (a ring one pixel
// thick on the disk) lost to the body whenever it was the minority of its cell:
// the drawn disk showed no haze at the top and bottom edges. Drawn through the
// canvas, for the three haze colours of Earth, Mars and Daemon, a lit disk at
// three sizes in both solid looks: every edge cell that holds a haze pixel is
// drawn in the haze.
func TestSolidLookEdgeCellsOfAHazedDiskAreDrawnInTheHaze(t *testing.T) {
	hazes := []string{"#6FA8D6", "#F7D3A8", "#BFE6A0"}
	for _, l := range solidLooks {
		for hi, haze := range hazes {
			for _, r := range []int{12, 20, 40} {
				c := NewCanvas(50, 50)
				c.SetLook(l)
				c.SetScale(1)
				c.Clear()
				inDisk := func(dx, dy int) bool { return dx*dx+dy*dy <= r*r }
				body := []string{"#1F5F94", "#B7553A", "#5FA84E"}[hi]
				c.FillTexturedDiskTagged(orbital.Vec3{}, r, func(dx, dy int) render.Color {
					if !inDisk(dx+1, dy) || !inDisk(dx-1, dy) || !inDisk(dx, dy+1) || !inDisk(dx, dy-1) {
						return render.Color(haze)
					}
					return render.Color(body)
				}, CellTag{BodyID: "p", Backdrop: true})
				cells := parseCells(c.String())
				cx, cy := c.cols, c.rows*2 // canvas centre in pixels: (2*cols/2, 4*rows/2)
				edge, bad := 0, 0
				for row, rowCells := range cells {
					for col, cell := range rowCells {
						hazy, empty := false, false
						for dy := 0; dy < 4; dy++ {
							for dx := 0; dx < 2; dx++ {
								x, y := col*2+dx-cx, row*4+dy-cy
								if !inDisk(x, y) {
									empty = true
								} else if !inDisk(x+1, y) || !inDisk(x-1, y) || !inDisk(x, y+1) || !inDisk(x, y-1) {
									hazy = true
								}
							}
						}
						if !hazy || !empty {
							continue
						}
						edge++
						if cell.fg != rgb(haze) {
							bad++
						}
					}
				}
				if edge < 8 {
					t.Fatalf("look %d haze %s r=%d: only %d edge cells found, the check is not looking", l, haze, r, edge)
				}
				if bad != 0 {
					t.Errorf("look %d haze %s r=%d: %d of %d edge cells are not drawn in the haze", l, haze, r, bad, edge)
				}
			}
		}
	}
}

// Guard: another vessel's dim orbit (Under) on or beside your own orbit never
// takes a cell your orbit is in, in any look, so a spent stage left in your
// orbit doesn't turn your yellow line grey (Jason 2026-12-04). Without Under
// the same line takes some, so the check can see a takeover.
func TestUnderLineNeverTakesOwnLineCells(t *testing.T) {
	const otherHex = render.Color("#5F5F5F")
	el := orbital.Elements{A: 30}
	draw := func(l Look, other *orbital.Elements, under bool) *Canvas {
		c := NewCanvas(60, 20)
		c.SetLook(l)
		c.SetScale(1)
		c.Clear()
		c.DrawEllipseClassCachedTagged("own", el, orbital.Vec3{}, 360, ClassReal, orbital.Vec3{}, 0, CellTag{Color: ownHex, Owner: "own", OwnLine: true})
		if other != nil {
			c.DrawEllipseClassCachedTagged("other", *other, orbital.Vec3{}, 180, ClassReal, orbital.Vec3{}, 0, CellTag{Color: otherHex, Owner: "other", Under: under})
		}
		return c
	}
	// The same orbit, and one half a pixel outside it (other pixels in the
	// same cells, where the cell's colour vote decides).
	for _, otherEl := range []orbital.Elements{el, {A: 30.5}} {
		for _, l := range []Look{LookDots, LookSolidCoarse, LookSolidFine} {
			alone := draw(l, nil, false)
			lost := map[bool]int{}
			cells := 0
			for _, under := range []bool{true, false} {
				c := draw(l, &otherEl, under)
				for col := 0; col < c.Cols(); col++ {
					for row := 0; row < c.Rows(); row++ {
						if alone.CountColorIn(ownHex, col, row, col, row) == 0 {
							continue
						}
						if under {
							cells++
						}
						if c.CountColorIn(ownHex, col, row, col, row) == 0 {
							lost[under]++
						}
					}
				}
			}
			if cells == 0 {
				t.Fatalf("look %d: your orbit drew no cells", l)
			}
			if lost[true] != 0 {
				t.Errorf("look %d, other A %.1f: %d of your orbit's %d cells went grey under another vessel's line", l, otherEl.A, lost[true], cells)
			}
			if lost[false] == 0 {
				t.Fatalf("look %d, other A %.1f: control: without Under the other line took no cell, so the check is blind", l, otherEl.A)
			}
		}
	}
}

// #1071 guards. Each is red under the mutation named in its comment.

// accentHex survives the colour round trip exactly (tintHex does not).
const accentHex = "#C04040"

// Guard (#1071): the vessel mark is clipped to its own cell in solid looks
// only. In the dots look a radius-3 mark reaches into neighbour cells, as it
// did before ADR 0072. Red when `inCell` drops its `c.look != LookDots`.
func TestDotsLookVesselMarkIsNotClippedToItsCell(t *testing.T) {
	for _, l := range []Look{LookDots, LookSolidFine} {
		c := NewCanvas(40, 12)
		c.SetLook(l)
		c.SetScale(1)
		c.Clear()
		at := orbital.Vec3{X: 5, Y: 0}
		cx, cy, _ := c.Project(at)
		c.FillColoredDiskTagged(at, 3, CellTag{Color: lineHex, IsVessel: true})
		outside := 0
		for py := cy - 3; py <= cy+3; py++ {
			for px := cx - 3; px <= cx+3; px++ {
				if (px/2 != cx/2 || py/4 != cy/4) && c.pixelTags.tagIdx[py*c.pixelTags.w+px] != 0 {
					outside++
				}
			}
		}
		if (l == LookDots) != (outside > 0) {
			t.Errorf("look %d: %d mark pixels outside the centre cell; dots must draw them, solid looks must not", l, outside)
		}
	}
}

// Guard (#1071): an all-body cell shows two texture colours, one as the
// glyph and one as the background (decision 3 rule 3). Red when the second
// colour is dropped in the all-body branch.
func TestSolidLookAllBodyCellShowsTwoTextureColours(t *testing.T) {
	for _, l := range solidLooks {
		c := NewCanvas(40, 12)
		c.SetLook(l)
		c.SetScale(1)
		c.Clear()
		c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 9, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
		c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 4, CellTag{Color: accentHex, BodyID: "x", Backdrop: true})
		two := 0
		for _, row := range parseCells(c.String()) {
			for _, cell := range row {
				if (cell.fg == rgb(bodyHex) && cell.bg == rgb(accentHex)) || (cell.fg == rgb(accentHex) && cell.bg == rgb(bodyHex)) {
					two++
				}
			}
		}
		if two == 0 {
			t.Errorf("look %d: no cell shows both texture colours (glyph and background)", l)
		}
	}
}

// A third colour in a full cell is drawn as the closer of the cell's two: one
// pixel of a hull's shaded side, between the lit side and the planet behind,
// stays hull (ADR 0080). Equally close, it takes the second colour.
func TestSolidLookThirdColourTakesTheCloserOfTwo(t *testing.T) {
	for _, tc := range []struct {
		third string
		hull  int // pixels of the cell in the hull's colour
	}{{"#A0A0A0", 5}, {"#205080", 4}, {"#808080", 4}} {
		c := NewCanvas(4, 4)
		c.SetLook(LookSolidFine)
		c.Clear()
		for i := range 8 {
			col := "#C0C0C0"
			if i == 4 {
				col = tc.third
			} else if i > 4 {
				col = "#404040"
			}
			c.SetAreaDot(i%2, i/2, CellTag{Color: render.Color(col), Area: true})
		}
		// The top two pixel rows are hull; pixel 4 is the third row's left one.
		cell := parseCells(c.String())[0][0]
		want := uint8(0)
		for i := range tc.hull {
			want |= uint8(brailleDotBit[i/2][i%2])
		}
		if got := octantRune[want]; cell.r != got && cell.r != octantRune[^want] {
			t.Errorf("third colour %s: the cell is %U, want %U (%d pixels of hull)", tc.third, cell.r, got, tc.hull)
		}
	}
}

// A hull's dot never shows the planet behind it, nor the planet's dot the hull,
// whatever tones share the cell (#1175: blue gaps in a grey Falcon over the sea,
// where dark grey is closer to blue than to light grey).
func TestSolidLookHullNeverShowsThePlanetThroughIt(t *testing.T) {
	const sea = "#1F5F95"
	tones := []string{"#141416", "#555555", "#9A9AA0", "#E8E8EE"}
	for shape := 1; shape < 255; shape++ { // which of the 8 dots are hull; neither none nor all
		for shift := range 16 {
			c := NewCanvas(4, 4)
			c.SetLook(LookSolidFine)
			c.Clear()
			want := uint8(0)
			for i := range 8 {
				tag := CellTag{Color: sea, Backdrop: true}
				if shape>>i&1 != 0 {
					tag = CellTag{Color: render.Color(tones[(shift+i*(1+shift/4))%4]), Area: true}
					want |= uint8(brailleDotBit[i/2][i%2])
				}
				c.SetAreaDot(i%2, i/2, tag)
			}
			cell := parseCells(c.String())[0][0]
			hull, seaSide := cell.r == octantRune[want], cell.bg
			if !hull && cell.r == octantRune[^want] { // drawn the other way round
				hull, seaSide = true, cell.fg
			}
			if !hull || seaSide != rgb(sea) {
				t.Fatalf("hull dots %08b, tones %d: the cell is %U with %v on %v, want the hull's outline %U over the sea", want, shift, cell.r, cell.fg, cell.bg, octantRune[want])
			}
		}
	}
}

// Guard (#1071): a ring or atmosphere line over an all-body cell draws its
// pixels over the body (decision 3 rule 2). Red when the `lineMask` branch of
// solidCell is deleted.
func TestSolidLookRingLineOverAllBodyCellKeepsBodyBehind(t *testing.T) {
	for _, l := range solidLooks {
		c := NewCanvas(40, 12)
		c.SetLook(l)
		c.SetScale(1)
		c.Clear()
		c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 9, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
		c.RingColoredOutlineTagged(orbital.Vec3{X: -10}, 4, CellTag{Color: accentHex, Backdrop: true})
		n := 0
		for _, row := range parseCells(c.String()) {
			for _, cell := range row {
				if cell.fg == rgb(accentHex) && cell.bg == rgb(bodyHex) {
					n++
				}
			}
		}
		if n == 0 {
			t.Errorf("look %d: no cell has the ring over the body as background", l)
		}
	}
}

// Guard (#1071): an overlay glyph takes the body's colour as background when
// the cell holds at least four body pixels: 3 no, 4 yes (the equal case), 5
// yes. Red on `> 4` (4 fails) and on `>= 3` (3 fails).
func TestSolidLookOverlayBackgroundThresholdIsFourPixels(t *testing.T) {
	for _, tc := range []struct {
		pixels int
		wantBG bool
	}{{3, false}, {4, true}, {5, true}} {
		c := NewCanvas(40, 12)
		c.SetLook(LookSolidFine)
		c.Clear()
		for i := 0; i < tc.pixels; i++ {
			px, py := 10+i%2, 20+i/2
			c.dc.Set(px, py)
			c.pixelTags.setArea(px, py, CellTag{Color: bodyHex, BodyID: "x", Backdrop: true})
		}
		c.SetCellLabelColored(5, 5, "@", lipgloss.Color(tintHex))
		cell := parseCells(c.String())[5][5]
		if cell.r != '@' {
			t.Fatalf("%d pixels: glyph missing, got %q", tc.pixels, cell.r)
		}
		if got := cell.bg == rgb(bodyHex); got != tc.wantBG {
			t.Errorf("%d body pixels: background %q, want body colour = %v", tc.pixels, cell.bg, tc.wantBG)
		}
	}
}

// #1005: a 256-colour canvas writes palette numbers for ink and tint alike, and
// switching back (the terminal answers late over ssh) writes 24-bit again.
func TestColors256WritesPaletteNumbers(t *testing.T) {
	c := NewCanvas(20, 10)
	c.Clear()
	c.SetCellLabelColored(0, 0, "x", lipgloss.Color("#304927"))
	full := c.String()
	c.SetColors256(true)
	if got := c.String(); !strings.Contains(got, "38;5;238m") || strings.Contains(got, "38;2;") {
		t.Errorf("256 colours: %q, want ink 238 and no 24-bit colour", got)
	}
	if got := c.ink.styledRunBG(nil, "#304927", "x"); !strings.Contains(got, "48;5;238m") {
		t.Errorf("tint: %q, want background 238", got)
	}
	c.SetColors256(false)
	if got := c.String(); got != full || !strings.Contains(got, "38;2;48;73;39m") {
		t.Errorf("back to 24-bit: %q, want %q", got, full)
	}
}
