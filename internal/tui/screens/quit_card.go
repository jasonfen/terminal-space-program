package screens

import "strings"

// The quit card (Jason 2026-10-05: "when I press q, can a quit menu showing
// the save before quitting? option selections display instead of putting
// the options down in the bottom of the screen?"). It replaces the #474
// bottom-band prompt with a card centred over the screen. Since ADR 0054 it
// is an instance of the shared Card: ↑/↓ + enter pick, y / n / esc answer
// directly. It asks once (#1241).

// The quit card's row IDs, what the App answers on.
const (
	QuitRowSave   = "save-and-quit" // autosave, then quit
	QuitRowNoSave = "no-save"       // quit writing nothing
	QuitRowStay   = "stay"          // back to where the quit was opened
)

// QuitCardW is the quit card's width, the shared card's.
const QuitCardW = CardW

// NewQuitCard returns the quit prompt, opening on the row that keeps the
// flight, or on the way out when unsavedDesign. A multiplayer guest has no "without saving": their flight is written
// on the way out whatever they choose, so their card offers quit and stay only.
// unsavedDesign adds that the VAB's edits go: neither save holds them.
func NewQuitCard(th Theme, guest, unsavedDesign bool) *Card {
	note := ""
	hostRow, guestRow := 0, 0
	if unsavedDesign {
		note = "discards the unsaved VAB edits"
		hostRow, guestRow = 2, 1
	}
	if guest {
		return NewCard(th, "Quit?", strings.TrimSpace("Your flight saves automatically.\n"+note), []CardRow{
			{ID: QuitRowSave, Label: "quit", Key: "y", Letters: []string{"y", "Y"}},
			{ID: QuitRowStay, Label: "stay", Key: "esc", Letters: []string{"esc"}},
		}, guestRow)
	}
	return NewCard(th, "Quit?", note, []CardRow{
		{ID: QuitRowSave, Label: "Save and quit", Key: "y", Letters: []string{"y", "Y"}},
		{ID: QuitRowNoSave, Label: "Quit without saving", Key: "n", Letters: []string{"n", "N"}},
		{ID: QuitRowStay, Label: "Back", Key: "esc", Letters: []string{"esc"}},
	}, hostRow)
}
