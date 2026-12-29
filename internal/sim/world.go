package sim

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/recorder"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// World holds the simulation state: loaded systems, active-system index,
// the sim-clock, and — post-C15 — the spacecraft.
type World struct {
	Systems    []bodies.System
	SystemIdx  int
	Calculator orbital.Calculator
	Clock      *Clock

	// Crafts is the slate of player vessels. v0.8.1+: replaces the
	// pre-v0.8.1 single-pointer `Craft` field. Empty when no primary
	// is loaded; otherwise has at least one entry. ActiveCraftIdx is
	// the index of the currently-controlled craft (the one the HUD,
	// manual flight, and node planter all bind to). Cycled via the
	// `[` / `]` keys.
	//
	// All historical call sites that read `w.ActiveCraft()` go through the
	// `ActiveCraft()` accessor below — there's no longer a "the"
	// craft, only "the active one."
	Crafts         []*spacecraft.Spacecraft
	ActiveCraftIdx int

	// NextCraftID is the monotonic source of stable Spacecraft.IDs
	// (v0.14.x / ADR 0012). Stamped onto each craft as it enters the
	// slate; never decremented or reused, so a target bound to an ID
	// can never alias a different vessel after a slate mutation (GH #87).
	// Persisted (save schema v7). Zero is pre-stamp; EnsureCraftIDs
	// initialises it to len(Crafts)+1 and stamps any unstamped craft.
	NextCraftID uint64

	// NameCounters is the highest number ever handed out per name prefix
	// (ADR 0059 decision 7), so nextCraftName never reuses a number after its
	// vessel leaves the slate. Persisted; nil primes from the slate on first use.
	NameCounters map[string]uint64

	// Sites are your own surface sites (ADR 0066): flags planted on a soft
	// touchdown, wrecks on a crash. Persisted (schema v21). NextSiteID is the
	// monotonic id source, never reused.
	Sites      []Site
	NextSiteID uint64
	// SaveID names this game across saves and loads (#891): the site ledger keys
	// ids per save, so it must tell one save's flag 1 from another's. Random,
	// persisted; empty only on a World built by hand.
	SaveID string
	// PartnerSites are other players' sites from the session ledger (ADR 0066
	// decision 5), rebuilt each refreshSession; transient, never saved.
	PartnerSites []PartnerSite

	// NextNodeID is the monotonic source of stable ManeuverNode.IDs
	// (v0.16 / ADR 0016). Stamped onto each node as it is planted; never
	// decremented or reused, so a feature that follows one specific node
	// (Auto-Warp's frozen target) can resolve it across the sortNodes
	// reorder that runs on every plant. Persisted alongside NextCraftID;
	// EnsureNodeIDs primes it past every live node ID and back-fills any
	// node still carrying the zero (pre-field / legacy-save) value.
	NextNodeID uint64

	// AutoWarp is the engaged Auto-Warp driver, or nil when off (v0.16 /
	// ADR 0016). While set, the tick max-seeds clampedWarp and ramps to a
	// frozen target T = BurnStart − autoWarpLeadTime, then hands off to 1×.
	// Transient — never persisted; a save/load mid-warp lands disengaged.
	AutoWarp *AutoWarpTarget

	// LastDockEvent records the most recent fusion for HUD flash
	// + diagnostic. Cleared by app.go after the message is shown.
	// v0.8.3+.
	LastDockEvent *DockEvent

	// LastBumpEvent records the latest hull contact outside the docking
	// gate (ADR 0053 decision 8, bump.go) for the bottom-edge caption.
	// App reads and clears it, same pattern as LastDockEvent. Transient.
	LastBumpEvent *BumpEvent

	// bumpOverlap is the edge-trigger latch of bump.go: the pairs whose
	// hulls are overlapping right now, so a pair bumps once per contact.
	// Transient, never persisted.
	bumpOverlap map[[2]uint64]bool

	// localReArms holds the same-World re-arm-by-leaving latches (#343)
	// armed by Undock for every pair of components it just split apart —
	// checkDocking refuses to re-fuse a latched pair until they clear
	// ReArmDistM or ReArmCeiling of sim-time elapses, or the `c` re-arm key
	// clears it explicitly (World.ReArmDocking, #372). Transient — never
	// persisted (see docking.go's localReArm doc comment); a save/load
	// simply drops any latch in flight, which the along-track separation
	// push (#343) makes an acceptable trade against a save-schema bump.
	localReArms []localReArm

	// dockMagnet is the port capture in progress (ADR 0053 decision 5,
	// docking_magnet.go): the five-second pull between the gate first
	// holding and the dock. Transient, never persisted.
	dockMagnet *dockMagnet

	// ghostDock is the cross-player capture, bump latches and ledger
	// refusals (ADR 0053 slice E, docking_ghost.go). Transient, never saved.
	ghostDock ghostDock

	// LastLaunchReleaseEvent records the most recent ViewLaunch
	// switch-end release so the App can surface an
	// `"launch view off, back on the <prev view> view"` toast. Cleared by
	// app.go after the message fires; same pattern as LastDockEvent.
	// v0.11.0+ (the apoapsis-floor auto-release that also stamped
	// this was retired by ADR 0021 D).
	LastLaunchReleaseEvent *LaunchReleaseEvent

	// LastNodeTargetRefusal records the most recent due target-relative
	// node (or in-flight active burn) that refused to fire because its
	// bound target didn't resolve (#294 review finding 5) — same HUD-
	// flash pattern as LastLocalReArmRefusal: app.go reads and clears it
	// once per fire. Without this refusal, executeDueNodesFor would burn
	// against nodeTargetRelState's zero-value fallback, which
	// DirectionUnitTarget degrades to a direction aimed at (or away
	// from) the primary's centre — a real, fuel-burning maneuver in a
	// bogus direction, not a display glitch. Most reachable via a node
	// planted against a ghost target whose ref survived a save/load
	// (#294) but never re-latched.
	LastNodeTargetRefusal *NodeTargetRefusalEvent

	// PendingBurnFiredEvents queues every planted finite burn that ignited
	// THIS tick (ADR 0048 / decision 4: burn state was otherwise invisible
	// — a node fired and finished in total silence). Stamped by
	// executeDueNodesFor at the same site that sets Craft.ActiveBurn, per
	// craft (not just the active one) — a slice, not a single pointer,
	// because executeDueNodes walks every craft in the slate in one tick,
	// and two crafts igniting the same tick must both flash rather than
	// the second silently clobbering the first's stash. app.go drains
	// (flashes each, in order) and clears the whole slice every TickMsg —
	// same one-shot-per-event contract as LastDockEvent, just N-wide.
	PendingBurnFiredEvents []BurnFiredEvent

	// PendingBurnFinishedEvents queues every finite burn that exhausted
	// THIS tick (ADR 0048 / decision 4), stamped by integrateOneCraft
	// right before it nils Craft.ActiveBurn on the exhausted branch. Same
	// per-tick, per-craft, app.go-drained contract as
	// PendingBurnFiredEvents.
	PendingBurnFinishedEvents []BurnFinishedEvent
	// PendingLandingEvents queues the landing autopilot's touchdowns, out-of-reach
	// landings and crashes for app.go's Event Flash (ADR 0067 decision 5).
	PendingLandingEvents []LandingEvent
	// PendingRecoveryEvents queues a dropped stage that could not be sent home
	// (ADR 0069 decision 12): the refusal N gave. Drained by app.go like the rest.
	PendingRecoveryEvents []RecoveryEvent

	// PendingRaiseEvents queues the commanded raise's end-of-order Event
	// Flashes (ADR 0059 decision 4: complete, argon exhausted, stopped).
	// Same per-tick, app.go-drained contract as PendingBurnFinishedEvents.
	PendingRaiseEvents []RaiseEvent

	// Focus selects what the OrbitView canvas is centered on. Zero value
	// (FocusSystem) matches v0.1.0 behavior.
	Focus Focus

	// Target is the unified pointer-at-the-thing-the-player-is-aiming-at.
	// v0.9.0+: replaces the implicit body-cursor that pre-v0.9 PlanTransfer
	// / PlanInclinationChange consumed via App.selectedBody, and absorbs
	// the rendezvous target-craft idx that v0.9.3 will plumb. Zero value
	// (TargetNone) means no target — every consumer falls back to its
	// kind-less default (equatorial plane, Hohmann no-op).
	Target Target

	// lwCache is the pad Launch Window solver's cache (launch_window.go).
	// Transient: rebuilt lazily, never persisted.
	lwCache launchWindowCache
	// deorbitCache memoises the stop-point forecasts TARGET's miss:/cross: read
	// (deorbit.go).
	deorbitCache deorbitCache
	// impactCache memoises LandBesideReading's free-fall forecast (site_readouts.go).
	impactCache impactCache
	// apRT: the landing autopilot's transient per-vessel cue cache (ADR 0067);
	// lastSimDelta is the sim step of the tick in progress, for its light test.
	apRT            map[uint64]*apRuntime
	recRT           map[uint64]*recoveryRuntime // the cutoff solver's per-vessel state (recovery.go)
	noShipFollow    bool                        // test hook: a ship stays where it was stationed, to replay a fixture fitted before #998
	recoverySolves  int                         // reserve solves actually run, for the count test
	aimEvals        int                         // aimOffset flights run, for the cost test (R5)
	shortfalls      map[shortfallKey]error      // refused N presses already searched (deorbit.go)
	skipShortfall   bool                        // set while the drop presses N: no need search
	boostRising     bool                        // the cutoff's aim has needed the full scan: windowed solves (deorbit.go)
	boostRisingSeen bool                        // set by a solve that fell through to it
	boostWarmDV     float64                     // the cutoff's last root, the next solve's start (0: cold); recovery.go
	navErrorOff     bool                        // test seam: no computer's-site error, so geometry guards read the site itself
	lastSimDelta    time.Duration
	impactSolves    int // forecasts actually run, for the hit-count test

	// planChain memoises the HUD's chained node walk (plan_chain.go).
	planChain planChainCache

	// tpnSolves counts plane-crossing solves (target_plane_cache.go).
	tpnSolves int
	tpnCache  planeCrossingCache

	// NavMode selects the reference frame the SAS axis hotkeys
	// interpret against (KSP-style nav-ball mode cycle). Zero value
	// (NavOrbit) reproduces the pre-v0.9.3 behavior. Cycled via the
	// `;` hot-key; auto-snaps to NavOrbit when a craft target is
	// dropped. v0.9.3+.
	NavMode NavMode

	// ViewMode selects the canvas projection basis. v0.6.4+; v0.10.6+
	// ViewFollow became the zero-value default (ADR 0079). Set via
	// the `v` hot-key; saved by name (#1135).
	ViewMode ViewMode

	// Zooms is Zoom Memory (ADR 0042), here so that a save carries it.
	Zooms []ZoomEntry
	// ViewSaved: this world was loaded from a save that names its view.
	ViewSaved bool

	// ProxReturnView is the ViewMode the player jumped into Proximity
	// View from (ADR 0043) — what the toggling jump key restores on the
	// way back out, so the round trip lands the player on the same map
	// they left. Deliberately its own field rather than sharing
	// PrevViewMode with the ViewLaunch session: the two can be live at
	// the same time (jump to Proximity from the chase-cam) and one slot
	// would let the second entry clobber the first's return address.
	// Not saved: a load points it at the map view (RestoreView).
	ProxReturnView ViewMode

	// ChaseReturnView is the same for the chase view (ADR 0080). ChaseYaw swings
	// its camera round the vessel and ChaseLift is added to ChaseLiftDefaultDeg;
	// the { } and > < keys nudge them there. Per-session UI state, not persisted.
	ChaseReturnView     ViewMode
	ChaseYaw, ChaseLift float64

	// proxHint is the once-per-crossing state behind the Proximity View
	// hint chip (ADR 0043) — see proximity.go. Session state; never
	// persisted, and its zero value is the correct cold start.
	proxHint proximityHint
	// landTrack is the landing view's latched right-hand axis (ADR 0067 S3).
	landTrack landTrack

	// navAuto is the edge memory behind the automatic navball-frame
	// switches (#601, nav_auto.go). Transient: never saved.
	navAuto navAutoState

	// ViewTilt carries the polar tilt θ and yaw φ (degrees) that
	// ViewTilted applies to the projection basis. v0.10.6+. Per-
	// session UI state — not persisted. NewWorld seeds defaults via
	// DefaultViewTilt(); struct-literal Worlds (test fixtures) get
	// the {0, 0} zero value, which evaluates to an identity rotation
	// and therefore behaves the same as ViewTop.
	ViewTilt ViewTilt

	// FollowYaw (degrees) turns ViewFollow about its depth axis; the { } keys
	// nudge it in follow view. Per-session UI state, not persisted, and not
	// shared with ViewTilt.Phi.
	FollowYaw float64

	// FollowLift (degrees) is added to FollowLiftDefaultDeg for how far
	// ViewFollow's camera sits above the orbit plane; the > < keys nudge it in
	// follow view (World.NudgeFollowLift). Per-session UI state, not
	// persisted, and not shared with ViewTilt.Theta.
	FollowLift float64

	// LaunchSessionActive is the v0.11.0+ ViewLaunch session sentinel.
	// True between the per-tick route handler firing on an active-slot
	// Landed-false→true transition and the manual `v` cycle out (or a
	// switch onto a flying vessel — ADR 0021 D retired the apoapsis-
	// floor auto-release). Distinguished from
	// PrevViewMode because PrevViewMode's zero value (ViewFollow)
	// collides with "no session" — the boolean is the unambiguous
	// signal that session-scoped state (PrevViewMode, LaunchT0,
	// LaunchMaxQ, LaunchTrail) is meaningful. Per-session
	// UI state; not persisted (RestoreView opens a new one for a save
	// made in the launch view).
	LaunchSessionActive bool

	// PrevViewMode is the ViewMode the player was in when the route
	// handler routed into ViewLaunch — restored by the switch-end
	// release (a manual `v` cycle advances instead of restoring).
	// Meaningful only when LaunchSessionActive == true. Not persisted.
	PrevViewMode ViewMode

	// LaunchT0 is the sim-time stamp the route handler captured when
	// the current session opened — the anchor for the HUD T+ readout.
	// Meaningful only when LaunchSessionActive == true. Re-stamped on
	// active-vessel-switch hand-off (treating the new active as a
	// fresh launch from the switch moment). Not persisted.
	LaunchT0 time.Time

	// LaunchMaxQ is the peak dynamic pressure (Pa) observed across the
	// current session — the HUD's max-Q readout. Cleared by the route
	// handler at session open. Not persisted.
	LaunchMaxQ float64

	// LaunchMaxQAltM is the altitude (m) at which LaunchMaxQ was
	// measured — the mark the ascent Q-band chip (issue #348 §3 / ADR
	// 0043) draws on its vertical scale. Ratcheted alongside LaunchMaxQ
	// in updateLaunchMaxQ; cleared everywhere LaunchMaxQ is. Zero is
	// ambiguous with "measured at the pad", so callers gate on LaunchMaxQ
	// > 0 (AscentQBand.HasMaxQ) rather than testing this field directly.
	// Not persisted.
	LaunchMaxQAltM float64

	// LaunchTrail is the breadcrumb buffer of body-fixed (lat, lon,
	// alt) samples the chase-cam scene re-projects each render so the
	// trace visibly rotates with the body. FIFO cap 256, sampled at
	// 1 s sim-time cadence. Cleared by the route handler at session
	// open and by the switch-end release / hand-off. Not persisted.
	LaunchTrail []TrailPoint

	// lastActiveCraft + wasActiveLanded are per-tick shadows owned by
	// the ViewLaunch state machine (internal/sim/view_launch.go).
	// Pointer-keyed (not index) so undock slot-renumbering at
	// docking.go:330 doesn't fire a spurious switch handler — the
	// logical active is unchanged, only its position in Crafts moved.
	// Both reset to zero values on save-load (the post-load shadow
	// reconciliation is part of save_apply, not tracked here).
	lastActiveCraft *spacecraft.Spacecraft
	wasActiveLanded bool

	// InstantSAS opts back into the legacy instantaneous-attitude
	// path. v0.10.0+ makes rate-limited slew the DEFAULT (zero value
	// = false = slew on); toggling this true restores the pre-v0.10
	// "magic SAS" snap (the byte-identical regression baseline). Like
	// ViewMode it is a per-session UI preference — NOT persisted; a
	// reload returns to the slew default. Surfaced as a new hot-key +
	// navball [MODE] MANUAL/AUTO tag (binding is the app/render
	// slice's call).
	InstantSAS bool

	// LastTransfer (v0.12.x) records the dual-strategy Δv comparison from
	// the most recent intra-primary [H] auto-plant (combined fused-Lambert
	// vs split raise+plane-change), for the HUD flash. Not persisted —
	// a transient UI artifact of the last plant. See PlanTransfer / ADR 0005.
	LastTransfer TransferComparison

	// rcsPuffs is a small ring of recent RCS pulses, surfaced by the
	// orbit canvas as a fading marker for visual feedback. v0.8.0
	// ships a placeholder visual; v0.8.2 replaces it with per-thruster
	// glyphs once craft visual differentiation lands.
	rcsPuffs   [rcsPuffCap]rcsPuff
	rcsPuffIdx int
	rcsPuffLen int

	// Missions are pass/fail objectives evaluated against World state
	// each Tick. Seeded from the embedded starter catalog at NewWorld
	// time; Status fields progress as the player flies. v0.6.5+.
	Missions []missions.Mission

	// GroundStations is the CommNet ground-station catalog (v0.23 / ADR
	// 0027): the home-body DSN ring plus any user overlay, loaded at
	// NewWorld. Each station co-rotates with its body; its world position
	// is computed on demand (the connectivity graph slice). Data-driven —
	// extra stations or stations on other bodies are just catalog entries.
	// Not persisted (rebuilt from the catalog on load).
	GroundStations []GroundStationPreset

	// Ghosts are other players' craft evaluated at THIS world's
	// sim-time (v0.27 S5, ADR 0034 — Kepler ghosts). Written each tick
	// by the multiplayer serve layer from the session store; empty in
	// single-player. Render-only and transient: never persisted, never
	// physically interactive, already gated to this world's active
	// system by the writer.
	Ghosts []Ghost

	// CoWarp is the transient proximity co-warp slate (v0.28 S1, ADR
	// 0034 §5): written each tick by the serve layer from ComputeCoWarp,
	// read by clampedWarp for the min-over-coupled-players clamp. Same
	// contract as Ghosts — serve-written, transient, never persisted,
	// zero-value (uncoupled) in single-player.
	CoWarp CoWarpState

	// RendezvousArm is the viewer's outgoing Rendezvous Warp intent (v0.29
	// S1, ADR 0034 v0.29 addendum; a standing mutual intent since #252):
	// the partner Engaged toward and the CURRENT waypoint's encounter
	// sim-time — it survives reaching τ, which only advances the waypoint.
	// Set by EngageRendezvousWarp, read by ComputeCoWarp for the
	// mutual-arm couple trigger and by the serve layer to relay the
	// intent. Transient like CoWarp/AutoWarp — never persisted, cleared on
	// cancel, on the proximity handoff at couple range, and on partner
	// disconnect; nil in single-player.
	RendezvousArm *RendezvousArm

	// SeatHold is set by the UI while this seat's own pause menu holds the
	// clock (B11 review L-mp). While true, a partner-driven unpause (the
	// Rendezvous Warp mutual arm, Sync) must not run the clock under the
	// card: it records SeatHoldUnpause instead, and the UI applies it when
	// the hold is released. Transient, never persisted.
	SeatHold bool
	// SeatHoldUnpause is true when an unpause arrived while SeatHold was set.
	SeatHoldUnpause bool

	// RendezvousInvite is the incoming half of the mutual arm (v0.29 S2):
	// a peer armed toward the viewer who has not Engaged back yet.
	// Refreshed each tick by DriveRendezvousWarp from the co-warp peer
	// set; the orbit HUD renders the persistent join prompt from it. Nil
	// while the viewer holds an outgoing arm (pairwise MVP — respond or
	// cancel first) and once the committed τ has passed. An invite across
	// a subspace gap survives with Blocked set (#250) — attributable but
	// not joinable. Transient, serve-written like CoWarp.
	RendezvousInvite *RendezvousInvite

	// RendezvousHold freezes the viewer's effective warp while the shared
	// coast runs and the armed partner is GENUINELY PAUSED (their clock
	// stopped, ahead >= 0) — v0.29 review, narrowed by #395 (ADR 0045
	// S2): a leader who has merely pulled ahead of a live, un-paused
	// partner is no longer an outright freeze here, see RendezvousPaced.
	// A hard freeze for a stopped partner is still correct — there is no
	// rate to pace to. Set each tick by DriveRendezvousWarp, read by
	// clampedWarp — a member of the Effective-≤-Selected clamp family.
	// Transient, serve-written.
	RendezvousHold bool

	// RendezvousPaced / RendezvousPaceWarp (#395, ADR 0045 S2) replace
	// the old drift branch of RendezvousHold: instead of freezing the
	// leader outright the instant it pulls ahead of the partner's
	// reported subspace time, the leader's ceiling glides continuously
	// down to 0 as the gap grows toward rendezvousPaceCeilingSec — full
	// rate at zero gap, paced back as the gap widens, deliberately short
	// of coWarpSubspaceToleranceSec so there is deadband before
	// sameSubspace would release the pair (Part 3). Fixes #279: the old
	// binary hold at the SAME constant the couple gate used produced
	// negative feedback with no deadband — sprint to the wall, freeze to
	// 0, repeat every relay-report cycle. RendezvousPaced is true
	// whenever the ramp is actively capping (ahead > 0); RendezvousPaceWarp
	// is the ceiling clampedWarp applies while it's set — meaningless
	// otherwise. Set each tick by DriveRendezvousWarp (holdRendezvousLeader),
	// read by clampedWarp and the RENDEZVOUS chip. Transient, serve-written
	// like RendezvousHold.
	RendezvousPaced    bool
	RendezvousPaceWarp float64

	// RendezvousPartnerAway mirrors the armed partner's live Away state
	// (#253, ADR 0036): their session still flies — a Commitment Reprieve
	// holds it open — but nobody is at the controls. Set each tick by
	// DriveRendezvousWarp from the co-warp peer slate, rendered by the
	// RENDEZVOUS chip as a standing line; Away is a state that lasts
	// hours by design, so the flight view must not depend on the 6 s
	// went-quiet SessionEvent to know it. Transient, serve-written like
	// RendezvousHold.
	RendezvousPartnerAway bool

	// RendezvousWait classifies why an armed Rendezvous Warp has not
	// started coasting (#250): genuinely waiting on the partner vs a
	// subspace gap someone warped open (with the signed Δt saying who is
	// ahead). Set each tick by DriveRendezvousWarp, read by the armed
	// RENDEZVOUS chip so it stops blaming the partner for a self-made
	// gap. Transient, serve-written like RendezvousHold.
	RendezvousWait RendezvousWait

	// RendezvousRate is the terminal phase's standing rate slate (ADR 0037
	// §2): the viewer's seat, the ceiling the pair's rate is held to, and
	// who is holding it. Set each tick by DriveRendezvousWarp, read by
	// clampedWarp (another member of the Effective-≤-Selected family) and
	// by the RENDEZVOUS chip, which renders the holder so a locked warp key
	// always explains itself. Transient, serve-written like RendezvousHold;
	// the zero value is every solo tick.
	RendezvousRate RendezvousRateState

	// RendezvousDegraded / RendezvousApproachM are the hold-τ degrade slate
	// (v0.29 S1): while the shared coast runs, DriveRendezvousWarp
	// recomputes the approach at the committed τ each tick and sets
	// Degraded when the encounter has worsened past a recent baseline by
	// more than an encounter-scaled bar (#251 — see degradeSlipFrac /
	// degradeRebaseAfter in cowarp.go). ApproachM is the live approach
	// for the S2 warning chip. Transient, serve-written like CoWarp.
	RendezvousDegraded  bool
	RendezvousApproachM float64

	// RendezvousMutualUnplanned mirrors whether the partner has Engaged
	// back while the standing agreement has no plan yet (ADR 0045 S7,
	// #400 — Tau.IsZero(), see RendezvousUnplanned): the RENDEZVOUS chip's
	// unplanned state uses this to say "mutual, holding for a plan"
	// instead of "waiting for them to join" once they have. Set each tick
	// by DriveRendezvousWarp; false whenever the arm has a real plan (Tau
	// non-zero), is in the terminal phase (Approach), or doesn't exist.
	// Transient, serve-written like RendezvousHold.
	RendezvousMutualUnplanned bool

	// Session and SessionEvents are the multiplayer roster slate and
	// recent join/leave/sync moments (v0.27 S6) — same contract as
	// Ghosts: serve-layer written, screen read, transient, nil/empty
	// in single-player.
	Session       *SessionInfo
	SessionEvents []SessionEvent

	// ChatLines is the viewer's slice of the transient chat ring
	// (ADR 0035) — same contract as SessionEvents, but its own ring on
	// the serve side so chat volume can never evict session moments.
	ChatLines []ChatLine

	// DockGuest is set when one of this player's craft rides in another
	// player's live stack (Docked-as-Guest, v0.28 S5, ADR 0034 §6). The
	// serve layer writes it each tick from the dock ledger; the guest's
	// whole subspace is then warp-coupled (min-wins) to the stack via
	// CoWarpState.WithDockCoupling folded into CoWarp, so the guest can
	// always slam 1× and burn but can't out-warp the owner. nil when not
	// a guest. Transient, never persisted (the persisted cross-ref lives
	// in the session directory). Also drives the tui: Undock while a
	// DockGuest is set signals the owner to split, rather than a local
	// Undock.
	DockGuest *DockGuestLink

	// dockGuestFollowedRef is the last FocusGhost ref FollowDockGuestStack
	// itself force-wrote (#331). Comparing the desired ref against THIS —
	// not against the live w.Focus — is what lets a player-initiated Focus
	// change (f/g, Spectate, a fresh spawn) release the rider's follow
	// camera until the ridden stack itself changes: see
	// FollowDockGuestStack in docking_guest.go. Transient camera
	// bookkeeping, never persisted.
	dockGuestFollowedRef Focus

	// LastSyncArrival is set when a Sync warp reaches its target time
	// (v0.27 S7) and cleared by the serve wrapper after firing the
	// arrival chips. Transient, like LastDockEvent.
	LastSyncArrival *SyncArrival

	// LastRendezvousArrival is set when a Rendezvous Warp coast reaches a
	// waypoint inside proximity couple range — the handoff that ends the
	// standing intent (v0.29 S1, #252) — and cleared by the serve wrapper
	// after firing the arrival chip. Transient, like LastSyncArrival.
	LastRendezvousArrival *RendezvousArrival

	// LastRendezvousWaypoint is set when the coast reaches a waypoint
	// OUTSIDE couple range and advances to a newly derived encounter
	// (#252) — the intent continues. Consumed by the serve wrapper for
	// the waypoint chip. Transient, like LastRendezvousArrival.
	LastRendezvousWaypoint *RendezvousWaypoint

	// CommGraph is the cached per-tick CommNet connectivity result (v0.23 /
	// ADR 0027): which unmanned probes currently reach a ground station.
	// Rebuilt each Tick by RecomputeCommGraph after physics; read by
	// CanCommandCraft + coverage objectives + the comms HUD. Transient.
	CommGraph *CommGraph

	// siteCov is the SiteCoverage memo (ADR 0065 decision 4). Transient.
	siteCov    siteCovMemo
	siteCovAlt siteCovMemo // second slot: a second lap's memo

	// stagedThisSession latches once the player decouples a stage; it
	// feeds the mission evaluator's outcome context (ADR 0025). Session
	// scoped (not persisted) — outcome objectives that need it land in a
	// later slice. v0.21+.
	stagedThisSession bool

	// recentActions is the event-objective sink (ADR 0025 §6, v0.21): the
	// semantic gameplay actions the TUI input layer recorded since the last
	// mission-eval tick. Appended by RecordAction (downward from tui),
	// consumed + drained by evaluateMissions each tick. Session scoped, not
	// persisted.
	recentActions []missions.Action

	// missionFailMsg / missionFailUntil drive the checklist chip's
	// transient failure flash (ADR 0025 §5 / Slice 5, v0.21). When a mission
	// transitions InProgress→Failed, evaluateMissions records a player-facing
	// message ("<name> failed: <reason>") and a wall-clock deadline
	// missionFailFlashWindow out; MissionFailFlash reports it active until the
	// deadline passes, after which the chip advances to the next mission. The
	// deadline is wall-clock, not sim-time, so it expires even if the player
	// pauses the instant they fail. Session scoped, not persisted.
	missionFailMsg   string
	rungDoneUntil    time.Time
	lastRungDoneID   string
	missionFailUntil time.Time

	// commBlockedUntil drives the "NO SIGNAL" transient (v0.23 / ADR 0027):
	// set when a player command is gated on an unmanned vessel that has no
	// network connection. Wall-clock deadline like missionFailUntil; the
	// HUD reads CommBlockedFlash. Session scoped, not persisted.
	commBlockedUntil time.Time

	// burnKeyFoundLit: the engine was burning when the last `b` arrived, so the
	// Flight Recording can tell a cut from a press that did nothing.
	burnKeyFoundLit bool

	// enabledMissionPrograms gates which mission programs (ADR 0025 §2 Program
	// tag) the evaluator and player surface treat as active (v0.21 Slice 7).
	// A nil map means "all programs enabled" — the back-compat default for
	// tests and any path that never configured it; the tui pushes the real set
	// (possibly empty = nothing active) from the persisted Tutorial/Challenges
	// toggles via SetEnabledMissionPrograms. An untagged mission (Program == "")
	// is never gated. Session scoped, not persisted (the toggles live in
	// settings.json).
	enabledMissionPrograms map[string]bool

	// soiCheckCounter throttles primary-reevaluation — we only need to
	// check every few ticks, not every Verlet sub-step.
	soiCheckCounter int

	// rendezvousCache stores the most recent v0.10.2 rendezvous
	// advisory keyed by (activeIdx, targetIdx, sim-time). Per-frame
	// HUD callers (TARGET HUD ACH-CA block) hit this; the Lambert
	// scan + NextClosestApproach verification only runs on cache
	// miss. See internal/sim/rendezvous.go for the policy.
	rendezvousCache rendezvousAdvisoryCache

	// trail is a ring buffer of recent craft samples for the vessel-
	// position-trail render. Each sample stores the primary's body ID
	// and the craft's position *in that primary's frame* (v0.5.4) — at
	// render time the inertial position is reconstructed via
	// BodyPosition(primary). Pre-v0.5.4 stored heliocentric inertial
	// directly, which made the trail a heliocentric trace rather than
	// following the craft's apparent orbit around its primary.
	//
	// trailLen ≤ trailCap is the live count. trailAccumSec is sim-time
	// accrued since the last sample — we sample at trailIntervalSec,
	// not every tick, so trail length covers ~trailCap × trailIntervalSec
	// of sim history regardless of warp.
	trail         [trailCap]trailSample
	trailIdx      int
	trailLen      int
	trailAccumSec float64

	// Recording is the Active Vessel's open Flight Recording (ADR 0062), nil
	// when recording is off. RecordingsDir (empty = off) and
	// RecordingWindowDays are set by the caller (tui/serve) before
	// OpenActiveRecording; SetActiveCraftIdx swaps the file under the dir.
	Recording           *recorder.Recording
	recBg               map[uint64]*recSlot // fix K: background vessels' open files, by vessel ID
	RecordingsDir       string
	RecordingWindowDays int
	// GameFolder names this game's folder under the recordings dir (v0.63.3;
	// "" = none yet). A save carries it, so a load continues the same folder.
	GameFolder string
	// RecordingFault is the first write/open error of the Flight Recording
	// (#817), "" when none or already drained. app.go flashes and clears it;
	// recFaulted keeps it to one flash per World.
	RecordingFault string
	recFaulted     bool
	rec            recState
	recMarker      string          // row written first time each vessel's file opens
	recMarked      map[uint64]bool // vessels whose file already got the marker
	recPending     []pendingRow    // SITE trim/aim rows waiting for the post-press readout
	recReset       bool            // the next RecordInputChanges is a `|` reset
}

// trailSample captures the craft's position in its primary's frame at
// the moment of capture. The primary may differ across samples (an
// SOI crossing changes which body the craft is bound to); each sample
// is independently re-translated at render time.
type trailSample struct {
	primaryID string
	relR      orbital.Vec3
}

const (
	trailCap         = 200
	trailIntervalSec = 10.0

	// rcsPuffCap is the number of recent RCS pulses retained for
	// visual feedback; rcsPuffTTL is how long (sim seconds) each puff
	// remains visible before the canvas drops it. v0.8.0+.
	rcsPuffCap = 12
	rcsPuffTTL = 3.0
)

// rcsPuff captures one fired RCS pulse for the canvas-side renderer.
// v0.8.3+: tracks the craft pointer rather than a primary-frame
// position snapshot — the puff visually emanates from the craft's
// thruster nozzle and tracks the craft as it moves rather than
// being left behind in inertial space (an exhaust cloud is the
// physically correct model, but for game-feedback the player wants
// to see "what direction did I just nudge?" anchored to the craft
// glyph, not floating away).
type rcsPuff struct {
	craft *spacecraft.Spacecraft
	dir   orbital.Vec3 // unit anti-thrust direction (where exhaust goes)
	at    time.Time    // sim-time when the pulse fired
}

// FreshGameStart is the clock a brand-new game opens at (#1077): with the
// Right view it shows the Americas in daylight.
var FreshGameStart = time.Date(2000, time.February, 24, 10, 51, 43, 0, time.UTC)

// OpenFreshGame puts a new default game on its first view: the Right view
// at FreshGameStart, centred on the vessel's planet. NewWorld stays at J2000 in the Follow view so tests and
// loaded games are unchanged; the app calls this for a brand-new game.
func (w *World) OpenFreshGame() {
	w.ViewMode = ViewRight
	w.Clock.SimTime = FreshGameStart
	w.Clock.RotationTime = FreshGameStart
	if c := w.ActiveCraft(); c != nil {
		for i, b := range w.System().Bodies {
			if b.ID == c.Primary.ID {
				w.Focus = Focus{Kind: FocusBody, BodyIdx: i}
			}
		}
	}
}

// NewWorld loads the embedded systems, seeds clock at J2000 + 50 ms base
// step, and spawns a spacecraft in LEO around Sol's Earth.
func NewWorld() (*World, error) {
	systems, err := bodies.LoadAll()
	if err != nil {
		return nil, fmt.Errorf("load systems: %w", err)
	}
	if len(systems) == 0 {
		return nil, fmt.Errorf("no systems loaded")
	}
	w := &World{
		Systems:   systems,
		SystemIdx: 0,
		Clock:     NewClock(bodies.J2000, 50*time.Millisecond),
		ViewTilt:  DefaultViewTilt(),
		SaveID:    NewSaveID(),
	}
	w.Calculator = orbital.ForSystem(w.System())

	// v0.6.5: seed missions from the starter catalog. v0.21 (ADR 0025):
	// LoadAll merges the embedded catalog with any user overlay and never
	// hard-fails on a bad overlay file (it surfaces as a Failed
	// placeholder mission), so this stays non-fatal — missions are an
	// additive feature and shouldn't block worldgen.
	if cat, err := missions.LoadAll(); err == nil {
		w.Missions = missions.Clone(cat.Missions)
	}

	// v0.23 / ADR 0027: load the CommNet ground-station catalog (embedded
	// DSN ring + user overlay). Non-fatal — a bad overlay file is skipped
	// with a warning and the embedded ring still loads; comms is additive
	// and must not block worldgen. Warnings are surfaced at startup
	// (cmd/main.go) like the other overlay catalogs.
	w.GroundStations, _ = LoadGroundStations()

	// Spawn spacecraft in LEO. v0.1: craft is always in Sol.
	// v0.8.1+: spawned into the multi-craft slate; subsequent craft
	// arrive via SpawnCraft (`n` keystroke) or staging.
	earth := w.Systems[0].FindBody("Earth")
	if earth != nil {
		seed := spacecraft.NewInLEO(*earth)
		seed.SystemIdx = 0 // v0.16 / ADR 0015: the seed Vessel is bound to Sol.
		w.Crafts = []*spacecraft.Spacecraft{seed}
		// v0.6.1: open with the camera focused on the craft. The
		// system-wide view (FocusSystem) at heliocentric scale shows
		// nothing useful for a craft in LEO — the player has to cycle
		// focus before the orbit even renders. Spawning in
		// FocusCraft puts the live orbit + maneuver previews in
		// frame from the first tick.
		w.Focus = Focus{Kind: FocusCraft}
	}
	w.EnsureCraftIDs() // stamp the initial craft + prime NextCraftID (ADR 0012)
	w.EnsureNodeIDs()  // prime NextNodeID (ADR 0016); the seed craft has no nodes yet
	return w, nil
}

// ActiveCraft returns the currently-controlled craft, or nil if no
// craft is loaded. v0.8.1+. All historical call sites that read
// `w.ActiveCraft()` now go through this accessor.
func (w *World) ActiveCraft() *spacecraft.Spacecraft {
	if len(w.Crafts) == 0 {
		return nil
	}
	if w.ActiveCraftIdx < 0 || w.ActiveCraftIdx >= len(w.Crafts) {
		return nil
	}
	return w.Crafts[w.ActiveCraftIdx]
}

// CycleActiveCraft advances ActiveCraftIdx by delta (typically +1
// or -1), wrapping at the slate's boundaries. No-op when fewer than
// two craft are loaded. v0.8.1+.
func (w *World) CycleActiveCraft(delta int) {
	n := len(w.Crafts)
	if n < 2 {
		return
	}
	idx := (w.ActiveCraftIdx + delta) % n
	if idx < 0 {
		idx += n
	}
	w.SetActiveCraftIdx(idx) // a hand burn lives on its vessel and keeps burning (playtest 2026-11-12)
}

// SwitchToCraftIdx jumps control directly to the craft at idx
// (0-based), backing the numbered craft-slot keys (1..9 → idx
// 0..8). Unlike CycleActiveCraft it does not wrap: a slot key with
// no craft behind it (idx ≥ len(Crafts)) or a request for the
// already-active craft is a no-op. Returns true only when the
// active craft actually changed. v0.12.0+.
func (w *World) SwitchToCraftIdx(idx int) bool {
	if idx < 0 || idx >= len(w.Crafts) || idx == w.ActiveCraftIdx {
		return false
	}
	w.SetActiveCraftIdx(idx)
	return true
}

// SetActiveCraftIdx switches control to the craft at idx, syncing
// per-craft Target so each vessel keeps its own target binding
// across switches (v0.9.3 polish). Outgoing's live `w.Target`
// is checkpointed onto the outgoing craft, then `w.Target` is
// reloaded from the incoming craft's stored Target. NavMode follows
// the same rule through Spacecraft.NavFrame (ADR 0067 P22): World.NavMode
// is the active vessel's live frame, stored on switch-away and restored
// (then reconciled) on switch-to.
//
// Caller is responsible for bounds-checking idx against
// len(Crafts); out-of-range idx is treated as "no checkpoint, no
// load" so spawn paths that assign before any craft exists don't
// touch w.Target.
func (w *World) SetActiveCraftIdx(idx int) {
	if idx >= 0 && idx < len(w.Crafts) {
		w.recordActiveSwitch(w.Crafts[idx]) // last row of the vessel being left
		defer w.swapRecording()
	}
	if w.ActiveCraftIdx >= 0 && w.ActiveCraftIdx < len(w.Crafts) {
		if outgoing := w.Crafts[w.ActiveCraftIdx]; outgoing != nil {
			outgoing.Target = w.Target
			outgoing.NavFrame = int(w.NavMode)
			if idx != w.ActiveCraftIdx {
				outgoing.LeftInLaunchView = w.ViewMode == ViewLaunch
			}
			// Review LOW 59: the standing dry-throttle order belongs to the
			// vessel being flown; walking away drops it (nothing on screen
			// shows it on a non-active vessel, and a later space press
			// must not relight a stale order).
			if idx != w.ActiveCraftIdx {
				outgoing.DryOrder = false
			}
		}
	}
	w.ActiveCraftIdx = idx
	if idx >= 0 && idx < len(w.Crafts) {
		if incoming := w.Crafts[idx]; incoming != nil {
			// v0.16 / ADR 0015: the camera follows the Active Vessel's
			// System. Snap the view to the incoming Vessel's System,
			// recreating the Calculator and resetting Focus exactly as
			// CycleSystem does, so the Vessel you fly is always in frame.
			// Guarded against an out-of-range SystemIdx (a corrupt save)
			// so it can't panic w.Systems[...].
			if incoming.SystemIdx >= 0 && incoming.SystemIdx < len(w.Systems) && incoming.SystemIdx != w.SystemIdx {
				w.SystemIdx = incoming.SystemIdx
				w.Calculator = orbital.ForSystem(w.System())
				w.ResetFocus()
			}
			w.Target = incoming.Target
			w.NavMode = NavMode(incoming.NavFrame)
			w.reconcileNavMode()
			return
		}
	}
	w.Target = spacecraft.Target{}
	w.reconcileNavMode()
}

// System returns the currently active system.
func (w *World) System() bodies.System { return w.Systems[w.SystemIdx] }

// systemForCraft returns the System a Vessel is bound to (v0.16 / ADR
// 0015). The integrator resolves the body LIST and SOI table against this
// rather than the currently-viewed System, so a Vessel's primary can only
// switch to a body in its own System — never get yanked onto a Sol body by
// a view-/Sol-hardcoded check. Body POSITIONS and VELOCITIES in those
// paths resolve through ephemerisFor (the Vessel's own System + Calculator),
// so they are exact whether or not that System is the viewed one.
// Clamps to Sol (index 0) for a nil craft or an out-of-range SystemIdx (a
// corrupt binding) rather than panicking.
func (w *World) systemForCraft(c *spacecraft.Spacecraft) bodies.System {
	if c != nil && c.SystemIdx >= 0 && c.SystemIdx < len(w.Systems) {
		return w.Systems[c.SystemIdx]
	}
	return w.Systems[0]
}

// CycleSystem advances to the next system (wraps). Recreates the calculator.
// v0.16 / ADR 0015: this is a browse-only "telescope" view toggle — the
// Active Vessel does NOT follow. Cycling to a System that isn't the Active
// Vessel's hides the flight HUD (CraftVisibleHere is false there) and shows
// that System's map; switching active (SetActiveCraftIdx) or cycling back
// snaps the view home. This browse-then-spawn flow is also the only way to
// get a Vessel into another System: a spawned Vessel binds to the *viewed*
// System at spawn time. Resets focus to system-wide because body indices
// don't carry across systems.
func (w *World) CycleSystem() {
	w.SystemIdx = (w.SystemIdx + 1) % len(w.Systems)
	w.Calculator = orbital.ForSystem(w.System())
	w.ResetFocus()
}

// CraftVisibleHere reports whether the Active Vessel should be drawn in the
// currently-viewed system. v0.16 / ADR 0015: true iff the Active Vessel is
// bound to the viewed System. The camera follows the Active Vessel
// (SetActiveCraftIdx snaps w.SystemIdx), so this is normally true; it goes
// false only while the player is browsing another System via CycleSystem.
func (w *World) CraftVisibleHere() bool {
	c := w.ActiveCraft()
	return c != nil && c.SystemIdx == w.SystemIdx
}

// BodyPosition returns the inertial position (m) of a body in the
// current system at the current sim time. Convenience wrapper over
// BodyPositionAt at w.Clock.SimTime.
func (w *World) BodyPosition(b bodies.CelestialBody) orbital.Vec3 {
	return w.BodyPositionAt(b, w.Clock.SimTime)
}

// BodyPositionAt returns the inertial position (m) of a body at an
// arbitrary sim time. Primary (index 0) is anchored at origin;
// bodies with ParentID resolve recursively as parent + position-
// relative-to-parent. v0.8.2.x: the time-aware variant lets the
// chained-prediction path snapshot bodies at each node's actual
// trigger time rather than at SimTime, which fixes inclination
// previews on multi-day transfers (Luna moves ~30° in 3 days, so
// using SimTime body positions misplaces the arrival rebase by
// the same amount).
func (w *World) BodyPositionAt(b bodies.CelestialBody, t time.Time) orbital.Vec3 {
	return bodyPositionIn(w.System(), w.Calculator, b, t)
}

// bodyPositionIn is BodyPositionAt against an explicit System and its
// Calculator, so a Vessel in a non-viewed System resolves parents and
// mean anomalies in its own System (audit 2026-10-18 item 7).
func bodyPositionIn(sys bodies.System, calc orbital.Calculator, b bodies.CelestialBody, t time.Time) orbital.Vec3 {
	if b.SemimajorAxis == 0 {
		return orbital.Vec3{}
	}
	M := calc.CalculateMeanAnomaly(b, t)
	E := orbital.SolveKepler(M, b.Eccentricity)
	nu := orbital.TrueAnomaly(E, b.Eccentricity)
	el := orbital.ElementsFromBody(b)
	rRel := orbital.PositionAtTrueAnomaly(el, nu)
	if b.ParentID == "" {
		return rRel
	}
	parent := sys.ParentOf(b)
	if parent == nil {
		// Malformed ParentID — fall back to top-level treatment.
		return rRel
	}
	return bodyPositionIn(sys, calc, *parent, t).Add(rRel)
}

// ephemerisFor returns the System and Calculator a Vessel's body
// positions must be resolved with: its own, not the viewed one.
func (w *World) ephemerisFor(c *spacecraft.Spacecraft) (bodies.System, orbital.Calculator) {
	sys := w.systemForCraft(c)
	if sys.Name == w.System().Name {
		return sys, w.Calculator
	}
	return sys, orbital.ForSystem(sys)
}

// bodyPosRelTo returns b's position relative to primary at t in the viewed
// System. See bodyPosRelToIn.
func (w *World) bodyPosRelTo(b, primary bodies.CelestialBody, t time.Time) orbital.Vec3 {
	return bodyPosRelToIn(w.System(), w.Calculator, b, primary, t)
}

// bodyPosRelToIn returns b's position relative to primary at t, in an
// explicit System and its Calculator (a Vessel in a non-viewed System
// resolves in its own). When primary is b's parent that is b's own Kepler
// position (one solve); otherwise it is the difference of the two
// heliocentric positions.
func bodyPosRelToIn(sys bodies.System, calc orbital.Calculator, b, primary bodies.CelestialBody, t time.Time) orbital.Vec3 {
	if b.ParentID != primary.ID {
		return bodyPositionIn(sys, calc, b, t).Sub(bodyPositionIn(sys, calc, primary, t))
	}
	M := calc.CalculateMeanAnomaly(b, t)
	E := orbital.SolveKepler(M, b.Eccentricity)
	return orbital.PositionAtTrueAnomaly(orbital.ElementsFromBody(b), orbital.TrueAnomaly(E, b.Eccentricity))
}

// stillInPrimary is stillInPrimaryIn against the viewed System.
func (w *World) stillInPrimary(sys *bodies.System, cur bodies.CelestialBody, r orbital.Vec3, t time.Time) bool {
	return stillInPrimaryIn(sys, w.Calculator, cur, r, t)
}

// stillInPrimaryIn reports whether a craft at r (relative to cur) is inside
// cur's SOI and in none of cur's children's, i.e. FindPrimary would return
// cur. sys and calc are the craft's own System and ephemeris. shortcut:
// assumes sibling SOIs do not overlap (true for shipped systems), upgrade
// if a system ships overlapping sibling SOIs.
func stillInPrimaryIn(sys *bodies.System, calc orbital.Calculator, cur bodies.CelestialBody, r orbital.Vec3, t time.Time) bool {
	root := sys.Bodies[0]
	if cur.ID != root.ID {
		parent := sys.ParentOf(cur)
		if parent == nil {
			parent = &root
		}
		if r.Norm() > physics.SOIRadius(cur, *parent) {
			return false
		}
	}
	for _, b := range sys.Bodies[1:] {
		p := sys.ParentOf(b)
		if p == nil || p.ID != cur.ID {
			continue
		}
		if r.Sub(bodyPosRelToIn(*sys, calc, b, cur, t)).Norm() <= physics.SOIRadius(b, cur) {
			return false
		}
	}
	return true
}

// BodySOIRadius returns b's parent-relative sphere-of-influence radius in
// the viewed system — a moon's SOI against its planet, a planet's against
// the system root — falling back to the root when ParentID doesn't
// resolve, exactly as physics.FindPrimary sizes its spheres. This is the
// one radius the SOI Ring draws at and the framing fallbacks floor to
// (ADR 0021 C, issue #143): computing it against the system root instead
// hands a moon the absurd Sun-relative value the SOIRadius / FindPrimary
// comments warn about. 0 for the system primary itself (no orbital data).
func (w *World) BodySOIRadius(b bodies.CelestialBody) float64 {
	sys := w.System()
	parent := sys.ParentOf(b)
	if parent == nil {
		parent = sys.Primary()
	}
	if parent == nil {
		return 0
	}
	return physics.SOIRadius(b, *parent)
}

// CraftInertial returns the spacecraft's inertial position (Sun-centered)
// for rendering on the heliocentric canvas. Adds craft's primary-centric
// position to the primary's inertial position.
func (w *World) CraftInertial() orbital.Vec3 {
	if w.ActiveCraft() == nil {
		return orbital.Vec3{}
	}
	primaryPos := w.BodyPosition(w.ActiveCraft().Primary)
	return primaryPos.Add(w.ActiveCraft().State.R)
}

// Tick advances sim-time one base step (scaled by warp factor) and
// integrates the spacecraft with velocity-Verlet sub-stepping so each
// sub-step is < 1/100th of the current orbital period.
func (w *World) Tick() {
	if w.Clock.Paused {
		w.flushPendingRows() // a press while paused is stamped now, not at the first tick after resume
		return
	}
	// v0.6.0: resolve any event-relative nodes against the live orbit
	// before the warp-clamp + dispatch pass, so freshly-resolved
	// trigger times participate in the finite-burn warp clamp below.
	// Resolution is idempotent: nodes already resolved are skipped.
	w.resolveEventNodes()

	// v0.16 / ADR 0016: advance or release the Auto-Warp target before
	// the warp clamp reads it, so this tick's rate reflects the result
	// (a reached / invalidated target hands back to Selected Warp here).
	w.resolveAutoWarp()

	// Apply SOI warp cap per plan §C21: if the current warp × base-step
	// would force the integrator to exceed its 1024-sub-step cap, reduce
	// effective warp this tick. Doesn't change the clock's displayed warp
	// (user still sees the level they picked); just prevents numerical
	// blow-up at pathologically high warps inside short-period orbits.
	effWarp := w.clampedWarp()
	simDelta := time.Duration(float64(w.Clock.BaseStep) * effWarp)

	// v0.5.12: clamp simDelta to land exactly on the next finite-burn
	// TriggerTime if it falls within this tick. At high warp the tick
	// otherwise overshoots the trigger by hundreds of seconds — the
	// burn fires late and EndTime (= TriggerTime + Duration) leaves a
	// shrunken burn window. Without this clamp, even centered planning
	// gets cut short and apoapsis falls way short. Pure free-flight
	// ticks (no upcoming finite burn) are unaffected.
	if w.ActiveCraft() != nil {
		nextBurn := w.nextFiniteBurnTrigger()
		if !nextBurn.IsZero() {
			until := nextBurn.Sub(w.Clock.SimTime)
			if until > 0 && until < simDelta {
				simDelta = until
			}
		}
	}
	w.lastSimDelta = simDelta
	w.Clock.SimTime = w.Clock.SimTime.Add(simDelta)
	// RotationTime is the drawn spin's clock. It moves with SimTime at every
	// warp, so the ground drawn under a vessel is the ground the physics puts
	// there (it used to be capped at 10000x and lag for the rest of the session).
	// World.Tick mutates SimTime directly rather than through Clock.Advance, so
	// it is advanced here too.
	w.Clock.RotationTime = w.Clock.RotationTime.Add(simDelta)

	if len(w.Crafts) > 0 {
		// Integrate every craft in the slate. Each craft owns its
		// own Nodes / ActiveBurn / ManualBurn / AttitudeMode /
		// EngineMode (v0.8.1+), so a planted burn fires on the craft
		// it was planted for, regardless of which craft the player
		// happens to be flying when it triggers.
		for _, c := range w.Crafts {
			if c == nil {
				continue
			}
			w.integrateOneCraft(c, simDelta)
		}
		w.executeDueNodes()
		w.soiCheckCounter++
		if w.soiCheckCounter >= 20 {
			w.soiCheckCounter = 0
			for _, c := range w.Crafts {
				if c == nil {
					continue
				}
				w.maybeSwitchPrimaryFor(c)
			}
		}
		w.maybeRecordTrail(simDelta.Seconds())
		w.pruneRCSPuffs()
		// v0.8.3+: docking proximity check fires after integration
		// + node dispatch so two craft converging under a planted
		// rendezvous burn can fuse on the same tick the maneuver
		// completes. The result (success / which partners) is
		// stashed on World.LastDockEvent for the HUD flash — DockCrafts
		// populates it directly (#421) rather than this caller
		// reconstructing it here, since by this point the slate has
		// already changed shape and the dropped partner's identity is
		// gone.
		if _, _, docked := w.checkDocking(); !docked {
			w.checkBumps() // ADR 0053 decision 8: hulls that touch outside the gate bounce
		}
	}
	// Mission eval runs every tick — even with an empty slate — so the event
	// sink is drained each tick regardless of crafts (ADR 0025 §6). It
	// early-returns when there's no active craft after draining, so actions
	// recorded during an empty-slate window can't survive to latch a
	// freshly-active event objective on the first post-spawn tick.
	//
	// v0.23 / ADR 0027: rebuild the CommNet connectivity graph after
	// physics (positions are final) and before mission eval (coverage
	// objectives read it). Gates command of unmanned vessels via
	// CanCommandCraft. Cheap at the typical few-vessels + 3-stations scale.
	w.recordSample(simDelta)
	w.RecomputeCommGraph()
	w.evaluateMissions()
	// v0.11.0+: per-tick ViewLaunch route/release state machine.
	// Runs after integration so the post-tick Landed state is
	// authoritative (engine ignition clears Landed inside
	// integrateOneCraft; this needs to see that). Cheap when no
	// session is active and no Landed transition is in progress.
	w.tickLaunchView()
	// ADR 0043: step the Proximity View hint's crossing state machine
	// last, on final post-integration positions, so the range it gates on
	// is the one the TARGET chip is about to display.
	w.updateProximityHint()
	// #601: the navball frame follows the flight, on edges only.
	w.updateAutoNavMode()
}

// NodeTargetRefusalEvent records the latest target-relative node (or
// active burn) that refused to fire for want of a resolvable target
// (#294 review finding 5). CraftName lets the message identify which
// vessel's plan is stalled when the player isn't currently flying it
// (executeDueNodesFor walks every craft's own nodes independently).
type NodeTargetRefusalEvent struct {
	When      time.Time
	CraftName string
	// Cancelled marks a NEVER-resolvable refusal (#294 review finding 2):
	// a due node's LOCAL target craft is gone from the slate for good
	// (end-flight), or a node's/burn's ghost ref matched one
	// reconcileTargetLock's watchdog already gave up on — as opposed to
	// an ordinary pending-resolvable stall that might still re-latch.
	// The HUD message differs ("node cancelled" vs "burn held off") so
	// the player knows whether to keep waiting or replan.
	Cancelled bool
	// NoEngine marks a node cancelled because the vessel has no thrust
	// (Audit 18), not because a target went away.
	NoEngine bool
}

// BurnFiredEvent records a planted finite burn's ignition for the Event
// Flash app.go raises (ADR 0048 / decision 4). NodeIndex is the fired
// node's 0-based ordinal within its craft's Nodes slice at fire time
// (matches the "node #N" convention used elsewhere, e.g.
// FrameTransition.NodeIndex), so the message can say "node 1 firing".
type BurnFiredEvent struct {
	When      time.Time
	CraftName string
	NodeIndex int
	DV        float64
}

// BurnFinishedEvent records a finite burn's exhaustion for the matching
// Event Flash (ADR 0048 / decision 4). DV is the node's original planned
// Δv (ActiveBurn.PlannedDV), the same figure BurnFiredEvent reported at
// ignition — not DVRemaining, which reads ~0 by the time the burn tears
// down. NodesRemaining is the craft's own queued-node count immediately
// after this burn's node was stripped from Nodes, for the "N remaining"
// half of the wording.
type BurnFinishedEvent struct {
	When           time.Time
	CraftName      string
	NodeIndex      int
	DV             float64
	NodesRemaining int
}

// DockEvent records the latest fuse for HUD-side messaging. v0.8.3+.
type DockEvent struct {
	When          time.Time
	CraftIdx      int    // active partner's index (becomes the composite slot)
	PartnerIdx    int    // index of the partner that was removed
	CompositeName string // name of the resulting composite craft
	// PartnerName / ComponentCount (#421) name the identity that just got
	// folded in and the resulting composite's total Docked Component count,
	// so app.go can announce an auto-fuse in the same voice Undock already
	// uses ("docked with S-IVB-1 — now 1 vessel, 2 components") instead of
	// the bare "composite: <name>" the flash carried before. Captured in
	// DockCrafts (before the drop slot is gone) rather than re-derived
	// here — by the time World.Tick reads LastDockEvent back the slate has
	// already changed shape.
	PartnerName    string
	ComponentCount int
}

// evaluateMissions steps each mission against the live craft state.
// Mission.Evaluate walks the mission's ordered objectives, mutating
// per-objective and per-mission Status in place; terminal states are
// sticky, so missions already Passed/Failed are cheap no-ops. v0.6.5+;
// v0.21 (ADR 0025) the unit is a Mission of ordered Objectives.
func (w *World) evaluateMissions() {
	// Drain the event-action sink every tick regardless of mission state:
	// actions recorded while no objective was active must not pile up and
	// later latch a freshly-active event objective (ADR 0025 §6), and the
	// slice must not grow unbounded. Reslice to [:0] keeps the backing array.
	defer func() { w.recentActions = w.recentActions[:0] }()
	if len(w.Missions) == 0 || w.ActiveCraft() == nil {
		return
	}
	ctx := w.missionEvalContext()
	// requires gates the evaluator, not just the ladder display (ADR 0025 §8,
	// v0.21 Slice 6): skip any mission whose prerequisites haven't Passed so
	// its objectives can't latch out of order. The passed set is snapshotted
	// before the loop, so a prerequisite that passes this tick only unlocks
	// its dependents on the next tick (one 50 ms step — imperceptible).
	passed := missions.PassedSet(w.Missions)
	for i := range w.Missions {
		// Program gating (ADR 0025 §2 / Slice 7): a mission in a disabled
		// program is inert — not evaluated, never fails, never flashes.
		if !w.MissionProgramEnabled(w.Missions[i].Program) {
			continue
		}
		if !w.Missions[i].RequirementsMet(passed) {
			continue
		}
		prev := w.Missions[i].Status
		w.Missions[i].Evaluate(ctx)
		// A fresh InProgress→Passed transition arms the green "done" flash
		// and remembers which rung it was (#594). Transient: a load never
		// re-arms it, LastFinishedRung re-derives from the saved statuses.
		if prev == missions.InProgress && w.Missions[i].Status == missions.Passed {
			w.lastRungDoneID = w.Missions[i].ID
			w.rungDoneUntil = time.Now().Add(rungDoneFlashWindow)
		}
		// A fresh InProgress→Failed transition arms the chip's failure flash
		// (ADR 0025 §5). Naming the reason needs the failed objective: scan
		// for it and ask which opt-in fail_on condition fired.
		if prev == missions.InProgress && w.Missions[i].Status == missions.Failed {
			var reason missions.FailCondition
			if o, ok := w.Missions[i].FailedObjective(); ok {
				if r, ok := o.FailReason(ctx); ok {
					reason = r
				}
			}
			w.flagMissionFailure(w.Missions[i].Name, reason)
		}
	}
}

// missionFailFlashWindow is how long (wall-clock) the checklist chip flashes
// a just-failed mission before advancing to the next active one. Wall-clock,
// not sim-time, so it still expires if the player pauses on failure.
const missionFailFlashWindow = 4 * time.Second

// flagMissionFailure records that mission `name` just died for `reason`, so
// the checklist chip can flash it for missionFailFlashWindow. The newest
// failure overwrites any prior flash. A blank reason yields a bare
// "<name> failed" (no opt-in condition matched the failed objective).
func (w *World) flagMissionFailure(name string, reason missions.FailCondition) {
	if reason != "" {
		w.missionFailMsg = name + " failed: " + reason.Label()
	} else {
		w.missionFailMsg = name + " failed"
	}
	w.missionFailUntil = time.Now().Add(missionFailFlashWindow)
}

// MissionFailFlash returns the active failure-flash text and true while a
// just-failed mission is still within its flash window, or ("", false)
// once the window has elapsed (or none has failed). The player surface (the
// checklist chip) reads this each frame. v0.21 Slice 5 (ADR 0025 §5).
func (w *World) MissionFailFlash() (string, bool) {
	return missionFailFlashActive(w.missionFailMsg, w.missionFailUntil, time.Now())
}

// missionFailFlashActive is the pure window predicate behind MissionFailFlash,
// split out so the time-window logic is testable without wall-clock.
func missionFailFlashActive(msg string, until, now time.Time) (string, bool) {
	if msg == "" || !now.Before(until) {
		return "", false
	}
	return msg, true
}

// RecordAction appends a semantic gameplay action to the per-tick event sink
// the mission evaluator drains (ADR 0025 §6/§7, v0.21). Called downward by the
// TUI input layer after it resolves a keybinding to an action — so events are
// rebinding-proof and `missions` never imports `tui`. No-op-safe to call when
// no mission is loaded (the sink is drained each tick anyway).
func (w *World) RecordAction(a missions.Action) {
	w.recordAction(a)
	w.recentActions = append(w.recentActions, a)
}

// SetEnabledMissionPrograms replaces the set of active mission programs — the
// tui pushes this from the persisted Tutorial/Challenges toggles (ADR 0025 §2
// / v0.21 Slice 7). A nil map is treated as "all programs enabled" (the
// back-compat default); pass an empty non-nil map to disable every tagged
// program (a fresh sandbox with nothing opted in).
func (w *World) SetEnabledMissionPrograms(programs map[string]bool) {
	w.enabledMissionPrograms = programs
}

// MissionProgramEnabled reports whether missions tagged with the given program
// are active. An untagged mission (program == "") is always active; an
// unconfigured World (nil set) treats every program as enabled. v0.21 Slice 7.
func (w *World) MissionProgramEnabled(program string) bool {
	if w.enabledMissionPrograms == nil || program == "" {
		return true
	}
	return w.enabledMissionPrograms[program]
}

// missionEvalContext snapshots the read-only slice of World state the
// mission evaluator needs, all relative to the Active Vessel. Returns the
// zero EvalContext when there's no active craft. The resource/outcome
// fields (fuel, monoprop, Δv, crashed, node/target/staged flags) are
// populated even though no v0.21 state-objective kind reads them yet — the
// slice-3 failure semantics and slice-4 outcome steps depend on a complete
// context. v0.21 (ADR 0025).
func (w *World) missionEvalContext() missions.EvalContext {
	c := w.ActiveCraft()
	if c == nil {
		return missions.EvalContext{}
	}
	// Surface coordinates: same source of truth integrateLanded pins to,
	// so the mission evaluates against the craft's actual landed position.
	lat, lon := c.SurfaceLatLon()
	ctx := missions.EvalContext{
		PrimaryID:          c.Primary.ID,
		PrimaryRadiusM:     c.Primary.RadiusMeters(),
		PrimaryMu:          c.Primary.GravitationalParameter(),
		PrimaryOrbitFloorM: OrbitFloorForCraft(c),
		State:              c.State,
		SimTime:            w.Clock.SimTime,
		Landed:             c.Landed,
		SurfaceLatDeg:      lat,
		SurfaceLonDeg:      lon,
		Crashed:            c.Crashed,
		FuelKg:             c.ActiveStageFuel(),
		MonopropKg:         c.Monoprop,
		DvBudget:           c.RemainingDeltaV(),
		TotalFuelKg:        c.Fuel, // summed all-stage propellant (out_of_fuel)
		Docked:             len(c.DockedComponents) > 0,
		HasNode:            len(c.Nodes) > 0,
		HasTarget:          w.Target.Kind != spacecraft.TargetNone,
		Staged:             w.stagedThisSession,
		RecentActions:      w.recentActions,
		// #426: gates for the Flight School event-objective Require* fields.
		TargetBodyID:      w.boundTargetBodyID(),
		TargetIsCraft:     w.Target.Kind == spacecraft.TargetCraft,
		HasOverBudgetNode: activeCraftHasOverBudgetNode(c),
		OnPad:             c.OnPad,
		SiteCoverage: func(pid string, lat, lon, lapS, stepS float64) (float64, bool) {
			m, ok := w.SiteCoverage(pid, lat, lon, lapS, stepS)
			return m.Fraction(), ok
		},
	}
	// v0.23 / ADR 0027: project the CommNet graph down for coverage
	// objectives (the missions package never imports sim).
	if w.CommGraph != nil {
		ctx.ActiveConnected = w.CommGraph.HasConnection(c.ID)
		ctx.ConnectedRelayCount = w.ConnectedRelayCount()
	}
	// Target-craft relative state (rendezvous), against the player's
	// current target slot in the active craft's frame. Only when a craft
	// (not a body) is targeted, so non-rendezvous play skips the solve.
	if w.Target.Kind == spacecraft.TargetCraft {
		if rT, vT, ok := w.TargetStateRelativeToActivePrimary(); ok {
			ctx.HasTargetCraft = true
			ctx.TargetRangeM = c.State.R.Sub(rT).Norm()
			ctx.TargetRelSpeedMs = c.State.V.Sub(vT).Norm()
		}
	}
	return ctx
}

// boundTargetBodyID resolves World.Target to a catalog body ID when it's
// bound to a body, or "" otherwise (no target, a craft, a site, or a stale
// out-of-range index). #426: the missions package can't do this lookup
// itself (Target lives on spacecraft/sim, not missions), so World does it
// once here for the event-objective RequireTargetBodyID gate.
func (w *World) boundTargetBodyID() string {
	if w.Target.Kind != spacecraft.TargetBody {
		return ""
	}
	sys := w.System()
	if w.Target.BodyIdx <= 0 || w.Target.BodyIdx >= len(sys.Bodies) {
		return ""
	}
	return sys.Bodies[w.Target.BodyIdx].ID
}

// activeCraftHasOverBudgetNode reports whether ANY node currently planted on
// c is an Over-budget Node (ADR 0047 §2, via ManeuverNode.OverBudget) — the
// signal #426's RequireBudgetOK event-objective gate reads. Shares the exact
// predicate the NODES chip and planner list mark with, rather than forking
// it a third time.
func activeCraftHasOverBudgetNode(c *spacecraft.Spacecraft) bool {
	if c == nil {
		return false
	}
	for _, n := range c.Nodes {
		if _, over := n.OverBudget(c); over {
			return true
		}
	}
	return false
}

// ConnectedRelayCount returns how many relay-antenna craft in the slate
// currently reach a ground station, via the cached CommGraph (v0.23 / ADR
// 0027). Factored out of missionEvalContext (which feeds the
// relay_coverage evaluator) so the MISSION chip's live "relays online N/3"
// row (#426) reads the exact same count rather than re-deriving it. Returns
// 0 before the first CommGraph build. Own slate only: a partner's relay (a
// ghost, ADR 0066 decision 13) carries traffic in the graph but is never
// counted here, so Relay Constellation still counts your own relays.
func (w *World) ConnectedRelayCount() int {
	if w.CommGraph == nil {
		return 0
	}
	n := 0
	for _, oc := range w.Crafts {
		if oc != nil && oc.AntennaKind == spacecraft.AntennaRelay && w.CommGraph.HasConnection(oc.ID) {
			n++
		}
	}
	return n
}

// ActiveMission returns the first in-progress mission whose requirements are
// met — the rung the player is actually working on — or nil if none qualifies
// (all passed/failed/locked, or none loaded). v0.6.5+. The requires gate (ADR
// 0025 §8, v0.21 Slice 6) matters because the evaluator now skips locked
// missions, so a locked mission stays InProgress forever: without this gate
// the in-flight chip (the only caller) could surface a locked mission with
// frozen progress while the ladder screen — which classifies the same mission
// as locked — shows a different active card. Both surfaces now share one
// definition of "active". Used by the HUD to surface a single-line status.
// rungDoneFlashWindow is how long (wall-clock) the standing "done" row
// flashes green after a rung completes: the mirror of missionFailFlashWindow.
const rungDoneFlashWindow = missionFailFlashWindow

// LastFinishedRung names the most recently finished rung of the active
// rung's program, for the MISSION box's standing "done" row (#594, GS Q5).
// Derived from persisted Mission.Status, so it survives save/load with no
// new field: this session's newest completion wins when there is one,
// otherwise the last Passed mission of that program in catalog order (the
// ladder order for Flight School). ok is false when no rung is active or
// none of its program has finished yet.
func (w *World) LastFinishedRung() (name string, ok bool) {
	active := w.ActiveMission()
	if active == nil {
		return "", false
	}
	if w.lastRungDoneID != "" {
		for i := range w.Missions {
			m := &w.Missions[i]
			if m.ID == w.lastRungDoneID && m.Status == missions.Passed && m.Program == active.Program {
				return m.Name, true
			}
		}
	}
	for i := len(w.Missions) - 1; i >= 0; i-- {
		m := &w.Missions[i]
		if m.Status == missions.Passed && m.Program == active.Program {
			return m.Name, true
		}
	}
	return "", false
}

// ExpireRungDoneFlash ends the done flash now (the standing row stays).
// Lets tests step past the wall-clock window without sleeping.
func (w *World) ExpireRungDoneFlash() { w.rungDoneUntil = time.Time{} }

// RungDoneFlash reports whether a rung finished within the last
// rungDoneFlashWindow (wall-clock, so it expires while paused). Armed only
// by a live InProgress to Passed transition in evaluateMissions, never by a
// load, so it fires once per rung.
func (w *World) RungDoneFlash() bool {
	return !w.rungDoneUntil.IsZero() && time.Now().Before(w.rungDoneUntil)
}

func (w *World) ActiveMission() *missions.Mission {
	passed := missions.PassedSet(w.Missions)
	for i := range w.Missions {
		if w.Missions[i].Status == missions.InProgress &&
			w.MissionProgramEnabled(w.Missions[i].Program) &&
			w.Missions[i].RequirementsMet(passed) {
			return &w.Missions[i]
		}
	}
	return nil
}

// LadderSendoff returns the one-line "complete" message the player surface
// (ladder screen active-card slot + MISSION chip) shows once a whole
// Program's rungs are all Passed, and whether it should offer a one-key
// switch to the Challenge ladder (#426 item F, decision 9). Only fires when
// there's no other active rung to show — ActiveMission() nil — so a
// still-in-progress Challenge rung always takes precedence over a completed
// Flight School's sendoff; the Challenge ladder's own completion sendoff
// takes precedence over Flight School's (finishing everything beats
// finishing just the tutorial). Purely derived from Mission.Status; no new
// persisted state.
func (w *World) LadderSendoff() (text string, offerChallenges bool, ok bool) {
	if w.ActiveMission() != nil {
		return "", false, false
	}
	if w.programComplete(missions.ProgramChallenge) {
		return "CHALLENGE LADDER COMPLETE", false, true
	}
	if w.programComplete(missions.ProgramTutorial) {
		return "FLIGHT SCHOOL COMPLETE", !w.MissionProgramEnabled(missions.ProgramChallenge), true
	}
	return "", false, false
}

// programComplete reports whether every mission tagged with the given
// Program has Passed. False when the catalog carries no mission for that
// Program at all (nothing to be "complete"). Independent of whether the
// Program is currently enabled — a player who finished Flight School and
// then switched it off in Settings should still see it as complete.
func (w *World) programComplete(program string) bool {
	any := false
	for i := range w.Missions {
		if w.Missions[i].Program != program {
			continue
		}
		any = true
		if w.Missions[i].Status != missions.Passed {
			return false
		}
	}
	return any
}

// nextFiniteBurnTrigger returns the BurnStart sim-time of the soonest
// pending finite-burn node (Duration > 0), or the zero time if no
// finite-burn node is queued. v0.5.14+: BurnStart is TriggerTime -
// Duration/2, so the Tick clamp lands on the moment the integrator
// will actually fire the engine, not on the (later) burn-center
// TriggerTime that the HUD displays.
func (w *World) nextFiniteBurnTrigger() time.Time {
	var best time.Time
	// v0.8.1+: walk every craft's node list — a planted burn on a
	// non-active craft still needs to clamp warp to its trigger
	// moment so the integrator doesn't overshoot.
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		for _, n := range c.Nodes {
			if n.Duration <= 0 {
				continue
			}
			if !n.IsResolved() {
				continue
			}
			t := n.BurnStart()
			if best.IsZero() || t.Before(best) {
				best = t
			}
		}
	}
	return best
}

// maybeRecordTrail appends the craft's current state (in its primary's
// frame) to the trail ring buffer when trailIntervalSec of sim time
// has elapsed since the last sample. Storing primary-relative R and
// re-translating at render time keeps the trail aligned with the
// craft's apparent orbit around its primary — pre-v0.5.4 we stored
// heliocentric inertial directly, which made LEO trails appear to
// drift through space at Earth's orbital speed (~30 km/s).
//
// The sim-time gating means trail density stays roughly constant
// across warp levels — at warp=1 we sample every ~10 sim seconds
// (≈200 ticks), at warp=10000× every ~10 sim seconds (≈one tick).
// Either way the visible trail covers trailCap × trailIntervalSec
// ≈ 33 minutes of sim history.
func (w *World) maybeRecordTrail(secs float64) {
	w.trailAccumSec += secs
	if w.trailAccumSec < trailIntervalSec {
		return
	}
	w.trailAccumSec = 0
	w.trail[w.trailIdx] = trailSample{
		primaryID: w.ActiveCraft().Primary.ID,
		relR:      w.ActiveCraft().State.R,
	}
	w.trailIdx = (w.trailIdx + 1) % trailCap
	if w.trailLen < trailCap {
		w.trailLen++
	}
}

// CraftTrail returns the trail samples in oldest-to-newest order,
// each translated into current-tick inertial coordinates via
// BodyPosition(sample.primary). The returned slice is a fresh copy —
// callers can iterate / reverse safely. Empty when the craft has
// just spawned and hasn't accumulated trailIntervalSec of sim time
// yet.
//
// Note: the inertial positions returned here move with the body each
// frame — a stationary LEO craft over 100 ticks produces samples whose
// raw stored .relR is identical, but whose translated inertial drifts
// with Earth. The trail effectively floats with the primary, which is
// what the player sees (Earth is fixed at canvas center under
// FocusBody, and the trail loops around it).
func (w *World) CraftTrail() []orbital.Vec3 {
	if w.trailLen == 0 {
		return nil
	}
	sys := w.System()
	out := make([]orbital.Vec3, w.trailLen)
	start := w.trailIdx - w.trailLen
	if start < 0 {
		start += trailCap
	}
	for i := 0; i < w.trailLen; i++ {
		s := w.trail[(start+i)%trailCap]
		// Re-translate to current inertial. Primary lookup falls back
		// to system primary if the recorded ID isn't found (e.g. a
		// system swap removed the body — defensive, shouldn't normally
		// happen).
		var primaryPos orbital.Vec3
		if b := sys.FindBody(s.primaryID); b != nil {
			primaryPos = w.BodyPosition(*b)
		}
		out[i] = primaryPos.Add(s.relR)
	}
	return out
}

// clampedWarp returns min(selected warp, max warp allowed by the step-size
// guard, burn-warp cap if a finite burn is active). max = (1024 sub-steps
// × period/100) / base_step. Active-burn cap = 10× per designdocs/terminal-space-program/plan.md
// §Time-warp UX — finite burns at >10× warp would let the integrator
// blast past the EndTime in a single tick and lose temporal resolution.
func (w *World) clampedWarp() float64 {
	selected := w.Clock.Warp()
	if w.ActiveCraft() == nil {
		// No craft to clamp against — return the player's own selected
		// warp untouched. The Auto-Warp max-seed below is deliberately
		// skipped here: with none of the clamps (period guard, approach
		// ramps) able to run, forcing the top factor would have nothing
		// to ramp it back down before a burn.
		//
		// Exception (v0.28 S5): a Docked-as-Guest player who handed their
		// only craft over into another player's stack has an empty slate
		// but is still warp-coupled to that stack (min-wins, folded onto
		// CoWarp). Honour that clamp here so the guest can't out-warp the
		// owner while flying nothing — undock-anytime depends on the seam
		// times staying locked.
		if w.CoWarp.Coupled && w.CoWarp.MinWarp > 0 && selected > w.CoWarp.MinWarp {
			selected = w.CoWarp.MinWarp
		}
		// #244: a coupled guest flying nothing still owns a subspace clock,
		// so the same one-tick-inside-the-window bound applies here too.
		if cap := w.subspaceStepCap(); cap > 0 && selected > cap {
			selected = cap
		}
		return selected
	}
	// v0.16 / ADR 0016: while Auto-Warp is engaged (and not paused) the
	// driver max-seeds the "selected" baseline to the top warp factor and
	// lets every clamp below pick the real rate — it never touches
	// Clock.WarpIdx. Paused keeps the 0 from Clock.Warp() so a paused
	// engaged driver freezes time rather than racing ahead.
	if w.autoWarpEngaged() && !w.Clock.Paused {
		selected = WarpFactors[len(WarpFactors)-1]
	}
	// v0.29 review: rendezvous hold — while the shared coast runs and the
	// armed partner is paused or behind-diverged, the leader's time
	// freezes entirely (an effective pause without touching Clock.Paused
	// or Selected Warp). DriveRendezvousWarp owns the flag; releasing it
	// restores exactly the state the player had.
	if w.RendezvousHold {
		return 0
	}
	// #395 (ADR 0045 S2): the leader's ceiling glides down as it pulls
	// ahead of the partner's reported subspace time, rather than
	// freezing outright at the boundary (that was the #279 bang-bang —
	// see RendezvousPaced's doc). Only ever reduces; every clamp below
	// still applies on top of it.
	if w.RendezvousPaced && selected > w.RendezvousPaceWarp {
		selected = w.RendezvousPaceWarp
	}
	// ADR 0037 §2: inside a rendezvous agreement's TERMINAL phase the
	// pair's rate is the initiator's selection. The copilot's own selection
	// is not the pair's rate — their seat FOLLOWS, so max-seed the baseline
	// exactly as the Auto-Warp driver does and let the ceiling below (and
	// every physical clamp after it) pick the real number. Not while paused:
	// a copilot's pause is a brake like any other, and Clock.Warp()'s 0
	// carries it. Only when there is a ceiling to follow — an initiator
	// whose report hasn't reached us yet publishes none, and following
	// nothing would be a free ride to the top of the ladder.
	if rr := w.RendezvousRate; rr.Seat != RendezvousSeatNone {
		if rr.Seat == RendezvousSeatCopilot && rr.PartnerRate > 0 && !w.Clock.Paused {
			selected = WarpFactors[len(WarpFactors)-1]
		}
		if rr.PartnerRate > 0 && selected > rr.PartnerRate {
			selected = rr.PartnerRate
		}
		// The copilot's own brake is read live off the arm, not off the
		// relayed slate, so their key takes effect on the very next tick.
		if b, ok := w.rendezvousBrakeFactor(); ok && selected > b {
			selected = b
		}
	}
	// v0.28 S1 (ADR 0034 §5): proximity co-warp. While the active craft
	// is coupled to a nearby same-subspace player, Effective Warp is the
	// min over the coupled players' Effective warps — a partner's 10×
	// burn cap (or lower selection) propagates so both step in lock, and
	// chains propagate hop-by-hop because each reports its post-clamp
	// rate. Another member of the Effective-≤-Selected family; the
	// couple/decouple gate + hysteresis live in ComputeCoWarp, here we
	// only take the min. Placed before the burn/period clamps so those
	// can only reduce further, and before the degenerate-period early
	// return so a coupled clamp still applies there. The MinWarp > 0
	// guard is load-bearing (#248): an engaged rendezvous coast couples
	// with MinWarp 0 — no min-wins over the partner's stale report —
	// and resolves its rate from the max-seed above bounded by the
	// step cap and approach ramp below.
	if w.CoWarp.Coupled && w.CoWarp.MinWarp > 0 && selected > w.CoWarp.MinWarp {
		selected = w.CoWarp.MinWarp
	}
	// #244: min-wins above only propagates a partner's *reported* rate,
	// which is always at least a tick stale — it cannot stop the tick that
	// leaves the subspace in the first place. Bound the per-tick advance to
	// a fraction of the same-subspace window so the couple survives long
	// enough for that clamp to apply. Placed alongside it, before the
	// burn/period clamps, so those can only reduce further.
	if cap := w.subspaceStepCap(); cap > 0 && selected > cap {
		selected = cap
	}
	// Any craft in flight in a finite or manual burn forces the
	// 10× cap — high warp during thrust would let the integrator
	// blast past the EndTime in a single tick. Walking all crafts
	// (not just the active one) catches a planted burn firing on a
	// non-active craft while the player is flying another.
	if w.AnyCraftThrusting() && selected > burnWarpCap {
		selected = burnWarpCap
	}
	// N1: a ship pick's reserve solves must land inside a closing window that can
	// be shorter than ten sim seconds.
	if cap := w.recoveryWarpCap(); cap > 0 && selected > cap {
		selected = cap
	}
	// ADR 0067 decision 5: a landing autopilot flying its brake or descent
	// caps warp as a planted burn does, thrusting or not this tick; one still
	// coasting to its cue glides warp down so a tick cannot step past it.
	if lim, ok := w.landingAutopilotWarpLimit(); ok && selected > lim {
		selected = lim
	}
	// ADR 0053 decision 8: the same cap inside DockingDistM of another
	// non-debris hull, so two hulls cannot alias through each other
	// between ticks (bump.go).
	if selected > burnWarpCap && (w.activeNearOtherHull() || w.activeNearGhostHull()) {
		selected = burnWarpCap
	}
	// ADR 0053 decision 5: the docking magnet's five-second pull runs at 1x
	// so it is five real seconds (co-warp min-wins carries that to a
	// partner). One hook; the rest of the magnet lives in docking_magnet.go.
	if (w.dockMagnet != nil || w.ghostDock.magnet != nil) && selected > 1 {
		selected = 1
	}
	// v0.8.6.x+: throttle-change clamp. A throttle adjust at high
	// warp ramps thrust faster than the integrator's per-tick step
	// can resolve, the same aliasing path that motivates the burn-
	// active cap above. Hold warp at 10× for a brief window after
	// any craft's throttle changed so the integrator absorbs the
	// new throttle before the next big sim-time leap.
	if selected > 10 && w.recentlyChangedThrottle(throttleClampWindow) {
		selected = 10
	}
	// v0.12 Slice 3 (ADR 0008): chute-descent clamp. An armed or deployed
	// parachute inside the atmosphere caps warp to 10×, like an active
	// burn — otherwise a single high-warp tick can leap across the q
	// deploy window (auto-deploy missed) or inflate the canopy in one
	// giant integration step (instant-inflation overshoot). Keeps the
	// per-tick sub-steps fine enough for the deploy check to resolve.
	if selected > atmosphereWarpCap && w.anyCraftInAtmosphere() {
		selected = atmosphereWarpCap
	}
	// Ground approach (2026-11-03): an LM falling into the Moon took one
	// 107 s tick at 2145x once its throttle cut lifted the burn cap. On a
	// free-fall path into the ground, warp glides down like the node
	// approach and hands over 1x autoWarpLeadTime before impact.
	if tImp, ok := w.groundImpactIn(); ok {
		lead := autoWarpLeadTime.Seconds()
		if inAtmosphere(w.ActiveCraft()) {
			lead = airGroundLeadSec // the bound is a floor on the fall time, not a conic guess
		}
		maxGroundWarp := (tImp - lead) / (approachClampSubsteps * w.Clock.BaseStep.Seconds())
		if maxGroundWarp < 1 {
			maxGroundWarp = 1
		}
		if selected > maxGroundWarp {
			selected = maxGroundWarp
		}
	}
	// Air approach: a path that dips into the air coasts on the sub-step
	// loop, not the analytic Kepler step (drag breaks the conic), so warp
	// glides to 1x autoWarpLeadTime before the cutoff, as for the ground.
	if tAir, ok := airEntryIn(w.ActiveCraft()); ok {
		maxAirWarp := (tAir - airEntryLeadSec) / (approachClampSubsteps * w.Clock.BaseStep.Seconds())
		if maxAirWarp < 1 {
			maxAirWarp = 1
		}
		if selected > maxAirWarp {
			selected = maxAirWarp
		}
	}
	// v0.8.6.x+: upcoming-node approach clamp. At 100000× warp one
	// tick advances 5000 s of sim time, so a planted node 30 s out
	// would be skipped entirely before the burn-active cap could
	// engage. Find the soonest upcoming TriggerTime across all
	// crafts and clamp warp so the integrator fits at least
	// approachClampSubsteps ticks inside the approach window. The
	// formula is continuous in approachTime — far-future nodes
	// produce a huge maxWarp (no effect), and as the node nears,
	// maxWarp ramps smoothly down toward the floor of 1×.
	if dt := w.soonestUpcomingNodeIn(); dt > 0 {
		maxNodeWarp := dt / (approachClampSubsteps * w.Clock.BaseStep.Seconds())
		if maxNodeWarp < 1 {
			maxNodeWarp = 1
		}
		if selected > maxNodeWarp {
			selected = maxNodeWarp
		}
	}
	// v0.16 / ADR 0016: Auto-Warp approach term. Anchored at the engaged
	// target T (= BurnStart − autoWarpLeadTime) rather than the burn
	// itself, so the effective rate ramps smoothly to the 1× floor by T
	// and the hand-off to 1× is a glide, not a slam. Same continuous
	// formula as the node-approach clamp above.
	if w.autoWarpEngaged() {
		if dt := w.AutoWarp.T.Sub(w.Clock.SimTime).Seconds(); dt > 0 {
			maxApproachWarp := dt / (approachClampSubsteps * w.Clock.BaseStep.Seconds())
			if maxApproachWarp < 1 {
				maxApproachWarp = 1
			}
			if selected > maxApproachWarp {
				selected = maxApproachWarp
			}
		} else if w.AutoWarp.Rendezvous && selected > 1 {
			// #252: a rendezvous coast survives its waypoint (standing
			// intent), so T can sit at/behind SimTime for the tick(s)
			// between the sim tick crossing it and the serve pass
			// resolving it (handoff or advance) — and for as long as a
			// waypoint re-derivation keeps coming up empty. Without a
			// floor the approach ramp above no longer applies and the
			// max-seed would fly the pair past an unresolved waypoint at
			// the step cap; hold 1× until the waypoint resolves.
			selected = 1
		}
	}
	mu := w.ActiveCraft().Primary.GravitationalParameter()
	period := orbitalPeriod(w.ActiveCraft().State, mu)
	if math.IsInf(period, 0) || math.IsNaN(period) || period <= 0 {
		return selected
	}
	maxStep := period / 100.0
	maxSimDelta := 1024.0 * maxStep // seconds — our sub-step cap
	maxWarp := maxSimDelta / w.Clock.BaseStep.Seconds()
	if selected > maxWarp {
		return maxWarp
	}
	return selected
}

// approachClampSubsteps is the number of integrator ticks the
// upcoming-node clamp tries to fit inside the approach window — high
// enough that the burn-active cap (10×) takes over with margin
// before the node fires. Picked at 10: at BaseStep 0.05 s, warp
// reaches 10× when the node is 5 s out (10 × 0.05 × 10 = 5), and
// the burn-active cap takes over within the same window once
// ActiveBurn populates. v0.8.6.x+.
const approachClampSubsteps = 10.0

// soonestUpcomingNodeIn returns the seconds of sim-time until the
// earliest resolved future planted node across all crafts. Returns
// -1 when no qualifying node exists (no nodes, only event-trigger
// nodes still resolving, or all nodes already past). Walks every
// craft so a planted burn on a non-active vessel still slows warp
// for the player flying another craft.
func (w *World) soonestUpcomingNodeIn() float64 {
	soonest := -1.0
	now := w.Clock.SimTime
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		for _, n := range c.Nodes {
			if !n.IsResolved() {
				continue
			}
			dt := n.TriggerTime.Sub(now).Seconds()
			if dt <= 0 {
				continue
			}
			if soonest < 0 || dt < soonest {
				soonest = dt
			}
		}
	}
	return soonest
}

// throttleClampWindow is the sim-time window after a Spacecraft's
// Throttle changes during which the warp clamp pins to 10×. Picked
// at 1 sim-second: long enough that one ManualBurn / RK4 sub-step
// at 10× warp absorbs the throttle ramp (BaseStep × 10 = 0.2 s ≪
// 1 s), short enough that the player feels warp returning to the
// selected level promptly after a Z / X tap. v0.8.6.x+.
const throttleClampWindow = time.Second

// recentlyChangedThrottle reports whether any craft's Throttle was
// updated within the last `window` of sim time. Walks every craft
// so a player flying craft A while craft B's planted burn ramps its
// throttle still triggers the clamp. v0.8.6.x+.
func (w *World) recentlyChangedThrottle(window time.Duration) bool {
	now := w.Clock.SimTime
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		if c.LastThrottleChangeAt.IsZero() {
			continue
		}
		if now.Sub(c.LastThrottleChangeAt) < window {
			return true
		}
	}
	return false
}

// AnyCraftThrusting reports whether any craft in the slate is
// currently firing — either a planted finite burn or a held manual
// burn. Used by clampedWarp to apply the 10× burn cap regardless of
// which craft owns the burn. v0.8.1+.
func (w *World) AnyCraftThrusting() bool {
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		if c.ActiveBurn != nil || c.ManualBurn != nil {
			return true
		}
	}
	return false
}

// atmosphereWarpCap and atmosphereMaxStepSec keep an entry integrable. The
// sub-step is period/100, which on a lunar return (period ~20 days) is one
// huge step per tick: at 1000x a single 50 s step dove from 94 km into dense
// air and crashed a CSM at 528 km/s. Inside the atmosphere each step is at
// most 0.5 s (the 10x step entries already flew), and warp stops at 1000x so
// that stays within the 1024 sub-steps a tick allows.
// airGroundLeadSec is the 1x hand-over before touchdown inside the air, where
// groundImpactIn is airFallBound's floor on the fall rather than a conic.
const airGroundLeadSec = 5.0

// airEntryLeadSec is the 1x hand-over before the cutoff. The crossing tick must
// be a fine one (the step before it is analytic and carries no drag), but the
// glide shape (warp falls with the time left) reaches 1x in a few real seconds
// whatever the lead, so it need not be autoWarpLeadTime.
const airEntryLeadSec = 1.0

const (
	atmosphereWarpCap    = 1000.0
	atmosphereMaxStepSec = 0.5
)

// groundImpactIn is the sim-seconds until the active vessel's free-fall path
// meets its primary's surface. ok=false when the path never does (periapsis
// above the surface, or climbing away on an open path), and while it is
// landed, crashed or thrusting (the burn cap governs a burn). A closed path
// is timed on its conic; an open one gets a lower bound, falling straight
// down at surface gravity.
func (w *World) groundImpactIn() (float64, bool) {
	c := w.ActiveCraft()
	if c == nil {
		return 0, false
	}
	t, ok := timeToRadius(c, c.State.R.Norm()-c.Altitude()) // the engine end on the ground, at the nose it has now
	if ok && inAtmosphere(c) {
		// Drag breaks the drag-free conic: it says a canopy lands in 18 s that
		// takes 225 s. Inside the air the fall is no faster than max(speed,
		// terminal speed), so alt over that bounds the time from below.
		if b := airFallBound(c, c.Altitude(), physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary).Norm()); b > t {
			t = b
		}
	}
	return t, ok
}

// airFallBound is a lower bound on the seconds a vessel at alt metres, moving
// vRel m/s through the air, needs to reach the ground: the air only gets
// denser below, so its speed stays under max(vRel, terminal speed here).
// O(1), unlike the descent forecast (a 20000-step integration per call).
func airFallBound(c *spacecraft.Spacecraft, alt, vRel float64) float64 {
	v := vRel
	rho := physics.AtmosphericDensity(c.Primary, alt)
	if bc := c.EffectiveBallisticCoefficient(); rho > 0 && bc > 0 {
		r := c.State.R.Norm()
		if vt := math.Sqrt(c.Primary.GravitationalParameter() / (r * r) / (0.5 * rho * bc)); vt > v {
			v = vt
		}
	}
	if v <= 0 {
		return math.Inf(1)
	}
	return alt / v
}

// airEntryIn is groundImpactIn for the top of the air: sim-seconds until a
// vessel's free-fall path first drops to its primary's atmosphere cutoff.
// ok=false on an airless body, and once it is already inside.
func airEntryIn(c *spacecraft.Spacecraft) (float64, bool) {
	if c == nil || c.Primary.Atmosphere == nil {
		return 0, false
	}
	return timeToRadius(c, c.Primary.RadiusMeters()+c.Primary.Atmosphere.CutoffAltitude)
}

func timeToRadius(c *spacecraft.Spacecraft, R float64) (float64, bool) {
	if c.Landed || c.Crashed || c.ActiveBurn != nil || c.ManualBurn != nil {
		return 0, false
	}
	mu := c.Primary.GravitationalParameter()
	r := c.State.R.Norm()
	if mu <= 0 || R <= 0 || r <= R {
		return 0, false
	}
	el := orbital.ElementsFromState(c.State.R, c.State.V, mu)
	if el.Periapsis() >= R {
		return 0, false
	}
	climb := c.State.V.Dot(c.State.R) / r
	if el.E >= 1 {
		if climb >= 0 {
			return 0, false
		}
		g := mu / (R * R)
		return (climb + math.Sqrt(climb*climb+2*g*(r-R))) / g, true
	}
	// The descending crossing of r = R: ν in (π, 2π).
	p := el.A * (1 - el.E*el.E)
	cosNu := math.Max(-1, math.Min(1, (p/R-1)/el.E))
	nuHit := 2*math.Pi - math.Acos(cosNu)
	nu := orbital.TrueAnomalyFromState(c.State.R, c.State.V, mu, el)
	t := orbital.TimeToTrueAnomaly(nu, nuHit, el.A, el.E, mu)
	return t, t >= 0 && !math.IsNaN(t)
}

// inAtmosphere: c is flying below its primary's atmosphere cutoff.
func inAtmosphere(c *spacecraft.Spacecraft) bool {
	atm := c.Primary.Atmosphere
	return atm != nil && !c.Landed && !c.Crashed && c.Altitude() < atm.CutoffAltitude
}

// anyCraftInAtmosphere: some vessel is flying inside an atmosphere.
func (w *World) anyCraftInAtmosphere() bool {
	for _, c := range w.Crafts {
		if c != nil && inAtmosphere(c) {
			return true
		}
	}
	return false
}

// EffectiveWarp exposes the clamped warp for HUD display. Returns the same
// as Clock.Warp() when the user isn't hitting the step-size guard.
func (w *World) EffectiveWarp() float64 { return w.clampedWarp() }

// liveSOIShortcut gates the stillInPrimaryIn skip in integrateOneCraft; only
// tests turn it off, to run the pre-shortcut loop as the reference.
var liveSOIShortcut = true

// integrateOneCraft sub-steps the integrator for a single craft so
// each step dt obeys dt < period/100. When the craft is the active
// one and an ActiveBurn or ManualBurn is in flight, sub-steps run
// RK4 with engine thrust on top of gravity; otherwise pure Verlet
// for energy-conserving free flight. Non-active craft never thrust
// (planted nodes / manual burns belong to the active craft only in
// v0.8.1; per-craft node attribution defers to v0.9+).
//
// SOI check runs *inside* the sub-step loop (v0.4.2): when a sub-
// step crosses a sphere-of-influence boundary, the state is rebased
// to the new primary's frame and μ switches for subsequent steps.
//
// "Warp lock" (v0.4.3): when warp > 1× AND no active burn AND the
// orbit is bound with apoapsis comfortably inside the primary's SOI,
// take a single analytic Kepler step instead of looping Verlet.
// Multi-craft (v0.8.1+): each craft is integrated independently via
// this helper. Tick loops over Crafts.
func (w *World) integrateOneCraft(c *spacecraft.Spacecraft, simDelta time.Duration) {
	c.SetAmbient(physics.PressureRatio(c.Primary, c.Altitude())) // ADR 0070: engine Isp at this air
	c.OnSuperDraco(func() { w.integrateOneCraftOn(c, simDelta) })
	w.recoveryCutoff(c, simDelta) // ADR 0069 decision 15
}

func (w *World) integrateOneCraftOn(c *spacecraft.Spacecraft, simDelta time.Duration) {
	// v0.9.2+: Landed craft bypass normal integration. They co-rotate
	// with the primary's surface — R rotates about world +Z by ω·dt
	// per tick, V is recomputed as ω × R. No gravity, no drag, no
	// thrust. Cleared automatically when the engine ignites (see
	// StartManualBurn / planted-burn fire path). Without this, a
	// craft sitting on the pad with V = ω × r has gravitational
	// energy that puts its periapsis way below the primary's center;
	// warp time and the integrator flies it along that fictitious
	// orbit (= "shoots off into space" without the engine running).
	if c.Landed && (c.ManualBurn != nil || c.ActiveBurn != nil) {
		// #716, #734: a burning craft stays seated until thrust beats weight.
		if w.canLiftOff(c) {
			w.leavePad(c)
		} else {
			w.burnSeated(c, simDelta)
		}
	}
	if c.Landed {
		integrateLanded(w, c, simDelta)
		return
	}
	// v0.11.4+ (ADR 0004): Crashed vessels skip integration entirely.
	// No gravity, no drag, no thrust, no slew — the wreckage sits at
	// its last clamped (lat, lon) on the surface and renders dimmed.
	// Cleared only by end-flight removal (`[E]`), which deletes the
	// vessel from the world rather than reviving it.
	if c.Crashed {
		w.pinCrashed(c)
		return
	}
	mu := c.Primary.GravitationalParameter()
	period := orbitalPeriod(c.State, mu)
	secs := simDelta.Seconds()

	// v0.10.0: rate-limited attitude. Slew the physical nose toward
	// the commanded direction once per tick, BEFORE the Kepler
	// fast-path gate below — otherwise a coasting craft (the common
	// warp case, which early-returns at the gate) would never
	// converge and the navball would freeze mid-slew. dt is the
	// whole-tick warp-scaled sim seconds (constant angular velocity
	// in sim-time; collapses to ~instant at very high warp — accepted).
	// Landed craft are already out (they co-rotate; nose is cosmetic).
	// InstantSAS opts back into the legacy snap (the consumers in
	// stepThrust / the navball read commanded directly in that mode).
	// ADR 0053 decision 5: the docking magnet owns the nose of the vessel
	// it is pulling, so the slew is suspended for it.
	// #1176: propellant burned since the last tick moved the center of mass;
	// take it up before the nose turns about it.
	Recenter(c)
	if !w.InstantSAS && !w.dockMagnetPulls(c) && !w.ghostMagnetPulls(c) {
		before := c.CurrentAttitudeDir.Unit()
		c.SlewToward(w.slewTargetFor(c), secs)
		c.AttitudeRate = attitudeRateOf(before, c.CurrentAttitudeDir.Unit(), secs)
	} else {
		c.AttitudeRate = orbital.Vec3{}
	}

	// Warp-lock fast path: analytic Kepler propagation in chunks small
	// enough that the craft can't outrun any other body's SOI per
	// chunk. Falls back to Verlet sub-stepping if the gate rejects
	// (active burn, hyperbolic, warp=1) or any chunk's KeplerStep
	// fails. Each craft owns its own ActiveBurn / ManualBurn so this
	// gate is per-craft.
	// ADR 0059 decision 4: a commanded raise is analytic at any warp, so it
	// runs before the Kepler gate and is not an ActiveBurn (no warp cap).
	if c.Raise != nil && w.advanceRaise(c, simDelta) {
		return
	}
	for w.canKeplerStep(c, simDelta) {
		left, ok := w.keplerStepWithSOICheck(c, w.Clock.SimTime.Add(-simDelta), simDelta)
		if !ok {
			break
		}
		if left <= 0 {
			return
		}
		// Crossed into another sphere: the rest of the tick runs under its gravity.
		simDelta, secs = left, left.Seconds()
		mu = c.Primary.GravitationalParameter()
		period = orbitalPeriod(c.State, mu)
	}

	maxStep := period / 100.0
	if maxStep <= 0 || math.IsNaN(maxStep) || math.IsInf(maxStep, 0) {
		maxStep = 1.0
	}
	if inAtmosphere(c) && maxStep > atmosphereMaxStepSec {
		maxStep = atmosphereMaxStepSec
	}
	// A thrusting tick steps at most the 1x tick: the thrust acceleration is
	// held at the step's start mass, so a 0.5 s step at 10x burned 0.5 % more
	// propellant for the same dv than twenty 0.05 s steps, and the lighter
	// vessel then flew a different entry (48 m at the stop point).
	if base := w.Clock.BaseStep.Seconds(); (c.ActiveBurn != nil || c.ManualBurn != nil) && base > 0 && maxStep > base {
		maxStep = base
	}
	nSteps := int(math.Ceil(secs / maxStep))
	if nSteps < 1 {
		nSteps = 1
	}
	// Cap sub-steps per tick so a warp spike can't grind the frame loop.
	// 1024 sub-steps per wall-tick at 20 Hz gives ≈ 20 kHz force evals.
	if nSteps > 1024 {
		nSteps = 1024
	}
	dt := secs / float64(nSteps)
	tickStart := w.Clock.SimTime.Add(-simDelta)
	stepDur := time.Duration(dt * float64(time.Second))

	sys, calc := w.ephemerisFor(c) // v0.16 / ADR 0015: integrate against the Vessel's own System and its ephemeris.
	var positions map[string]orbital.Vec3
	clock := tickStart
	// v0.12 Slice 3 (ADR 0008): a descending chute craft always takes
	// this Verlet path — canKeplerStepState rejects the analytic fast
	// path once periapsis dips below the atmosphere cutoff — so the
	// auto-deploy check lives here. It runs once per SUB-step (below),
	// not once per tick: at high warp a single tick spans a large
	// simDelta, and a capsule can cross the q deploy floor AND reach the
	// surface within one tick. A tick-granularity check would miss the
	// crossing and crash the capsule undeployed. The per-sub-step call
	// short-circuits cheaply once stowed/deployed/no-chute, and re-reads
	// the effective BC the moment the chute fires so the canopy drag
	// engages for the remaining sub-steps of the tick the deploy fires on.
	bc := c.EffectiveBallisticCoefficient()
	// Resolve the active burn's target-relative readiness ONCE per craft
	// per tick (performance finding, following the v0.36.x idle-CPU work):
	// activeBurnTargetReady runs a ghost-slate scan plus
	// nodeTargetRelState → BodyPositionAt (SolveKepler, up to 32 Newton
	// iterations, recursing per parent body) at w.Clock.SimTime, which is
	// CONSTANT across this call's whole sub-step loop (nSteps is capped at
	// 1024) — the loop advances a local `clock`/`dt` for body-position
	// lookups, never w.Clock.SimTime itself. Pre-fix this ran fresh inside
	// thrustingAt every sub-step, plus twice more below (burnExhausted and
	// the EndTime-pause check) — pure added load on exactly the loop the
	// v0.36.x idle-CPU work optimized. Hoisted the same way `bc` is.
	burnReady := true
	if c.ActiveBurn != nil {
		burnReady = w.activeBurnTargetReady(c)
	}
	for i := 0; i < nSteps; i++ {
		if maybeDeployParachute(c) {
			bc = c.EffectiveBallisticCoefficient()
		}
		if w.thrustingAt(c, tickStart, dt, i, burnReady) {
			w.stepThrust(c, mu, dt)
		} else {
			// v0.8.4: drag closure binds the craft's current primary
			// (re-bound after each SOI rebase below by the loop var
			// capture). Zero drag automatically when the primary has
			// no atmosphere or the craft is above cutoff.
			drag := func(b float64) func(physics.StateVector, float64) physics.StateVector {
				return func(s physics.StateVector, h float64) physics.StateVector {
					return physics.StepDragSafe(s, h, c.Primary, b, func(s physics.StateVector, h float64) physics.StateVector {
						return physics.StepVerletWithAccel(s, mu, h, func(r, v orbital.Vec3) orbital.Vec3 {
							return physics.DragAccel(r, v, c.Primary, b)
						})
					})
				}
			}
			tau, mid, open := 0.0, c.State, false
			if c.ChuteState == spacecraft.ChuteArmed && c.Primary.Atmosphere != nil {
				tau, mid, open = chuteOpeningWithin(c.State, dt, groundRadius(c), drag(bc))
			}
			if open {
				c.State = mid // the canopy opens where the path crosses ChuteOpenAltM, not at the end of the step
				c.ChuteState = spacecraft.ChuteDeployed
				bc = c.EffectiveBallisticCoefficient()
				c.State = drag(bc)(c.State, dt-tau)
			} else {
				c.State = drag(bc)(c.State, dt)
			}
		}
		// v0.8.5: halt sub-stepping at surface contact. Without this,
		// a craft that aerobrakes past altitude 0 keeps falling toward
		// r=0 and the gravity singularity slingshots it back out.
		// v0.11.4+ (ADR 0004): classify the contact as soft-touchdown
		// (Landed) or destructive impact (Crashed) using pre-clamp
		// V_impact + nose alignment + CanSoftLand catalog gate. The
		// predicate runs here (not inside physics.ClampToSurface) so
		// the physics package stays predicate-free and the sub-craft-
		// point inverse projection has access to the live sim clock.
		// The engine end meets the ground, not the center of mass (#1176).
		bottom := c.State
		bottom.R = c.EngineEnd()
		if clamped, hit := physics.ClampToSurface(bottom, c.Primary); hit {
			outcome, lat, lon := classifySurfaceArrival(c, bottom.R, bottom.V, clock.Add(stepDur)) // contact is at the END of this sub-step
			impactMS := physics.AirRelativeVelocity(bottom.R, bottom.V, c.Primary).Norm()          // vs the ground, not the spin
			w.applySurfaceArrival(c, clamped, outcome, lat, lon)
			w.recordSurface(c, impactMS, lat, lon)
			// The Landed/Crashed early returns above skip the burn
			// teardown below, so end any burn here or it pins warp at
			// 10x and blocks the next ignition for good.
			w.stopFiringBurn(c)
			c.ManualBurn = nil
			break
		}
		clock = clock.Add(stepDur)

		// Audit 19: while the craft stays inside its primary's SOI and in
		// no child's (an exact test, one Kepler solve per child), FindPrimary
		// would return c.Primary, so skip the all-bodies refresh below.
		if liveSOIShortcut && stillInPrimaryIn(&sys, calc, c.Primary, c.State.R, clock) {
			continue
		}

		// Per-sub-step SOI re-evaluation. v0.8.4: refresh body
		// positions at the chunk's clock so high-warp ticks see body
		// motion within the tick — matches the predictor, which is
		// also time-aware. Without this an Earth→Mars Hohmann at high
		// warp diverges from the dashed predictor line.
		if positions == nil { // first full refresh of this tick
			positions = make(map[string]orbital.Vec3, len(sys.Bodies))
		}
		for _, b := range sys.Bodies {
			positions[b.ID] = bodyPositionIn(sys, calc, b, clock)
		}
		inertial := positions[c.Primary.ID].Add(c.State.R)
		cand := physics.FindPrimary(sys, inertial, positions)
		if cand.Body.ID != c.Primary.ID {
			vOld := bodyVelocityIn(sys, calc, c.Primary, clock)
			vNew := bodyVelocityIn(sys, calc, cand.Body, clock)
			c.State = physics.Rebase(c.State, positions[c.Primary.ID], cand.Inertial, vOld.Sub(vNew))
			fromSOI := c.Primary.EnglishName
			c.Primary = cand.Body
			w.recordSOI(c, fromSOI)
			mu = c.Primary.GravitationalParameter()
		}
	}
	// Tear down the burn if it exhausted (Δv delivered, or EndTime passed
	// with fuel still aboard). v0.12.x pause-and-resume: if instead the
	// firing stage ran dry with Δv still owed, keep the burn alive but
	// stall it — push its EndTime by this tick's span so the duration
	// window is paused, not consumed, while the craft coasts. Thrust
	// auto-resumes the moment the player decouples to a fueled stage
	// (thrustingAt gates on ActiveStageFuel) so a multi-stage burn — e.g.
	// an Apollo TLI the S-IVB can't finish alone — carries across staging
	// instead of silently cancelling.
	if c.ActiveBurn != nil {
		if w.burnExhausted(c, burnReady) {
			// ADR 0048 / decision 4: the matching finish half of
			// PendingBurnFiredEvents. DV is the node's original planned Δv
			// (PlannedDV), not DVRemaining — which is ~0 by now, the
			// number a "delivered" figure would read but not "the number
			// that matters" the ADR's voice calls for. len(c.Nodes) is
			// this craft's own remaining queue AS OF THE START of this
			// tick's dispatch: Tick() runs integrateOneCraft (here) for
			// every craft BEFORE executeDueNodes fires this tick's due
			// nodes (#447 review finding 9 — a prior version of this
			// comment had the order backwards), so a node that ignites
			// later in this same tick is still counted here as
			// "remaining". That undercounts "remaining" by one in the
			// same-tick chained-burn case, but never overcounts, and the
			// figure is display-only. Per-craft — integrateOneCraft runs
			// once per craft in the slate, so a non-active craft's burn
			// finishing still flashes.
			// Appended, not assigned (review finding 1): integrateOneCraft
			// runs once per craft per tick, so two crafts' burns exhausting
			// the same tick must both survive to app.go.
			w.PendingBurnFinishedEvents = append(w.PendingBurnFinishedEvents, BurnFinishedEvent{
				When:           w.Clock.SimTime,
				CraftName:      c.Name,
				NodeIndex:      c.ActiveBurn.NodeIndex,
				DV:             c.ActiveBurn.PlannedDV,
				NodesRemaining: len(c.Nodes),
			})
			w.recordBurnComplete(c)
			w.noteBurnFinished(c) // a planted rendezvous burn that ended short withdraws its plan
			c.ActiveBurn = nil
			if c.SolidLit() { // ADR 0058 decision 4: a solid can't be cut; b with one lit does the same
				writeThrottle(c, ThrottleAll, 0)
				c.ManualBurn = &ManualBurn{StartTime: w.Clock.SimTime}
			}
		} else if c.ActiveStageFuel() <= 0 || !burnReady {
			// #294 review finding 1: an unresolved target-relative burn is
			// held exactly like a fuel-stalled one — its EndTime is pushed
			// out by this tick's span so the duration window pauses rather
			// than timing out (and getting torn down as "exhausted") while
			// nobody ever thrust.
			if c.ActiveStageFuel() <= 0 {
				w.recordBurnStalled(c)
			}
			c.ActiveBurn.EndTime = c.ActiveBurn.EndTime.Add(simDelta)
		}
	}
	// Manual burns end on fuel exhaustion only; the player ends them
	// explicitly via StopManualBurn (e.g. on `x`). v0.9.4+: check
	// the bottom-stage fuel rather than summed s.Fuel — the firing
	// engine has run dry, even if upper stages still hold propellant.
	if c.ManualBurn != nil && c.ActiveStageFuel() <= 0 {
		c.ManualBurn = nil
		// #466 (G5 Q1): the throttle is a standing order. The dry tank ends
		// the burn but not the order; the next stage press relights.
		c.DryOrder = true
	} else if c.ManualBurn != nil && endsCutBurn(c) {
		c.ManualBurn = nil // ADR 0058: the last solid burned out under a cut core
	}
}

// thrustingAt reports whether sub-step i of the current tick should fire
// the engine on the given craft. Caller is responsible for ensuring the
// craft is the active one (v0.8.1+: non-active craft never thrust).
// Either ActiveBurn (planted finite burn) or ManualBurn (v0.7.3+ player-
// held flight) qualifies; both share the same RK4 thrust path. Fuel
// must be positive in either case.
//
// burnReady is the caller's ALREADY-RESOLVED activeBurnTargetReady(c) for
// this tick (performance finding: the per-craft caller hoists that
// resolve once, before the sub-step loop, since the answer — a ghost-
// slate scan plus a Kepler body-position solve — can't change within one
// call's worth of sub-steps at the constant w.Clock.SimTime). Ignored
// for a non-target-relative burn or a ManualBurn.
func (w *World) thrustingAt(c *spacecraft.Spacecraft, tickStart time.Time, dt float64, i int, burnReady bool) bool {
	if c.ActiveStageFuel() <= 0 {
		return false
	}
	if c.ActiveBurn != nil {
		if c.ActiveBurn.DVRemaining <= 0 {
			return false
		}
		// #294 review finding 1: a continuing target-relative burn whose
		// bound target doesn't resolve must hold — not thrust along
		// attitudeContext's BurnPrograde fallback, which would spend real
		// Δv in a direction nobody commanded. Checked here (not just in
		// the post-loop EndTime-pause below) so no RK4 sub-step this tick
		// ever fires while held.
		if !burnReady {
			return false
		}
		subStart := tickStart.Add(time.Duration(float64(i) * dt * float64(time.Second)))
		return subStart.Before(w.burnTimeLimit(c.ActiveBurn))
	}
	return c.ManualBurn != nil
}

// activeBurnTargetReady reports whether c's in-flight ActiveBurn is safe
// to thrust: true for every non-target-relative burn, and for a target-
// relative burn only once its bound target (local craft ref or remote
// ghost ref) actually resolves. #294 review finding 1: a restored
// in-flight target-relative burn whose ghost never re-latches used to
// slip through unnoticed — attitudeContext degraded the MODE to
// BurnPrograde on an unresolved target, but nothing stopped stepThrust
// from thrusting (and debiting DVRemaining) along that fallback
// direction, a real fuel expenditure in a direction nobody commanded.
// HOLD instead: no thrust, no dv burned, until the ref resolves.
// Stamps LastNodeTargetRefusal once per stall (RefusalNoticed), not
// every tick, and clears the flag the moment the target resolves so a
// later stall gets its own fresh notice.
func (w *World) activeBurnTargetReady(c *spacecraft.Spacecraft) bool {
	ab := c.ActiveBurn
	if ab == nil || !spacecraft.IsTargetRelativeMode(ab.Mode) {
		return true
	}
	if _, _, ok := w.nodeTargetRelState(ab.TargetGhostOwner, ab.TargetCraftID, c.Primary); ok {
		ab.RefusalNoticed = false
		return true
	}
	if !ab.RefusalNoticed {
		w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{When: w.Clock.SimTime, CraftName: c.Name}
		ab.RefusalNoticed = true
	}
	return false
}

// stepThrust advances one RK4 sub-step with engine thrust, debits the
// active-burn Δv budget by the analytical thrust contribution
// (Thrust×Throttle/mass × dt), and burns fuel via the configured mass
// flow. Dispatches between ActiveBurn (planted node, fixed mode +
// throttle captured at fire-time) and ManualBurn (v0.7.3+, mode and
// throttle driven by live World.AttitudeMode + Craft.Throttle).
//
// v0.7.6+: planted burns honour their per-node throttle rather than
// the live craft setting, so the player can tweak the throttle knob
// during a coast without slowing an in-flight planted burn.
// ToggleInstantSAS flips the legacy instant-attitude opt-out. Default
// (false) is rate-limited slew (v0.10.0+); true restores the pre-v0.10
// instant snap. Session UI preference — not persisted (see the
// InstantSAS field doc).
func (w *World) ToggleInstantSAS() { w.InstantSAS = !w.InstantSAS }

// attitudeContext resolves the burn mode and target snapshot the
// craft's attitude is driven by this tick. Extracted from stepThrust
// (v0.10.0) so the slew integrator, the thrust closure, and the
// navball sub-observer all agree on the *commanded* direction.
//
//   - mode: ActiveBurn.Mode (planted finite burn, fixed at fire) when
//     a burn is in flight, else the live c.AttitudeMode (SAS hold).
//   - (rT, vT): for ActiveBurn the target bound at plant time
//     (survives a mid-burn target switch); otherwise the live
//     World.Target snapshot so a manual hold can retarget. Non-target
//     modes ignore it. v0.9.3+ logic, unchanged — just relocated.
func (w *World) attitudeContext(c *spacecraft.Spacecraft) (mode spacecraft.BurnMode, rT, vT, aT orbital.Vec3, planeRad float64, burnDir orbital.Vec3) {
	mode = c.AttitudeMode
	if c.Ascent.Flying() && c.ActiveBurn == nil { // ADR 0081: the launch autopilot owns the nose
		mode, burnDir = spacecraft.BurnVector, c.Ascent.Dir
	}
	if c.ActiveBurn != nil {
		mode = c.ActiveBurn.Mode
		planeRad = c.ActiveBurn.PlaneChangeRad
		burnDir = c.ActiveBurn.BurnDirUnit
		// #702: a planted burn with a normal or radial part holds the
		// inertial direction resolved at ignition (executeDueNodesFor
		// stamped it on BurnDirUnit), exactly like a BurnVector burn.
		if spacecraft.HoldsInertialDirection(mode) && burnDir.Norm() != 0 {
			mode = spacecraft.BurnVector
		}
	}
	var ok bool
	if c.ActiveBurn != nil && c.ActiveBurn.TargetCraftID != 0 {
		// v0.28 S4: resolves a local craft ref or a remote ghost ref
		// (owner + remote id) against the ghost slate each tick.
		rT, vT, ok = w.nodeTargetRelState(c.ActiveBurn.TargetGhostOwner, c.ActiveBurn.TargetCraftID, c.Primary)
	} else {
		rT, vT, ok = w.TargetStateRelativeToActivePrimary()
	}
	// ADR 0053 slice C: the PORT-frame modes also need the target's nose
	// direction. A target without a port (or a ghost, which has no known
	// shape in this slice) yields no axis, and the hold falls back below
	// exactly as an unresolved target does.
	if spacecraft.IsPortMode(mode) {
		if axis, hasPort := w.TargetPortAxis(); hasPort {
			aT = axis
		} else {
			ok = false
		}
	}
	// #294 review finding 4: a target-relative mode whose target doesn't
	// resolve (most visibly: a TargetGhost ref persisted across a save/
	// load with no live serve session to re-latch it, or one still
	// mid-reconnect) must never command a direction derived from the
	// zero-value (rT, vT) — DirectionUnitTarget's BurnTarget case
	// degrades that to unit(0 − rA), pinning the nose at the primary's
	// centre, and BurnAntiTarget to unit(rA), pointing straight away
	// from it. Neither is a real "hold" — fall back to an orbit-frame
	// hold (BurnPrograde) instead of silently aiming at (or away from)
	// the planet. Non-target modes ignore (rT, vT) entirely, so this
	// only changes behavior when the mode actually consumes them.
	if !ok && (spacecraft.IsTargetRelativeMode(mode) || spacecraft.IsPortMode(mode)) {
		mode = spacecraft.BurnPrograde
	}
	return mode, rT, vT, aT, planeRad, burnDir
}

// TrimNoseDownDeg is c's pitch trim as degrees the nose sits below its
// hold, negative above it: the up/down sense GUIDANCE's and Proximity's
// trim: rows read (Jason 2026-10-09). The hold is the one attitudeContext
// resolves this tick, so a retrograde hold, which → raises, reads "up".
func (w *World) TrimNoseDownDeg(c *spacecraft.Spacecraft) float64 {
	mode, rT, vT, aT, _, _ := w.attitudeContext(c)
	hold := c.BurnDirectionUntrimmedWithTargetAtt(mode, rT, vT, aT)
	axisR := render.BodyRotationAxisWorld(c.Primary)
	spinAxis := orbital.Vec3{X: axisR.X, Y: axisR.Y, Z: axisR.Z}
	return c.PitchTrim * 180 / math.Pi * spacecraft.PitchTrimNoseDownSign(hold, c.State.R, spinAxis, c.HeadingTrim)
}

// commandedDirFor is the world-unit nose direction the craft's
// attitude is *commanded* toward this tick (recomputed from mode +
// live state). The slew integrator chases it; with InstantSAS the
// craft is pinned to it. v0.10.0+.
func (w *World) commandedDirFor(c *spacecraft.Spacecraft) orbital.Vec3 {
	mode, rT, vT, aT, planeRad, burnDir := w.attitudeContext(c)
	if c.ActiveBurn != nil || c.Ascent.Flying() { // a planted burn and the launch autopilot fly their direction, no trims (#1037)
		return c.BurnDirectionPlantedAtt(mode, rT, vT, aT, planeRad, burnDir)
	}
	return c.BurnDirectionForBurnAtt(mode, rT, vT, aT, planeRad, burnDir)
}

// slewTargetFor is the direction the slew integrator chases this tick.
// Normally the live commanded direction; Step 6 (lead-compensated
// nodes) overrides it with an upcoming node's ignition direction so
// the craft is converged at BurnStart. v0.10.0+.
// initCraftAttitude seeds a freshly-spawned craft's physical nose with
// its commanded direction so the navball is correct on the first frame
// (before any Tick runs the slew integrator). The integrator's
// zero-init snap guard already covers correctness — this is HUD
// polish. No-op if already set (defensive). v0.10.0+.
func (w *World) initCraftAttitude(c *spacecraft.Spacecraft) {
	if c == nil || c.CurrentAttitudeDir.Norm() != 0 {
		return
	}
	c.CurrentAttitudeDir = w.commandedDirFor(c)
	Recenter(c)
}

func (w *World) slewTargetFor(c *spacecraft.Spacecraft) orbital.Vec3 {
	if dir, ok := w.nodeLeadActive(c); ok {
		return dir
	}
	return w.commandedDirFor(c)
}

func (w *World) stepThrust(c *spacecraft.Spacecraft, mu, dt float64) {
	mode, rT, vT, aT, planeRad, burnDir := w.attitudeContext(c)
	throttle := c.EffectiveThrottle()
	if c.ActiveBurn != nil {
		throttle = c.ActiveBurn.Throttle
		if throttle <= 0 {
			// Defensive fallback: legacy v3-save ActiveBurn with no
			// captured throttle (loaded with zero) → treat as full
			// open, matching the pre-v0.7.6 universal behaviour.
			throttle = 1.0
		}
	}
	// ADR 0058: the core's throttle drives fuel; the thrust the set delivers
	// is ΣT_i·θ_i (solids pinned at 1), as a fraction of c.Thrust. Identical
	// to the core throttle on a single-stage set.
	core := throttle
	if c.ActiveBurn != nil && c.BoosterThrottle != nil {
		// A node was sized (BurnTimeForDV) with every engine at full, so the
		// liquid boosters follow the node's throttle; the player's own value
		// is put back when the step is done.
		saved := c.BoosterThrottle
		c.BoosterThrottle = nil
		defer func() { c.BoosterThrottle = saved }()
	}
	throttle = c.LitThrottle(core)
	// v0.10.0: by default thrust along the craft's physical nose
	// (CurrentAttitudeDir, slewed at the tick top) so burning before
	// alignment bleeds Δv to cosine loss. InstantSAS restores the
	// legacy per-k-step recompute from the commanded mode (byte-
	// identical to pre-v0.10).
	var thrustFn func(r, v orbital.Vec3, t float64) orbital.Vec3
	switch {
	case w.InstantSAS && (mode == spacecraft.BurnPlaneChange || mode == spacecraft.BurnVector):
		// BurnPlaneChange's tilted direction and BurnVector's captured
		// direction can't be decoded from the BurnMode alone, so the
		// per-sub-step ThrustAccelFnAtWithTarget switch can't resolve
		// them. Under InstantSAS thrust along the resolved commanded
		// direction (recomputed per tick — ample for a short burn).
		thrustFn = c.ThrustAccelFnFixedDir(
			c.BurnDirectionPlantedAtt(mode, rT, vT, aT, planeRad, burnDir), mu, throttle)
	case w.InstantSAS && c.ActiveBurn != nil:
		thrustFn = c.ThrustAccelFnPlantedAtt(mode, mu, throttle, rT, vT, aT) // #1037: no trims
	case w.InstantSAS:
		thrustFn = c.ThrustAccelFnAtWithTargetAtt(mode, mu, throttle, rT, vT, aT)
	default:
		thrustFn = c.ThrustAccelFnFixedDir(c.CurrentAttitudeDir, mu, throttle)
	}
	bc := c.EffectiveBallisticCoefficient()
	primary := c.Primary
	// v0.8.4: drag adds to thrust + gravity inside the RK4 closure so
	// finite-burn ascent / descent through atmosphere feels the
	// expected resistance.
	accelFn := func(r, v orbital.Vec3, t float64) orbital.Vec3 {
		return thrustFn(r, v, t).Add(physics.DragAccel(r, v, primary, bc))
	}
	// #537: a planted burn must deliver exactly DVRemaining. When this
	// sub-step's full-thrust Δv would overshoot it, split the step: RK4
	// thrust for the fraction that delivers the remainder, then free-flight
	// (Verlet, drag only) for the rest, instead of thrusting the whole step
	// and clamping only the bookkeeping (which over-delivered up to one
	// step of Δv: ~1 m/s at 1x, ~10 m/s at 10x). Manual burns have no
	// target Δv and always thrust the whole step.
	thrustDt := dt
	if c.ActiveBurn != nil {
		if c.ActiveBurn.EndPeriodSec > 0 { // #1169: what the period still needs, not what was planned
			c.ActiveBurn.DVRemaining = periodBurnDVLeft(c, c.ActiveBurn, mu)
		}
		if mass := c.TotalMass(); mass > 0 {
			dvFull := (c.Thrust * throttle / mass) * dt
			if dvFull > c.ActiveBurn.DVRemaining {
				thrustDt = dt * c.ActiveBurn.DVRemaining / dvFull
				dvFull = c.ActiveBurn.DVRemaining
			}
			c.ActiveBurn.DVRemaining -= dvFull
			if c.ActiveBurn.DVRemaining < 0 {
				c.ActiveBurn.DVRemaining = 0
			}
		}
	}
	before := c.State
	thrustStep := func(h float64) physics.StateVector {
		return physics.StepDragSafe(before, h, primary, bc, func(s physics.StateVector, h float64) physics.StateVector {
			return physics.StepRK4(s, h, accelFn, 0)
		})
	}
	c.State = thrustStep(thrustDt)
	if ap := c.Ascent; ap.Flying() && c.ActiveBurn == nil && ascentAtCutoff(c, ap, c.State) {
		lo, hi := 0.0, thrustDt // ADR 0081: the last sub-step thrusts only up to the target
		for range 30 {
			if mid := (lo + hi) / 2; ascentAtCutoff(c, ap, thrustStep(mid)) {
				hi = mid
			} else {
				lo = mid
			}
		}
		thrustDt, c.State = hi, thrustStep(hi)
		ap.Cut, c.ManualBurn = true, nil
	}
	if coastDt := dt - thrustDt; coastDt > 0 {
		c.State = physics.StepDragSafe(c.State, coastDt, primary, bc, func(s physics.StateVector, h float64) physics.StateVector {
			return physics.StepVerletWithAccel(s, mu, h, func(r, v orbital.Vec3) orbital.Vec3 {
				return physics.DragAccel(r, v, primary, bc)
			})
		})
	}

	// v0.9.1+: route fuel burn through BurnFuel so Stages[0].FuelMass
	// (the source of truth) decrements + SyncFields keeps the flat
	// shadow fields coherent. Pre-v0.9.1 wrote `c.Fuel -= fuelBurned`
	// directly; with Stages now authoritative, that path would leave
	// the bottom stage's tank artificially full and the burn would
	// never terminate from fuel exhaustion.
	c.BurnFuelAt(core, thrustDt)
	c.State.M = c.TotalMass()
}

// burnExhausted reports whether the active burn should be torn down:
// either its Δv was delivered, or its duration window elapsed while the
// firing stage still had fuel AND a resolvable target. v0.12.x: a dry
// firing stage with Δv still owed is NOT exhausted — it is stalled, and
// the caller keeps the burn alive (pausing its EndTime) so it resumes
// after the player stages. Only the fuelled-but-timed-out case
// terminates on duration.
//
// #294 review round 3 (finding J): a held-for-target burn needs the same
// precedence the fuel-stall check already had. Before this, the caller
// (the ONE spot in Tick that both tears down on exhaustion AND pushes
// EndTime for a hold) checked burnExhausted FIRST and activeBurnTargetReady
// only in the else branch — so a hold beginning on the exact tick
// SimTime crosses EndTime (fuel>0, DVRemaining>0, target drops out of
// the slate that same tick) read as "duration elapsed with fuel to
// spare," not "held," and tore the burn down with its remaining
// committed Δv silently discarded. Checking activeBurnTargetReady here,
// with the same "not exhausted" return the fuel-stall check uses, means
// a held burn is never reaped as exhausted regardless of which check the
// caller evaluates first.
//
// burnReady is the caller's already-resolved activeBurnTargetReady(c) for
// this tick (performance finding — see thrustingAt's doc: hoisted once
// per craft per tick rather than re-resolved here on top of the
// sub-step loop's own calls).
func (w *World) burnExhausted(c *spacecraft.Spacecraft, burnReady bool) bool {
	if c.ActiveBurn.DVRemaining <= 0 {
		return true
	}
	if c.ActiveStageFuel() <= 0 {
		return false // stalled, not exhausted — kept alive for staging
	}
	if !burnReady {
		return false // held for want of a resolvable target — not exhausted
	}
	return !w.Clock.SimTime.Before(w.burnTimeLimit(c.ActiveBurn))
}

// burnTimeLimit is when a planned burn stops with Δv still owed. Each step is
// counted at its starting mass, so a burn runs up to half a step past the
// EndTime the rocket equation gives; one base step of grace lets it deliver
// the last of its Δv (#635: 0.13 m/s short moved a Moon pass 500 km).
func (w *World) burnTimeLimit(ab *ActiveBurn) time.Time {
	return ab.EndTime.Add(w.Clock.BaseStep)
}

// canKeplerStep reports whether the analytic warp-lock fast path is
// valid for this tick. Conditions (v0.4.4):
//   - warp > 1× (else Verlet is fine and we want to avoid behavioral
//     differences between paused/realtime and the live integrator)
//   - no active burn (analytic propagation can't accommodate thrust)
//   - bound orbit (e < 1) — KeplerStep itself rejects hyperbolic cases
//
// SOI containment is no longer gated here: keplerStepWithSOICheck
// chunks the analytic step finely enough to detect crossings between
// chunks (v0.4.4 fix for the v0.4.3 heliocentric-transfer-skips-Mars
// bug). If e ≥ 1 we still fall back to Verlet so the per-sub-step SOI
// path handles the non-conic case correctly.
func (w *World) canKeplerStep(c *spacecraft.Spacecraft, simDelta time.Duration) bool {
	// Per-craft active-burn gating: a craft running its own burn or
	// manual-fire can't use the analytic Kepler fast path. Other
	// craft are unaffected.
	if c.ActiveBurn != nil || c.ManualBurn != nil {
		return false
	}
	// Gate on the EFFECTIVE warp this tick — the step size simDelta
	// actually implies — not the player's Selected Warp (Clock.Warp()).
	// Auto-Warp (ADR 0016) drives a high effective warp through
	// clampedWarp's max-seed WITHOUT touching WarpIdx, so Clock.Warp() can
	// read 1× while simDelta is thousands of seconds (e.g. right after a
	// prior Auto-Warp leg set WarpIdx=0). Gating on Clock.Warp() then sent
	// Auto-Warp down the Verlet slow path, which sub-steps at period/100 —
	// a single ~5000 s step through the perigee of a long-period eccentric
	// transfer orbit, aliasing it into a hyperbolic escape (the "Auto-Warp
	// to the plane change flings the craft into solar orbit" bug). At ≤1×
	// (realtime / paused) Verlet's fine sub-stepping is correct and we want
	// it for parity with the live integrator.
	base := w.Clock.BaseStep.Seconds()
	if base <= 0 || simDelta.Seconds() <= base {
		return false
	}
	if canKeplerStepState(c.State, c.Primary.GravitationalParameter(), c.Primary) {
		// A hull that could touch the ground at periapsis needs the contact test.
		el := orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter())
		return el.Periapsis()-c.Primary.RadiusMeters() >= comReach(c)
	}
	// A coast whose path dips into the air is exact (no drag above the
	// cutoff) until it gets there: stay analytic while the tick ends short of
	// the cutoff, else period/100 Verlet steps drift the entry point.
	tAir, ok := airEntryIn(c)
	return ok && tAir > 2*simDelta.Seconds()
}

// canKeplerStepState is the orbital-geometry half of canKeplerStep,
// shared so the Predictor's Kepler-vs-Verlet switch (predict.go) agrees
// with the live integrator on which coast legs the analytic propagator
// can handle. Analytic Kepler propagation is valid only when:
//   - the orbit is bound (e < 1, a > 0) — KeplerStep rejects hyperbolic
//     and parabolic arcs (returns ok=false) anyway, but bail here too;
//   - v0.8.4: periapsis sits above the primary's atmospheric cutoff —
//     drag breaks the conic, so a peri that grazes atmosphere needs the
//     per-sub-step drag accel the Verlet path integrates;
//   - v0.11.4-followup: periapsis sits above the surface — an impactor
//     would Kepler-step straight through an airless body, since only the
//     sub-step loop's ClampToSurface knows about surface contact.
func canKeplerStepState(s physics.StateVector, mu float64, primary bodies.CelestialBody) bool {
	if mu <= 0 {
		return false
	}
	el := orbital.ElementsFromState(s.R, s.V, mu)
	if el.E >= 1 || el.A <= 0 {
		return false
	}
	periAlt := el.A*(1-el.E) - primary.RadiusMeters()
	if atm := primary.Atmosphere; atm != nil && periAlt < atm.CutoffAltitude {
		return false
	}
	if periAlt < 0 {
		return false
	}
	return true
}

// keplerStepWithSOICheck propagates the craft analytically across the
// tick by chunking simDelta into pieces small enough that the craft
// can't outrun any non-current-primary body's SOI per chunk. Between
// chunks, FindPrimary catches SOI crossings and rebases the state.
//
// Chunk size = min(simDelta, smallestForeignSOI / (4·speed)). The
// factor of 4 leaves a 2× safety margin past the trivial "can't
// traverse SOI in one chunk" bound — a bound orbit re-encountering
// the same SOI region within a single tick would otherwise risk a
// missed crossing at high warp.
//
// The step begins at start. On an SOI crossing it stops where the path meets
// the sphere, rebased, and returns the time left (#635): the path past it is
// usually unbound there, which KeplerStep cannot fly.
//
// Returns ok=false, c untouched, if a KeplerStep fails or the path meets the
// ground or air; caller then falls back to Verlet for the whole span.
func (w *World) keplerStepWithSOICheck(c *spacecraft.Spacecraft, start time.Time, simDelta time.Duration) (left time.Duration, ok bool) {
	at, ok := w.chunkedSOIStep(c, start, simDelta.Seconds(), true, func(mu, chunk float64) bool {
		newState, ok := physics.KeplerStep(c.State, mu, chunk)
		if ok {
			c.State = newState
		}
		return ok
	})
	if !ok {
		return simDelta, false
	}
	if at >= simDelta.Seconds() {
		return 0, true
	}
	return simDelta - time.Duration(at*float64(time.Second)), true
}

// soiCrossingTolSec is how closely a coast's SOI crossing is timed.
const soiCrossingTolSec = 0.01

// chunkedSOIStep is keplerStepWithSOICheck's chunk loop with the per-chunk
// propagation swapped out: step advances c.State by chunk seconds under mu
// and reports success. The commanded raise (raise.go) reuses it so a spiral
// is SOI-checked the way a coast is (ADR 0059 decision 4).
//
// Bodies are placed at each chunk's own time, counted from start. With
// stopAtCrossing (a pure coast: step must be repeatable) a crossing is
// bisected to its time and the step ends there; otherwise the switch happens
// at the end of the chunk that crossed. at is the time covered.
func (w *World) chunkedSOIStep(c *spacecraft.Spacecraft, start time.Time, secs float64, stopAtCrossing bool, step func(mu, chunk float64) bool) (at float64, ok bool) {
	sys, calc := w.ephemerisFor(c) // v0.16 / ADR 0015: SOI checks against the Vessel's own System and its ephemeris.
	clockAt := func(s float64) time.Time { return start.Add(time.Duration(s * float64(time.Second))) }
	// v0.11.4-followup: snapshot the entry state + primary so a mid-
	// loop bail (KeplerStep failure or surface-impact predicate)
	// rewinds cleanly. Without the snapshot, partial analytic
	// propagation leaves c.State advanced through chunks 0..i-1
	// before the caller's Verlet fallback re-runs the *full*
	// simDelta from that already-advanced state — double-counting
	// the time. Pre-fix this only mattered when KeplerStep itself
	// failed mid-tick (rare); v0.11.4 adds a surface-impact bail
	// that triggers more often (every airless-body descent across
	// an SOI transition where peri flips sub-surface mid-tick),
	// surfacing the latent partial-advance bug.
	entryState := c.State
	entryPrimary := c.Primary

	chunkCap := chunkDtCap(sys, c.Primary, c.State.V.Norm())

	if chunkCap <= 0 || math.IsInf(chunkCap, 0) || math.IsNaN(chunkCap) {
		chunkCap = secs
	}
	nChunks := int(math.Ceil(secs / chunkCap))
	if nChunks < 1 {
		nChunks = 1
	}
	// Safety cap matching the Verlet sub-step ceiling — a degenerate
	// near-zero chunk size shouldn't blow up the loop.
	if nChunks > 1024 {
		nChunks = 1024
	}
	chunk := secs / float64(nChunks)

	mu := c.Primary.GravitationalParameter()
	for i := 0; i < nChunks; i++ {
		// v0.11.4-followup: bail to Verlet whenever the current
		// orbit's periapsis sits below the primary's surface. This
		// catches both the bound-impactor case (peri sub-surface
		// from the start of the tick — canKeplerStep's gate would
		// already reject) AND the mid-tick SOI-transition case: a
		// craft cruising in Earth SOI with peri above Earth's
		// surface can rebase to Moon mid-chunk and find peri now
		// sub-surface in Moon's frame. Analytic propagation across
		// the next chunk would push the craft straight through the
		// moon; bail so the Verlet path runs ClampToSurface. The
		// entry-snapshot restore above ensures the caller's Verlet
		// re-runs the *full* simDelta from the original state
		// rather than double-stepping from the partial advance.
		if el := orbital.ElementsFromState(c.State.R, c.State.V, mu); el.E < 1 && el.A > 0 {
			periAlt := el.A*(1-el.E) - c.Primary.RadiusMeters()
			// An air body's path still short of the cutoff is exact (canKeplerStep).
			if tAir, inAir := airEntryIn(c); periAlt < comReach(c) && !(inAir && tAir > 2*secs) {
				c.State = entryState
				c.Primary = entryPrimary
				return 0, false
			}
		}
		before := c.State
		if !step(mu, chunk) {
			c.State = entryState
			c.Primary = entryPrimary
			return 0, false
		}
		at = float64(i+1) * chunk
		if stillInPrimaryIn(&sys, calc, c.Primary, c.State.R, clockAt(at)) {
			continue
		}
		if stopAtCrossing {
			// lo is still inside, hi (c.State) is across.
			for lo, hi := 0.0, chunk; hi-lo > soiCrossingTolSec; {
				mid, across := (lo+hi)/2, c.State
				c.State = before
				if !step(mu, mid) {
					c.State = across
					break
				}
				if stillInPrimaryIn(&sys, calc, c.Primary, c.State.R, clockAt(float64(i)*chunk+mid)) {
					lo, c.State = mid, across
				} else {
					hi, at = mid, float64(i)*chunk+mid
				}
			}
		}

		t := clockAt(at)
		positions := make(map[string]orbital.Vec3, len(sys.Bodies))
		for _, b := range sys.Bodies {
			positions[b.ID] = bodyPositionIn(sys, calc, b, t)
		}
		cand := physics.FindPrimary(sys, positions[c.Primary.ID].Add(c.State.R), positions)
		if cand.Body.ID != c.Primary.ID {
			vOld := bodyVelocityIn(sys, calc, c.Primary, t)
			vNew := bodyVelocityIn(sys, calc, cand.Body, t)
			c.State = physics.Rebase(c.State, positions[c.Primary.ID], cand.Inertial, vOld.Sub(vNew))
			c.Primary = cand.Body
			mu = c.Primary.GravitationalParameter()
		}
		if stopAtCrossing {
			break
		}
	}
	if at > secs-soiCrossingTolSec {
		at = secs // the whole span, less rounding
	}
	// One row for the whole step, and only now: a bail above restores
	// entryPrimary and the Verlet fallback redoes the switch.
	if c.Primary.ID != entryPrimary.ID {
		w.recordSOI(c, entryPrimary.EnglishName)
	}
	return at, true
}

// chunkDtCap returns the maximum analytic-step duration for the
// current craft primary, given craft speed. Bound by the smallest
// in-reach foreign body's SOI radius / (4·speed) so no plausibly-
// reachable SOI can be traversed without an intermediate FindPrimary
// check. +Inf when no foreign SOI is in reach.
//
// "In reach" = siblings of the craft's primary (same ParentID, e.g.
// other planets when craft is in Earth SOI) plus direct children of
// the craft's primary (e.g. Luna when craft is in Earth SOI). Tinier
// distant SOIs (Phobos when craft is in Earth SOI, Galilean moons
// when heliocentric) are excluded — too small to enter from a tick's
// worth of travel given the parent-system geometry, and including
// them tanks chunk counts (Phobos's 13 km SOI would force ~1024
// chunks per tick from any planetary orbit).
//
// v0.5.0: pre-moons this just iterated all non-primary bodies. Adding
// moons necessitates the in-reach filter; deeper "is this SOI
// trajectory-reachable in dt" analysis is v0.5.x territory per
// designdocs/terminal-space-program/integration-design.md §6.
func chunkDtCap(sys bodies.System, currentPrimary bodies.CelestialBody, speed float64) float64 {
	if speed <= 0 {
		speed = 1.0
	}
	primaryID := sys.Bodies[0].ID
	cap := math.Inf(1)
	for _, b := range sys.Bodies {
		if b.ID == primaryID || b.ID == currentPrimary.ID {
			continue
		}
		isSibling := b.ParentID == currentPrimary.ParentID
		isChild := b.ParentID == currentPrimary.ID
		if !isSibling && !isChild {
			continue
		}
		parent := sys.ParentOf(b)
		if parent == nil {
			continue
		}
		soi := physics.SOIRadius(b, *parent)
		if soi <= 0 {
			continue
		}
		dt := soi / (4 * speed)
		if dt < cap {
			cap = dt
		}
	}
	return cap
}

// orbitalPeriod returns 2π√(a³/μ) or +Inf on unbound orbits. Used to
// size Verlet sub-steps.
func orbitalPeriod(s physics.StateVector, mu float64) float64 {
	a := physics.SemimajorAxis(s, mu)
	if a <= 0 || math.IsNaN(a) {
		return math.Inf(1)
	}
	return orbital.PeriodFromA(a, mu)
}

// maybeSwitchPrimaryFor runs FindPrimary on the given craft and, if a
// new body should own it, rebases its state vector. v0.8.1+: per-craft
// SOI re-evaluation; called for every craft in the slate. The 20-tick
// throttle still applies (the sub-step path inside integrateOneCraft
// catches mid-tick crossings; this is a backstop).
func (w *World) maybeSwitchPrimaryFor(c *spacecraft.Spacecraft) {
	sys, calc := w.ephemerisFor(c) // v0.16 / ADR 0015: resolve SOI against the Vessel's own System, not Sol.

	// Build body-position map in system-inertial.
	positions := make(map[string]orbital.Vec3, len(sys.Bodies))
	for _, b := range sys.Bodies {
		positions[b.ID] = bodyPositionIn(sys, calc, b, w.Clock.SimTime)
	}

	// Craft inertial position needs the *current* primary offset.
	craftInertial := positions[c.Primary.ID].Add(c.State.R)

	newPrimary := physics.FindPrimary(sys, craftInertial, positions)
	if newPrimary.Body.ID == c.Primary.ID {
		return
	}

	// Compute relative velocity between old and new primary so Rebase
	// gets the velocity delta correct. Planet velocities come from
	// orbital.VelocityAtTrueAnomaly evaluated at current sim time.
	vOld := bodyVelocityIn(sys, calc, c.Primary, w.Clock.SimTime)
	vNew := bodyVelocityIn(sys, calc, newPrimary.Body, w.Clock.SimTime)
	dv := vOld.Sub(vNew)

	oldPos := positions[c.Primary.ID]
	c.State = physics.Rebase(c.State, oldPos, newPrimary.Inertial, dv)
	fromSOI := c.Primary.EnglishName
	c.Primary = newPrimary.Body
	w.recordSOI(c, fromSOI)
}

// bodyInertialVelocity returns the body's velocity in the system-
// inertial frame at the current sim time. Convenience wrapper over
// bodyInertialVelocityAt.
func (w *World) bodyInertialVelocity(b bodies.CelestialBody) orbital.Vec3 {
	return w.bodyInertialVelocityAt(b, w.Clock.SimTime)
}

// bodyInertialVelocityAt returns the body's velocity in the system-
// inertial frame at an arbitrary sim time. Mirrors BodyPositionAt
// for the chained-prediction-rebase use case. v0.8.2.x.
func (w *World) bodyInertialVelocityAt(b bodies.CelestialBody, t time.Time) orbital.Vec3 {
	return bodyVelocityIn(w.System(), w.Calculator, b, t)
}

// bodyVelocityIn is bodyInertialVelocityAt against an explicit System and
// Calculator (see bodyPositionIn).
func bodyVelocityIn(sys bodies.System, calc orbital.Calculator, b bodies.CelestialBody, t time.Time) orbital.Vec3 {
	if b.SemimajorAxis == 0 {
		return orbital.Vec3{}
	}
	M := calc.CalculateMeanAnomaly(b, t)
	E := orbital.SolveKepler(M, b.Eccentricity)
	nu := orbital.TrueAnomaly(E, b.Eccentricity)
	el := orbital.ElementsFromBody(b)

	parent := sys.ParentOf(b)
	if parent == nil {
		// Malformed ParentID — treat as top-level around system primary.
		parent = sys.Primary()
	}
	mu := parent.GravitationalParameter()
	vRel := orbital.VelocityAtTrueAnomaly(el, nu, mu)
	if b.ParentID == "" {
		return vRel
	}
	return bodyVelocityIn(sys, calc, *parent, t).Add(vRel)
}

// NewSaveID returns a fresh random World.SaveID.
func NewSaveID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
