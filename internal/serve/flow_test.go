package serve

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/sessiondir"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

const testFP = "SHA256:flowtest"

func newFlowFixture(t *testing.T) (*sessiondir.Store, tea.Model) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	store, err := sessiondir.Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	game, _, err := newSessionApp()
	if err != nil {
		t.Fatalf("newSessionApp: %v", err)
	}
	return store, newGuestFlow(store, testFP, game, nil)
}

func typeString(m tea.Model, s string) tea.Model {
	for _, r := range s {
		m, _ = m.Update(keytest.Runes([]rune{r}))
	}
	return m
}

func pressEnter(m tea.Model) tea.Model {
	m, _ = m.Update(keytest.Code(tea.KeyEnter))
	return m
}

// The flow opens on the calibration card; declining shows the font
// help and the next key disconnects.
func TestFlowCardDecline(t *testing.T) {
	_, m := newFlowFixture(t)
	out := stripANSI(m.View().Content)
	if !strings.Contains(out, "connection check") || !strings.Contains(out, "[y/n]") || !strings.Contains(out, "F8") {
		t.Fatalf("expected the calibration card first, naming F8, got:\n%s", out)
	}
	m = typeString(m, "n")
	if out := stripANSI(m.View().Content); !strings.Contains(out, "braille glyphs") {
		t.Fatalf("expected font/TERM help after decline, got:\n%s", out)
	}
	_, cmd := m.Update(keytest.Runes([]rune{'x'}))
	if cmd == nil {
		t.Fatal("expected quit after any key on the help text")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("expected tea.QuitMsg, got %T", cmd())
	}
}

// Full happy path: card → code (case/dash-insensitive) → prefilled
// handle, edited → game running with the enrolled identity.
func TestFlowEnrollHappyPath(t *testing.T) {
	store, m := newFlowFixture(t)
	inv, err := store.MintInvite("dave")
	if err != nil {
		t.Fatalf("MintInvite: %v", err)
	}

	m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m = typeString(m, "y")
	if out := stripANSI(m.View().Content); !strings.Contains(out, "invite code:") {
		t.Fatalf("expected code prompt after card accept, got:\n%s", out)
	}

	m = typeString(m, strings.ToLower(strings.ReplaceAll(inv.Code, "-", "")))
	m = pressEnter(m)
	out := stripANSI(m.View().Content)
	if !strings.Contains(out, "your handle:") || !strings.Contains(out, "dave") {
		t.Fatalf("expected prefilled handle prompt, got:\n%s", out)
	}

	// Edit "dave" → "david" (backspace the e, append id) and join.
	m, _ = m.Update(keytest.Code(tea.KeyBackspace))
	m = typeString(m, "id")
	m = pressEnter(m)

	m, _ = m.Update(sim.TickMsg(time.Now()))
	if out := stripANSI(m.View().Content); !strings.Contains(out, "warp 1x") {
		t.Fatalf("expected the game after enroll, got:\n%s", firstLines(out, 3))
	}
	p, err := store.FindPlayer(testFP)
	if err != nil || p.Handle != "david" {
		t.Errorf("FindPlayer = %+v, %v; want handle david", p, err)
	}
	if _, err := store.Peek(inv.Code); err == nil {
		t.Error("invite code survived enrollment; want one-time")
	}
}

// A bogus code keeps the player on the prompt with a clear error.
func TestFlowBadCode(t *testing.T) {
	_, m := newFlowFixture(t)
	m = typeString(m, "y")
	m = typeString(m, "XXXX-XXXX")
	m = pressEnter(m)
	out := stripANSI(m.View().Content)
	if !strings.Contains(out, "unknown or already-used code") {
		t.Fatalf("expected code error, got:\n%s", out)
	}
	if !strings.Contains(out, "invite code:") {
		t.Error("player fell out of the code prompt on a bad code")
	}
}

// #332: a handle collision at the commit step must bounce the guest
// back to the HANDLE prompt (with the invite still unconsumed), not
// the invite-code prompt carrying a message about their handle. The
// player can then just edit the handle and retry with the same code.
func TestFlowHandleCollisionReturnsToHandlePrompt(t *testing.T) {
	store, m := newFlowFixture(t)
	// Seed a roster row occupying "gern" directly (an already-enrolled
	// player), then hand our guest an unrelated invite so their
	// pre-bound handle doesn't itself collide.
	seedInv, err := store.MintInvite("gern")
	if err != nil {
		t.Fatalf("MintInvite gern: %v", err)
	}
	if _, err := store.Enroll(seedInv.Code, "SHA256:seed", "gern"); err != nil {
		t.Fatalf("seed Enroll: %v", err)
	}
	inv, err := store.MintInvite("dave")
	if err != nil {
		t.Fatalf("MintInvite dave: %v", err)
	}

	m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m = typeString(m, "y")
	m = typeString(m, inv.Code)
	m = pressEnter(m)
	if out := stripANSI(m.View().Content); !strings.Contains(out, "your handle:") {
		t.Fatalf("expected the prefilled handle prompt, got:\n%s", out)
	}

	// Clear the prefilled "dave" and type a handle that collides
	// (case-insensitively) with the already-enrolled "gern".
	for i := 0; i < 10; i++ {
		m, _ = m.Update(keytest.Code(tea.KeyBackspace))
	}
	m = typeString(m, "GERN")
	m = pressEnter(m)

	out := stripANSI(m.View().Content)
	if !strings.Contains(out, "your handle:") {
		t.Fatalf("expected to stay on the HANDLE prompt after a handle collision, got:\n%s", out)
	}
	if strings.Contains(out, "invite code:") {
		t.Fatalf("bounced back to the CODE prompt instead of the handle prompt:\n%s", out)
	}
	if !strings.Contains(out, "collides") {
		t.Fatalf("expected the collision error on the handle prompt, got:\n%s", out)
	}

	// The invite must still be unconsumed — a retry with a different
	// handle on the SAME code must succeed.
	if _, err := store.Peek(inv.Code); err != nil {
		t.Fatalf("invite was consumed despite the collision refusal: %v", err)
	}

	for i := 0; i < 10; i++ {
		m, _ = m.Update(keytest.Code(tea.KeyBackspace))
	}
	m = typeString(m, "davey")
	m = pressEnter(m)
	m, _ = m.Update(sim.TickMsg(time.Now()))
	if out := stripANSI(m.View().Content); !strings.Contains(out, "warp 1x") {
		t.Fatalf("expected the game after a corrected retry, got:\n%s", firstLines(out, 3))
	}
	p, err := store.FindPlayer(testFP)
	if err != nil || p.Handle != "davey" {
		t.Errorf("FindPlayer = %+v, %v; want handle davey", p, err)
	}
}

// The shared size gate holds behind the flow too: enrolling on an
// undersized pty lands on the gate, not a broken frame.
func TestFlowEnrollIntoSizeGate(t *testing.T) {
	store, m := newFlowFixture(t)
	inv, err := store.MintInvite("dave")
	if err != nil {
		t.Fatalf("MintInvite: %v", err)
	}
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = typeString(m, "y")
	m = typeString(m, inv.Code)
	m = pressEnter(m)
	m = pressEnter(m) // accept prefilled handle
	if out := stripANSI(m.View().Content); !strings.Contains(out, "TERMINAL TOO SMALL") {
		t.Errorf("expected the size gate on an 80×24 enroll, got:\n%s", firstLines(out, 5))
	}
}

// A code or handle is usually copied with a line break after it, and a line
// break is the Enter key: it must neither answer the prompt nor reach the game.
func TestFlowPasteWithLineBreaksOnlyTypes(t *testing.T) {
	store, m := newFlowFixture(t)
	inv, err := store.MintInvite("dave")
	if err != nil {
		t.Fatal(err)
	}
	m = typeString(m, "y")
	m, _ = m.Update(tea.PasteMsg{Content: inv.Code + "\r\n\r"})
	if out := stripANSI(m.View().Content); !strings.Contains(out, "invite code:") {
		t.Fatalf("the paste answered the code prompt:\n%s", out)
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyKpEnter})
	m, _ = m.Update(tea.PasteMsg{Content: "x\r"})
	if out := stripANSI(m.View().Content); !strings.Contains(out, "your handle:") || !strings.Contains(out, "davex") {
		t.Fatalf("after the code, keypad enter and a pasted x: want the handle prompt with davex:\n%s", out)
	}
}
