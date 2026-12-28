package screens

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func testRows() []CardRow {
	return []CardRow{
		{ID: "a", Label: "do it", Key: "y", Letters: []string{"y", "Y"}},
		{ID: "b", Label: "do it hard", Key: "", Letters: nil},
		{ID: "out", Label: "cancel", Key: "n  esc", Letters: []string{"n", "N", "esc"}},
	}
}

func TestCardHeightAndWidth(t *testing.T) {
	th := sessionTheme()
	for _, tc := range []struct {
		name  string
		note  string
		rows  []CardRow
		wantH int
	}{
		{"three rows no note", "", testRows(), 9},
		{"two rows no note", "", testRows()[:1:1], 9},
		{"two rows one note line", "short note", append(testRows()[:1:1], testRows()[2]), 9},
		{"three rows two note lines", "a note that is long enough to wrap onto a second line here", testRows(), 11},
		{"note cut to two lines", strings.Repeat("word ", 40), testRows(), 11},
	} {
		c := NewCard(th, "Title?", tc.note, tc.rows, 0)
		lines := strings.Split(c.Render(), "\n")
		if len(lines) != tc.wantH || c.Height() != tc.wantH {
			t.Errorf("%s: %d lines, Height %d, want %d:\n%s", tc.name, len(lines), c.Height(), tc.wantH, c.Render())
		}
		for i, ln := range lines {
			if w := lipgloss.Width(ln); w != CardW {
				t.Errorf("%s: line %d is %d wide: %q", tc.name, i, w, ln)
			}
		}
	}
}

// HitRow must agree with where Render drew the rows: for every row, the line
// its label is on, read back from the rendered text, hits that row.
func TestCardHitRowMatchesRender(t *testing.T) {
	th := sessionTheme()
	for _, note := range []string{"", "one line", "a note that is long enough to wrap onto a second line here"} {
		c := NewCard(th, "Title?", note, testRows(), 0)
		lines := strings.Split(ansi.Strip(c.Render()), "\n")
		for vi, r := range c.rows {
			want := -1
			for li, ln := range lines {
				if li > 1 && strings.Contains(ln, r.Label) {
					want = li
					break
				}
			}
			if want < 0 {
				t.Fatalf("note %q: label %q not drawn", note, r.Label)
			}
			if got, ok := c.HitRow(5, want); !ok || got != vi {
				t.Errorf("note %q: HitRow on the line of %q = %d,%v want %d", note, r.Label, got, ok, vi)
			}
			for _, col := range []int{0, CardW - 1} {
				if _, ok := c.HitRow(col, want); ok {
					t.Errorf("a click on border column %d hit %q", col, r.Label)
				}
			}
		}
		for _, row := range []int{0, len(lines) - 1} {
			if _, ok := c.HitRow(5, row); ok {
				t.Errorf("a click on edge line %d hit a row", row)
			}
		}
	}
}

// A letter names its row wherever the ▸ is, a letterless row has none, and an
// unknown key matches nothing.
func TestCardLetterPicksItsRow(t *testing.T) {
	c := NewCard(sessionTheme(), "T?", "", testRows(), 2)
	for k, want := range map[string]int{"y": 0, "Y": 0, "n": 2, "N": 2, "esc": 2} {
		if row, ok := c.Letter(k); !ok || row != want {
			t.Errorf("%s: row %d ok %v, want %d true", k, row, ok, want)
		}
	}
	if row, ok := c.Letter("q"); ok {
		t.Errorf("q matched row %d", row)
	}
}

func TestCardUpDownWrap(t *testing.T) {
	c := NewCard(sessionTheme(), "T?", "", testRows(), 0)
	c.Up()
	if c.Choice() != 2 {
		t.Errorf("up from the top = %d, want 2", c.Choice())
	}
	c.Down()
	if c.Choice() != 0 {
		t.Errorf("down from the bottom = %d, want 0", c.Choice())
	}
}

func TestCardOpensOnTheRowItIsGiven(t *testing.T) {
	c := NewCard(sessionTheme(), "T?", "", testRows(), 2)
	if c.Choice() != 2 || !strings.Contains(ansi.Strip(c.Render()), "▸ cancel") {
		t.Errorf("a card opened on row 2 sits on %d:\n%s", c.Choice(), ansi.Strip(c.Render()))
	}
}

// The ▸ row's label is the Primary colour and no other row's is.
func TestCardCursorRowIsPrimary(t *testing.T) {
	primary := lipgloss.NewStyle().Foreground(lipgloss.Color("#00D7FF"))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("#5F5F5F"))
	th := sessionTheme()
	th.Primary, th.Dim = primary, dim
	if primary.Render("x") == dim.Render("x") {
		t.Fatal("setup: colour is off")
	}
	c := NewCard(th, "T?", "", testRows(), 1)
	var onCursor, offCursor int
	for _, ln := range strings.Split(c.Render(), "\n") {
		for _, lbl := range []string{"do it hard", "cancel"} {
			if !strings.Contains(ansi.Strip(ln), lbl) {
				continue
			}
			if strings.Contains(ln, primary.Render(lbl)) {
				if lbl != "do it hard" {
					t.Errorf("the row %q is Primary but the ▸ is on row 1", lbl)
				}
				onCursor++
			} else {
				offCursor++
			}
		}
	}
	if onCursor != 1 || offCursor != 1 {
		t.Errorf("Primary labels = %d, other labels = %d, want 1 and 1", onCursor, offCursor)
	}
}

func TestQuitCardRows(t *testing.T) {
	th := sessionTheme()
	out := ansi.Strip(NewQuitCard(th, false, false).Render())
	for _, w := range []string{"Quit?", "▸ Save and quit", "Quit without saving", "Back"} {
		if !strings.Contains(out, w) {
			t.Errorf("host quit card lacks %q:\n%s", w, out)
		}
	}
	guest := ansi.Strip(NewQuitCard(th, true, false).Render())
	if strings.Contains(guest, "without saving") || !strings.Contains(guest, "Your flight saves automatically.") {
		t.Errorf("guest quit card:\n%s", guest)
	}
	if _, ok := NewQuitCard(th, true, false).Letter("n"); ok {
		t.Error("n answers a guest's quit card")
	}
}

// A key column never touches the right edge, and a row with no key can run to
// the edge, so the longest verb (a destructive extra row, one to four words)
// reads whole.
func TestCardKeyColumnAndLongVerb(t *testing.T) {
	rows := []CardRow{
		{ID: "k", Label: "kick", Key: "y", Letters: []string{"y"}},
		{ID: "kd", Label: "kick and delete vessels"},
		{ID: "out", Label: "cancel", Key: "n  esc", Letters: []string{"n", "esc"}},
	}
	out := ansi.Strip(NewCard(sessionTheme(), "Kick pilot2?", "", rows, 0).Render())
	for i, ln := range strings.Split(out, "\n") {
		if r := []rune(ln); len(r) == CardW && r[CardW-1] == '│' && i > 1 && i < 8 && r[CardW-2] != ' ' {
			t.Errorf("line %d: text touches the right edge: %q", i, ln)
		}
	}
	if !strings.Contains(out, "kick and delete vessels") {
		t.Errorf("the long verb is cut:\n%s", out)
	}
}

// A click points the ▸ at the clicked row (SetCursor) and then sends enter, so
// it answers through the same handler a key does.
func TestCardSetCursorPointsTheArrow(t *testing.T) {
	c := NewCard(sessionTheme(), "Q?", "", []CardRow{
		{ID: "a", Label: "a", Letters: []string{"y"}},
		{ID: "b", Label: "b"},
		{ID: "c", Label: "c"},
	}, 0)
	c.SetCursor(1)
	if got := c.Choice(); got != 1 {
		t.Fatalf("SetCursor(1): Choice = %d", got)
	}
	c.SetCursor(9) // out of range: ignored
	c.SetCursor(-1)
	if got := c.Choice(); got != 1 {
		t.Fatalf("out-of-range SetCursor moved the arrow to %d", got)
	}
}

// A "\n" in the note is a deliberate line break (the raise card's cost on one
// line, its duration and thrust on the next); without it the greedy wrap
// leaves "0.17 N" orphaned on a line of its own.
func TestCardNoteHonoursAnExplicitBreak(t *testing.T) {
	c := NewCard(sessionTheme(), "Raise Starlink-7 to 550 km?", "147 m/s · 5.0 kg argon\n8d01h at 0.17 N", testRows(), 0)
	got := c.noteLines()
	if len(got) != 2 || got[0] != "147 m/s · 5.0 kg argon" || got[1] != "8d01h at 0.17 N" {
		t.Errorf("noteLines = %q", got)
	}
}

// A card's highlighted choice too long for its column scrolls rather than
// being cut, as on the t card (Jason, 2026-12-14); the others keep the cut.
func TestCardLongChoiceScrollsWhenHighlighted(t *testing.T) {
	long := "Falcon Heavy + Gateway (Artemis IV crew)"
	c := NewCard(Theme{}, "Undock which vessel?", "", []CardRow{
		{ID: "a", Label: long, Key: "1"},
		{ID: "b", Label: long + " 2", Key: "2"},
	}, 0)
	at := func(ms int64) string {
		c.now = func() time.Time { return time.UnixMilli(ms) }
		return ansi.Strip(c.Render())
	}
	start, later := at(0), at(6000)
	if !strings.Contains(start, "▸ Falcon Heavy") {
		t.Errorf("at the start the highlighted choice shows from its first letter:\n%s", start)
	}
	if !strings.Contains(later, "crew)") || strings.Contains(later, "▸ Falcon Heavy") {
		t.Errorf("6 s on the highlighted choice has not scrolled to its end:\n%s", later)
	}
	if strings.Count(later, "Falcon Heavy + Gatew") != 1 {
		t.Errorf("the choice not highlighted should keep its cut start:\n%s", later)
	}
	for i, ln := range strings.Split(later, "\n") {
		if w := lipgloss.Width(ln); w != CardW {
			t.Errorf("line %d is %d cells while scrolling, want %d", i, w, CardW)
		}
	}
}
