package tui

import (
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// canonKey is the one place a Bubble Tea key becomes a name the game binds
// (#1199): after it, String() reads as the keymap is written. Bubble Tea
// already parses the modifyOtherKeys and kitty sequences; what is left:
//   - kitty reports shift+z as z with shift held: read it as Z. Letters only:
//     modifyOtherKeys sends a symbol already shifted, and a table to shift it
//     again would read a German shift+7 (/) as ?.
//   - the keypad's enter is enter.
//   - alt+shift+z arrives as z with alt and shift: the keymap says alt+Z.
//   - shift held on enter, esc, backspace or space changes nothing, as on a
//     terminal that cannot report it.
func canonKey(k tea.KeyPressMsg) tea.KeyPressMsg {
	if k.Code == tea.KeyKpEnter {
		k.Code = tea.KeyEnter
	}
	mod := k.Mod &^ (tea.ModCapsLock | tea.ModNumLock | tea.ModScrollLock)
	if !mod.Contains(tea.ModShift) {
		return k
	}
	switch k.Code {
	case tea.KeyEnter, tea.KeyEscape, tea.KeyBackspace, tea.KeySpace:
		k.Mod &^= tea.ModShift
		return k
	}
	switch mod {
	case tea.ModShift:
		if k.Text == "" || k.Text == string(k.Code) {
			if r := unicode.ToUpper(k.Code); r != k.Code {
				k.Text = string(r)
			}
		}
	case tea.ModShift | tea.ModAlt:
		// A printable key only: alt+shift+left stays as it is.
		if k.Code < unicode.MaxASCII && unicode.IsPrint(k.Code) {
			r := unicode.ToUpper(k.Code)
			if k.ShiftedCode != 0 {
				r = k.ShiftedCode
			}
			k.Code, k.Mod, k.Text = r, k.Mod&^tea.ModShift, ""
		}
	}
	return k
}
