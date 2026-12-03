package sim

import (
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
