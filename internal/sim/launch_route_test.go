// Package sim — regression suite for the ViewLaunch route/release
// state machine (v0.11.0 Slice 1). Tests exercise the per-tick handler
// installed in World.Tick that detects active-slot Landed-false→true
// transitions, plus the ADR 0021 D contract that no ambient sim state
// ends a session — leaving the chase cam is a manual `v` cycle (or a
// player-initiated switch onto a flying vessel).
package sim

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TestLaunchRouteOnLandedTransition — tracer bullet for v0.11.0
// Slice 1. After a Launchpad spawn (which sets the new active vessel
// Landed=true), the next World.Tick fires the per-tick route handler:
// ViewMode switches to ViewLaunch, a session opens
// (LaunchSessionActive=true), and the prior ViewMode is stashed in
// PrevViewMode so the switch-end release can later restore it.
//
// Proves the path end-to-end: the route handler is wired into
// World.Tick, the Landed-transition detection (wasActiveLanded
// false→true) fires, and the three primary observable session-state
// fields are written.
//
// Also pins (Slice 1 regression) that a fresh launchpad spawn sets
// OnPad=true alongside Landed=true, so the route fires with the OnPad gate
// satisfied, and that the one tick which opens the session seeds exactly one
// trail sample (the empty-buffer special case in the cadence rule) whose
// SampledAt is the post-tick sim-time.
func TestLaunchRouteOnLandedTransition(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// ViewTilted is the zero-value default; capture it explicitly so
	// the assertion below tracks whatever the world started in.
	priorView := w.ViewMode

	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft (launchpad): %v", err)
	}

	// Per-tick route handler runs inside World.Tick, before the render
	// layer reads ViewMode. One tick should be enough — the Landed
	// shadow defaults to false, the spawned active is Landed=true,
	// and the transition fires on first read.
	w.Tick()

	if w.ViewMode != ViewLaunch {
		t.Errorf("after Landed spawn + Tick: ViewMode = %v, want ViewLaunch", w.ViewMode)
	}
	if !w.LaunchSessionActive {
		t.Error("after Landed spawn + Tick: LaunchSessionActive = false, want true")
	}
	if w.PrevViewMode != priorView {
		t.Errorf("PrevViewMode = %v, want %v (the ViewMode at the moment of route)",
			w.PrevViewMode, priorView)
	}
	if !w.ActiveCraft().OnPad {
		t.Error("launchpad spawn should set OnPad=true")
	}
	if len(w.LaunchTrail) != 1 {
		t.Fatalf("LaunchTrail len = %d, want 1 (empty-buffer first sample)", len(w.LaunchTrail))
	}
	if p := w.LaunchTrail[0]; !p.SampledAt.Equal(w.Clock.SimTime) {
		t.Errorf("SampledAt = %v, want %v (post-tick sim-time)", p.SampledAt, w.Clock.SimTime)
	}
}

// TestLaunchRouteSeedsSessionState — the route handler also writes
// the rest of the session-scoped state: LaunchT0 stamped to current
// sim-time (so the HUD T+ readout has its anchor), LaunchMaxQ zeroed
// (no peak dynamic pressure carried from any prior session), the
// breadcrumb trail cleared, and the new vessel on auto-zoom.
//
// Pre-pollutes the four fields with non-default values to verify the
// route actively resets them — not just that a fresh World happens to
// have zeroes there.
func TestLaunchRouteSeedsSessionState(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}

	// Pre-pollute. A real session would never leave these non-zero
	// outside an active session, but a deterministic test must verify
	// the *reset*, not just default initialisation.
	// Pollute MaxQ with the route-reset sentinel below; assertion checks
	// the route handler actively clears it (updateLaunchMaxQ on the
	// same tick may then re-write a live Q value, so the test compares
	// against the sentinel rather than 0).
	const polluteMaxQ = 42.0
	w.LaunchMaxQ = polluteMaxQ
	w.ActiveCraft().LaunchZoom = 99.0
	w.LaunchTrail = []TrailPoint{
		{LatDeg: 10, LonDeg: 20, AltM: 30},
	}

	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft (launchpad): %v", err)
	}
	w.Tick()

	if w.LaunchT0.IsZero() {
		t.Error("LaunchT0 was not stamped after route")
	}
	if !w.LaunchT0.Equal(w.Clock.SimTime) {
		t.Errorf("LaunchT0 = %v, want %v (the post-tick sim-time anchor)",
			w.LaunchT0, w.Clock.SimTime)
	}
	if w.LaunchMaxQ == polluteMaxQ {
		t.Errorf("LaunchMaxQ = %v unchanged from pollution, want reset by route", w.LaunchMaxQ)
	}
	if w.ActiveCraft().LaunchZoom != 0 {
		t.Errorf("LaunchZoom = %v, want 0 (a new vessel opens on auto)", w.ActiveCraft().LaunchZoom)
	}
	// Route clears the polluted trail; the same-tick sampler then
	// seeds a fresh sample (empty-buffer cadence rule), so len = 1
	// is the steady-state — but the sample must NOT be the polluted
	// {10, 20, 30}.
	if len(w.LaunchTrail) != 1 {
		t.Errorf("LaunchTrail len = %d, want 1 (cleared + fresh sample seeded)",
			len(w.LaunchTrail))
	} else if w.LaunchTrail[0].LatDeg == 10 && w.LaunchTrail[0].LonDeg == 20 {
		t.Errorf("LaunchTrail still contains the polluted pre-route sample")
	}
}

// launchSessionCraftAtApo plants the world mid-ViewLaunch-session with a
// single active craft sitting AT apoapsis: position (R+apoAltM, 0, 0)
// with a purely tangential velocity equal to the local circular speed
// minus dvToCircMS. That makes the point the orbit's apoapsis and the
// impulsive Δv→circ there exactly dvToCircMS. Throttle is zeroed so a
// single Tick's free-flight integration doesn't perturb the orbit.
// Returns the world plus the orbit's resolved elements for pre-checks.
func launchSessionCraftAtApo(t *testing.T, apoAltM, dvToCircMS float64) (*World, orbital.Elements) {
	t.Helper()
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	earth := w.Systems[0].FindBody("earth")
	if earth == nil {
		t.Fatal("setup: earth not found in default system")
	}
	mu := earth.GravitationalParameter()
	rApo := earth.RadiusMeters() + apoAltM
	vApo := math.Sqrt(mu/rApo) - dvToCircMS

	c := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
	c.Primary = *earth
	c.Throttle = 0
	c.State = physics.StateVector{
		R: orbital.Vec3{X: rApo},
		V: orbital.Vec3{Y: vApo},
		M: c.TotalMass(),
	}
	w.Crafts = []*spacecraft.Spacecraft{c}
	w.ActiveCraftIdx = 0
	w.LaunchSessionActive = true
	w.PrevViewMode = ViewTop
	w.ViewMode = ViewLaunch
	w.LaunchT0 = w.Clock.SimTime
	return w, orbital.ElementsFromState(c.State.R, c.State.V, mu)
}

// TestLaunchNoAutoReleaseWhenOrbital — ADR 0021 D pin. A mid-session
// ascent that goes fully orbital (apoapsis well clear of the
// atmosphere, circular — the strongest trigger of the retired
// apoapsis-floor auto-release) must NOT change ViewMode or end the
// session: the chase cam stays until the player cycles `v`. Before
// ADR 0021 this exact state restored PrevViewMode.
func TestLaunchNoAutoReleaseWhenOrbital(t *testing.T) {
	// 300 km circular orbit (apo > 150 km atmosphere cutoff, Δv→circ 0).
	w, el := launchSessionCraftAtApo(t, 300_000, 0)
	if el.E >= 1 || el.A <= 0 {
		t.Fatalf("setup: orbit not bound (e=%.3f, a=%.0f)", el.E, el.A)
	}
	t0Before := w.LaunchT0

	w.Tick()

	if !w.LaunchSessionActive {
		t.Error("orbital ascent ended the session, want it to stay active (auto-release is retired)")
	}
	if w.ViewMode != ViewLaunch {
		t.Errorf("ViewMode = %v, want ViewLaunch (no ambient sim state may change the view)", w.ViewMode)
	}
	if !w.LaunchT0.Equal(t0Before) {
		t.Errorf("LaunchT0 changed %v → %v, want untouched (no release fired)", t0Before, w.LaunchT0)
	}
	if w.LastLaunchReleaseEvent != nil {
		t.Errorf("LastLaunchReleaseEvent = %+v, want nil (no release toast without a release)", w.LastLaunchReleaseEvent)
	}
}

// TestManualCycleClearsSessionWithoutRestore — when the player
// manually presses `v` to leave ViewLaunch mid-session, the session
// sentinel clears. Issue #348 §4 took ViewLaunch out of the `v` cycle
// entirely (it's the `V` toggle's job now), so there is no "next slot
// after Launch" to land on any more — CycleViewMode instead anchors on
// PrevViewMode (the map the toggle key would have returned to,
// baseProjection) and advances ONE step from there. `v` still isn't a
// restore: it lands one past PrevViewMode, not on it.
//
// This is also the toggle key's own escape hatch: cycling out of
// ViewLaunch still clears the sentinel, same as ADR 0021 D established,
// even though `V` (ToggleLaunchView) is the normal way out now.
func TestManualCycleClearsSessionWithoutRestore(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}

	// Plant mid-session as if the route handler had fired earlier:
	// ViewMode is ViewLaunch, PrevViewMode remembers the player's
	// prior choice (ViewTop), sentinel is on.
	w.LaunchSessionActive = true
	w.PrevViewMode = ViewTop
	w.ViewMode = ViewLaunch

	w.CycleViewMode()

	if w.LaunchSessionActive {
		t.Error("after manual cycle out of ViewLaunch: LaunchSessionActive = true, want false")
	}
	if w.ViewMode != ViewRight {
		t.Errorf("ViewMode = %v, want ViewRight (one step past PrevViewMode=ViewTop, NOT ViewTop itself — cycle is advance, not restore)",
			w.ViewMode)
	}
}

// TestManualLaunchEntryStaysPut — a player who cycles into
// ViewLaunch outside of a session (LaunchSessionActive == false)
// gets a standalone chase-cam view: the view stays put and no
// session opens, even when the active craft is already orbital
// (apoapsis past LaunchMissionFloorM). Pre-ADR-0021 this locked the
// session gate on the auto-release predicate; with the release
// retired it pins that ticking a manual entry perturbs nothing.
func TestManualLaunchEntryStaysPut(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	earth := w.Systems[0].FindBody("earth")
	mu := earth.GravitationalParameter()
	primaryR := earth.RadiusMeters()

	// 201 km circular orbit — past the old apoapsis floor, so this
	// would have been the strongest release trigger pre-ADR-0021.
	r := primaryR + 201_000
	v := math.Sqrt(mu / r)
	c := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
	c.Primary = *earth
	c.State = physics.StateVector{
		R: orbital.Vec3{X: r},
		V: orbital.Vec3{Y: v},
		M: c.TotalMass(),
	}
	w.Crafts = []*spacecraft.Spacecraft{c}
	w.ActiveCraftIdx = 0

	// Simulate manual entry: player has cycled `v` keys until ViewMode
	// lands on ViewLaunch. No session opened — LaunchSessionActive
	// stays false, PrevViewMode is meaningless.
	w.ViewMode = ViewLaunch
	// LaunchSessionActive deliberately left at its zero value (false).

	w.Tick()

	if w.LaunchSessionActive {
		t.Error("manual entry: session opened unexpectedly")
	}
	if w.ViewMode != ViewLaunch {
		t.Errorf("ViewMode = %v, want ViewLaunch (auto-release fired on a manual entry — should be gated)",
			w.ViewMode)
	}
}

// TestSwitchInSessionToLandedHandsOff — switch handler quadrant 1:
// player is mid-session on craft B, switches active to craft A which
// is also Landed. Hand-off: session stays active, ViewMode stays
// ViewLaunch, LaunchT0 re-stamps to the switch moment, trail / MaxQ
// / zoom clear. Player sees the new vessel as if it had just spawned
// (T+ ticking from the switch).
func TestSwitchInSessionToLandedHandsOff(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// Spawn two launchpad vessels at different sites so they're
	// distinguishable. Each spawn makes the new craft active.
	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft A: %v", err)
	}
	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     0,
	}); err != nil {
		t.Fatalf("SpawnCraft B: %v", err)
	}
	// NewWorld pre-seeds a default LEO craft at idx 0; our two
	// launchpad spawns become idx 1 (A) and idx 2 (B). The latest
	// spawn (B) is active.
	const idxA, idxB = 1, 2
	if w.ActiveCraftIdx != idxB {
		t.Fatalf("setup: active idx = %d, want %d (latest spawn = B)", w.ActiveCraftIdx, idxB)
	}

	// First tick: route fires for B (the Landed active). T0 stamped.
	w.Tick()
	if !w.LaunchSessionActive {
		t.Fatalf("setup: expected route to open a session on first tick after Landed spawn")
	}
	t0BeforeSwitch := w.LaunchT0

	// Pollute session-scoped state to verify hand-off reset. MaxQ is
	// sentinel-checked (not == 0) because updateLaunchMaxQ ratchets a
	// live Q value on the same tick after hand-off clears.
	const polluteMaxQ = 7777.0
	w.LaunchMaxQ = polluteMaxQ
	w.LaunchTrail = append(w.LaunchTrail, TrailPoint{LatDeg: 9, LonDeg: 9})
	w.ActiveCraft().LaunchZoom = 0.3

	// Switch to craft A (also Landed). This advances sim-time
	// not at all — but the *next* Tick will advance it before the
	// switch handler runs, so the re-stamped T0 must differ.
	w.SetActiveCraftIdx(idxA)

	w.Tick()

	if !w.LaunchSessionActive {
		t.Error("hand-off ended the session, want it kept")
	}
	if w.ViewMode != ViewLaunch {
		t.Errorf("ViewMode = %v, want ViewLaunch (hand-off keeps the view)", w.ViewMode)
	}
	if !w.LaunchT0.After(t0BeforeSwitch) {
		t.Errorf("LaunchT0 = %v, want strictly after %v (hand-off must re-stamp)",
			w.LaunchT0, t0BeforeSwitch)
	}
	if w.LaunchMaxQ == polluteMaxQ {
		t.Errorf("LaunchMaxQ = %v unchanged from pollution, want cleared by hand-off", w.LaunchMaxQ)
	}
	// Hand-off clears the polluted trail; the same-tick sampler then
	// seeds a fresh sample for the new vessel. The polluted {9, 9}
	// entry must be gone.
	if len(w.LaunchTrail) != 1 {
		t.Errorf("LaunchTrail len = %d, want 1 (cleared + fresh sample for new vessel)",
			len(w.LaunchTrail))
	} else if w.LaunchTrail[0].LatDeg == 9 && w.LaunchTrail[0].LonDeg == 9 {
		t.Errorf("LaunchTrail still contains the polluted pre-hand-off sample")
	}
	if w.ActiveCraft().LaunchZoom != 0 {
		t.Errorf("LaunchZoom = %v, want 0 (this vessel was never zoomed)", w.ActiveCraft().LaunchZoom)
	}
}

// TestSwitchInSessionToFlyingKeepsSession (#1018): in the close view (V) on a
// flying vessel, `]` onto another flying vessel keeps V on it with the same
// hand-off a landed target gets (fresh T0, trail, max-Q, zoom). Boundaries: the
// same switch from the map stays on the map (TestSwitchBetweenFlyingVesselsIsNoOp).
func TestSwitchInSessionToFlyingKeepsSession(t *testing.T) {
	w := twoFlyingVessels(t)
	if _, ref := w.ToggleLaunchView(); ref != "" {
		t.Fatalf("setup: V refused: %q", ref)
	}
	w.Tick()
	t0 := w.LaunchT0
	w.LaunchMaxQ = 7777
	w.ActiveCraft().LaunchZoom = 0.3
	w.LaunchTrail = append(w.LaunchTrail, TrailPoint{LatDeg: 9, LonDeg: 9})

	w.CycleActiveCraft(1)
	w.Tick()

	if w.ActiveCraftIdx != 1 {
		t.Fatalf("active idx = %d, want 1", w.ActiveCraftIdx)
	}
	if w.ViewMode != ViewLaunch || !w.LaunchSessionActive {
		t.Fatalf("ViewMode=%v session=%v, want ViewLaunch kept on the new vessel", w.ViewMode, w.LaunchSessionActive)
	}
	if !w.LaunchT0.After(t0) {
		t.Errorf("LaunchT0 = %v, want after %v (hand-off re-stamps)", w.LaunchT0, t0)
	}
	if w.LaunchMaxQ == 7777 || w.ActiveCraft().LaunchZoom != 0 {
		t.Errorf("MaxQ=%v zoom=%v, want a fresh MaxQ and this vessel's own zoom", w.LaunchMaxQ, w.ActiveCraft().LaunchZoom)
	}
	if len(w.LaunchTrail) != 1 || w.LaunchTrail[0].LatDeg == 9 {
		t.Errorf("LaunchTrail = %v, want only a fresh sample", w.LaunchTrail)
	}
}

// TestEndingTheLastFlightInVLeavesTheSession (#1042): V on the only vessel, it
// crashes and the flight is ended: no vessel is left, so the session ends and the
// view goes back to where V was pressed rather than sitting in V on nothing.
func TestEndingTheLastFlightInVLeavesTheSession(t *testing.T) {
	w := twoFlyingVessels(t)
	w.Crafts = w.Crafts[:1]
	prev := w.ViewMode
	if _, ref := w.ToggleLaunchView(); ref != "" {
		t.Fatalf("setup: V refused: %q", ref)
	}
	w.Tick()
	w.Crafts[0].Crashed = true
	if !w.EndFlightActive() {
		t.Fatal("setup: the flight did not end")
	}
	for i := 0; i < 5; i++ {
		w.Tick()
	}
	if w.ActiveCraft() != nil || w.LaunchSessionActive || w.ViewMode != prev {
		t.Errorf("active=%v session=%v ViewMode=%v, want no vessel, no session, back on %v", w.ActiveCraft(), w.LaunchSessionActive, w.ViewMode, prev)
	}
}

// TestSwitchNotInSessionToLandedOpensFreshSession — switch handler
// quadrant 3, the quadrant the pre-grill design missed: player is
// outside a session, switches active onto a Landed vessel. A fresh
// session must open inline (same effect as a route-handler call).
//
// Without this branch, the player would land in a Landed vessel with
// no session — the Landed-transition predicate (step 2) wouldn't fire
// because the switch handler eagerly updates wasActiveLanded to
// `true`, suppressing the transition detection on the same tick.
//
// Sequence: spawn Landed → tick (session opens) → switch to flying
// (session ends via quadrant 2) → switch back to Landed (this branch
// must open a fresh session).
func TestSwitchNotInSessionToLandedOpensFreshSession(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	earth := w.Systems[0].FindBody("earth")
	mu := earth.GravitationalParameter()
	primaryR := earth.RadiusMeters()

	// Replace default LEO with a 100km craft (kept from the
	// pre-ADR-0021 setup, when the apoapsis-floor auto-release could
	// muddy switch-handler behavior).
	r := primaryR + 100_000
	v := math.Sqrt(mu / r)
	cLow := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
	cLow.Primary = *earth
	cLow.State = physics.StateVector{
		R: orbital.Vec3{X: r},
		V: orbital.Vec3{Y: v},
		M: cLow.TotalMass(),
	}
	w.Crafts[0] = cLow

	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft (launchpad): %v", err)
	}

	// Step 1: tick to open the initial session.
	w.Tick()
	if !w.LaunchSessionActive {
		t.Fatalf("setup: initial route didn't fire")
	}

	// Step 2: switch to flying craft (#1018: V is kept), then V off.
	w.SetActiveCraftIdx(0)
	w.Tick()
	w.ToggleLaunchView()
	w.Tick()
	if w.LaunchSessionActive {
		t.Fatalf("setup: V off should have ended the session")
	}

	// Step 3: switch back to the Landed craft. Now we're !in-session
	// and switching onto a Landed vessel — quadrant 3 must open a
	// fresh inline session.
	w.SetActiveCraftIdx(1)
	w.Tick()

	if !w.LaunchSessionActive {
		t.Error("quadrant 3: fresh inline session not opened on switch to Landed vessel")
	}
	if w.ViewMode != ViewLaunch {
		t.Errorf("ViewMode = %v, want ViewLaunch (fresh inline session)", w.ViewMode)
	}
	if w.LaunchT0.IsZero() {
		t.Error("LaunchT0 was not stamped by the fresh-inline-session branch")
	}
}

// TestSwitchBetweenFlyingVesselsIsNoOp — switch handler quadrant 4:
// player switches between two flying (non-Landed) vessels with no
// active session. Should be a complete no-op for the ViewLaunch
// state machine — no session opens, ViewMode unchanged, no fields
// touched. Locks the contract that the switch handler doesn't
// spuriously perturb session-irrelevant transitions.
func TestSwitchBetweenFlyingVesselsIsNoOp(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	earth := w.Systems[0].FindBody("earth")
	mu := earth.GravitationalParameter()
	primaryR := earth.RadiusMeters()

	// Two crafts at low circular orbits. Replace default idx 0 + a
	// second craft appended at idx 1.
	craftAt := func(altM float64) *spacecraft.Spacecraft {
		r := primaryR + altM
		v := math.Sqrt(mu / r)
		c := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
		c.Primary = *earth
		c.State = physics.StateVector{
			R: orbital.Vec3{X: r},
			V: orbital.Vec3{Y: v},
			M: c.TotalMass(),
		}
		return c
	}
	w.Crafts[0] = craftAt(80_000)
	w.Crafts = append(w.Crafts, craftAt(120_000))
	w.ActiveCraftIdx = 0

	// Tick once with idx 0 active to seed the shadow (so the next
	// switch is detected, rather than the first-tick snapshot path).
	w.Tick()
	if w.LaunchSessionActive {
		t.Fatalf("setup: session leaked open with no Landed craft and no plant")
	}
	preView := w.ViewMode

	w.SetActiveCraftIdx(1)
	w.Tick()

	if w.LaunchSessionActive {
		t.Error("flying→flying switch opened a session unexpectedly")
	}
	if w.ViewMode != preView {
		t.Errorf("ViewMode = %v, want %v (no-op switch shouldn't touch view)", w.ViewMode, preView)
	}
}

// TestLaunchRouteIgnoresViewLaunchAsPrevView — save-load edge case
// from the v0.11.2 verify pass. The persisted save carries ViewMode
// but not LaunchSessionActive, so a save taken mid-launch reloads
// with `ViewMode=ViewLaunch` and `LaunchSessionActive=false`. The
// first post-load tick then re-fires routeToLaunchView on the
// Landed vessel — and without a guard would capture
// `PrevViewMode = ViewLaunch`, making the switch-end release a no-op
// (it would "restore" back to ViewLaunch).
//
// Guard contract: when ViewMode is already ViewLaunch at the moment
// of route, leave PrevViewMode at whatever it was (its zero value,
// ViewTilted, on a fresh post-load World). A subsequent switch-end
// release restores to that non-ViewLaunch fallback.
func TestLaunchRouteIgnoresViewLaunchAsPrevView(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}

	// Simulate the post-save-load state: ViewMode reloaded as
	// ViewLaunch, but session-scoped flags reset to zero (matching
	// `internal/save/save.go`'s omitempty on session state).
	w.ViewMode = ViewLaunch
	// PrevViewMode and LaunchSessionActive at zero value (ViewTilted,
	// false) — what a fresh World gives us after load.

	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft (launchpad): %v", err)
	}

	w.Tick()

	if !w.LaunchSessionActive {
		t.Fatal("post-load tick: route handler didn't open a session, can't exercise the guard")
	}
	if w.PrevViewMode == ViewLaunch {
		t.Errorf("PrevViewMode = ViewLaunch — guard failed; a switch-end release would 'restore' back to ViewLaunch, a no-op")
	}
	if w.PrevViewMode != ViewFollow {
		t.Errorf("PrevViewMode = %v, want ViewFollow (the zero-value fallback when guard suppresses the capture)", w.PrevViewMode)
	}
}

// TestUndockRenumberIsNotASwitch — the v0.10+ undock path at
// internal/sim/docking.go:330 shifts ActiveCraftIdx down when the
// active craft sits above the dropped slot. The logical active is
// unchanged, only its position in Crafts moved. A pointer-keyed
// shadow correctly treats this as a no-op; an index-keyed shadow
// would spuriously fire the switch handler (re-stamping T0, clearing
// trail/MaxQ/zoom) on every undock.
//
// Without invoking the full undock path, the test directly shifts
// Crafts and ActiveCraftIdx to simulate the renumber while
// preserving the active pointer, then confirms session state stays
// untouched across the next Tick.
func TestUndockRenumberIsNotASwitch(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft (launchpad): %v", err)
	}
	activeCraft := w.ActiveCraft()
	activeIdxBefore := w.ActiveCraftIdx

	// Tick to open the session.
	w.Tick()
	if !w.LaunchSessionActive {
		t.Fatalf("setup: route didn't open a session")
	}
	t0Before := w.LaunchT0
	// Canary above any physically achievable Q (Earth surface ≈ 70 kPa
	// at terminal velocity), so a live updateLaunchMaxQ tick won't
	// ratchet over it. Test checks renumber leaves it alone.
	const canaryMaxQ = 1e9
	w.LaunchMaxQ = canaryMaxQ
	w.LaunchTrail = append(w.LaunchTrail, TrailPoint{LatDeg: 1, LonDeg: 2})

	// Simulate undock renumber: prepend a decoy craft to Crafts so
	// the active's slot shifts up by one. ActiveCraftIdx must follow
	// to keep the logical-active pointer stable (the mirror of
	// docking.go:330's `w.ActiveCraftIdx--` for the post-drop case).
	decoy := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
	w.Crafts = append([]*spacecraft.Spacecraft{decoy}, w.Crafts...)
	w.ActiveCraftIdx = activeIdxBefore + 1

	if w.ActiveCraft() != activeCraft {
		t.Fatalf("setup: active pointer changed across the renumber simulation")
	}

	w.Tick()

	if !w.LaunchSessionActive {
		t.Error("renumber spuriously ended the session")
	}
	if !w.LaunchT0.Equal(t0Before) {
		t.Errorf("LaunchT0 changed across renumber: %v → %v (hand-off must NOT fire)",
			t0Before, w.LaunchT0)
	}
	if w.LaunchMaxQ != canaryMaxQ {
		t.Errorf("LaunchMaxQ = %v, want %v preserved (renumber must not run hand-off clear)", w.LaunchMaxQ, canaryMaxQ)
	}
	if len(w.LaunchTrail) == 0 {
		t.Error("LaunchTrail cleared by spurious hand-off across renumber")
	}
}

// twoFlyingVessels returns a world with flying craft A (idx 0, active, shadow
// seeded) and B (idx 1), for the per-vessel V memory tests (#1001).
func twoFlyingVessels(t *testing.T) *World {
	t.Helper()
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	earth := w.Systems[0].FindBody("earth")
	mk := func(altM float64) *spacecraft.Spacecraft {
		r := earth.RadiusMeters() + altM
		c := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
		c.Primary = *earth
		c.State = physics.StateVector{
			R: orbital.Vec3{X: r},
			V: orbital.Vec3{Y: math.Sqrt(earth.GravitationalParameter() / r)},
			M: c.TotalMass(),
		}
		return c
	}
	w.Crafts[0] = mk(80_000)
	w.Crafts = append(w.Crafts, mk(120_000))
	w.ActiveCraftIdx = 0
	w.Tick()
	return w
}

// TestVesselLeftInVResumesVOnReturn pins #1001: A in V, switch to flying B
// (V kept, #1018), V off on B, back to A: V again, fresh session. Also pins that
// B (V pressed off) stays on the map, that V pressed off on A forgets it, and
// that "switching" to the same index does not invent a memory.
func TestVesselLeftInVResumesVOnReturn(t *testing.T) {
	w := twoFlyingVessels(t)
	w.ToggleLaunchView()
	w.Tick()

	w.CycleActiveCraft(1) // A -> B
	w.Tick()
	w.ToggleLaunchView() // B: V off (the switch itself kept V, #1018)
	w.Tick()
	if w.ViewMode == ViewLaunch || w.LaunchSessionActive {
		t.Fatalf("B had V pressed off: ViewMode=%v session=%v", w.ViewMode, w.LaunchSessionActive)
	}
	w.CycleActiveCraft(-1) // B -> A
	w.Tick()
	if w.ViewMode != ViewLaunch || !w.LaunchSessionActive {
		t.Fatalf("A was left in V: ViewMode=%v session=%v, want ViewLaunch", w.ViewMode, w.LaunchSessionActive)
	}
	// Memory is consumed: A -> B -> A again only returns to V if A was in V again.
	w.ToggleLaunchView() // V pressed off on A
	w.Tick()
	w.CycleActiveCraft(1)
	w.Tick()
	w.CycleActiveCraft(-1)
	w.Tick()
	if w.ViewMode == ViewLaunch || w.LaunchSessionActive {
		t.Errorf("V pressed off on A, yet it came back: ViewMode=%v", w.ViewMode)
	}
	// Same-index switch is not a departure.
	w.ToggleLaunchView()
	w.SetActiveCraftIdx(w.ActiveCraftIdx)
	w.Tick()
	w.ToggleLaunchView() // off
	w.CycleActiveCraft(1)
	w.Tick()
	w.CycleActiveCraft(-1)
	w.Tick()
	if w.ViewMode == ViewLaunch {
		t.Error("same-index switch left a stale V memory")
	}
}

// TestVMemorySurvivesLandedHandoff: A in V hands off onto landed B (existing
// quadrant); the hand-off still keeps the session and re-stamps T0.
func TestVMemoryLandedHandoffStillWorks(t *testing.T) {
	w := twoFlyingVessels(t)
	w.Crafts[1].Landed = true
	w.ToggleLaunchView()
	w.Tick()
	w.Clock.SimTime = w.Clock.SimTime.Add(100e9)
	w.CycleActiveCraft(1)
	w.Tick()
	if w.ViewMode != ViewLaunch || !w.LaunchSessionActive {
		t.Fatalf("hand-off onto landed B dropped V: ViewMode=%v", w.ViewMode)
	}
}
