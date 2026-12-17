package spacecraft

import (
	"math"
	"reflect"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// TestNewFromLoadoutResolvedGolden locks the C1-3 data-resolved loadouts
// (ADR 0026): NewFromLoadout must reproduce the pre-migration stages
// byte-identically — the per-loadout LoadoutID stamp, the RCS pool derived
// from dry mass, and the divergent stages that became distinct catalog
// parts (Apollo's ADR-0009-trimmed LM fuel; the CSM-blue SM that differs
// from the silver catalog service-module).
func TestNewFromLoadoutResolvedGolden(t *testing.T) {
	sv := NewFromLoadout(LoadoutSaturnVID)
	if len(sv.Stages) != 3 {
		t.Fatalf("Saturn-V stages = %d, want 3", len(sv.Stages))
	}
	mono, cap, thr, isp := DefaultRCSLoadout(130000)
	wantSIC := Stage{
		LoadoutID: LoadoutSaturnVID, Name: "S-IC", Glyph: VesselGlyph, Color: "#FF8C42",
		DryMass: 130000, FuelMass: 2160000, FuelCapacity: 2160000, Thrust: 35100000, Isp: 263, ThrustVac: 35100000.0 * 304 / 263, IspSL: 263, IspVac: 304, // ADR 0070: F-1 263 s SL, 304 s vac, thrust rated at SL

		MonopropMass: mono, MonopropCap: cap, RCSThrust: thr, RCSIsp: isp,
		BallisticCoefficient: 8e-6, LaunchSpriteRowsPx: 24, LaunchSpriteWidthPx: 5, DiameterM: 10.06, Shape: "s-ic",
		LaunchSpriteColor: "#F0EAD6", FuelType: FuelTypeKerolox, // #424 / ADR 0048 §4: widened colour spread
	}
	if !reflect.DeepEqual(sv.Stages[0], wantSIC) {
		t.Errorf("Saturn-V S-IC resolution drift:\n want %+v\n  got %+v", wantSIC, sv.Stages[0])
	}
	for _, s := range sv.Stages {
		if s.LoadoutID != LoadoutSaturnVID {
			t.Errorf("Saturn-V stage %q LoadoutID = %q, want %q", s.Name, s.LoadoutID, LoadoutSaturnVID)
		}
	}

	ap := NewFromLoadout(LoadoutApolloStackID)
	byName := map[string]Stage{}
	for _, s := range ap.Stages {
		byName[s.Name] = s
		if s.LoadoutID != LoadoutApolloStackID {
			t.Errorf("Apollo stage %q LoadoutID = %q, want %q", s.Name, s.LoadoutID, LoadoutApolloStackID)
		}
	}
	if d := byName["Descent"]; d.FuelMass != 6310 || d.FuelCapacity != 6310 {
		t.Errorf("Apollo Descent fuel = %g/%g, want 6310 (ADR 0009 trim)", d.FuelMass, d.FuelCapacity)
	}
	if a := byName["Ascent"]; a.FuelMass != 1269 {
		t.Errorf("Apollo Ascent fuel = %g, want 1269 (ADR 0009 trim)", a.FuelMass)
	}
	if sm := byName["SM"]; sm.Color != "#C0C0FF" {
		t.Errorf("Apollo SM color = %q, want #C0C0FF (distinct from catalog service-module)", sm.Color)
	}

	// ADR 0059 S1: Falcon 9 + Starlink x24 is the two Falcon stages and 24
	// seamed satellites; each satellite is 740 kg dry, 20 kg of argon on a
	// 0.17 N / 2400 s thruster, a 5,000 km relay, plus the default RCS pool.
	sl := NewFromLoadout("Falcon-9-Starlink-24")
	if len(sl.Stages) != 26 {
		t.Fatalf("Falcon-9-Starlink-24 stages = %d, want 26 (2 Falcon + 24 Starlink)", len(sl.Stages))
	}
	var dry float64
	for _, s := range sl.Stages {
		dry += s.DryMass
	}
	if dry != 47360 {
		t.Errorf("Falcon-9-Starlink-24 dry mass = %g, want 47360", dry)
	}
	mono, monoCap, rcsThr, rcsIsp := DefaultRCSLoadout(740)
	for i := 2; i < 26; i++ {
		s := sl.Stages[i]
		if s.Name != "Starlink" || s.DryMass != 740 || s.FuelMass != 20 || s.FuelCapacity != 20 ||
			s.Thrust != 0.17 || s.Isp != 2400 || s.FuelType != FuelTypeArgon ||
			s.MonopropMass != mono || s.MonopropCap != monoCap || s.RCSThrust != rcsThr || s.RCSIsp != rcsIsp ||
			s.CommandSource != CommandProbe || s.AntennaKind != AntennaRelay || s.AntennaRangeM != 5e6 {
			t.Errorf("stage %d = %+v, want the Starlink part", i, s)
		}
	}
	if math.Abs(mono-48.4) > 0.05 {
		t.Errorf("Starlink monoprop = %g, want 48.4", mono)
	}

	// ADR 0065 S1: Lunar Relay Carrier x3 is the NTR tug under three Lunar
	// Relays (280 kg dry, 8 kg argon, 0.17 N @ 2400 s, a 100,000 km relay).
	lr := NewFromLoadout("Lunar-Relay-Carrier-3")
	if len(lr.Stages) != 4 || lr.Stages[0].Name != "NTR Tug" {
		t.Fatalf("Lunar-Relay-Carrier-3 stages = %d, want NTR Tug + 3", len(lr.Stages))
	}
	lmono, lcap, lthr, lisp := DefaultRCSLoadout(280)
	for i := 1; i < 4; i++ {
		s := lr.Stages[i]
		if s.Name != "Lunar Relay" || s.DryMass != 280 || s.FuelMass != 8 || s.FuelCapacity != 8 ||
			s.Thrust != 0.17 || s.Isp != 2400 || s.FuelType != FuelTypeArgon ||
			s.MonopropMass != lmono || s.MonopropCap != lcap || s.RCSThrust != lthr || s.RCSIsp != lisp ||
			s.CommandSource != CommandProbe || s.AntennaKind != AntennaRelay || s.AntennaRangeM != 1e8 ||
			s.LaunchSpriteRowsPx != 1 || s.LaunchSpriteWidthPx != 1 {
			t.Errorf("stage %d = %+v, want the Lunar Relay part", i, s)
		}
	}
	if !reflect.DeepEqual(Loadouts["Lunar-Relay-Carrier-3"].NosePayloadPlan, []int{1, 1, 1}) {
		t.Errorf("nose plan = %v, want [1 1 1]", Loadouts["Lunar-Relay-Carrier-3"].NosePayloadPlan)
	}
}

// TestCatalogShape: the catalog invariants every consumer relies on, one
// sweep per row. A new loadout or part that lands in the embedded data
// without one of these fields fails the row that names it.
func TestCatalogShape(t *testing.T) {
	for _, c := range []struct {
		name  string
		check func(t *testing.T)
	}{
		// Every LoadoutOrder entry maps to a Loadouts entry with non-empty
		// ID / Name / Glyph / Color so the HUD render path can rely on them.
		{"loadouts have id and visuals", func(t *testing.T) {
			for _, id := range LoadoutOrder {
				l, ok := Loadouts[id]
				if !ok {
					t.Errorf("LoadoutOrder references %q but Loadouts has no entry", id)
					continue
				}
				if l.ID != id {
					t.Errorf("loadout %q: ID field = %q, mismatched", id, l.ID)
				}
				if l.Name == "" || l.Glyph == "" || l.Color == "" {
					t.Errorf("loadout %q: empty visual field: Name=%q Glyph=%q Color=%q",
						id, l.Name, l.Glyph, l.Color)
				}
			}
		}},
		// ADR 0031 / S8: the spawn-form CRAFT TYPE picker groups by
		// Category; a blank one silently drops a loadout into "Other".
		{"loadouts have a category", func(t *testing.T) {
			for _, id := range LoadoutOrder {
				if Loadouts[id].Category == "" {
					t.Errorf("loadout %q has no category (data/loadouts.json)", id)
				}
			}
		}},
		// v0.11.3 Slice 4: every stage of every loadout carries a non-zero
		// LaunchSpriteRowsPx so the chase-cam renders the composed braille
		// silhouette, not a single fallback glyph.
		{"loadout stages have launch sprites", func(t *testing.T) {
			for _, id := range LoadoutOrder {
				for i, s := range Loadouts[id].Stages {
					if s.LaunchSpriteRowsPx <= 0 {
						t.Errorf("loadout %q stage %d (%q): LaunchSpriteRowsPx = %d, want > 0",
							id, i, s.Name, s.LaunchSpriteRowsPx)
					}
				}
			}
		}},
		// v0.11.5 sub-scope 4: every catalog stage with Thrust > 0 carries
		// a FuelType so a new stage can't ship without its flame colour.
		// The pure-monoprop RCS Tug (no main engine) is the exception.
		{"engine-bearing parts have a fuel type", func(t *testing.T) {
			for id, m := range StageCatalog {
				if m.thrust > 0 && m.fuelType == "" {
					t.Errorf("catalog stage %q has Thrust=%v but no FuelType set", id, m.thrust)
				}
			}
		}},
		// ADR 0059 S1: every propellant chemistry has a body colour, so a new
		// FuelType cannot ship drawn in the neutral grey of a tankless stage.
		{"fuel types have a body colour", func(t *testing.T) {
			for id, m := range StageCatalog {
				if m.fuelType != "" && derivedSpriteColor(m.fuelType) == derivedSpriteColor("") {
					t.Errorf("part %q: fuel type %q has no derivedSpriteColor", id, m.fuelType)
				}
			}
		}},
		// ADR 0056 S2: the VAB palette groups parts by tier, so every part
		// in the real catalog needs one of the five.
		{"parts have a tier", func(t *testing.T) {
			ok := map[string]bool{"booster": true, "sustainer": true, "transfer": true, "payload": true, "tug": true}
			if len(StageCatalog) < 50 {
				t.Fatalf("catalog has %d parts, the real one did not load", len(StageCatalog))
			}
			for id, m := range StageCatalog {
				if !ok[m.Tier] {
					t.Errorf("part %q has tier %q, want one of booster/sustainer/transfer/payload/tug", id, m.Tier)
				}
			}
		}},
	} {
		t.Run(c.name, c.check)
	}
}

// TestLookupLoadoutFallback — empty / unknown IDs should fall back
// to the S-IVB-1 default so legacy saves don't break.
func TestLookupLoadoutFallback(t *testing.T) {
	l := LookupLoadout("")
	if l.ID != "Apollo-TLI" {
		t.Errorf("empty ID resolved to %q, want Apollo-TLI (ADR 0053 §4)", l.ID)
	}
	l = LookupLoadout("not-a-real-loadout")
	if l.ID != "Apollo-TLI" {
		t.Errorf("unknown ID resolved to %q, want Apollo-TLI (ADR 0053 §4)", l.ID)
	}
	// The bare stage stays in the catalog, port-less, for --loadout S-IVB-1.
	if LookupLoadout(LoadoutSIVB1ID).ID != LoadoutSIVB1ID {
		t.Error("S-IVB-1 must stay a real catalog entry")
	}
	if LoadoutOrder[0] != "Apollo-TLI" {
		t.Errorf("row 0 of the catalog order = %q, want Apollo-TLI", LoadoutOrder[0])
	}
}

// TestNewFromLoadoutPopulatesAll — NewFromLoadout must set propulsion
// numbers + visual fields + RCS pool from the catalog entry. Caller
// is still responsible for Primary + State.
func TestNewFromLoadoutPopulatesAll(t *testing.T) {
	c := NewFromLoadout(LoadoutICPSID)
	if c.LoadoutID != LoadoutICPSID {
		t.Errorf("LoadoutID = %q, want %q", c.LoadoutID, LoadoutICPSID)
	}
	if c.Glyph == "" || c.Color == "" {
		t.Error("Glyph / Color not populated from loadout")
	}
	if c.MonopropCapacity <= 0 {
		t.Error("RCS pool not populated")
	}
	if c.Throttle != 1.0 {
		t.Errorf("Throttle = %v, want 1.0 (default full)", c.Throttle)
	}
}

// TestPureRCSTugHasNoMainEngine — the RCS-tug loadout is monoprop-
// only; main Thrust / Isp must be zero so manual-burn paths cleanly
// no-op.
func TestPureRCSTugHasNoMainEngine(t *testing.T) {
	c := NewFromLoadout(LoadoutRCSTugID)
	if c.Thrust != 0 || c.Isp != 0 {
		t.Errorf("RCS-tug has main engine: Thrust=%v Isp=%v", c.Thrust, c.Isp)
	}
	if c.Fuel != 0 {
		t.Errorf("RCS-tug shipped with main fuel: %v kg", c.Fuel)
	}
}

// --- v0.10.1: stage catalog + multi-tier loadout + NewFromStages ---

// TestStageCatalogShape — every StageCatalogOrder id resolves in
// StageCatalog, BuildStage succeeds with full tanks + visual fields,
// and the net-new CSM payload module is present and engine-capable.
func TestStageCatalogShape(t *testing.T) {
	for _, id := range StageCatalogOrder {
		m, ok := StageCatalog[id]
		if !ok {
			t.Errorf("StageCatalogOrder references %q but StageCatalog has none", id)
			continue
		}
		if m.ID != id || m.Name == "" || m.Glyph == "" || m.Color == "" || m.Tier == "" {
			t.Errorf("catalog %q: incomplete meta %+v", id, m)
		}
		st, built := BuildStage(id)
		if !built {
			t.Errorf("BuildStage(%q) failed", id)
			continue
		}
		if st.LoadoutID != "" {
			t.Errorf("catalog stage %q: LoadoutID = %q, want empty (not a loadout)", id, st.LoadoutID)
		}
		if st.FuelMass != st.FuelCapacity {
			t.Errorf("catalog stage %q: built with non-full tank (%.0f/%.0f)",
				id, st.FuelMass, st.FuelCapacity)
		}
		if st.Name == "" || st.Glyph == "" || st.Color == "" {
			t.Errorf("catalog stage %q: empty visual field on built Stage", id)
		}
		// v0.11.3 Slice 4: every catalog part ships a non-zero
		// LaunchSpriteRowsPx so the chase-cam launch view renders
		// the rocket as a per-stage braille silhouette rather than
		// the single-glyph fallback. (Pivoted from ASCII content
		// after the v0.11.3 playtest — braille pixels don't smear
		// at gravity-turn angles.)
		if st.LaunchSpriteRowsPx <= 0 {
			t.Errorf("catalog stage %q: LaunchSpriteRowsPx = %d, want > 0", id, st.LaunchSpriteRowsPx)
		}
	}
	if _, ok := StageCatalog[StageModuleCSMID]; !ok {
		t.Fatal("CSM module missing from catalog")
	}
	csm, _ := BuildStage(StageModuleCSMID)
	if csm.Thrust <= 0 || csm.Isp <= 0 {
		t.Errorf("CSM should have a maneuvering engine: Thrust=%v Isp=%v", csm.Thrust, csm.Isp)
	}
	if _, ok := BuildStage("not-a-real-part"); ok {
		t.Error("BuildStage accepted an unknown id")
	}
}

// TestLanderModuleIsTwoStages — v0.13: the configurator's single "lander"
// pick expands (via BuildModule) to the 2-stage Apollo-LM as one vessel:
// Descent (bottom, legs + soft-land) + Ascent (top, its own engine). The
// descent/ascent are NOT separate picker entries — the player adds the LM
// in one pick. Every other catalog id stays a single-stage module.
func TestLanderModuleIsTwoStages(t *testing.T) {
	// The descent/ascent split is intentionally absent from the picker.
	for _, id := range StageCatalogOrder {
		if id == StageModuleLanderDescentID || id == StageModuleLanderAscentID {
			t.Errorf("StageCatalogOrder exposes %q as a separate pick; the lander module should bundle it", id)
		}
	}

	stages, ok := BuildModule(StageModuleLanderID)
	if !ok || len(stages) != 2 {
		t.Fatalf("BuildModule(lander) = (%d stages, ok=%v), want 2", len(stages), ok)
	}
	d, a := stages[0], stages[1] // bottom → top
	if d.Name != "Descent" || !d.CanSoftLand || !d.LaunchSpriteHasLegs {
		t.Errorf("module bottom = %q (soft-land=%v legs=%v), want Descent with legs+soft-land", d.Name, d.CanSoftLand, d.LaunchSpriteHasLegs)
	}
	if a.Name != "Ascent" || a.Thrust <= 0 {
		t.Errorf("module top = %q (thrust=%.0f), want Ascent with its own engine", a.Name, a.Thrust)
	}

	// A normal part stays a single-stage module.
	one, ok := BuildModule(StageModuleSICID)
	if !ok || len(one) != 1 || one[0].Name != "S-IC" {
		t.Errorf("BuildModule(s-ic) = %d stages, want 1 (S-IC)", len(one))
	}
	if _, ok := BuildModule("not-a-real-part"); ok {
		t.Error("BuildModule accepted an unknown id")
	}
}

// TestApolloCSMLMCompositeModule — v0.14 / ADR 0011. The "csm-lm" pick
// expands to the post-transposition stack [SM, CM, Descent, Ascent]
// bottom-first (SM the firing core), and ModuleNosePayloadTop reports 2
// so the spawn path docks the LM (top 2) as a nose payload. The module
// is offered in the configurator; its split sub-stages are not.
func TestApolloCSMLMCompositeModule(t *testing.T) {
	stages, ok := BuildModule(StageModuleApolloCSMLMID)
	if !ok || len(stages) != 4 {
		t.Fatalf("BuildModule(csm-lm) = (%d stages, ok=%v), want 4", len(stages), ok)
	}
	wantNames := []string{"SM", "CM", "Descent", "Ascent"}
	for i, want := range wantNames {
		if stages[i].Name != want {
			t.Errorf("stage[%d] = %q, want %q (bottom-first SM core + LM on top)", i, stages[i].Name, want)
		}
	}
	if stages[0].Thrust <= 0 {
		t.Errorf("SM (Stages[0]) thrust = %.0f, want > 0 (it is the firing core)", stages[0].Thrust)
	}
	if top := ModuleNosePayloadTop(StageModuleApolloCSMLMID); top != 2 {
		t.Errorf("ModuleNosePayloadTop(csm-lm) = %d, want 2 (the LM rides on the nose)", top)
	}
	// Non-composite modules carry no nose payload.
	if top := ModuleNosePayloadTop(StageModuleLanderID); top != 0 {
		t.Errorf("ModuleNosePayloadTop(lander) = %d, want 0 (linear pick)", top)
	}

	// The composite is offered as a single pick; its split halves are not
	// separate configurator entries.
	offered := false
	for _, id := range StageCatalogOrder {
		switch id {
		case StageModuleApolloCSMLMID:
			offered = true
		case StageModuleServiceModuleID, StageModuleCommandModuleID:
			t.Errorf("StageCatalogOrder exposes %q separately; the csm-lm module should bundle it", id)
		}
	}
	if !offered {
		t.Error("StageCatalogOrder does not offer the csm-lm composite pick")
	}
}

// TestApolloStackShape — the multi-tier loadout: 7 stages bottom-first
// [S-IC, S-II, S-IVB, Descent, Ascent, SM, CM] (v0.12 ADR 0009 split the
// fused CSM into a propulsive Service Module + a passive Command Module),
// lift-off TWR > 1 at sea-level g with the full payload. SM+CM dry mass
// equals the pre-split CSM dry, so the split is mass-neutral and TWR is
// unchanged. The DecouplePlan [1,1,1,2] drops the three Saturn stages one
// at a time, then releases the LM (Descent + Ascent) as a single 2-stage
// craft — so the canonical manual flip (drop LM, slew, dock) keeps the
// lander intact; the one-shot transpose key (D) is the alternative that
// reorders the LM to a docked nose payload (ADR 0009).
func TestApolloStackShape(t *testing.T) {
	l, ok := Loadouts[LoadoutApolloStackID]
	if !ok {
		t.Fatal("Apollo-Stack loadout missing")
	}
	wantNames := []string{"S-IC", "S-II", "S-IVB", "Descent", "Ascent", "SM", "CM"}
	if len(l.Stages) != len(wantNames) {
		t.Fatalf("Apollo-Stack: %d stages, want %d", len(l.Stages), len(wantNames))
	}
	for i, n := range wantNames {
		if l.Stages[i].Name != n {
			t.Errorf("stage %d: name %q, want %q", i, l.Stages[i].Name, n)
		}
	}
	wantPlan := []int{1, 1, 1, 2}
	if len(l.DecouplePlan) != len(wantPlan) {
		t.Fatalf("Apollo-Stack DecouplePlan = %v, want %v", l.DecouplePlan, wantPlan)
	}
	for i, g := range wantPlan {
		if l.DecouplePlan[i] != g {
			t.Errorf("DecouplePlan[%d] = %d, want %d", i, l.DecouplePlan[i], g)
		}
	}
	// Stage-by-name lookups for the property assertions below.
	byName := map[string]Stage{}
	for _, s := range l.Stages {
		byName[s.Name] = s
	}
	// SM: the propulsive Service Module — SPS engine, trimmed SPS fuel,
	// no parachute (the CM carries the chute, not the SM).
	sm := byName["SM"]
	if sm.Thrust != 91000 || sm.Isp != 314 {
		t.Errorf("SM engine: Thrust=%.0f Isp=%.0f, want 91000/314", sm.Thrust, sm.Isp)
	}
	if sm.FuelMass != 16000 {
		t.Errorf("SM SPS fuel = %.0f, want 16000 (ADR 0009 trim)", sm.FuelMass)
	}
	if sm.HasParachute {
		t.Error("SM must not carry a parachute (only the CM does)")
	}
	if sm.LaunchSpriteWidthPx < 2 {
		t.Errorf("SM LaunchSpriteWidthPx = %d, want >= 2 (engine-bell render)", sm.LaunchSpriteWidthPx)
	}
	// CM: the passive Command Module — engineless, parachute recovery.
	cm := byName["CM"]
	if cm.Thrust != 0 || cm.FuelMass != 0 {
		t.Errorf("CM should be engineless: Thrust=%.0f Fuel=%.0f", cm.Thrust, cm.FuelMass)
	}
	if !cm.HasParachute {
		t.Error("CM must carry a parachute (ADR 0008 recovery model)")
	}
	if cm.CanSoftLand {
		t.Error("CM has no engine landing route — CanSoftLand must be false")
	}
	// Locked LM trim (ADR 0009 table).
	if d := byName["Descent"]; d.FuelMass != 6310 {
		t.Errorf("Descent fuel = %.0f, want 6310 (ADR 0009 trim)", d.FuelMass)
	}
	if a := byName["Ascent"]; a.FuelMass != 1269 {
		t.Errorf("Ascent fuel = %.0f, want 1269 (ADR 0009 trim)", a.FuelMass)
	}
	totalMass := SumDryMass(l.Stages) + SumFuelMass(l.Stages)
	twr := l.Stages[0].Thrust / (totalMass * g0)
	if twr <= 1.0 {
		t.Errorf("Apollo-Stack lift-off TWR = %.3f, want > 1", twr)
	}
	// Catalog parity: shared parts must match the loadout's tuning so
	// a configurator-built S-IVB flies like the Apollo-Stack S-IVB.
	sivb, _ := BuildStage(StageModuleSIVBID)
	if sivb.Thrust != l.Stages[2].Thrust || sivb.Isp != l.Stages[2].Isp ||
		sivb.DryMass != l.Stages[2].DryMass || sivb.FuelCapacity != l.Stages[2].FuelMass {
		t.Errorf("catalog S-IVB diverges from Apollo-Stack S-IVB tuning")
	}
}

// TestLanderStageDeltaVBudgets — v0.12 Slice 2 regression. The 2-stage
// Lander must carry enough propellant to actually land and return: the
// descent stage fires the full powered descent hauling the ascent as
// payload, so its descent-burn Δv (rocket equation over the whole
// stack) must clear a lunar descent; the ascent stage's Δv must clear
// a lunar-orbit return. The original split (descent fuel 6000) gave
// only ~2.1 km/s and ran dry mid-landing — this pins the rebalance so
// a future tweak can't silently starve the descent again.
func TestLanderStageDeltaVBudgets(t *testing.T) {
	l := LookupLoadout(LoadoutLanderID)
	if len(l.Stages) != 2 {
		t.Fatalf("Lander should be 2-stage, got %d", len(l.Stages))
	}
	descent, ascent := l.Stages[0], l.Stages[1]

	// Full-stack mass before/after the descent burn.
	m0 := SumDryMass(l.Stages) + SumFuelMass(l.Stages)
	m1 := m0 - descent.FuelMass // descent fuel spent
	descentDV := descent.Isp * g0 * math.Log(m0/m1)
	// Ascent stage alone, after the descent stage is shed.
	ascentDV := ascent.Isp * g0 * math.Log((ascent.DryMass+ascent.FuelMass)/ascent.DryMass)

	// Lunar descent from low orbit needs ~2.0 km/s + gravity/hover
	// losses; require comfortable margin. Lunar ascent-to-orbit ~1.9 km/s.
	const minDescentDV = 2600.0
	const minAscentDV = 2000.0
	if descentDV < minDescentDV {
		t.Errorf("descent-burn Δv = %.0f m/s, want ≥ %.0f (would run dry mid-landing)", descentDV, minDescentDV)
	}
	if ascentDV < minAscentDV {
		t.Errorf("ascent Δv = %.0f m/s, want ≥ %.0f (can't reach lunar orbit)", ascentDV, minAscentDV)
	}
}

// stackDeltaV returns the ideal (rocket-equation) Δv of a bottom-first
// stage list flown as a single drop-stage chain. Delegates to the
// production StackStats so the loadout-budget tests and the VAB readout
// can never drift apart on the Δv convention (dry + main fuel only; RCS
// monoprop ignored; engineless / fuelless stages contribute mass but no Δv).
func stackDeltaV(stages []Stage) float64 {
	return StackStats(stages).TotalDV
}

// TestKernStackShape — ADR 0014 Slice C/D. The Kern Stack is the one
// scale-matched vehicle for Lumen: a simplified 4-stage Apollo analog
// [Boost, Transfer, Lander, Pod] bottom-first, DecouplePlan [1,1,1]
// (drop each lower stage one at a time; the parachute Pod is the
// surviving core), tagged bodies.ScaleStrippedBack so the spawn-form
// hint flags it as best-for-Lumen. Lift-off TWR > 1 on Earth-like Kern
// surface gravity.
func TestKernStackShape(t *testing.T) {
	l, ok := Loadouts[LoadoutKernStackID]
	if !ok {
		t.Fatal("Kern-Stack loadout missing")
	}
	if l.Scale() != bodies.ScaleStrippedBack {
		t.Errorf("Kern Stack Scale() = %q, want %q (Lumen-matched)", l.Scale(), bodies.ScaleStrippedBack)
	}
	wantNames := []string{"Boost", "Transfer", "Lander", "Pod"}
	if len(l.Stages) != len(wantNames) {
		t.Fatalf("Kern Stack: %d stages, want %d", len(l.Stages), len(wantNames))
	}
	for i, n := range wantNames {
		if l.Stages[i].Name != n {
			t.Errorf("stage %d: name %q, want %q", i, l.Stages[i].Name, n)
		}
	}
	wantPlan := []int{1, 1, 1}
	if len(l.DecouplePlan) != len(wantPlan) {
		t.Fatalf("Kern Stack DecouplePlan = %v, want %v", l.DecouplePlan, wantPlan)
	}
	for i, g := range wantPlan {
		if l.DecouplePlan[i] != g {
			t.Errorf("DecouplePlan[%d] = %d, want %d", i, l.DecouplePlan[i], g)
		}
	}
	byName := map[string]Stage{}
	for _, s := range l.Stages {
		byName[s.Name] = s
	}
	// The Lander touches down (engine soft-land) and the Pod recovers
	// under chute — the two halves of "landing-and-return".
	if lander := byName["Lander"]; !lander.CanSoftLand {
		t.Error("Lander must soft-land (it is the descent/return engine)")
	}
	if pod := byName["Pod"]; !pod.HasParachute {
		t.Error("Pod must carry a parachute (engineless re-entry recovery)")
	}
	if pod := byName["Pod"]; pod.Thrust != 0 || pod.FuelMass != 0 {
		t.Errorf("Pod should be engineless: Thrust=%.0f Fuel=%.0f", pod.Thrust, pod.FuelMass)
	}
	// Lift-off TWR in a healthy launch band against Kern's Earth-like
	// surface gravity (g0). Retuned to ≈1.70 after a playtest found the
	// original TWR-1.18 climb glacial on a Kerbin-class world; guard a
	// floor of 1.4 (KSP-typical brisk liftoff) so a future mass/thrust
	// tweak can't silently drop it back to sluggish, and a ceiling of 2.0
	// so it doesn't become needlessly thrust-heavy (wasted engine mass).
	totalMass := SumDryMass(l.Stages) + SumFuelMass(l.Stages)
	twr := l.Stages[0].Thrust / (totalMass * g0)
	if twr < 1.4 || twr > 2.0 {
		t.Errorf("Kern Stack lift-off TWR = %.3f, want 1.4–2.0 (brisk pad climb)", twr)
	}
}

// TestKernStackDeltaVBudget — ADR 0014 sizes the Kern Stack to a ~6 km/s
// Cursor-landing-and-return budget (Lumen ~3.4 km/s to orbit + transfer,
// capture, descent and return on the stripped-back scale). Pin the total
// ideal Δv so a future mass/Isp tweak can't silently strand the mission.
func TestKernStackDeltaVBudget(t *testing.T) {
	l := LookupLoadout(LoadoutKernStackID)
	dv := stackDeltaV(l.Stages)
	const wantDV = 6000.0
	const tol = 400.0 // "~6 km/s"
	if math.Abs(dv-wantDV) > tol {
		t.Errorf("Kern Stack total Δv = %.0f m/s, want %.0f ± %.0f (Cursor land-and-return)", dv, wantDV, tol)
	}
}

// TestNewFromStages — empty slice → nil; a real stack derives the
// craft identity from the top (core) stage, sums mass via
// SyncFields, and carries an empty LoadoutID (custom, not a
// catalog archetype).
func TestNewFromStages(t *testing.T) {
	if NewFromStages(nil) != nil {
		t.Error("NewFromStages(nil) should be nil (empty stack not spawnable)")
	}
	sic, _ := BuildStage(StageModuleSICID)
	csm, _ := BuildStage(StageModuleCSMID)
	c := NewFromStages([]Stage{sic, csm})
	if c == nil {
		t.Fatal("NewFromStages returned nil for a non-empty stack")
	}
	if c.LoadoutID != "" {
		t.Errorf("custom craft LoadoutID = %q, want empty", c.LoadoutID)
	}
	if c.Name != "CSM" || c.Glyph != csm.Glyph {
		t.Errorf("identity should come from core stage: Name=%q Glyph=%q", c.Name, c.Glyph)
	}
	want := SumDryMass(c.Stages) + SumFuelMass(c.Stages) + SumMonopropMass(c.Stages)
	if c.TotalMass() != want {
		t.Errorf("TotalMass = %.0f, want %.0f (summed via SyncFields)", c.TotalMass(), want)
	}
	// Defensive: NewFromStages must copy, not alias, the input slice.
	c.Stages[0].FuelMass = 0
	if sic.FuelMass == 0 {
		t.Error("NewFromStages aliased the caller's stage slice")
	}
}

// ADR 0067 decision 9 / S5: the LM-derived stages carry the LM's RCS figures,
// 890 N on the lit stage and 287 kg of monoprop in total across the pair,
// with no change to the published dry mass; Kern and Socket keep the
// dry-mass scaling. Both build paths (loadout and picker module) agree.
func TestLMDerivedStagesCarryLMRCS(t *testing.T) {
	const wantN, wantKg = 890.0, 287.0
	check := func(what string, d, a Stage) {
		t.Helper()
		if d.RCSThrust != wantN || a.RCSThrust != wantN {
			t.Errorf("%s: RCS thrust %.0f / %.0f N, want %.0f", what, d.RCSThrust, a.RCSThrust, wantN)
		}
		if got := d.MonopropMass + a.MonopropMass; math.Abs(got-wantKg) > 0.05 {
			t.Errorf("%s: monoprop %.2f kg across the pair, want %.0f", what, got, wantKg)
		}
		if d.MonopropCap != d.MonopropMass || a.MonopropCap != a.MonopropMass {
			t.Errorf("%s: tanks not full", what)
		}
		if d.DryMass != 2500 || a.DryMass != 1200 {
			t.Errorf("%s: dry mass %.0f / %.0f, want 2500 / 1200 (zero added)", what, d.DryMass, a.DryMass)
		}
	}
	for _, id := range []string{LoadoutLanderID, "Lander-Crewed"} {
		l := Loadouts[id]
		check(id, l.Stages[0], l.Stages[1])
	}
	l := Loadouts[LoadoutApolloStackID]
	check(LoadoutApolloStackID, l.Stages[3], l.Stages[4])
	l = Loadouts["Apollo-TLI"]
	check("Apollo-TLI", l.Stages[1], l.Stages[2])
	m, _ := BuildModule(StageModuleLanderID)
	check("lander module", m[0], m[1])
	m, _ = BuildModule(StageModuleApolloCSMLMID)
	check("csm-lm module", m[2], m[3])

	// Kern: scaling unchanged.
	for _, st := range Loadouts[LoadoutKernStackID].Stages {
		_, _, thr, _ := DefaultRCSLoadout(st.DryMass)
		if st.RCSThrust != thr {
			t.Errorf("Kern %s: RCS thrust %.1f, want the scaled %.1f", st.Name, st.RCSThrust, thr)
		}
	}
}
