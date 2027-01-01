// Package sim — staging chain (v0.9.1+).
//
// World.StageActive jettisons the active craft's bottom stage,
// spawning it as a passive Spacecraft at the same inertial position
// + velocity. The active craft retains the upper-stage chain (its
// new bottom = the old Stages[1], now firing). Resolves open
// scoping question #3 (KSP-style player-managed sequential
// decouples) per designdocs/terminal-space-program/v0.9-plan.md §"Resolved scoping questions".

package sim

import (
	"errors"
	"fmt"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Errors returned by StageActive.
var (
	// ErrStageNoCraft — caller passed a craftIdx outside the slate.
	ErrStageNoCraft = errors.New("stage: no vessel at idx")
	// ErrStageEmpty — craft has no Stages slice (legacy literal-
	// constructed test fixture). The staging path requires at least
	// one stage entry. Real spawn paths always populate Stages via
	// NewFromLoadout, so this is a defensive check.
	ErrStageEmpty = errors.New("stage: vessel has no stages")
	// ErrNoSignal — the craft is an unmanned probe out of network contact
	// (ADR 0027); staging is a command and is blocked. canCommand also
	// raises the NO SIGNAL flash.
	ErrNoSignal = errors.New("stage: no signal (unmanned vessel out of contact)")
	// ErrStageOnlyOne — craft has only one stage left. Dropping
	// the only stage would leave the player with nothing to
	// control, which is the wrong default. Status-flash + no-op.
	ErrStageOnlyOne = errors.New("stage: cannot drop the only remaining stage")
	// ErrStageSolidsLit — the bottom stage is a lit solid booster with fuel
	// left (ADR 0058 decision 5): it cannot be dropped, cut or relit while
	// it burns. The text is the Event Flash.
	ErrStageSolidsLit = errors.New("boosters still burning")
	// ErrStageAtDock: the press would part docked vessels (ADR 0074 settled 7);
	// U is the only way to do that. The press does nothing and says nothing.
	ErrStageAtDock = errors.New("stage: docked vessels part with U")
	// ErrTransposeNotReady — Transpose called on a craft that is not in
	// the pre-transposition [Descent, Ascent, SM, CM] shape (ADR 0009).
	// The player must drop the three Saturn stages first.
	ErrTransposeNotReady = errors.New("transpose: stack not in [Descent, Ascent, SM, CM] shape, drop the launch vehicle first")
)

// stagePressRefusal is the one answer to "would `space` drop anything here":
// the bottom group size, and ErrStageOnlyOne when that group is the whole
// vessel (it leaves no surviving core, which also covers a lone stage) or
// ErrStageAtDock when the drop would part docked vessels. StageActive acts on
// it and the STAGES box reads it (StagePressRefused).
func stagePressRefusal(c *spacecraft.Spacecraft) (groupSize int, err error) {
	groupSize = 1
	if len(c.DecouplePlan) > 0 {
		groupSize = c.DecouplePlan[0]
	}
	if groupSize < 1 {
		groupSize = 1
	}
	if groupSize >= len(c.Stages) {
		return groupSize, ErrStageOnlyOne
	}
	if dropPartsDockedVessels(c, groupSize) {
		return groupSize, ErrStageAtDock
	}
	return groupSize, nil
}

// StagePressRefused reports whether `space` on c would drop nothing: the
// STAGES box shows [space] only when it would.
func StagePressRefused(c *spacecraft.Spacecraft) bool {
	_, err := stagePressRefusal(c)
	return err != nil
}

// StageActive jettisons the bottom stage (Stages[0]) of the craft
// at craftIdx, spawning it as a passive Spacecraft at the active
// craft's exact inertial position + velocity. The jettisoned stage
// carries any residual fuel + monoprop. The active craft is
// rebuilt from Stages[1:] — the new bottom (Stages[0] post-shift)
// becomes the firing engine.
//
// Returns (newActiveIdx, jettisonedIdx, nil) on success. Both
// indices are slate-relative after the spawn; jettisonedIdx is the
// position of the dropped-stage craft. newActiveIdx is unchanged
// from the input craftIdx since the active craft stays in place
// (the jettisoned stage is appended to the slate at the end).
//
// No-op (returns ErrStageOnlyOne) when the craft has exactly one
// stage — preserves the player's "core" craft. This matches KSP's
// "you can't decouple your last command pod" intuition. The HUD
// surfaces this via a status flash on the `space` keypress.
//
// v0.9.1+.
func (w *World) StageActive(craftIdx int) (newActiveIdx, jettisonedIdx int, err error) {
	if craftIdx < 0 || craftIdx >= len(w.Crafts) {
		return 0, 0, fmt.Errorf("%w: %d (slate has %d)", ErrStageNoCraft, craftIdx, len(w.Crafts))
	}
	c := w.Crafts[craftIdx]
	if c == nil {
		return 0, 0, fmt.Errorf("%w: %d (nil)", ErrStageNoCraft, craftIdx)
	}
	if len(c.Stages) == 0 {
		return 0, 0, ErrStageEmpty
	}
	if !w.canCommand(c) { // ADR 0027: staging is a command, blocked without a connection
		return 0, 0, ErrNoSignal
	}

	// v0.12 Slice 2 / ADR 0007: a Decouple Plan lets a press release
	// more than one contiguous bottom stage as a single craft (the
	// Apollo LM's descent + ascent pair). Plan absent/empty ⇒ a group
	// of 1 (the historical single-pop). A group size must leave at
	// least one stage as the surviving core, so groupSize >=
	// len(Stages) refuses with ErrStageOnlyOne — which also covers the
	// single-stage "can't drop your last stage" case (groupSize 1,
	// len 1).
	groupSize, refusal := stagePressRefusal(c)
	if refusal != nil {
		return 0, 0, refusal
	}

	// ADR 0058 decision 5: a lit solid booster cannot be dropped. Unlit
	// solids (the pad before b), dry ones and every liquid stage go as usual.
	if BoosterSolidsLit(c) {
		return 0, 0, ErrStageSolidsLit
	}
	// ADR 0073 decision 4 (staging too): what is left must not keep a spiral
	// ordered for the stack that was; the same stop and flash as U.
	w.StopRaise(craftIdx)
	keepName := false // a docked vessel keeps its name while its own stage drops (ADR 0074 decision 6)
	for _, k := range c.DockedComponents {
		keepName = keepName || k.CraftID != 0
	}
	vesselName := c.Name // a booster pair is named for the vessel at the press, before the rename below

	// Pop the bottom `groupSize` stages (Stages[:groupSize]) and build
	// a passive Spacecraft from them. The dropped stages carry their
	// residual fuel + monoprop, inherit the active craft's primary
	// frame + position/velocity, and the new craft gets a derived name
	// via nextCraftName against the bottom stage's loadout-specific
	// name. Copy the dropped slice (own backing array) before
	// resharing c.Stages so the jettisoned craft and the active craft
	// don't alias the same underlying array.
	dropped := append([]spacecraft.Stage(nil), c.Stages[:groupSize]...)
	for i := range dropped {
		dropped[i].ReleaseReserve() // decision 15: the reserve held at cutoff goes back in the tank
	}
	end := c.EngineEnd() // where the dropped stage stood
	rest := end
	if !c.Landed { // the hull above the joint stays where it was (#1176)
		rest = end.Add(c.CurrentAttitudeDir.Unit().Scale(float64(stageBaseRows(c.Stages, groupSize)) * DockStrideM))
	}
	c.Stages = c.Stages[groupSize:]
	delete(w.recRT, c.ID) // the cutoff solver's state is the dropped stage's, not the vessel's (#1040)
	// Advance the plan positionally — this press consumed its head
	// entry. A released multi-stage craft inherits no plan (set in
	// buildJettisonedCraft), so its boundaries fall back to single-pop.
	if len(c.DecouplePlan) > 0 {
		c.DecouplePlan = c.DecouplePlan[1:]
	}
	// The docked-component breakdown records the dropped stages too; trim it
	// so it still tiles the live stack and Undock keeps every piece's parts (#707).
	c.ReconcileDockedComponents()
	c.SyncFields() // re-derives DryMass / Fuel / Thrust / Isp / etc.
	// ADR 0058 decision 3: with no liquid booster left in the lit set the
	// second throttle is gone; the boosters' throttle and the target reset.
	if !c.HasLiquidBooster() {
		c.BoosterThrottle, c.ThrottleTarget = nil, ThrottleAll
	}
	// Mass field on the integrator state needs the new total too.
	c.State.M = c.TotalMass()
	PlaceEngineEnd(c, rest)
	// A running planted burn's EndTime was sized for the engine that was
	// lit; a weaker new bottom stage needs a longer window or the burn is
	// reaped on duration with Δv still owed. Extend only, never shorten.
	if ab := c.ActiveBurn; ab != nil {
		if end := w.Clock.SimTime.Add(c.BurnTimeForDVAt(ab.DVRemaining, ab.Throttle)); end.After(ab.EndTime) {
			ab.EndTime = end
		}
	}
	if !keepName {
		c.Name = nameAfterDrop(c.Name, dropped, c.Stages)
	}

	// ADR 0058 decision 5: a marked stage models a pair of boosters, so
	// its drop spawns two passive vessels, half the stage each.
	if groupSize == 1 && dropped[0].LitWithAbove {
		for k, half := range splitBoosterStage(dropped[0]) {
			b := buildJettisonedCraft([]spacecraft.Stage{half}, c, end)
			placeBoosterHalf(b, c, k)
			b.Name = w.uniqueName(fmt.Sprintf("%s-booster%d", vesselName, k+1))
			w.stampCraftID(b)
			w.Crafts = append(w.Crafts, b)
			jettisonedIdx = len(w.Crafts) - 1
			w.flyHome(b) // ADR 0069 decision 12: a stage with a recovery place goes there by itself
		}
	} else {
		jettisoned := buildJettisonedCraft(dropped, c, end)
		jettisoned.Name = w.nextCraftName(jettisoned.Name)

		w.stampCraftID(jettisoned) // the jettisoned stage is a new vessel (ADR 0012)
		w.Crafts = append(w.Crafts, jettisoned)
		jettisonedIdx = len(w.Crafts) - 1
		if groupSize == 1 {
			w.flyHome(jettisoned)
		}
	}

	// Active craft stays in place (the player keeps flying the
	// upper chain). Slate ordering: active idx is unchanged; the
	// jettisoned stage sits at the end.
	newActiveIdx = craftIdx
	w.stagedThisSession = true // mission outcome context (ADR 0025)
	w.recordStage(c, dropped)
	// #466 (G5 Q1): a standing throttle order relights the new bottom
	// engine. StartManualBurn keeps its own gates (command, fuel, mode).
	if c.DryOrder && craftIdx == w.ActiveCraftIdx {
		w.StartManualBurn() // clears DryOrder on success; a refusal keeps the order standing
	}
	return newActiveIdx, jettisonedIdx, nil
}

// nameAfterDrop is a vessel's name once the dropped stages are gone and left
// remains: the name it was flying under, unless what is left is exactly a
// shipped block (Gateway, Dragon), which has its own. A vessel named for a
// stage it just dropped (a save from when every drop renamed the vessel, a
// spent S-IVB under an LM) cannot keep that name: it takes the lit stage's.
func nameAfterDrop(name string, dropped, left []spacecraft.Stage) string {
	if b := spacecraft.BlockName(left); b != "" {
		return b
	}
	prefix, _ := splitNumericSuffix(name)
	for _, s := range dropped {
		if s.Name == "" || (s.Name != name && s.Name != prefix) {
			continue
		}
		if n := left[spacecraft.LitStageIdx(left)].Name; n != "" {
			return n
		}
	}
	return name
}

// dropPartsDockedVessels reports whether dropping the bottom g stages would take
// a whole component off a seam made by docking (ADR 0074 settled 7). A vessel's
// own stages (the drop stays inside component 0) always go. A spawned stack or
// pack records its components with CraftID 0 and keeps its stage-by-stage drop;
// a seam counts as a dock when either side was a vessel of its own (CraftID set).
func dropPartsDockedVessels(c *spacecraft.Spacecraft, g int) bool {
	comps := c.DockedComponents
	sum := 0
	for _, k := range comps {
		sum += len(k.Stages)
	}
	if len(comps) < 2 || sum != len(c.Stages) {
		return false
	}
	gone := make([]bool, len(comps)) // whole components the drop takes
	for k, left := 0, g; k < len(comps) && len(comps[k].Stages) <= left; k++ {
		gone[k], left = true, left-len(comps[k].Stages)
	}
	for k := 1; k < len(comps); k++ {
		m := spacecraft.EffectiveMate(comps, k)
		if gone[k] != gone[m.Host] && spacecraft.SeamIsDock(comps, k) {
			return true
		}
	}
	return false
}

// stagingSeparationM is how far behind the active craft the
// jettisoned stage spawns, in metres. Must exceed DockingDistM (50 m)
// so checkDocking's proximity gate doesn't immediately re-fuse the
// pair on the next tick. v0.9.1.1+ (bundled into v0.9.2 per the
// user's "fix in the .2 slice" framing — see PR description).
const stagingSeparationM = 60.0

// stagingPushVMS is the retrograde velocity nudge on the jettisoned
// stage, in m/s. Must exceed DockingVMS (0.1 m/s) so checkDocking's
// |v_rel| gate also rejects the pair. Models a KSP-style decoupler
// spring: the booster loses thrust + falls behind the still-firing
// upper stage. v0.9.1.1+.
const stagingPushVMS = 0.5

// buildJettisonedCraft synthesises a passive Spacecraft from one or
// more jettisoned Stages (bottom-first, the group popped by a single
// staging press). The new craft is Throttle=0 (passive — no live
// engine), Glyph + Color inherited from the bottom stage's spec
// (itself populated from the parent loadout's per-stage entry), and
// carries NO Decouple Plan — a released multi-stage craft's internal
// boundaries fall back to single-pop (ADR 0007), so the extracted
// 2-stage LM later surface-stages its descent stage alone with zero
// special-casing.
//
// end is where the dropped group's engine end stood in the stack.
//
// Placement branches on whether the parent is Landed (ADR 0007):
//
//   - Orbital (parent.Landed == false): the jettisoned craft spawns
//     60 m behind that point (along -V) with a 0.5 m/s
//     retrograde push so it stays outside both docking gates
//     (DockingDistM=50 m / DockingVMS=0.1 m/s) — the v0.9.1.1 fix for
//     the immediate re-fuse. Mirrors Undock's "spring release".
//   - Surface (parent.Landed == true): the jettisoned craft is
//     pinned to the parent's landed lat/lon (Landed=true, coords
//     copied) — integrateLanded re-pins R/V from those coords every
//     tick, so the retrograde inertial offset wouldn't survive a tick
//     anyway. The co-located both-Landed pair is kept from re-fusing
//     by the both-Landed guard in checkDocking, not by separation.
func buildJettisonedCraft(stages []spacecraft.Stage, parent *spacecraft.Spacecraft, end orbital.Vec3) *spacecraft.Spacecraft {
	bottom := stages[0]
	name := bottom.Name
	if b := spacecraft.BlockName(stages); b != "" {
		name = b // an LM dropped whole is LM, not Descent
	}
	if name == "" {
		name = bottom.LoadoutID
	}
	if name == "" {
		name = "stage"
	}
	glyph := bottom.Glyph
	if glyph == "" {
		// Fall back to the parent loadout's catalog glyph so the
		// dropped stage still renders something distinguishable.
		l := spacecraft.LookupLoadout(bottom.LoadoutID)
		glyph = l.Glyph
	}
	color := bottom.Color
	if color == "" {
		l := spacecraft.LookupLoadout(bottom.LoadoutID)
		color = l.Color
	}
	c := &spacecraft.Spacecraft{
		Name:                 name,
		LoadoutID:            bottom.LoadoutID,
		Role:                 spacecraft.RoleJettisonedStage,
		Glyph:                glyph,
		Color:                color,
		Throttle:             0, // passive — player isn't flying it.
		BallisticCoefficient: spacecraft.DefaultBallisticCoefficient,
		Stages:               append([]spacecraft.Stage(nil), stages...),
		Primary:              parent.Primary,
		LiftoffSimTime:       parent.LiftoffSimTime, // a dropped stage flies the mission's clock (T+)
		// v0.16 / ADR 0015: a popped passive stage stays in the parent's
		// System (no interstellar staging).
		SystemIdx: parent.SystemIdx,
		// Inherit parent's attitude at decouple so the dropped
		// stage's launch-view sprite renders at the angle it shed
		// at, not snapped-to-vertical or zeroed (v0.11.3 Slice 4).
		CurrentAttitudeDir: parent.CurrentAttitudeDir,
		// DecouplePlan intentionally nil — a released sub-craft
		// inherits no plan (single-pop boundaries thereafter).
	}
	if parent.Landed {
		// Surface staging: pin to the parent's landed surface point.
		// Copy all four coord fields so the jettisoned stage re-pins
		// to the exact same cell the parent was pinned to, whether the
		// parent soft-landed (LandedLat/Lon set) or sat on a launchpad
		// (LaunchLat/Lon). integrateLanded prefers LandedLat/Lon when
		// non-zero, falling back to LaunchLat/Lon — same precedence the
		// parent used. State is copied as a seed; the landed integrator
		// overwrites R/V from the coords on the next tick.
		c.Landed = true
		c.LandedLatDeg = parent.LandedLatDeg
		c.LandedLonDeg = parent.LandedLonDeg
		c.LaunchLatDeg = parent.LaunchLatDeg
		c.LaunchLonDeg = parent.LaunchLonDeg
		c.HasLaunchSite = parent.HasLaunchSite
		c.State = parent.State
	} else {
		// Retrograde unit vector — points opposite the active craft's
		// orbital velocity. Falls back to anti-radial when velocity is
		// degenerate (sub-orbital craft at apex or stationary), then to
		// -X if both R and V are zero (defensive; shouldn't happen for
		// a real spawn).
		retrograde := retrogradeUnit(parent.State.V, parent.State.R)
		c.State = physics.StateVector{
			R: end.Add(retrograde.Scale(stagingSeparationM)),
			V: parent.State.V.Add(retrograde.Scale(stagingPushVMS)),
			// Mass set via SyncFields + TotalMass below.
		}
	}
	c.SyncFields()
	c.State.M = c.TotalMass()
	PlaceEngineEnd(c, c.State.R)
	return c
}

// retrogradeUnit returns -v.Unit() when v is non-zero, falling back
// to -r.Unit() (anti-radial) when v is degenerate, then to -X. Used
// by the staging path to choose a separation direction that won't
// re-cross the active craft on the next tick. v0.9.1.1+.
func retrogradeUnit(v, r orbital.Vec3) orbital.Vec3 {
	if vMag := v.Norm(); vMag > 0 {
		return v.Scale(-1 / vMag)
	}
	if rMag := r.Norm(); rMag > 0 {
		return r.Scale(-1 / rMag)
	}
	return orbital.Vec3{X: -1}
}

// TransposeReady reports whether a craft is in the pre-transposition
// shape [Descent, Ascent, SM, CM] — the state left after the three
// Saturn stages decouple, where the transpose key (I) is actionable.
// The HUD uses it to surface the "TRANSPOSE READY — press I" hint, and
// Transpose uses it as its precondition.
func TransposeReady(c *spacecraft.Spacecraft) bool {
	return c != nil && len(c.Stages) == 4 &&
		c.Stages[0].Name == "Descent" && c.Stages[1].Name == "Ascent" &&
		c.Stages[2].Name == "SM" && c.Stages[3].Name == "CM"
}

// TransposeRefusal returns the error Transpose would refuse with, or nil
// when it would go ahead. It changes nothing, so the UI can ask "would it
// refuse?" before asking the player to confirm (ADR 0052 decision 7).
func (w *World) TransposeRefusal(craftIdx int) error {
	if craftIdx < 0 || craftIdx >= len(w.Crafts) {
		return fmt.Errorf("%w: %d (slate has %d)", ErrStageNoCraft, craftIdx, len(w.Crafts))
	}
	c := w.Crafts[craftIdx]
	if c == nil {
		return fmt.Errorf("%w: %d (nil)", ErrStageNoCraft, craftIdx)
	}
	if !w.canCommand(c) { // ADR 0027: transposition restructures the stack: a command
		return ErrNoSignal
	}
	if !TransposeReady(c) {
		return ErrTransposeNotReady
	}
	return nil
}

// Transpose performs the Apollo transposition (ADR 0009) on the craft at
// craftIdx in one shot: it reproduces the end-state of the manual
// docking flip — the SM becomes the firing core (Stages[0]) with the LM
// as a releasable nose payload — without flying the rendezvous.
//
// Precondition: the craft is exactly [Descent, Ascent, SM, CM] — the
// state left after the three Saturn stages have decoupled (the first
// three entries of the loadout's [1,1,1,2] DecouplePlan; the trailing 2
// drops the LM for the manual flip instead). Otherwise returns
// ErrTransposeNotReady.
//
// It splits the stack into the LM (Descent + Ascent) and the CSM core
// (SM + CM), reorders the live craft to [SM, CM, Descent, Ascent] so the
// SM's SPS is the firing engine (SyncFields mirrors Stages[0]) for LOI
// and TEI, and registers BOTH halves as DockedComponents carrying their
// per-stage breakdown. The LM then peels off as a 2-stage craft via the
// existing Undock (docking.go) for the lunar descent; the SM/CM core
// survives. This is the docking machinery already in use, not new flight
// semantics — DockCrafts would build the identical composite from a
// hand-flown flip.
func (w *World) Transpose(craftIdx int) error {
	if err := w.TransposeRefusal(craftIdx); err != nil {
		return err
	}
	c := w.Crafts[craftIdx]

	// Own backing arrays so the two halves don't alias the soon-rebuilt
	// c.Stages.
	lmStages := append([]spacecraft.Stage(nil), c.Stages[0:2]...)   // Descent, Ascent
	coreStages := append([]spacecraft.Stage(nil), c.Stages[2:4]...) // SM, CM

	// Register both halves as docked components (identity + per-stage
	// breakdown) so Undock can restore them. Order = the reordered
	// Stages concatenation: core first, LM appended on the nose.
	core := dockedComponentFromStages(coreStages, "CSM", c.Role)
	lm := dockedComponentFromStages(lmStages, "LM", "lander")

	// Reorder the live craft so the SM is the firing engine.
	c.Stages = append(append([]spacecraft.Stage(nil), coreStages...), lmStages...)
	c.DockedComponents = []spacecraft.DockedComponent{core, lm}
	c.Name = "CSM" // flying as the CSM core now
	// Clear any leftover DecouplePlan (the loadout's trailing LM-group
	// "2" if the player transposed instead of staging the LM off). Post-
	// transposition the LM leaves via Undock and the SM/CM core stages
	// one-at-a-time (SM jettison after TEI, then the CM re-enters); a
	// stale "2" here would pop the [SM, CM] core as a group on the next
	// space press.
	c.DecouplePlan = nil
	c.SyncFields()
	c.State.M = c.TotalMass()
	Recenter(c)
	return nil
}

// dockedComponentFromStages builds a DockedComponent (identity + full
// per-stage breakdown) from a contiguous stage group, deriving the
// component's glyph/color/loadout from the group's bottom stage and its
// summed mass/engine mirrors via SyncFields. Used by Transpose to wrap
// the CSM core and the LM nose payload so the existing Undock restores
// each as a correct multi-stage craft. v0.12 / ADR 0009.
func dockedComponentFromStages(stages []spacecraft.Stage, name, role string) spacecraft.DockedComponent {
	bottom := stages[0]
	tmp := &spacecraft.Spacecraft{
		Name:      name,
		Role:      role,
		Glyph:     bottom.Glyph,
		Color:     bottom.Color,
		LoadoutID: bottom.LoadoutID,
		Stages:    append([]spacecraft.Stage(nil), stages...),
	}
	tmp.SyncFields()
	return tmp.AsDockedComponent()
}

// BoosterSolidsLit reports the ADR 0058 refusal condition: the bottom stage
// is marked, solid and has fuel, and the vessel is mid-burn.
func BoosterSolidsLit(c *spacecraft.Spacecraft) bool {
	if c == nil || len(c.Stages) == 0 {
		return false
	}
	b := c.Stages[0]
	return b.LitWithAbove && b.FuelType == spacecraft.FuelTypeSolid && b.FuelMass > 0 && StackMidBurn(c)
}

// splitBoosterStage returns the two halves of a booster stage (ADR 0058
// decision 5): the extensive fields and the sprite width halve, Isp, RCSIsp and
// BallisticCoefficient (C_D·A/m, both halve) stay, and the halves are
// plain debris: unmarked and with no command source.
func splitBoosterStage(s spacecraft.Stage) [2]spacecraft.Stage {
	s.DryMass /= 2
	s.FuelMass /= 2
	s.FuelCapacity /= 2
	s.Thrust /= 2
	s.ThrustVac /= 2
	s.MonopropMass /= 2
	s.MonopropCap /= 2
	s.RCSThrust /= 2
	s.CargoKg /= 2
	s.HoldKg /= 2
	s.LaunchSpriteWidthPx = max(1, s.LaunchSpriteWidthPx/2) // one side column of the pair (decision 10)
	s.LitWithAbove = false
	s.BoosterHalf = true // the mark a save keeps (schema 25)
	if !(s.CanSoftLand && s.Thrust > 0 && spacecraft.IsCommandSource(s.CommandSource)) {
		s.CommandSource = spacecraft.CommandNone
	}
	return [2]spacecraft.Stage{s, s}
}

// placeBoosterHalf moves booster half k (0 or 1) stagingSeparationM to its
// side of the velocity vector, in the orbital plane, with a sideways push of
// stagingPushVMS on top of the usual retrograde one, so the pair never share
// a cell. A landed parent keeps buildJettisonedCraft's pinned placement.
func placeBoosterHalf(b, parent *spacecraft.Spacecraft, k int) {
	if parent.Landed {
		return
	}
	side := 1.0
	if k == 1 {
		side = -1
	}
	v := parent.State.V
	if v.Norm() == 0 {
		v = orbital.Vec3{X: 1} // degenerate: any direction in the plane is as good
	}
	lat := parent.State.R.Cross(v).Cross(v).Unit() // in-plane, perpendicular to v (radial)
	if lat.Norm() == 0 {
		lat = orbital.Vec3{Z: 1}
	}
	b.State.R = b.State.R.Add(lat.Scale(side * stagingSeparationM))
	b.State.V = b.State.V.Add(lat.Scale(side * stagingPushVMS))
}

// uniqueName returns name when no vessel on the slate has it, else the
// usual -N spawn suffix (ADR 0058: booster names bypass nextCraftName).
func (w *World) uniqueName(name string) string {
	for _, c := range w.Crafts {
		if c != nil && c.Name == name {
			return w.nextCraftName(name)
		}
	}
	return name
}
