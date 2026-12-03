package sim

import (
	"time"

	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// localReArm is the same-World mirror of the cross-player re-arm-by-leaving
// latch (ADR 0038 §5, internal/relay/dock.go's DockCooldown) for a pair of
// craft that just came apart in THIS World's own slate. #343: the
// cross-player path already refuses a fresh Claim between the same pair
// until they clear ReArmDistM (or ReArmCeiling of sim-time passes with the
// range unreadable) — the local path had no such memory at all, so once the
// initial separation push closed again (secular drift, or two vessels that
// simply drift together for unrelated reasons) checkDocking re-fused them
// with nothing standing in the way.
//
// Held only in memory — never persisted. Undock's along-track push (#343)
// means the pair's positions diverge secularly rather than closing on a
// fixed schedule, so a latch that resets across a save/load costs nothing
// worth a save-schema bump for.
type localReArm struct {
	idA, idB   uint64
	releasedAt time.Time
}

// Undock opens the newest seam of the composite at idx (ADR 0063 §4): the
// last component docked leaves as one vessel, where its hull was drawn (nose
// to the seam, pointing back along -a_hat), and the two parts open at
// UndockSpringMS relative, shared by mass (the "spring release", ADR 0053
// "Settled here" item 4, ADR 0063 §8). The flown vessel keeps its ID and
// slate slot (so its recording and target carry on), the released one gets
// the ID it docked with, and each takes back the hold it flew before the
// latch (§5, §7). With three or more components the rest stays a composite;
// press again for the next seam. A re-arm latch keeps the pair from
// re-capturing at once. Each released component inherits its share of the
// live Fuel + Monoprop pools (per-stage when the record tiles).
//
// No-op when the craft has no DockedComponents. Active idx stays on the flown
// vessel. A two-piece split drops the composite's Nodes / ActiveBurn /
// ManualBurn / EngineMode (they were tied to the composite); a kept composite
// keeps them.
func (w *World) Undock(idx int) bool { return w.undockSplit(idx, false) }

// undockSplit is the split Undock and ReleaseBatch share. batch swaps the
// spring for the rotation fan (batch_fan.go), names and appends the pieces
// above the lead, stamps the batch id and the clamp exemption, and records one
// deploy per piece (ADR 0059 decision 3).
func (w *World) undockSplit(idx int, batch bool) bool {
	// A stack that lost bottom stages without its breakdown following (a
	// state a pre-#707 build could produce) is repaired first, so it tiles.
	if idx >= 0 && idx < len(w.Crafts) {
		w.Crafts[idx].ReconcileDockedComponents()
	}
	if w.UndockRefusal(idx) != "" {
		return false
	}
	c := w.Crafts[idx]
	// ADR 0073 decision 4: a spiral on the stack ends before it splits, so
	// neither piece carries the order.
	w.StopRaise(idx)

	// v0.12 / ADR 0009: decide whether the composite carries a full
	// per-component stage breakdown. When every component records its
	// Stages and the counts tile the composite's live Stages exactly
	// (Σ len(comp.Stages) == len(c.Stages)), we partition the LIVE
	// stages back to each component — preserving multi-stage structure
	// (the Apollo LM = Descent + Ascent) and, crucially, CURRENT fuel.
	// The firing Stages[0] is drained while docked (LOI burns the SM),
	// so the dock-time snapshot fuel is stale; the live slice is not.
	// DockCrafts/Transpose both build c.Stages as the in-order
	// concatenation of the components' stages, so sequential slicing is
	// exact. Falls back to the legacy single-stage prorate rebuild when
	// any component predates the breakdown (old saves) or the counts
	// don't tile — preserving back-compat.
	useBreakdown := true
	var stageSum int
	for _, comp := range c.DockedComponents {
		if len(comp.Stages) == 0 {
			useBreakdown = false
			break
		}
		stageSum += len(comp.Stages)
	}
	if stageSum != len(c.Stages) {
		useBreakdown = false
	}

	// Compute total capacity sums for the legacy share calculation.
	var totalCapFuel, totalCapMono float64
	for _, comp := range c.DockedComponents {
		totalCapFuel += comp.FuelCapacity
		totalCapMono += comp.MonopropCapacity
	}

	// ADR 0053 "Settled here" item 4: the pair parts along the seam, from the
	// seam. The lead (component 0) keeps its state; every component above it
	// is placed where its hull was drawn (the composite sprite draws it nose
	// to the seam, flipped: ComposeLaunchSprite's seams) and pushed
	// UndockSpringMS along +a_hat relative to the one below, nose pointing
	// back along -a_hat. No teleport: the hulls start in contact and open
	// into a gap the pilot can watch. The re-arm latch below, not distance,
	// keeps them from re-fusing; with a 0.5 m / 4 degree gate an accidental
	// re-dock needs a flown approach anyway (#343's secular-drift worry).
	axis := stackAxis(c)
	seams := DockSeams(c)

	// ADR 0063 §4: U opens the newest seam only. The last component docked
	// leaves as one vessel; the rest stays a composite (batch and the legacy
	// flat rebuild below still release every component).
	// shortcut: a pre-breakdown record (no per-stage tiling) with 3+ components
	// releases them all, spring i x 0.05, as before; upgrade if such saves matter.
	if !batch && useBreakdown {
		return w.releaseNewestSeam(idx, c, axis)
	}

	restored := make([]*spacecraft.Spacecraft, 0, len(c.DockedComponents))
	stageOffset := 0 // running index into c.Stages for the breakdown path
	for i, comp := range c.DockedComponents {
		var stages []spacecraft.Stage
		if useBreakdown {
			// Multi-stage path: peel the next len(comp.Stages) LIVE
			// stages off the composite (own backing array so the
			// restored craft doesn't alias the soon-discarded composite).
			cnt := len(comp.Stages)
			stages = append([]spacecraft.Stage(nil), c.Stages[stageOffset:stageOffset+cnt]...)
			stageOffset += cnt
		} else {
			stages = w.legacyComponentStages(c, comp, totalCapFuel, totalCapMono)
		}
		r, v, att := c.State.R, c.State.V, c.CurrentAttitudeDir
		if i > 0 {
			// Where this component's bottom row was drawn: the composite
			// sprite reflects it, so its row 0 sits at the TOP of its block.
			if useBreakdown {
				if len(c.Stages[:stageOffset]) > 0 {
					r = r.Add(axis.Scale(StackLengthM(c.Stages[:stageOffset], seams) - DockStrideM))
				}
			}
			if !batch {
				v = v.Add(axis.Scale(float64(i) * UndockSpringMS))
			}
			att = axis.Scale(-1)
		}
		s := w.restoreComponentCraft(c, comp, stages, r, v)
		s.CurrentAttitudeDir = att
		if batch {
			// A held stack stays a stack: the pieces keep the composite's
			// pointing mode, and a one-row piece (its hull is the same both
			// ways round) keeps the stack's direction, so a radial hold does
			// not swing 24 hulls round through the carrier's nose.
			s.AttitudeMode = c.AttitudeMode
			if StackRows(stages) == 1 {
				s.CurrentAttitudeDir = axis
			}
		}
		restored = append(restored, s)
	}

	if batch {
		w.applyBatchFan(c, restored, axis)
	}

	// ADR 0063 §5: the flown vessel keeps the composite's ID, every other
	// piece the ID it docked with (a fresh stamp only for a record without one).
	restored[0].ID = c.ID
	for i, s := range restored[1:] {
		s.ID = c.DockedComponents[i+1].CraftID
		w.claimCraftID(s)
	}
	w.armLocalReArms(restored)

	if batch {
		// The lead replaces the composite in place so digit slots keep their
		// vessels; the pieces follow at the end of the slate (ADR 0059 Q9 C).
		for _, s := range restored[1:] {
			s.Name = w.nextCraftName(s.Name)
		}
		w.stampBatch(c, restored)
		w.Crafts[idx] = restored[0]
		w.Crafts = append(w.Crafts, restored[1:]...)
		for range restored[1:] {
			w.RecordAction(missions.ActionDeploy)
		}
	} else {
		// Replace composite slot with restored components in place.
		tail := append([]*spacecraft.Spacecraft{}, w.Crafts[idx+1:]...)
		w.Crafts = append(w.Crafts[:idx], restored...)
		w.Crafts = append(w.Crafts, tail...)
	}

	// Active craft becomes the first restored component (matches
	// the "you keep flying the lead vessel" convention from
	// DockCrafts).
	w.SetActiveCraftIdx(idx)
	w.StopManualBurn()
	if !batch {
		for i, s := range restored {
			w.restoreHold(s, c.DockedComponents[i].AttitudeMode, i == 0)
		}
	}
	w.recordSplit(restored, c.Name, batch)
	return true
}

// legacyComponentStages rebuilds a one-element Stages slice from the flat
// DockedComponent record, prorating the composite's pooled fuel/monoprop by
// pre-dock capacity (a record that predates the per-stage breakdown).
func (w *World) legacyComponentStages(c *spacecraft.Spacecraft, comp spacecraft.DockedComponent, totalCapFuel, totalCapMono float64) []spacecraft.Stage {
	var fuelShare, monoShare float64
	if totalCapFuel > 0 {
		fuelShare = c.Fuel * (comp.FuelCapacity / totalCapFuel)
	}
	if totalCapMono > 0 {
		monoShare = c.Monoprop * (comp.MonopropCapacity / totalCapMono)
	}
	// The rebuild must not strip the component's hardware: carry the
	// command source, antenna and ports of whatever stages it recorded
	// (#707), else the catalog ports of its loadout for a pre-breakdown
	// flat record (#683; the Stage.Ports() name lookup is gone).
	cmd, antKind, antRange, ports := spacecraft.PartsOfStages(comp.Stages)
	if len(comp.Stages) == 0 {
		ports = spacecraft.LookupCatalogPorts(comp.LoadoutID, comp.Name)
	}
	return []spacecraft.Stage{{
		CommandSource: cmd,
		AntennaKind:   antKind,
		AntennaRangeM: antRange,
		PartPorts:     ports,
		LoadoutID:     comp.LoadoutID,
		Name:          comp.Name,
		Glyph:         comp.Glyph,
		Color:         comp.Color,
		DryMass:       comp.DryMass,
		FuelMass:      fuelShare,
		FuelCapacity:  comp.FuelCapacity,
		Thrust:        comp.Thrust,
		Isp:           comp.Isp,
		MonopropMass:  monoShare,
		MonopropCap:   comp.MonopropCapacity,
		RCSThrust:     comp.RCSThrust,
		RCSIsp:        comp.RCSIsp,
		// v0.12 Slice 3 (ADR 0008): restore the surface-arrival
		// capabilities so an undocked lander / chute capsule keeps
		// its soft-land / parachute qualification. SyncFields below
		// re-derives the flat mirrors from this Stages[0].
		CanSoftLand:  comp.CanSoftLand,
		HasParachute: comp.HasParachute,
	}}
}

// releaseNewestSeam is the ADR 0063 §4-§8 release: the block docked last (from
// NewestSeamStart to the top) leaves as one vessel, straight back along the
// stack axis at the shared spring, with its own internal seams kept when it is
// several components; the flown vessel keeps its ID, its place in the slate,
// and (when more than one component is left) the composite itself. Needs the
// per-stage breakdown (undockSplit's useBreakdown).
func (w *World) releaseNewestSeam(idx int, c *spacecraft.Spacecraft, axis orbital.Vec3) bool {
	k := c.NewestSeamStart()
	blockComps := append([]spacecraft.DockedComponent(nil), c.DockedComponents[k:]...)
	keep := 0
	for _, comp := range c.DockedComponents[:k] {
		keep += len(comp.Stages)
	}
	top := blockComps[0]
	// Where the released hull was drawn: its bottom row sits at the top of
	// the stack's block (the composite sprite reflects it).
	r := c.State.R
	if StackRows(c.Stages) > 0 {
		r = r.Add(axis.Scale(StackLengthM(c.Stages, DockSeams(c)) - DockStrideM))
	}
	blockStages := append([]spacecraft.Stage(nil), c.Stages[keep:]...)
	released := w.restoreComponentCraft(c, top, blockStages, r, c.State.V)
	if len(blockComps) > 1 {
		released.DockedComponents = blockComps // its own seams come back with it
	}
	released.CurrentAttitudeDir = axis.Scale(-1)
	released.ID = top.CraftID
	w.claimCraftID(released)

	var lead *spacecraft.Spacecraft
	if k == 1 {
		lead = w.restoreComponentCraft(c, c.DockedComponents[0], append([]spacecraft.Stage(nil), c.Stages[:keep]...), c.State.R, c.State.V)
		lead.CurrentAttitudeDir = c.CurrentAttitudeDir
		// The flown vessel's launch bookkeeping rides along so its recording
		// (same file, same ID) keeps its T+ clock and header facts.
		lead.LiftoffSimTime, lead.HasLaunchSite = c.LiftoffSimTime, c.HasLaunchSite
		lead.LaunchLatDeg, lead.LaunchLonDeg = c.LaunchLatDeg, c.LaunchLonDeg
	} else {
		// Two or more left: the composite shrinks in place (as Deploy does).
		lead = c
		lead.Stages = append([]spacecraft.Stage(nil), c.Stages[:keep]...)
		lead.DockedComponents = append([]spacecraft.DockedComponent(nil), c.DockedComponents[:k]...)
		lead.NewestSeam = 0 // the history before this seam is not recorded
		lead.SyncFields()
		lead.State.M = lead.TotalMass()
	}
	lead.ID = c.ID

	// §8: the spring is shared by mass; the lead side is the kept composite.
	mLead, mTop := lead.TotalMass(), released.TotalMass()
	if mTot := mLead + mTop; mTot > 0 {
		lead.State.V = c.State.V.Add(axis.Scale(-mTop / mTot * UndockSpringMS))
		released.State.V = c.State.V.Add(axis.Scale(mLead / mTot * UndockSpringMS))
	}
	w.armLocalReArms([]*spacecraft.Spacecraft{lead, released})

	if lead == c {
		w.Crafts = append(w.Crafts[:idx+1], append([]*spacecraft.Spacecraft{released}, w.Crafts[idx+1:]...)...)
	} else {
		tail := append([]*spacecraft.Spacecraft{}, w.Crafts[idx+1:]...)
		w.Crafts = append(append(w.Crafts[:idx], lead, released), tail...)
	}
	w.SetActiveCraftIdx(idx)
	w.StopManualBurn()
	if lead != c { // a kept composite keeps the hold it is flying
		w.restoreHold(lead, c.DockedComponents[0].AttitudeMode, true)
	}
	// The released vessel holds still: a restored orbit-relative hold turns
	// with the orbit and swings a long hull's port across your path (v0.64.0
	// playtest, Apollo's port 13 m off in 80 s).
	released.HoldInertial()
	w.recordSplit([]*spacecraft.Spacecraft{lead, released}, c.Name, false)
	return true
}

// armLocalReArms is #343's latch for every pair among the just-restored
// pieces, mirroring the cross-player DockCooldown latch's shape: checkDocking
// refuses to re-fuse any of these pairs until their ports have separated past
// ReArmDistM or ReArmCeiling of sim-time has passed, regardless of what the
// proximity gates alone say.
func (w *World) armLocalReArms(restored []*spacecraft.Spacecraft) {
	var releasedAt time.Time
	if w.Clock != nil {
		releasedAt = w.Clock.SimTime
	}
	for i := 0; i < len(restored); i++ {
		for j := i + 1; j < len(restored); j++ {
			w.localReArms = append(w.localReArms, localReArm{
				idA: restored[i].ID, idB: restored[j].ID, releasedAt: releasedAt,
			})
		}
	}
}

// restoreHold gives a restored piece the hold it flew the tick before the
// latch (ADR 0063 §7; nil is a record from an older save and comes back
// Inertial, at the piece's own nose). The flown vessel (already Active) gets
// NavPort back with a port hold when its restored target has a port; a port
// hold with no port to hold, and any port hold on a non-flown piece (it has no
// target), falls to Inertial so nothing points nowhere.
func (w *World) restoreHold(s *spacecraft.Spacecraft, rec *spacecraft.BurnMode, flown bool) {
	mode := spacecraft.BurnInertial
	if rec != nil {
		mode = *rec
	}
	if spacecraft.IsPortMode(mode) {
		if !flown || !w.TargetHasPort() {
			mode = spacecraft.BurnInertial
		} else {
			w.setNavMode(NavPort)
		}
	}
	if mode == spacecraft.BurnInertial {
		s.HoldInertial()
	} else {
		s.AttitudeMode = mode
	}
}

// UndockRefusal says, in the player's words, why Undock(idx) will refuse — or
// "" when it will split the composite. It is exhaustive over Undock's false
// paths BY CONSTRUCTION: Undock consults it instead of re-deriving the
// conditions, so the two cannot drift and a refused `U` can never be silent
// (#308 — live, a legitimate refusal read as "undock is broken" and cost an
// evening of diagnosis from the wrong premise).
//
// Each string names the situation and, where there is one, the way out. The
// caller renders it verbatim.
func (w *World) UndockRefusal(idx int) string {
	if idx < 0 || idx >= len(w.Crafts) || w.Crafts[idx] == nil {
		return "undock: no vessel selected"
	}
	c := w.Crafts[idx]
	if len(c.DockedComponents) < 2 {
		return "undock: nothing is docked to this vessel"
	}
	// v0.28 S5: a cross-player stack must not be split locally — that would
	// clone the guest's craft into this (the owner's) World while the guest
	// still believes it's docked. The guest undocks their own component
	// through the dock ledger (UndockGuest); this local path handles only
	// same-player composites (every component owned by this World).
	if StackHasGuest(c) {
		return "undock: cross-player stack — the guest releases it from their seat"
	}
	return ""
}

// radialOutUnit returns the unit vector pointing radially outward from the
// craft's primary (its position direction), or +X when the craft sits exactly
// at the origin. Shared by Deploy for its separation push, and by
// progradeUnit below as the fallback when velocity can't define a direction.
func radialOutUnit(c *spacecraft.Spacecraft) orbital.Vec3 {
	r := c.State.R
	if r.Norm() > 0 {
		return r.Scale(1 / r.Norm())
	}
	return orbital.Vec3{X: 1}
}

// progradeUnit returns the unit vector along the craft's current velocity
// (prograde) direction, falling back to radialOutUnit when the craft has no
// velocity to define one (e.g. landed at a pole, V≈0). Shared by Undock's
// local split and SeparationPush for the along-track separation push (#343):
// a purely radial push and position offset leaves a pair on slightly
// different orbital energy, whose secular along-track drift can still carry
// them back inside the docking gates after the fact; pushing along the
// velocity vector instead deliberately changes semi-major axis, so the
// separation it creates grows rather than reversing.
func progradeUnit(c *spacecraft.Spacecraft) orbital.Vec3 {
	v := c.State.V
	if v.Norm() > 0 {
		return v.Scale(1 / v.Norm())
	}
	return radialOutUnit(c)
}

// restoreComponentCraft synthesizes a standalone *Spacecraft from a docked
// component and the LIVE stages peeled off the composite, placed at (r, v).
// Shared by Undock (releases every component) and Deploy (pops the top
// payload). v0.23 / ADR 0028.
//
// ADR 0027: every other vessel-construction path (NewFromLoadout /
// NewFromStages / save-load) backfills a command source on a command-less
// stack so it stays controllable. A released component must too — otherwise a
// payload whose own stages carry no command source (an uncrewed custom
// payload, a legacy single-stage rebuild) derives Controllable=false and
// becomes unflyable debris. EnsureCommandSource is a no-op when the component
// already carries one (a crewed cabin), so it never overrides authored roles.
func (w *World) restoreComponentCraft(c *spacecraft.Spacecraft, comp spacecraft.DockedComponent, stages []spacecraft.Stage, r, v orbital.Vec3) *spacecraft.Spacecraft {
	s := &spacecraft.Spacecraft{
		Name:      comp.Name,
		LoadoutID: comp.LoadoutID,
		Role:      comp.Role,
		Glyph:     comp.Glyph,
		Color:     comp.Color,
		Throttle:  1.0,
		Stages:    stages,
		Primary:   c.Primary,
		// v0.16 / ADR 0015: a released component stays in the composite's System.
		SystemIdx: c.SystemIdx,
		State:     physics.StateVector{R: r, V: v},
	}
	spacecraft.EnsureCommandSource(s)
	s.SyncFields()
	s.State.M = s.TotalMass()
	return s
}

// deployablePayload is Deploy's precondition, factored out so the UI can
// ask "would Deploy refuse?" before it asks the player to confirm (ADR 0052
// decision 7: refusal first, then the ask). Returns the carrier, the top
// payload component, and whether a Deploy would succeed.
func (w *World) deployablePayload(idx int) (*spacecraft.Spacecraft, spacecraft.DockedComponent, bool) {
	if idx < 0 || idx >= len(w.Crafts) {
		return nil, spacecraft.DockedComponent{}, false
	}
	c := w.Crafts[idx]
	if c == nil || len(c.DockedComponents) < 2 {
		return nil, spacecraft.DockedComponent{}, false
	}
	// The top payload is the last component; its live stages are the top of
	// the composite's Stages (newCustomCraft / DockCrafts / Transpose all build
	// Stages as the in-order concatenation of the components, bottom-to-top).
	top := c.DockedComponents[len(c.DockedComponents)-1]
	cnt := len(top.Stages)
	if cnt <= 0 || cnt >= len(c.Stages) {
		// Malformed component breakdown (no per-stage record, or it claims the
		// whole stack) — refuse rather than strand the carrier. The legacy
		// single-stage prorate path Undock falls back to isn't reachable for
		// deployable composites, which always carry full Stages breakdowns.
		return nil, spacecraft.DockedComponent{}, false
	}
	return c, top, true
}

// DeployPayloadName names the payload Deploy would release from the craft
// at idx, and reports false when Deploy would refuse (nothing is changed
// either way).
func (w *World) DeployPayloadName(idx int) (string, bool) {
	_, top, ok := w.deployablePayload(idx)
	if !ok {
		return "", false
	}
	return top.Name, true
}

// Deploy releases the **topmost** nose payload of the composite at idx as its
// own craft while keeping the carrier active — the drop-and-continue verb for
// constellations and tugs (ADR 0028 decisions 3/4/7). Each press pops one
// payload: the last DockedComponent (the top of the stack) is peeled off,
// leaving the carrier flying with one fewer payload; once only the carrier
// core remains it reverts to a plain craft. Emits the `deploy` semantic
// action (ADR 0025 vocab) for the mission model.
//
// Contrast with Undock, which explodes the whole composite at once and
// switches the active craft to a released component. Deploy reuses Undock's
// per-component synthesis (separation push, command-source backfill, stable
// ID) via restoreComponentCraft but releases just the top and never changes
// the active craft. No-op (returns false) when the craft is not a loaded
// composite (fewer than two components). v0.23 / ADR 0028 C3-2.
func (w *World) Deploy(idx int) bool {
	c, top, ok := w.deployablePayload(idx)
	if !ok {
		return false
	}
	cnt := len(top.Stages)
	keep := len(c.Stages) - cnt
	payloadStages := append([]spacecraft.Stage(nil), c.Stages[keep:]...)

	// Push the payload clear of the auto-dock proximity gate, or checkDocking
	// re-fuses it onto the carrier next tick and the deploy silently undoes
	// itself. The carrier holds its state, so the whole gap is this one-sided
	// push — it must exceed DockingDistM, unlike Undock's symmetric ±spread
	// (two components, ~2× the per-side offset). Exceed DockingVMS too so the
	// velocity gate independently keeps them apart as they drift.
	const (
		separationM = DockingDistM * 1.5 // 75 m > the 50 m proximity gate
		pushVMS     = DockingVMS * 1.5   // 0.15 m/s > the 0.1 m/s velocity gate
	)
	radialOut := radialOutUnit(c)
	released := w.restoreComponentCraft(c, top, payloadStages,
		c.State.R.Add(radialOut.Scale(separationM)),
		c.State.V.Add(radialOut.Scale(pushVMS)))
	// Unique slate name (Relay Comsat-1, -2, …) so a constellation of identical
	// payloads stays distinguishable in target-cycle / HUD — every other spawn
	// path (SpawnCraft, buildJettisonedCraft) names new craft this way.
	released.Name = w.nextCraftName(released.Name)
	w.stampCraftID(released) // fresh stable identity (ADR 0012)

	// Shrink the carrier: drop the top component + its stages. Own backing
	// arrays so the carrier never aliases the released payload's stages.
	c.Stages = append([]spacecraft.Stage(nil), c.Stages[:keep]...)
	c.DockedComponents = c.DockedComponents[:len(c.DockedComponents)-1]
	if len(c.DockedComponents) < 2 {
		// Only the carrier core is left — it's no longer a composite.
		c.DockedComponents = nil
	}
	c.SyncFields()
	c.State.M = c.TotalMass()

	w.Crafts = append(w.Crafts, released)
	// The carrier keeps flying — no SetActiveCraftIdx, no StopManualBurn:
	// Deploy is drop-and-continue, so an in-progress burn / planted node on
	// the carrier survives (Undock drops them because the composite ceases to
	// exist; the carrier here does not).
	w.RecordAction(missions.ActionDeploy)
	return true
}

// Docking distances and speeds. Since ADR 0053 these no longer fuse anything
// by themselves: docking is the port gate (dockGateHolds, docking_magnet.go).
// DockingDistM (50 m) is "clear of the pair": the Proximity ring, the fit
// floor, the Deploy/staging/handback push distances, the re-arm distance and
// the warp-cap zone. DockingVMS (0.1 m/s) is the gate's relative-speed term
// and the push speeds' yardstick.
const (
	DockingDistM = 50.0 // metres, the ring radius and the "clear of the pair" distance.
	DockingVMS   = 0.1  // m/s, the gate's relative-speed term.
)

// DockSeams are the stage indices where each docked component above the lead
// begins, ascending: [] for a lone vessel. They come from the composite's
// DockedComponents stage counts, the same tiling Undock relies on, and are
// nil when that record does not tile the live stack (an old save): the sprite
// then draws the plain linear stack. ComposeLaunchSprite flips every block
// above a seam nose to the seam (ADR 0053 "Settled here" item 1).
func DockSeams(c *spacecraft.Spacecraft) []int {
	if c == nil || len(c.DockedComponents) < 2 {
		return nil
	}
	total := 0
	for _, comp := range c.DockedComponents {
		if len(comp.Stages) == 0 {
			return nil
		}
		total += len(comp.Stages)
	}
	if total != len(c.Stages) {
		return nil
	}
	seams := make([]int, 0, len(c.DockedComponents)-1)
	at := len(c.DockedComponents[0].Stages)
	for _, comp := range c.DockedComponents[1:] {
		seams = append(seams, at)
		at += len(comp.Stages)
	}
	return seams
}

// UndockSpringMS is the Spring Release: the relative speed the two sides of
// the opened seam part at along +a_hat, shared by mass (momentum conserving,
// ADR 0063 §8; was 0.15 and all on the piece above, ADR 0053 "Settled here"
// item 4). Under the 0.10 m/s DockingVMS capture gate.
const UndockSpringMS = 0.05

// ReArmDistM is the re-arm-by-leaving distance (ADR 0038 §5, amended
// 2026-10-25 for #794): once a pair undocks, a fresh dock between the SAME
// pair is refused until their PORTS have been more than this far apart, "back
// away first, then you can dock again", a rule with no invisible timer for a
// drift-back to silently outlast. Measured port to port (PortGapM), not
// anchor to anchor, and sized for the 0.5 m port gate: the old 100 m anchor
// distance was sized for the 50 m click, kept a released piece latched while
// the ring showed every term met, and was already 43 m at port contact on a
// CSM against an S-IVB+LM stack.
const ReArmDistM = 5.0

// ReArmCeiling bounds how long a re-arm latch may hold when the distance it
// waits on can never be read (#326). The latch clears on a POSITIVE range
// reading, and a partner who is landed, in another system, in another SOI, or
// simply not reporting yields no reading at all — so the ordinary reason to
// undock (one of you leaves) is exactly the case that holds the latch open
// forever, and a restart re-seeds it from disk with an empty report store.
//
// Measured in SIM-time against the release stamp the record already carries,
// not wall time: the latch is a statement about the pair's flight ("back away
// first"), and sim-time is the clock that flight happens on — under warp a
// pair who have not separated in ten minutes of flying are not about to. It
// costs nothing durable, since the stamp is a field the record already
// persists. Far beyond ADR 0038 §5's "silent instant re-fuse" worry, so it
// cannot expire a latch that is still doing its job; short enough that a
// vessel is never un-dockable for a session.
const ReArmCeiling = 10 * time.Minute

// pruneLocalReArms drops any local re-arm latch (#343) whose pair has
// separated past ReArmDistM, has outlived ReArmCeiling of sim-time since
// release, or names a craft no longer on the slate (staged / ended flight —
// nothing left to guard). Same shape as the cross-player reconcileCooldown,
// run once per checkDocking pass rather than per candidate pair.
func (w *World) pruneLocalReArms() {
	if len(w.localReArms) == 0 {
		return
	}
	kept := w.localReArms[:0]
	for _, r := range w.localReArms {
		if w.Clock != nil && !r.releasedAt.IsZero() && w.Clock.SimTime.Sub(r.releasedAt) > ReArmCeiling {
			continue
		}
		aC, _, aOK := w.craftByID(r.idA)
		bC, _, bOK := w.craftByID(r.idB)
		if !aOK || !bOK {
			continue
		}
		// An unreadable port gap (no port, or a nose not yet initialised) is
		// no evidence of separation: the latch holds, as the cross-player one
		// does, until the ceiling.
		ga, gb := VesselPortGeometry(aC), VesselPortGeometry(bC)
		if gap, ok := PortGapM(ga, aC.State.R, gb, bC.State.R); ok && gap > ReArmDistM {
			continue // cleared — the pair backed apart, latch has done its job
		}
		// A pair that provably cannot dock (a known shape with no port, like
		// every Starlink in a released batch) has nothing to guard.
		if (ga.Known && !ga.HasPort()) || (gb.Known && !gb.HasPort()) {
			continue
		}
		kept = append(kept, r)
	}
	w.localReArms = kept
}

// isLocalReArmed reports whether idA/idB currently hold a same-World re-arm
// latch (#343) — true holds the pair apart from checkDocking's auto-fuse
// regardless of what the proximity gates say. Assumes pruneLocalReArms has
// already run this tick.
func (w *World) isLocalReArmed(idA, idB uint64) bool {
	for _, r := range w.localReArms {
		if (r.idA == idA && r.idB == idB) || (r.idA == idB && r.idB == idA) {
			return true
		}
	}
	return false
}

// ReArmDocking clears the same-World re-arm latch(es) naming the active
// vessel — the flight-view `c` key's whole behaviour (#372). It is the
// explicit "yes, I meant it" a player presses instead of flying a 200 m
// round trip or waiting out ReArmCeiling. Nothing else changes: local
// docking stays automatic, so a pair already inside both proximity gates
// fuses on the very next checkDocking pass once the latch is gone, exactly
// as an un-latched approach would.
//
// When the Target slot holds a vessel, only the latch naming that EXACT
// pair clears — a targeted "yes, re-arm with them," which also refuses
// (ok=false) when that pair holds no latch even though some OTHER latch
// exists. Otherwise every latch naming the active vessel clears, which
// after an ordinary two-component undock is normally exactly one; a latch
// between two other craft (neither the active vessel) is never touched.
//
// partners names every latch actually cleared (the partner craft's Name,
// in w.localReArms order) for the caller's chip. ok is false when nothing
// was cleared, so a press with no latch held can say so rather than no-op
// silently (#372 acceptance) — a dead keypress reads as a broken key.
//
// Once cleared, the latch does not come back: pruneLocalReArms never
// re-arms one, and only a fresh Undock appends a new entry.
func (w *World) ReArmDocking() (partners []string, ok bool) {
	c := w.ActiveCraft()
	if c == nil || len(w.localReArms) == 0 {
		return nil, false
	}
	var targetID uint64
	haveTarget := w.Target.Kind == TargetCraft
	if haveTarget {
		targetID = w.Target.CraftID
	}
	kept := w.localReArms[:0]
	for _, r := range w.localReArms {
		var partnerID uint64
		switch c.ID {
		case r.idA:
			partnerID = r.idB
		case r.idB:
			partnerID = r.idA
		default:
			kept = append(kept, r) // doesn't name the active vessel — untouched
			continue
		}
		if haveTarget && partnerID != targetID {
			kept = append(kept, r) // names the active vessel but not the aimed partner
			continue
		}
		name := "partner"
		if pc, _, ok := w.craftByID(partnerID); ok {
			name = pc.Name
		}
		partners = append(partners, name)
		// Not appended to kept — this is the clear.
	}
	w.localReArms = kept
	return partners, len(partners) > 0
}

// checkDocking is the dock scan, run once per tick after integration. It
// owns the capture (ADR 0053 decision 5, docking_magnet.go): a running magnet
// pull is stepped (let go, keep pulling, or dock on completion); otherwise
// the first eligible pair that holds the port gate starts one. It no longer
// docks anything by itself, and the 50 m / 0.1 m/s click is gone. Returns
// the slate pair only on the tick a pull completes in a dock. v0.8.3+.
func (w *World) checkDocking() (int, int, bool) {
	if len(w.Crafts) < 2 {
		w.dockMagnet = nil
		return 0, 0, false
	}
	w.pruneLocalReArms()
	// A pull already running owns the tick: it either lets go, keeps
	// pulling, or completes (the dock).
	if w.dockMagnet != nil {
		return w.stepDockMagnet()
	}
	for i := 0; i < len(w.Crafts); i++ {
		a := w.Crafts[i]
		if a == nil {
			continue
		}
		for j := i + 1; j < len(w.Crafts); j++ {
			b := w.Crafts[j]
			if b == nil || !dockPairEligible(a, b) {
				continue
			}
			// ADR 0053 decision 5: the port gate, not the old 50 m / 0.1 m/s
			// click. Holding it starts the magnet; the dock is the magnet
			// completing.
			if !dockPairGateHolds(a, b) {
				continue
			}
			// #343: a just-undocked (or otherwise latched) pair stays apart
			// regardless of the gate, the local mirror of the cross-player
			// re-arm-by-leaving latch. The refusal is not silent: the port
			// row carries a standing "latched" line (#794).
			if w.isLocalReArmed(a.ID, b.ID) {
				continue
			}
			w.startDockMagnet(i, j)
			return 0, 0, false
		}
	}
	return 0, 0, false
}

// DockCrafts fuses two craft (by slate index) into a single
// composite. The lead's position (its hull does not move; ADR 0053
// "Settled here" item 1); momentum-
// conserving combination for velocity; summed pools for fuel,
// monoprop, and capacities; concatenated roles. The active
// partner's name, glyph, color, nodes, and engine state survive
// — its loadout becomes the composite's identity. The other
// partner is removed from the slate. v0.8.3+.
//
// If neither partner has a main engine, the composite ends up
// RCS-only (Thrust=0). If only one has a main, the composite
// inherits that engine (the lit stage, spacecraft.LitStageIdx: an
// engineless leader's thrust passes up to the first engine above it).
//
// ActiveCraftIdx is adjusted so the player keeps flying the
// composite (the active partner's slate position).
//
// #421: also stashes World.LastDockEvent (partner name + resulting
// component count included) for the HUD's auto-fuse announcement.
// Captured here, before fuseComposite drops the partner's slot, because
// by the time a caller further up (World.Tick) could look for it the
// slate has already changed shape and the dropped identity is gone.
func (w *World) DockCrafts(idxA, idxB int) {
	if idxA == idxB {
		return
	}
	if idxA < 0 || idxB < 0 || idxA >= len(w.Crafts) || idxB >= len(w.Crafts) {
		return
	}
	// Decide which slot owns the composite. "Lead" is the active
	// partner when either matches ActiveCraftIdx, else the first
	// argument. The composite occupies the lead's slot; the drop
	// slot is removed from the slate. v0.8.3+: pre-fix had two
	// swaps (active-canonical + idxA<idxB) that could undo each
	// other when the active partner was the higher-indexed craft.
	lead, drop := idxA, idxB
	if idxB == w.ActiveCraftIdx {
		lead, drop = idxB, idxA
	}
	partnerName := ""
	if c := w.Crafts[drop]; c != nil {
		partnerName = c.Name
	}
	// ADR 0074: the ports that meet decide the mate; the parent (the vessel
	// with more ports, a tie to the one flown) keeps its name.
	var pc *portChoice
	parentName := ""
	if a, b := w.Crafts[lead], w.Crafts[drop]; a != nil && b != nil {
		ga, gb := VesselPortGeometry(a), VesselPortGeometry(b)
		if ga.HasPort() && gb.HasPort() {
			i, j := PortPair(ga, a.State.R, gb, b.State.R, -1)
			pc = &portChoice{ga.Ports[i].Comp, ga.Ports[i].End, gb.Ports[j].Comp, gb.Ports[j].End}
		}
		parentName = a.Name
		if declaredPorts(b) > declaredPorts(a) {
			parentName = b.Name
		}
	}
	composite, newLead, ok := w.fuseCompositeWith(lead, drop, false, pc)
	if !ok || composite == nil {
		return
	}
	if parentName != "" {
		composite.Name = parentName
	}
	var when time.Time
	if w.Clock != nil {
		when = w.Clock.SimTime
	}
	w.LastDockEvent = &DockEvent{
		When:           when,
		CraftIdx:       newLead,
		PartnerIdx:     drop,
		CompositeName:  composite.Name,
		PartnerName:    partnerName,
		ComponentCount: len(composite.DockedComponents),
	}
	w.recordRowFor(composite, "dock: with "+partnerName)
}

// fuseComposite fuses the craft at dropIdx into the craft at leadIdx,
// producing one composite that keeps the LEAD's identity, and returns the
// composite plus its slate index after the drop slot is removed. Unlike
// DockCrafts (which picks lead/drop from ActiveCraftIdx), the caller fixes
// which slot leads — DockGuestCraft forces the docker to lead so the fused
// stack takes on the docker's identity and this World's ownership regardless
// of which slot is active. The mass/velocity/stage/component/reindex math is
// identical to the classic single-World dock. ok is false for invalid or nil
// slots or a zero-mass pair. v0.28 S5.
func (w *World) fuseComposite(lead, drop int) (*spacecraft.Spacecraft, int, bool) {
	return w.fuseCompositeAt(lead, drop, false)
}

// fuseCompositeAt is fuseComposite with the composite's position chosen:
// atCentroid=false keeps the LEAD's State.R (ADR 0053 "Settled here" item 1:
// the hulls stay where they were, no jump to a mass centroid a stack length
// away), the rule both the local dock and the cross-player guest dock
// (DockGuestCraft) follow; true is the legacy mass-weighted centroid, kept
// only for callers that want it.
func (w *World) fuseCompositeAt(lead, drop int, atCentroid bool) (*spacecraft.Spacecraft, int, bool) {
	return w.fuseCompositeWith(lead, drop, atCentroid, nil)
}

// portChoice is the pair of ports a dock closes: the lead's component and end,
// the drop's component and end. nil means the legacy nose to nose chain.
type portChoice struct {
	leadComp int
	leadEnd  string
	dropComp int
	dropEnd  string
}

// matedComponents is the composite's component list for a dock of the two
// vessels' components over the chosen ports. The components keep dock order
// (lead's, then drop's), so the stage order, the lit engine and what staging
// drops are what they were before the dock; only the mate record, hence the
// layout, says where the drop's components lie. A dock that is exactly the
// legacy chain (the lead's far end, the drop's nose) records no mate.
func matedComponents(lead, drop []spacecraft.DockedComponent, pc *portChoice) []spacecraft.DockedComponent {
	out := append(append([]spacecraft.DockedComponent(nil), lead...), drop...)
	if pc == nil {
		return out
	}
	legacyHost := len(lead) - 1
	hostEnd := spacecraft.PortEndTop
	if len(lead) > 1 {
		hostEnd = farEnd(effectiveMate(lead, len(lead)-1))
	}
	if len(drop) == 1 && pc.leadComp == legacyHost && pc.leadEnd == hostEnd && pc.dropEnd == spacecraft.PortEndTop {
		return out
	}
	rooted := rerootMates(drop, pc.dropComp)
	for i := range rooted {
		if m := rooted[i].Mate; m != nil {
			m.Host += len(lead)
		}
		out[len(lead)+i] = rooted[i]
	}
	out[len(lead)+pc.dropComp].Mate = &spacecraft.DockMate{End: pc.dropEnd, Host: pc.leadComp, HostEnd: pc.leadEnd}
	return out
}

// rerootMates returns comps with every seam explicit and re-rooted at root: a
// seam read from the other side swaps host and child. The order of the
// components, hence of their stages, is untouched. The root's Mate is nil.
func rerootMates(comps []spacecraft.DockedComponent, root int) []spacecraft.DockedComponent {
	type edge struct {
		child, host  int
		end, hostEnd string
	}
	var edges []edge
	for k := 1; k < len(comps); k++ {
		m := effectiveMate(comps, k)
		edges = append(edges, edge{k, m.Host, m.End, m.HostEnd})
	}
	out := append([]spacecraft.DockedComponent(nil), comps...)
	for i := range out {
		out[i].Mate = nil
	}
	seen := map[int]bool{root: true}
	queue := []int{root}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		for _, e := range edges {
			switch {
			case e.host == p && !seen[e.child]:
				seen[e.child] = true
				out[e.child].Mate = &spacecraft.DockMate{End: e.end, Host: p, HostEnd: e.hostEnd}
				queue = append(queue, e.child)
			case e.child == p && !seen[e.host]:
				seen[e.host] = true
				out[e.host].Mate = &spacecraft.DockMate{End: e.hostEnd, Host: p, HostEnd: e.end}
				queue = append(queue, e.host)
			}
		}
	}
	return out
}

// fuseCompositeWith is fuseCompositeAt with the ports that meet chosen.
func (w *World) fuseCompositeWith(lead, drop int, atCentroid bool, pc *portChoice) (*spacecraft.Spacecraft, int, bool) {
	if lead == drop || lead < 0 || drop < 0 || lead >= len(w.Crafts) || drop >= len(w.Crafts) {
		return nil, -1, false
	}
	a := w.Crafts[lead]
	b := w.Crafts[drop]
	if a == nil || b == nil {
		return nil, -1, false
	}

	mA := a.TotalMass()
	mB := b.TotalMass()
	mTotal := mA + mB
	if mTotal <= 0 {
		return nil, -1, false
	}

	composite := *a // shallow copy preserves the lead partner's identity.
	// ADR 0063 §1: a composite exposes no port, so a Port* hold becomes
	// Inertial here and the stack keeps its nose (no slew toward prograde).
	if spacecraft.IsPortMode(composite.AttitudeMode) {
		composite.HoldInertial()
	}

	// v0.9.1+: composite Stages = lead's stages with the partner's
	// stages appended on top. Resolves scoping #4 (composite-craft
	// mass distribution): the appended-on-top order means undocking
	// can split correctly along stage boundaries — the partner's
	// stages were higher up in the stack post-dock, so they peel off
	// as a unit when Undock fires.
	//
	// The bottom stage of the composite is unchanged (it's still
	// `a`'s bottom — the active partner's currently-firing engine).
	// Composite thrust / Isp accessors degenerate cleanly because
	// SyncFields reads the lit stage (the lowest stage with an engine,
	// Stages[0] when the lead is powered) for engine numbers; the
	// player keeps firing the same engine they were before docking.
	//
	// For the **composite-as-a-whole** thrust + Isp readout (which
	// the v0.9 plan §"Code surface (composite-craft post-docking)"
	// committed to "sum thrust, mass-weighted Isp"), see
	// CompositeEngineSummary below — it walks the full Stages slice
	// for any consumer that wants the pooled-engine view rather than
	// the bottom-stage view. Pre-v0.9.1 callers that read c.Thrust /
	// c.Isp keep getting the bottom-stage values (back-compat) until
	// they migrate to the summary helper.
	composite.Stages = make([]spacecraft.Stage, 0, len(a.Stages)+len(b.Stages))
	composite.Stages = append(composite.Stages, a.Stages...)
	composite.Stages = append(composite.Stages, b.Stages...)
	composite.SyncFields()

	compR := a.State.R
	if atCentroid {
		compR = orbital.Vec3{
			X: (mA*a.State.R.X + mB*b.State.R.X) / mTotal,
			Y: (mA*a.State.R.Y + mB*b.State.R.Y) / mTotal,
			Z: (mA*a.State.R.Z + mB*b.State.R.Z) / mTotal,
		}
	}
	composite.State = physics.StateVector{
		R: compR,
		V: orbital.Vec3{
			X: (mA*a.State.V.X + mB*b.State.V.X) / mTotal,
			Y: (mA*a.State.V.Y + mB*b.State.V.Y) / mTotal,
			Z: (mA*a.State.V.Z + mB*b.State.V.Z) / mTotal,
		},
	}
	composite.State.M = composite.TotalMass()

	// Concatenate roles when distinct, e.g. "transfer-stage+lander".
	if b.Role != "" && a.Role != b.Role {
		if a.Role == "" {
			composite.Role = b.Role
		} else {
			composite.Role = a.Role + "+" + b.Role
		}
	}

	// Record component identities so Undock can restore them.
	// Flatten chained docks: if either partner was already a
	// composite, splice its components into the new list rather
	// than nesting.
	composite.DockedComponents = nil
	composite.NewestSeam = 0
	leadComps := a.DockedComponents
	if len(leadComps) == 0 {
		leadComps = []spacecraft.DockedComponent{a.AsDockedComponent()}
	}
	dropComps := b.DockedComponents
	if len(dropComps) == 0 {
		dropComps = []spacecraft.DockedComponent{b.AsDockedComponent()}
	}
	// ADR 0063 §4: the drop's block starts here, whichever vessel led.
	composite.NewestSeam = len(leadComps)
	composite.DockedComponents = matedComponents(leadComps, dropComps, pc)

	w.Crafts[lead] = &composite
	// Player ends up on the composite regardless of which slot they were
	// flying. Switch while the slate still has the drop in it: after the
	// removal the old active index can point at whichever vessel slid into
	// it, which then took the target and wrote rows into the recording.
	onStack := w.ActiveCraftIdx == lead || w.ActiveCraftIdx == drop
	if onStack {
		w.SetActiveCraftIdx(lead)
	}
	w.Crafts = append(w.Crafts[:drop], w.Crafts[drop+1:]...)

	// Re-resolve the lead index after the drop removal: if drop
	// was before lead in the slate, lead shifts down by one.
	newLead := lead
	if drop < lead {
		newLead = lead - 1
	}
	switch {
	case onStack:
		w.ActiveCraftIdx = newLead
		w.reconcileNavMode()
	case w.ActiveCraftIdx > drop:
		// Slate shifts left around the dropped slot — the active
		// craft pointer follows. Same craft, no target rebind.
		w.ActiveCraftIdx--
	}
	return &composite, newLead, true
}
