package screens

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestMenuHandleKey(t *testing.T) {
	m := NewMenu(Theme{})
	cases := []struct {
		in   string
		want MenuAction
	}{
		{"s", MenuActionSave},
		{"S", MenuActionSave},
		{"l", MenuActionLoad},
		{"L", MenuActionLoad},
		{"n", MenuActionNewVessel},
		{"N", MenuActionNewVessel},
		{"m", MenuActionMissions},
		{"M", MenuActionMissions},
		{"o", MenuActionMultiplayer},
		{"O", MenuActionMultiplayer},
		{"b", MenuActionVAB},
		{"t", MenuActionSettings},
		{"k", MenuActionNone}, // ADR 0082: Keyboard layout is a Settings section
		{"c", MenuActionNone},
		{"C", MenuActionNone},
		{"h", MenuActionHelp},
		{"H", MenuActionHelp},
		{"q", MenuActionQuit},
		{"Q", MenuActionQuit},
		{"esc", MenuActionCancel},
		{"x", MenuActionNone},
		{"", MenuActionNone},
	}
	for _, c := range cases {
		if got := m.HandleKey(c.in); got != c.want {
			t.Errorf("HandleKey(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// TestMenuButtonRowsMatchRenderedLines: the row stored in each
// buttonRange must equal the index of the line in the rendered
// card that visually contains that button (card-relative, B11).
func TestMenuButtonRowsMatchRenderedLines(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		Footer:  lipgloss.NewStyle(),
	}
	m := NewMenu(th)

	// List state: Save / Load / Quit labels should be on the rows
	// the buttonRange records.
	out := m.Render()
	lines := strings.Split(out, "\n")
	for _, b := range []struct {
		name  string
		btn   buttonRange
		label string
	}{
		{"save", menuBtn(m, MenuActionSave), "Save your game"},
		{"load", menuBtn(m, MenuActionLoad), "Load a game"},
		{"new vessel", menuBtn(m, MenuActionNewVessel), "New vessel"},
		{"help", menuBtn(m, MenuActionHelp), "Help"},
		{"main", menuBtn(m, MenuActionMainMenu), "Main menu"},
		{"quit", menuBtn(m, MenuActionQuit), "Quit"},
	} {
		if b.btn.row >= len(lines) {
			t.Errorf("%s: row %d out of bounds (len=%d)", b.name, b.btn.row, len(lines))
			continue
		}
		if !strings.Contains(lines[b.btn.row], b.label) {
			t.Errorf("%s: row %d = %q, expected to contain %q", b.name, b.btn.row, lines[b.btn.row], b.label)
		}
	}

	// Quit fires MenuActionQuit directly on click (#474 removed the
	// menu's own [Yes]/[No] confirm sub-state — the app-level quit
	// prompt owns confirmation now).
	q := menuBtn(m, MenuActionQuit)
	if got := m.HandleClick((q.colStart+q.colEnd)/2, q.row); got != MenuActionQuit {
		t.Errorf("Quit click = %v, want MenuActionQuit", got)
	}
}

// menuBtn is the click target of the row with this action, after a Render.
func menuBtn(m *Menu, a MenuAction) buttonRange {
	for i, r := range m.rows() {
		if r.action == a && i < len(m.btns) {
			return m.btns[i]
		}
	}
	return buttonRange{row: -1}
}

// TestMenuRowsAndTheMainMenuDrop: the rows of p-pause-menu in order, and no
// Main menu row (nor a click target for it) when the seat may not have one.
func TestMenuRowsAndTheMainMenuDrop(t *testing.T) {
	m := NewMenu(Theme{})
	out := m.Render()
	at := 0
	for _, want := range []string{"Main menu", "▸ Save your game", "Load a game", "New vessel", "Missions", "Multiplayer",
		"Build a vessel", "Settings", "Help", "Quit"} {
		i := strings.Index(out[at:], want)
		if i < 0 {
			t.Fatalf("menu lacks %q, or out of order:\n%s", want, out)
		}
		at += i
	}
	if !strings.Contains(out, "h  F1") || strings.Contains(out, "Keyboard") {
		t.Errorf("menu rows wrong:\n%s", out)
	}
	for key, want := range map[string]MenuAction{"e": MenuActionMainMenu, "enter": MenuActionSave} {
		if got := m.HandleKey(key); got != want {
			t.Errorf("%s = %v, want %v", key, got, want)
		}
	}
	m.NoMainMenu = true
	m.Reset()
	out = m.Render()
	if strings.Contains(out, "Main menu") || !strings.Contains(out, "▸ Save your game") {
		t.Errorf("Main menu row drawn, or the cursor off Save your game:\n%s", out)
	}
	if got := m.HandleKey("e"); got != MenuActionNone {
		t.Errorf("e with no Main menu row = %v", got)
	}
	m.HandleKey("up")
	m.HandleKey("up")
	if got := m.HandleKey("enter"); got != MenuActionHelp {
		t.Errorf("two up from the top = %v, want Help (Main menu gone)", got)
	}
}

// TestMenuQuitFiresDirectlyBothPaths (#474): the menu's Quit row no
// longer owns any confirm state of its own — both the "q" key and the
// [Quit] click fire MenuActionQuit immediately, same as every other
// row. Confirmation now lives entirely on the app-level quit prompt
// (App.applyMenuAction arms it), which is the single question ctrl+c
// also raises.
func TestMenuQuitFiresDirectlyBothPaths(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		Footer:  lipgloss.NewStyle(),
	}
	m := NewMenu(th)
	_ = m.Render() // populate button ranges

	for _, key := range []string{"q", "Q"} {
		if got := m.HandleKey(key); got != MenuActionQuit {
			t.Errorf("HandleKey(%q) = %v, want MenuActionQuit", key, got)
		}
	}
	q := menuBtn(m, MenuActionQuit)
	if got := m.HandleClick((q.colStart+q.colEnd)/2, q.row); got != MenuActionQuit {
		t.Errorf("Quit click = %v, want MenuActionQuit", got)
	}
}

// TestMenuArrowsMoveHighlightAndEnterOpensRow (ADR 0052 decision 6): up/down
// walk a highlighted row, enter fires it, the cursor wraps, and Reset puts
// it back on Save. Letters keep working as shortcuts.
func TestMenuArrowsMoveHighlightAndEnterOpensRow(t *testing.T) {
	m := NewMenu(Theme{})
	order := []MenuAction{MenuActionSave, MenuActionLoad, MenuActionNewVessel, MenuActionMissions,
		MenuActionMultiplayer, MenuActionVAB, MenuActionSettings, MenuActionHelp, MenuActionQuit, MenuActionMainMenu}

	if got := m.HandleKey("enter"); got != MenuActionSave {
		t.Fatalf("enter on a fresh menu = %v, want Save", got)
	}
	for i, want := range order {
		if got := m.HandleKey("enter"); got != want {
			t.Errorf("row %d: enter = %v, want %v", i, got, want)
		}
		if got := m.HandleKey("down"); got != MenuActionNone {
			t.Errorf("down returned action %v, want None", got)
		}
	}
	// Past Quit it wraps to Main menu, then Save again.
	if got := m.HandleKey("enter"); got != MenuActionSave {
		t.Errorf("down past the last row did not wrap: enter = %v", got)
	}
	m.HandleKey("up")
	m.HandleKey("up")
	if got := m.HandleKey("enter"); got != MenuActionQuit {
		t.Errorf("up from the first row did not wrap to Quit: enter = %v", got)
	}
	m.Reset()
	if got := m.HandleKey("enter"); got != MenuActionSave {
		t.Errorf("Reset did not return the cursor to Save: enter = %v", got)
	}
}

// TestMenuRendersHighlightAndKeyedFooter: the highlighted row carries a
// marker the others lack, the letters stay beside every row, and the footer
// names the arrow keys instead of the old letter string.
func TestMenuRendersHighlightAndKeyedFooter(t *testing.T) {
	th := Theme{Primary: lipgloss.NewStyle(), Title: lipgloss.NewStyle(), Dim: lipgloss.NewStyle(), Footer: lipgloss.NewStyle()}
	m := NewMenu(th)
	m.HandleKey("down") // Load
	out := m.Render()
	var marked []string
	for _, ln := range strings.Split(out, "\n") {
		if strings.Contains(ln, "▸") {
			marked = append(marked, ln)
		}
	}
	if len(marked) != 1 || !strings.Contains(marked[0], "Load a game") {
		t.Errorf("want exactly one ▸ row and it is Load; got %q", marked)
	}
	// Every row carries its shortcut letter in a column to the right.
	lines := strings.Split(out, "\n")
	for _, r := range menuRows {
		found := r.key == ""
		for _, ln := range lines {
			if strings.Contains(ln, r.label) && strings.HasSuffix(strings.TrimRight(strings.TrimSpace(strings.TrimRight(ln, "│ ")), " "), menuKeyHint(r)) {
				found = true
			}
		}
		if !found {
			t.Errorf("row %q has no shortcut %q at its right:\n%s", r.label, menuKeyHint(r), out)
		}
	}
	for _, want := range []string{"[↑/↓]", "[enter]", "[esc] fly"} {
		if !strings.Contains(out, want) {
			t.Errorf("menu render lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "(c)") || strings.Contains(out, "s/l/b/t/c/h/q") {
		t.Errorf("menu still advertises the old c key:\n%s", out)
	}
	// The card is 40 wide (G9 Q6) and one row per item taller (ADR 0082), wordmark and
	// version on its first inner row.
	// Literal numbers, not the constants: the pin must not move with them.
	if len(lines) != 16 {
		t.Errorf("card is %d rows, want 16", len(lines))
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w != 40 {
			t.Errorf("card row %d is %d cells wide, want 40: %q", i, w, ln)
		}
	}
	if MenuCardW != 40 || MenuCardH != 16 {
		t.Errorf("MenuCardW/H = %dx%d, want 40x16", MenuCardW, MenuCardH)
	}
	if !strings.Contains(lines[1], "Terminal Space Program") {
		t.Errorf("card has no wordmark on its first inner row: %q", lines[1])
	}
}

// TestMenuHasNoVimCursor: j/k never move or fire in the pause menu.
func TestMenuHasNoVimCursor(t *testing.T) {
	m := NewMenu(Theme{})
	for _, k := range []string{"j", "k"} {
		if got := m.HandleKey(k); got != MenuActionNone || m.cursor != 1 {
			t.Errorf("%s moved or fired in the menu (action %v, cursor %d)", k, got, m.cursor)
		}
	}
}
