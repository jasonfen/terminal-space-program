package sim

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

const guestFP = "SHA256:guest-fingerprint"

// TestDockGuestCraftFusesWithDockerOwnership: a cross-player dock fuses one
// stack owned by the docker (its identity survives) and tags the guest's
// contributed component with the guest's fingerprint + pre-dock ID.
func TestDockGuestCraftFusesWithDockerOwnership(t *testing.T) {
	w, _ := NewWorld()
	earth := w.Systems[0].FindBody("Earth")

	docker := w.Crafts[0]
	docker.State.R = orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	vc := math.Sqrt(earth.GravitationalParameter() / docker.State.R.Norm())
	docker.State.V = orbital.Vec3{Y: vc}
	dockerName, dockerID := docker.Name, docker.ID
	dockerMass := docker.TotalMass()

	guest := spacecraft.NewFromLoadout(spacecraft.LoadoutICPSID)
	guest.Primary = *earth
	guest.ID = 4242
	guest.State = physics.StateVector{R: docker.State.R.Add(orbital.Vec3{X: 10}), V: docker.State.V, M: guest.TotalMass()}
	guestMass := guest.TotalMass()

	comp, idx, ok := w.DockGuestCraft(0, guest, guestFP)
	if !ok {
		t.Fatalf("DockGuestCraft failed")
	}
	if len(w.Crafts) != 1 {
		t.Fatalf("slate count = %d, want 1 composite", len(w.Crafts))
	}
	if idx != 0 || comp != w.Crafts[0] {
		t.Errorf("composite index/pointer mismatch: idx=%d", idx)
	}
	// Docker owns: composite keeps the docker's identity.
	if comp.Name != dockerName || comp.ID != dockerID {
		t.Errorf("composite identity = %q/%d, want docker %q/%d", comp.Name, comp.ID, dockerName, dockerID)
	}
	// Mass conserved.
	if got, want := comp.TotalMass(), dockerMass+guestMass; math.Abs(got-want) > 1e-3 {
		t.Errorf("composite mass = %v, want %v", got, want)
	}
	// Exactly one guest-owned component, tagged + carrying the guest's ID.
	if !StackHasGuest(comp) {
		t.Fatal("composite not recognised as a cross-player stack")
	}
	var guestComps int
	for _, dc := range comp.DockedComponents {
		if dc.Owner == guestFP {
			guestComps++
			if dc.CraftID != 4242 {
				t.Errorf("guest component CraftID = %d, want 4242", dc.CraftID)
			}
		}
	}
	if guestComps != 1 {
		t.Errorf("guest-owned components = %d, want 1", guestComps)
	}
	// The docker's own component is untagged.
	for _, dc := range comp.DockedComponents {
		if dc.CraftID == dockerID && dc.Owner != "" {
			t.Errorf("docker component tagged with owner %q, want empty", dc.Owner)
		}
	}
}

// TestUndockGuestReturnsCraftAtMatchingState: undocking the guest's component
// hands back a live craft with the guest's original ID at the composite's
// current state, shrinks the composite to the docker's plain craft, and
// conserves mass across the split.
func TestUndockGuestReturnsCraftAtMatchingState(t *testing.T) {
	w, _ := NewWorld()
	earth := w.Systems[0].FindBody("Earth")

	docker := w.Crafts[0]
	docker.State.R = orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	vc := math.Sqrt(earth.GravitationalParameter() / docker.State.R.Norm())
	docker.State.V = orbital.Vec3{Y: vc}
	dockerID := docker.ID
	dockerMass := docker.TotalMass()

	guest := spacecraft.NewFromLoadout(spacecraft.LoadoutLanderID)
	guest.Primary = *earth
	guest.ID = 99
	guest.State = physics.StateVector{R: docker.State.R.Add(orbital.Vec3{X: 8}), V: docker.State.V, M: guest.TotalMass()}
	guestMass := guest.TotalMass()

	comp, _, ok := w.DockGuestCraft(0, guest, guestFP)
	if !ok {
		t.Fatalf("DockGuestCraft failed")
	}
	stackR, stackV := comp.State.R, comp.State.V

	restored, ok := w.UndockGuest(0, guestFP, 99)
	if !ok {
		t.Fatalf("UndockGuest failed")
	}
	// Returned home with the same stable ID.
	if restored.ID != 99 {
		t.Errorf("restored ID = %d, want 99", restored.ID)
	}
	// Matching seam: placed exactly at the stack's current state.
	if restored.State.R != stackR || restored.State.V != stackV {
		t.Errorf("restored state %v/%v != stack %v/%v", restored.State.R, restored.State.V, stackR, stackV)
	}
	// Mass conserved: restored ≈ guest, remaining composite ≈ docker.
	if math.Abs(restored.TotalMass()-guestMass) > 1e-3 {
		t.Errorf("restored mass = %v, want guest %v", restored.TotalMass(), guestMass)
	}
	// The restored craft is NOT added to this (the docker's) World — it goes
	// home. Slate still holds only the shrunken composite.
	if len(w.Crafts) != 1 {
		t.Fatalf("docker slate count = %d, want 1 (guest went home)", len(w.Crafts))
	}
	shrunk := w.Crafts[0]
	if shrunk.ID != dockerID {
		t.Errorf("remaining craft ID = %d, want docker %d", shrunk.ID, dockerID)
	}
	if math.Abs(shrunk.TotalMass()-dockerMass) > 1e-3 {
		t.Errorf("remaining mass = %v, want docker %v", shrunk.TotalMass(), dockerMass)
	}
	if StackHasGuest(shrunk) || len(shrunk.DockedComponents) != 0 {
		t.Errorf("docker reverted to composite: components=%d", len(shrunk.DockedComponents))
	}
}

// TestUndockGuestUnknownOwnerNoOp: undocking an owner not present in the
// stack is a no-op (nothing to hand back).
func TestUndockGuestUnknownOwnerNoOp(t *testing.T) {
	w, _ := NewWorld()
	earth := w.Systems[0].FindBody("Earth")
	docker := w.Crafts[0]
	docker.State.R = orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	guest := spacecraft.NewFromLoadout(spacecraft.LoadoutICPSID)
	guest.Primary = *earth
	guest.ID = 7
	guest.State = physics.StateVector{R: docker.State.R.Add(orbital.Vec3{X: 5}), M: guest.TotalMass()}
	if _, _, ok := w.DockGuestCraft(0, guest, guestFP); !ok {
		t.Fatalf("dock failed")
	}
	if _, ok := w.UndockGuest(0, "SHA256:someone-else", 0); ok {
		t.Error("UndockGuest returned ok for an owner not in the stack")
	}
}

// TestWithDockCouplingMinWins: the docked-as-guest coupling fold sets the
// state coupled and clamps to the owner's warp, respecting min-wins against
// any existing range couple, and a paused owner imposes no coupling.
func TestWithDockCouplingMinWins(t *testing.T) {
	// From uncoupled: adopt the owner's warp.
	got := CoWarpState{}.WithDockCoupling("gern", 8)
	if !got.Coupled || got.MinWarp != 8 {
		t.Errorf("uncoupled fold = %+v, want coupled@8", got)
	}
	// Owner slower than an existing range couple → owner wins (min).
	got = CoWarpState{Coupled: true, MinWarp: 100, Partners: []string{"ada"}}.WithDockCoupling("gern", 8)
	if got.MinWarp != 8 {
		t.Errorf("min-wins fold MinWarp = %v, want 8", got.MinWarp)
	}
	// Owner faster than an existing couple → existing min stays.
	got = CoWarpState{Coupled: true, MinWarp: 5, Partners: []string{"ada"}}.WithDockCoupling("gern", 50)
	if got.MinWarp != 5 {
		t.Errorf("faster-owner fold MinWarp = %v, want 5", got.MinWarp)
	}
	// Owner listed in Partners for the HUD.
	found := false
	for _, p := range got.Partners {
		if p == "gern" {
			found = true
		}
	}
	if !found {
		t.Errorf("owner handle absent from Partners: %v", got.Partners)
	}
	// Paused owner: no coupling forced.
	got = CoWarpState{}.WithDockCoupling("gern", 0)
	if got.Coupled {
		t.Error("paused owner (0×) forced a coupling")
	}
	// Coupled-with-no-min-contribution (#248: an engaged rendezvous coast
	// exempts its partner from min-wins, leaving Coupled=true, MinWarp=0):
	// the owner's warp must still land as the clamp — a guest cannot
	// out-warp the stack owner just because their coast carries no min.
	got = CoWarpState{Coupled: true, MinWarp: 0, Partners: []string{"ada"}}.WithDockCoupling("gern", 8)
	if !got.Coupled || got.MinWarp != 8 {
		t.Errorf("coupled+0 fold = %+v, want coupled@8 (owner clamp survives the coast exemption)", got)
	}
}

// TestDockCouplingClampsWorldWarp: with the fold written onto World.CoWarp,
// clampedWarp caps a fast selection to the owner's slow warp — the guest
// can't out-warp the stack (reuses S1's clamp end to end).
func TestDockCouplingClampsWorldWarp(t *testing.T) {
	w, _, _ := anchorWorld(t)
	w.Clock.WarpIdx = 3 // selected 1000×
	if got := w.EffectiveWarp(); got != 1000 {
		t.Fatalf("baseline EffectiveWarp = %v, want 1000", got)
	}
	w.CoWarp = CoWarpState{}.WithDockCoupling("gern", 1)
	if eff := w.EffectiveWarp(); eff != 1 {
		t.Errorf("docked-as-guest EffectiveWarp = %v, want clamped to owner 1×", eff)
	}
}

// TestAdoptCraftRestampsOnCollision: adopting a craft whose stable ID collides
// with a craft already in this World's slate (per-World ID spaces are
// independent) stamps a fresh unique id IN PLACE, leaving both craft
// independently addressable via CraftByID (v0.28 finding 1).
func TestAdoptCraftRestampsOnCollision(t *testing.T) {
	w, _ := NewWorld()
	native := w.Crafts[0]
	nativeID := native.ID
	if nativeID == 0 {
		t.Fatal("native craft has no stable ID")
	}

	// An incoming craft from another World that happens to carry the same ID.
	incoming := spacecraft.NewFromLoadout(spacecraft.LoadoutICPSID)
	incoming.ID = nativeID

	idx := w.AdoptCraft(incoming, false)
	if idx < 0 {
		t.Fatalf("AdoptCraft returned %d", idx)
	}
	// Restamped in place to a fresh, distinct, nonzero id.
	if incoming.ID == nativeID || incoming.ID == 0 {
		t.Fatalf("incoming id = %d (native %d): want a fresh nonzero id", incoming.ID, nativeID)
	}
	// Both resolve to the correct craft — no aliasing.
	if c, _, ok := w.CraftByID(nativeID); !ok || c != native {
		t.Errorf("native id %d no longer resolves to the native craft", nativeID)
	}
	if c, _, ok := w.CraftByID(incoming.ID); !ok || c != incoming {
		t.Errorf("incoming id %d does not resolve to the incoming craft", incoming.ID)
	}
	// NextCraftID stays ahead of the freshly stamped id.
	if incoming.ID >= w.NextCraftID {
		t.Errorf("NextCraftID %d not ahead of adopted id %d", w.NextCraftID, incoming.ID)
	}
}

// TestAdoptCraftPreservesUnusedID: a non-zero incoming ID not present in the
// slate is preserved — the guest-gets-its-component-back path must keep
// guestCraftID unchanged (v0.28 finding 1).
func TestAdoptCraftPreservesUnusedID(t *testing.T) {
	w, _ := NewWorld()
	incoming := spacecraft.NewFromLoadout(spacecraft.LoadoutICPSID)
	const unused = 999999
	incoming.ID = unused
	w.AdoptCraft(incoming, false)
	if incoming.ID != unused {
		t.Errorf("unused id restamped to %d, want preserved %d", incoming.ID, unused)
	}
	if w.NextCraftID <= unused {
		t.Errorf("NextCraftID %d not advanced past adopted id %d", w.NextCraftID, unused)
	}
}

// TestWithDockCouplingAppendsPartnerWithoutCorruption: the per-tick fold
// appends the owner handle in place without disturbing an existing Partners
// slice's contents (v0.28 finding 5 — in-place append must not corrupt the
// caller's slice or drop dedup).
func TestWithDockCouplingAppendsPartnerWithoutCorruption(t *testing.T) {
	base := CoWarpState{Coupled: true, MinWarp: 100, Partners: []string{"ada"}}
	got := base.WithDockCoupling("gern", 8)
	// Owner appended, existing partner intact.
	if len(got.Partners) != 2 || got.Partners[0] != "ada" || got.Partners[1] != "gern" {
		t.Errorf("Partners = %v, want [ada gern]", got.Partners)
	}
	// Dedup: an owner already present via a range couple is not duplicated.
	deduped := CoWarpState{Coupled: true, MinWarp: 5, Partners: []string{"gern"}}.WithDockCoupling("gern", 8)
	n := 0
	for _, p := range deduped.Partners {
		if p == "gern" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("owner duplicated in Partners: %v", deduped.Partners)
	}
}

// transferredStack builds a cross-player composite and then flips its
// ownership tags the way a control transfer does — WITHOUT restacking the
// vehicle, which is exactly the state #307 lives in. It returns the composite,
// the two parties' fingerprints AFTER the flip (newGuestFP is the demoted
// original docker, whose components now sit at the BOTTOM), and each party's
// pre-dock mass so attribution can be checked by the one field the bug does
// not rewrite.
func transferredStack(t *testing.T) (w *World, comp *spacecraft.Spacecraft, newOwnerFP, newGuestFP string, dockerID uint64, dockerMass, guestMass float64) {
	t.Helper()
	w, _ = NewWorld()
	earth := w.Systems[0].FindBody("Earth")

	docker := w.Crafts[0]
	docker.State.R = orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	vc := math.Sqrt(earth.GravitationalParameter() / docker.State.R.Norm())
	docker.State.V = orbital.Vec3{Y: vc}
	dockerID, dockerMass = docker.ID, docker.TotalMass()

	// A DIFFERENT vehicle, so mass tells the two apart. Name and stable ID are
	// both rewritten on the corrupt path (restoreComponentCraft takes the
	// component's name, then the caller stamps guestCraftID), so mass is the
	// only surviving discriminator.
	guest := spacecraft.NewFromLoadout(spacecraft.LoadoutLanderID)
	guest.Primary = *earth
	guest.ID = 99
	guest.State = physics.StateVector{R: docker.State.R.Add(orbital.Vec3{X: 8}), V: docker.State.V, M: guest.TotalMass()}
	guestMass = guest.TotalMass()
	if math.Abs(dockerMass-guestMass) < 1 {
		t.Fatalf("test vehicles are indistinguishable by mass (%v vs %v) — the assertion would be vacuous", dockerMass, guestMass)
	}

	newGuestFP, newOwnerFP = "SHA256:alice-the-docker", guestFP
	comp, _, ok := w.DockGuestCraft(0, guest, newOwnerFP)
	if !ok {
		t.Fatalf("DockGuestCraft failed")
	}
	// Control transfer: the docker hands the stack to the guest. Tags flip,
	// the vehicle does not restack — so the demoted docker's components are
	// now the guest's AND they are the bottom of the stack.
	RetagStackForTransfer(comp, newGuestFP, newOwnerFP)
	return w, comp, newOwnerFP, newGuestFP, dockerID, dockerMass, guestMass
}

// TestUndockGuestRefusesWhenTheGuestIsNotOnTop (#307): after a control
// transfer the demoted owner's components sit at the BOTTOM of the stack while
// the ownership tags say they are the guest's. Peeling the tail there returned
// the OTHER player's vehicle under this player's name and stable ID — silently,
// and permanently, since a repair dock/undock cycle re-entrenched the corrupted
// tags. Refuse instead.
func TestUndockGuestRefusesWhenTheGuestIsNotOnTop(t *testing.T) {
	w, comp, _, newGuestFP, dockerID, dockerMass, guestMass := transferredStack(t)
	stackMass := comp.TotalMass()

	restored, ok := w.UndockGuest(0, newGuestFP, dockerID)
	if ok {
		// The pre-fix failure: ok, with the wrong hardware attached.
		t.Fatalf("UndockGuest peeled a bottom-anchored guest: returned mass %v (its own vehicle is %v, the other player's is %v)",
			restored.TotalMass(), dockerMass, guestMass)
	}
	// Refusing must leave the stack whole — no half-split, no mass lost.
	if got := comp.TotalMass(); math.Abs(got-stackMass) > 1e-6 {
		t.Errorf("refused undock still mutated the stack: mass %v, want %v", got, stackMass)
	}
	if len(comp.DockedComponents) != 2 || !StackHasGuest(comp) {
		t.Errorf("refused undock disturbed the composite: %d components, cross-player=%v",
			len(comp.DockedComponents), StackHasGuest(comp))
	}
}

// TestUndockGuestAfterTransferBackReturnsTheRightHardware (#307): the guard
// must be capable of a positive, or the refusal above proves nothing. Handing
// control back flips the tags again and puts the other party's components on
// top, where they peel correctly — and the craft that comes home carries ITS
// OWN mass, which is the attribution the bug got wrong.
func TestUndockGuestAfterTransferBackReturnsTheRightHardware(t *testing.T) {
	w, comp, newOwnerFP, newGuestFP, _, dockerMass, guestMass := transferredStack(t)

	// Control goes back to the original docker: the other party is the guest
	// again, its components on top.
	RetagStackForTransfer(comp, newOwnerFP, newGuestFP)

	restored, ok := w.UndockGuest(0, newOwnerFP, 99)
	if !ok {
		t.Fatal("UndockGuest refused a top-anchored guest — the guard refuses everything")
	}
	if got := restored.TotalMass(); math.Abs(got-guestMass) > 1e-3 {
		t.Errorf("returned craft mass = %v, want the guest's own %v (got the other player's %v?)", got, guestMass, dockerMass)
	}
	if got := w.Crafts[0].TotalMass(); math.Abs(got-dockerMass) > 1e-3 {
		t.Errorf("remaining stack mass = %v, want the docker's own %v", got, dockerMass)
	}
}

// TestRetagStackForTransfer: transfer flips ownership — the holder's own
// components become the departing guest's, and the recipient's guest
// components become the new holder's own. Idempotent for a same-owner call.
func TestRetagStackForTransfer(t *testing.T) {
	w, _ := NewWorld()
	earth := w.Systems[0].FindBody("Earth")
	docker := w.Crafts[0]
	docker.State.R = orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	const fromFP, toFP = "SHA256:alice", "SHA256:bob"
	guest := spacecraft.NewFromLoadout(spacecraft.LoadoutICPSID)
	guest.Primary = *earth
	guest.ID = 55
	guest.State = physics.StateVector{R: docker.State.R.Add(orbital.Vec3{X: 5}), M: guest.TotalMass()}
	comp, _, _ := w.DockGuestCraft(0, guest, toFP)

	RetagStackForTransfer(comp, fromFP, toFP)
	// The docker's (holder's) component now belongs to the departing owner;
	// the recipient's component is now unowned (the new holder's own).
	for _, dc := range comp.DockedComponents {
		switch dc.CraftID {
		case docker.ID:
			if dc.Owner != fromFP {
				t.Errorf("holder component owner = %q, want %q", dc.Owner, fromFP)
			}
		case 55:
			if dc.Owner != "" {
				t.Errorf("recipient component owner = %q, want empty", dc.Owner)
			}
		}
	}
	// Still a cross-player stack (now owned the other way).
	if !StackHasGuest(comp) {
		t.Error("post-transfer stack lost its cross-player provenance")
	}
}

// ADR 0053 "Settled here" item 1, cross-player: the docker (the approacher,
// pulled onto the friend's port) is the fusion lead and its hull does not move.
// The composite sits at the docker's position, not at a mass centroid up to a
// stack length away, so the guest component drawn above the seam is where the
// two hulls were the tick before.
func TestDockGuestCraftKeepsTheDockersPosition(t *testing.T) {
	w, _ := NewWorld()
	earth := w.Systems[0].FindBody("Earth")
	docker := w.Crafts[0]
	docker.State.R = orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	docker.State.V = orbital.Vec3{Y: math.Sqrt(earth.GravitationalParameter() / docker.State.R.Norm())}
	before := docker.State.R

	guest := spacecraft.NewFromLoadout(spacecraft.LoadoutICPSID)
	guest.Primary = *earth
	guest.ID = 4243
	guest.State = physics.StateVector{R: before.Add(orbital.Vec3{X: 18}), V: docker.State.V, M: guest.TotalMass()}

	comp, _, ok := w.DockGuestCraft(0, guest, guestFP)
	if !ok {
		t.Fatal("DockGuestCraft failed")
	}
	if d := comp.State.R.Sub(before).Norm(); d > 1e-9 {
		t.Errorf("composite moved %.3f m from the docker's position (mass-centroid jump)", d)
	}
}

// guestStationWorld is a Gateway with an own tug docked on radial 1 and a
// friend's tug (ID 700) docked by DockGuestCraft: a shared stack with a side
// visitor of the owner's.
func guestStationWorld(t *testing.T) *World {
	t.Helper()
	w, err := NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = nil, -1
	for _, id := range []string{"Gateway", "RCS-tug"} {
		c, err := w.SpawnCraft(SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		if len(w.Crafts) == 2 {
			c.State = w.Crafts[0].State
		}
	}
	w.SetActiveCraftIdx(1)
	w.SetTargetCraft(0)
	w.SetTargetPort("1:side-a")
	w.DockCrafts(1, 0)
	guest := spacecraft.NewFromLoadout("rcs-tug")
	guest.Primary = w.Crafts[0].Primary
	guest.ID = 700
	guest.State = w.Crafts[0].State
	if _, _, ok := w.DockGuestCraft(0, guest, guestFP); !ok {
		t.Fatal("setup: guest dock refused")
	}
	return w
}

// ADR 0074 decision 4: the U list on a shared stack names the friend's vessel
// as the one the owner seat may release, and the owner's own vessels as rows
// that stay refused; a stack with no guest has no shared list. Redundant with:
// none.
func TestSharedRowsMarkTheFriendsVessel(t *testing.T) {
	w := guestStationWorld(t)
	rows := w.SharedRows(0)
	var guests []string
	for _, r := range rows {
		if r.Guest {
			guests = append(guests, r.Name)
		}
	}
	if len(rows) < 3 || len(guests) != 1 {
		t.Fatalf("rows %+v: want the owner's vessels and one guest row", rows)
	}
	if w.SharedRows(-1) != nil {
		t.Error("a bad index has rows")
	}
	solo := guestStationWorld(t)
	solo.Crafts[0].DockedComponents[len(solo.Crafts[0].DockedComponents)-1].Owner = ""
	if solo.SharedRows(0) != nil {
		t.Error("a stack with no guest has a shared list")
	}
}

// The guest dock honours the ports that meet (ADR 0074 decision 7): a guest
// sitting off the station's open radial 2 port hangs on that port, not nose to
// nose, and the dock is a flight dock by mark. Redundant with: none.
func TestDockGuestCraftHangsWhereItDockedAndMarksIt(t *testing.T) {
	w := guestStationWorld(t)
	w.Crafts[0].DockedComponents = w.Crafts[0].DockedComponents[:len(w.Crafts[0].DockedComponents)-1] // the guest leaves again: rebuild below
	st := w.Crafts[0]
	st.Stages = st.Stages[:len(st.Stages)-1]
	st.SyncFields()
	g := VesselPortGeometry(st)
	var target DockPort
	for _, p := range g.Ports {
		if p.End == spacecraft.PortEndSideB {
			target = p
		}
	}
	if target.End == "" {
		t.Fatalf("setup: no open radial 2 port in %+v", g.Ports)
	}
	guest := spacecraft.NewFromLoadout("rcs-tug")
	guest.Primary = st.Primary
	guest.ID = 701
	guest.CurrentAttitudeDir = g.Axis // so the guest has a known shape and a free port
	guest.State = st.State
	guest.State.R = st.State.R.Add(g.Axis.Scale(target.OffsetM)).Add(g.Side.Scale(target.LateralM + 1.0*target.DirL))
	comp, _, ok := w.DockGuestCraft(0, guest, guestFP)
	if !ok {
		t.Fatal("guest dock refused")
	}
	k := len(comp.DockedComponents) - 1
	m := comp.DockedComponents[k].Mate
	if comp.DockedComponents[k].Owner != guestFP || m == nil || m.HostEnd != spacecraft.PortEndSideB {
		t.Errorf("guest component %+v mate %+v: want it hung on the radial 2 port", comp.DockedComponents[k].Owner, m)
	}
	if !spacecraft.SeamIsDock(comp.DockedComponents, k) {
		t.Error("the guest's seam is not a flight dock")
	}
}

// The two Worlds of a cross-player dock are never on the same instant, so the port
// recorded is the one the tug faces, not the one the skew points at; skew 0 is the
// equal case (review L2 F3).
func TestGuestDockPortIgnoresClockSkew(t *testing.T) {
	const guestFPx = guestFP
	for _, flown := range []string{"1:bottom", "1:side-a", "1:side-b"} {
		for _, skew := range []float64{0, 0.05, -0.05} {
			w := mustWorld(t)
			w.Crafts, w.ActiveCraftIdx = nil, -1
			tug, err := w.SpawnCraft(SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
			if err != nil {
				t.Fatal(err)
			}
			gw, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "earth", AltitudeM: 400e3})
			if err != nil {
				t.Fatal(err)
			}
			gw.State = tug.State
			gw.State.R = gw.State.R.Add(tug.State.V.Unit().Scale(1000)) // station well clear
			gg := VesselPortGeometry(gw)
			var gi0 int
			for i, p := range gg.Ports {
				if p.Key == flown {
					gi0 = i
				}
			}
			tug.CurrentAttitudeDir = gg.PortDir(gi0).Scale(-1) // the magnet's turn: nose to nose
			tg := VesselPortGeometry(tug)
			gi := -1
			for i, p := range gg.Ports {
				if p.Key == flown {
					gi = i
				}
			}
			if gi < 0 || len(tg.Ports) == 0 {
				t.Fatalf("setup: ports %q / tug %d", freeKeys(gw), len(tg.Ports))
			}
			// Tug flown onto the station's port: tug's port point == station's port point.
			target := gg.PortPoint(gw.State.R, gi)
			tug.State.R = target.Sub(tg.PortRel(0))
			// The station's report is from the friend's clock: one tick off along track.
			gw.State.R = gw.State.R.Add(gw.State.V.Scale(skew))
			guest, ok := w.RemoveCraftByID(gw.ID)
			if !ok {
				t.Fatal("remove guest")
			}
			comp, _, ok := w.DockGuestCraft(0, guest, guestFPx)
			if !ok {
				t.Fatal("DockGuestCraft refused")
			}
			got := "?"
			for i, k := range comp.DockedComponents {
				if k.Owner == guestFPx && k.Mate != nil && k.Mate.Host == 0 && i > 0 {
					got = fmt.Sprintf("%d:%s", i-1, k.Mate.End)
				}
			}
			if got != flown {
				t.Errorf("flown to %s with skew %+.2fs: dock recorded on %s", flown, skew, got)
			}
		}
	}
}

// A Gateway that docked as a guest comes home whole: both parts, the PPE-to-HALO
// mate, its three free ports, and `space` still refused, not as a part-less PPE
// (review L2 F4). The docker is left a lone tug.
func TestUndockGuestReturnsAWholeGateway(t *testing.T) {
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	tug, err := w.SpawnCraft(SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	gw, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	gw.ID = 777
	gw.State = tug.State
	gg := VesselPortGeometry(gw)
	tug.CurrentAttitudeDir = gg.PortDir(0).Scale(-1)
	tg := VesselPortGeometry(tug)
	tug.State.R = gg.PortPoint(gw.State.R, 0).Sub(tg.PortRel(0))
	want := freeKeys(gw)
	guest, ok := w.RemoveCraftByID(gw.ID)
	if !ok {
		t.Fatal("remove guest")
	}
	if _, _, ok := w.DockGuestCraft(0, guest, guestFP); !ok {
		t.Fatal("DockGuestCraft refused")
	}
	back, ok := w.UndockGuest(0, guestFP, 777)
	if !ok {
		t.Fatal("UndockGuest refused a multi-part guest")
	}
	if len(back.Stages) != 2 || len(back.DockedComponents) != 2 {
		t.Fatalf("guest came home with %d stages, %d parts, want 2 and 2", len(back.Stages), len(back.DockedComponents))
	}
	for i, k := range back.DockedComponents {
		if k.Owner != "" || (k.Mate != nil && (k.Mate.Host < 0 || k.Mate.Host >= len(back.DockedComponents))) {
			t.Errorf("part %d: owner %q mate %+v", i, k.Owner, k.Mate)
		}
	}
	if got := freeKeys(back); got != want {
		t.Errorf("free ports %q, want %q", got, want)
	}
	w.Crafts = append(w.Crafts, back)
	if _, _, err := w.StageActive(len(w.Crafts) - 1); !errors.Is(err, ErrStageOnlyOne) {
		t.Errorf("space on the returned Gateway = %v, want ErrStageOnlyOne", err)
	}
	if len(w.Crafts[0].DockedComponents) != 0 {
		t.Errorf("docker still a composite: %d parts", len(w.Crafts[0].DockedComponents))
	}
}
