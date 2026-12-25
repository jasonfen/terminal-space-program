package serve

// A new file: reclaim_test.go and idle_timeout_test.go are about the two
// consumers; this is the measure itself, and its fake clients.

import (
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	cssh "golang.org/x/crypto/ssh"
)

// forceColour makes the server write as a host at a real terminal does: the
// vessel marker's pulse goes out about once a second however still the scene.
func forceColour(t *testing.T) {
	t.Helper()
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
}

// freezableConn is a client machine that can be put to sleep: once frozen it
// processes nothing and sends nothing, like `kill -STOP` on ssh, while the TCP
// connection stays open.
type freezableConn struct {
	net.Conn
	frozen, closed chan struct{}
	once           sync.Once
}

func (c *freezableConn) asleep() bool {
	select {
	case <-c.frozen:
		<-c.closed
		return true
	default:
		return false
	}
}

func (c *freezableConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.asleep() {
		return 0, net.ErrClosed
	}
	return n, err
}

func (c *freezableConn) Write(p []byte) (int, error) {
	if c.asleep() {
		return 0, net.ErrClosed
	}
	return c.Conn.Write(p)
}

func (c *freezableConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// dialGuest opens a game session and drains it, never typing. answer=false is
// a client that ignores the server's requests altogether.
func dialGuest(t *testing.T, srv *Server, signer cssh.Signer, answer bool) *freezableConn {
	t.Helper()
	raw, err := net.Dial("tcp", srv.Addr())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	fc := &freezableConn{Conn: raw, frozen: make(chan struct{}), closed: make(chan struct{})}
	conn, chans, reqs, err := cssh.NewClientConn(fc, srv.Addr(), &cssh.ClientConfig{
		User:            "guest",
		Auth:            []cssh.AuthMethod{cssh.PublicKeys(signer)},
		HostKeyCallback: cssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	if !answer {
		reqs = make(chan *cssh.Request) // the real ones are never read
	}
	client := cssh.NewClient(conn, chans, reqs)
	t.Cleanup(func() { _ = client.Close() })
	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if err := sess.RequestPty("xterm-256color", 30, 120, cssh.TerminalModes{}); err != nil {
		t.Fatalf("pty: %v", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout: %v", err)
	}
	go (&shellClient{}).drain(stdout)
	if err := sess.Shell(); err != nil {
		t.Fatalf("shell: %v", err)
	}
	return fc
}

const guestIdle = 3 * time.Second

func guestServer(t *testing.T) (*Server, cssh.Signer, string) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	srv, err := New(Config{
		Addr:        "127.0.0.1:0",
		HostKeyPath: filepath.Join(t.TempDir(), "hostkey"),
		SessionDir:  t.TempDir(),
		IdleTimeout: guestIdle,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()
	t.Cleanup(func() { stopServer(t, srv, done) })
	signer, fp := newClientKey(t)
	enrollDirect(t, srv, fp, "gern")
	return srv, signer, fp
}

// The server writing to a guest is no evidence that the guest is there.
func TestSilentGuestIsGoneThoughTheServerKeepsWriting(t *testing.T) {
	forceColour(t)
	srv, signer, fp := guestServer(t)
	guest := dialGuest(t, srv, signer, true)
	waitPresence(t, srv, fp, true, 10*time.Second, "the session never came online")
	time.Sleep(time.Second)
	close(guest.frozen)
	waitPresence(t, srv, fp, false, 3*guestIdle,
		"a frozen guest was never reaped: the server's own writes kept it alive")
}

// Watching a coast: nothing typed for several idle timeouts, on a scene that
// writes often (colour) or hardly at all (colourless).
func TestPresentGuestWhoNeverTypesIsKept(t *testing.T) {
	for _, colour := range []bool{true, false} {
		name := "colourless"
		if colour {
			name = "truecolor"
		}
		t.Run(name, func(t *testing.T) {
			if colour {
				forceColour(t)
			}
			srv, signer, fp := guestServer(t)
			dialGuest(t, srv, signer, true)
			waitPresence(t, srv, fp, true, 10*time.Second, "the session never came online")
			first, _ := srv.live.get(fp)
			time.Sleep(2 * guestIdle)
			if now, ok := srv.live.get(fp); !ok || now != first {
				t.Fatal("a present guest was reaped")
			}
			if got := srv.displaceAbsent(fp); got != reclaimRefused {
				t.Fatalf("displaceAbsent = %v on a present guest, want reclaimRefused", got)
			}
		})
	}
}

// A client that ignores requests instead of refusing them can only be judged
// the old way, or a present one would be thrown out for not typing.
func TestPresentGuestWhoIgnoresKeepalivesIsKept(t *testing.T) {
	forceColour(t)
	srv, signer, fp := guestServer(t)
	dialGuest(t, srv, signer, false)
	waitPresence(t, srv, fp, true, 10*time.Second, "the session never came online")
	time.Sleep(2 * guestIdle)
	if !srv.presence.isOnline(fp) {
		t.Fatal("a present guest that ignores keepalives was reaped")
	}
	if got := srv.displaceAbsent(fp); got != reclaimRefused {
		t.Fatalf("displaceAbsent = %v, want reclaimRefused", got)
	}
}
