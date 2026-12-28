package save

import (
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// ghostBoundCraft builds a craft carrying a ghost ref on all three
// surfaces CraftToWire round-trips: Target, a planted node, and the
// active burn. Shared by the transfer-sanitize tests below.
func ghostBoundCraft(t *testing.T) *spacecraft.Spacecraft {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.DeployedBy = 77 // a carrier in this world (#1169)
	c.Target = spacecraft.Target{Kind: spacecraft.TargetGhost, CraftID: 987654, GhostOwner: "SHA256:gern"}
	c.LaunchZoom = 2.5 // the sender's camera
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode:             spacecraft.BurnTarget,
		DV:               42,
		TriggerTime:      w.Clock.SimTime.Add(time.Minute),
		PrimaryID:        c.Primary.ID,
		TargetGhostOwner: "SHA256:gern",
		TargetCraftID:    987654,
	})
	c.ActiveBurn = &spacecraft.ActiveBurn{
		Mode:             spacecraft.BurnTarget,
		DVRemaining:      15,
		EndTime:          w.Clock.SimTime.Add(30 * time.Second),
		PrimaryID:        c.Primary.ID,
		Throttle:         1,
		TargetGhostOwner: "SHA256:gern",
		TargetCraftID:    987654,
	}
	return c
}

// TestCraftToWireKeepsGhostRefsForSession is the control: the plain
// session save/reconnect path (CraftToWire) preserves every ghost ref,
// as #294 review finding 5 already established and ghost_node_ref_test.go
// / ghost_target_test.go cover end to end via Save/Load. Restated here,
// side by side with the transfer variant below, so the two paths' actual
// divergence is visible in one place.
func TestCraftToWireKeepsGhostRefsForSession(t *testing.T) {
	c := ghostBoundCraft(t)
	wc := CraftToWire(c)

	if wc.Target == nil || wc.Target.Kind != int(spacecraft.TargetGhost) || wc.Target.GhostOwner != "SHA256:gern" {
		t.Errorf("session wire Target = %+v, want the ghost ref kept", wc.Target)
	}
	if wc.LaunchZoom != 2.5 || CraftToWireForTransfer(c).LaunchZoom != 0 || c.LaunchZoom != 2.5 {
		t.Errorf("launch zoom: session %v, transfer %v, live %v; want 2.5, 0, 2.5",
			wc.LaunchZoom, CraftToWireForTransfer(c).LaunchZoom, c.LaunchZoom)
	}
	if len(wc.Nodes) != 1 || wc.Nodes[0].TargetGhostOwner != "SHA256:gern" || wc.Nodes[0].TargetCraftID != 987654 {
		t.Errorf("session wire node ref = %+v, want the ghost ref kept", wc.Nodes)
	}
	if wc.ActiveBurn == nil || wc.ActiveBurn.TargetGhostOwner != "SHA256:gern" || wc.ActiveBurn.TargetCraftID != 987654 {
		t.Errorf("session wire ActiveBurn ref = %+v, want the ghost ref kept", wc.ActiveBurn)
	}
}

// TestCraftToWireForTransferStripsGhostRefs — #294 review finding 3. A
// dock-ledger parcel/return/transfer payload is delivered into a
// DIFFERENT player's world, where a ghost ref (owner fingerprint +
// remote craft ID) can never resolve and can even alias the
// RECIPIENT's own fingerprint. The sanitized wrapper must drop the
// ghost Target outright and strip the ghost ref from every node and
// the active burn — while leaving everything else (burn geometry, Δv,
// mode) untouched.
func TestCraftToWireForTransferStripsGhostRefs(t *testing.T) {
	c := ghostBoundCraft(t)
	wc := CraftToWireForTransfer(c)
	if wc.DeployedBy != 0 {
		t.Errorf("transfer wire DeployedBy = %d, want it dropped: the id names another vessel there", wc.DeployedBy)
	}

	if wc.Target != nil {
		t.Errorf("transfer wire Target = %+v, want nil (ghost target dropped outright)", wc.Target)
	}
	if len(wc.Nodes) != 1 {
		t.Fatalf("transfer wire lost the node itself, not just its ref: %+v", wc.Nodes)
	}
	if wc.Nodes[0].TargetGhostOwner != "" || wc.Nodes[0].TargetCraftID != 0 {
		t.Errorf("transfer wire node ref = %+v, want the ghost ref stripped", wc.Nodes[0])
	}
	if wc.Nodes[0].DV != 42 || wc.Nodes[0].Mode != int(spacecraft.BurnTarget) {
		t.Errorf("transfer wire node lost its burn geometry: %+v", wc.Nodes[0])
	}
	if wc.ActiveBurn == nil {
		t.Fatal("transfer wire lost the active burn itself, not just its ref")
	}
	if wc.ActiveBurn.TargetGhostOwner != "" || wc.ActiveBurn.TargetCraftID != 0 {
		t.Errorf("transfer wire ActiveBurn ref = %+v, want the ghost ref stripped", wc.ActiveBurn)
	}
	if wc.ActiveBurn.DVRemaining != 15 {
		t.Errorf("transfer wire ActiveBurn lost its DVRemaining: %+v", wc.ActiveBurn)
	}
}

// TestCraftToWireForTransferStripsLocalRefsToo — #294 review round 3
// finding G. A LOCAL craft ref (no ghost owner) is just as unsafe to
// carry across a dock-ledger transfer as a ghost ref, for a different
// reason: w.AdoptCraft remaps only the TRANSFERRED craft's own id, not
// the TargetCraftID a node (or the active burn) on it points at. A node
// planted against the sender's SISTER craft transfers with that
// sender-local id intact, and in the recipient's world the same numeric
// id belongs to whatever unrelated vessel happens to hold it — the
// node then fires at a craft the player never chose. The sanitizer must
// strip local refs (Target, nodes, active burn) exactly like ghost
// refs, leaving the burn geometry (Δv, mode) untouched.
func TestCraftToWireForTransferStripsLocalRefsToo(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Target = spacecraft.Target{Kind: spacecraft.TargetCraft, CraftID: 12345}
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode:          spacecraft.BurnTargetPrograde,
		DV:            10,
		TriggerTime:   w.Clock.SimTime.Add(time.Minute),
		PrimaryID:     c.Primary.ID,
		TargetCraftID: 12345, // local ref, no ghost owner
	})
	c.ActiveBurn = &spacecraft.ActiveBurn{
		Mode:          spacecraft.BurnTargetPrograde,
		DVRemaining:   20,
		EndTime:       w.Clock.SimTime.Add(30 * time.Second),
		PrimaryID:     c.Primary.ID,
		Throttle:      1,
		TargetCraftID: 12345, // local ref
	}

	wc := CraftToWireForTransfer(c)

	if wc.Target != nil {
		t.Errorf("transfer wire Target = %+v, want nil (local target dropped too)", wc.Target)
	}
	if len(wc.Nodes) != 1 {
		t.Fatalf("transfer wire lost the node itself, not just its ref: %+v", wc.Nodes)
	}
	if wc.Nodes[0].TargetCraftID != 0 || wc.Nodes[0].TargetGhostOwner != "" {
		t.Errorf("local node ref survived the transfer sanitizer: %+v", wc.Nodes[0])
	}
	if wc.Nodes[0].DV != 10 || wc.Nodes[0].Mode != int(spacecraft.BurnTargetPrograde) {
		t.Errorf("transfer wire node lost its burn geometry: %+v", wc.Nodes[0])
	}
	if wc.ActiveBurn == nil {
		t.Fatal("transfer wire lost the active burn itself, not just its ref")
	}
	if wc.ActiveBurn.TargetCraftID != 0 || wc.ActiveBurn.TargetGhostOwner != "" {
		t.Errorf("local ActiveBurn ref survived the transfer sanitizer: %+v", wc.ActiveBurn)
	}
	if wc.ActiveBurn.DVRemaining != 20 {
		t.Errorf("transfer wire ActiveBurn lost its DVRemaining: %+v", wc.ActiveBurn)
	}
}

// TestCraftToWireForTransferLeavesUntargetedFieldsAlone — the
// sanitizer must be surgical: a craft carrying no target-relative refs
// at all round-trips through the transfer path exactly like the plain
// session path, and an untargeted node's non-target fields are
// untouched.
func TestCraftToWireForTransferLeavesUntargetedFieldsAlone(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Target = spacecraft.Target{Kind: spacecraft.TargetBody, BodyIdx: 1}
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode:        spacecraft.BurnPrograde,
		DV:          10,
		TriggerTime: w.Clock.SimTime.Add(time.Minute),
		PrimaryID:   c.Primary.ID,
	})

	wc := CraftToWireForTransfer(c)

	if wc.Target == nil || wc.Target.Kind != int(spacecraft.TargetBody) || wc.Target.BodyIdx != 1 {
		t.Errorf("untargeted-relative body target dropped by the transfer sanitizer: %+v", wc.Target)
	}
	if len(wc.Nodes) != 1 || wc.Nodes[0].DV != 10 || wc.Nodes[0].Mode != int(spacecraft.BurnPrograde) {
		t.Errorf("non-target node altered by the transfer sanitizer: %+v", wc.Nodes)
	}
}

// ADR 0081 slice 6: a vessel that changes hands comes off the autopilot, the
// engine it was steering cut; a session save keeps both.
func TestTransferEndsTheAscent(t *testing.T) {
	c := ghostBoundCraft(t)
	c.ManualBurn = &spacecraft.ManualBurn{StartTime: time.Unix(5, 0)}
	c.Ascent = &spacecraft.AscentAutopilot{TargetAltM: 2e5, PrimaryID: c.Primary.ID, Normal: orbital.Vec3{Z: 1}}
	if wc := CraftToWire(c); wc.Ascent == nil || wc.Ascent.LitNano == 0 {
		t.Fatalf("session wire ascent = %+v, want it kept, lit", wc.Ascent)
	}
	if wc := CraftToWireForTransfer(c); wc.Ascent != nil {
		t.Errorf("transfer wire ascent = %+v, want none", wc.Ascent)
	}
	if got := spacecraft.StripCrossOwnerTargetRefs(c); got.Ascent != nil || got.ManualBurn != nil || c.Ascent == nil || c.ManualBurn == nil {
		t.Errorf("handed over: ascent %v burn %v (sender's %v %v), want none, out, and the sender's untouched", got.Ascent != nil, got.ManualBurn != nil, c.Ascent != nil, c.ManualBurn != nil)
	}
	// coasting, the autopilot is not steering the engine: a pilot's burn stays
	c.Ascent.Coast = true
	if got := spacecraft.StripCrossOwnerTargetRefs(c); got.Ascent != nil || got.ManualBurn == nil {
		t.Errorf("handed over in the coast: ascent %v burn %v, want none, burning", got.Ascent != nil, got.ManualBurn != nil)
	}
}
