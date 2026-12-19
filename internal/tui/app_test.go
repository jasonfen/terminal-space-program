package tui

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/screens"
)

// Clicking the navball panel's [MODE] button cycles NavMode and
// surfaces the same status toast the CycleNavMode key does.
func TestDispatchNavballControlMode(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.NavMode = sim.NavOrbit
	a.dispatchNavballControl(screens.NavballControlMode)
	if a.world.NavMode == sim.NavOrbit {
		t.Errorf("NavMode did not cycle off NavOrbit")
	}
	if a.statusMsg == "" {
		t.Errorf("expected a nav-mode status toast")
	}
}

// Clicking an axis button holds that SAS intent — same path as the
// keyboard, with NavMode rebinding applied via ResolveAttitudeIntent.
func TestDispatchNavballControlAxis(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.NavMode = sim.NavOrbit
	c := a.world.ActiveCraft()
	if c == nil {
		t.Fatal("expected an active craft on the spawn-state world")
	}
	// Force the main-engine path so the click sets the held attitude
	// rather than firing a one-off RCS pulse.
	c.EngineMode = spacecraft.EngineMain

	a.dispatchNavballControl(screens.NavballControlRadialOut)
	want := a.world.ResolveAttitudeIntent(sim.IntentRadialOut)
	if c.AttitudeMode != want {
		t.Errorf("AttitudeMode = %v, want %v (resolved radial-out)", c.AttitudeMode, want)
	}
}

// Clicking the RCS toggle flips EngineMode both ways and toasts.
func TestDispatchNavballControlRCS(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := a.world.ActiveCraft()
	if c == nil {
		t.Fatal("expected an active craft")
	}
	c.EngineMode = spacecraft.EngineMain

	a.dispatchNavballControl(screens.NavballControlRCS)
	if c.EngineMode != spacecraft.EngineRCS {
		t.Errorf("EngineMode = %v, want EngineRCS after first toggle", c.EngineMode)
	}
	if a.statusMsg == "" {
		t.Errorf("expected an RCS status toast")
	}
	a.dispatchNavballControl(screens.NavballControlRCS)
	if c.EngineMode != spacecraft.EngineMain {
		t.Errorf("EngineMode = %v, want EngineMain after second toggle", c.EngineMode)
	}
}

// Clicking the [SAS] tag flips World.InstantSAS both ways and toasts
// the new model name — the locked-decision non-silent surfacing.
func TestDispatchNavballControlSAS(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.world.InstantSAS {
		t.Fatalf("InstantSAS should default false (slew is the v0.10 default)")
	}
	a.dispatchNavballControl(screens.NavballControlSAS)
	if !a.world.InstantSAS {
		t.Errorf("InstantSAS = false, want true after first toggle")
	}
	if a.statusMsg == "" {
		t.Errorf("expected a SAS-model status toast")
	}
	a.dispatchNavballControl(screens.NavballControlSAS)
	if a.world.InstantSAS {
		t.Errorf("InstantSAS = true, want false after second toggle")
	}
}

// Pressing a number-row key (1-9) on the orbit screen jumps to that
// craft slot; an empty slot is a no-op. Guards the digit-parse +
// binding wiring behind World.SwitchToCraftIdx.
func TestCraftSlotKeyJumps(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Stand up a 3-craft slate (New() starts with one).
	for i := 0; i < 2; i++ {
		if _, err := a.world.SpawnSisterCraft(); err != nil {
			t.Fatalf("SpawnSisterCraft: %v", err)
		}
	}
	if len(a.world.Crafts) != 3 {
		t.Fatalf("expected 3 craft, got %d", len(a.world.Crafts))
	}

	// '3' → craft index 2.
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
	if a.world.ActiveCraftIdx != 2 {
		t.Errorf("after '3' = %d, want 2", a.world.ActiveCraftIdx)
	}
	// '9' → empty slot, no-op (stays on 2).
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'9'}})
	if a.world.ActiveCraftIdx != 2 {
		t.Errorf("after empty-slot '9' = %d, want 2 (no-op)", a.world.ActiveCraftIdx)
	}
	// '1' → back to craft index 0.
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	if a.world.ActiveCraftIdx != 0 {
		t.Errorf("after '1' = %d, want 0", a.world.ActiveCraftIdx)
	}
}

// Menu → Settings → toggle a chip → back round-trips through Update and
// persists the toggle to settings.json immediately (the slice-3
// persist-on-toggle decision). Drives the real keyboard dispatch so the
// menu-entry, screen-dispatch, write-through, and persist wiring are all
// exercised end to end.
func TestSettingsScreenRoundTripPersists(t *testing.T) {
	// Redirect settings.json into a temp dir so the test can't read or
	// clobber the developer's real config.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// Open the menu, then press `t` to reach the Settings screen.
	a.menu.Reset()
	a.active = screenMenu
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if a.active != screenSettings {
		t.Fatalf("after menu `t`, active = %v, want screenSettings", a.active)
	}

	// The cursor opens on the first chip; it's enabled by default.
	first := settings.AllChips[0]
	if !a.orbitView.Settings().ChipEnabled(first) {
		t.Fatalf("%q should default enabled", first)
	}

	// Space toggles the highlighted chip off — in memory and on disk.
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	if a.orbitView.Settings().ChipEnabled(first) {
		t.Errorf("%q still enabled after toggle (in-memory)", first)
	}
	if reloaded, _ := settings.Load(); reloaded.ChipEnabled(first) {
		t.Errorf("%q still enabled after toggle (persisted)", first)
	}

	// Esc goes back to the menu that opened Settings (B11 / G9 Q3), a
	// second esc to the map, without losing the edit.
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.active != screenMenu {
		t.Errorf("after esc, active = %v, want the pause menu", a.active)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.active != screenOrbit {
		t.Errorf("after second esc, active = %v, want screenOrbit", a.active)
	}
	if a.orbitView.Settings().ChipEnabled(first) {
		t.Errorf("%q re-enabled after leaving the screen", first)
	}
}

// TestVABOpensFromMenuAndCloses — the pause menu `b` key opens the Vehicle
// Assembly screen (v0.24 / ADR 0029), its keys are consumed by the screen,
// and Esc returns to the menu, a second Esc to orbit (#501).
func TestVABOpensFromMenuAndCloses(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.menu.Reset()
	a.active = screenMenu
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	if a.active != screenVAB {
		t.Fatalf("after menu `b`, active = %v, want screenVAB", a.active)
	}
	// A build key is consumed by the screen (does not fall through / crash).
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}}) // new stage
	if a.active != screenVAB {
		t.Errorf("VAB build key leaked screen change: active = %v", a.active)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.active != screenMenu {
		t.Fatalf("after esc, active = %v, want screenMenu", a.active)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.active != screenOrbit {
		t.Errorf("after second esc, active = %v, want screenOrbit", a.active)
	}
}

// TestVABEscReturnsToMenu (#501): esc from the VAB lands on the pause menu it
// was opened from, not past it on the orbit view.
func TestVABEscReturnsToMenu(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.menu.Reset()
	a.active = screenMenu
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.active != screenMenu {
		t.Errorf("esc from VAB: active = %v, want screenMenu", a.active)
	}
}

// TestMenuHelpRowOpensHelpOverlay (#425): the pause menu's new
// "[Help (F1)]" row opens the same F1 overlay, resetting scroll to the
// top like F1/? do.
func TestMenuHelpRowOpensHelpOverlay(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.menu.Reset()
	a.active = screenMenu
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'h'}})
	if a.active != screenHelp {
		t.Fatalf("after menu `h`, active = %v, want screenHelp", a.active)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.active != screenMenu { // B11 / G9 Q3: back to the opener
		t.Errorf("after esc from help (opened via menu), active = %v, want the pause menu", a.active)
	}
}

// Clicking the target ± buttons holds BurnTarget / BurnAntiTarget.
func TestDispatchNavballControlTarget(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := a.world.ActiveCraft()
	if c == nil {
		t.Fatal("expected an active craft")
	}
	c.EngineMode = spacecraft.EngineMain

	a.dispatchNavballControl(screens.NavballControlTargetPlus)
	if c.AttitudeMode != spacecraft.BurnTarget {
		t.Errorf("AttitudeMode = %v, want BurnTarget", c.AttitudeMode)
	}
	a.dispatchNavballControl(screens.NavballControlTargetMinus)
	if c.AttitudeMode != spacecraft.BurnAntiTarget {
		t.Errorf("AttitudeMode = %v, want BurnAntiTarget", c.AttitudeMode)
	}
}

// TestAutoWarpKeyToggleAndManualCancel — `G` engages Auto-Warp at the
// next burn and toggles it off; a manual warp keypress (`.`) also cancels
// an engaged driver, leaving Selected Warp to apply from the player's
// own rate (ADR 0016).
func TestAutoWarpKeyToggleAndManualCancel(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.PlanNode(sim.ManeuverNode{
		TriggerTime: a.world.Clock.SimTime.Add(2 * time.Hour),
		DV:          10,
		Mode:        spacecraft.BurnPrograde,
	})

	// `G` engages.
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if !a.world.AutoWarpEngaged() {
		t.Fatal("G did not engage Auto-Warp")
	}
	// `G` again disengages.
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if a.world.AutoWarpEngaged() {
		t.Fatal("second G did not disengage Auto-Warp")
	}

	// Re-engage, then a manual `.` cancels it.
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if !a.world.AutoWarpEngaged() {
		t.Fatal("re-engage failed")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'.'}})
	if a.world.AutoWarpEngaged() {
		t.Error("manual warp `.` did not cancel Auto-Warp")
	}
}

// TestEditedNodeKeepsIDForAutoWarp — regression for ADR 0016: editing a
// planted node through the maneuver form (click → edit → Enter, a
// remove-then-replant) must carry the node's stable ID across the
// re-plant, so an engaged Auto-Warp target keeps resolving instead of
// silently disengaging. Pre-fix the re-plant minted a fresh ID.
func TestEditedNodeKeepsIDForAutoWarp(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.PlanNode(sim.ManeuverNode{
		TriggerTime: a.world.Clock.SimTime.Add(3 * time.Hour),
		DV:          50,
		Mode:        spacecraft.BurnPrograde,
	})
	origID := a.world.ActiveCraft().Nodes[0].ID
	if origID == 0 {
		t.Fatal("planted node has no ID")
	}
	if !a.world.EngageAutoWarp() {
		t.Fatal("engage failed")
	}

	// Simulate the form committing an edit of node 0 with a new trigger.
	a.Update(screens.BurnExecutedMsg{
		EditingIdx:  0,
		Mode:        spacecraft.BurnPrograde,
		DV:          80, // changed Δv
		TriggerTime: a.world.Clock.SimTime.Add(4 * time.Hour),
	})

	// The edited node must still carry origID, and Auto-Warp must still
	// be engaged and able to resolve it.
	found := false
	for _, n := range a.world.ActiveCraft().Nodes {
		if n.ID == origID {
			found = true
		}
	}
	if !found {
		t.Error("edited node lost its stable ID across the re-plant")
	}
	if !a.world.AutoWarpEngaged() {
		t.Error("Auto-Warp disengaged after a node edit")
	}
	a.world.Tick() // resolveAutoWarp must keep tracking the edited node
	if !a.world.AutoWarpEngaged() {
		t.Error("Auto-Warp disengaged on the tick after a node edit")
	}
}

// TestCancelWarpKeyDropsToOneX — `/` cancels Auto-Warp and resets
// Selected Warp to 1× from any warp state.
func TestCancelWarpKeyDropsToOneX(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Manual warp up, no auto-warp → `/` drops to 1×.
	a.world.Clock.WarpIdx = 4
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if a.world.Clock.WarpIdx != 0 {
		t.Errorf("`/` left WarpIdx at %d, want 0 (1×)", a.world.Clock.WarpIdx)
	}

	// Auto-warp engaged → `/` cancels it and drops to 1×.
	a.world.PlanNode(sim.ManeuverNode{
		TriggerTime: a.world.Clock.SimTime.Add(2 * time.Hour),
		DV:          10,
		Mode:        spacecraft.BurnPrograde,
	})
	a.world.Clock.WarpIdx = 5
	if !a.world.EngageAutoWarp() {
		t.Fatal("engage failed")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if a.world.AutoWarpEngaged() {
		t.Error("`/` did not cancel Auto-Warp")
	}
	if a.world.Clock.WarpIdx != 0 {
		t.Errorf("`/` left WarpIdx at %d after cancelling auto-warp, want 0", a.world.Clock.WarpIdx)
	}
}

// TestYawKeysNudgePhi (ADR 0021 G; keys moved to { } by ADR 0052): { and } nudge ViewTilt.Phi
// ±5° with 360° wrap while in ViewTilted, flashing the resulting yaw —
// and stay silent (no mutation, no toast) in any other ViewMode,
// matching the Theta tilt keys' (shift+↑/↓) gating.
func TestYawKeysNudgePhi(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	oldOpening(a)
	if a.world.ViewMode != sim.ViewTilted {
		t.Fatalf("expected the default ViewTilted, got %v", a.world.ViewMode)
	}

	// shift+→ yaws +5° and toasts the new value.
	pressRune(a, '}')
	if a.world.ViewTilt.Phi != 5 {
		t.Errorf("after }: Phi = %v, want 5", a.world.ViewTilt.Phi)
	}
	if a.statusMsg != "view: yaw 5°" {
		t.Errorf("statusMsg = %q, want %q", a.statusMsg, "view: yaw 5°")
	}

	// shift+← twice crosses zero and wraps to 355° — no clamp.
	pressRune(a, '{')
	pressRune(a, '{')
	if a.world.ViewTilt.Phi != 355 {
		t.Errorf("after { {: Phi = %v, want 355 (wrap below zero)", a.world.ViewTilt.Phi)
	}
	if a.statusMsg != "view: yaw 355°" {
		t.Errorf("statusMsg = %q, want %q", a.statusMsg, "view: yaw 355°")
	}

	// Outside ViewTilted the keys refuse out loud instead of silently
	// no-opping (item-3 UX batch, controls findings 6/10 — see
	// TestTiltAndYawRefuseOutsideTiltedView for the dedicated coverage;
	// this just pins that Phi itself still doesn't mutate).
	a.world.ViewMode = sim.ViewTop
	a.statusMsg = ""
	pressRune(a, '}')
	if a.world.ViewTilt.Phi != 355 {
		t.Errorf("} in ViewTop mutated Phi to %v, want 355 (no-op)", a.world.ViewTilt.Phi)
	}
	if a.statusMsg != "yaw: only in the follow or tilted view, [v] cycles" {
		t.Errorf("statusMsg = %q, want the refusal", a.statusMsg)
	}
}

// TestYawKeysTurnFollowView (ADR 0079): in the follow view { } turn it in 5
// degree steps on World.FollowYaw, wrapping, flashing the yaw like Tilted, and
// leave Tilted's own ViewTilt.Phi alone.
func TestYawKeysTurnFollowView(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.ViewMode = sim.ViewFollow
	pressRune(a, '}')
	if a.world.FollowYaw != 5 || a.world.ViewTilt.Phi != 0 {
		t.Errorf("after }: FollowYaw = %v, Phi = %v, want 5 and 0", a.world.FollowYaw, a.world.ViewTilt.Phi)
	}
	if a.statusMsg != "view: yaw 5°" {
		t.Errorf("statusMsg = %q, want %q", a.statusMsg, "view: yaw 5°")
	}
	pressRune(a, '{')
	pressRune(a, '{')
	if a.world.FollowYaw != 355 {
		t.Errorf("after { {: FollowYaw = %v, want 355 (wrap below zero)", a.world.FollowYaw)
	}
}

// TestQuestionMarkOpensHelpPitchTrimResetOnPipe locks the #425 keybinding
// move: `?` — the reflex key everyone tries first — now opens the same
// help overlay F1 does, and does NOT touch pitch trim. Pitch-trim reset
// moved to `|` ("vertical bar = straight up").
func TestQuestionMarkOpensHelpPitchTrimResetOnPipe(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// F1 still toggles the help overlay.
	a.Update(tea.KeyMsg{Type: tea.KeyF1})
	if a.active != screenHelp {
		t.Errorf("F1 did not open help (active=%v)", a.active)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyF1})
	if a.active == screenHelp {
		t.Error("second F1 did not close help")
	}

	// `?` opens help too, and must NOT touch pitch trim.
	c := a.world.ActiveCraft()
	if c == nil {
		t.Fatal("expected an active craft")
	}
	c.PitchTrim = 0.3
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if a.active != screenHelp {
		t.Error("`?` did not open help")
	}
	if c.PitchTrim != 0.3 {
		t.Errorf("`?` touched pitch trim (PitchTrim=%v), want untouched 0.3", c.PitchTrim)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if a.active == screenHelp {
		t.Error("second `?` did not close help")
	}

	// `|` resets pitch trim and does NOT open help.
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'|'}})
	if a.active == screenHelp {
		t.Error("`|` opened help; it should reset pitch trim instead")
	}
	if c.PitchTrim != 0 {
		t.Errorf("`|` did not reset pitch trim (PitchTrim=%v)", c.PitchTrim)
	}
}

// (TestHeadingTrimKeysNudgeTowardCorrectCompassDirection moved to
// app_same_keys_test.go as TestHeadingArrowsReadTheCorrectCompassDirection
// when ADR 0052 put the heading trim on up/down.)

// TestPitchTrimResetAlsoResetsHeadingTrim locks ADR 0049 decision 9's
// widening of the existing `|` binding: it must zero HeadingTrim
// alongside PitchTrim, not just the one it always reset.
func TestPitchTrimResetAlsoResetsHeadingTrim(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := a.world.ActiveCraft()
	if c == nil {
		t.Fatal("expected an active craft")
	}
	c.PitchTrim = 0.2
	c.HeadingTrim = 0.3
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'|'}})
	if c.PitchTrim != 0 {
		t.Errorf("`|` did not reset pitch trim (PitchTrim=%v)", c.PitchTrim)
	}
	if c.HeadingTrim != 0 {
		t.Errorf("`|` did not reset heading trim (HeadingTrim=%v)", c.HeadingTrim)
	}
}

// TestClickToEditGhostBoundNodePreservesBinding — #294 review round 3
// finding I. Click-to-edit on a reloaded ghost-targeted node used to
// silently strip its binding: LoadNode correctly captured the node's
// own target, but the app always followed it with bindManeuverTarget,
// which only knew TargetCraft — for a TargetGhost (or, as here, a
// LIVE target that no longer matches what the node was planted
// against) it clobbered the freshly-loaded binding down to none. This
// drives the exact production path (LoadNode, HandleKey's Enter →
// commitCmd → BurnExecutedMsg, App.Update's re-plant) and asserts the
// ghost ref survives both the FORM state and the REPLANTED node.
func TestClickToEditGhostBoundNodePreservesBinding(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := a.world.ActiveCraft()
	c.Nodes = append(c.Nodes, sim.ManeuverNode{
		Mode:             spacecraft.BurnTargetPrograde,
		DV:               42,
		TriggerTime:      a.world.Clock.SimTime.Add(time.Hour),
		PrimaryID:        c.Primary.ID,
		TargetGhostOwner: "SHA256:peer",
		TargetCraftID:    987654,
	})

	// The world's CURRENT live target is unrelated to the node being
	// edited — e.g. the give-up countdown already cleared it, or the
	// player simply hasn't retargeted since the node was planted.
	// bindManeuverTarget must never be consulted for an edit.
	a.world.ClearTarget()

	// Click-to-edit: LoadNode captures the node's OWN binding.
	a.maneuver.LoadNode(0, c.Nodes[0])

	cmd, ok := a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyEnter}, c.Nodes)
	if !ok || cmd == nil {
		t.Fatal("Enter did not commit")
	}
	raw := cmd()
	msg, ok := raw.(screens.BurnExecutedMsg)
	if !ok {
		t.Fatalf("commit produced %T, not BurnExecutedMsg", raw)
	}
	if msg.TargetCraftID != 987654 || msg.TargetGhostOwner != "SHA256:peer" {
		t.Fatalf("edit dropped the ghost binding from the form: TargetCraftID=%d TargetGhostOwner=%q",
			msg.TargetCraftID, msg.TargetGhostOwner)
	}

	// Apply the commit through the app, as the real Update loop would,
	// and confirm the REPLANTED node still carries the ghost ref — not
	// just the form's transient state.
	a.Update(msg)
	nodes := a.world.ActiveCraft().Nodes
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node after commit, got %d: %+v", len(nodes), nodes)
	}
	if nodes[0].TargetGhostOwner != "SHA256:peer" || nodes[0].TargetCraftID != 987654 {
		t.Errorf("replanted node lost its ghost binding: %+v", nodes[0])
	}
}

// TestClickToEditUntargetedNodeAfterGhostBoundLoadClearsBinding — #294
// second-round review finding 2. The Maneuver screen is one long-lived
// value reused across every plant/edit cycle (app.go): LoadNode used to
// set hasTargetCraft/targetCraftID/targetGhostOwner ONLY inside its
// `if id, ok := n.TargetCraftIDValue(); ok` branch, with no else. So
// loading a ghost-bound node, leaving it (Esc, in the real flow), then
// click-to-editing a later UNTARGETED node left the PRIOR node's
// binding stamped on the form: it still offered target-relative modes,
// and commitCmd would stamp the stale refs onto a node that was never
// targeted.
func TestClickToEditUntargetedNodeAfterGhostBoundLoadClearsBinding(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := a.world.ActiveCraft()
	c.Nodes = append(c.Nodes,
		sim.ManeuverNode{
			Mode:             spacecraft.BurnTargetPrograde,
			DV:               42,
			TriggerTime:      a.world.Clock.SimTime.Add(time.Hour),
			PrimaryID:        c.Primary.ID,
			TargetGhostOwner: "SHA256:peer",
			TargetCraftID:    987654,
		},
		sim.ManeuverNode{
			Mode:        spacecraft.BurnPrograde,
			DV:          10,
			TriggerTime: a.world.Clock.SimTime.Add(2 * time.Hour),
			PrimaryID:   c.Primary.ID,
			// no target binding
		},
	)

	// Open the ghost-bound node (as if clicked), leave it (Esc, in the
	// real flow), then click-to-edit the SECOND, untargeted node.
	a.maneuver.LoadNode(0, c.Nodes[0])
	a.maneuver.LoadNode(1, c.Nodes[1])

	// Cycle the mode field through every non-target-relative entry
	// (AllBurnModes lists the body-frame six first, the four target-
	// relative ones appended after). A clean binding must skip straight
	// past the target-relative block and wrap back to the start; a
	// binding leaked from node 0's earlier load lets it stop inside
	// that block instead (advanceMode's own skip-when-untargeted gate).
	nonTR := 0
	for _, md := range spacecraft.AllBurnModes {
		if !spacecraft.IsTargetRelativeMode(md) {
			nonTR++
		}
	}
	for i := 0; i < nonTR; i++ {
		if _, done := a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyRight}, c.Nodes); done {
			t.Fatalf("right press %d unexpectedly ended the form", i)
		}
	}

	cmd, ok := a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyEnter}, c.Nodes)
	if !ok || cmd == nil {
		t.Fatal("Enter did not commit")
	}
	raw := cmd()
	msg, ok := raw.(screens.BurnExecutedMsg)
	if !ok {
		t.Fatalf("commit produced %T, not BurnExecutedMsg", raw)
	}
	if spacecraft.IsTargetRelativeMode(msg.Mode) {
		t.Errorf("mode cycling stopped on a target-relative mode (%v) for a node with no bound target — hasTargetCraft leaked from the earlier ghost-bound LoadNode", msg.Mode)
	}
	if msg.TargetCraftID != 0 || msg.TargetGhostOwner != "" {
		t.Errorf("stale target binding leaked onto an untargeted node's commit: TargetCraftID=%d TargetGhostOwner=%q",
			msg.TargetCraftID, msg.TargetGhostOwner)
	}
}

// TestEditedAdvisoryNudgeKeepsIdentityAndAutoWarpHonorsIt — #294
// second-round review finding 6. A K-planted rendezvous nudge
// (PlanRendezvousNudge) stamps AdvisoryKey and a target binding even on
// a plain velocity-frame mode (BurnPrograde here) — the binding records
// what the nudge was computed against, not a direction dependency.
// Before this fix, LoadNode faithfully loaded both, but commitCmd's
// target-binding stamp was gated on IsTargetRelativeMode (which
// BurnPrograde never is) and BurnExecutedMsg had no AdvisoryKey field
// at all — so editing the nudge (here: changing its Δv, which shifts
// the derived Duration and so BurnStart) silently re-planted it with
// NEITHER. This drives the exact production path (LoadNode → Enter →
// commitCmd → BurnExecutedMsg → App.Update's re-plant) and asserts the
// edited node keeps its AdvisoryKey and target binding, and that
// Auto-Warp Engage (which resolves by stable node ID, unaffected by
// AdvisoryKey, but proves the re-plant produced a coherent, still-
// eligible node) still finds and targets it.
func TestEditedAdvisoryNudgeKeepsIdentityAndAutoWarpHonorsIt(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := a.world.ActiveCraft()
	origTrigger := a.world.Clock.SimTime.Add(time.Hour)
	c.Nodes = append(c.Nodes, sim.ManeuverNode{
		Mode:             spacecraft.BurnPrograde, // velocity-frame axis, NOT target-relative
		DV:               20,
		TriggerTime:      origTrigger,
		PrimaryID:        c.Primary.ID,
		TargetCraftID:    c.ID, // stands in for the nudge's computed-against target
		TargetGhostOwner: "",
		AdvisoryKey:      sim.AdvisoryKeyRendezvousNudge,
	})
	origID := c.Nodes[0].ID
	if origID == 0 {
		// EnsureNodeIDs runs at world construction, not on manual
		// slice appends — stamp one here so AutoWarp has an ID to match.
		a.world.EnsureNodeIDs()
		origID = c.Nodes[0].ID
	}

	// Click-to-edit, then change the Δv (the form's actual editable
	// numeric field) — a real edit, not a no-op re-commit.
	a.maneuver.LoadNode(0, c.Nodes[0])
	// LoadNode focuses the mode field (0); tab twice to reach the Δv
	// input (2), clear the loaded "20", and type a genuinely different
	// value.
	a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyTab}, c.Nodes)
	a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyTab}, c.Nodes)
	for i := 0; i < 4; i++ {
		a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyBackspace}, c.Nodes)
	}
	for _, r := range "999" {
		a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}, c.Nodes)
	}

	cmd2, ok2 := a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyEnter}, c.Nodes)
	if !ok2 || cmd2 == nil {
		t.Fatal("Enter did not commit")
	}
	raw := cmd2()
	msg, ok := raw.(screens.BurnExecutedMsg)
	if !ok {
		t.Fatalf("commit produced %T, not BurnExecutedMsg", raw)
	}
	if msg.AdvisoryKey != sim.AdvisoryKeyRendezvousNudge {
		t.Errorf("AdvisoryKey dropped by the edit: got %q, want %q", msg.AdvisoryKey, sim.AdvisoryKeyRendezvousNudge)
	}
	if msg.TargetCraftID != c.ID {
		t.Errorf("target binding dropped by the edit on a non-target-relative mode: TargetCraftID=%d, want %d", msg.TargetCraftID, c.ID)
	}

	a.Update(msg)
	nodes := a.world.ActiveCraft().Nodes
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node after commit, got %d: %+v", len(nodes), nodes)
	}
	edited := nodes[0]
	if edited.AdvisoryKey != sim.AdvisoryKeyRendezvousNudge {
		t.Errorf("replanted node lost its AdvisoryKey: %+v", edited)
	}
	if edited.TargetCraftID != c.ID {
		t.Errorf("replanted node lost its target binding: %+v", edited)
	}
	if edited.ID != origID {
		t.Fatalf("replanted node did not keep its stable ID: got %d, want %d", edited.ID, origID)
	}
	if edited.DV != 999 {
		t.Fatalf("edit did not take — DV = %v, want 999 (setup sanity check)", edited.DV)
	}

	// Auto-Warp Engage must still find and target this exact node —
	// the edit must not have produced anything soonestEligibleBurn
	// can't resolve.
	if !a.world.EngageAutoWarp() {
		t.Fatal("EngageAutoWarp found no eligible burn after the edit")
	}
	if a.world.AutoWarp == nil || a.world.AutoWarp.CraftID != c.ID || a.world.AutoWarp.NodeID != origID {
		t.Errorf("AutoWarp did not target the edited nudge: %+v (want CraftID=%d NodeID=%d)", a.world.AutoWarp, c.ID, origID)
	}
}

// A burn that ends on an orbital period (#1169) still does after Enter in the
// planner, whatever else was edited, until its Δv or direction is changed.
func TestEditedSpacingBurnKeepsItsPeriod(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dv    float64
		edit  func(*screens.BurnExecutedMsg)
		keeps bool
	}{
		{"nothing changed", 253.4, func(*screens.BurnExecutedMsg) {}, true},
		{"nothing changed, half a m/s", 252.5, func(*screens.BurnExecutedMsg) {}, true},
		{"throttle", 253.4, func(m *screens.BurnExecutedMsg) { m.Throttle = 0.5 }, true},
		{"event", 253.4, func(m *screens.BurnExecutedMsg) { m.Event, m.TriggerTime = sim.TriggerNextApo, time.Time{} }, true},
		{"one m/s more", 253.4, func(m *screens.BurnExecutedMsg) { m.DV++ }, false},
		{"direction", 253.4, func(m *screens.BurnExecutedMsg) { m.Mode = spacecraft.BurnRetrograde }, false},
	} {
		a, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		c := a.world.ActiveCraft()
		a.world.PlanNode(sim.ManeuverNode{
			Mode: spacecraft.BurnPrograde, DV: tc.dv, EndPeriodSec: 6000, PrimaryID: c.Primary.ID,
			TriggerTime: a.world.Clock.SimTime.Add(time.Hour), AdvisoryKey: sim.AdvisoryKeySpacing,
		})
		a.maneuver.LoadNode(0, c.Nodes[0])
		cmd, ok := a.maneuver.HandleKey(tea.KeyMsg{Type: tea.KeyEnter}, c.Nodes)
		if !ok || cmd == nil {
			t.Fatal("Enter did not commit")
		}
		msg := cmd().(screens.BurnExecutedMsg)
		tc.edit(&msg)
		a.Update(msg)
		want := 0.0
		if tc.keeps {
			want = 6000
		}
		if n := a.world.ActiveCraft().Nodes; len(n) != 1 || n[0].EndPeriodSec != want {
			t.Errorf("%s: nodes %+v, want one ending on period %v", tc.name, n, want)
		}
	}
}

// ADR 0063 §1: `A` holds the nose where it points, main engine or RCS (in
// RCS an inertial "pulse" has no direction, so it sets the hold and fires
// nothing), and the GUIDANCE hold name reads Inertial in the ORBIT frame.
func TestAttitudeInertialKeySetsHoldInBothEngineModes(t *testing.T) {
	for _, mode := range []spacecraft.EngineMode{spacecraft.EngineMain, spacecraft.EngineRCS} {
		a, err := New(nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		c := a.world.ActiveCraft()
		c.EngineMode = mode
		c.AttitudeMode = spacecraft.BurnRetrograde
		dv := c.State.V
		pressKey(a, 'A')
		if c.AttitudeMode != spacecraft.BurnInertial {
			t.Errorf("engine mode %v: hold after A = %v, want Inertial", mode, c.AttitudeMode)
		}
		if c.State.V != dv {
			t.Errorf("engine mode %v: A changed velocity (%+v -> %+v)", mode, dv, c.State.V)
		}
		if label, frame := a.world.AttitudeHoldParts(c.AttitudeMode); label != "Inertial" || frame != sim.NavOrbit {
			t.Errorf("hold parts = (%q, %v), want (Inertial, ORBIT)", label, frame)
		}
	}
}

// ADR 0063 §1: under Inertial the four arrows (and their alt chords) turn the
// held nose, ← / → heading, ↑ / ↓ pitch, and leave the trims at 0; under any
// other hold they trim as before.
func TestArrowsTurnTheInertialHoldNotTheTrims(t *testing.T) {
	cases := []struct {
		name string
		key  tea.KeyMsg
		step float64
		up   bool // pitch (elevation changes) vs heading (stays level)
	}{
		{"left", tea.KeyMsg{Type: tea.KeyLeft}, 5, false},
		{"right", tea.KeyMsg{Type: tea.KeyRight}, 5, false},
		{"up", tea.KeyMsg{Type: tea.KeyUp}, 5, true},
		{"down", tea.KeyMsg{Type: tea.KeyDown}, 5, true},
		{"alt+left", tea.KeyMsg{Type: tea.KeyLeft, Alt: true}, 1, false},
		{"alt+up", tea.KeyMsg{Type: tea.KeyUp, Alt: true}, 1, true},
	}
	for _, tc := range cases {
		a, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		c := a.world.ActiveCraft()
		nose := c.State.V.Unit()
		c.CurrentAttitudeDir = nose
		pressKey(a, 'A')
		a.Update(tc.key)
		ang := math.Acos(c.InertialHold().Dot(nose)) * 180 / math.Pi
		if math.Abs(ang-tc.step) > 1e-6 {
			t.Errorf("%s: hold turned %.4f deg, want %v", tc.name, ang, tc.step)
		}
		if lvl := math.Abs(c.InertialHold().Dot(c.State.R.Unit())); tc.up == (lvl < 1e-9) {
			t.Errorf("%s: elevation %.3g does not match a %s nudge", tc.name, lvl, map[bool]string{true: "pitch", false: "heading"}[tc.up])
		}
		if c.PitchTrim != 0 || c.HeadingTrim != 0 {
			t.Errorf("%s: trims (%v, %v), want 0", tc.name, c.PitchTrim, c.HeadingTrim)
		}
	}
	a, _ := New(nil)
	a.world.ActiveCraft().AttitudeMode = spacecraft.BurnPrograde
	a.Update(tea.KeyMsg{Type: tea.KeyRight})
	if a.world.ActiveCraft().PitchTrim == 0 {
		t.Error("→ under Prograde no longer trims")
	}
}

// The F3 card (ADR 0066 decision 6): F3 opens it over the map, a letter flips
// its row and writes settings.json, it swallows other flight keys (t does not
// open the target menu under it), esc closes, and the choice survives a reload.
func TestSurfaceMarksCardFlipsPersistsAndSwallows(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	press := func(r rune) { a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}) }
	a.Update(tea.KeyMsg{Type: tea.KeyF3})
	if !a.marksCardOpen {
		t.Fatal("F3 did not open the marks card")
	}
	press('t')
	if a.targetMenuOpen {
		t.Error("t opened the target menu under the marks card")
	}
	press('f')
	if a.orbitView.Settings().ChipEnabled(settings.ChipMarksFlags) {
		t.Error("f left flags on")
	}
	if reloaded, _ := settings.Load(); reloaded.ChipEnabled(settings.ChipMarksFlags) {
		t.Error("flags off was not persisted")
	}
	if !a.orbitView.Settings().ChipEnabled(settings.ChipMarksWrecks) {
		t.Error("f also switched wrecks off")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.marksCardOpen {
		t.Error("esc left the card open")
	}
}

// Review-2 L8: the ground-update flash names the vessel only when it is not
// the active one (the active vessel's text is P20's unchanged).
func TestLandingFlashUpdateNamesABackgroundVessel(t *testing.T) {
	for _, tc := range []struct {
		bg   bool
		want string
	}{
		{false, "⚑ update: site moved 2.500 km"},
		{true, "⚑ update: Eagle site moved 2.500 km"},
	} {
		if got := landingFlash(sim.LandingEvent{CraftName: "Eagle", Update: true, Background: tc.bg, DistanceM: 2500}); got != tc.want {
			t.Errorf("Background=%v: %q, want %q", tc.bg, got, tc.want)
		}
	}
}

// R4 (batch review 2026-11-13): Falcon Heavy's two booster landings arrive a
// tick apart. The second flash joins the live first instead of replacing it,
// and a long join drops the oldest text rather than overflow the footer.
func TestLandingFlashesInConsecutiveTicksBothStayReadable(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.width = 140
	a.world.PendingLandingEvents = []sim.LandingEvent{{CraftName: "booster1", SiteName: "LZ-1", DistanceM: 2}}
	tickAt(a, time.Now())
	a.world.PendingLandingEvents = []sim.LandingEvent{{CraftName: "booster2", SiteName: "LZ-2", DistanceM: 3}}
	tickAt(a, time.Now())
	for _, want := range []string{"booster1 landed", "booster2 landed"} {
		if !strings.Contains(a.statusMsg, want) {
			t.Errorf("statusMsg = %q, want it to hold %q", a.statusMsg, want)
		}
	}
	// the equal case: a join of exactly the width left keeps both, one cell more drops the oldest
	a.statusMsg = ""
	a.flashJoin(strings.Repeat("a", 65))
	a.flashJoin(strings.Repeat("b", 66)) // 65 + 3 + 66 = 134 = width - 6
	if !strings.Contains(a.statusMsg, "a") || !strings.Contains(a.statusMsg, "b") {
		t.Errorf("a join that exactly fits lost a half: %q", a.statusMsg)
	}
	a.statusMsg = ""
	a.flashJoin(strings.Repeat("a", 65))
	a.flashJoin(strings.Repeat("b", 67))
	if got := lipgloss.Width(a.statusMsg); got > a.width-6 || strings.Contains(a.statusMsg, "a") {
		t.Errorf("overflow kept %q (%d wide), want only the newest within %d", a.statusMsg, got, a.width-6)
	}
}

// F8 (ADR 0072 slice 1) flips the player's Look: the map canvas follows, a
// flash names the look, and the choice lands in settings.json. A guest's F8
// flips only their own seat and never writes the host's file, and does not
// touch another seat's look.
func TestF8FlipsLookNamesItAndSavesForLocalPlayer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.orbitView.Settings().LookMode() != settings.LookDots {
		t.Fatal("a fresh player does not start on dots")
	}
	for _, step := range []struct {
		look  settings.Look
		flash string
	}{{settings.LookSolidCoarse, "look: solid, coarse"}, {settings.LookSolidFine, "look: solid, fine"}} {
		a.Update(tea.KeyMsg{Type: tea.KeyF8})
		if got := a.orbitView.Settings().LookMode(); got != step.look {
			t.Fatalf("after F8 look = %q, want %q", got, step.look)
		}
		if a.statusMsg != step.flash {
			t.Errorf("flash = %q, want %q", a.statusMsg, step.flash)
		}
		if saved, _ := settings.Load(); saved.LookMode() != step.look {
			t.Errorf("settings.json look = %q, want %q", saved.LookMode(), step.look)
		}
	}
	if other.orbitView.Settings().LookMode() != settings.LookDots {
		t.Error("another seat's look moved with this seat's F8")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyF8})
	if a.orbitView.Settings().LookMode() != settings.LookDots || a.statusMsg != "look: dots" {
		t.Errorf("second F8: look %q flash %q, want dots", a.orbitView.Settings().LookMode(), a.statusMsg)
	}
}

// F6 (ADR 0080 decision 9) steps the ground pictures, names each step and
// saves it, like F8; a guest's never reaches the host's settings.json.
func TestF6StepsGroundNamesItAndSaves(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.orbitView.Settings().GroundMode() != settings.GroundAll {
		t.Fatal("a fresh player does not start on clouds and relief")
	}
	for _, step := range []struct {
		g     settings.Ground
		flash string
	}{{settings.GroundRelief, "ground: relief only"}, {settings.GroundClouds, "ground: clouds only"}, {settings.GroundNone, "ground: neither"}, {settings.GroundAll, "ground: clouds and relief"}} {
		a.Update(tea.KeyMsg{Type: tea.KeyF6})
		if got := a.orbitView.Settings().GroundMode(); got != step.g || a.statusMsg != step.flash {
			t.Fatalf("after F6 ground %q flash %q, want %q %q", got, a.statusMsg, step.g, step.flash)
		}
		if saved, _ := settings.Load(); saved.GroundMode() != step.g {
			t.Errorf("settings.json ground = %q, want %q", saved.GroundMode(), step.g)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	g, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	var onRoster settings.Ground
	g.guestSave = func(*sim.World) error { return nil }
	g.SetGuestGround("", func(x settings.Ground) error { onRoster = x; return nil })
	g.Update(tea.KeyMsg{Type: tea.KeyF6})
	if g.orbitView.Settings().GroundMode() != settings.GroundRelief || onRoster != settings.GroundRelief {
		t.Errorf("guest F6: ground %q, roster %q; want relief on both", g.orbitView.Settings().GroundMode(), onRoster)
	}
	if _, err := os.Stat(settings.Path()); !os.IsNotExist(err) {
		t.Errorf("a guest's F6 wrote the host's settings.json (stat err %v)", err)
	}
}

func TestF8InAGuestSessionNeverWritesTheHostsSettings(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.guestSave = func(*sim.World) error { return nil }
	a.Update(tea.KeyMsg{Type: tea.KeyF8})
	if a.orbitView.Settings().LookMode() != settings.LookSolidCoarse {
		t.Fatal("the guest's own look did not flip")
	}
	if _, err := os.Stat(settings.Path()); !os.IsNotExist(err) {
		t.Errorf("a guest's F8 wrote the host's settings.json (stat err %v)", err)
	}
}

// Every Settings change takes effect for a guest and stays out of the host's
// settings.json; the same change by the local player writes it.
func TestGuestSettingsChangesNeverWriteTheHostsFile(t *testing.T) {
	for name, change := range map[string]func(*App){
		"autosave interval": (*App).cycleAutosaveInterval,
		"recording window":  (*App).cycleRecordingWindow,
		"empty readings":    (*App).cycleEmptyReadings,
		"keyboard layout":   (*App).cycleLayout,
		"chip":              func(a *App) { a.toggleChip(settings.AllChips[0]) },
		"missions":          func(a *App) { a.toggleMissionProgram(true) },
	} {
		for _, guest := range []bool{false, true} {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			a, err := New(nil)
			if err != nil {
				t.Fatal(err)
			}
			if guest {
				a.guestSave = func(*sim.World) error { return nil }
			}
			before, _ := json.Marshal(a.orbitView.Settings())
			change(a)
			if after, _ := json.Marshal(a.orbitView.Settings()); string(after) == string(before) {
				t.Errorf("%s (guest %v): nothing changed", name, guest)
			}
			if _, err := os.Stat(settings.Path()); os.IsNotExist(err) != guest {
				t.Errorf("%s (guest %v): settings.json stat err %v", name, guest, err)
			}
		}
	}
}

// A guest's F8 hands the new look to their roster sink (ADR 0072 decision 6);
// a failed save is named in the flash, and the sink is never asked for the
// host's file.
func TestF8InAGuestSessionSavesToTheRosterSink(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.guestSave = func(*sim.World) error { return nil }
	var got []settings.Look
	fail := false
	a.SetGuestLook(settings.LookDots, func(l settings.Look) error {
		got = append(got, l)
		if fail {
			return os.ErrPermission
		}
		return nil
	})
	a.Update(tea.KeyMsg{Type: tea.KeyF8})
	if len(got) != 1 || got[0] != settings.LookSolidCoarse {
		t.Fatalf("sink got %v, want [solid-coarse]", got)
	}
	fail = true
	a.Update(tea.KeyMsg{Type: tea.KeyF8})
	if a.statusMsg != "look not saved on the roster" {
		t.Errorf("flash after failed save = %q", a.statusMsg)
	}
}

// #1077: a brand-new default game opens in the Right view on 2000-02-24
// 10:51:43 UTC, clock and rotation clock both; a loaded game, and a custom
// start, keep the Tilted view and their own clock (ViewMode is not saved).
func TestFreshGameOpensRightViewOnFeb24ButLoadedAndScenarioGamesDoNot(t *testing.T) {
	want := time.Date(2000, time.February, 24, 10, 51, 43, 0, time.UTC)
	fresh, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.world.ViewMode != sim.ViewRight {
		t.Errorf("fresh game view = %v, want Right", fresh.world.ViewMode)
	}
	if !fresh.world.Clock.SimTime.Equal(want) || !fresh.world.Clock.RotationTime.Equal(want) {
		t.Errorf("fresh game clock = %v / %v, want %v", fresh.world.Clock.SimTime, fresh.world.Clock.RotationTime, want)
	}
	// It centres on Earth, close: the scale bar reads 1000 km, and it still
	// does after a look away and back (Zoom Memory keeps it).
	if b, ok := fresh.world.FocusedBody(); !ok || b.EnglishName != "Earth" {
		t.Errorf("fresh game focus = %+v, want Earth", fresh.world.Focus)
	}
	fresh.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	bar := func() bool { return strings.Contains(fresh.View(), "┤ 1000 km") }
	if !bar() {
		t.Errorf("fresh game scale bar does not read 1000 km")
	}
	earth := fresh.world.Focus
	fresh.world.Focus = sim.Focus{Kind: sim.FocusCraft}
	fresh.View()
	if bar() {
		t.Errorf("the 1000 km open leaked onto the vessel focus")
	}
	fresh.world.Focus = earth
	if !bar() {
		t.Errorf("back on Earth the scale bar no longer reads 1000 km")
	}
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	t0 := w.Clock.SimTime
	loaded, err := NewWithWorld(w)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded.world.FocusedBody(); ok {
		t.Errorf("a loaded game opened focused on a body: %+v", loaded.world.Focus)
	}
	if loaded.world.ViewMode != sim.ViewFollow || !loaded.world.Clock.SimTime.Equal(t0) {
		t.Errorf("a loaded game opened in view %v at %v, want Follow at its own clock %v", loaded.world.ViewMode, loaded.world.Clock.SimTime, t0)
	}
	custom, err := New(&sim.StartScenario{SystemName: "Lumen"})
	if err != nil {
		t.Fatal(err)
	}
	if custom.world.ViewMode != sim.ViewFollow || custom.world.Clock.SimTime.Equal(want) {
		t.Errorf("a custom start opened in view %v at %v, want Follow and not the fresh-game date", custom.world.ViewMode, custom.world.Clock.SimTime)
	}
}

// #1077: the starting look. The default is the local launch's, a saved look
// (saved "dots" included) beats it, it is never written to settings.json by
// some other settings save, and a guest never takes it from the host.
func TestStartingLookDefaultSavedLookAndGuests(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Look() != settings.LookDots {
		t.Fatalf("before any default the look is %q, want dots", a.Look())
	}
	a.SetLookDefault(settings.LookSolidFine)
	if a.Look() != settings.LookSolidFine {
		t.Fatalf("nothing saved, default solid fine: look %q", a.Look())
	}
	if err := settings.Save(a.orbitView.Settings()); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(cfg, "terminal-space-program", "settings.json")); strings.Contains(string(raw), "look") {
		t.Errorf("an unrelated settings save wrote the starting look: %s", raw)
	}
	g, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	g.SetLookDefault(settings.LookSolidFine) // the host's terminal
	g.SetGuestLook("", func(settings.Look) error { return nil })
	if g.Look() != settings.LookDots {
		t.Errorf("a guest with no saved look got %q from the host, want dots", g.Look())
	}
	g.SetGuestLook(settings.LookSolidCoarse, func(settings.Look) error { return nil })
	if g.Look() != settings.LookSolidCoarse {
		t.Errorf("a guest's roster look = %q, want solid-coarse", g.Look())
	}
	// A saved "dots" wins over a terminal that would start solid.
	if err := os.WriteFile(filepath.Join(cfg, "terminal-space-program", "settings.json"), []byte(`{"look":"dots"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	d.SetLookDefault(settings.LookSolidFine)
	if d.Look() != settings.LookDots {
		t.Errorf("saved dots lost to the terminal default: %q", d.Look())
	}
}

// ADR 0074 settled 7 (Jason): `space` at a docking joint does nothing and
// says nothing: no flash, nothing drops. Redundant with: none.
func TestSpaceAtADockingJointDoesNothingAndSaysNothing(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.world.SpawnCraft(sim.SpawnSpec{AltitudeM: 400e3}); err != nil {
		t.Fatal(err)
	}
	a.world.DockCrafts(0, 1)
	n := len(a.world.ActiveCraft().Stages)
	a.statusMsg = ""
	pressMsg(a, tea.KeyMsg{Type: tea.KeySpace})
	if a.statusMsg != "" {
		t.Errorf("flash %q, want none", a.statusMsg)
	}
	if got := len(a.world.ActiveCraft().Stages); got != n {
		t.Errorf("stages %d -> %d: the refused press dropped something", n, got)
	}
}

// gatewayWithDragon is an App flying a Gateway with a Dragon docked.
func gatewayWithDragon(t *testing.T) *App {
	t.Helper()
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.world.Crafts, a.world.ActiveCraftIdx = nil, -1
	for _, id := range []string{"Gateway", "Dragon"} {
		c, err := a.world.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		if len(a.world.Crafts) == 2 {
			c.State.R, c.State.V = a.world.Crafts[0].State.R, a.world.Crafts[0].State.V
		}
	}
	a.world.SetActiveCraftIdx(0)
	a.world.DockCrafts(0, 1)
	if len(a.world.Crafts) != 1 {
		t.Fatal("setup: no dock")
	}
	return a
}

// ADR 0074 decision 4: U opens a list of the docked vessels (not the parent),
// the newest selected; enter undocks that one, ↑ then enter another, the way
// out changes nothing. Redundant with: none.
func TestUndockListPicksTheVesselToPart(t *testing.T) {
	a := gatewayWithDragon(t)
	a, _ = pressUndock(t, a)
	if a.card == nil || a.card.kind != cardUndockList {
		t.Fatal("U raised no list")
	}
	if r := a.card.Render(); !strings.Contains(r, "PPE  axial 1") || !strings.Contains(r, "Dragon-1  axial 2") {
		t.Errorf("list lacks the rows:\n%s", r)
	}
	pressMsg(a, tea.KeyMsg{Type: tea.KeyEsc})
	if len(a.world.Crafts) != 1 || a.card != nil {
		t.Fatalf("esc: %d vessels, card up %v", len(a.world.Crafts), a.card != nil)
	}
	a, _ = pressUndock(t, a)
	pressMsg(a, tea.KeyMsg{Type: tea.KeyUp})
	pressMsg(a, tea.KeyMsg{Type: tea.KeyEnter})
	// the flown component is the spawned Gateway's first block, PPE: it keeps the slot
	if len(a.world.Crafts) != 2 || a.world.Crafts[0].Name != "PPE" || a.world.Crafts[1].Name != "Gateway-1" || len(a.world.Crafts[1].DockedComponents) != 2 {
		t.Errorf("up, enter: %d vessels, want PPE out and Gateway-1 (HALO + Dragon) staying", len(a.world.Crafts))
	}
	if a.statusMsg != "undocked from Gateway-1" {
		t.Errorf("flash %q", a.statusMsg)
	}
}

// Committing a port row aims at that port; committing the vessel row aims at
// auto and forgets a port chosen before. Redundant with: none.
func TestCommitTargetRowAimsAtThePortOrAuto(t *testing.T) {
	a := gatewayWithDragon(t)
	a.world.Crafts, a.world.ActiveCraftIdx = nil, -1
	for _, id := range []string{"Gateway", "RCS-tug"} {
		if _, err := a.world.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3}); err != nil {
			t.Fatal(err)
		}
	}
	a.world.SetActiveCraftIdx(1)
	rows, _ := a.world.TargetMenu()
	var vessel, port sim.TargetRow
	for _, r := range rows {
		if r.Group == sim.GroupVessels && !r.IsPort && r.Ports > 0 {
			vessel = r
		}
		if r.IsPort && r.Docked == "" && port.Name == "" {
			port = r
		}
	}
	a.commitTargetRow(port)
	if a.world.Target.Port == "" || a.world.Target.Port != port.Target.Port {
		t.Fatalf("port row: Target.Port %q, want %q", a.world.Target.Port, port.Target.Port)
	}
	a.commitTargetRow(vessel)
	if a.world.Target.Port != "" || a.world.Target.Kind != sim.TargetCraft {
		t.Errorf("vessel row: Target %+v, want the vessel at auto", a.world.Target)
	}
}

// #1071: a mouse click on the Settings Look row cycles the look (the key path
// is covered by F8 and the row's own key tests). Red when the click handler's
// SettingsActionCycleLook case is unwired.
func TestSettingsLookRowClickCyclesTheLook(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.active = screenSettings
	x, y := -1, -1
	for row, line := range strings.Split(a.View(), "\n") {
		if i := strings.Index(line, "Look (F8)"); i >= 0 {
			x, y = len([]rune(line[:i])), row
			break
		}
	}
	if y < 0 {
		t.Fatal("no Look row on the Settings screen at 140x40")
	}
	before := a.orbitView.Settings().LookMode()
	a.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if after := a.orbitView.Settings().LookMode(); after == before || after != settings.NextLook(before) {
		t.Errorf("click on the Look row: look %q -> %q, want %q", before, after, settings.NextLook(before))
	}
}

// ADR 0078 decision 5 review: the Settings row for coverage and the F3 `c` row
// are one three-state setting, so a Settings toggle from the lap step lands on
// off (tint gone), never on a chip-true state that keeps the lap tint.
func TestSettingsCoverageRowSharesTheLapCycle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.active = screenSettings
	for i, c := range settings.AllChips {
		if c == settings.ChipCoverageNow {
			for ; i > 0; i-- {
				a.Update(tea.KeyMsg{Type: tea.KeyDown})
			}
		}
	}
	state := func() [2]bool {
		s := a.orbitView.Settings()
		return [2]bool{s.ChipEnabled(settings.ChipCoverageNow), s.CoverageLap}
	}
	for i, want := range [][2]bool{{false, true}, {false, false}, {true, false}} { // lap, off, now
		a.Update(tea.KeyMsg{Type: tea.KeySpace})
		if got := state(); got != want {
			t.Fatalf("Settings press %d: now,lap = %v, want %v", i+1, got, want)
		}
	}
}

// F7 cycles the coverage tint now -> over a lap -> off straight from the
// flight view, the same three steps as F3 `c`, names the step and saves it.
func TestF7CyclesCoverageTintFromTheMap(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	state := func(s settings.Settings) [2]bool {
		return [2]bool{s.ChipEnabled(settings.ChipCoverageNow), s.CoverageLap}
	}
	if got := state(a.orbitView.Settings()); got != [2]bool{true, false} {
		t.Fatalf("fresh player coverage now,lap = %v, want now", got)
	}
	for i, step := range []struct {
		want  [2]bool
		flash string
	}{{[2]bool{false, true}, "coverage: over a lap"}, {[2]bool{false, false}, "coverage: off"}, {[2]bool{true, false}, "coverage: now"}} {
		a.Update(tea.KeyMsg{Type: tea.KeyF7})
		if got := state(a.orbitView.Settings()); got != step.want {
			t.Fatalf("F7 press %d: now,lap = %v, want %v", i+1, got, step.want)
		}
		if a.statusMsg != step.flash {
			t.Errorf("F7 press %d: flash %q, want %q", i+1, a.statusMsg, step.flash)
		}
		if saved, _ := settings.Load(); state(saved) != step.want {
			t.Errorf("F7 press %d: settings.json now,lap = %v, want %v", i+1, state(saved), step.want)
		}
	}
	if a.marksCardOpen {
		t.Error("F7 opened the F3 card")
	}
}

// #1072: F8 on the maneuver planner changes its picture (block glyphs in a
// solid look) through the App's own View, not just the screen's setter.
func TestF8ChangesTheManeuverPlannerPicture(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.active = screenManeuver
	count := func() (braille, block int) {
		for _, r := range a.View() {
			switch {
			case r >= 0x2801 && r <= 0x28FF:
				braille++
			case r == '█' || r == '▀' || r == '▄' || (r >= 0x1FB00 && r <= 0x1FBFF):
				block++
			}
		}
		return
	}
	if _, block := count(); block != 0 {
		t.Errorf("dots look: %d block cells in the planner, want 0", block)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyF8})
	if braille, block := count(); block <= braille {
		t.Errorf("solid look: braille=%d block=%d in the planner, want blocks to dominate", braille, block)
	}
}

// A session opens in Follow, and Follow follows your vessel: a game saved
// while focused on a body opens centred on the vessel, from the start-up
// resume and from the Load menu alike (Jason, 2026-12-14).
func TestOpeningAGameInFollowCentresYourVessel(t *testing.T) {
	testStateDirs(t)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: 3}
	a, err := NewWithWorld(w)
	if err != nil {
		t.Fatal(err)
	}
	if a.world.ViewMode != sim.ViewFollow || a.world.Focus != (sim.Focus{Kind: sim.FocusCraft}) {
		t.Errorf("resumed game: view %v focus %+v, want Follow on your vessel", a.world.ViewMode, a.world.Focus)
	}
	a.world.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: 3}
	info, err := save.WriteNamed(a.world, "Focused on a body")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.loadWorldByID(info.ID); err != nil {
		t.Fatal(err)
	}
	if a.world.ViewMode != sim.ViewFollow || a.world.Focus != (sim.Focus{Kind: sim.FocusCraft}) {
		t.Errorf("loaded game: view %v focus %+v, want Follow on your vessel", a.world.ViewMode, a.world.Focus)
	}
}

// ADR 0078 decision 5: the lap grid runs in a Cmd; a result computed for a
// relay set that has since moved is dropped, the older result stays up, and a
// body with no relay never starts one.
func TestLapCoverageCmdIgnoresOutdatedKey(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	sys := a.world.System()
	moon := *sys.FindBody("moon")
	for i, b := range sys.Bodies {
		if b.ID == "moon" {
			a.selectedBody = i
		}
	}
	a.active = screenBodyInfo
	if cmd := a.lapCoverageCmd(); cmd != nil {
		t.Fatal("a Cmd for a body with no relay")
	}
	c := spacecraft.NewFromLoadout("Relay-Tug")
	c.Primary, c.AntennaKind, c.AntennaRangeM, c.Controllable = moon, spacecraft.AntennaRelay, spacecraft.AntennaRangeRelayCislunar, true
	c.State.R = orbital.Vec3{X: 4.7e6}
	c.State.V = orbital.Vec3{Y: math.Sqrt(moon.GravitationalParameter() / 4.7e6)}
	a.world.Crafts = append(a.world.Crafts, c)
	a.world.EnsureCraftIDs()

	run := func() coverageLapMsg {
		a.lapAt["moon"] = time.Time{} // past the wall-clock gap
		cmd := a.lapCoverageCmd()
		if cmd == nil {
			t.Fatal("no Cmd for a relay key with no result")
		}
		return cmd().(coverageLapMsg)
	}
	a.lapAt = map[string]time.Time{}
	m1 := run()
	a.lapAt["moon"] = time.Time{}
	if a.lapCoverageCmd() != nil {
		t.Error("a second Cmd while one is pending for the same key")
	}
	a.Update(m1)
	if a.lapCov["moon"] != m1.res {
		t.Fatal("the current result was not stored")
	}
	if a.lapCoverageCmd() != nil {
		t.Error("a Cmd although the stored result is current")
	}

	// Relay moves 470 km: new key, new Cmd; it moves again before the result lands.
	c.State.R = c.State.R.Scale(1.1)
	m2 := run()
	c.State.R = c.State.R.Scale(1.1)
	a.Update(m2)
	if a.lapCov["moon"] != m1.res {
		t.Error("an outdated result replaced the stored one")
	}
	if _, pending := a.lapPending["moon"]; pending {
		t.Error("the outdated Cmd is still marked pending")
	}
	m3 := run()
	a.Update(m3)
	if a.lapCov["moon"] != m3.res {
		t.Error("the current result after the outdated one was not stored")
	}
}

// ADR 0077 trial 1: with the `t` card up `/` opens the find line and warp
// holds; `.` still warps; the find line makes the card capture text.
func TestTargetMenuSlashFindsAndKeepsWarp(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if !a.targetMenuOpen {
		t.Fatal("t did not open the card")
	}
	a.world.Clock.WarpIdx = 4
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if a.world.Clock.WarpIdx != 4 || !a.targetMenu.CapturingText() || !a.capturingText() {
		t.Errorf("after /: warp %d, find up %v, app captures %v; want 4, true, true",
			a.world.Clock.WarpIdx, a.targetMenu.CapturingText(), a.capturingText())
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'.'}})
	if a.world.Clock.WarpIdx == 4 {
		t.Error("`.` stopped warping while finding")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !a.targetMenuOpen || a.targetMenu.CapturingText() {
		t.Error("first esc should clear the find line and keep the card")
	}
	a.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if a.targetMenuOpen {
		t.Error("second esc did not close the card")
	}
}

// ADR 0078 decision 4: the point field takes `.` as a decimal point, so
// `-89.5 0` types as written and the clock's warp does not move.
func TestTargetMenuPointFieldTakesDecimalPoint(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	a.world.Clock.WarpIdx = 4
	for _, r := range "p-89.5 0" {
		a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if a.world.Clock.WarpIdx != 4 {
		t.Errorf("a `.` in the point field moved warp to %d", a.world.Clock.WarpIdx)
	}
	if lat, lon, ok := a.targetMenu.PointLatLon(); !ok || lat != -89.5 || lon != 0 {
		t.Errorf("field read %v %v ok=%v, want -89.5 0", lat, lon, ok)
	}
	n := len(a.world.Sites)
	a.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(a.world.Sites) != n+1 || a.world.Sites[n].Name != "point -89.5 0" {
		t.Errorf("enter did not make the point: %d sites, last %+v", len(a.world.Sites), a.world.Sites[len(a.world.Sites)-1])
	}
	if r, ok := a.targetMenu.Row(); !ok || r.Name != "point -89.5 0" {
		t.Errorf("cursor not on the new point: %+v", r)
	}
}
