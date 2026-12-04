// New file: tests for the new dock_layout.go (one test file per prod file).
package sim

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// compOf is a docked component carrying the given stages.
func compOf(name string, st ...spacecraft.Stage) spacecraft.DockedComponent {
	return spacecraft.DockedComponent{Name: name, Stages: st}
}

// composite builds a vessel from components the way a dock would: stages
// concatenated in dock order.
func composite(comps ...spacecraft.DockedComponent) *spacecraft.Spacecraft {
	c := &spacecraft.Spacecraft{DockedComponents: comps, CurrentAttitudeDir: orbital.Vec3{Y: 1}}
	for _, k := range comps {
		c.Stages = append(c.Stages, k.Stages...)
	}
	return c
}

func place(t *testing.T, c *spacecraft.Spacecraft) []BlockPlace {
	t.Helper()
	lay, ok := DockLayout(c)
	if !ok {
		t.Fatal("no layout")
	}
	return lay
}

func eq2(t *testing.T, what string, got, want v2) {
	t.Helper()
	if !near(got.U, want.U, 1e-9) || !near(got.L, want.L, 1e-9) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// A legacy chain (no mate records) lays out as the shipped stack: the nose
// edge is StackLengthM less the 0.75 m tip inset, for the hand count too.
// RCS Tug 4 rows (6 m), NTR tug 8 rows (12 m), RCS Tug again: hulls -0.75..5.25,
// then 0.6 m, 5.85..17.85, then 0.6 m, 18.45..24.45. StackLengthM: 4+1+8+1+4 = 18
// rows = 27 m, less 2 x (1.5 - 0.6) = 25.2, tip at 24.45.
func TestDockLayoutLegacyChainMatchesStackLength(t *testing.T) {
	c := composite(compOf("A", stageOf(t, "rcs-tug")), compOf("B", stageOf(t, "ntr-tug")), compOf("C", stageOf(t, "rcs-tug")))
	lay := place(t, c)
	tip := func(b BlockPlace) float64 { return math.Max(b.Bottom.U, b.Bottom.U+b.Axis.U*b.LenM) }
	if got, want := tip(lay[2]), StackLengthM(c.Stages, DockSeams(c))-dockPortTipInsetM; !near(got, want, 1e-9) || !near(got, 24.45, 1e-9) {
		t.Errorf("tip %.3f, StackLengthM-0.75 %.3f, hand count 24.45", got, want)
	}
	eq2(t, "block 1 bottom (flipped: its top meets the seam)", lay[1].Bottom, v2{17.85, 0})
	eq2(t, "block 1 axis", lay[1].Axis, v2{-1, 0})
	// Explicit legacy mates give the same places as no record.
	explicit := composite(compOf("A", stageOf(t, "rcs-tug")), compOf("B", stageOf(t, "ntr-tug")), compOf("C", stageOf(t, "rcs-tug")))
	explicit.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "top"}
	explicit.DockedComponents[2].Mate = &spacecraft.DockMate{End: "top", Host: 1, HostEnd: "bottom"}
	for i, b := range place(t, explicit) {
		eq2(t, "explicit bottom", b.Bottom, lay[i].Bottom)
		eq2(t, "explicit axis", b.Axis, lay[i].Axis)
	}
}

// HALO's four visitors: one on each port. Hand counted for the four-port
// stage (6 m x 3 m hull, -0.75..5.25, mid 2.25): top visitor 5.85..11.85 along
// U; bottom visitor -7.35..-1.35; the radial visitors stand 0.6 m off the skin
// (1.5 + 0.6 = 2.1) and run 6 m out along L.
func TestDockLayoutFourVisitorsOnFourPorts(t *testing.T) {
	v := func() spacecraft.DockedComponent { return compOf("V", stageOf(t, "rcs-tug")) }
	c := composite(compOf("Gateway", fourPortStage(t)), v(), v(), v(), v())
	for i, e := range []string{"top", "bottom", "side-a", "side-b"} {
		c.DockedComponents[i+1].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: e}
	}
	lay := place(t, c)
	eq2(t, "top visitor bottom", lay[1].Bottom, v2{11.85, 0})
	eq2(t, "top visitor axis", lay[1].Axis, v2{-1, 0})
	eq2(t, "bottom visitor bottom", lay[2].Bottom, v2{-7.35, 0})
	eq2(t, "bottom visitor axis", lay[2].Axis, v2{1, 0})
	eq2(t, "side-a visitor bottom", lay[3].Bottom, v2{2.25, 8.1})
	eq2(t, "side-a visitor axis", lay[3].Axis, v2{0, -1})
	eq2(t, "side-b visitor bottom", lay[4].Bottom, v2{2.25, -8.1})
	eq2(t, "side-b visitor axis", lay[4].Axis, v2{0, 1})
	if g := VesselPortGeometry(c); len(g.Ports) != 0 {
		t.Errorf("all four ports taken but %d ports free", len(g.Ports))
	}
}

// HALO alone offers four ports and one visitor leaves three (ADR 0074 Q1).
func TestDockLayoutFreePortsOfAStationAndOneVisitor(t *testing.T) {
	alone := composite(compOf("Gateway", fourPortStage(t)), compOf("PPE", stageOf(t, "rcs-tug")))
	// PPE on the far end; the PPE carries no port of its own here: only the
	// station's top is taken. The gateway's three others stay free.
	alone.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "top"}
	g := VesselPortGeometry(alone)
	var keys []string
	for _, p := range g.Ports {
		keys = append(keys, p.Key)
	}
	if len(keys) != 3 || keys[0] != "bottom" || keys[1] != "side-a" || keys[2] != "side-b" {
		t.Errorf("free ports %v, want [bottom side-a side-b]", keys)
	}
	// And the lone station shows all four.
	if g := PortGeometryOf([]spacecraft.Stage{fourPortStage(t)}, orbital.Vec3{Y: 1}); len(g.Ports) != 4 {
		t.Errorf("a station alone shows %d ports, want 4", len(g.Ports))
	}
}

func TestRerootMatesSwapsHostAndChild(t *testing.T) {
	c := composite(compOf("A", stageOf(t, "rcs-tug")), compOf("B", stageOf(t, "rcs-tug")), compOf("C", stageOf(t, "rcs-tug")))
	// B hangs on A's top by its own bottom; C is a legacy block on B's far end,
	// which is B's top. Rooted at B: A hangs on B (A.top to B.bottom) and C on
	// B.top by C.top.
	c.DockedComponents[1].Mate = &spacecraft.DockMate{End: "bottom", Host: 0, HostEnd: "top"}
	got := rerootMates(c.DockedComponents, 1)
	if got[1].Mate != nil {
		t.Error("the root keeps a mate")
	}
	if m := got[0].Mate; m == nil || m.Host != 1 || m.End != "top" || m.HostEnd != "bottom" {
		t.Errorf("A mate %+v, want top on B's bottom", m)
	}
	if m := got[2].Mate; m == nil || m.Host != 1 || m.End != "top" || m.HostEnd != "top" {
		t.Errorf("C mate %+v, want top on B's top", m)
	}
}

func TestDockLayoutRefusesADamagedRecord(t *testing.T) {
	c := composite(compOf("A", stageOf(t, "rcs-tug")), compOf("B", stageOf(t, "rcs-tug")), compOf("C", stageOf(t, "rcs-tug")))
	c.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 2, HostEnd: "top"}
	c.DockedComponents[2].Mate = &spacecraft.DockMate{End: "top", Host: 1, HostEnd: "top"} // a cycle
	if _, ok := DockLayout(c); ok {
		t.Error("a cyclic record laid out")
	}
	c.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 7, HostEnd: "top"} // out of range
	c.DockedComponents[2].Mate = nil
	if _, ok := DockLayout(c); ok {
		t.Error("an out-of-range host laid out")
	}
}

func dockWorld(t *testing.T, lead, drop *spacecraft.Spacecraft) *World {
	t.Helper()
	w, err := NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	earth := w.Systems[0].FindBody("Earth")
	w.Crafts = nil
	for _, c := range []*spacecraft.Spacecraft{lead, drop} {
		c.Primary = *earth
		w.Crafts = append(w.Crafts, c)
		w.stampCraftID(c)
	}
	w.ActiveCraftIdx = 0
	return w
}

// Must-prove 1 (ADR 0074): a visitor on the station's bottom end, the end
// before component 0, changes only the layout. The station is flown (lead),
// the visitor the drop; its stages stay AFTER the station's, so the stage
// order, the lit engine and the throttle are what they were, and the layout
// puts the visitor below (U < 0). Then the same with the visitor as lead:
// the ID is the visitor's, the name is still the parent's (the station, 4
// ports against 1).
func TestVisitorOnTheBottomEndChangesOnlyTheLayout(t *testing.T) {
	for _, visitorLeads := range []bool{false, true} {
		station := spacecraft.NewFromStages([]spacecraft.Stage{fourPortStage(t)})
		visitor := spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")})
		station.Name, visitor.Name = "Gateway-1", "Dragon-1"
		r := orbital.Vec3{X: 6.9e6}
		v := orbital.Vec3{Y: 7.6e3}
		station.State = physics.StateVector{R: r, V: v, M: station.TotalMass()}
		station.CurrentAttitudeDir = orbital.Vec3{Y: 1}
		// Visitor nose up the +Y axis; its top port meets the station's bottom
		// port 0.3 m below it (inside the 0.5 m gate): R_v + 5.25 = -0.75 - 0.3.
		visitor.CurrentAttitudeDir = orbital.Vec3{Y: 1}
		visitor.State = physics.StateVector{R: r.Add(orbital.Vec3{Y: -0.75 - 0.3 - 5.25}), V: v, M: visitor.TotalMass()}
		thrust0, isp0, lit0, thr0 := station.Thrust, station.Isp, spacecraft.LitStageIdx(station.Stages), station.Throttle
		w := dockWorld(t, station, visitor)
		if visitorLeads {
			w.Crafts[0], w.Crafts[1] = visitor, station
		}
		w.ActiveCraftIdx = 0
		idLead := w.Crafts[0].ID
		w.DockCrafts(0, 1)
		if len(w.Crafts) != 1 {
			t.Fatalf("visitorLeads=%v: slate %d, want 1", visitorLeads, len(w.Crafts))
		}
		c := w.Crafts[0]
		if c.Name != "Gateway-1" || c.ID != idLead {
			t.Errorf("visitorLeads=%v: name %q id %d, want Gateway-1 and the lead's id %d", visitorLeads, c.Name, c.ID, idLead)
		}
		stationFirst := c.DockedComponents[0].Name == "Gateway-1"
		if !visitorLeads {
			if !stationFirst || len(c.Stages) != 2 || c.Stages[0].Name != station.Stages[0].Name {
				t.Fatalf("stage order changed: first component %q", c.DockedComponents[0].Name)
			}
			if c.Thrust != thrust0 || c.Isp != isp0 || spacecraft.LitStageIdx(c.Stages) != lit0 || c.Throttle != thr0 {
				t.Errorf("engine changed: thrust %.1f/%.1f isp %.1f/%.1f lit %d/%d throttle %.2f/%.2f", c.Thrust, thrust0, c.Isp, isp0, spacecraft.LitStageIdx(c.Stages), lit0, c.Throttle, thr0)
			}
			m := c.DockedComponents[1].Mate
			if m == nil || m.End != "top" || m.Host != 0 || m.HostEnd != "bottom" {
				t.Fatalf("mate = %+v, want top on component 0's bottom", m)
			}
			lay := place(t, c)
			eq2(t, "visitor bottom", lay[1].Bottom, v2{-7.35, 0})
			if len(VesselPortGeometry(c).Ports) != 3 {
				t.Errorf("free ports %d, want 3 (top, side-a, side-b)", len(VesselPortGeometry(c).Ports))
			}
		}
	}
}

// Nothing is lost on a reload to a legacy chain: with the mates dropped (what
// the save does until schema 26) every component, its name, its stage list
// and its propellant are still there, and a layout still exists.
func TestDroppingMatesLosesNoVesselPropellantOrName(t *testing.T) {
	c := composite(compOf("Gateway-1", fourPortStage(t)), compOf("Dragon-1", stageOf(t, "rcs-tug")))
	c.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "bottom"}
	fuel := func(c *spacecraft.Spacecraft) (f float64) {
		for _, s := range c.Stages {
			f += s.FuelMass
		}
		return
	}
	f0, n0 := fuel(c), len(c.Stages)
	for i := range c.DockedComponents {
		c.DockedComponents[i].Mate = nil
	}
	if _, ok := DockLayout(c); !ok || fuel(c) != f0 || len(c.Stages) != n0 || c.DockedComponents[0].Name != "Gateway-1" || c.DockedComponents[1].Name != "Dragon-1" {
		t.Error("a legacy reload lost a component, a name, a stage or propellant")
	}
}

// What `space` does on a docked stack (checked in staging.go, 2026-12-03): it
// pops the BOTTOM stage group off Stages as a new vessel, and
// ReconcileDockedComponents trims the front of the component record to match.
// With mates the survivors are renumbered, and a survivor whose host went
// with the bottom stage re-chains (a nil mate), as every survivor did before
// ADR 0074. No stage, mass or name is lost either way.
func TestSpaceOnAMatedStackKeepsEveryStageAndRenumbersMates(t *testing.T) {
	tug := func(n string) spacecraft.Stage { s := stageOf(t, "rcs-tug"); s.Name = n; return s }
	c := composite(compOf("A", tug("a")), compOf("B", tug("b")), compOf("C", tug("c")), compOf("D", tug("d")))
	c.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-a"} // B off A's side
	c.DockedComponents[2].Mate = &spacecraft.DockMate{End: "top", Host: 1, HostEnd: "bottom"} // C under B
	c.DockedComponents[3].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "top"}    // D on A's nose
	c.Name, c.Primary = "Station", spacecraft.Spacecraft{}.Primary
	w := dockWorld(t, c, spacecraft.NewFromStages([]spacecraft.Stage{stageOf(t, "rcs-tug")}))
	w.Crafts = w.Crafts[:1]
	c.SyncFields()
	c.State = physics.StateVector{R: orbital.Vec3{X: 6.9e6}, V: orbital.Vec3{Y: 7.6e3}, M: c.TotalMass()}
	crewTendActive(w)
	before := c.TotalMass()
	_, jet, err := w.StageActive(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Stages) != 3 || len(w.Crafts) != 2 || w.Crafts[jet].Stages[0].Name != "a" {
		t.Fatalf("stages %d slate %d: the bottom stage a should have left as its own vessel", len(c.Stages), len(w.Crafts))
	}
	if got := c.TotalMass() + w.Crafts[jet].TotalMass(); !near(got, before, 1e-6) {
		t.Errorf("mass %.6f after, %.6f before", got, before)
	}
	// B, C, D survive as components 0, 1, 2. B is the root; C still hangs under
	// B (host renumbered 1 to 0); D's host (A) is gone, so it re-chains.
	if got := len(c.DockedComponents); got != 3 || c.DockedComponents[0].Name != "B" || c.DockedComponents[0].Mate != nil {
		t.Fatalf("components %d, first %q mate %+v", got, c.DockedComponents[0].Name, c.DockedComponents[0].Mate)
	}
	if m := c.DockedComponents[1].Mate; m == nil || m.Host != 0 || m.HostEnd != "bottom" {
		t.Errorf("C mate %+v, want host 0 bottom", m)
	}
	// D's host is gone: it docks nose first on the first free end of B (top).
	if m := c.DockedComponents[2].Mate; m == nil || m.Host != 0 || m.HostEnd != "top" || m.End != "top" {
		t.Errorf("D mate %+v, want host 0 top, nose first", m)
	}
	if _, ok := DockLayout(c); !ok {
		t.Error("no layout after the stage drop")
	}
}

// validTree says why a composite's mate records are not one valid tree: every
// host in range, every end used once, a layout. "" when valid.
func validTree(c *spacecraft.Spacecraft) string {
	used := map[string]bool{}
	n := len(c.DockedComponents)
	for k := 1; k < n; k++ {
		m := effectiveMate(c.DockedComponents, k)
		if m.Host < 0 || m.Host >= n || m.Host == k {
			return "host out of range"
		}
		for _, key := range []string{PortKey(k, m.End), PortKey(m.Host, m.HostEnd)} {
			if used[key] {
				return "end used twice: " + key
			}
			used[key] = true
		}
	}
	if n > 0 && c.DockedComponents[0].Mate != nil {
		return "root has a mate"
	}
	if n > 1 {
		if _, ok := DockLayout(c); !ok {
			return "no layout"
		}
	}
	return ""
}

// Cutting the tree where the front components leave must always leave one
// valid tree, whatever the shape and whichever component was the root: the
// re-rooted case (a mate naming a HIGHER host) used to leave a cycle and a
// straight stack that was not true. Every tree of 4 and 5 blocks hung from
// the first, every root, every pop count: same stages and names, same mass.
func TestPoppingTheFrontLeavesOneValidTree(t *testing.T) {
	ends := []string{"top", "bottom", "side-a", "side-b"}
	var build func(n int) [][]spacecraft.DockMate // mates for components 1..n-1
	build = func(n int) [][]spacecraft.DockMate {
		if n == 1 {
			return [][]spacecraft.DockMate{nil}
		}
		var out [][]spacecraft.DockMate
		for _, prev := range build(n - 1) {
			used := map[string]bool{}
			for i, m := range prev {
				used[PortKey(i+1, m.End)], used[PortKey(m.Host, m.HostEnd)] = true, true
			}
			for h := 0; h < n-1; h++ {
				for _, e := range ends {
					if used[PortKey(h, e)] {
						continue
					}
					out = append(out, append(append([]spacecraft.DockMate(nil), prev...), spacecraft.DockMate{End: "top", Host: h, HostEnd: e}))
				}
			}
		}
		return out
	}
	mk := func(k int, m *spacecraft.DockMate) spacecraft.DockedComponent {
		st := stageOf(t, "rcs-tug")
		st.Name = string(rune('a' + k))
		c := compOf(string(rune('A'+k)), st)
		c.Mate = m
		return c
	}
	// local builds a tree of n blocks from its mates, then hangs it from root.
	local := func(n int, mates []spacecraft.DockMate, root int) []spacecraft.DockedComponent {
		var comps []spacecraft.DockedComponent
		for k := 0; k < n; k++ {
			var m *spacecraft.DockMate
			if k > 0 {
				mm := mates[k-1]
				m = &mm
			}
			comps = append(comps, mk(k, m))
		}
		return rerootMates(comps, root)
	}
	cases := 0
	for n := 4; n <= 5; n++ {
		for m := 1; m < n; m++ { // lead blocks 0..m-1, then the re-rooted drop
			for _, leadMates := range build(m) {
				lead := local(m, leadMates, 0)
				used := map[string]bool{}
				for k := 1; k < m; k++ {
					mt := lead[k].Mate
					used[PortKey(k, mt.End)], used[PortKey(mt.Host, mt.HostEnd)] = true, true
				}
				leadEnd := ""
				for _, e := range ends {
					if !used[PortKey(0, e)] {
						leadEnd = e
						break
					}
				}
				for _, dropMates := range build(n - m) {
					for root := 0; root < n-m; root++ {
						comps := append([]spacecraft.DockedComponent(nil), lead...)
						dropped := local(n-m, dropMates, root)
						// the drop's root docks by whichever of its own ends is free
						rootUsed := map[string]bool{}
						for i, k := range dropped {
							if k.Mate != nil {
								rootUsed[PortKey(i, k.Mate.End)], rootUsed[PortKey(k.Mate.Host, k.Mate.HostEnd)] = true, true
							}
						}
						rootEnd := ""
						for _, e := range ends {
							if !rootUsed[PortKey(root, e)] {
								rootEnd = e
								break
							}
						}
						for i, k := range dropped {
							k.Name, k.Stages[0].Name = string(rune('A'+m+i)), string(rune('a'+m+i))
							if k.Mate != nil {
								k.Mate = &spacecraft.DockMate{End: k.Mate.End, Host: k.Mate.Host + m, HostEnd: k.Mate.HostEnd}
							} else {
								k.Mate = &spacecraft.DockMate{End: rootEnd, Host: 0, HostEnd: leadEnd}
							}
							comps = append(comps, k)
						}
						for pop := 1; pop < n; pop++ {
							c := composite(append([]spacecraft.DockedComponent(nil), comps...)...)
							if why := validTree(c); why != "" {
								t.Fatalf("setup n=%d: %s (%+v)", n, why, comps)
							}
							c.Stages = c.Stages[pop:]
							want := c.TotalMass()
							c.ReconcileDockedComponents()
							cases++
							got := len(c.DockedComponents)
							if got != n-pop && !(n-pop == 1 && got == 0) {
								t.Fatalf("n=%d pop %d: %d components left", n, pop, got)
							}
							if why := validTree(c); why != "" {
								t.Fatalf("n=%d split %d root %d pop %d: %s (from %+v)", n, m, root, pop, why, comps)
							}
							for i, k := range c.DockedComponents {
								if k.Name != string(rune('A'+pop+i)) || k.Stages[0].Name != string(rune('a'+pop+i)) {
									t.Fatalf("n=%d pop %d: component %d is %q/%q", n, pop, i, k.Name, k.Stages[0].Name)
								}
							}
							if !near(c.TotalMass(), want, 1e-9) {
								t.Fatalf("mass changed")
							}
						}
					}
				}
			}
		}
	}
	if cases < 1000 {
		t.Errorf("only %d cases ran, the enumeration is broken", cases)
	}
}

// The review's loop: X leads, A hangs on B, B on C, C on X. After X leaves, B and
// C used to hang on each other and DockLayout refused.
func TestPoppingTheLeadOfARerootedChainKeepsALayout(t *testing.T) {
	tug := func(n string) spacecraft.Stage { s := stageOf(t, "rcs-tug"); s.Name = n; return s }
	c := composite(compOf("X", tug("x")), compOf("A", tug("a")), compOf("B", tug("b")), compOf("C", tug("c")))
	c.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 2, HostEnd: "bottom"}
	c.DockedComponents[2].Mate = &spacecraft.DockMate{End: "top", Host: 3, HostEnd: "bottom"}
	c.DockedComponents[3].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "top"}
	if _, ok := DockLayout(c); !ok {
		t.Fatal("setup has no layout")
	}
	c.Stages = c.Stages[1:]
	c.ReconcileDockedComponents()
	if _, ok := DockLayout(c); !ok {
		t.Error("no layout after the lead left: the survivors hang on each other")
	}
	if why := validTree(c); why != "" {
		t.Error(why)
	}
}

// The flight-dock mark rides through ReconcileDockedComponents: the front
// component going (a staged-away PPE) re-roots the mate tree and rebuilds the
// records, and the joints between the vessels still count and still hold.
// Redundant with: none. (Here, not a new file: docked_reconcile.go has no test
// file and this file pins the mate tree it re-roots.)
func TestDockMarkSurvivesReconcile(t *testing.T) {
	w := threeGateways(t)
	c := w.ActiveCraft()
	c.Stages = c.Stages[1:] // the front PPE goes
	c.SyncFields()
	if !c.ReconcileDockedComponents() && len(c.DockedComponents) != 5 {
		t.Fatalf("reconcile left %d components", len(c.DockedComponents))
	}
	if n := spacecraft.DockedCount(c.DockedComponents); n != 2 || len(c.DockedComponents) != 5 {
		t.Errorf("after the front component went: count %d comps %d, want 2 and 5", n, len(c.DockedComponents))
	}
}

// A component that loses its front stage while it stays (a four-stage core
// staging down) is re-recorded around the stages left: the mark stays on it.
// Redundant with: none.
func TestDockMarkSurvivesARebuiltComponent(t *testing.T) {
	s := stageOf(t, "rcs-tug")
	dc := compOf("Core", s, s)
	dc.MarkDockedEnd("bottom")
	got := spacecraft.RebuildComponentAround(dc, dc.Stages[1:])
	if len(got.DockedEnds) != 1 || got.DockedEnds[0] != "bottom" {
		t.Errorf("rebuilt component's DockedEnds = %v, want [bottom]", got.DockedEnds)
	}
}
