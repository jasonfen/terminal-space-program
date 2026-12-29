package save

import (
	"fmt"
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Per-craft wire conversion, lifted out of payloadFromWorld /
// worldFromPayload so ONE craft can round-trip on its own — the dock
// ledger's durable Parcels and in-flight handoffs (ADR 0040) are single
// craft parked outside any World, and the type comment on
// relay.DockRecord always said they "round-trip through the save
// package". The World-level paths call these, so a craft persisted on a
// dock record can never drift from a craft persisted in a save.

// CraftToWire projects one live craft onto its serialisable form. It is
// the exact per-craft body payloadFromWorld runs, so anything a save
// carries a Parcel carries too. Ghost refs on nodes, the active burn, and
// the craft's Target all round-trip (#294 review finding 5 retired the
// old drop-on-save behavior below the Nodes/ActiveBurn loops — see the
// comment there and on Target below): the owner fingerprint IS meaningful
// within the session it was set in, and a reconnect that re-latches
// Craft.Target back onto a ghost should re-latch a planted node's or a
// running burn's ref onto the same ghost too, not leave them silently
// zeroed while the standing lock recovers around them.
func CraftToWire(c *spacecraft.Spacecraft) Craft {
	if c == nil {
		return Craft{}
	}
	wc := Craft{
		ID:                 c.ID,
		SystemIdx:          c.SystemIdx, // v0.16 / schema v8 (ADR 0015): per-Vessel System binding.
		Name:               c.Name,
		DryMass:            c.DryMass,
		Fuel:               c.Fuel,
		Isp:                c.Isp,
		Thrust:             c.Thrust,
		PrimaryID:          c.Primary.ID,
		R:                  vec3From(c.EngineEnd()), // #1176: a save carries the engine end
		V:                  vec3From(c.State.V),
		M:                  c.State.M,
		Monoprop:           c.Monoprop,
		MonopropCapacity:   c.MonopropCapacity,
		RCSThrust:          c.RCSThrust,
		RCSIsp:             c.RCSIsp,
		AttitudeMode:       int(c.AttitudeMode),
		EngineMode:         int(c.EngineMode),
		LoadoutID:          c.LoadoutID,
		Role:               c.Role,
		Glyph:              c.Glyph,
		Color:              c.Color,
		PitchTrim:          c.PitchTrim,
		HeadingTrim:        c.HeadingTrim,
		SiteTrimBack:       c.SiteTrimBack,
		BoosterThrottle:    copyFloatPtr(c.BoosterThrottle),
		CurrentAttitudeDir: vec3From(c.CurrentAttitudeDir),
		Landed:             c.Landed,
		LaunchLatDeg:       c.LaunchLatDeg,
		LaunchLonDeg:       c.LaunchLonDeg,
		HasLaunchSite:      c.HasLaunchSite,
		Crashed:            c.Crashed,
		CanSoftLand:        c.CanSoftLand,
		OnPad:              c.OnPad,
		LandedLatDeg:       c.LandedLatDeg,
		LandedLonDeg:       c.LandedLonDeg,
		DecouplePlan:       c.DecouplePlan,
		ChuteState:         int(c.ChuteState),
	}
	if rp := c.RendezvousPlan; rp != nil {
		wc.RendezvousPlan = &RendezvousPlan{
			NodeID:           rp.NodeID,
			TriggerTimeNano:  rp.TriggerTime.UnixNano(),
			ArrivalTimeNano:  rp.ArrivalTime.UnixNano(),
			SeparationM:      rp.SeparationM,
			TargetCraftID:    rp.TargetCraftID,
			TargetGhostOwner: rp.TargetGhostOwner,
			Fired:            rp.Fired,
			BurnActive:       rp.BurnActive,
		}
	}
	// v0.9.1+: serialize Stages so v6 saves carry per-stage detail.
	// Single-stage craft still wire out a one-element Stages — round-trips
	// through the same migrate path that v5 craft fall through. Shares
	// simStagesToWire with DockedComponent.Stages so a new Stage field
	// can't be dropped from one path but not the other.
	wc.Stages = simStagesToWire(c.Stages)
	wc.NewestSeam = c.NewestSeam
	wc.PortAim = c.PortAim
	for _, dc := range c.DockedComponents {
		wc.DockedComponents = append(wc.DockedComponents, DockedComponent{
			Name:             dc.Name,
			LoadoutID:        dc.LoadoutID,
			Role:             dc.Role,
			Glyph:            dc.Glyph,
			Color:            dc.Color,
			DryMass:          dc.DryMass,
			FuelCapacity:     dc.FuelCapacity,
			MonopropCapacity: dc.MonopropCapacity,
			Isp:              dc.Isp,
			Thrust:           dc.Thrust,
			RCSThrust:        dc.RCSThrust,
			RCSIsp:           dc.RCSIsp,
			CanSoftLand:      dc.CanSoftLand,
			HasParachute:     dc.HasParachute,
			Stages:           simStagesToWire(dc.Stages),
			Owner:            dc.Owner,
			CraftID:          dc.CraftID,
			AttitudeMode:     modeToWire(dc.AttitudeMode),
			Mate:             mateToWire(dc.Mate),
			DockedEnds:       dc.DockedEnds,
		})
	}
	for _, n := range c.Nodes {
		var trigNano int64
		if !n.TriggerTime.IsZero() {
			trigNano = n.TriggerTime.UnixNano()
		}
		// #294 review finding 5: a node planted against a ghost (remote
		// player's craft) used to drop its ghost ref unconditionally on
		// save (DropGhostRef, v0.28 S4) — reasoned at the time that the
		// owner fingerprint was session-local and the TargetCraftID a
		// REMOTE id that could collide with a local id on load. That
		// reasoning is exactly what #294 already overturned for
		// Craft.Target (see below): the fingerprint round-trips fine
		// within the session it was bound in, and TargetCraftID was
		// never at risk of a local collision — ghost refs are only ever
		// resolved by (owner, craftID) pair (World.ghostByRef), never by
		// craftID alone, so a same-numbered LOCAL craft ID is never
		// confused with one. Dropping the ref here left a stale-but-
		// silent gap: Craft.Target re-latches onto the peer after a
		// reconnect, but a node planted at that same target fires with
		// TargetGhostOwner=="" and a now-locally-meaningless
		// TargetCraftID — nodeTargetRelState's owner!="" branch never
		// even runs, so it falls to the local craftByID branch and
		// (almost always) fails to find a matching local craft, ok=false.
		// See executeDueNodesFor below for the refuse-to-fire guard that
		// makes that failure safe rather than a burn against a zero state.
		wc.Nodes = append(wc.Nodes, Node{
			ID:                   n.ID,
			TriggerTimeNano:      trigNano,
			Mode:                 int(n.Mode),
			DV:                   n.DV,
			DurationNano:         int64(n.Duration),
			PrimaryID:            n.PrimaryID,
			Event:                int(n.Event),
			Throttle:             n.Throttle,
			Engine:               int(n.Engine),
			TargetCraftID:        n.TargetCraftID,
			PlaneChangeRad:       n.PlaneChangeRad,
			BurnDirUnit:          vec3From(n.BurnDirUnit),
			AdvisoryKey:          n.AdvisoryKey,
			TargetGhostOwner:     n.TargetGhostOwner,
			RendezvousArrivalSec: n.RendezvousArrivalSec,
			RendezvousOrbitLabel: n.RendezvousOrbitLabel,
			RendezvousLaps:       n.RendezvousLaps,
			EndPeriodSec:         n.EndPeriodSec,
		})
	}
	if c.ActiveBurn != nil {
		// #294 review finding 5: preserve the running burn's ghost ref too,
		// for the same reason as nodes above.
		ab := *c.ActiveBurn
		wc.ActiveBurn = &ActiveBurn{
			Mode:             int(ab.Mode),
			DVRemaining:      ab.DVRemaining,
			EndTimeNano:      ab.EndTime.UnixNano(),
			PrimaryID:        ab.PrimaryID,
			Throttle:         ab.Throttle,
			Engine:           int(ab.Engine),
			TargetCraftID:    ab.TargetCraftID,
			PlaneChangeRad:   ab.PlaneChangeRad,
			BurnDirUnit:      vec3From(ab.BurnDirUnit),
			TargetGhostOwner: ab.TargetGhostOwner,
			PlannedDV:        ab.PlannedDV,
			NodeIndex:        ab.NodeIndex,
			EndPeriodSec:     ab.EndPeriodSec,
		}
	}
	// v0.9.3 polish: per-craft Target. Skip serialising when the craft has
	// no target so untargeted craft still write out the same minimal JSON
	// they did pre-polish.
	//
	// Ghost targets (v0.27) used to be normalised to no-target here on the
	// reasoning that they're session-local and the owner fingerprint was
	// never persisted, so a saved ref could never resolve again. That
	// silently dropped a guest's cross-player rendezvous lock across every
	// reconnect that round-trips through the per-player session payload —
	// most visibly the [u] restart-to-adopt flow (#294) — while a body
	// target survived the same reconnect untouched. The fingerprint IS
	// meaningful within the session it was set in: persist it, and let the
	// ordinary "ghost not resolvable yet" tolerance every ghost-target
	// consumer already has (ResolveTargetGhost / TargetState / HUD) do the
	// re-latching once the owner's craft reports resume. A standalone save
	// loaded outside that session (or in single-player, which never sets a
	// ghost target) just carries a ref that never resolves — inert, same
	// as any other stale target.
	if c.Target.Kind != spacecraft.TargetNone {
		wc.Target = targetToWire(c.Target)
	}
	if k := c.LZClaim; k.N > 0 { // schema v24 (ADR 0068)
		wc.LZClaim = &LZClaimWire{Owner: k.Owner, SiteID: k.SiteID, N: k.N}
	}
	// ADR 0059 (schema v17): batch tag and raise order.
	wc.DeployedBy = c.DeployedBy
	wc.BatchID, wc.BatchLead, wc.Raise = c.BatchID, c.BatchLead, raiseToWire(c.Raise)
	wc.Landing = landingToWire(c.Landing) // schema v22 (ADR 0067)
	wc.NavMode = c.NavFrame               // schema v23 (ADR 0067 P22)
	wc.LaunchZoom = c.LaunchZoom          // schema v30 (#1135)
	wc.Ascent = ascentToWire(c)           // schema v29 (ADR 0081)
	wc.BatchClampExemptUntilNano = timeToNano(c.BatchClampExemptUntil)
	wc.LiftoffSimTimeNano = timeToNano(c.LiftoffSimTime) // schema v18
	return wc
}

// CraftToWireForTransfer projects one live craft onto its serialisable
// form exactly like CraftToWire, then strips every target-relative ref
// (Target, planted nodes, the active burn) before returning it — both
// ghost refs AND local craft refs. #294 review finding 3: a ghost ref is
// a (owner fingerprint, remote craft ID) pair meaningful only within the
// player's OWN world — relay.GhostsFor never emits a player's own craft
// as a ghost to itself, so the pair can never resolve anywhere else.
// CraftToWire round-tripping it is correct for a session save/
// reconnect, which stays within that same world. It is wrong for the
// dock ledger's parcel/return/transfer payloads (ADR 0040, internal/
// relay/dock_persist.go): those are delivered into a DIFFERENT player's
// world, where the ref can never resolve and — worse — can alias the
// RECIPIENT's own fingerprint (a guest craft carrying a node targeted at
// the HOST's ghost, transferred into the host's own world, now holds
// the host's own fingerprint as a "remote" ref).
//
// #294 review round 3 (finding G): a LOCAL ref (TargetGhostOwner=="")
// is just as unsafe here, for a different reason — w.AdoptCraft remaps
// only the transferred craft's OWN id, not the TargetCraftID a node or
// the active burn on it points at. A node targeting the sender's SISTER
// craft (a different local craft in the sender's own world) transfers
// with that sender-local id intact, and in the recipient's world that
// same numeric id belongs to whatever unrelated vessel happens to hold
// it — the node then resolves against, and fires at, a craft the player
// never chose. Both kinds of ref are equally meaningless once the craft
// leaves the world it was planned in, so both are stripped.
//
// The stripping itself is spacecraft.StripCrossOwnerTargetRefs — shared with
// the live (no-restart) dock-ledger delivery path in internal/relay, so the
// persisted and live paths can't drift apart on which refs count as
// target-relative.
func CraftToWireForTransfer(c *spacecraft.Spacecraft) Craft {
	return CraftToWire(spacecraft.StripCrossOwnerTargetRefs(c))
}

// CraftFromWire rehydrates one wire craft against the loaded systems. It
// is the exact per-craft body worldFromPayload runs, including every
// backfill older envelopes rely on (RCS loadout, single-stage migration,
// glyph/colour, command source). ErrCraftPrimary when the craft names a
// primary no loaded System holds.
func CraftFromWire(wc Craft, systems []bodies.System) (*spacecraft.Spacecraft, error) {
	// v0.16 / schema v8 (ADR 0015): rehydrate the Primary from the Vessel's
	// *own* System rather than scanning all systems, so a cross-System
	// body-ID collision (e.g. a user overlay) can't mis-rehydrate the
	// Primary. The v7→v8 migration has already set SystemIdx for pre-v8
	// saves; clamp a corrupt index to Sol.
	sysIdx := wc.SystemIdx
	if sysIdx < 0 || sysIdx >= len(systems) {
		sysIdx = 0
	}
	if len(systems) == 0 {
		return nil, fmt.Errorf("%w: %q (no systems loaded)", ErrCraftPrimary, wc.PrimaryID)
	}
	primaryPtr := systems[sysIdx].FindBody(wc.PrimaryID)
	if primaryPtr == nil {
		return nil, fmt.Errorf("%w: %q", ErrCraftPrimary, wc.PrimaryID)
	}
	primary := *primaryPtr
	// v0.8.0+: pre-RCS saves (v3 and earlier wire-out) carry zero RCS
	// fields. Populate from DefaultRCSLoadout(DryMass) so older saves
	// inherit a full RCS budget without a schema bump.
	monoprop := wc.Monoprop
	monoCap := wc.MonopropCapacity
	rcsThrust := wc.RCSThrust
	rcsIsp := wc.RCSIsp
	if monoCap == 0 && rcsThrust == 0 && rcsIsp == 0 {
		monoprop, monoCap, rcsThrust, rcsIsp = spacecraft.DefaultRCSLoadout(wc.DryMass)
	}
	// v0.9.1+: build Stages from the wire form, falling back to a
	// single-element migration of the v5 flat fields when the wire entry
	// doesn't carry Stages (pre-v6 saves OR v6 saves where the flat fields
	// predate the migration). Once Stages is populated, SyncFields below
	// re-derives the legacy flat fields from Stages so consumers stay
	// coherent.
	stages := wireStagesToSim(wc.Stages)
	if len(stages) == 0 {
		stages = migrateV5CraftToStages(wc, monoprop, monoCap, rcsThrust, rcsIsp)
	}
	c := &spacecraft.Spacecraft{
		ID:               wc.ID, // v7+ stable identity (ADR 0012); ensureCraftIDs stamps any zero.
		Name:             wc.Name,
		DryMass:          wc.DryMass,
		Fuel:             wc.Fuel,
		Isp:              wc.Isp,
		Thrust:           wc.Thrust,
		Throttle:         1.0, // v0.7.3+: transient.
		Monoprop:         monoprop,
		MonopropCapacity: monoCap,
		RCSThrust:        rcsThrust,
		RCSIsp:           rcsIsp,
		Stages:           stages,
		Primary:          primary,
		SystemIdx:        sysIdx, // v0.16 / schema v8 (ADR 0015): per-Vessel System binding.
		State: physics.StateVector{
			R: vec3To(wc.R),
			V: vec3To(wc.V),
			M: wc.M,
		},
		AttitudeMode:       spacecraft.BurnMode(wc.AttitudeMode),
		EngineMode:         spacecraft.EngineMode(wc.EngineMode),
		LoadoutID:          wc.LoadoutID,
		Role:               wc.Role,
		Glyph:              wc.Glyph,
		Color:              wc.Color,
		PitchTrim:          wc.PitchTrim,
		HeadingTrim:        wc.HeadingTrim,
		SiteTrimBack:       wc.SiteTrimBack,
		BoosterThrottle:    copyFloatPtr(wc.BoosterThrottle),
		CurrentAttitudeDir: vec3To(wc.CurrentAttitudeDir),
		Landed:             wc.Landed,
		LaunchLatDeg:       wc.LaunchLatDeg,
		LaunchLonDeg:       wc.LaunchLonDeg,
		HasLaunchSite:      wc.HasLaunchSite,
		Crashed:            wc.Crashed,
		CanSoftLand:        wc.CanSoftLand,
		OnPad:              wc.OnPad,
		LandedLatDeg:       wc.LandedLatDeg,
		LandedLonDeg:       wc.LandedLonDeg,
		DecouplePlan:       wc.DecouplePlan,
		ChuteState:         spacecraft.ChuteState(wc.ChuteState),
	}
	if rp := wc.RendezvousPlan; rp != nil {
		c.RendezvousPlan = &spacecraft.RendezvousPlan{
			NodeID:           rp.NodeID,
			TriggerTime:      time.Unix(0, rp.TriggerTimeNano).UTC(),
			ArrivalTime:      time.Unix(0, rp.ArrivalTimeNano).UTC(),
			SeparationM:      rp.SeparationM,
			TargetCraftID:    rp.TargetCraftID,
			TargetGhostOwner: rp.TargetGhostOwner,
			Fired:            rp.Fired,
			BurnActive:       rp.BurnActive,
		}
	}
	c.SyncFields()
	// v0.8.2+: pre-v0.8.2 saves carry no Glyph/Color; backfill from the
	// loadout catalog so older saves get the visual differentiation without
	// manual edits. LoadoutID empty is the bare S-IVB-1 (the only loadout
	// there was before v0.8.2), NOT today's default start vessel
	// (LoadoutDefaultID, the Apollo-TLI mission stack, ADR 0053 §4).
	if c.Glyph == "" || c.Color == "" {
		lookup := c.LoadoutID
		if lookup == "" {
			lookup = spacecraft.LoadoutSIVB1ID
		}
		l := spacecraft.LookupLoadout(lookup)
		if c.LoadoutID == "" {
			c.LoadoutID = l.ID
		}
		if c.Role == "" {
			c.Role = l.Role
		}
		if c.Glyph == "" {
			c.Glyph = l.Glyph
		}
		if c.Color == "" {
			c.Color = l.Color
		}
	}
	// v0.23 / ADR 0027: backfill a default command source on pre-comms craft
	// (no per-stage CommandSource) so old saves stay controllable; the Role
	// resolved above decides crewed vs probe. No-op for post-comms saves
	// whose stages already carry the attribute.
	restoreCatalogAntennas(c)
	restoreCatalogRCS(c)
	spacecraft.EnsureCommandSource(c)
	c.SyncFields()
	c.NewestSeam = wc.NewestSeam
	for _, dc := range wc.DockedComponents {
		c.DockedComponents = append(c.DockedComponents, spacecraft.DockedComponent{
			Name:             dc.Name,
			LoadoutID:        dc.LoadoutID,
			Role:             dc.Role,
			Glyph:            dc.Glyph,
			Color:            dc.Color,
			DryMass:          dc.DryMass,
			FuelCapacity:     dc.FuelCapacity,
			MonopropCapacity: dc.MonopropCapacity,
			Isp:              dc.Isp,
			Thrust:           dc.Thrust,
			RCSThrust:        dc.RCSThrust,
			RCSIsp:           dc.RCSIsp,
			CanSoftLand:      dc.CanSoftLand,
			HasParachute:     dc.HasParachute,
			Stages:           wireStagesToSim(dc.Stages),
			Owner:            dc.Owner,
			CraftID:          dc.CraftID,
			AttitudeMode:     modeFromWire(dc.AttitudeMode),
			Mate:             mateFromWire(dc.Mate),
			DockedEnds:       dc.DockedEnds,
		})
	}
	dropCorruptMates(c.DockedComponents)
	c.PortAim = wc.PortAim
	// A save written after a stage was dropped from the bottom (before #707's
	// fix) records components that still claim the dropped stages; trim them
	// so the loaded composite tiles its stack.
	c.ReconcileDockedComponents()
	sim.PlaceEngineEnd(c, c.State.R) // #1176: wc.R is the engine end; the stack and nose are complete here
	// v0.8.1+: per-craft Nodes / ActiveBurn loaded directly from each Craft
	// entry.
	for _, n := range wc.Nodes {
		var trig time.Time
		if n.TriggerTimeNano != 0 {
			trig = time.Unix(0, n.TriggerTimeNano).UTC()
		}
		c.Nodes = append(c.Nodes, sim.ManeuverNode{
			ID:                   n.ID,
			TriggerTime:          trig,
			Mode:                 spacecraft.BurnMode(n.Mode),
			DV:                   n.DV,
			Duration:             time.Duration(n.DurationNano),
			PrimaryID:            n.PrimaryID,
			Event:                sim.TriggerEvent(n.Event),
			Throttle:             n.Throttle,
			Engine:               spacecraft.EngineMode(n.Engine),
			TargetCraftID:        n.TargetCraftID,
			PlaneChangeRad:       n.PlaneChangeRad,
			BurnDirUnit:          vec3To(n.BurnDirUnit),
			AdvisoryKey:          n.AdvisoryKey,
			TargetGhostOwner:     n.TargetGhostOwner, // #294 review finding 5
			RendezvousArrivalSec: n.RendezvousArrivalSec,
			RendezvousOrbitLabel: n.RendezvousOrbitLabel,
			RendezvousLaps:       n.RendezvousLaps,
			EndPeriodSec:         n.EndPeriodSec,
		})
	}
	if wc.ActiveBurn != nil {
		c.ActiveBurn = &sim.ActiveBurn{
			Mode:             spacecraft.BurnMode(wc.ActiveBurn.Mode),
			DVRemaining:      wc.ActiveBurn.DVRemaining,
			EndTime:          time.Unix(0, wc.ActiveBurn.EndTimeNano).UTC(),
			PrimaryID:        wc.ActiveBurn.PrimaryID,
			Throttle:         wc.ActiveBurn.Throttle,
			Engine:           spacecraft.EngineMode(wc.ActiveBurn.Engine),
			TargetCraftID:    wc.ActiveBurn.TargetCraftID,
			PlaneChangeRad:   wc.ActiveBurn.PlaneChangeRad,
			BurnDirUnit:      vec3To(wc.ActiveBurn.BurnDirUnit),
			TargetGhostOwner: wc.ActiveBurn.TargetGhostOwner, // #294 review finding 5
			PlannedDV:        wc.ActiveBurn.PlannedDV,
			NodeIndex:        wc.ActiveBurn.NodeIndex,
			EndPeriodSec:     wc.ActiveBurn.EndPeriodSec,
		}
		// #447 review finding 8: a save written before PlannedDV existed
		// decodes it as the zero value, and app.go's burn-finished flash
		// would otherwise print "burned — 0 m/s" for a burn that really
		// delivered thousands of m/s. DVRemaining at save time is the
		// closest available estimate of what's left to deliver — not
		// exact (some Δv may already have been spent before the save),
		// but far closer than a bare, wrong zero. app.go additionally
		// drops the "— N m/s" clause entirely if this still comes back 0
		// (an unfired burn saved at the instant of ignition).
		if c.ActiveBurn.PlannedDV == 0 {
			c.ActiveBurn.PlannedDV = c.ActiveBurn.DVRemaining
		}
		// #294 review round 3 (finding D): defensive load-time teardown for
		// an ActiveBurn that is target-relative in Mode but carries no
		// target at all (TargetCraftID==0, ownerless). This is exactly the
		// shape a pre-round-3 give-up used to leave behind (it stripped the
		// ref but kept the burn "alive") — and, independently, exactly the
		// shape a v9 save (schema < 10, before CraftToWire started
		// preserving ghost refs) carries for a craft that was saved
		// mid-ghost-burn: the old wire form dropped the ref unconditionally
		// while keeping the burn. the v9 to v10 bump is an identity (no migration function), so
		// that shape reaches here unchanged on load. Either
		// way, nodeTargetRelState refuses unconditionally for craftID==0,
		// so a target-relative burn with no ref can never resolve, never
		// thrust, and never tear itself down (burnExhausted's fuel-present-
		// but-EndTime-never-reached hold is permanent) — a zombie burn that
		// wedges canKeplerStep's per-craft gate and clamps warp ≤10× for
		// the rest of the session. Tear it down here instead of letting it
		// load in that state.
		if spacecraft.IsTargetRelativeMode(c.ActiveBurn.Mode) && c.ActiveBurn.TargetCraftID == 0 {
			c.ActiveBurn = nil
		}
	}
	// v0.9.3 polish: per-craft Target. Pre-polish saves omit the field; nil
	// pointer leaves the craft's Target at zero (TargetNone) which is the
	// fresh-craft default. GhostOwner (#294) round-trips a TargetGhost's
	// remote-player fingerprint; absent on every save predating the fix,
	// which decodes to "" — harmless since those saves never wrote
	// Kind==TargetGhost in the first place (it was normalised away).
	if wc.Target != nil {
		c.Target = targetFromWire(*wc.Target)
	}
	if k := wc.LZClaim; k != nil {
		c.LZClaim = spacecraft.LZClaim{Owner: k.Owner, SiteID: k.SiteID, N: k.N}
	}
	c.DeployedBy = wc.DeployedBy
	c.LaunchZoom = wc.LaunchZoom
	c.BatchID, c.BatchLead, c.Raise = wc.BatchID, wc.BatchLead, raiseFromWire(wc.Raise)
	c.Landing = landingFromWire(wc.Landing)
	// R9: a burn's engine is not on the wire (no schema bump). N's own nodes
	// (AdvisoryKey "deorbit"/"entry") were planned on the SuperDracos, and a
	// burn running under an engaged autopilot is N's.
	if c.HasSuperDraco() {
		for i := range c.Nodes {
			if k := c.Nodes[i].AdvisoryKey; c.Nodes[i].Engine == spacecraft.EngineMain && (k == sim.AdvisoryKeyDeorbit || k == sim.AdvisoryKeyEntry || k == sim.AdvisoryKeyCorrection) {
				c.Nodes[i].Engine = spacecraft.EngineSuperDraco
			}
		}
		if c.ActiveBurn != nil && c.ActiveBurn.Engine == spacecraft.EngineMain && c.Landing.Owns() {
			c.ActiveBurn.Engine = spacecraft.EngineSuperDraco
		}
	}
	c.NavFrame = wc.NavMode
	c.BatchClampExemptUntil = timeFromNano(wc.BatchClampExemptUntilNano)
	c.LiftoffSimTime = timeFromNano(wc.LiftoffSimTimeNano) // schema v18
	ascentFromWire(wc.Ascent, c)                           // last: it reads the primary, nodes and burn
	return c, nil
}

// copyFloatPtr copies a *float64 so wire and live crafts never alias; nil stays
// nil and a set 0 stays a set 0.
func copyFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// timeToNano / timeFromNano: the zero time is 0 on the wire (no exemption).
func timeToNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func timeFromNano(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}

func landingToWire(a *spacecraft.LandingAutopilot) *LandingWire {
	if a == nil {
		return nil
	}
	return &LandingWire{Engaged: a.Engaged, Nose: a.Nose, Phase: int(a.Phase), ROD: a.ROD, RODRateMps: a.RODRateMps,
		ThrottleHeld: a.ThrottleHeld, AimAlongM: a.AimAlongM, AimAcrossM: a.AimAcrossM,
		NavAlongM: a.NavAlongM, NavAcrossM: a.NavAcrossM, NavSeeded: a.NavSeeded, NavFixed: a.NavFixed}
}

func landingFromWire(w *LandingWire) *spacecraft.LandingAutopilot {
	if w == nil {
		return nil
	}
	return &spacecraft.LandingAutopilot{Engaged: w.Engaged, Nose: w.Nose, Phase: spacecraft.LandingPhase(w.Phase), ROD: w.ROD,
		RODRateMps: w.RODRateMps, ThrottleHeld: w.ThrottleHeld, AimAlongM: w.AimAlongM, AimAcrossM: w.AimAcrossM,
		NavAlongM: w.NavAlongM, NavAcrossM: w.NavAcrossM, NavSeeded: w.NavSeeded, NavFixed: w.NavFixed}
}

// ascentToWire is nil when the vessel has no ascent, or one with numbers JSON
// cannot carry: one bad ascent must not stop the whole game saving.
func ascentToWire(c *spacecraft.Spacecraft) *AscentWire {
	a := c.Ascent
	if a == nil {
		return nil
	}
	w := &AscentWire{TargetAltM: a.TargetAltM, PrimaryID: a.PrimaryID, Normal: vec3From(a.Normal), Dir: vec3From(a.Dir),
		A: a.A, B: a.B, TGo: a.TGo, PitchRad: a.PitchRad, Terminal: a.Terminal, Over: a.Over,
		SettleNano: timeToNano(a.Settle), Settled: a.Settled, Coast: a.Coast, NodeID: a.NodeID, Period: a.Period,
		Burning: a.Burning, Rising: a.Rising, RiseNano: timeToNano(a.RiseUntil), Air: a.Air, Kicked: a.Kicked,
		KickRad: a.KickRad, Lift: a.Lift, Throttle: c.Throttle, CoreAutoOff: c.CoreAutoOff}
	if c.ManualBurn != nil {
		w.LitNano = timeToNano(c.ManualBurn.StartTime)
	}
	if !w.sane() {
		return nil
	}
	return w
}

// sane reports whether every number is one a flying ascent can hold.
func (w *AscentWire) sane() bool {
	for _, x := range []float64{w.TargetAltM, w.Normal.X, w.Normal.Y, w.Normal.Z, w.Dir.X, w.Dir.Y, w.Dir.Z,
		w.A, w.B, w.TGo, w.PitchRad, w.Period, w.KickRad, w.Lift, w.Throttle} {
		if !(math.Abs(x) <= 1e12) { // false for NaN and Inf too
			return false
		}
	}
	n := vec3To(w.Normal).Norm()
	return w.TargetAltM > 0 && n > 0.99 && n < 1.01 && vec3To(w.Dir).Norm() < 1.01 && w.Throttle >= 0 && w.Throttle <= 1
}

// ascentFromWire puts a saved ascent back on c and relights its engine. One
// that makes no sense on this vessel is dropped: c loads as any vessel does,
// engine off.
func ascentFromWire(w *AscentWire, c *spacecraft.Spacecraft) {
	if w == nil || !w.sane() || w.PrimaryID != c.Primary.ID || c.Crashed {
		return
	}
	if w.Coast && !w.Burning { // waiting on its planted burn: that burn must be here
		ours := c.ActiveBurn != nil && c.ActiveBurn.EndPeriodSec == w.Period
		for _, n := range c.Nodes {
			ours = ours || n.ID == w.NodeID
		}
		if !ours || w.NodeID == 0 {
			return
		}
	}
	c.Ascent = &spacecraft.AscentAutopilot{TargetAltM: w.TargetAltM, PrimaryID: w.PrimaryID, Normal: vec3To(w.Normal),
		Dir: vec3To(w.Dir), A: w.A, B: w.B, TGo: w.TGo, PitchRad: w.PitchRad, Terminal: w.Terminal, Over: w.Over,
		Settle: timeFromNano(w.SettleNano), Settled: w.Settled, Coast: w.Coast, NodeID: w.NodeID, Period: w.Period,
		Burning: w.Burning, Rising: w.Rising, RiseUntil: timeFromNano(w.RiseNano), Air: w.Air, Kicked: w.Kicked,
		KickRad: w.KickRad, Lift: w.Lift}
	c.Throttle, c.CoreAutoOff = w.Throttle, w.CoreAutoOff
	if w.LitNano != 0 {
		c.ManualBurn = &sim.ManualBurn{StartTime: timeFromNano(w.LitNano)}
	}
}

func raiseToWire(r *spacecraft.RaiseOrder) *RaiseWire {
	if r == nil {
		return nil
	}
	return &RaiseWire{TargetAltM: r.TargetAltM, StartAtNano: timeToNano(r.StartAt), Started: r.Started, BatchID: r.BatchID}
}

func raiseFromWire(w *RaiseWire) *spacecraft.RaiseOrder {
	if w == nil {
		return nil
	}
	return &spacecraft.RaiseOrder{TargetAltM: w.TargetAltM, StartAt: timeFromNano(w.StartAtNano), Started: w.Started, BatchID: w.BatchID}
}

func modeToWire(m *spacecraft.BurnMode) *int {
	if m == nil {
		return nil
	}
	i := int(*m)
	return &i
}

func modeFromWire(i *int) *spacecraft.BurnMode {
	if i == nil {
		return nil
	}
	m := spacecraft.BurnMode(*i)
	return &m
}

// restoreCatalogAntennas (ADR 0067 P31) derives, on load, the antenna a saved
// stage never stored from its catalog loadout, so vessels saved before the
// Apollo parts gained their Unified S-band antenna keep what they really had.
// A saved stack can be a decoupled slice of its loadout (the LM is stages 1-2
// of Apollo-TLI), so the stages are matched as a contiguous run of names; any
// mismatch (a custom or edited stack) leaves the craft untouched. A stage that
// already carries an antenna, and debris, are never changed. No schema bump.
func restoreCatalogAntennas(c *spacecraft.Spacecraft) {
	cat := spacecraft.CatalogRun(c)
	for i := range cat {
		if c.Stages[i].AntennaKind == spacecraft.AntennaNone && cat[i].AntennaKind != spacecraft.AntennaNone {
			c.Stages[i].AntennaKind = cat[i].AntennaKind
			c.Stages[i].AntennaRangeM = cat[i].AntennaRangeM
		}
	}
}

// restoreCatalogRCS (ADR 0067 decision 9) moves a saved LM-derived stage from
// the dry-mass RCS scaling it was built with before v0.67.0 (242 kg across the
// pair) to its catalog part's own figures (890 N, 287 kg across the pair). Only
// a stage whose stored tank is exactly the old scaling of its own dry mass and
// whose dry mass still equals the catalog's is touched; the propellant already
// spent stays spent (the fill fraction carries over). Edited stacks, stages
// already on the catalog figures and debris are left alone. No schema bump.
func restoreCatalogRCS(c *spacecraft.Spacecraft) {
	cat := spacecraft.CatalogRun(c)
	for i := range cat {
		st := &c.Stages[i]
		_, oldCap, oldThrust, _ := spacecraft.DefaultRCSLoadout(st.DryMass)
		if st.DryMass != cat[i].DryMass || st.MonopropCap <= 0 || cat[i].MonopropCap == st.MonopropCap ||
			math.Abs(st.MonopropCap-oldCap) > 0.01 || math.Abs(st.RCSThrust-oldThrust) > 0.01 {
			continue
		}
		st.MonopropMass *= cat[i].MonopropCap / st.MonopropCap
		st.MonopropCap, st.RCSThrust = cat[i].MonopropCap, cat[i].RCSThrust
	}
}

func mateToWire(m *spacecraft.DockMate) *MateWire {
	if m == nil {
		return nil
	}
	return &MateWire{End: m.End, Host: m.Host, HostEnd: m.HostEnd}
}

func mateFromWire(m *MateWire) *spacecraft.DockMate {
	if m == nil {
		return nil
	}
	return &spacecraft.DockMate{End: m.End, Host: m.Host, HostEnd: m.HostEnd}
}

// dropCorruptMates clears every mate of a composite whose mate record cannot
// be a tree over its components (a host out of range, a part hosted on
// itself, a loop), so a hand-edited or damaged file loads as the legacy chain
// instead of looping the layout.
func dropCorruptMates(comps []spacecraft.DockedComponent) {
	bad := false
	for k, dc := range comps {
		if dc.Mate == nil {
			continue
		}
		if dc.Mate.Host < 0 || dc.Mate.Host >= len(comps) || dc.Mate.Host == k {
			bad = true
			break
		}
		x := k
		for i := 0; comps[x].Mate != nil; i++ {
			if i > len(comps) {
				bad = true
				break
			}
			x = comps[x].Mate.Host
			if x < 0 || x >= len(comps) {
				bad = true
				break
			}
		}
	}
	if bad {
		for k := range comps {
			comps[k].Mate = nil
		}
	}
}

func targetToWire(t spacecraft.Target) *Target {
	return &Target{
		Kind:       int(t.Kind),
		BodyIdx:    t.BodyIdx,
		CraftID:    t.CraftID,
		GhostOwner: t.GhostOwner,
		SiteID:     t.SiteID,
		LZ:         t.LZ,
		Port:       t.Port,
	}
}

func targetFromWire(t Target) spacecraft.Target {
	return spacecraft.Target{
		Kind:       spacecraft.TargetKind(t.Kind),
		BodyIdx:    t.BodyIdx,
		CraftID:    t.CraftID,
		GhostOwner: t.GhostOwner,
		SiteID:     t.SiteID,
		LZ:         t.LZ,
		Port:       t.Port,
	}
}
