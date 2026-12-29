package screens

import (
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

func keyMsg(s string) tea.KeyPressMsg {
	switch s {
	case "ctrl+k":
		return keytest.Code('k', tea.ModCtrl)
	case "up":
		return keytest.Code(tea.KeyUp)
	case "down":
		return keytest.Code(tea.KeyDown)
	case "enter":
		return keytest.Code(tea.KeyEnter)
	default:
		return keytest.Runes([]rune(s))
	}
}

// TestManeuverClearAllIsCtrlKOnly — ADR 0047 §3 / #428: only ctrl+k
// clears every planted node now. `c` and `C` are handled one level up
// in app.go (a flash pointing at ctrl+k for `c`; `C` routes to the
// PlanCircularize quick-plan) and never reach this screen's HandleKey
// at all, so from here they must be plain no-ops — no NodeClearAllMsg,
// form stays open.
func TestManeuverClearAllIsCtrlKOnly(t *testing.T) {
	m := NewManeuver(Theme{})
	cmd, done := m.HandleKey(keyMsg("ctrl+k"), nil)
	if !done {
		t.Fatal("ctrl+k: done = false, want true (form should close)")
	}
	if cmd == nil {
		t.Fatal("ctrl+k: nil cmd, want a NodeClearAllMsg command")
	}
	if _, ok := cmd().(NodeClearAllMsg); !ok {
		t.Errorf("ctrl+k: emitted %T, want NodeClearAllMsg", cmd())
	}

	for _, key := range []string{"c", "C"} {
		m := NewManeuver(Theme{})
		cmd, done := m.HandleKey(keyMsg(key), nil)
		if done {
			t.Errorf("%q: done = true, want false — c/C must not close the form from HandleKey", key)
		}
		if cmd != nil {
			if _, ok := cmd().(NodeClearAllMsg); ok {
				t.Errorf("%q: emitted NodeClearAllMsg — clear-all must be ctrl+k only", key)
			}
		}
	}
}

// TestManeuverRendersPlannedNodes — the form panel lists every
// planted node for the active craft, and shows the new-node row when
// there are none.
func TestManeuverRendersPlannedNodes(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	m := NewManeuver(Theme{})

	if out := m.Render(w, 120, 40); !strings.Contains(out, "Planned nodes") || !strings.Contains(out, "+ new node") {
		t.Errorf("new-node row missing with no nodes planted:\n%s", out)
	}

	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes,
		spacecraft.ManeuverNode{DV: 120, TriggerTime: w.Clock.SimTime.Add(time.Hour)},
		spacecraft.ManeuverNode{DV: 45, TriggerTime: w.Clock.SimTime.Add(2 * time.Hour)},
	)
	out := m.Render(w, 120, 40)
	if !strings.Contains(out, "Planned nodes (2)") {
		t.Error("node-count header missing / wrong with 2 nodes planted")
	}
	if !strings.Contains(out, "120 m/s") || !strings.Contains(out, "45.00 m/s") {
		t.Errorf("planned-node Δv values not listed:\n%s", out)
	}
}

// TestManeuverPlannedNodeRowShowsTMinusForFutureNode pins F12 (gate
// review): the one deliberate behaviour change in this PR. The PLANNED
// NODES row used to route through a local formatCountdown that spelled
// a future node "T+1h0m0s" (time-until as a positive offset); it now
// routes through readout.Countdown, whose launch convention flips that
// sign, so the same future node reads "T-1h" instead. Nothing else in
// the suite pinned this sign, which is exactly how a countdown running
// the wrong direction could ship unnoticed.
func TestManeuverPlannedNodeRowShowsTMinusForFutureNode(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes,
		spacecraft.ManeuverNode{DV: 120, TriggerTime: w.Clock.SimTime.Add(time.Hour)},
	)
	m := NewManeuver(Theme{})
	out := m.Render(w, 120, 40)
	if !strings.Contains(out, "T-1h") {
		t.Errorf("future planted node should read T- (countdown, not elapsed):\n%s", out)
	}
	if strings.Contains(out, "T+1h") {
		t.Errorf("future planted node read T+ (the pre-fix, backwards sign):\n%s", out)
	}

	// #618: a finite burn counts to ignition in the list, in the form that
	// edits it, and in ENGINE.
	c.Nodes[0].Duration = c.BurnTimeForDVAt(120, 1)
	want := readout.Countdown(c.Nodes[0].BurnStart().Sub(w.Clock.SimTime))
	if want == "T-1h" || c.Nodes[0].Duration < 4*time.Second {
		t.Fatalf("setup: a %v burn does not tell ignition from its middle", c.Nodes[0].Duration)
	}
	if n := strings.Count(m.Render(w, 120, 40), want); n != 1 {
		t.Errorf("list: %q shown %d times, want 1", want, n)
	}
	m.LoadNode(0, c.Nodes[0])
	if n := strings.Count(m.Render(w, 120, 40), want); n != 2 {
		t.Errorf("list and form: %q shown %d times, want 2:\n%s", want, n, m.Render(w, 120, 40))
	}
}

// TestPlanCursorNavigatesAndLoadsOnEnter — ADR 0047 §1 / #428: ↑/↓ move
// the Plan Cursor through PLANNED NODES (after the fields, the
// last row being the blank new-node row); Enter on an unloaded
// planted node loads it into the form (mirrors the mouse LoadNode
// path) instead of committing.
func TestPlanCursorNavigatesAndLoadsOnEnter(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes,
		spacecraft.ManeuverNode{Mode: spacecraft.BurnPrograde, DV: 120, TriggerTime: w.Clock.SimTime.Add(time.Hour)},
		spacecraft.ManeuverNode{Mode: spacecraft.BurnRetrograde, DV: 45, TriggerTime: w.Clock.SimTime.Add(2 * time.Hour)},
	)
	m := NewManeuver(Theme{})
	m.ResetEditing() // cursor defaults onto the new-node row (index 2)

	if got := m.cursorRow(len(c.Nodes)); got != 2 {
		t.Fatalf("fresh-open cursor = %d, want 2 (new-node row)", got)
	}

	// One ▸ through the whole form: the five fields, the nodes, + new node,
	// and round. A field's plan is the draft (row 2).
	at := func() [2]int { return [2]int{m.focus, m.cursorRow(len(c.Nodes))} }
	want := [][2]int{{0, 2}, {1, 2}, {2, 2}, {3, 2}, {4, 2}, {focusNodes, 0}, {focusNodes, 1}, {focusNodes, 2}, {0, 2}}
	for i, wantAt := range want {
		if got := at(); got != wantAt {
			t.Fatalf("after %d downs: focus, node row = %v, want %v", i, got, wantAt)
		}
		if out := stripANSI(m.Render(w, 140, 40)); strings.Count(out, "▸") != 1 {
			t.Errorf("after %d downs: %d ▸ on screen, want one", i, strings.Count(out, "▸"))
		}
		if i < len(want)-1 {
			m.HandleKey(keyMsg("down"), c.Nodes)
		}
	}
	for i := len(want) - 2; i >= 5; i-- { // back up to node 0
		m.HandleKey(keyMsg("up"), c.Nodes)
		if got := at(); got != want[i] {
			t.Fatalf("going up: focus, node row = %v, want %v", got, want[i])
		}
	}
	// Nothing types into a field while the ▸ is in the list.
	m.HandleKey(keyMsg("7"), c.Nodes)
	if got := m.dvInput.Value(); got != "100" || m.TextFieldFocused() {
		t.Errorf("a digit in the node list: Δv = %q, text field focused %v", got, m.TextFieldFocused())
	}

	// Enter on the unloaded node 0 must LOAD it, not commit — the form
	// stays open (done=false) and takes on node 0's values.
	cmd, done := m.HandleKey(keyMsg("enter"), c.Nodes)
	if done || cmd != nil {
		t.Fatalf("enter on unloaded cursor node: got done=%v cmd=%v, want a load (done=false, no cmd)", done, cmd)
	}
	if m.editingIdx != 0 {
		t.Fatalf("enter did not load node 0 for editing: editingIdx=%d", m.editingIdx)
	}
	if got := m.dvInput.Value(); got != "120" {
		t.Errorf("loaded form Δv = %q, want \"120\" (node 0's own value)", got)
	}

	// Enter AGAIN, now that node 0 is loaded (cur == editingIdx),
	// commits instead of reloading.
	cmd2, done2 := m.HandleKey(keyMsg("enter"), c.Nodes)
	if !done2 || cmd2 == nil {
		t.Fatalf("second enter (already loaded) should commit: done=%v cmd=%v", done2, cmd2)
	}
	if _, ok := cmd2().(BurnExecutedMsg); !ok {
		t.Errorf("second enter emitted %T, want BurnExecutedMsg", cmd2())
	}

	// + new node while node 0 is loaded starts a fresh one: planting must not
	// replace node 0.
	m.HandleKey(keyMsg("up"), c.Nodes)
	if _, done := m.HandleKey(keyMsg("enter"), c.Nodes); done || m.Editing() || m.focus != 0 {
		t.Fatalf("enter on + new node: done=%v editing=%v focus=%d, want a new form on Mode", done, m.Editing(), m.focus)
	}
	cmd3, _ := m.HandleKey(keyMsg("enter"), c.Nodes)
	if msg := cmd3().(BurnExecutedMsg); msg.EditingIdx != -1 {
		t.Errorf("planting after + new node replaces node %d", msg.EditingIdx)
	}
}

// TestPlanCursorCtrlDDeletesCursorNode — ADR 0047 §1 / #428: ctrl+d
// deletes whatever the Plan Cursor is pointing at, not only a
// mouse-loaded node (the pre-#428 bug: ctrl+d silently did nothing
// unless editingIdx was already set by a click).
func TestPlanCursorCtrlDDeletesCursorNode(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes,
		spacecraft.ManeuverNode{DV: 120, TriggerTime: w.Clock.SimTime.Add(time.Hour)},
	)
	m := NewManeuver(Theme{})
	m.ResetEditing() // editingIdx == -1, nothing mouse-loaded

	m.HandleKey(keyMsg("up"), c.Nodes) // round to + new node
	m.HandleKey(keyMsg("up"), c.Nodes) // node 0
	if got := m.cursorRow(len(c.Nodes)); got != 0 {
		t.Fatalf("cursor after up = %d, want 0", got)
	}

	cmd, done := m.HandleKey(keytest.Code('d', tea.ModCtrl), c.Nodes)
	if !done || cmd == nil {
		t.Fatalf("ctrl+d on cursor node with nothing mouse-loaded: got done=%v cmd=%v, want a NodeDeleteMsg", done, cmd)
	}
	del, ok := cmd().(NodeDeleteMsg)
	if !ok {
		t.Fatalf("ctrl+d emitted %T, want NodeDeleteMsg", cmd())
	}
	if del.EditingIdx != 0 {
		t.Errorf("NodeDeleteMsg.EditingIdx = %d, want 0 (the cursor row)", del.EditingIdx)
	}
}

// TestManeuverOverBudgetNodeMarked — ADR 0047 §2 / #428: a planted
// node whose Δv exceeds the vessel's remaining budget plants (this
// test only checks the RENDER side) and its row carries the alert
// marker naming the shortfall.
func TestManeuverOverBudgetNodeMarked(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	budget := c.RemainingDeltaV()
	over := budget + 1521
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode: spacecraft.BurnPrograde, DV: over, TriggerTime: w.Clock.SimTime.Add(time.Hour),
	})
	m := NewManeuver(Theme{})
	// Wide enough (formPanelWidth) that the row is not wrapped; wrapping is
	// TestManeuverNarrowRowsWrap's job.
	out := m.Render(w, 260, 40)
	if !strings.Contains(out, "exceeds budget by 1521 m/s") {
		t.Errorf("over-budget marker missing / wrong for a %.0f m/s node on a %.0f m/s budget:\n%s", over, budget, out)
	}
}

// TestManeuverBudgetLineShowsAfterPlan — #428 mechanical fix: the
// budget line reads "Δv: X m/s (Y after plan)" (ADR 0049 decision 7
// dropped "budget" from the label) once anything is planted, not just
// the pre-plan total. Rendered at 140 cols (Design Size, CONTEXT.md)
// rather than a narrower width: the multi-stage default craft's Δv row
// is now a stage/vehicle pair ("6129 / 9412 m/s"), several columns wider
// than the pre-ADR-0049 single figure, and a narrower panel truncates
// the "(after plan)" suffix off the row before it ever reaches this
// assertion: a real column-budget fact about the wider row, not
// something this test should paper over by picking a size that hides it.
func TestManeuverBudgetLineShowsAfterPlan(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	budget := c.RemainingDeltaV()
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		Mode: spacecraft.BurnPrograde, DV: 100, TriggerTime: w.Clock.SimTime.Add(time.Hour),
	})
	m := NewManeuver(Theme{})
	out := m.Render(w, 140, 40)
	want := "after plan"
	if !strings.Contains(out, want) {
		t.Errorf("budget line missing %q:\n%s", want, out)
	}
	if strings.Contains(out, "Δv budget:") {
		t.Error("old \"Δv budget:\" wording still present")
	}
	_ = budget
}

// The planner points at the plan menu, and the menu lists every plan whether
// or not it can act: dim, not hidden.
func TestPlanMenuListsEveryPlan(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if out := NewManeuver(dimMarkerTheme()).Render(w, 140, 40); !strings.Contains(out, "[p] plan menu") {
		t.Errorf("the planner does not name the plan menu:\n%s", out)
	}
	out := NewPlanMenu(dimMarkerTheme(), w).Render()
	for _, want := range []struct {
		row string
		dim bool
	}{
		{"ascent to orbit", true}, {"circularize", false}, {"plane match", false}, {"transfer to target body", true},
		{"porkchop plot", true}, {"refine transfer", true}, {"rendezvous with target", true}, {"comsat spacing", false},
		{"land on target site", true}, {"deorbit burn only", true},
	} {
		i := strings.Index(out, want.row)
		if i < 0 {
			t.Errorf("no row %q:\n%s", want.row, stripANSI(out))
			continue
		}
		if dim := strings.HasSuffix(out[:i], "\x1b[38;5;240m"); dim != want.dim {
			t.Errorf("%s: dim = %v, want %v", want.row, dim, want.dim)
		}
	}
	for _, l := range strings.Split(stripANSI(out), "\n") {
		if n := len([]rune(l)); n != CardW {
			t.Errorf("line is %d cells, want %d: %q", n, CardW, l)
		}
	}
}

// TestManeuverShowsMissionReminderDuringTutorial — #426: the issue's own
// evidence was that the instruction for the step you're on lived on the
// screen you just left (the mission chip), and the planner's footer never
// named it. While a Flight School rung is active, the planner now carries
// one dim "MISSION ▸ <step>" line.
func TestManeuverShowsMissionReminderDuringTutorial(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.Missions = []missions.Mission{{
		ID:      "tut-orient",
		Name:    "Flight School: Orientation",
		Program: missions.ProgramTutorial,
		Objectives: []missions.Objective{
			{Kind: missions.KindEvent, Name: "Change your view", Params: missions.Params{Action: missions.ActionCycleView}},
		},
	}}
	w.SetEnabledMissionPrograms(map[string]bool{missions.ProgramTutorial: true})
	m := NewManeuver(Theme{})
	out := m.Render(w, 120, 40)
	if !strings.Contains(out, "Mission: Change your view") {
		t.Errorf("planner missing the MISSION reminder line during a tutorial rung:\n%s", out)
	}
}

// TestManeuverOmitsMissionReminderForChallenges — a challenge-program active
// mission gets no reminder line; this on-ramp is Flight School's alone.
func TestManeuverOmitsMissionReminderForChallenges(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.Missions = []missions.Mission{{
		ID:      "chal-high-orbit",
		Name:    "Make a 1000 km Orbit",
		Program: missions.ProgramChallenge,
		Objectives: []missions.Objective{
			{Kind: missions.KindCircularize, Name: "Circular orbit at 1000 km"},
		},
	}}
	w.SetEnabledMissionPrograms(map[string]bool{missions.ProgramChallenge: true})
	m := NewManeuver(Theme{})
	out := m.Render(w, 120, 40)
	if strings.Contains(out, "Mission:") {
		t.Errorf("planner should not show a MISSION reminder for a challenge rung:\n%s", out)
	}
}

// TestManeuverNarrowRowsWrap (#428, ADR 0082): a row too long for the panel
// wraps; nothing is cut with "…". A long
// mission step is all there at the Playable Floor width.
func TestManeuverNarrowRowsWrap(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	longLabel := "This is a deliberately very long objective label meant to test wrapping behaviour"
	w.Missions = []missions.Mission{{
		ID:      "tut-launch",
		Name:    "Flight School: Off the Pad",
		Program: missions.ProgramTutorial,
		Objectives: []missions.Objective{
			{Kind: missions.KindEvent, Name: longLabel, Params: missions.Params{Action: missions.ActionSpawnCraft}},
		},
	}}
	w.SetEnabledMissionPrograms(map[string]bool{missions.ProgramTutorial: true})
	m := NewManeuver(Theme{})
	m.Resize(104, 60)
	out := stripANSI(m.Render(w, 104, 60))
	// The panel's text, the map cut off each row, as one run of words.
	var panel []string
	for _, l := range strings.Split(out, "\n") {
		// The zero Theme draws no box: the panel starts two cells past the map.
		if r := []rune(l); len(r) > m.canvas.Cols()+2 {
			panel = append(panel, strings.Fields(string(r[m.canvas.Cols()+2:]))...)
		}
	}
	text := strings.Join(panel, " ")
	for _, want := range []string{longLabel} {
		if !strings.Contains(text, want) {
			t.Errorf("panel (width %d) lost %q:\n%s", formPanelWidth(104), want, out)
		}
	}
	if strings.Contains(out, "…  ") || strings.Contains(out, "…\n") {
		t.Errorf("a row is cut with an ellipsis:\n%s", out)
	}
}

// TestManeuverShortScreenScrolls: at the Playable Floor the column does not
// fit; it follows the Plan Cursor and pgup/pgdn reach the rest.
func TestManeuverShortScreenScrolls(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	m := NewManeuver(Theme{})
	m.ResetEditing()
	m.Resize(104, 23)
	frame := func() string { return stripANSI(m.Render(w, 104, 24)) }
	out := frame()
	if n := len(strings.Split(out, "\n")); n != 24 {
		t.Fatalf("%d rows, want 24", n)
	}
	if !strings.Contains(out, "Burn plan") || !strings.Contains(out, "more") || !strings.Contains(out, "[pgup/pgdn] scroll") {
		t.Fatalf("a short screen should scroll and say so:\n%s", out)
	}
	for i := 0; i < 20; i++ {
		m.HandleKey(keyMsg("pgdown"), nil)
		out = frame()
	}
	if !strings.Contains(out, "new DN angle") {
		t.Errorf("pgdn never reaches the last projected value:\n%s", out)
	}
	m.HandleKey(keyMsg("tab"), nil)
	if out = frame(); !strings.Contains(out, "▸ Fire at") {
		t.Errorf("moving the cursor should bring its row back:\n%s", out)
	}
}

// TestManeuverRenderFitsWithinCols — regression for the bug the first
// version of formPanelWidth introduced: it ellipsized the form's OWN
// text correctly but undercounted the canvas box's real on-screen
// width (HUDBox's rounded border AND its Padding(0, 1) — 4 columns,
// not the 2 the arithmetic assumed), so the COMBINED canvas+gap+form
// row still overflowed `cols` — just one level up. An overflowing row
// doesn't show as a missing "…" in the string itself; it shows as the
// outer terminal soft-wrapping it, which is the exact hard-clip
// symptom (mid-word cuts) this whole fix exists to remove. Render
// every joined line's actual rune width against `cols` directly so a
// future overhead miscount fails a unit test instead of only showing
// up live in a tmux capture.
func TestManeuverRenderFitsWithinCols(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes,
		spacecraft.ManeuverNode{Mode: spacecraft.BurnPrograde, DV: 3054, TriggerTime: w.Clock.SimTime.Add(4*time.Hour + 17*time.Minute)},
		spacecraft.ManeuverNode{Mode: spacecraft.BurnNormalPlus, DV: 69, TriggerTime: w.Clock.SimTime.Add(4*24*time.Hour + 10*time.Hour)},
		spacecraft.ManeuverNode{Mode: spacecraft.BurnRetrograde, DV: 789, TriggerTime: w.Clock.SimTime.Add(5*24*time.Hour + 4*time.Hour)},
	)
	for _, cols := range []int{80, 104, 120, 140, 200} {
		m := NewManeuver(Theme{})
		// Production always resizes the canvas from tea.WindowSizeMsg
		// before the next Render (app.go); a fresh Maneuver's canvas
		// otherwise stays at NewManeuver's NewCanvas(60, 20) default
		// regardless of cols, which would make this test check a
		// combination the running game never actually renders.
		m.Resize(cols, 40)
		out := m.Render(w, cols, 40)
		for i, line := range strings.Split(out, "\n") {
			if n := len([]rune(stripANSI(line))); n > cols {
				t.Errorf("cols=%d: rendered row %d is %d runes wide (overflows the terminal, will soft-wrap): %q", cols, i, n, line)
			}
		}
	}
}

// dimMarkerTheme is a Theme whose Dim style is the only one that emits a
// distinguishable ANSI code — everything else is a no-op — so a test can
// assert a row is (or isn't) Dim-wrapped by looking for that one code.
func dimMarkerTheme() Theme {
	return Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle().Foreground(lipgloss.Color("240")),
		HUDBox:  lipgloss.NewStyle(),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
}

// TestManeuverPlannedNodeRowsNotDimmed — #428 mechanical fix: PLANNED
// NODES rows render at normal foreground (no Theme.Dim wrapper) so the
// actual subject of the screen doesn't read as disabled chrome. Only
// the cursor row's own highlight (Primary/Warning) and the new-node
// row's hint are allowed to differ.
func TestManeuverPlannedNodeRowsNotDimmed(t *testing.T) {

	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes,
		spacecraft.ManeuverNode{Mode: spacecraft.BurnPrograde, DV: 77, TriggerTime: w.Clock.SimTime.Add(time.Hour)},
		spacecraft.ManeuverNode{Mode: spacecraft.BurnRetrograde, DV: 55, TriggerTime: w.Clock.SimTime.Add(2 * time.Hour)},
	)
	m := NewManeuver(dimMarkerTheme())
	m.ResetEditing()
	// The ▸ on node 0 leaves node 1's row (55.00 m/s) neither the cursor's
	// nor loaded into the form, the plain case this test targets.
	for range 3 { // round to + new node, node 1, node 0
		m.HandleKey(keyMsg("up"), c.Nodes)
	}
	out := m.Render(w, 120, 40)
	// readout.DeltaV's <100 rule renders 55 as "55.00 m/s", not "55 m/s".
	var found bool
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(stripANSI(line), "55.00 m/s") {
			continue
		}
		found = true
		if strings.Contains(line, "\x1b[38;5;240m") {
			t.Errorf("PLANNED NODES row still Dim-styled: %q", line)
		}
	}
	if !found {
		t.Fatal("test setup broken: no PLANNED NODES row contains \"55.00 m/s\"")
	}
}

// TestFreshPlanFireAtReadsNow (#505): a new plan has no trigger time yet,
// and its fire-at row used to read a bare "T+".
func TestFreshPlanFireAtReadsNow(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	m := NewManeuver(Theme{})
	m.ResetEditing()
	out := m.Render(w, 120, 40)
	if !regexp.MustCompile(`Fire at\s+now`).MatchString(out) {
		t.Errorf("fresh plan should read `Fire at now`:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Fire at ") && strings.HasSuffix(strings.TrimSpace(line), "T+") {
			t.Errorf("bare T+ survives: %q", line)
		}
	}
}

// TestManeuverRenderFitsBodyHeight: B11 / G9 contradiction 3. Resize
// reserved too few rows around the HUDBox canvas border, so the render was
// a row too tall and the alt-screen dropped the top row (the planner's
// title). The body (everything under the App's Title Row) must fit the
// rows it is given, at both design sizes; the App-level twin
// TestManeuverScreenKeepsTitleRow checks the title lands on row 0.
func TestManeuverRenderFitsBodyHeight(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	for _, sz := range [][2]int{{140, 39}, {181, 48}} {
		cols, rows := sz[0], sz[1]
		// Production's HUDBox is a bordered style; the zero Theme's is
		// not, which would hide the two border rows this test is about.
		m := NewManeuver(Theme{HUDBox: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)})
		m.Resize(cols, rows)
		lines := strings.Split(m.Render(w, cols, rows), "\n")
		if len(lines) > rows {
			t.Errorf("%dx%d: body is %d rows tall, want <= %d", cols, rows, len(lines), rows)
		}
	}
}

// TestManeuverPlannerMirrorsTheOrientationCue (B11 / G9 Q7): the planner's
// canvas carries the same two cue rows above its `view:` label as the map.
func TestManeuverPlannerMirrorsTheOrientationCue(t *testing.T) {
	w, _, _ := leoWorld(t)
	w.ViewMode = sim.ViewTop
	m := NewManeuver(Theme{HUDBox: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)})
	m.Resize(140, 39)
	out := stripANSI(m.Render(w, 140, 39))
	for _, want := range []string{"N ⊙", "plane ○ 90° open", "view: Top"} {
		if !strings.Contains(out, want) {
			t.Errorf("planner canvas lacks %q:\n%s", want, out)
		}
	}
}

// TestManeuverPlannerLeavesARowForTheFlash (review #555 L1): the key line is
// the last row and the status line above it takes the flash, so neither
// covers the other. The frame's height stays exact.
func TestManeuverPlannerLeavesARowForTheFlash(t *testing.T) {
	w, _, _ := leoWorld(t)
	for _, sz := range [][2]int{{140, 39}, {181, 48}} {
		m := NewManeuver(Theme{HUDBox: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)})
		m.Resize(sz[0], sz[1])
		m.Head.Status = "hello flash"
		lines := strings.Split(stripANSI(m.Render(w, sz[0], sz[1])), "\n")
		if len(lines) != sz[1] {
			t.Errorf("%dx%d: %d rows, want exactly %d", sz[0], sz[1], len(lines), sz[1])
			continue
		}
		if !strings.Contains(lines[len(lines)-1], "[↑/↓] move") {
			t.Errorf("%dx%d: key line is not the last row: %q", sz[0], sz[1], lines[len(lines)-1])
		}
		if strings.TrimSpace(lines[len(lines)-2]) != "hello flash" {
			t.Errorf("%dx%d: status line = %q", sz[0], sz[1], lines[len(lines)-2])
		}
	}
}

// TestManeuverThrustRowNewtonsBelowKilonewton pins #1070: the planner's
// thrust row prints newtons under 999.5 N (ADR 0073 decision 8), kN above.
func TestManeuverThrustRowNewtonsBelowKilonewton(t *testing.T) {
	cases := []struct {
		name   string
		thrust float64
		want   string
	}{
		{"PPE", 2.33, "thrust 2.33 N · Isp"},
		{"Starlink", 0.2, "thrust 0.2 N · Isp"},
		{"below boundary", 999.4, "thrust 999 N · Isp"},
		{"boundary 999.5", 999.5, "thrust 1.000 kN · Isp"},
		{"kN engine", 934000, "thrust 934.0 kN · Isp"},
	}
	for _, tc := range cases {
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatalf("NewWorld: %v", err)
		}
		w.ActiveCraft().Thrust = tc.thrust
		out := NewManeuver(Theme{}).Render(w, 140, 40)
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s (%.1f N): want %q in:\n%s", tc.name, tc.thrust, tc.want, out)
		}
	}
}

// TestManeuverPlannerFollowsLook pins #1072: the planner's picture takes the
// player's Look: dots stay braille, solid looks draw block glyphs (140x40).
func TestManeuverPlannerFollowsLook(t *testing.T) {
	for _, tc := range []settings.Look{settings.LookDots, settings.LookSolidCoarse, settings.LookSolidFine} {
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatalf("NewWorld: %v", err)
		}
		m := NewManeuver(Theme{})
		s := settings.Default()
		s.SetLook(tc)
		m.SetSettings(s)
		out := m.Render(w, 140, 40)
		braille, block := 0, 0
		for _, r := range out {
			switch {
			case r >= 0x2801 && r <= 0x28FF:
				braille++
			case r == '█' || r == '▀' || r == '▄' || (r >= 0x1FB00 && r <= 0x1FBFF) || (r >= 0x1CD00 && r <= 0x1CDFF):
				block++
			}
		}
		if (tc == settings.LookDots) != (block == 0) || braille == 0 && tc == settings.LookDots || block <= braille && tc != settings.LookDots {
			t.Errorf("%s: braille=%d block=%d, want dots braille-only and solid mostly blocks", tc, braille, block)
		}
	}
}

// TestManeuverNumberBoxesTakeNumbersOnly: Δv takes digits and one point,
// throttle digits only.
func TestManeuverNumberBoxesTakeNumbersOnly(t *testing.T) {
	m := NewManeuver(Theme{})
	for _, box := range []struct {
		focus int
		want  string
	}{{2, "12.5"}, {3, "125"}} {
		m.focus = box.focus
		m.applyFocus()
		in := &m.dvInput
		if box.focus == 3 {
			in = &m.throttleInput
		}
		in.SetValue("")
		for _, k := range []string{"m", "1", "n", "2", ".", "5", ".", "-", "R"} {
			m.HandleKey(keyRunes(k), nil)
		}
		if got := in.Value(); got != box.want {
			t.Errorf("box %d = %q, want %q", box.focus, got, box.want)
		}
	}
}
