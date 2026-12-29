package tui

import (
	"bytes"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
)

// parsedMsgs runs raw terminal bytes through Bubble Tea's own input parser
// and returns what it hands the program: the exact messages App.Update sees
// from a real terminal.
func parsedMsgs(t *testing.T, raw string) []tea.Msg {
	t.Helper()
	var got []tea.Msg
	var m capture
	m.out = &got
	p := tea.NewProgram(m, tea.WithInput(bytes.NewBufferString(raw)), tea.WithOutput(&bytes.Buffer{}))
	if _, err := p.Run(); err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return got
}

// parsedEach parses several raw sequences in ONE program (the tick-wait is
// 200 ms per program) and returns the single message each produced, in
// order. It fails if the parser gave any raw a different count.
func parsedEach(t *testing.T, raws ...string) []tea.Msg {
	t.Helper()
	msgs := parsedMsgs(t, strings.Join(raws, ""))
	if len(msgs) != len(raws) {
		t.Fatalf("parser gave %d messages for %d sequences %q, want one each", len(msgs), len(raws), raws)
	}
	return msgs
}

type capture struct{ out *[]tea.Msg }

func (c capture) Init() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return captureDone{} })
}
func (c capture) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case captureDone:
		return c, tea.Quit
	case tea.KeyMsg: // press or release; v2 also sends size, profile and env messages
		*c.out = append(*c.out, msg)
	}
	return c, nil
}
func (c capture) View() tea.View { return tea.View{} }

type captureDone struct{}

// TestShiftedKeysWorkInEveryTerminalKeyMode: a terminal in xterm
// modifyOtherKeys mode (Ghostty after another program switched it on)
// sends shift+\ as ESC[27;2;124~, and a kitty-protocol terminal as
// ESC[124;2u; | (reset trims) and Z/X (throttle 10%) once did
// nothing at all in those (Jason's playtest 2026-10-04). Fed as real bytes,
// through App.Update, each must act as the key the player pressed.
func TestShiftedKeysWorkInEveryTerminalKeyMode(t *testing.T) {
	resets := []string{"\x1b[27;2;124~", "\x1b[124;2u"}
	for i, msg := range parsedEach(t, resets...) {
		raw := resets[i]
		a, c := padApp(t)
		a.Update(keyType(tea.KeyRight))
		a.Update(keyType(tea.KeyUp))
		if c.PitchTrim == 0 || c.HeadingTrim == 0 {
			t.Fatalf("setup: arrows did not trim")
		}
		a.Update(msg)
		if c.PitchTrim != 0 || c.HeadingTrim != 0 {
			t.Errorf("%q (shift+\\): trims not reset: PitchTrim=%v HeadingTrim=%v", raw, c.PitchTrim, c.HeadingTrim)
		}
	}
	throttleCases := []struct {
		raw  string
		want float64
	}{
		{"\x1b[27;2;90~", 0.6},  // shift+z (modifyOtherKeys): Z, +10%
		{"\x1b[122;2u", 0.6},    // shift+z (kitty): Z
		{"\x1b[27;2;88~", 0.4},  // shift+x: X, -10%
		{"\x1b[27;4;90~", 0.51}, // shift+alt+z: alt+Z, the fine +1% (modifier 4 = 1 + shift 1 + alt 2)
	}
	throttleRaws := make([]string, len(throttleCases))
	for i, tc := range throttleCases {
		throttleRaws[i] = tc.raw
	}
	for i, msg := range parsedEach(t, throttleRaws...) {
		tc := throttleCases[i]
		a, _ := padApp(t)
		a.world.SetThrottle(0.5)
		a.Update(msg)
		if got := a.world.ActiveCraft().Throttle; got < tc.want-1e-9 || got > tc.want+1e-9 {
			t.Errorf("%q: throttle %.2f, want %.2f", tc.raw, got, tc.want)
		}
	}
}

// TestDecodeModifiedKeyTable pins what canonKey reads from the bytes a
// player's terminal sends: each row is the name the keymap must see, in the
// plain, modifyOtherKeys and kitty encodings.
func TestDecodeModifiedKeyTable(t *testing.T) {
	rows := []struct{ raw, want string }{
		// modifyOtherKeys
		{"\x1b[27;2;124~", "|"},
		{"\x1b[27;2;63~", "?"},
		{"\x1b[27;2;60~", "<"},
		{"\x1b[27;2;90~", "Z"},
		// a German shift+7, shift+comma; an AZERTY digit: shifted already, never again
		{"\x1b[27;2;47~", "/"},
		{"\x1b[27;2;59~", ";"},
		{"\x1b[27;2;49~", "1"},
		{"\x1b[27;4;90~", "alt+Z"},
		{"\x1b[27;3;122~", "alt+z"},
		{"\x1b[27;5;99~", "ctrl+c"},
		{"\x1b[27;2;13~", "enter"},
		{"\x1b[27;2;32~", "space"},
		// kitty
		{"\x1b[124;2u", "|"},
		{"\x1b[122;2u", "Z"},
		{"\x1b[122;66u", "Z"}, // caps lock on as well
		{"\x1b[122;3u", "alt+z"},
		{"\x1b[122;4u", "alt+Z"},
		{"\x1b[99;5u", "ctrl+c"},
		{"\x1b[9;2u", "shift+tab"},
		{"\x1b[13u", "enter"},
		{"\x1b[13;2u", "enter"},
		{"\x1b[57414u", "enter"}, // keypad
		{"\x1b[27u", "esc"},
		{"\x1b[32u", "space"},
		{"\x1b[32;2u", "space"},
		{"\x1b[127;2u", "backspace"},
		// plain terminals
		{" ", "space"},
		{"|", "|"},
		{"Z", "Z"},
		{"\x1bz", "alt+z"},
		{"\x1bZ", "alt+Z"},
		{"\x1bb", "alt+b"},
		{"\r", "enter"},
		{"\t", "tab"},
		{"\x1b[Z", "shift+tab"},
		{"\x7f", "backspace"},
		{"\x03", "ctrl+c"},
		{"\x1b[A", "up"},
		{"\x1b[1;2A", "shift+up"},
		{"\x1b[1;3D", "alt+left"},
		{"\x1bOP", "f1"},
		{"\x1b[20~", "f9"},
	}
	// Not here: a kitty symbol with shift held (ESC[92;2u for |). In the one
	// kitty mode the game turns on, a key that types text arrives as that text.
	// One real parse of every row plus a key release.
	raws := make([]string, 0, len(rows)+1)
	for _, r := range rows {
		raws = append(raws, r.raw)
	}
	raws = append(raws, "\x1b[124;2:3u")
	msgs := parsedEach(t, raws...)
	for i, r := range rows {
		k, ok := msgs[i].(tea.KeyPressMsg)
		if got := canonKey(k).String(); !ok || got != r.want {
			t.Errorf("%q: read %q (press=%v), want %q", r.raw, got, ok, r.want)
		}
		// Pickers compare the code, not the name.
		if r.want == "enter" && canonKey(k).Code != tea.KeyEnter {
			t.Errorf("%q: enter by name but not by code", r.raw)
		}
	}
	// A kitty key release must not act as a second press.
	if _, ok := msgs[len(rows)].(tea.KeyPressMsg); ok {
		t.Error("a key release decoded as a key press")
	}
}

// TestQWERTZKeysFromRealBytes: the layout rewrite runs after canonKey, on
// plain, alt and kitty forms alike.
func TestQWERTZKeysFromRealBytes(t *testing.T) {
	rows := []struct{ raw, want string }{
		{"y", "z"}, {"z", "y"}, {"Y", "Z"}, {"\x1by", "alt+z"}, {"\x1bY", "alt+Z"},
		{"\x1b[121;2u", "Z"}, {"\x1b[121;4u", "alt+Z"}, {"\x03", "ctrl+c"},
	}
	raws := make([]string, len(rows))
	for i, r := range rows {
		raws[i] = r.raw
	}
	for i, msg := range parsedEach(t, raws...) {
		k, ok := msg.(tea.KeyPressMsg)
		if got := normalizeKey(keylayout.QWERTZ, canonKey(k)).String(); !ok || got != rows[i].want {
			t.Errorf("%q: read %q, want %q", rows[i].raw, got, rows[i].want)
		}
	}
}
