package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// The quit card asks once (#1241): Save and quit (opens here) / Quit without
// saving / Back.

const cardQuitTitle = "Quit?"

// quitFlowApp is a fresh 140x40 App with the quit card raised from where:
// "ctrl+c" (flight) or "menu" (esc, then the Quit row).
func quitFlowApp(t *testing.T, where string) (*App, string) {
	t.Helper()
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	if where == "menu" {
		a.Update(keytest.Code(tea.KeyEsc))
		a.Update(keyRunes("q"))
	} else {
		a.Update(keytest.Code('c', tea.ModCtrl))
	}
	if _, ok := cardUp(a, cardQuitTitle); !ok {
		t.Fatalf("%s: no %q card:\n%s", where, cardQuitTitle, ansi.Strip(a.View().Content))
	}
	return a, dir
}

// cursorRow is the label the ▸ is on in the card titled title.
func cursorRow(t *testing.T, a *App, title string) string {
	t.Helper()
	card, ok := cardUp(a, title)
	if !ok {
		t.Fatalf("no %q card:\n%s", title, ansi.Strip(a.View().Content))
	}
	for _, ln := range strings.Split(card, "\n") {
		if k := strings.Index(ln, "▸"); k >= 0 {
			return strings.TrimSpace(strings.SplitN(ln[k+len("▸ "):], "  ", 2)[0])
		}
	}
	t.Fatalf("no ▸ in %q card:\n%s", title, card)
	return ""
}

// clickCardRow clicks the row labelled label in the card titled title.
func clickCardRow(t *testing.T, a *App, title, label string) {
	t.Helper()
	col, top, rows := cardGeometry(a.View().Content, title)
	if col < 0 {
		t.Fatalf("no %q card to click", title)
	}
	for i, r := range rows {
		if i > 1 && strings.Contains(r, label) {
			mouseClick(a, col+6, top+i)
			return
		}
	}
	t.Fatalf("no %q row in %q card", label, title)
}

// Each answer, by letter and by click, from flight and from the pause menu:
// whether it quits, and how many saves it writes.
func TestQuitFlowAnswers(t *testing.T) {
	for _, where := range []string{"ctrl+c", "menu"} {
		for _, c := range []struct {
			label string
			key   tea.KeyPressMsg
			quits bool
			saves int
		}{
			{"Save and quit", keyRunes("y"), true, 1},
			{"Quit without saving", keyRunes("n"), true, 0},
			{"Back", keytest.Code(tea.KeyEsc), false, 0},
		} {
			for _, by := range []string{"key", "click"} {
				a, dir := quitFlowApp(t, where)
				opener := a.active
				msg := tea.Msg(c.key)
				if by == "click" {
					col, _, _ := cardGeometry(a.View().Content, cardQuitTitle)
					msg = tea.MouseClickMsg{X: col + 6, Y: rowY(a.View().Content, c.label), Button: tea.MouseLeft}
				}
				_, cmd := a.Update(msg)
				if isQuitCmd(cmd) != c.quits || a.card != nil {
					t.Errorf("%s/%s/%s: quit %v, card up %v", where, c.label, by, isQuitCmd(cmd), a.card != nil)
				}
				if files := savesDirFiles(t, dir); len(files) != c.saves {
					t.Errorf("%s/%s/%s: wrote %v, want %d", where, c.label, by, files, c.saves)
				}
				if a.active != opener {
					t.Errorf("%s/%s/%s: screen %v, want %v", where, c.label, by, a.active, opener)
				}
			}
		}
	}
}

func TestQuitFlowSwallowsStrayKeys(t *testing.T) {
	a, dir := quitFlowApp(t, "ctrl+c")
	stray := []tea.KeyPressMsg{keytest.Code(tea.KeyF1), keytest.Code(tea.KeyTab), keytest.Code(tea.KeyLeft), keytest.Code(tea.KeyRight)}
	for _, k := range []string{"x", "s", "q", "1", "?", "c", " ", "m", "Y2"} {
		stray = append(stray, keyRunes(k))
	}
	for _, k := range stray {
		_, cmd := a.Update(k)
		if _, ok := cardUp(a, cardQuitTitle); !ok || isQuitCmd(cmd) {
			t.Fatalf("%q answered the card:\n%s", k.String(), ansi.Strip(a.View().Content))
		}
	}
	if files := savesDirFiles(t, dir); len(files) != 0 {
		t.Fatalf("stray keys wrote %v", files)
	}
}
