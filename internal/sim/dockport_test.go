package sim

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

func stageOf(t *testing.T, partID string) spacecraft.Stage {
	t.Helper()
	st, ok := spacecraft.BuildStage(partID)
	if !ok {
		t.Fatalf("no catalog part %q", partID)
	}
	return st
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// Row counts are counted by hand from parts.json rows (+1 separator per
// boundary between drawn stages, +1 taper where both neighbours are >= 6
// rows), not read back from the function under test. ADR 0053 decision 2
// lists the single-part lengths: RCS Tug 6 m, NTR tug 12 m, Endpoint
// Station 7.5 m, S-IVB 18 m.
func TestDockPortStackRowsHandCounted(t *testing.T) {
	cases := []struct {
		name  string
		parts []string
		rows  int
	}{
		{"S-IVB", []string{"s-ivb-1"}, 12},  // 12
		{"RCS Tug", []string{"rcs-tug"}, 4}, // 4
		{"NTR tug", []string{"ntr-tug"}, 8}, // 8
		{"Endpoint Station", []string{"endpoint-station"}, 5},
		// Descent 5 + sep 1 + Ascent 3 (no taper: both under 6).
		{"Lander", []string{"lander-descent", "lander-ascent"}, 9},
		// S-IC 24, S-II 20, S-IVB 12, Descent 5, Ascent 3, SM 6, CM 6 = 76;
		// 6 separators; tapers S-IC/S-II, S-II/S-IVB and SM/CM = 3.
		{"Apollo-Stack", []string{"s-ic", "s-ii", "s-ivb", "apollo-descent", "apollo-ascent", "apollo-sm", "command-module"}, 85},
	}
	for _, c := range cases {
		var stages []spacecraft.Stage
		for _, id := range c.parts {
			stages = append(stages, stageOf(t, id))
		}
		if got := StackRows(stages); got != c.rows {
			t.Errorf("%s: StackRows = %d, want %d", c.name, got, c.rows)
		}
		g := PortGeometryOf(stages, orbital.Vec3{Y: 1})
		if want := float64(c.rows) * 1.5; !near(g.NoseM, want, 1e-9) {
			t.Errorf("%s: NoseM = %g, want %g", c.name, g.NoseM, want)
		}
	}
}

// The port point is the nose measured from the stack BOTTOM along the
// axis (R + (L - half a row)*axis; see dockPortTipInsetM for why not
// exactly L). A vector test with a tilted axis, so a "centre +- half
// height" reading (the grill's wrong claim) cannot pass.
func TestDockPortPointIsNoseFromStackBottom(t *testing.T) {
	g := PortGeometryOf([]spacecraft.Stage{stageOf(t, "rcs-tug")}, orbital.Vec3{X: 3, Y: 4}) // not unit on purpose
	if !g.HasPort() {
		t.Fatal("RCS Tug must carry a port")
	}
	r := orbital.Vec3{X: 1000, Y: -2000, Z: 50}
	p := g.PortPoint(r, 0)
	want := r.Add(orbital.Vec3{X: 0.6 * 5.25, Y: 0.8 * 5.25}) // 6 m hull, nose edge 0.75 m in from L
	if d := p.Sub(want).Norm(); d > 1e-9 {
		t.Errorf("port point off by %g m: got %+v want %+v", d, p, want)
	}
}

// A vessel has a port when its TOP stage's part does.
func TestDockPortFollowsTopStage(t *testing.T) {
	bare := PortGeometryOf([]spacecraft.Stage{stageOf(t, "s-ivb-1")}, orbital.Vec3{Y: 1})
	if bare.HasPort() {
		t.Error("bare S-IVB has no port")
	}
	loaded := PortGeometryOf([]spacecraft.Stage{stageOf(t, "ntr-tug"), stageOf(t, "relay-comsat")}, orbital.Vec3{Y: 1})
	if loaded.HasPort() {
		t.Error("a carrier with a payload on top has no port")
	}
	if !loaded.Stacked || loaded.TopName != "Relay Comsat" {
		t.Errorf("loaded carrier: Stacked=%v TopName=%q", loaded.Stacked, loaded.TopName)
	}
	deployed := PortGeometryOf([]spacecraft.Stage{stageOf(t, "ntr-tug")}, orbital.Vec3{Y: 1})
	if !deployed.HasPort() {
		t.Error("the tug has its port back once the payloads are gone")
	}
	apollo := PortGeometryOf([]spacecraft.Stage{stageOf(t, "s-ivb-1"), stageOf(t, "apollo-descent"), stageOf(t, "apollo-ascent"), stageOf(t, "apollo-sm"), stageOf(t, "command-module")}, orbital.Vec3{Y: 1})
	if !apollo.HasPort() || apollo.Ports[0].Name != "CM" {
		t.Errorf("TLI stack port = %+v, want the CM's", apollo.Ports)
	}
}

func TestPortFaceBasis(t *testing.T) {
	f := orbital.LVLHFrame{
		AlongTrack: orbital.Vec3{X: 1},
		RadialOut:  orbital.Vec3{Y: 1},
		CrossTrack: orbital.Vec3{Z: 1},
	}
	// Axis along-track: up is radial, right is cross-track.
	up, right, ok := PortFaceBasis(orbital.Vec3{X: 1}, f)
	if !ok || up.Sub(f.RadialOut).Norm() > 1e-9 || right.Sub(f.CrossTrack).Norm() > 1e-9 {
		t.Errorf("along-track axis: up=%+v right=%+v", up, right)
	}
	// Axis tipped 30 degrees toward radial: up stays perpendicular to it.
	axis := orbital.Vec3{X: math.Cos(30 * math.Pi / 180), Y: math.Sin(30 * math.Pi / 180)}
	up, right, _ = PortFaceBasis(axis, f)
	for name, v := range map[string]orbital.Vec3{"up": up, "right": right} {
		if !near(v.Norm(), 1, 1e-9) || !near(v.Dot(axis), 0, 1e-9) {
			t.Errorf("%s not a unit vector across the face: %+v", name, v)
		}
	}
	if !near(up.Dot(right), 0, 1e-9) {
		t.Errorf("up.right = %g, want 0", up.Dot(right))
	}
	if right.Dot(f.CrossTrack) <= 0 {
		t.Error("right must agree with cross-track")
	}
	// Axis within 10 degrees of radial: up switches to along-track.
	up, _, _ = PortFaceBasis(orbital.Vec3{Y: 1, X: 0.05}, f)
	if math.Abs(up.Dot(f.AlongTrack)) < 0.99 {
		t.Errorf("near-radial axis: up = %+v, want along-track", up)
	}
	if _, _, ok := PortFaceBasis(orbital.Vec3{}, f); ok {
		t.Error("zero axis must report not ok")
	}
}

// dockPair builds a world whose active vessel (idx 0, stages own) and
// target (idx 1, stages tgt) sit with their ports exactly where the test
// says: the target's port at its own nose, the active's port offsetFromTgtPort
// away (LVLH metres: along, radial, cross), the noses pointing at each
// other unless the caller tilts ownAxis.
func dockPair(t *testing.T, own, tgt []string, offsetFromTgtPort orbital.Vec3, ownAxis orbital.Vec3) *World {
	t.Helper()
	w := mustWorld(t)
	if _, err := w.SpawnCraft(SpawnSpec{AltitudeM: 400e3}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	w.ActiveCraftIdx = 0
	a, b := w.Crafts[0], w.Crafts[1]
	b.Primary = a.Primary
	a.Stages, b.Stages = nil, nil
	for _, id := range own {
		a.Stages = append(a.Stages, stageOf(t, id))
	}
	for _, id := range tgt {
		b.Stages = append(b.Stages, stageOf(t, id))
	}
	a.Com, b.Com = spacecraft.ComOffset{}, spacecraft.ComOffset{} // new stacks: read their own centers of mass
	// Target keeps its spawn state; its nose points along-track so the
	// port face's up is radial and right is cross-track.
	b.State = a.State
	frame, ok := orbital.LVLHBasis(b.State.R, b.State.V)
	if !ok {
		t.Fatal("no LVLH frame")
	}
	b.CurrentAttitudeDir = frame.AlongTrack
	if ownAxis.Norm() == 0 {
		ownAxis = frame.AlongTrack.Scale(-1)
	}
	a.CurrentAttitudeDir = ownAxis.Unit()
	gb := VesselPortGeometry(b)
	ga := VesselPortGeometry(a)
	pb := b.State.R
	if gb.HasPort() {
		pb = gb.PortPoint(b.State.R, 0)
	}
	pa := pb.
		Add(frame.AlongTrack.Scale(offsetFromTgtPort.X)).
		Add(frame.RadialOut.Scale(offsetFromTgtPort.Y)).
		Add(frame.CrossTrack.Scale(offsetFromTgtPort.Z))
	ownOff := ga.NoseM
	if ga.HasPort() {
		ownOff = ga.Ports[0].OffsetM
	}
	a.State.R = pa.Sub(a.CurrentAttitudeDir.Scale(ownOff))
	a.State.V = b.State.V
	w.SetTargetCraft(1)
	return w
}

func TestProximityStatePortRangeAlignAndOffAxis(t *testing.T) {
	// Active port 0.6 m above and 0.2 m to the cross-track side of the
	// target's port, 1.0 m out along its axis: range = |(1.0, 0.6, 0.2)|.
	w := dockPair(t, []string{"rcs-tug"}, []string{"nudge-tug"}, orbital.Vec3{X: 1.0, Y: 0.6, Z: 0.2}, orbital.Vec3{})
	st, ok := w.ProximityState()
	if !ok {
		t.Fatal("ProximityState refused")
	}
	if !st.HasPort || !st.OwnHasPort || !st.TargetHasPort || st.PortUnknown {
		t.Fatalf("flags: HasPort=%v own=%v target=%v unknown=%v", st.HasPort, st.OwnHasPort, st.TargetHasPort, st.PortUnknown)
	}
	if st.PortName != "Nudge Tug" {
		t.Errorf("PortName = %q, want the target's top component", st.PortName)
	}
	want := math.Sqrt(1.0 + 0.36 + 0.04)
	if !near(st.PortRangeM, want, 1e-6) {
		t.Errorf("PortRangeM = %g, want %g", st.PortRangeM, want)
	}
	if !near(st.AlignDeg, 0, 1e-6) {
		t.Errorf("AlignDeg = %g, want 0 for opposed noses", st.AlignDeg)
	}
	// Their port relative to mine: 0.6 below and 0.2 to the left (cross-track
	// is "right"), so the offsets read negative.
	if !near(st.OffAxisUpM, -0.6, 1e-6) || !near(st.OffAxisRightM, -0.2, 1e-6) {
		t.Errorf("off-axis up/right = %g / %g, want -0.6 / -0.2", st.OffAxisUpM, st.OffAxisRightM)
	}
	// The centre-to-centre range row is a different, larger number (the
	// hulls are 6 m and 4 m long): the port row must not be reading it.
	if st.PortRangeM >= st.RangeM {
		t.Errorf("PortRangeM %g should be well under hull-to-hull RangeM %g", st.PortRangeM, st.RangeM)
	}
}

func TestProximityStateAlignmentIsAngleToOpposedNose(t *testing.T) {
	w := dockPair(t, []string{"rcs-tug"}, []string{"nudge-tug"}, orbital.Vec3{X: 0.3}, orbital.Vec3{})
	tgt := w.Crafts[1]
	frame, _ := orbital.LVLHBasis(tgt.State.R, tgt.State.V)
	for _, deg := range []float64{0, 2, 6, 25} {
		r := deg * math.Pi / 180
		axis := frame.AlongTrack.Scale(-math.Cos(r)).Add(frame.RadialOut.Scale(math.Sin(r)))
		w.Crafts[0].CurrentAttitudeDir = axis
		st, _ := w.ProximityState()
		if !near(st.AlignDeg, deg, 1e-6) {
			t.Errorf("tilt %g deg: AlignDeg = %g", deg, st.AlignDeg)
		}
	}
	// Pointing the same way as the target is 180 off, not 0.
	w.Crafts[0].CurrentAttitudeDir = frame.AlongTrack
	if st, _ := w.ProximityState(); !near(st.AlignDeg, 180, 1e-6) {
		t.Errorf("same-way noses: AlignDeg = %g, want 180", st.AlignDeg)
	}
}

func TestProximityStatePortlessTargetsSayWhy(t *testing.T) {
	cases := []struct {
		name string
		tgt  []string
		note string
	}{
		{"bare stage", []string{"s-ivb-1"}, "none (S-IVB has no port)"},
		{"loaded carrier", []string{"ntr-tug", "relay-comsat"}, "none (top is Relay Comsat)"},
	}
	for _, c := range cases {
		w := dockPair(t, []string{"rcs-tug"}, c.tgt, orbital.Vec3{X: 5}, orbital.Vec3{})
		st, ok := w.ProximityState()
		if !ok {
			t.Fatalf("%s: refused", c.name)
		}
		if st.HasPort || st.TargetHasPort {
			t.Errorf("%s: reads ported (HasPort=%v target=%v)", c.name, st.HasPort, st.TargetHasPort)
		}
		if st.PortNote != c.note {
			t.Errorf("%s: PortNote = %q, want %q", c.name, st.PortNote, c.note)
		}
		if st.PortName != "" {
			t.Errorf("%s: PortName = %q, want empty", c.name, st.PortName)
		}
		if st.PortRangeM != 0 || st.AlignDeg != 0 {
			t.Errorf("%s: numbers must be undefined (zero) with no port, got %g / %g", c.name, st.PortRangeM, st.AlignDeg)
		}
	}
}

func TestProximityStateOwnPortlessStillNamesTargetPort(t *testing.T) {
	w := dockPair(t, []string{"s-ivb-1"}, []string{"rcs-tug"}, orbital.Vec3{X: 5}, orbital.Vec3{})
	st, _ := w.ProximityState()
	if st.HasPort || st.OwnHasPort || !st.TargetHasPort || st.PortName != "RCS Tug" {
		t.Errorf("own port-less: HasPort=%v own=%v target=%v name=%q", st.HasPort, st.OwnHasPort, st.TargetHasPort, st.PortName)
	}
	if st.PortNote != "none (yours: S-IVB has no port)" {
		t.Errorf("PortNote = %q", st.PortNote)
	}
}

// A ghost carries no shape (ADR 0053 decision 9, slice E fills it): the
// chip reads "unknown", never a guess.
func TestProximityStateGhostPortUnknown(t *testing.T) {
	w := mustWorld(t)
	if _, err := w.SpawnCraft(SpawnSpec{AltitudeM: 400e3}); err != nil {
		t.Fatal(err)
	}
	w.ActiveCraftIdx = 0
	a := w.ActiveCraft()
	w.Ghosts = []Ghost{{Owner: "SHA256:g", CraftID: 9, Handle: "pal", Name: "Tug", PrimaryID: a.Primary.ID,
		Pos: w.BodyPosition(a.Primary).Add(a.State.R).Add(orbital.Vec3{X: 40}), Vel: a.State.V}}
	w.SetTargetGhost("SHA256:g", 9)
	st, ok := w.ProximityState()
	if !ok {
		t.Fatal("refused")
	}
	if !st.PortUnknown || st.HasPort || st.PortNote != "unknown" {
		t.Errorf("ghost: unknown=%v HasPort=%v note=%q", st.PortUnknown, st.HasPort, st.PortNote)
	}
}

// ADR 0055 A6: PortAxialM is their port ahead of the plane through yours,
// along your axis. dockPair's X offset is your port out along the target's
// axis, and your axis points back along it, so X > 0 is "ahead".
func TestProximityStatePortAxialSign(t *testing.T) {
	for _, c := range []struct {
		name string
		x    float64
		want float64
	}{{"3 m ahead", 3, 3}, {"2 m past", -2, -2}} {
		w := dockPair(t, []string{"rcs-tug"}, []string{"nudge-tug"}, orbital.Vec3{X: c.x, Y: 0.6}, orbital.Vec3{})
		st, ok := w.ProximityState()
		if !ok || !st.HasPort {
			t.Fatalf("%s: no port scene", c.name)
		}
		if !near(st.PortAxialM, c.want, 1e-6) {
			t.Errorf("%s: PortAxialM = %g, want %g", c.name, st.PortAxialM, c.want)
		}
	}
}

// ADR 0061: a hull is as wide as its widest part's published diameter; the
// sprite rule (max(px, 4) x 1.5 m) only answers for a stage with no number.
func TestStackWidthMReadsTheWidestPartInMetres(t *testing.T) {
	sprite := func(rows, px int) spacecraft.Stage {
		return spacecraft.Stage{LaunchSpriteRowsPx: rows, LaunchSpriteWidthPx: px}
	}
	cases := []struct {
		name   string
		stages []spacecraft.Stage
		want   float64
	}{
		{"lone Dragon", []spacecraft.Stage{stageOf(t, "dragon-crew")}, 4.0},
		{"lone RCS Tug", []spacecraft.Stage{stageOf(t, "rcs-tug")}, 1.0},
		{"2 px, no diameter: floored to 4 px", []spacecraft.Stage{sprite(6, 2)}, 6.0},
		{"4 px, no diameter", []spacecraft.Stage{sprite(6, 4)}, 6.0},
		{"diameter 6.0 agrees with the floored sprite", []spacecraft.Stage{{LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 2, DiameterM: 6.0}}, 6.0},
		{"booster pair, 2 px over 2 px core, no diameters: the px rule (8 px)", []spacecraft.Stage{{LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 2, LitWithAbove: true}, sprite(6, 2)}, 12.0},
		{"booster pair, 8 px over 4 px core, no diameters", []spacecraft.Stage{{LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 8, LitWithAbove: true}, sprite(6, 4)}, 21.0},
		{"booster pair, 3.7 m boosters over 8.4 m core", []spacecraft.Stage{{LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 2, LitWithAbove: true, DiameterM: 3.7}, {LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 2, DiameterM: 8.4}}, 18.8},
		{"5 px, no diameter", []spacecraft.Stage{sprite(6, 5)}, 7.5},
		{"undrawn stage is ignored", []spacecraft.Stage{{DiameterM: 9}, stageOf(t, "rcs-tug")}, 1.0},
		{"Apollo TLI: the S-IVB is the widest", []spacecraft.Stage{stageOf(t, "s-ivb-tli"), stageOf(t, "apollo-descent"), stageOf(t, "apollo-ascent"), stageOf(t, "apollo-sm"), stageOf(t, "orion-cm")}, 6.6},
		{"Falcon 9 + Starlink: the payload is wider than the stage", []spacecraft.Stage{stageOf(t, "f9-s1"), stageOf(t, "f9-s2"), stageOf(t, "starlink")}, 4.1},
	}
	for _, c := range cases {
		if got := StackWidthM(c.stages); !near(got, c.want, 1e-9) {
			t.Errorf("%s: StackWidthM = %g, want %g", c.name, got, c.want)
		}
	}
	// Hand-written from ADR 0061 "Numbers"; booster pair = core + 2 x booster + 2 x 1.5 m.
	want := map[string]float64{
		"Apollo-TLI": 6.6, "Saturn-V": 10.06, "SLS-Block1": 18.8, "SLS-Orion": 18.8, "Raster-LS": 18.8,
		"Falcon-9": 3.7, "Falcon-Heavy": 14.1, "Dragon": 4.0, "Falcon-9-Dragon": 4.0, "Falcon-9-Starlink-24": 4.1,
		"RCS-tug": 1.0, "Endpoint-Station": 4.76,
		"Falcon-Heavy-Gateway": 14.1, "Falcon-Heavy-Europa-Clipper": 14.1, "Europa-Clipper": 4.0, // ADR 0073 S2: the boosters, then the 4.0 m probe
		"Gateway": 3.0, // ADR 0073: the boosters set the first, PPE/HALO 3.0 m the second
	}
	for id, w := range want {
		c := spacecraft.NewFromLoadout(id)
		if len(c.Stages) == 0 {
			t.Errorf("%s: no such loadout", id)
			continue
		}
		if got := StackWidthM(c.Stages); !near(got, w, 1e-9) {
			t.Errorf("%s: StackWidthM = %g, want %g", id, got, w)
		}
	}
}

func TestPortGeometryWidthIsStackWidthM(t *testing.T) {
	for _, id := range spacecraft.LoadoutOrder {
		c := spacecraft.NewFromLoadout(id)
		if got, want := VesselPortGeometry(c).WidthM, StackWidthM(c.Stages); got != want {
			t.Errorf("%s: WidthM = %g, StackWidthM = %g", id, got, want)
		}
	}
}

// ADR 0055 amendment B2/B5 (#759 S4): the alongside and depth readers. The
// reader tests live here because dockPair (ADR 0055 A6's PortAxialM guard
// precedent) is the fixture that places two ported hulls by their ports.

// hullBruteDepth is the cross-track separation of the closest points of the
// two hulls' axis segments, found by sampling both segments (independent of
// segmentClosest) and refining around the best sample.
func hullBruteDepth(t *testing.T, w *World) float64 {
	t.Helper()
	a0, a1, _, okA := hullSegment(w.Crafts[0])
	b0, b1, _, okB := hullSegment(w.Crafts[1])
	if !okA || !okB {
		t.Fatal("hull segments unknown")
	}
	frame, _ := orbital.LVLHBasis(w.Crafts[1].State.R, w.Crafts[1].State.V)
	at := func(p0, p1 orbital.Vec3, s float64) orbital.Vec3 { return p0.Add(p1.Sub(p0).Scale(s)) }
	bestS, bestT, best := 0.0, 0.0, math.Inf(1)
	const n = 600
	for i := 0; i <= n; i++ {
		for j := 0; j <= n; j++ {
			s, u := float64(i)/n, float64(j)/n
			if d := at(a0, a1, s).Sub(at(b0, b1, u)).Norm(); d < best {
				bestS, bestT, best = s, u, d
			}
		}
	}
	d := at(a0, a1, bestS).Sub(at(b0, b1, bestT))
	return math.Abs(d.Dot(frame.CrossTrack))
}

func TestProximityHullsAlongside(t *testing.T) {
	tilt60 := func(w *World) { // own axis 60 deg off the along-track line
		a := w.Crafts[0]
		f, _ := orbital.LVLHBasis(w.Crafts[1].State.R, w.Crafts[1].State.V)
		a.CurrentAttitudeDir = f.AlongTrack.Scale(-math.Cos(math.Pi / 3)).Add(f.RadialOut.Scale(math.Sin(math.Pi / 3)))
	}
	type alongCase struct {
		name string
		off  orbital.Vec3
		mod  func(*World)
		want bool
		ids  []string // own, target; default tug pair
	}
	cases := []alongCase{
		{"3 m overlap", orbital.Vec3{X: -3, Y: 6}, nil, true, nil},
		{"1 m axial gap", orbital.Vec3{X: 1, Y: 6}, nil, false, nil},
		{"60 degree pair whose projections overlap", orbital.Vec3{X: -3, Y: 6}, tilt60, false, nil},
		{"unknown target shape", orbital.Vec3{X: -3, Y: 6}, func(w *World) { w.Crafts[1].CurrentAttitudeDir = orbital.Vec3{} }, false, nil},
	}
	for _, e := range []float64{0, 1e-12, -1e-12} { // touching spans are float noise, never alongside
		cases = append(cases,
			alongCase{fmt.Sprintf("tug pair touching, %g", e), orbital.Vec3{X: e}, nil, false, nil},
			alongCase{fmt.Sprintf("Dragon pair touching, %g", e), orbital.Vec3{X: e}, nil, false, []string{"dragon-crew", "dragon-crew"}})
	}
	cases = append(cases, cases[0])
	cases[len(cases)-1].name, cases[len(cases)-1].off = "1 mm overlap", orbital.Vec3{X: -1e-3}
	for _, c := range cases {
		own, tgt := []string{"rcs-tug"}, []string{"nudge-tug"}
		if c.ids != nil {
			own, tgt = c.ids[:1], c.ids[1:]
		}
		w := dockPair(t, own, tgt, c.off, orbital.Vec3{})
		if c.mod != nil {
			c.mod(w)
		}
		st, ok := w.ProximityState()
		if !ok {
			t.Fatalf("%s: no proximity state", c.name)
		}
		if st.HullsAlongside != c.want {
			t.Errorf("%s: HullsAlongside = %v, want %v", c.name, st.HullsAlongside, c.want)
		}
		if c.name == "unknown target shape" && st.HullDepthM != 0 {
			t.Errorf("unknown shape: HullDepthM = %v, want 0", st.HullDepthM)
		}
	}
}

// Spans exactly touching are not alongside (strict, like hullsTouch): built
// from segment endpoints that are exact in binary, since a dockPair scene
// carries float noise at the 1e-12 level.
func TestHullRelationTouchingSpansAreNotAlongside(t *testing.T) {
	x := func(v float64) orbital.Vec3 { return orbital.Vec3{X: v} }
	for _, c := range []struct {
		name  string
		b0    float64
		b1    float64
		wantO bool
	}{
		{"overlap 2", 8, 18, true},
		{"touching exactly", 10, 20, false},
		{"gap 2", 12, 22, false},
	} {
		axial, _, overlap, _, parallel := hullRelation(x(0), x(10), 2, x(c.b0), x(c.b1), 2)
		if !parallel || overlap != c.wantO {
			t.Errorf("%s: parallel=%v overlap=%v axial=%v, want overlap %v", c.name, parallel, overlap, axial, c.wantO)
		}
	}
}

func TestProximityHullDepth(t *testing.T) {
	// Tugs, noses pointing at each other, ports 3 m interpenetrated.
	for _, c := range []struct {
		name string
		off  orbital.Vec3
		want float64
	}{
		{"8 m cross-track", orbital.Vec3{X: -3, Z: 8}, 8},
		{"8 m radial reads no depth", orbital.Vec3{X: -3, Y: 8}, 0},
	} {
		w := dockPair(t, []string{"rcs-tug"}, []string{"nudge-tug"}, c.off, orbital.Vec3{})
		st, _ := w.ProximityState()
		if math.Abs(st.HullDepthM-c.want) > 1e-6 {
			t.Errorf("%s: HullDepthM = %.6f, want %.1f", c.name, st.HullDepthM, c.want)
		}
	}
	// A 15 m csm leaning 20 deg toward cross-track against a tug 2 m
	// cross-track: depth is the closest points' separation, which is not
	// the stack bottoms' (RelPos . CrossTrack).
	w := dockPair(t, []string{"csm"}, []string{"nudge-tug"}, orbital.Vec3{X: -3, Z: 2}, orbital.Vec3{})
	f, _ := orbital.LVLHBasis(w.Crafts[1].State.R, w.Crafts[1].State.V)
	tilt := 20 * math.Pi / 180
	w.Crafts[0].CurrentAttitudeDir = f.AlongTrack.Scale(-math.Cos(tilt)).Add(f.CrossTrack.Scale(math.Sin(tilt)))
	st, _ := w.ProximityState()
	want := hullBruteDepth(t, w)
	bottoms := math.Abs(st.RelPos.Dot(f.CrossTrack))
	if math.Abs(st.HullDepthM-want) > 0.05 {
		t.Errorf("tilted csm: HullDepthM = %.3f, closest-point depth %.3f", st.HullDepthM, want)
	}
	if math.Abs(want-bottoms) < 0.5 {
		t.Errorf("fixture does not separate the readers: closest-point %.3f vs bottoms %.3f", want, bottoms)
	}
}

// No range gate: Dragons beside each other 60 m apart across the view still
// read alongside; the scope's circle is off the disc, the reader is not.
func TestProximityHullsAlongsideHasNoRangeGate(t *testing.T) {
	w := dockPair(t, []string{"dragon-crew"}, []string{"dragon-cargo"}, orbital.Vec3{X: -3, Z: 60}, orbital.Vec3{})
	st, _ := w.ProximityState()
	if !st.HullsAlongside || math.Abs(st.HullDepthM-60) > 1e-6 {
		t.Errorf("alongside=%v depth=%.3f at 60 m, want true and 60", st.HullsAlongside, st.HullDepthM)
	}
}

// fourPortStage is an RCS-Tug-sized hull (4 rows, 6 m) carrying all four port
// ends and a 3 m diameter: HALO's shape before its data lands (ADR 0074).
func fourPortStage(t *testing.T) spacecraft.Stage {
	t.Helper()
	st := stageOf(t, "rcs-tug")
	st.DiameterM = 3
	st.Name = "Halo"
	st.PartPorts = []spacecraft.PartPort{{End: "side-b"}, {End: "bottom"}, {End: "top"}, {End: "side-a"}}
	return st
}

// Hand-counted: 4 rows = 6 m hull from -0.75 to 5.25. Top port at the nose
// 5.25, bottom at the foot -0.75, radial ports at mid-hull (6-1.5)/2 = 2.25
// and out to the skin, 1.5 m for a 3 m hull. The list order is fixed (top,
// bottom, side-a, side-b) whatever order the data names them in.
func TestDockPortFourEndsHandCounted(t *testing.T) {
	g := PortGeometryOf([]spacecraft.Stage{fourPortStage(t)}, orbital.Vec3{Y: 1})
	wantEnds := []string{"top", "bottom", "side-a", "side-b"}
	if len(g.Ports) != 4 {
		t.Fatalf("ports = %d, want 4", len(g.Ports))
	}
	for i, e := range wantEnds {
		if g.Ports[i].End != e {
			t.Errorf("port %d end %q, want %q", i, g.Ports[i].End, e)
		}
	}
	// Zero R and V: SideDir is the fixed fallback X x Y = Z.
	want := []orbital.Vec3{{Y: 5.25}, {Y: -0.75}, {Y: 2.25, Z: 1.5}, {Y: 2.25, Z: -1.5}}
	dir := []orbital.Vec3{{Y: 1}, {Y: -1}, {Z: 1}, {Z: -1}}
	for i := range want {
		if got := g.PortRel(i); !near(got.Sub(want[i]).Norm(), 0, 1e-9) {
			t.Errorf("port %d rel = %v, want %v", i, got, want[i])
		}
		if got := g.PortDir(i); !near(got.Sub(dir[i]).Norm(), 0, 1e-9) {
			t.Errorf("port %d dir = %v, want %v", i, got, dir[i])
		}
	}
	// Radial ports work on a stack of several stages: each sits at the middle
	// of the stage that declares it. Stage 0 spans 0 to 6 m (mid 3 m, U 2.25),
	// then one separator row (1.5 m), so stage 1 spans 7.5 to 13.5 (mid 10.5,
	// U 9.75). Top comes from the top stage only, bottom from the first only.
	two := PortGeometryOf([]spacecraft.Stage{fourPortStage(t), fourPortStage(t)}, orbital.Vec3{Y: 1})
	var got []string
	for _, p := range two.Ports {
		got = append(got, fmt.Sprintf("%s@%.2f", p.End, p.OffsetM))
	}
	if want := "top@12.75 bottom@-0.75 side-a@2.25 side-a@9.75 side-b@2.25 side-b@9.75"; strings.Join(got, " ") != want {
		t.Errorf("two stages: ports %v, want %s", got, want)
	}
}

func circleRV(ang float64) (r, v orbital.Vec3) {
	const rad, spd = 7.0e6, 7.5e3
	return orbital.Vec3{X: rad * math.Cos(ang), Y: rad * math.Sin(ang)}, orbital.Vec3{X: -spd * math.Sin(ang), Y: spd * math.Cos(ang)}
}

func angleBetween(a, b orbital.Vec3) float64 {
	return math.Acos(math.Max(-1, math.Min(1, a.Unit().Dot(b.Unit()))))
}

// SideDir: in the orbit plane, perpendicular to the nose, and (ADR 0074 rule)
// the same one number whether the station holds Inertial for a full orbit
// with its nose ALONG the orbit normal (the case with no defined in-plane
// direction) or not; and a nose that sweeps through the normal in 1 mrad
// steps never moves it by more than 0.2 rad at once.
func TestSideDirIsPerpendicularInPlaneAndStillWhileInertial(t *testing.T) {
	for _, axis := range []orbital.Vec3{{Y: 1}, {Z: 1}, {Z: 1, X: 0.05}, {Z: -1}} {
		r0, v0 := circleRV(0)
		first := SideDir(axis, r0, v0)
		for k := 0; k <= 360; k++ {
			r, v := circleRV(float64(k) * math.Pi / 180)
			s := SideDir(axis, r, v)
			if !near(s.Dot(axis.Unit()), 0, 1e-9) || !near(s.Norm(), 1, 1e-9) {
				t.Fatalf("axis %v step %d: side %v not a unit perpendicular", axis, k, s)
			}
			if d := s.Sub(first).Norm(); d > 1e-9 {
				t.Fatalf("axis %v step %d: side moved %.3g while the nose is held inertial", axis, k, d)
			}
		}
	}
	r, v := circleRV(1.0)
	prev := orbital.Vec3{}
	worst := 0.0
	for k := -300; k <= 300; k++ { // the nose tilts 0.3 rad each side of the normal, about X
		th := float64(k) * 1e-3
		axis := orbital.Vec3{Y: math.Sin(th), Z: math.Cos(th)}
		s := SideDir(axis, r, v)
		if prev.Norm() > 0 {
			worst = math.Max(worst, angleBetween(prev, s))
		}
		prev = s
	}
	if worst > 0.2 {
		t.Errorf("side direction jumped %.3f rad in one 1 mrad step near the normal", worst)
	}
}

// Where SideDir flips (ADR 0074, corrected 2026-12-03). No rule of the nose
// alone is free of a singular spot (a tangent field on a sphere has one), and
// this one has two: with the orbit normal n = +Z, sweeping the nose through n
// along +X or -X (azimuth 0 or 180 degrees about n, the fixed reference's own
// line) the fade sum raw + (eps - |raw|) fb passes through zero at
// |raw| = eps/2, sin(theta) = 0.05, and the side direction turns by pi: the
// player sees both side ports, and any visitors docked on them, swap sides.
// Every other azimuth is smooth. The test sweeps 12 azimuths in 1 mrad steps
// and pins exactly where the flip is.
func TestSideDirFlipsOnlyAtTheTwoSingularSpots(t *testing.T) {
	r, v := circleRV(0.3)
	flipAt := math.Asin(spacecraft.SideEpsilon / 2)
	for k := 0; k < 12; k++ {
		phi := float64(k) * math.Pi / 6
		d := orbital.Vec3{X: math.Cos(phi), Y: math.Sin(phi)}
		var prev orbital.Vec3
		worst, worstTh := 0.0, 0.0
		for i := -300; i <= 300; i++ {
			th := float64(i) * 1e-3
			s := SideDir(orbital.Vec3{Z: math.Cos(th)}.Add(d.Scale(math.Sin(th))), r, v)
			if prev.Norm() > 0 {
				if a := angleBetween(prev, s); a > worst {
					worst, worstTh = a, th
				}
			}
			prev = s
		}
		onX := k == 0 || k == 6
		switch {
		case onX && (worst < 3.1 || math.Abs(math.Abs(worstTh)-flipAt) > 2e-3):
			t.Errorf("azimuth %d deg: worst step %.3f rad at theta %.4f, want a flip near +-%.4f", k*30, worst, worstTh, flipAt)
		case !onX && worst > 0.1:
			t.Errorf("azimuth %d deg: step %.3f rad, want smooth", k*30, worst)
		}
	}
}

// A station holding Inertial never meets the flip by itself: its orbit normal
// is fixed, so the side direction is one number over a full (eccentric) orbit
// for a nose parked on the normal, within 0.1 rad of it, and exactly on the
// singular spot, where the zero sum falls back to the fixed direction.
func TestSideDirNeverFlipsByItselfWhileInertial(t *testing.T) {
	spot := math.Asin(spacecraft.SideEpsilon / 2)
	for _, axis := range []orbital.Vec3{
		{Z: 1}, {X: 0.05, Z: 1}, {X: -0.099, Z: 1}, {Y: 0.09, Z: 1},
		{X: math.Sin(spot), Z: math.Cos(spot)}, {X: -math.Sin(spot), Z: math.Cos(spot)}, // on the spots
	} {
		var first orbital.Vec3
		for k := 0; k <= 720; k++ {
			ang := float64(k) * math.Pi / 360
			// eccentric: speed and radius vary, the normal stays +Z
			rad := 7.0e6 * (1 + 0.3*math.Cos(ang))
			r := orbital.Vec3{X: rad * math.Cos(ang), Y: rad * math.Sin(ang)}
			v := orbital.Vec3{X: -math.Sin(ang), Y: math.Cos(ang) + 0.3}.Scale(7.5e3)
			s := SideDir(axis, r, v)
			if k == 0 {
				first = s
			}
			if d := s.Sub(first).Norm(); d > 1e-9 {
				t.Fatalf("axis %v step %d: side moved %.3g over an orbit", axis, k, d)
			}
		}
	}
}

// Equal case: at exactly sin(theta) = spacecraft.SideEpsilon the fade has run out and
// the plain in-plane direction takes over, with no step across the boundary.
func TestSideDirFadeBoundaryIsContinuous(t *testing.T) {
	r, v := circleRV(0.3)
	at := func(sin float64) orbital.Vec3 {
		return SideDir(orbital.Vec3{Y: sin, Z: math.Sqrt(1 - sin*sin)}, r, v)
	}
	if d := angleBetween(at(spacecraft.SideEpsilon-1e-9), at(spacecraft.SideEpsilon+1e-9)); d > 1e-6 {
		t.Errorf("step %.3g rad across the fade boundary", d)
	}
}

func TestPortPairIsZeroZeroForOnePortEachAndHonoursTheAim(t *testing.T) {
	one := PortGeometryOf([]spacecraft.Stage{stageOf(t, "rcs-tug")}, orbital.Vec3{Y: 1})
	if i, j := PortPair(one, orbital.Vec3{}, one, orbital.Vec3{Y: 20}, -1); i != 0 || j != 0 {
		t.Errorf("one port each: pair (%d,%d), want (0,0)", i, j)
	}
	four := PortGeometryOf([]spacecraft.Stage{fourPortStage(t)}, orbital.Vec3{Y: 1})
	// Auto: a vessel above the station nose meets the top port (index 0).
	if _, j := PortPair(one, orbital.Vec3{Y: 30}, four, orbital.Vec3{}, -1); j != 0 {
		t.Errorf("auto above the nose chose port %d, want 0 (top)", j)
	}
	// Auto: a vessel off the +Z side meets side-a.
	if _, j := PortPair(one, orbital.Vec3{Y: 2.25, Z: 30}, four, orbital.Vec3{}, -1); four.Ports[j].End != "side-a" {
		t.Errorf("auto off +Z chose %s, want side-a", four.Ports[j].End)
	}
	// The aim wins over the nearer port, and an out-of-range aim is auto.
	if _, j := PortPair(one, orbital.Vec3{Y: 30}, four, orbital.Vec3{}, 1); j != 1 {
		t.Errorf("aim 1 chose %d", j)
	}
	if _, j := PortPair(one, orbital.Vec3{Y: 30}, four, orbital.Vec3{}, 9); j != 0 {
		t.Errorf("aim 9 (not a port) chose %d, want auto 0", j)
	}
}
