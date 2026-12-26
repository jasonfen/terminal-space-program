// Package serve hosts the embedded SSH front door for multiplayer
// sessions (ADR 0034, v0.27). `--serve` starts a wish listener next
// to the host's in-process game. S1 gave every connection a fresh
// ephemeral World; S3 adds identity and persistence: unknown keys go
// through the invite-code enroll flow, enrolled keys resume their
// per-player world from the session directory, and every guest's
// autosaves write back there — never into the host's local saves.
package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	charmlog "charm.land/log/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/activeterm"
	bm "charm.land/wish/v2/bubbletea"
	"github.com/charmbracelet/colorprofile"
	gossh "golang.org/x/crypto/ssh"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/relay"
	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/sessiondir"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui"
)

// DefaultPort is the SSH listener port when --serve-port isn't given.
const DefaultPort = 23234

// DefaultIdleTimeout bounds how long a session may go with nothing heard from
// its player before the connection is dropped (#243).
//
// Without it a connection never dies on its own. A guest's game runs
// server-side, driven by its own tick loop, so a client whose machine
// sleeps leaves behind a half-open TCP that nothing reaps: the session
// keeps running and warping unattended, presence keeps counting it
// online, and — because a key may hold only one live session — its owner
// is locked out of their own program behind a socket nobody is using.
//
// "Heard from" means bytes from the client, which includes its answer to the
// server's keepalive, so a player who is only watching is never idle. The
// server's own writes count for nothing (see activityConn). The teardown goes
// through persistMiddleware like any other disconnect: payload written, slot
// freed.
//
// Generous on purpose, so a short sleep or network drop does not end the
// session. A player reconnecting does not wait this long (see goneAfter).
const DefaultIdleTimeout = 10 * time.Minute

// defaultKeepaliveEvery is how often a session's client is asked to answer.
// Three unanswered intervals and its own key may take the slot over. A short
// idle timeout shortens it, so a present player always answers well within.
const defaultKeepaliveEvery = 15 * time.Second

// Config shapes a Server. Addr is a listen address ("[host]:port";
// use port 0 to let the OS pick — Addr() reports the bound address).
// HostKeyPath locates the server's ed25519 identity; a missing key is
// generated there on first start. SessionDir is the session store
// (roster, invites, per-player payloads); empty means the XDG default.
// IdleTimeout overrides DefaultIdleTimeout; zero takes the default.
type Config struct {
	Addr        string
	HostKeyPath string
	SessionDir  string
	IdleTimeout time.Duration
}

// Server is a running (or startable) SSH listener whose sessions each
// run their own game. The listener is bound in New so port conflicts
// surface before the host's own TUI takes the screen.
type Server struct {
	// reportMu orders report-file writes against forgetReport (ADR 0066
	// decision 14): a queued write must not recreate a purged owner's file.
	reportMu sync.Mutex
	// restarting is set when SIGTERM starts a restart, so the host's own tick
	// (the only goroutine that may read its World) saves it before exit.
	restarting atomic.Bool
	ssh        *ssh.Server
	ln         net.Listener
	store      *sessiondir.Store
	relay      *relay.Store
	dock       *relay.DockLedger
	sites      *relay.SiteLedger // ADR 0066 decision 5; flushed under persistMu
	presence   *presence
	chat       *chatRing

	// ver is the running-vs-available version readout (v0.30 S5). Created
	// here (no network — just the running version + adopt-capability env);
	// its background poll starts in Serve, so unit tests that never call
	// Serve stay off the wire.
	ver *versionSurface

	// sessions tracks in-flight session handlers (including their
	// final persist) so shutdown can wait for payload writes instead
	// of racing process exit (review follow-up).
	sessions sync.WaitGroup
	// drainMu guards draining: once waitSessionsOn has started, no handler
	// may sessions.Add, since an Add racing Wait panics ("WaitGroup misuse")
	// and would take every player's session down with the host.
	drainMu  sync.Mutex
	draining bool

	// live is the session registry the Reprieve sweeper works from (ADR
	// 0036): fingerprint → the connection behind it. Deliberately holds no
	// *sim.World — the sweeper runs outside every session's tick loop.
	live *sessionRegistry

	// away remembers which players have been announced as gone silent, so
	// the transition chips once however long the silence lasts and the
	// return reaches the same partner (ADR 0036 S5).
	away *awayWatch

	// mail banks the moments that fall while a session runs unattended,
	// so the player who comes back gets an account of the interval
	// instead of a world whose clock silently jumped (ADR 0036 S6).
	mail *awayMail

	// admit serialises connections arriving on the same key across the
	// whole displace-and-register window (ADR 0036 S4 review).
	admit *admission

	// reclaimed fires fp the instant a reconnecting connection finishes
	// taking over a displaced session's slot in live (ADR 0036) — i.e.
	// the moment live.snapshot()[fp] gains the new session's identity.
	// Always allocated, buffered, and sent to non-blocking: production
	// never reads it, so an unread send is simply dropped and costs one
	// buffered channel per Server. Exists so tests can select on the
	// actual event instead of polling live.snapshot() against a wall-clock
	// deadline (#318) — the poll's own lock contention and sleep
	// granularity were adding to the load it was trying to observe.
	reclaimed chan string

	// Reprieve timings, fields rather than constants so tests can drive
	// the sweeper without real-time waits. idleTimeout is recorded because
	// the sweeper has to reconstruct the deadline the I/O path would have
	// set, to avoid ever shortening one.
	idleTimeout    time.Duration
	keepaliveEvery time.Duration
	goneAfter      time.Duration // silence after which a reconnect may take over
	sweepEvery     time.Duration
	reprieveWindow time.Duration
	reclaimWait    time.Duration
	awayAfter      time.Duration
	// purgeBeforeDelete, when set, runs in finishPurge at the last moment
	// before the payload is deleted: the crash point the F5 test inspects.
	purgeBeforeDelete func()
	dropWait          time.Duration // ADR 0054: how long a dropped session unwinds before its conn is closed

	// after is the clock the drop's waits use (time.After in production), a
	// field so a test can drive the 1.5 s restart grace and the 2 s dropWait
	// without sleeping.
	after func(time.Duration) <-chan time.Time

	// persistMu serialises dock cross-ref persists across sessions (v0.28
	// finding 3). Two sessions racing SetDocks could otherwise interleave
	// stale snapshots and drop a concurrently-added dock; holding this while
	// re-snapshotting dock.Records() makes the last writer persist the truly-
	// current full ledger (ledger mutations are already ledger-mutex serial).
	persistMu sync.Mutex

	// dockPersistFailed is set when a dock-ledger flush errors and cleared
	// when one lands (#335). The undock handback shrinks the owner's
	// composite in place and leaves the guest's craft on the record as its
	// only copy, so a dropped flush leaves disk holding a pre-undock record
	// that a restart would restore over a world that has already moved on —
	// the identical window reclaimFromEmptySeat treats as fatal. The next
	// tick re-flushes on the strength of this flag rather than waiting for
	// some later, unrelated transition to happen to carry the state out.
	// Guarded by persistMu, which every flush already takes.
	dockPersistFailed bool

	// sitePersistFailed is dockPersistFailed's twin for the site ledger.
	// Guarded by persistMu.
	sitePersistFailed bool
}

// DefaultHostKeyPath returns the per-host SSH identity path, sibling
// to the save state: $XDG_STATE_HOME/terminal-space-program/
// ssh_host_ed25519_key, falling back to ~/.local/state (same
// resolution as save.DefaultPath).
func DefaultHostKeyPath() (string, error) {
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "terminal-space-program", "ssh_host_ed25519_key"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".local", "state", "terminal-space-program", "ssh_host_ed25519_key"), nil
}

// New binds cfg.Addr, opens the session store (auto-enrolling the
// host as roster entry #1 on first serve), and prepares the wish
// server. The host key is created at cfg.HostKeyPath if absent.
// Serve must be called to start accepting sessions.
func New(cfg Config) (*Server, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.HostKeyPath), 0o755); err != nil {
		return nil, fmt.Errorf("serve: host key dir: %w", err)
	}
	dir := cfg.SessionDir
	if dir == "" {
		var err error
		if dir, err = sessiondir.DefaultDir(); err != nil {
			return nil, fmt.Errorf("serve: %w", err)
		}
	}
	store, err := sessiondir.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("serve: %w", err)
	}
	if _, err := store.EnsureHost(hostHandle()); err != nil {
		return nil, fmt.Errorf("serve: enroll host: %w", err)
	}
	srv := &Server{
		store: store, relay: relay.NewStore(), dock: relay.NewDockLedger(), sites: relay.NewSiteLedger(),
		presence: newPresence(), chat: newChatRing(), ver: newVersionSurface(),
		live: newSessionRegistry(), sweepEvery: defaultSweepEvery, reprieveWindow: defaultReprieveWindow,
		reclaimWait: defaultReclaimWait, awayAfter: defaultAwayAfter,
		dropWait: defaultDropWait, after: time.After,
		away: newAwayWatch(), mail: newAwayMail(), admit: newAdmission(),
		reclaimed: make(chan string, 4),
	}
	// Resume any cross-player docks that outlived a restart (v0.28 S5): the
	// durable cross-ref persisted in session.json seeds the live ledger, so
	// a guest whose craft rode along in another player's stack reconnects
	// straight back into docked-as-guest.
	// ADR 0040 S1: the seed now carries the in-flight half too, rehydrated
	// against the loaded body catalog — a [J] or a Parcel caught by a restart
	// is delivered on the recipient's next connect rather than destroyed.
	if m, err := store.Meta(); err == nil && len(m.Docks) > 0 {
		systems, err := bodies.LoadAll()
		if err != nil {
			return nil, fmt.Errorf("serve: load body catalog for dock restore: %w", err)
		}
		srv.dock.SeedFull(dockLinksToSnapshots(m.Docks), systems)
	}
	// ADR 0066 decision 5: every player's flags and wrecks come back.
	if m, err := store.Meta(); err == nil {
		srv.sites.Seed(siteLinksToRecords(m.Sites))
	}
	// ADR 0066 decision 14: every player's last report comes back from
	// reports/ with its owner offline (nobody has connected yet). The host is
	// skipped: its world is fresh every start and reports itself.
	srv.seedReports()
	// The host plays in-process and is online for the session's whole
	// life — no join chip for them (serve start isn't a "moment").
	srv.presence.markOnline(sessiondir.HostFingerprint)
	idle := cfg.IdleTimeout
	if idle == 0 {
		idle = DefaultIdleTimeout
	}
	srv.idleTimeout = idle
	srv.keepaliveEvery = min(defaultKeepaliveEvery, idle/4)
	srv.goneAfter = 3 * srv.keepaliveEvery
	// Wish logs every dropped guest as an error, on stderr: the terminal the
	// host is playing in.
	charmlog.SetOutput(io.Discard)
	s, err := wish.NewServer(
		wish.WithAddress(cfg.Addr),
		wish.WithHostKeyPath(cfg.HostKeyPath),
		// #243: reap connections whose peer has gone away. Deliberately no
		// MaxTimeout alongside it — that caps total session life and would
		// disconnect players who are present and playing.
		wish.WithIdleTimeout(idle),
		// ADR 0036: wrap every connection so the instant its peer was last heard
		// is readable from outside its session's goroutine — the measure of
		// how long a peer has been silent, and the origin a Reprieve's cap is
		// counted from. ConnCallback is the only place the raw net.Conn is
		// visible, and the Context it hands us is the same one the session
		// reads back through sess.Context().
		ssh.WrapConn(func(ctx ssh.Context, conn net.Conn) net.Conn {
			ac := newActivityConn(conn, time.Now)
			ac.idle = idle
			ctx.SetValue(ctxKeyConn, ac)
			return ac
		}),
		// Any key may connect — identity is resolved in-session: known
		// fingerprints resume, unknown ones face the invite-code flow.
		wish.WithPublicKeyAuth(func(ssh.Context, ssh.PublicKey) bool { return true }),
		wish.WithMiddleware(
			bm.MiddlewareWithProgramHandler(srv.program),
			srv.persistMiddleware,   // runs after the game ends — final payload write
			activeterm.Middleware(), // require a PTY before handing off to bubbletea
		),
	)
	if err != nil {
		return nil, fmt.Errorf("serve: %w", err)
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("serve: listen %s: %w", cfg.Addr, err)
	}
	srv.ssh, srv.ln = s, ln
	return srv, nil
}

// hostHandle names the host's roster entry: the OS username, or
// "host" when that's unresolvable.
func hostHandle() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "host"
}

// Addr reports the bound listen address (useful with ":0").
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Serve accepts sessions until Shutdown; it blocks. A graceful
// shutdown returns nil. The version-surface poll runs for the listener's
// life (v0.30 S5) — started here, not in New, so it is off the wire in
// unit tests that never serve.
func (s *Server) Serve() error {
	stop := make(chan struct{})
	go s.ver.watch(stop)
	// The Reprieve sweeper (ADR 0036) lives exactly as long as the
	// listener. Without it every Reprieve silently caps at one idle window.
	go s.sweepReprieves(stop)
	// ADR 0040 §6: the supervisor's stop signal — the hourly auto-adopt of a
	// release tag, on the production host — announces itself to every session
	// before the listener drains, instead of arriving as a silent yank.
	go s.watchRestartSignals(stop)
	// Wait for the report writer on the way out: a write still in flight would
	// land in reports/ after Serve returned (and under a test's temp-dir cleanup).
	reportsDone := make(chan struct{})
	go func() { defer close(reportsDone); s.persistReports(stop) }()
	defer func() { close(stop); <-reportsDone }()
	err := s.ssh.Serve(s.ln)
	if err != nil && !errors.Is(err, ssh.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown stops the listener and ends every live session.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.ssh.Shutdown(ctx)
}

// Wait blocks until every session handler (and its final payload
// persist) has finished, or the timeout passes. Call after Shutdown —
// force-closed connections still unwind through persistMiddleware,
// and the process must not exit under them.
func (s *Server) Wait(timeout time.Duration) {
	s.waitSessionsOn(time.After(timeout))
}

// waitSessionsOn blocks until every session handler has finished (true) or
// limit fires (false). The drop passes its clock's channel so tests need no
// real waits.
func (s *Server) waitSessionsOn(limit <-chan time.Time) bool {
	s.drainMu.Lock()
	s.draining = true
	s.drainMu.Unlock()
	done := make(chan struct{})
	go func() {
		s.sessions.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-limit:
		return false
	}
}

// enterSession registers a session handler with the drain's WaitGroup, or
// reports false once a drain has begun.
func (s *Server) enterSession() bool {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	if s.draining {
		return false
	}
	s.sessions.Add(1)
	return true
}

// Context keys stashed on the ssh session so the persist middleware
// can reach the game state after the program ends.
type ctxKey int

const (
	ctxKeyApp ctxKey = iota
	ctxKeyFingerprint
	ctxKeyJoined // set once this session marked presence-online
	ctxKeyConn   // the session's activityConn (ADR 0036), stashed by ConnCallback
	ctxKeyLive   // the session's registry entry (ADR 0036)
	ctxKeyDone   // closed after this session's final payload write (ADR 0036)
)

// program is the guest's Bubble Tea program. Every guest gets full colour
// (#1199): ssh seldom forwards COLORTERM, so detecting from the guest's own
// terminal would give most of them 256. The option has to follow MakeOptions,
// which sets a detected profile of its own.
func (s *Server) program(sess ssh.Session) *tea.Program {
	m := s.sessionHandler(sess)
	if m == nil {
		return nil
	}
	return tea.NewProgram(m, append(bm.MakeOptions(sess), tea.WithColorProfile(colorprofile.TrueColor))...)
}

// sessionHandler builds the per-connection model. Enrolled keys go
// straight to their game (restored from the session directory when a
// payload exists); unknown keys get the guest flow (card → code →
// handle). The bubbletea middleware wires the session's PTY as the
// program's input/output and translates window changes.
func (s *Server) sessionHandler(sess ssh.Session) tea.Model {
	key := sess.PublicKey()
	if key == nil {
		wish.Fatalln(sess, "terminal-space-program: public-key auth required")
		return nil
	}
	fp := gossh.FingerprintSHA256(key)

	// One live session per key (review follow-up): a second connection
	// would load the same payload into a second divergent World and the
	// two would fight over the relay report and the payload file.
	//
	// Unless the session holding the slot is unattended (ADR 0036), in
	// which case this connection takes it over: without that, a Reprieve
	// would lock a player out of their own program for as long as the
	// encounter they committed to. displaceAbsent refuses when anyone
	// might still be at the controls, and returns only once the displaced
	// session's payload is safely written.
	// Serialised per key from here until this connection has registered and
	// marked itself online: reclaim tears a session down and then waits for
	// its payload, and two connections racing through that window would
	// both be admitted into divergent Worlds.
	defer s.admit.enter(fp)()

	reclaimed := false
	// An unenrolled key is never online (presence is marked at enroll
	// commit) yet already holds a registry slot: the registry is the check
	// that covers it, or a second terminal on a new key is admitted too.
	_, held := s.live.get(fp)
	if held || s.presence.isOnline(fp) {
		switch s.displaceAbsent(fp) {
		case reclaimRefused:
			wish.Fatalln(sess, "terminal-space-program: this key already has a live session — disconnect it first")
			return nil
		case reclaimStalled:
			// Their old session is gone; telling them to disconnect it would
			// be a lie, and loading its world now could lose the write still
			// in flight.
			wish.Fatalln(sess, "terminal-space-program: your previous session is still shutting down — reconnect in a moment")
			return nil
		}
		reclaimed = true
	}

	app, err := s.newGuestApp(fp)
	if err != nil {
		if errors.Is(err, save.ErrCatalogMismatch) {
			wish.Fatalln(sess, "terminal-space-program: your saved program was created under a different body catalog than this build — ask your host to sort the session directory out")
			return nil
		}
		wish.Fatalln(sess, "terminal-space-program:", err)
		return nil
	}
	sess.Context().SetValue(ctxKeyApp, app)
	sess.Context().SetValue(ctxKeyFingerprint, fp)
	// Register for the Reprieve sweeper (ADR 0036) — after the one-session-
	// per-key guard above, so a refused second connection can never displace
	// the entry of the session that beat it. Paired in persistMiddleware.
	ls := &liveSession{conn: sessionActivity(sess.Context()), done: sessionDone(sess.Context())}
	s.live.add(fp, ls)
	sess.Context().SetValue(ctxKeyLive, ls)
	if reclaimed {
		// The identity change a reconnecting player's own displaced session
		// just underwent — see the reclaimed field's doc for why this is a
		// channel rather than a test hook function (#318).
		select {
		case s.reclaimed <- fp:
		default:
		}
	}

	game := s.withReporting(app, fp, ls) // v0.27 S4: sessions feed the store
	if p, err := s.store.FindPlayer(fp); err == nil {
		// Enrolled reconnect: no card, no code — resume. Presence +
		// join chip fire now; the middleware pairs the leave.
		s.presence.markOnline(fp)
		// A reclaim announces nothing (ADR 0036 S5): the displaced session
		// suppressed its leave, so a join here would arrive unpaired and
		// read as an arrival to a partner who never saw a departure. The
		// sweeper's next pass surfaces the return as "is back" instead.
		if !reclaimed {
			s.presence.event(sim.SessionEventJoin, fp, p.Handle, "")
		}
		sess.Context().SetValue(ctxKeyJoined, true)
		return game
	}
	// Unknown key → enroll flow. Presence starts when (if) the flow
	// commits the enrollment.
	ctx := sess.Context()
	onEnroll := func(handle string) {
		// Re-apply the join time at the COMMIT (review follow-up): the
		// connect-time sample goes stale while the player sits in the
		// card/code/handle prompts and other subspaces advance. The
		// game's tick loop hasn't started yet, so the relabel is safe.
		if j, ok := s.joinTime(); ok {
			app.World().Clock.SimTime = j
		}
		s.presence.markOnline(fp)
		s.presence.event(sim.SessionEventJoin, fp, handle, "")
		ctx.SetValue(ctxKeyJoined, true)
	}
	return newGuestFlow(s.store, fp, game, onEnroll)
}

// newGuestApp builds the game for fp: the persisted world when a
// payload exists (catalog-checked by the save machinery), a fresh
// default start otherwise. Either way autosaves are redirected into
// the per-player payload.
func (s *Server) newGuestApp(fp string) (*tui.App, error) {
	var app *tui.App
	w, err := s.store.LoadPlayer(fp)
	switch {
	case err == nil:
		if app, err = tui.NewWithWorld(w); err != nil {
			return nil, err
		}
	case errors.Is(err, fs.ErrNotExist):
		if app, err = tui.New(nil); err != nil {
			return nil, err
		}
		// Join at the earliest live clock (ADR 0034 §7 amendment /
		// ADR 0045 S3, closing #247/#396): a NEW player's clock starts
		// alongside the furthest-behind player actually online, or —
		// with nobody online — the furthest-behind persisted payload.
		// Sync is forward-only, so joining behind the group is
		// recoverable and joining ahead of it is a permanent trap;
		// this is the deliberate inverse of frontier(), which stays a
		// max and backs --reset-fleet's epoch instead. Craft state
		// vectors are time-local, so relabelling "now" is safe.
		// Reconnects (the branch above) keep their own stored time.
		//
		// The relabel runs in BOTH directions (#566): the fresh app opens
		// on the fresh-game date (#1077), which can be ahead of a young
		// group's clock as well as behind it. A forward-only relabel left
		// a joiner days AHEAD of a young group.
		if j, ok := s.joinTime(); ok {
			app.World().Clock.SimTime = j
		}
	default:
		return nil, err
	}
	app.SetRecordingsDir(s.store.RecordingsDir(s.nameFor(fp)))
	app.SetGuestPersistence(func(w *sim.World) error {
		if err := s.store.SavePlayer(fp, w); err != nil {
			// Server log only: the error names host paths, which a guest
			// has no use for.
			log.Printf("save: %s's program not saved: %v", s.nameFor(fp), err)
			return err
		}
		s.ackPersisted(fp, w)
		return nil
	})
	var look settings.Look
	var ground settings.Ground
	if p, err := s.store.FindPlayer(fp); err == nil {
		look, ground = settings.Look(p.Look), settings.Ground(p.Ground)
	}
	app.SetGuestLook(look, func(l settings.Look) error {
		err := s.store.SetLook(fp, string(l))
		if err != nil {
			log.Printf("save: %s's look not saved: %v", s.nameFor(fp), err)
		}
		return err
	})
	app.SetGuestGround(ground, func(g settings.Ground) error {
		err := s.store.SetGround(fp, string(g))
		if err != nil {
			log.Printf("save: %s's ground not saved: %v", s.nameFor(fp), err)
		}
		return err
	})
	return app, nil
}

// joinTime is where a NEW player's clock starts (ADR 0034 §7
// amendment / ADR 0045 S3, closing #247/#396): the earliest subspace
// time among live sessions, or — with nobody online — the
// furthest-behind persisted payload. Deliberately NOT frontier()
// inverted-and-merged: while anyone is live, offline payloads are
// ignored entirely, even ones further behind than the live group, so
// the rule stays "join with whoever is actually playing." Only the
// empty-server case falls back to stored payloads at all, and even
// then it's the minimum, not the maximum — a lid-open session that
// warped for days and persisted on disconnect must not keep pulling
// new joiners forward after its owner has left. ok is false only when
// there are no live sessions AND no persisted payloads at all (i.e.
// a genuinely empty server), in which case the caller's fresh default
// clock stands.
func (s *Server) joinTime() (time.Time, bool) {
	if live, ok := s.relay.Earliest(s.presence.isOnline); ok {
		return live, true
	}
	return s.store.EarliestSimTime()
}

// persistMiddleware writes the final per-player payload after the
// session's program has fully stopped (bm's handler returns only
// then, so the read is race-free). Covers hard disconnects — the
// in-App quit path persists too, via the guest sink. Unenrolled
// visitors (flow abandoned) leave nothing behind.
func (s *Server) persistMiddleware(next ssh.Handler) ssh.Handler {
	return func(sess ssh.Session) {
		if !s.enterSession() {
			// Draining: this connection (still handshaking when the drain
			// began) is about to be closed by ssh.Close, and nothing has
			// been loaded for it yet.
			return
		}
		defer s.sessions.Done()
		// Opened before the session runs and closed last of all, after the
		// payload write below (ADR 0036): a connection reclaiming this slot
		// waits on it, so it can never load a world this session is still
		// about to overwrite.
		done := make(chan struct{})
		defer close(done)
		sess.Context().SetValue(ctxKeyDone, done)
		go s.keepalive(sess.Context(), sessionActivity(sess.Context()))
		next(sess)
		// saveFailed is set when the final payload write below fails, so the
		// line the player is left with does not claim a save that did not happen.
		saveFailed := false
		// A session the host ended on purpose leaves its player one line
		// (ADR 0054 decision 4). Deferred so it runs after the payload
		// write below and before done closes: the program has already
		// restored the terminal, and nothing here closes the session.
		if ls, _ := sess.Context().Value(ctxKeyLive).(*liveSession); ls != nil {
			if rec := ls.dropped.Load(); rec != nil && !ls.displaced.Load() {
				defer func() {
					fmt.Fprintln(sess.Stderr(), rec.line(!saveFailed))
					_ = sess.Exit(1)
				}()
			}
		}
		fp, ok := sess.Context().Value(ctxKeyFingerprint).(string)
		if !ok {
			return
		}
		// Out of the sweeper's sight before anything else: this connection
		// is gone, and a Reprieve for it would extend a dead deadline.
		ls, _ := sess.Context().Value(ctxKeyLive).(*liveSession)
		if ls != nil {
			s.live.remove(fp, ls)
		}
		joined, _ := sess.Context().Value(ctxKeyJoined).(bool)
		// The final payload goes down BEFORE the player is marked offline
		// (audit #10b): an empty-seat [J] gates on presence alone, so the
		// other order let it lift the stack out of the stale payload and
		// this write then put it back, one stack with two pilots.
		// "Was enrolled" comes from the session, not the roster: a kick
		// has already removed the row, and the burn in progress it
		// promised to keep must still be saved (ADR 0054 decision 5).
		// Never-enrolled visitors leave nothing, and a purging drop writes
		// nothing: a late write would resurrect the payload the purge
		// deletes (call 3).
		if app, ok := sess.Context().Value(ctxKeyApp).(*tui.App); ok && joined {
			if rec := ls.droppedRecord(); rec == nil || !rec.purge {
				if err := s.store.SavePlayer(fp, app.World()); err != nil {
					saveFailed = true
					log.Printf("disconnect save: %s's program not saved: %v", s.nameFor(fp), err)
				} else {
					s.ackPersisted(fp, app.World())
				}
			}
		}
		// The Flight Recording file closes with the session, after the final save.
		if app, ok := sess.Context().Value(ctxKeyApp).(*tui.App); ok {
			app.World().CloseRecording()
		}
		// Presence: pair the join marked at connect/enroll (v0.27 S6).
		if joined {
			s.presence.markOffline(fp)
			// A displaced session announces nothing (ADR 0036 S5): its player
			// is not leaving, they are resuming on another connection, and
			// mid-coast a leave chip reads as the rendezvous dying.
			if ls == nil || !ls.displaced.Load() {
				// The handle comes from the drop record when there is one: a
				// kick has already removed the roster row this would look up,
				// which used to make a removed player's leave silent.
				handle, actor := "", ""
				if rec := ls.droppedRecord(); rec != nil {
					handle, actor = rec.target, rec.actor
				}
				if handle == "" {
					if p, err := s.store.FindPlayer(fp); err == nil {
						handle = p.Handle
					}
				}
				if handle != "" {
					kind := departureKind(ls, s.awayAfter)
					if kind == sim.SessionEventDisconnectedBy || kind == sim.SessionEventKickedBy {
						s.presence.eventWith(kind, fp, handle, "", actor)
					} else {
						s.presence.event(kind, fp, handle, "")
					}
				}
				// This session ended rather than handing over, so its banked
				// interval ends with it (ADR 0036 S6), and so does any record
				// that a partner was told it went quiet — there is no return
				// coming to close that story. A displaced session leaves both
				// for the connection taking its place, which is why neither is
				// cleaned up by the sweeper: for the whole reclaim window the
				// fingerprint holds no registry entry, and a sweep landing
				// there would drop the record that the "is back" chip needs.
				s.mail.drop(fp)
				s.away.clear(fp)
			}
		}
	}
}
