package screens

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
// flight. A multiplayer guest has no "without saving": their flight is written
// on the way out whatever they choose, so their card offers quit and stay only.
func NewQuitCard(th Theme, guest bool) *Card {
	if guest {
		return NewCard(th, "Quit?", "Your flight saves automatically.", []CardRow{
			{ID: QuitRowSave, Label: "quit", Key: "y", Letters: []string{"y", "Y"}},
			{ID: QuitRowStay, Label: "stay", Key: "esc", Letters: []string{"esc"}},
		}, 0)
	}
	return NewCard(th, "Quit?", "", []CardRow{
		{ID: QuitRowSave, Label: "Save and quit", Key: "y", Letters: []string{"y", "Y"}},
		{ID: QuitRowNoSave, Label: "Quit without saving", Key: "n", Letters: []string{"n", "N"}},
		{ID: QuitRowStay, Label: "Back", Key: "esc", Letters: []string{"esc"}},
	}, 0)
}
