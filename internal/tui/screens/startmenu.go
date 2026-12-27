package screens

import (
	"github.com/jasonfen/terminal-space-program/internal/version"
)

// StartMenu is the page a solo game opens on (ADR 0082). The App fills the
// rows, because the notes come from the save folder.
type StartMenu struct {
	theme  Theme
	rows   []StartRow
	cursor int

	// Head is set by the App before each Render.
	Head PageHead
}

// StartAction is one start menu row's outcome.
type StartAction int

const (
	StartNone StartAction = iota
	StartContinue
	StartNewFlight
	StartLoad
	StartMultiplayer
	StartBuild
	StartSettings
	StartHelp
	StartQuit
)

// StartRow is one row: what it does and the dim note beside it.
type StartRow struct {
	Action StartAction
	Note   string
}

var startLabels = map[StartAction]string{
	StartContinue:    "Continue",
	StartNewFlight:   "New flight",
	StartLoad:        "Load a game",
	StartMultiplayer: "Multiplayer",
	StartBuild:       "Build a vessel",
	StartSettings:    "Settings",
	StartHelp:        "Help",
	StartQuit:        "Quit",
}

func NewStartMenu(th Theme) *StartMenu { return &StartMenu{theme: th} }

// SetRows replaces the rows, keeping the cursor on the row it was on. A
// first fill, or a row that is gone, lands on the first.
func (s *StartMenu) SetRows(rows []StartRow) {
	on := StartNone
	if s.cursor < len(s.rows) {
		on = s.rows[s.cursor].Action
	}
	s.rows, s.cursor = rows, 0
	for i, r := range rows {
		if r.Action == on {
			s.cursor = i
		}
	}
}

// HandleKey maps a raw key string to a StartAction.
func (s *StartMenu) HandleKey(key string) StartAction {
	n := len(s.rows)
	if n == 0 {
		return StartNone
	}
	switch key {
	case "up", "k":
		s.cursor = (s.cursor - 1 + n) % n
	case "down", "j":
		s.cursor = (s.cursor + 1) % n
	case "enter":
		return s.rows[s.cursor].Action
	case "q", "Q":
		return StartQuit
	}
	return StartNone
}

// Wheel moves the cursor, stopping at the ends.
func (s *StartMenu) Wheel(delta int) {
	s.cursor = maxInt(0, minInt(s.cursor+delta, len(s.rows)-1))
}

// Render draws the open page, version top right.
func (s *StartMenu) Render(width, height int) string {
	rows := make([]listRow, len(s.rows))
	for i, r := range s.rows {
		rows[i] = listRow{text: padCells(startLabels[r.Action], 19), note: r.Note}
	}
	head := s.Head
	head.Clock = s.theme.Dim.Render(version.Version)
	return openPage(s.theme, width, height, head, s.theme.Title.Render("Terminal Space Program"), "",
		append([]string{""}, renderList(s.theme, rows, s.cursor, pageBodyHeight(height)-1)...),
		[]keyHint{{"↑/↓", "move"}, {"enter", "choose"}, {"q", "quit"}})
}
