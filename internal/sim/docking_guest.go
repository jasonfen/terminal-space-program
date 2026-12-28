package sim

import (
	"math"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Cross-player docking (v0.28 S5, ADR 0034 §6 + the 2026-07-14 addendum).
//
// A cross-player dock fuses ONE stack simulated by exactly one client —
// the docker (active approacher). The other player's craft rides in that
// stack as a DockedComponent tagged with its owner's fingerprint and its
// pre-dock stable ID, so the guest can undock it — anywhere, anytime —
// and get it back home unchanged. These are the sim-level primitives the
// serve/relay reconcile loop calls once the cross-World handover has moved
// the guest craft into (or out of) the docker's World; the cross-World
// message plumbing lives in internal/relay (DockLedger). The MVP posture
// is active-vehicle-docks-to-passive-station (ADR addendum): a coasting
// guest is Kepler-exact between reports, so final approach isn't
// heartbeat-gated.

// DockGuestCraft fuses guest into the docker's craft at dockerIdx, producing
// one composite OWNED by this World (the docker's). The composite keeps the
// docker's identity; guest rides as one or more DockedComponents tagged with
// guestOwner (the guest player's fingerprint) so UndockGuest can peel exactly
// the guest's sub-stack back out. guest is appended to the slate and consumed
// by the fusion — the caller (serve, after the guest World handed the payload
// over) passes a craft that already carries its pre-dock stable ID. Returns
// the composite, its slate index, and ok=false for a bad index / nil guest /
// failed fuse.
//
// Ownership: the docker is always the fusion lead, regardless of which slot
// is active, so the stack's identity + this World's simulation authority are
// the docker's per ADR 0034 §6. The guest's contributed components are the
// trailing entries of the flattened DockedComponents list (fuseComposite
// appends the drop's components last); tagging those with guestOwner is the
// whole cross-player marking.
func (w *World) DockGuestCraft(dockerIdx int, guest *spacecraft.Spacecraft, guestOwner string) (*spacecraft.Spacecraft, int, bool) {
	if dockerIdx < 0 || dockerIdx >= len(w.Crafts) || guest == nil || guestOwner == "" {
		return nil, -1, false
	}
	// How many components the guest contributes once flattened: its own
	// component list, or one (AsDockedComponent) when it's a plain craft.
	guestComps := len(guest.DockedComponents)
	if guestComps == 0 {
		guestComps = 1
	}
	w.Crafts = append(w.Crafts, guest)
	guestIdx := len(w.Crafts) - 1
	// ADR 0053 "Settled here" item 1: the docker, pulled onto the guest's
	// port by the magnet, is the lead and its hull does not move; the guest
	// stacks above the seam. No mass-centroid jump.
	// ADR 0074 decision 7: the ports that meet decide the mate here too, so a
	// guest on a side port hangs where it docked (nil is the legacy chain).
	comp, idx, ok := w.fuseCompositeWith(dockerIdx, guestIdx, false, guestPortChoice(w.Crafts[dockerIdx], guest))
	if !ok {
		return nil, -1, false
	}
	// Tag the guest's trailing components. Leave any already-owned tag
	// intact (a guest sub-stack that itself contains a further-nested guest
	// keeps that provenance — not reachable in the 2-party MVP, but the
	// guard keeps the tagging idempotent under a re-dock).
	n := len(comp.DockedComponents)
	for i := n - guestComps; i < n; i++ {
		if i >= 0 && comp.DockedComponents[i].Owner == "" {
			comp.DockedComponents[i].Owner = guestOwner
		}
	}
	return comp, idx, true
}

// UndockGuest splits the guest's sub-stack out of the composite at
// compositeIdx and RETURNS the restored guest craft (NOT added to this
// World — the serve layer injects it into the guest's own World at the
// matching seam). The docker's composite shrinks in place, keeping its
// current flight (no active switch, no burn stop — like Deploy, since the
// composite persists). Reverts to a plain craft when only the docker's own
// components remain.
//
// The restored craft is placed at the composite's CURRENT state (r, v) and
// stamped with the guest's original stable ID (guestCraftID), so it returns
// to the guest exactly where the stack is — "times always match at the seam"
// (ADR addendum: this is what keeps undock-anytime sound). guestOwner selects
// which components peel off; guestCraftID both stamps the return identity and,
// when non-zero, disambiguates one guest among several sharing an owner (not
// reachable in the 2-party MVP).
//
// Returns ok=false when the indices are invalid, or when the guest's sub-stack
// isn't a peelable top block — see guestTopBlock for what that means and why a
// refusal beats a mis-slice (#307). The caller must SAY SO rather than drop a
// refusal on the floor: silence here reads as a broken key from the guest's
// seat. A guest that docked as a multi-component vessel (a Gateway) comes home
// with its parts and its own mate tree; it is named for its first part.
func (w *World) UndockGuest(compositeIdx int, guestOwner string, guestCraftID uint64) (*spacecraft.Spacecraft, bool) {
	if compositeIdx < 0 || compositeIdx >= len(w.Crafts) || guestOwner == "" {
		return nil, false
	}
	c := w.Crafts[compositeIdx]
	if c == nil || len(c.DockedComponents) < 2 {
		return nil, false
	}

	guestComps, keepComps, guestStageCnt, ok := guestTopBlock(c, guestOwner, guestCraftID)
	if !ok {
		return nil, false
	}
	keep := len(c.Stages) - guestStageCnt
	payloadStages := append([]spacecraft.Stage(nil), c.Stages[keep:]...)

	// Rebuild the guest craft from its first component's identity + the
	// peeled live stages, at the composite's current state. restoreComponentCraft
	// backfills a command source + syncs the flat mirrors from Stages[0].
	restored := w.restoreComponentCraft(c, guestComps[0], payloadStages, c.EngineEnd(), c.State.V)
	restored.ID = guestCraftID // return home with the same stable identity
	if len(guestComps) > 1 {
		// A multi-part guest keeps its parts and its own mate tree: re-root at its first
		// part, then shift the hosts down to the guest's own numbering.
		start := len(keepComps)
		tree := spacecraft.RerootMates(c.DockedComponents, start, start)[start:]
		restored.DockedComponents = append([]spacecraft.DockedComponent(nil), tree...)
		for i := range restored.DockedComponents {
			k := &restored.DockedComponents[i]
			k.Owner = ""
			if k.Mate != nil {
				k.Mate = &spacecraft.DockMate{End: k.Mate.End, Host: k.Mate.Host - start, HostEnd: k.Mate.HostEnd}
			}
		}
	}

	// Shrink the composite: drop the guest's stages + components. Own backing
	// arrays so the departing craft never aliases the composite's slices.
	c.Stages = append([]spacecraft.Stage(nil), c.Stages[:keep]...)
	c.DockedComponents = keepComps
	if len(c.DockedComponents) < 2 {
		c.DockedComponents = nil // only the docker's own core is left
	}
	c.SyncFields()
	c.State.M = c.TotalMass()
	Recenter(c)
	Recenter(restored) // its mates are on: the engine end stays
	return restored, true
}

// StackIsGuestOnly reports whether every component of c is a cross-player
// guest's: the owner's own components are gone (staged away) and what is left
// is the guest's hardware.
func StackIsGuestOnly(c *spacecraft.Spacecraft) bool {
	if c == nil || len(c.DockedComponents) == 0 {
		return false
	}
	for _, dc := range c.DockedComponents {
		if dc.Owner == "" {
			return false
		}
	}
	return true
}

// ReleaseGuestOnlyStack lifts a guest-only stack (StackIsGuestOnly) out of
// this World and returns it as the guest's Vessel, stamped with guestCraftID and
// untagged, at the stack's current state. The caller hands it back through the
// release path. ok is false when idx is not such a stack.
func (w *World) ReleaseGuestOnlyStack(idx int, guestCraftID uint64) (*spacecraft.Spacecraft, bool) {
	if idx < 0 || idx >= len(w.Crafts) || !StackIsGuestOnly(w.Crafts[idx]) {
		return nil, false
	}
	c := w.Crafts[idx]
	restored := w.restoreComponentCraft(c, c.DockedComponents[0], append([]spacecraft.Stage(nil), c.Stages...), c.EngineEnd(), c.State.V)
	restored.ID = guestCraftID
	if len(c.DockedComponents) > 1 {
		restored.DockedComponents = append([]spacecraft.DockedComponent(nil), c.DockedComponents...)
		for i := range restored.DockedComponents {
			restored.DockedComponents[i].Owner = ""
		}
	}
	w.RemoveCraftByID(c.ID)
	return restored, true
}

// guestTopBlock resolves the guest's sub-stack inside composite c: the
// components to peel, the components the composite keeps, and the count of
// LIVE stages the peel takes off the top of c.Stages. ok=false means the peel
// is not well-defined and the caller must refuse.
//
// The peel is POSITIONAL — the tail of c.Stages — so it is only sound while
// the OWNERSHIP selector picks the same components position does: the guest's
// must be the topmost ones, contiguous. That holds at dock time, because
// DockGuestCraft appends the guest's components last. It stops holding after a
// control transfer: RetagStackForTransfer rewrites Owner WITHOUT restacking
// the vehicle, so the demoted owner's components are now the guest's and they
// sit at the BOTTOM. Slicing the tail there hands each player the other's
// hardware, under their own name and stable ID, silently and permanently — the
// tags then describe the corrupted attribution, so a repair dock/undock cycle
// faithfully re-entrenches it (#307).
//
// Refusing is the honest answer rather than peeling the head instead. Staging
// pops stages off the BOTTOM of c.Stages without touching DockedComponents
// (staging.go), so head-slicing is not generally well-defined — which is the
// same reason World.Undock guards its breakdown path with a tiling check
// before trusting the component→stage correspondence. The one structural
// correspondence that survives staging is top-anchored, and that is exactly
// what this function requires. A refused peel is recoverable in play: hand
// control back, which flips the tags again and puts the other party's
// components on top, where they can be released.
func guestTopBlock(c *spacecraft.Spacecraft, guestOwner string, guestCraftID uint64) (guest, keep []spacecraft.DockedComponent, stageCnt int, ok bool) {
	isGuest := func(dc spacecraft.DockedComponent) bool {
		// shortcut: owner alone picks the guest. A multi-part guest (a Gateway) has no
		// part carrying the vessel's ID, so the ID cannot select it. Fine for the 2-party
		// stack (one guest per owner); revisit if one owner can dock two vessels.
		return dc.Owner == guestOwner
	}
	// The maximal guest-owned suffix — the block a tail slice would peel.
	n := len(c.DockedComponents)
	start := n
	for start > 0 && isGuest(c.DockedComponents[start-1]) {
		start--
	}
	if start == n {
		return nil, nil, 0, false // nothing of the guest's is on top
	}
	// Every guest component must lie inside that suffix. One below a docker
	// component means the block is not top-anchored (the post-transfer case).
	for i := 0; i < start; i++ {
		if isGuest(c.DockedComponents[i]) {
			return nil, nil, 0, false
		}
	}
	for _, dc := range c.DockedComponents[start:] {
		if len(dc.Stages) == 0 {
			return nil, nil, 0, false // no breakdown — nothing to tile the peel with
		}
		stageCnt += len(dc.Stages)
	}
	// The peel must leave the docker something to fly, and cannot claim more
	// live stages than the composite has.
	if stageCnt <= 0 || stageCnt >= len(c.Stages) {
		return nil, nil, 0, false
	}
	// keep owns its backing array: a later append onto the composite's
	// component list must not write into the departing guest's entries.
	keep = append([]spacecraft.DockedComponent(nil), c.DockedComponents[:start]...)
	return c.DockedComponents[start:], keep, stageCnt, true
}

// RemoveCraftByID lifts the craft with the given stable ID out of the slate
// and returns it (v0.28 S5) — the guest side of a cross-player dock, where a
// player's craft leaves their own World to ride in the docker's stack. The
// active-craft index follows the removal so the player keeps flying a valid
// craft (or, if they removed their only craft while docking as guest, the
// index clamps and ActiveCraft() may be nil until they switch/undock). ok is
// false when no craft matches. The returned craft is detached — the caller
// hands it to the ledger; nothing in this World still references it.
func (w *World) RemoveCraftByID(id uint64) (*spacecraft.Spacecraft, bool) {
	_, idx, ok := w.craftByID(id)
	if !ok {
		return nil, false
	}
	c := w.Crafts[idx]
	// Checkpoint the outgoing active target before the slate shifts.
	if w.ActiveCraftIdx >= 0 && w.ActiveCraftIdx < len(w.Crafts) {
		if a := w.Crafts[w.ActiveCraftIdx]; a != nil {
			a.Target = w.Target
		}
	}
	active := w.ActiveCraftIdx
	w.Crafts = append(w.Crafts[:idx], w.Crafts[idx+1:]...)
	switch {
	case idx < active:
		active--
	case idx == active:
		// The active craft left; land on a neighbouring slot if any.
		if active >= len(w.Crafts) {
			active = len(w.Crafts) - 1
		}
	}
	if active < 0 {
		w.ActiveCraftIdx = 0 // empty slate — index is inert until a craft returns
		w.Target = spacecraft.Target{}
	} else {
		w.ActiveCraftIdx = -1 // force SetActiveCraftIdx to load the new active's target
		w.SetActiveCraftIdx(active)
	}
	return c, true
}

// AdoptCraft appends a craft carrying a stable ID into the slate on the
// receiving side of a cross-player handoff (v0.28 S5) — the docker adopting a
// handed-over guest craft, the guest receiving its component back on undock, or
// a Transfer-Control recipient adopting the whole migrating composite. Craft-ID
// spaces are PER-WORLD and independent (both start low), so an incoming ID from
// the origin World can collide with a native craft already in this slate; when
// it does — or when the craft carries no ID at all — we stamp a FRESH id from
// NextCraftID (restamped in place, so a caller reading c.ID after the call sees
// the new id). A non-zero, unused incoming ID is PRESERVED (the guest-gets-its-
// component-back case, which must keep guestCraftID; NextCraftID only moves
// forward, so a preserved id never collides with a future local spawn).
// Advances NextCraftID past a preserved ID and optionally makes it active.
// Returns the new slate index.
func (w *World) AdoptCraft(c *spacecraft.Spacecraft, makeActive bool) int {
	if c == nil {
		return -1
	}
	w.claimCraftID(c) // before the append, so craftByID scans only the existing slate
	w.Crafts = append(w.Crafts, c)
	idx := len(w.Crafts) - 1
	if makeActive {
		w.SetActiveCraftIdx(idx)
		// A real, flyable craft just landed on the active slot. If the
		// camera was spectating a ghost (rider view, ADR 0038 §2 — most
		// commonly the guest's own stack while docked) it must return to
		// the player's own craft: a safe handback that leaves the view
		// parked on the stack you just left reads as though nothing
		// happened. SetActiveCraftIdx only resets Focus on a cross-system
		// switch, so a same-system handback needs this explicit check.
		if w.Focus.Kind == FocusGhost {
			w.Focus = w.ownCraftFocus()
		}
	}
	return idx
}

// tagStackOwnership is the Transfer-control retag (v0.28 S5, ADR 0034 §6 +
// addendum): handing an entire cross-player stack from fromOwner to toOwner
// flips every component's provenance. Components owned by the World that held
// the stack (Owner=="") become fromOwner's (they're now the GUEST's ride);
// components owned by toOwner become the new holder's own (Owner clears). The
// stack's physical fusion is unchanged — only the ownership tags move, so the
// new owner's World adopts the composite and the old owner becomes the guest.
// Idempotent for a same-owner call. Pure over c; the caller migrates the
// composite between Worlds around it.
func tagStackOwnership(c *spacecraft.Spacecraft, fromOwner, toOwner string) {
	if c == nil || fromOwner == toOwner {
		return
	}
	for i := range c.DockedComponents {
		switch c.DockedComponents[i].Owner {
		case "":
			c.DockedComponents[i].Owner = fromOwner
		case toOwner:
			c.DockedComponents[i].Owner = ""
		}
	}
}

// RetagStackForTransfer is the exported form of tagStackOwnership for the
// serve/relay layer that migrates a stack between player Worlds on a Transfer
// Control (v0.28 S5). fromOwner is the fingerprint of the World the stack is
// leaving; toOwner is the fingerprint of the World adopting it. After this the
// composite's components describe the post-transfer roles: the departing owner
// rides as a guest, the recipient owns its own core.
func RetagStackForTransfer(c *spacecraft.Spacecraft, fromOwner, toOwner string) {
	tagStackOwnership(c, fromOwner, toOwner)
}

// DockGuestLink is the transient docked-as-guest slate the serve layer
// writes onto World.DockGuest each tick while one of this player's craft
// rides in another player's stack (v0.28 S5). It names the stack owner (for
// the coupling + the "docked with X" status) and carries the owner's current
// Effective warp so the guest's clampedWarp can fold in the min-wins coupling.
// GuestCraftID is the guest's own craft riding in the stack — the ID the
// Undock-as-guest signal hands to the owner's UndockGuest. Never persisted.
type DockGuestLink struct {
	OwnerFP      string  // stack owner's fingerprint (the docker / current holder)
	OwnerHandle  string  // stack owner's display handle (for chips + status)
	OwnerEffWarp float64 // owner's reported Effective warp — the coupling min
	GuestCraftID uint64  // the guest's craft riding in the stack

	// OwnerAway is the stack owner's live nobody-at-the-controls state
	// (#253, ADR 0036): their session — and this player's craft riding in
	// its stack — still flies under a Commitment Reprieve, but nobody is
	// watching. Written by the serve layer beside the coupling fold (the
	// relay ledger that rebuilds this link each tick has no session
	// liveness to consult); the flight view renders it as a standing line,
	// the docked-as-guest sibling of RendezvousPartnerAway.
	OwnerAway bool

	// OwnerActiveCraftID is the stack owner's currently-reported active
	// craft ID — the ghost that IS the stack this player rides in (ADR
	// 0038 S4). DockGuestCraft always fuses onto the docker's existing
	// craft in place (the composite keeps the docker's identity, §"Cross-
	// player docking" above), so the owner's own reported ActiveCraftID
	// names the fused composite for as long as they keep flying it. Zero
	// until the owner's first report lands; the rider-view camera and
	// badged panels both degrade gracefully (ok=false) rather than
	// tracking craft ID 0.
	OwnerActiveCraftID uint64
}

// FollowDockGuestStack keeps the rider's camera on the stack they are
// riding (ADR 0038 §2 — the follow-stack camera). The guest's own Crafts
// slate goes empty at the fuse (#301), so FocusCraft has nothing left to
// track; rather than invent a new Focus kind, this reuses Spectate's
// FocusGhost (v0.28 S6) — "watch a remote craft" is exactly the rider's
// situation. Called unconditionally every tick from the serve layer's
// refreshSession, so it must not fight the player: the rider camera is a
// convenience, not a lock (#331). The follow is a Framing Event only when
// the *tracked ref* itself changes — entering the ride, or the owner
// switching to a different active craft — never merely because w.Focus
// currently disagrees with it. That disagreement is exactly what a
// player-initiated Focus write (f/g's CycleFocus Spectate-exit, Spectate
// on a third player, focusNewCraft after a mid-ride spawn) looks like, and
// it must stick until the ride itself moves.
//
// dockGuestFollowedRef (on World) records the last ref this function
// itself wrote — not the last Focus value, which the player is free to
// overwrite. Comparing the desired ref against that latch, rather than
// against the live w.Focus, is what tells "the ref changed, re-fit" apart
// from "the player changed Focus away from a ref that hasn't moved, leave
// it be". Once released this way the follow re-engages automatically the
// moment the ref does change (owner switches craft), per the ADR 0038 §2
// ruling: convenience, not a permanent lock.
func (w *World) FollowDockGuestStack() {
	if w.DockGuest == nil {
		// Not riding: clear the latch so a *future* dock always treats
		// entry as a fresh Framing Event, rather than possibly matching a
		// stale ref left over from a previous ride.
		w.dockGuestFollowedRef = Focus{}
		return
	}
	want := Focus{Kind: FocusGhost, GhostOwner: w.DockGuest.OwnerFP, GhostCraftID: w.DockGuest.OwnerActiveCraftID}
	if want == w.dockGuestFollowedRef {
		// The ride hasn't changed since this function last wrote it, so
		// whatever w.Focus holds now was set afterward by the player (or
		// is still this same ref — the idempotent case). Either way,
		// leave it alone.
		return
	}
	// A genuine Framing Event: entering the ride, or the owner moved to a
	// different active craft underneath the rider. Re-fit regardless of
	// whatever Focus currently holds.
	w.Focus = want
	w.dockGuestFollowedRef = want
}

// DockGuestStackGhost resolves the stack this player rides in to its live
// ghost + SOI primary (ADR 0038 §2 "badged panels"): the VESSEL/ORBIT
// chips read this to show the stack's real flight data — badged with the
// owner's handle — instead of the bare "why is this empty" placeholder.
// ok is false with no DockGuest, no ghost report yet (owner hasn't
// reported since the fuse), or the ghost's primary not resolving in the
// viewer's current system (owner in a different system/body) — every
// case degrades to the caller's existing empty-slate fallback rather than
// a dangling reference.
func (w *World) DockGuestStackGhost() (Ghost, *bodies.CelestialBody, bool) {
	if w.DockGuest == nil {
		return Ghost{}, nil, false
	}
	g, ok := w.ghostByRef(w.DockGuest.OwnerFP, w.DockGuest.OwnerActiveCraftID)
	if !ok {
		return Ghost{}, nil, false
	}
	sys := w.System()
	primary := sys.FindBody(g.PrimaryID)
	if primary == nil {
		return Ghost{}, nil, false
	}
	return g, primary, true
}

// WithDockCoupling folds a docked-as-guest coupling into the co-warp state
// (v0.28 S5). While a player is Docked-as-Guest their whole subspace is
// warp-coupled to the stack regardless of range — the guest's craft is IN
// the stack, not near it, so the range-gated ComputeCoWarp can't express
// this; instead the serve layer folds the stack owner's Effective warp in
// here after ComputeCoWarp. Reuses the exact S1 clamp: clampedWarp already
// reads CoWarp.Coupled / MinWarp, so no new clamp is needed. min-wins — the
// resulting MinWarp is the lesser of any range-coupled peer and the owner's
// warp, so the guest can always select lower (slam 1× and burn) but can't
// out-warp the owner. A non-positive ownerEffWarp (paused owner) imposes no
// coupling, matching ComputeCoWarp's paused-peer handling. A coupled state
// carrying MinWarp 0 (#248: an engaged rendezvous coast exempts its partner
// from min-wins) still adopts the owner's warp — the coast exemption is the
// partner's, never the stack owner's, so the guest stays clamped.
func (s CoWarpState) WithDockCoupling(ownerHandle string, ownerEffWarp float64) CoWarpState {
	if ownerEffWarp <= 0 {
		return s
	}
	if !s.Coupled || s.MinWarp <= 0 || ownerEffWarp < s.MinWarp {
		s.MinWarp = ownerEffWarp
	}
	s.Coupled = true
	// Surface the owner in Partners for the HUD when not already present via
	// a range couple (dedup keeps a guest who is ALSO range-near the owner
	// from showing twice).
	found := false
	for _, p := range s.Partners {
		if p == ownerHandle {
			found = true
			break
		}
	}
	if !found && ownerHandle != "" {
		// Append in place: this runs every tick while docked-as-guest, so the
		// full-copy form was needless churn. Safe against caller aliasing —
		// ComputeCoWarp builds a fresh Partners slice each tick and the caller
		// folds straight back into the same field (w.CoWarp = w.CoWarp.With...),
		// so no other reference retains the pre-fold slice (v0.28 finding 5).
		s.Partners = append(s.Partners, ownerHandle)
	}
	return s
}

// StackDryArmed reports the #466 standing-order state: a throttle is set,
// no engine is lit, and the lit stage is dry because a held burn ran it
// out. The next stage press relights at that throttle. Never part of
// StackMidBurn / AnyCraftThrusting.
func StackDryArmed(c *spacecraft.Spacecraft) bool {
	return c != nil && c.DryOrder && c.ActiveBurn == nil && c.ManualBurn == nil &&
		!c.LiquidCut() && c.ActiveStageFuel() <= 0
}

// StackMidBurn reports whether the craft is actively thrusting — a planted
// finite burn (ActiveBurn) or a player-held manual burn (ManualBurn) in
// flight (v0.28 S5). Transfer Control is refused while a cross-player stack
// is mid-burn (ADR 0034 addendum: "refused mid-burn") so the integrator and
// mass-loss state don't hand off across the ownership seam.
func StackMidBurn(c *spacecraft.Spacecraft) bool {
	return c != nil && (c.ActiveBurn != nil || c.ManualBurn != nil)
}

// StackHasGuest reports whether the craft is a composite carrying any
// cross-player (guest-owned) component — i.e. a cross-player stack rather than
// a plain single-World composite. Used by the transfer-control and
// undock-as-guest routing to tell a cross-player stack apart.
func StackHasGuest(c *spacecraft.Spacecraft) bool {
	if c == nil {
		return false
	}
	for _, dc := range c.DockedComponents {
		if dc.Owner != "" {
			return true
		}
	}
	return false
}

// claimCraftID is AdoptCraft's preserve-or-stamp rule, shared with the local
// undock (ADR 0063 §5): c keeps the ID it carries when nothing in the slate
// holds it, else (or when it carries none) it gets a fresh stamp. NextCraftID
// moves past a preserved ID. Call it before c joins the slate.
func (w *World) claimCraftID(c *spacecraft.Spacecraft) {
	if c.ID != 0 {
		if _, _, taken := w.craftByID(c.ID); taken {
			c.ID = 0
		}
	}
	if c.ID != 0 && w.NextCraftID <= c.ID {
		w.NextCraftID = c.ID + 1
	}
	w.stampCraftID(c)
}

// guestPortChoice picks the pair of ports a cross-player dock closes by which
// two face each other, not by distance: the guest's State.R is its owner's
// World at that World's clock, a tick or more off this one, which is hundreds of
// metres along track and enough to point "nearest" at another port of a station
// a few metres across. Facing is skew-free, and the magnet turned the two ports
// nose to nose before the dock. Distance only breaks a tie between ports that
// face the same way. nil when either has no free port (the legacy chain).
func guestPortChoice(a, b *spacecraft.Spacecraft) *portChoice {
	ga, gb := VesselPortGeometry(a), VesselPortGeometry(b)
	if !ga.HasPort() || !gb.HasPort() {
		return nil
	}
	const faceTol = 1e-3 // dot products closer than this face the same way
	bi, bj, bestFace, bestDist := 0, 0, math.Inf(-1), math.Inf(1)
	for i := range ga.Ports {
		for j := range gb.Ports {
			face := -ga.PortDir(i).Dot(gb.PortDir(j))
			dist := gb.PortPoint(b.State.R, j).Sub(ga.PortPoint(a.State.R, i)).Norm()
			if face > bestFace+faceTol || (face >= bestFace-faceTol && dist < bestDist) {
				bi, bj, bestFace, bestDist = i, j, math.Max(face, bestFace), dist
			}
		}
	}
	return &portChoice{ga.Ports[bi].Comp, ga.Ports[bi].End, gb.Ports[bj].Comp, gb.Ports[bj].End}
}
