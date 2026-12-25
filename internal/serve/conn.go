package serve

import (
	"net"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/ssh"
	gossh "golang.org/x/crypto/ssh"
)

// activityConn wraps a session's connection and records the instant its
// player was last heard from (ADR 0036, Commitment Reprieve).
//
// A Reprieve keeps an unattended Session alive past the idle timeout,
// which destroys the only other signal that its player has gone away:
// the connection dying. This stamp is what remains. It caps the Reprieve
// and it tells *absent, coasting unattended* from *present, on a long
// coast*, where the player touches no keys.
//
// Only bytes FROM the guest are evidence. What the server writes says
// nothing: a client that is asleep or stopped keeps accepting frames into
// its TCP buffers for minutes or hours. A present player who is not typing
// is heard from because the server asks (keepalive below) and their ssh
// client has to answer.
//
// A client that has never answered cannot be judged that way without
// throwing a present player out for not typing, so for it writes that moved
// bytes still count (answers is false).
//
// Read lock-free by the sweeper goroutine: plain atomics, because these are
// written on the I/O path of every session and read from outside it.
type activityConn struct {
	net.Conn

	now    func() time.Time
	lastIO atomic.Int64 // unix nanos

	idle      time.Duration // the server's idle timeout, set before any I/O
	answers   atomic.Bool   // the client has answered a keepalive
	reprieved atomic.Int64  // unix nanos the sweeper is holding this open to
}

// newActivityConn wraps c, taking its instants from now (injected so the
// sweeper's accounting is testable without sleeping).
func newActivityConn(c net.Conn, now func() time.Time) *activityConn {
	ac := &activityConn{Conn: c, now: now}
	// A fresh connection is active. Leaving the stamp at zero would read
	// as a peer absent since 1970 and cap a Reprieve the instant it opened.
	ac.stamp()
	return ac
}

func (c *activityConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.stamp()
	}
	return n, err
}

func (c *activityConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 && !c.answers.Load() {
		c.stamp()
	}
	return n, err
}

func (c *activityConn) stamp() { c.lastIO.Store(c.now().UnixNano()) }

// SetDeadline is what the ssh server calls on every read and write, pushing
// the idle deadline out. For a client that answers keepalives it is held to
// idle after the last thing heard from them (or to the Reprieve), so the
// server's own writes cannot keep an absent peer alive.
func (c *activityConn) SetDeadline(t time.Time) error {
	if c.answers.Load() && !t.IsZero() {
		limit := c.LastIO().Add(c.idle)
		if r := time.Unix(0, c.reprieved.Load()); r.After(limit) {
			limit = r
		}
		if limit.Before(t) {
			t = limit
		}
	}
	return c.Conn.SetDeadline(t)
}

// reprieve is the sweeper's way past that limit. It reaches a Write that is
// already blocked, which is the whole Reprieve mechanism (ADR 0036).
func (c *activityConn) reprieve(t time.Time) error {
	c.reprieved.Store(t.UnixNano())
	return c.Conn.SetDeadline(t)
}

// LastIO reports when the player was last heard from: the measure of how
// long this session's player has been silent.
func (c *activityConn) LastIO() time.Time { return time.Unix(0, c.lastIO.Load()) }

// keepalive asks the client to prove it is there, one request at a time,
// until the connection dies. The protocol requires a reply, and a refusal is
// one: OpenSSH refuses this name, and any reply is bytes from the guest.
func (s *Server) keepalive(ctx ssh.Context, c *activityConn) {
	conn, ok := ctx.Value(ssh.ContextKeyConn).(*gossh.ServerConn)
	if !ok || c == nil {
		return
	}
	for {
		if _, _, err := conn.SendRequest("keepalive@openssh.com", true, nil); err != nil {
			return
		}
		c.answers.Store(true)
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.keepaliveEvery):
		}
	}
}

// sessionActivity returns the wrapper for the connection behind ctx —
// stashed there by the ConnCallback in New, which is the only place the
// raw net.Conn is ever visible. A session reads it through the same
// Context via sess.Context(). Nil if the server was built without the
// callback.
func sessionActivity(ctx ssh.Context) *activityConn {
	ac, _ := ctx.Value(ctxKeyConn).(*activityConn)
	return ac
}

// sessionDone returns the channel persistMiddleware closes once this
// session's payload write has landed — what a reclaiming connection
// waits on before loading the world.
func sessionDone(ctx ssh.Context) chan struct{} {
	done, _ := ctx.Value(ctxKeyDone).(chan struct{})
	return done
}
