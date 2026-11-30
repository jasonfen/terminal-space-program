package spacecraft

import (
	"fmt"
	"testing"
)

func TestZZGrillStats(t *testing.T) {
	for _, id := range []string{"Falcon-Heavy", "Falcon-Heavy-Gateway", "Gateway", "Falcon-Heavy-Europa-Clipper", "Europa-Clipper"} {
		l, ok := Loadouts[id]
		if !ok {
			fmt.Println(id, "MISSING")
			continue
		}
		vs := StackStats(l.Stages)
		fmt.Printf("%-28s %q stages=%d StageDV=%.0f Total=%.0f Mass=%.1f TWR=%.3f plan=%v nose=%v\n", id, l.Name, len(l.Stages), vs.StageDV, vs.TotalDV, vs.TotalMass, vs.LiftoffTWR, l.DecouplePlan, l.NosePayloadPlan)
		for _, s := range l.Stages {
			fmt.Printf("    %-16s dry=%.0f fuel=%.0f mono=%.2f rcsN=%.2f thrust=%.2f isp=%.0f sl=%.0f vac=%.0f diam=%.2f ports=%d cmd=%q ant=%v %.0e\n", s.Name, s.DryMass, s.FuelMass, s.MonopropMass, s.RCSThrust, s.Thrust, s.Isp, s.IspSL, s.IspVac, s.DiameterM, len(s.PartPorts), s.CommandSource, s.AntennaKind, s.AntennaRangeM)
		}
	}
}
