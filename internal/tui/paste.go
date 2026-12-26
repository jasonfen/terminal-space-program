package tui

import (
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// paste types a pasted string into the open text field, one key at a time, so
// a pasted word is never read as a key binding. With no field open it does
// nothing: pasted text is not a command.
func (a *App) paste(text string) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	for _, r := range text {
		if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		if unicode.IsControl(r) || !a.takesText() {
			continue
		}
		_, cmd := a.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		cmds = append(cmds, cmd)
	}
	return a, tea.Batch(cmds...)
}

// takesText is capturingText less the plan pickers (they hold the keys but
// read them as commands), plus the maneuver planner's number fields.
func (a *App) takesText() bool {
	if a.card != nil || a.sizeGated() {
		return false
	}
	if a.orbitView.RendezvousPickerOpen() || a.orbitView.SpacingPickerOpen() || a.orbitView.CircularizePickerOpen() {
		return false
	}
	return a.capturingText() || a.active == screenManeuver && a.maneuver.TextFieldFocused()
}
