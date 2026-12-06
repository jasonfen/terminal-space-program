package relay

import (
	"errors"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// stageToTheJoint presses stage until the press at the guest's joint is
// refused (Jason's rule, 2026-12-03: space never parts docked vessels, shared
// stacks included), and checks the guest is still docked afterwards. It then
// releases the guest from the owner's seat while the guest is away: the way a
// staged-down stack hands the guest's Vessel back is now the release, not a
// stage press through the lead.
func (r *rig) stageToTheJoint() {
	r.t.Helper()
	c, idx, ok := r.wA.CraftByID(r.snap().CompositeID)
	if !ok {
		r.t.Fatal("test setup: no Composite in the owner World")
	}
	for i := 0; i < 20; i++ {
		ni, _, err := r.wA.StageActive(idx)
		if errors.Is(err, sim.ErrStageAtDock) {
			break
		}
		if err != nil {
			r.t.Fatalf("StageActive: %v", err)
		}
		idx = ni
		c, idx, _ = r.wA.CraftByID(r.snap().CompositeID)
	}
	if _, _, err := r.wA.StageActive(idx); !errors.Is(err, sim.ErrStageAtDock) {
		r.t.Fatalf("test setup: the press at the guest's joint gave %v, want ErrStageAtDock", err)
	}
	if !sim.StackHasGuest(c) {
		r.t.Fatalf("test setup: the guest left the stack by staging")
	}
}

// releaseToTheAbsentGuest is the owner's U with the guest away: the Parcel path.
func (r *rig) releaseToTheAbsentGuest() {
	r.t.Helper()
	if ok, why := r.l.RequestRelease(fpA, func(string) bool { return false }); !ok {
		r.t.Fatalf("RequestRelease refused: %s", why)
	}
	c, _, _ := r.wA.CraftByID(r.snap().CompositeID)
	r.xDry = 0
	for _, dc := range c.DockedComponents {
		if dc.Owner != "" {
			r.xDry = dc.DryMass
		}
	}
}

// F4 (changed 2026-12-03, ADR 0074 settled 7): was "the owner stages through
// their whole lead while a guest is docked; what is left of the stack is the
// guest's Vessel, so it goes back to the guest as a Parcel (the release path),
// not DockLost, and the owner stops flying it". Now space stops at the guest's
// joint, the stack stays docked with no chip for either seat, and the owner's
// release then hands the guest's Vessel back as a Parcel, not DockLost.
func TestOwnerStagingAtTheGuestJointHoldsThenReleaseHandsTheVesselBack(t *testing.T) {
	r := newRig(t, 407)
	r.guestTick()
	r.ownerTick()
	r.ack()
	r.stageToTheJoint()
	if held := append(r.ownerTick(), r.guestTick()...); hasKind(held, sim.SessionEventDockLost) || hasKind(held, sim.SessionEventParcelReturned) {
		t.Errorf("F4: a refused press at the joint lost or returned the guest: %+v", held)
	}
	r.oneGuestVessel("while the stack holds at the joint")
	r.releaseToTheAbsentGuest()
	chips := append(r.ownerTick(), r.guestTick()...)
	chips = append(chips, r.guestTick()...)
	if hasKind(chips, sim.SessionEventDockLost) {
		t.Errorf("F4: a stack that only staged was reaped as DockLost: %+v", chips)
	}
	if !hasKind(chips, sim.SessionEventParcelReturned) {
		t.Errorf("F4: the guest got no 'released your vessel' chip: %+v", chips)
	}
	r.oneGuestVessel("after the owner staged through the lead")
	for _, c := range r.wA.Crafts {
		if sim.StackHasGuest(c) || c.ID == r.xID {
			t.Errorf("F4: the owner still holds the guest's hardware: craft %d %q", c.ID, c.Name)
		}
	}
	found := false
	for _, c := range r.wB.Crafts {
		found = found || c.ID == r.xID
	}
	if !found {
		t.Errorf("F4: the guest's Vessel is not on the guest's slate")
	}
}

// Crash after the hand-back (changed 2026-12-03 as above: the hand-back now
// follows the owner's release at the joint, not a press through the lead): the
// owner's stale payload still holds the pre-staging stack; repair must not
// resurrect a second copy of the Vessel.
func TestRepairDoesNotResurrectGuestVesselHandedBackAfterStaging(t *testing.T) {
	r := newRig(t, 408)
	r.guestTick()
	r.ownerTick()
	r.ack()
	ownerStale := viaDisk(t, r.wA) // written before the staging
	r.stageToTheJoint()
	r.releaseToTheAbsentGuest()
	r.ownerTick() // hand-back parked on the record
	r.crash()
	r.wA = ownerStale
	r.l.Repair(r.wA, fpA)
	r.l.Repair(r.wB, fpB)
	r.settle()
	r.oneGuestVessel("after a crash following the hand-back")
	for _, c := range r.wA.Crafts {
		if sim.StackHasGuest(c) {
			t.Errorf("F4: the owner's repaired World still carries the guest's parts")
		}
	}
}
