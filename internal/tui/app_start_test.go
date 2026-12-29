package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
	"github.com/jasonfen/terminal-space-program/internal/tui/screens"
)

// flownAutosave writes an autosave that is unmistakably not a fresh game.
func flownAutosave(t *testing.T) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Clock.SimTime = w.Clock.SimTime.Add(5 * time.Hour)
	if err := save.WriteAutosave(w); err != nil {
		t.Fatal(err)
	}
	return w
}

// autosaveBytes is every autosave slot on disk, by name.
func autosaveBytes(t *testing.T) map[string]string {
	t.Helper()
	dir, err := save.SavesDir()
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	paths, _ := filepath.Glob(filepath.Join(dir, "autosave*"))
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		m[filepath.Base(p)] = string(b)
	}
	return m
}

func startApp(t *testing.T) *App {
	t.Helper()
	a, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	a.ShowStartMenu()
	return a
}

func startScreen(a *App) string { return stripANSIForTest(a.View().Content) }

// startRow moves the start menu's cursor onto the row with this label and
// presses enter.
func startRow(t *testing.T, a *App, label string) tea.Cmd {
	t.Helper()
	for range 12 {
		if strings.Contains(startScreen(a), "▸ "+label) {
			_, cmd := a.Update(keytest.Code(tea.KeyEnter))
			return cmd
		}
		a.Update(keytest.Code(tea.KeyDown))
	}
	t.Fatalf("no %q row:\n%s", label, startScreen(a))
	return nil
}

// ADR 0082: with no flight begun nothing writes an autosave. Every row is
// opened and closed, the timer is run far past its interval, the other write
// doors are tried, and the game quits: the slots are byte-identical.
func TestStartMenuNeverWritesAnAutosave(t *testing.T) {
	testStateDirs(t)
	flownAutosave(t)
	before := autosaveBytes(t)
	if len(before) == 0 {
		t.Fatal("setup: no autosave")
	}
	a := startApp(t)
	held := a.world.Clock.SimTime
	now := time.Now()
	tick := func() {
		for range 3 {
			now = now.Add(time.Hour)
			a.Update(sim.TickMsg(now))
		}
	}
	tick()
	for _, row := range []string{"Load a game", "Multiplayer", "Build a vessel", "Settings", "Help"} {
		startRow(t, a, row)
		if a.active == screenStart {
			t.Fatalf("%s did not open", row)
		}
		tick()
		a.Update(keytest.Code(tea.KeyF5))
		a.Update(keytest.Code(tea.KeyF9))
		a.Update(keytest.Code(tea.KeyEsc))
		if a.active != screenStart {
			t.Fatalf("esc from %s landed on screen %v", row, a.active)
		}
		if !strings.Contains(startScreen(a), "▸ "+row) {
			t.Errorf("esc from %s moved the cursor:\n%s", row, startScreen(a))
		}
	}
	if err := a.PersistNow(); err != nil { // the host's admin and dock doors
		t.Fatal(err)
	}
	a.Update(keytest.Code(tea.KeyF5))
	a.Update(keyRunes("`")) // boss key and back
	a.Update(keytest.Code(tea.KeyEsc))
	// ctrl+c, "save and quit".
	a.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if _, cmd := a.Update(keyRunes("y")); cmd == nil {
		t.Fatal("y on the quit card did not quit")
	}
	if !a.world.Clock.SimTime.Equal(held) {
		t.Error("the World ticked behind the start menu")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(mustSavesDir(t)), "saves", save.QuicksaveID+".json")); err == nil {
		t.Error("F5 behind the start menu wrote a quicksave")
	}
	if after := autosaveBytes(t); !reflect.DeepEqual(before, after) {
		t.Errorf("autosaves changed: %d slots before, %d after", len(before), len(after))
	}

	// The Quit row, q and ctrl+c quit at once, asking and writing nothing.
	for _, quit := range []func(*App) tea.Cmd{
		func(a *App) tea.Cmd { return startRow(t, a, "Quit") },
		func(a *App) tea.Cmd { _, cmd := a.Update(keyRunes("q")); return cmd },
		func(a *App) tea.Cmd { _, cmd := a.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}); return cmd },
	} {
		a := startApp(t)
		if cmd := quit(a); cmd == nil || a.card != nil {
			t.Fatalf("Quit did not quit at once (card %v)", a.card)
		}
		if after := autosaveBytes(t); !reflect.DeepEqual(before, after) {
			t.Error("quitting wrote an autosave")
		}
	}
}

func mustSavesDir(t *testing.T) string {
	t.Helper()
	d, err := save.SavesDir()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Continue shows only for an autosave that loads, and loads that one.
func TestStartMenuContinue(t *testing.T) {
	testStateDirs(t)
	a := startApp(t)
	if out := startScreen(a); strings.Contains(out, "Continue") || !strings.Contains(out, "▸ New flight") {
		t.Fatalf("no autosave: want no Continue and the cursor on New flight:\n%s", out)
	}
	dir := mustSavesDir(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "autosave-2.json")
	if err := os.WriteFile(bad, []byte("not a save"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := startScreen(startApp(t)); strings.Contains(out, "Continue") {
		t.Fatalf("an autosave that will not load offers Continue:\n%s", out)
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	saved := flownAutosave(t)
	a = startApp(t)
	out := startScreen(a)
	for _, want := range []string{"▸ Continue", "Apollo TLI-1, saved ", "1 save", "Apollo TLI, 500 km over the Earth", "[↑/↓] move · [enter] choose"} {
		if !strings.Contains(out, want) {
			t.Errorf("start menu lacks %q:\n%s", want, out)
		}
	}
	a.Update(keytest.Code(tea.KeyEnter))
	if a.active != screenOrbit || !a.world.Clock.SimTime.Equal(saved.Clock.SimTime) || a.world.Clock.Paused {
		t.Fatalf("Continue: screen %v, clock %v paused %v", a.active, a.world.Clock.SimTime, a.world.Clock.Paused)
	}
}

// Load a game from the start menu lands on the map, clock running.
func TestStartMenuLoadLandsOnTheMap(t *testing.T) {
	testStateDirs(t)
	saved := flownAutosave(t)
	a := startApp(t)
	startRow(t, a, "Load a game")
	a.Update(keytest.Code(tea.KeyEnter))
	a.Update(keyRunes("y"))
	a.Update(keyRunes("y"))
	if a.active != screenOrbit || a.atStart || !a.world.Clock.SimTime.Equal(saved.Clock.SimTime) || a.world.Clock.Paused {
		t.Fatalf("load: screen %v atStart %v clock %v paused %v", a.active, a.atStart, a.world.Clock.SimTime, a.world.Clock.Paused)
	}
}

// Hosting from the start menu first begins Continue's flight, so the host
// never reports or autosaves a World nobody is flying.
func TestHostingFromTheStartMenuContinuesFirst(t *testing.T) {
	testStateDirs(t)
	saved := flownAutosave(t)
	a := startApp(t)
	a.SetHostPort(2222) // survives the flight hosting begins
	startRow(t, a, "Multiplayer")
	if out := stripANSIForTest(a.View().Content); !strings.Contains(out, "port 2222") {
		t.Errorf("page does not name the hosting port:\n%s", out)
	}
	_, cmd := a.Update(keyRunes("h"))
	if cmd == nil {
		t.Fatal("h sent no host request")
	}
	if msg, ok := cmd().(screens.SessionHostMsg); !ok || !msg.Start {
		t.Fatalf("h sent %#v", cmd())
	}
	if a.atStart || a.active != screenSession || !a.world.Clock.SimTime.Equal(saved.Clock.SimTime) {
		t.Fatalf("atStart %v screen %v clock %v", a.atStart, a.active, a.world.Clock.SimTime)
	}
	if a.session.Port != 2222 {
		t.Errorf("starting the flight lost the hosting port: %d", a.session.Port)
	}
	a.Update(keytest.Code(tea.KeyEsc))
	if a.active != screenOrbit {
		t.Errorf("esc after hosting landed on %v, want the map", a.active)
	}
}

// Main menu autosaves the flight as flown, Continue returns to that very
// flight, and New flight carries nothing over from it.
func TestMainMenuThenContinueThenNewFlight(t *testing.T) {
	testStateDirs(t)
	a := startApp(t)
	a.SetHostPort(2222) // the seat's, so New flight keeps it
	startRow(t, a, "New flight")
	if a.session.Port != 2222 {
		t.Errorf("New flight lost the hosting port: %d", a.session.Port)
	}
	if a.atStart || a.active != screenOrbit || !a.world.Clock.SimTime.Equal(sim.FreshGameStart) || a.world.Clock.Paused {
		t.Fatalf("New flight: screen %v clock %v", a.active, a.world.Clock.SimTime)
	}
	fresh := a.world
	now := time.Now()
	a.Update(sim.TickMsg(now))
	// Dirty the flight and the App.
	a.world.Clock.SimTime = a.world.Clock.SimTime.Add(48 * time.Hour)
	a.world.Missions[0].Status = 2
	a.selectedBody, a.lastAscentKm, a.lastRaiseKm = 2, 200, 300
	a.lapCov["earth"] = &sim.CoverageLap{}
	a.orbitView.SetDeclutter(true)
	flown := a.world
	at := flown.Clock.SimTime

	a.Update(keytest.Code(tea.KeyEsc))
	a.Update(keytest.Code(tea.KeyUp)) // from Save your game to Main menu
	a.Update(keytest.Code(tea.KeyEnter))
	if a.active != screenStart || a.menuHeld || flown.Clock.Paused {
		t.Fatalf("Main menu: screen %v held %v paused %v", a.active, a.menuHeld, flown.Clock.Paused)
	}
	infos, err := save.List()
	if err != nil || len(infos) != 1 {
		t.Fatalf("Main menu wrote %d saves (%v)", len(infos), err)
	}
	if w, err := save.LoadID(infos[0].ID); err != nil || !w.Clock.SimTime.Equal(at) || w.Clock.Paused {
		t.Fatalf("the autosave is not the flight as flown: %v", err)
	}
	a.Update(sim.TickMsg(now.Add(time.Hour)))
	startRow(t, a, "Continue")
	if a.world != flown || a.active != screenOrbit || !a.world.Clock.SimTime.Equal(at) {
		t.Fatal("Continue did not return to the flight as it was")
	}

	a.Update(keytest.Code(tea.KeyEsc))
	a.Update(keyRunes("e")) // Main menu
	left := autosaveBytes(t)
	startRow(t, a, "New flight")
	w := a.world
	if w == flown || w == fresh {
		t.Fatal("New flight reused a World")
	}
	if !w.Clock.SimTime.Equal(sim.FreshGameStart) || w.Clock.Paused || w.Clock.WarpIdx != 0 || w.ViewMode != sim.ViewRight {
		t.Errorf("clock or view carried over: %v paused=%v warp=%d view=%v", w.Clock.SimTime, w.Clock.Paused, w.Clock.WarpIdx, w.ViewMode)
	}
	blank, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w.Missions, blank.world.Missions) {
		t.Error("mission progress carried over")
	}
	if a.selectedBody != 0 || a.lastAscentKm != 0 || a.lastRaiseKm != 0 || len(a.lapCov) != 0 ||
		a.orbitView.Declutter() || !a.lastAutosave.IsZero() || a.width != 140 {
		t.Errorf("App state carried over: body %d km %v/%v cov %d declutter %v width %d",
			a.selectedBody, a.lastAscentKm, a.lastRaiseKm, len(a.lapCov), a.orbitView.Declutter(), a.width)
	}
	// The first tick after the menu arms the timer; it does not fire at once.
	a.Update(sim.TickMsg(now.Add(3 * time.Hour)))
	if !reflect.DeepEqual(left, autosaveBytes(t)) {
		t.Error("New flight autosaved on its first tick")
	}
	// The flight log is the Flight Recording: a new game gets its own folder.
	if flown.GameFolder == "" || a.world.GameFolder == "" || a.world.GameFolder == flown.GameFolder {
		t.Errorf("flight log folder carried over: %q then %q", flown.GameFolder, a.world.GameFolder)
	}
}

// A flight paused with 0 is saved too, still paused: New flight comes next and
// would lose it.
func TestMainMenuSavesAPausedFlight(t *testing.T) {
	testStateDirs(t)
	a := startApp(t)
	startRow(t, a, "New flight")
	a.world.Clock.Paused = true
	a.world.Clock.SimTime = a.world.Clock.SimTime.Add(48 * time.Hour)
	at := a.world.Clock.SimTime
	a.Update(keytest.Code(tea.KeyEsc))
	a.applyMenuAction(screens.MenuActionMainMenu)
	infos, err := save.List()
	if err != nil || len(infos) != 1 {
		t.Fatalf("Main menu wrote %d saves (%v), want 1", len(infos), err)
	}
	if w, err := save.LoadID(infos[0].ID); err != nil || !w.Clock.SimTime.Equal(at) || !w.Clock.Paused {
		t.Fatalf("the autosave is not the paused flight: %v", err)
	}
}

// A Main menu autosave that fails keeps the pause menu up and says so.
func TestMainMenuStaysWhenTheAutosaveFails(t *testing.T) {
	testStateDirs(t)
	a := startApp(t)
	startRow(t, a, "New flight")
	dir := mustSavesDir(t)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("in the way"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Update(keytest.Code(tea.KeyEsc))
	a.applyMenuAction(screens.MenuActionMainMenu)
	if a.active != screenMenu || a.atStart || !strings.Contains(a.statusMsg, "autosave failed") {
		t.Fatalf("screen %v atStart %v status %q", a.active, a.atStart, a.statusMsg)
	}
}

// No Main menu row for an SSH guest or a host.
func TestMainMenuRowHiddenForGuestAndHost(t *testing.T) {
	testStateDirs(t)
	for name, seat := range map[string]func(*App){
		"solo":  func(*App) {},
		"guest": func(a *App) { a.SetGuestPersistence(func(*sim.World) error { return nil }) },
		"host":  func(a *App) { a.SetOnPersisted(func(*sim.World) {}) },
	} {
		a := newChromeApp(t, 140, 40)
		seat(a)
		a.Update(keytest.Code(tea.KeyEsc))
		if got := strings.Contains(startScreen(a), "Main menu"); got != (name == "solo") {
			t.Errorf("%s: Main menu row shown = %v", name, got)
		}
		a.applyMenuAction(screens.MenuActionMainMenu)
		if (a.active == screenStart) != (name == "solo") {
			t.Errorf("%s: Main menu action landed on %v", name, a.active)
		}
	}
	// Hosting begun from the menu: the row is gone when you come back to it.
	a := newChromeApp(t, 140, 40)
	a.Update(keytest.Code(tea.KeyEsc))
	a.Update(keyRunes("O"))
	a.SetOnPersisted(func(*sim.World) {})
	a.Update(keytest.Code(tea.KeyEsc))
	if a.active != screenMenu || strings.Contains(startScreen(a), "Main menu") {
		t.Errorf("back from hosting: screen %v, Main menu still offered:\n%s", a.active, startScreen(a))
	}
}

// The pause menu's n / m / o open what the flight keys open, and leaving them
// for the map gives the clock back.
func TestPauseMenuOpensVesselMissionsMultiplayer(t *testing.T) {
	testStateDirs(t)
	a := newChromeApp(t, 140, 40)
	for key, want := range map[string]screenID{"n": screenSpawn, "m": screenMissions, "o": screenSession} {
		a.Update(keytest.Code(tea.KeyEsc))
		a.Update(keyRunes(key))
		if a.active != want {
			t.Fatalf("%s opened %v, want %v", key, a.active, want)
		}
		a.Update(keytest.Code(tea.KeyEsc))
		if a.active != screenMenu {
			t.Fatalf("esc after %s: %v, want the pause menu", key, a.active)
		}
		a.Update(keytest.Code(tea.KeyEsc))
	}
	a.Update(keytest.Code(tea.KeyEsc))
	a.Update(keyRunes("m"))
	a.Update(keytest.Code(tea.KeyF5)) // on a held page: saved as flown
	if w, err := save.LoadID(save.QuicksaveID); err != nil || w.Clock.Paused {
		t.Fatalf("F5 on Missions saved a held clock: %v", err)
	}
	a.Update(keytest.Code(tea.KeyEsc))
	a.Update(keytest.Code(tea.KeyEsc))
	a.Update(keytest.Code(tea.KeyEsc))
	a.Update(keyRunes("n"))
	n := len(a.world.Crafts)
	a.Update(keytest.Code(tea.KeyEnter))
	a.Update(keytest.Code(tea.KeyEnter))
	if a.active != screenOrbit || len(a.world.Crafts) != n+1 || a.world.Clock.Paused || a.menuHeld {
		t.Fatalf("spawn from the menu: screen %v vessels %d paused %v", a.active, len(a.world.Crafts), a.world.Clock.Paused)
	}
}

// Every value steps both ways from Settings and is still set after a restart.
func TestSettingsStepBothWaysAndPersist(t *testing.T) {
	testStateDirs(t)
	a := newChromeApp(t, 140, 40)
	a.settingsScreen.Reset()
	a.active = screenSettings
	read := func() []any {
		s, _ := settings.Load()
		out := []any{s.LookMode(), s.GroundMode(), s.EmptyReadingsMode()}
		for _, c := range settings.AllChips {
			out = append(out, [2]bool{s.ChipEnabled(c), c == settings.ChipCoverageNow && s.CoverageLap})
		}
		return append(out, s.TutorialOn(), s.ChallengesEnabled, s.AutosaveIntervalMinutes(), s.RecordingWindow(), s.KeyboardLayout)
	}
	sections := []int{3, len(settings.AllChips), 2, 2, 1}
	// The defaults, spelled out so an unwritten file compares equal to them.
	a.Update(keytest.Code(tea.KeyRight))
	a.Update(keytest.Code(tea.KeyLeft))
	i := 0
	for sec, rows := range sections {
		for row := range rows {
			start := read()
			a.Update(keytest.Code(tea.KeyRight))
			fwd := read()
			if fwd[i] == start[i] {
				t.Errorf("section %d row %d: → changed nothing (%v)", sec, row, start[i])
			}
			a.Update(keytest.Code(tea.KeyLeft))
			if back := read(); back[i] != start[i] && sec != 4 {
				t.Errorf("section %d row %d: ← after → = %v, want %v", sec, row, back[i], start[i])
			}
			a.Update(keytest.Code(tea.KeyLeft)) // one step back from the start
			a.Update(keytest.Code(tea.KeyRight))
			if got := read(); got[i] != start[i] && sec != 4 {
				t.Errorf("section %d row %d: → after ← = %v, want %v", sec, row, got[i], start[i])
			}
			a.Update(keytest.Space()) // leave it changed for the restart
			if read()[i] == start[i] {
				t.Errorf("section %d row %d: space changed nothing", sec, row)
			}
			a.Update(keytest.Code(tea.KeyDown))
			i++
		}
		a.Update(keytest.Code(tea.KeyTab))
	}
	b, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := read()
	s := b.orbitView.Settings()
	if s.LookMode() != want[0] || s.GroundMode() != want[1] || s.EmptyReadingsMode() != want[2] || string(b.layout) != want[len(want)-1] {
		t.Errorf("restart lost settings: %v %v %v %v", s.LookMode(), s.GroundMode(), s.EmptyReadingsMode(), b.layout)
	}
}

// Every start menu row has a letter, shown beside it, that does what enter on
// the row does; the ones the pause menu shares are the same letters.
func TestStartMenuLetters(t *testing.T) {
	testStateDirs(t)
	flownAutosave(t)
	for _, c := range []struct {
		key, label string
		screen     screenID
	}{
		{"c", "Continue", screenOrbit}, {"n", "New flight", screenOrbit}, {"l", "Load a game", screenSaves},
		{"O", "Multiplayer", screenSession}, {"b", "Build a vessel", screenVAB}, {"t", "Settings", screenSettings},
		{"h", "Help", screenHelp},
	} {
		a := startApp(t)
		row := ""
		for _, ln := range strings.Split(startScreen(a), "\n") {
			if strings.Contains(ln, c.label) {
				row = ln
			}
		}
		if f := strings.Fields(strings.SplitN(row+" ", c.label, 2)[1]); len(f) == 0 || f[0] != c.key {
			t.Errorf("%s: row %q does not show %q beside it", c.label, row, c.key)
		}
		if a.Update(keyRunes(c.key)); a.active != c.screen {
			t.Errorf("%s opened screen %v, want %v", c.key, a.active, c.screen)
		}
		if out := startScreen(a); c.key == "h" && !strings.Contains(out, "Your first flight") {
			t.Errorf("Help did not open the index:\n%s", out)
		}
	}
	if _, cmd := startApp(t).Update(keyRunes("q")); cmd == nil {
		t.Error("q did not quit")
	}
}
