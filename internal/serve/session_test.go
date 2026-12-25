package serve

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// ansiRE strips CSI, OSC, charset-select, and lone Fe escape sequences
// so tests can assert on the plain text of rendered frames.
var ansiRE = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|\([AB012]|[@-Z\\-_])`)

func stripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

// Two session apps in one process are fully independent Worlds:
// warping one leaves the other's clock untouched. This is the headless
// base of the S1 acceptance — the ssh smoke test drives the same
// divergence through real connections.
func TestSessionsRunIndependentWorlds(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())

	newApp := func() tea.Model {
		t.Helper()
		m, _, err := newSessionApp()
		if err != nil {
			t.Fatalf("newSessionApp: %v", err)
		}
		return m
	}
	a, b := newApp(), newApp()
	if a == b {
		t.Fatal("expected distinct models per session")
	}

	size := tea.WindowSizeMsg{Width: 140, Height: 45}
	a, _ = a.Update(size)
	b, _ = b.Update(size)

	// One warp-up on A only, then tick both.
	a, _ = a.Update(keytest.Runes([]rune{'.'}))
	now := time.Now()
	a, _ = a.Update(sim.TickMsg(now))
	b, _ = b.Update(sim.TickMsg(now))

	av, bv := stripANSI(a.View()), stripANSI(b.View())
	if !strings.Contains(av, "warp 10x") {
		t.Errorf("session A: expected 'warp 10x' in frame after WarpUp, got clock chip:\n%s", firstLines(av, 3))
	}
	if strings.Contains(bv, "warp 10x") {
		t.Errorf("session B: warp leaked across sessions:\n%s", firstLines(bv, 3))
	}
	if !strings.Contains(bv, "warp 1x") {
		t.Errorf("session B: expected untouched 'warp 1x' chip:\n%s", firstLines(bv, 3))
	}
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// newSessionApp is the S1-era ephemeral factory, kept for the
// headless World-independence test.
func newSessionApp() (tea.Model, []tea.ProgramOption, error) {
	app, err := tui.New(nil)
	if err != nil {
		return nil, nil, err
	}
	return app, []tea.ProgramOption{tea.WithAltScreen(), tea.WithMouseAllMotion()}, nil
}

// ADR 0072 decision 6: a guest's F8 look lives on their roster row. It
// changes neither another seat nor the host's settings.json, survives a
// reconnect, and a guest never inherits the host's own look.
func TestGuestLookLivesOnTheRosterRow(t *testing.T) {
	const a, b = "SHA256:ann", "SHA256:bob"
	dir := t.TempDir()
	srv := serverOver(t, dir)
	enrollDirect(t, srv, a, "ann")
	enrollDirect(t, srv, b, "bob")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hostSet := settings.Settings{}
	hostSet.SetLook(settings.LookSolidFine)
	if err := settings.Save(hostSet); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(settings.Path())

	annApp, err := srv.newGuestApp(a)
	if err != nil {
		t.Fatal(err)
	}
	bobApp, err := srv.newGuestApp(b)
	if err != nil {
		t.Fatal(err)
	}
	if annApp.Look() != settings.LookDots {
		t.Fatalf("guest inherited the host's look: %q", annApp.Look())
	}
	annApp.Update(keytest.Code(tea.KeyF8))
	if annApp.Look() != settings.LookSolidCoarse {
		t.Fatalf("ann's F8: look %q", annApp.Look())
	}
	if bobApp.Look() != settings.LookDots {
		t.Error("bob's look moved with ann's F8")
	}
	if after, _ := os.ReadFile(settings.Path()); string(after) != string(before) {
		t.Error("a guest's F8 changed the host's settings.json")
	}
	if p, _ := srv.store.FindPlayer(b); p.Look != "" {
		t.Errorf("bob's roster row got a look: %q", p.Look)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil || !strings.Contains(string(raw), `"look": "solid-coarse"`) {
		t.Errorf("roster file on disk lacks ann's look (err %v)", err)
	}
	again, err := srv.newGuestApp(a)
	if err != nil {
		t.Fatal(err)
	}
	if again.Look() != settings.LookSolidCoarse {
		t.Errorf("ann's look after reconnect = %q, want solid-coarse", again.Look())
	}
	// F6's ground choice lives on the row the same way (ADR 0080 decision 9).
	again.Update(keytest.Code(tea.KeyF6))
	if p, _ := srv.store.FindPlayer(a); p.Ground != string(settings.GroundRelief) {
		t.Errorf("ann's roster ground = %q, want relief", p.Ground)
	}
	if p, _ := srv.store.FindPlayer(b); p.Ground != "" {
		t.Errorf("bob's roster row got a ground: %q", p.Ground)
	}
	third, err := srv.newGuestApp(a)
	if err != nil {
		t.Fatal(err)
	}
	if g := third.Ground(); g != settings.GroundRelief {
		t.Errorf("ann's ground after reconnect = %q, want relief", g)
	}
	if after, _ := os.ReadFile(settings.Path()); string(after) != string(before) {
		t.Error("a guest's F6 changed the host's settings.json")
	}
}

// #1071: a first-time joiner (no roster row yet) is still a guest seat: it
// starts on dots, not the host's look, and its F8 never reaches the host's
// settings.json. Red when serve calls SetGuestLook only for an enrolled row.
func TestFirstTimeJoinerGetsAGuestLook(t *testing.T) {
	srv := serverOver(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hostSet := settings.Settings{}
	hostSet.SetLook(settings.LookSolidFine)
	if err := settings.Save(hostSet); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(settings.Path())
	app, err := srv.newGuestApp("SHA256:newcomer")
	if err != nil {
		t.Fatal(err)
	}
	if app.Look() != settings.LookDots {
		t.Fatalf("first-time joiner inherited the host's look: %q", app.Look())
	}
	app.Update(keytest.Code(tea.KeyF8))
	if app.Look() != settings.LookSolidCoarse {
		t.Errorf("joiner's F8: look %q, want solid-coarse", app.Look())
	}
	if after, _ := os.ReadFile(settings.Path()); string(after) != string(before) {
		t.Error("a first-time joiner's F8 changed the host's settings.json")
	}
}

// A guest's in-session toggles (F3 marks card, Missions 1) and a guest's F8
// followed by them must not rewrite the host's settings.json (review A1/P1).
func TestGuestToggleNeverWritesHostSettings(t *testing.T) {
	cases := map[string][]tea.KeyMsg{
		"F3 space":    {keytest.Code(tea.KeyF3), keytest.Space()},
		"M 1":         {keytest.Runes([]rune("M")), keytest.Runes([]rune("1"))},
		"F8 F3 space": {keytest.Code(tea.KeyF8), keytest.Code(tea.KeyF3), keytest.Space()},
	}
	for name, keys := range cases {
		t.Run(name, func(t *testing.T) {
			const a = "SHA256:ann"
			srv := serverOver(t, t.TempDir())
			enrollDirect(t, srv, a, "ann")
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			hostSet := settings.Settings{}
			hostSet.SetLook(settings.LookSolidFine)
			if err := settings.Save(hostSet); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(settings.Path())
			app, err := srv.newGuestApp(a)
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range keys {
				app.Update(k)
			}
			if after, _ := os.ReadFile(settings.Path()); string(after) != string(before) {
				t.Errorf("host settings.json changed:\n%s\nwas:\n%s", after, before)
			}
		})
	}
}
