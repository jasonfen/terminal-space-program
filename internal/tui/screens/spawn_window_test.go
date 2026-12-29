package screens

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// spawnFormMidCatalog builds a spawn form with the cursor parked on a
// vessel in the middle of the CRAFT TYPE catalog — the #373 repro case:
// deep enough into the list that the pre-fix, unwindowed Render scrolled
// the cursor, the title, and the footer off the top of a real terminal.
func spawnFormMidCatalog(t *testing.T) *SpawnCraft {
	t.Helper()
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	s.showAll = true // full unfiltered catalog — the biggest, most repro-prone list
	n := s.visibleCatalogCount()
	if n < 3 {
		t.Fatalf("catalog too small to test mid-list windowing: %d loadouts", n)
	}
	s.loadoutIdx = n / 2
	return s
}

// assertSpawnChromeVisible checks #373 / ADR 0046 at every terminal size at or
// above the Playable Floor: the title, the cursor row, the key line and the
// "more" marker are on screen, and the page fits.
func assertSpawnChromeVisible(t *testing.T, out string, height int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) > height {
		t.Errorf("rendered %d lines, want <= %d:\n%s", len(lines), height, out)
	}
	for _, want := range []string{"Which vessel?", "▸ ", "[f]", "[esc]", " more"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing:\n%s", want, out)
		}
	}
}

// TestSpawnFormFitsAndKeepsCursorVisible: the spawn form keeps its chrome and
// the cursor row inside the terminal height at each size. 104x24 is the #373
// repro at the Playable Floor: before the windowed-list fix, Render dumped the
// entire CRAFT TYPE catalog unconditionally, so the title, cursor and footer
// were routinely pushed off the top. 120x36 pins the 2026-09-03 reopen
// evidence (the form is 46-52 rows regardless of terminal size, so the same
// failure reproduced well above the size #373 was first closed against).
// 140x40 is the ADR 0046 Design Size, which the form still overflows on its
// own, so the windowed catalog must still be doing work there.
func TestSpawnFormFitsAndKeepsCursorVisible(t *testing.T) {
	for _, sz := range [][2]int{{104, 24}, {120, 36}, {140, 40}} {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			s := spawnFormMidCatalog(t)
			assertSpawnChromeVisible(t, s.Render(sz[0], sz[1]), sz[1])
		})
	}
}

// TestSpawnFormWindowActuallyHidesRowsAtFloor confirms the catalog is
// ACTUALLY windowed (not just coincidentally short) at the floor: with the
// cursor mid-list and the full unfiltered catalog selected, far fewer
// loadout rows render than the catalog actually holds. (At the floor,
// fitting height takes priority over the "N more" markers themselves —
// see TestSpawnFormFitsAndKeepsCursorVisibleAt104x24 — so this checks row
// counts rather than requiring the marker text.)
func TestSpawnFormWindowActuallyHidesRowsAtFloor(t *testing.T) {
	s := spawnFormMidCatalog(t)
	total := s.visibleCatalogCount()
	out := s.Render(104, 23)
	// Every catalog row carries its crew tag ("crewed" also matches
	// "uncrewed"). The rows used to be counted by their ➤ bullet, which
	// B11 / G9 Q5 removed; counting a glyph that is never drawn would have
	// passed vacuously.
	shown := strings.Count(out, "crewed")
	if shown == 0 {
		t.Fatalf("no catalog rows rendered at all:\n%s", out)
	}
	if shown >= total {
		t.Errorf("windowed render shows %d of %d catalog rows, want far fewer:\n%s", shown, total, out)
	}
	cursorName := spacecraft.Loadouts[s.orderedLoadoutIDs()[s.loadoutIdx]].Name
	if !strings.Contains(out, cursorName) {
		t.Errorf("the cursor's own row (%s) is missing from the windowed render:\n%s", cursorName, out)
	}
}

// TestSpawnFormRenderUnboundedHeightShowsWholeCatalog locks in the
// height<=0 escape hatch existing tests rely on: with no height budget,
// every catalog loadout still renders (no windowing, no markers) — the
// pre-#373 behavior, kept for callers with nothing to fit into.
func TestSpawnFormRenderUnboundedHeightShowsWholeCatalog(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	s.showAll = true
	out := s.Render(80, 200)
	for _, id := range spacecraft.LoadoutOrder {
		l := spacecraft.Loadouts[id]
		if !strings.Contains(out, l.Name) {
			t.Errorf("loadout %q missing from unbounded-height render", l.Name)
		}
	}
}

// enginePat matches a catalog row's engine figure through its Isp value,
// with or without the "Isp " word (the row drops it before it would clip).
var enginePat = regexp.MustCompile(`k?N @ (Isp )?\d+s`)

// TestSpawnCatalogRowsKeepEngineFigureAtDesignSizes pins review #555 M3:
// at 140x40 B11 narrowed the catalog box and every launch vehicle lost its
// engine figure to a "…" clip while the field column sat mostly blank.
// Every catalog row that has an engine must show it whole, at both Design
// Sizes, with no clip marker anywhere in the catalog box.
func TestSpawnCatalogRowsKeepEngineFigureAtDesignSizes(t *testing.T) {
	for _, sz := range [][2]int{{140, 40}, {181, 49}} {
		s := spawnFormMidCatalog(t)
		out := stripANSI(s.Render(sz[0], sz[1]))
		rows := 0
		for _, ln := range strings.Split(out, "\n") {
			if !strings.Contains(ln, "dry ") || strings.Contains(ln, "RCS-only") {
				continue
			}
			rows++
			// ADR 0073 S4 guard 4: the box clips an over-wide row to its 95 cells with "…", so no "…" is the width pin.
			if strings.Contains(ln, "…") {
				t.Errorf("%dx%d: catalog row clipped: %q", sz[0], sz[1], ln)
			}
			if !enginePat.MatchString(ln) {
				t.Errorf("%dx%d: catalog row lost its engine figure: %q", sz[0], sz[1], ln)
			}
		}
		if rows < 8 {
			t.Fatalf("%dx%d: only %d engine rows found, the guard is not seeing the catalog:\n%s", sz[0], sz[1], rows, out)
		}
	}
}

// TestSpawnCatalogListFillsThePage pins review #555 L2: a scrolled list uses
// every content row, down to its "▼ N more", at both Design Sizes.
func TestSpawnCatalogListFillsThePage(t *testing.T) {
	for _, sz := range [][2]int{{140, 40}, {181, 49}} {
		s := spawnFormMidCatalog(t)
		s.loadoutIdx = 0
		if sz[1] > 40 {
			s.designs = make([]spacecraft.Design, 30)
			s.designStages = make([][]spacecraft.Stage, 30)
		}
		rows := strings.Split(stripANSI(s.Render(sz[0], sz[1])), "\n")
		if len(rows) != sz[1] {
			t.Errorf("%dx%d: rendered %d rows", sz[0], sz[1], len(rows))
		}
		// renderList keeps a row for "▲", so the top of the list leaves one over.
		end := 4 + pageBodyHeight(sz[1])
		if last := rows[end-2] + rows[end-1]; !strings.Contains(last, "▼") {
			t.Errorf("%dx%d: the list stops short of the content's last row: %q", sz[0], sz[1], last)
		}
	}
}

// A scrolled list never shows a heading with none of its rows under it, and
// its "▲ N more" counts every vessel above the first one shown.
func TestSpawnScrolledHeadingsKeepTheirRows(t *testing.T) {
	s := spawnFormMidCatalog(t)
	for i := range s.loadoutChoiceCount() {
		s.loadoutIdx = i
		rows, cursor := s.vesselRows(80)
		out := renderList(Theme{}, rows, cursor, 16)
		heads := map[string]bool{}
		for _, r := range rows {
			if r.head {
				heads[r.text] = true
			}
		}
		var shown, above int
		for j, ln := range out {
			ln = stripANSI(ln)
			if heads[ln] && (j+1 >= len(out) || heads[stripANSI(out[j+1])]) {
				t.Errorf("vessel %d: heading %q has no row under it:\n%s", i, ln, strings.Join(out, "\n"))
			}
			if n, err := fmt.Sscanf(ln, "  ▲ %d more", &above); n == 1 && err == nil {
				continue
			}
			if strings.Contains(ln, "crewed") {
				if shown == 0 {
					shown = 1
					at := 0
					for _, r := range rows {
						if !r.head && strings.HasPrefix(strings.TrimLeft(ln, "▸ "), r.text) {
							break
						}
						if !r.head {
							at++
						}
					}
					if at != above {
						t.Errorf("vessel %d: ▲ %d more but %d vessels are above %q", i, above, at, ln)
					}
				}
			}
		}
	}
}
