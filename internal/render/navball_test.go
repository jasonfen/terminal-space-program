package render

import (
	"crypto/sha256"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// TestNavballStringDimensions confirms the painter returns the
// requested cell-grid shape: rows × cols ANSI-styled cells (or a
// single space for transparent cells outside the disk).
func TestNavballStringDimensions(t *testing.T) {
	got := NavballString(12, 12, 0, 0, nil)
	lines := strings.Split(got, "\n")
	if len(lines) != 12 {
		t.Fatalf("want 12 lines, got %d", len(lines))
	}
	// Each line should contain at least one styled cell (the disk
	// fills > 0 cells per row inside the disk band). The center
	// rows definitely have content.
	if strings.TrimSpace(lines[6]) == "" {
		t.Errorf("expected center row to have rendered cells, got empty: %q", lines[6])
	}
}

// TestNavballSubObserverProjection confirms that the projection
// reuses cleanly: the cell at the disk centre projects to (subLat,
// subLon). This is the spike's gating assertion — if this passes,
// projectPixelToLatLon is reusable as-is for the navball, which is
// the v0.9.5 plan's flagged sizing risk.
func TestNavballSubObserverProjection(t *testing.T) {
	cases := []struct {
		name             string
		subLat, subLon   float64
		wantLat, wantLon float64
	}{
		{"equator origin", 0, 0, 0, 0},
		{"north tilt", 30, 0, 30, 0},
		{"east shift", 0, 45, 0, 45},
		{"both", -20, -120, -20, -120},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Centre pixel: dx = 0, dy = 0; pxR arbitrary.
			lat, lon, ok := projectPixelToLatLon(0, 0, 12, tc.subLat, tc.subLon, 0, 1)
			if !ok {
				t.Fatalf("centre pixel should be inside disk")
			}
			if math.Abs(lat-tc.wantLat) > 1e-6 {
				t.Errorf("lat: want %g, got %g", tc.wantLat, lat)
			}
			if math.Abs(lon-tc.wantLon) > 1e-6 {
				t.Errorf("lon: want %g, got %g", tc.wantLon, lon)
			}
		})
	}
}

// TestProjectLatLonToPixelRoundTrip confirms forward + inverse
// projections compose to identity for a representative grid of points
// on the visible hemisphere. The forward projection has to land
// pixels that the inverse can recover to the original (lat, lon)
// modulo rounding.
func TestProjectLatLonToPixelRoundTrip(t *testing.T) {
	const pxR = 24 // bigger pxR keeps int rounding error sub-degree
	cases := []struct {
		subLat, subLon float64
		lat, lon       float64
	}{
		{0, 0, 0, 0},
		{0, 0, 0, 30},
		{0, 0, 30, 0},
		{0, 0, 30, 60},
		{30, 0, 30, 0},
		{0, 45, 0, 60},
		{20, -90, 10, -120},
	}
	for _, tc := range cases {
		dx, dy, front := projectLatLonToPixel(tc.lat, tc.lon, pxR, tc.subLat, tc.subLon)
		if !front {
			t.Errorf("(%g,%g) under sub-obs (%g,%g): expected front", tc.lat, tc.lon, tc.subLat, tc.subLon)
			continue
		}
		gotLat, gotLon, ok := navballPixelToLatLon(dx, dy, pxR, tc.subLat, tc.subLon)
		if !ok {
			t.Errorf("(%g,%g) → pixel (%d,%d) failed inverse", tc.lat, tc.lon, dx, dy)
			continue
		}
		if math.Abs(gotLat-tc.lat) > 3 || math.Abs(gotLon-tc.lon) > 3 {
			t.Errorf("(%g,%g) round-tripped to (%g,%g)", tc.lat, tc.lon, gotLat, gotLon)
		}
	}
}

// TestProjectLatLonToPixelHemisphere confirms that points on the far
// hemisphere are flagged front=false, and the antipode of the sub-
// observer (lat, lon shifted by 180° + flipped lat) is the most-
// behind point.
func TestProjectLatLonToPixelHemisphere(t *testing.T) {
	// Sub-observer at the equator, lon=0. The antipode is at (0, 180).
	_, _, front := projectLatLonToPixel(0, 180, 12, 0, 0)
	if front {
		t.Errorf("antipode of sub-obs should be back-hemisphere")
	}
	// Same-point case is on the visible disk.
	_, _, front = projectLatLonToPixel(0, 0, 12, 0, 0)
	if !front {
		t.Errorf("sub-observer point itself should be front")
	}
	// Tilted sub-observer: a polar marker is front when sub-obs lat > 0.
	_, _, front = projectLatLonToPixel(90, 0, 12, 30, 0)
	if !front {
		t.Errorf("north pole should be front when sub-obs lat=30")
	}
	_, _, front = projectLatLonToPixel(-90, 0, 12, 30, 0)
	if front {
		t.Errorf("south pole should be back when sub-obs lat=30")
	}
}

// TestNavballMarkerOverlay confirms that a marker passed to
// NavballString gets painted onto the disk and replaces the
// underlying texture cell at its projected position.
func TestNavballMarkerOverlay(t *testing.T) {
	// Sub-observer at (0, 0) → centre cell projects to (lat≈0, lon≈0).
	// A marker at (0, 0) lands at the disk centre.
	withoutMarker := NavballString(13, 13, 0, 0, nil)
	markers := []NavballMarker{
		{LatDeg: 0, LonDeg: 0, Glyph: '⊕', Color: ColorNavballMarkerPrograde},
	}
	withMarker := NavballString(13, 13, 0, 0, markers)
	if withMarker == withoutMarker {
		t.Fatalf("marker overlay produced identical output")
	}
	// The marker glyph should appear in the rendered string. Lipgloss
	// strips colors in non-TTY tests, so the rune itself survives.
	if !strings.ContainsRune(withMarker, '⊕') {
		t.Errorf("marker glyph not found in output: %q", withMarker)
	}
}

// TestNavballMarkerBackHemisphereHidden confirms a marker on the far
// side of the ball is NOT painted. The ball should read like a solid
// sphere — the antipode of the sub-observer is hidden, not dimmed.
// Faint dimming was tried in v0.9.5 but read too strongly on many
// terminals, so the prograde/retrograde pair looked like both were
// on the visible side at once.
func TestNavballMarkerBackHemisphereHidden(t *testing.T) {
	withoutMarker := NavballString(13, 13, 0, 0, nil)
	markers := []NavballMarker{
		{LatDeg: 0, LonDeg: 180, Glyph: '⊕', Color: ColorNavballMarkerPrograde},
	}
	withMarker := NavballString(13, 13, 0, 0, markers)
	if withMarker != withoutMarker {
		t.Errorf("back-hemisphere marker should be skipped, but output changed")
	}
	if strings.ContainsRune(withMarker, '⊕') {
		t.Errorf("back-hemisphere marker glyph leaked into output")
	}
}

// TestNavballMarkerFrontOverridesBack confirms that when front and
// back markers project to the same cell (antipodes under
// orthographic projection), the front marker wins. Sub-observer at
// (0, 0); prograde at (0, 0) is dead front, retrograde at (0, 180)
// is dead back, both project to the disk centre.
func TestNavballMarkerFrontOverridesBack(t *testing.T) {
	markers := []NavballMarker{
		// Order intentionally back-first; painter must still let
		// front win regardless of input order.
		{LatDeg: 0, LonDeg: 180, Glyph: '⊖', Color: ColorNavballMarkerPrograde},
		{LatDeg: 0, LonDeg: 0, Glyph: '⊕', Color: ColorNavballMarkerPrograde},
	}
	out := NavballString(13, 13, 0, 0, markers)
	// The centre line should contain ⊕, NOT a ⊖ over it.
	lines := strings.Split(out, "\n")
	mid := lines[len(lines)/2]
	if !strings.ContainsRune(mid, '⊕') {
		t.Errorf("front prograde glyph missing from centre line: %q", mid)
	}
	// ⊖ may still appear elsewhere in output if its (col, row)
	// rounded differently — what matters is that the centre cell
	// is the front glyph.
}

// TestIsGridDot confirms the 30°-grid detection helper. Parallels
// run at every multiple of 30° latitude (excluding the poles);
// meridians at every multiple of 30° longitude, but only at
// |lat| ≤ 70° where the meridians haven't yet converged.
func TestIsGridDot(t *testing.T) {
	cases := []struct {
		name     string
		lat, lon float64
		want     bool
	}{
		{"equator", 0, 0, true},
		{"30N on prime meridian", 30, 0, true},
		{"parallel only (60S)", -60, 17, true},
		{"meridian only (0, 90)", 0, 90, true},
		{"meridian only (0, -150)", 0, -150, true},
		{"off-grid mid-cell", 17, 22, false},
		{"polar meridian skipped at 80N", 80, 30, false},
		{"polar parallel still drawn at 60", 60, 17, true},
		{"near-pole no parallel (89)", 89, 17, false},
		{"meridian visible at 70 cap", 70, 60, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := isGridDot(tc.lat, tc.lon)
			if got != tc.want {
				t.Errorf("isGridDot(lat=%g, lon=%g) = %v, want %v", tc.lat, tc.lon, got, tc.want)
			}
		})
	}
}

// TestNavballCenterReticle confirms a faint `+` sits at the disk
// centre when no marker covers it. With sub-observer at the equator
// origin and no markers, the geometric centre cell paints the
// reticle glyph. This is the static "where the craft is pointing"
// reference, KSP's center marker analogue.
func TestNavballCenterReticle(t *testing.T) {
	out := NavballString(13, 13, 0, 0, nil)
	if !strings.ContainsRune(out, '+') {
		t.Errorf("center reticle `+` not found in empty-marker navball: %q", out)
	}
	// A marker at (0, 0) should overwrite the reticle: the markers'
	// SAS-axis directions win the cell. Confirm `+` is gone when
	// prograde lands at centre.
	withMarker := NavballString(13, 13, 0, 0, []NavballMarker{
		{LatDeg: 0, LonDeg: 0, Glyph: '⊕', Color: ColorNavballMarkerPrograde},
	})
	lines := strings.Split(withMarker, "\n")
	mid := lines[len(lines)/2]
	if strings.ContainsRune(mid, '+') {
		t.Errorf("marker at centre should overwrite reticle, but `+` still on centre row: %q", mid)
	}
}

// TestNavballHorizonSplit confirms that with sub-observer at the
// equator, the upper half of the disk reports as sky and the lower
// half as ground. This validates the horizon-split texture path.
func TestNavballHorizonSplit(t *testing.T) {
	// pxR = 12, dx = 0. dy < 0 should project to lat > 0 (sky); dy > 0
	// should project to lat < 0 (ground).
	for _, dy := range []int{-8, -4, 4, 8} {
		lat, _, ok := projectPixelToLatLon(0, dy, 12, 0, 0, 0, 1)
		if !ok {
			t.Fatalf("dy=%d should be inside disk", dy)
		}
		// Recall projectPixelToLatLon flips dy internally (ny = -dy/r),
		// so dy < 0 maps to lat > 0 (north / sky).
		if dy < 0 && lat <= 0 {
			t.Errorf("dy=%d should be northern hemisphere, got lat=%g", dy, lat)
		}
		if dy > 0 && lat >= 0 {
			t.Errorf("dy=%d should be southern hemisphere, got lat=%g", dy, lat)
		}
	}
}

// solidTestBlock is a stand-in for the widgets package's block function (render
// cannot import it): a full block when every pixel is lit, else the braille
// dot pattern, so a test reads cells without a table of octants.
func solidTestBlock(mask uint8, fg, bg lipgloss.Color) (rune, lipgloss.Color, lipgloss.Color) {
	if mask == 0xFF {
		return '█', fg, bg
	}
	return 0x2800 + rune(mask), fg, bg
}

type navCell struct {
	r      rune
	fg, bg string
}

// navCells reads a navball string (24-bit SGR) into rows of cells.
func navCells(out string) [][]navCell {
	var rows [][]navCell
	for _, line := range strings.Split(out, "\n") {
		var row []navCell
		var fg, bg string
		rs := []rune(line)
		for i := 0; i < len(rs); i++ {
			if rs[i] != 0x1b {
				row = append(row, navCell{rs[i], fg, bg})
				continue
			}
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
		}
		rows = append(rows, row)
	}
	return rows
}

func navRGB(c lipgloss.Color) string {
	var r, g, b int
	fmt.Sscanf(string(c), "#%02X%02X%02X", &r, &g, &b)
	return fmt.Sprintf("%d;%d;%d", r, g, b)
}

func navTrueColour(t *testing.T) {
	t.Helper()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
}

// Guard (ADR 0072 decision 4): the dots look is the solid-look work's baseline.
// Re-pinned for the equidistant even ball (#1082), then for the centre-row number
// keeping its column (heavy white dashes, no +); taken over five poses, three sizes,
// with and without markers.
func TestNavballDotsLookIsByteIdenticalToMain(t *testing.T) {
	navTrueColour(t)
	ms := []NavballMarker{{LatDeg: 0, LonDeg: 0, Glyph: '⊕', Color: ColorNavballMarkerPrograde}, {LatDeg: 20, LonDeg: 40, Glyph: '△', Color: ColorNavballMarkerNormal}, {LatDeg: -50, LonDeg: -100, Glyph: '◇', Color: ColorNavballMarkerRadial}}
	h := sha256.New()
	for _, p := range [][2]float64{{0, 0}, {35, 20}, {-62, 170}, {89.5, 0}, {12, -178}} {
		for _, sz := range [][2]int{{30, 13}, {24, 12}, {8, 4}} {
			fmt.Fprintf(h, "%s|", NavballStringBlocks(sz[0], sz[1], p[0], p[1], ms, nil))
			fmt.Fprintf(h, "%s|", NavballString(sz[0], sz[1], p[0], p[1], nil))
		}
	}
	const want = "be698337762c073560f35a9610a87b5706fca52ecf1f9be40e0415bd097960b1"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Errorf("dots navball hash %s, want %s", got, want)
	}
}

// Guard (#1082): the navball's equidistant projection is its own; the shared
// orthographic projection that renders bodies is unchanged. The hash was taken
// from projectPixelToLatLon and PixelBodyVec before the navball got its own.
func TestBodyProjectionIsByteIdenticalToMain(t *testing.T) {
	h := sha256.New()
	for _, r := range []int{4, 12, 24, 36} {
		for dx := -r - 1; dx <= r+1; dx += 3 {
			for dy := -r - 1; dy <= r+1; dy += 3 {
				for _, p := range [][4]float64{{0, 0, 0, 1}, {35, 20, 0.6, 0.8}, {-62, 170, 1, 0}, {90, 0, 0, 1}} {
					lat, lon, ok := projectPixelToLatLon(dx, dy, r, p[0], p[1], p[2], p[3])
					x, y, z := PixelBodyVec(float64(dx)+0.5, float64(dy), r, p[0], p[1], p[2], p[3])
					// 1e-9 grid: amd64 fuses multiply-adds (FMA) where arm64 does
					// not, so the last bits of a float differ between runners;
					// any real change to the projection moves a value far more.
					q := func(v float64) int64 {
						if math.IsNaN(v) || math.IsInf(v, 0) { // int64(NaN) differs by architecture
							return -1 << 62
						}
						return int64(math.Round(v * 1e9))
					}
					fmt.Fprintf(h, "%d %d %v %d %d %d|", q(lat), q(lon), ok, q(x), q(y), q(z))
				}
			}
		}
	}
	const want = "6deea787a0bac85b381a7085f7a5d2039f2e9257bc0cef8f0e0479eff61933f6"
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Errorf("body projection hash %s, want main's %s", got, want)
	}
}

// Guard: the solid navball is blue over brown with the horizon as the sharp
// edge, no pale band; the dots navball does draw the band (positive control).
func TestNavballSolidHorizonIsTheSharpEdgeBetweenBlueAndBrown(t *testing.T) {
	navTrueColour(t)
	hz := navRGB(ColorNavballHorizon)
	seen := func(out string) (sky, ground, horizon bool) {
		for _, row := range navCells(out) {
			for _, c := range row {
				for _, col := range []string{c.fg, c.bg} {
					sky = sky || col == navRGB(ColorNavballSky)
					ground = ground || col == navRGB(ColorNavballGround)
					horizon = horizon || col == hz
				}
			}
		}
		return
	}
	if _, _, h := seen(NavballString(24, 12, 7, 0, nil)); !h {
		t.Fatal("positive control: the dots navball shows no pale horizon band")
	}
	sky, ground, h := seen(NavballStringBlocks(24, 12, 7, 0, nil, solidTestBlock))
	if !sky || !ground || h {
		t.Errorf("solid navball sky=%v ground=%v pale horizon=%v, want blue and brown and no band", sky, ground, h)
	}
	// A horizon edge cell holds both colours, exactly: a cell with sky as one
	// colour and ground as the other.
	both := 0
	for _, row := range navCells(NavballStringBlocks(24, 12, 7, 0, nil, solidTestBlock)) {
		for _, c := range row {
			if (c.fg == navRGB(ColorNavballSky) && c.bg == navRGB(ColorNavballGround)) || (c.fg == navRGB(ColorNavballGround) && c.bg == navRGB(ColorNavballSky)) {
				both++
			}
		}
	}
	if both == 0 {
		t.Error("no cell is blue and brown at once: the horizon is not a sharp edge")
	}
}

// Guard: the 30 degree grid is one pixel wide. With the sub-observer at
// longitude 15 the centre column holds no meridian, so it meets only the four
// parallels (+-30, +-60); a two-pixel line would give eight.
func TestNavballSolidGridIsOnePixelWide(t *testing.T) {
	const cols, rows = 24, 12
	dotsW, dotsH := cols*2, rows*4
	field := make([]navDot, dotsW*dotsH)
	pxR := dotsW / 2
	if dotsH/2 < pxR {
		pxR = dotsH / 2
	}
	for y := 0; y < dotsH; y++ {
		for x := 0; x < dotsW; x++ {
			dx, dy := x-dotsW/2, y-dotsH/2
			if dx*dx+dy*dy > pxR*pxR {
				continue
			}
			if lat, lon, ok := projectPixelToLatLon(dx, dy, pxR, 0, 15, 0, 1); ok {
				field[y*dotsW+x] = navDot{lat: lat, lon: lon, in: true}
			}
		}
	}
	grid := navballGridDots(field, dotsW, dotsH)
	n := 0
	for y := 0; y < dotsH; y++ {
		if grid[y*dotsW+dotsW/2] {
			n++
		}
	}
	if n != 4 {
		t.Errorf("centre column has %d grid pixels, want 4 (one per parallel)", n)
	}
	total := 0
	for _, g := range grid {
		if g {
			total++
		}
	}
	if total < 40 {
		t.Errorf("only %d grid pixels on the ball; the check is blind", total)
	}
}

// Guard: a marker, the reticle and a rung digit sit on the ball's colour in
// the solid look (a background of the sky or ground colour), and on no
// background in the dots look. Pitch 2 shows the + (no number on the centre
// row); pitch 7 puts the 10 there, with heavy dashes and no + (Jason 2026-12-06).
func TestNavballSolidOverlaysSitOnTheBallsColour(t *testing.T) {
	navTrueColour(t)
	ms := []NavballMarker{{LatDeg: 20, LonDeg: 0, Glyph: '△', Color: ColorNavballMarkerNormal}}
	onBall := func(c navCell) bool {
		return c.bg == navRGB(ColorNavballSky) || c.bg == navRGB(ColorNavballGround)
	}
	for _, solid := range []bool{false, true} {
		var block NavballBlock
		if solid {
			block = solidTestBlock
		}
		found := map[rune]int{}
		for _, row := range append(navCells(NavballStringBlocks(24, 12, 2, 0, ms, block)), navCells(NavballStringBlocks(24, 12, 7, 0, ms, block))...) {
			for _, c := range row {
				switch c.r {
				case '△', '+', '─', '━':
					found[c.r]++
					if solid && !onBall(c) {
						t.Errorf("solid: %q is on background %q, want the ball's colour", c.r, c.bg)
					}
					if !solid && c.bg != "" {
						t.Errorf("dots: %q has background %q, want none", c.r, c.bg)
					}
				}
			}
		}
		for _, g := range []rune{'△', '+', '─', '━'} {
			if found[g] == 0 {
				t.Errorf("solid=%v: no %q drawn; the check is blind", solid, g)
			}
		}
	}
}

// Review A3: the "rungs never paint over the horizon" guards read horizonCell,
// which the solid branch never set. Wherever the dots navball has a horizon
// cell, the solid one must hold no rung dash or digit. Swept over whole-degree
// pitches at the 140x40 navball size (26x13), the sweep includes +60..+74.
func TestNavballSolidRungsNeverPaintOverTheHorizon(t *testing.T) {
	navTrueColour(t)
	hz := navRGB(ColorNavballHorizon)
	horizonCells := 0
	for pitch := -88; pitch <= 88; pitch++ {
		dots := navCells(NavballString(26, 13, float64(pitch), 0, nil))
		solid := navCells(NavballStringBlocks(26, 13, float64(pitch), 0, nil, solidTestBlock))
		for r := range dots {
			for c, cell := range dots[r] {
				if cell.fg != hz {
					continue
				}
				horizonCells++
				if g := solid[r][c].r; g == '─' || (g >= '0' && g <= '9') {
					t.Errorf("pitch %d: solid horizon cell (%d,%d) holds rung glyph %q", pitch, r, c, g)
				}
			}
		}
	}
	if horizonCells == 0 {
		t.Fatal("positive control: the dots navball never showed a horizon cell")
	}
}

// #1071: the solid grid's meridians stop at 70 degrees latitude, and 70 itself
// still draws (the equal case). Two dots a pixel apart across the 30 degree
// meridian carry a grid pixel at 60 and 70, none at 70.5, 80 or -80. Red when
// the `> 70` early return in navballGridDots is removed.
func TestNavballSolidMeridiansStopAtSeventyDegrees(t *testing.T) {
	for _, tc := range []struct {
		lat  float64
		want bool
	}{{60, true}, {70, true}, {70.5, false}, {80, false}, {-80, false}} {
		field := []navDot{{lat: tc.lat, lon: 29, in: true}, {lat: tc.lat, lon: 31, in: true}}
		grid := navballGridDots(field, 2, 1)
		if got := grid[0] || grid[1]; got != tc.want {
			t.Errorf("lat %v: meridian pixel = %v, want %v", tc.lat, got, tc.want)
		}
	}
}

// #1071: a limb cell (not wholly inside the disk) is the exact outline in one
// hemisphere colour; a grid line through it is dropped. Red when a grid pixel
// may turn a limb cell into the grid tint (`case inMask != 0xFF` loosened).
func TestNavballSolidLimbCellDropsTheGrid(t *testing.T) {
	// One 2x4 cell, the right-hand column of dots outside the disk, every
	// dot in the sky hemisphere, one left-column dot on a grid line.
	field := make([]navDot, 8)
	grid := make([]bool, 8)
	for y := 0; y < 4; y++ {
		field[y*2] = navDot{lat: 10, lon: 5, in: true}
	}
	grid[1*2] = true
	var gotMask uint8
	var gotFg, gotBg lipgloss.Color
	block := func(mask uint8, fg, bg lipgloss.Color) (rune, lipgloss.Color, lipgloss.Color) {
		gotMask, gotFg, gotBg = mask, fg, bg
		return 'x', fg, bg
	}
	navballSolidCell(block, field, grid, 2, 0, 0)
	if gotMask == 0 || gotFg != ColorNavballSky || gotBg != "" {
		t.Errorf("limb cell with a grid pixel: mask %08b fg %q bg %q, want the outline in %q with no background", gotMask, gotFg, gotBg, ColorNavballSky)
	}
	if bits := gotMask; bits != 0x01|0x02|0x04|0x40 {
		t.Errorf("limb outline mask %08b, want the four in-disk pixels (left column)", bits)
	}
}
