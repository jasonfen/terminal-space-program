package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
	"github.com/jasonfen/terminal-space-program/internal/tui/screens"
)

// quitCardRows returns the rows of the rounded quit card in a rendered
// frame (just the card's own cells), or nil when no card containing want is
// on screen, plus the card's left column so a test can check it is centred.
// It reads by column: the card's left edge is the last │ before want on
// want's row, and its top and bottom are the ╭ / ╰ in that same column (the
// map's own boxes have corners elsewhere).
func quitCardRows(out, want string) (rows []string, col int) {
	lines := strings.Split(ansi.Strip(out), "\n")
	grid := make([][]rune, len(lines))
	for i, ln := range lines {
		grid[i] = []rune(ln)
	}
	at := func(r, c int) rune {
		if r < 0 || r >= len(grid) || c < 0 || c >= len(grid[r]) {
			return 0
		}
		return grid[r][c]
	}
	wr := -1
	col = -1
	for i, ln := range lines {
		if k := strings.Index(ln, want); k >= 0 {
			wr = i
			for c := len([]rune(ln[:k])) - 1; c >= 0; c-- {
				if grid[i][c] == '│' {
					col = c
					break
				}
			}
			break
		}
	}
	if wr < 0 || col < 0 {
		return nil, -1
	}
	top, bot := wr, wr
	for top > 0 && at(top, col) != '╭' {
		top--
	}
	for bot < len(grid)-1 && at(bot, col) != '╰' {
		bot++
	}
	for r := top; r <= bot; r++ {
		end := col + screens.QuitCardW
		if end > len(grid[r]) {
			end = len(grid[r])
		}
		rows = append(rows, string(grid[r][col:end]))
	}
	return rows, col
}

// TestQuitPromptIsACardOverTheScreen (Jason 2026-10-05: "when I press q,
// can a quit menu showing the save before quitting? option selections
// display instead of putting the options down in the bottom of the
// screen?"): the quit prompt is a centred card like the pause card, with
// its three choices as rows, at both design sizes, from the map and from
// the pause menu.
func TestQuitPromptIsACardOverTheScreen(t *testing.T) {
	for _, sz := range [][2]int{{140, 40}, {181, 49}} {
		for _, from := range []string{"map ctrl+c", "pause menu q"} {
			testStateDirs(t)
			a, err := New(nil)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			a.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			if from == "map ctrl+c" {
				a.Update(keytest.Code('c', tea.ModCtrl))
			} else {
				a.Update(keytest.Code(tea.KeyEsc))
				a.Update(keytest.Runes([]rune{'q'}))
			}
			out := a.View().Content
			rows, col := quitCardRows(out, "Save before quitting?")
			if rows == nil {
				t.Fatalf("%dx%d %s: no quit card on screen:\n%s", sz[0], sz[1], from, ansi.Strip(out))
			}
			card := strings.Join(rows, "\n")
			for _, want := range []string{"Yes", "No", "Back", "▸"} {
				if !strings.Contains(card, want) {
					t.Errorf("%dx%d %s: quit card lacks %q:\n%s", sz[0], sz[1], from, want, card)
				}
			}
			if left, right := col, sz[0]-(col+screens.QuitCardW); left < 10 || abs(left-right) > 2 {
				t.Errorf("%dx%d %s: card not centred: %d cells left, %d right", sz[0], sz[1], from, left, right)
			}
			last := strings.Split(ansi.Strip(out), "\n")
			if strings.Contains(last[len(last)-1], "Save before quitting") {
				t.Errorf("%dx%d %s: the old bottom-row prompt is still drawn", sz[0], sz[1], from)
			}
		}
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// TestQuitCardArrowsAndEnterPick: ↑/↓ move the ▸ and enter picks, the same
// way the pause card works (the one-step flow's paths are pinned in
// app_quit_flow_test.go).
func TestQuitCardArrowsAndEnterPick(t *testing.T) {
	// Opens on Yes: enter saves and quits at once.
	dir := testStateDirs(t)
	a, _ := New(nil)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.Update(keytest.Code('c', tea.ModCtrl))
	_, cmd := a.Update(keytest.Code(tea.KeyEnter))
	if !isQuitCmd(cmd) {
		t.Fatal("enter on Yes did not quit")
	}
	if files := savesDirFiles(t, dir); len(files) != 1 {
		t.Fatalf("enter on Yes: saves dir = %v, want one autosave", files)
	}

	// Down once: No opens Are you sure? (no write, no quit).
	dir = testStateDirs(t)
	a, _ = New(nil)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.Update(keytest.Code('c', tea.ModCtrl))
	a.Update(keytest.Code(tea.KeyDown))
	if got := cursorRow(t, a, "Save before quitting?"); got != "No" {
		t.Fatalf("down moved the cursor to %q, want No", got)
	}
	_, cmd = a.Update(keytest.Code(tea.KeyEnter))
	if isQuitCmd(cmd) {
		t.Fatal("enter on No quit")
	}
	if _, ok := cardUp(a, "Are you sure?"); !ok {
		t.Fatal("enter on No did not open Are you sure?")
	}
	if files := savesDirFiles(t, dir); len(files) != 0 {
		t.Fatalf("No wrote %v", files)
	}

	// Down twice: Back closes the card and keeps playing.
	testStateDirs(t)
	a, _ = New(nil)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.Update(keytest.Code('c', tea.ModCtrl))
	a.Update(keytest.Code(tea.KeyDown))
	a.Update(keytest.Code(tea.KeyDown))
	_, cmd = a.Update(keytest.Code(tea.KeyEnter))
	if isQuitCmd(cmd) || cardKindUp(a, cardQuit) {
		t.Fatal("enter on Back quit or left the card open")
	}
	// Up wraps from the top row to Back rather than running off.
	a.Update(keytest.Code('c', tea.ModCtrl))
	a.Update(keytest.Code(tea.KeyUp))
	if got := cursorRow(t, a, "Save before quitting?"); got != "Back" {
		t.Errorf("up from the top landed on %q, want Back", got)
	}
}

// TestGuestQuitCardOffersNoDecline: a multiplayer guest's flight saves on
// the way out whatever they choose, so their card has Quit and Stay only.
func TestGuestQuitCardOffersNoDecline(t *testing.T) {
	testStateDirs(t)
	a, _ := New(nil)
	a.guestSave = func(*sim.World) error { return nil }
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.Update(keytest.Code('c', tea.ModCtrl))
	rows, _ := quitCardRows(a.View().Content, "Quit?")
	if rows == nil {
		t.Fatalf("guest: no quit card:\n%s", ansi.Strip(a.View().Content))
	}
	card := strings.Join(rows, "\n")
	if strings.Contains(card, "without saving") {
		t.Errorf("guest card offers a decline:\n%s", card)
	}
	for _, want := range []string{"saves automatically", "quit", "stay"} {
		if !strings.Contains(card, want) {
			t.Errorf("guest card lacks %q:\n%s", want, card)
		}
	}
	a.Update(keytest.Code(tea.KeyDown))
	_, cmd := a.Update(keytest.Code(tea.KeyEnter))
	if isQuitCmd(cmd) || cardKindUp(a, cardQuit) {
		t.Error("guest: second row should be Stay")
	}
}

// TestQuitCardFromThePauseMenuReplacesIt: raised from the pause menu, the
// quit card stands alone over the map; no edge of the pause card shows.
func TestQuitCardFromThePauseMenuReplacesIt(t *testing.T) {
	testStateDirs(t)
	a, _ := New(nil)
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.Update(keytest.Code(tea.KeyEsc))
	a.Update(keytest.Runes([]rune{'q'}))
	out := ansi.Strip(a.View().Content)
	if strings.Contains(out, "Save Game") || strings.Contains(out, "[esc] fly") {
		t.Errorf("the pause card is still drawn under the quit card:\n%s", out)
	}
	_, col := quitCardRows(a.View().Content, "Save before quitting?")
	lines := strings.Split(out, "\n")
	for i, ln := range lines {
		r := []rune(ln)
		if col >= 0 && col < len(r) && (r[col] == '╭' || r[col] == '╰') {
			if i+1 < len(lines) && strings.Contains(lines[i+1], "Save before quitting?") {
				continue // the quit card's own top edge
			}
			if strings.Count(out[:strings.Index(out, ln)], "Save before quitting?") == 1 && r[col] == '╰' {
				continue // the quit card's own bottom edge (after its title)
			}
			t.Errorf("a second card edge in the card's column at row %d:\n%s", i, ln)
		}
	}
}
