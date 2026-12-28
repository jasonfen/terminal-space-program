package sim

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/planner"
	"github.com/jasonfen/terminal-space-program/internal/recorder"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Type aliases — the underlying types now live in
// internal/spacecraft so each Spacecraft can own its own []Nodes,
// ActiveBurn, ManualBurn without an import cycle. Aliases keep
// existing `sim.ManeuverNode` / `sim.TriggerNextPeri` references
// working unchanged. v0.8.1+.
type (
	TriggerEvent = spacecraft.TriggerEvent
	ManeuverNode = spacecraft.ManeuverNode
	ActiveBurn   = spacecraft.ActiveBurn
	ManualBurn   = spacecraft.ManualBurn
)

const (
	TriggerAbsolute            = spacecraft.TriggerAbsolute
	TriggerNextPeri            = spacecraft.TriggerNextPeri
	TriggerNextApo             = spacecraft.TriggerNextApo
	TriggerNextAN              = spacecraft.TriggerNextAN
	TriggerNextDN              = spacecraft.TriggerNextDN
	TriggerNextClosestApproach = spacecraft.TriggerNextClosestApproach
)

// AllTriggerEvents re-exports the spacecraft-package canonical UI
// cycle order so existing `sim.AllTriggerEvents` references keep
// compiling.
var AllTriggerEvents = spacecraft.AllTriggerEvents

// StartManualBurn opens the active craft's engine in its current
// AttitudeMode at its current Throttle. No-op if a planted
// ActiveBurn is already in flight on the active craft (planted
// burns own the engine until they complete), fuel is empty, or
// engine is in RCS mode. Idempotent.
//
// v0.8.1+: per-active-craft. Each craft owns its own ManualBurn —
// switching active craft mid-flight does not move the in-flight
// engine to the new craft.
func (w *World) StartManualBurn() {
	c := w.ActiveCraft()
	if c == nil {
		return
	}
	c.OnSuperDraco(func() { w.startManualBurn(c) })
}

func (w *World) startManualBurn(c *spacecraft.Spacecraft) {
	if !w.canCommand(c) { // ADR 0027: igniting the engine is a command, gated without a connection
		return
	}
	if c.ActiveBurn != nil || c.ManualBurn != nil {
		return
	}
	if c.ActiveStageFuel() <= 0 || c.Thrust <= 0 {
		return
	}
	if c.EngineMode == spacecraft.EngineRCS {
		return
	}
	if c.EffectiveThrottle() <= 0 {
		return
	}
	// v0.9.2+: engine ignition releases a Landed craft into normal
	// integration. Pre-fix, a craft on the launchpad with Landed=true
	// would stay parked even after `b` engaged — the manual-burn
	// thrust accumulated against an integrator that never updated R/V
	// because the Landed bypass returned early. Clearing here means
	// the next Tick runs normal physics with the surface co-rotation
	// velocity as the initial condition.
	// #716: only when thrust beats weight; otherwise integrateOneCraft keeps
	// the craft seated, burning, and releases it at the first tick it can lift.
	if w.canLiftOff(c) {
		w.leavePad(c)
	}
	// #298: the pilot taking manual thrust supersedes the standing
	// rendezvous intent — release arm + driver so the coast can't warp
	// against the burn (mirrors the driver yielding to node burns).
	// Clearing the arm matters as much as the driver: an arm left
	// standing restarts the coast on the next serve tick.
	if w.rendezvousWarpEngaged() {
		w.DisengageRendezvousWarp()
	}
	c.DryOrder = false
	w.withdrawRendezvousPlan(c) // manual thrust: a planted rendezvous is no longer the course
	c.ManualBurn = &ManualBurn{StartTime: w.Clock.SimTime}
}

// StopManualBurn cuts the active craft's manual burn. No-op when
// no manual burn is in flight on the active craft.
func (w *World) StopManualBurn() {
	if c := w.ActiveCraft(); c != nil {
		c.ManualBurn = nil
		c.DryOrder = false // an explicit cut cancels the standing order
	}
}

// ToggleManualBurn engages or disengages the active craft's manual
// burn. v0.7.3.2+ explicit-engage gate.
func (w *World) ToggleManualBurn() {
	c := w.ActiveCraft()
	if c == nil {
		return
	}
	w.burnKeyFoundLit = c.ManualBurn != nil
	if c.ManualBurn != nil {
		if c.Ascent != nil && !w.canCommand(c) {
			return // the engine is the ascent's, and it takes no command
		}
		if c.SolidLit() { // ADR 0058 decision 4: a solid can't be cut, so b is x on all
			w.SetThrottleFor(ThrottleAll, 0)
			return
		}
		w.StopManualBurn()
		return
	}
	w.StartManualBurn()
}

// throttleZeroEpsilon floors a near-zero throttle to exactly 0 before
// SetThrottle's cut check. AdjustThrottle reaches 0% by repeated ±0.1
// float additions (the `X`/`Z` -10%/+10% keys); ten of those from 1.0
// lands on 1.3878e-16, not exactly 0.0 (binary floating point can't
// represent 0.1 exactly), so the exact-equality cut check below used
// to silently miss it — the throttle row rounds to a display "0%" but
// ManualBurn never clears, leaving the engine "on" (AnyCraftThrusting)
// and warp pinned to the 10× burn cap with nothing on screen to say
// why. Found live: player reported warp stuck at 10× well outside the
// atmosphere despite reading 0% throttle.
const throttleZeroEpsilon = 1e-9

// SetThrottle clamps the requested throttle to [0, 1] and applies
// it to the active craft. Setting throttle to 0 also stops the
// active craft's in-flight manual burn so the "x = cut" muscle
// memory works in one keypress; a normally-running planted burn keeps
// running, but a STALLED planted burn is aborted — either paused for
// want of fuel (BurnStalled) or paused for want of a resolvable
// target (a target-relative burn activeBurnTargetReady refuses to
// thrust — #294 second-round review finding 3: before this, only fuel
// exhaustion could ever tear a held burn down, so a craft/ghost target
// that never came back — the peer landing, changing systems, or the
// session ending mid-burn — left the player with NO way to abandon the
// transfer short of staging it dry). Either stall is the only way to
// abandon a transfer that can't finish, and without aborting it here
// the dangling burn would block StartManualBurn (v0.12.x
// pause-and-resume) and keep the craft's warp clamp pinned ≤10× for
// good.
func (w *World) SetThrottle(t float64) { w.SetThrottleFor(w.throttleTarget(), t) }

// ThrottleGroup picks which lit-set throttle a command writes (ADR 0058
// decision 3; S4 maps its `c` target onto these).
type ThrottleGroup = spacecraft.ThrottleTarget

const (
	ThrottleAll      = spacecraft.ThrottleAll      // core, and the liquid boosters if they have their own
	ThrottleCore     = spacecraft.ThrottleCore     // Spacecraft.Throttle only
	ThrottleBoosters = spacecraft.ThrottleBoosters // Spacecraft.BoosterThrottle; no-op without a liquid booster
)

// CycleThrottleTarget advances the active craft's throttle target
// all → core → boosters → all. It reports false and changes nothing on a
// vessel without a liquid booster group (one throttle).
func (w *World) CycleThrottleTarget() (spacecraft.ThrottleTarget, bool) {
	c := w.ActiveCraft()
	if c == nil || !c.HasLiquidBooster() {
		return ThrottleAll, false
	}
	c.ThrottleTarget = (c.ThrottleTarget + 1) % 3
	return c.ThrottleTarget, true
}

// throttleTarget is the group the throttle keys write: the active craft's
// target, or All when it has no liquid booster to single out.
func (w *World) throttleTarget() ThrottleGroup {
	if c := w.ActiveCraft(); c != nil {
		return c.EffectiveThrottleTarget()
	}
	return ThrottleAll
}

// writeThrottle sets group g of c to t (already clamped). Solids have no
// throttle to write. Returns whether anything changed.
func writeThrottle(c *spacecraft.Spacecraft, g ThrottleGroup, t float64) bool {
	changed := false
	if g != ThrottleBoosters && c.CoreAuto() {
		c.CoreAutoOff = true // the player's input wins: the hold ends for this flight
		if g == ThrottleAll {
			g = ThrottleCore // the ENGINE row said `core:`, so the key writes the core; the boosters stay put
		}
	}
	switch g {
	case ThrottleBoosters:
		if c.HasLiquidBooster() && t != c.BoosterThrottleEff() {
			c.BoosterThrottle, changed = &t, true
		}
	case ThrottleCore:
		if c.HasLiquidBooster() && c.BoosterThrottle == nil { // stop following the core
			b := c.BoosterThrottleEff()
			c.BoosterThrottle = &b
		}
		if t != c.Throttle {
			c.Throttle, changed = t, true
		}
	default: // ThrottleAll: the boosters follow the core again (decision 3)
		if t != c.Throttle {
			c.Throttle, changed = t, true
		}
		if c.BoosterThrottle != nil {
			c.BoosterThrottle, changed = nil, true
		}
	}
	return changed
}

// endsCutBurn reports that a manual burn has nothing left firing: a
// multi-stage lit set, every liquid group at 0, every solid burned out.
func endsCutBurn(c *spacecraft.Spacecraft) bool {
	return len(spacecraft.LitStages(c.Stages)) > 1 && c.LiquidCut() && !c.SolidLit()
}

// SetThrottleFor is SetThrottle for one throttle group. The manual burn
// ends only when every liquid group is at 0 and no solid is lit (ADR 0058
// decision 4): a lit solid keeps thrusting, so the burn object stays.
func (w *World) SetThrottleFor(g ThrottleGroup, t float64) {
	c := w.ActiveCraft()
	if c == nil {
		return
	}
	if !w.canCommand(c) { // ADR 0027: no new throttle command without a connection
		return
	}
	if t < throttleZeroEpsilon {
		t = 0
	} else if t > 1 {
		t = 1
	}
	if writeThrottle(c, g, t) {
		c.LastThrottleChangeAt = w.Clock.SimTime
	}
	if c.LiquidCut() && !c.SolidLit() {
		w.StopManualBurn()
		if c.BurnStalled() || (c.ActiveBurn != nil && !w.activeBurnTargetReady(c)) {
			if c.ActiveBurn != nil && c.RendezvousPlan != nil && c.RendezvousPlan.BurnActive {
				w.withdrawRendezvousPlan(c) // the planted burn was aborted
			}
			c.ActiveBurn = nil
		}
	}
}

// AdjustThrottle steps the active craft's Throttle by delta, clamped
// to [0, 1].
func (w *World) AdjustThrottle(delta float64) { w.AdjustThrottleFor(w.throttleTarget(), delta) }

// AdjustThrottleFor steps group g by delta from that group's current value.
func (w *World) AdjustThrottleFor(g ThrottleGroup, delta float64) {
	c := w.ActiveCraft()
	if c == nil {
		return
	}
	base := c.EffectiveThrottle() // from what the readout shows, auto hold included
	if g == ThrottleBoosters {
		base = c.BoosterThrottleEff()
	}
	w.SetThrottleFor(g, base+delta)
}

// SetAttitudeMode updates the active craft's held attitude. If a
// manual burn is already in flight on that craft, the engine
// direction takes effect on the next tick. v0.8.1+: per-active-craft.
func (w *World) SetAttitudeMode(mode spacecraft.BurnMode) {
	c := w.ActiveCraft()
	if c == nil {
		return
	}
	if !w.canCommand(c) { // ADR 0027: attitude is a command, gated without a connection
		return
	}
	if w.dockMagnetPulls(c) || w.ghostMagnetPulls(c) { // ADR 0053 decision 5: the magnet owns the nose
		return
	}
	c.Ascent = nil                   // ADR 0081: a hold key takes the vessel back
	if mode != spacecraft.BurnSite { // ADR 0067 decision 5: any hold key takes the nose
		w.DisengageLandingAutopilot(c)
	}
	c.AttitudeMode = mode
	if mode == spacecraft.BurnInertial {
		c.HoldInertial()
	}
}

// NudgeInertialHold rotates the active vessel's Inertial hold (ADR 0063 §1):
// yawRad about the local radial (positive turns left), then pitchRad about
// the horizontal axis perpendicular to the nose and radial (positive tips
// the nose up). The vessel slews there at its slew rate. Reports whether the
// hold is Inertial, so the caller knows the arrow was consumed; gated like
// SetAttitudeMode. A nose along the radial has no pitch axis and ignores pitch.
func (w *World) NudgeInertialHold(yawRad, pitchRad float64) bool {
	c := w.ActiveCraft()
	if c == nil || c.AttitudeMode != spacecraft.BurnInertial {
		return false
	}
	if !w.canCommand(c) || w.dockMagnetPulls(c) || w.ghostMagnetPulls(c) {
		return true
	}
	dir, up := c.InertialHold(), c.State.R.Unit()
	if yawRad != 0 {
		dir = orbital.Rotate(dir, up, yawRad)
	}
	if axis := dir.Cross(up); pitchRad != 0 && axis.Norm() > 1e-9 {
		dir = orbital.Rotate(dir, axis.Unit(), pitchRad)
	}
	c.InertialDir = dir.Unit()
	return true
}

// PlanNode inserts a node into the active craft's Nodes slice,
// keeping the slice sorted by TriggerTime. Past-dated nodes are
// allowed — they fire on the next Tick. v0.8.1+: per-active-craft;
// the planted burn fires on the craft it was planted for, regardless
// of which craft the player is flying when it triggers.
func (w *World) PlanNode(n ManeuverNode) {
	c := w.ActiveCraft()
	if c == nil {
		return
	}
	if !w.canCommand(c) { // ADR 0027: committing a node is a command (covers transfer/plan commits too)
		return
	}
	n.Engine = c.PlannedEngine() // R9: the engine is decided here, not when the node fires
	c.Nodes = append(c.Nodes, n)
	// Stamp a stable ID before the sort reorders the slice (ADR 0016) —
	// stampNodeID is a no-op if the node already carries one.
	w.stampNodeID(&c.Nodes[len(c.Nodes)-1])
	sortNodes(c.Nodes)
}

// sortNodes orders nodes by BurnStart ascending, with unresolved
// event-relative nodes pushed to the end. Used by PlanNode and by
// resolveEventNodes after it freezes a previously-unresolved node.
//
// The key is BurnStart() — not TriggerTime — because that is exactly
// what executeDueNodesFor fires and breaks on (BurnStart = TriggerTime
// - Duration/2 for finite nodes). Sorting by TriggerTime would let a
// later-TriggerTime but longer-duration node have an earlier BurnStart
// yet sit behind an impulsive node in the slice, so the dispatch loop's
// break-on-first-future guard would skip it past its due moment and
// ignite its centered burn late (GH #88). nextFiniteBurnTrigger already
// clamps warp on BurnStart, so this aligns the sort, the dispatch, and
// the clamp on one key.
func sortNodes(nodes []ManeuverNode) {
	sort.Slice(nodes, func(i, j int) bool {
		ri, rj := nodes[i].IsResolved(), nodes[j].IsResolved()
		if ri != rj {
			return ri
		}
		return nodes[i].BurnStart().Before(nodes[j].BurnStart())
	})
}

// resolveEventNodes attempts to resolve every unresolved event-relative
// node against the craft's current orbit, freezing TriggerTime to the
// next-event sim-time when a future crossing exists. Called once per
// Tick before the warp-clamp + dispatch pass.
//
// Resolution failure (no future crossing — escape trajectory, equatorial
// orbit asking for AN/DN, etc.) leaves the node unresolved; the helper
// will retry on subsequent ticks. The retry cost is one
// ElementsFromState call per unresolved node per tick — negligible.
// resolveEventNodes walks every craft in the slate and resolves any
// of its event-relative nodes against that craft's own orbit. Each
// craft's nodes are independent — a periapsis-relative burn planted
// on craft A resolves against craft A's orbit, not the active
// craft's. v0.8.1+.
func (w *World) resolveEventNodes() {
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		w.resolveEventNodesFor(c)
	}
}

// ApsisEventUndefined reports whether ev is a next peri / next apo trigger
// on an orbit whose apsides name no point (a bound orbit with e below
// orbital.ApsisDegenerateEcc). One predicate for every surface: the node
// resolver (the node waits), the planner row and draft preview, and
// ENGINE's node: row, so they cannot disagree about a node that will not
// fire.
func ApsisEventUndefined(c *spacecraft.Spacecraft, ev TriggerEvent) bool {
	if c == nil || (ev != TriggerNextPeri && ev != TriggerNextApo) {
		return false
	}
	mu := c.Primary.GravitationalParameter()
	if mu == 0 {
		return false
	}
	el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, mu)
	return el.E < 1 && !orbital.ApsisDefined(el.E)
}

func (w *World) resolveEventNodesFor(c *spacecraft.Spacecraft) {
	mu := c.Primary.GravitationalParameter()
	if mu == 0 {
		return
	}
	// v0.8.6+: resolve event timings in the primary's reference frame
	// (body-equatorial for non-Sun primaries) so AN/DN mean "crossing
	// of the body's equator" rather than "crossing of the world XY
	// plane". TimeToPeriapsis / TimeToApoapsis are frame-invariant
	// scalars but we pass the rotated state for consistency.
	frame := orbital.ReferenceFrameForPrimary(c.Primary)
	state := orbital.Vec3State{
		R: frame.FromWorld(OrbitState(c).R),
		V: frame.FromWorld(OrbitState(c).V),
	}
	resolvedAny := false
	for i := range c.Nodes {
		n := &c.Nodes[i]
		if n.IsResolved() {
			continue
		}
		var dt float64
		switch n.Event {
		case TriggerNextPeri, TriggerNextApo:
			// Review #614 M1: on a near-circular orbit the apsides name
			// no point, so the node waits (the planner row reads
			// "(undefined)"), exactly as AN/DN do on an equatorial
			// orbit. It resolves if the orbit later becomes eccentric.
			if ApsisEventUndefined(c, n.Event) {
				continue
			}
			dt = timeToApsisIn(state, mu, n.Event)
		case TriggerNextAN:
			dt = orbital.TimeToNodeCrossing(state, mu, true)
		case TriggerNextDN:
			dt = orbital.TimeToNodeCrossing(state, mu, false)
		case TriggerNextClosestApproach:
			// v0.9.3+: bound to the craft captured at plant time
			// via n.TargetCraftID (ADR 0012). Skip if the target is
			// stale (removed craft / different primary — same-primary
			// only for the manual rendezvous slice).
			tc, _, ok := w.craftByID(n.TargetCraftID)
			if !ok {
				continue
			}
			if tc.Primary.ID != c.Primary.ID {
				continue
			}
			active := orbital.Vec3State{R: OrbitState(c).R, V: OrbitState(c).V}
			target := orbital.Vec3State{R: OrbitState(tc).R, V: OrbitState(tc).V}
			// 4 hours horizon — same as the HUD readout. If the
			// encounter is farther than that, the resolver retries
			// next tick (planner returns the in-horizon minimum
			// even if it's not a true encounter, but the player can
			// always extend the horizon by replanning closer to
			// the encounter).
			tCA, _, _, err := planner.NextClosestApproach(active, target, c.Primary, mu, 4*3600)
			if err != nil {
				continue
			}
			dt = tCA
		default:
			continue
		}
		if dt < 0 {
			continue // unreachable from current state — retry next tick
		}
		n.TriggerTime = w.Clock.SimTime.Add(time.Duration(dt * float64(time.Second)))
		if n.PrimaryID == "" {
			n.PrimaryID = c.Primary.ID
		}
		resolvedAny = true
	}
	if resolvedAny {
		sortNodes(c.Nodes)
	}
}

// PlanTransfer constructs a Hohmann auto-plant to the body at the given
// index in the active system and plants the resulting two-burn plan
// onto World.Nodes (departure + arrival). Returns the plan so callers
// can inspect Δv totals; returns nil and an error if the geometry is
// degenerate (target index invalid, target is the system primary, or
// craft state isn't ready).
//
// Phasing is not enforced — the plan assumes ideal alignment, matching
// the v0.3.1 sandbox scope per designdocs/terminal-space-program/plan.md. Porkchop-plot polish for
// real launch windows is v0.3.2.
func (w *World) PlanTransfer(targetIdx int) (*planner.TransferPlan, error) {
	c := w.ActiveCraft()
	if c == nil {
		return w.planTransfer(targetIdx, 0)
	}
	had := map[uint64]bool{}
	for _, n := range c.Nodes {
		had[n.ID] = true
	}
	plan, err := w.planTransfer(targetIdx, 0)
	if err != nil {
		return plan, err
	}
	// #996: the intra-primary lead is sized from an upper-bound Δv on the lit
	// stage alone, so a planted burn that really crosses a staging can start
	// before now. Replan once with the lead that burn needs; the common case
	// (the real burn fits the lit stage) plants first time, at the earliest window.
	// Only the intra-primary branch honours the floor; the heliocentric and
	// moon-escape branches plant at now, so a replan there returns the same plan (#1013).
	if sys := w.System(); sys.Bodies[targetIdx].ParentID != c.Primary.ID {
		return plan, nil
	}
	now := w.Clock.SimTime
	need := 0.0
	for _, n := range c.Nodes {
		if !had[n.ID] && n.BurnStart().Before(now) {
			need = math.Max(need, n.Duration.Seconds()/2)
		}
	}
	if need == 0 {
		return plan, nil
	}
	kept := c.Nodes[:0]
	for _, n := range c.Nodes {
		if had[n.ID] {
			kept = append(kept, n)
		}
	}
	c.Nodes = kept
	return w.planTransfer(targetIdx, need)
}

// planTransfer is PlanTransfer with a floor (seconds) on the intra-primary lead.
func (w *World) planTransfer(targetIdx int, leadFloor float64) (*planner.TransferPlan, error) {
	sys := w.System()
	if targetIdx <= 0 || targetIdx >= len(sys.Bodies) {
		return nil, errInvalidTransferTarget
	}
	if w.ActiveCraft() == nil {
		return nil, errNoCraftForTransfer
	}
	target := sys.Bodies[targetIdx]
	if target.SemimajorAxis == 0 {
		return nil, errInvalidTransferTarget
	}
	// Clear the dual-strategy record; only the intra-primary branch
	// (below) repopulates it, so non-intra-primary plants don't show a
	// stale combined/split comparison.
	w.LastTransfer = TransferComparison{}

	rPark := OrbitState(w.ActiveCraft()).R.Norm()
	rCapture := target.RadiusMeters() + 200e3
	muDestination := target.GravitationalParameter()

	// v0.5.7: if target shares the craft's primary (e.g. craft in LEO
	// targeting Luna, both around Earth), use intra-primary Hohmann.
	// The patched-conic inter-primary path is wrong for in-SOI targets
	// (it adds an Earth-escape burn that isn't physically required —
	// craft and target both stay inside the shared primary's SOI).
	//
	// v0.5.9: pass current craft + target angles so the planner can
	// phase-correct the launch window. Without phasing, craft arrives
	// at apoapsis but target is somewhere else along its orbit and
	// the rendezvous misses.
	if target.ParentID == w.ActiveCraft().Primary.ID {
		c := w.ActiveCraft()
		muShared := c.Primary.GravitationalParameter()
		rArrival := target.SemimajorAxisMeters()
		craftAngle := math.Atan2(OrbitState(c).R.Y, OrbitState(c).R.X)
		// Target's position in its parent's frame == craft's primary
		// here, since target.ParentID == craft.Primary.ID.
		targetAngle := primaryFrameAngle(w, target)
		mass := c.TotalMass()
		thrust := c.Thrust
		// minLead = half the centred finite-burn duration so the planner's
		// OffsetTime sits ≥ Duration/2 ahead of now (BurnStart can't be
		// retroactive). v0.12.x: the fused departure folds a plane change
		// into the burn, so it can be much longer than the coplanar TLI —
		// size minLead off (coplanar raise + plane-change allowance), an
		// upper bound on the fused Δv (triangle inequality), so BurnStart
		// stays ≥ now for the inclined LEO→Luna case.
		dvDepEstimate := estimateIntraPrimaryDepDv(muShared, rPark, rArrival) +
			intraPlaneChangeAllowance(w, c, target, muShared, rPark)
		minLead := math.Max(leadFloor, c.BurnTimeLitStage(dvDepEstimate).Seconds()/2)
		// Analytic Hohmann seed — its phasing (Departure.OffsetTime,
		// TransferDt) seeds the fused Lambert, and it is the graceful
		// fallback if the fused solve is degenerate.
		seed, err := planner.PlanIntraPrimaryHohmann(
			muShared, rPark, rArrival,
			craftAngle, targetAngle, minLead,
			c.Primary.ID,
			muDestination, rCapture, target.ID,
		)
		if err != nil {
			return nil, err
		}
		now := w.Clock.SimTime
		// v0.12.x (ADR 0005): dual-strategy. Compute BOTH transfers and
		// plant the cheaper, surfacing both totals for the HUD.
		//
		//  - Combined: a fused single-rev Lambert from the craft's actual
		//    departure state to the target's actual arrival position — the
		//    departure Δv carries eccentricity + raise + plane change
		//    together (a BurnVector). Wins when near-coplanar.
		//  - Split: the coplanar Hohmann raise (prograde) + a plane change
		//    at the transfer apoapsis (slowest point → cheapest plane
		//    change) + the capture braking burn. Wins for large departure
		//    inclinations (an equatorial LEO sits ~25° off Luna's plane).
		combinedDv := math.Inf(1)
		// Compare on the centre-aimed cost (ADR 0006 B); the capture-safe
		// offset (ADR 0018) is applied only to the planted plan below.
		combined, combinedErr := w.fusedIntraPrimaryDeparture(seed, muShared, target, muDestination, rCapture, false)
		if combinedErr == nil {
			combinedDv = combined.Departure.DV + combined.Arrival.DV
		}

		// v0.12.x (ADR 0006 A): for an inclined target the split must
		// place its apoapsis on the line of nodes (craft-plane ∩ target-
		// plane) where the target will be, so the transfer rendezvous and
		// the plane change there arrives coplanar. Node-aligned timing
		// drives the departure point; near-coplanar targets (nodeOK=false)
		// keep the opposition phasing from the analytic seed.
		nodeTau, nodeTransfer, nodeOK := w.splitNodePhasing(c, target, muShared, rPark, rArrival, minLead)
		splitWait := seed.Departure.OffsetTime.Seconds()
		if nodeOK {
			splitWait = nodeTau
		}

		// Split sizing: coplanar raise + capture come from the analytic
		// seed; the plane change is added at the apoapsis (now on the node
		// line, so its rotation maps the craft's plane onto the target's).
		var planeChangeDv, planeChangeTheta float64
		depState, depOK := physics.KeplerStep(OrbitState(c), muShared, splitWait)
		if nCraftHat, nTargetHat, ok := w.craftTargetPlaneNormals(c, target); ok && depOK {
			planeChangeDv, planeChangeTheta = splitPlaneChangeAtApoapsis(
				depState, nCraftHat, nTargetHat, muShared, rPark, rArrival)
		}
		splitDv := seed.Departure.DV + planeChangeDv + seed.Arrival.DV

		w.LastTransfer = TransferComparison{CombinedDv: combinedDv, SplitDv: splitDv}

		if combinedDv <= splitDv {
			w.LastTransfer.Strategy = "combined"
			// Re-solve with the capture-safe offset aim (ADR 0018) so the
			// planted transfer arrives at the Capture Orbit radius, prograde,
			// instead of the target's centre. Fall back to the centre-aimed
			// plan if the offset solve is degenerate.
			plan := combined
			if aimed, err := w.fusedIntraPrimaryDeparture(seed, muShared, target, muDestination, rCapture, true); err == nil {
				plan = aimed
			}
			// The fused arrival node defaults to the nominal Lambert epoch
			// (depOffset+tof), which is the moon-frame closest approach in the
			// primary's frame. The craft accelerates as it falls into the
			// moon's SOI and reaches perilune earlier, so the retrograde
			// capture must fire there — refine the arrival to the perilune.
			w.refineCombinedCapture(&plan, c, muShared, target)
			// Size the fixed-direction burn for the finite burn it is flown as
			// (#666). After the capture refinement, which reads the plan's
			// impulsive post-burn orbit.
			if depState, ok := physics.KeplerStep(OrbitState(c), muShared, plan.Departure.OffsetTime.Seconds()); ok {
				if err := refineFusedDeparture(&plan, depState, muShared, mass, thrust, c.Isp); err != nil {
					return nil, err
				}
			}
			w.PlanNode(transferNodeToManeuver(plan.Departure, now, c))
			w.PlanNode(transferNodeToManeuver(plan.Arrival, now, c))
			return &plan, nil
		}

		// Split: plant raise → plane change → capture, with the arrival
		// aimed at the Capture Orbit radius (GH #159, ADR 0018 extended to
		// the split). The node-aligned phasing rendezvous with the target's
		// CENTRE — exact when coplanar (a zero-angular-momentum radial
		// plunge, the −200/−200 degenerate capture), loose when inclined —
		// so the planted transfer trims the raise's far apsis off the
		// target's ring by the impact parameter, putting the moon-frame
		// perilune at rCapture on the prograde side.
		w.LastTransfer.Strategy = "split"
		plan := seed
		// Override the seed's opposition phasing with the node-aligned
		// departure/arrival so apoapsis lands on the node where the target
		// is (the Δv magnitudes above are phasing-independent).
		if nodeOK {
			plan.Departure.OffsetTime = time.Duration(nodeTau * float64(time.Second))
			plan.TransferDt = time.Duration(nodeTransfer * float64(time.Second))
			plan.Arrival.OffsetTime = plan.Departure.OffsetTime + plan.TransferDt
		}

		// v0.12.x (GH #67 follow-up): the plane change can only align the
		// planes at a node, and the only cheap node (apoapsis) sits inside
		// the target's SOI — firing it there would run in the target's
		// frame and collide with the capture (both at apoapsis). Instead
		// fire the plane change just before SOI entry (still in the
		// primary's frame, near-apoapsis so still cheap, off-node so it
		// only *reduces* the relative inclination) and the capture at
		// perilune. Distinct times; partial — not perfect — coplanarity
		// (see ADR 0006 A: a truly coplanar capture needs frame alignment
		// at capture, deferred).
		planeChangeOffset := plan.Arrival.OffsetTime
		captureOffset := plan.Arrival.OffsetTime
		pcDv, pcTheta := planeChangeDv, planeChangeTheta
		pcDur := c.BurnTimeForDV(pcDv)
		rFarAim := rArrival
		aimed := false
		if depOK {
			if arr, ok := w.splitCaptureAim(c, target, muShared, muDestination,
				rPark, rArrival, rCapture, splitWait, minLead, plan.TransferDt.Seconds(), depState); ok {
				aimed = true
				rFarAim = arr.RFar
				pcDv, pcTheta = arr.PcDv, arr.PcTheta
				// Whole-orbit departure slip chosen by the aim (#566).
				splitWait += arr.DepDelay
				plan.Departure.OffsetTime = time.Duration(splitWait * float64(time.Second))
				planeChangeOffset = time.Duration((splitWait + arr.TPcCentre) * float64(time.Second))
				pcDur = arr.PcDur
				captureOffset = time.Duration((splitWait + arr.TCapture) * float64(time.Second))
				plan.Departure.DV = math.Abs(splitRaiseDv(muShared, rPark, rFarAim))
				// Capture Δv re-sized for the actual hyperbolic perilune
				// speed — the seed's analytic value assumed the ideal
				// centre-aimed geometry it never flies.
				plan.Arrival.DV = arr.CaptureDV
			}
		}
		if !aimed && nodeOK && depOK {
			// Capture-safe trim couldn't resolve the arrival — keep the
			// pre-#159 centre-aimed timing refinement as the fallback (no
			// worse than the prior behaviour).
			raiseDir := spacecraft.DirectionUnit(spacecraft.BurnPrograde, depState.R, depState.V)
			post := depState
			post.V = depState.V.Add(raiseDir.Scale(seed.Departure.DV))
			depClock := now.Add(time.Duration(nodeTau * float64(time.Second)))
			if tEntry, tCA, found := w.transferEncounterTimes(post, c.Primary, target, depClock, nodeTransfer*1.2); found {
				if entry, ok := physics.KeplerStep(post, muShared, tEntry); ok {
					if _, nTgt, ok2 := w.craftTargetPlaneNormals(c, target); ok2 {
						pcDv, pcTheta = planeChangeAtState(entry, nTgt)
					}
				}
				// Finish before the SOI entry (#701), as the aimed path does.
				pcLead := PlaneChangeMargin + c.BurnTimeForDV(pcDv)/2
				planeChangeOffset = time.Duration((nodeTau+tEntry)*float64(time.Second)) - pcLead
				captureOffset = time.Duration((nodeTau + tCA) * float64(time.Second))
			}
		}
		// Refine the finite coplanar departure (v0.6.2 iterator) so the
		// burn delivers the (trimmed) far apsis under integration.
		if err := refineFiniteDeparture(&plan, muShared, rPark, mass, thrust, c.Isp, rFarAim); err != nil {
			return nil, err
		}

		w.PlanNode(transferNodeToManeuver(plan.Departure, now, c))
		if pcDv >= minSplitPlaneChangeDv {
			if !aimed {
				pcDur = c.BurnTimeForDV(pcDv)
			}
			// Degenerate fallback (transferEncounterTimes found no encounter,
			// or no node/departure state): planeChangeOffset still equals
			// captureOffset, so separate them — equal BurnStarts leave the
			// fire order unspecified and the capture could ignite before the
			// plane change (GH #88 finding #3). A no-op on the resolved path
			// where the two offsets already differ.
			depBurnEnd := plan.Departure.OffsetTime + c.BurnTimeForDV(plan.Departure.DV)/2
			planeChangeOffset = splitFallbackPlaneChangeOffset(
				planeChangeOffset, captureOffset,
				c.BurnTimeForDV(pcDv), c.BurnTimeForDV(plan.Arrival.DV), depBurnEnd)
			w.PlanNode(ManeuverNode{
				TriggerTime:    now.Add(planeChangeOffset),
				Mode:           spacecraft.BurnPlaneChange,
				DV:             pcDv,
				Duration:       pcDur,
				PrimaryID:      c.Primary.ID,
				PlaneChangeRad: pcTheta,
			})
		}
		plan.Arrival.OffsetTime = captureOffset
		w.PlanNode(transferNodeToManeuver(plan.Arrival, now, c))
		return &plan, nil
	}

	// v0.6.3 / ADR 0013: target is the craft's primary's parent (e.g.,
	// craft in Luna's SOI, target Earth). The pre-v0.6.3 fallthrough sent
	// these to the heliocentric Hohmann path, which produced nonsensical
	// Δv. PlanMoonEscape (the Moon Return planner) instead plants a single
	// targeted BurnVector that injects the craft onto a parent-frame
	// transfer whose perigee reaches the target (parent radius + 200 km),
	// leaving the SOI retrograde to the moon's motion in the moon's
	// orbital plane; the SOI-aware integrator drops the craft into the
	// parent's frame automatically. The arrival node is a zero-Δv frame
	// marker — the player plants their own capture/aerobrake after seeing
	// the post-escape parent-frame trajectory (Decision A, manual finish).
	if w.ActiveCraft().Primary.ParentID != "" && target.ID == w.ActiveCraft().Primary.ParentID {
		c := w.ActiveCraft()
		moon := c.Primary
		moonParent := sys.ParentOf(moon)
		if moonParent == nil {
			return nil, errInvalidTransferTarget
		}
		muMoon := moon.GravitationalParameter()
		muParent := moonParent.GravitationalParameter()
		rSOI := physics.SOIRadius(moon, *moonParent)
		if rSOI == 0 || rSOI <= rPark {
			return nil, errInvalidTransferTarget
		}
		now := w.Clock.SimTime
		// The moon's state relative to its parent fixes the target plane
		// (the moon's own orbital plane) and the retrograde v∞ direction.
		moonR, moonV := w.bodyParentRelativeState(moon, now)
		// target IS the moon's parent here, so rCapture (parent radius +
		// 200 km) is exactly the Moon Return's target perigee.
		rTargetPeri := rCapture
		// Pre-size the centered finite-burn lead pad from the analytic
		// coplanar return estimate (ADR 0013 Decision D's |v∞| ideal).
		rMoonDist, vMoonSpeed := moonR.Norm(), moonV.Norm()
		atReturn := (rMoonDist + rTargetPeri) / 2
		vApoTarget := math.Sqrt(muParent * (2/rMoonDist - 1/atReturn))
		vInfEst := math.Max(0, vMoonSpeed-vApoTarget)
		dvEstimate := math.Sqrt(vInfEst*vInfEst+2*muMoon/rPark) - math.Sqrt(muMoon/rPark)
		minLead := c.BurnTimeForDV(dvEstimate).Seconds() / 2
		plan, err := planner.PlanMoonEscape(
			muMoon, muParent,
			OrbitState(c).R, OrbitState(c).V,
			moonR, moonV,
			rSOI, rTargetPeri,
			minLead, moon.ID, target.ID,
		)
		if err != nil {
			return nil, err
		}
		w.PlanNode(transferNodeToManeuver(plan.Departure, now, c))
		w.PlanNode(transferNodeToManeuver(plan.Arrival, now, c))
		return &plan, nil
	}

	// #610: a moon of ANOTHER planet is beyond the planning assists. The
	// heliocentric Hohmann below would read the moon's planet-relative
	// semimajor axis as a distance from the Sun (Phobos from LEO: a 24 km/s
	// departure at T+0 and a 1.5 million m/s arrival). Refuse instead.
	if planet := sys.ParentOf(target); planet != nil && planet.ID != sys.Bodies[0].ID {
		return nil, &OtherPlanetsMoonError{Moon: target.EnglishName, Planet: planet.EnglishName}
	}

	primary := sys.Bodies[0]
	muSun := primary.GravitationalParameter()
	rDeparture := w.CraftInertial().Norm()
	rArrival := target.SemimajorAxisMeters()

	muDeparture := w.ActiveCraft().Primary.GravitationalParameter()

	plan, err := planner.PlanHohmannTransfer(
		muSun, rDeparture, rArrival,
		muDeparture, rPark, w.ActiveCraft().Primary.ID,
		muDestination, rCapture, target.ID,
	)
	if err != nil {
		return nil, err
	}

	now := w.Clock.SimTime
	w.PlanNode(transferNodeToManeuver(plan.Departure, now, w.ActiveCraft()))
	w.PlanNode(transferNodeToManeuver(plan.Arrival, now, w.ActiveCraft()))
	return &plan, nil
}

// HasRefinablePlan reports whether RefinePlan has a pending arrival
// node to work with — the same "latest arrival node with time left on
// the clock" search RefinePlan itself does, but read-only. Used by the
// maneuver planner's QUICK PLANS block (#428 / ADR 0047) to dim `[R]`
// with a reason up front instead of letting the player discover the
// identical "no planted transfer" refusal only after pressing it.
func (w *World) HasRefinablePlan() bool {
	if w.ActiveCraft() == nil {
		return false
	}
	now := w.Clock.SimTime
	for i := len(w.ActiveCraft().Nodes) - 1; i >= 0; i-- {
		n := w.ActiveCraft().Nodes[i]
		if n.PrimaryID != "" && n.PrimaryID != w.ActiveCraft().Primary.ID {
			return n.TriggerTime.Sub(now).Seconds() > 0
		}
	}
	return false
}

// RefinePlan re-runs a heliocentric Lambert from the craft's current
// state to the destination body at the pending arrival node's
// TriggerTime, plants a mid-course correction burn at the current
// sim-time for Δv = |v1_lambert − v_craft_heliocentric|, and replaces
// the arrival node's Δv with |v2_lambert − v_target_heliocentric| via
// CaptureBurnDeltaV. Closes the porkchop / PlanTransfer loop by giving
// the player a way to correct drift during a coast.
//
// Returns (correctionDv, refinedArrivalDv, error). err != nil if no
// pending arrival node exists (PlanTransfer / PlanTransferAt hasn't
// been called, or arrival already fired) or Lambert fails to converge.
//
// The correction burn's mode (prograde vs retrograde) is picked by the
// sign of (v1_lambert − v_craft) · v_craft: aligned → prograde, else
// retrograde. This is a scalar approximation — full vector mid-course
// correction would need a new burn mode; for v0.4.1 scalar-along-
// velocity corrections are sufficient to close small drifts.
func (w *World) RefinePlan() (correctionDv, arrivalDv float64, err error) {
	if w.ActiveCraft() == nil {
		return 0, 0, errNoCraftForTransfer
	}
	// Find the latest pending "arrival" node — one whose PrimaryID
	// identifies a non-home body. PlanTransfer / PlanTransferAt plants
	// arrival with PrimaryID = target.ID.
	arrIdx := -1
	for i := len(w.ActiveCraft().Nodes) - 1; i >= 0; i-- {
		n := w.ActiveCraft().Nodes[i]
		if n.PrimaryID != "" && n.PrimaryID != w.ActiveCraft().Primary.ID {
			arrIdx = i
			break
		}
	}
	if arrIdx < 0 {
		return 0, 0, errNoRefineTarget
	}
	arrNode := w.ActiveCraft().Nodes[arrIdx]
	sys := w.System()
	var target bodies.CelestialBody
	targetFound := false
	for _, b := range sys.Bodies {
		if b.ID == arrNode.PrimaryID {
			target = b
			targetFound = true
			break
		}
	}
	if !targetFound {
		return 0, 0, errNoRefineTarget
	}

	now := w.Clock.SimTime
	tof := arrNode.TriggerTime.Sub(now).Seconds()
	if tof <= 0 {
		return 0, 0, errNoRefineTarget
	}

	primary := sys.Bodies[0]
	muSun := primary.GravitationalParameter()

	// Craft's heliocentric state now.
	vCraftHelio := w.bodyInertialVelocity(w.ActiveCraft().Primary).Add(OrbitState(w.ActiveCraft()).V)
	rCraftHelio := w.BodyPosition(w.ActiveCraft().Primary).Add(OrbitState(w.ActiveCraft()).R)

	// Target's heliocentric state at arrival time.
	arrEph := w.bodyEphemeris(target)
	rArr, vArrBody := arrEph(float64(arrNode.TriggerTime.Unix()))

	// Prograde branch — matches PlanLambertTransfer's default
	// (callers haven't requested a retrograde refinement yet).
	v1, v2, err := planner.LambertSolve(rCraftHelio, rArr, tof, muSun, false)
	if err != nil {
		return 0, 0, err
	}

	// Correction burn: Δv to transition craft from v_current to v1.
	dvVec := v1.Sub(vCraftHelio)
	correctionDv = dvVec.Norm()
	alignment := dvVec.X*vCraftHelio.X + dvVec.Y*vCraftHelio.Y + dvVec.Z*vCraftHelio.Z
	correctionMode := spacecraft.BurnPrograde
	if alignment < 0 {
		correctionMode = spacecraft.BurnRetrograde
	}

	// Arrival burn: updated Δv based on refined Lambert v2.
	vInfArr := v2.Sub(vArrBody).Norm()
	muDest := target.GravitationalParameter()
	rCapture := target.RadiusMeters() + 200e3
	arrivalDv, err = planner.CaptureBurnDeltaV(vInfArr, muDest, rCapture)
	if err != nil {
		return 0, 0, err
	}

	// Rebuild the arrival node in place with refined Δv. Update it by the
	// index the reverse scan selected, *before* planting the correction —
	// PlanNode re-sorts the slice, and re-finding the node by
	// (TriggerTime, PrimaryID) afterward could rewrite the wrong one when
	// two arrival nodes share that key (a double-plant to the same body
	// at a coinciding arrival time; GH #88 finding #5). arrIdx is still
	// valid here: nothing has mutated Nodes since the scan.
	w.ActiveCraft().Nodes[arrIdx] = ManeuverNode{
		// Carry the existing node's stable ID across the in-place rebuild
		// (ADR 0016) — this refines the same logical arrival burn, so its
		// identity must survive or a frozen Auto-Warp target would go stale.
		ID:          w.ActiveCraft().Nodes[arrIdx].ID,
		TriggerTime: arrNode.TriggerTime,
		Mode:        arrNode.Mode,
		DV:          arrivalDv,
		Duration:    w.ActiveCraft().BurnTimeForDV(arrivalDv),
		PrimaryID:   arrNode.PrimaryID,
	}

	// Plant the correction burn at now (tiny offset to avoid firing the
	// same tick it lands if executeDueNodes has already run). v0.6.5:
	// duration via the rocket-equation form so it matches the
	// transferNodeToManeuver path. PlanNode re-sorts the slice, which
	// also re-orders the refined arrival if its new duration shifted its
	// BurnStart; when there's no correction burn, sort explicitly to
	// preserve that invariant.
	if correctionDv > 0 {
		w.PlanNode(ManeuverNode{
			TriggerTime: now.Add(time.Second),
			Mode:        correctionMode,
			DV:          correctionDv,
			Duration:    w.ActiveCraft().BurnTimeForDV(correctionDv),
			PrimaryID:   w.ActiveCraft().Primary.ID,
		})
	} else {
		sortNodes(w.ActiveCraft().Nodes)
	}
	return correctionDv, arrivalDv, nil
}

// PlanTransferAt constructs a Lambert-based transfer for a specific
// (departure-day, time-of-flight) pair — the cell selected on the
// porkchop plot — and plants the resulting two-burn plan onto
// World.Nodes. Parking and capture orbit parameters match PlanTransfer
// / PorkchopGrid so a cell's planted Δv equals the cell's scored Δv
// to within Lambert iteration tolerance.
//
// depDay / tofDay are in days; depDay is an offset from w.Clock.SimTime.
// Used by the porkchop screen's Enter-to-plant path (v0.4.1).
func (w *World) PlanTransferAt(targetIdx int, depDay, tofDay float64, opts TransferOptions) (*planner.TransferPlan, error) {
	sys := w.System()
	if targetIdx <= 0 || targetIdx >= len(sys.Bodies) {
		return nil, errInvalidTransferTarget
	}
	if w.ActiveCraft() == nil {
		return nil, errNoCraftForTransfer
	}
	if tofDay <= 0 {
		return nil, errInvalidTransferTarget
	}
	target := sys.Bodies[targetIdx]
	if target.SemimajorAxis == 0 {
		return nil, errInvalidTransferTarget
	}
	// v0.5.7: porkchop / Lambert is heliocentric — invalid for in-SOI
	// targets (moon of craft's primary). Caller (porkchop screen) shows
	// a banner directing the user to `P` (PlanTransfer auto-plants the
	// intra-primary Hohmann correctly).
	if target.ParentID == w.ActiveCraft().Primary.ID {
		return nil, errSamePrimaryUseHohmann
	}

	primary := sys.Bodies[0]
	muSun := primary.GravitationalParameter()
	rPark := OrbitState(w.ActiveCraft()).R.Norm()
	muDep := w.ActiveCraft().Primary.GravitationalParameter()
	rCapture := target.RadiusMeters() + 200e3
	muArr := target.GravitationalParameter()

	depEph := w.bodyEphemeris(w.ActiveCraft().Primary)
	arrEph := w.bodyEphemeris(target)
	const secondsPerDay = 86400.0
	epoch0 := float64(w.Clock.SimTime.Unix())
	tDep := epoch0 + depDay*secondsPerDay
	tArr := tDep + tofDay*secondsPerDay
	rDep, vDep := depEph(tDep)
	rArr, vArr := arrEph(tArr)

	depOffset := time.Duration(depDay * secondsPerDay * float64(time.Second))
	plan, err := planner.PlanLambertTransfer(
		muSun,
		rDep, vDep,
		rArr, vArr,
		tofDay*secondsPerDay,
		muDep, rPark, w.ActiveCraft().Primary.ID,
		muArr, rCapture, target.ID,
		depOffset,
		opts.Retrograde,
		opts.NRev,
		opts.LongBranch,
	)
	if err != nil {
		return nil, err
	}

	now := w.Clock.SimTime
	w.PlanNode(transferNodeToManeuver(plan.Departure, now, w.ActiveCraft()))
	w.PlanNode(transferNodeToManeuver(plan.Arrival, now, w.ActiveCraft()))
	return &plan, nil
}

// FrameTransition describes an upcoming change of orbital frame —
// the craft (or a planted post-burn trajectory) crossing an SOI
// boundary into a new primary's frame. Surfaced by the HUD via
// World.NextFrameTransition so the player can anticipate where their
// integrator will hand off control.
//
// Today's heuristic is "the first planted node whose PrimaryID differs
// from the craft's current primary." That catches the v0.6.3 moon →
// parent escape's zero-Δv arrival marker (planted in parent frame
// for exactly this reason) and Hohmann arrival burns (planted in the
// destination's frame). True trajectory-walked SOI crossings (e.g.
// a planned Mars flyby with no arrival burn) stay out of scope until
// the predictor learns to surface SOI events. v0.7.6+.
type FrameTransition struct {
	NodeIndex int    // index into World.Nodes
	From, To  string // body IDs
	When      time.Time
}

// NextFrameTransition returns the next upcoming frame transition
// implied by the planted maneuver-node chain, walking nodes in
// trigger-time order. Each node carries the primary's ID it was
// planted in; the first node whose PrimaryID differs from the
// running frame ID is the transition. Returns ok=false when no
// planted node changes frame, or when the craft is missing /
// the chain is empty / no resolved nodes exist.
//
// The walk is intentionally cheap — no integration, no SOI math,
// just trusting the planner's PrimaryID labels. PlanMoonEscape and
// PlanHohmannTransfer both label arrival nodes in their target's
// frame, which is exactly what this surfaces. v0.7.6+.
func (w *World) NextFrameTransition() (FrameTransition, bool) {
	if w.ActiveCraft() == nil || len(w.ActiveCraft().Nodes) == 0 {
		return FrameTransition{}, false
	}
	current := w.ActiveCraft().Primary.ID
	var (
		out   FrameTransition
		found bool
	)
	// #667: the walk gates on frameReached, so a capture node whose
	// frame the predicted path never enters is not a transition.
	w.walkPlantedChain(func(st planChainStep) bool {
		if st.Missed {
			return false
		}
		n := st.Node
		if n.PrimaryID == "" {
			return true
		}
		if n.PrimaryID != current {
			out = FrameTransition{NodeIndex: st.Index, From: current, To: n.PrimaryID, When: n.TriggerTime}
			found = true
			return false
		}
		return true
	})
	return out, found
}

// IterateBurnDV refines the commanded Δv for a finite burn so the
// post-burn orbit's apsides match what an impulsive burn at the same
// commanded Δv would have produced. Newton-iterates against an RK4
// finite-burn simulation (planner.IterateForTarget). Returns the
// refined Δv on success; falls back to dvGuess on iteration failure
// or for burn modes that don't have a meaningful apse target
// (BurnNormal±).
//
// Target picked from mode:
//   - Prograde / Retrograde → match the impulsive apoapsis.
//   - RadialOut / RadialIn → match the impulsive periapsis.
//   - Normal± → no iteration (skip; PlanInclinationChange handles
//     plane-rotation Δv compensation differently).
//
// Limitation: iterates from the craft's *current* state, not the
// state at TriggerTime. For burns scheduled minutes-or-less ahead the
// state drift is negligible; for hours-ahead schedules the iteration
// is approximate. v0.8.6 (b).
func (w *World) IterateBurnDV(mode spacecraft.BurnMode, dvGuess float64) (float64, error) {
	c := w.ActiveCraft()
	if c == nil {
		return dvGuess, errNoCraftForTransfer
	}
	if dvGuess <= 0 || c.Thrust <= 0 || c.Isp <= 0 {
		return dvGuess, nil
	}
	mu := c.Primary.GravitationalParameter()
	if mu <= 0 {
		return dvGuess, nil
	}

	// Compute the impulsive post-burn elements to extract the implicit
	// target — what the projected-orbit preview already shows.
	dirUnit := spacecraft.DirectionUnit(mode, OrbitState(c).R, OrbitState(c).V)
	if dirUnit.Norm() == 0 {
		return dvGuess, nil
	}
	postV := OrbitState(c).V.Add(dirUnit.Scale(dvGuess))
	impulsiveEl := orbital.ElementsFromState(OrbitState(c).R, postV, mu)

	var residual planner.ResidualFn
	switch mode {
	case spacecraft.BurnPrograde, spacecraft.BurnRetrograde:
		residual = planner.TargetApoapsis(impulsiveEl.Apoapsis())
	case spacecraft.BurnRadialOut, spacecraft.BurnRadialIn:
		residual = planner.TargetPeriapsis(impulsiveEl.Periapsis())
	default:
		// BurnNormal± — inclination targets need a different residual;
		// PlanInclinationChange already handles plane-rotation Δv.
		return dvGuess, nil
	}

	direction := func(r, v orbital.Vec3) orbital.Vec3 {
		if spacecraft.HoldsInertialDirection(mode) {
			return dirUnit // #702: held from ignition, as flown
		}
		return spacecraft.DirectionUnit(mode, r, v)
	}
	const tolMeters = 1000.0
	const maxIter = 8
	refined, _, err := planner.IterateForTarget(
		OrbitState(c), mu, c.Thrust, c.Isp, dvGuess,
		direction, residual, tolMeters, maxIter,
	)
	if err != nil {
		return dvGuess, err
	}
	return refined, nil
}

// PlanInclinationChange plants a single BurnPlaneChange maneuver node
// that rotates the craft's orbital plane to targetIncl (radians, in
// [0, π]). The burn fires at the next ascending or descending node,
// whichever comes sooner. The node carries the planner's signed
// rotation angle (PlaneChangeRad); the burn rotates the horizontal
// velocity through it about the radial axis, preserving |v| — see
// spacecraft.planeChangeDirection.
//
// Returns the planner's InclinationPlan (Δv + chosen node) for HUD
// flashing; surfaces the planner's error untouched if the source
// orbit is equatorial / hyperbolic / already-at-target.
//
// v0.7.4+. v0.10.4: a true plane change (was a pure orbit-normal burn,
// which over-sped the craft and left the orbit eccentric). Composes
// with v0.6.0's burn-at-next scheduler — the planted node uses an
// absolute TriggerTime (event resolver isn't needed since the planner
// already computed the future event time).
func (w *World) PlanInclinationChange(targetIncl float64) (*planner.InclinationPlan, error) {
	if w.ActiveCraft() == nil {
		return nil, errNoCraftForTransfer
	}
	mu := w.ActiveCraft().Primary.GravitationalParameter()
	// v0.8.6+: targetIncl is interpreted in the primary's reference
	// frame (body-equatorial for non-Sun primaries; ecliptic for the
	// Sun). Rotate the state into that frame before calling the inner
	// planner — Δv, time-of-flight and the signed rotation angle
	// (resolved against the live state at burn time) are all
	// frame-invariant, so the resulting InclinationPlan flies through
	// unchanged.
	primary := w.ActiveCraft().Primary
	frame := orbital.ReferenceFrameForPrimary(primary)
	state := orbital.Vec3State{
		R: frame.FromWorld(OrbitState(w.ActiveCraft()).R),
		V: frame.FromWorld(OrbitState(w.ActiveCraft()).V),
	}
	plan, err := planner.PlanInclinationChange(state, mu, targetIncl, primary.ID)
	if err != nil {
		return nil, err
	}
	now := w.Clock.SimTime
	w.PlanNode(ManeuverNode{
		TriggerTime:    now.Add(plan.OffsetTime),
		Mode:           spacecraft.BurnPlaneChange,
		DV:             plan.DV,
		Duration:       w.ActiveCraft().BurnTimeForDV(plan.DV),
		PrimaryID:      plan.PrimaryID,
		PlaneChangeRad: plan.PlaneChangeRad,
	})
	return &plan, nil
}

// PlanPlaneMatch plants a single BurnPlaneChange node that rotates the
// active craft's orbital plane to *coincide* with the orbital plane of
// the body at targetIdx — matching both inclination magnitude AND the
// line of nodes (Ω), so a subsequent Hohmann transfer to that body
// departs in the right plane.
//
// PlanInclinationChange matches only the inclination *magnitude*: two
// orbits at equal inclination but different Ω are still tilted relative
// to each other (an equatorial LEO and the Moon's orbit, both read as
// ~19° in Earth's frame, sit ~25–39° apart). A Hohmann planned in the
// craft's plane then reaches the target's orbital radius far out of the
// target's plane and misses.
//
// "Coplanar with the target" is exactly "zero inclination measured in a
// frame whose Z axis is the target's orbit normal" — so PlanPlaneMatch
// re-expresses the craft state in that frame and asks the existing
// inclination solver for inclination 0. The burn fires where the craft
// crosses the target plane and rotates by the full dihedral angle; the
// signed rotation is frame-invariant, so the resulting BurnPlaneChange
// node flies through unchanged.
//
// Errors: ErrNoCraftForTransfer, errInvalidTransferTarget (bad index or
// a target with no orbit), and the planner's own errors surfaced
// untouched (already-coplanar / hyperbolic source). v0.10.4+.
func (w *World) PlanPlaneMatch(targetIdx int) (*planner.InclinationPlan, error) {
	if w.ActiveCraft() == nil {
		return nil, errNoCraftForTransfer
	}
	sys := w.System()
	if targetIdx <= 0 || targetIdx >= len(sys.Bodies) {
		return nil, errInvalidTransferTarget
	}
	target := sys.Bodies[targetIdx]
	nTarget := orbital.OrbitNormalWorld(target)
	if nTarget.Norm() == 0 {
		return nil, errInvalidTransferTarget // target has no orbital plane
	}
	nTargetHat := nTarget.Unit()
	c := w.ActiveCraft()
	primary := c.Primary
	mu := primary.GravitationalParameter()

	// Time to the next crossing of the target plane — an AN/DN crossing
	// in a frame whose Z axis is the target's orbit normal.
	planeFrame := orbital.FrameFromNormal(nTarget)
	stateTF := orbital.Vec3State{
		R: planeFrame.FromWorld(OrbitState(c).R),
		V: planeFrame.FromWorld(OrbitState(c).V),
	}
	tAN := orbital.TimeToNodeCrossing(stateTF, mu, true)
	tDN := orbital.TimeToNodeCrossing(stateTF, mu, false)
	dt := -1.0
	atAN := false
	if tAN >= 0 && (tDN < 0 || tAN <= tDN) {
		dt, atAN = tAN, true
	} else if tDN >= 0 {
		dt, atAN = tDN, false
	}
	if dt < 0 {
		// No crossing — the craft is already coplanar with the target.
		return nil, planner.ErrInclinationNoOp
	}

	// Propagate to the crossing and derive the burn geometrically. At
	// the crossing the radial axis lies along the two planes' mutual
	// node line, so a rotation of the craft's orbit normal about r̂
	// onto the target normal aligns the planes exactly. θ is that
	// signed rotation (|θ| = the dihedral angle); spacecraft.
	// planeChangeDirection turns it into the tilted burn at fire time.
	post := w.propagateCraft(dt)
	rHat := post.R.Unit()
	hHat := post.R.Cross(post.V).Unit()
	theta := math.Atan2(hHat.Cross(nTargetHat).Dot(rHat), hHat.Dot(nTargetHat))
	vHor := post.V.Sub(rHat.Scale(post.V.Dot(rHat)))
	dv := 2 * vHor.Norm() * math.Sin(math.Abs(theta)/2)
	if dv == 0 {
		return nil, planner.ErrInclinationNoOp
	}
	now := w.Clock.SimTime
	w.PlanNode(ManeuverNode{
		TriggerTime:    now.Add(time.Duration(dt * float64(time.Second))),
		Mode:           spacecraft.BurnPlaneChange,
		DV:             dv,
		Duration:       c.BurnTimeForDV(dv),
		PrimaryID:      primary.ID,
		PlaneChangeRad: theta,
	})
	return &planner.InclinationPlan{
		PrimaryID:      primary.ID,
		DV:             dv,
		OffsetTime:     time.Duration(dt * float64(time.Second)),
		NormalSign:     int(math.Copysign(1, theta)),
		PlaneChangeRad: theta,
		AtAN:           atAN,
	}, nil
}

// PlanVesselPlaneMatch plants a single BurnPlaneChange node that
// rotates the active craft's orbital plane to coincide with the
// orbital plane of the bound VESSEL target — a local craft
// (TargetCraft) or a remote player's ghost (TargetGhost) — same
// primary only. ADR 0045 §4 (#397): completes the plane rung `[I]`
// was missing for rendezvous. PlanInclinationChange takes a scalar
// inclination magnitude and PlanPlaneMatch(bodyIdx) reads a body's
// catalog orbit; neither can express "match THAT VESSEL's plane" —
// two vessels can read the same inclination magnitude and still sit
// in completely different planes (different RAAN), and until this
// slice there was no vessel-relative plane match anywhere in the
// game.
//
// Mirrors PlanPlaneMatch's geometry exactly, with one substitution:
// the target's own relative angular momentum (rT × vT, in the active
// craft's primary-relative frame) stands in for a body's catalog-
// derived orbit normal (orbital.OrbitNormalWorld). This is the same
// substitution TargetPlaneNodePositions already makes for the map's
// ◇/◆ node markers — see that function's comment for why reusing
// TimeToNodeCrossing this way is valid. No equatorial/ecliptic
// rotation is needed here (unlike the scalar PlanInclinationChange):
// c.State.R/V and (rT, vT) are already expressed in the same
// primary-relative Cartesian frame by TargetStateRelativeToActivePrimary,
// and comparing two orbit normals directly is frame-invariant as long
// as both come from that same base frame — see CLAUDE.md's frame
// boundary note (internal/orbital/frame.go).
//
// Errors:
//   - errNoCraftForTransfer: no active craft.
//   - ErrRendezvousNoTarget: no craft/ghost target bound, or the bound
//     ref doesn't resolve (stale craft ID / vanished ghost).
//   - ErrRendezvousDifferentPrimaries: target orbits a different
//     primary than the active craft (same-primary only, per #397).
//   - errPlaneMatchDegenerateTarget: the target's relative state has
//     no defined orbital plane (rT × vT == 0).
//   - planner.ErrInclinationNoOp: the two orbits are already coplanar
//     (or TimeToNodeCrossing finds no crossing within its own
//     equatorial tolerance) — nothing to do.
//
// v0.39+ / #397.
func (w *World) PlanVesselPlaneMatch() (*planner.InclinationPlan, error) {
	c := w.ActiveCraft()
	if c == nil {
		return nil, errNoCraftForTransfer
	}
	if !w.HasRelativeTarget() {
		return nil, ErrRendezvousNoTarget
	}
	targetPrimary, ok := w.rendezvousTargetPrimary()
	if !ok {
		return nil, ErrRendezvousNoTarget
	}
	if targetPrimary.EnglishName != c.Primary.EnglishName {
		return nil, ErrRendezvousDifferentPrimaries
	}
	rT, vT, ok := w.TargetOrbitRelative()
	if !ok {
		return nil, ErrRendezvousNoTarget
	}
	// ADR 0050 decision 8: targetPlaneNormalRelativeTo applies the
	// shared pole guard (a relative threshold, not an exact Norm() == 0
	// test) so a target landed at a pole refuses here the same way the
	// chip withholds its Δincl row and TargetPlaneNodePositions draws no
	// markers.
	nTarget, ok := targetPlaneNormalRelativeTo(c.Primary, rT, vT)
	if !ok {
		return nil, errPlaneMatchDegenerateTarget
	}
	nTargetHat := nTarget.Unit()
	primary := c.Primary
	mu := primary.GravitationalParameter()

	// Time to the next crossing of the target's plane — an AN/DN
	// crossing in a frame whose Z axis is the target's relative orbit
	// normal. Identical shape to PlanPlaneMatch's body-target case.
	planeFrame := orbital.FrameFromNormal(nTarget)
	stateTF := orbital.Vec3State{
		R: planeFrame.FromWorld(OrbitState(c).R),
		V: planeFrame.FromWorld(OrbitState(c).V),
	}
	tAN := orbital.TimeToNodeCrossing(stateTF, mu, true)
	tDN := orbital.TimeToNodeCrossing(stateTF, mu, false)
	dt := -1.0
	atAN := false
	if tAN >= 0 && (tDN < 0 || tAN <= tDN) {
		dt, atAN = tAN, true
	} else if tDN >= 0 {
		dt, atAN = tDN, false
	}
	if dt < 0 {
		// No crossing — the craft is already coplanar with the target.
		return nil, planner.ErrInclinationNoOp
	}

	// Propagate to the crossing and derive the burn geometrically. At
	// the crossing the radial axis lies along the two planes' mutual
	// node line, so a rotation of the craft's orbit normal about r̂
	// onto the target normal aligns the planes exactly.
	post := w.propagateCraft(dt)
	rHat := post.R.Unit()
	hHat := post.R.Cross(post.V).Unit()
	theta := math.Atan2(hHat.Cross(nTargetHat).Dot(rHat), hHat.Dot(nTargetHat))
	vHor := post.V.Sub(rHat.Scale(post.V.Dot(rHat)))
	dv := 2 * vHor.Norm() * math.Sin(math.Abs(theta)/2)
	if dv == 0 {
		return nil, planner.ErrInclinationNoOp
	}
	now := w.Clock.SimTime
	w.PlanNode(ManeuverNode{
		TriggerTime:    now.Add(time.Duration(dt * float64(time.Second))),
		Mode:           spacecraft.BurnPlaneChange,
		DV:             dv,
		Duration:       c.BurnTimeForDV(dv),
		PrimaryID:      primary.ID,
		PlaneChangeRad: theta,
	})
	return &planner.InclinationPlan{
		PrimaryID:      primary.ID,
		DV:             dv,
		OffsetTime:     time.Duration(dt * float64(time.Second)),
		NormalSign:     int(math.Copysign(1, theta)),
		PlaneChangeRad: theta,
		AtAN:           atAN,
	}, nil
}

// CircularizePlan summarises a planted circularize node for the caller's
// status flash. v0.9.4+; Low and PeriAltM from #1167.
type CircularizePlan struct {
	DV        float64 // m/s, prograde at the high point or retrograde at the low point
	ApoAltM   float64 // high point altitude (m above primary mean radius) at plant time; 0 for a low-point plan
	PeriAltM  float64 // low point altitude at plant time; 0 for a high-point plan
	Low       bool    // true: retrograde burn at the low point
	PrimaryID string
}

// circularizePoint is the Δv and altitude of one circularize burn on c's
// orbit now: the high point (prograde) or the low point (retrograde). The
// error says why that point cannot be flown (#1167): the atmosphere cutoff
// is refused with <=, so a point exactly on it is still inside the air.
func circularizePoint(c *spacecraft.Spacecraft, low bool) (altM, dv float64, err error) {
	mu := c.Primary.GravitationalParameter()
	if mu <= 0 {
		return 0, 0, ErrCircularizeBadOrbit
	}
	el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, mu)
	if el.A == 0 || math.IsNaN(el.A) || math.IsNaN(el.E) || (!low && (el.E >= 1 || el.A <= 0)) {
		return 0, 0, ErrCircularizeBadOrbit
	}
	r := el.Apoapsis()
	if low {
		r = el.Periapsis()
	}
	altM = r - c.Primary.RadiusMeters()
	// The burn must fire clear of drag; an airless world only needs "above the surface".
	cutoff := 0.0
	if c.Primary.Atmosphere != nil {
		cutoff = c.Primary.Atmosphere.CutoffAltitude
	}
	// The high point is refused on the cutoff itself (as since v0.9.4). A low point
	// on it flies: drag is zero there, and it is the 150 km of Earth's 150 x 400 km
	// card. Airless: at or below the ground is refused. "On" is within a millimetre,
	// so float noise in r - R cannot flip it (it did on amd64).
	const onTol = 1e-3
	inAir := altM <= cutoff
	if low {
		inAir = altM < cutoff-onTol
		if cutoff == 0 {
			inAir = altM <= onTol
		}
	}
	if inAir {
		if low && cutoff == 0 {
			return altM, 0, ErrCircularizeBelowGround
		}
		return altM, 0, ErrCircularizeBelowAtmosphere
	}
	if el.E < 1 && !orbital.ApsisDefined(el.E) {
		return altM, 0, ErrCircularizeRound
	}
	vHere := math.Sqrt(mu * (2/r - 1/el.A))
	vCirc := math.Sqrt(mu / r)
	dv = vCirc - vHere
	if low {
		dv = vHere - vCirc
	}
	if dv <= 0 || math.IsNaN(dv) {
		return altM, 0, ErrCircularizeRound
	}
	return altM, dv, nil
}

// plantCircularize plants the burn circularizePoint sized, centred on that
// point, ending when the orbit's period reaches the round orbit's (#1167), so a
// long capture burn still ends round. #293: a second C replaces the first.
func (w *World) plantCircularize(c *spacecraft.Spacecraft, low bool, altM, dv float64) *CircularizePlan {
	mu := c.Primary.GravitationalParameter()
	r := c.Primary.RadiusMeters() + altM
	w.replaceAdvisoryNode(c, AdvisoryKeyCircularize)
	n := ManeuverNode{
		Mode:         spacecraft.BurnPrograde,
		DV:           dv,
		Duration:     c.BurnTimeForDV(dv),
		Event:        spacecraft.TriggerNextApo,
		PrimaryID:    c.Primary.ID,
		AdvisoryKey:  AdvisoryKeyCircularize,
		EndPeriodSec: 2 * math.Pi * math.Sqrt(r*r*r/mu),
	}
	plan := &CircularizePlan{DV: dv, ApoAltM: altM, PrimaryID: c.Primary.ID}
	if low {
		n.Mode, n.Event = spacecraft.BurnRetrograde, spacecraft.TriggerNextPeri
		plan.ApoAltM, plan.PeriAltM, plan.Low = 0, altM, true
	}
	w.PlanNode(n)
	return plan
}

// PlanCircularizeAtApoapsis plants a prograde burn at the active craft's next
// apoapsis sized to circularise the orbit there (target periapsis = current
// apoapsis radius): Δv from vis-viva, the integrator handles finite-burn loss.
//
// Errors: ErrNoCraftForCircularize (no active craft);
// ErrCircularizeBelowAtmosphere (apoapsis inside the air: keep climbing);
// ErrCircularizeBadOrbit (escape path, no apoapsis); ErrCircularizeRound.
//
// v0.9.4+.
func (w *World) PlanCircularizeAtApoapsis() (*CircularizePlan, error) {
	c := w.ActiveCraft()
	if c == nil {
		return nil, ErrNoCraftForCircularize
	}
	alt, dv, err := circularizePoint(c, false)
	if err != nil {
		return nil, err
	}
	return w.plantCircularize(c, false, alt, dv), nil
}

// PlanCircularizeAtPeriapsis (#1167) plants a retrograde burn at the next low
// point sized to round the orbit off there. Works on an escape path too (the
// low point of a flyby), where it captures. Same errors as the high point,
// plus ErrCircularizeBelowGround on an airless world.
func (w *World) PlanCircularizeAtPeriapsis() (*CircularizePlan, error) {
	c := w.ActiveCraft()
	if c == nil {
		return nil, ErrNoCraftForCircularize
	}
	alt, dv, err := circularizePoint(c, true)
	if err != nil {
		return nil, err
	}
	return w.plantCircularize(c, true, alt, dv), nil
}

// CircularizeRow is one line of the C card.
type CircularizeRow struct {
	Low    bool
	AltM   float64
	DV     float64
	In     time.Duration
	Reason string // why it cannot be planted; "" when it can
}

// CircularizeCard is what the C card shows: the high-point row, then the
// low-point row, and which one the cursor starts on.
type CircularizeCard struct {
	Rows     [2]CircularizeRow
	Flyby    bool    // on an escape path
	PeriAltM float64 // for the header
	ApoAltM  float64
	Start    int // 0 high, 1 low
}

// CircularizeOptions builds the card for the active craft.
func (w *World) CircularizeOptions() (CircularizeCard, error) {
	c := w.ActiveCraft()
	if c == nil {
		return CircularizeCard{}, ErrNoCraftForCircularize
	}
	mu := c.Primary.GravitationalParameter()
	if mu <= 0 {
		return CircularizeCard{}, ErrCircularizeBadOrbit
	}
	el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, mu)
	var card CircularizeCard
	card.Flyby = el.E >= 1
	R := c.Primary.RadiusMeters()
	card.PeriAltM = el.Periapsis() - R
	if !card.Flyby {
		card.ApoAltM = el.Apoapsis() - R
	}
	for i, low := range [2]bool{false, true} {
		alt, dv, err := circularizePoint(c, low)
		row := CircularizeRow{Low: low, AltM: alt, DV: dv}
		switch err {
		case nil:
			ev := spacecraft.TriggerNextApo
			if low {
				ev = spacecraft.TriggerNextPeri
			}
			row.In = time.Duration(w.timeToApsis(c, ev) * float64(time.Second))
		case ErrCircularizeBelowAtmosphere:
			row.Reason = "inside the air"
		case ErrCircularizeBelowGround:
			row.Reason = "below the ground"
		case ErrCircularizeRound:
			row.Reason = "already round"
		default:
			row.Reason = "none (escape path)"
		}
		card.Rows[i] = row
	}
	switch {
	case card.Rows[0].Reason != "" && card.Rows[1].Reason == "":
		card.Start = 1
	case card.Rows[0].Reason == "" && card.Rows[1].Reason == "":
		if card.Rows[1].In < card.Rows[0].In {
			card.Start = 1
		}
	case card.Flyby:
		card.Start = 1
	}
	return card, nil
}

// timeToApsis is the seconds to c's next apsis in its primary's frame; -1 when
// none lies ahead. Periapsis on an escape path comes from the hyperbolic
// solver, which TimeToPeriapsis rejects (#1167).
func (w *World) timeToApsis(c *spacecraft.Spacecraft, ev TriggerEvent) float64 {
	mu := c.Primary.GravitationalParameter()
	frame := orbital.ReferenceFrameForPrimary(c.Primary)
	st := orbital.Vec3State{R: frame.FromWorld(OrbitState(c).R), V: frame.FromWorld(OrbitState(c).V)}
	return timeToApsisIn(st, mu, ev)
}

func timeToApsisIn(st orbital.Vec3State, mu float64, ev TriggerEvent) float64 {
	if ev == TriggerNextApo {
		return orbital.TimeToApoapsis(st, mu)
	}
	if t, ok := orbital.TimeToPeriapsisHyperbolic(st, mu); ok {
		return t // negative once past periapsis: callers treat < 0 as unreachable
	}
	return orbital.TimeToPeriapsis(st, mu)
}

// PorkchopGrid computes a launch-window grid for a Hohmann-style
// transfer to the target body. Axes: depDays (offsets from now) and
// tofDays (time of flight). Each cell = total Δv (departure + capture,
// m/s); NaN for cells where Lambert didn't converge.
//
// Uses the same parking-orbit and capture-orbit defaults as PlanTransfer
// (craft's current |r| at departure, 200 km altitude at destination).
//
// v0.5.7: rejects same-primary targets (moon of craft's primary) with
// errSamePrimaryUseHohmann — the heliocentric Lambert math doesn't
// model in-SOI transfers. The porkchop screen surfaces the error as a
// "use [P] for Hohmann" banner.
// TransferOptions bundles the per-cell Lambert solve parameters that
// porkchop / PlanTransferAt forward to the planner: prograde-vs-
// retrograde, revolution count, and short-vs-long branch selection.
// Zero value (NRev=0, Retrograde=false, LongBranch=false) is the
// legacy single-rev prograde short-branch path. v0.10.5+.
type TransferOptions struct {
	NRev       int
	Retrograde bool
	LongBranch bool
}

func (w *World) PorkchopGrid(targetIdx int, depDays, tofDays []float64, opts TransferOptions) ([][]float64, error) {
	sys := w.System()
	if targetIdx <= 0 || targetIdx >= len(sys.Bodies) {
		return nil, errInvalidTransferTarget
	}
	if w.ActiveCraft() == nil {
		return nil, errNoCraftForTransfer
	}
	target := sys.Bodies[targetIdx]
	if target.SemimajorAxis == 0 {
		return nil, errInvalidTransferTarget
	}
	if target.ParentID == w.ActiveCraft().Primary.ID {
		return nil, errSamePrimaryUseHohmann
	}

	primary := sys.Bodies[0]
	muSun := primary.GravitationalParameter()
	rPark := OrbitState(w.ActiveCraft()).R.Norm()
	muDep := w.ActiveCraft().Primary.GravitationalParameter()
	rCapture := target.RadiusMeters() + 200e3
	muArr := target.GravitationalParameter()

	// Build ephemerides that evaluate heliocentric r, v at arbitrary
	// epochs. Reuses the existing Kepler/calculator machinery.
	dep := w.bodyEphemeris(w.ActiveCraft().Primary)
	arr := w.bodyEphemeris(target)
	epoch0 := float64(w.Clock.SimTime.Unix())

	grid := planner.PorkchopGrid(
		muSun, dep, arr, epoch0,
		depDays, tofDays,
		muDep, rPark,
		muArr, rCapture,
		opts.Retrograde,
		opts.NRev,
		opts.LongBranch,
	)
	return grid, nil
}

// refineFiniteDeparture replaces plan.Departure.DV with the value the
// finite-burn-aware iterator says will actually deliver the target
// apoapsis. v0.6.2 — for S-IVB-1's short LEO burn the impulsive
// guess is already within 0.1 % so the iterator converges in 1-2
// steps; for low-TWR loadouts (revived ICPS, future ion stages)
// where the burn arc is a non-trivial fraction of the parking
// orbit, the iterator catches errors of several percent.
//
// The departure burn in PlanIntraPrimaryHohmann always fires at
// parking-orbit periapsis (= the craft's current position for a
// circular orbit). Iteration uses a synthesized state at periapsis
// — same |R|, tangent V matching circular-orbit speed — since the
// burn dynamics are translation-invariant around the orbit.
//
// Failure is never silent. The solver keeps the best iterate it
// evaluated, and that is what gets planted (it is at least as close
// to the aim as the impulsive guess, which is iterate zero). If even
// the best iterate misses the aim by more than refineMissLimit of the
// aim radius, the plan is refused with errDepartureBurnShort rather
// than planted as a departure that flies somewhere else (#666: the
// old behaviour planted the impulsive delta-v whenever the iterator
// ran out of steps, and a low-TWR vessel flew 100 Mm short of the Moon).
func refineFiniteDeparture(plan *planner.TransferPlan, mu, rPark, mass, thrust, isp, rArrival float64) error {
	if thrust <= 0 || mass <= 0 || isp <= 0 || plan.Departure.DV <= 0 {
		return nil
	}
	parkV := math.Sqrt(mu / rPark)
	parkState := physics.StateVector{
		R: orbital.Vec3{X: rPark},
		V: orbital.Vec3{Y: parkV},
		M: mass,
	}
	mode := spacecraft.BurnPrograde
	if plan.Departure.IsRetrograde {
		mode = spacecraft.BurnRetrograde
	}
	direction := func(r, v orbital.Vec3) orbital.Vec3 {
		return spacecraft.DirectionUnit(mode, r, v)
	}
	sol, _ := planner.SolveFiniteBurn(
		parkState, mu, thrust, isp, plan.Departure.DV,
		direction,
		planner.TargetApoapsis(rArrival),
		refineTolMeters, refineMaxIter,
	)
	if sol.Dv > 0 {
		plan.Departure.DV = sol.Dv
	}
	if !sol.Converged && math.Abs(sol.Residual) > refineMissLimit*rArrival {
		return errDepartureBurnShort
	}
	return nil
}

const (
	// refineTolMeters: 1 km on apoapsis radius. Newton with a short
	// finite-difference step reaches it in 2 to 4 steps for a Moon aim
	// from 500 km at TWR 0.4 to 8.5 (planner.finiteDiffStep).
	refineTolMeters = 1000.0
	// refineMaxIter leaves headroom over the measured 4.
	refineMaxIter = 12
	// refineMissLimit: an unconverged best iterate within 1 % of the aim
	// radius (about 1 m/s of delta-v on a lunar aim) is still planted.
	refineMissLimit = 0.01
)

// estimateIntraPrimaryDepDv returns the Hohmann departure Δv for a
// circular-to-circular transfer from rDep to rArr around a primary
// with GM mu. Used by World.PlanTransfer to pre-size the burn
// duration before calling the planner, so the planner can pad its
// wait window enough to fit a centered finite burn.
func estimateIntraPrimaryDepDv(mu, rDep, rArr float64) float64 {
	if mu <= 0 || rDep <= 0 || rArr <= 0 || rDep == rArr {
		return 0
	}
	aT := (rDep + rArr) / 2
	vDepCirc := math.Sqrt(mu / rDep)
	vTransAtDep := math.Sqrt(mu * (2/rDep - 1/aT))
	dv := vTransAtDep - vDepCirc
	if dv < 0 {
		dv = -dv
	}
	return dv
}

// TransferComparison is the dual-strategy Δv breakdown for an intra-
// primary [H] auto-plant: the combined fused-Lambert transfer (plane
// change folded into the departure) vs the split (coplanar raise + a
// plane change at the slow transfer apoapsis). PlanTransfer plants the
// cheaper and records this for the HUD. v0.12.x+ (ADR 0005).
type TransferComparison struct {
	CombinedDv float64 // total Δv of the combined fused-Lambert transfer (+Inf if non-convergent)
	SplitDv    float64 // total Δv of the split raise + plane-change + capture
	Strategy   string  // "combined" | "split"; "" when not an intra-primary plant
}

// Format renders the dual-strategy comparison as a one-line HUD flash —
// both candidate Δv totals and which was planted. Empty when the last
// plant wasn't an intra-primary transfer. v0.12.x+.
func (tc TransferComparison) Format() string {
	if tc.Strategy == "" {
		return ""
	}
	combined := "n/a"
	if !math.IsInf(tc.CombinedDv, 0) && !math.IsNaN(tc.CombinedDv) {
		combined = fmt.Sprintf("%.2f", tc.CombinedDv/1000)
	}
	return fmt.Sprintf("[H] combined %s / split %.2f km/s → planted %s",
		combined, tc.SplitDv/1000, tc.Strategy)
}

// craftTargetPlaneNormals returns the unit orbit-plane normals of the
// active craft and the target body (both in the shared primary's frame),
// and ok=false when either is degenerate. The target normal is sampled
// from two ephemeris positions a short time apart — frame-agnostic, no
// body-velocity API needed. v0.12.x+.
func (w *World) craftTargetPlaneNormals(c *spacecraft.Spacecraft, target bodies.CelestialBody) (nCraftHat, nTargetHat orbital.Vec3, ok bool) {
	now := w.Clock.SimTime
	const dt = time.Hour
	primary := c.Primary
	p0 := w.BodyPositionAt(target, now).Sub(w.BodyPositionAt(primary, now))
	p1 := w.BodyPositionAt(target, now.Add(dt)).Sub(w.BodyPositionAt(primary, now.Add(dt)))
	nTarget := p0.Cross(p1)
	nCraft := OrbitState(c).R.Cross(OrbitState(c).V)
	if nTarget.Norm() == 0 || nCraft.Norm() == 0 {
		return orbital.Vec3{}, orbital.Vec3{}, false
	}
	return nCraft.Unit(), nTarget.Unit(), true
}

// relInclination returns the direction-agnostic plane tilt (radians, in
// [0, π/2]) between two unit normals.
func relInclination(nCraftHat, nTargetHat orbital.Vec3) float64 {
	cosI := nCraftHat.Dot(nTargetHat)
	if cosI > 1 {
		cosI = 1
	} else if cosI < -1 {
		cosI = -1
	}
	ang := math.Acos(cosI)
	return math.Min(ang, math.Pi-ang)
}

// splitPlaneChangeAtApoapsis sizes the split strategy's plane-change burn
// at the transfer apoapsis: the Δv (cheap, since apoapsis is the slowest
// point) and the signed rotation angle the BurnPlaneChange node carries.
// The apoapsis state is reconstructed analytically from the craft's
// departure state (apoapsis lies 180° from perigee in the craft's plane,
// at rArrival, with the prograde apoapsis velocity vApo) so the signed
// theta — computed exactly as PlanPlaneMatch does — rotates the craft's
// plane onto the target's at that point. v0.12.x+.
func splitPlaneChangeAtApoapsis(depState physics.StateVector, nCraftHat, nTargetHat orbital.Vec3, mu, rPark, rArrival float64) (dv, theta float64) {
	relIncl := relInclination(nCraftHat, nTargetHat)
	aT := (rPark + rArrival) / 2
	vApo := math.Sqrt(mu * (2/rArrival - 1/aT))
	dv = 2 * vApo * math.Sin(relIncl/2)
	// Apoapsis radial direction: opposite the departure-perigee position,
	// in the craft's orbital plane. Sign of theta from the same geometric
	// rotation PlanPlaneMatch uses (rotate ĥ_craft onto n̂_target about r̂).
	rApoHat := depState.R.Unit().Scale(-1)
	hHat := nCraftHat
	theta = math.Atan2(hHat.Cross(nTargetHat).Dot(rApoHat), hHat.Dot(nTargetHat))
	return dv, theta
}

// splitNodeMinIncl is the relative-inclination floor (rad, ≈0.5°) below
// which the craft and target planes have no distinct line of nodes worth
// constraining — splitNodePhasing bails and the caller keeps the coplanar
// opposition phasing.
const splitNodeMinIncl = 0.5 * math.Pi / 180

// wrapTau normalises an angle to [0, 2π).
func wrapTau(a float64) float64 {
	const tau = 2 * math.Pi
	a = math.Mod(a, tau)
	if a < 0 {
		a += tau
	}
	return a
}

// signedAngleAbout returns the signed angle (rad, in (−π, π]) from `from`
// to `to` measured about `axis` (right-handed): positive when `to` leads
// `from` in the +axis rotation sense. Used to time when a body sweeps
// onto a given inertial ray.
func signedAngleAbout(from, to, axis orbital.Vec3) float64 {
	f, t := from.Unit(), to.Unit()
	return math.Atan2(f.Cross(t).Dot(axis), f.Dot(t))
}

// timeToBodyDirection returns the soonest dt ≥ 0 (s) at which body b's
// position in primary's frame points along dHat — i.e. b crosses the
// inertial ray dHat (which must lie in b's orbit plane, normal nHat).
// A mean-motion estimate seeds a few Newton refinements against the true
// ephemeris, so the target's orbital eccentricity is accounted for rather
// than assuming uniform angular rate. period is b's orbital period (s).
func (w *World) timeToBodyDirection(b, primary bodies.CelestialBody, dHat, nHat orbital.Vec3, period float64) (float64, bool) {
	if period <= 0 || math.IsNaN(period) || math.IsInf(period, 0) {
		return 0, false
	}
	n := 2 * math.Pi / period
	psi := func(dt float64) float64 {
		t := w.Clock.SimTime.Add(time.Duration(dt * float64(time.Second)))
		p := w.BodyPositionAt(b, t).Sub(w.BodyPositionAt(primary, t))
		if p.Norm() == 0 {
			return 0
		}
		// Angle from dHat to the body about nHat; zero when aligned.
		return signedAngleAbout(dHat, p, nHat)
	}
	// Seed: the body must travel prograde (about nHat) by however far it
	// currently sits behind dHat.
	dt := wrapTau(-psi(0)) / n
	const h = 1.0 // 1 s finite-difference step for the angular rate
	for i := 0; i < 8; i++ {
		f := psi(dt)
		fp := (psi(dt+h) - f) / h
		if fp == 0 {
			break
		}
		step := f / fp
		// Divergence guard (GH #88): near apoapsis of an eccentric
		// orbit the angular rate fp can be tiny-but-nonzero, making
		// step blow up to a meaningless 1e13-scale value. The `fp==0`
		// check only catches an exact zero, and `|step|<1` only fires
		// on convergence — so without this a runaway step would leave
		// dt as garbage. A correction larger than a full period is not
		// a local root refinement; abandon Newton and keep the last
		// good dt (the mean-motion seed on the first iteration).
		if math.IsNaN(step) || math.IsInf(step, 0) || math.Abs(step) > period {
			break
		}
		dt -= step
		if math.Abs(step) < 1 {
			break
		}
	}
	for dt < 0 {
		dt += period
	}
	return dt, true
}

// splitNodePhasing computes the Line-of-Nodes departure timing for the
// split strategy (ADR 0006 decision A). It returns the wait time τ (s)
// until the prograde raise fires and the coast time (s) to apoapsis, so
// that:
//
//   - the raise's apoapsis lands on the craft-plane ∩ target-plane node
//     line (the craft departs from the antipodal node point, 180° away in
//     its own plane, so a pure in-plane raise puts apoapsis on the node);
//     and
//   - the target sits at that node when the craft arrives at apoapsis.
//
// A plane change at that apoapsis rotates about the node line (= the
// radial there), which maps the craft's plane exactly onto the target's —
// so the arrival is coplanar AND co-located with the target. This is what
// makes the inclined split actually rendezvous; pre-fix the plane change
// sat at an arbitrary apoapsis and the craft stayed ~sin(Δi)·r_apo (~100k
// km for LEO→Luna) out of the target's plane.
//
// Returns ok=false for near-coplanar geometry (no distinct node line) or
// a non-elliptic craft orbit; the caller keeps the opposition phasing.
func (w *World) splitNodePhasing(c *spacecraft.Spacecraft, target bodies.CelestialBody, muShared, rPark, rArrival, minLead float64) (tau, tTransfer float64, ok bool) {
	nCraftHat, nTargetHat, ok := w.craftTargetPlaneNormals(c, target)
	if !ok || relInclination(nCraftHat, nTargetHat) < splitNodeMinIncl {
		return 0, 0, false
	}
	nodeLine := nCraftHat.Cross(nTargetHat)
	if nodeLine.Norm() == 0 {
		return 0, 0, false
	}
	lineHat := nodeLine.Unit()

	aT := (rPark + rArrival) / 2
	tTransfer = math.Pi * math.Sqrt(aT*aT*aT/muShared)

	nCraft := math.Sqrt(muShared / (rPark * rPark * rPark))
	if nCraft <= 0 || math.IsNaN(nCraft) || math.IsInf(nCraft, 0) {
		return 0, 0, false
	}
	tPark := 2 * math.Pi / nCraft
	tTarget := orbital.PeriodFromA(rArrival, muShared)

	best := math.Inf(1)
	// Either node of the line can host the apoapsis; try both and take the
	// soonest feasible departure.
	for _, s := range []float64{1, -1} {
		nodeHat := lineHat.Scale(s) // apoapsis lands here; target must be here at arrival
		depHat := nodeHat.Scale(-1) // craft departs from the antipodal point

		// Craft's next pass through the departure point (circular parking
		// orbit, prograde about nCraftHat).
		tDepFirst := wrapTau(signedAngleAbout(OrbitState(c).R, depHat, nCraftHat)) / nCraft

		// Target's next arrival at the node, then the soonest later pass
		// whose implied departure (arrival − coast) clears minLead.
		tNode, okN := w.timeToBodyDirection(target, c.Primary, nodeHat, nTargetHat, tTarget)
		if !okN {
			continue
		}
		depTarget := tNode - tTransfer
		for depTarget < minLead {
			depTarget += tTarget
		}
		// Snap the departure to the nearest craft node-crossing (parking
		// period ≪ target period, so the residual is sub-orbit and the
		// target is still within its SOI at apoapsis).
		k := math.Round((depTarget - tDepFirst) / tPark)
		if k < 0 {
			k = 0
		}
		cand := tDepFirst + k*tPark
		for cand < minLead {
			cand += tPark
		}
		if cand < best {
			best = cand
		}
	}
	if math.IsInf(best, 0) {
		return 0, 0, false
	}
	return best, tTransfer, true
}

// planeChangeAtState sizes a plane-change burn fired at an arbitrary
// point on the transfer (not necessarily the line of nodes): the Δv
// magnitude (2·v_h·sin(|θ|/2)) and the signed rotation θ the
// BurnPlaneChange node carries. θ is the rotation about the radial that
// brings the orbit normal as close to the target's as a single radial-
// axis rotation allows — exact when the fire point is on the node line,
// a best-effort tilt reduction otherwise (v0.12.x, GH #67 follow-up: the
// split fires this just before SOI entry, off-apoapsis, so the burn can
// run in the primary's frame instead of the target's — see PlanTransfer).
func planeChangeAtState(st physics.StateVector, nTargetHat orbital.Vec3) (dv, theta float64) {
	rHat := st.R.Unit()
	vHor := st.V.Sub(rHat.Scale(st.V.Dot(rHat)))
	hHat := st.R.Cross(st.V).Unit()
	theta = math.Atan2(hHat.Cross(nTargetHat).Dot(rHat), hHat.Dot(nTargetHat))
	dv = 2 * vHor.Norm() * math.Sin(math.Abs(theta)/2)
	return dv, theta
}

// transferEncounterTimes propagates the post-departure transfer state
// analytically (Earth/primary frame, exact two-body) and returns the
// time (s, measured from departure) at which the craft first crosses into
// the target's SOI and the time of closest approach to the target.
// ok=false if the craft never enters the SOI within the horizon. Used by
// the split to fire the plane change just before SOI entry (in the
// primary's frame) and the capture at perilune — distinct burns rather
// than two stacked at the apoapsis instant (GH #67 follow-up).
func (w *World) transferEncounterTimes(post physics.StateVector, primary, target bodies.CelestialBody, startClock time.Time, horizon float64) (tEntry, tCA float64, ok bool) {
	mu := primary.GravitationalParameter()
	soi := physics.SOIRadius(target, primary)
	const n = 4000
	minD := math.Inf(1)
	tEntry = -1
	for i := 0; i <= n; i++ {
		dt := horizon * float64(i) / float64(n)
		st, k := physics.KeplerStep(post, mu, dt)
		if !k {
			continue
		}
		tt := startClock.Add(time.Duration(dt * float64(time.Second)))
		rel := st.R.Sub(w.bodyPosRelTo(target, primary, tt))
		d := rel.Norm()
		if d < minD {
			minD = d
			tCA = dt
		}
		if tEntry < 0 && d < soi {
			tEntry = dt
		}
	}
	if tEntry < 0 {
		return 0, 0, false
	}
	return tEntry, tCA, true
}

// splitFallbackPlaneChangeOffset keeps the split's plane-change and
// capture burns from being planted at the same instant in the degenerate
// fallback. The normal path resolves a distinct SOI-entry time for the
// plane change (transferEncounterTimes, found==true), so planeChangeOffset
// and captureOffset already differ and this returns the former unchanged.
// When they coincide — no encounter found in the horizon, or no
// node/departure state — it pulls the plane change earlier by half of
// each burn's duration plus a one-second gap, so the two finite burns are
// ordered (plane change first) and non-overlapping rather than stacked.
// Still near-apoapsis (the separation is seconds against an hours-long
// transfer) so the apoapsis plane-change Δv stays a good estimate. Clamped
// to no earlier than `earliest` (the end of the departure burn); the
// caller guarantees earliest < captureOffset, so the result stays strictly
// before the capture. GH #88 finding #3.
func splitFallbackPlaneChangeOffset(planeChangeOffset, captureOffset, pcDur, capDur, earliest time.Duration) time.Duration {
	if planeChangeOffset != captureOffset {
		return planeChangeOffset
	}
	sep := (pcDur+capDur)/2 + time.Second
	if planeChangeOffset-sep > earliest {
		return planeChangeOffset - sep
	}
	return earliest
}

// splitRaiseDv is the signed analytic departure Δv from a circular parking
// orbit at rPark onto the coplanar transfer ellipse whose far apsis is rFar:
// positive (prograde) for an outbound raise, negative for an inbound drop.
func splitRaiseDv(mu, rPark, rFar float64) float64 {
	a := (rPark + rFar) / 2
	return math.Sqrt(mu*(2/rPark-1/a)) - math.Sqrt(mu/rPark)
}

// applyPlaneChangeImpulse applies the impulsive effect of a BurnPlaneChange
// to a state: the horizontal velocity component rotates about the radial by
// theta, the radial component is unchanged — the same geometry the planted
// burn realises via spacecraft.planeChangeDirection (Δv = 2·v_hor·sin(θ/2)).
func applyPlaneChangeImpulse(st physics.StateVector, theta float64) physics.StateVector {
	rHat := st.R.Unit()
	vRad := rHat.Scale(st.V.Dot(rHat))
	vHor := st.V.Sub(vRad)
	out := st
	out.V = vRad.Add(vHor.Scale(math.Cos(theta))).Add(rHat.Cross(vHor).Scale(math.Sin(theta)))
	return out
}

// splitDeparturePost is the post-burn state of the split's raise at the
// departure node, as the conic the vessel really coasts on. With thrust
// data it is the finite burn the executor flies: the delta-v that
// refineFiniteDeparture solves for the far apsis rFar, burned centred on
// the node, with the burn-end state carried back to the node epoch along
// its own orbit. (A centred finite burn from a circular parking orbit
// reaches the same apoapsis as the impulsive raise but swings the apse
// line by 0.3 to 0.5 deg, 2 to 3 Mm at the Moon, enough to move the aimed
// perilune from 200 km to an impact; the aim must therefore be measured on
// the orbit that is flown, #666.) Without thrust data it is the impulsive
// raise. ok=false when the raise cannot be flown as a finite burn.
func splitDeparturePost(dep physics.StateVector, mu, rPark, rFar, mass, thrust, isp float64) (physics.StateVector, bool) {
	dv := splitRaiseDv(mu, rPark, rFar)
	mode := spacecraft.BurnPrograde
	if dv < 0 {
		mode = spacecraft.BurnRetrograde
	}
	if thrust <= 0 || isp <= 0 || mass <= 0 {
		post := dep
		post.V = dep.V.Add(spacecraft.DirectionUnit(spacecraft.BurnPrograde, dep.R, dep.V).Scale(dv))
		return post, true
	}
	var plan planner.TransferPlan
	plan.Departure.DV = math.Abs(dv)
	plan.Departure.IsRetrograde = dv < 0
	if err := refineFiniteDeparture(&plan, mu, rPark, mass, thrust, isp, rFar); err != nil {
		return physics.StateVector{}, false
	}
	dvF := plan.Departure.DV
	const g0 = 9.80665
	half := mass * (1 - math.Exp(-dvF/(isp*g0))) / (thrust / (isp * g0)) / 2
	start := dep
	start.M = mass
	start, ok := physics.KeplerStep(start, mu, -half)
	if !ok {
		return physics.StateVector{}, false
	}
	fin := planner.SimulateFiniteBurn(start, mu, thrust, isp, dvF, func(r, v orbital.Vec3) orbital.Vec3 {
		return spacecraft.DirectionUnit(mode, r, v)
	})
	post, ok := physics.KeplerStep(fin, mu, -half)
	if !ok {
		return physics.StateVector{}, false
	}
	post.M = fin.M
	return post, true
}

// PlaneChangeMargin is how long before the path enters the target's SOI the
// split's plane change must have ended (#701): the burn is planned, aimed
// and executed in the primary's frame, and a burn that runs across the SOI
// boundary rotates the target-relative velocity instead, a different burn.
// It exceeds the entry-time resolution of transferEncounterTimes (the
// horizon over 4000 samples, about a minute for a lunar transfer).
const PlaneChangeMargin = 15 * time.Minute

// minSplitPlaneChangeDv: below this (m/s) the planes already agree and the
// split plants no plane-change node, rather than a 0.00 m/s burn that cuts
// the transfer into an extra leg.
const minSplitPlaneChangeDv = 0.5

// splitPlaneChange is the split's plane change as planSplitPlaneChange
// resolves it.
type splitPlaneChange struct {
	TCentre  float64             // s from the departure clock to the burn's centre
	Dv       float64             // m/s; 0 when the planes already agree (no burn)
	Theta    float64             // signed plane rotation for the node
	Duration time.Duration       // burn duration at the mass it burns at; 0 = impulsive
	After    physics.StateVector // post-burn state at the burn's centre epoch
	TEntry   float64             // s from the departure clock to the path's SOI entry after the burn
}

// planSplitPlaneChange sizes and times the split's plane change as the burn
// the executor flies and the readouts predict: a finite burn holding the
// direction the node gives at its centre (finiteNodeState), ending
// PlaneChangeMargin before the SOI entry of the path it leaves. The burn
// moves the entry, so the centre is iterated against it. tEntry0 is the
// entry of the uncorrected path (s from depClock); ok=false when the
// corrected path no longer enters the SOI.
func (w *World) planSplitPlaneChange(c *spacecraft.Spacecraft, target bodies.CelestialBody, post physics.StateVector, depClock time.Time, horizon, tEntry0 float64) (splitPlaneChange, bool) {
	primary := c.Primary
	mu := primary.GravitationalParameter()
	_, nTgt, okN := w.craftTargetPlaneNormals(c, target)
	if !okN {
		return splitPlaneChange{TEntry: tEntry0, After: post}, true
	}
	const g0 = 9.80665
	margin := PlaneChangeMargin.Seconds()
	tEntry, dur := tEntry0, 0.0
	var res splitPlaneChange
	for it := 0; it < 8; it++ {
		tc := tEntry - margin - dur/2
		if tc <= 0 {
			return splitPlaneChange{}, false
		}
		st, ok := physics.KeplerStep(post, mu, tc)
		if !ok {
			return splitPlaneChange{}, false
		}
		dv, theta := planeChangeAtState(st, nTgt)
		if dv < minSplitPlaneChangeDv || math.IsNaN(dv) {
			return splitPlaneChange{TEntry: tEntry0, After: post}, true
		}
		dur = 0
		if c.Thrust > 0 && c.Isp > 0 && st.M > 0 {
			dur = st.M * (1 - math.Exp(-dv/(c.Isp*g0))) / (c.Thrust / (c.Isp * g0))
		}
		n := spacecraft.ManeuverNode{
			Mode: spacecraft.BurnPlaneChange, DV: dv, Duration: time.Duration(dur * float64(time.Second)),
			PrimaryID: primary.ID, PlaneChangeRad: theta,
		}
		impulsive := applyPlaneChangeImpulse(st, theta)
		after := finiteNodeState(st, mu, n, c.Thrust, c.Isp, impulsive)
		te, _, found := w.transferEncounterTimes(after, primary, target, depClock.Add(time.Duration(tc*float64(time.Second))), math.Max(horizon-tc, 3600))
		if !found {
			return splitPlaneChange{}, false
		}
		newEntry := tc + te
		res = splitPlaneChange{TCentre: tc, Dv: dv, Theta: theta, Duration: n.Duration, After: after, TEntry: newEntry}
		settled := math.Abs(newEntry-tEntry) < 30
		tEntry = newEntry
		if settled {
			break
		}
	}
	// The last pass must still finish before the entry it produced.
	if res.TCentre+res.Duration.Seconds()/2+margin/2 > res.TEntry {
		return splitPlaneChange{}, false
	}
	return res, true
}

// splitArrival is the capture-safe split arrival geometry resolved by
// splitCaptureAim (GH #159): the trimmed far-apsis aim plus the encounter
// timing, plane-change sizing, and capture Δv measured on the trimmed arc.
type splitArrival struct {
	RFar      float64       // trimmed transfer far-apsis aim (m)
	TEntry    float64       // s from departure to target-SOI entry (of the path after the plane change)
	TCapture  float64       // s from departure to the moon-frame perilune (capture fire time)
	TPcCentre float64       // s from departure to the centre of the plane-change burn (it ends PlaneChangeMargin before TEntry, #701)
	PcDv      float64       // plane-change Δv (≈0 for a coplanar arrival)
	PcTheta   float64       // signed plane rotation for the BurnPlaneChange node
	PcDur     time.Duration // plane-change burn duration at the mass it will burn at (0 = impulsive)
	CaptureDV float64       // capture Δv from the actual hyperbolic perilune speed
	// DepDelay is how much later (s) than the node-aligned departure the
	// raise fires: a whole number of parking orbits, so the departure point
	// stays on the line of nodes while the target's arrival shifts along its
	// own orbit, zeroing the out-of-plane miss (#566). 0 when the node
	// phasing already arrives on the plane.
	DepDelay float64
}

// splitCaptureAim gives the split strategy the capture-safe arrival the
// combined branch got from captureAimPoint (GH #159, extending ADR 0018 —
// its decision D deferred exactly this). The node-aligned phasing (ADR 0006
// A) rendezvous with the target's centre, so the natural moon-frame perilune
// is a surface impact when coplanar and an unaimed high pass when inclined.
// The split's only in-plane aim lever is the raise's far apsis: trimming it
// off the target's orbit ring by the impact parameter b makes the craft
// cross the ring radially offset — perpendicular to the (near-tangential)
// approach v∞, i.e. a true b-plane offset — while along-track phasing slop
// stays parallel to v∞ and only shifts the encounter time, which the
// capture-fire refinement absorbs anyway.
//
// Prograde side: an outbound transfer arrives slower than the target, so
// v∞ points anti-tangential and v̂∞ × n̂_target (captureAimPoint's prograde
// convention) is radially INWARD — under the ring. An inbound transfer
// arrives faster (v∞ tangential), flipping the prograde side to above the
// ring. Both are the lever direction d(b_prograde)/d(rFar) = ∓1 used below.
//
// Like captureAimPoint it seeds analytically (b = r_p·√(1 + 2μ_t/(r_p·v∞²))
// with r_p = rCapture and v∞ measured from the centre-aimed approach), then
// re-measures the actual perilune — including the plane change applied at
// SOI entry, mirroring the planted burn — and refines a few times. The
// linear update pulls a too-high perilune DOWN to rCapture (the inclined
// case: residual out-of-plane miss already exceeds b) as well as pushing
// the coplanar centre-hit UP. ok=false when no candidate resolves a
// prograde hyperbolic encounter; the caller keeps the pre-#159 plant.
func (w *World) splitCaptureAim(c *spacecraft.Spacecraft, target bodies.CelestialBody,
	muShared, muTarget, rPark, rFarSeed, rCapture, splitWait, minLead, tTransfer float64,
	depState physics.StateVector) (splitArrival, bool) {
	if muTarget <= 0 || rCapture <= 0 || tTransfer <= 0 || rPark <= 0 || rFarSeed == rPark {
		return splitArrival{}, false
	}
	primary := c.Primary
	depClock0 := w.Clock.SimTime.Add(time.Duration(splitWait * float64(time.Second)))
	depState0 := depState
	progradeDir := spacecraft.DirectionUnit(spacecraft.BurnPrograde, depState.R, depState.V)
	if progradeDir.Norm() == 0 {
		return splitArrival{}, false
	}
	tPark := orbital.PeriodFromA(rPark, muShared)
	// delayOrbits is the whole-parking-orbit slip applied to the departure
	// (see splitArrival.DepDelay); measure reads the slipped departure.
	delayOrbits := 0

	type measurement struct {
		arr      splitArrival
		rp       float64 // moon-frame perilune radius (m)
		vInf     float64 // hyperbolic excess speed (m/s)
		b        float64 // achieved impact parameter |h|/v∞ (m)
		prograde bool    // moon-frame angular momentum along the target's orbit normal
		bNormal  float64 // |component of the impact vector along the target's orbit normal| (m)
	}
	measure := func(rFar float64) (measurement, bool) {
		depClock, depState := depClock0, depState0
		if delayOrbits != 0 {
			var okD bool
			depState, okD = physics.KeplerStep(depState0, muShared, float64(delayOrbits)*tPark)
			if !okD {
				return measurement{}, false
			}
			depClock = depClock0.Add(time.Duration(float64(delayOrbits) * tPark * float64(time.Second)))
		}
		post, okPost := splitDeparturePost(depState, muShared, rPark, rFar, c.TotalMass(), c.Thrust, c.Isp)
		if !okPost {
			return measurement{}, false
		}
		tEntry, _, found := w.transferEncounterTimes(post, primary, target, depClock, tTransfer*1.2)
		if !found {
			return measurement{}, false
		}
		// The plane change is the finite burn the executor flies (held
		// direction, #702), finished PlaneChangeMargin before the path
		// enters the target's SOI so it burns in the frame it was planned
		// in (#701).
		pc, okPC := w.planSplitPlaneChange(c, target, post, depClock, tTransfer*1.2, tEntry)
		if !okPC {
			return measurement{}, false
		}
		tEntry, pcDv, pcTheta := pc.TEntry, pc.Dv, pc.Theta
		entry, ok := physics.KeplerStep(pc.After, muShared, tEntry-pc.TCentre)
		if !ok {
			return measurement{}, false
		}
		entryClock := depClock.Add(time.Duration(tEntry * float64(time.Second)))
		moonR := w.BodyPositionAt(target, entryClock).Sub(w.BodyPositionAt(primary, entryClock))
		moonV := w.bodyInertialVelocityAt(target, entryClock).Sub(w.bodyInertialVelocityAt(primary, entryClock))
		rel := orbital.Vec3State{R: entry.R.Sub(moonR), V: entry.V.Sub(moonV)}
		el := orbital.ElementsFromState(rel.R, rel.V, muTarget)
		if el.E <= 1 || el.A >= 0 {
			return measurement{}, false
		}
		tPeri, okP := orbital.TimeToPeriapsisHyperbolic(rel, muTarget)
		if !okP || tPeri < 0 {
			return measurement{}, false
		}
		rp := el.A * (1 - el.E)
		if rp <= 0 {
			return measurement{}, false
		}
		vInf := math.Sqrt(muTarget / -el.A)
		h := rel.R.Cross(rel.V)
		vPeri := math.Sqrt(vInf*vInf + 2*muTarget/rp)
		// Out-of-plane part of the miss: the impact vector (v̂ × ĥ · b)
		// along the target's orbit normal. The raise's far-apsis trim can
		// only move the in-plane (radial) part.
		nTgtOrbit := moonR.Cross(moonV).Unit()
		bVec := rel.V.Unit().Cross(h.Unit()).Scale(h.Norm() / vInf)
		return measurement{
			arr: splitArrival{
				RFar:      rFar,
				TEntry:    tEntry,
				TCapture:  tEntry + tPeri,
				TPcCentre: pc.TCentre,
				DepDelay:  float64(delayOrbits) * tPark,
				PcDv:      pcDv,
				PcTheta:   pcTheta,
				PcDur:     pc.Duration,
				CaptureDV: vPeri - math.Sqrt(muTarget/rp),
			},
			rp:       rp,
			vInf:     vInf,
			b:        h.Norm() / vInf,
			prograde: h.Dot(moonR.Cross(moonV)) > 0,
			bNormal:  math.Abs(bVec.Dot(nTgtOrbit)),
		}, true
	}

	// Centre-aimed (natural) arrival: reads the approach v∞ that sizes the
	// desired impact parameter.
	nat, ok := measure(rFarSeed)
	if !ok {
		return splitArrival{}, false
	}
	// Out-of-plane miss (#566): the node-aligned departure is snapped to the
	// nearest parking-orbit crossing and the SOI entry sits well before the
	// apoapsis, so from a steeply inclined parking orbit the target can
	// arrive tens of thousands of km off the craft's plane, more than the
	// whole desired impact parameter. The far-apsis trim cannot move that
	// part, so first slip the departure by whole parking orbits (the
	// departure point stays on the node line; the target's arrival slides
	// along its orbit through the plane) to the least out-of-plane miss.
	const maxDelayOrbits = 12
	bDes := rCapture * math.Sqrt(1+2*muTarget/(rCapture*nat.vInf*nat.vInf))
	// Only slip when the out-of-plane miss alone exceeds the whole desired
	// impact parameter, i.e. the apsis trim cannot reach it (an equatorial
	// parking orbit never needs it); take the smallest
	// slip that brings it well under the desired impact parameter, else the
	// least out-of-plane miss found.
	if nat.bNormal > bDes {
		bestDelay, bestN := 0, nat.bNormal
	scan:
		for n := 1; n <= maxDelayOrbits; n++ {
			for _, k := range []int{n, -n} {
				if splitWait+float64(k)*tPark < minLead { // the burn must still start after now
					continue
				}
				delayOrbits = k
				m, okK := measure(rFarSeed)
				if !okK || m.bNormal >= bestN {
					continue
				}
				bestDelay, bestN = k, m.bNormal
				if bestN <= 0.35*bDes {
					break scan
				}
			}
		}
		delayOrbits = bestDelay
		if delayOrbits != 0 {
			if m, okD := measure(rFarSeed); okD {
				nat = m
				bDes = rCapture * math.Sqrt(1+2*muTarget/(rCapture*nat.vInf*nat.vInf))
			} else {
				delayOrbits = 0
			}
		}
	}
	// Lever sign: outbound trims the apsis BELOW the ring for a prograde
	// offset, inbound trims it above.
	lever := -1.0
	if rFarSeed < rPark {
		lever = 1.0
	}
	rFar := rFarSeed
	var best measurement
	haveBest := false
	var prevRFar, prevBSigned float64
	havePrev := false
	for iter := 0; iter < 6; iter++ {
		m, ok := measure(rFar)
		if !ok {
			// Overshot past the SOI or a degenerate hyperbola — pull the
			// trim halfway back toward the ring and retry.
			rFar = (rFar + rFarSeed) / 2
			if math.Abs(rFar-rFarSeed) < 1 {
				break
			}
			continue
		}
		if m.prograde && (!haveBest || math.Abs(m.rp-rCapture) < math.Abs(best.rp-rCapture)) {
			best, haveBest = m, true
		}
		if m.prograde && math.Abs(m.rp-rCapture) < 0.02*rCapture {
			break
		}
		// Work on the in-plane part of b only (the far apsis cannot move
		// the out-of-plane part): b_in² = b² − b_N².
		bIn := math.Sqrt(math.Max(m.b*m.b-m.bNormal*m.bNormal, 0))
		bDesIn := math.Sqrt(math.Max(bDes*bDes-m.bNormal*m.bNormal, 0))
		bSigned := bIn
		if !m.prograde {
			bSigned = -bSigned
		}
		// The 1:1 lever is only the seed slope; the measured d(b)/d(rFar)
		// is up to ~1.8x steeper near a lunar aim, which makes the fixed
		// lever overshoot and oscillate (6 iterations never settle). Once
		// two points exist, step on the secant slope when it has the
		// lever's sign and a sane magnitude.
		step := lever * (bDesIn - bSigned)
		if havePrev && rFar != prevRFar {
			if slope := (bSigned - prevBSigned) / (rFar - prevRFar); slope*lever > 0 && math.Abs(slope) > 0.25 && math.Abs(slope) < 8 {
				step = (bDesIn - bSigned) / slope
			}
		}
		prevRFar, prevBSigned, havePrev = rFar, bSigned, true
		next := rFar + step
		if next <= 0 || (rFarSeed > rPark && next <= rPark) || (rFarSeed < rPark && next >= rPark) {
			break
		}
		rFar = next
	}
	if !haveBest || best.rp <= target.RadiusMeters() {
		return splitArrival{}, false
	}
	return best.arr, true
}

// intraPlaneChangeAllowance estimates the extra departure Δv a fused
// transfer needs to fold the craft→target plane change into the
// departure burn: ~2·v_circ·sin(Δi/2), where Δi is the angle between the
// craft's orbit plane and the target's orbit plane. Added to the
// coplanar raise estimate to upper-bound the fused departure Δv (triangle
// inequality), so World.PlanTransfer's minLead keeps BurnStart ≥ now even
// when the inclined fused burn runs much longer than the coplanar TLI.
// v0.12.x+.
func intraPlaneChangeAllowance(w *World, c *spacecraft.Spacecraft, target bodies.CelestialBody, mu, rPark float64) float64 {
	nCraftHat, nTargetHat, ok := w.craftTargetPlaneNormals(c, target)
	if !ok || mu <= 0 || rPark <= 0 {
		return 0
	}
	relIncl := relInclination(nCraftHat, nTargetHat)
	vCirc := math.Sqrt(mu / rPark)
	return 2 * vCirc * math.Sin(relIncl/2)
}

// fusedIntraPrimaryDeparture builds the v0.12 combined plane-shift + Hohmann
// fused-Lambert transfer for an intra-primary target (ADR 0005), seeded off
// the analytic plan's phasing (waitTime via Departure.OffsetTime, tof via
// TransferDt). It propagates the craft analytically (Kepler — exact, no
// Verlet drift over a multi-orbit phasing wait) to the departure epoch and
// the target via ephemeris to the arrival epoch, both in the shared
// primary's frame, then solves a single-rev Lambert connecting them; the
// departure Δv carries eccentricity + raise + plane change as a BurnVector.
// Returns an error (caller falls back to the analytic seed) when the craft
// orbit isn't elliptic or the Lambert solve is degenerate.
//
// aimForCapture selects the arrival aim: false targets the target's centre
// (used for the dual-strategy Δv comparison — keeps the near-coplanar
// combined cost comparable to the split, ADR 0006 B), true offsets the aim
// so the natural perilune lands at the Capture Orbit radius, prograde, for
// the plan that's actually planted (ADR 0018). The offset barely shifts the
// departure Δv, so comparing on the centre cost still picks the right
// strategy; doing the offset only when planting stops it from flipping the
// selection to the (still-centre-aimed, colliding) split.
func (w *World) fusedIntraPrimaryDeparture(seed planner.TransferPlan, muShared float64, target bodies.CelestialBody, muTarget, rCapture float64, aimForCapture bool) (planner.TransferPlan, error) {
	c := w.ActiveCraft()
	waitTime := seed.Departure.OffsetTime
	tof := seed.TransferDt.Seconds()
	if tof <= 0 {
		return planner.TransferPlan{}, transferError("fused: non-positive transfer time")
	}
	depState, ok := physics.KeplerStep(OrbitState(c), muShared, waitTime.Seconds())
	if !ok {
		return planner.TransferPlan{}, transferError("fused: vessel parking orbit not elliptic")
	}
	primary := c.Primary
	arrEpoch := w.Clock.SimTime.Add(waitTime + seed.TransferDt)
	rArr := w.BodyPositionAt(target, arrEpoch).Sub(w.BodyPositionAt(primary, arrEpoch))
	vArr := w.bodyInertialVelocityAt(target, arrEpoch).Sub(w.bodyInertialVelocityAt(primary, arrEpoch))
	aim := rArr
	if aimForCapture {
		aim = w.captureAimPoint(depState, rArr, vArr, primary, target, muShared, muTarget, rCapture, waitTime, tof)
	}
	return planner.PlanIntraPrimaryFused(
		muShared, depState.R, depState.V, aim, vArr, tof,
		waitTime, primary.ID, muTarget, rCapture, target.ID)
}

// captureAimPoint returns the arrival aim point for the fused transfer: an
// in-plane offset from the target's centre (rArr) chosen so the natural
// moon-frame perilune lands at rCapture, on the prograde side (ADR 0018).
// It seeds the impact parameter analytically (b-plane relation) from the
// centre-aimed approach v∞, then re-solves the Lambert to the offset aim and
// measures the actual perilune, refining a few times (the offset perturbs
// v∞, so one shot is only approximate). Falls back to the centre (no worse
// than the pre-ADR-0018 behaviour) when the geometry is degenerate.
//
// Prograde side: with d̂ = v̂∞ × n̂_target, the approach angular momentum
// r_rel × v_rel ≈ (b·d̂) × v∞ = +b·v∞·n̂_target (since (v̂∞ × n̂) × v̂∞ = +n̂),
// i.e. aligned with the target's orbit normal — so this d̂ is the prograde-
// capture side. (The opposite, n̂ × v̂∞, gives the retrograde side.)
func (w *World) captureAimPoint(depState physics.StateVector, rArr, vArr orbital.Vec3, primary, target bodies.CelestialBody, muShared, muTarget, rCapture float64, waitTime time.Duration, tof float64) orbital.Vec3 {
	depClock := w.Clock.SimTime.Add(waitTime)
	// Centre-aimed solve to read the approach v∞ and its direction.
	_, v2, err := planner.LambertSolve(depState.R, rArr, tof, muShared, depState.R.Cross(depState.V).Z < 0)
	if err != nil {
		return rArr
	}
	vInfVec := v2.Sub(vArr)
	vInf := vInfVec.Norm()
	nTarget := rArr.Cross(vArr)
	if vInf == 0 || nTarget.Norm() == 0 {
		return rArr
	}
	dHat := vInfVec.Unit().Cross(nTarget.Unit()) // in-plane, ⊥ v∞, prograde side
	if dHat.Norm() == 0 {
		return rArr
	}
	dHat = dHat.Unit()
	// Analytic b-plane seed: perilune r_p ⇒ impact parameter b.
	b := rCapture * math.Sqrt(1+2*muTarget/(rCapture*vInf*vInf))
	aim := rArr.Add(dHat.Scale(b))
	for iter := 0; iter < 6; iter++ {
		peri, ok := w.aimPerilune(depState, aim, primary, target, muShared, depClock, tof)
		if !ok {
			// The offset skimmed past the SOI — pull it in and retry.
			b *= 0.5
			if b < 1 {
				return rArr
			}
			aim = rArr.Add(dHat.Scale(b))
			continue
		}
		if math.Abs(peri-rCapture) < 0.02*rCapture {
			break
		}
		// Perilune grows ~monotonically with b; proportional correction.
		b *= rCapture / peri
		if b <= 0 || math.IsNaN(b) || math.IsInf(b, 0) {
			return rArr
		}
		aim = rArr.Add(dHat.Scale(b))
	}
	return aim
}

// aimPerilune solves the fused departure to a candidate arrival aim point
// and returns the resulting moon-frame perilune radius (ok=false when the
// Lambert is degenerate or the arc misses the target's SOI). Shares
// scanTargetEncounter with the live readout and the capture-time refinement.
func (w *World) aimPerilune(depState physics.StateVector, aim orbital.Vec3, primary, target bodies.CelestialBody, muShared float64, depClock time.Time, tof float64) (float64, bool) {
	v1, _, err := planner.LambertSolve(depState.R, aim, tof, muShared, depState.R.Cross(depState.V).Z < 0)
	if err != nil {
		return 0, false
	}
	post := depState
	post.V = v1
	enc, ok := w.scanTargetEncounter(post, primary, target, depClock, tof*1.4)
	if !ok || !enc.EntersSOI {
		return 0, false
	}
	return enc.Dist, true
}

// refineCombinedCapture moves the fused (combined) transfer's capture burn
// from the nominal Lambert arrival epoch to the true perilune inside the
// target's SOI. The fused Lambert aims the craft at the target's centre at
// depOffset+tof, evaluated as a pure Kepler arc in the primary's frame —
// which ignores the target's gravity, so it places the capture tens of
// minutes late (the craft accelerates into the SOI and swings through
// perilune early). This finds the SOI-entry time (transferEncounterTimes,
// primary frame), rebases the entry state into the target's frame, and adds
// the analytic hyperbolic time-to-periapsis. A no-op (leaves the analytic
// epoch) when no encounter resolves or the entry geometry is past perilune.
func (w *World) refineCombinedCapture(plan *planner.TransferPlan, c *spacecraft.Spacecraft, muShared float64, target bodies.CelestialBody) {
	if plan.Departure.DV == 0 || plan.TransferDt <= 0 {
		return
	}
	depState, ok := physics.KeplerStep(OrbitState(c), muShared, plan.Departure.OffsetTime.Seconds())
	if !ok {
		return
	}
	post := depState
	post.V = depState.V.Add(plan.Departure.BurnDir.Scale(plan.Departure.DV))
	depClock := w.Clock.SimTime.Add(plan.Departure.OffsetTime)
	// Scan a little past the nominal tof — perilune sits before it, but
	// give the SOI-entry detector margin for phasing slop.
	tEntry, _, found := w.transferEncounterTimes(post, c.Primary, target, depClock, plan.TransferDt.Seconds()*1.4)
	if !found {
		return
	}
	stEntry, ok := physics.KeplerStep(post, muShared, tEntry)
	if !ok {
		return
	}
	entryClock := depClock.Add(time.Duration(tEntry * float64(time.Second)))
	_, tPeri, _, _, ok := w.targetPerilune(stEntry, c.Primary, target, entryClock)
	if !ok {
		return
	}
	plan.Arrival.OffsetTime = plan.Departure.OffsetTime + time.Duration((tEntry+tPeri)*float64(time.Second))
}

// targetPerilune reads the perilune of a craft state that has just crossed
// `target`'s SOI: it rebases the primary-frame state `stEntry` into the
// target's frame (subtracting the target's position and velocity relative
// to `primary` at `atClock`) and reads the resulting hyperbola. Returns the
// perilune radius (distance to the target's centre; a·(1−e) is positive for
// a<0, e>1) and the seconds from `atClock` to reach it. ok=false when the
// relative orbit isn't hyperbolic or perilune is already behind the craft.
// Shared by refineCombinedCapture and the live PredictedTargetApproach
// readout so both agree on where the encounter periapsis is.
// The returned periRel is the perilune position relative to the target's
// centre (rp along the periapsis direction, in the target-relative inertial
// frame), so a caller can place the Perilune marker at the true analytic
// closest approach rather than the nearest sampled arc point (ADR 0023 B).
// relEl is the full body-relative hyperbola — the same conic the marker rides
// — so a caller can also redraw the encounter arc analytically (ADR 0023 D).
func (w *World) targetPerilune(stEntry physics.StateVector, primary, target bodies.CelestialBody, atClock time.Time) (rp, tToPeri float64, periRel orbital.Vec3, relEl orbital.Elements, ok bool) {
	moonR := w.BodyPositionAt(target, atClock).Sub(w.BodyPositionAt(primary, atClock))
	moonV := w.bodyInertialVelocityAt(target, atClock).Sub(w.bodyInertialVelocityAt(primary, atClock))
	rel := orbital.Vec3State{R: stEntry.R.Sub(moonR), V: stEntry.V.Sub(moonV)}
	muTarget := target.GravitationalParameter()
	el := orbital.ElementsFromState(rel.R, rel.V, muTarget)
	if el.E <= 1 || el.A >= 0 {
		return 0, 0, orbital.Vec3{}, orbital.Elements{}, false
	}
	t, okp := orbital.TimeToPeriapsisHyperbolic(rel, muTarget)
	if !okp || t < 0 {
		return 0, 0, orbital.Vec3{}, orbital.Elements{}, false
	}
	rp = el.A * (1 - el.E)
	if dir, dok := orbital.PeriapsisDirection(rel.R, rel.V, muTarget); dok {
		periRel = dir.Scale(rp)
	}
	return rp, t, periRel, el, true
}

// TargetApproach summarises a craft's predicted closest approach to a body
// target. Dist is the distance to the target's centre (perilune radius when
// the trajectory enters the target's SOI, else the primary-frame miss
// distance); TCA is seconds from now to that approach; EntersSOI reports
// whether the path crosses the SOI (so a caller can show perilune altitude
// vs. a flyby miss).
type TargetApproach struct {
	Dist      float64
	TCA       float64
	EntersSOI bool
	// PeriluneRel is the analytic closest-approach point relative to the
	// target's centre (rp along the periapsis direction), in the
	// target-relative inertial frame. Set only when the SOI-entering
	// hyperbola resolved a periapsis direction; HasPeriluneRel gates it.
	PeriluneRel    orbital.Vec3
	HasPeriluneRel bool
	// RelEl is the full body-relative encounter conic (the hyperbola the
	// perilune rides), so a caller can redraw the SOI-pass arc analytically
	// from it rather than from the sparse integrated samples (ADR 0023 D).
	// Set alongside PeriluneRel; HasRelEl gates it.
	RelEl    orbital.Elements
	HasRelEl bool
}

// scanTargetEncounter walks the bound (elliptic) arc starting at `state`
// (in `primary`'s frame) for its closest approach to `target` over
// `horizon` seconds from `fromClock`. When the arc crosses the target's SOI
// it returns the analytic moon-frame perilune (radius + time); otherwise the
// primary-frame miss distance and its time. ok=false when the arc isn't
// propagable. The TCA it returns is relative to `fromClock`. Shares
// targetPerilune with the combined-capture refinement so the live readout
// and the planted capture agree on the encounter geometry.
func (w *World) scanTargetEncounter(state physics.StateVector, primary, target bodies.CelestialBody, fromClock time.Time, horizon float64) (TargetApproach, bool) {
	mu := primary.GravitationalParameter()
	soi := physics.SOIRadius(target, primary)
	const n = 600
	minD := math.Inf(1)
	var minTime float64
	tEntry := -1.0
	propagable := false
	for i := 0; i <= n; i++ {
		dt := horizon * float64(i) / float64(n)
		st, k := physics.KeplerStep(state, mu, dt)
		if !k {
			continue
		}
		propagable = true
		tt := fromClock.Add(time.Duration(dt * float64(time.Second)))
		rel := st.R.Sub(w.bodyPosRelTo(target, primary, tt))
		d := rel.Norm()
		if d < minD {
			minD = d
			minTime = dt
		}
		if tEntry < 0 && d < soi {
			tEntry = dt
		}
	}
	if !propagable {
		return TargetApproach{}, false
	}
	if tEntry >= 0 {
		if stEntry, k := physics.KeplerStep(state, mu, tEntry); k {
			entryClock := fromClock.Add(time.Duration(tEntry * float64(time.Second)))
			if rp, tPeri, periRel, relEl, okp := w.targetPerilune(stEntry, primary, target, entryClock); okp {
				return TargetApproach{Dist: rp, TCA: tEntry + tPeri, EntersSOI: true, PeriluneRel: periRel, HasPeriluneRel: periRel != (orbital.Vec3{}), RelEl: relEl, HasRelEl: true}, true
			}
		}
		// SOI entry but the relative hyperbola was degenerate — report the
		// primary-frame minimum, still flagged as an encounter.
		return TargetApproach{Dist: minD, TCA: minTime, EntersSOI: true}, true
	}
	return TargetApproach{Dist: minD, TCA: minTime, EntersSOI: false}, true
}

// PredictedTargetApproach returns the active craft's closest approach to its
// current body Target, so the TARGET chip can show where the projected orbit
// passes the target — updating live as the player hand-flies a correction.
//
// It scans two trajectories and prefers an actual SOI encounter (then the
// closest of those):
//
//   - The craft's CURRENT state forward over a horizon reaching past the
//     furthest planted node. This is the trajectory the player is actually
//     flying — and the load-bearing case, because once the departure burn
//     fires the approach coast is no longer a PredictedLegs leg (it's folded
//     into the propagation to the next node), so a legs-only scan goes blind
//     exactly during the coast.
//   - The post-burn legs still in the craft's primary frame, so a transfer
//     that's planted but not yet departed still previews its encounter.
//
// ok=false when there's no body target sharing the craft's primary or no
// propagable trajectory.
func (w *World) PredictedTargetApproach() (TargetApproach, bool) {
	c := w.ActiveCraft()
	if c == nil || w.Target.Kind != TargetBody {
		return TargetApproach{}, false
	}
	sys := w.System()
	if w.Target.BodyIdx <= 0 || w.Target.BodyIdx >= len(sys.Bodies) {
		return TargetApproach{}, false
	}
	target := sys.Bodies[w.Target.BodyIdx]
	if target.ParentID != c.Primary.ID {
		return TargetApproach{}, false
	}
	now := w.Clock.SimTime

	var cands []TargetApproach
	// Live current trajectory. Horizon reaches 20% past the furthest planted
	// node (the capture sits at perilune, so the encounter is within it),
	// else a few orbital periods when nothing is planted.
	horizon := 0.0
	for _, n := range c.Nodes {
		if dt := n.TriggerTime.Sub(now).Seconds(); dt > horizon {
			horizon = dt
		}
	}
	if horizon > 0 {
		horizon *= 1.2
	} else {
		period := orbitalPeriod(OrbitState(c), c.Primary.GravitationalParameter())
		if period <= 0 || math.IsNaN(period) || math.IsInf(period, 0) {
			return TargetApproach{}, false
		}
		horizon = 3 * period
	}
	if enc, ok := w.scanTargetEncounter(OrbitState(c), c.Primary, target, now, horizon); ok {
		cands = append(cands, enc)
	}
	// Planted-but-not-yet-departed plan: scan the post-burn legs so the
	// readout previews the encounter before the departure fires.
	for _, leg := range w.PredictedLegs() {
		if leg.Primary.ID != c.Primary.ID {
			continue
		}
		if enc, ok := w.scanTargetEncounter(leg.State, leg.Primary, target, leg.StartClock, leg.HorizonSecs); ok {
			enc.TCA += leg.StartClock.Sub(now).Seconds()
			cands = append(cands, enc)
		}
	}
	if len(cands) == 0 {
		return TargetApproach{}, false
	}
	best := cands[0]
	for _, a := range cands[1:] {
		// Prefer a real SOI encounter (the perilune) over a flyby miss; among
		// the same kind, the closer one.
		if (a.EntersSOI && !best.EntersSOI) || (a.EntersSOI == best.EntersSOI && a.Dist < best.Dist) {
			best = a
		}
	}
	return best, true
}

// primaryFrameAngle returns body b's angular position around its
// parent (radians, atan2 of position-vector y, x in the parent's
// frame), evaluated at the world's current sim time. Used by the
// phase-corrected intra-primary Hohmann to compute target lead
// angles.
func primaryFrameAngle(w *World, b bodies.CelestialBody) float64 {
	M := w.Calculator.CalculateMeanAnomaly(b, w.Clock.SimTime)
	E := orbital.SolveKepler(M, b.Eccentricity)
	nu := orbital.TrueAnomaly(E, b.Eccentricity)
	el := orbital.ElementsFromBody(b)
	rRel := orbital.PositionAtTrueAnomaly(el, nu)
	return math.Atan2(rRel.Y, rRel.X)
}

// bodyEphemeris returns an EphemerisFn closure for a body: heliocentric
// (r, v) evaluated at an arbitrary Unix-epoch timestamp.
//
// Recurses through the v0.5.0 hierarchy (v0.5.5 fix): a moon's
// heliocentric state = parent's heliocentric state + moon's state in
// the parent's frame. Velocity uses the parent's μ, not the system
// primary's. Pre-v0.5.5 this returned moon's parent-relative position
// as if it were heliocentric, breaking PorkchopGrid + PlanTransferAt
// for moon targets — Lambert solved from Earth_helio to ~origin and
// quoted nonsense Δv (porkchop displayed ~380 m/s, plant produced
// ~25 km/s, both wrong).
func (w *World) bodyEphemeris(b bodies.CelestialBody) planner.EphemerisFn {
	return func(epoch float64) (orbital.Vec3, orbital.Vec3) {
		return w.bodyHelioStateAt(b, epoch)
	}
}

// bodyHelioStateAt is the recursive worker behind bodyEphemeris.
// Returns (heliocentric position, heliocentric velocity) of body b
// at the given Unix epoch by recursively summing parent-relative
// state up the hierarchy.
func (w *World) bodyHelioStateAt(b bodies.CelestialBody, epoch float64) (orbital.Vec3, orbital.Vec3) {
	if b.SemimajorAxis == 0 {
		// System primary anchored at origin with zero velocity.
		return orbital.Vec3{}, orbital.Vec3{}
	}
	t := time.Unix(int64(epoch), 0)
	M := w.Calculator.CalculateMeanAnomaly(b, t)
	E := orbital.SolveKepler(M, b.Eccentricity)
	nu := orbital.TrueAnomaly(E, b.Eccentricity)
	el := orbital.ElementsFromBody(b)
	rRel := orbital.PositionAtTrueAnomaly(el, nu)

	sys := w.System()
	parent := sys.ParentOf(b)
	if parent == nil {
		parent = sys.Primary()
	}
	mu := parent.GravitationalParameter()
	vRel := orbital.VelocityAtTrueAnomaly(el, nu, mu)

	if b.ParentID == "" {
		return rRel, vRel
	}
	rParent, vParent := w.bodyHelioStateAt(*parent, epoch)
	return rParent.Add(rRel), vParent.Add(vRel)
}

// bodyParentRelativeState returns body b's position and velocity relative
// to its parent at sim time t — the moon-around-parent state the Moon
// Return planner (PlanMoonEscape, ADR 0013) needs to aim v∞ in the moon's
// orbital plane. Mirrors the per-body Keplerian math in bodyHelioStateAt
// without the recursive parent-frame sum.
func (w *World) bodyParentRelativeState(b bodies.CelestialBody, t time.Time) (orbital.Vec3, orbital.Vec3) {
	sys := w.System()
	parent := sys.ParentOf(b)
	if parent == nil {
		parent = sys.Primary()
	}
	M := w.Calculator.CalculateMeanAnomaly(b, t)
	E := orbital.SolveKepler(M, b.Eccentricity)
	nu := orbital.TrueAnomaly(E, b.Eccentricity)
	el := orbital.ElementsFromBody(b)
	r := orbital.PositionAtTrueAnomaly(el, nu)
	v := orbital.VelocityAtTrueAnomaly(el, nu, parent.GravitationalParameter())
	return r, v
}

// transferNodeToManeuver converts a planner.TransferNode into a
// sim.ManeuverNode, deriving a realistic burn duration from the
// craft's current mass + thrust + Isp via the rocket equation
// (spacecraft.BurnTimeForDV). Zero-thrust craft yield Duration = 0,
// preserving the legacy impulsive path.
//
// TriggerTime is set to the planner's intended firing moment — i.e.,
// the burn-CENTER per ManeuverNode's v0.5.14+ semantics. The
// integrator fires the burn at TriggerTime - Duration/2 (via
// ManeuverNode.BurnStart) so the burn is centered on TriggerTime; the
// HUD reads TriggerTime directly so the player sees the planned
// moment, not the implementation start.
//
// Callers that need BurnStart ≥ now (so the integrator doesn't have
// to fire a node retroactively) must pad the planner's OffsetTime by
// ≥ Duration/2 in advance — for the intra-primary path that's done
// via PlanIntraPrimaryHohmann's minLeadSeconds.
//
// v0.6.5: switched from constant-mass `Δv·m/F` to the rocket-equation
// form. Single source of truth — same call the maneuver planner UX
// uses — so player-input and auto-plant burns size identically.
func transferNodeToManeuver(tn planner.TransferNode, now time.Time, craft *spacecraft.Spacecraft) ManeuverNode {
	mode := spacecraft.BurnPrograde
	if tn.IsRetrograde {
		mode = spacecraft.BurnRetrograde
	}
	// v0.12.x: a fused-Lambert departure carries a full 3D Δv direction
	// (BurnDir) no prograde/retrograde flag can express — plant it as a
	// BurnVector node capturing the inertial unit direction.
	var burnDir orbital.Vec3
	if tn.BurnDir.Norm() > 0 {
		mode = spacecraft.BurnVector
		burnDir = tn.BurnDir.Unit()
	}
	return ManeuverNode{
		TriggerTime: now.Add(tn.OffsetTime),
		Mode:        mode,
		DV:          tn.DV,
		Duration:    craft.BurnTimeForDV(tn.DV),
		PrimaryID:   tn.PrimaryID,
		BurnDirUnit: burnDir,
	}
}

var (
	errInvalidTransferTarget = transferError("invalid transfer target body")
	errNoCraftForTransfer    = transferError("no vessel to plan transfer for")
	// errDepartureBurnShort: the finite departure burn cannot deliver the
	// aimed apoapsis (the solver's best delta-v is still off by more than
	// refineMissLimit). Facts only; no remedy text.
	errDepartureBurnShort    = transferError("departure burn does not reach the aimed apoapsis")
	errNoRefineTarget        = transferError("no pending transfer to refine")
	errSamePrimaryUseHohmann = transferError("target shares vessel's primary — use [H] auto-Hohmann instead of porkchop")

	// errPlaneMatchDegenerateTarget: PlanVesselPlaneMatch (ADR 0045 S4,
	// #397) can't derive a target plane from a degenerate relative
	// state (rT × vT == 0 — the target sits exactly radial from, or
	// coincident with, the active craft). Distinct from
	// planner.ErrInclinationNoOp, which means the two planes ARE
	// well-defined and already coincide.
	errPlaneMatchDegenerateTarget = transferError("target's relative orbit is degenerate — no plane to match")

	// PlanCircularizeAtApoapsis errors. Exported so app.go's status
	// flash can switch on them with errors.Is. v0.9.4+.
	ErrNoCraftForCircularize      = transferError("circularize: no active vessel")
	ErrCircularizeBelowAtmosphere = transferError("circularize: apoapsis below atmosphere — keep climbing")
	ErrCircularizeBadOrbit        = transferError("circularize: hyperbolic / degenerate orbit")
	ErrCircularizeBelowGround     = transferError("circularize: low point below the ground")
	ErrCircularizeRound           = transferError("circularize: already round")
)

type transferError string

// OtherPlanetsMoonError is PlanTransfer's refusal for a target that is a
// moon of a planet other than the one the vessel orbits (#610).
type OtherPlanetsMoonError struct{ Moon, Planet string }

func (e *OtherPlanetsMoonError) Error() string {
	return "H plans to a planet or a moon of your own planet; target " + e.Planet + " first"
}

func (e transferError) Error() string { return string(e) }

// ClearNodes wipes every pending node from the active craft and stops a
// planted burn that is already firing (#588 lead 1): the node list and the
// engine must agree, so "clear all" leaves nothing of the cleared plan
// still burning. Returns the burn it stopped, nil when none was firing.
// v0.8.1+: per-active-craft (was global pre-v0.8.1).
func (w *World) ClearNodes() *ActiveBurn {
	c := w.ActiveCraft()
	if c == nil {
		return nil
	}
	if !w.canCommand(c) { // ADR 0027: editing the flight plan is a command (matches DeleteNode)
		return nil
	}
	c.Nodes = nil
	return w.stopFiringBurn(c)
}

// stopFiringBurn ends c's planted (node) burn: engine off, the burn gone,
// a rendezvous plan whose burn it was withdrawn (same as a throttle-zero
// abort). The player's Throttle setting is a standing order and stays as
// it was; a manual burn is not a planted burn and is not touched.
func (w *World) stopFiringBurn(c *spacecraft.Spacecraft) *ActiveBurn {
	ab := c.ActiveBurn
	if ab == nil {
		return nil
	}
	if c.RendezvousPlan != nil && c.RendezvousPlan.BurnActive {
		w.withdrawRendezvousPlan(c)
	}
	c.ActiveBurn = nil
	return ab
}

// DeleteNode removes the node at idx from the active craft's plan.
// Out-of-range idx is a no-op (callers may pass -1 to indicate
// "no edit target"). v0.8.6+ — paired with the maneuver form's
// per-node delete action that replaces the v0.8.5-and-earlier
// "wipe everything via N" keybinding. Deleting the last row of the plan
// stops a burn that is already firing, like ClearNodes (#588 lead 1);
// the stopped burn is returned, nil otherwise.
func (w *World) DeleteNode(idx int) *ActiveBurn {
	c := w.ActiveCraft()
	if c == nil {
		return nil
	}
	if idx < 0 || idx >= len(c.Nodes) {
		return nil
	}
	if !w.canCommand(c) { // ADR 0027: editing the flight plan is a command
		return nil
	}
	c.Nodes = append(c.Nodes[:idx], c.Nodes[idx+1:]...)
	w.recordRowFor(c, fmt.Sprintf("node deleted: %d, %d left", idx+1, len(c.Nodes)))
	if len(c.Nodes) == 0 {
		return w.stopFiringBurn(c)
	}
	return nil
}

// GhostAbsentGrace is the wall-clock tolerance a ghost ref gets before the
// sim gives up on its owner being absent from the session roster: the
// SAME value for a due ghost-ref node here (executeDueNodesFor) and for
// the world's active target lock in reportingModel's watchdog
// (internal/serve/reporting.go, which references this constant so the two
// can't drift). #294.
const GhostAbsentGrace = 45 * time.Second

// executeDueNodes fires every craft's due nodes onto themselves.
// Called from Tick after sim-time advances. Each craft's nodes are
// independent — a planted burn fires on the craft it was planted
// for, regardless of which craft the player is currently flying.
// v0.8.1+.
func (w *World) executeDueNodes() {
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		w.executeDueNodesFor(c)
		w.tickLandingAutopilot(c) // ADR 0067: every vessel, active or not
		w.tickAscent(c)           // ADR 0081: every vessel, active or not
	}
}

// executeDueNodesFor fires the given craft's due nodes onto itself.
// Impulsive nodes (Duration==0) apply their Δv inline; finite nodes
// start the craft's ActiveBurn. Both popped from the craft's own
// Nodes slice. v0.8.1+.
//
// #294 review finding 2: a due target-relative node whose bound target
// doesn't resolve used to always `break` — correct for a ghost ref that
// might still re-latch (pending-resolvable), but wrong for a LOCAL
// target craft removed from the slate for good (end-flight): that ref
// can never come back, yet the unconditional break wedged the rest of
// the queue behind an every-tick refusal flash forever. This walks the
// queue with an explicit filter instead of the old fired-prefix count,
// so a never-resolvable node can be dropped in place — freeing the
// nodes behind it to fire this same tick — while a pending-resolvable
// one still holds the queue exactly as before.
//
// #294 review round 3 sharpened both branches further:
//
//   - Finding F: a LOCAL ref used to treat ANY resolve failure as
//     permanent, but nodeTargetRelState's own doc names a transient
//     case — the target craft alive but briefly on a different primary
//     mid-SOI-transfer. Existence (craftByID) and resolvability
//     (nodeTargetRelState) are checked separately now: still-in-the-
//     slate holds like a pending stall, gone-from-the-slate cancels.
//   - Finding E: a GHOST ref used to hold forever with no give-up
//     outside reconcileTargetLock's watchdog (internal/serve/
//     reporting.go), which only ever tracks the world's ACTIVE
//     target — a node bound to some OTHER ghost, or evaluated with no
//     hosting session at all (a dock ledger Parcel, a standalone save),
//     never got a give-up any other way. A simple fire-time presence
//     rule (World.sessionKnowsOwner) subsumes that dependency: no
//     session, or the owner isn't part of this one, cancels; owner
//     present holds, same as before.
func (w *World) executeDueNodesFor(c *spacecraft.Spacecraft) {
	kept := c.Nodes[:0]
	held := false
	// idx is this node's true 0-based ordinal in the ORIGINAL c.Nodes
	// slice — used by the BurnFiredEvent stash below (review finding 2).
	// len(kept) undercounts whenever an earlier node in this same call
	// fired IMPULSIVELY: an impulsive fire is never appended to kept
	// either (same as a finite fire), so it silently vanished from a
	// len(kept)-derived count too. idx is safe to read here even though
	// kept shares c.Nodes' backing array and mutates it in place: a
	// filter-in-place only ever writes to indices < the current read
	// cursor (len(kept) <= idx always), so arr[idx] itself is never
	// touched by an earlier iteration's compaction before this line reads
	// it via range.
	for idx, n := range c.Nodes {
		if held {
			kept = append(kept, n)
			continue
		}
		if !n.IsResolved() {
			held = true
			kept = append(kept, n)
			continue
		}
		if n.BurnStart().After(w.Clock.SimTime) {
			held = true
			kept = append(kept, n)
			continue
		}
		// A finite burn occupies the craft exclusively: only one
		// ActiveBurn can integrate at a time. If one is already in
		// flight — started earlier this same tick, or carried over
		// from a prior tick — stop dispatching and leave the remaining
		// due nodes queued so the next one fires after this burn ends.
		// Without this, a second finite node coming due in the same
		// tick would overwrite c.ActiveBurn and its Δv would be popped
		// and silently dropped (GH #88).
		if c.ActiveBurn != nil {
			held = true
			kept = append(kept, n)
			continue
		}
		// v0.9.3+: resolve target snapshot for target-relative nodes
		// at fire time. Bound via n.TargetCraftID (captured at plant,
		// ADR 0012), not the current World.Target — a target switch or
		// slate shift between plant and fire doesn't retarget the burn.
		var rT, vT orbital.Vec3
		if n.IsTargetRelative() {
			// v0.28 S4: resolves a local craft ref or a remote ghost ref
			// (owner + remote id) against the ghost slate.
			var ok bool
			rT, vT, ok = w.nodeTargetRelState(n.TargetGhostOwner, n.TargetCraftID, c.Primary)
			if !ok {
				// #294 review finding 5 / finding 2: a target-relative node
				// whose bound target doesn't resolve at fire time must
				// refuse to fire, not burn against nodeTargetRelState's
				// zero-value fallback (DirectionUnitTarget's BurnTarget/
				// AntiTarget cases degrade that to a direction aimed at, or
				// away from, the primary's centre — a real Δv expenditure
				// in a bogus direction, not a display glitch).
				if n.TargetGhostOwner == "" {
					// Local craft ref (finding F): distinguish EXISTENCE
					// from RESOLVABILITY. A target craft still in the
					// slate but on a different primary right now — mid-
					// SOI-transfer, the exact case nodeTargetRelState's
					// own doc names — is a transient stall, not a
					// permanent loss: hold it exactly like an ordinary
					// pending stall, and it may resolve on a later tick
					// once both craft share a primary again.
					if _, _, stillExists := w.craftByID(n.TargetCraftID); stillExists {
						if !n.RefusalNoticed {
							w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{When: w.Clock.SimTime, CraftName: c.Name}
							n.RefusalNoticed = true
						}
						held = true
						kept = append(kept, n)
						continue
					}
					// Gone from the slate for good (end-flight): that ref
					// can never come back — drop this ONE node, notice
					// once, and keep dispatching the rest of the queue
					// instead of wedging everything behind a burn that
					// will never fire.
					//
					// #294 second-round review finding 5: this stamp must
					// be UNCONDITIONAL, not gated behind !n.RefusalNoticed.
					// A node that held earlier (the transient different-
					// primary stall above, which DOES set RefusalNoticed to
					// mute its own every-tick flash) already carries the
					// flag by the time it reaches a cancel — gating the
					// cancel notice on the same flag silently swallowed it,
					// so the node vanished from the queue with no HUD flash
					// at all. Cancellation is a one-time terminal event for
					// this node (it's dropped right after), so there is no
					// "once per stall" concern to protect here the way the
					// hold branches have.
					w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{
						When: w.Clock.SimTime, CraftName: c.Name, Cancelled: true,
					}
					continue // dropped — not appended to kept
				}
				// Ghost ref, not (yet) resolved (finding E): give up right
				// here when there is no session at all — reconcileTargetLock's
				// watchdog can never reach this node (it only ever tracks the
				// world's ACTIVE target), and with no session nothing will
				// ever populate a roster for it to wait on (solo play, or a
				// craft evaluated outside any hosting session, e.g. a dock
				// ledger Parcel), so waiting here would just wedge the queue
				// forever.
				if w.Session == nil {
					// Unconditional stamp — see finding 5's note above; a
					// node held earlier under a live session (RefusalNoticed
					// already true) must not go silent just because the
					// session it was waiting on is now gone entirely.
					w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{
						When: w.Clock.SimTime, CraftName: c.Name, Cancelled: true,
					}
					continue // dropped — not appended to kept
				}
				// #294 second-round review finding 1: in a session, but this
				// owner isn't (yet) a roster member. Most often the shape of
				// THIS player's own session reconnecting — a guest's first
				// tick after connect used to race sessionKnowsOwner against
				// refreshSession priming w.Session (now fixed at attach, see
				// withReporting in internal/serve/reporting.go) — or a
				// roster snapshot momentarily lagging a restart. Give the
				// SAME wall-clock tolerance reconcileTargetLock's watchdog
				// gives the world's ACTIVE target before it gives up: an
				// owner mid-reconnect must not cost a planted node.
				if !w.sessionKnowsOwner(n.TargetGhostOwner) {
					now := time.Now()
					if n.GhostAbsentSince.IsZero() {
						n.GhostAbsentSince = now
					}
					if now.Sub(n.GhostAbsentSince) < GhostAbsentGrace {
						if !n.RefusalNoticed {
							w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{When: w.Clock.SimTime, CraftName: c.Name}
							n.RefusalNoticed = true
						}
						held = true
						kept = append(kept, n)
						continue
					}
					// Unconditional stamp (finding 5): this node has almost
					// certainly held at least once already (RefusalNoticed
					// set by the branch just above, every tick within
					// grace) — gating the cancel on that same flag would
					// silently drop the node the instant grace expired,
					// with no notice at all.
					w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{
						When: w.Clock.SimTime, CraftName: c.Name, Cancelled: true,
					}
					continue // dropped — not appended to kept
				}
				// Owner present: an ordinary pending-resolvable ghost (landed,
				// viewing a different system, hasn't reported yet) gets the
				// tolerance it always had — hold silently, and clear any
				// absence timer left over from an earlier stretch of the
				// owner being away from the roster.
				n.GhostAbsentSince = time.Time{}
				if !n.RefusalNoticed {
					w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{When: w.Clock.SimTime, CraftName: c.Name}
					n.RefusalNoticed = true
				}
				held = true
				kept = append(kept, n)
				continue
			}
		}
		// Audit 18: no thrust or Isp (the same c.Thrust/c.Isp the burn path
		// reads, synced from the lit set) means no burn. Refuse and flash it
		// here, rather than letting capImpulsiveDV silently grant nothing.
		if c.Thrust <= 0 || c.Isp <= 0 {
			w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{
				When: w.Clock.SimTime, CraftName: c.Name, Cancelled: true, NoEngine: true,
			}
			continue // dropped — not appended to kept
		}
		// #702: a burn with a normal or radial part holds the inertial
		// direction it has at ignition, resolved once here in the frame it
		// was planned in (#701).
		burnDir := n.BurnDirUnit
		if spacecraft.HoldsInertialDirection(n.Mode) {
			burnDir = w.heldIgnitionDir(c, n)
		}
		if n.Duration == 0 {
			// A BurnPlaneChange or BurnVector node degrades to impulsive
			// only when BurnTimeForDV returned 0 (Δv past the fuel budget
			// / no engine) — both carry a direction that can't be decoded
			// from the BurnMode alone, so resolve via NodeBurnDirection.
			if n.Mode == spacecraft.BurnPlaneChange || n.Mode == spacecraft.BurnVector {
				dir := burnDir
				if n.Mode == spacecraft.BurnPlaneChange {
					dir = w.heldIgnitionDir(c, n)
				}
				c.ApplyImpulsiveDir(dir, n.DV)
			} else if spacecraft.HoldsInertialDirection(n.Mode) {
				c.ApplyImpulsiveDir(burnDir, n.DV)
			} else {
				c.ApplyImpulsiveWithTarget(n.Mode, n.DV, rT, vT)
			}
		} else {
			c.ActiveBurn = &ActiveBurn{
				Mode:             n.Mode,
				DVRemaining:      n.DV,
				EndTime:          n.BurnEnd(),
				PrimaryID:        n.PrimaryID,
				Throttle:         n.EffectiveThrottle(),
				Engine:           n.Engine,
				TargetCraftID:    n.TargetCraftID,
				TargetGhostOwner: n.TargetGhostOwner, // v0.28 S4: carry the ghost ref onto the running burn
				PlaneChangeRad:   n.PlaneChangeRad,
				BurnDirUnit:      burnDir,
				PlannedDV:        n.DV,
				NodeIndex:        idx,
				EndPeriodSec:     n.EndPeriodSec,
			}
			if n.EndPeriodSec > 0 {
				// The period ends this burn, not the clock: the window is only
				// the backstop for a nose that never comes round.
				c.ActiveBurn.EndTime = n.BurnEnd().Add(n.Duration + spacingBurnSlack)
			}
			startRow := "burn start: node %d, Δv %s"
			switch n.AdvisoryKey {
			case AdvisoryKeyEntry:
				startRow = "entry burn start: node %d, Δv %s"
			case AdvisoryKeyCorrection:
				startRow = "correction burn start: node %d, Δv %s"
			}
			w.recordRowFor(c, fmt.Sprintf(startRow, idx+1, recorder.Grouped(n.DV)))
			// ADR 0048 / decision 4: burn state was otherwise invisible — a
			// node fired and finished in total silence. Appended, not
			// assigned (review finding 1): executeDueNodes walks every
			// craft's own queue in the same tick, so two crafts igniting
			// this tick must both survive to app.go rather than the second
			// overwriting the first's single stashed pointer.
			w.PendingBurnFiredEvents = append(w.PendingBurnFiredEvents, BurnFiredEvent{
				When:      w.Clock.SimTime,
				CraftName: c.Name,
				NodeIndex: idx,
				DV:        n.DV,
			})
		}
		// v0.9.2+: planted-burn ignition releases a Landed craft.
		// Symmetric with StartManualBurn; not strictly common
		// (planting on a launchpad is an unusual workflow) but
		// covers the case so a "planted node fires while the
		// craft is parked" scenario doesn't strand the integrator.
		// v0.11.4+ (ADR 0004): clear OnPad here too so a post-flight
		// soft-landing doesn't trip the ViewLaunch auto-route.
		w.noteRendezvousNodeFired(c, n)
		// #734: a finite node on a craft that cannot yet lift stays seated and
		// burning (integrateOneCraft releases it), as a manual burn does.
		if c.ActiveBurn == nil || w.canLiftOff(c) {
			w.leavePad(c)
		}
		// fired — not appended to kept.
	}
	c.Nodes = kept
}

// CancelGhostNodeRefs cancels every planted node — and aborts any
// craft's in-flight ActiveBurn — matching (owner, craftID), across
// every craft in the slate. Called by reportingModel.reconcileTargetLock
// (internal/serve/reporting.go) the moment its give-up countdown gives
// up on Craft.Target pointing at this same ref: the watchdog only ever
// cleared Craft.Target itself, leaving a planted node's or the active
// burn's own copy of the ref dangling — executeDueNodesFor would keep
// re-finding a matching due node unresolved forever, wedging the rest
// of the queue behind an endless refusal flash that not even
// retargeting to someone else could clear (that only reset the
// WATCHDOG's tracked ref, never the node's).
//
// A matching NODE is dropped from the queue outright — same shape as
// executeDueNodesFor's own never-resolvable-local-ref branch, just
// applied proactively instead of waiting for the node to come due.
//
// #294 review round 3 (finding D): a matching ActiveBurn used to have
// only its ref stripped (owner="", craftID=0), keeping the burn "alive"
// so its committed Δv wasn't discarded. That backfired: with the ref
// gone, nodeTargetRelState refuses unconditionally for craftID==0 (it
// can't tell "no target" from "target just cancelled"), so
// activeBurnTargetReady never returns true again — the burn holds
// forever, its EndTime pushed out every tick, burnExhausted never fires,
// SetThrottle(0) can't abort it (only fuel exhaustion can), and the
// stuck ActiveBurn wedges canKeplerStep's per-craft gate for the rest of
// the session (warp stays clamped ≤10×). The target really is gone —
// the give-up countdown just ran its full grace window — so there is no
// later resolve to wait for. Abort the burn outright instead: tear it
// down cleanly, same as any other "this can never fire" case, and let
// the one-time notice say so. The remaining Δv is forfeit, same as a
// player-initiated StopManualBurn mid-flight.
//
// Stamps LastNodeTargetRefusal once for the whole call (not once per
// matching node/burn) so a give-up that touches several queued nodes
// still produces a single notice.
func (w *World) CancelGhostNodeRefs(owner string, craftID uint64) {
	if owner == "" || craftID == 0 {
		return
	}
	w.cancelGhostRefsMatching(func(o string, id uint64) bool { return o == owner && id == craftID })
}

// CancelAllGhostRefs cancels every planted node bound to ANY ghost
// (TargetGhostOwner != "") — and aborts any craft's in-flight ghost-
// ref ActiveBurn — across every craft in the slate, regardless of
// which peer they name. #294 second-round review finding 3(ii): called
// by reportingModel.stopHosting (internal/serve/reporting.go) the
// moment a hosting session ends. Unlike CancelGhostNodeRefs (one
// specific ref, called mid-session once its own give-up grace
// expires), leaving the session entirely means NO ghost ref can ever
// resolve again — there is no roster left to wait on, no watchdog left
// running, nothing to re-latch to. Left alone, a ghost-bound
// ActiveBurn would hold forever (activeBurnTargetReady never
// re-resolves outside a session), wedging the craft's warp clamp for
// good; a queued ghost-ref node would sit refused every tick it came
// due. Same shape as executeDueNodesFor's own no-session branch, just
// applied proactively to every ref at once instead of waiting for each
// node to come due.
//
// Stamps LastNodeTargetRefusal once for the whole call (not once per
// matching node/burn) so leaving with several ghost refs outstanding
// still produces a single notice.
func (w *World) CancelAllGhostRefs() {
	w.cancelGhostRefsMatching(func(o string, _ uint64) bool { return o != "" })
}

// cancelGhostRefsMatching is the shared body of CancelGhostNodeRefs and
// CancelAllGhostRefs. What happens to a matching ref depends on whether
// the burn actually NEEDS the target:
//   - a target-relative-MODE node (BurnTarget* — its direction is
//     meaningless without the target state) is dropped outright, and an
//     in-flight target-relative ActiveBurn is aborted; one cancellation
//     notice per call.
//   - a node/burn whose MODE is not target-relative (prograde, radial, …)
//     merely CARRIED the binding — the maneuver form stamps it on every
//     mode while a craft/ghost is targeted so an edited advisory keeps its
//     identity, and PlanRendezvousNudge binds every axis — and its burn is
//     unaffected by the target vanishing. It keeps the node/burn and only
//     strips the now-meaningless ref, silently: dropping it would delete
//     a planted circularize the player made while merely LOOKING at a peer.
func (w *World) cancelGhostRefsMatching(match func(owner string, craftID uint64) bool) {
	stamped := false
	notice := func(craftName string) {
		if stamped {
			return
		}
		w.LastNodeTargetRefusal = &NodeTargetRefusalEvent{
			When: w.Clock.SimTime, CraftName: craftName, Cancelled: true,
		}
		stamped = true
	}
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		kept := c.Nodes[:0]
		for _, n := range c.Nodes {
			if n.TargetGhostOwner != "" && match(n.TargetGhostOwner, n.TargetCraftID) {
				if n.IsTargetRelative() {
					notice(c.Name)
					continue // dropped outright
				}
				n.TargetGhostOwner, n.TargetCraftID = "", 0
			}
			kept = append(kept, n)
		}
		c.Nodes = kept
		if ab := c.ActiveBurn; ab != nil && ab.TargetGhostOwner != "" && match(ab.TargetGhostOwner, ab.TargetCraftID) {
			if spacecraft.IsTargetRelativeMode(ab.Mode) {
				c.ActiveBurn = nil
				notice(c.Name)
			} else {
				ab.TargetGhostOwner, ab.TargetCraftID = "", 0
			}
		}
	}
}

// nodeLeadSlack pads the computed lead time so a commanded direction
// that drifts during the lead window (e.g. prograde rotating in a low
// orbit) still converges before ignition. 1.25 = 25% slack. v0.10.0+.
const nodeLeadSlack = 1.25

// heldIgnitionDir is the inertial direction a normal/radial/plane-change
// node holds for its whole burn (#702): NodeBurnDirection at the
// ignition state, taken in the frame the node was planned in (#701). A node
// planned in Earth's frame that ignites after the vessel has crossed into
// the Moon's SOI resolves its direction from the Earth-relative state, the
// frame the planner and the chained readouts used (computePlanChain rebases
// the same way), instead of rotating the Moon-relative velocity, which is
// a different burn. The frame only decides the direction; the Δv is an
// inertial vector and lands on the vessel unchanged. When the planned
// frame is not reachable from where the vessel is (a capture node planted
// in a body the path has not entered) the current frame is used, as before.
func (w *World) heldIgnitionDir(c *spacecraft.Spacecraft, n spacecraft.ManeuverNode) orbital.Vec3 {
	st, primary := w.stateInPlannedFrame(OrbitState(c), c.Primary, n.PrimaryID, w.Clock.SimTime)
	if dt := n.TriggerTime.Sub(w.Clock.SimTime).Seconds(); dt != 0 {
		if at, ok := physics.KeplerStep(st, primary.GravitationalParameter(), dt); ok {
			st = at
		}
	}
	return spacecraft.NodeBurnDirection(n, st.R, st.V)
}

// stateInPlannedFrame rebases state (relative to primary) onto the body
// named plannedID at clock, only when frameReached says the path is there
// (a node's own frame, or an ancestor of the frame the vessel is in).
// Otherwise state is returned unchanged with the frame it is in.
func (w *World) stateInPlannedFrame(state physics.StateVector, primary bodies.CelestialBody, plannedID string, clock time.Time) (physics.StateVector, bodies.CelestialBody) {
	if plannedID == "" || plannedID == primary.ID {
		return state, primary
	}
	target, ok := bodies.LookupByID(w.Systems, plannedID)
	if !ok || !w.frameReached(state, primary, target, clock) {
		return state, primary
	}
	oldInertial := w.BodyPositionAt(primary, clock)
	newInertial := w.BodyPositionAt(target, clock)
	vOld := w.bodyInertialVelocityAt(primary, clock)
	vNew := w.bodyInertialVelocityAt(target, clock)
	return physics.Rebase(state, oldInertial, newInertial, vOld.Sub(vNew)), target
}

// nodeLeadActive reports the upcoming node's ignition direction when
// the craft should already be slewing toward it — i.e. BurnStart is
// within nodeLeadSlack·angle/SlewRate sim-seconds of now. This is the
// lead-compensation that keeps planted-node Δv accurate under rate-
// limited attitude: the craft auto-orients ahead of T0 so it is
// converged at ignition (the node's Δv math + IsResolved/BurnStart
// gating in executeDueNodesFor are untouched — only attitude timing
// changes). Only the next-to-fire (first) node matters; nodes are
// sorted trigger-ascending with unresolved at the end.
//
// v0.10.0+.
func (w *World) nodeLeadActive(c *spacecraft.Spacecraft) (orbital.Vec3, bool) {
	if len(c.Nodes) == 0 {
		return orbital.Vec3{}, false
	}
	n := c.Nodes[0]
	if !n.IsResolved() {
		return orbital.Vec3{}, false
	}
	// Node's commanded ignition direction, evaluated against current
	// state + the target bound at plant (mirrors executeDueNodesFor).
	var rT, vT orbital.Vec3
	if n.IsTargetRelative() {
		// v0.28 S4: local craft ref or remote ghost ref (via ghost slate).
		ok := false
		rT, vT, ok = w.nodeTargetRelState(n.TargetGhostOwner, n.TargetCraftID, c.Primary)
		// #294 review finding 5 (same shape as the navball marker guard
		// below): an unresolved target-relative node has no direction to
		// lead-compensate toward. rT=vT=0 doesn't necessarily give
		// BurnDirectionForBurn a zero-norm result (BurnTarget's
		// unit(0 − rA) is a perfectly valid-looking unit vector aimed at
		// the primary's centre) — the dir.Norm()==0 check below can't
		// catch it, so check ok explicitly rather than let the craft
		// pre-emptively slew its nose toward the planet ahead of a burn
		// that (per executeDueNodesFor) will refuse to fire anyway.
		if !ok {
			return orbital.Vec3{}, false
		}
	}
	dir := c.BurnDirectionPlantedAtt(n.Mode, rT, vT, orbital.Vec3{}, n.PlaneChangeRad, n.BurnDirUnit) // no trims: the burn flies untrimmed (#1037)
	if spacecraft.HoldsInertialDirection(n.Mode) {
		dir = w.heldIgnitionDir(c, n)
	}
	if dir.Norm() == 0 {
		return orbital.Vec3{}, false
	}
	cosA := c.CurrentAttitudeDir.Unit().Dot(dir.Unit())
	if cosA > 1 {
		cosA = 1
	} else if cosA < -1 {
		cosA = -1
	}
	ang := math.Acos(cosA)
	leadSecs := nodeLeadSlack * ang / c.SlewRateRad()
	leadWindowStart := n.BurnStart().Add(-time.Duration(leadSecs * float64(time.Second)))
	if w.Clock.SimTime.Before(leadWindowStart) {
		return orbital.Vec3{}, false // not yet in the lead window
	}
	return dir, true
}

// NodeInertialPosition returns the inertial (system-primary-centered)
// position where the node will fire. Forward-integrates the craft state
// from now to the node's trigger time using SOI-aware Verlet sub-
// stepping, then adds the OWNING primary's inertial position — the
// frame may differ from the craft's current primary if the trajectory
// crossed an SOI boundary.
//
// Returns zero Vec3 if the craft is nil or the node is already past-due.
func (w *World) NodeInertialPosition(n ManeuverNode) orbital.Vec3 {
	if w.ActiveCraft() == nil {
		return orbital.Vec3{}
	}
	r, primary := w.NodePrimaryRelativePosition(n)
	return w.BodyPosition(primary).Add(r)
}

// NodePrimaryRelativePosition is the burn point relative to the body that
// owns it at trigger time, plus that body. Constant while the orbit is
// Keplerian, so a cache can hold it and add the body's live position at
// draw time (#911). Zero values when there is no active craft.
func (w *World) NodePrimaryRelativePosition(n ManeuverNode) (orbital.Vec3, bodies.CelestialBody) {
	c := w.ActiveCraft()
	if c == nil {
		return orbital.Vec3{}, bodies.CelestialBody{}
	}
	dt := n.TriggerTime.Sub(w.Clock.SimTime).Seconds()
	if dt <= 0 {
		return OrbitState(c).R, c.Primary
	}
	state, primary := w.propagateCraftWithPrimary(dt)
	return state.R, primary
}

// PostBurnState returns the craft's primary-relative state vector
// immediately after the given node would fire, plus the ID of the
// primary that frame is relative to. Forward-integrates SOI-aware to
// the trigger time, then applies the Δv in the node's direction mode.
// The PrimaryID return lets callers (OrbitView post-burn preview)
// correctly translate state.R into inertial coords when the burn fires
// in a frame other than the craft's home primary — critical for the
// v0.3.1 auto-plant arrival node, which fires heliocentrically (or in
// the destination SOI) by construction.
func (w *World) PostBurnState(n ManeuverNode) (physics.StateVector, string) {
	if w.ActiveCraft() == nil {
		return physics.StateVector{}, ""
	}
	dt := n.TriggerTime.Sub(w.Clock.SimTime).Seconds()
	var state physics.StateVector
	var primaryID string
	primary := w.ActiveCraft().Primary
	if dt <= 0 {
		state = OrbitState(w.ActiveCraft())
	} else {
		state, primary = w.propagateCraftWithPrimary(dt)
	}
	primaryID = primary.ID
	dir := spacecraft.NodeBurnDirection(n, state.R, state.V)
	if dir.Norm() == 0 || n.DV == 0 {
		return state, primaryID
	}
	return w.nodeBurnState(state, primary, n, dir), primaryID
}

// postBurnStateWithTarget is PostBurnState extended with the target's
// relative state at the node's trigger time, so a target-relative node
// (BurnTargetPrograde / BurnTargetRetrograde, the axes K's rendezvous
// advisory can pick — planner/rendezvous_recommend.go ~349,
// axisLabelToBurnMode in rendezvous.go) resolves a real burn direction
// instead of silently applying zero Δv.
//
// PostBurnState alone can't do this: it resolves direction via
// spacecraft.NodeBurnDirection, which falls through to DirectionUnit for
// every mode it doesn't special-case — and DirectionUnit returns the
// zero vector for the four target-relative modes (thrust.go ~287-290),
// since they need target state DirectionUnit doesn't have. Without a
// target snapshot, a target-relative planted node used to commit as an
// unburned coast (PR #392 review, finding 1).
//
// Callers pass rT, vT already resolved in the SAME frame and at the SAME
// instant as the returned state — rendezvousCommitFromPlantedNode Kepler-
// propagates the target's current relative state forward by the node's
// own dt before calling this, so both sides of the direction resolution
// (state.R/V from propagateCraftWithPrimary, rT/vT from KeplerStep) are
// evaluated at the node's TriggerTime.
//
// ok=false when the active craft is nil, or when the node is
// target-relative and the resolved direction is degenerate (identical
// relative velocity for Target Prograde/Retrograde, identical relative
// position for Target/AntiTarget — DirectionUnitTarget's own zero-vector
// convention). That is "the direction cannot be resolved", not "no burn
// needed" — callers must treat ok=false as a reason to skip this course
// entirely rather than commit to an unburned one.
func (w *World) postBurnStateWithTarget(n ManeuverNode, rT, vT orbital.Vec3) (physics.StateVector, string, bool) {
	if w.ActiveCraft() == nil {
		return physics.StateVector{}, "", false
	}
	dt := n.TriggerTime.Sub(w.Clock.SimTime).Seconds()
	var state physics.StateVector
	var primaryID string
	primary := w.ActiveCraft().Primary
	if dt <= 0 {
		state = OrbitState(w.ActiveCraft())
	} else {
		state, primary = w.propagateCraftWithPrimary(dt)
	}
	primaryID = primary.ID
	var dir orbital.Vec3
	if n.IsTargetRelative() {
		dir = spacecraft.DirectionUnitTarget(n.Mode, state.R, state.V, rT, vT)
		if dir.Norm() == 0 {
			return physics.StateVector{}, "", false
		}
	} else {
		dir = spacecraft.NodeBurnDirection(n, state.R, state.V)
	}
	if dir.Norm() != 0 && n.DV != 0 {
		state = w.nodeBurnState(state, primary, n, dir)
	}
	return state, primaryID, true
}

// CapturePreview describes the post-arrival orbit at the last
// inter-primary node in the active craft's planted chain. v0.8.2.x:
// surfaces the capture-orbit inclination prominently so the player
// catches retrograde-around-target gotchas (a prograde Hohmann to
// Luna naturally arrives at ~110° lunar inclination, etc.) before
// firing.
//
// Two modes:
//
//   - Exact: the chained predictor's rebase produced a sane state.R
//     (well outside the target body's radius) and orbit elements
//     reflect the post-burn capture orbit directly. ApoapsisM /
//     PeriapsisM / Inclination / Hyperbolic are populated.
//   - Approximate: state.R came out ~0 (perfect-aim Hohmann, the
//     chained propagator's static body positions miss the SOI
//     entry geometry). Instead, the preview reports the relative
//     approach speed (|v_∞|) and a qualitative prograde / retrograde
//     direction inferred from v_∞ vs target's parent-frame velocity.
//     ApoapsisM / PeriapsisM / Inclination / Hyperbolic are zero;
//     ApproachSpeed and RetrogradeCapture are populated.
//
// The Approximate flag distinguishes the two — HUD branches on it.
type CapturePreview struct {
	Primary      bodies.CelestialBody
	NodeIndex    int       // index of the arrival node in c.Nodes
	When         time.Time // sim-time at which the arrival fires
	Approximate  bool      // true when only ApproachSpeed / RetrogradeCapture are populated
	Inclination  float64   // radians, [0, π] — exact mode only
	ApoapsisM    float64   // m, capture orbit apoapsis — exact mode only
	PeriapsisM   float64   // m — exact mode only
	Hyperbolic   bool      // capture failed — exact mode only
	Eccentricity float64   // exact mode only
	// Approximate-mode fields:
	ApproachSpeed     float64 // |v_∞| relative to target (m/s)
	RetrogradeCapture bool    // craft will orbit target in retrograde sense
}

// ArrivalCapturePreview returns a CapturePreview for the last node
// in the active craft's plan that lands in a different primary's
// frame, or ok=false when no such node is queued. v0.8.2.x.
func (w *World) ArrivalCapturePreview() (CapturePreview, bool) {
	c := w.ActiveCraft()
	if c == nil || len(c.Nodes) == 0 || c.ActiveBurn != nil {
		return CapturePreview{}, false
	}
	// Walk the planted chain, recording the post-burn state at any
	// frame-changing node. The LAST such node is the capture point.
	// #667: the walk stops at a capture node the path never reaches.
	homeID := c.Primary.ID
	var (
		captureState   physics.StateVector
		capturePrimary bodies.CelestialBody
		captureTime    time.Time
		captureIdx     = -1
	)
	w.walkPlantedChain(func(st planChainStep) bool {
		if st.Missed {
			return false
		}
		// A node "captures" when it leaves the chain in a frame
		// different from the craft's home primary.
		if st.Primary.ID != homeID {
			captureState = st.State
			capturePrimary = st.Primary
			captureTime = st.Clock
			captureIdx = st.Index
		}
		return true
	})
	if captureIdx < 0 {
		return CapturePreview{}, false
	}
	// Detect degenerate "perfect-aim Hohmann" rebase: the chained
	// propagator's static body positions don't actually enter the
	// target's SOI during prediction, so when the rebase fires at
	// the arrival node, state.R lands ~0 (craft exactly at the
	// target's center). Orbit elements collapse and OrbitReadout
	// reports Hyperbolic, which would mis-message the preview.
	//
	// Threshold is 5× target radius — generous, captures the
	// "we're inside the body" case while still letting genuine
	// SOI-edge encounters through to the exact path.
	// A path that ended on the surface comes out of the propagator at rest:
	// there is no arrival to preview, and 0 m/s is not one (#1068).
	if captureState.V.Norm() == 0 {
		return CapturePreview{}, false
	}
	rThreshold := capturePrimary.RadiusMeters() * 5
	if captureState.R.Norm() < rThreshold {
		return w.approximateCapturePreview(captureState, capturePrimary, captureTime, captureIdx), true
	}
	mu := capturePrimary.GravitationalParameter()
	frame := orbital.ReferenceFrameForPrimary(capturePrimary)
	ro := orbital.OrbitReadoutInFrame(captureState.R, captureState.V, mu, frame)
	return CapturePreview{
		Primary:      capturePrimary,
		NodeIndex:    captureIdx,
		When:         captureTime,
		Inclination:  ro.Inclination,
		ApoapsisM:    ro.ApoMeters,
		PeriapsisM:   ro.PeriMeters,
		Hyperbolic:   ro.Hyperbolic,
		Eccentricity: ro.Eccentricity,
	}, true
}

// approximateCapturePreview builds the qualitative preview shown
// when the chained-predictor's state.R degenerates near the target.
// |v_∞| comes from state.V (post-burn velocity in target frame —
// post-burn rather than pre-burn so the player sees the residual
// speed they'll actually live with). Direction is inferred from
// v_∞ · v_target_parent_frame: negative dot product → craft moving
// against target's orbital direction → retrograde capture.
//
// For Hohmann transfers from interior orbits (the typical Earth →
// Luna case), this nearly always returns Retrograde=true. Outer →
// inner Hohmanns can produce prograde encounters.
func (w *World) approximateCapturePreview(
	state physics.StateVector,
	primary bodies.CelestialBody,
	captureTime time.Time,
	idx int,
) CapturePreview {
	approach := state.V.Norm()
	retrograde := false

	// Compare state.V (in target's frame) with target's velocity in
	// its parent frame at captureTime. If they point opposite ways
	// (negative dot product), craft enters target's SOI from "ahead"
	// moving backward — retrograde capture. If positive, craft is
	// catching up to target from behind — prograde capture.
	sys := w.System()
	if parent := sys.ParentOf(primary); parent != nil {
		vTargetInert := w.bodyInertialVelocityAt(primary, captureTime)
		vParentInert := w.bodyInertialVelocityAt(*parent, captureTime)
		vTargetInParent := vTargetInert.Sub(vParentInert)
		if vTargetInParent.Norm() > 0 && approach > 0 {
			dot := state.V.X*vTargetInParent.X +
				state.V.Y*vTargetInParent.Y +
				state.V.Z*vTargetInParent.Z
			retrograde = dot < 0
		}
	}

	return CapturePreview{
		Primary:           primary,
		NodeIndex:         idx,
		When:              captureTime,
		Approximate:       true,
		ApproachSpeed:     approach,
		RetrogradeCapture: retrograde,
	}
}

// PredictedLeg describes the trajectory leg following a single
// planted maneuver node — the orbit the craft would fly between
// this node firing and the next one (or for one orbital period if
// there's no next node). v0.6.1 uses this to render each leg in a
// distinct color so the player can read which orbit segment
// belongs to which planted burn.
type PredictedLeg struct {
	NodeIndex   int                  // index into World.Nodes
	State       physics.StateVector  // post-burn state in Primary's frame
	Primary     bodies.CelestialBody // frame the state is expressed in
	HorizonSecs float64              // duration to predict for (until next node, or one period)
	StartClock  time.Time            // wall-clock at which the post-burn state lives — drives time-aware body lookups in PredictedSegmentsFrom (v0.8.4+)
	Samples     int                  // adaptive trajectory-sample budget — ~96 points per orbital period the horizon spans (v0.10.3)
}

// PredictedLegs walks every resolved planted node and returns one
// PredictedLeg per node, with the post-burn state expressed in the
// node's intended frame (PrimaryID, falling back to the propagated
// frame when unspecified). Returns nil during an active burn — the
// live state is mutating and chained predictions would flail (see
// PredictedFinalOrbit's same guard).
func (w *World) PredictedLegs() []PredictedLeg {
	if w.ActiveCraft() == nil || len(w.ActiveCraft().Nodes) == 0 || w.ActiveCraft().ActiveBurn != nil {
		return nil
	}
	state := OrbitState(w.ActiveCraft())
	primary := w.ActiveCraft().Primary
	clock := w.Clock.SimTime
	systems := w.Systems
	legs := make([]PredictedLeg, 0, len(w.ActiveCraft().Nodes))
	for i, n := range w.ActiveCraft().Nodes {
		if !n.IsResolved() {
			continue
		}
		dt := n.TriggerTime.Sub(clock).Seconds()
		if dt > 0 {
			state, primary = w.propagateStateWithPrimary(state, primary, clock, dt)
			clock = n.TriggerTime
		}
		// Frame rebase if the node was planted in a specific
		// destination frame. v0.8.2.x: snapshot body position +
		// velocity at the node's trigger time, not at SimTime — Luna
		// moves ~30° around Earth in 3 days, and using SimTime here
		// misplaces the rebase by Luna's actual motion, which
		// distorts the post-capture inclination preview.
		if target, ok := bodies.LookupByID(systems, n.PrimaryID); ok && target.ID != primary.ID {
			oldInertial := w.BodyPositionAt(primary, clock)
			newInertial := w.BodyPositionAt(target, clock)
			vOld := w.bodyInertialVelocityAt(primary, clock)
			vNew := w.bodyInertialVelocityAt(target, clock)
			state = physics.Rebase(state, oldInertial, newInertial, vOld.Sub(vNew))
			primary = target
		}
		dir := spacecraft.NodeBurnDirection(n, state.R, state.V)
		if dir.Norm() != 0 && n.DV != 0 {
			state = w.nodeBurnState(state, primary, n, dir)
		}
		// Horizon: until next planted node, else one orbital period.
		period := orbitalPeriod(state, primary.GravitationalParameter())
		var horizon float64
		if i+1 < len(w.ActiveCraft().Nodes) && w.ActiveCraft().Nodes[i+1].IsResolved() {
			horizon = w.ActiveCraft().Nodes[i+1].TriggerTime.Sub(clock).Seconds()
		}
		if horizon <= 0 {
			horizon = period
			if horizon <= 0 || math.IsNaN(horizon) || math.IsInf(horizon, 0) {
				// Hyperbolic / degenerate — fall back to a short fixed window.
				horizon = 3600
			}
		}
		legs = append(legs, PredictedLeg{
			NodeIndex:   i,
			State:       state,
			Primary:     primary,
			HorizonSecs: horizon,
			StartClock:  clock,
			Samples:     adaptiveSampleCount(horizon, period),
		})
	}
	return legs
}

// PreviewBurnState returns the craft state immediately after a
// hypothetical burn with the given (mode, dv, duration, event)
// parameters would fire — without mutating world state. Used by the
// maneuver-planner screen so its shadow trajectory + PROJECTED ORBIT
// readout reflect where the burn would *actually* fire, not where the
// craft is sitting right now.
//
// For event != Absolute, the helper computes the time-of-flight to
// the event using the same orbital helpers as the lazy-freeze
// resolver, then propagates the craft forward via the SOI-aware
// integrator before applying Δv. Returns ok=false when the event is
// unreachable from the current orbit (hyperbolic, equatorial AN/DN,
// etc.) so the caller can fall back to a current-position preview.
//
// Absolute event: dt is taken as zero — the absolute-time preview is
// always "burn applied at current state," which matches the
// planner's pre-v0.6 semantics. Real Absolute nodes fire at
// TriggerTime + Duration/2 in flight; the planner doesn't yet know
// which TriggerTime the user will choose, so previewing at "now" is
// the least-surprising default.
//
// v0.6.3 polish: when duration > 0 the helper routes through
// `planner.SimulateFiniteBurn` so the preview reflects finite-burn
// deformation (off-tangential velocity rotation through the burn arc,
// finite-burn cosine loss, etc.) rather than the impulsive
// idealisation. The delivered Δv is also capped by the rocket-
// equation maximum the duration window allows — so a 400 m/s request
// with the form's default 10 s duration returns a preview reflecting
// only what 10 s of thrust would actually deliver (≈205 m/s for the
// S-IVB-1 default loadout), matching what the live integrator does
// when the burn terminates on duration rather than Δv.
func (w *World) PreviewBurnState(mode spacecraft.BurnMode, dv float64, duration time.Duration, event TriggerEvent) (physics.StateVector, bodies.CelestialBody, bool) {
	if w.ActiveCraft() == nil {
		return physics.StateVector{}, bodies.CelestialBody{}, false
	}
	state := OrbitState(w.ActiveCraft())
	primary := w.ActiveCraft().Primary

	if event != TriggerAbsolute {
		mu := primary.GravitationalParameter()
		// v0.8.6+: AN/DN are body-equatorial. Frame-rotate state for
		// the event-time helpers; periapsis/apoapsis are frame-
		// invariant but we pass the rotated state for consistency.
		frame := orbital.ReferenceFrameForPrimary(primary)
		ostate := orbital.Vec3State{
			R: frame.FromWorld(state.R),
			V: frame.FromWorld(state.V),
		}
		var dt float64
		switch event {
		case TriggerNextPeri, TriggerNextApo:
			dt = timeToApsisIn(ostate, mu, event)
		case TriggerNextAN:
			dt = orbital.TimeToNodeCrossing(ostate, mu, true)
		case TriggerNextDN:
			dt = orbital.TimeToNodeCrossing(ostate, mu, false)
		case TriggerNextClosestApproach:
			// v0.9.3+: preview against the current World.Target.
			// Plant-time binding kicks in at PlanNode; at preview the
			// player is still picking a target, so the live
			// World.Target is what matches their intent.
			rT, vT, ok := w.TargetOrbitRelative()
			if !ok {
				return physics.StateVector{}, bodies.CelestialBody{}, false
			}
			active := orbital.Vec3State{R: state.R, V: state.V}
			target := orbital.Vec3State{R: rT, V: vT}
			tCA, _, _, err := planner.NextClosestApproach(active, target, primary, mu, 4*3600)
			if err != nil {
				return physics.StateVector{}, bodies.CelestialBody{}, false
			}
			dt = tCA
		}
		if dt < 0 {
			return physics.StateVector{}, bodies.CelestialBody{}, false
		}
		if dt > 0 {
			state, primary = w.propagateStateWithPrimary(state, primary, w.Clock.SimTime, dt)
		}
	}

	if dv == 0 {
		return state, primary, true
	}

	thrust := w.ActiveCraft().Thrust
	isp := w.ActiveCraft().Isp
	useFinite := duration > 0 && thrust > 0 && isp > 0 && state.M > 0

	// v0.9.3+: target-relative modes resolve direction against the
	// current World.Target snapshot. Preview uses the snapshot
	// without forward-propagating the target across the burn — for
	// the short rendezvous burns these modes target (Δv ≪ |v|), the
	// approximation lands within UI noise.
	var rT, vT orbital.Vec3
	targetMode := spacecraft.IsTargetRelativeMode(mode)
	if targetMode {
		var ok bool
		rT, vT, ok = w.TargetOrbitRelative()
		if !ok {
			return state, primary, true
		}
	}

	if useFinite {
		// Cap delivered Δv by what `duration` actually allows under
		// the rocket equation. Pre-v0.6.3 the preview used the raw
		// requested Δv; if the form's duration was too short to
		// deliver it (the in-flight burn terminates on duration, not
		// Δv) the projected orbit overshot what the player would see.
		mdot := thrust / (isp * 9.80665)
		massAfter := state.M - mdot*duration.Seconds()
		effectiveDv := dv
		if massAfter > 0 {
			maxDv := isp * 9.80665 * math.Log(state.M/massAfter)
			if effectiveDv > maxDv {
				effectiveDv = maxDv
			}
		}
		// Floor by the active-stage fuel budget. The duration cap above
		// lets massAfter fall below the stage's dry + upper-stage floor —
		// but the live burn cuts at fuel exhaustion regardless of
		// duration, so RemainingDeltaV (the same active-stage floor the
		// node fire path caps at via capImpulsiveDV) is the hard ceiling
		// on delivered Δv. Without this a long-duration preview projects
		// Δv the firing engine can never supply (GH #88 finding #4 / #89).
		if fuelDv := w.ActiveCraft().RemainingDeltaV(); fuelDv > 0 && effectiveDv > fuelDv {
			effectiveDv = fuelDv
		}
		held := spacecraft.DirectionUnit(mode, state.R, state.V)
		direction := func(r, v orbital.Vec3) orbital.Vec3 {
			if targetMode {
				return spacecraft.DirectionUnitTarget(mode, r, v, rT, vT)
			}
			if spacecraft.HoldsInertialDirection(mode) {
				return held // #702: a normal or radial burn holds its ignition direction
			}
			return spacecraft.DirectionUnit(mode, r, v)
		}
		mu := primary.GravitationalParameter()
		state = planner.SimulateFiniteBurn(state, mu, thrust, isp, effectiveDv, direction)
		return state, primary, true
	}

	var dir orbital.Vec3
	if targetMode {
		dir = spacecraft.DirectionUnitTarget(mode, state.R, state.V, rT, vT)
	} else {
		dir = spacecraft.DirectionUnit(mode, state.R, state.V)
	}
	if dir.Norm() != 0 {
		state.V = state.V.Add(dir.Scale(dv))
	}
	return state, primary, true
}

// PredictedFinalOrbit walks every planted node in trigger-time order
// and returns the craft state immediately after the last node fires,
// along with the primary body whose frame the state is relative to.
// ok=false when there are no planted nodes (or no craft) — caller
// should fall back to the live orbit.
//
// Chaining semantics: start from the live craft state at clock time;
// for each node, propagate forward to the node's TriggerTime, apply
// the burn (impulsive Δv in the node's mode direction — finite-burn
// deformation is approximated as instantaneous since this is a HUD
// readout, not a flight integrator), then advance the running clock.
// Unresolved event-relative nodes are skipped — they'll resolve on a
// future tick and appear in subsequent renders.
//
// SOI transitions during propagation are handled by the underlying
// integrator; bodies are snapshotted at the *current* clock time, so
// readouts on multi-day chains lose accuracy as planets move. That's
// fine for a glance-at-the-HUD reading; the planner's actual
// trajectory preview already has its own caveats around long
// horizons.
func (w *World) PredictedFinalOrbit() (physics.StateVector, bodies.CelestialBody, bool) {
	if w.ActiveCraft() == nil || len(w.ActiveCraft().Nodes) == 0 {
		return physics.StateVector{}, bodies.CelestialBody{}, false
	}
	// v0.6.1: during an active finite burn the live craft state is
	// being mutated every integrator step. Chaining predictions
	// through that state produces flailing numbers each render and
	// a preview ellipse that rotates as fast as the engine fires.
	// Suppress the projection until the burn completes — the live
	// VESSEL block already shows the orbit changing in real time.
	if w.ActiveCraft().ActiveBurn != nil {
		return physics.StateVector{}, bodies.CelestialBody{}, false
	}
	// v0.6.1: a node planted in a non-default frame (the arrival burn
	// of a Hohmann transfer is planted with PrimaryID = destination
	// body) wants its Δv applied in THAT frame, so the walk rebases
	// into it. #667: only when the path is actually in that body's SOI
	// (frameReached); a missed capture node ends the chain, so the
	// result is the last orbit the path really has.
	var (
		state   physics.StateVector
		primary bodies.CelestialBody
		any     bool
	)
	w.walkPlantedChain(func(st planChainStep) bool {
		if st.Missed {
			return false
		}
		state, primary, any = st.State, st.Primary, true
		return true
	})
	if !any {
		return physics.StateVector{}, bodies.CelestialBody{}, false
	}
	return state, primary, true
}

// propagateCraft forward-integrates the craft's primary-relative state
// dt seconds into the future without mutating live state. Returns only
// the state — used by callers that don't care which primary owns the
// frame (legacy v0.2 paths, tests). For v0.3.0+ callers that need to
// translate the result into inertial coords across SOI crossings, use
// propagateCraftWithPrimary instead.
func (w *World) propagateCraft(dt float64) physics.StateVector {
	state, _ := w.propagateCraftWithPrimary(dt)
	return state
}

// propagateCraftWithPrimary is the SOI-aware integrator: when a sub-
// step crosses an SOI boundary the state is rebased and μ switches for
// subsequent steps. Returns the final state plus the body that owns
// the frame at dt — callers add BodyPosition(primary) to convert state.R
// into inertial coords.
func (w *World) propagateCraftWithPrimary(dt float64) (physics.StateVector, bodies.CelestialBody) {
	return w.propagateStateWithPrimary(OrbitState(w.ActiveCraft()), w.ActiveCraft().Primary, w.Clock.SimTime, dt)
}

// propagateStateWithPrimary is the same SOI-aware integrator but
// parameterised on the starting state, primary, and clock. Used by
// PredictedFinalOrbit (v0.6.1) to chain through multiple planted
// nodes without mutating live craft state.
//
// v0.8.4: body positions refresh per chunk at the chunk's wall-clock
// offset rather than snapshotting at startClock. Without this an
// Earth→Mars Hohmann never crosses Mars's SOI during integration
// (Mars stays at its t=0 position), so the chained predictor
// degenerates and the arrival rebase lands state.R ≈ 0 (the
// "always-degenerate Hohmann" case). Per-chunk refresh costs O(N_bodies)
// of Kepler-ephemeris evaluation per Verlet sub-step, negligible vs the
// integration itself.
func (w *World) propagateStateWithPrimary(startState physics.StateVector, startPrimary bodies.CelestialBody, startClock time.Time, dt float64) (physics.StateVector, bodies.CelestialBody) {
	state, primary, _ := w.propagateStateWithPrimaryTuned(startState, startPrimary, startClock, dt, defaultPredictTuning())
	return state, primary
}

// propagateStateWithPrimaryTuned is propagateStateWithPrimary
// parameterised on predictTuning (zero value = pre-v0.17.2 "legacy"
// behavior; the production wrapper above passes defaultPredictTuning()),
// additionally reporting each SOI transition as a soiEntry for the eval
// harness. Note the two deficiencies the legacy zero value has at this
// site that predict.go's segment loop does not:
// the coast sub-step is bare period/100 with NO absolute cap (hours on
// a transfer ellipse, so SOI detection quantizes to hours), and there
// is no #91 post-rebase re-resolution (a lunar flyby keeps the
// transfer ellipse's coarse dt). The CoastSubStepCap knob supplies
// both; the eval harness measures what they're worth.
func (w *World) propagateStateWithPrimaryTuned(startState physics.StateVector, startPrimary bodies.CelestialBody, startClock time.Time, dt float64, tu predictTuning) (physics.StateVector, bodies.CelestialBody, []soiEntry) {
	current := startPrimary
	muNow := current.GravitationalParameter()
	state := startState
	clock := startClock

	sys := w.System()

	// chainMaxStep mirrors the legacy period/100 (1 s degenerate
	// fallback), with the CoastSubStepCap knob folded in.
	chainMaxStep := func(period float64) float64 {
		ms := period / 100.0
		if ms <= 0 || math.IsNaN(ms) || math.IsInf(ms, 0) {
			ms = 1.0
		}
		if tu.CoastSubStepCap > 0 && ms > tu.CoastSubStepCap {
			ms = tu.CoastSubStepCap
		}
		return ms
	}

	period := orbitalPeriod(state, muNow)
	maxStep := chainMaxStep(period)
	nSteps := int(math.Ceil(dt / maxStep))
	if nSteps < 1 {
		nSteps = 1
	}
	if nSteps > tu.chainSubStepClamp() {
		nSteps = tu.chainSubStepClamp()
	}
	step := dt / float64(nSteps)
	stepDur := time.Duration(step * float64(time.Second))
	positions := make(map[string]orbital.Vec3, len(sys.Bodies))
	bc := w.ActiveCraft().EffectiveBallisticCoefficient()
	var entries []soiEntry
	for i := 0; i < nSteps; i++ {
		preState := state
		preClock := clock
		// v0.12.x (GH #66): propagate ballistic coast legs with analytic
		// Kepler (predictStep), Verlet only for drag/hyperbolic/sub-
		// surface. A long phasing wait (an inclined transfer can sit ~50
		// parking orbits out) would otherwise drift tens of degrees of
		// phase under the 1024-step Verlet cap — misplacing the departure
		// point and, for the node-aligned split, the apoapsis off the
		// line of nodes. Mirrors the predictor in predict.go.
		state = predictStepTuned(state, muNow, step, current, bc, tu)
		// v0.8.5: terminate propagation at surface contact. Mirrors the
		// live integrator (sim/world.go) and the trajectory predictor
		// (sim/predict.go) so node-planning sees the same landed state
		// the live craft would arrive at.
		if clamped, hit := physics.ClampToSurface(state, current); hit {
			return clamped, current, entries
		}
		clock = clock.Add(stepDur)

		// Fast path: still inside the current primary's SOI and in no
		// child's, so FindPrimary would return current. Skips the
		// all-bodies ephemeris refresh below.
		if w.stillInPrimary(&sys, current, state.R, clock) {
			continue
		}

		for _, b := range sys.Bodies {
			positions[b.ID] = w.BodyPositionAt(b, clock)
		}

		inertial := positions[current.ID].Add(state.R)
		cand := physics.FindPrimary(sys, inertial, positions)
		if cand.Body.ID != current.ID {
			rebaseClock := clock
			carry := 0.0
			if tu.RefineCrossing {
				tau, refined, refCand := w.refineCrossingTime(sys, preState, current, muNow, preClock, step, bc, tu)
				if refCand.Body.ID == current.ID {
					// Phantom crossing (see predictedSegmentsFromTuned):
					// can't normally happen here — this site refreshes
					// positions per sub-step — but guard against a no-op
					// rebase and spurious soiEntry all the same.
					state = refined
					continue
				}
				state = refined
				cand = refCand
				rebaseClock = preClock.Add(time.Duration(tau * float64(time.Second)))
				carry = step - tau
				clock = rebaseClock
				for _, b := range sys.Bodies {
					positions[b.ID] = w.BodyPositionAt(b, rebaseClock)
				}
			}
			vOld := w.bodyInertialVelocityAt(current, rebaseClock)
			vNew := w.bodyInertialVelocityAt(cand.Body, rebaseClock)
			state = physics.Rebase(state, positions[current.ID], cand.Inertial, vOld.Sub(vNew))
			current = cand.Body
			muNow = current.GravitationalParameter()
			entries = append(entries, soiEntry{BodyID: current.ID, Clock: rebaseClock, State: state})

			if tu.CoastSubStepCap > 0 || tu.RefineCrossing {
				// #91-equivalent re-resolution: re-divide the remaining
				// horizon for the new orbit (a lunar flyby needs ~1 s
				// Verlet steps, not the transfer ellipse's hours), and
				// fold in the refined crossing's un-integrated carry.
				newMaxStep := chainMaxStep(orbitalPeriod(state, muNow))
				effMax := newMaxStep
				if maxStep < effMax {
					effMax = maxStep
				}
				remainingTime := float64(nSteps-i-1)*step + carry
				if remainingTime > 0 {
					newNSub := int(math.Ceil(remainingTime / effMax))
					if newNSub < 1 {
						newNSub = 1
					}
					if newNSub > tu.chainSubStepClamp() {
						newNSub = tu.chainSubStepClamp()
					}
					nSteps = i + 1 + newNSub
					step = remainingTime / float64(newNSub)
					stepDur = time.Duration(step * float64(time.Second))
				}
				maxStep = newMaxStep
			}
		}
	}
	return state, current, entries
}
