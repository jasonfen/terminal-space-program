package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestShiftArrowsArePanAndPlainArrowsTrim pins the keymap split: ADR 0042
// gave the arrows to Pan rather than NextBody/PrevBody, and ADR 0052 moved
// Pan to shift+arrows and gave the plain arrows to the trims (and, inside the
// Rendezvous Planner picker, to its own Picker* bindings). If a future edit
// puts an arrow back on NextBody/PrevBody, key.Matches would route it to
// body browse again.
func TestShiftArrowsArePanAndPlainArrowsTrim(t *testing.T) {
	keys := DefaultKeymap()

	for arrow, bound := range map[string][]string{
		"left":  keys.PanLeft.Keys(),
		"right": keys.PanRight.Keys(),
		"up":    keys.PanUp.Keys(),
		"down":  keys.PanDown.Keys(),
	} {
		if len(bound) != 1 || bound[0] != "shift+"+arrow {
			t.Errorf("Pan binding for %q = %v, want exactly [shift+%s]", arrow, bound, arrow)
		}
	}
	for arrow, bound := range map[string][]string{
		"left":  keys.PitchTrimWest.Keys(),
		"right": keys.PitchTrimEast.Keys(),
		"up":    keys.HeadingTrimNorth.Keys(),
		"down":  keys.HeadingTrimSouth.Keys(),
	} {
		if len(bound) != 1 || bound[0] != arrow {
			t.Errorf("trim binding for %q = %v, want exactly [%q]", arrow, bound, arrow)
		}
	}
	for arrow, bound := range map[string][]string{
		"left":  keys.PickerLeft.Keys(),
		"right": keys.PickerRight.Keys(),
		"up":    keys.PickerUp.Keys(),
		"down":  keys.PickerDown.Keys(),
	} {
		if len(bound) != 1 || bound[0] != arrow {
			t.Errorf("picker binding for %q = %v, want exactly [%q]", arrow, bound, arrow)
		}
	}

	// Body-browse gave up its arrow aliases (#347 §2) — h/l alone.
	for _, k := range keys.NextBody.Keys() {
		if k == "right" {
			t.Errorf("NextBody still carries the %q alias; body-browse should live on h/l alone", k)
		}
	}
	for _, k := range keys.PrevBody.Keys() {
		if k == "left" {
			t.Errorf("PrevBody still carries the %q alias; body-browse should live on h/l alone", k)
		}
	}
	if got := keys.NextBody.Keys(); len(got) != 1 || got[0] != "l" {
		t.Errorf("NextBody.Keys() = %v, want exactly [\"l\"]", got)
	}
	if got := keys.PrevBody.Keys(); len(got) != 1 || got[0] != "h" {
		t.Errorf("PrevBody.Keys() = %v, want exactly [\"h\"]", got)
	}
}

// TestArrowKeysNoLongerBrowseBodies exercises the same rule through the
// actual dispatch path in app.go: pressing the plain arrow keys must not
// move the body-browse cursor (a.selectedBody) anymore — that's Pan's job
// now, which lives on the OrbitView and has no visible effect on
// selectedBody.
func TestArrowKeysNoLongerBrowseBodies(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if n := len(a.world.System().Bodies); n < 2 {
		t.Skip("need at least 2 bodies in the loaded system to discriminate")
	}
	start := a.selectedBody

	for _, kt := range []tea.KeyType{tea.KeyRight, tea.KeyLeft, tea.KeyUp, tea.KeyDown} {
		a.Update(tea.KeyMsg{Type: kt})
		if a.selectedBody != start {
			t.Errorf("key %v moved selectedBody: %d -> %d (arrows should no longer alias body-browse)", kt, start, a.selectedBody)
		}
	}
}

// TestBodyBrowseStillWorksOnHL is the flip side: h/l — already bound there
// pre-#347 — still drive the body-browse cursor after the arrow aliases are
// removed.
func TestBodyBrowseStillWorksOnHL(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	n := len(a.world.System().Bodies)
	if n < 2 {
		t.Skip("need at least 2 bodies in the loaded system to discriminate")
	}
	start := a.selectedBody

	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	if want := (start + 1) % n; a.selectedBody != want {
		t.Errorf("'l' did not advance selectedBody: got %d, want %d", a.selectedBody, want)
	}

	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	if a.selectedBody != start {
		t.Errorf("'h' did not step selectedBody back: got %d, want %d", a.selectedBody, start)
	}
}

// Body info and the mission ladder are not flight views (Jason, 2026-12-15):
// on body info ←/→ step the body, and on both a flight key does nothing; on the
// map the same keys still fly.
func TestInfoScreensTakeOnlyTheirOwnKeys(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	n := len(a.world.System().Bodies)
	a.active = screenBodyInfo
	start := a.selectedBody
	a.Update(tea.KeyMsg{Type: tea.KeyRight})
	if want := (start + 1) % n; a.selectedBody != want {
		t.Errorf("→ on body info: body %d, want %d", a.selectedBody, want)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if a.selectedBody != start {
		t.Errorf("← on body info: body %d, want %d", a.selectedBody, start)
	}
	flight := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'.'}}, // warp up
		{Type: tea.KeyRunes, Runes: []rune{'Z'}}, // throttle +10%
		{Type: tea.KeyRunes, Runes: []rune{'s'}}, // hold retrograde
		{Type: tea.KeyRunes, Runes: []rune{'K'}}, // plan a rendezvous (it used to reach the planner from both, #282)
	}
	for _, screen := range []screenID{screenBodyInfo, screenMissions} {
		a.active = screen
		c := a.world.ActiveCraft()
		warp, throttle, hold := a.world.Clock.WarpIdx, c.Throttle, c.AttitudeMode
		for _, k := range flight {
			a.Update(k)
		}
		if a.world.Clock.WarpIdx != warp || c.Throttle != throttle || c.AttitudeMode != hold {
			t.Errorf("screen %d: flight keys acted (warp %d->%d, throttle %v->%v, hold %v->%v)", screen, warp, a.world.Clock.WarpIdx, throttle, c.Throttle, hold, c.AttitudeMode)
		}
		if a.active != screen || a.statusMsg != "" {
			t.Errorf("screen %d: a flight key left the screen for %d or flashed %q", screen, a.active, a.statusMsg)
		}
	}
	a.active = screenOrbit
	a.Update(flight[0])
	if a.world.Clock.WarpIdx == 0 {
		t.Error(". on the map no longer warps: the test's flight key is wrong")
	}
}

// TestArrowKeysDispatchToOrbitViewPan is a smoke test for the app.go wiring:
// the shift+arrow keys (and, harmlessly, the plain ones) must reach OrbitView.Pan* rather than being dropped
// or misrouted. We can't reach into OrbitView's unexported panOffset from
// this package, so this asserts the observable contract instead — pressing
// an arrow must not panic, must not change Focus/Target, and must leave
// a.active on the orbit screen (Pan is silent view state, not a screen
// transition or a sim mutation).
func TestArrowKeysDispatchToOrbitViewPan(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	wantActive := a.active
	wantFocus := a.world.Focus
	wantTarget := a.world.Target

	for _, kt := range []tea.KeyType{tea.KeyRight, tea.KeyLeft, tea.KeyUp, tea.KeyDown} {
		if _, _, panicked := safeUpdate(a, tea.KeyMsg{Type: kt}); panicked {
			t.Fatalf("arrow key %v panicked through Update", kt)
		}
	}
	if a.active != wantActive {
		t.Errorf("arrow keys changed the active screen: %v -> %v", wantActive, a.active)
	}
	if a.world.Focus != wantFocus {
		t.Errorf("arrow keys mutated Focus: %+v -> %+v (Pan is view-only)", wantFocus, a.world.Focus)
	}
	if a.world.Target != wantTarget {
		t.Errorf("arrow keys mutated Target: %+v -> %+v (Pan is view-only)", wantTarget, a.world.Target)
	}
}

// safeUpdate runs a.Update and reports whether it panicked, without letting
// the panic escape (recover), so the caller can assert "no panic" as a
// normal test failure rather than a crashed test binary.
func safeUpdate(a *App, msg tea.Msg) (m tea.Model, cmd tea.Cmd, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
		}
	}()
	m, cmd = a.Update(msg)
	return m, cmd, false
}
