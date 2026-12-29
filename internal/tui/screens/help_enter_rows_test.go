package screens

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// GK Q6 (#589): F1 says what Enter does on every screen that uses it, and
// no key label overflows F1's 20-cell key column.

func TestHelpKeyLabelsFitTheKeyColumn(t *testing.T) {
	// Every label fits the 20-cell key column.
	for _, s := range helpSections {
		for _, r := range s.rows() {
			if w := lipgloss.Width(r[0]); w > helpKeyColumn-helpIndent-1 {
				t.Errorf("%s: key label %q is %d cells, the key column is 20", s.header, r[0], w)
			}
		}
	}
	// The rows this slice owns carry no em dash.
	owned := map[string]bool{
		"NEW VESSEL (opens with n)": true, "VEHICLE ASSEMBLY (VAB)": true,
		"SAVES (menu → Save your game / Load a game)": true,
	}
	touched := map[string]bool{"H": true, "enter (any screen)": true, "F1 / ?": true, "F1 (in a box)": true,
		"↑ / ↓ (Settings)": true, "in Keyboard layout": true, "enter (invite box)": true, "kick": true,
		"asks first": true, "d": true, "; (self-switch)": true, "; (to a target)": true, "h": true, "i / r / x": true, "F4": true, "F2": true}
	for _, s := range helpSections {
		for _, r := range s.rows() {
			if !owned[s.header] && !touched[r[0]] {
				continue
			}
			if strings.Contains(r[1], "—") {
				t.Errorf("%s / %q uses an em dash", s.header, r[0])
			}
		}
	}
}
