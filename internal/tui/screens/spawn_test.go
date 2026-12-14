package screens

import (
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TestScaleHintNamesTheSystemFigure: scaleHint is the spawn list HEADER's
// system-level line (#504; it used to be appended to every row). Real
// reads ~9.4 km/s, stripped-back ~3.4 km/s, and an unset ScaleClass
// normalizes to real.
func TestScaleHintNamesTheSystemFigure(t *testing.T) {
	if got := scaleHint(bodies.ScaleReal); !strings.Contains(got, "9.4 km/s") {
		t.Errorf("real hint: %q", got)
	}
	if got := scaleHint(bodies.ScaleStrippedBack); !strings.Contains(got, "3.4 km/s") {
		t.Errorf("stripped-back hint: %q", got)
	}
	if got := scaleHint(""); !strings.Contains(got, "9.4 km/s") || strings.Contains(got, "stripped-back") {
		t.Errorf("unset ScaleClass should read real-scale: %q", got)
	}
}

// selectCustom cycles the CRAFT TYPE field to the synthetic
// "Custom…" row (one past the last catalog loadout).
func selectCustom(s *SpawnCraft) {
	s.fieldIdx = 0
	for !s.IsCustomSelected() {
		s.HandleKey("right")
	}
}

// TestSpawnCustomEntryReachableAndEmpty — cycling past every catalog
// loadout lands on the Custom entry; before any part is added the
// stack is empty (the one confirm state the caller must reject) and
// SelectedLoadoutID is blank so the spawn path takes the custom
// branch.
func TestSpawnCustomEntryReachableAndEmpty(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	selectCustom(s)

	if !s.IsCustomSelected() {
		t.Fatal("could not reach the Custom entry by cycling CRAFT TYPE")
	}
	if s.SelectedLoadoutID() != "" {
		t.Errorf("Custom SelectedLoadoutID = %q, want empty", s.SelectedLoadoutID())
	}
	if !s.CustomStackEmpty() {
		t.Error("fresh Custom selection should report an empty stack")
	}
	if s.SelectedCustomStages() != nil {
		t.Error("empty custom stack should yield nil stages")
	}
	// Cycling forward once more wraps back to the first real loadout — which,
	// under ADR 0031 grouping, is the first row in grouped display order
	// (orderedLoadoutIDs[0]), not LoadoutOrder[0].
	s.HandleKey("right")
	if s.IsCustomSelected() {
		t.Error("Custom should wrap back to a real loadout")
	}
	if want := s.orderedLoadoutIDs()[0]; s.SelectedLoadoutID() != want {
		t.Errorf("after wrap, loadout = %q, want %q (grouped order)",
			s.SelectedLoadoutID(), want)
	}
}

// TestSpawnStackFieldReachableOnlyInCustom — the STACK field (Tab
// stop 5) must be unreachable for catalog loadouts and reachable
// only once Custom is selected.
func TestSpawnStackFieldReachableOnlyInCustom(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)

	// Non-custom: Tab through a full cycle never lands on stackFieldIdx.
	for i := 0; i < 12; i++ {
		s.HandleKey("tab")
		if s.fieldIdx == stackFieldIdx {
			t.Fatalf("STACK field reached on a non-custom loadout (fieldIdx=%d)", s.fieldIdx)
		}
	}

	selectCustom(s)
	seen := false
	for i := 0; i < 12; i++ {
		s.HandleKey("tab")
		if s.fieldIdx == stackFieldIdx {
			seen = true
			break
		}
	}
	if !seen {
		t.Error("STACK field never reached while Custom selected")
	}

	// Leaving Custom while parked on STACK must not strand the cursor.
	s.fieldIdx = stackFieldIdx
	s.loadoutIdx = 0 // off Custom
	s.HandleKey("tab")
	if s.fieldIdx == stackFieldIdx {
		t.Error("cursor stranded on STACK after leaving Custom")
	}
}

// TestSpawnTabFromCustomReachesStackFirst — the STACK editor renders
// directly below CRAFT TYPE, so Tab from the Custom craft-type must land
// on STACK next (not skip past it to POSITION). Shift+Tab back returns to
// CRAFT TYPE, and Tab onward from STACK continues to POSITION (field 1).
func TestSpawnTabFromCustomReachesStackFirst(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	selectCustom(s)

	if s.fieldIdx != 0 {
		t.Fatalf("after selecting Custom, focus should be on CRAFT TYPE (0), got %d", s.fieldIdx)
	}
	s.HandleKey("tab")
	if s.fieldIdx != stackFieldIdx {
		t.Errorf("Tab from Custom CRAFT TYPE = field %d, want STACK (%d)", s.fieldIdx, stackFieldIdx)
	}
	// Shift+Tab returns to CRAFT TYPE.
	s.HandleKey("shift+tab")
	if s.fieldIdx != 0 {
		t.Errorf("shift+Tab from STACK = field %d, want CRAFT TYPE (0)", s.fieldIdx)
	}
	// Tab past STACK continues to POSITION (field 1).
	s.HandleKey("tab") // → STACK
	s.HandleKey("tab") // → POSITION
	if s.fieldIdx != 1 {
		t.Errorf("Tab from STACK = field %d, want POSITION (1)", s.fieldIdx)
	}
}

// TestSpawnStackAddRemove — on the STACK field, ←/→ moves the part
// picker, [a] appends the picked part on top, [x] removes the top.
func TestSpawnStackAddRemove(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	selectCustom(s)
	s.fieldIdx = stackFieldIdx

	first := s.pickedPartID()
	s.HandleKey("a") // add first catalog part
	s.HandleKey("right")
	second := s.pickedPartID()
	if second == first {
		t.Fatal("part picker did not advance on right")
	}
	s.HandleKey("a") // add second part on top

	stack := s.SelectedCustomStages()
	if len(stack) != 2 {
		t.Fatalf("stack size = %d, want 2", len(stack))
	}
	wantBottom, _ := spacecraft.BuildStage(first)
	wantTop, _ := spacecraft.BuildStage(second)
	if stack[0].Name != wantBottom.Name {
		t.Errorf("bottom = %q, want %q (first added)", stack[0].Name, wantBottom.Name)
	}
	if stack[1].Name != wantTop.Name {
		t.Errorf("top = %q, want %q (added on top)", stack[1].Name, wantTop.Name)
	}

	s.HandleKey("x") // remove top
	if got := s.SelectedCustomStages(); len(got) != 1 || got[0].Name != wantBottom.Name {
		t.Errorf("after remove-top: %v, want single %q", got, wantBottom.Name)
	}
	// Add/remove are inert off the STACK field (no global collision).
	s.fieldIdx = 0
	s.HandleKey("x")
	if len(s.SelectedCustomStages()) != 1 {
		t.Error("[x] mutated the stack while off the STACK field")
	}
}

// TestSpawnListsSavedDesigns — v0.24 / ADR 0029: saved designs appear as
// CRAFT TYPE rows after "Custom…"; cycling onto one reports it via
// SelectedDesignID (and clears SelectedLoadoutID), and the row renders.
func TestSpawnListsSavedDesigns(t *testing.T) {
	designs := []spacecraft.Design{
		{Loadout: spacecraft.LoadoutDef{ID: "mun-hopper", Name: "Mun Hopper", Parts: []spacecraft.PartRef{{PartID: "x"}}}},
	}
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", designs, "", "", nil)

	steps := 0
	for !s.IsDesignSelected() && steps < len(spacecraft.LoadoutOrder)+5 {
		s.HandleKey("right")
		steps++
	}
	if !s.IsDesignSelected() {
		t.Fatal("could not reach a saved-design row by cycling CRAFT TYPE")
	}
	if s.SelectedDesignID() != "mun-hopper" {
		t.Errorf("SelectedDesignID = %q, want mun-hopper", s.SelectedDesignID())
	}
	if s.SelectedLoadoutID() != "" {
		t.Errorf("a design row must blank SelectedLoadoutID, got %q", s.SelectedLoadoutID())
	}
	if !strings.Contains(s.Render(80, 0), "Mun Hopper") {
		t.Error("rendered CRAFT TYPE list does not show the saved design")
	}
}

// pickPart cycles the part-picker to the given catalog id (STACK field
// must be focused). Bounded so a missing id can't loop forever.
func pickPart(s *SpawnCraft, id string) {
	for i := 0; i < len(spacecraft.StageCatalogOrder)+1; i++ {
		if s.pickedPartID() == id {
			return
		}
		s.HandleKey("right")
	}
}

// TestSpawnDockSeamFromCSMLMModule — v0.14 / ADR 0011. Adding the
// composite "CSM+LM" pick drops the four Apollo stages AND pre-sets the
// Dock Seam, so SelectedNosePayloadPlan reports the LM (top 2) as a nose
// payload without the player marking it by hand.
func TestSpawnDockSeamFromCSMLMModule(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	selectCustom(s)
	s.fieldIdx = stackFieldIdx

	pickPart(s, spacecraft.StageModuleApolloCSMLMID)
	s.HandleKey("a")

	if got := len(s.SelectedCustomStages()); got != 4 {
		t.Fatalf("CSM+LM pick added %d stages, want 4", got)
	}
	plan := s.SelectedNosePayloadPlan()
	if len(plan) != 1 || plan[0] != 2 {
		t.Errorf("SelectedNosePayloadPlan = %v, want [2] (the LM as nose payload)", plan)
	}
	if !strings.Contains(s.Render(80, 0), "dock seam") {
		t.Error("rendered stack does not show the dock seam divider")
	}
}

// TestSpawnDockSeamCycleAndClamp — [d] cycles the Dock Seam over a
// general custom stack, and removing stages clamps it so the core keeps
// at least one stage. v0.14 / ADR 0011.
func TestSpawnDockSeamCycleAndClamp(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	selectCustom(s)
	s.fieldIdx = stackFieldIdx

	// Two single-stage parts → no seam yet.
	first := s.pickedPartID()
	s.HandleKey("a")
	s.HandleKey("right")
	if s.pickedPartID() == first {
		t.Fatal("part picker did not advance")
	}
	s.HandleKey("a")
	if s.SelectedNosePayloadPlan() != nil {
		t.Errorf("fresh 2-stack has a seam %v, want none", s.SelectedNosePayloadPlan())
	}

	// [d] marks the top stage as a nose payload; again wraps back to none.
	s.HandleKey("d")
	if plan := s.SelectedNosePayloadPlan(); len(plan) != 1 || plan[0] != 1 {
		t.Errorf("after one [d]: plan = %v, want [1]", plan)
	}
	s.HandleKey("d")
	if s.SelectedNosePayloadPlan() != nil {
		t.Errorf("after wrap [d]: plan = %v, want none", s.SelectedNosePayloadPlan())
	}

	// Set the seam to 1, then remove a stage so only 1 remains — the seam
	// must clamp to 0 (a 1-stage stack can't have a nose payload).
	s.HandleKey("d") // seam = 1 (of 2)
	s.HandleKey("x") // remove top → 1 stage left
	if s.SelectedNosePayloadPlan() != nil {
		t.Errorf("seam survived shrinking to a 1-stage stack: %v", s.SelectedNosePayloadPlan())
	}
}

// TestSpawnRenderShowsStackEditor — the STACK block appears only
// for Custom and reflects added parts.
func TestSpawnRenderShowsStackEditor(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)

	if strings.Contains(s.Render(80, 0), "STACK (bottom → top)") {
		t.Error("STACK editor rendered for a non-custom loadout")
	}
	selectCustom(s)
	out := s.Render(80, 0)
	if !strings.Contains(out, "Custom…") {
		t.Error("Custom row missing from CRAFT TYPE list")
	}
	if !strings.Contains(out, "STACK (bottom → top)") {
		t.Error("STACK editor not rendered when Custom selected")
	}
	s.fieldIdx = stackFieldIdx
	s.HandleKey("a")
	picked := s.SelectedCustomStages()[0].Name
	if !strings.Contains(s.Render(80, 0), picked) {
		t.Errorf("rendered stack does not list the added part %q", picked)
	}
}

// TestSpawnRowsDropSystemDvSuffixHeaderCarriesIt (#504): the system's
// Δv-to-orbit is a property of the system, so it appears once in the list
// header and never at the end of each vessel row.
func TestSpawnRowsDropSystemDvSuffixHeaderCarriesIt(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, bodies.ScaleReal, "", nil)
	out := s.Render(140, 60)
	if n := strings.Count(out, "km/s to orbit"); n != 1 {
		t.Fatalf("want the Δv-to-orbit figure exactly once (header), got %d\n%s", n, out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "km/s to orbit") && strings.Contains(line, "Isp") {
			t.Errorf("vessel row still carries the system figure: %q", line)
		}
	}
}

// TestSpawnSavedDesignRowCarriesMassAndThrust (#504): a saved-design row
// reads like a catalog row: dry/fuel mass and thrust @ Isp.
func TestSpawnSavedDesignRowCarriesMassAndThrust(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", []spacecraft.Design{
		{Loadout: spacecraft.LoadoutDef{ID: "d1", Name: "Probe Hopper", Parts: []spacecraft.PartRef{{PartID: "x"}}}},
	}, bodies.ScaleReal, "", nil)
	// Unresolvable design parts yield no stages; inject resolved ones.
	s.designStages = [][]spacecraft.Stage{{{DryMass: 500, FuelMass: 1500, Thrust: 20000, Isp: 300}}}
	for !s.IsDesignSelected() {
		s.HandleKey("right")
	}
	out := s.Render(140, 60)
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Probe Hopper") {
			for _, want := range []string{"dry 500 kg", "fuel 1.500 t", "20kN @ Isp 300s"} {
				if !strings.Contains(line, want) {
					t.Errorf("design row missing %q: %q", want, line)
				}
			}
			return
		}
	}
	t.Fatalf("design row not rendered\n%s", out)
}

// R4 #8: a saved design whose parts no longer resolve says why it has no
// stats, rather than a bare "N parts".
func TestSpawnUnresolvableDesignSaysWhy(t *testing.T) {
	designs := []spacecraft.Design{
		{Loadout: spacecraft.LoadoutDef{ID: "ghost", Name: "Ghost Ship", Parts: []spacecraft.PartRef{{PartID: "gone-a"}, {PartID: "gone-b"}}}},
		{Loadout: spacecraft.LoadoutDef{ID: "ghost1", Name: "Ghost One", Parts: []spacecraft.PartRef{{PartID: "gone-a"}}}},
	}
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", designs, "", "", nil)
	out := s.Render(120, 0)
	for _, want := range []string{"2 parts, missing from catalog", "1 part, missing from catalog"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q", want)
		}
	}
}

// On VESSEL TYPE ↑/↓ walk the vessel list, as it reads top to bottom, and
// the legend says so; tab still moves to the next field. On the stacked
// fields to the right ↑/↓ still step field to field (Jason, 2026-12-14).
func TestSpawnUpDownWalkTheVesselList(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	if s.fieldIdx != 0 || s.loadoutIdx != 0 {
		t.Fatalf("form opens on field %d, vessel %d; want VESSEL TYPE, the first vessel", s.fieldIdx, s.loadoutIdx)
	}
	s.HandleKey("down")
	if s.fieldIdx != 0 || s.loadoutIdx != 1 {
		t.Errorf("down on VESSEL TYPE: field %d, vessel %d; want field 0, vessel 1", s.fieldIdx, s.loadoutIdx)
	}
	s.HandleKey("up")
	if s.fieldIdx != 0 || s.loadoutIdx != 0 {
		t.Errorf("up on VESSEL TYPE: field %d, vessel %d; want field 0, vessel 0", s.fieldIdx, s.loadoutIdx)
	}
	if !strings.Contains(s.legend(), "[↑/↓] vessel") {
		t.Errorf("legend on VESSEL TYPE = %q, want it to name [↑/↓] vessel", s.legend())
	}
	s.HandleKey("tab")
	next := s.fieldIdx
	if next == 0 {
		t.Fatal("tab stayed on VESSEL TYPE")
	}
	if strings.Contains(s.legend(), "[↑/↓] vessel") {
		t.Errorf("legend off VESSEL TYPE = %q still offers [↑/↓] vessel", s.legend())
	}
	s.HandleKey("down")
	if s.fieldIdx == next || s.loadoutIdx != 0 {
		t.Errorf("down off VESSEL TYPE: field %d (was %d), vessel %d; want the next field, vessel unchanged", s.fieldIdx, next, s.loadoutIdx)
	}
	s.HandleKey("up")
	if s.fieldIdx != next {
		t.Errorf("up: field %d, want back on %d", s.fieldIdx, next)
	}
}

// The vessel list has the t card's find line (Jason, 2026-12-14): on VESSEL
// TYPE `/` opens it, typing narrows the list to names that contain the text
// and picks the first, ↑/↓ walk the matches only, enter keeps the pick and
// closes the line, esc clears it with the pick kept. The legend says [/] find.
func TestSpawnSlashFindsAVessel(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	if !strings.Contains(s.legend(), "[/] find") {
		t.Errorf("legend on VESSEL TYPE = %q, want [/] find", s.legend())
	}
	s.HandleKey("/")
	if !s.CapturingText() {
		t.Fatal("/ on VESSEL TYPE did not open the find line")
	}
	for _, r := range "heavy" {
		s.HandleKey(string(r))
	}
	out := s.Render(DesignWidth, DesignHeight)
	if got := s.SelectedLoadoutID(); !strings.Contains(strings.ToLower(spacecraft.Loadouts[got].Name), "heavy") {
		t.Errorf("typed heavy: picked %q", spacecraft.Loadouts[got].Name)
	}
	if !strings.Contains(out, "find: heavy▏") || strings.Contains(out, "Saturn V") || !strings.Contains(out, "Falcon Heavy") {
		t.Errorf("typed heavy: the list is not narrowed to Falcon Heavy rows:\n%s", out)
	}
	first := s.SelectedLoadoutID()
	s.HandleKey("down")
	if got := s.SelectedLoadoutID(); got == first || !strings.Contains(strings.ToLower(spacecraft.Loadouts[got].Name), "heavy") {
		t.Errorf("down in find: picked %q, want the next heavy match", spacecraft.Loadouts[got].Name)
	}
	picked := s.SelectedLoadoutID()
	if a := s.HandleKey("enter"); a != SpawnActionNone || s.CapturingText() || s.SelectedLoadoutID() != picked {
		t.Errorf("enter in find: action %v, capturing %v, pick %q; want no spawn, line closed, pick kept", a, s.CapturingText(), s.SelectedLoadoutID())
	}
	if out := s.Render(DesignWidth, DesignHeight); !strings.Contains(out, "Saturn V") {
		t.Error("after enter the full list did not come back")
	}
	s.HandleKey("/")
	s.HandleKey("z")
	s.HandleKey("esc")
	if s.CapturingText() || s.SelectedLoadoutID() != picked {
		t.Errorf("esc in find: capturing %v, pick %q; want the line closed and the pick kept", s.CapturingText(), s.SelectedLoadoutID())
	}
	s.HandleKey("tab")
	s.HandleKey("/")
	if s.CapturingText() {
		t.Error("/ off VESSEL TYPE opened a find line")
	}
}
