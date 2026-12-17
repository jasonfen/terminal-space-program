package spacecraft

import (
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
)

// TriggerEvent selects how a node's TriggerTime is determined. v0.6.0+.
//
// Absolute (zero value) preserves the v0.1–v0.5 semantics: TriggerTime
// is set explicitly at plant time and never changes.
//
// The event-relative modes leave TriggerTime zero at plant time; the
// resolver in sim's executeDueNodes computes TriggerTime once at the
// first Tick where the live orbit yields a future crossing (lazy
// freeze). After resolution the node behaves like an Absolute node.
//
// v0.8.1+: lifted from internal/sim into internal/spacecraft so each
// Spacecraft can own its own []ManeuverNode without an import cycle.
type TriggerEvent int

const (
	TriggerAbsolute TriggerEvent = iota
	TriggerNextPeri
	TriggerNextApo
	TriggerNextAN
	TriggerNextDN
	// TriggerNextClosestApproach (v0.9.3+) resolves to the next
	// time-to-encounter between the active craft and a target craft
	// captured at plant time via ManeuverNode.TargetCraftIdx. Lazy-
	// frozen on the first tick after plant the same way AN / DN are.
	// Only valid for the four target-relative burn modes; pickable
	// in the m-form only when World.Target.Kind == TargetCraft at
	// plant time.
	TriggerNextClosestApproach
)

// String returns a human-readable label for the trigger event.
func (e TriggerEvent) String() string {
	switch e {
	case TriggerAbsolute:
		return "T+"
	case TriggerNextPeri:
		return "next peri"
	case TriggerNextApo:
		return "next apo"
	case TriggerNextAN:
		return "next AN"
	case TriggerNextDN:
		return "next DN"
	case TriggerNextClosestApproach:
		return "next closest approach"
	}
	return "?"
}

// AllTriggerEvents lists the trigger modes in canonical UI cycle order.
var AllTriggerEvents = [...]TriggerEvent{
	TriggerAbsolute,
	TriggerNextPeri,
	TriggerNextApo,
	TriggerNextAN,
	TriggerNextDN,
	TriggerNextClosestApproach,
}

// ManeuverNode represents a planned burn. v0.5.14+: TriggerTime is the
// burn-CENTER moment (the planner's intended firing point), not the
// burn start. For impulsive burns (Duration=0) center == start ==
// TriggerTime. For finite burns the integrator actually starts the
// burn at TriggerTime - Duration/2 so the burn is centered on
// TriggerTime.
//
// Duration controls finite vs impulsive: zero = instant Δv (legacy
// v0.1 path); non-zero = sustained engine burn lasting up to Duration
// or until DV is delivered, whichever first. Finite-burn execution
// is driven by Spacecraft.ActiveBurn during subsequent ticks.
//
// PrimaryID is the body whose frame the burn was planned in (empty =
// the craft's home primary at plant time). Auto-plant transfers
// (v0.3.1) plant a geocentric departure plus a heliocentric / arrival-
// frame node; PrimaryID lets the planner UI render a frame-distinct
// glyph and lets the burn-execution layer warn if a node fires in an
// unexpected frame.
//
// Event (v0.6.0+) selects whether TriggerTime is absolute or resolved
// from a live-orbit event. Zero value = TriggerAbsolute.
//
// v0.8.1+: ManeuverNode lives on Spacecraft.Nodes (was World.Nodes).
type ManeuverNode struct {
	// ID (v0.16 / ADR 0016) is the node's stable identity, stamped by
	// World.stampNodeID when the node is planted. sortNodes reorders the
	// Nodes slice on every plant, so neither a slice index nor a pointer
	// survives an edit — a feature that must follow one specific node
	// (Auto-Warp's frozen target) resolves it by this ID instead
	// (World.nodeByID). Additive zero-value-omitempty, following the
	// TargetCraftID / PlaneChangeRad / BurnDirUnit precedent — nodes
	// planted before this field, or loaded from an older save, carry ID 0
	// until EnsureNodeIDs back-fills them, so no migration is needed.
	ID          uint64 `json:",omitempty"`
	TriggerTime time.Time
	Mode        BurnMode
	DV          float64
	Duration    time.Duration
	PrimaryID   string
	Event       TriggerEvent
	// Throttle (v0.7.6+) is the engine throttle setting [0, 1] used
	// for this node's burn. Zero (the JSON omitempty default) is
	// remapped to 1.0 — full open — by EffectiveThrottle so v1–v3
	// saves and pre-v0.7.6 plant paths keep their prior behaviour
	// without explicit migrations. Per-node throttle decouples
	// planted burns from live `Craft.Throttle` so adjusting throttle
	// mid-coast doesn't slow an in-flight planted burn.
	Throttle float64
	// Engine is the engine the node was planned for (R9: decided at plan time,
	// stamped by World.PlanNode; zero = main). Saved as `engine` (omitempty);
	// a save without it falls back to AdvisoryKey on load (see craft_wire.go).
	Engine EngineMode `json:"-"`
	// TargetCraftID (v0.14.x / ADR 0012; was the one-based slate index
	// TargetCraftIdx) is the stable Spacecraft.ID of the target craft
	// this node was planted against, captured at plant time. Populated
	// only for the four target-relative modes (BurnTargetPrograde /
	// Retrograde / BurnTarget / AntiTarget) and for the
	// TriggerNextClosestApproach event. Zero-value-omitempty: non-target
	// nodes save without the field, no schema bump for that.
	//
	// Bound by identity at plant time so neither a later target switch
	// nor a slate mutation (end-flight / dock / undock / stage) silently
	// retargets the planted burn — the node stays aimed at the exact
	// craft the player chose, or degrades to no-op if that craft is gone
	// (resolve via World.craftByID at fire time). Zero means "no target".
	TargetCraftID uint64 `json:",omitempty"`
	// TargetGhostOwner (v0.28 S4, ADR 0034) names the remote player (ssh
	// key fingerprint) when this node was planted against a *ghost* —
	// another player's coasting craft. When non-empty, TargetCraftID is
	// the REMOTE craft's stable id, resolved against the transient ghost
	// slate (World.ghostByRef) rather than the local slate. Empty (the
	// common case) means TargetCraftID is a local craft id — unchanged
	// v0.14.x behaviour. A coasting ghost is Kepler-exact between reports,
	// so a node planted against it has craft-to-craft plan quality; when
	// the ghost burns the plan goes stale and the player replans — the
	// report corrects the ghost, not the node. NEVER persisted: save
	// drops the whole ref (owner + remote id) so a reloaded node can't
	// mistake a remote id for a local one. Zero-value-omitempty, no
	// schema bump.
	TargetGhostOwner string `json:",omitempty"`
	// PlaneChangeRad (v0.10.4+) is the signed orbital-plane rotation
	// angle (radians) for a BurnPlaneChange node — the angle the
	// horizontal velocity is rotated through about the radial axis.
	// Populated only for BurnPlaneChange (the `I` inclination auto-
	// plant); zero for every other mode. Zero-value-omitempty so
	// non-plane-change nodes save without the field — no schema bump,
	// same convention as TargetCraftIdx.
	PlaneChangeRad float64 `json:",omitempty"`
	// BurnDirUnit (v0.12.x+) is the fixed inertial (primary-relative)
	// unit thrust direction for a BurnVector node — the fused-Lambert
	// departure Δv direction, carrying eccentricity + raise + plane
	// change together. Populated only for BurnVector (the fused [H]
	// auto-plant); the zero vector for every other mode. Captured at
	// plant time and held for the burn (the craft slews to it). Save
	// round-trips it additively, following the CurrentAttitudeDir
	// schema-v6 precedent — no migration.
	BurnDirUnit orbital.Vec3 `json:",omitempty"`
	// AdvisoryKey (#293) tags a node planted by a single-keystroke
	// advisory planner — "K" (PlanRendezvousNudge) or "C"
	// (PlanCircularizeAtApoapsis) — with which key planted it. A second
	// press of the SAME key replaces its own previous unfired node
	// instead of stacking a stale duplicate behind it (the sim layer's
	// replaceAdvisoryNode matches on this field before planting); a
	// different advisory key, or an ordinary multi-step plan (H/I/
	// porkchop/manual), never touches another key's queued node. Empty
	// string (the zero-value omitempty default) means "not a
	// replaceable advisory node" — the common case for every node type
	// that predates this field. Additive zero-value-omitempty, same
	// precedent as ID / TargetCraftID / PlaneChangeRad / BurnDirUnit —
	// no save-schema migration needed.
	AdvisoryKey string `json:",omitempty"`
	// RendezvousArrivalSec / RendezvousOrbitLabel / RendezvousLaps (ADR 0045 S7,
	// #400) are set only on a planted Rendezvous Burn (AdvisoryKey ==
	// "rendezvous-burn", internal/sim's AdvisoryKeyRendezvousBurn — spacecraft
	// can't reference that constant, it lives in the sim package one layer
	// up) — the sim layer's own copy of the Rendezvous Planner row it
	// plants, carried on the node so a LATER Engage press can commit to
	// the plan's own arrival directly (rendezvousCommitFromPlantedBurnNode)
	// instead of re-searching within the 4h horizon rendezvousCommitFromPlantedNode
	// (the plain trim-nudge sibling) still does: a multi-lap rendezvous can
	// land its arrival well past that window (ADR 0045 §5 — "the 4h
	// window bounds a search, not a plan").
	//
	// RendezvousArrivalSec is seconds from THIS NODE'S OWN TriggerTime to the
	// rendezvous instant, so the absolute arrival is recovered as
	// TriggerTime.Add(RendezvousArrivalSec) with no extra state. It is
	// planner.RendezvousBurnOption.TArrival from a ladder row solved AT the
	// (Kepler-propagated) state the craft will actually be in at
	// TriggerTime — not the row solved at plant time re-anchored by
	// subtracting the lead buffer (the plant-time row's own TArrival
	// isn't relative to TriggerTime; PlanRendezvousBurn re-solves the whole
	// ladder from the TriggerTime state instead, see its own doc
	// comment). RendezvousOrbitLabel is planner.RendezvousOrbit.String() ("their
	// orbit" / "your orbit" / "the crossing") — a plain string, not the
	// planner.RendezvousOrbit enum itself, again because spacecraft cannot
	// import planner (sibling packages, ADR — see axisLabelToBurnMode's
	// doc comment in internal/sim/rendezvous.go for the mirror-image
	// constraint). RendezvousLaps is the chosen Lap Ladder row's lap count.
	//
	// All three are zero for every node but a planted Rendezvous Burn.
	// Additive, same zero-value-omitempty precedent as PlaneChangeRad /
	// BurnDirUnit / AdvisoryKey above — no save-schema migration.
	RendezvousArrivalSec float64 `json:",omitempty"`
	RendezvousOrbitLabel string  `json:",omitempty"`
	RendezvousLaps       int     `json:",omitempty"`
	// EndPeriodSec (#1169) ends a prograde or retrograde burn when the orbital
	// period reaches this many seconds, instead of when DV is spent; DV is then
	// the estimate the HUD and the projection read. Zero = ends on DV.
	EndPeriodSec float64 `json:",omitempty"`
	// RefusalNoticed (#294 review finding 2) mirrors ActiveBurn's field of
	// the same name: marks that World has already stamped
	// LastNodeTargetRefusal for this node refusing to fire (target-
	// relative, due, bound target not yet resolved) — so the HUD flash
	// fires once per stall instead of every tick the node sits wedged at
	// the front of the queue. Runtime-only; excluded from the wire form.
	RefusalNoticed bool `json:"-"`
	// GhostAbsentSince (#294 second-round review finding 1) is the
	// wall-clock moment a due ghost-ref node first found its target
	// owner absent from the current session's roster (in a session, but
	// not a member of it — most often this player's OWN session having
	// just reconnected, before the very first refreshSession primes
	// World.Session). Lets executeDueNodesFor give the owner the same
	// targetLockRelatchGrace tolerance reconcileTargetLock's active-target
	// watchdog gives (internal/serve/reporting.go) before cancelling the
	// node outright — an owner mid-reconnect must not cost a planted
	// node. Reset to zero the moment the owner is seen present again.
	// Runtime-only; excluded from the wire form (a reloaded node starts
	// with no absence recorded).
	GhostAbsentSince time.Time `json:"-"`
}

// TargetCraftIDValue returns the bound target craft's stable ID and
// ok=false when no target was bound at plant time. omitempty drops
// "no target" nodes from the wire. Resolve the ID to a live craft via
// World.craftByID at use time. v0.14.x / ADR 0012 (was
// TargetCraftIdxValue, which returned a slate index).
func (n ManeuverNode) TargetCraftIDValue() (uint64, bool) {
	if n.TargetCraftID == 0 {
		return 0, false
	}
	return n.TargetCraftID, true
}

// SetTargetCraftID binds the node to a craft by its stable ID. v0.14.x.
func (n *ManeuverNode) SetTargetCraftID(id uint64) { n.TargetCraftID = id }

// ClearTargetCraftID unbinds the node's target. v0.14.x.
func (n *ManeuverNode) ClearTargetCraftID() { n.TargetCraftID = 0 }

// TargetGhostRef returns the node's ghost target ref — the remote
// player's owner handle + craft id — and ok=false when the node isn't
// bound to a ghost. v0.28 S4 (ADR 0034).
func (n ManeuverNode) TargetGhostRef() (owner string, craftID uint64, ok bool) {
	if n.TargetGhostOwner == "" || n.TargetCraftID == 0 {
		return "", 0, false
	}
	return n.TargetGhostOwner, n.TargetCraftID, true
}

// IsTargetRelative reports whether this node's burn mode requires a
// target craft state to resolve direction. v0.9.3+.
func (n ManeuverNode) IsTargetRelative() bool {
	return IsTargetRelativeMode(n.Mode)
}

// IsTargetRelativeMode reports whether the given burn mode requires
// a target craft state. Used by m-form cycle gating and resolver
// dispatch. v0.9.3+.
func IsTargetRelativeMode(m BurnMode) bool {
	switch m {
	case BurnTargetPrograde, BurnTargetRetrograde, BurnTarget, BurnAntiTarget:
		return true
	}
	return false
}

// EffectiveThrottle returns the throttle to use when firing this
// node's burn, mapping the JSON omitempty zero-default to 1.0 (full
// open). v0.7.6+.
func (n ManeuverNode) EffectiveThrottle() float64 {
	if n.Throttle <= 0 {
		return 1.0
	}
	if n.Throttle > 1 {
		return 1.0
	}
	return n.Throttle
}

// IsResolved reports whether the node's TriggerTime has been set —
// either because the node was planted with TriggerAbsolute or because
// the lazy-freeze resolver has fired for an event-relative node.
func (n ManeuverNode) IsResolved() bool {
	return n.Event == TriggerAbsolute || !n.TriggerTime.IsZero()
}

// BurnStart returns the sim-time at which the integrator should fire
// this node's burn. For impulsive nodes (Duration=0) BurnStart equals
// TriggerTime. For finite nodes BurnStart is `TriggerTime - Duration/2`
// so the burn is centered on TriggerTime. v0.5.14+.
func (n ManeuverNode) BurnStart() time.Time {
	if n.Duration <= 0 {
		return n.TriggerTime
	}
	return n.TriggerTime.Add(-n.Duration / 2)
}

// BurnEnd returns the sim-time at which the integrator should
// terminate this node's burn (regardless of Δv-remaining or fuel
// state). v0.5.14+.
func (n ManeuverNode) BurnEnd() time.Time {
	if n.Duration <= 0 {
		return n.TriggerTime
	}
	return n.TriggerTime.Add(n.Duration / 2)
}

// OverBudget reports whether this node's planned Δv exceeds c's currently
// remaining Δv (ADR 0047 §2's Over-budget Node), and the shortfall in m/s
// (0 when within budget). An over-budget node plants anyway — refuelling,
// staging, or docking a tug can all legitimately need more than the craft's
// current fuel state supports — this just flags it. The ONE predicate shared
// by the NODES/planner-list marker (internal/tui/screens/orbit_chips.go,
// nextQueuedNodeLine) and the tut-plan Flight School objective (#426); do
// not fork this formula, extend it here.
func (n ManeuverNode) OverBudget(c *Spacecraft) (shortfallMs float64, over bool) {
	if c == nil {
		return 0, false
	}
	shortfall := n.DV - c.RemainingDeltaV()
	if shortfall > 0 {
		return shortfall, true
	}
	return 0, false
}

// ActiveBurn is the runtime state of an in-progress finite burn. Set
// by the dispatcher when a node with Duration>0 fires; cleared when
// DVRemaining hits zero or SimTime passes EndTime. v0.8.1+: lives on
// Spacecraft.ActiveBurn so each craft can run its own burn
// concurrently.
type ActiveBurn struct {
	Mode        BurnMode
	DVRemaining float64
	EndTime     time.Time
	PrimaryID   string
	Throttle    float64
	// Engine mirrors ManeuverNode.Engine onto the running burn.
	Engine EngineMode `json:"-"`
	// TargetCraftID (v0.14.x / ADR 0012; was TargetCraftIdx) is the
	// stable Spacecraft.ID of the burn's target — zero means no target
	// bound. Populated when a target-relative finite-burn node fires;
	// the world's stepThrust resolves the target snapshot from this each
	// tick (via craftByID) so the burn keeps tracking even if the player
	// swaps World.Target or the slate shifts mid-burn.
	TargetCraftID uint64 `json:",omitempty"`
	// TargetGhostOwner (v0.28 S4) mirrors ManeuverNode.TargetGhostOwner
	// onto the running burn: when non-empty, TargetCraftID is a REMOTE
	// craft id resolved against the ghost slate each tick. Empty ⇒ local
	// ref, unchanged behaviour. Never persisted (save drops the ref).
	TargetGhostOwner string `json:",omitempty"`
	// PlaneChangeRad (v0.10.4+) carries the BurnPlaneChange rotation
	// angle from the firing node onto the running burn, so the
	// attitude/thrust path can resolve the tilted plane-change
	// direction each tick. Zero for non-plane-change burns.
	PlaneChangeRad float64 `json:",omitempty"`
	// BurnDirUnit (v0.12.x+) mirrors ManeuverNode.BurnDirUnit onto the
	// in-flight burn so the attitude/thrust path resolves the fixed
	// BurnVector direction each tick. Zero for non-BurnVector burns.
	BurnDirUnit orbital.Vec3 `json:",omitempty"`
	// EndPeriodSec mirrors ManeuverNode.EndPeriodSec onto the running burn:
	// stepThrust sets DVRemaining from it before every step.
	EndPeriodSec float64 `json:",omitempty"`
	// RefusalNoticed (#294 review finding 1) marks that World has already
	// stamped LastNodeTargetRefusal for the CURRENT stretch of this burn
	// being held for want of a resolvable target — so the HUD flash fires
	// once per stall, not every tick the burn stays held. Reset to false
	// the moment the target resolves again, so a later stall (the ref
	// going stale, then coming back, then going stale again) gets its own
	// fresh notice. Runtime-only session state, deliberately excluded
	// from the wire form (no save/load meaning — a reloaded burn starts
	// unnoticed).
	RefusalNoticed bool `json:"-"`
	// PlannedDV (ADR 0048 / decision 4, additive omitempty) is the firing
	// node's original n.DV, captured at ignition. DVRemaining decrements
	// as the burn integrates, so by teardown it no longer names "the
	// number that matters" for the finish announcement — PlannedDV lets
	// the fired and finished Event Flashes report the same Δv figure,
	// matching ADR 0048's example ("node 1 burned — 3054 m/s, ...").
	PlannedDV float64 `json:"planned_dv,omitempty"`
	// NodeIndex (ADR 0048 / decision 4, additive omitempty) is the firing
	// node's 0-based ordinal within its craft's Nodes slice at ignition —
	// the same "node #N" convention FrameTransition.NodeIndex uses.
	// executeDueNodesFor already strips a fired node out of c.Nodes, so
	// by teardown there's no other way to recover which node this was;
	// captured here so the finish Event Flash can still say "node 1".
	NodeIndex int `json:"node_index,omitempty"`
}

// TargetCraftIDValue mirrors ManeuverNode.TargetCraftIDValue — returns
// the stable ID the burn is bound to, or ok=false when no target was
// captured at fire time. Resolve via World.craftByID. v0.14.x / ADR 0012.
func (b ActiveBurn) TargetCraftIDValue() (uint64, bool) {
	if b.TargetCraftID == 0 {
		return 0, false
	}
	return b.TargetCraftID, true
}

// BurnStalled reports whether a planted burn is paused waiting for the
// player to stage: Δv is still owed but the firing (bottom) stage has run
// dry, so no thrust is being produced. The burn stays alive and resumes
// automatically once a fuelled stage is decoupled into place (v0.12.x
// pause-and-resume across staging). Drives the HUD "stage to resume"
// prompt and the throttle-cut abort path.
func (s *Spacecraft) BurnStalled() bool {
	return s.ActiveBurn != nil && s.ActiveBurn.DVRemaining > 0 && s.ActiveStageFuel() <= 0
}

// ManualBurn is the runtime state of a v0.7.3+ player-held manual
// burn. Mirrors ActiveBurn's role in the integrator dispatch but
// carries no Δv budget, no end time, and no fixed mode — direction
// comes from Spacecraft.AttitudeMode (which the player can update on
// the fly via the attitude keys), and the burn ends when the player
// stops it or fuel runs out. StartTime is informational only.
//
// v0.8.1+: lives on Spacecraft.ManualBurn.
type ManualBurn struct {
	StartTime time.Time
}
