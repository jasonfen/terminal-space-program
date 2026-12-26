package tui

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

func pressO(a *App) { a.Update(keytest.Runes([]rune{'o'})) }

// TestProximityKeyTogglesAndAnnounces drives the real keyboard dispatch:
// `o` enters the view and `o` again returns to the map, and BOTH halves
// say so. A view change the player asked for that produced no words at
// all is the failure mode this repo has already shipped once.
func TestProximityKeyTogglesAndAnnounces(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := a.world.SpawnSisterCraft(); err != nil {
		t.Fatalf("SpawnSisterCraft: %v", err)
	}
	a.world.ActiveCraftIdx = 0
	a.world.SetTargetCraft(1)
	a.world.ViewMode = sim.ViewTop

	pressO(a)
	if a.world.ViewMode != sim.ViewProximity {
		t.Fatalf("after [o]: ViewMode = %s, want proximity", a.world.ViewMode)
	}
	if !strings.Contains(a.statusMsg, "proximity view") {
		t.Errorf("entering said %q, want a proximity-view toast", a.statusMsg)
	}

	pressO(a)
	if a.world.ViewMode != sim.ViewTop {
		t.Errorf("after the second [o]: ViewMode = %s, want top (the view we jumped from)", a.world.ViewMode)
	}
	if !strings.Contains(a.statusMsg, "proximity view") {
		t.Errorf("leaving said %q, want a proximity-view toast", a.statusMsg)
	}
}

// TestProximityKeyRefusalIsVisible: pressed with a body target, the key
// must explain itself and leave the view alone. Silent no-ops read as
// broken keys.
func TestProximityKeyRefusalIsVisible(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.SetTargetBody(1)
	a.world.ViewMode = sim.ViewTilted

	pressO(a)
	if a.world.ViewMode != sim.ViewTilted {
		t.Errorf("a refused jump moved the camera: ViewMode = %s", a.world.ViewMode)
	}
	if a.statusMsg == "" {
		t.Fatal("refusal produced no toast")
	}
	if !strings.Contains(a.statusMsg, "VESSEL target") {
		t.Errorf("refusal toast %q doesn't name the missing thing", a.statusMsg)
	}
}

// TestProximityKeyIsOrbitScreenOnly: `o` is a map-screen binding; on
// another screen it must not reach through and change the ViewMode
// underneath (`o` is the porkchop screen's own options key).
func TestProximityKeyIsOrbitScreenOnly(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := a.world.SpawnSisterCraft(); err != nil {
		t.Fatalf("SpawnSisterCraft: %v", err)
	}
	a.world.ActiveCraftIdx = 0
	a.world.SetTargetCraft(1)
	a.world.ViewMode = sim.ViewTilted
	a.active = screenMissions

	pressO(a)
	if a.world.ViewMode != sim.ViewTilted {
		t.Errorf("[o] on the missions screen changed the ViewMode to %s", a.world.ViewMode)
	}
}

func proximityApp(t *testing.T) *App {
	t.Helper()
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := a.world.SpawnSisterCraft(); err != nil {
		t.Fatalf("SpawnSisterCraft: %v", err)
	}
	a.world.ActiveCraftIdx = 0
	a.world.SetTargetCraft(1)
	a.world.ViewMode = sim.ViewTop
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	pressO(a)
	if a.world.ViewMode != sim.ViewProximity {
		t.Fatalf("setup: not in the proximity view (%s)", a.world.ViewMode)
	}
	return a
}

// Review MEDIUM 3 (ADR 0052 decision 2 stands: plain arrows trim in every
// flight view, Proximity included). The view must make a trim press visible
// and name the keys: an arrow press changes the trim reading on the screen,
// and the footer row advertises [←→↑↓] trim. Goes through App.Update.
func TestProximityViewShowsTheTrimItsArrowsMove(t *testing.T) {
	a := proximityApp(t)
	before := ansi.Strip(a.View().Content)
	if !strings.Contains(before, "[←→↑↓] trim") {
		t.Errorf("proximity footer does not name the arrow trims:\n%s", before)
	}
	if !regexp.MustCompile(`trim:\s+0°`).MatchString(before) {
		t.Fatalf("proximity view shows no trim reading at rest:\n%s", before)
	}
	a.Update(keytest.Code(tea.KeyRight))
	if got := a.world.ActiveCraft().PitchTrim; got == 0 {
		t.Fatal("setup: the arrow did not trim at all")
	}
	after := ansi.Strip(a.View().Content)
	if !regexp.MustCompile(`trim:\s+5° down`).MatchString(after) {
		t.Errorf("a → press changed no visible trim reading in the proximity view:\n%s", after)
	}
	if before == after {
		t.Error("the proximity frame is identical before and after the arrow press")
	}
	// The heading half too.
	hdgBefore := regexp.MustCompile(`hdg:\s+\S+`).FindString(after)
	a.Update(keytest.Code(tea.KeyUp))
	hdgAfter := regexp.MustCompile(`hdg:\s+\S+`).FindString(ansi.Strip(a.View().Content))
	if hdgBefore == "" || hdgAfter == "" || hdgBefore == hdgAfter {
		t.Errorf("an ↑ press changed no visible heading reading: %q -> %q", hdgBefore, hdgAfter)
	}
}

// ADR 0063 section 2: entering while docked names the partner, not the
// stranded aim slot's blank.
func TestProximityKeyWhileDockedNamesPartner(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := a.world.SpawnCraft(sim.SpawnSpec{AltitudeM: 400e3}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	a.world.ActiveCraftIdx = 0
	a.world.SetTargetCraft(1)
	partner := a.world.Crafts[1].Name
	a.world.DockCrafts(0, 1)
	a.world.ViewMode = sim.ViewTop

	pressO(a)
	if a.world.ViewMode != sim.ViewProximity {
		t.Fatalf("docked [o]: ViewMode = %s, want proximity (toast %q)", a.world.ViewMode, a.statusMsg)
	}
	if want := "docked with " + partner; !strings.Contains(a.statusMsg, want) {
		t.Errorf("entry toast = %q, want it to contain %q", a.statusMsg, want)
	}
}

// F4 is the chase view (ADR 0080 decision 5): in and back out, saying so both
// times; there the camera keys move the chase camera and nothing else, and the
// pan keys say they do nothing. Off the orbit screen F4 is not this key.
func TestChaseKeys(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.world.ActiveCraft() == nil {
		t.Fatal("setup: no vessel")
	}
	a.world.ViewMode = sim.ViewFollow
	press := func(k tea.KeyPressMsg) { a.Update(k) }
	f4 := keytest.Code(tea.KeyF4)
	a.active = screenMissions
	press(f4)
	if a.world.ViewMode != sim.ViewFollow {
		t.Fatalf("F4 on the missions screen changed the view to %s", a.world.ViewMode)
	}
	a.active = screenOrbit
	press(f4)
	if a.world.ViewMode != sim.ViewChase || !strings.Contains(a.statusMsg, "[F4] goes back") {
		t.Fatalf("after F4: %s, said %q", a.world.ViewMode, a.statusMsg)
	}
	for _, k := range []rune{'}', '>'} {
		press(keytest.Runes([]rune{k}))
	}
	if a.world.ChaseYaw != 5 || a.world.ChaseLiftDeg() != sim.ChaseLiftDefaultDeg+5 {
		t.Errorf("} and >: swung %v, lift %v", a.world.ChaseYaw, a.world.ChaseLiftDeg())
	}
	if a.world.FollowYaw != 0 || a.world.FollowLift != 0 || a.world.ViewTilt != sim.DefaultViewTilt() {
		t.Error("the chase camera keys moved a map view's camera")
	}
	press(keytest.Code(tea.KeyLeft, tea.ModShift))
	if !strings.Contains(a.statusMsg, "not in the chase view") {
		t.Errorf("a pan key said %q", a.statusMsg)
	}
	press(f4)
	if a.world.ViewMode != sim.ViewFollow || !strings.Contains(a.statusMsg, "back on the Follow view") {
		t.Errorf("after the second F4: %s, said %q", a.world.ViewMode, a.statusMsg)
	}
}
