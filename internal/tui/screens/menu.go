package screens

import (
	"strings"

	"github.com/jasonfen/terminal-space-program/internal/version"
)

// Menu is the splash / pause menu surfaced when the player presses Esc
// on the orbit (home) screen. Three actions: save, load, quit
// (autosave). Replaces the v0.6.3 inline "Quit and save? [y/N]"
// footer prompt with a centered modal that doubles as a "what can I
// do from here" entry point. v0.7.3.3+.
//
// v0.7.4+ added clickable controls; v0.26 (ADR 0033 §F) rehomed
// Save / Load onto the Saves screen, which owns its own destructive
// confirms (§H). #474 removed Quit's own click/keyboard confirm
// sub-state (menuModeConfirmQuit, [Yes]/[No]): the row now fires
// MenuActionQuit directly, same as every other row, and the caller
// (App.applyMenuAction) arms the single app-level quit prompt that
// ctrl+c also raises — one question, one wording, wherever the player
// leaves from.
type Menu struct {
	theme Theme

	// cursor is the highlighted row (ADR 0052 decision 6): up/down move it,
	// enter fires it. Indexes rows().
	cursor int

	// NoMainMenu drops the Main menu row (an SSH guest, or while hosting).
	NoMainMenu bool

	// btns are the rows' click targets, index-aligned with rows(), recomputed
	// each Render so a terminal resize can't stale the hit-tests.
	btns []buttonRange
}

// buttonRange records a clickable label's row + column span. set=false
// means the button isn't rendered in the current mode (Hit returns
// false unconditionally).
type buttonRange struct {
	row, colStart, colEnd int
	set                   bool
}

func (br buttonRange) Hit(col, row int) bool {
	return br.set && row == br.row && col >= br.colStart && col < br.colEnd
}

func NewMenu(th Theme) *Menu {
	m := &Menu{theme: th}
	m.Reset()
	return m
}

// Reset puts the cursor on Save Game, not on Main menu above it (enter would
// leave the flight), and forgets the click targets, so a stale hit-test from the
// previous time the menu was open can't linger.
func (m *Menu) Reset() {
	m.cursor, m.btns = 0, nil
	if !m.NoMainMenu {
		m.cursor = 1
	}
}

// MenuAction enumerates the menu's outcomes. Returned by HandleKey
// and HandleClick so the caller (App.Update) can perform the actual
// save / load / quit dispatch — the screen stays decoupled from sim
// and save packages.
type MenuAction int

const (
	MenuActionNone   MenuAction = iota // unhandled key / click
	MenuActionCancel                   // esc / [Back] — return to orbit
	MenuActionSave
	MenuActionLoad
	MenuActionVAB      // v0.24 / ADR 0029: open the Vehicle Assembly (VAB) screen
	MenuActionSettings // v0.13: open the per-Chip visibility screen
	MenuActionHelp     // #425: open the F1 help overlay
	MenuActionQuit
	MenuActionNewVessel   // the screen `n` opens
	MenuActionMissions    // the screen `M` opens
	MenuActionMultiplayer // the screen `O` opens
	MenuActionMainMenu    // autosave, then the start menu (ADR 0082)
)

// menuRow is one pause-menu row: its shortcut letter, label and action.
type menuRow struct {
	key, label string
	action     MenuAction
}

// menuRows is the row order, top to bottom. The letters are shortcuts that
// sit beside each row; up/down + enter reach the same actions (ADR 0052
// decision 6), written as the flight key that opens the same screen.
var menuRows = []menuRow{
	{"e", "Main menu", MenuActionMainMenu},
	{"s", "Save Game", MenuActionSave},
	{"l", "Load Game", MenuActionLoad},
	{"n", "New vessel", MenuActionNewVessel},
	{"M", "Missions", MenuActionMissions},
	{"O", "Multiplayer", MenuActionMultiplayer},
	{"b", "Build (VAB)", MenuActionVAB},
	{"t", "Settings", MenuActionSettings},
	// #425: a real pointer to the F1 overlay, the actual keybinding list.
	{"h", "Help", MenuActionHelp},
	{"q", "Quit", MenuActionQuit},
}

// rows is menuRows less what this seat doesn't get.
func (m *Menu) rows() []menuRow {
	if !m.NoMainMenu {
		return menuRows
	}
	out := make([]menuRow, 0, len(menuRows))
	for _, r := range menuRows {
		if r.action != MenuActionMainMenu {
			out = append(out, r)
		}
	}
	return out
}

// HandleKey maps a raw key string to a MenuAction. Lower- and
// upper-case both match. Every row — including Quit — fires its action
// directly; #474 moved quit's confirm off this screen entirely and
// onto the single app-level quit prompt (App.applyMenuAction arms it
// via a.armQuit), the same card ctrl+c raises, so there's one
// question and one wording wherever the player leaves from.
func (m *Menu) HandleKey(s string) MenuAction {
	rows := m.rows()
	switch s {
	case "esc":
		return MenuActionCancel
	case "up":
		m.cursor = (m.cursor - 1 + len(rows)) % len(rows)
		return MenuActionNone
	case "down":
		m.cursor = (m.cursor + 1) % len(rows)
		return MenuActionNone
	case "enter":
		return rows[minInt(m.cursor, len(rows)-1)].action
	}
	for _, r := range rows {
		if r.key != "" && strings.EqualFold(s, r.key) {
			return r.action
		}
	}
	return MenuActionNone
}

// HandleClick maps a (col, row) click to a MenuAction. Every row fires
// its action directly on click; Quit's confirm is the app-level quit prompt.
func (m *Menu) HandleClick(col, row int) MenuAction {
	rows := m.rows()
	for i, br := range m.btns {
		if i < len(rows) && br.Hit(col, row) {
			return rows[i].action
		}
	}
	return MenuActionNone
}

// MenuCardW / MenuCardH are the pause card's size (B11 / G9 Q6).
const (
	MenuCardW = 40
	MenuCardH = 16
)

// menuKeyHint is the letters column of a row: the shortcut, plus F1 beside
// Help.
func menuKeyHint(r menuRow) string {
	if r.action == MenuActionHelp {
		return r.key + "  F1"
	}
	return r.key
}

// Render returns the pause card (B11 / G9 Q6): a rounded MenuCardW x
// MenuCardH box holding the wordmark and version, the items with
// their shortcut letters in a column, and the legend. The App composites
// it over the dimmed map. Click ranges are recorded relative to the
// card's top-left corner (row 0 is its top edge); the App subtracts the
// card's origin before calling HandleClick. The highlighted row carries a
// ▸ in the indent; the label column does not move.
func (m *Menu) Render() string {
	const inner = MenuCardW - 2
	title := "  " + m.theme.Title.Render(wordmark) + "  " + m.theme.Dim.Render(menuVersion())
	lines := []string{""}
	m.btns = m.btns[:0]
	for i, r := range m.rows() {
		cursor := "  "
		label := padCells(r.label, 20)
		if r.action == MenuActionNewVessel {
			label = actionStyle.Render(label) // makes something new
		}
		if i == m.cursor {
			cursor = m.theme.Primary.Render("▸") + " "
			if r.action != MenuActionNewVessel {
				label = m.theme.Primary.Render(label)
			}
		}
		// Rows are full-width click targets inside the card; rows 0 (top
		// edge), 1 (title) and 2 (blank) precede the first item.
		m.btns = append(m.btns, buttonRange{row: 3 + i, colStart: 1, colEnd: 1 + inner, set: true})
		lines = append(lines, "  "+cursor+label+m.theme.Dim.Render(menuKeyHint(r)))
	}
	lines = append(lines, "")
	lines = append(lines, "  "+m.theme.Footer.Render("[↑/↓] pick  [enter] open  [esc] fly"))
	return strings.Join(formBox(m.theme, title, lines, MenuCardW), "\n")
}

// menuVersion is the version string on the card.
func menuVersion() string { return version.Version }
