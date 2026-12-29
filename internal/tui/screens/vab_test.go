package screens

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// S3 / ADR 0029 §5 — the VAB screen model. These drive the model operations
// directly (what HandleKey maps onto) so the editor logic is tested without
// the render or the App.

func testVABComps() map[string]spacecraft.Component {
	return map[string]spacecraft.Component{
		"eng":   {ID: "eng", Name: "Big Engine", Kind: spacecraft.ComponentEngine, DryMassKg: 500, ThrustN: 200_000, IspS: 300, FuelType: spacecraft.FuelTypeKerolox},
		"eng2":  {ID: "eng2", Name: "Vac Engine", Kind: spacecraft.ComponentEngine, DryMassKg: 400, ThrustN: 50_000, IspS: 320, FuelType: spacecraft.FuelTypeKerolox},
		"tank":  {ID: "tank", Name: "Big Tank", Kind: spacecraft.ComponentTank, DryMassKg: 100, FuelCapacityKg: 9000, FuelType: spacecraft.FuelTypeKerolox},
		"tank2": {ID: "tank2", Name: "Vac Tank", Kind: spacecraft.ComponentTank, DryMassKg: 50, FuelCapacityKg: 4500, FuelType: spacecraft.FuelTypeKerolox},
		"core":  {ID: "core", Name: "Crew Pod", Kind: spacecraft.ComponentCommandCore, DryMassKg: 400, CommandSource: spacecraft.CommandCrewed},
		"hydro": {ID: "hydro", Name: "H2 Tank", Kind: spacecraft.ComponentTank, DryMassKg: 100, FuelCapacityKg: 2000, FuelType: spacecraft.FuelTypeHydrolox},
	}
}

// TestVABAddComponentUpdatesStats — adding a tank to a stage raises its
// Δv (more propellant).
func TestVABAddComponentUpdatesStats(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	v.addComponentToCurrent("tank")
	dv1 := v.Stats().StageDV[0]
	if dv1 <= 0 {
		t.Fatalf("StageDV[0] = %g, want > 0 after engine+tank", dv1)
	}
	v.addComponentToCurrent("tank2") // second same-chemistry tank
	dv2 := v.Stats().StageDV[0]
	if dv2 <= dv1 {
		t.Errorf("adding a tank did not raise Δv: %g → %g", dv1, dv2)
	}
}

// TestVABAddStageUpdatesTotals — a second stage raises total Δv and mass.
func TestVABAddStageUpdatesTotals(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	v.addComponentToCurrent("tank")
	one := v.Stats()
	v.newStage()
	v.addComponentToCurrent("eng2")
	v.addComponentToCurrent("tank2")
	two := v.Stats()
	if two.TotalDV <= one.TotalDV {
		t.Errorf("second stage did not raise total Δv: %g → %g", one.TotalDV, two.TotalDV)
	}
	if two.TotalMass <= one.TotalMass {
		t.Errorf("second stage did not raise total mass: %g → %g", one.TotalMass, two.TotalMass)
	}
}

// TestVABDeltaVHandWorked — the per-stage Δv from the aggregated stack
// matches the rocket equation, and TWR is consistent with total mass.
func TestVABDeltaVHandWorked(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")  // 500 dry, 200 kN, Isp 300
	v.addComponentToCurrent("tank") // +100 dry, +9000 fuel
	st := v.resolvedStages()[0]
	// Aggregated: dry 600, fuel 9000, thrust 200 kN, Isp 300.
	m0 := st.DryMass + st.FuelMass // 9600
	m1 := st.DryMass               // 600
	wantDV := 300 * 9.80665 * math.Log(m0/m1)
	if got := v.Stats().StageDV[0]; math.Abs(got-wantDV) > 1e-3 {
		t.Errorf("StageDV[0] = %g, want %g (rocket eq over the aggregated stage)", got, wantDV)
	}
	stats := v.Stats()
	wantTWR := st.Thrust / (stats.TotalMass * 9.80665)
	if math.Abs(stats.LiftoffTWR-wantTWR) > 1e-9 {
		t.Errorf("LiftoffTWR = %g, want %g (consistent with total mass)", stats.LiftoffTWR, wantTWR)
	}
}

// TestVABSeamCyclingPlan — toggling dock seams produces the expected
// top-down NosePayloadPlan (the N-seam generalization that closes ADR 0028
// §8).
func TestVABSeamCyclingPlan(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("tank") // fill the auto-seeded stage 0
	for i := 0; i < 2; i++ {        // two more single-component stages
		v.newStage()
		v.addComponentToCurrent("tank")
	}
	if len(v.stages) != 3 {
		t.Fatalf("stages = %d, want 3", len(v.stages))
	}
	if v.nosePayloadPlan() != nil {
		t.Errorf("no seams ⇒ plan should be nil, got %v", v.nosePayloadPlan())
	}
	v.stageIdx = 2
	v.toggleDockSeam() // seam below the top stage → top 1 stage is a payload
	if got := v.nosePayloadPlan(); !reflect.DeepEqual(got, []int{1}) {
		t.Errorf("one top seam ⇒ plan %v, want [1]", got)
	}
	v.stageIdx = 1
	v.toggleDockSeam() // second seam → two single-stage payloads
	if got := v.nosePayloadPlan(); !reflect.DeepEqual(got, []int{1, 1}) {
		t.Errorf("two seams ⇒ plan %v, want [1 1]", got)
	}
}

// TestVABMixedChemistryRejected — adding a second fuel chemistry to a stage
// is rejected in the model (not just the view); the component is not added
// and a flash explains why.
func TestVABMixedChemistryRejected(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")   // kerolox
	v.addComponentToCurrent("hydro") // hydrolox — must be rejected
	if n := len(v.stages[0].components); n != 1 {
		t.Errorf("mixed-chemistry component was added: stage has %d components, want 1", n)
	}
	if v.flash == "" {
		t.Error("mixed-chemistry add should set a flash explaining the reject")
	}
}

// TestVABCatalogPartAsStage — adding a catalog-part palette item appends an
// opaque atomic stage that resolves to the catalog part's stats.
func TestVABCatalogPartAsStage(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(map[string]spacecraft.Component{}) // empty comps ⇒ palette is catalog parts only
	if len(v.palette) == 0 {
		t.Fatal("palette empty — expected single-stage catalog parts")
	}
	// Reset auto-seeds one empty composed stage; adding a catalog part reuses
	// that empty stage in place rather than orphaning it as a phantom, so the
	// result is exactly one atomic catalog stage.
	v.addSelected()
	if len(v.stages) != 1 || !v.stages[0].isCatalog() {
		t.Fatalf("expected one atomic catalog stage, got %d (catalog=%v)", len(v.stages), len(v.stages) == 1 && v.stages[0].isCatalog())
	}
	if v.resolveStage(v.stages[0]).DryMass <= 0 {
		t.Error("catalog stage resolved to zero dry mass")
	}
}

// TestVABSaveLoadRoundTrip — saving a design through the store and loading it
// back reconstructs an equivalent design (the screen's serialization ↔
// rebuild fidelity).
func TestVABSaveLoadRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	v.addComponentToCurrent("tank")
	v.addComponentToCurrent("core")
	v.newStage()
	v.addComponentToCurrent("eng2")
	v.addComponentToCurrent("tank2")
	v.stageIdx = 1
	v.toggleDockSeam() // a nose-payload seam to exercise plan round-trip
	v.name = "Test Hopper"

	before := v.toDesign()
	if err := spacecraft.SaveDesign(before); err != nil {
		t.Fatalf("SaveDesign: %v", err)
	}

	// Wipe and reload through the screen's load path.
	v.Reset(testVABComps())
	v.refreshDesigns()
	if len(v.designs) != 1 {
		t.Fatalf("designs after save = %d, want 1", len(v.designs))
	}
	v.loadDesign(v.designs[0])
	after := v.toDesign()

	if !reflect.DeepEqual(before, after) {
		t.Errorf("save/load round-trip drift:\n before %+v\n  after %+v", before, after)
	}
	if v.nosePayloadPlan() == nil {
		t.Error("dock seam lost across save/load")
	}
}

// TestVABEmptyStageRoundTrip — an empty composed stage (added with [n], no
// components) survives save/load as a composed stage, not a bogus catalog
// reference (the discriminator is design-local presence, not component count).
func TestVABEmptyStageRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	v.addComponentToCurrent("tank")
	v.newStage() // an empty composed stage on top
	v.name = "Has Empty"
	if err := spacecraft.SaveDesign(v.toDesign()); err != nil {
		t.Fatalf("SaveDesign: %v", err)
	}
	v.Reset(testVABComps())
	v.refreshDesigns()
	if len(v.designs) != 1 {
		t.Fatalf("designs = %d, want 1", len(v.designs))
	}
	v.loadDesign(v.designs[0])
	if len(v.stages) != 2 {
		t.Fatalf("reloaded stages = %d, want 2", len(v.stages))
	}
	if v.stages[1].isCatalog() {
		t.Error("empty composed stage round-tripped into a catalog reference")
	}
}

// TestVABDecouplePlanRoundTrip — the decouple-fuse flags survive a
// derive→apply round-trip.
func TestVABDecouplePlanRoundTrip(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	for i := 0; i < 4; i++ {
		v.newStage()
		v.addComponentToCurrent("tank")
	}
	v.stageIdx = 1
	v.toggleDecoupleFuse() // stages 0+1 drop together
	plan := fusePlanOf(v.stages)
	if plan == nil {
		t.Fatal("fusePlanOf nil after fusing a boundary")
	}
	v.applyDecouplePlan(plan)
	if got := fusePlanOf(v.stages); !reflect.DeepEqual(got, plan) {
		t.Errorf("decouple plan round-trip: %v → %v", plan, got)
	}
}

// TestVABWarnings — soft validation flags the common pitfalls.
func TestVABWarnings(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.stages = nil // a truly-empty stack (Reset auto-seeds one stage)
	if w := v.Warnings(); len(w) != 1 {
		t.Errorf("empty stack warnings = %v, want one (empty)", w)
	}
	v.addComponentToCurrent("tank") // tank only: no engine, no command
	w := v.Warnings()
	joined := ""
	for _, s := range w {
		joined += s + "\n"
	}
	if !contains(joined, "no engine") || !contains(joined, "no command source") {
		t.Errorf("warnings = %v, want no-engine + no-command", w)
	}
}

// TestVABRenderSmoke — every mode renders without panicking and surfaces the
// expected anchors (stats line, palette, footer).
func TestVABRenderSmoke(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	v.addComponentToCurrent("tank")
	v.addComponentToCurrent("core")
	build := v.Render(100, 40)
	for _, want := range []string{"Vehicle, top to bottom", "Σ Δv", "Parts", "Inspect", "[a] add"} {
		if !contains(build, want) {
			t.Errorf("build render missing %q", want)
		}
	}
	v.mode = vabModeNaming
	if v.TitleScreen() != "Save design" {
		t.Errorf("naming TitleScreen = %q", v.TitleScreen())
	}
	v.mode = vabModeLoad
	if v.TitleScreen() != "Load design" {
		t.Errorf("load TitleScreen = %q", v.TitleScreen())
	}
}

func contains(s, sub string) bool { return len(s) >= len(sub) && (indexOf(s, sub) >= 0) }
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// Saving under a name another design has asks first (capitals and
// punctuation ignored); saving the design you have open does not.
func TestVABSaveOverAnotherDesignAsks(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := NewVAB(Theme{})
	save := func(name string) {
		v.handleBuildKey("s")
		v.name = name
		v.handleNamingKey("enter")
	}
	parts := func() int {
		v.refreshDesigns()
		if len(v.designs) != 1 {
			t.Fatalf("%d designs, want 1", len(v.designs))
		}
		return len(v.designs[0].Loadout.Parts)
	}
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	save("Test One")
	v.newStage()
	v.addComponentToCurrent("eng2")
	if save("Test One"); v.ActiveCard() != nil || parts() != 2 {
		t.Fatalf("saving the open design again: card %v, %d stages", v.ActiveCard() != nil, parts())
	}
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	save("test one")
	if v.ActiveCard() == nil || parts() != 2 {
		t.Fatalf("another design's name: card %v, %d stages on disk", v.ActiveCard() != nil, parts())
	}
	if v.handleNamingKey("enter"); v.ActiveCard() != nil || parts() != 2 || v.mode != vabModeNaming {
		t.Fatal("enter on the card did not keep the other design and the name box")
	}
	v.handleNamingKey("enter")
	if v.handleNamingKey("y"); parts() != 1 || v.mode != vabModeBuild {
		t.Error("y did not replace it")
	}
}

// Leaving the VAB or opening another design asks once when it would lose
// edits, and not when there is nothing to lose.
func TestVABAsksBeforeLosingEdits(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := NewVAB(Theme{})
	fresh := func(edit func()) {
		v.Reset(testVABComps())
		edit()
	}
	add := func() { v.addComponentToCurrent("eng") }
	save := func() {
		v.HandleKey("s")
		v.name = "Kept"
		v.HandleKey("enter")
	}
	for name, edit := range map[string]func(){
		"empty":         func() {},
		"saved":         func() { add(); save() },
		"put back":      func() { add(); save(); v.newStage(); v.removeStageAt(1) },
		"opened":        func() { v.HandleKey("o"); v.HandleKey("enter") },
		"stripped bare": func() { add(); save(); v.removeStageAt(0) },
		"count up and down": func() {
			add()
			v.addComponentToCurrent("tank")
			save()
			v.stages[0].components = []string{"tank", "eng"} // what + then - on the engine leaves
		},
		"saved whole as subassembly": func() {
			add()
			v.stageIdx = 0
			v.HandleKey("S")
			v.subName = "Block"
			v.HandleKey("enter")
		},
	} {
		if name == "opened" {
			fresh(func() { add(); save() })
		}
		fresh(edit)
		if act := v.HandleKey("esc"); act != VABActionCancel || v.ActiveCard() != nil {
			t.Errorf("%s: esc asked (card %v) or did not leave", name, v.ActiveCard() != nil)
		}
		_ = spacecraft.DeleteDesign("kept")
		_ = spacecraft.DeleteSubassembly("block")
	}

	fresh(func() { add(); save(); v.newStage(); add() })
	edited := v.stackKey()
	for _, out := range []string{"enter", "n", "esc"} { // the card opens on the way out
		if act := v.HandleKey("esc"); act != VABActionNone || v.ActiveCard() == nil {
			t.Fatal("esc with unsaved edits did not ask")
		}
		if act := v.HandleKey(out); act != VABActionNone || v.ActiveCard() != nil || v.stackKey() != edited {
			t.Errorf("%s did not keep the edits", out)
		}
	}
	v.HandleKey("o")
	if v.HandleKey("enter"); v.ActiveCard() == nil || v.stackKey() != edited {
		t.Fatal("opening a design over unsaved edits did not ask")
	}
	if v.HandleKey("n"); v.mode != vabModeLoad || v.stackKey() != edited {
		t.Error("n did not go back to the list with the edits kept")
	}
	v.HandleKey("enter")
	if v.HandleKey("y"); v.ActiveCard() != nil || v.stackKey() == edited || v.Unsaved() || v.name != "Kept" {
		t.Error("y did not open the design")
	}
	v.newStage()
	add()
	v.HandleKey("esc")
	if act := v.HandleKey("y"); act != VABActionCancel || v.ActiveCard() != nil {
		t.Error("y did not leave")
	}
}

// Edits the last save does not hold still ask: a part of the vehicle saved as a
// subassembly, and an open design deleted from under the screen.
func TestVABAsksWhenNoFileHoldsTheVehicle(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := NewVAB(Theme{})
	build := func() {
		v.Reset(testVABComps())
		v.addComponentToCurrent("eng")
		v.newStage()
		v.addComponentToCurrent("eng2")
	}
	build()
	v.stageIdx = 1
	v.HandleKey("S")
	v.subName = "Top"
	if v.HandleKey("enter"); !v.Unsaved() {
		t.Error("saving the top stage as a subassembly counted as saving the vehicle")
	}
	build()
	v.HandleKey("s")
	v.name = "Gone"
	if v.HandleKey("enter"); v.Unsaved() {
		t.Fatal("setup: the save did not count")
	}
	for _, k := range []string{"o", "x", "y"} {
		v.HandleKey(k)
	}
	if len(v.designs) != 0 || !v.Unsaved() {
		t.Errorf("%d designs, Unsaved %v after deleting the open design", len(v.designs), v.Unsaved())
	}
}

// Which design is open follows the `o` list, and a file the list can't read is
// still not replaced without asking.
func TestVABReplaceAskFollowsTheOpenDesignAndTheFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := NewVAB(Theme{})
	save := func(key, name string) bool { // reports whether it asked, and backs out
		v.HandleKey(key)
		v.name, v.subName = name, name
		v.HandleKey("enter")
		asked := v.ActiveCard() != nil
		if asked {
			v.HandleKey("n")
			v.HandleKey("esc")
		}
		return asked
	}
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	save("s", "Mine")
	v.Reset(testVABComps())
	v.HandleKey("o")
	v.HandleKey("enter")
	if v.name != "Mine" || save("s", "Mine") {
		t.Error("saving the design opened from the list asked")
	}
	v.HandleKey("o")
	v.loadIdx = 1 // the first built-in
	if v.HandleKey("enter"); v.openID != "" || !save("s", "Mine") {
		t.Error("a built-in opened after a design saved over it without asking")
	}
	for key, dir := range map[string]string{"s": spacecraft.DesignsDir(), "S": spacecraft.SubassembliesDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !save(key, "Broken") {
			t.Errorf("%s replaced a file the list can't read without asking", key)
		}
	}
}

// The wheel holds still under the open card, or y would open another row.
func TestVABWheelHoldsUnderTheOpenCard(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.addComponentToCurrent("eng")
	v.HandleKey("o")
	v.HandleKey("enter")
	if v.ActiveCard() == nil {
		t.Fatal("setup: no card")
	}
	if v.Wheel(1); v.loadIdx != 0 {
		t.Error("the wheel moved the list under the card")
	}
}
