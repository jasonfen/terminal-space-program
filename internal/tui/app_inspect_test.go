package tui

import (
	"fmt"
	"math"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
	"github.com/jasonfen/terminal-space-program/internal/tui/screens"
)

// Inspect's App half (ADR 0041 §3 / #346): the key that steps it, the Enter
// that commits it into the Target slot, and the Esc that leaves — plus the
// two contracts it must NOT break (Esc still opens the menu when nothing is
// inspected, and the body Cursor is untouched).

// inspectApp builds an app whose orbit view has rendered at least once, so
// the inspectable set exists — Inspect steps through what the map DREW, so
// there is nothing to step through before the first frame.
func inspectApp(t *testing.T) *App {
	t.Helper()
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	a.View()
	return a
}

func pressRune(a *App, r rune) {
	a.Update(keytest.Runes([]rune{r}))
}

// TestInspectKeyIsFreeElsewhereInTheKeymap pins the key choice: `j` must
// not collide with any other binding, or one press would fire two verbs.
func TestInspectKeyIsFreeElsewhereInTheKeymap(t *testing.T) {
	keys := DefaultKeymap()
	if got := keys.Inspect.Keys(); len(got) != 1 || got[0] != "j" {
		t.Fatalf("Inspect.Keys() = %v, want exactly [\"j\"]", got)
	}
	if got := keys.InspectCommit.Keys(); len(got) != 1 || got[0] != "enter" {
		t.Fatalf("InspectCommit.Keys() = %v, want exactly [\"enter\"]", got)
	}

	a := inspectApp(t)
	// `j` must reach Inspect and nothing else: no screen change, no focus
	// or target mutation, no vessel switch.
	before := struct {
		active   screenID
		focus    sim.Focus
		target   sim.Target
		craftIdx int
	}{a.active, a.world.Focus, a.world.Target, a.world.ActiveCraftIdx}

	pressRune(a, 'j')
	if a.active != before.active {
		t.Errorf("[j] changed screen: %v -> %v", before.active, a.active)
	}
	if a.world.Focus != before.focus {
		t.Errorf("[j] moved Focus: %+v -> %+v", before.focus, a.world.Focus)
	}
	if a.world.Target != before.target {
		t.Errorf("[j] moved Target: %+v -> %+v", before.target, a.world.Target)
	}
	if a.world.ActiveCraftIdx != before.craftIdx {
		t.Errorf("[j] switched the active vessel: %d -> %d", before.craftIdx, a.world.ActiveCraftIdx)
	}
	if !a.orbitView.Inspecting() {
		t.Error("[j] did not start Inspect")
	}
}

// TestEscExitsInspectWithoutOpeningTheMenu: Esc's first job while a
// highlight is up is to put the map back. Falling into the save/load modal
// instead would be a jarring non-sequitur right after asking a question.
func TestEscExitsInspectWithoutOpeningTheMenu(t *testing.T) {
	a := inspectApp(t)
	pressRune(a, 'j')
	if !a.orbitView.Inspecting() {
		t.Skip("nothing inspectable in the default world frame")
	}
	orbit := a.active

	a.Update(keytest.Code(tea.KeyEscape))
	if a.orbitView.Inspecting() {
		t.Error("esc did not exit Inspect")
	}
	if a.active != orbit {
		t.Errorf("esc while inspecting left the orbit screen (now %v) — it should only clear the highlight", a.active)
	}

	// With nothing inspected, Esc keeps its existing meaning.
	a.Update(keytest.Code(tea.KeyEscape))
	if a.active == orbit {
		t.Error("esc with nothing inspected no longer opens the menu")
	}
}

// TestEnterCommitsInspectedBodyAsTarget is the hover→commit contract
// generalised: what the highlight is on becomes the Target, the highlight
// comes down, and the body Cursor follows so the planners (H / I / P) and
// the map agree about which body was chosen.
func TestEnterCommitsInspectedBodyAsTarget(t *testing.T) {
	a := inspectApp(t)
	a.world.Focus = sim.Focus{Kind: sim.FocusSystem}
	a.View()

	// Step until a targetable body is under the highlight.
	found := false
	for i := 0; i < 64 && !found; i++ {
		pressRune(a, 'j')
		if !a.orbitView.Inspecting() {
			break
		}
		ref, targetable, ok := a.orbitView.InspectedRef()
		found = ok && targetable && ref.Kind == screens.InspectBody
	}
	if !found {
		t.Skip("no targetable body inspectable in the default system view")
	}
	ref, _, _ := a.orbitView.InspectedRef()

	a.Update(keytest.Code(tea.KeyEnter))

	if a.world.Target.Kind != sim.TargetBody {
		t.Fatalf("Target.Kind after commit = %v, want TargetBody", a.world.Target.Kind)
	}
	got := a.world.System().Bodies[a.world.Target.BodyIdx].ID
	if got != ref.BodyID {
		t.Errorf("committed target body = %q, want the inspected %q", got, ref.BodyID)
	}
	if a.selectedBody != a.world.Target.BodyIdx {
		t.Errorf("body Cursor at %d after commit, want %d — Cursor and Target disagree",
			a.selectedBody, a.world.Target.BodyIdx)
	}
	if a.orbitView.Inspecting() {
		t.Error("committing did not exit Inspect")
	}
}

// TestEnterCommitsInspectedVesselAsTarget: the generalisation past bodies
// is the whole point of Inspect, so a sister vessel must commit the same
// way — through the existing per-craft Target binding.
func TestEnterCommitsInspectedVesselAsTarget(t *testing.T) {
	a := inspectApp(t)
	active := a.world.ActiveCraft()
	if active == nil {
		t.Skip("no active vessel in the default world")
	}
	sister := *active
	sister.Name = "Sister"
	sister.ID = 0
	sister.State.R = active.State.R.Add(orbital.Vec3{X: 20_000})
	a.world.Crafts = append(a.world.Crafts, &sister)
	a.world.EnsureCraftIDs()
	a.world.Focus = sim.Focus{Kind: sim.FocusCraft}
	a.View()

	found := false
	for i := 0; i < 64 && !found; i++ {
		pressRune(a, 'j')
		if !a.orbitView.Inspecting() {
			break
		}
		ref, targetable, ok := a.orbitView.InspectedRef()
		found = ok && targetable && ref.Kind == screens.InspectVessel && ref.CraftID == sister.ID
	}
	if !found {
		t.Skip("the sister vessel did not render into the inspectable set")
	}

	a.Update(keytest.Code(tea.KeyEnter))
	if a.world.Target.Kind != sim.TargetCraft || a.world.Target.CraftID != sister.ID {
		t.Errorf("Target after commit = %+v, want the sister vessel (id %d)", a.world.Target, sister.ID)
	}
	if a.orbitView.Inspecting() {
		t.Error("committing a vessel did not exit Inspect")
	}
}

// TestEnterOnOwnVesselIsANoOpThatSaysSo: a vessel can't be its own target,
// so Enter refuses — visibly. A silent refusal reads as a broken key, and
// the refusal must not clear the Target the player already had.
func TestEnterOnOwnVesselIsANoOpThatSaysSo(t *testing.T) {
	a := inspectApp(t)
	active := a.world.ActiveCraft()
	if active == nil {
		t.Skip("no active vessel in the default world")
	}
	a.world.Focus = sim.Focus{Kind: sim.FocusCraft}
	a.world.SetTargetBody(1)
	before := a.world.Target
	a.View()

	found := false
	for i := 0; i < 64 && !found; i++ {
		pressRune(a, 'j')
		if !a.orbitView.Inspecting() {
			break
		}
		ref, _, ok := a.orbitView.InspectedRef()
		found = ok && ref.Kind == screens.InspectVessel && ref.CraftID == active.ID
	}
	if !found {
		t.Skip("the active vessel did not render into the inspectable set")
	}

	a.statusMsg = ""
	a.Update(keytest.Code(tea.KeyEnter))

	if a.world.Target != before {
		t.Errorf("Enter on your own vessel changed the Target: %+v -> %+v", before, a.world.Target)
	}
	if !a.orbitView.Inspecting() {
		t.Error("a refused commit exited Inspect — a no-op should leave the highlight where it was")
	}
	if a.statusMsg == "" {
		t.Error("a refused commit said nothing — a silent no-op reads as a broken key")
	}
}

// TestEnterIsInertWhenNothingIsInspected: the commit binding is gated on
// Inspect being up, so Enter stays a free key on the orbit screen.
func TestEnterIsInertWhenNothingIsInspected(t *testing.T) {
	a := inspectApp(t)
	if a.orbitView.Inspecting() {
		t.Fatal("Inspect is up before any [j] press")
	}
	before := struct {
		active screenID
		target sim.Target
	}{a.active, a.world.Target}

	a.Update(keytest.Code(tea.KeyEnter))
	if a.active != before.active {
		t.Errorf("enter with nothing inspected changed screen: %v -> %v", before.active, a.active)
	}
	if a.world.Target != before.target {
		t.Errorf("enter with nothing inspected moved the Target: %+v -> %+v", before.target, a.world.Target)
	}
}

// TestBodyClickStillMovesTheCursorAndAlsoInspects: Inspect is additive on
// the mouse. A body click keeps its existing meaning (move the body Cursor)
// AND now answers what it is — the two are the same act, not competing ones.
func TestBodyClickStillMovesTheCursorAndAlsoInspects(t *testing.T) {
	a := inspectApp(t)
	a.world.Focus = sim.Focus{Kind: sim.FocusSystem}
	a.View()

	col, row, bodyID, ok := findBodyCell(a)
	if !ok {
		t.Skip("no body disk on the canvas to click")
	}
	a.selectedBody = -1
	a.Update(tea.MouseMsg{X: col, Y: row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})

	if a.selectedBody < 0 || a.world.System().Bodies[a.selectedBody].ID != bodyID {
		t.Errorf("clicking body %q did not move the body Cursor onto it (cursor at %d)", bodyID, a.selectedBody)
	}
	ref, _, inspecting := a.orbitView.InspectedRef()
	if !inspecting || ref.Kind != screens.InspectBody || ref.BodyID != bodyID {
		t.Errorf("clicking body %q did not inspect it (got %+v, inspecting=%v)", bodyID, ref, inspecting)
	}
}

// TestClickingAnotherVesselsOrbitLineInspectsInsteadOfPlanting is the
// behaviour ADR 0041 §3 adds to the mouse: an orbit-line pixel used to fall
// through to "stage a burn at the nearest point on YOUR orbit", which is
// both wrong and destructive when the line belongs to someone else. Now it
// answers whose line it is and stops there.
func TestClickingAnotherVesselsOrbitLineInspectsInsteadOfPlanting(t *testing.T) {
	// Both a roomy terminal and the supported floor: the two ellipses land
	// on far fewer cells at the floor size, so the cell the fixture picks
	// there is a tighter constraint on the click router than the wide case
	// — and the floor is where two lines are most likely to share one.
	// scale is the sister's orbit scale: at the floor size the default 1.6
	// leaves no untied cell on the sister's line, 2.5 does (probed).
	for _, size := range []struct {
		w, h  int
		scale float64
	}{
		{200, 60, sisterScale},
		{screens.MinTerminalWidth, screens.MinTerminalHeight, 2.5},
	} {
		t.Run(fmt.Sprintf("%dx%d", size.w, size.h), func(t *testing.T) {
			clickSistersOrbitLine(t, size.w, size.h, size.scale)
		})
	}
}

func clickSistersOrbitLine(t *testing.T, width, height int, scale float64) {
	t.Helper()
	a, sister := sisterAppScaled(t, width, height, scale)
	want := screens.InspectRef{Kind: screens.InspectVessel, CraftID: sister.ID}
	col, row, ok := findOwnerCell(a, want.OwnerKey())
	if !ok {
		t.Fatal("the sister vessel's orbit line did not land on the canvas")
	}

	nodesBefore := len(a.world.ActiveCraft().Nodes)
	orbit := a.active
	a.Update(tea.MouseMsg{X: col, Y: row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})

	ref, _, inspecting := a.orbitView.InspectedRef()
	if !inspecting || ref != want {
		t.Errorf("clicking the sister's orbit line inspected %+v (inspecting=%v), want %+v", ref, inspecting, want)
	}
	if a.active != orbit {
		t.Errorf("clicking another vessel's orbit line left the map for %v — it should not open the planner", a.active)
	}
	if n := len(a.world.ActiveCraft().Nodes); n != nodesBefore {
		t.Errorf("clicking another vessel's orbit line planted a node (%d -> %d)", nodesBefore, n)
	}
}

// sisterApp is the two-vessels-on-the-map fixture: the default world plus
// a copy of the active vessel on a clearly larger orbit, framed and
// rendered at the requested terminal size so the canvas has both ellipses
// on it. Returns the app and the sister (whose ID is assigned by
// EnsureCraftIDs, so read it back off the pointer, never assume 2).
func sisterApp(t *testing.T, width, height int) (*App, *spacecraft.Spacecraft) {
	t.Helper()
	return sisterAppScaled(t, width, height, sisterScale)
}

// sisterScale is the default ratio of the sister's orbit to the active
// vessel's.
const sisterScale = 1.6

// sisterAppScaled is sisterApp with the sister's orbit scale chosen, for
// the tests that need a particular overlap geometry.
func sisterAppScaled(t *testing.T, width, height int, scale float64) (*App, *spacecraft.Spacecraft) {
	t.Helper()
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	oldOpening(a)
	a.Update(tea.WindowSizeMsg{Width: width, Height: height})
	a.View()

	active := a.world.ActiveCraft()
	if active == nil {
		t.Skip("no active vessel in the default world")
	}
	sister := *active
	sister.Name = "Sister"
	sister.ID = 0
	sister.State.R = active.State.R.Scale(scale)
	sister.State.V = active.State.V.Scale(1 / scale)
	a.world.Crafts = append(a.world.Crafts, &sister)
	a.world.EnsureCraftIDs()
	a.world.Focus = sim.Focus{Kind: sim.FocusCraft}
	a.orbitView.ZoomOut()
	a.orbitView.ZoomOut()
	a.View()
	return a, &sister
}

// TestClickingTheSameOrbitCellAlwaysAnswersTheSame is the cross-platform
// regression for the flake this fixture shipped with: the sister's orbit
// line resolved through a randomized map iteration inside HitAt, so a cell
// where the two ellipses inked equally answered "the sister" on one call
// and "you" on the next — roughly a one-in-ten failure on arm64 AND
// amd64, which read as a commit- and platform-sensitive break because CI
// only ever draws one sample per push.
//
// Asserting stability rather than a specific owner keeps the test honest
// about geometry it does not control: which vessel wins any given cell is
// the renderer's business, but it must be the SAME answer every time.
func TestClickingTheSameOrbitCellAlwaysAnswersTheSame(t *testing.T) {
	a, sister := sisterApp(t, 200, 60)
	key := screens.InspectRef{Kind: screens.InspectVessel, CraftID: sister.ID}.OwnerKey()

	checked := 0
	for r := 2; r < a.height-1; r++ {
		for c := 1; c < a.width-1; c++ {
			first := a.orbitView.HitAt(c, r)
			if first.Owner == "" {
				continue
			}
			for i := 0; i < 25; i++ {
				got := a.orbitView.HitAt(c, r)
				if got.Owner != first.Owner || got.OwnerTied != first.OwnerTied {
					t.Fatalf("cell (%d,%d) resolved to %q (tied=%v) then %q (tied=%v) — the hit-test is not deterministic",
						c, r, first.Owner, first.OwnerTied, got.Owner, got.OwnerTied)
				}
			}
			checked++
		}
	}
	if checked == 0 {
		t.Skip("no owner-tagged cells on the canvas")
	}
	t.Logf("checked %d owner-tagged cells (sister key %q)", checked, key)
}

// TestClickingAnAmbiguousOrbitCellNeverOpensThePlanner: where your line
// and someone else's ink a cell equally, the click has no single right
// answer — but the two candidate answers cost very different things. The
// identity reading paints a chip; the own-line reading pauses the clock,
// swaps to the maneuver screen and stages a burn. ADR 0041 §3 makes
// Inspect identity ON DEMAND, so an ambiguous point-and-ask must never
// cash out as a mode change.
func TestClickingAnAmbiguousOrbitCellNeverOpensThePlanner(t *testing.T) {
	// 1.4 is a scale at which the two ellipses share a cell evenly at
	// 200x60 (probed: the default 1.6 has no tied cell).
	a, _ := sisterAppScaled(t, 200, 60, 1.4)

	// The tied cell must name the ACTIVE vessel as its owner: that is the
	// only reading that can cash out as planting a burn, so it is the one
	// the tie veto in app.go has to stop.
	own := screens.InspectRef{Kind: screens.InspectVessel, CraftID: a.world.ActiveCraft().ID}.OwnerKey()
	col, row, ok := findTiedOwnerCell(a, own)
	if !ok {
		t.Fatal("no cell is tied with the active vessel as its owner: the fixture no longer reaches the ambiguous case")
	}

	nodesBefore := len(a.world.ActiveCraft().Nodes)
	orbit := a.active
	a.Update(tea.MouseMsg{X: col, Y: row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})

	if a.active != orbit {
		t.Errorf("clicking an ambiguous orbit cell left the map for %v", a.active)
	}
	if n := len(a.world.ActiveCraft().Nodes); n != nodesBefore {
		t.Errorf("clicking an ambiguous orbit cell planted a node (%d -> %d)", nodesBefore, n)
	}
	if _, _, inspecting := a.orbitView.InspectedRef(); !inspecting {
		t.Error("clicking an ambiguous orbit cell inspected nothing — it should still answer with one of the two")
	}
}

// findTiedOwnerCell scans for an orbit-line cell whose owners split the
// pixel count evenly and whose tie-break landed on owner — the ambiguous
// case, deliberately sought here rather than avoided.
func findTiedOwnerCell(a *App, owner string) (col, row int, ok bool) {
	for r := 2; r < a.height-1; r++ {
		for c := 1; c < a.width-1; c++ {
			hit := a.orbitView.HitAt(c, r)
			if hit.OwnerTied && hit.Owner == owner && hit.BodyID == "" && !hit.IsVessel && hit.NodeIdx == 0 {
				return c, r, true
			}
		}
	}
	return 0, 0, false
}

// findOwnerCell scans the orbit canvas for a cell whose hit-test resolves
// to the given Inspect owner key, returning its SCREEN coordinates.
//
// Tied cells are skipped. The two ellipses in this fixture pass close
// enough to share a handful of cells one pixel each, and such a cell is
// not the subject of any test here — clicking one asks the tie-break a
// question, not the click router. Picking one by accident is what made
// this scan's first hit a coin toss: the caller would find a cell only
// while the wanted owner won the tie, then click it and get the other
// owner on the next roll.
func findOwnerCell(a *App, owner string) (col, row int, ok bool) {
	for r := 2; r < a.height-1; r++ {
		for c := 1; c < a.width-1; c++ {
			if _, onChip := a.orbitView.HitChip(c, r); onChip {
				continue // a chip box sits over this cell, the click would be its
			}
			hit := a.orbitView.HitAt(c, r)
			if hit.Owner == owner && !hit.OwnerTied &&
				hit.BodyID == "" && !hit.IsVessel && hit.NodeIdx == 0 {
				return c, r, true
			}
		}
	}
	return 0, 0, false
}

// findBodyCell scans the orbit canvas for a cell whose hit-test resolves to
// a body disk, returning its SCREEN coordinates (canvas content sits one
// col in and two rows down, behind the border and the title).
func findBodyCell(a *App) (col, row int, bodyID string, ok bool) {
	for r := 2; r < a.height-1; r++ {
		for c := 1; c < a.width-1; c++ {
			if hit := a.orbitView.HitAt(c, r); hit.BodyID != "" {
				return c, r, hit.BodyID, true
			}
		}
	}
	return 0, 0, "", false
}

// coOrbitApp is the zoomed-in fixture the review's finding-3 probe used:
// two vessels on the SAME circular orbit at opposite phase, camera locked
// on the active one and zoomed in far enough that the sister's own marker
// is off-canvas while the shared track still runs across the view.
//
// sisterApp (above) deliberately zooms OUT so both vessels stay on canvas.
// That is the easy half of the contract, and it is the half that was
// already covered — this is the half that was not, and it is also the more
// common way to be flying: close in on your own trajectory with the other
// vessel somewhere else in the orbit.
func coOrbitApp(t *testing.T, zoomSteps int) (*App, *spacecraft.Spacecraft) {
	t.Helper()
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	oldOpening(a)
	a.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	a.View()

	active := a.world.ActiveCraft()
	if active == nil {
		t.Skip("no active vessel in the default world")
	}
	sister := *active
	sister.Name = "Sister"
	sister.ID = 0
	// Opposite phase, on a slightly wider circle. Opposite phase is what
	// puts the sister itself off-canvas; the 15 % radius offset keeps the
	// two tracks DISTINCT curves, so "whose line is this?" has one right
	// answer per pixel rather than two coincident ellipses overwriting
	// each other.
	const wider = 1.15
	sister.State.R = active.State.R.Scale(-wider)
	sister.State.V = active.State.V.Scale(-1 / math.Sqrt(wider))
	a.world.Crafts = append(a.world.Crafts, &sister)
	a.world.EnsureCraftIDs()
	a.world.Focus = sim.Focus{Kind: sim.FocusCraft}
	a.View()
	for i := 0; i < zoomSteps; i++ {
		a.orbitView.ZoomIn()
	}
	a.View()
	return a, &sister
}

// TestClickingAnOffCanvasVesselsOrbitLineStillInspects is the review
// regression for finding 3.
//
// The App's "clicking someone else's track must not plant on yours" guard
// runs through InspectByOwner, which used to search only the `[j]` cycle
// set — and that set is gated on the ENTITY projecting on-canvas. Orbit
// lines are tagged regardless, so an on-canvas line belonging to an
// off-canvas vessel produced hit.Owner != "" with ownerHit == false: the
// click fell straight through to the stage-a-burn branch, pausing the
// clock and swapping to the maneuver screen, and no name chip ever
// appeared. Owner resolution now indexes what was DRAWN (drawnOwners), so
// both halves work: the line answers, and the planner stays shut.
func TestClickingAnOffCanvasVesselsOrbitLineStillInspects(t *testing.T) {
	a, sister := coOrbitApp(t, 6)
	sisterWorld := a.world.BodyPosition(sister.Primary).Add(sister.State.R)
	if a.orbitView.OnCanvas(sisterWorld) {
		t.Skip("the sister did not end up off-canvas at this zoom")
	}
	want := screens.InspectRef{Kind: screens.InspectVessel, CraftID: sister.ID}
	col, row, ok := findClickableOwnerCell(a, want.OwnerKey())
	if !ok {
		t.Skip("the sister's orbit line did not land on a clickable cell")
	}

	nodesBefore := len(a.world.ActiveCraft().Nodes)
	orbit := a.active
	pausedBefore := a.world.Clock.Paused
	a.Update(tea.MouseMsg{X: col, Y: row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})

	if a.active != orbit {
		t.Errorf("clicking an off-canvas vessel's orbit line left the map for %v", a.active)
	}
	if n := len(a.world.ActiveCraft().Nodes); n != nodesBefore {
		t.Errorf("clicking an off-canvas vessel's orbit line planted a node (%d -> %d)", nodesBefore, n)
	}
	if a.world.Clock.Paused != pausedBefore {
		t.Error("clicking an off-canvas vessel's orbit line paused the clock — it opened the planner")
	}
	ref, _, inspecting := a.orbitView.InspectedRef()
	if !inspecting || ref != want {
		t.Errorf("inspected %+v (inspecting=%v), want %+v — the click must still answer 'whose line is this?'", ref, inspecting, want)
	}
	if name := a.orbitView.InspectedName(); name != "Sister" {
		t.Errorf("InspectedName = %q, want %q — an answer with no name is no answer", name, "Sister")
	}
}

// TestOffCanvasInspectStillPaintsItsNameChip: resolving the owner is only
// half the answer. The entity is off-frame, so its chip anchor clamps to
// the edge nearest it rather than being suppressed — otherwise the player
// gets a flared line and no name, which is the question left hanging.
func TestOffCanvasInspectStillPaintsItsNameChip(t *testing.T) {
	a, sister := coOrbitApp(t, 6)
	sisterWorld := a.world.BodyPosition(sister.Primary).Add(sister.State.R)
	if a.orbitView.OnCanvas(sisterWorld) {
		t.Skip("the sister did not end up off-canvas at this zoom")
	}
	key := screens.InspectRef{Kind: screens.InspectVessel, CraftID: sister.ID}.OwnerKey()
	if _, ok := a.orbitView.InspectByOwner(key); !ok {
		t.Skip("the sister's track was not drawn this frame")
	}
	if !strings.Contains(a.View(), "Sister") {
		t.Error("the inspected off-canvas vessel's name chip never rendered")
	}
}

// TestOwnOrbitLineStillStagesABurnWhenZoomedIn: the other side of the same
// change. Clicking YOUR OWN track is a place, not an identity question, and
// it has always opened the planner there. That kept working before this fix
// only by accident — the owner failed to resolve, so the click fell through
// to the canvas branch. Now it resolves and is allowed through on purpose,
// so the behaviour has to be pinned rather than left to luck.
func TestOwnOrbitLineStillStagesABurnWhenZoomedIn(t *testing.T) {
	a, _ := coOrbitApp(t, 6)
	active := a.world.ActiveCraft()
	key := screens.InspectRef{Kind: screens.InspectVessel, CraftID: active.ID}.OwnerKey()
	col, row, ok := findClickableOwnerCell(a, key)
	if !ok {
		t.Skip("no unambiguous, click-reachable own-orbit cell on the canvas")
	}
	a.Update(tea.MouseMsg{X: col, Y: row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if a.active != screenManeuver {
		t.Errorf("clicking your own orbit line landed on %v, want the maneuver screen", a.active)
	}
}

// findClickableOwnerCell is findOwnerCell restricted to cells a click can
// actually reach: the chips and the navball composite OVER the canvas and
// swallow their own hits before the map ever sees them, so a cell hiding
// under one is not a test of the click router. The plain findOwnerCell is
// fine for the wide-terminal fixtures above, where the chips leave most of
// the map exposed; a zoomed-in fixture puts far more ink under the
// top-left stack, which is exactly where an unfiltered scan lands first.
func findClickableOwnerCell(a *App, owner string) (col, row int, ok bool) {
	for r := 2; r < a.height-1; r++ {
		for c := 1; c < a.width-1; c++ {
			if _, hit := a.orbitView.HitNavballControl(c, r); hit {
				continue
			}
			if _, hit := a.orbitView.HitChip(c, r); hit {
				continue
			}
			h := a.orbitView.HitAt(c, r)
			if h.Owner == owner && !h.OwnerTied &&
				h.BodyID == "" && !h.IsVessel && h.NodeIdx == 0 {
				return c, r, true
			}
		}
	}
	return 0, 0, false
}
