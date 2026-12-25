// Package keytest builds the key presses tests feed the game, so the shape of
// a Bubble Tea key message is written in one place (#1199).
package keytest

import tea "github.com/charmbracelet/bubbletea"

// Runes is typed text: a letter, a symbol, or a paste.
func Runes(rs []rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: rs} }

// Code is a named key: enter, esc, an arrow, a function key, a ctrl chord.
func Code(t tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: t} }

// Space is the space bar as the terminal delivers it.
func Space() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}} }

// Alt holds alt with k.
func Alt(k tea.KeyMsg) tea.KeyMsg { k.Alt = true; return k }
