package serve

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/cvt"

	cssh "golang.org/x/crypto/ssh"
)

// startTestServer boots a wish server on a random port with temp
// state, returning it ready for connections.
func startTestServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	keyPath := filepath.Join(t.TempDir(), "ssh_host_ed25519_key")
	srv, err := New(Config{
		Addr:        "127.0.0.1:0",
		HostKeyPath: keyPath,
		SessionDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("host key not generated at %s: %v", keyPath, err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		if err := <-done; err != nil {
			t.Errorf("Serve returned: %v", err)
		}
		// Force-closed sessions still unwind through persistMiddleware and
		// write their payload. Returning without waiting leaves that write
		// racing t.TempDir's cleanup of the very directory it writes into.
		srv.Wait(5 * time.Second)
	})
	return srv
}

// stopServer ends the listener, every live session, and the payload
// writes they unwind into — the teardown any test that opens a real
// session needs, for the reason above.
func stopServer(t *testing.T, srv *Server, done chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	<-done
	srv.Wait(5 * time.Second)
}

// newClientKey generates a fresh client identity and returns its
// signer plus the fingerprint the server will see.
func newClientKey(t *testing.T) (cssh.Signer, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	signer, err := cssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("client signer: %v", err)
	}
	sshPub, err := cssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("client pubkey: %v", err)
	}
	return signer, cssh.FingerprintSHA256(sshPub)
}

// enrollDirect adds a fingerprint to the roster without the in-game
// flow — for tests whose subject isn't enrollment.
func enrollDirect(t *testing.T, srv *Server, fp, handle string) {
	t.Helper()
	inv, err := srv.store.MintInvite(handle)
	if err != nil {
		t.Fatalf("MintInvite: %v", err)
	}
	if _, err := srv.store.Enroll(inv.Code, fp, handle); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
}

// The S1 ssh smoke test (v0.27 plan): in-test wish server, real
// x/crypto/ssh client. Key auth accepted, pty granted, first rendered
// frame is the game, WindowChange reflows, and two concurrent
// connections run divergent Worlds — all under -race. Keys are
// pre-enrolled; the enroll flow has its own integration test.
func TestSSHSmoke(t *testing.T) {
	srv := startTestServer(t)

	sigA, fpA := newClientKey(t)
	sigB, fpB := newClientKey(t)
	enrollDirect(t, srv, fpA, "alice")
	enrollDirect(t, srv, fpB, "bob")

	// Two concurrent sessions — independent Worlds over real ssh.
	sessA := dialGameSession(t, srv.Addr(), sigA)
	sessB := dialGameSession(t, srv.Addr(), sigB)

	// Enrolled keys skip the card/flow: the first frame is the game.
	sessA.waitFor(t, "Sol")
	sessB.waitFor(t, "Sol")

	// Every guest gets full colour (#1199), although this pty says only
	// xterm-256color and sends no COLORTERM.
	if raw := sessA.sent(); !strings.Contains(raw, "38;2;") || strings.Contains(raw, "38;5;") {
		t.Errorf("guest colour is not 24-bit: 38;2 %d, 38;5 %d", strings.Count(raw, "38;2;"), strings.Count(raw, "38;5;"))
	}

	// Warp up session A only; B's clock chip must stay at 1x.
	if _, err := sessA.stdin.Write([]byte(".")); err != nil {
		t.Fatalf("write warp key: %v", err)
	}
	sessA.waitFor(t, "warp 10x")
	if strings.Contains(sessB.screen(), "warp 10x") {
		t.Error("session B rendered session A's warp — Worlds are not independent")
	}

	// WindowChange reflows: widen A's pty and expect wider frame rows.
	sessA.resizeScreen(180, 45)
	if err := sessA.sess.WindowChange(45, 180); err != nil {
		t.Fatalf("WindowChange: %v", err)
	}
	sessA.waitUntil(t, "reflow to 180 cols", func(out string) bool {
		return maxLineWidth(out) > 150
	})
}

// gameSession is one live ssh connection running the game, with its stdout
// fed to a terminal emulator: assertions read the screen the guest sees,
// because Bubble Tea sends only the cells that changed.
type gameSession struct {
	client *cssh.Client
	sess   *cssh.Session
	stdin  interface{ Write([]byte) (int, error) }

	mu   sync.Mutex
	term *cvt.Emulator
	raw  strings.Builder // the bytes as sent, for colour depth

	// errBuf is the session's stderr (ADR 0054: the dropped friend's one
	// line); exited closes when the remote session has ended.
	errBuf  strings.Builder
	exited  chan struct{}
	errDone chan struct{}
}

func (g *gameSession) stderr() string {
	// Wait for the stderr copier to see EOF: sess.Wait can return before the
	// last extended-data bytes have been read off the pipe.
	select {
	case <-g.errDone:
	case <-time.After(2 * time.Second):
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.errBuf.String()
}

// sent is everything the server has written to the guest so far.
func (g *gameSession) sent() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.raw.String()
}

// screen is the text on the guest's terminal right now.
func (g *gameSession) screen() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.term.String()
}

func (g *gameSession) resizeScreen(w, h int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.term.Resize(w, h)
}

// waitFor polls the screen until it contains needle.
func (g *gameSession) waitFor(t *testing.T, needle string) {
	t.Helper()
	g.waitUntil(t, "screen containing "+needle, func(out string) bool {
		return strings.Contains(out, needle)
	})
}

func (g *gameSession) waitUntil(t *testing.T, what string, pred func(string) bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if pred(g.screen()) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; screen:\n%s", what, g.screen())
}

// dialGameSession connects with the given client key, requests a pty,
// and starts the remote shell, capturing stdout.
func dialGameSession(t *testing.T, addr string, signer cssh.Signer) *gameSession {
	t.Helper()
	client, err := cssh.Dial("tcp", addr, &cssh.ClientConfig{
		User:            "guest",
		Auth:            []cssh.AuthMethod{cssh.PublicKeys(signer)},
		HostKeyCallback: cssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh dial %s: %v", addr, err)
	}
	t.Cleanup(func() { _ = client.Close() })

	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	g := &gameSession{client: client, sess: sess, term: cvt.NewEmulator(120, 30), exited: make(chan struct{}), errDone: make(chan struct{})}
	// The emulator answers the program's terminal queries; drain them, or
	// Write blocks.
	go func() { _, _ = io.Copy(io.Discard, g.term) }()
	t.Cleanup(func() { _ = g.term.Close() })
	stderrPipe, err := sess.StderrPipe()
	if err != nil {
		t.Fatalf("stderr pipe: %v", err)
	}
	go func() {
		defer close(g.errDone)
		chunk := make([]byte, 1024)
		for {
			n, err := stderrPipe.Read(chunk)
			if n > 0 {
				g.mu.Lock()
				g.errBuf.Write(chunk[:n])
				g.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	stdin, err := sess.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	g.stdin = stdin
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	go func() {
		chunk := make([]byte, 4096)
		for {
			n, err := stdout.Read(chunk)
			if n > 0 {
				g.mu.Lock()
				_, _ = g.term.Write(chunk[:n])
				g.raw.Write(chunk[:n])
				g.mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	if err := sess.RequestPty("xterm-256color", 30, 120, cssh.TerminalModes{}); err != nil {
		t.Fatalf("request pty: %v", err)
	}
	if err := sess.Shell(); err != nil {
		t.Fatalf("shell: %v", err)
	}
	go func() {
		_ = sess.Wait()
		close(g.exited)
	}()
	return g
}

func maxLineWidth(s string) int {
	max := 0
	for _, line := range strings.Split(s, "\n") {
		if n := len([]rune(strings.TrimRight(line, "\r"))); n > max {
			max = n
		}
	}
	return max
}
