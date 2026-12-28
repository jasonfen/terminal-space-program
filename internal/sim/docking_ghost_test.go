package sim

import (
	"math"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// ADR 0053 slice E: the approacher captures a friend's REPORTED port, in its
// own World, through the same gate and magnet as a local dock. These tests
// drive StepGhostCapture / CheckGhostBumps the way the serve layer does (once
// per tick, after the ghost slate is fresh), advancing the clock by hand so a
// ghost pinned at its reported state stays comparable to the vessel.

// asGhost reports vessel v the way relay's reporter would and a viewer's
// ghost slate would decode it: the derived hull, port and pointing.
func asGhost(v *spacecraft.Spacecraft, owner string, id uint64) Ghost {
	g := VesselPortGeometry(v)
	gh := Ghost{
		Owner: owner, CraftID: id, Name: v.Name, PrimaryID: v.Primary.ID,
		RelPos: v.EngineEnd(), Vel: v.State.V,
		Attitude: g.Axis, NoseM: g.NoseM, WidthM: g.WidthM,
	}
	for _, p := range ReportPorts(v) {
		gh.Ports = append(gh.Ports, GhostPort{OffsetM: p.OffsetM, Name: p.Name})
	}
	return gh
}

const ghostOwner = "SHA256:friend"

// ghostPair is newPortPair with the partner turned into a ghost: the world
// holds only the active vessel, w.Ghosts holds the partner's report.
func ghostPair(t *testing.T, partA, partB string, gapM, relMS, tiltDeg float64) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	p := newPortPair(t, partA, partB, gapM, relMS, tiltDeg)
	p.w.Crafts = p.w.Crafts[:1]
	p.w.Ghosts = []Ghost{asGhost(p.b, ghostOwner, 42)}
	p.w.Ghosts[0].Pos = p.w.BodyPosition(p.a.Primary).Add(p.w.Ghosts[0].RelPos)
	p.w.Clock.WarpIdx = 0
	return p.w, p.a
}

// stepGhost advances sim time by 50 ms and runs the capture once, returning
// whether the pull completed on this step.
func stepGhost(w *World) (GhostRef, bool) {
	w.Clock.SimTime = w.Clock.SimTime.Add(50 * time.Millisecond)
	return w.StepGhostCapture(nil)
}

// runGhost steps for sim seconds and returns when the pull completed (zero
// if it did not).
func runGhost(w *World, seconds float64) (completedAt float64) {
	start := w.Clock.SimTime
	end := start.Add(time.Duration(seconds * float64(time.Second)))
	for w.Clock.SimTime.Before(end) {
		if _, done := stepGhost(w); done {
			return w.Clock.SimTime.Sub(start).Seconds()
		}
	}
	return 0
}

// ADR 0053 tests table, cross-player: 0.4 m / 0.05 m/s / 2 deg starts the
// magnet; the Claim waits for the pull to finish; nothing at 4 s, done by 5 s.
func TestGhostCaptureCompletesAfterFiveSecondsNotBefore(t *testing.T) {
	w, a := ghostPair(t, "rcs-tug", "rcs-tug", 0.4, 0.05, 2)
	if at := runGhost(w, 4); at != 0 {
		t.Fatalf("pull completed at %.2f s, inside the 5 s magnet", at)
	}
	if !w.GhostCapturing(ghostOwner, 42) {
		t.Fatal("no pull running against the ghost after 4 s with the gate held")
	}
	at := runGhost(w, 2)
	if at == 0 {
		t.Fatal("pull never completed")
	}
	if total := 4 + at; total < 4.95 || total > 5.2 {
		t.Errorf("pull completed after %.2f s, want ~5", total)
	}
	_ = a
}

// The pull moves the approacher onto the ghost's port and turns its nose onto
// the port axis; the ghost is untouched (one mover: ADR 0053 item 2).
func TestGhostCaptureMovesOnlyTheApproacher(t *testing.T) {
	w, a := ghostPair(t, "rcs-tug", "rcs-tug", 0.4, 0.05, 2)
	before := w.Ghosts[0]
	if runGhost(w, 7) == 0 {
		t.Fatal("pull never completed")
	}
	g := w.Ghosts[0]
	if g.RelPos != before.RelPos || g.Vel != before.Vel || g.Attitude != before.Attitude {
		t.Errorf("ghost moved: %+v -> %+v", before, g)
	}
	ga, gg := VesselPortGeometry(a), GhostPortGeometry(g)
	if gap := gg.PortPoint(g.RelPos, 0).Sub(ga.PortPoint(a.State.R, 0)).Norm(); gap > 1e-6 {
		t.Errorf("port gap after the pull = %.6f m, want 0", gap)
	}
	if ang := PortAlignmentDeg(a.CurrentAttitudeDir, g.Attitude); ang > 1e-6 {
		t.Errorf("noses %.6f deg off after the pull, want 0", ang)
	}
}

// A friend whose report carries no shape (an older build, a landed craft)
// draws as the diamond and cannot be captured, however well it sits.
func TestGhostWithoutShapeCannotBeCaptured(t *testing.T) {
	w, _ := ghostPair(t, "rcs-tug", "rcs-tug", 0.3, 0, 0)
	g := w.Ghosts[0]
	g.Attitude, g.NoseM, g.WidthM, g.Ports = orbital.Vec3{}, 0, 0, nil
	w.Ghosts[0] = g
	if at := runGhost(w, 12); at != 0 {
		t.Fatalf("a ghost with no reported shape was captured at %.2f s", at)
	}
	if w.GhostCapturing(ghostOwner, 42) {
		t.Error("a pull started on a ghost with no reported shape")
	}
}

// A shape without a port (a reported S-IVB) never captures either.
func TestGhostWithoutPortCannotBeCaptured(t *testing.T) {
	w, _ := ghostPair(t, "rcs-tug", "s-ivb-1", 0.3, 0, 0)
	if len(w.Ghosts[0].Ports) != 0 {
		t.Fatalf("fixture: S-IVB reported ports %v", w.Ghosts[0].Ports)
	}
	if at := runGhost(w, 12); at != 0 || w.GhostCapturing(ghostOwner, 42) {
		t.Fatalf("a port-less ghost was captured (at %.2f s)", at)
	}
}

// The magnet lets go when the ghost leaves the gate mid-pull (here its report
// turns it 10 degrees); nothing completes and the pull does not restart.
func TestGhostCaptureLetsGoWhenGhostTurnsOutOfGate(t *testing.T) {
	w, _ := ghostPair(t, "rcs-tug", "rcs-tug", 0.4, 0.05, 2)
	if runGhost(w, 2) != 0 || !w.GhostCapturing(ghostOwner, 42) {
		t.Fatal("fixture: pull should be running at 2 s")
	}
	g := w.Ghosts[0]
	g.Attitude = orbital.Rotate(g.Attitude, orbital.Vec3{Z: 1}, 10*math.Pi/180).Unit()
	w.Ghosts[0] = g
	if at := runGhost(w, 8); at != 0 {
		t.Fatalf("pull completed at %.2f s after the ghost turned out of the gate", at)
	}
	if w.GhostCapturing(ghostOwner, 42) {
		t.Error("magnet still pulling a ghost that left the gate")
	}
}

// Once a pull completes the pair stays latched: no second pull (and no second
// Claim) while it sits in the gate.
func TestGhostCaptureDoesNotRestartAfterCompleting(t *testing.T) {
	w, _ := ghostPair(t, "rcs-tug", "rcs-tug", 0.4, 0.05, 2)
	if runGhost(w, 7) == 0 {
		t.Fatal("pull never completed")
	}
	for i := 0; i < 100; i++ {
		if _, done := stepGhost(w); done {
			t.Fatal("a second pull completed on the same pair")
		}
	}
	if w.GhostCapturing(ghostOwner, 42) {
		t.Error("a second pull started on a completed pair")
	}
}

// A ghost the ledger would refuse (re-arm latch, engaged end) never starts a
// pull and is reported as a gate refusal so the serve layer can arm the
// ledger's notice; the ring never reads ready on it.
func TestGhostCaptureSkipsBlockedGhostAndReportsRefusal(t *testing.T) {
	w, _ := ghostPair(t, "rcs-tug", "rcs-tug", 0.4, 0.05, 2)
	w.SetGhostDockBlocks([]GhostRef{{ghostOwner, 42}})
	w.SetTargetGhost(ghostOwner, 42)
	if at := runGhost(w, 8); at != 0 || w.GhostCapturing(ghostOwner, 42) {
		t.Fatalf("a blocked ghost was captured (at %.2f s)", at)
	}
	if r := w.GhostGateRefusals(); len(r) != 1 || r[0] != (GhostRef{ghostOwner, 42}) {
		t.Errorf("refusals = %v, want the blocked ghost", r)
	}
	// The serve layer re-evaluates Pos at every tick; the primary has moved.
	w.Ghosts[0].Pos = w.BodyPosition(w.ActiveCraft().Primary).Add(w.Ghosts[0].RelPos)
	st, ok := w.ProximityState()
	if !ok {
		t.Fatal("no proximity state")
	}
	if !PortGateTermsHold(st) {
		t.Fatalf("fixture: gate terms should hold (%+v)", st)
	}
	if w.ProximityDockGateReady(st) {
		t.Error("ring ready on a ghost the ledger would refuse")
	}
	w.SetGhostDockBlocks(nil)
	if !w.ProximityDockGateReady(st) {
		t.Error("ring not ready on an unblocked ghost holding the gate")
	}
}

// During the pull the approacher's hands are off (RCS pulses ignored) and
// warp is 1x.
func TestGhostCaptureTakesHandsOffAndHoldsWarpAtOne(t *testing.T) {
	w, a := ghostPair(t, "rcs-tug", "rcs-tug", 0.4, 0.05, 2)
	a.EngineMode = spacecraft.EngineRCS
	runGhost(w, 1)
	if !w.GhostCapturing(ghostOwner, 42) {
		t.Fatal("fixture: pull not running")
	}
	v0 := a.State.V
	if w.FireRCSPulse(spacecraft.BurnPrograde) {
		t.Error("RCS pulse accepted during the cross-player pull")
	}
	if a.State.V != v0 {
		t.Error("velocity changed by an ignored pulse")
	}
	w.Clock.WarpIdx = len(WarpFactors) - 1
	if got := w.clampedWarp(); got > 1 {
		t.Errorf("warp during the pull = %v, want 1", got)
	}
}

// Inside 50 m of a friend's vessel warp is capped at the burn cap, like a
// local hull.
func TestWarpCapsWithinFiftyMetresOfGhost(t *testing.T) {
	w, _ := ghostPair(t, "rcs-tug", "rcs-tug", 30, 0, 0)
	w.Clock.WarpIdx = len(WarpFactors) - 1
	if got := w.clampedWarp(); got > burnWarpCap {
		t.Errorf("warp 30 m from a ghost = %v, want <= %v", got, burnWarpCap)
	}
	g := w.Ghosts[0]
	g.RelPos = g.RelPos.Add(orbital.Vec3{Z: 5000})
	w.Ghosts[0] = g
	if got := w.clampedWarp(); got <= burnWarpCap {
		t.Errorf("warp 5 km from a ghost = %v, want uncapped", got)
	}
}

// bumpGhostWorld: the active hull and a ghost side by side (both along +Y),
// the ghost gapM along +X, the active closing at closeMS. Returns the ghost's
// reported velocity for the immovability check.
func bumpGhostWorld(t *testing.T, gapM, closeMS float64) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w, a, _ := bumpWorld(t, gapM, -closeMS)
	b := w.Crafts[1]
	// B is the ghost; A (active) closes on it. Flip so A moves, B is pinned.
	b.State.V = a.State.V
	a.State.V = a.State.V.Add(orbital.Vec3{X: closeMS})
	w.Crafts = w.Crafts[:1]
	w.Ghosts = []Ghost{asGhost(b, ghostOwner, 42)}
	w.Ghosts[0].Pos = w.BodyPosition(a.Primary).Add(w.Ghosts[0].RelPos)
	return w, a
}

// walkGhostBump moves the active vessel by its velocity in 50 ms steps and
// runs the ghost bump test each step, until a bump or the step budget.
func walkGhostBump(w *World, a *spacecraft.Spacecraft, steps int) {
	for i := 0; i < steps && w.LastBumpEvent == nil; i++ {
		a.State.R = a.State.R.Add(a.State.V.Scale(0.05))
		for k := range w.Ghosts {
			w.Ghosts[k].RelPos = w.Ghosts[k].RelPos.Add(w.Ghosts[k].Vel.Scale(0.05))
		}
		w.CheckGhostBumps()
	}
}

// ADR 0053 decision 8, cross-player: a 1 m/s approach missing the port cone
// bounces off the ghost's REPORTED hull. Only the bumper is pushed
// (dv = n*(s + s')), the ghost is immovable, and the caption names the ghost.
func TestBumpAgainstGhostPushesOnlyTheBumper(t *testing.T) {
	w, a := bumpGhostWorld(t, 30, 1.0)
	ghostV := w.Ghosts[0].Vel
	walkGhostBump(w, a, 2000)
	e := w.LastBumpEvent
	if e == nil {
		t.Fatal("hull passed through the ghost: no bump")
	}
	if open := w.Ghosts[0].Vel.Sub(a.State.V).X; math.Abs(open-0.5) > 0.02 {
		t.Errorf("opening speed = %.3f m/s, want 0.5 (dv = s + s' on the bumper alone)", open)
	}
	if w.Ghosts[0].Vel != ghostV {
		t.Errorf("ghost velocity changed: %v -> %v", ghostV, w.Ghosts[0].Vel)
	}
	if e.PartnerName != w.Ghosts[0].Name {
		t.Errorf("caption names %q, want the ghost %q", e.PartnerName, w.Ghosts[0].Name)
	}
	if math.Abs(e.SpeedMS-1.0) > 0.05 {
		t.Errorf("caption speed = %.3f, want 1 m/s", e.SpeedMS)
	}
}

// Edge-triggered: no second bump while the hulls still overlap.
func TestBumpAgainstGhostIsEdgeTriggered(t *testing.T) {
	w, a := bumpGhostWorld(t, 30, 1.0)
	walkGhostBump(w, a, 2000)
	if w.LastBumpEvent == nil {
		t.Fatal("no first bump")
	}
	v1 := a.State.V
	w.LastBumpEvent = nil
	// Still overlapping (one more step at the opening speed): no second kick.
	a.State.V = a.State.V.Add(orbital.Vec3{X: 1.0}) // driven back in: closing again, still overlapping
	v2 := a.State.V
	w.CheckGhostBumps()
	if w.LastBumpEvent != nil || a.State.V != v2 {
		t.Errorf("second bump while still overlapping (v %v -> %v, first %v)", v2, a.State.V, v1)
	}
}

// A ghost that the gate would take (aligned nose to nose, slow) docks, it does
// not bump.
func TestNoBumpAgainstGhostInsideTheGate(t *testing.T) {
	// Ports 0.3 m past each other: the noses overlap by 0.3 m, inside the
	// 0.5 m port range, aligned and slow. Touching AND closing, so only the
	// gate keeps it from being a bump.
	w, _ := ghostPair(t, "rcs-tug", "rcs-tug", -0.3, 0.05, 0)
	w.Ghosts[0].Pos = w.BodyPosition(w.ActiveCraft().Primary).Add(w.Ghosts[0].RelPos)
	if !ghostPairGateHolds(w.ActiveCraft(), w.Ghosts[0]) {
		t.Fatal("fixture: the gate should hold")
	}
	w.CheckGhostBumps()
	if w.LastBumpEvent != nil {
		t.Errorf("bumped a ghost at the port inside the gate: %+v", w.LastBumpEvent)
	}
}

// The Proximity scene reads a ghost's reported hull like a local one.
func TestProximityStateReadsGhostPort(t *testing.T) {
	w, _ := ghostPair(t, "rcs-tug", "rcs-tug", 1.1, 0.05, 6)
	w.SetTargetGhost(ghostOwner, 42)
	st, ok := w.ProximityState()
	if !ok {
		t.Fatal("no proximity state for a ghost target")
	}
	if !st.HasPort || st.PortUnknown {
		t.Fatalf("ghost with a reported port read as HasPort=%v unknown=%v", st.HasPort, st.PortUnknown)
	}
	if math.Abs(st.PortRangeM-1.1) > 0.01 {
		t.Errorf("port range = %.3f, want 1.10", st.PortRangeM)
	}
	if math.Abs(st.AlignDeg-6) > 0.05 {
		t.Errorf("align = %.2f, want 6", st.AlignDeg)
	}
	if st.PortName == "" {
		t.Error("port name empty: the chip header would read 'port: '")
	}
	if _, ok := w.TargetPortAxis(); !ok {
		t.Error("PORT frame unavailable against a ghost that reported a port")
	}
}

// A report without a shape reads port: unknown and never offers PORT.
func TestProximityStateGhostWithoutShapeIsUnknown(t *testing.T) {
	w, _ := ghostPair(t, "rcs-tug", "rcs-tug", 1.1, 0.05, 0)
	g := w.Ghosts[0]
	g.Attitude, g.NoseM, g.WidthM, g.Ports = orbital.Vec3{}, 0, 0, nil
	w.Ghosts[0] = g
	w.SetTargetGhost(ghostOwner, 42)
	st, ok := w.ProximityState()
	if !ok {
		t.Fatal("no proximity state")
	}
	if st.HasPort || !st.PortUnknown || st.PortNote != "unknown" {
		t.Errorf("no-shape ghost: HasPort=%v unknown=%v note=%q", st.HasPort, st.PortUnknown, st.PortNote)
	}
	if _, ok := w.TargetPortAxis(); ok {
		t.Error("PORT frame offered against a ghost with no known shape")
	}
	if w.ProximityDockGateReady(st) {
		t.Error("ring ready on an unknown-shape ghost")
	}
}

// The batch exemption is for a batch's own pieces only: a friend's vessel 30 m
// away still caps warp inside the window (ADR 0059 decision 6, guard 16;
// activeNearGhostHull is untouched).
func TestBatchExemptionDoesNotSilenceAGhost(t *testing.T) {
	w, a := ghostPair(t, "rcs-tug", "rcs-tug", 30, 0, 0)
	a.BatchID, a.BatchLead = 7, true
	a.BatchClampExemptUntil = w.Clock.SimTime.Add(time.Hour)
	w.Clock.WarpIdx = len(WarpFactors) - 1
	if got := w.clampedWarp(); got > burnWarpCap {
		t.Errorf("warp 30 m from a ghost inside a batch window = %v, want <= %v", got, burnWarpCap)
	}
}

// ADR 0074 decision 7: a friend's report lists open ports with their end and
// facing and docked ports with the visitor's name. The geometry keeps only the
// open ones to dock to (a side port with its facing), the t card's aim picks
// one by its key, a key that is no longer a free port reads as auto, and a
// report without ends is still one open axial port. Redundant with: none.
func TestGhostGeometryKeepsOpenPortsAimsByKeyAndSkipsDocked(t *testing.T) {
	g := Ghost{Owner: ghostOwner, CraftID: 42, Attitude: orbital.Vec3{X: 1}, NoseM: 10, WidthM: 3,
		RelPos: orbital.Vec3{X: 7e6}, Vel: orbital.Vec3{Y: 7500},
		Ports: []GhostPort{
			{OffsetM: 9, Name: "PPE", End: "top", FaceU: 1},
			{OffsetM: 4, Name: "HALO", End: "side-a", LateralM: 2, FaceL: 1},
			{OffsetM: 4, Name: "HALO", End: "side-b", LateralM: -2, FaceL: -1, Docked: "RCS Tug-1"},
		}}
	pg := GhostPortGeometry(g)
	if len(pg.Ports) != 2 {
		t.Fatalf("ports %+v: want the two open ones", pg.Ports)
	}
	side := GhostPortKey(g.Ports[1])
	g.Aimed = side
	pg = GhostPortGeometry(g)
	if i := portIndexByKey(pg, side); i != 1 || pg.Ports[i].End != "side-a" || pg.Ports[i].DirL != 1 || pg.Ports[i].LateralM != 2 {
		t.Errorf("aimed side port: index %d, %+v", i, pg.Ports)
	}
	if pg.Aimed != side || pg.Side.Norm() == 0 {
		t.Errorf("aim %q side %v: the geometry must carry the aim and a side direction", pg.Aimed, pg.Side)
	}
	if portIndexByKey(pg, GhostPortKey(g.Ports[2])) != -1 {
		t.Error("the docked port is a free port to dock to")
	}
	g.Ports = []GhostPort{{OffsetM: 3, Name: "PPE"}} // an older report: no end
	if pg = GhostPortGeometry(g); len(pg.Ports) != 1 || pg.Ports[0].End != "top" || pg.Ports[0].DirU != 1 {
		t.Errorf("an older report: %+v", pg.Ports)
	}
}

// #1144 (ADR 0074 decision 3: the gate and the magnet read the AIMED port).
// A friend's Gateway aimed at one port while the tug sits in the gate of
// another: the start loop used to read the raw ghost (nearest port) while the
// running pull read the aimed one, so the pull started and let go every tick.
// Now neither starts: no capture at a port you did not aim, as for a local pair.
func TestGhostCaptureAtUnaimedPortNeverStartsAndAimedPortDocks(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts = nil
	st, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	st.CurrentAttitudeDir = orbital.Vec3{Y: 1}
	gs := VesselPortGeometry(st)
	if !gs.Known || len(gs.Ports) < 2 {
		t.Fatalf("station geometry: known=%v ports=%d", gs.Known, len(gs.Ports))
	}
	gh := asGhost(st, ghostOwner, 42)
	gh.Ports, gh.Blocks = nil, nil // the full report, as the wire carries it: ends, faces, side blocks
	for _, p := range ReportPorts(st) {
		gh.Ports = append(gh.Ports, GhostPort{OffsetM: p.OffsetM, Name: p.Name, End: p.End, LateralM: p.LateralM, FaceU: p.DirU, FaceL: p.DirL, Docked: p.Docked})
	}
	gh.Pos = w.BodyPosition(st.Primary).Add(gh.RelPos)
	gg := GhostPortGeometry(gh)
	const Y, X = 0, 1 // the tug sits at Y
	tug := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")})
	tug.Name, tug.Primary = "Tug", st.Primary
	dg := gg.PortDir(Y)
	tug.CurrentAttitudeDir = dg.Scale(-1)
	tug.SlewRateDegPerSec = 1e-9
	tug.State = physics.StateVector{R: st.State.R, V: st.State.V, M: tug.TotalMass()}
	ga := VesselPortGeometry(tug)
	tug.State.R = gg.PortPoint(gh.RelPos, Y).Add(dg.Scale(0.2)).Sub(ga.PortRel(0))
	r0 := tug.State.R
	w.Crafts = []*spacecraft.Spacecraft{tug}
	w.ActiveCraftIdx = 0
	w.stampCraftID(tug)
	w.Ghosts = []Ghost{gh}
	w.Clock.WarpIdx = 0
	w.SetTargetGhost(ghostOwner, 42)

	run := func() (starts int, done bool) {
		w.ghostDock = ghostDock{}
		tug.State.R = r0
		was := false
		for i := 0; i < 200 && !done; i++ { // 10 s
			w.Clock.SimTime = w.Clock.SimTime.Add(50 * time.Millisecond)
			_, done = w.StepGhostCapture(nil)
			now := w.GhostCapturing(ghostOwner, 42)
			if now && !was {
				starts++
			}
			was = now
		}
		return
	}
	for _, c := range []struct {
		label  string
		aim    string
		starts int
		done   bool
	}{
		{"port Y aimed", gg.Ports[Y].Key, 1, true},
		{"no aim (nearest)", "", 1, true},
		{"port X aimed", gg.Ports[X].Key, 0, false},
	} {
		w.SetTargetPort(c.aim)
		if starts, done := run(); starts != c.starts || done != c.done {
			t.Errorf("%s: starts=%d done=%v, want starts=%d done=%v", c.label, starts, done, c.starts, c.done)
		}
	}
}

// A visitor docked on the side of a friend's station is solid: the contact
// test reads the reported blocks, not just the straight main hull.
func TestGhostBumpsOffASideVisitorBlock(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	earth := *w.Systems[0].FindBody("Earth")
	r := orbital.Vec3{X: earth.RadiusMeters() + 500e3}
	v := orbital.Vec3{Y: math.Sqrt(earth.GravitationalParameter() / r.Norm())}
	gh := Ghost{Owner: ghostOwner, CraftID: 42, Name: "Station", PrimaryID: earth.ID, RelPos: r, Vel: v,
		Attitude: orbital.Vec3{Y: 1}, NoseM: 12, WidthM: 3,
		Blocks: []GhostBlock{{U0: 0, L0: 0, U1: 12, L1: 0, W: 3}, {U0: 8.8, L0: -7.5, U1: 8.8, L1: -1.5, W: 3}}}
	gh.Pos = w.BodyPosition(earth).Add(gh.RelPos)
	gg := GhostPortGeometry(gh)
	for name, at := range map[string]orbital.Vec3{
		"main hull":    r.Add(gg.Axis.Scale(6)),
		"side visitor": r.Add(gg.Blocks[1].P0.Add(gg.Blocks[1].P1).Scale(0.5)),
	} {
		tug := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")})
		tug.Name, tug.Primary = "Tug", earth
		axis := gg.Axis.Cross(gg.Side).Unit()
		tug.CurrentAttitudeDir = axis
		gt := VesselPortGeometry(tug)
		tug.State = physics.StateVector{R: at.Sub(axis.Scale(gt.NoseM / 2)), V: v.Add(axis.Scale(0.5)), M: tug.TotalMass()}
		w.Crafts = []*spacecraft.Spacecraft{tug}
		w.ActiveCraftIdx = 0
		w.stampCraftID(tug)
		w.Ghosts = []Ghost{gh}
		w.ghostDock = ghostDock{}
		before := tug.State.V
		w.CheckGhostBumps()
		if tug.State.V == before {
			t.Errorf("%s: closing at 0.5 m/s into it, not bumped", name)
		}
	}
}
