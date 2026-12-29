package screens

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/save"
)

// SavesScreen is the unified Saves browser (v0.26 / ADR 0033 §F): one
// list of every entry in the saves directory — named saves plus the
// reserved quicksave/autosave lanes — with metadata columns, reached
// from both pause-menu items. The entry point selects load-mode vs
// save-mode; save-mode prepends a "＋ New save…" row (Save-As) and
// turns Enter-on-a-named-row into an overwrite.
//
// It follows the MenuAction mold: the screen holds only UI state (the
// App passes the []save.SaveInfo listing at Open, the way the spawn
// form receives ListDesigns), and every player intent is returned as
// a SavesCommand for App.Update to dispatch against the save package —
// the screen never touches the filesystem or the world.
type SavesScreen struct {
	theme Theme
	mode  SavesMode
	state savesState

	entries     []save.SaveInfo // as listed by save.List — already newest-first
	cursor      int             // row index; save-mode row 0 is the New-save row
	defaultName string          // Save-As prefill: active vessel + in-game day (§B)

	// pendingID/pendingName capture the row a confirm or rename is
	// about; the display name is echoed in the prompt.
	pendingID   string
	pendingName string
	// fromNaming: the overwrite card came from typing a taken name, so its
	// way out goes back to the name box.
	fromNaming bool
	// suggested is set while the name box holds an untouched suggestion.
	suggested bool

	// input is the shared name-entry field (Save-As + rename), the
	// same bubbles/textinput the maneuver form uses.
	input textinput.Model

	// card is the ask on screen while state is one of the three confirm
	// gates (ADR 0054, #633): the App draws it over the dimmed list and
	// routes a click on one of its rows to HandleKey as enter.
	card *Card

	// find is the `/` line; while it is on, the list holds only its matches.
	find findLine

	// Head is the clock, status line and esc target the App sets per frame.
	Head PageHead
}

// SavesMode is the entry-point flag: which pause-menu item opened the
// screen (ADR 0033 §F).
type SavesMode int

const (
	SavesModeLoad SavesMode = iota
	SavesModeSave
)

// savesState tracks the screen's sub-state: browsing the list, one of
// the three confirm gates (§H — load and delete confirm; overwrite is
// destructive the same way), or name entry (Save-As / rename).
type savesState int

const (
	savesStateBrowse savesState = iota
	savesStateConfirmLoad
	savesStateConfirmDelete
	savesStateConfirmOverwrite
	savesStateNameNew
	savesStateRename
)

// SavesActionKind enumerates the intents the screen hands back to the
// App. Every destructive kind is only ever emitted after its confirm
// gate (§H).
type SavesActionKind int

const (
	SavesActionNone      SavesActionKind = iota
	SavesActionCancel                    // esc: leave the screen
	SavesActionLoad                      // load ID (post-confirm)
	SavesActionDelete                    // delete ID (post-confirm)
	SavesActionRename                    // rename ID → Name (no gate — benign Meta edit)
	SavesActionSaveNew                   // Save-As: write a NEW named save called Name
	SavesActionOverwrite                 // overwrite ID in place (post-confirm)
)

// SavesCommand is one dispatched intent: the kind plus the target file
// ID (never a display-name match — duplicate names are legal, §B) and
// the entered/display name where relevant.
type SavesCommand struct {
	Kind SavesActionKind
	ID   string
	Name string
}

func NewSavesScreen(th Theme) *SavesScreen {
	in := newInput()
	in.CharLimit = 48
	in.Prompt = ""
	in.SetWidth(40)
	// bubbles deleteWordForward indexes out of range on the last rune and
	// crashes the game; nothing here needs it.
	in.KeyMap.DeleteWordForward.SetEnabled(false)
	return &SavesScreen{theme: th, input: in}
}

// Open (re)initialises the screen for a fresh visit: the entry-point
// mode, the current directory listing (newest-first, as save.List
// returns it), and the Save-As default name computed by the App from
// the live world (active vessel + in-game day).
func (sc *SavesScreen) Open(mode SavesMode, entries []save.SaveInfo, defaultName string) {
	sc.mode = mode
	sc.entries = entries
	sc.defaultName = defaultName
	sc.cursor = 0
	sc.state = savesStateBrowse
	sc.pendingID, sc.pendingName = "", ""
	sc.card = nil
	sc.find = findLine{}
}

// SetEntries refreshes the listing in place (after a delete / rename /
// Save-As) and clamps the cursor to the new row count.
func (sc *SavesScreen) SetEntries(entries []save.SaveInfo) {
	sc.entries = entries
	if max := sc.rowCount() - 1; sc.cursor > max {
		sc.cursor = max
	}
	if sc.cursor < 0 {
		sc.cursor = 0
	}
}

// Mode reports the entry-point mode the screen was opened in.
func (sc *SavesScreen) Mode() SavesMode { return sc.mode }

// CapturingText reports whether the screen is in a free-text sub-state
// (Save-As / rename name entry, or the find line) — every keystroke is literal input for
// the name field, so the App must not keyboard-layout-normalize it or
// let global hotkeys (the backtick boss key) intercept it (findings 3 +
// 9). Browse and confirm states are NOT capturing: their keys are
// commands and route normally.
func (sc *SavesScreen) CapturingText() bool {
	return sc.state == savesStateNameNew || sc.state == savesStateRename ||
		sc.find.on && sc.state == savesStateBrowse
}

// EntryCount reports the number of listed saves (excluding the
// save-mode New-save row).
func (sc *SavesScreen) EntryCount() int { return len(sc.entries) }

// newRow stands for the "New save" row in rows.
const newRow = -1

// rows is what the list shows: an index into entries per row, or newRow.
// Save mode leads with New save, except while finding.
func (sc *SavesScreen) rows() []int {
	var out []int
	if sc.mode == SavesModeSave && !sc.find.on {
		out = append(out, newRow)
	}
	for i, info := range sc.entries {
		if sc.find.matches(sc.displayName(info), info.Meta.ActiveVesselName) {
			out = append(out, i)
		}
	}
	return out
}

func (sc *SavesScreen) rowCount() int { return len(sc.rows()) }

// entryAt maps a row to its SaveInfo. ok=false on the New-save row or
// past the list.
func (sc *SavesScreen) entryAt(row int) (save.SaveInfo, bool) {
	rows := sc.rows()
	if row < 0 || row >= len(rows) || rows[row] == newRow {
		return save.SaveInfo{}, false
	}
	return sc.entries[rows[row]], true
}

// endFind closes the find line, keeping the cursor on the save it was on.
func (sc *SavesScreen) endFind() {
	info, had := sc.entryAt(sc.cursor)
	sc.find, sc.cursor = findLine{}, 0
	for row := range sc.rows() {
		if e, ok := sc.entryAt(row); had && ok && e.ID == info.ID {
			sc.cursor = row
		}
	}
}

// Wheel moves the cursor, unless a name is being typed or a card is up.
func (sc *SavesScreen) Wheel(delta int) {
	if sc.state == savesStateBrowse {
		sc.cursor = maxInt(0, minInt(sc.cursor+delta, sc.rowCount()-1))
	}
}

// HandleKey maps a keypress to a SavesCommand. Most keys only mutate
// screen state (cursor, confirm gates, the name input) and return
// Kind == SavesActionNone; a command with any other Kind is a
// finalised intent for the App to dispatch.
func (sc *SavesScreen) HandleKey(msg tea.KeyPressMsg) SavesCommand {
	key := msg.String()
	switch sc.state {
	case savesStateNameNew, savesStateRename:
		switch key {
		case "esc":
			sc.state = savesStateBrowse
			return SavesCommand{}
		case "enter":
			name := strings.TrimSpace(sc.input.Value())
			naming := sc.state
			if sc.renameTaken() {
				return SavesCommand{} // the prompt says so
			}
			sc.state = savesStateBrowse
			if naming == savesStateNameNew {
				// Empty / whitespace falls back to the default rather
				// than minting a nameless save (§B default name).
				if name == "" {
					name = sc.defaultName
				}
				if info, ok := sc.named(name, ""); ok { // a taken name asks first
					sc.pendingID, sc.pendingName = info.ID, name
					sc.raise(savesStateConfirmOverwrite)
					sc.fromNaming = true
					return SavesCommand{}
				}
				return SavesCommand{Kind: SavesActionSaveNew, Name: name}
			}
			if name == "" {
				return SavesCommand{} // rename to nothing: keep the old name
			}
			return SavesCommand{Kind: SavesActionRename, ID: sc.pendingID, Name: name}
		default:
			if sc.suggested && msg.Text != "" {
				sc.input.SetValue("") // typing replaces the suggestion
			}
			sc.suggested = false
			var cmd tea.Cmd
			sc.input, cmd = sc.input.Update(msg)
			_ = cmd // cursor-blink command dropped — static cursor is fine here
			return SavesCommand{}
		}

	case savesStateConfirmLoad, savesStateConfirmDelete, savesStateConfirmOverwrite:
		return sc.cardKey(key)
	}

	// Browse state.
	if sc.find.on {
		switch key {
		case "esc":
			sc.endFind()
		case "up":
			sc.Wheel(-1)
		case "down":
			sc.Wheel(1)
		case "enter":
			return sc.activateCursor()
		default:
			if sc.find.key(key) {
				sc.cursor = 0
			}
		}
		return SavesCommand{}
	}
	switch key {
	case "esc":
		return SavesCommand{Kind: SavesActionCancel}
	case "/":
		if len(sc.entries) > 0 {
			info, had := sc.entryAt(sc.cursor)
			sc.find.on, sc.cursor = true, 0
			for row := range sc.rows() {
				if e, ok := sc.entryAt(row); had && ok && e.ID == info.ID {
					sc.cursor = row
				}
			}
		}
	case "up":
		sc.Wheel(-1)
	case "down":
		sc.Wheel(1)
	case "enter":
		return sc.activateCursor()
	case "d", "D":
		// Delete works on every lane — reserved lanes are managed but
		// deletable (§F); the confirm gate covers the destructiveness.
		if info, ok := sc.entryAt(sc.cursor); ok {
			sc.pendingID, sc.pendingName = info.ID, sc.displayName(info)
			sc.raise(savesStateConfirmDelete)
		}
	case "r", "R":
		if info, ok := sc.entryAt(sc.cursor); ok && renamable(info) {
			sc.pendingID, sc.pendingName = info.ID, sc.displayName(info)
			sc.beginNaming(savesStateRename, info.Meta.Name)
		}
	}
	return SavesCommand{}
}

// named finds the newest named save called name, other than the file except.
func (sc *SavesScreen) named(name, except string) (save.SaveInfo, bool) {
	for _, info := range sc.entries {
		if renamable(info) && info.Meta.Name == name && info.ID != except {
			return info, true
		}
	}
	return save.SaveInfo{}, false
}

// renameTaken: the rename box holds another save's name.
func (sc *SavesScreen) renameTaken() bool {
	_, taken := sc.named(strings.TrimSpace(sc.input.Value()), sc.pendingID)
	return sc.state == savesStateRename && taken
}

// renamable: a benign Meta edit (no confirm, §H), disabled on the reserved
// lanes (§F), which carry no player name by design.
func renamable(info save.SaveInfo) bool {
	return info.Lane == save.LaneNamed && !info.Unreadable
}

// enterVerb is what enter does on the cursor row, "" for nothing.
func (sc *SavesScreen) enterVerb() string {
	rows := sc.rows()
	if sc.cursor >= len(rows) {
		return ""
	}
	if rows[sc.cursor] == newRow {
		return "new save"
	}
	info := sc.entries[rows[sc.cursor]]
	switch {
	case info.Unreadable:
		// Listed only so it is visible and deletable (§C).
		return ""
	case sc.mode == SavesModeLoad:
		return "load"
	case info.Lane != save.LaneNamed:
		return "" // reserved lanes: loadable + deletable only (§F)
	}
	return "overwrite"
}

// activateCursor is the Enter action on the current row: New-save row
// opens naming prefilled with the default; load and overwrite ask first (§H).
func (sc *SavesScreen) activateCursor() SavesCommand {
	verb := sc.enterVerb()
	if verb == "new save" {
		sc.beginNaming(savesStateNameNew, sc.defaultName)
		return SavesCommand{}
	}
	info, ok := sc.entryAt(sc.cursor)
	if !ok || verb == "" {
		return SavesCommand{}
	}
	sc.pendingID, sc.pendingName = info.ID, sc.displayName(info)
	if verb == "overwrite" {
		sc.raise(savesStateConfirmOverwrite)
	} else {
		sc.raise(savesStateConfirmLoad)
	}
	return SavesCommand{}
}

// The saves cards' row IDs, what the screen answers on.
const (
	rowSaveLoad      = "load"
	rowSaveDelete    = "delete"
	rowSaveOverwrite = "overwrite"
	rowSaveOut       = "out"
)

// raise opens the card for one of the three confirm gates on the pending row
// (ADR 0054 inventory rows 6-8). Every verb here destroys or discards data, so
// each card opens on its way-out row: enter on a fresh card never destroys.
func (sc *SavesScreen) raise(st savesState) {
	sc.state, sc.fromNaming = st, false
	yes := func(id, label string) CardRow {
		return CardRow{ID: id, Label: label, Key: "y", Letters: []string{"y", "Y"}}
	}
	out := func(label string) CardRow {
		return CardRow{ID: rowSaveOut, Label: label, Key: "n  esc", Letters: []string{"n", "N", "esc"}}
	}
	switch st {
	case savesStateConfirmLoad:
		sc.card = NewCard(sc.theme, "Load "+sc.pendingName+"?", "discards the current state",
			[]CardRow{yes(rowSaveLoad, "load"), out("cancel")}, 1)
	case savesStateConfirmDelete:
		sc.card = NewCard(sc.theme, "Delete "+sc.pendingName+"?", "This cannot be undone.",
			[]CardRow{yes(rowSaveDelete, "delete"), out("keep it")}, 1)
	case savesStateConfirmOverwrite:
		sc.card = NewCard(sc.theme, "Overwrite '"+sc.pendingName+"'?", "",
			[]CardRow{yes(rowSaveOverwrite, "overwrite"), out("cancel")}, 1)
	}
}

// ActiveCard is the ask on screen, or nil. The App composites it over the
// dimmed screen and routes clicks to it.
func (sc *SavesScreen) ActiveCard() *Card {
	switch sc.state {
	case savesStateConfirmLoad, savesStateConfirmDelete, savesStateConfirmOverwrite:
		return sc.card
	}
	return nil
}

// cardKey answers the card that is up: up/down move the ▸, enter picks the
// highlighted row, a row's own letters pick it, every other key is swallowed.
func (sc *SavesScreen) cardKey(key string) SavesCommand {
	if sc.card == nil {
		sc.state = savesStateBrowse
		return SavesCommand{}
	}
	switch key {
	case "up", "k":
		sc.card.Up()
	case "down", "j":
		sc.card.Down()
	case "enter":
		return sc.cardPicked(sc.card.Choice())
	default:
		if row, ok := sc.card.Letter(key); ok {
			return sc.cardPicked(row)
		}
	}
	return SavesCommand{}
}

// cardPicked closes the card and returns the answer for the row picked.
func (sc *SavesScreen) cardPicked(row int) SavesCommand {
	id := sc.card.RowID(row)
	sc.card, sc.state = nil, savesStateBrowse
	switch id {
	case rowSaveLoad:
		return SavesCommand{Kind: SavesActionLoad, ID: sc.pendingID, Name: sc.pendingName}
	case rowSaveDelete:
		return SavesCommand{Kind: SavesActionDelete, ID: sc.pendingID, Name: sc.pendingName}
	case rowSaveOverwrite:
		return SavesCommand{Kind: SavesActionOverwrite, ID: sc.pendingID, Name: sc.pendingName}
	case rowSaveOut:
		if sc.fromNaming {
			sc.state = savesStateNameNew
		}
	}
	return SavesCommand{}
}

// beginNaming enters a name-entry state with the input prefilled and
// focused, cursor at the end. Typing adds to a name being renamed and
// replaces a new save's suggestion.
func (sc *SavesScreen) beginNaming(state savesState, prefill string) {
	sc.state = state
	sc.suggested = state == savesStateNameNew
	st := sc.input.Styles()
	st.Focused.Text = lipgloss.NewStyle()
	if state == savesStateNameNew {
		st.Focused.Text = actionStyle // as the New save row it replaces
	}
	sc.input.SetStyles(st)
	sc.input.SetValue(prefill)
	sc.input.CursorEnd()
	sc.input.Focus()
}

// displaySaveName is the name cell / prompt label for an entry: the
// player-facing Meta.Name for named saves ("(unnamed)" for a Meta-less
// legacy file), and a lane badge for the reserved quicksave/autosave
// lanes — which carry no player name by design (§D).
func displaySaveName(info save.SaveInfo, autosaveRank int) string {
	if info.Unreadable {
		// Kept within the name column (savesColName=26) so it isn't
		// ellipsised: "unreadable (newer version)" is exactly 26.
		if info.Note != "" {
			return "unreadable (" + info.Note + ")"
		}
		return "unreadable"
	}
	switch info.Lane {
	case save.LaneQuicksave:
		return "[QUICKSAVE]"
	case save.LaneAutosave:
		// Numbered by list position (1 = newest shown), not by the
		// ring-slot file name, so the badge agrees with the sort (#503).
		return fmt.Sprintf("[AUTOSAVE %d]", autosaveRank)
	}
	if info.Meta.Name == "" {
		return "(unnamed)"
	}
	return info.Meta.Name
}

// SaveDisplayNames is the Load menu's name for every entry, in order: the
// same text the browser draws, autosave badges numbered by list position.
// The --load flag matches against it.
func SaveDisplayNames(infos []save.SaveInfo) []string {
	out := make([]string, len(infos))
	rank := 0
	for i, in := range infos {
		if in.Lane == save.LaneAutosave {
			rank++
		}
		out[i] = displaySaveName(in, rank)
	}
	return out
}

// formatInGameDate renders Meta.InGameEpoch as sim date and time (the
// orbit HUD's clock chip shows the date; the time tells two saves on the
// same sim day apart, #503); a
// zero epoch (Meta-less legacy header, imported save) renders blank —
// the date is unknowable without hydrating the Payload.
func formatInGameDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02 15:04")
}

// formatSavedAt renders the wall-clock write time in the player's
// local timezone; blank when unknown.
func formatSavedAt(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}

// Column layout: marker(2) + name(28) + savedat(18) + ingame(18) + vessel,
// each column followed by savesColGap so adjacent cells never fuse.
const (
	savesColName    = 28
	savesColSavedAt = 18
	savesColInGame  = 18
	savesColGap     = "  " // explicit inter-column gap (finding 8)
)

// padCell renders s in a fixed-width column: display-width-truncated
// (ellipsis on overflow), padded to width, then an explicit 2-space gap.
// Width is measured with lipgloss.Width (via truncWidth), so wide runes
// (CJK, emoji) occupy the right number of display cells instead of being
// over-counted one-per-rune — which previously misaligned every column
// after a wide cell. The trailing gap stops a full-width cell from
// fusing into the next column. Apply to plain, un-styled text.
func padCell(s string, width int) string {
	s = truncWidth(s, width)
	if pad := width - lipgloss.Width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s + savesColGap
}

// Render draws the open page: column header, the list, and under it the
// rename prompt while one is up.
func (sc *SavesScreen) Render(width, height int) string {
	naming := sc.state == savesStateNameNew || sc.state == savesStateRename
	listH := pageBodyHeight(height) - 1
	if sc.state == savesStateRename {
		listH -= 2
	}

	var rows []listRow
	for _, i := range sc.rows() {
		if i == newRow {
			rows = append(rows, listRow{text: "New save", action: true})
			continue
		}
		info := sc.entries[i]
		rows = append(rows, listRow{dim: info.Unreadable, text: padCell(sc.displayName(info), savesColName) +
			padCell(formatSavedAt(info.Meta.SavedAt), savesColSavedAt) +
			padCell(formatInGameDate(info.Meta.InGameEpoch), savesColInGame) +
			info.Meta.ActiveVesselName})
	}

	body := []string{sc.theme.Dim.Render("  " + padCell("NAME", savesColName) + padCell("SAVED", savesColSavedAt) +
		padCell("IN-GAME", savesColInGame) + "VESSEL")}
	list := renderList(sc.theme, rows, sc.cursor, listH)
	if sc.state == savesStateNameNew && len(list) > 0 {
		// New save is row 0, the cursor's: the name is typed in its place.
		list[0] = sc.theme.Primary.Render("▸") + " " + sc.input.View()
	}
	body = append(body, list...)
	if len(rows) == 0 {
		none := "  (no saves yet, F5 quicksaves, or save from the menu)"
		if sc.find.on && len(sc.find.text) > 0 {
			none = fmt.Sprintf("  (no save matches %q)", string(sc.find.text))
		}
		body = append(body, sc.theme.Dim.Render(none))
	}
	if sc.state == savesStateRename {
		prompt := "  rename to: " + sc.input.View()
		if sc.renameTaken() {
			prompt += "  " + sc.theme.Warning.Render("name taken")
		}
		body = append(body, "", prompt)
	}

	title := "Load a game"
	if sc.mode == SavesModeSave {
		title = "Save your game"
	}
	title = sc.theme.Title.Render(title)
	if sc.find.on {
		title += "   " + sc.theme.Primary.Render("find:") + " " + string(sc.find.text) + "▏"
	}
	fact := fmt.Sprintf("%d saves", len(sc.entries))
	if len(sc.entries) == 1 {
		fact = "1 save"
	}
	if sc.find.on {
		fact = fmt.Sprintf("%d of %s", len(rows), fact)
	}
	return openPage(sc.theme, width, height, sc.Head, title, fact, body, sc.keyHints(naming))
}

// keyHints is the key line: only what works on the highlighted row.
func (sc *SavesScreen) keyHints(naming bool) []keyHint {
	if naming {
		act := "save"
		if sc.state == savesStateRename {
			act = "confirm"
		}
		return []keyHint{{"type", "a name"}, {"enter", act}, {"esc", "cancel"}}
	}
	var hints []keyHint
	if sc.find.on {
		hints = append(hints, keyHint{"type", "a name or vessel"})
	}
	if sc.rowCount() > 1 {
		hints = append(hints, keyHint{"↑/↓", "move"})
	}
	if verb := sc.enterVerb(); verb != "" {
		hints = append(hints, keyHint{"enter", verb})
	}
	if sc.find.on {
		return append(hints, keyHint{"esc", "clear"})
	}
	if len(sc.entries) > 0 {
		hints = append(hints, keyHint{"/", "find"})
	}
	if info, ok := sc.entryAt(sc.cursor); ok {
		if renamable(info) {
			hints = append(hints, keyHint{"r", "rename"})
		}
		hints = append(hints, keyHint{"d", "delete"})
	}
	back := sc.Head.Back
	if back == "" {
		back = "menu"
	}
	return append(hints, keyHint{"esc", back})
}

// displayName is displaySaveName with the autosave badge numbered by the
// entry's position among the autosaves in the order the list is shown
// (1 = the top autosave row), not by its ring-slot file name (#503).
func (sc *SavesScreen) displayName(info save.SaveInfo) string {
	rank := 0
	if info.Lane == save.LaneAutosave {
		for _, e := range sc.entries {
			if e.Lane == save.LaneAutosave {
				rank++
			}
			if e.ID == info.ID {
				break
			}
		}
	}
	return displaySaveName(info, rank)
}
