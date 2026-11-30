package sim

import (
	"fmt"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

func zzD(w *World, tag string) {
	fmt.Println("  --", tag)
	for i, c := range w.Crafts {
		if c == nil || c.Name == "Apollo TLI-1" {
			continue
		}
		g := VesselPortGeometry(c)
		names := []string{}
		for _, s := range c.Stages {
			names = append(names, s.Name)
		}
		act := " "
		if i == w.ActiveCraftIdx {
			act = "*"
		}
		fmt.Printf("    %s %-32s role=%-18q stages=%v mass=%.1f thrust=%.2f freePorts=%d inUse=%v plan=%v\n", act, c.Name, c.Role, names, c.TotalMass(), c.Thrust, len(g.Ports), g.PortsInUse, c.DecouplePlan)
	}
}

func zzI(w *World, c *spacecraft.Spacecraft) int {
	for i, x := range w.Crafts {
		if x == c {
			return i
		}
	}
	return -1
}

func TestZZFinal(t *testing.T) {
	// the launch stack, spawned in orbit, staged down
	w, _ := NewWorld()
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Falcon-Heavy-Gateway", ParentBodyID: "earth", AltitudeM: 200e3})
	if err != nil {
		t.Fatal(err)
	}
	w.SetActiveCraftIdx(zzI(w, c))
	for k := 0; k < 4; k++ {
		_, _, err := w.StageActive(w.ActiveCraftIdx)
		fmt.Println("  space", k+1, "->", err)
	}
	zzD(w, "FH + Gateway after four presses")
	ai := w.ActiveCraftIdx
	fmt.Println("  L on the docked pair:", w.RaiseRefusal(ai, 7400e3))
	for _, tg := range []float64{500, 7400, 35786, 384400} {
		dv, prop, dur := RaisePlan(w.Crafts[ai], tg*1e3)
		fmt.Printf("    pair 200 -> %.0f km: dv=%.1f prop=%.1f kg time=%.2f d (tank %.0f)\n", tg, dv, prop, dur.Hours()/24, w.Crafts[ai].ActiveStageFuel())
	}
	fmt.Println("  U:", w.Undock(ai))
	zzD(w, "after U")
	ai = w.ActiveCraftIdx
	for _, tg := range []float64{500, 7400, 35786, 384400} {
		dv, prop, dur := RaisePlan(w.Crafts[ai], tg*1e3)
		fmt.Printf("    %s 200 -> %.0f km: dv=%.1f prop=%.1f kg time=%.2f d refusal=%v\n", w.Crafts[ai].Name, tg, dv, prop, dur.Hours()/24, w.RaiseRefusal(ai, tg*1e3))
	}
	// the spawned pair
	w2, _ := NewWorld()
	c2, _ := w2.SpawnCraft(SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "moon", AltitudeM: 3000e3})
	w2.SetActiveCraftIdx(zzI(w2, c2))
	_, _, err = w2.StageActive(w2.ActiveCraftIdx)
	fmt.Println("  spawned Gateway at the Moon, space ->", err)
	zzD(w2, "spawned pair")
	for _, tg := range []float64{100, 30000} {
		dv, prop, dur := RaisePlan(w2.Crafts[w2.ActiveCraftIdx], tg*1e3)
		fmt.Printf("    pair Moon 3000 -> %.0f km: dv=%.1f prop=%.1f kg time=%.2f d\n", tg, dv, prop, dur.Hours()/24)
	}
}
