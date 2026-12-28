package sim

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// New file: release.go is a new prod file. Redundant with: none.

type fixComp struct {
	name, part string
	mate       *spacecraft.DockMate
	flown      bool
}

func mt(host int, hostEnd string) *spacecraft.DockMate {
	return &spacecraft.DockMate{End: "top", Host: host, HostEnd: hostEnd}
}

// stationOf puts a composite of the given blocks (one stage each) in a world,
// the flown one carrying the composite's ID, the rest distinct docked-with IDs.
func stationOf(t *testing.T, comps ...fixComp) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w, _ := NewWorld()
	c := buildStack(t, w, 2)
	var dcs []spacecraft.DockedComponent
	c.Stages = nil
	for i, f := range comps {
		st := stageOf(t, f.part)
		st.Name = f.name
		dc := compOf(f.name, st)
		dc.Mate, dc.CraftID = f.mate, uint64(101+i)
		if f.flown {
			dc.CraftID = c.ID
		}
		dcs = append(dcs, dc)
		c.Stages = append(c.Stages, st)
	}
	c.DockedComponents, c.NewestSeam, c.Name, c.DecouplePlan = dcs, 0, "Gateway-1", nil
	c.SyncFields()
	c.State.M = c.TotalMass()
	if why := validTree(c); why != "" {
		t.Fatalf("fixture: %s", why)
	}
	return w, c
}

func vesselNames(w *World) string {
	var s []string
	for _, v := range w.Crafts {
		var cs []string
		for _, k := range v.DockedComponents {
			cs = append(cs, k.Name)
		}
		s = append(s, fmt.Sprintf("%s%v", v.Name, cs))
	}
	return strings.Join(s, " | ")
}

// totals is what a release must conserve: stages, mass, momentum.
func totals(w *World) (n int, m float64, p orbital.Vec3) {
	for _, v := range w.Crafts {
		n += len(v.Stages)
		m += v.TotalMass()
		p = p.Add(v.State.V.Scale(v.TotalMass()))
	}
	return
}

func TestReleaseRowsListEveryVesselButTheParentWithItsPort(t *testing.T) {
	_, c := stationOf(t,
		fixComp{"PPE", "ppe", nil, true}, fixComp{"HALO", "halo", mt(0, "top"), false},
		fixComp{"Dragon", "rcs-tug", mt(1, "bottom"), false}, fixComp{"Tug", "rcs-tug", mt(1, "side-a"), false})
	w := &World{Crafts: []*spacecraft.Spacecraft{c}}
	got := fmt.Sprint(w.ReleaseRows(0))
	if want := "[{0 PPE axial 1} {2 Dragon axial 2} {3 Tug radial 1}]"; got != want {
		t.Errorf("rows %s, want %s (HALO, the vessel with most ports, is the parent and has none)", got, want)
	}
	if w.ReleaseVessel(0, 1) || w.ReleaseVessel(0, -1) || w.ReleaseVessel(0, 4) {
		t.Error("the parent or a component out of range was released")
	}
	pw, _ := spawnGateway(t, "Gateway", false)
	if r := pw.ReleaseRows(0); len(r) != 1 || r[0].Name != "PPE" {
		t.Errorf("two joined list %v, want one row, PPE", r)
	}
}

func TestReleasePPEWhileVisitorsStay(t *testing.T) {
	w, c := stationOf(t,
		fixComp{"PPE", "ppe", nil, true}, fixComp{"HALO", "halo", mt(0, "top"), false},
		fixComp{"Dragon", "rcs-tug", mt(1, "bottom"), false}, fixComp{"Tug", "rcs-tug", mt(1, "side-a"), false})
	id := c.ID
	n0, m0, p0 := totals(w)
	if !w.ReleaseVessel(0, 0) {
		t.Fatal("refused")
	}
	if got, want := vesselNames(w), "PPE[] | Gateway-1[HALO Dragon Tug]"; got != want {
		t.Fatalf("%s, want %s", got, want)
	}
	flown, rest := w.Crafts[0], w.Crafts[1]
	if flown.ID != id || w.ActiveCraftIdx != 0 || rest.ID != 102 {
		t.Errorf("ids flown %d rest %d active %d, want %d, 102 (HALO's docked-with id), 0", flown.ID, rest.ID, w.ActiveCraftIdx, id)
	}
	if why := validTree(rest); why != "" {
		t.Error(why)
	}
	if n, m, p := totals(w); n != n0 || !near(m, m0, 1e-6) || p.Sub(p0).Norm() > 1e-6*m0 {
		t.Errorf("stages %d->%d, mass %.3f->%.3f, momentum moved by %.3g", n0, n, m0, m, p.Sub(p0).Norm())
	}
	if opening := flown.State.R.Sub(rest.State.R).Dot(flown.State.V.Sub(rest.State.V)); opening <= 0 {
		t.Errorf("the two sides close on each other (%.3g): the spring must open the seam", opening)
	}
	if rel := flown.State.V.Sub(rest.State.V).Norm(); !near(rel, UndockSpringMS, 1e-9) {
		t.Errorf("parting speed %.4f, want the spring %.2f", rel, UndockSpringMS)
	}
}

func TestReleaseGatewayPairPPEKeepsItsEngineHALOHasNone(t *testing.T) {
	w, _ := spawnGateway(t, "Gateway", false)
	if !w.ReleaseVessel(0, 0) {
		t.Fatal("refused")
	}
	ppe, halo := w.Crafts[0], w.Crafts[1]
	if ppe.Thrust <= 0 || halo.Thrust != 0 || halo.Name != "Gateway-1" && !strings.HasPrefix(halo.Name, "Gateway") {
		t.Errorf("PPE thrust %.2f, HALO side %q thrust %.2f: PPE keeps the engine, HALO has none", ppe.Thrust, halo.Name, halo.Thrust)
	}
}

func TestReleaseTheMiddleVesselTakesWhatHangsOnIt(t *testing.T) {
	w, c := stationOf(t,
		fixComp{"PPE", "ppe", nil, true}, fixComp{"HALO", "halo", mt(0, "top"), false},
		fixComp{"HALO2", "halo", mt(1, "bottom"), false}, fixComp{"Tug", "rcs-tug", mt(2, "side-a"), false})
	_ = c
	n0, m0, p0 := totals(w)
	if !w.ReleaseVessel(0, 2) {
		t.Fatal("refused")
	}
	if got, want := vesselNames(w), "Gateway-1[PPE HALO] | HALO2[HALO2 Tug]"; got != want {
		t.Fatalf("%s, want %s", got, want)
	}
	if w.Crafts[1].ID != 103 {
		t.Errorf("released id %d, want HALO2's 103", w.Crafts[1].ID)
	}
	for _, v := range w.Crafts {
		if why := validTree(v); why != "" {
			t.Errorf("%s: %s", v.Name, why)
		}
	}
	if n, m, p := totals(w); n != n0 || !near(m, m0, 1e-6) || p.Sub(p0).Norm() > 1e-6*m0 {
		t.Errorf("not conserved: stages %d->%d mass %.3f->%.3f", n0, n, m0, m)
	}
}

func TestReleaseTheFlownVesselKeepsIDSlotAndTheOtherSideTakesItsOwn(t *testing.T) {
	w, c := stationOf(t,
		fixComp{"PPE", "ppe", nil, false}, fixComp{"HALO", "halo", mt(0, "top"), false},
		fixComp{"Dragon", "rcs-tug", mt(1, "bottom"), true})
	id := c.ID
	if !w.ReleaseVessel(0, 2) {
		t.Fatal("refused")
	}
	if got, want := vesselNames(w), "Dragon[] | Gateway-1[PPE HALO]"; got != want {
		t.Fatalf("%s, want %s", got, want)
	}
	if w.Crafts[0].ID != id || w.ActiveCraftIdx != 0 || w.Crafts[1].ID == id || w.Crafts[1].ID == 0 {
		t.Errorf("flown id %d (want %d) slot %d, rest id %d", w.Crafts[0].ID, id, w.ActiveCraftIdx, w.Crafts[1].ID)
	}
}

func TestReleaseMiddleOfALegacyChainTakesWhatHangsOnIt(t *testing.T) {
	w, _ := stationOf(t,
		fixComp{"A", "rcs-tug", nil, false}, fixComp{"B", "rcs-tug", nil, false}, fixComp{"C", "rcs-tug", nil, false})
	if !w.ReleaseVessel(0, 1) {
		t.Fatal("refused")
	}
	if got, want := vesselNames(w), "Gateway-1[] | B[B C]"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// csmOnSIVBLM is the CSM docked to an LM that still sits on its S-IVB, built
// from two Apollo stacks as a player would fly it by hand. flown picks which
// of the two the player flies.
func csmOnSIVBLM(t *testing.T, csmFlown bool) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w, err := NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = nil, -1
	lm, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Apollo-Stack", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	csm, _ := w.SpawnCraft(SpawnSpec{LoadoutID: "Apollo-Stack", ParentBodyID: "earth", AltitudeM: 400e3})
	n := len(lm.Stages)
	lm.Stages = append(lm.Stages[:0:0], lm.Stages[2:n-2]...) // S-IVB, Descent, Ascent
	lm.DockedComponents, lm.DecouplePlan, lm.Name = nil, nil, "S-IVB"
	csm.Stages = append(csm.Stages[:0:0], csm.Stages[n-2:]...) // SM, CM
	csm.DockedComponents, csm.DecouplePlan, csm.Name = nil, nil, "CSM"
	lm.SyncFields()
	csm.SyncFields()
	csm.State = lm.State
	csm.State.M = csm.TotalMass()
	li, ci := 0, 1
	if csmFlown {
		w.SetActiveCraftIdx(ci)
		w.DockCrafts(ci, li)
	} else {
		w.SetActiveCraftIdx(li)
		w.DockCrafts(li, ci)
	}
	c := w.ActiveCraft()
	c.HoldInertial()
	return w, c
}

// U lists the S-IVB by itself next to the fused row, and only for a stage run
// that is an S-IVB: no other vessel's own stages (SM, a Dragon's trunk, a
// Falcon's second stage) gain a row. Redundant with: none.
func TestReleaseListsTheSIVBAloneAndNoOtherStage(t *testing.T) {
	for _, csmFlown := range []bool{true, false} {
		w, _ := csmOnSIVBLM(t, csmFlown)
		idx := w.ActiveCraftIdx
		if rows := w.SIVBRows(idx); len(rows) != 1 || rows[0].Name != "S-IVB only" {
			t.Errorf("CSM flown %v: S-IVB rows %v, want one, S-IVB only", csmFlown, rows)
		}
		if rows := w.ReleaseRows(idx); len(rows) != 1 {
			t.Errorf("CSM flown %v: the fused rows are %v, want the one that was", csmFlown, rows)
		}
	}
	var gain []string
	for _, id := range spacecraft.LoadoutOrder {
		w, _ := NewWorld()
		w.Crafts, w.ActiveCraftIdx = nil, -1
		a, err := w.SpawnCraft(SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		b, err := w.SpawnCraft(SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil || len(w.Crafts) != 2 {
			continue
		}
		b.State.R, b.State.V = a.State.R, a.State.V
		w.SetActiveCraftIdx(0)
		w.DockCrafts(0, 1)
		if len(w.SIVBRows(w.ActiveCraftIdx)) != 0 {
			gain = append(gain, id)
		}
	}
	if got, want := strings.Join(gain, ","), "Apollo-TLI"; got != want {
		t.Errorf("vessels that gain an S-IVB row when docked to a tug: %q, want %q", got, want)
	}
}

// Releasing the S-IVB by itself leaves the CSM and the LM docked, the flown
// one still flown with its ID, slot and hold, the S-IVB a vessel of its own with
// its own fuel, and nothing that stays moves: the stack origin goes with the
// stage that left, mass and momentum are conserved. Redundant with: none.
func TestReleaseSIVBLeavesCSMAndLMDockedAndNothingJumps(t *testing.T) {
	for _, csmFlown := range []bool{true, false} {
		w, c := csmOnSIVBLM(t, csmFlown)
		idx, id, mode := w.ActiveCraftIdx, c.ID, c.AttitudeMode
		var sivbFuel float64
		for _, s := range c.Stages {
			if s.Name == "S-IVB" {
				sivbFuel = s.FuelMass
			}
		}
		lay, _ := DockLayout(c)
		axis := stackAxis(c)
		side := SideDir(axis, c.State.R, c.State.V)
		to3 := func(u, l float64) orbital.Vec3 { return axis.Scale(u).Add(side.Scale(l)) }
		csmK, sivbK := -1, -1
		for k, d := range c.DockedComponents {
			if d.Stages[0].Name == "SM" {
				csmK = k
			} else {
				sivbK = k
			}
		}
		csmAt := c.EngineEnd().Add(to3(lay[csmK].Bottom.U, lay[csmK].Bottom.L))
		sivbAt := c.EngineEnd().Add(to3(lay[sivbK].Bottom.U+lay[sivbK].Axis.U*dockPortTipInsetM, lay[sivbK].Bottom.L+lay[sivbK].Axis.L*dockPortTipInsetM))
		m0, p0 := 0.0, orbital.Vec3{}
		for _, v := range w.Crafts {
			m0 += v.TotalMass()
			p0 = p0.Add(v.State.V.Scale(v.TotalMass()))
		}
		if !w.ReleaseSIVB(idx, sivbK) {
			t.Fatalf("CSM flown %v: refused", csmFlown)
		}
		got := w.ActiveCraft()
		if got != c || c.ID != id || w.ActiveCraftIdx != idx || c.AttitudeMode != mode || len(c.DockedComponents) != 2 || len(w.Crafts) != 2 {
			t.Fatalf("CSM flown %v: flown vessel changed: id %d->%d slot %d->%d mode %v->%v comps %d vessels %d", csmFlown, id, c.ID, idx, w.ActiveCraftIdx, mode, c.AttitudeMode, len(c.DockedComponents), len(w.Crafts))
		}
		var sivb *spacecraft.Spacecraft
		for _, v := range w.Crafts {
			if v != c {
				sivb = v
			}
		}
		if sivb == nil || len(sivb.Stages) != 1 || sivb.Stages[0].Name != "S-IVB" || sivb.Stages[0].FuelMass != sivbFuel || !strings.HasPrefix(sivb.Name, "S-IVB") {
			t.Fatalf("CSM flown %v: S-IVB vessel is %+v", csmFlown, sivb)
		}
		for _, s := range c.Stages {
			if s.Name == "S-IVB" {
				t.Errorf("CSM flown %v: the composite still holds the S-IVB", csmFlown)
			}
		}
		lay2, _ := DockLayout(c)
		csmK2 := -1
		for k, d := range c.DockedComponents {
			if d.Stages[0].Name == "SM" {
				csmK2 = k
			}
		}
		csmNow := c.EngineEnd().Add(to3(lay2[csmK2].Bottom.U, lay2[csmK2].Bottom.L))
		if d := csmNow.Sub(csmAt).Norm(); d > 1e-6 {
			t.Errorf("CSM flown %v: the CSM block moved %.6f m", csmFlown, d)
		}
		if d := sivb.EngineEnd().Sub(sivbAt).Norm(); d > 1e-6 {
			t.Errorf("CSM flown %v: the S-IVB starts %.6f m from where it was drawn", csmFlown, d)
		}
		m1, p1 := 0.0, orbital.Vec3{}
		for _, v := range w.Crafts {
			m1 += v.TotalMass()
			p1 = p1.Add(v.State.V.Scale(v.TotalMass()))
		}
		if m1 != m0 || p1.Sub(p0).Norm() > 1e-6*m0 {
			t.Errorf("CSM flown %v: mass %v->%v, momentum off by %v", csmFlown, m0, m1, p1.Sub(p0).Norm())
		}
		if dv := sivb.State.V.Sub(c.State.V).Norm(); dv <= 0 || dv > UndockSpringMS*1.001 {
			t.Errorf("CSM flown %v: separation speed %v, want up to %v", csmFlown, dv, UndockSpringMS)
		}
		for i := 0; i < 400; i++ { // 20 s on: no re-fuse, the CSM and the LM stay one vessel
			w.Tick()
		}
		if len(w.Crafts) != 2 || len(c.DockedComponents) != 2 {
			t.Errorf("CSM flown %v: after 20 s there are %d vessels, %d components", csmFlown, len(w.Crafts), len(c.DockedComponents))
		}
	}
}

// threeGateways docks three spawned Gateways in flight (no CraftID anywhere):
// the only thing saying "docked" is the mark.
func threeGateways(t *testing.T) *World {
	t.Helper()
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	for i := 0; i < 3; i++ {
		c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			c.State = w.Crafts[0].State
		}
	}
	w.SetActiveCraftIdx(0)
	w.DockCrafts(0, 1)
	w.DockCrafts(0, 1)
	if len(w.Crafts) != 1 || len(w.Crafts[0].DockedComponents) != 6 {
		t.Fatalf("setup: %d vessels", len(w.Crafts))
	}
	return w
}

// The flight-dock mark survives a release, a stage press and an undock: space
// keeps refusing at every joint that is left, and the count follows. Equal case:
// the last joint still counts as one. Redundant with: none.
func TestDockMarkSurvivesReleaseStagingAndUndock(t *testing.T) {
	w := threeGateways(t)
	c := w.ActiveCraft()
	if n := spacecraft.DockedCount(c.DockedComponents); n != 2 {
		t.Fatalf("three Gateways docked: count %d, want 2", n)
	}
	if _, _, err := w.StageActive(0); !errors.Is(err, ErrStageAtDock) {
		t.Fatalf("space at a Gateway-to-Gateway joint: %v", err)
	}
	for _, r := range w.ReleaseRows(0) { // the first row whose release takes a whole Gateway (two blocks)
		if sub := threeGateways(t); sub.ReleaseVessel(0, r.Comp) && len(sub.ActiveCraft().DockedComponents) == 4 {
			w = sub
			break
		}
	}
	if len(w.Crafts) != 2 && !w.ReleaseVessel(0, 4) {
		t.Fatal("release refused")
	}
	t.Logf("%d vessels, comps %d", len(w.Crafts), len(w.ActiveCraft().DockedComponents))
	c = w.ActiveCraft()
	if n := spacecraft.DockedCount(c.DockedComponents); n != 1 || len(c.DockedComponents) != 4 {
		t.Errorf("after the release: count %d comps %d, want 1 and 4", n, len(c.DockedComponents))
	}
	if _, _, err := w.StageActive(w.ActiveCraftIdx); !errors.Is(err, ErrStageAtDock) {
		t.Errorf("space after the release: %v, want the joint to hold", err)
	}
	left := w.Crafts[1-w.ActiveCraftIdx]
	if n := spacecraft.DockedCount(left.DockedComponents); n != 0 {
		t.Errorf("the vessel that left is a plain Gateway: count %d", n)
	}
	if !w.Undock(w.ActiveCraftIdx) {
		t.Fatal("undock refused")
	}
	for _, v := range w.Crafts {
		if n := spacecraft.DockedCount(v.DockedComponents); n != 0 {
			t.Errorf("%s after the undock: count %d, want 0", v.Name, n)
		}
	}
}

// A Gateway's PPE released with U and docked back is a flight dock and counts
// (+1); a Gateway docked to a Gateway is +1 too. New function: the one case the
// three-Gateway test above does not build. Redundant with: none.
func TestDockCountPPEBackOnTheStationAndTwoStations(t *testing.T) {
	w, c := spawnGateway(t, "Gateway", false)
	if n := spacecraft.DockedCount(c.DockedComponents); n != 0 {
		t.Fatalf("a Gateway as built counts %d", n)
	}
	rows := w.ReleaseRows(0)
	if len(rows) != 1 {
		t.Fatalf("rows %v, want one", rows)
	}
	if !w.ReleaseVessel(0, rows[0].Comp) || len(w.Crafts) != 2 {
		t.Fatal("release refused")
	}
	w.Crafts[1].State = w.Crafts[0].State
	w.SetActiveCraftIdx(0)
	w.DockCrafts(0, 1)
	if n := spacecraft.DockedCount(w.ActiveCraft().DockedComponents); len(w.Crafts) != 1 || n != 1 {
		t.Errorf("%s: %d vessels, count %d, want 1 and 1", w.ActiveCraft().Name, len(w.Crafts), n)
	}
	w2 := mustWorld(t)
	w2.Crafts, w2.ActiveCraftIdx = nil, -1
	for i := 0; i < 2; i++ {
		v, _ := w2.SpawnCraft(SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "earth", AltitudeM: 400e3})
		if i > 0 {
			v.State = w2.Crafts[0].State
		}
	}
	w2.SetActiveCraftIdx(0)
	w2.DockCrafts(0, 1)
	if n := spacecraft.DockedCount(w2.ActiveCraft().DockedComponents); n != 1 {
		t.Errorf("Gateway docked to Gateway counts %d, want 1", n)
	}
}
