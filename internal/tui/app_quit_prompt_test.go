package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// isQuitCmd reports whether cmd is (or resolves to) the bubbletea
// QuitMsg — i.e. whether Update actually decided to end the program.
func isQuitCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// TestCtrlCRaisesQuitPromptInsteadOfQuitting (#474) — ctrl+c used to
// autosave and quit on the spot. Now it must only arm the quit prompt:
// no autosave write, no tea.Quit, until the player answers.
func TestCtrlCRaisesQuitPromptInsteadOfQuitting(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, cmd := a.Update(keytest.Code('c', tea.ModCtrl))

	if isQuitCmd(cmd) {
		t.Fatal("ctrl+c quit immediately — it must raise the quit prompt instead (#474)")
	}
	if !cardKindUp(a, cardQuit) {
		t.Fatal("ctrl+c did not arm the quit prompt")
	}
	if files := savesDirFiles(t, dir); len(files) != 0 {
		t.Fatalf("ctrl+c wrote to the saves dir before the prompt was answered: %v", files)
	}
}

// TestQuitPromptNoWritesNothing (#474) — [n] at the quit prompt must
// quit writing nothing at all: the saves dir is untouched, before and
// after. The instrument (savesDirFiles) is proven live by
// TestQuitPromptYesWritesAutosave below, which drives the exact same
// prompt to [y] and shows the same check catching the write.
func TestQuitPromptNoWritesNothing(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	before := savesDirFiles(t, dir)

	a.Update(keytest.Code('c', tea.ModCtrl))
	_, cmd := a.Update(keyRunes("n"))

	if !isQuitCmd(cmd) {
		t.Fatal("n did not quit")
	}
	if cardKindUp(a, cardQuit) {
		t.Error("quit card still up after n")
	}
	after := savesDirFiles(t, dir)
	if len(before) != 0 || len(after) != 0 {
		t.Fatalf("saves dir not empty as the test expects: before=%v after=%v", before, after)
	}
}

// TestQuitPromptYesWritesAutosave (#474) — [y] at the same prompt does
// write into the autosave ring. Proves the savesDirFiles check above
// can catch a real write, so its silence in the [n] test is meaningful.
func TestQuitPromptYesWritesAutosave(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	a.Update(keytest.Code('c', tea.ModCtrl))
	_, cmd := a.Update(keyRunes("y"))

	if !isQuitCmd(cmd) {
		t.Fatal("[y] did not quit")
	}
	if cardKindUp(a, cardQuit) {
		t.Error("quit card still up after y")
	}
	files := savesDirFiles(t, dir)
	if len(files) != 1 || files[0] != "autosave-1.json" {
		t.Fatalf("saves dir = %v, want exactly [autosave-1.json]", files)
	}
}

// TestQuitPromptEscReturnsExactlyWhereYouWere (#474) — esc cancels the
// prompt without writing anything and without changing the active
// screen or any world state.
func TestQuitPromptEscReturnsExactlyWhereYouWere(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	wantActive := a.active
	wantPaused := a.world.Clock.Paused

	a.Update(keytest.Code('c', tea.ModCtrl))
	_, cmd := a.Update(keytest.Code(tea.KeyEsc))

	if isQuitCmd(cmd) {
		t.Fatal("esc quit the prompt instead of cancelling it")
	}
	if cardKindUp(a, cardQuit) {
		t.Error("quit card still up after esc")
	}
	if a.active != wantActive {
		t.Errorf("active = %v, want unchanged %v", a.active, wantActive)
	}
	if a.world.Clock.Paused != wantPaused {
		t.Errorf("Clock.Paused = %v, want unchanged %v", a.world.Clock.Paused, wantPaused)
	}
	if files := savesDirFiles(t, dir); len(files) != 0 {
		t.Fatalf("esc wrote to the saves dir: %v", files)
	}
}

// Save and quit on a paused flight saves it, still paused: an earlier guard
// skipped the write and the flight was lost.
func TestQuitPromptYesSavesPausedWorld(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.Update(keyRunes("0"))
	if !a.world.Clock.Paused {
		t.Fatal("setup: 0 did not pause")
	}

	a.Update(keytest.Code('c', tea.ModCtrl))
	_, cmd := a.Update(keyRunes("y"))

	if !isQuitCmd(cmd) {
		t.Fatal("[y] did not quit")
	}
	if files := savesDirFiles(t, dir); len(files) != 1 || files[0] != "autosave-1.json" {
		t.Fatalf("saves dir = %v, want exactly [autosave-1.json]", files)
	}
	w, err := save.LoadID("autosave-1.json")
	if err != nil {
		t.Fatalf("LoadID: %v", err)
	}
	if !w.Clock.Paused {
		t.Error("the save is not paused, the flight was")
	}
}

// TestPersistNowWritesEvenWhenPaused (#474 follow-up) — PersistNow backs
// the serve layer's admin drain-and-restart, which leaves the process
// via os.Exit and gets exactly one chance to write. It must keep
// meaning "write now" and must NOT inherit the on-quit paused-world
// guard added above, or a restart during a paused session would
// silently stop persisting.
func TestPersistNowWritesEvenWhenPaused(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.Clock.Paused = true

	a.PersistNow()

	files := savesDirFiles(t, dir)
	if len(files) != 1 || files[0] != "autosave-1.json" {
		t.Fatalf("PersistNow on a paused world: saves dir = %v, want exactly [autosave-1.json]", files)
	}
}

// TestMenuQuitRowRaisesSameQuitPrompt (#474) — the pause menu's Quit
// row used to run its own plain yes/no confirm ("Quit (autosaves on
// exit)?"). It must now arm the exact same app-level prompt ctrl+c
// does, with no separate confirm step of its own, so there's one
// question and one wording wherever the player leaves from.
func TestMenuQuitRowRaisesSameQuitPrompt(t *testing.T) {
	dir := testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.active = screenMenu

	_, cmd := a.Update(keytest.Runes([]rune{'q'}))

	if isQuitCmd(cmd) {
		t.Fatal("menu q quit immediately instead of arming the prompt")
	}
	if !cardKindUp(a, cardQuit) {
		t.Fatal("menu q did not arm the app-level quit prompt")
	}
	if files := savesDirFiles(t, dir); len(files) != 0 {
		t.Fatalf("menu q wrote to the saves dir before the prompt was answered: %v", files)
	}

	// The same y/n/esc handling answers it — y from here writes.
	_, cmd = a.Update(keyRunes("y"))
	if !isQuitCmd(cmd) {
		t.Fatal("y at the menu-raised prompt did not quit")
	}
	files := savesDirFiles(t, dir)
	if len(files) != 1 || files[0] != "autosave-1.json" {
		t.Fatalf("saves dir = %v, want exactly [autosave-1.json]", files)
	}
}

// TestGuestQuitPromptHasNoDecline (#474) — a guest session can't offer
// [n]: persistMiddleware writes SavePlayer on session unwind no matter
// how the App exits, so declining would be a lie. [n] must be a no-op
// (prompt stays armed, no quit); [y] is the only key that actually
// ends the session, and it goes through the guest sink, not the local
// autosave ring.
func TestGuestQuitPromptHasNoDecline(t *testing.T) {
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var wrote bool
	a.guestSave = func(*sim.World) error { wrote = true; return nil }

	a.Update(keytest.Code('c', tea.ModCtrl))
	_, cmd := a.Update(keytest.Runes([]rune{'n'}))

	if isQuitCmd(cmd) {
		t.Fatal("[n] quit a guest session — it must have no decline")
	}
	if !cardKindUp(a, cardQuit) {
		t.Fatal("[n] disarmed the guest quit prompt — it should be a no-op, prompt stays up")
	}
	if wrote {
		t.Fatal("[n] wrote through the guest sink")
	}

	_, cmd = a.Update(keyRunes("y"))
	if !isQuitCmd(cmd) {
		t.Fatal("[y] did not quit the guest session")
	}
	if !wrote {
		t.Fatal("[y] did not write through the guest sink")
	}
}

// Save and quit that cannot write keeps the game open and says why. A guest
// leaves all the same: their card has no way to quit without saving.
func TestSaveAndQuitStaysWhenTheWriteFails(t *testing.T) {
	for _, guest := range []bool{false, true} {
		testStateDirs(t)
		a, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		if guest {
			a.guestSave = func(*sim.World) error { return os.ErrPermission }
		} else {
			dir := mustSavesDir(t)
			if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir, []byte("in the way"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		a.Update(keytest.Code('c', tea.ModCtrl))
		_, cmd := a.Update(keyRunes("y"))
		if said := strings.Contains(a.statusMsg, "autosave failed"); isQuitCmd(cmd) != guest || said == guest {
			t.Errorf("guest %v: quit %v, status %q", guest, isQuitCmd(cmd), a.statusMsg)
		}
	}
}

// The planner's hold is not a pause: quitting from it, from help over it or
// from the boss shell over it saves a running flight.
func TestSaveAndQuitFromThePlannerSavesARunningFlight(t *testing.T) {
	for _, over := range []string{"", "F1", "`"} {
		testStateDirs(t)
		a, err := New(nil)
		if err != nil {
			t.Fatal(err)
		}
		a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
		a.Update(keyRunes("m"))
		if a.active != screenManeuver || !a.world.Clock.Paused {
			t.Fatalf("setup: m left screen %v paused %v", a.active, a.world.Clock.Paused)
		}
		switch over {
		case "F1":
			a.Update(keytest.Code(tea.KeyF1))
		case "`":
			a.Update(keyRunes(over))
		}
		a.Update(keytest.Code('c', tea.ModCtrl))
		a.Update(keyRunes("y"))
		w, err := save.LoadID("autosave-1.json")
		if err != nil {
			t.Fatal(err)
		}
		if w.Clock.Paused {
			t.Errorf("over the planner %q: the save is paused", over)
		}
	}
}

// Under QWERTZ a card answers the letter it shows: the key that types y, not
// the one at y's QWERTY place.
func TestQuitCardAnswersTheTypedLetterUnderQWERTZ(t *testing.T) {
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.layout = keylayout.QWERTZ
	a.Update(keytest.Code('c', tea.ModCtrl))
	if _, cmd := a.Update(keyRunes("z")); isQuitCmd(cmd) || !cardKindUp(a, cardQuit) {
		t.Error("z answered the card")
	}
	if _, cmd := a.Update(keyRunes("y")); !isQuitCmd(cmd) {
		t.Error("y did not save and quit")
	}
}

// Neither save on the quit card holds the VAB's edits, so the card says they
// go, from the VAB and from F1 over it, and only then.
func TestQuitCardNamesUnsavedVABEdits(t *testing.T) {
	a := helpTestApp(t)
	press(a, "esc")
	press(a, "b")
	says := func() bool {
		a.Update(keytest.Code('c', tea.ModCtrl))
		v := ansi.Strip(a.View().Content)
		s := strings.Contains(v, "discards the unsaved VAB edits")
		if s != strings.Contains(v, "▸ Back") {
			t.Errorf("edits to lose %v, but the card opens elsewhere:\n%s", s, v)
		}
		press(a, "esc")
		return s
	}
	if says() {
		t.Error("an empty VAB has nothing to lose")
	}
	press(a, "right")
	if !says() {
		t.Error("the quit card does not say the VAB edits go")
	}
	a.Update(keytest.Code(tea.KeyF1))
	if a.active != screenHelp || !says() {
		t.Error("nor from F1 over the VAB")
	}
	press(a, "esc")
	press(a, "`")
	if a.active != screenBoss || !says() {
		t.Error("nor from the boss key over the VAB")
	}
	a.Update(keytest.Code('d', tea.ModCtrl))
	a.layout = keylayout.QWERTZ // the VAB's card answers the typed letter too
	press(a, "esc")
	press(a, "y")
	if a.active == screenVAB || says() {
		t.Error("still said after leaving the VAB")
	}
}
