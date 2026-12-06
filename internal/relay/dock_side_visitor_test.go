package relay

// New file, one-line reason: five scenario rows over the existing rig
// (dock_repair_test.go is the rig, dock_f4_test.go and dock_release_test.go
// hold the other scenarios) with one new ingredient, a side visitor on the stack.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// newSideRig is newRig with the owner flying a Gateway that already carries an
// own RCS tug on radial 1 (ADR 0074 decision 7's shape): the guest docks onto a
// stack that has a side visitor.
func newSideRig(t *testing.T, xID uint64) *rig {
	t.Helper()
	l := NewDockLedger()
	wA, wB := sideVisitorStation(t), newWorld(t)
	wB.Clock.SimTime = wA.Clock.SimTime
	wB.ActiveCraft().ID = xID
	wB.ActiveCraft().State = wA.ActiveCraft().State
	r := &rig{t: t, l: l, wA: wA, wB: wB, xID: xID, xDry: wB.ActiveCraft().DryMass}
	if _, ok := l.Claim(fpA, "alice", wA.ActiveCraft().ID, fpB, "bob", xID); !ok {
		t.Fatalf("test setup: Claim refused")
	}
	r.reports = reportMap(NewStore(), wA, wB, time.Now())
	return r
}

// visitorOnce fails unless the owner's side visitor exists exactly once across
// the owner World's vessels and parts, docked reports how many vessels are docked in flight on it (-1 skips), and it is still hung on the stack's mate
// tree when mates is true (they do not survive a reload from disk: schema 26).
func (r *rig) visitorOnce(why string, mates bool, docked int) {
	r.t.Helper()
	n, hung := 0, false
	for _, c := range r.wA.Crafts {
		if c.Name == "RCS Tug-1" {
			n++
		}
		for _, dc := range c.DockedComponents {
			if dc.Name == "RCS Tug-1" && dc.Owner == "" {
				n++
			}
		}
		for _, p := range sim.ReportPorts(c) { // hung on radial 1, where it docked
			hung = hung || p.Docked == "RCS Tug-1" && p.End == "side-a"
		}
	}
	if n != 1 {
		r.t.Errorf("%s: the owner's side visitor exists %d times, want 1", why, n)
	}
	if mates && !hung {
		r.t.Errorf("%s: the side visitor lost its mate", why)
	}
	if docked >= 0 {
		got := 0
		for _, c := range r.wA.Crafts {
			got += spacecraft.DockedCount(c.DockedComponents)
		}
		if got != docked {
			r.t.Errorf("%s: %d vessels docked in flight on the owner's stack, want %d", why, got, docked)
		}
	}
}

// ADR 0074 decision 7, the five paths the coordinator named, each with a side
// visitor on the stack. A live guest undocks (hand-back); the owner releases an
// absent guest (Parcel); the guest drops and reconnects while docked; a stale
// owner payload is repaired (mates are lost in the reload: schema 26 is part 9);
// the host restarts mid-dock. Redundant with: none.
func TestSharedStackWithASideVisitorSurvivesEveryPath(t *testing.T) {
	t.Run("guest hands back", func(t *testing.T) {
		r := newSideRig(t, 501)
		r.guestTick()
		r.ownerTick()
		r.ack()
		r.visitorOnce("docked", true, 2)
		if !r.l.RequestUndock(fpB, r.xID) {
			t.Fatal("undock refused")
		}
		var chips []DockChip
		for i := 0; i < 3; i++ {
			chips = append(chips, r.ownerTick()...)
			chips = append(chips, r.guestTick()...)
		}
		r.oneGuestVessel("after the hand-back")
		r.visitorOnce("after the hand-back", true, 1)
		if !hasKind(chips, sim.SessionEventUndocked) {
			t.Errorf("no undocked chip: %+v", chips)
		}
		if got, _, ok := r.wB.CraftByID(r.xID); !ok || sim.StackHasGuest(got) {
			t.Errorf("the guest's own vessel is not back on their slate")
		}
	})
	t.Run("owner releases an absent guest as a parcel", func(t *testing.T) {
		r := newSideRig(t, 502)
		r.guestTick()
		r.ownerTick()
		r.ack()
		if ok, why := r.l.RequestRelease(fpA, func(string) bool { return false }); !ok {
			t.Fatalf("release refused: %s", why)
		}
		r.ownerTick()
		var chips []DockChip
		for i := 0; i < 3; i++ {
			chips = append(chips, r.ownerTick()...)
			chips = append(chips, r.guestTick()...)
		}
		r.oneGuestVessel("after the parcel")
		r.visitorOnce("after the parcel", true, 1)
		if !hasKind(chips, sim.SessionEventParcelReturned) {
			t.Errorf("no parcel chip: %+v", chips)
		}
	})
	t.Run("guest drops and reconnects while docked", func(t *testing.T) {
		r := newSideRig(t, 503)
		r.guestTick()
		r.ownerTick()
		r.ack()
		r.wB = newWorld(t) // the guest's session ended and a new one began: no craft, no dock state
		r.wB.Crafts, r.wB.ActiveCraftIdx = nil, -1
		r.wB.Clock.SimTime = r.wA.Clock.SimTime
		for i := 0; i < 3; i++ {
			r.guestTick()
			r.ownerTick()
		}
		if !r.l.IsGuest(fpB) {
			t.Error("the reconnected guest is not a guest of the stack any more")
		}
		r.visitorOnce("after the reconnect", true, 2)
		r.l.RequestUndock(fpB, r.xID)
		for i := 0; i < 3; i++ {
			r.ownerTick()
			r.guestTick()
		}
		r.oneGuestVessel("after the reconnect and the undock")
		r.visitorOnce("after the reconnect and the undock", true, 1)
	})
	t.Run("stale owner payload repaired", func(t *testing.T) {
		r := newSideRig(t, 504)
		r.guestTick()
		r.ownerTick()
		r.ack()
		ownerStale := viaDisk(t, r.wA)
		r.l.RequestUndock(fpB, r.xID)
		r.ownerTick()
		r.crash()
		r.wA = ownerStale
		r.l.Repair(r.wA, fpA)
		r.settle()
		r.oneGuestVessel("after the repair")
		r.visitorOnce("after the repair", true, -1)
	})
	t.Run("host restart mid-dock", func(t *testing.T) {
		r := newSideRig(t, 505)
		r.guestTick()
		r.ownerTick()
		r.ack()
		r.crash()
		r.settle()
		r.oneGuestVessel("after the restart")
		r.visitorOnce("after the restart", true, 2)
		r.l.RequestUndock(fpB, r.xID)
		r.settle()
		r.oneGuestVessel("after the restart and the undock")
		r.visitorOnce("after the restart and the undock", true, 1)
	})
	t.Run("host restart reloads both worlds from disk", func(t *testing.T) {
		r := newSideRig(t, 506)
		r.guestTick()
		r.ownerTick()
		r.ack()
		want := stackPicture(r.wA)
		r.crash()
		r.wA, r.wB = viaDisk(t, r.wA), viaDisk(t, r.wB)
		r.l.Repair(r.wA, fpA)
		r.l.Repair(r.wB, fpB)
		r.settle()
		r.oneGuestVessel("after a restart that reloads both worlds")
		r.visitorOnce("after a restart that reloads both worlds", true, 2) // schema 26 keeps the mate and the mark
		if got := stackPicture(r.wA); got != want {
			t.Errorf("the shared stack came back different from disk:\n--- before\n%s--- after\n%s", want, got)
		}
		r.l.RequestUndock(fpB, r.xID)
		r.settle()
		r.oneGuestVessel("after the reload and the undock")
		r.visitorOnce("after the reload and the undock", true, 1)
	})
}

// stackPicture is what a friend sees of the owner's stack: the ports with the
// docked names, the blocks, the count and `space`'s refusal.
func stackPicture(w *sim.World) string {
	var b strings.Builder
	for _, c := range w.Crafts {
		fmt.Fprintf(&b, "%s count=%d ports=%v blocks=%v\n", c.Name, spacecraft.DockedCount(c.DockedComponents), sim.ReportPorts(c), sim.ReportBlocks(c))
	}
	return b.String()
}

// gatewayGuestRig: alice flies a tug (docker), bob's only vessel is a spawned
// Gateway at the same spot (the guest). Claim, hand over, fuse.
func gatewayGuestRig(t *testing.T, guestID uint64, loadout ...string) (*DockLedger, *sim.World, *sim.World, map[string]CraftReport) {
	t.Helper()
	lo := "Gateway"
	if len(loadout) > 0 {
		lo = loadout[0]
	}
	l := NewDockLedger()
	wA, wB := newWorld(t), newWorld(t)
	wB.Clock.SimTime = wA.Clock.SimTime
	wB.Crafts, wB.ActiveCraftIdx = nil, -1
	gw, err := wB.SpawnCraft(sim.SpawnSpec{LoadoutID: lo, ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	gw.ID = guestID
	gw.State = wA.ActiveCraft().State
	if _, ok := l.Claim(fpA, "alice", wA.ActiveCraft().ID, fpB, "bob", guestID); !ok {
		t.Fatal("Claim refused")
	}
	reports := reportMap(NewStore(), wA, wB, time.Now())
	l.Reconcile(wB, fpB, reports)
	l.Reconcile(wA, fpA, reports)
	if len(wA.Crafts) != 1 || !sim.StackHasGuest(wA.Crafts[0]) {
		t.Fatalf("setup: no cross-player stack (crafts %d)", len(wA.Crafts))
	}
	return l, wA, wB, reports
}

// Docking to a friend's Gateway can be undone: the guest's U and the owner's release both
// work for a multi-part guest, as for a lone tug (review L2 F4).
func TestAGatewayGuestCanLeaveFromEitherSeat(t *testing.T) {
	const guestID = 777
	t.Run("guest U", func(t *testing.T) {
		l, wA, wB, reports := gatewayGuestRig(t, guestID)
		if !l.RequestUndock(fpB, guestID) {
			t.Fatal("RequestUndock: no active dock")
		}
		l.Reconcile(wA, fpA, reports)
		gchips := l.Reconcile(wB, fpB, reports)
		if sim.StackHasGuest(wA.Crafts[0]) || hasChip(gchips, sim.SessionEventUndockRefused) {
			t.Errorf("guest's U refused: still a cross-player stack, UndockRefused chip=%v", hasChip(gchips, sim.SessionEventUndockRefused))
		}
	})
	t.Run("owner release", func(t *testing.T) {
		l, wA, _, reports := gatewayGuestRig(t, guestID)
		if ok, why := l.RequestRelease(fpA, func(string) bool { return true }); !ok {
			t.Fatalf("RequestRelease: %s", why)
		}
		chips := l.Reconcile(wA, fpA, reports)
		if sim.StackHasGuest(wA.Crafts[0]) || hasChip(chips, sim.SessionEventReleaseRefused) {
			t.Errorf("owner's release refused: ReleaseRefused chip=%v", hasChip(chips, sim.SessionEventReleaseRefused))
		}
	})
}

// Control: the same undock with a lone tug as the guest works.
func TestALoneTugGuestCanLeave(t *testing.T) {
	l, wA, _, reports := gatewayGuestRig(t, 777, "RCS-tug")
	if !l.RequestUndock(fpB, 777) {
		t.Fatal("RequestUndock: no active dock")
	}
	l.Reconcile(wA, fpA, reports)
	if sim.StackHasGuest(wA.Crafts[0]) {
		t.Errorf("control: a lone tug guest could not leave")
	}
}
