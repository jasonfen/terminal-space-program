package screens

import (
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

func keyMsg(s string) tea.KeyMsg {
	switch s {
	case "ctrl+k":
		return keytest.Code(tea.KeyCtrlK)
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

	if out := m.Render(w, 120, 40, 0); !strings.Contains(out, "PLANNED NODES") || !strings.Contains(out, "+ new node") {
		t.Errorf("new-node row missing with no nodes planted:\n%s", out)
	}

	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes,
		spacecraft.ManeuverNode{DV: 120, TriggerTime: w.Clock.SimTime.Add(time.Hour)},
		spacecraft.ManeuverNode{DV: 45, TriggerTime: w.Clock.SimTime.Add(2 * time.Hour)},
	)
	out := m.Render(w, 120, 40, 0)
	if !strings.Contains(out, "PLANNED NODES (2)") {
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
	out := m.Render(w, 120, 40, 0)
	if !strings.Contains(out, "T-1h") {
		t.Errorf("future planted node should read T- (countdown, not elapsed):\n%s", out)
	}
	if strings.Contains(out, "T+1h") {
		t.Errorf("future planted node read T+ (the pre-fix, backwards sign):\n%s", out)
	}
}

// TestPlanCursorNavigatesAndLoadsOnEnter — ADR 0047 §1 / #428: ↑/↓ move
// the Plan Cursor through PLANNED NODES (bounded to [0, len(Nodes)],
// the last row being the blank new-node row); Enter on an unloaded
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

	// ↑ walks up into the planted nodes: 2 → 1 → 0, then stays at 0.
	if cmd, done := m.HandleKey(keyMsg("up"), c.Nodes); cmd != nil || done {
		t.Fatalf("up: unexpected cmd/done")
	}
	if got := m.cursorRow(len(c.Nodes)); got != 1 {
		t.Fatalf("cursor after one up = %d, want 1", got)
	}
	m.HandleKey(keyMsg("up"), c.Nodes)
	if got := m.cursorRow(len(c.Nodes)); got != 0 {
		t.Fatalf("cursor after two ups = %d, want 0", got)
	}
	m.HandleKey(keyMsg("up"), c.Nodes) // one more — must clamp, not go negative
	if got := m.cursorRow(len(c.Nodes)); got != 0 {
		t.Fatalf("cursor clamped past 0 = %d, want 0", got)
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

	m.HandleKey(keyMsg("up"), c.Nodes) // cursor: new-row(1) → node 0
	if got := m.cursorRow(len(c.Nodes)); got != 0 {
		t.Fatalf("cursor after up = %d, want 0", got)
	}

	cmd, done := m.HandleKey(keytest.Code(tea.KeyCtrlD), c.Nodes)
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
	// Wide enough (formPanelWidth) that the row's own text isn't itself
	// ellipsized — that behavior is TestManeuverEllipsizesNarrowRows's job.
	out := m.Render(w, 260, 40, 0)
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
	out := m.Render(w, 140, 40, 0)
	want := "after plan"
	if !strings.Contains(out, want) {
		t.Errorf("budget line missing %q:\n%s", want, out)
	}
	if strings.Contains(out, "Δv budget:") {
		t.Error("old \"Δv budget:\" wording still present")
	}
	_ = budget
}

// TestManeuverQuickPlansBlockListsAllSix — ADR 0047 §4 / #428: the
// QUICK PLANS block lists all seven one-key planners (N added by ADR 0066) regardless of
// legality (illegal ones are dimmed with a reason, not hidden).
func TestManeuverQuickPlansBlockListsAllSix(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	m := NewManeuver(Theme{})
	// Wide enough that the reason text isn't itself ellipsized.
	out := m.Render(w, 260, 40, 0)
	if !strings.Contains(out, "QUICK PLANS") {
		t.Fatalf("QUICK PLANS header missing:\n%s", out)
	}
	for _, key := range []string{"[H]", "[I]", "[C]", "[K]", "[N]", "[P]", "[R]"} {
		if !strings.Contains(out, key) {
			t.Errorf("QUICK PLANS block missing %s:\n%s", key, out)
		}
	}
	// A fresh world has no target — H and P must
	// show their reasons.
	if !strings.Contains(out, "no target — press t to aim at a body") {
		t.Errorf("H's no-target reason missing:\n%s", out)
	}
	if !strings.Contains(out, "no target, press t to aim at a planet") {
		t.Errorf("P's no-target reason missing:\n%s", out)
	}
	if !strings.Contains(out, "deorbit onto target site") || !strings.Contains(out, "drop the S-IVB, then transpose (D)") {
		t.Errorf("N's row or its refusal on the start stack missing:\n%s", out)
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
	out := m.Render(w, 120, 40, 0)
	if !strings.Contains(out, "MISSION ▸ Change your view") {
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
	out := m.Render(w, 120, 40, 0)
	if strings.Contains(out, "MISSION ▸") {
		t.Errorf("planner should not show a MISSION reminder for a challenge rung:\n%s", out)
	}
}

// TestManeuverMissionReminderEllipsizesLikeEveryOtherRow — the reminder is
// truncated by the same ansi.Truncate pass every other panel row gets
// (formPanelWidth), never left to widen the panel: a long objective label
// gets cut with an ellipsis at a narrow render, same as the QUICK PLANS
// reason text TestManeuverEllipsizesNarrowRows already pins.
func TestManeuverMissionReminderEllipsizesLikeEveryOtherRow(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	longLabel := "This is a deliberately very long objective label meant to test truncation behaviour"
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

	narrow := m.Render(w, 104, 24, 0)
	if strings.Contains(narrow, longLabel) {
		t.Errorf("MISSION reminder's full long label survived un-ellipsized at 104 cols (panel width %d):\n%s", formPanelWidth(104), narrow)
	}

	wide := m.Render(w, 260, 40, 0)
	if !strings.Contains(wide, longLabel) {
		t.Errorf("MISSION reminder missing at a wide (260-col) render, where it should fit unellipsized:\n%s", wide)
	}
}

// TestManeuverEllipsizesNarrowRows — #428 mechanical fix: at a narrow
// terminal width (104×24, the review's own repro) a row too long for
// the form panel ellipsizes with "…" instead of the caller (or the
// outer terminal) hard-clipping it mid-word. formPanelWidth's own
// arithmetic is asserted directly — sane and independent of exactly
// how wide the braille canvas box renders in characters — and then a
// known-long QUICK PLANS reason is checked against it: present in full
// at a width that fits it, cut with "…" at one that doesn't.
func TestManeuverEllipsizesNarrowRows(t *testing.T) {
	if got := formPanelWidth(104); got <= 0 || got > 104 {
		t.Fatalf("formPanelWidth(104) = %d, want a small positive width", got)
	}
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// The full row ("  [H] transfer to target body — " + this reason)
	// is ~70 characters — comfortably wider than formPanelWidth(104)
	// (40) — so ansi.Truncate must cut it, and since it truncates from
	// the right, the reason text at the row's tail is exactly what
	// goes missing.
	longReason := "no target — press t to aim at a body"
	m := NewManeuver(Theme{})

	narrow := m.Render(w, 104, 24, 0)
	if strings.Contains(narrow, longReason) {
		t.Errorf("H's full no-target reason survived un-ellipsized at 104 cols (panel width %d):\n%s", formPanelWidth(104), narrow)
	}
	if !strings.Contains(narrow, "…") {
		t.Errorf("expected an ellipsis on at least one row at 104 cols:\n%s", narrow)
	}

	wide := m.Render(w, 260, 40, 0)
	if !strings.Contains(wide, longReason) {
		t.Errorf("H's no-target reason missing at a wide (260-col) render, where it should fit unellipsized:\n%s", wide)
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
		out := m.Render(w, cols, 40, 0)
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
	// go test's stdout is not a TTY, so termenv's lazy env detection
	// (cached process-wide via sync.Once) settles on the colorless
	// Ascii profile the first time anything asks, which makes every
	// theme's Render a no-op regardless of what color it was given:
	// dimMarkerTheme's Dim style would never emit the escape code this
	// test looks for. SetColorProfile bypasses that detection outright.
	// Same idiom as TestOrbitChipSubSurfacePeriapsisIsWarningColoured /
	// TestOrbitRenderDiskCacheHitMatchesUncachedAfterPan: read the
	// process's ambient profile first and restore exactly that in
	// t.Cleanup, so every test that runs after this one sees the same
	// color output it would have without this test existing.
	ambient := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(ambient) })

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
	// cursorIdx starts unset (-1), which cursorRow resolves to the
	// blank new-node row (index == len(nodes) == 2). One "up" lands the
	// cursor on node index 1 (the 55.00 m/s row); a second "up" moves
	// it on to node index 0, leaving node index 1's row neither the
	// cursor row (Primary-styled) nor loaded into the form
	// (editingIdx == -1), the plain case this test targets.
	m.HandleKey(keyMsg("up"), c.Nodes)
	m.HandleKey(keyMsg("up"), c.Nodes)
	out := m.Render(w, 120, 40, 0)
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
	out := m.Render(w, 120, 40, 0)
	if !regexp.MustCompile(`fire at:\s+now`).MatchString(out) {
		t.Errorf("fresh plan should read `fire at: now`:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "fire at:") && strings.HasSuffix(strings.TrimSpace(line), "T+") {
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
		lines := strings.Split(m.Render(w, cols, rows, 0), "\n")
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
	out := stripANSI(m.Render(w, 140, 39, 0))
	for _, want := range []string{"N ⊙", "plane ○ 90° open", "view: Top"} {
		if !strings.Contains(out, want) {
			t.Errorf("planner canvas lacks %q:\n%s", want, out)
		}
	}
}

// TestManeuverPlannerLeavesTheLastRowForTheFlash (review #555 L1): the
// legend is the second-to-last row and the last row is empty, so the App's
// flash overlay lands on the empty row. Body height stays exact.
func TestManeuverPlannerLeavesTheLastRowForTheFlash(t *testing.T) {
	w, _, _ := leoWorld(t)
	for _, sz := range [][2]int{{140, 39}, {181, 48}} {
		m := NewManeuver(Theme{HUDBox: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)})
		m.Resize(sz[0], sz[1])
		lines := strings.Split(stripANSI(m.Render(w, sz[0], sz[1], 0)), "\n")
		if len(lines) != sz[1] {
			t.Errorf("%dx%d: %d rows, want exactly %d", sz[0], sz[1], len(lines), sz[1])
			continue
		}
		if !strings.Contains(lines[len(lines)-2], "[tab] field") {
			t.Errorf("%dx%d: legend is not the second-to-last row: %q", sz[0], sz[1], lines[len(lines)-2])
		}
		if strings.TrimSpace(lines[len(lines)-1]) != "" {
			t.Errorf("%dx%d: last row is not empty: %q", sz[0], sz[1], lines[len(lines)-1])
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
		{"PPE", 2.33, "thrust: 2.33 N "},
		{"Starlink", 0.2, "thrust: 0.2 N "},
		{"below boundary", 999.4, "thrust: 999 N "},
		{"boundary 999.5", 999.5, "thrust: 1.000 kN "},
		{"kN engine", 934000, "thrust: 934.0 kN "},
	}
	for _, tc := range cases {
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatalf("NewWorld: %v", err)
		}
		w.ActiveCraft().Thrust = tc.thrust
		out := NewManeuver(Theme{}).Render(w, 140, 40, 0)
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
		out := m.Render(w, 140, 40, 0)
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
