package tui

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// canonKey is the one place a Bubble Tea key becomes a name the game binds
// (#1199): after it, String() reads as the keymap is written. Bubble Tea
// already parses the modifyOtherKeys and kitty sequences; what is left:
//   - kitty reports shift+\ as \ with shift held: apply the US shift.
//   - alt+shift+z arrives as z with alt and shift: the keymap says alt+Z.
//   - shift held on enter, esc, backspace or space changes nothing, as on a
//     terminal that cannot report it.
func canonKey(k tea.KeyPressMsg) tea.KeyPressMsg {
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
			if r := shifted(k.Code); r != k.Code {
				k.Text = string(r)
			}
		}
	case tea.ModShift | tea.ModAlt:
		// A printable key only: alt+shift+left stays as it is.
		if k.Code < unicode.MaxASCII && unicode.IsPrint(k.Code) {
			r := shifted(k.Code)
			if k.ShiftedCode != 0 {
				r = k.ShiftedCode
			}
			k.Code, k.Mod, k.Text = r, k.Mod&^tea.ModShift, ""
		}
	}
	return k
}

// shifted is the character shift gives a base key on a US layout.
func shifted(r rune) rune {
	if r >= 'a' && r <= 'z' {
		return unicode.ToUpper(r)
	}
	const base, up = "`1234567890-=[]\\;',./", "~!@#$%^&*()_+{}|:\"<>?"
	if i := strings.IndexRune(base, r); i >= 0 {
		return []rune(up)[i]
	}
	return r
}
