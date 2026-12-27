package screens

import (
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
	"github.com/jasonfen/terminal-space-program/internal/settings"
)

// settingsView renders section n of a fresh screen (tab n times).
func settingsView(prefs settings.Settings, section, width, height int) string {
	s := NewSettingsScreen(chipTestTheme())
	for range section {
		s.HandleKey("tab")
	}
	return stripANSI(s.Render(prefs, keylayout.QWERTY, width, height))
}

// TestSettingsSectionsHoldEveryValue (ADR 0082): every setting is in exactly
// the section the grill put it in, shows its value, answers its own action,
// and fits the Design Size without scrolling.
func TestSettingsSectionsHoldEveryValue(t *testing.T) {
	chips := []string{}
	chipActions := []SettingsAction{}
	for _, c := range settings.AllChips {
		chips = append(chips, "[x] "+c.Label())
		chipActions = append(chipActions, SettingsActionToggle)
	}
	cases := []struct {
		name    string
		rows    []string
		actions []SettingsAction
	}{
		{"Display", []string{"▸ Look (F8)           ‹ dots ›", "Ground (F6)           clouds and relief", "Empty readings        Tidy                  Full: every row. Tidy: no empty TARGET. Compact: no trailing dash rows."},
			[]SettingsAction{SettingsActionCycleLook, SettingsActionCycleGround, SettingsActionCycleEmptyReadings}},
		{"Chips", append([]string{"Default visibility of each orbit-screen chip."}, chips...), chipActions},
		{"Gameplay", []string{"Flight School is on by default. Challenge ladder is opt-in.", "▸ [x] Tutorial", "[ ] Challenge ladder"},
			[]SettingsAction{SettingsActionToggleTutorial, SettingsActionToggleChallenges}},
		{"Saves", []string{"Autosave ring and Flight Recording.", "▸ Autosave interval   ‹ 5 min ›", "Recording window      7 sim-days"},
			[]SettingsAction{SettingsActionCycleAutosave, SettingsActionCycleRecordingWindow}},
		{"Keyboard", []string{"▸ Keyboard layout     ‹ QWERTY ›", "QWERTZ swaps Y and Z. Letter keys stay under the same finger and F1 relabels itself.", "Punctuation keys are matched by the character they type."},
			[]SettingsAction{SettingsActionCycleLayout}},
	}
	for i, c := range cases {
		out := settingsView(settings.Default(), i, DesignWidth, DesignHeight)
		for _, want := range c.rows {
			if !strings.Contains(out, want) {
				t.Errorf("%s: missing %q:\n%s", c.name, want, out)
			}
		}
		if strings.Contains(out, "more") {
			t.Errorf("%s scrolls at the Design Size:\n%s", c.name, out)
		}
		s := NewSettingsScreen(Theme{})
		for range i {
			s.HandleKey("tab")
		}
		for row, want := range c.actions {
			a, chip, back := s.HandleKey(KeySpace)
			if a != want || back {
				t.Errorf("%s row %d: space = %v back=%v, want %v", c.name, row, a, back, want)
			}
			if want == SettingsActionToggle && chip != settings.AllChips[row] {
				t.Errorf("%s row %d: chip %q", c.name, row, chip)
			}
			s.HandleKey("down")
		}
		if a, _, _ := s.HandleKey("enter"); a != c.actions[0] {
			t.Errorf("%s: down past the end did not wrap", c.name)
		}
	}
	p := settings.Default()
	p.SetChip(settings.ChipTarget, false)
	if out := settingsView(p, 1, DesignWidth, DesignHeight); strings.Count(out, "[ ]") != 1 {
		t.Errorf("a disabled chip does not read unticked:\n%s", out)
	}
	// Coverage has three steps (ADR 0078 decision 5): now and over a lap both read ticked.
	p = settings.Default()
	for _, want := range []string{"[x] Coverage now", "[x] Coverage over a lap", "[ ] Coverage now"} {
		if out := settingsView(p, 1, DesignWidth, DesignHeight); !strings.Contains(out, want) {
			t.Errorf("coverage step: want %q", want)
		}
		p.CycleCoverage()
	}
}

// TestSettingsKeys: the section keys, ← as the step back, each section keeping
// its cursor, and Reset.
func TestSettingsKeys(t *testing.T) {
	s := NewSettingsScreen(Theme{})
	s.HandleKey("j")
	if a, _, back := s.HandleKey("left"); a != SettingsActionCycleGround || !back {
		t.Errorf("left = %v back=%v, want Ground back", a, back)
	}
	if a, _, back := s.HandleKey("right"); a != SettingsActionCycleGround || back {
		t.Errorf("right = %v back=%v, want Ground forward", a, back)
	}
	s.HandleKey("shift+tab") // wraps back to Keyboard
	if a, _, _ := s.HandleKey(KeySpace); a != SettingsActionCycleLayout {
		t.Errorf("shift+tab from Display = %v, want Keyboard", a)
	}
	s.HandleKey("tab") // and forward to Display, cursor kept
	if a, _, _ := s.HandleKey(KeySpace); a != SettingsActionCycleGround {
		t.Errorf("Display lost its cursor: %v", a)
	}
	s.HandleKey("k")
	if a, _, _ := s.HandleKey(KeySpace); a != SettingsActionCycleLook {
		t.Errorf("k did not move up: %v", a)
	}
	s.Wheel(10) // stops at the end
	if a, _, _ := s.HandleKey(KeySpace); a != SettingsActionCycleEmptyReadings {
		t.Errorf("wheel to the end = %v", a)
	}
	s.Reset()
	if a, _, _ := s.HandleKey(KeySpace); a != SettingsActionCycleLook {
		t.Errorf("Reset: %v, want the first Display row", a)
	}
	if a, _, _ := s.HandleKey("esc"); a != SettingsActionCancel {
		t.Errorf("esc = %v, want Cancel", a)
	}
	if a, _, _ := s.HandleKey("z"); a != SettingsActionNone {
		t.Errorf("unknown key = %v, want None", a)
	}
}

// TestSettingsSectionBar: ↑ from the first row reaches the section names, where
// ←/→ change section and never a value, and ↓ goes back to the rows.
func TestSettingsSectionBar(t *testing.T) {
	s := NewSettingsScreen(chipTestTheme())
	view := func() string {
		return stripANSI(s.Render(settings.Default(), keylayout.QWERTY, DesignWidth, DesignHeight))
	}
	column := func(out string) int {
		for _, ln := range strings.Split(out, "\n") {
			if i := strings.Index(ln, "Gameplay"); i >= 0 {
				return len([]rune(ln[:i]))
			}
		}
		return -1
	}
	before := column(view())
	s.HandleKey("up")
	if out := view(); !strings.Contains(out, "‹ Display ›") || strings.Contains(out, "▸") || column(out) != before {
		t.Errorf("up from the first row is not on the section names, or they shifted:\n%s", out)
	}
	for _, step := range []struct{ key, want string }{
		{"right", "‹ Chips ›"}, {"left", "‹ Display ›"}, {"left", "‹ Keyboard ›"}, {"right", "‹ Display ›"}, {"tab", "‹ Chips ›"},
	} {
		if a, _, _ := s.HandleKey(step.key); a != SettingsActionNone {
			t.Errorf("%s on the section names changed a setting: %v", step.key, a)
		}
		if out := view(); !strings.Contains(out, step.want) {
			t.Errorf("%s: want %s:\n%s", step.key, step.want, out)
		}
	}
	for _, key := range []string{"down", "enter", KeySpace} {
		if a, _, _ := s.HandleKey(key); a != SettingsActionNone {
			t.Errorf("%s on the section names = %v, want none", key, a)
		}
		if a, chip, _ := s.HandleKey(KeySpace); a != SettingsActionToggle || chip != settings.AllChips[0] {
			t.Errorf("%s did not go to the first row: %v %q", key, a, chip)
		}
		s.HandleKey("up")
	}
	s.Wheel(1)
	if out := view(); !strings.Contains(out, "▸") {
		t.Errorf("the wheel did not go down to the rows:\n%s", out)
	}
	s.HandleKey("up")
	s.Reset()
	if out := view(); !strings.Contains(out, "▸ Look") {
		t.Errorf("Reset stayed on the section names:\n%s", out)
	}
}

// TestSettingsChipsScrollBelowTheDesignSize (#373, review #555 L3): short of
// room the chip list windows around the cursor with "more" markers.
func TestSettingsChipsScrollBelowTheDesignSize(t *testing.T) {
	s := NewSettingsScreen(Theme{})
	s.HandleKey("tab")
	last := settings.AllChips[len(settings.AllChips)-1]
	s.HandleKey("up") // the section names
	s.HandleKey("up") // round to the last row
	out := s.Render(settings.Default(), keylayout.QWERTY, 104, 24)
	if n := len(strings.Split(out, "\n")); n != 24 {
		t.Errorf("rendered %d rows, want 24", n)
	}
	for _, want := range []string{"▸ [x] " + last.Label(), "▲", "more", "[tab] next section"} {
		if !strings.Contains(out, want) {
			t.Errorf("104x24 Chips is missing %q:\n%s", want, out)
		}
	}
}
