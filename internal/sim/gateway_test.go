package sim

import (
	"errors"
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// ADR 0073 S1, the sim-side guards. A new file: the pins span spawn, staging,
// undock, dock and comms for one vessel family, with no single prod file.

func spawnGateway(t *testing.T, id string, pad bool) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w := mustWorld(t)
	w.Crafts = nil
	w.ActiveCraftIdx = -1
	spec := SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3}
	if pad {
		spec = SpawnSpec{LoadoutID: id, ParentBodyID: "earth", Launchpad: true,
			Latitude: DefaultLaunchpadLatitude, LongitudeOffset: DefaultLaunchpadLongitudeEast}
	}
	c, err := w.SpawnCraft(spec)
	if err != nil {
		t.Fatalf("spawn %s: %v", id, err)
	}
	return w, c
}

// Guard 3: Gateway spawns docked, 18,034.8 kg, no free port.
func TestGatewaySpawnsDocked(t *testing.T) {
	_, c := spawnGateway(t, "Gateway", false)
	if len(c.DockedComponents) != 2 {
		t.Fatalf("DockedComponents = %d, want 2", len(c.DockedComponents))
	}
	if c.Name != "Gateway-1" {
		t.Errorf("title = %q, want Gateway-1", c.Name)
	}
	if !near(c.TotalMass(), 18034.8, 0.5) {
		t.Errorf("mass = %.1f kg, want 18034.8", c.TotalMass())
	}
	if VesselPortGeometry(c).HasPort() {
		t.Error("a docked pair reports a free port")
	}
}

// Guard 4: the fourth press on the launched stack refuses and leaves the pair;
// a spawned Gateway refuses the first.
func TestGatewaySpaceNeverSplitsThePair(t *testing.T) {
	w, c := spawnGateway(t, "Falcon-Heavy-Gateway", true)
	w.RecomputeCommGraph()
	idx := w.ActiveCraftIdx
	for i := 1; i <= 3; i++ {
		if _, _, err := w.StageActive(idx); err != nil {
			t.Fatalf("space #%d: %v", i, err)
		}
	}
	if len(c.Stages) != 2 || c.Stages[0].Name != "PPE" || c.Stages[1].Name != "HALO" || c.Name != "PPE" {
		t.Fatalf("after three presses: name %q stages %+v, want [PPE HALO] named PPE", c.Name, c.Stages)
	}
	n := len(w.Crafts)
	if _, _, err := w.StageActive(idx); !errors.Is(err, ErrStageOnlyOne) {
		t.Fatalf("fourth space: %v, want ErrStageOnlyOne", err)
	}
	if len(c.Stages) != 2 || len(w.Crafts) != n {
		t.Errorf("fourth space changed the stack: %d stages, %d vessels (was %d)", len(c.Stages), len(w.Crafts), n)
	}

	w, c = spawnGateway(t, "Gateway", false)
	if _, _, err := w.StageActive(w.ActiveCraftIdx); !errors.Is(err, ErrStageOnlyOne) {
		t.Fatalf("space on a spawned Gateway: %v, want ErrStageOnlyOne", err)
	}
	if len(c.Stages) != 2 {
		t.Errorf("spawned Gateway lost a stage: %d", len(c.Stages))
	}
}

// Guard 5: U gives PPE (the flown one, same ID) and HALO, each with one free port.
func TestGatewayUndockGivesTwoPortedVessels(t *testing.T) {
	w, c := spawnGateway(t, "Gateway", false)
	id := c.ID
	if !w.Undock(w.ActiveCraftIdx) {
		t.Fatal("U refused on a spawned Gateway")
	}
	if len(w.Crafts) != 2 {
		t.Fatalf("slate = %d vessels, want 2", len(w.Crafts))
	}
	ppe, halo := w.Crafts[0], w.Crafts[1]
	if ppe.ID != id || ppe.Stages[0].Name != "PPE" || halo.Stages[0].Name != "HALO" {
		t.Fatalf("pieces = %q (id %d) and %q, want PPE (id %d) and HALO", ppe.Name, ppe.ID, halo.Name, id)
	}
	if !near(ppe.TotalMass(), 9034.9, 0.5) || ppe.Thrust != 2.33 {
		t.Errorf("PPE = %.1f kg %g N, want 9034.9 kg 2.33 N", ppe.TotalMass(), ppe.Thrust)
	}
	if !near(halo.TotalMass(), 8999.9, 0.5) || halo.Thrust != 0 {
		t.Errorf("HALO = %.1f kg %g N, want 8999.9 kg and no thrust", halo.TotalMass(), halo.Thrust)
	}
	for _, v := range []*spacecraft.Spacecraft{ppe, halo} {
		if n := len(VesselPortGeometry(v).Ports); n != 1 {
			t.Errorf("%s has %d free ports, want 1", v.Name, n)
		}
	}
	w.RecomputeCommGraph()
}

// Guard 6: PPE brought inside the port gate against HALO fuses into one vessel
// with two components and no free port.
func TestGatewayDockBack(t *testing.T) {
	p := newPortPair(t, "ppe", "halo", 0.4, 0.05, 2)
	tickFor(p.w, 0.2)
	if p.w.dockMagnet == nil {
		t.Fatal("PPE at 0.4 m of HALO's port holds the gate but no magnet started")
	}
	tickFor(p.w, 5.5)
	if len(p.w.Crafts) != 1 {
		t.Fatalf("slate = %d vessels, want one composite", len(p.w.Crafts))
	}
	c := p.w.Crafts[0]
	if len(c.DockedComponents) != 2 || VesselPortGeometry(c).HasPort() {
		t.Errorf("composite: %d components, free port %v, want 2 and none", len(c.DockedComponents), VesselPortGeometry(c).HasPort())
	}
}

// Guard 7: a Dragon docks to a lone HALO; the docked pair offers no port.
func TestGatewayDragonDocksToLoneHaloOnly(t *testing.T) {
	p := newPortPair(t, "dragon-crew", "halo", 0.4, 0.05, 2)
	tickFor(p.w, 0.2)
	tickFor(p.w, 5.5)
	if len(p.w.Crafts) != 1 {
		t.Fatalf("slate = %d vessels after a Dragon docked to HALO, want one composite", len(p.w.Crafts))
	}
	_, pair := spawnGateway(t, "Gateway", false)
	if VesselPortGeometry(pair).HasPort() {
		t.Error("the docked pair offers a port to a visitor")
	}
}

// Guard 11: PPE holds a station out to 707,107 km, HALO alone to 223,607 km, and
// HALO reaches through PPE out to the 31,623 km link line (both sides pinned).
func TestGatewayCommsRanges(t *testing.T) {
	w := mustWorld(t)
	lone := func(part string, distM float64) bool {
		c := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, part)})
		radialAboveStation0(t, w, c, distM)
		w.Crafts = []*spacecraft.Spacecraft{c}
		w.EnsureCraftIDs()
		w.SetActiveCraftIdx(0)
		w.RecomputeCommGraph()
		return w.CommGraph.HasConnection(c.ID)
	}
	if !lone("ppe", 400_000e3) {
		t.Error("a lone PPE at 400,000 km with a station in view must be connected")
	}
	if lone("halo", 400_000e3) {
		t.Error("a lone HALO at 400,000 km must be out of range")
	}
	via := func(gapM float64) bool {
		ppe := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "ppe")})
		halo := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "halo")})
		radialAboveStation0(t, w, ppe, 400_000e3)
		radialAboveStation0(t, w, halo, 400_000e3+gapM)
		w.Crafts = []*spacecraft.Spacecraft{ppe, halo}
		w.EnsureCraftIDs()
		w.SetActiveCraftIdx(1)
		w.RecomputeCommGraph()
		return w.CommGraph.HasConnection(halo.ID)
	}
	if !via(31_000e3) {
		t.Error("HALO 31,000 km from PPE must connect through it")
	}
	if via(32_000e3) {
		t.Error("HALO 32,000 km from PPE is past the 31,623 km line and must not connect")
	}
}

// ADR 0073 S2 guards 4, 6 and 7: Europa Clipper, flown and heard.

// Guard S2.4: three presses leave the probe on 220 N; a fourth is refused.
func TestEuropaClipperStages(t *testing.T) {
	w, c := spawnGateway(t, "Falcon-Heavy-Europa-Clipper", true)
	w.RecomputeCommGraph()
	idx := w.ActiveCraftIdx
	for i := 1; i <= 3; i++ {
		if _, _, err := w.StageActive(idx); err != nil {
			t.Fatalf("space #%d: %v", i, err)
		}
	}
	if len(c.Stages) != 1 || c.Name != "Europa Clipper" {
		t.Fatalf("after three presses: name %q, %d stages, want one stage named Europa Clipper", c.Name, len(c.Stages))
	}
	if !near(c.TotalMass(), 5999.6, 0.5) || c.Thrust != 220 {
		t.Errorf("Clipper = %.1f kg %g N, want 5999.6 kg 220 N", c.TotalMass(), c.Thrust)
	}
	if _, _, err := w.StageActive(idx); !errors.Is(err, ErrStageOnlyOne) {
		t.Errorf("fourth space: %v, want ErrStageOnlyOne", err)
	}
}

// Guard S2.6: the Clipper's 2e14 m dish holds a station out to 1.0e12 m, the
// line itself included, and not past it.
func TestEuropaClipperCommsRange(t *testing.T) {
	w := mustWorld(t)
	for _, c := range []struct {
		dist float64
		want bool
	}{{9.685e11, true}, {1.0e12, true}, {1.01e12, false}} {
		if got := connectedAt(t, w, "Europa-Clipper", c.dist); got != c.want {
			t.Errorf("Clipper %.3e m from a station in view: connected = %v, want %v", c.dist, got, c.want)
		}
	}
}

// Guard S2.7: 220 N on 6 t is no spiral.
func TestEuropaClipperRefusesSpiral(t *testing.T) {
	w, c := spawnGateway(t, "Europa-Clipper", false)
	if err := w.RaiseRefusal(w.ActiveCraftIdx, 500e3); err == nil || err.Error() != "raise: thrust too high for a spiral" {
		t.Errorf("L on %s (%.0f kg, %g N): %v, want thrust too high", c.Name, c.TotalMass(), c.Thrust, err)
	}
}

// ADR 0073 S3 (decision 4): L takes a docked stack that is all yours; U stops a spiral.

// gatewayAt spawns the pair and puts it on a round orbit alt above Earth with a link.
func gatewayAt(t *testing.T, altM float64) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w, c := spawnGateway(t, "Gateway", false)
	c.State = circularAt(c, altM)
	w.RecomputeCommGraph()
	w.CommGraph = &CommGraph{Connected: map[uint64]bool{c.ID: true}}
	return w, c
}

// Guard S3.2: 200 to 500 km on PPE's xenon alone, 118.0 kg in 15.35 days, HALO untouched.
func TestGatewayPairSpiral(t *testing.T) {
	w, c := gatewayAt(t, 200e3)
	xe0, halo0 := c.Stages[0].FuelMass, c.Stages[1]
	t0 := w.Clock.SimTime
	if err := w.CommandRaise(w.ActiveCraftIdx, 500e3); err != nil {
		t.Fatalf("L on the pair: %v", err)
	}
	runRaise(t, w, c)
	days := w.Clock.SimTime.Sub(t0).Hours() / 24
	if used := xe0 - c.Stages[0].FuelMass; !near(used, 118.0, 0.5) {
		t.Errorf("xenon used = %.2f kg, want 118.0", used)
	}
	if c.Stages[1].FuelMass != halo0.FuelMass || c.Stages[1].MonopropMass != halo0.MonopropMass {
		t.Errorf("HALO propellant moved: %+v -> %+v", halo0, c.Stages[1])
	}
	if !near(days, 15.35, 15.35*0.01) {
		t.Errorf("took %.2f days, want 15.35 +-1%%", days)
	}
}

// Guard S3.3: U during a spiral ends the order, flashes it, and leaves neither piece an order.
func TestGatewayUndockStopsSpiral(t *testing.T) {
	w, c := gatewayAt(t, 200e3)
	if err := w.CommandRaise(w.ActiveCraftIdx, 500e3); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		w.Tick()
	}
	w.PendingRaiseEvents = nil
	if c.Raise == nil {
		t.Fatal("no order running before U")
	}
	if !w.Undock(w.ActiveCraftIdx) {
		t.Fatal("U refused")
	}
	for _, v := range w.Crafts {
		if v.Raise != nil {
			t.Errorf("%s still carries %+v", v.Name, v.Raise)
		}
	}
	if len(w.PendingRaiseEvents) != 1 || !strings.Contains(w.PendingRaiseEvents[0].Text, "raise stopped at ") {
		t.Errorf("flash = %+v, want one `raise stopped at N km`", w.PendingRaiseEvents)
	}
}
