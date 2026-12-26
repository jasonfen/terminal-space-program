package serve

// A new file: reclaim_test.go and idle_timeout_test.go are about the two
// consumers; this is the measure itself, and its fake clients.

import (
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	charmlog "charm.land/log/v2"
	cssh "golang.org/x/crypto/ssh"
)

// freezableConn is a client machine that can be put to sleep: once frozen it
// processes nothing and sends nothing, like `kill -STOP` on ssh, while the TCP
// connection stays open.
type freezableConn struct {
	net.Conn
	in             io.Writer // the shell's keyboard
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
	if fc.in, err = sess.StdinPipe(); err != nil {
		t.Fatalf("stdin: %v", err)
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
	srv, signer, fp := guestServer(t)
	guest := dialGuest(t, srv, signer, true)
	waitPresence(t, srv, fp, true, 10*time.Second, "the session never came online")
	time.Sleep(time.Second)
	close(guest.frozen)
	waitPresence(t, srv, fp, false, 3*guestIdle,
		"a frozen guest was never reaped: the server's own writes kept it alive")
}

// Watching a coast: nothing typed for several idle timeouts.
func TestPresentGuestWhoNeverTypesIsKept(t *testing.T) {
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
}

// A guest whose network is cut keeps their progress, and the library's error
// about it stays off stderr, the terminal the host is playing in.
func TestCutGuestIsSavedAndLeavesTheHostScreenAlone(t *testing.T) {
	var out syncBuf
	charmlog.SetOutput(&out)
	charmlog.Error("control")
	if !strings.Contains(out.String(), "control") {
		t.Fatal("the capture sees nothing")
	}
	srv, signer, fp := guestServer(t)
	guest := dialGuest(t, srv, signer, true)
	waitPresence(t, srv, fp, true, 10*time.Second, "the session never came online")
	time.Sleep(500 * time.Millisecond)
	if _, err := guest.in.Write([]byte(".")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	_ = guest.Conn.Close()
	waitPresence(t, srv, fp, false, 10*time.Second, "the cut guest never went offline")
	saved, err := srv.store.LoadPlayer(fp)
	if err != nil || saved.Clock.Warp() <= 1 {
		t.Errorf("after the cut: %v, want a save holding the warp the guest set", err)
	}
	if strings.Contains(out.String(), "app exit") {
		t.Errorf("written to the host's terminal:\n%s", out.String())
	}
}

// A client that ignores requests instead of refusing them can only be judged
// the old way, or a present one would be thrown out for not typing.
func TestPresentGuestWhoIgnoresKeepalivesIsKept(t *testing.T) {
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
