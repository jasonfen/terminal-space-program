package serve

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jasonfen/terminal-space-program/internal/relay"
	"github.com/jasonfen/terminal-space-program/internal/sessiondir"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui"
)

// newOfflineServer builds a Server with temp state but never starts
// the listener — the S4 semantics are headless.
func newOfflineServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	srv, err := New(Config{
		Addr:        "127.0.0.1:0",
		HostKeyPath: filepath.Join(t.TempDir(), "hostkey"),
		SessionDir:  t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = srv.ln.Close() })
	return srv
}

// A new player joins at the earliest LIVE clock, not the frontier
// (ADR 0034 §7 amendment / ADR 0045 S3, closing #247/#396): with two
// players online at different subspace times, the far-ahead one must
// not pull a rookie forward. Sync is forward-only, so joining behind
// the group is recoverable and joining ahead of it is a permanent
// trap — the opposite of the old "you can never start in someone's
// past" rule this replaces.
func TestJoinAtEarliestLiveClock(t *testing.T) {
	srv := newOfflineServer(t)

	wBehind, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	behind := wBehind.Clock.SimTime.Add(6 * 24 * time.Hour)
	wBehind.Clock.SimTime = behind
	srv.presence.markOnline("SHA256:closer")
	relay.NewReporter(srv.relay, "SHA256:closer").Tick(wBehind, time.Now())

	wAhead, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	ahead := wAhead.Clock.SimTime.Add(10 * 24 * time.Hour)
	wAhead.Clock.SimTime = ahead
	srv.presence.markOnline("SHA256:veteran")
	relay.NewReporter(srv.relay, "SHA256:veteran").Tick(wAhead, time.Now())

	app, err := srv.newGuestApp("SHA256:rookie")
	if err != nil {
		t.Fatalf("newGuestApp: %v", err)
	}
	if got := app.World().Clock.SimTime; !got.Equal(behind) {
		t.Errorf("new player joined at %v, want earliest live %v", got, behind)
	}
}

// A stored (offline) payload far ahead of the live group must not
// pull a new joiner forward: while anyone is live, offline payloads
// are ignored entirely for the join point, however far ahead they
// are. This is the trap #247/#396 exists to close — a lid-open
// session that warped for days and persisted on disconnect must not
// keep dropping newcomers into a time nobody is actually at.
func TestJoinIgnoresStoredPayloadAhead(t *testing.T) {
	srv := newOfflineServer(t)

	wLive, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	live := wLive.Clock.SimTime.Add(6 * 24 * time.Hour)
	wLive.Clock.SimTime = live
	srv.presence.markOnline("SHA256:present")
	relay.NewReporter(srv.relay, "SHA256:present").Tick(wLive, time.Now())

	wOfflineVet, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	wOfflineVet.Clock.SimTime = wOfflineVet.Clock.SimTime.Add(30 * 24 * time.Hour)
	if err := srv.store.SavePlayer("SHA256:offline-vet", wOfflineVet); err != nil {
		t.Fatalf("SavePlayer: %v", err)
	}

	app, err := srv.newGuestApp("SHA256:rookie")
	if err != nil {
		t.Fatalf("newGuestApp: %v", err)
	}
	if got := app.World().Clock.SimTime; !got.Equal(live) {
		t.Errorf("new player joined at %v, want the live player's time %v (stored payload must not pull forward)", got, live)
	}
}

// A departed player's stale report must not out-vote the live group:
// Report never evicts on disconnect, so the store keeps alice's old
// entry indefinitely, and a naive min-fold over "everything stored"
// would let it dominate forever (a min, unlike Frontier's max, is
// dragged DOWN by a stale straggler, not merely outweighed). Alice
// plays briefly and disconnects; Bob and Carol are still online, ten
// days ahead of her. Dave joining now must land with Bob and Carol,
// not get pulled ten days behind everyone actually playing.
func TestJoinIgnoresStaleDisconnectedReport(t *testing.T) {
	srv := newOfflineServer(t)

	wAlice, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	srv.presence.markOnline("SHA256:alice")
	relay.NewReporter(srv.relay, "SHA256:alice").Tick(wAlice, time.Now())
	srv.presence.markOffline("SHA256:alice") // alice disconnects; her report lingers in the store

	wBob, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	bobTime := wBob.Clock.SimTime.Add(10 * 24 * time.Hour)
	wBob.Clock.SimTime = bobTime
	srv.presence.markOnline("SHA256:bob")
	relay.NewReporter(srv.relay, "SHA256:bob").Tick(wBob, time.Now())

	wCarol, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	carolTime := wCarol.Clock.SimTime.Add(11 * 24 * time.Hour)
	wCarol.Clock.SimTime = carolTime
	srv.presence.markOnline("SHA256:carol")
	relay.NewReporter(srv.relay, "SHA256:carol").Tick(wCarol, time.Now())

	app, err := srv.newGuestApp("SHA256:dave")
	if err != nil {
		t.Fatalf("newGuestApp: %v", err)
	}
	if got := app.World().Clock.SimTime; !got.Equal(bobTime) {
		t.Errorf("dave joined at %v, want bob's live %v (alice's stale disconnected report must not win the min)", got, bobTime)
	}
	if got := app.World().Clock.SimTime; got.Equal(wAlice.Clock.SimTime) {
		t.Error("dave joined at alice's stale disconnected clock — ten days behind the live group")
	}
}

// With nobody online, a new player joins alongside the
// furthest-BEHIND stored payload, not the furthest-ahead one — the
// minimum, mirroring joinTime's live-session rule onto the offline
// fallback so an unattended session that ran far ahead can't keep
// springing the ADR 0034 §7 trap after its owner has disconnected.
func TestJoinAtFurthestBehindStoredPayloadWhenEmpty(t *testing.T) {
	srv := newOfflineServer(t)

	wBehind, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	behind := wBehind.Clock.SimTime.Add(5 * 24 * time.Hour)
	wBehind.Clock.SimTime = behind
	if err := srv.store.SavePlayer("SHA256:behind-vet", wBehind); err != nil {
		t.Fatalf("SavePlayer: %v", err)
	}

	wAhead, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	wAhead.Clock.SimTime = wAhead.Clock.SimTime.Add(30 * 24 * time.Hour)
	if err := srv.store.SavePlayer("SHA256:ahead-vet", wAhead); err != nil {
		t.Fatalf("SavePlayer: %v", err)
	}

	app, err := srv.newGuestApp("SHA256:rookie")
	if err != nil {
		t.Fatalf("newGuestApp: %v", err)
	}
	if got := app.World().Clock.SimTime; !got.Equal(behind) {
		t.Errorf("new player joined at %v, want furthest-behind stored payload %v", got, behind)
	}
}

// A reconnect resumes the player's OWN stored time — behind the
// frontier is fine; only fresh joins snap forward.
func TestReconnectKeepsOwnTime(t *testing.T) {
	srv := newOfflineServer(t)

	wOwn, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	own := wOwn.Clock.SimTime.Add(2 * 24 * time.Hour)
	wOwn.Clock.SimTime = own
	if err := srv.store.SavePlayer("SHA256:me", wOwn); err != nil {
		t.Fatalf("SavePlayer: %v", err)
	}

	// Someone else is far ahead, both live and stored.
	wAhead, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	wAhead.Clock.SimTime = wAhead.Clock.SimTime.Add(20 * 24 * time.Hour)
	relay.NewReporter(srv.relay, "SHA256:veteran").Tick(wAhead, time.Now())

	app, err := srv.newGuestApp("SHA256:me")
	if err != nil {
		t.Fatalf("newGuestApp: %v", err)
	}
	if got := app.World().Clock.SimTime; !got.Equal(own) {
		t.Errorf("reconnect resumed at %v, want own stored %v", got, own)
	}
}

// The host's wrapped model reports into the store on ticks under the
// host fingerprint — the host is a first-class session on the wire.
func TestHostModelReports(t *testing.T) {
	srv := newOfflineServer(t)
	hostApp, err := tui.New(nil)
	if err != nil {
		t.Fatalf("tui.New: %v", err)
	}
	var m tea.Model = srv.HostModel(hostApp)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 45})
	m, _ = m.Update(sim.TickMsg(time.Now()))

	seen := srv.relay.Snapshot("SHA256:some-guest")
	if len(seen) != 1 || seen[0].Owner != sessiondir.HostFingerprint {
		t.Fatalf("store after host tick = %+v, want one report owned by %q", seen, sessiondir.HostFingerprint)
	}
	if len(seen[0].Crafts) == 0 {
		t.Error("host report carries no craft")
	}
	// The wrapper is transparent: the frame is still the game.
	if out := stripANSI(m.View()); !strings.Contains(out, "warp 1x") {
		t.Errorf("wrapped host model broke rendering:\n%s", firstLines(out, 3))
	}
}

// ADR 0066 decision 14, the far end: an accepted report reaches reports/,
// a restart on the same directory seeds the store from it (owner offline),
// and the host's own report is not resurrected.
func TestReportsSurviveARestart(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	srv, err := New(Config{Addr: "127.0.0.1:0", HostKeyPath: filepath.Join(t.TempDir(), "hostkey"), SessionDir: dir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.ln.Close()
	stop := make(chan struct{})
	defer close(stop)
	go srv.persistReports(stop)
	time.Sleep(50 * time.Millisecond) // let the subscriber attach
	at := time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
	srv.relay.Report(relay.CraftReport{Owner: "SHA256:alice", SubspaceTime: at, Crafts: []relay.CraftState{{ID: 1}}})
	srv.relay.Report(relay.CraftReport{Owner: sessiondir.HostFingerprint, SubspaceTime: at})
	deadline := time.Now().Add(2 * time.Second)
	for len(srv.store.ReadReports()) < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	again, err := New(Config{Addr: "127.0.0.1:0", HostKeyPath: filepath.Join(t.TempDir(), "hostkey"), SessionDir: dir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer again.ln.Close()
	got := again.relay.Snapshot("")
	if len(got) != 1 || got[0].Owner != "SHA256:alice" || len(got[0].Crafts) != 1 {
		t.Errorf("seeded reports = %+v, want alice's one-craft report only", got)
	}
	if again.presence.isOnline("SHA256:alice") {
		t.Error("seeded owner reads online")
	}
}

// The host's own report is never written to reports/: its world is fresh
// every start, so a file would only be a write racing shutdown (a CI flake
// on TestStartHostingViaMessage removed its temp dir under the writer).
func TestHostReportIsNotPersisted(t *testing.T) {
	srv := newOfflineServer(t)
	srv.relay.Report(relay.CraftReport{Owner: sessiondir.HostFingerprint, SubspaceTime: time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)})
	srv.writeReport(relay.CraftReport{Owner: sessiondir.HostFingerprint})
	if n := len(srv.store.ReadReports()); n != 0 {
		t.Errorf("%d report files for the host, want 0", n)
	}
}

// Serve returns only after the report writer has stopped: a write still in
// flight when the listener closed landed in reports/ after Serve returned,
// and the test's temp-dir cleanup failed under it (nixpkgs build, 2026-12-02,
// TestReconnectDisplacesItsOwnReprievedSession).
func TestServeWaitsForTheReportWriter(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	srv, err := New(Config{Addr: "127.0.0.1:0", HostKeyPath: filepath.Join(t.TempDir(), "hostkey"), SessionDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve() }()
	at := time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
	report := func(at time.Time) {
		srv.relay.Report(relay.CraftReport{Owner: "SHA256:alice", SubspaceTime: at, Crafts: []relay.CraftState{{ID: 1}}})
	}
	// Resend until one lands: a report sent before the writer subscribes is lost.
	for deadline := time.Now().Add(2 * time.Second); len(srv.store.ReadReports()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("setup: the first report was never written")
		}
		report(at)
	}
	srv.reportMu.Lock() // the next write blocks here, in flight
	report(at.Add(time.Hour))
	time.Sleep(50 * time.Millisecond) // let the writer take it
	_ = srv.Shutdown(context.Background())
	select {
	case <-done:
		srv.reportMu.Unlock()
		t.Fatal("Serve returned with a report write still in flight")
	case <-time.After(300 * time.Millisecond):
	}
	srv.reportMu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve never returned after the write finished")
	}
	if got := srv.store.ReadReports(); len(got) != 1 || !strings.Contains(string(got[0]), "2040-01-01T01:00:00Z") {
		t.Errorf("reports/ after Serve returned = %s, want the in-flight write's report", got)
	}
}

// A write queued before a purge must not recreate the purged owner's file
// (kick and delete vessels promises they stay gone across a restart).
func TestQueuedReportWriteDoesNotSurviveAPurge(t *testing.T) {
	srv := newOfflineServer(t)
	ch, cancel := srv.relay.Subscribe()
	defer cancel()
	r := relay.CraftReport{Owner: "SHA256:gone", SubspaceTime: time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)}
	srv.relay.Report(r) // queued on the subscriber, not yet written
	srv.forgetReport("SHA256:gone")
	if _, err := srv.store.PurgePlayer("SHA256:gone"); err != nil {
		t.Fatalf("PurgePlayer: %v", err)
	}
	srv.writeReport(<-ch) // the drain
	if n := len(srv.store.ReadReports()); n != 0 {
		t.Errorf("%d report files after purge, want 0", n)
	}
}
