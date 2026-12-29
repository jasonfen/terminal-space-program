// Package keytest builds the key presses tests feed the game, so the shape of
// a Bubble Tea key message is written in one place (#1199).
package keytest

import (
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Runes is typed text: a letter, a symbol, or a paste.
func Runes(rs []rune) tea.KeyPressMsg {
	if len(rs) != 1 {
		return tea.KeyPressMsg{Code: tea.KeyExtended, Text: string(rs)}
	}
	r := rs[0]
	k := tea.KeyPressMsg{Code: unicode.ToLower(r), Text: string(r)}
	if unicode.IsUpper(r) {
		k.Mod, k.ShiftedCode = tea.ModShift, r
	}
	return k
}

// Code is a named key with no text: enter, esc, an arrow, a function key, a
// ctrl chord (Code('c', tea.ModCtrl)), a shifted arrow.
func Code(c rune, mod ...tea.KeyMod) tea.KeyPressMsg {
	k := tea.KeyPressMsg{Code: c}
	for _, m := range mod {
		k.Mod |= m
	}
	return k
}

// Space is the space bar as the terminal delivers it.
func Space() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "} }

// Alt holds alt with k; an alt chord carries no text.
func Alt(k tea.KeyPressMsg) tea.KeyPressMsg {
	k.Mod |= tea.ModAlt
	k.Text = ""
	return k
}
