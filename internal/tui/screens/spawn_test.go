package screens

import (
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// The vessel list offers [/] find on its key line, and no system lines (Jason,
// 2026-12-14), whether filtered to the system or showing all.
func TestSpawnListOffersFind(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	for _, all := range []bool{false, true} {
		if all {
			s.HandleKey("f")
		}
		out := stripANSI(s.Render(DesignWidth, DesignHeight))
		if !strings.Contains(out, "[/] find") {
			t.Errorf("show all %v: no [/] find on the key line:\n%s", all, out)
		}
		for _, gone := range []string{"this system ", "km/s to orbit", "hidden", "showing all systems"} {
			if strings.Contains(out, gone) {
				t.Errorf("show all %v: the list still says %q", all, gone)
			}
		}
	}
}

// The Body row steps from a planet to its own moons before the next planet, in
// every system, and loses no body; the system's own list keeps its order.
func TestSpawnBodyRowPutsMoonsAfterTheirPlanet(t *testing.T) {
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	ids := func(bs []bodies.CelestialBody) string {
		var out []string
		for _, b := range bs {
			out = append(out, b.ID)
		}
		return strings.Join(out, " ")
	}
	for _, sys := range systems {
		before := ids(sys.Bodies)
		s := NewSpawnCraft(Theme{})
		s.Reset(sys.Bodies, "earth", nil, "", sys.Name, nil)
		if len(s.parentBodies) != len(sys.Bodies) || ids(sys.Bodies) != before {
			t.Errorf("%s: %d bodies on the row, want %d, the system's list unchanged", sys.Name, len(s.parentBodies), len(sys.Bodies))
		}
		planet := ""
		for _, b := range s.parentBodies {
			if b.ParentID == "" {
				planet = b.ID
			} else if b.ParentID != planet {
				t.Errorf("%s: %s comes after %s, want it after %s", sys.Name, b.ID, planet, b.ParentID)
			}
		}
		if sys.Name == "Sol" {
			if got := s.parentBodies[s.parentIdx].ID; got != "earth" {
				t.Errorf("the row opens on %q, want earth", got)
			}
			if got := ids(s.parentBodies[3:8]); got != "earth moon mars phobos deimos" {
				t.Errorf("Sol from Earth on: %q", got)
			}
		}
	}
	// A moon whose planet the list lacks stays, at the end.
	if got := ids(moonsAfterPlanets([]bodies.CelestialBody{{ID: "x", ParentID: "gone"}, {ID: "a"}, {ID: "b"}, {ID: "m", ParentID: "a"}})); got != "a m b x" {
		t.Errorf("orphan moon: %q, want %q", got, "a m b x")
	}
}

// selectCustom walks step 1 to the "Custom…" row.
func selectCustom(s *SpawnCraft) {
	s.step = stepVessel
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

// The stack builder is Custom's own step: a catalog vessel never shows it.
func TestSpawnStackStepOnlyForCustom(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	s.HandleKey("enter")
	if s.step != stepWhere {
		t.Fatalf("enter on a catalog vessel: step %v, want where", s.step)
	}
	s.HandleKey("esc")
	selectCustom(s)
	s.HandleKey("enter")
	if s.step != stepStack {
		t.Fatalf("enter on Custom: step %v, want the stack", s.step)
	}
}

// An empty stack cannot go on; a built one goes to step 3, and esc walks back
// with the stack kept.
func TestSpawnCustomStepsForwardAndBack(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	selectCustom(s)
	s.HandleKey("enter")
	if a := s.HandleKey("enter"); a != SpawnActionEmptyStack || s.step != stepStack {
		t.Fatalf("enter on an empty stack: %v step %v", a, s.step)
	}
	s.HandleKey("a")
	s.HandleKey("enter")
	if s.step != stepWhere || !strings.Contains(stripANSI(s.Render(DesignWidth, DesignHeight)), "step 3 of 3") {
		t.Fatalf("a built stack did not reach step 3 (step %v)", s.step)
	}
	if out := stripANSI(s.Render(DesignWidth, DesignHeight)); !strings.Contains(out, "[esc] back to the stack") {
		t.Errorf("step 3's key line does not say esc goes to the stack:\n%s", out)
	}
	s.HandleKey("esc")
	if s.step != stepStack || len(s.customStages) != 1 {
		t.Fatalf("esc from step 3: step %v stages %d", s.step, len(s.customStages))
	}
	s.HandleKey("esc")
	if s.step != stepVessel || !s.IsCustomSelected() {
		t.Fatalf("esc from the stack: step %v", s.step)
	}
	if a := s.HandleKey("esc"); a != SpawnActionCancel {
		t.Fatalf("esc on step 1: %v", a)
	}
}

// TestSpawnStackAddRemove — on the STACK field, ←/→ moves the part
// picker, [a] appends the picked part on top, [x] removes the top.
func TestSpawnStackAddRemove(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	selectCustom(s)
	s.step = stepStack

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
	// Add/remove are inert off the stack step (no global collision).
	s.step = stepVessel
	s.HandleKey("x")
	if len(s.SelectedCustomStages()) != 1 {
		t.Error("[x] mutated the stack while off the stack step")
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
	if !strings.Contains(s.Render(80, 200), "Mun Hopper") {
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
	s.step = stepStack

	pickPart(s, spacecraft.StageModuleApolloCSMLMID)
	s.HandleKey("a")

	if got := len(s.SelectedCustomStages()); got != 4 {
		t.Fatalf("CSM+LM pick added %d stages, want 4", got)
	}
	plan := s.SelectedNosePayloadPlan()
	if len(plan) != 1 || plan[0] != 2 {
		t.Errorf("SelectedNosePayloadPlan = %v, want [2] (the LM as nose payload)", plan)
	}
	if !strings.Contains(s.Render(80, 200), "dock seam") {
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
	s.step = stepStack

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

	if strings.Contains(s.Render(80, 200), "Build the stack") {
		t.Error("STACK editor rendered for a non-custom loadout")
	}
	selectCustom(s)
	out := s.Render(80, 200)
	if !strings.Contains(out, "Custom…") {
		t.Error("Custom row missing from CRAFT TYPE list")
	}
	s.HandleKey("enter")
	out = s.Render(80, 200)
	if !strings.Contains(out, "Build the stack") {
		t.Error("STACK editor not rendered when Custom selected")
	}
	s.step = stepStack
	s.HandleKey("a")
	picked := s.SelectedCustomStages()[0].Name
	if !strings.Contains(s.Render(80, 200), picked) {
		t.Errorf("rendered stack does not list the added part %q", picked)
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
	out := s.Render(120, 200)
	for _, want := range []string{"2 parts, missing from catalog", "1 part, missing from catalog"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q", want)
		}
	}
}

// ↑/↓ and k/j walk the vessel list on step 1 and the rows on step 2, where the
// vessel no longer moves.
func TestSpawnUpDownWalkTheVesselList(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	for _, k := range [][2]string{{"down", "up"}, {"j", "k"}} {
		s.HandleKey(k[0])
		if s.loadoutIdx != 1 {
			t.Errorf("%s: vessel %d, want 1", k[0], s.loadoutIdx)
		}
		s.HandleKey(k[1])
		if s.loadoutIdx != 0 {
			t.Errorf("%s: vessel %d, want 0", k[1], s.loadoutIdx)
		}
	}
	s.HandleKey("enter")
	first := s.cursorRow(s.rows())
	for _, k := range [][2]string{{"down", "up"}, {"j", "k"}, {"tab", "shift+tab"}} {
		s.HandleKey(k[0])
		if got := s.cursorRow(s.rows()); got != first+1 || s.loadoutIdx != 0 {
			t.Errorf("%s on step 2: row %d vessel %d", k[0], got, s.loadoutIdx)
		}
		s.HandleKey(k[1])
		if got := s.cursorRow(s.rows()); got != first {
			t.Errorf("%s on step 2: row %d, want %d", k[1], got, first)
		}
	}
}

// The vessel list has the t card's find line (Jason, 2026-12-14): on VESSEL
// TYPE `/` opens it, typing narrows the list to names that contain the text
// and picks the first, ↑/↓ walk the matches only, enter keeps the pick and
// goes on, esc clears it with the pick kept.
func TestSpawnSlashFindsAVessel(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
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
	if a := s.HandleKey("enter"); a != SpawnActionNone || s.CapturingText() || s.step != stepWhere || s.SelectedLoadoutID() != picked {
		t.Errorf("enter in find: action %v, capturing %v, step %v; want step 2 with the pick, no spawn", a, s.CapturingText(), s.step)
	}
	s.HandleKey("esc")
	if out := s.Render(DesignWidth, DesignHeight); !strings.Contains(out, "Saturn V") || strings.Contains(out, "find:") {
		t.Error("back on step 1 the full list did not come back")
	}
	s.HandleKey("/")
	s.HandleKey("z")
	s.HandleKey("z")
	if a := s.HandleKey("enter"); a != SpawnActionNone || s.step != stepVessel {
		t.Errorf("enter with no match went on (step %v)", s.step)
	}
	s.HandleKey("esc")
	if s.CapturingText() || s.SelectedLoadoutID() != picked {
		t.Errorf("esc in find: capturing %v, pick %q; want the line closed and the pick kept", s.CapturingText(), s.SelectedLoadoutID())
	}
}
