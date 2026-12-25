package screens

// KeySpace is the space bar's key name as Bubble Tea spells it (#1199).
const KeySpace = "space"

// typed is the character a key name stands for in a text field, ok=false for a
// named key. The space bar is the one character that is not its own name.
func typed(key string) (rune, bool) {
	if key == KeySpace {
		return ' ', true
	}
	r := []rune(key)
	if len(r) != 1 || r[0] < ' ' || r[0] == 0x7f {
		return 0, false
	}
	return r[0], true
}
