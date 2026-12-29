package screens

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// helpKey makes a KeyMsg from a key name for driving Help.HandleKey.
func helpKey(s string) tea.KeyPressMsg {
	switch s {
	case "up":
		return keytest.Code(tea.KeyUp)
	case "down":
		return keytest.Code(tea.KeyDown)
	case "pgdown":
		return keytest.Code(tea.KeyPgDown)
	case "pgup":
		return keytest.Code(tea.KeyPgUp)
	case "end":
		return keytest.Code(tea.KeyEnd)
	case "home":
		return keytest.Code(tea.KeyHome)
	case "enter":
		return keytest.Code(tea.KeyEnter)
	case "backspace":
		return keytest.Code(tea.KeyBackspace)
	default:
		return keytest.Runes([]rune(s))
	}
}

// helpGlossaryPage is the READOUT GLOSSARY's page number, looked up by name
// so a page added before it (the DOCKING page, ADR 0053) cannot silently
// point these tests at a different page.
func helpGlossaryPage(t *testing.T) int {
	t.Helper()
	for i, s := range helpSections {
		if strings.HasPrefix(s.header, "READOUT GLOSSARY") {
			return i + 1
		}
	}
	t.Fatal("no READOUT GLOSSARY section")
	return 0
}

// TestHelpRelabelsForQWERTZ — under a QWERTZ layout the throttle key token
// reads with y↔z swapped (the player's keycaps), while the description prose
// ("zoom in / out") keeps its letters. ADR 0022.
func TestHelpRelabelsForQWERTZ(t *testing.T) {
	h := NewHelp(chipTestTheme())
	h.OpenPage(2) // MANUAL FLIGHT (F1 opens on the index since #494)
	out := h.Render(120, 200, keylayout.QWERTZ)
	if !strings.Contains(out, "y / x") {
		t.Errorf("QWERTZ help missing relabelled throttle token 'y / x':\n%s", out)
	}
	if strings.Contains(out, "yoom") {
		t.Error("QWERTZ help mangled a description: 'zoom' became 'yoom'")
	}

	q := NewHelp(chipTestTheme())
	q.OpenPage(2)
	qOut := q.Render(120, 200, keylayout.QWERTY)
	if !strings.Contains(qOut, "z / x") {
		t.Errorf("QWERTY help should keep 'z / x' throttle token:\n%s", qOut)
	}
}

// TestHelpScrollsToLastRow: a page taller than the window hides its last
// row until End (the reported bug). Since #494 each section is its own
// page, so the long READOUT GLOSSARY page stands in for the old flat list.
func TestHelpScrollsToLastRow(t *testing.T) {
	h := NewHelp(chipTestTheme())
	h.OpenPage(helpGlossaryPage(t)) // READOUT GLOSSARY
	const w, ht = 100, 16

	top := h.Render(w, ht, keylayout.QWERTY)
	if !strings.Contains(top, "READOUT GLOSSARY") {
		t.Error("page title (footer position line) missing from the page")
	}
	if strings.Contains(top, "airframe") {
		t.Fatalf("setup invalid: last row already visible at height %d", ht)
	}

	h.HandleKey(helpKey("end"))
	bottom := h.Render(w, ht, keylayout.QWERTY)
	if !strings.Contains(bottom, "airframe") {
		t.Errorf("last row not reachable after End:\n%s", bottom)
	}
}

// TestHelpScrollClamps — scroll can't go above the top or past the end.
func TestHelpScrollClamps(t *testing.T) {
	h := NewHelp(chipTestTheme())
	h.OpenPage(helpGlossaryPage(t))
	const w, ht = 100, 16
	h.Render(w, ht, keylayout.QWERTY) // populate geometry

	h.HandleKey(helpKey("up")) // already at top
	if h.vp.YOffset() != 0 {
		t.Errorf("scroll went above the top: %d", h.vp.YOffset())
	}

	h.HandleKey(helpKey("end"))
	atEnd := h.vp.YOffset()
	h.HandleKey(helpKey("down")) // past the end
	h.HandleKey(helpKey("pgdown"))
	if h.vp.YOffset() != atEnd {
		t.Errorf("scroll ran past the end: %d, want %d", h.vp.YOffset(), atEnd)
	}
	if atEnd == 0 || !h.vp.AtBottom() {
		t.Errorf("end scroll %d is not the bottom", atEnd)
	}
}

// TestHelpResetScroll — opening returns to the top.
func TestHelpResetScroll(t *testing.T) {
	h := NewHelp(chipTestTheme())
	h.OpenPage(helpGlossaryPage(t))
	h.Render(100, 12, keylayout.QWERTY)
	h.HandleKey(helpKey("end"))
	if h.vp.YOffset() == 0 {
		t.Fatal("setup: expected a non-zero scroll after End")
	}
	h.ResetScroll()
	if h.vp.YOffset() != 0 || h.page != helpIndexPage {
		t.Errorf("ResetScroll left scroll=%d page=%d, want 0 on the index", h.vp.YOffset(), h.page)
	}
}

// TestHelpPageAdvancesViewport — PgDn moves a near-full viewport.
func TestHelpPageAdvancesViewport(t *testing.T) {
	h := NewHelp(chipTestTheme())
	h.OpenPage(helpGlossaryPage(t))
	const ht = 10
	h.Render(100, ht, keylayout.QWERTY)
	before := h.vp.YOffset()
	h.HandleKey(helpKey("pgdown"))
	moved := h.vp.YOffset() - before
	if moved < h.vp.Height()-2 || moved > h.vp.Height() {
		t.Errorf("PgDn moved %d rows, want ~viewH (%d)", moved, h.vp.Height())
	}
}

// TestHelpRowsWrapAndNothingIsCut: at the Design Size, and at the size gate's
// floor, every page's every row is on screen in full across its scroll, none
// wider than the screen, none cut with …, and a long description continues
// under its own text.
func TestHelpRowsWrapAndNothingIsCut(t *testing.T) {
	for _, size := range [][2]int{{140, 40}, {MinTerminalWidth, MinTerminalHeight}} {
		w, ht := size[0], size[1]
		h := NewHelp(chipTestTheme())
		wrapped := 0
		for page := -1; page < helpPageCount(); page++ {
			h.ResetScroll()
			if page >= 0 {
				h.OpenPage(page)
			}
			var seen []string
			for {
				out := ansi.Strip(h.Render(w, ht, keylayout.QWERTY))
				for i, ln := range strings.Split(out, "\n") {
					if lw := lipgloss.Width(ln); lw > w {
						t.Errorf("%dx%d page %d row %d width %d: %q", w, ht, page, i, lw, ln)
					}
					if i >= 4 && i < ht-4 {
						seen = append(seen, strings.TrimSpace(ln))
					}
				}
				before := h.vp.YOffset()
				h.ScrollBy(1)
				if page < 0 || h.vp.YOffset() == before {
					break
				}
			}
			if page < 0 {
				continue
			}
			for _, ln := range h.bodyLines(keylayout.QWERTY, w-2*pageMargin) {
				plain := strings.TrimSpace(ansi.Strip(ln))
				found := false
				for _, s := range seen {
					found = found || s == plain
				}
				if !found {
					t.Errorf("%dx%d page %d: row never fully on screen: %q", w, ht, page, plain)
				}
				if strings.HasPrefix(ansi.Strip(ln), strings.Repeat(" ", helpKeyColumn)) {
					wrapped++
				}
			}
		}
		if wrapped == 0 && w < 140 { // at 140 every entry is one line (#1225)
			t.Errorf("%dx%d: no row wrapped under its own text (guard blind)", w, ht)
		}
	}
}

// TestHelpWrapFitsAtEveryWidth: a wrapped line ending on a hyphen ran one cell
// over and lost it ("T-" read "T" on a 204-cell window).
func TestHelpWrapFitsAtEveryWidth(t *testing.T) {
	h := NewHelp(savesTheme())
	for w := MinTerminalWidth; w <= 230; w++ {
		textW := w - 2*pageMargin
		for _, s := range helpSections {
			for _, r := range s.rows() {
				var got []string
				for i, l := range h.renderRows(keylayout.QWERTY, [][2]string{r}, textW) {
					if lipgloss.Width(l) > textW {
						t.Errorf("%q at %d cells: line is %d wide, room for %d", r[0], w, lipgloss.Width(l), textW)
					}
					if i == 0 {
						l = strings.TrimPrefix(l, r[0])
					}
					got = append(got, strings.Fields(l)...)
				}
				if strings.Join(got, " ") != strings.Join(strings.Fields(r[1]), " ") {
					t.Errorf("%q at %d cells: text changed", r[0], w)
				}
			}
		}
	}
}

// TestHelpOpenPage (ADR 0082): title and page facts above, keys on the last
// row, the index cursor's row in the primary colour.
func TestHelpOpenPage(t *testing.T) {
	th := plainThemeColored()
	th.Primary = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	h := NewHelp(th)
	h.Head = PageHead{Clock: "2000-02-24  warp 1x"}
	out := h.Render(140, 40, keylayout.QWERTY)
	rows := strings.Split(ansi.Strip(out), "\n")
	if len(rows) != 40 || strings.ContainsAny(ansi.Strip(out), "╭│╰") {
		t.Fatalf("index is not a 40 row open page:\n%s", out)
	}
	for i, want := range map[int]string{1: "    Help ", 2: "    20 pages", 4: "    ▸ 1  Your first flight     you are new",
		39: "    [↑/↓] move · [enter] open · [1-9] jump · [/] find · [esc] close"} {
		if !strings.HasPrefix(rows[i], want) {
			t.Errorf("row %d = %q, want prefix %q", i, rows[i], want)
		}
	}
	if !strings.Contains(out, th.Primary.Render("▸ "+strings.TrimPrefix(rows[4], "    ▸ "))) {
		t.Errorf("the cursor row is not one primary run: %q", strings.Split(out, "\n")[4])
	}
	h.OpenPage(2)
	page := ansi.Strip(h.Render(140, 40, keylayout.QWERTY))
	for _, want := range []string{"    MANUAL FLIGHT", "    Help · page 3 of 20 · rows 1 to 31 of ", "▼ more",
		"    [↑/↓] scroll · [PgUp/PgDn] page · [/] find · [esc] index · [F1] close"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q:\n%s", want, page)
		}
	}
	h.Wheel(1)
	if h.vp.YOffset() != 3 {
		t.Errorf("wheel scrolled to %d, want 3", h.vp.YOffset())
	}
}

// TestHelpDocumentsReArmDockKey (#372): the F1 overlay is the source of
// truth for keybindings — the new re-arm docking key must be findable in
// it, at a height tall enough to reach the VESSEL section without scrolling
// past it in this check.
func TestHelpDocumentsReArmDockKey(t *testing.T) {
	h := NewHelp(chipTestTheme())
	h.OpenPage(9) // VESSEL
	out := h.Render(120, 400, keylayout.QWERTY)
	if !strings.Contains(out, "re-arm docking") {
		t.Errorf("help overlay missing the re-arm docking (`alt+u`) entry:\n%s", out)
	}
}

// TestHelpTitleAndFooterAlwaysShown — chrome is sticky regardless of
// scroll position, even on a short terminal.
func TestHelpTitleAndFooterAlwaysShown(t *testing.T) {
	h := NewHelp(chipTestTheme())
	for _, ht := range []int{8, 20, 60} {
		h.ResetScroll()
		h.OpenPage(helpGlossaryPage(t))
		top := h.Render(120, ht, keylayout.QWERTY)
		if !strings.Contains(top, "READOUT GLOSSARY") || !strings.Contains(top, "close") {
			t.Errorf("height %d: title/footer missing at top:\n%s", ht, top)
		}
		h.HandleKey(helpKey("end"))
		bot := h.Render(120, ht, keylayout.QWERTY)
		if !strings.Contains(bot, "READOUT GLOSSARY") || !strings.Contains(bot, "close") {
			t.Errorf("height %d: title/footer missing at bottom:\n%s", ht, bot)
		}
	}
}

// TestHelpEveryEntryIsOneLineAtDesignWidth (#1225): at 140 columns no entry
// on any F1 page wraps, in either keyboard layout.
func TestHelpEveryEntryIsOneLineAtDesignWidth(t *testing.T) {
	h := NewHelp(chipTestTheme())
	for _, s := range append(append([]helpSection{}, firstFlight...), helpSections...) {
		for _, r := range s.rows() {
			for _, l := range []keylayout.Layout{keylayout.QWERTY, keylayout.QWERTZ} {
				if n := len(h.renderRows(l, [][2]string{r}, 140-2*pageMargin)); n != 1 {
					t.Errorf("%s: %q takes %d lines", s.header, r[0], n)
				}
				h.found, h.mark = true, r
				marked := h.renderRows(l, [][2]string{r}, 140-2*pageMargin)
				h.found = false
				if len(marked) != 1 || lipgloss.Width(marked[0]) > 140-pageMargin || !strings.HasPrefix(ansi.Strip(marked[0]), "▸ ") {
					t.Errorf("%s: marked %q = %q", s.header, r[0], marked)
				}
			}
		}
	}
}

// helpFind renders h after `/` and query, typed one key at a time.
func helpFind(h *Help, l keylayout.Layout, query string) string {
	h.Render(140, 40, l)
	h.HandleKey(helpKey("/"))
	for _, r := range query {
		h.HandleKey(helpKey(string(r)))
	}
	return ansi.Strip(h.Render(140, 40, l))
}

// TestHelpFind (#1243): `/` narrows every page's rows, grouped under the page.
func TestHelpFind(t *testing.T) {
	total := 0
	for _, s := range append(append([]helpSection{}, firstFlight...), helpSections...) {
		total += len(s.rows())
	}
	all := strconv.Itoa(total) + " rows"
	for _, c := range []struct {
		name, query string
		layout      keylayout.Layout
		want        []string
		not         []string
	}{
		{name: "empty lists everything", want: []string{"Help   find: ▏", strconv.Itoa(total) + " of " + all, "    Your first flight", "▼ ",
			"[type] a key or word · [↑/↓] move · [enter] open · [esc] clear"}},
		{name: "no match", query: "zzqx", want: []string{"0 of " + all, `(no help row matches "zzqx")`, "[type] a key or word · [esc] clear"}, not: []string{"[enter]", "[↑/↓]"}},
		{name: "one match under its page", query: "also cancels auto", want: []string{"1 of " + all, "    TIME AND WARP", "▸ /                     cancel warp"}, not: []string{"[↑/↓]"}},
		{name: "capitals are ignored", query: "ALSO Cancels AUTO", want: []string{"1 of " + all, "cancel warp"}},
		{name: "a digit is text", query: "3/9", want: []string{"find: 3/9▏", "▸ eng:"}},
		{name: "j k g b G are text", query: "jkgbG", want: []string{"find: jkgbG▏"}},
		{name: "page name", query: "readout gloss", want: []string{"    READOUT GLOSSARY"}, not: []string{"    MOUSE"}},
		{name: "heading", query: "camera rotation", want: []string{"    CAMERA AND VIEW", "> / <"}},
		{name: "first flight", query: "your first", want: []string{"    Your first flight"}},
		{name: "QWERTZ keycap", query: "y / x", layout: keylayout.QWERTZ, want: []string{"▸ y / x"}},
		{name: "QWERTY has no such keycap", query: "y / x", want: []string{"(no help row matches"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := helpFind(NewHelp(chipTestTheme()), c.layout, c.query)
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("lacks %q:\n%s", w, out)
				}
			}
			for _, w := range c.not {
				if strings.Contains(out, w) {
					t.Errorf("has %q:\n%s", w, out)
				}
			}
		})
	}
}

// enter opens the row's page with the row marked and in view; esc then goes to
// the results, clears them, and goes back as before.
func TestHelpFindOpensTheRowAndEscBacksOut(t *testing.T) {
	h := NewHelp(chipTestTheme())
	render := func() string { return ansi.Strip(h.Render(140, 40, keylayout.QWERTY)) }
	back := func() string {
		if !h.Back() {
			t.Fatalf("Back closed help:\n%s", render())
		}
		return render()
	}
	helpFind(h, keylayout.QWERTY, "amber (SURF)")
	h.HandleKey(helpKey("enter"))
	page := render()
	for _, want := range []string{"    READOUT GLOSSARY", "▸ amber (SURF)", "[/] find · [esc] results · [F1] close"} {
		if !strings.Contains(page, want) {
			t.Errorf("opened page lacks %q:\n%s", want, page)
		}
	}
	h.HandleKey(helpKey("home")) // the jump is once: the page still scrolls
	if out := render(); !strings.Contains(out, "rows 1 to") {
		t.Errorf("home did not scroll to the top:\n%s", out)
	}
	if out := back(); !strings.Contains(out, "find: amber (SURF)▏") {
		t.Errorf("esc is not the results:\n%s", out)
	}
	if out := back(); !strings.Contains(out, "20 pages") {
		t.Errorf("esc did not clear to the index:\n%s", out)
	}
	if h.Back() {
		t.Error("esc on the index did not close help")
	}

	// Started on a page: clearing puts that page back where it was.
	h.OpenPage(2)
	render()
	h.ScrollBy(4)
	before := render()
	helpFind(h, keylayout.QWERTY, "amber (SURF)")
	h.HandleKey(helpKey("enter"))
	render()
	back()
	if out := back(); out != before {
		t.Errorf("clearing did not restore the page:\n%s", out)
	}

	// A digit jump leaves the results: esc is the index again.
	helpFind(h, keylayout.QWERTY, "amber")
	h.HandleKey(helpKey("enter"))
	h.HandleKey(helpKey("2"))
	if out := render(); strings.Contains(out, "[esc] results") || strings.Contains(out, "    ▸ ") {
		t.Errorf("a jump kept the result:\n%s", out)
	}

	// The wheel and ↓ move the result cursor, never onto a page name.
	h.ResetScroll()
	first := helpFind(h, keylayout.QWERTY, "")
	h.Wheel(1)
	if render() == first {
		t.Error("the wheel did not move the results")
	}
}
