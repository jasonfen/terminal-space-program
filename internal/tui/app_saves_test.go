package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// testStateDirs isolates both the saves directory (XDG_STATE_HOME) and
// settings.json (XDG_CONFIG_HOME) into per-test temp roots, so the lane
// tests can't read or clobber the developer's real state, and returns
// the resolved saves/ dir.
func testStateDirs(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := save.SavesDir()
	if err != nil {
		t.Fatalf("SavesDir: %v", err)
	}
	return dir
}

// savesDirFiles returns the sorted .json basenames in the saves dir
// (empty when the dir doesn't exist yet).
func savesDirFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
			names = append(names, e.Name())
		}
	}
	return names
}

// TestQuicksaveKeyWritesLane — F5 writes the fixed quicksave lane
// (quicksave.json, ADR 0033 §D), never a named save, and flashes the
// ok toast.
func TestQuicksaveKeyWritesLane(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	a.Update(keytest.Code(tea.KeyF5))
	files := savesDirFiles(t, dir)
	if len(files) != 1 || files[0] != save.QuicksaveID {
		t.Fatalf("saves dir = %v, want exactly [%s]", files, save.QuicksaveID)
	}
	if !strings.HasPrefix(a.statusMsg, "save ok") {
		t.Errorf("statusMsg = %q, want a `save ok` toast", a.statusMsg)
	}
}

// TestQuickloadKeySwapsWorld — F9 arms a y/n confirm (item-3 UX batch;
// reverses ADR 0033 §H's "F9 stays instant" — see that ADR's
// Amendments section), and y/Y then replaces the world and re-applies
// the player's mission-program toggles (the v0.21 Slice 7 behaviour
// the rewire must preserve).
func TestQuickloadKeySwapsWorld(t *testing.T) {
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	a.Update(keytest.Code(tea.KeyF5)) // quicksave at WarpIdx 0
	old := a.world
	a.world.Clock.WarpIdx = 4 // diverge so the swap is observable

	a.Update(keytest.Code(tea.KeyF9))
	if a.world != old {
		t.Fatal("F9 replaced the world before the y/n confirm was answered")
	}
	if !cardKindUp(a, cardQuickload) {
		t.Fatal("F9 with a quicksave present did not raise the quickload card")
	}

	pressTwice(a, 'y') // ADR 0054: an action row asks once more
	if cardKindUp(a, cardQuickload) {
		t.Error("quickload card still up after y, y")
	}
	if a.world == old {
		t.Fatal("F9 did not replace the world after confirming")
	}
	if a.world.Clock.WarpIdx != 0 {
		t.Errorf("WarpIdx = %d, want 0 (the quicksaved state)", a.world.Clock.WarpIdx)
	}
	// Settings default Challenges off (Tutorial defaults ON since #425, so
	// it can no longer serve as this proof) — a fresh Load yields the nil
	// "all enabled" map, so a reapplied (non-nil, Challenges-false) set is
	// the proof the toggles were pushed onto the loaded world.
	if a.world.MissionProgramEnabled(missions.ProgramChallenge) {
		t.Error("mission-program toggles not re-applied after quickload")
	}
	if a.active != screenOrbit {
		t.Errorf("active = %v, want screenOrbit after quickload", a.active)
	}
	if !strings.HasPrefix(a.statusMsg, "load ok") {
		t.Errorf("statusMsg = %q, want a `load ok` toast", a.statusMsg)
	}
}

// TestQuickloadConfirmCancels — n/N/Esc during the F9 confirm cancels
// without touching the world, the same shape as the end-flight card's
// cancel path.
func TestQuickloadConfirmCancels(t *testing.T) {
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(keytest.Code(tea.KeyF5))
	old := a.world

	a.Update(keytest.Code(tea.KeyF9))
	a.Update(keytest.Runes([]rune{'n'}))

	if cardKindUp(a, cardQuickload) {
		t.Error("quickload card still up after n")
	}
	if a.world != old {
		t.Fatal("F9 replaced the world despite a cancelled confirm")
	}
}

// TestQuickloadGuestSkipsConfirm (item-3 UX batch review finding 2): a
// session guest's F9 can never succeed — their program autosaves
// server-side, so the local Saves surface is disabled (errGuestSaves).
// a.quicksaveExists() only reads the LOCAL saves dir though, so a
// guest who once played solo on this machine still has a stale local
// quicksave.json lying around; that must not arm the destructive-
// sounding y/n prompt for a load that will only refuse.
func TestQuickloadGuestSkipsConfirm(t *testing.T) {
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(keytest.Code(tea.KeyF5)) // stale solo quicksave on disk
	a.guestSave = func(*sim.World) error { return nil }
	old := a.world

	a.Update(keytest.Code(tea.KeyF9))

	if cardKindUp(a, cardQuickload) {
		t.Fatal("F9 armed the quickload confirm for a guest, who can never actually load locally")
	}
	if a.world != old {
		t.Fatal("F9 replaced the world for a guest")
	}
	if !strings.Contains(a.statusMsg, "no local saves in a session") {
		t.Errorf("statusMsg = %q, want the guest refusal", a.statusMsg)
	}
}

// TestQuickloadEmptyLane — F9 before any F5 skips the confirm (there is
// nothing to discard) and flashes a clear "no quicksave" message via
// flashStatus (not a raw file-not-found error), leaving the live world
// untouched.
func TestQuickloadEmptyLane(t *testing.T) {
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	old := a.world

	a.Update(keytest.Code(tea.KeyF9))
	if a.world != old {
		t.Fatal("F9 on an empty quicksave lane swapped the world")
	}
	if !strings.Contains(a.statusMsg, "no quicksave") {
		t.Errorf("statusMsg = %q, want a clear `no quicksave` message", a.statusMsg)
	}
	if strings.Contains(a.statusMsg, "no such file") {
		t.Errorf("statusMsg = %q leaks a raw file-not-found error", a.statusMsg)
	}
}

// TestQuickloadEmptyLanePointsToAutosave — finding 5. When there is no
// quicksave but an autosave IS on disk (the quit → relaunch → F9 case),
// F9 stays a no-op signpost — it does NOT auto-load, so a stray
// mid-session F9 can't silently discard live progress — and the message
// points the player at the Saves browser (Load) instead of dead-ending.
func TestQuickloadEmptyLanePointsToAutosave(t *testing.T) {
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.autosave() // a quit-style autosave lands in the ring; no quicksave
	old := a.world

	a.Update(keytest.Code(tea.KeyF9))
	if a.world != old {
		t.Fatal("F9 auto-loaded the autosave — it must stay a no-op signpost, not swap the world")
	}
	if !strings.Contains(a.statusMsg, "no quicksave") {
		t.Errorf("statusMsg = %q, want a no-quicksave message", a.statusMsg)
	}
	if !strings.Contains(a.statusMsg, "Load") {
		t.Errorf("statusMsg = %q, want it to point at the Saves browser (Esc → Load)", a.statusMsg)
	}
}

// TestQuitAutosavesToRing — ctrl+c quit writes the rotating autosave
// ring (ADR 0033 §E), not a named save and not the legacy single-slot
// save.json.
func TestQuitAutosavesToRing(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// #474: ctrl+c only arms the quit prompt now; [y] is the write.
	a.Update(keytest.Code('c', tea.ModCtrl))
	pressTwice(a, 'y')
	files := savesDirFiles(t, dir)
	if len(files) != 1 || files[0] != "autosave-1.json" {
		t.Fatalf("saves dir = %v, want exactly [autosave-1.json]", files)
	}
	legacyPath, err := save.DefaultPath()
	if err != nil {
		t.Fatalf("DefaultPath: %v", err)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Errorf("quit wrote the legacy save.json (stat err = %v); autosave must use the ring", err)
	}
}

// TestQuicksaveFlashIsBasename (#503): the F5 toast names the save file,
// never a filesystem path.
func TestQuicksaveFlashIsBasename(t *testing.T) {
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(keytest.Code(tea.KeyF5))
	if strings.ContainsRune(a.statusMsg, '/') {
		t.Errorf("statusMsg carries a path: %q", a.statusMsg)
	}
	if !strings.HasPrefix(a.statusMsg, "save ok") || !strings.Contains(a.statusMsg, save.QuicksaveID) {
		t.Errorf("statusMsg = %q, want `save ok` naming %s", a.statusMsg, save.QuicksaveID)
	}
}

// #1135 through the App: zoom, save, look elsewhere, load, and the screen is
// drawn at the saved scale again; a new process drops its new-game scale for it.
func TestLoadRestoresViewAndZoomOnScreen(t *testing.T) {
	testStateDirs(t)
	start := func() *App {
		a, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
		return a
	}
	// The label of the view and the scale bar sit on the canvas's last row.
	footer := func(a *App) string {
		for _, l := range strings.Split(a.View().Content, "\n") {
			if i := strings.Index(l, "├"); i >= 0 && strings.Contains(l, "view:") {
				return strings.Fields(l[:i])[1] + l[i:]
			}
		}
		t.Fatalf("no view row in:\n%s", a.View().Content)
		return ""
	}
	press := func(a *App, keys ...rune) {
		for _, k := range keys {
			a.Update(keytest.Runes([]rune{k}))
			a.View()
		}
	}
	a := start()
	a.View()
	press(a, 'v', '-', '-', '-') // Right -> the next projection, zoomed out
	want := footer(a)
	info, err := save.WriteNamed(a.world, "zoomed")
	if err != nil {
		t.Fatal(err)
	}
	press(a, '+', '+', '+', '+', '+')
	if footer(a) == want {
		t.Fatalf("fixture: zooming did not change %q", want)
	}
	if err := a.LoadSaveID(info.ID); err != nil {
		t.Fatal(err)
	}
	if got := footer(a); got != want {
		t.Errorf("load over a running game: %q, want %q", got, want)
	}
	b := start() // a fresh process has the new-game opening scale still to use
	if err := b.LoadSaveID(info.ID); err != nil {
		t.Fatal(err)
	}
	if got := footer(b); got != want {
		t.Errorf("load before the first frame: %q, want %q", got, want)
	}
}
