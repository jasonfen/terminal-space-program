package spacecraft

import (
	"strings"
	"testing"
)

// ADR 0073 S1. A new file for the same reason dragon_test.go and orion_test.go
// are: the pins are for one vessel family and have no single prod file.

// Guard 1: the Gateway parts, field by field, spelled out here rather than read
// back from parts.json so the test can disagree with the data.
func TestGatewayPartsDataTable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	parts, _, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		name, fuelType, desc, antKind string
		dry, fuel, thrust, isp, ant   float64
	}
	want := map[string]row{
		"ppe":  {"PPE", "xenon", "7 Hall thrusters: 3 AEPS 12 kW, 4 BHT-6000 6 kW", "relay", 5880, 2770, 2.33, 2670, 100_000_000},
		"halo": {"HALO", "", "4 IDSS docking ports, 4 modelled", "direct", 8447, 0, 0, 0, 10_000_000},
	}
	for id, w := range want {
		p, ok := parts[id]
		if !ok {
			t.Errorf("%s missing from parts.json", id)
			continue
		}
		if p.Name != w.name || p.Tier != "payload" || p.CommandSource != "probe" || p.FuelType != w.fuelType || p.Description != w.desc {
			t.Errorf("%s: name/tier/command/fuel/desc = %q/%q/%q/%q/%q", id, p.Name, p.Tier, p.CommandSource, p.FuelType, p.Description)
		}
		if p.DryMassKg != w.dry || p.FuelMassKg != w.fuel || p.FuelCapacityKg != w.fuel || p.ThrustN != w.thrust || p.IspS != w.isp {
			t.Errorf("%s: dry/fuel/cap/thrust/isp = %g/%g/%g/%g/%g, want %g/%g/%g/%g/%g", id,
				p.DryMassKg, p.FuelMassKg, p.FuelCapacityKg, p.ThrustN, p.IspS, w.dry, w.fuel, w.fuel, w.thrust, w.isp)
		}
		if p.Antenna == nil || p.Antenna.Kind != w.antKind || p.Antenna.RangeM != w.ant {
			t.Errorf("%s: antenna = %+v, want %s %g", id, p.Antenna, w.antKind, w.ant)
		}
		// ADR 0074 Q1: HALO has four ports (the PPE end, forward, two radial);
		// PPE keeps its one.
		wantEnds := []string{PortEndTop}
		if id == "halo" {
			wantEnds = []string{PortEndTop, PortEndBottom, PortEndSideA, PortEndSideB}
		}
		if len(p.Ports) != len(wantEnds) {
			t.Errorf("%s: ports = %+v, want ends %v", id, p.Ports, wantEnds)
		} else {
			for i, e := range wantEnds {
				if p.Ports[i].End != e {
					t.Errorf("%s: port %d = %q, want %q", id, i, p.Ports[i].End, e)
				}
			}
		}
		if p.DiameterM != 3.0 || p.LaunchSpriteRowsPx != 4 || p.Glyph != "➤" {
			t.Errorf("%s: diameter/rows/glyph = %g/%d/%q, want 3.0/4/➤", id, p.DiameterM, p.LaunchSpriteRowsPx, p.Glyph)
		}
	}
}

// Guard 2: the two loadouts and their plans; the bare Falcon Heavy is untouched.
func TestGatewayLoadouts(t *testing.T) {
	cases := []struct {
		id, name, category string
		stageNames         []string
		decouple, nose     []int
	}{
		{"Falcon-Heavy-Gateway", "Falcon Heavy + Gateway", "mission-stacks", []string{"Side Boosters", "F9-S1", "F9-S2", "PPE", "HALO"}, []int{1, 1, 1, 2}, []int{1}},
		{"Gateway", "Gateway", "tugs-relays", []string{"PPE", "HALO"}, []int{2}, []int{1}},
		{"Falcon-Heavy", "Falcon Heavy", "launch-vehicles", []string{"Side Boosters", "F9-S1", "F9-S2"}, nil, nil},
	}
	for _, c := range cases {
		l, ok := Loadouts[c.id]
		if !ok {
			t.Errorf("loadout %s missing", c.id)
			continue
		}
		if l.Name != c.name || l.Category != c.category {
			t.Errorf("%s: name/category = %q/%q, want %q/%q", c.id, l.Name, l.Category, c.name, c.category)
		}
		var got []string
		for _, s := range l.Stages {
			got = append(got, s.Name)
		}
		if strings.Join(got, ",") != strings.Join(c.stageNames, ",") {
			t.Errorf("%s: stages %v, want %v", c.id, got, c.stageNames)
		}
		if len(l.DecouplePlan) != len(c.decouple) || len(l.NosePayloadPlan) != len(c.nose) {
			t.Errorf("%s: decouple %v nose %v, want %v %v", c.id, l.DecouplePlan, l.NosePayloadPlan, c.decouple, c.nose)
		}
		for i := range c.decouple {
			if l.DecouplePlan[i] != c.decouple[i] {
				t.Errorf("%s: decouple %v, want %v", c.id, l.DecouplePlan, c.decouple)
			}
		}
	}
	if l := Loadouts["Falcon-Heavy-Gateway"]; len(l.Stages) == 5 && !l.Stages[0].LitWithAbove || len(l.Stages) == 5 && (l.Stages[1].LitWithAbove || l.Stages[2].LitWithAbove) {
		t.Error("Falcon-Heavy-Gateway: only the side boosters light with the stage above")
	}
}

// Guard 9: StackStats of both loadouts, pad figures (F9 cores 22.2 t since 2026-12-23).
func TestGatewayStackStats(t *testing.T) {
	if len(Loadouts["Falcon-Heavy-Gateway"].Stages) == 0 || len(Loadouts["Gateway"].Stages) == 0 {
		t.Fatal("Gateway loadouts missing")
	}
	vs := StackStats(Loadouts["Falcon-Heavy-Gateway"].Stages)
	for i, w := range []float64{5504, 0, 6169, 4628, 0} {
		near(t, "FH+Gateway stage Δv", vs.StageDV[i], w, 1)
	}
	near(t, "FH+Gateway Σ Δv", vs.TotalDV, 16301, 2)
	near(t, "FH+Gateway TWR", vs.LiftoffTWR, 1.623, 0.005)
	vs = StackStats(Loadouts["Gateway"].Stages)
	near(t, "Gateway PPE Δv", vs.StageDV[0], 4628, 1)
	near(t, "Gateway HALO Δv", vs.StageDV[1], 0, 1)
}

// ADR 0073 S2 guard 1: the Clipper part, spelled out against "As-designed figures".
func TestEuropaClipperPartDataTable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	parts, _, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := parts["europa-clipper"]
	if !ok {
		t.Fatal("europa-clipper missing from parts.json")
	}
	if p.Name != "Europa Clipper" || p.Tier != "payload" || p.CommandSource != "probe" || p.FuelType != "hypergolic" || p.Description != "24 engines, 27.5 N each, 8 fire at once" {
		t.Errorf("name/tier/command/fuel/desc = %q/%q/%q/%q/%q", p.Name, p.Tier, p.CommandSource, p.FuelType, p.Description)
	}
	if p.DryMassKg != 3050 || p.FuelMassKg != 2750 || p.FuelCapacityKg != 2750 || p.ThrustN != 220 || p.IspS != 297 || p.IspSLS != 163 || p.IspVacS != 297 {
		t.Errorf("dry/fuel/cap/thrust/isp/sl/vac = %g/%g/%g/%g/%g/%g/%g", p.DryMassKg, p.FuelMassKg, p.FuelCapacityKg, p.ThrustN, p.IspS, p.IspSLS, p.IspVacS)
	}
	if p.Antenna == nil || p.Antenna.Kind != "direct" || p.Antenna.RangeM != 2e14 {
		t.Errorf("antenna = %+v, want direct 2e14", p.Antenna)
	}
	if len(p.Ports) != 0 || p.DiameterM != 4.0 || p.LaunchSpriteRowsPx != 3 {
		t.Errorf("ports/diameter/rows = %d/%g/%d, want none/4.0/3", len(p.Ports), p.DiameterM, p.LaunchSpriteRowsPx)
	}
}

// S2 guards 2 and 3: both loadouts, and the stack's pad figures.
func TestEuropaClipperLoadoutsAndStats(t *testing.T) {
	l := Loadouts["Falcon-Heavy-Europa-Clipper"]
	var names []string
	for _, s := range l.Stages {
		names = append(names, s.Name)
	}
	if strings.Join(names, ",") != "Side Boosters,F9-S1,F9-S2,Europa Clipper" || l.Name != "Falcon Heavy + Clipper" || l.Category != "satellites-payloads" || len(l.NosePayloadPlan) != 0 || len(l.DecouplePlan) != 0 {
		t.Errorf("Falcon-Heavy-Europa-Clipper = %q %q %v plans %v %v", l.Name, l.Category, names, l.NosePayloadPlan, l.DecouplePlan)
	}
	e := Loadouts["Europa-Clipper"]
	if len(e.Stages) != 1 || e.Name != "Europa Clipper" || e.Category != "satellites-payloads" {
		t.Errorf("Europa-Clipper = %q %q %d stages", e.Name, e.Category, len(e.Stages))
	}
	vs := StackStats(l.Stages)
	for i, w := range []float64{5647, 0, 8472, 1872} {
		near(t, "FH+Clipper stage Δv", vs.StageDV[i], w, 1)
	}
	near(t, "FH+Clipper Σ Δv", vs.TotalDV, 15990, 2)
	near(t, "FH+Clipper TWR", vs.LiftoffTWR, 1.637, 0.005)
	near(t, "Clipper Δv", StackStats(e.Stages).StageDV[0], 1872, 1)
}

// The spawn masses of ADR 0073's "The numbers": PPE 9,034.9 kg and HALO 8,999.9 kg
// each carry the default RCS pool (385 kg / 553 kg); the pair 18,034.8 kg.
func TestGatewayMasses(t *testing.T) {
	l := Loadouts["Gateway"]
	if len(l.Stages) != 2 {
		t.Fatal("Gateway loadout missing")
	}
	near(t, "PPE", l.Stages[0].DryMass+l.Stages[0].FuelMass+l.Stages[0].MonopropMass, 9034.9, 0.5)
	near(t, "HALO", l.Stages[1].DryMass+l.Stages[1].FuelMass+l.Stages[1].MonopropMass, 8999.9, 0.5)
	near(t, "pair", NewFromLoadout("Gateway").TotalMass(), 18034.8, 0.5)
	near(t, "HALO RCS thrust", l.Stages[1].RCSThrust, 338, 1)
}

// Guard 8 (data side): the lit stage names the propellant; a stage naming none
// keeps the word every spiral used before xenon.
func TestLitPropellantWord(t *testing.T) {
	if got := NewFromLoadout("Gateway").LitPropellant(); got != "xenon" {
		t.Errorf("Gateway lit propellant = %q, want xenon", got)
	}
	if got := NewFromLoadout("Falcon-9-Starlink-24").LitPropellant(); got != "kerolox" {
		t.Errorf("F9 + Starlink lit propellant = %q, want kerolox (the lit stage is the F9)", got)
	}
	if got := (&Spacecraft{Stages: []Stage{{Thrust: 1}}}).LitPropellant(); got != "argon" {
		t.Errorf("stage naming no propellant = %q, want argon", got)
	}
}
