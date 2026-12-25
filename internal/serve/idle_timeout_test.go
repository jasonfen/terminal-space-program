package serve

import (
	"path/filepath"
	"testing"
	"time"
)

// #243: a guest's game runs server-side on its own tick loop, so a client
// whose machine sleeps does not stop the session — it leaves a half-open
// TCP that nothing reaps. The session kept running unattended, presence
// kept counting it, and its owner stayed locked out behind it.

// waitPresence blocks until fp's online state matches want, or fails.
func waitPresence(t *testing.T, srv *Server, fp string, want bool, timeout time.Duration, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if srv.presence.isOnline(fp) == want {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal(msg)
}

func TestIdleTimeoutConfigured(t *testing.T) {
	srv := newOfflineServer(t)
	if srv.ssh.IdleTimeout != DefaultIdleTimeout {
		t.Errorf("IdleTimeout = %v, want %v — without it a dead peer's connection never dies",
			srv.ssh.IdleTimeout, DefaultIdleTimeout)
	}
	// No absolute cap: that would disconnect players who are present.
	if srv.ssh.MaxTimeout != 0 {
		t.Errorf("MaxTimeout = %v, want unset — an absolute cap would evict active players",
			srv.ssh.MaxTimeout)
	}
}

func TestIdleTimeoutOverridable(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	srv, err := New(Config{
		Addr:        "127.0.0.1:0",
		HostKeyPath: filepath.Join(t.TempDir(), "hostkey"),
		SessionDir:  t.TempDir(),
		IdleTimeout: 42 * time.Second,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = srv.ln.Close() }()
	if srv.ssh.IdleTimeout != 42*time.Second {
		t.Errorf("IdleTimeout = %v, want the configured 42s", srv.ssh.IdleTimeout)
	}
}
