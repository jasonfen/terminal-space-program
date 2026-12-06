package render

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const gridSGR = "38;2;200;200;200" // ColorNavballGrid #C8C8C8

func cellAt(t *testing.T, out string, row, col int) navballCell {
	t.Helper()
	lines := strings.Split(out, "\n")
	cells := navballCells(lines[row])
	if col >= len(cells) {
		t.Fatalf("row %d has %d cells, want col %d", row, len(cells), col)
	}
	return cells[col]
}

// TestNavballRungsNumbered10: with the nose 30 degrees up (sub-observer
// lat 30) on the 24x12 ball, the rungs sit one per row at the foreshortened
// positions: +60 on row 3, +50 on row 4, +40 on row 5, +20 on row 7, +10 on
// row 8. Each is a two-digit number on the two cells straddling the centre
// vertical (cols 11, 12) in the grid grey, flanked by dashes.
func TestNavballRungsNumbered10(t *testing.T) {
	forceTrueColor(t)
	out := NavballString(24, 12, 30, -90, nil)
	for _, tc := range []struct {
		row    int
		digits string
	}{{3, "60"}, {4, "50"}, {5, "40"}, {7, "20"}, {8, "10"}} {
		a, b := cellAt(t, out, tc.row, 11), cellAt(t, out, tc.row, 12)
		if a.glyph+b.glyph != tc.digits {
			t.Errorf("row %d cols 11-12 = %q%q, want rung %q", tc.row, a.glyph, b.glyph, tc.digits)
			continue
		}
		if !strings.Contains(a.sgr, gridSGR) || !strings.Contains(b.sgr, gridSGR) {
			t.Errorf("row %d rung digits not grid grey: %q %q", tc.row, a.sgr, b.sgr)
		}
		if g := cellAt(t, out, tc.row, 9).glyph; g != "─" {
			t.Errorf("row %d col 9 = %q, want a rung dash", tc.row, g)
		}
	}
	// Ten-degree spacing: one rung per row means no row carries two numbers
	// and consecutive rungs sit on consecutive rows.
	if strings.Count(out, "─") == 0 {
		t.Fatal("no rung dashes at all")
	}
}

// TestNavballRungYieldsToHorizon: a rung never paints over the horizon line,
// and a rung whose digits would land on it is dropped whole. On the even ball
// the rung rows are one row from the horizon's, so this needs a pitch where
// the horizon line passes through a rung's dashes (24x12 at -46.5: the 10
// rung's right dash cell is a horizon cell) and one where it passes through
// its digits (13.75: the 10 rung is dropped, leaving no dashes without digits).
// Review L4 F5: at pitch 30 (the old pitch) neither guard was ever reached.
func TestNavballRungYieldsToHorizon(t *testing.T) {
	forceTrueColor(t)
	rows := strings.Split(NavballString(24, 12, -46.5, -90, nil), "\n")
	cells := navballCells(rows[2])
	found := false
	for c := 0; c+3 < len(cells); c++ {
		if cells[c].glyph == "1" && cells[c+1].glyph == "0" {
			found = true
			if d := cells[c+3]; !strings.Contains(d.sgr, horizonSGR) || d.glyph == "─" {
				t.Errorf("row 2 col %d (%q) is under the horizon line and should stay horizon, sgr=%q", c+3, d.glyph, d.sgr)
			}
		}
	}
	if !found {
		t.Fatal("setup: no 10 rung on row 2 at pitch -46.5")
	}
	for r, l := range strings.Split(NavballString(24, 12, 13.75, -90, nil), "\n") {
		cs := navballCells(l)
		dashes, digits := 0, 0
		for _, c := range cs {
			switch c.glyph {
			case "─", "━":
				dashes++
			case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
				digits++
			}
		}
		if dashes > 0 && digits < 2 {
			t.Errorf("row %d has %d rung dashes but %d digits: a rung over the horizon must be dropped whole", r, dashes, digits)
		}
	}
}

// TestNavballMarkerWinsRungCell: a glyph on a rung cell replaces the rung
// cell (markers win a contested cell). The +60 rung digit cell (row 3,
// col 11) sits at lat 60 on the centre meridian.
func TestNavballMarkerWinsRungCell(t *testing.T) {
	forceTrueColor(t)
	m := NavballMarker{LatDeg: 60, LonDeg: -90, Glyph: '⊕', Color: ColorNavballMarkerPrograde}
	out := NavballString(24, 12, 30, -90, []NavballMarker{m})
	hit := false
	for c, cell := range navballCells(strings.Split(out, "\n")[3]) {
		if cell.glyph == "⊕" {
			hit = true
			if c != 11 && c != 12 {
				t.Errorf("marker at col %d, want it on the rung's digit cells 11-12", c)
			}
		}
	}
	if !hit {
		t.Fatal("marker glyph missing from the contested rung cell")
	}
	// The other rung digit survives, the marker cell is not a digit.
	a, b := cellAt(t, out, 3, 11), cellAt(t, out, 3, 12)
	if a.glyph == "6" && b.glyph == "0" {
		t.Error("rung digits intact, marker did not win")
	}
}

// TestNavballRungsPoleView: the ladder is a front-hemisphere feature; just
// off the pole (sub-observer lat 88.9, the last degree before the pole hides them) the rungs
// ring below the centre and none is drawn above it.
func TestNavballRungsPoleView(t *testing.T) {
	forceTrueColor(t)
	out := NavballString(24, 12, 88.9, -90, nil)
	for r, line := range strings.Split(out, "\n") {
		has := strings.Contains(line, "─")
		if r <= 6 && has {
			t.Errorf("row %d (at/above centre) carries a rung at the pole view: %q", r, line)
		}
	}
	a, b := cellAt(t, out, 7, 11), cellAt(t, out, 7, 12)
	if a.glyph+b.glyph != "80" {
		t.Errorf("row 7 cols 11-12 = %q%q, want the 80 rung just below the centre", a.glyph, b.glyph)
	}
}

// rowGlyphs joins a rendered row's cell glyphs.
func rowGlyphs(out string, row int) string {
	var sb strings.Builder
	for _, c := range navballCells(strings.Split(out, "\n")[row]) {
		sb.WriteString(c.glyph)
	}
	return sb.String()
}

func isDigit(g string) bool { return len(g) == 1 && g[0] >= '0' && g[0] <= '9' }

// TestNavballRungNeverShowsHalfNumber (wave C review, MEDIUM): when a marker
// takes one of a rung's two digit cells the surviving digit would read as a
// different number (`6△`, `4⊕`, `1E`). Sweep a marker across the +60 rung's
// cells and require that every row shows either both digits or none.
func TestNavballRungNeverShowsHalfNumber(t *testing.T) {
	forceTrueColor(t)
	hits := 0
	for lon := -100.0; lon <= -80.0; lon += 0.5 {
		for _, lat := range []float64{58, 60, 62} {
			m := NavballMarker{LatDeg: lat, LonDeg: lon, Glyph: 'E', Color: ColorNavballMarkerPrograde}
			out := NavballString(24, 12, 30, -90, []NavballMarker{m})
			for r := range strings.Split(out, "\n") {
				cells := navballCells(strings.Split(out, "\n")[r])
				for c, cell := range cells {
					if !isDigit(cell.glyph) {
						continue
					}
					l := c > 0 && isDigit(cells[c-1].glyph)
					rr := c+1 < len(cells) && isDigit(cells[c+1].glyph)
					if !l && !rr {
						t.Fatalf("marker lat %g lon %g: row %d col %d lone digit %q in %q", lat, lon, r, c, cell.glyph, rowGlyphs(out, r))
					}
				}
			}
			if r3 := rowGlyphs(out, 3); strings.ContainsRune(r3, 'E') {
				hits++
			}
		}
	}
	if hits == 0 {
		t.Fatal("instrument check: the marker never landed on row 3; sweep proves nothing")
	}
}

// TestNavballRungsSymmetricAtLevel (wave C review, LOW): at a level nose the
// ladder reads the same numbers above and below the horizon; a row shared by
// two rungs goes to the one nearer the horizon on both sides.
func TestNavballRungsSymmetricAtLevel(t *testing.T) {
	forceTrueColor(t)
	out := NavballString(24, 12, 0, -90, nil)
	above, below := map[string]bool{}, map[string]bool{}
	for r := range strings.Split(out, "\n") {
		cells := navballCells(strings.Split(out, "\n")[r])
		for c := 0; c+1 < len(cells); c++ {
			if isDigit(cells[c].glyph) && isDigit(cells[c+1].glyph) {
				n := cells[c].glyph + cells[c+1].glyph
				if r < 6 {
					above[n] = true
				} else {
					below[n] = true
				}
			}
		}
	}
	// The horizon row takes one of the 12 rows, so below has one row fewer
	// than above: exact mirroring is impossible, but a rung nearer the
	// horizon must never lose its row to a farther one on only one side.
	for _, n := range []string{"10", "20", "30"} {
		if !above[n] || !below[n] {
			t.Errorf("rung %s above=%v below=%v at level, want both (above %v below %v)", n, above[n], below[n], above, below)
		}
	}
	for n := range below {
		if !above[n] {
			t.Errorf("rung %s drawn below the horizon only (above %v below %v)", n, above, below)
		}
	}
}

// TestNavballRungsHiddenAtPole (wave C review, LOW): within RungPoleHideDeg
// of the pole the rungs are concentric circles and carry no information, so
// none is drawn; one step off the pole the ladder returns.
func TestNavballRungsHiddenAtPole(t *testing.T) {
	forceTrueColor(t)
	for _, lat := range []float64{90, 89.5, -90} {
		if out := NavballString(24, 12, lat, -90, nil); strings.Contains(out, "─") {
			t.Errorf("sub-observer lat %g draws rungs (%d dashes)", lat, strings.Count(out, "─"))
		}
	}
	if out := NavballString(24, 12, 80, -90, nil); !strings.Contains(out, "─") {
		t.Error("sub-observer lat 80 should still draw the ladder (instrument check)")
	}
}

// navLadder reads a rendered ball's ladder: row -> label, plus the row of the
// horizon line at the cell left of the centre column.
func navLadder(t *testing.T, out string, cols int) (rungs map[int]int, horizon int) {
	t.Helper()
	rungs, horizon = map[int]int{}, -1
	for r, line := range strings.Split(out, "\n") {
		cells := navballCells(line)
		if strings.Contains(cells[cols/2-1].sgr, horizonSGR) {
			horizon = r
		}
		var s strings.Builder
		for _, c := range cells {
			s.WriteString(c.glyph)
		}
		if m := regexp.MustCompile(`\d\d`).FindString(s.String()); m != "" {
			n, _ := strconv.Atoi(m)
			rungs[r] = n
		}
	}
	return rungs, horizon
}

// TestNavballLadderIsEvenlySpaced (#1082): at every ball size and pitch the
// 10 degree rungs are one row apart (the horizon's 0 slot is the only
// possible gap), the horizon is drawn on the ladder's 0 slot, the ladder
// mirrors at level, and the 30/60 rungs sit on the ball's own 30/60 parallel.
func TestNavballLadderIsEvenlySpaced(t *testing.T) {
	forceTrueColor(t)
	for _, rows := range []int{12, 13, 18, 22} {
		cols := 3 * rows
		R := rows / 2
		for _, p := range []float64{0, 15, -15, 30, 47, -47, 5, -5, 25, 35, 4.5, -5.5, 24.2, 3.8, -16.1} { // 5, 25, 35: (L-pitch)/10 is x.5; 4.5, -5.5, 24.2, 3.8, -16.1 sit in the half-dot windows where rung rows and the dot field disagreed (review L4 F2)
			out := NavballString(cols, rows, p, 0, nil)
			rungs, hz := navLadder(t, out, cols)
			zero := parallelRow(rows, cols, p, 0)
			if hz != zero {
				t.Errorf("%d rows pitch %g: horizon on row %d, ladder 0 slot is row %d", rows, p, hz, zero)
			}
			if len(rungs) < 4 {
				t.Errorf("%d rows pitch %g: only %d rungs drawn: %v", rows, p, len(rungs), rungs)
			}
			var rs []int
			for r := range rungs {
				rs = append(rs, r)
			}
			sort.Ints(rs)
			for i := 1; i < len(rs); i++ {
				gap := rs[i] - rs[i-1]
				if gap != 1 && !(gap == 2 && rs[i-1]+1 == zero) {
					t.Errorf("%d rows pitch %g: rungs on rows %d and %d (%d, %d) are not one row apart", rows, p, rs[i-1], rs[i], rungs[rs[i-1]], rungs[rs[i]])
				}
			}
			for _, L := range []int{30, 60} {
				for _, sgn := range []int{1, -1} {
					pr := parallelRow(rows, cols, p, float64(sgn*L))
					// within 40 degrees of the nose: the parallel is on the disk, not clamped to the rim
					if lbl, ok := rungs[pr]; ok && lbl != L && math.Abs(float64(sgn*L)-p) <= 40 {
						t.Errorf("%d rows pitch %g: ball's %d parallel (sign %d) on row %d carries rung %d", rows, p, L, sgn, pr, lbl)
					}
				}
			}
			if p == 0 {
				for r, l := range rungs {
					if m, ok := rungs[2*R-r]; ok != (r != R) && r != R || ok && m != l {
						t.Errorf("%d rows level: row %d rung %d has mirror %d (%v)", rows, r, l, m, ok)
					}
				}
			}
		}
	}
}

// parallelRow is the cell row of the ball's dot nearest latitude lat on the
// centre column: where the 30 degree grid draws that parallel.
func parallelRow(rows, cols int, subLat, lat float64) int {
	dotCy, pxR := rows*2, cols
	if rows%2 == 0 {
		dotCy += 2
	}
	if h := rows*4/2 - 2*(1-rows%2); h < pxR {
		pxR = h
	}
	best, bestY := 1e9, -1
	near := int(math.Abs(lat-subLat)/10*4) + 6 // the parallel on the near side, not past a pole
	for dy := -min(pxR, near); dy <= min(pxR, near); dy++ {
		la, _, ok := navballPixelToLatLon(0, dy, pxR, subLat, 0)
		if ok && math.Abs(la-lat) < best {
			best, bestY = math.Abs(la-lat), dotCy+dy
		}
	}
	return bestY / 4
}

// Guard: a number on the reticle's row keeps its column (no shift right for
// the +), shows no +, and its dashes are heavy white (Jason 2026-12-06). With
// no number on that row the + is there and no dash is heavy. Pitches 47 and
// 45 put the 50 on the centre row (45 is the exact half-row tie); level puts
// none there.
func TestNavballCentreRowNumberStaysInItsColumn(t *testing.T) {
	forceTrueColor(t)
	const whiteSGR = "38;2;255;255;255"
	for _, rows := range []int{12, 13, 18} {
		cols := rows * 2
		centreRow := rows * 2 / 4
		if rows%2 == 0 {
			centreRow = (rows*2 + 2) / 4
		}
		for _, pitch := range []float64{47, 45, 0} {
			out := NavballString(cols, rows, pitch, 0, nil)
			lines := strings.Split(out, "\n")
			var digitCols []int
			cells := navballCells(lines[centreRow])
			plain := ""
			for i, c := range cells {
				plain += c.glyph
				if c.glyph >= "0" && c.glyph <= "9" {
					digitCols = append(digitCols, i)
				}
			}
			wantNumber := pitch != 0
			if !wantNumber {
				if !strings.Contains(plain, "+") || strings.Contains(plain, "━") {
					t.Errorf("%d rows, pitch %.0f: centre row %q, want the + and no heavy dash", rows, pitch, plain)
				}
				continue
			}
			// The column every other rung uses: the 10-up rung's digits.
			ref := navballCells(lines[centreRow-1])
			var refCols []int
			for i, c := range ref {
				if c.glyph >= "0" && c.glyph <= "9" {
					refCols = append(refCols, i)
				}
			}
			if len(digitCols) != 2 || len(refCols) != 2 || digitCols[0] != refCols[0] {
				t.Errorf("%d rows, pitch %.0f: centre-row digits at %v, the rung above at %v (%q)", rows, pitch, digitCols, refCols, plain)
				continue
			}
			if strings.Contains(plain, "+") {
				t.Errorf("%d rows, pitch %.0f: + shows beside the number: %q", rows, pitch, plain)
			}
			heavy := 0
			for _, c := range cells {
				if c.glyph == "━" {
					heavy++
					if !strings.Contains(c.sgr, whiteSGR) {
						t.Errorf("%d rows, pitch %.0f: heavy dash not white: %q", rows, pitch, c.sgr)
					}
				}
			}
			if heavy != 4 {
				t.Errorf("%d rows, pitch %.0f: %d heavy dashes on the centre row, want 4: %q", rows, pitch, heavy, plain)
			}
		}
	}
}

// lockedCol renders the marker steadily (not held) and returns its column,
// so a test can steer a marker onto a chosen rung segment.
func lockedCol(t *testing.T, lat, lon float64, row int) int {
	t.Helper()
	m := NavballMarker{LatDeg: lat, LonDeg: lon, Glyph: '⊕', Color: ColorNavballMarkerPrograde}
	for c, cell := range navballCells(strings.Split(NavballString(24, 12, 30, -90, []NavballMarker{m}), "\n")[row]) {
		if cell.glyph == "⊕" {
			return c
		}
	}
	return -1
}

// lonOnCol finds a longitude near the centre meridian whose marker at lat
// lands on column col of row (the 60 rung's row 3 at pitch 30).
func lonOnCol(t *testing.T, lat float64, row, col int) float64 {
	t.Helper()
	for lon := -150.0; lon <= -30; lon += 0.5 {
		if lockedCol(t, lat, lon, row) == col {
			return lon
		}
	}
	t.Fatalf("no longitude puts a marker on row %d col %d", row, col)
	return 0
}

// TestNavballLockedMarkerBlinksItsRungSegment: a held marker on a rung
// segment (left dashes cols 9-10, number 11-12, right dashes 13-14 of the 60
// rung, row 3) alternates with it: the rung frame is the ball with no marker
// at all, the marker frame shows the glyph, and the only cells that differ
// are the segment's own two. Sabotage: drop the Held test (every marker
// blinks) or the rungCell test (a marker hides anywhere) and the later
// subtests go red.
func TestNavballLockedMarkerBlinksItsRungSegment(t *testing.T) {
	forceTrueColor(t)
	bare := NavballString(24, 12, 30, -90, nil)
	for _, seg := range []struct {
		name string
		col  int
		pair [2]int
	}{{"left dashes", 9, [2]int{9, 10}}, {"number", 11, [2]int{11, 12}}, {"right dashes", 14, [2]int{13, 14}}} {
		lon := lonOnCol(t, 60, 3, seg.col)
		m := NavballMarker{LatDeg: 60, LonDeg: lon, Glyph: '⊕', Color: ColorNavballMarkerPrograde, Held: true}
		on := NavballString(24, 12, 30, -90, []NavballMarker{m})
		m.RungFrame = true
		off := NavballString(24, 12, 30, -90, []NavballMarker{m})
		if off != bare {
			t.Errorf("%s: rung frame is not the bare ball", seg.name)
		}
		if !strings.Contains(on, "⊕") || strings.Contains(off, "⊕") {
			t.Errorf("%s: marker frame must show the glyph and the rung frame must not", seg.name)
		}
		for r, l := range strings.Split(on, "\n") {
			a, b := navballCells(l), navballCells(strings.Split(off, "\n")[r])
			for c := range a {
				differs := a[c] != b[c]
				if differs && (r != 3 || (c != seg.pair[0] && c != seg.pair[1])) {
					t.Errorf("%s: cell row %d col %d differs outside the segment", seg.name, r, c)
				}
			}
		}
	}
}

// TestNavballOnlyTheLockedMarkerBlinks: an unheld marker on a rung, and a held
// marker off every rung, draw the same in both phases.
func TestNavballOnlyTheLockedMarkerBlinks(t *testing.T) {
	forceTrueColor(t)
	for _, tc := range []struct {
		name     string
		lat, lon float64
		held     bool
	}{
		{"unheld on the number", 60, lonOnCol(t, 60, 3, 11), false},
		{"unheld on the centre", 30, -90, false},
		{"held off every rung", 30, -90 + 60, true},
	} {
		m := NavballMarker{LatDeg: tc.lat, LonDeg: tc.lon, Glyph: '⊕', Color: ColorNavballMarkerPrograde, Held: tc.held}
		a := NavballString(24, 12, 30, -90, []NavballMarker{m})
		m.RungFrame = true
		b := NavballString(24, 12, 30, -90, []NavballMarker{m})
		if a != b || !strings.Contains(a, "⊕") {
			t.Errorf("%s: phases differ or the marker is missing", tc.name)
		}
	}
	// The off-rung case really is off: no rung cell holds the glyph.
	m := NavballMarker{LatDeg: 30, LonDeg: -30, Glyph: '⊕', Color: ColorNavballMarkerPrograde}
	for r, l := range strings.Split(NavballString(24, 12, 30, -90, []NavballMarker{m}), "\n") {
		for c, cell := range navballCells(l) {
			if cell.glyph == "⊕" && c <= 14 && c >= 9 {
				t.Errorf("off-rung probe sits at row %d col %d, want it clear of the rung span (cols 9-14)", r, c)
			}
		}
	}
}
