// Package spacecraft holds the Spacecraft type and its mutable runtime
// state (current primary + state vector + fuel). Physics in internal/physics
// operates on StateVector directly; this package is the glue between a
// named vessel, its current primary body, and the propagator.
package spacecraft

import (
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
)

// AscentAutopilot is one vessel's ascent to a round orbit (ADR 0081).
type AscentAutopilot struct {
	TargetAltM float64      // the typed orbit altitude: the high point at cutoff
	PrimaryID  string       // the body it started over
	Normal     orbital.Vec3 // unit normal of the plane it holds
	Dir        orbital.Vec3 // commanded nose
	A, B       float64      // radial acceleration profile: A now, B per second
	TGo        float64      // seconds to cutoff
	PitchRad   float64      // last commanded pitch above the horizon
	Cut        bool         // the engine was cut at the target this tick

	Terminal bool      // the speed is made short of the orbit: steer the low point to safety
	Over     bool      // Terminal: the high point was past the typed altitude this tick
	Settle   time.Time // Terminal: from then on any safe orbit is cut on
	Settled  bool      // Terminal: that time has passed

	Coast   bool    // past first cutoff: the finishing burn is planted or firing
	NodeID  uint64  // the planted finishing burn
	Period  float64 // its round-orbit period, what tells its burn from another
	Burning bool    // the finishing burn has ignited

	Rising    bool      // liftoff: straight up (no air: until RiseUntil; air: until clear of the pad)
	RiseUntil time.Time // zero until the vessel has left the ground

	Air     bool    // through the air: the nose flies the pitch program, not the profile
	Kicked  bool    // the flight path has tipped over to KickRad: from here the nose follows the airflow
	KickRad float64 // the program's one number, chosen at engage
	Lift    float64 // taken over already tipped: the number instead, nose held this far above the flight path
}

// Flying reports whether the autopilot holds the nose and the throttle: not in
// the coast, and not when it is off.
func (a *AscentAutopilot) Flying() bool { return a != nil && !a.Coast }

// Spacecraft is the player vessel. Mass split: DryMass is the bus, Fuel
// is consumable. State is relative to Primary.
type Spacecraft struct {
	// ID is the vessel's stable identity (v0.14.x / ADR 0012). Assigned
	// once from a monotonic World counter when the craft enters the
	// slate; never reused. Targets reference a craft by ID (not by its
	// slice position), so a slate mutation — end-flight, dock, undock,
	// stage — that shifts indices can no longer re-point a stored target
	// at the wrong vessel (GH #87). Zero means "unstamped"; the World
	// stamps it on spawn/load. Persisted (save schema v7+).
	ID uint64

	// BatchID / BatchLead / BatchClampExemptUntil (ADR 0059 decisions 6 and 8):
	// the launch batch this vessel belongs to (minted from NextCraftID; 0 for a
	// vessel spawned, staged or deployed singly), whether it is the batch's
	// carrier, and the instant until which the batch-pair clamp ignores its
	// siblings. Persisted.
	BatchID               uint64
	BatchLead             bool
	BatchClampExemptUntil time.Time

	// Raise is the commanded orbit-raise order, or nil (ADR 0059 decision 4).
	// Persisted.
	Raise *RaiseOrder

	// DeployedBy is the ID of the vessel that released this one with Y, 0 for
	// any other (#1169): how L finds the ring its carrier is building. Persisted.
	DeployedBy uint64

	Name    string
	DryMass float64 // kg
	Fuel    float64 // kg
	Isp     float64 // s — specific impulse, used by finite burns
	Thrust  float64 // N — max engine thrust; zero disables finite burns

	// LoadoutID, Role, Glyph, Color (v0.8.2+) are the craft-type
	// axes from the v0.8 plan §scoping #3:
	//   (i)   propulsion loadout — references Loadouts[ID]; the
	//         per-craft Thrust / Isp / DryMass / Fuel are populated
	//         from the loadout at construction time.
	//   (ii)  role — free-form tag (transfer-stage / lander /
	//         orbiter / tug). HUD/mission-predicate facing only;
	//         no physics impact in v0.8.
	//   (iii) visual — Glyph + Color override the canvas marker so
	//         each craft reads distinctly even when zoomed out
	//         beyond the chevron-resolving threshold.
	//
	// All four are zero-default-safe: pre-v0.8.2 saves load with
	// empty strings, and the lookup paths fall back to the S-IVB-1
	// default loadout when LoadoutID is empty.
	LoadoutID string
	Role      string
	Glyph     string
	Color     string

	// Throttle is the engine power factor in [0, 1]; effective
	// thrust = Thrust * Throttle. v0.7.3+. Zero means "engine off"
	// (the live value after the player cuts throttle) — it is NOT a
	// legacy/unset sentinel promoted to 1.0; Spacecraft.EffectiveThrottle
	// returns it verbatim. Every constructor must therefore set Throttle
	// explicitly (NewInLEO and the save-load path do); literal
	// Spacecraft{} test fixtures use Thrust=0 so the engine path is
	// never entered and the value is moot. (ManeuverNode.EffectiveThrottle
	// is the one that maps 0→1.0, for the per-node firing throttle —
	// that promotion is node-local and does not apply here.)
	Throttle float64

	// BoosterThrottle is the commanded throttle of a liquid booster in the
	// lit set (ADR 0058 decision 2); nil means it follows Throttle. Solids
	// ignore it (pinned at 1). Transient until the S8 wire; cleared on the
	// booster drop.
	BoosterThrottle *float64 `json:"-"`

	// CoreAutoOff: the player moved the core throttle during the Falcon Heavy
	// auto hold (CoreAuto), which ends for the flight. Session state, never saved.
	CoreAutoOff bool `json:"-"`

	// ThrottleTarget is which throttle the throttle keys move (ADR 0058
	// decision 3). Session state, never saved: a load starts on All.
	ThrottleTarget ThrottleTarget `json:"-"`

	// LastThrottleChangeAt is the sim-time at which Throttle most
	// recently changed value. v0.8.6.x+: the warp clamp uses this
	// to suppress high warp for a brief window after the player
	// adjusts throttle, so a 1000× throttle ramp doesn't alias the
	// integrator the same way a finite burn does. Zero value means
	// "never changed since spawn" — treated as no recent change.
	// Not persisted to saves; resets on load (acceptable since the
	// clamp window is sub-second).
	LastThrottleChangeAt time.Time `json:"-"`

	// v0.8.0 — RCS / monopropellant precision-maneuver thruster.
	// Monoprop is the consumable propellant pool (kg); MonopropCapacity
	// is the max tank load. RCSThrust is total RCS engine thrust (N),
	// sized linearly off DryMass at construction. RCSIsp is the
	// specific impulse of the monoprop engine (~220 s, vs ~420 s for
	// the J-2 main).
	//
	// All four are zero on legacy v3 saves; the loader populates
	// defaults from DryMass so old saves inherit RCS without a
	// schema bump.
	Monoprop float64
	// Cargo (ADR 0057 5.2) is the flat mirror of every stage's CargoKg +
	// HoldKg, summed by SyncFields. Its own mass term: TotalMass adds it, but
	// DryMass does not (the derived RCS pool scales with DryMass).
	Cargo            float64
	MonopropCapacity float64
	RCSThrust        float64
	RCSIsp           float64

	// v0.8.4 — atmospheric drag coupling. BallisticCoefficient is
	// (C_D · A / m) in m²/kg — the multiplicative factor in the drag
	// equation a = -0.5 · ρ · |v_rel|² · BC · v̂_rel. Higher means
	// more drag per unit dynamic pressure (the inverse of the
	// aerospace-standard m/(C_D·A) convention; named for what the
	// integrator actually multiplies). Zero is treated as the default
	// 0.01 m²/kg (S-IVB-1 baseline) so legacy saves don't need a
	// schema bump — see EffectiveBallisticCoefficient.
	BallisticCoefficient float64

	Primary bodies.CelestialBody
	State   physics.StateVector

	// SystemIdx (v0.16 / ADR 0015) binds this Vessel to one System for
	// its lifetime, fixed at spawn. It is an index into the
	// name-sorted-Sol-first w.Systems slice. The simulator integrates
	// each Vessel against w.Systems[SystemIdx] — not the currently-viewed
	// system — so a parked Sol craft keeps orbiting correctly while the
	// player flies a craft in another System. There is no interstellar
	// transfer; SOI transitions and Docking stay within one System. Zero
	// (Sol) is the correct default for the seed Vessel and any save
	// predating the per-Vessel binding (see save_migrate_v7_to_v8).
	SystemIdx int

	// v0.8.1+ — per-craft mission/flight state. Pre-v0.8.1 these
	// lived on World, which meant a single planted burn was shared
	// across all craft and the in-flight ActiveBurn followed
	// whichever craft was active at integrator time. Per-craft
	// ownership ties planted nodes + live engine state to the craft
	// they were planted for, regardless of which craft the player
	// is currently flying.
	//
	// Nodes are sorted by TriggerTime ascending (sim package owns
	// the sort helper). ActiveBurn / ManualBurn are mutually
	// exclusive — a planted finite burn or a held manual burn, not
	// both. AttitudeMode + EngineMode are the live manual-flight
	// state.
	Nodes      []ManeuverNode
	ActiveBurn *ActiveBurn
	// swapped is true while onEngine has the SuperDraco figures in the lit
	// stage (the state the old Thrust == SuperThrust comparison stood in for).
	swapped    bool
	ManualBurn *ManualBurn

	// RendezvousPlan is the last Rendezvous Burn planted from the picker,
	// kept after the node fires (see RendezvousPlan).
	RendezvousPlan *RendezvousPlan

	// DryOrder (#466, ADR G5 Q1): the throttle is a standing order. Set
	// when a held manual burn ends because the lit stage ran dry; the
	// next staging relights the new bottom engine at the standing
	// throttle. Deliberately NOT part of the thrusting predicate
	// (AnyCraftThrusting / StackMidBurn): a dry vessel must not pin warp
	// at 10x. Transient: neither ManualBurn nor Throttle is persisted, so
	// a reloaded vessel comes up with cold engines and no order.
	DryOrder     bool
	AttitudeMode BurnMode
	EngineMode   EngineMode

	// RCSFineLevel selects the per-pulse Δv magnitude for live RCS
	// trim: level 0 = the coarse RCSDvQuantum (0.1 m/s), each level up
	// divides by 10 (0.01, 0.001 m/s) for sub-second orbital-period
	// trim on a low-budget comsat. Transient manual-flight state — not
	// persisted (resets to coarse on load) and dropped on dock,
	// alongside AttitudeMode / EngineMode.
	RCSFineLevel int

	// CurrentAttitudeDir (v0.10.0+) is the craft's *actual* nose
	// unit vector in the same world/primary frame as State.R/V —
	// the physical orientation, distinct from the *commanded*
	// direction recomputed from AttitudeMode each tick. The slew
	// integrator (sim.integrateOneCraft) rotates this toward the
	// commanded direction at SlewRate; stepThrust + the navball
	// sub-observer read it instead of recomputing, so burning
	// before alignment bleeds Δv to cosine loss. A zero vector
	// means "uninitialized" — the first slew tick snaps it to the
	// commanded direction (no slew-from-garbage, no nose teleport
	// on a pre-v0.10.0 save). Persists in saves so a craft caught
	// mid-slew restores its real nose.
	CurrentAttitudeDir orbital.Vec3

	// InertialDir (ADR 0063 §1) is the direction a BurnInertial hold slews
	// to and keeps; the arrow keys rotate it. Zero means "the current nose".
	// shortcut: not persisted (no schema bump), so after a load the hold
	// falls back to the current nose and only an in-progress slew is lost;
	// fold it into the schema-20 bump if that ever matters.
	InertialDir orbital.Vec3

	// SiteDir (ADR 0067) is the direction a BurnSite hold slews to: the
	// landing autopilot writes it every tick. Transient: the next tick
	// rewrites it, so it is not saved.
	SiteDir orbital.Vec3 `json:"-"`

	// Landing is the Site+ autopilot's state (ADR 0067 decision 13); nil when
	// the vessel never engaged it.
	Landing *LandingAutopilot

	// Ascent is the launch autopilot's state (ADR 0081); nil when it is off.
	// Not saved: a load comes up with the engine off and the ordinary hold.
	Ascent *AscentAutopilot

	// LZClaim (ADR 0068) is the LZ this vessel is flying to. Not saved.
	LZClaim LZClaim `json:"-"`

	// AttitudeRate (ADR 0055 slice 0) is the nose's inertial angular
	// velocity in rad/s, world axes, measured by the sim from the slew it
	// applied this tick. It is what makes a port point's velocity more than
	// State.V: a stack pivots about its center of mass (#1176), so its port
	// point moves at State.V + AttitudeRate x (port - center). Transient (a
	// load starts at zero until the first tick) and never persisted.
	AttitudeRate orbital.Vec3 `json:"-"`

	// centred is set while State.R holds the center of mass instead of the
	// engine end (#1176). Only RideCenter and SetCenterState set it, so
	// whoever asks for the orbit state never adds the offset twice.
	centred bool

	// SlewRateDegPerSec (v0.10.0+) caps attitude angular rate in
	// **sim-time** (deg/s, integrated against the warp-scaled tick).
	// Zero => DefaultSlewRateDegPerSec. Set from the loadout at
	// construction (NewFromLoadout); not stage-derived, so SyncFields
	// does not touch it, and it is re-applied via the loadout on load
	// rather than persisted.
	SlewRateDegPerSec float64

	// DockedComponents (v0.8.3+) records the original craft that
	// fused into this composite, so an Undock keystroke can
	// restore them. Empty for non-composite craft. Populated by
	// sim.DockCrafts in render-order; flattened across chained
	// docks (a composite that docks with another contributes both
	// its own components and the other's identity to the result).
	DockedComponents []DockedComponent

	// NewestSeam (schema v20, ADR 0063 §4) is the index in DockedComponents
	// where the block docked last begins: [lead..., drop...] puts the drop's
	// components after the lead's, so the newest seam is not always the top.
	// 0 means unknown (a record from an older save, a spawned stack): the last
	// component. Read it through NewestSeamStart.
	NewestSeam int

	// PortAim (ADR 0074 decision 5) is the port of THIS vessel the active
	// vessel's target aims at (a PortKey), "" for auto. Set by the World from
	// Target.Port; never saved. VesselPortGeometry reads it so every gate, the
	// magnet and the Proximity chip pick the aimed port, not the nearest.
	PortAim string

	// Landed (v0.9.2+): true when the craft is parked on the
	// primary's surface co-rotating with the ground. While Landed,
	// the integrator bypasses gravity / drag / thrust and recomputes
	// R from `LaunchLatDeg` / `LaunchLonDeg` each tick using the
	// renderer's `BodyFixedToWorld` projection — so the craft stays
	// at the texture-rendered "Cape Canaveral" pixel as the body
	// rotates. Cleared automatically when the engine ignites — see
	// `World.StartManualBurn` and the planted-burn fire path. Set
	// on `SpawnSpec.Launchpad=true` spawns. Persists in saves so a
	// paused-on-pad session restores correctly.
	Landed bool

	// LaunchLatDeg / LaunchLonDeg (v0.9.2+) record the body-fixed
	// (lat, lon) of the launchpad spawn. Only meaningful when
	// Landed=true; the integrator re-derives R from these +
	// the body's current rotation phase each tick (rather than
	// rotating R via Rodrigues, which drifted off the texture's
	// Florida pixel because the v0.8.5+ Snyder-orthographic
	// rendering has a sub-observer-frame rotation that's view-
	// dependent — see render.BodyFixedToWorld doc).
	//
	// Latitude in degrees north positive; longitude in degrees east
	// positive (real-Earth-style). Persists in saves.
	LaunchLatDeg float64
	LaunchLonDeg float64

	// LiftoffSimTime (schema v18, ADR 0062 decision 2) is the sim instant the
	// craft first left the pad (OnPad cleared by thrust beating weight). Zero
	// until then and for any craft that never sat on a pad.
	LiftoffSimTime time.Time

	// HasLaunchSite (schema v15, #611) is true when LaunchLatDeg /
	// LaunchLonDeg name a real launch pad: set by a Launchpad spawn and
	// copied to a stage jettisoned from a landed parent. An orbit spawn
	// leaves them at the zero value with this false, so the launch view
	// shows no downrange for it instead of a distance from lat 0, lon 0.
	HasLaunchSite bool

	// Crashed (v0.11.4+): destructive-impact lifecycle flag. Set by
	// the surface-contact predicate (physics.ClampToSurface call
	// site) when impact velocity exceeds V_CRIT or nose alignment
	// fails NOSE_TOL, or when the vessel is not designed to
	// soft-land. While Crashed the vessel skips integration (no
	// gravity / drag / thrust / slew) and renders dimmed with no
	// flame. Cleared only by end-flight removal (vessel leaves the
	// world). Persists in saves so a paused-mid-impact session
	// restores the crashed state. See ADR 0004 for the full
	// lifecycle. `omitempty`-default-false; no SchemaVersion bump.
	Crashed bool

	// CanSoftLand (v0.11.4+): true when the vessel kind is designed
	// to land — Apollo-LM-style Lander, Falcon-9 first stage. The
	// surface-contact predicate consults this as a hard prerequisite
	// for the soft-land branch: a Saturn V capsule that grazes the
	// surface at 5 m/s is Crashed, not Landed, even though the
	// kinematic checks would otherwise qualify. Sourced from the
	// catalog loadout at construction; not mutated at runtime.
	// `omitempty`-default-false (existing vessels are crash-only).
	CanSoftLand bool

	// HasParachute (v0.12 Slice 3, ADR 0008): the Vessel-level mirror
	// of the bottom stage's per-Stage parachute capability. Re-derived
	// from Stages[0] on every SyncFields exactly like CanSoftLand, so
	// it rides the hardware across a decouple (the chute capability
	// becomes "active" once the chute-bearing stage is the bottom /
	// surviving core). Gates the Stage-action arm path and the
	// auto-deploy check. `omitempty`-default-false.
	HasParachute bool

	// Crewed / Controllable (v0.23 / ADR 0027): vessel-level mirrors of
	// the per-stage CommandSource, re-derived by SyncFields across the
	// whole stack on every staging / dock / load. Controllable is true
	// when the vessel has any command source (crewed pod or probe core);
	// Crewed is true when any is a crewed pod (crewed vessels are never
	// comms-gated). A vessel with neither is passive debris. Construction
	// (NewFromLoadout / NewFromStages) and save-load stamp a default
	// command source on a command-less *vessel* so it stays controllable;
	// jettisoned stages get no default, so a spent booster is debris.
	Crewed       bool
	Controllable bool

	// AntennaKind / AntennaRangeM (v0.23 / ADR 0027): the vessel's
	// effective comms antenna — the longest-ranged one across its stages,
	// re-derived by SyncFields. Read by the connectivity graph. AntennaNone /
	// zero means no antenna. AntennaRangeM is a rated range in metres (the
	// combinability model; see sim.commLinkRangeM).
	AntennaKind   string
	AntennaRangeM float64

	// ChuteState (v0.12 Slice 3, ADR 0008): the runtime parachute
	// deploy state — STOWED → ARMED → DEPLOYED, one-way, DEPLOYED
	// terminal. Lives alongside Landed / Crashed (the other surface-
	// lifecycle runtime flags). Zero value = ChuteStowed, so pre-Slice-3
	// saves load stowed; `omitempty`, no SchemaVersion bump. While
	// ChuteDeployed, EffectiveBallisticCoefficient returns the fixed
	// ChuteDeployedBC and the surface-arrival predicate gains a second
	// (nose-waived) route into Landed.
	ChuteState ChuteState

	// OnPad (v0.11.4+): true between Launchpad spawn and first
	// liftoff. Set by surfaceSpawnPosVel; cleared on the first
	// Landed=false transition. Distinguishes "fresh launchpad
	// spawn" from "post-flight soft land" for the ViewLaunch
	// auto-route handler (which fires only when OnPad && Landed
	// transitions false→true). Soft-lands clear OnPad on liftoff,
	// so the post-flight Landed transition does NOT rip the player
	// into ViewLaunch mid-touchdown.
	OnPad bool

	// LandedLatDeg / LandedLonDeg (v0.11.4+): soft-landed touchdown
	// coordinates. When non-zero, integrateLanded reads these instead
	// of LaunchLatDeg / LaunchLonDeg (which retain their original
	// spawn-site meaning — useful for downrange-from-launch reads
	// even after a return-and-relaunch cycle). Same north-positive /
	// east-positive convention as LaunchLatDeg.
	LandedLatDeg float64
	LandedLonDeg float64

	// PitchTrim (v0.9.2+) is a signed pitch offset (radians)
	// applied on top of the active BurnMode's computed direction.
	// Positive values rotate the thrust vector eastward of the
	// mode's natural direction (about the local-north axis at the
	// craft's current position); negative rotates west. Used by
	// ascent gravity-turn flight: the player launches BurnRadialOut
	// (vertical), trims +5–15° east via the ← / → keys to start
	// the gravity turn, then switches to BurnSurfacePrograde once
	// surface-relative velocity is established. Reset via the `\`
	// key. Persists in saves so a paused-mid-ascent session restores
	// the player's trim setting.
	PitchTrim float64

	// HeadingTrim (v0.42+, ADR 0049 decision 8, #453) is a signed
	// heading offset in radians from due east, the same "offset
	// from natural, zero means no trim" shape as PitchTrim above
	// (not an absolute compass bearing) — so the zero value every
	// &Spacecraft{} literal already gets for free is exactly the
	// due-east default the ADR specifies, with no per-constructor
	// initialisation required. The player-facing commanded heading
	// (000°=north, 090°=east, 180°=south, 270°=west) is
	// HeadingTrimDueEastRad + HeadingTrim; see ApplyHeadingTrim.
	// Every ascent used to be pinned due east because PitchTrim only
	// ever rotated about local north, so the reachable inclination
	// floor (|launch latitude|) was the only orbit a player could
	// reach. Nudged +/-5 degrees via the heading-trim keys (the
	// PitchTrim idiom), applied to BurnDirection BEFORE PitchTrim so
	// pitch tilts within the commanded heading's vertical plane
	// rather than always the due-east one. Persists in saves (schema
	// v10 to v11; pre-v11 saves have no such key at all, and decode
	// to the same due-east-default zero value migrateV10PayloadToV11
	// writes explicitly) so a paused-mid-ascent session restores the
	// player's heading.
	HeadingTrim float64

	// PortPitchTrim / PortYawTrim (ADR 0055 decision 4) are the arrows' trim
	// while NavMode is PORT: radians the nose is tipped toward the port
	// face's up / right (negative: down / left), applied after the hold by
	// PortLean. Session-only: not in the save envelope, zeroed on entering
	// or leaving PORT. One pair (this or PitchTrim/HeadingTrim) is live.
	PortPitchTrim float64
	PortYawTrim   float64

	// NavTrimStash holds the pitch trim + heading pair of each nav-mode slot
	// that is not live (index = sim.navTrimSlot: SURF and ORBIT share 0, TGT
	// 1, PORT 2, SITE 3). Session-only: not in the save envelope; the saved
	// pair is the live PitchTrim/HeadingTrim of the saved nav mode.
	NavTrimStash [4][2]float64 // {PitchTrim, HeadingTrim}

	// Stages (v0.9.1+) is the source of truth for dry mass /
	// propellant / engine numbers. Stages[0] is the BOTTOM stage
	// (the currently-firing engine + the next to be jettisoned by
	// World.StageActive); Stages[len-1] is the TOP stage (core
	// payload — last to fire). Single-stage craft carry exactly
	// one Stage.
	//
	// The historical flat fields above (DryMass, Fuel, Thrust,
	// Isp, Monoprop, MonopropCapacity, RCSThrust, RCSIsp) are
	// derived shadow-mirror values refreshed by SyncFields
	// (stage.go). Read sites use the flat fields directly — no
	// API churn for the dozens of pre-v0.9.1 consumers. Write
	// sites must mutate the relevant Stage entry and call
	// SyncFields (or use the BurnFuel / BurnMonoprop helpers).
	//
	// Save schema v6 serializes Stages; the flat fields are
	// re-derived on Load via SyncFields. Pre-v6 saves migrate by
	// wrapping the v5 flat fields into a single-element Stages
	// slice (see internal/save/save_migrate_v5_to_v6.go).
	Stages []Stage

	// DecouplePlan (v0.12 Slice 2 / ADR 0007) is a bottom-up list of
	// group sizes describing how many contiguous bottom Stages each
	// staging press releases as a single jettisoned craft. Nil/empty
	// ⇒ all-ones (one Stage per press — the historical behaviour).
	// Copied from the Loadout at construction (NewFromLoadout) and
	// consumed positionally by World.StageActive: each press pops
	// DecouplePlan[0] bottom stages, then advances DecouplePlan =
	// DecouplePlan[1:]. The Apollo Stack ships [1,1,1,2] so the
	// descent + ascent LM pair extracts together as one 2-stage
	// craft, leaving the CSM core. A released multi-stage craft
	// inherits NO plan, so its internal boundaries fall back to
	// single-pop (the extracted LM surface-stages its descent alone
	// with no special-casing). Persisted on the save wire as
	// decouple_plan,omitempty so a mission saved mid-staging restores
	// the correct remaining grouping.
	DecouplePlan []int

	// Target (v0.9.3 polish) is this craft's bound target. Pre-
	// polish, target was a single World.Target slot shared across
	// all crafts; pressing `T` while controlling craft A would
	// toggle the target visible to craft B too. Per-craft Target
	// gives each vessel its own binding, restored on switch via
	// World.setActiveCraftIdx so w.Target stays in sync with the
	// currently-active craft. Zero value (TargetNone) is the safe
	// default for fresh / loaded crafts.
	Target Target

	// NavFrame (schema v23, ADR 0067 P22) is this craft's navball frame, the
	// int value of sim.NavMode. Checkpointed from World.NavMode when the
	// player switches away (and on save), restored when they switch back.
	NavFrame int

	// LeftInLaunchView (#1001) is set when the player switches away while this
	// vessel was in the V chase-cam; switching back re-enters V. Transient:
	// deliberately not in the save or relay wire.
	LeftInLaunchView bool
	// LaunchZoom is the player's +/- zoom on this vessel in the launch view, in
	// metres a dot; 0 is automatic, by altitude. Kept while the vessel lives,
	// through leaving the view and switching away. Saved; not sent to another
	// player (StripCrossOwnerTargetRefs).
	LaunchZoom float64
}

// DockedComponent is a snapshot of one pre-dock craft identity
// kept on its composite. Used by sim.Undock to restore the
// original vessels. State (position / velocity / nodes / burns)
// isn't preserved — the docked craft sit at the composite's state
// while joined; on undock they re-emerge near the composite's
// current state. v0.8.3+.
type DockedComponent struct {
	Name             string
	LoadoutID        string
	Role             string
	Glyph            string
	Color            string
	DryMass          float64
	FuelCapacity     float64
	MonopropCapacity float64
	Isp              float64
	Thrust           float64
	RCSThrust        float64
	RCSIsp           float64
	// CanSoftLand / HasParachute (v0.12 Slice 3, ADR 0008): the two
	// surface-arrival capability flags, captured so Undock can restore
	// them onto the rebuilt single-stage craft. Without this a chute-
	// bearing capsule (or a CanSoftLand lander) that docks then undocks
	// loses its capability — the restored Stages[0] would default false
	// and SyncFields would re-derive a false mirror, crashing the Earth
	// splashdown the chute exists for. (DockedComponent still doesn't
	// record the full per-stage breakdown — that broader gap is the
	// banked v0.9.1.x follow-up the Undock comment notes — but the
	// landing capabilities are cheap to carry and load-bearing.)
	CanSoftLand  bool
	HasParachute bool
	// Stages (v0.12 / ADR 0009): the component's full per-stage
	// breakdown, captured so Undock can restore a MULTI-stage craft
	// (e.g. the Apollo LM = Descent + Ascent released as a docked nose
	// payload after transposition). Closes the v0.9.1.x gap the flat
	// single-stage fields above couldn't cover. Empty/nil ⇒ Undock
	// falls back to the legacy single-stage prorate rebuild (old saves,
	// single-stage components). The recorded FuelMass is a dock-time
	// snapshot used only for the stage COUNT + identity; Undock reads
	// LIVE per-stage fuel from the composite's current Stages (the
	// firing Stages[0] is drained while docked, so the snapshot fuel
	// goes stale — see sim.Undock).
	Stages []Stage

	// Owner + CraftID (v0.28 S5 / ADR 0034 cross-player docking):
	// ownership provenance for a component in a cross-player stack. Owner
	// is the guest player's fingerprint when this component rides in
	// another player's stack; empty means it belongs to the World that
	// holds the composite (the current stack owner). CraftID is the
	// component's pre-dock stable Spacecraft.ID — for a guest component
	// it is the ID UndockGuest hands back so the craft returns to its
	// owner's World unchanged. Both zero-value/empty for a same-player
	// dock (the classic single-World composite), so old saves and local
	// docking are untouched; additive omitempty on the wire, no save
	// schema bump (matching the CanSoftLand / Stages precedent above).
	Owner   string
	CraftID uint64

	// AttitudeMode (schema v20, ADR 0063 §7) is the hold the vessel flew the
	// tick BEFORE the latch, so an undock gives each piece its hold back. A
	// pointer because nil (a record from an older save) must mean Inertial,
	// not Prograde, the zero BurnMode.
	AttitudeMode *BurnMode

	// Mate (ADR 0074) says which port of which other component this one
	// hangs on (the tree is rooted at component 0, so a host can have a higher
	// index after a re-root). nil is the legacy chain: component k sits on the far end of
	// component k-1, top to top. Not in the save wire before schema 26, so a
	// reload reads every composite as a legacy chain (the stages and names
	// survive; the picture and the free ports go back to the chain's).
	Mate *DockMate

	// DockedEnds lists this part's own ends (top, bottom, side-a, side-b)
	// whose seam was made by two vessels docking in flight. It is a mark on
	// the END, not on child or host, so it stays true when a release or a
	// re-root swaps which side of the seam is the child. nil (a spawned stack
	// or pack, or a save from before the mark) says nothing: SeamIsDock then
	// falls back to the CraftID rule. Not in the save wire yet (schema 26).
	DockedEnds []string
}

// DockMate is one seam of the mate tree: End is the end of THIS component at
// the seam (top, bottom, side-a, side-b), Host the component index it hangs
// on, HostEnd that component's end at the seam.
type DockMate struct {
	End     string
	Host    int
	HostEnd string
}

// AsDockedComponent captures s's identity + capacity fields into a
// DockedComponent record. v0.8.3+: used by DockCrafts to populate
// the composite's DockedComponents list.
func (s *Spacecraft) AsDockedComponent() DockedComponent {
	mode := s.AttitudeMode
	return DockedComponent{
		AttitudeMode:     &mode,
		Name:             s.Name,
		LoadoutID:        s.LoadoutID,
		Role:             s.Role,
		Glyph:            s.Glyph,
		Color:            s.Color,
		DryMass:          s.DryMass,
		FuelCapacity:     s.Fuel, // pre-dock fuel becomes "capacity" for share calc on undock
		MonopropCapacity: s.MonopropCapacity,
		Isp:              s.Isp,
		Thrust:           s.Thrust,
		RCSThrust:        s.RCSThrust,
		RCSIsp:           s.RCSIsp,
		CanSoftLand:      s.CanSoftLand,
		HasParachute:     s.HasParachute,
		// v0.12 / ADR 0009: record the full stage breakdown so a
		// multi-stage component (the LM) round-trips through Undock.
		Stages: append([]Stage(nil), s.Stages...),
		// v0.28 S5: carry the pre-dock stable identity. Both undocks hand it
		// back (ADR 0063 §5: the cross-player return and the local release).
		// Owner is left empty here — DockGuestCraft
		// stamps it on the guest's contributed components.
		CraftID: s.ID,
	}
}

// EffectiveThrottle returns Throttle clamped to [0, 1]. Zero means
// "engine off" — that's the real value the player sees in the HUD
// after pressing `x` (cut throttle), so it cannot be silently
// promoted to 1.0. All Spacecraft constructors must set Throttle
// explicitly (see NewInLEO and the save-load path); the test
// fixtures that build literal Spacecraft{} use Thrust=0 so the
// engine path is never entered and the throttle value is moot.
func (s *Spacecraft) EffectiveThrottle() float64 {
	t := s.Throttle
	if t < 0 {
		return 0
	}
	if t > 1 {
		t = 1
	}
	if t > CoreAutoThrottle && s.CoreAuto() {
		return CoreAutoThrottle
	}
	return t
}

// CoreAutoThrottle is the core throttle the Falcon Heavy auto hold flies at
// (measured 50 to 70 % lets the boosters reach a window that closes).
const CoreAutoThrottle = 0.6

// CoreAuto reports the auto hold: side boosters (a liquid pair) with a recovery
// place still burn their tank, so the core holds CoreAutoThrottle from liftoff
// until BECO, as the real Falcon Heavy does. The player's own value is never
// rewritten: the hold ends at BECO (the reserve held, or the pair dropped), or
// at once when the player moves the core throttle (CoreAutoOff). Boosters set to
// none leave the core alone.
func (s *Spacecraft) CoreAuto() bool {
	if s.CoreAutoOff || len(s.Stages) < 2 {
		return false
	}
	b := s.Stages[0]
	return b.LitWithAbove && b.RecoverMode != RecoverNone && b.HeldKg == 0 && b.FuelMass > 0 && s.HasLiquidBooster()
}

// TotalMass returns dry + fuel + monoprop + cargo.
func (s *Spacecraft) TotalMass() float64 { return s.DryMass + s.Fuel + s.Monoprop + s.Cargo }

// SurfaceLatLon returns the craft's body-fixed surface coordinates in
// degrees (north-positive, east-positive): the soft-touchdown coords when
// set, else the launchpad-spawn coords ("when non-zero, read these
// instead"). Meaningful when the craft is Landed. Single source of truth
// for both the landed-integration pin (sim.integrateLanded) and the
// mission evaluator's surface position (sim.missionEvalContext). v0.21+.
func (s *Spacecraft) SurfaceLatLon() (lat, lon float64) {
	lat, lon = s.LaunchLatDeg, s.LaunchLonDeg
	if s.LandedLatDeg != 0 || s.LandedLonDeg != 0 {
		lat, lon = s.LandedLatDeg, s.LandedLonDeg
	}
	return lat, lon
}

// DefaultBallisticCoefficient is the v0.8.4 baseline (C_D · A / m)
// for an S-IVB-1-class craft in m²/kg. Used as the fallback when
// Spacecraft.BallisticCoefficient is zero — legacy saves and any
// loadout that hasn't been tuned yet inherit this.
const DefaultBallisticCoefficient = 0.01

// EffectiveBallisticCoefficient returns the per-craft drag
// coefficient (C_D · A / m, m²/kg). v0.9.2.1+: prefers the bottom
// stage's per-stage BC (Stages[0].BallisticCoefficient) so a
// multi-stage craft gets the firing stage's actual cross-section /
// mass profile — critical for low-altitude Saturn V launches where
// the v0.8.4 default (0.01 m²/kg, tuned for an LEO S-IVB-1 where
// drag was always zero) makes drag dominate at sea level. Falls
// back to s.BallisticCoefficient (legacy field), then
// DefaultBallisticCoefficient.
func (s *Spacecraft) EffectiveBallisticCoefficient() float64 {
	// v0.12 Slice 3 (ADR 0008): a deployed parachute swamps the
	// capsule's own drag. Absolute replace at the top of the chain so
	// terminal velocity is predictable and mass-independent.
	if s.ChuteState == ChuteDeployed {
		return ChuteDeployedBC
	}
	return s.BareBallisticCoefficient()
}

// BareBallisticCoefficient is the drag of the hull with no canopy: what
// EffectiveBallisticCoefficient reports for every chute state but DEPLOYED.
func (s *Spacecraft) BareBallisticCoefficient() float64 {
	if len(s.Stages) > 0 {
		b := s.Stages[0]
		m := s.TotalMass()
		switch {
		// ADR 0069 decision 4: a dropped stage falls engines-first by its
		// own diameter and the mass it has left.
		case s.Role == RoleJettisonedStage && b.DiameterM > 0 && m > 0:
			return sizeBC(FallingStageCd, b.DiameterM, m)
		// A launch stage's tuned figure is for the full stack; the figure
		// grows as propellant burns off (BC = C_D*A/m). Equals the tuned
		// figure with full tanks.
		case b.BallisticCoefficient > 0:
			if m > 0 {
				return b.BallisticCoefficient * ((m + max(b.FuelCapacity-b.FuelMass, 0)) / m)
			}
			return b.BallisticCoefficient
		// A capsule or lander with no figure of its own: diameter and mass.
		case b.DiameterM > 0 && m > 0:
			return sizeBC(CapsuleCd, b.DiameterM, m)
		}
	}
	if s.BallisticCoefficient > 0 {
		return s.BallisticCoefficient
	}
	return DefaultBallisticCoefficient
}

// Drag coefficients for things that fall (ADR 0069 decision 4). Capsule: the
// Apollo CM heat-shield-forward, C_D 1.31 at 85 km / 9.6 km/s on D_b^2*pi/4
// (Moss, Glass & Greene, AIAA 2006-3577, NASA LaRC, Table 4). Falling stage:
// a blunt-ended cylinder end-on, 0.81 for l/d > 2 and 1.17 for a flat disk
// (Hoerner, via aerospaceweb.org); engines-first estimates run 1.0 to 1.2.
const (
	CapsuleCd      = 1.3
	FallingStageCd = 1.0
)

// sizeBC is C_D * frontal area / mass for a round hull of the given diameter.
func sizeBC(cd, diameterM, massKg float64) float64 {
	return cd * math.Pi * diameterM * diameterM / 4 / massKg
}

// RCSDeltaV estimates how much more Δv the current monoprop pool
// supports via the rocket equation against TotalMass minus monoprop
// (i.e. the dry-fuel mass after the monoprop is exhausted). v0.8.0+.
func (s *Spacecraft) RCSDeltaV() float64 {
	if s.RCSIsp <= 0 || s.Monoprop <= 0 {
		return 0
	}
	mDry := s.DryMass + s.Fuel + s.Cargo
	if mDry <= 0 {
		return 0
	}
	m0 := mDry + s.Monoprop
	return s.RCSIsp * g0 * math.Log(m0/mDry)
}

// Altitude returns |r| − primary mean radius. Can go negative if the
// spacecraft is inside the primary — the caller (HUD / crash detection)
// decides what to do about that.
func (s *Spacecraft) Altitude() float64 {
	return s.State.R.Norm() - s.Primary.RadiusMeters()
}

// OrbitalSpeed returns |v| in the primary-relative frame.
func (s *Spacecraft) OrbitalSpeed() float64 { return s.State.V.Norm() }

// NewInLEO builds a spacecraft in a 500 km circular prograde parking orbit
// around the provided primary (typically Earth), inclined SeedInclinationDeg
// to the primary's equator (#566), ascending node along body-frame +X.
// v0.6.1: bumped from 200 → 500 km — clears the visual zone close to the
// Earth disk so the live orbit ellipse and craft glyph are immediately
// distinguishable from the body when the camera spawns focused on the craft.
//
// Mass / propulsion numbers (v0.5.13+) modeled on the Saturn V S-IVB —
// the J-2-powered third stage that performed trans-lunar injection for
// every Apollo Moon mission:
//   - DryMass 11000 kg (S-IVB empty was ~12 400 kg; rounded down for
//     a no-payload solo profile)
//   - Fuel 40000 kg (much less than real S-IVB's ~106 t — sized for
//     Δv 6.3 km/s, enough for Luna round trip without over-provisioning)
//   - Isp 421 s (J-2 vacuum)
//   - Thrust 1023 kN (J-2 spec)
//
// Δv budget = 421 × g₀ × ln(51000/11000) ≈ 6.3 km/s — Luna round trip
// with margin. TLI burn time at this thrust ≈ 110 s (vs ~10 min for the
// pre-v0.5.13 ICPS). The short burn keeps gravity-rotation finite-burn
// loss < 0.1%, so the auto-plant Hohmann delivers near-exact apoapsis
// without needing the impulsive workaround. Pre-v0.5.13 the ICPS-class
// vessel had a 10-min TLI that lost ~27% of apoapsis-raise to
// integration error.
//
// History: v0.5.6 ICPS-1, v0.5.13+ S-IVB-1. Apollo's actual TLI stage
// is a better fit for the no-payload Luna-mission profile this default
// targets.
func NewInLEO(earth bodies.CelestialBody) *Spacecraft {
	return NewInLEOAtPhase(earth, 0)
}

// SeedInclinationDeg is the default vessel's orbital inclination in
// Earth's equatorial frame (ISS-like). The KSC pad sits at 28.61 N, so
// a launch from it can only reach inclinations of 28.61 or more; an
// equatorial seed made it unreachable (a ~3.8 km/s plane change). At
// 51.6 the pad passes under the seed's plane twice a day and the pad
// window names the heading to fly. Issue #566.
const SeedInclinationDeg = 51.6

// NewInLEOAtPhase is NewInLEO generalised over the position on the
// orbit: the same default Apollo TLI on the same 500 km circular
// SeedInclinationDeg orbit, placed phaseDeg degrees prograde around the ring
// from the seed spot (body-frame +X). NewInLEO is exactly phase 0.
// The multiplayer fleet reset (--reset-fleet) uses this to space each
// enrolled player's fresh vessel evenly around one shared orbit.
func NewInLEOAtPhase(earth bodies.CelestialBody, phaseDeg float64) *Spacecraft {
	return NewInLEOAtInclination(earth, phaseDeg, SeedInclinationDeg)
}

// RingState is the world-frame position and velocity of a circular orbit
// of radius r and speed v (a negative v runs it retrograde within the
// plane) in the primary's equatorial frame: ascending node at body-frame
// +X (RAAN 0), inclined inclDeg about that axis, the vessel phaseDeg of
// argument of latitude past the node. Every vessel placed with the same
// inclDeg shares one plane whatever its phase, which is what keeps a
// spawned partner coplanar with the seed (#566).
func RingState(frame orbital.BodyFrame, r, v, phaseDeg, inclDeg float64) (R, V orbital.Vec3) {
	th := phaseDeg * math.Pi / 180
	inc := inclDeg * math.Pi / 180
	ci, si := math.Cos(inc), math.Sin(inc)
	tilt := func(x, y float64) orbital.Vec3 { return orbital.Vec3{X: x, Y: y * ci, Z: y * si} }
	return frame.ToWorld(tilt(r*math.Cos(th), r*math.Sin(th))), frame.ToWorld(tilt(-v*math.Sin(th), v*math.Cos(th)))
}

// NewInLEOAtInclination is NewInLEOAtPhase with an explicit inclination
// (degrees, Earth equatorial frame, ascending node at body-frame +X).
// The game itself always seeds SeedInclinationDeg; this exists so a test
// about equatorial geometry can ask for an equatorial vessel by name
// (inclDeg 0) instead of depending on what the seed happens to be.
func NewInLEOAtInclination(earth bodies.CelestialBody, phaseDeg, inclDeg float64) *Spacecraft {
	r := earth.RadiusMeters() + 500e3
	mu := earth.GravitationalParameter()
	v := math.Sqrt(mu / r)
	c := NewFromLoadout(LoadoutDefaultID)
	c.Name = "Apollo TLI-1" // ADR 0053 §4: the fresh game starts in the S-IVB + LM + CSM stack.
	// v0.23 / ADR 0027: the player's starting vessel is crew-tended, so it
	// is never comms-gated — the player learns to fly without a connectivity
	// constraint on their first ship; the probes they later launch ARE gated.
	// Overrides the probe core EnsureCommandSource stamped at construction.
	if len(c.Stages) > 0 {
		top := len(c.Stages) - 1
		c.Stages[top].CommandSource = CommandCrewed
		c.SyncFields()
	}
	c.Primary = earth
	// v0.8.6+: rotate the body-frame circular state into world coords
	// so the orbit is built in Earth's equatorial frame, not the world
	// XY plane (which is offset by
	// Earth's 23.44° axial tilt). Pre-v0.8.5.7 there were no tilts so
	// the two coincided.
	//
	// The phase rotates position and velocity together about the body
	// frame's pole, so every phase yields the identical circular orbit:
	// at th=0 this reduces to the historical {X: r} / {Y: v} seed.
	//
	// #566: the circle is then tilted inclDeg about the
	// frame's X axis (ascending node at body-frame +X, RAAN 0). The tilt
	// is applied after the phase, so every phase sits on the one shared
	// inclined plane (the phase is the argument of latitude).
	frame := orbital.ReferenceFrameForPrimary(earth)
	R, V := RingState(frame, r, v, phaseDeg, inclDeg)
	c.State = physics.StateVector{
		R: R,
		V: V,
		M: c.TotalMass(),
	}
	return c
}

// DefaultRCSLoadout returns canonical (monoprop, capacity, thrust, isp)
// for a craft of the given dry mass. Linear scaling per v0.8 plan
// scoping decision #8: RCSThrust = k_T · m_dry, capacity = k_M · m_dry,
// tuned so a default S-IVB-1-class craft (11000 kg dry + 40000 kg
// fuel) gets ~30 m/s of RCS Δv budget — enough for proximity ops
// without being twitchy.
//
// kCap was 50/11000 in the initial v0.8.0 cut; the v0.8 plan's "~28
// m/s budget" formula `Isp · g₀ · ln(m₀/m_dry)` conflated total fuel
// ejection with monoprop ejection, and the realised budget at 50 kg
// was only ~2 m/s. To actually hit the planned ~30 m/s on a 51 t
// wet craft at Isp=220 the monoprop pool needs ~720 kg (a 1.4 %
// mass fraction — physically realistic). v0.8.0+.
func DefaultRCSLoadout(dryMass float64) (monoprop, capacity, thrust, isp float64) {
	const (
		kCap   = 720.0 / 11000.0 // ~720 kg monoprop on a 11000 kg dry craft → ~30 m/s budget
		kThr   = 440.0 / 11000.0 // ~440 N RCS thrust on a 11000 kg dry craft
		ispRCS = 220.0           // typical hypergolic monoprop Isp
	)
	capacity = kCap * dryMass
	thrust = kThr * dryMass
	isp = ispRCS
	monoprop = capacity // ship full
	return
}

// RideCenter shifts State.R from the engine end onto the center of mass, from
// away, for one integration. The returned func shifts it back, to away (the
// offset after the turn); a surface arrival has already set the engine end.
func (s *Spacecraft) RideCenter(from orbital.Vec3) (back func(to orbital.Vec3)) {
	s.State.R = s.State.R.Add(from)
	s.centred = true
	return func(to orbital.Vec3) {
		s.centred = false
		if !s.Landed && !s.Crashed {
			s.State.R = s.State.R.Sub(to)
		}
	}
}

// SetCenterState gives a forecast's copy of a vessel a state whose R is the
// center of mass (#1176).
func (s *Spacecraft) SetCenterState(st physics.StateVector) { s.State, s.centred = st, true }

// Centred reports that State.R is the center of mass.
func (s *Spacecraft) Centred() bool { return s.centred }
