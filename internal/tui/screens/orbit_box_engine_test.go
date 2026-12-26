// ADR 0051 slice 2a: the ENGINE box's node-row precedence (decision 12,
// re-grill Q2/Q4) is the load-bearing logic in this box, a live burn
// must outrank a braking start, which must outrank a queued node, which
// must outrank a dash. Each test below sabotage-checks one rung of that
// order rather than only asserting the happy path, per the "prove a
// guard goes red against the unfixed behaviour" discipline (memory:
// guard tests sabotage-first).

package screens

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// TestEngineBoxNodeRowDashWithNoCraftActivity: the pad, no node, no burn,
// not descending, the row reads a bare dash rather than vanishing
// (decision 2, every row always present).
func TestEngineBoxNodeRowDashWithNoCraftActivity(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	lines := v.buildEngineBox(w)
	if len(lines) != 4 {
		t.Fatalf("buildEngineBox returned %d lines, want 4 (title, throttle/mode, TWR, node)", len(lines))
	}
	if !strings.Contains(lines[3], "node:") || !strings.Contains(lines[3], "—") {
		t.Errorf("node row = %q, want a dash cell", lines[3])
	}
}

// TestEngineBoxNodeRowQueuedNode: with a node planted and nothing else
// going on, the row reads the queued node.
func TestEngineBoxNodeRowQueuedNode(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		DV:          150,
		TriggerTime: w.Clock.SimTime.Add(10 * time.Minute),
		Mode:        spacecraft.BurnPrograde,
	})
	lines := v.buildEngineBox(w)
	if !strings.Contains(lines[3], "ignition") && !strings.Contains(lines[3], "in") {
		t.Errorf("node row with a queued node = %q, want an ignition/event line, not a dash", lines[3])
	}
	if strings.Contains(lines[3], "—") {
		t.Errorf("node row = %q, should not be a dash once a node is queued", lines[3])
	}
}

// TestEngineBoxNodeRowOverBudgetIsBareGlyph: re-grill Q4, an over-budget
// queued node shows only the alarm glyph, never the words "exceeds
// budget". Sabotage-first: a naive port of the retired nextQueuedNodeLine
// would still print "exceeds budget by", so this fails against that
// unfixed behaviour and passes only once the words are actually gone.
func TestEngineBoxNodeRowOverBudgetIsBareGlyph(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	// An absurdly large Δv guarantees OverBudget trips regardless of the
	// stack's actual remaining Δv.
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		DV:          1e9,
		TriggerTime: w.Clock.SimTime.Add(10 * time.Minute),
		Mode:        spacecraft.BurnPrograde,
	})
	if _, over := c.Nodes[0].OverBudget(c); !over {
		t.Fatal("setup: expected this absurd Δv to be over budget")
	}
	lines := v.buildEngineBox(w)
	// #482 F1: the ⚠ moved from the node row to ENGINE's title row.
	if !strings.Contains(lines[0], "⚠") {
		t.Errorf("ENGINE title for an over-budget node = %q, want the ⚠ glyph", lines[0])
	}
	if strings.Contains(lines[3], "⚠") {
		t.Errorf("node row = %q, the ⚠ lives on the title row now", lines[3])
	}
	if strings.Contains(lines[3], "exceeds budget") {
		t.Errorf("node row = %q, the words must move to the glossary/planner, not print inline (re-grill Q4)", lines[3])
	}
}

// TestEngineBoxNodeRowLiveBurnOutranksQueuedNode: a live ActiveBurn must
// win over a queued node sitting right behind it (decision 12's
// precedence order), not just "either renders something".
func TestEngineBoxNodeRowLiveBurnOutranksQueuedNode(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		DV: 100, TriggerTime: w.Clock.SimTime.Add(10 * time.Minute), Mode: spacecraft.BurnPrograde,
	})
	c.ActiveBurn = &spacecraft.ActiveBurn{
		Mode:        spacecraft.BurnPrograde,
		DVRemaining: 42,
		EndTime:     w.Clock.SimTime.Add(30 * time.Second),
	}
	lines := v.buildEngineBox(w)
	// #478 A1: the live-burn line no longer spells out "burning"; the ▸
	// glyph and the trailing countdown carry that cue instead. "#1" is
	// the queued-node line's own marker, so its absence here is what
	// proves the live burn actually won the precedence.
	if !strings.Contains(lines[3], "left") || strings.Contains(lines[3], "#1") {
		t.Errorf("node row with a live burn AND a queued node = %q, want the live-burn line (live burn outranks queued)", lines[3])
	}
	if strings.Contains(lines[3], "ignition in") {
		t.Errorf("node row = %q, should not describe the queued node while a burn is live", lines[3])
	}
	// #1169: a burn that ends on the period reads the period now and its target.
	c.ActiveBurn.Mode, c.ActiveBurn.EndPeriodSec = spacecraft.BurnRetrograde, 360000
	row := v.buildEngineBox(w)[3]
	if want := "Retrograde, period " + readout.Period(sim.OrbitPeriod(c)) + " → 100h00m00s"; !strings.Contains(row, want) {
		t.Errorf("node row = %q, want %q", row, want)
	}
	if lipgloss.Width(row) > tierTopLeftWidth-2 {
		t.Errorf("node row is %d cells, over the box's %d: %q", lipgloss.Width(row), tierTopLeftWidth-2, row)
	}
}

// TestEngineBoxNodeRowBrakingStartOutranksQueuedNode: while descending
// with a safe braking start available and a (later) node also queued,
// the braking start wins, the descent alarm's forced priority (decision
// 12) must not be pre-empted by an unrelated queued node.
func TestEngineBoxNodeRowBrakingStartOutranksQueuedNode(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w := descendingMoonCraft(t, 20_000, 120)
	c := w.ActiveCraft()
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		DV: 50, TriggerTime: w.Clock.SimTime.Add(2 * time.Hour), Mode: spacecraft.BurnPrograde,
	})
	stopDat := v.cachedDescentStop(w, c)
	if !stopDat.hasBurnAt {
		t.Fatal("setup: expected a resolvable braking start for this descent (matches launch_descent_cache_test.go's own fixture)")
	}
	lines := v.buildEngineBox(w)
	if !strings.Contains(lines[3], "brake at") || !strings.Contains(lines[3], "rsv 10%") {
		t.Errorf("node row = %q, want the braking-start line to win over the queued node", lines[3])
	}
}

// TestEngineBoxNodeRowOverflowCount: engineQueuedNodeLine appends a Dim
// "+N [m]" count when the active craft has more than one node queued,
// with no count at all for a single queued node. The short form (review
// finding 1, 2026-09-25) replaced "(+N more → [m])", which pushed this
// row wide enough to overlap NAVIGATION at 138 columns; see
// TestEngineNavigationNoOverlapWithQueuedNodes for that composed-frame
// proof. Sabotage-first (see this test's own red proof in the slice 2a
// fixes log): removing the `len(c.Nodes) > 1` count branch leaves this
// red.
func TestEngineBoxNodeRowOverflowCount(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()

	// One queued node: no overflow count at all.
	c.Nodes = []spacecraft.ManeuverNode{
		{DV: 100, TriggerTime: w.Clock.SimTime.Add(10 * time.Minute), Mode: spacecraft.BurnPrograde},
	}
	lines := v.buildEngineBox(w)
	if strings.Contains(lines[0], "[m]") {
		t.Errorf("ENGINE title with a single queued node = %q, should not carry an overflow count", lines[0])
	}

	// Two queued nodes: "+1 [m]".
	c.Nodes = append(c.Nodes, spacecraft.ManeuverNode{
		DV: 80, TriggerTime: w.Clock.SimTime.Add(30 * time.Minute), Mode: spacecraft.BurnPrograde,
	})
	lines = v.buildEngineBox(w)
	if !strings.Contains(lines[0], "+1 [m]") || strings.Contains(lines[3], "[m]") {
		t.Errorf("two queued nodes: title %q, node row %q, want +1 [m] on the title only", lines[0], lines[3])
	}
}

// TestEngineBoxTWRShowsCurrentAtIdle: decision 13b, the row leads with the
// CURRENT-throttle figure. A craft idling at 0% throttle reads 0.00, with
// its maximum alongside.
func TestEngineBoxTWRShowsCurrentAtIdle(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	// Fly the bare S-IVB so the max figure differs from the start stack's.
	c.Stages = c.Stages[:1]
	c.DecouplePlan = nil
	c.SyncFields()
	c.Throttle = 0
	lines := v.buildEngineBox(w)
	if !strings.Contains(lines[2], "0.00") {
		t.Errorf("TWR row = %q, want the current (zero) TWR figure shown", lines[2])
	}
}

// TestEngineBoxTWRBelowOneHasNoVerdict: #648, the TWR figures are the tell.
// The Apollo TLI start (127 t on 1023 kN, max TWR 0.82 at Earth's surface)
// sits in orbit where nothing needs to lift, so the row shows the number and
// nothing else: no "will not lift" verdict.
func TestEngineBoxTWRBelowOneHasNoVerdict(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Throttle = 1
	lines := v.buildEngineBox(w)
	if !strings.Contains(lines[2], "0.82") {
		t.Fatalf("TWR row = %q, want the start stack's 0.82 (positive control: this is the max < 1 case)", lines[2])
	}
	if strings.Contains(lines[2], "lift") {
		t.Errorf("TWR row = %q, want the TWR figure only, no lift verdict (#648)", lines[2])
	}
}

// TestEngineNavigationNoOverlapWithQueuedNodes is finding 1 of the
// slices 2-4 review (adr0051-review-slices2to4-20260925.md): ENGINE's
// node row with two or more queued nodes grew wide enough
// (72 cells, box 74) to paint under NAVIGATION (68 wide in any coast),
// even though the composed frame is only 138 columns. Composed at the
// real Render path (not the separate buildEngineBox/buildNavigationBox
// calls TestNavigationBoxWidthAtDesignSizeWithPlan used, which never
// actually overlay the two boxes), so this is a positive control for the
// real overflow, not just the two builders' own outputs.
func TestEngineNavigationNoOverlapWithQueuedNodes(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	v.Resize(DesignWidth, DesignHeight)
	w := inclinedCircularEarthOrbitCraft(t, 45, 500e3)
	c := w.ActiveCraft()
	c.Nodes = []spacecraft.ManeuverNode{
		{DV: 3100, TriggerTime: w.Clock.SimTime.Add(time.Hour), Mode: spacecraft.BurnPrograde},
		{DV: 80, TriggerTime: w.Clock.SimTime.Add(2 * time.Hour), Mode: spacecraft.BurnPrograde},
		{DV: 60, TriggerTime: w.Clock.SimTime.Add(3 * time.Hour), Mode: spacecraft.BurnPrograde},
	}

	out := v.Render(w, 0, DesignWidth, DesignHeight)
	assertNoChipRectOverlaps(t, v.chipRects)

	engineLines := v.buildEngineBox(w)
	if !strings.Contains(engineLines[0], "+2 [m]") {
		t.Fatalf("setup: expected ENGINE's title row to carry the overflow indicator: %q", engineLines[0])
	}
	if strings.Contains(engineLines[3], "[m]") {
		t.Errorf("ENGINE node row still carries the overflow count: %q", engineLines[3])
	}
	_ = out
}

// TestEngineThrottleLabelClockDirectionConsistent (review finding 5,
// 2026-09-25): under the identical "● FIRING" glyph, a manual burn's
// throttle cell counted UP (T+, elapsed since ignition) while a node
// (ActiveBurn) burn's counted DOWN (T-, remaining), with nothing on the
// cell saying which convention applied. The node row (engineBurnLine)
// already prints "N left" for a node burn, so the throttle cell drops
// its own clock there rather than showing a second, oppositely-signed
// one; a manual burn, which has no node row to carry that information,
// keeps its elapsed T+.
func TestEngineThrottleLabelClockDirectionConsistent(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()

	c.ManualBurn = &spacecraft.ManualBurn{StartTime: w.Clock.SimTime.Add(-90 * time.Second)}
	label := v.engineThrottleLabel(w, c)
	if !strings.Contains(label, "T+") {
		t.Errorf("manual burn throttle label = %q, want an elapsed T+ clock", label)
	}
	c.ManualBurn = nil

	c.ActiveBurn = &spacecraft.ActiveBurn{
		Mode:        spacecraft.BurnPrograde,
		DVRemaining: 100,
		EndTime:     w.Clock.SimTime.Add(30 * time.Second),
	}
	label = v.engineThrottleLabel(w, c)
	if strings.Contains(label, "T+") || strings.Contains(label, "T-") {
		t.Errorf("node burn throttle label = %q, want no clock at all (the node row already carries the remaining time)", label)
	}
	if !strings.Contains(label, "FIRING") {
		t.Errorf("node burn throttle label = %q, want it to still read FIRING", label)
	}
}

// #1138: during a planted burn ENGINE reads the throttle the burn flies, not
// the hand throttle, on the throttle and TWR rows alike.
func TestEngineBoxReadsThePlantedBurnsThrottle(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	v := NewOrbitView(plainTheme())
	for _, tc := range []struct {
		hand, burn float64
		want       string
	}{{0, 1, "100%"}, {1, 0.5, "50%"}, {0.5, 0.5, "50%"}} {
		c.ActiveBurn, c.Throttle = nil, tc.burn
		twr := engineTWRValue(c) // the same throttle by hand
		c.Throttle = tc.hand
		c.ActiveBurn = &spacecraft.ActiveBurn{DVRemaining: 100, Throttle: tc.burn, EndTime: w.Clock.SimTime.Add(time.Minute)}
		box := strings.Join(v.buildEngineBox(w), "\n")
		if !strings.Contains(box, tc.want+" ● FIRING") {
			t.Errorf("hand %v, burn %v: want throttle %s in\n%s", tc.hand, tc.burn, tc.want, box)
		}
		if got := engineTWRValue(c); got != twr {
			t.Errorf("hand %v, burn %v: TWR %q, want %q", tc.hand, tc.burn, got, twr)
		}
	}
	// The booster badge too: side boosters set to 30% by hand still fly the burn's 100%.
	fh := hullCraft(t, "Falcon-Heavy")
	hand := 0.3
	fh.Throttle, fh.BoosterThrottle = 0, &hand
	fh.ActiveBurn = &spacecraft.ActiveBurn{DVRemaining: 100, Throttle: 1, EndTime: w.Clock.SimTime.Add(time.Minute)}
	if got := v.engineBoosterBadge(w, fh); !strings.Contains(got, "boosters 100%") {
		t.Errorf("booster badge = %q, want boosters 100%%", got)
	}
}

// TestEngineNodeRowOrangeWhileBurning (#478, Jason's own unprompted
// ruling): the live-burn line renders in the theme's Warning colour —
// the same amber "● FIRING" already uses on the throttle row — so the ▸
// glyph and the colour carry the "it's firing" cue together, never a
// literal colour at the call site.
//
// Colour assertions are vacuous under `go test` unless the lipgloss
// colour profile is forced (a repo-wide trap: two other tests here have
// already shipped asserting nothing this way), so this test forces
// TrueColor and restores the prior profile after. Sabotage-checked by
// hand: rendering engineBurnLine's line through a bare
// lipgloss.NewStyle() (no Foreground) instead of v.theme.Warning goes
// red against this test (the open escape sequence is absent from the
// node row); the real call site, which does wrap it in v.theme.Warning,
// is green.
func TestEngineNodeRowOrangeWhileBurning(t *testing.T) {
	origProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(origProfile)

	warn := lipgloss.NewStyle().Foreground(lipgloss.Color(render.ColorWarning))
	theme := launchThemeForTest()
	theme.Warning = warn
	v := NewOrbitView(theme)

	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.ActiveBurn = &spacecraft.ActiveBurn{
		Mode:        spacecraft.BurnPrograde,
		DVRemaining: 1234,
		EndTime:     w.Clock.SimTime.Add(5 * time.Minute),
	}

	nodeRow := v.buildEngineBox(w)[3]

	// The open SGR sequence lipgloss emits before any styled text, with
	// no dependency on the row's own wording (that's covered elsewhere).
	probe := warn.Render("PROBE")
	openSeq := strings.SplitN(probe, "PROBE", 2)[0]
	if openSeq == "" {
		t.Fatal("setup: forcing TrueColor did not make warn.Render emit an escape sequence")
	}
	if !strings.Contains(nodeRow, openSeq) {
		t.Errorf("node row while burning = %q, want it styled in the theme's Warning colour (escape %q missing)", nodeRow, openSeq)
	}
}

func (v *OrbitView) engineThrottleLabel(w *sim.World, c *spacecraft.Spacecraft) string {
	return v.engineThrottleLabelAt(w, c, c.EffectiveThrottle())
}

// starlinkEngineWorld is a world whose active vessel is a lone Starlink (0.17
// N argon Hall thruster) on a circular equatorial orbit at altM.
func starlinkEngineWorld(t *testing.T, altM float64) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	c.Stages = []spacecraft.Stage{spacecraft.NewFromLoadout("Falcon-9-Starlink-24").Stages[2]}
	c.Name, c.DockedComponents, c.Nodes, c.Landed = "Starlink-7", nil, nil, false
	c.SyncFields()
	r := c.Primary.RadiusMeters() + altM
	c.State.R = orbital.Vec3{X: r}
	c.State.V = orbital.Vec3{Y: math.Sqrt(c.Primary.GravitationalParameter() / r)}
	c.State.M = c.TotalMass()
	return w
}

// ADR 0059 decision 4 / guard 10: ENGINE's raise forms at the plain theme,
// cell for cell. T- is (v now - v target) / a_T at the current mass; the
// hand arithmetic is repeated below from the primary's constants so the pin
// does not just echo the code.
func TestEngineBoxRaiseForms(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w := starlinkEngineWorld(t, 412e3)
	c := w.ActiveCraft()
	node := func() string { return strings.TrimRight(v.buildEngineBox(w)[3], " ") }
	title := func() string { return v.buildEngineBox(w)[0] }

	if got, want := node(), "  node:     —"; got != want || title() != "ENGINE" {
		t.Fatalf("before the order: node %q title %q", got, title())
	}

	// Hand arithmetic: dv = sqrt(mu/(R+412e3)) - sqrt(mu/(R+550e3)); aT = 0.17 / m.
	mu, r := c.Primary.GravitationalParameter(), c.Primary.RadiusMeters()
	dv := math.Sqrt(mu/(r+412e3)) - math.Sqrt(mu/(r+550e3))
	secs := dv / (c.Thrust / c.TotalMass())
	if secs < 4*86400 || secs > 12*86400 {
		t.Fatalf("hand arithmetic out of range: %.0f s", secs)
	}
	wantT := fmt.Sprintf("T-%s", readout.Duration(time.Duration(secs*float64(time.Second))))

	// Climbing.
	c.Raise = &spacecraft.RaiseOrder{TargetAltM: 550e3, StartAt: w.Clock.SimTime, Started: true}
	if got, want := node(), "  node:     ▸ raise → 550 km  now 412 km  "+wantT; got != want {
		t.Errorf("climbing node = %q, want %q", got, want)
	}
	if got, want := title(), "ENGINE  ● RAISE"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
	if got := v.buildEngineBox(w)[1]; !strings.Contains(got, "throttle: 100%") || strings.Contains(got, "idle") || !strings.Contains(got, "mode:  main") {
		t.Errorf("throttle row while climbing = %q", got)
	}
	if got := strings.TrimRight(v.buildEngineBox(w)[2], " "); got != "  TWR:      0.00" {
		t.Errorf("TWR row = %q", got)
	}

	// Waiting for its slot.
	c.Raise = &spacecraft.RaiseOrder{TargetAltM: 550e3, StartAt: w.Clock.SimTime.Add(4*time.Hour + 12*time.Minute)}
	if got, want := node(), "  node:     ▸ raise → 550 km  starts in 4h12m"; got != want {
		t.Errorf("waiting node = %q, want %q", got, want)
	}
	if got := v.buildEngineBox(w)[1]; !strings.Contains(got, "100% idle") {
		t.Errorf("a waiting order is not thrusting, throttle row = %q", got)
	}

	// Lowering.
	c.Raise = &spacecraft.RaiseOrder{TargetAltM: 200e3, StartAt: w.Clock.SimTime, Started: true}
	if got := node(); !strings.HasPrefix(got, "  node:     ▸ lower → 200 km  now 412 km  T-") {
		t.Errorf("lowering node = %q", got)
	}

	// Dash after completion: the order is gone.
	c.Raise = nil
	if got, want := node(), "  node:     —"; got != want || title() != "ENGINE" {
		t.Errorf("after completion: node %q title %q", got, title())
	}

	// A raise is not a burn: the slate-wide badge stays off, and a second
	// vessel's order never badges the active one.
	c.Raise = &spacecraft.RaiseOrder{TargetAltM: 550e3, StartAt: w.Clock.SimTime, Started: true}
	if strings.Contains(title(), "BURN") {
		t.Errorf("a raise lit the burn badge: %q", title())
	}
	other := *c
	other.Raise = nil
	w.Crafts = append(w.Crafts, &other)
	w.SetActiveCraftIdx(len(w.Crafts) - 1)
	if got := title(); got != "ENGINE" {
		t.Errorf("badge on a vessel with no order: %q", got)
	}
}

// ADR 0069 decision 6: TWR reads the selected engine. A Dragon on Earth's
// pad-free orbit reads its Dracos in main and 568 kN of SuperDracos in mode
// superdraco; the ENGINE box fits its width with "superdraco" in mode:.
func TestEngineBoxTWRReadsTheSuperDracos(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	st, _ := spacecraft.BuildModule("dragon-crew")
	c.Stages = st
	c.DecouplePlan = nil
	c.SyncFields()
	c.Throttle = 1
	g := c.Primary.GravitationalParameter() / (c.Primary.RadiusMeters() * c.Primary.RadiusMeters())
	main := fmt.Sprintf("%.2f", 1600/(c.TotalMass()*g))
	super := fmt.Sprintf("%.2f", 568000/(c.TotalMass()*g))
	if lines := v.buildEngineBox(w); !strings.Contains(lines[2], main) {
		t.Errorf("main TWR row %q, want %s", lines[2], main)
	}
	c.EngineMode = spacecraft.EngineSuperDraco
	lines := v.buildEngineBox(w)
	if !strings.Contains(lines[2], super) || !strings.Contains(lines[1], "superdraco") {
		t.Errorf("superdraco rows %q / %q, want TWR %s and mode superdraco", lines[2], lines[1], super)
	}
	for _, l := range lines {
		if lipgloss.Width(l) > tierTopLeftWidth {
			t.Errorf("row %q is %d cells, over the box's %d", l, lipgloss.Width(l), tierTopLeftWidth)
		}
	}
}

// ADR 0071 decision 7 (#1023): the TWR row's eng: cell reads lit/total on a
// vessel flying a counting landing burn, ends at cell 44 of the box (the value
// column of mode: above it), and is absent on every other vessel and before
// the brake lights.
func TestEngineBoxEngCellOnACountingLandingBurn(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w := descendingMoonCraft(t, 20_000, 120)
	c := w.ActiveCraft()
	twr := func() string { return v.buildEngineBox(w)[2] }
	if row := twr(); strings.Contains(row, "eng:") {
		t.Errorf("unmarked lander TWR row %q carries eng:", row)
	}
	c.Stages[0].LandingThrottle = 3.0 / 9
	c.Landing = &spacecraft.LandingAutopilot{Engaged: true, Phase: spacecraft.PhaseCoast}
	if row := twr(); strings.Contains(row, "eng:") {
		t.Errorf("before the brake lights TWR row %q carries eng:", row)
	}
	c.Landing.Phase = spacecraft.PhaseBrake
	row := twr()
	if !strings.HasSuffix(row, "eng:   3/9") || lipgloss.Width(row) != 44 {
		t.Errorf("counting landing burn TWR row %q is %d cells, want it ending eng:   3/9 at cell 44", row, lipgloss.Width(row))
	}
	if i := strings.Index(row, "eng:"); i != strings.Index(v.buildEngineBox(w)[1], "mode:") {
		t.Errorf("eng: at %d, want under mode: at %d", i, strings.Index(v.buildEngineBox(w)[1], "mode:"))
	}
	c.Stages[0].LandingThrottle = 0.4 // no count of nine
	if row := twr(); strings.Contains(row, "eng:") {
		t.Errorf("a throttle that is no count wrote %q", row)
	}
}

// shipClimbWorld is a Falcon 9 + Dragon on the pad with a drone ship set, throttle
// up and the burn started; step flies one tick of the 9.0 s-kick climb of
// TestRecoveryFlatClimbCutoffNeverLeavesARefusedDrop (the standard one: a landing
// works from about T+2:07).
func shipClimbWorld(t *testing.T) (w *sim.World, c *spacecraft.Spacecraft, step func()) {
	t.Helper()
	deg := math.Pi / 180
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = nil, -1
	c, err = w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Falcon-9-Dragon", ParentBodyID: "earth", Launchpad: true,
		Latitude: sim.DefaultLaunchpadLatitude, LongitudeOffset: sim.DefaultLaunchpadLongitudeEast,
		Recover: []sim.RecoverPick{{Mode: spacecraft.RecoverShip, ShipKm: sim.RecoveryShipDefaultKm}}})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	c.Throttle, c.EngineMode, c.AttitudeMode = 1, spacecraft.EngineMain, spacecraft.BurnRadialOut
	w.StartManualBurn()
	t0 := w.Clock.SimTime
	return w, c, func() {
		switch el := w.Clock.SimTime.Sub(t0).Seconds(); {
		case el >= 9 && el < 11:
			c.PitchTrim = deg
		case el >= 11 && c.AttitudeMode == spacecraft.BurnRadialOut:
			c.AttitudeMode = spacecraft.BurnSurfacePrograde
		case el >= 14 && el < 111:
			c.PitchTrim = 0
		case el >= 111 && el < 124:
			c.PitchTrim = -math.Ceil((el-111)/1.3+0.01) * deg
		case el >= 124:
			c.PitchTrim = -10 * deg
		}
		w.Tick()
	}
}

// ADR 0071 decision 6 (#1022): while a ship-set stage burns and no landing works
// the badge counts to the empty tank, `· core 100% DRY T-2m41s`; from the tick a
// landing works it reads the cutoff clock, `· core 100% T-12s` (bare while only the
// three-engine plan stands and no cutoff is predicted yet), and never DRY T-. The
// tick the first plan stands (the equal case) is checked on each side of the switch.
func TestEngineBoxBadgeCountsToDryUntilALandingWorks(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, c, step := shipClimbWorld(t)
	dry, cut, flips := 0, 0, 0
	was := false
	for i := 0; i < 20000 && c.Stages[0].HeldKg == 0 && c.ManualBurn != nil; i++ {
		step()
		if c.Stages[0].HeldKg > 0 { // the cutoff itself: the badge reads MECO
			break
		}
		works := w.RecoveryLandingWorks(c)
		badge := v.engineBoosterBadge(w, c)
		if works != was {
			flips++
		}
		was = works
		switch secs, haveClock := w.RecoveryCutIn(c); {
		case !works:
			dry++
			tank, _ := c.StageTimeToDry(0, c.EffectiveThrottle())
			if want := " · core 100% DRY " + readout.Countdown(time.Duration(tank*float64(time.Second))); badge != want {
				t.Fatalf("tick %d: no landing works, badge %q, want the tank's clock %q", i, badge, want)
			}
			if dry == 1 { // F3: under the landing autopilot it is a dropped stage on its way down
				c.Landing = &spacecraft.LandingAutopilot{Engaged: true}
				if b := v.engineBoosterBadge(w, c); strings.Contains(b, "DRY T-") {
					t.Fatalf("a stage under the landing autopilot reads %q, want no DRY T-", b)
				}
				c.Landing = nil
			}
		case haveClock:
			cut++
			if want := " · core 100% " + readout.Countdown(time.Duration(secs*float64(time.Second))); badge != want {
				t.Fatalf("tick %d: a landing works, badge %q, want the cutoff clock %q", i, badge, want)
			}
		default:
			if badge != " · core 100%" {
				t.Fatalf("tick %d: a landing works with no cutoff predicted, badge %q, want it bare", i, badge)
			}
		}
	}
	if dry == 0 || cut == 0 || flips != 1 {
		t.Errorf("climb read DRY T- on %d ticks, the cutoff clock on %d, switched %d times; want both and one switch", dry, cut, flips)
	}
}

// `b` in rcs mode blinks the mode: cell amber, without moving it, until the time
// is up or the player leaves rcs.
func TestEngineModeBlinksInRCS(t *testing.T) {
	orig := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(orig)
	theme := launchThemeForTest()
	theme.Warning = lipgloss.NewStyle().Foreground(lipgloss.Color(render.ColorWarning))
	v := NewOrbitView(theme)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	c.EngineMode = spacecraft.EngineRCS
	at := time.UnixMilli(0)
	v.SetBlinkClock(func() time.Time { return at })
	plain := v.buildEngineBox(w)[1]
	v.BlinkEngineMode(3 * time.Second)
	for _, tc := range []struct {
		ms    int64
		mode  spacecraft.EngineMode
		amber bool
	}{
		{150, spacecraft.EngineRCS, false},
		{450, spacecraft.EngineRCS, true},
		{450, spacecraft.EngineMain, false},
		{2999, spacecraft.EngineRCS, true},
		{3000, spacecraft.EngineRCS, false},
	} {
		at, c.EngineMode = time.UnixMilli(tc.ms), tc.mode
		row := v.buildEngineBox(w)[1]
		if got := strings.Contains(row, theme.Warning.Render("rcs")) && strings.Contains(row, theme.Warning.Render("mode:")); got != tc.amber {
			t.Errorf("%d ms, %s: amber = %v, want %v: %q", tc.ms, tc.mode, got, tc.amber, row)
		}
		if tc.mode == spacecraft.EngineRCS && lipgloss.Width(row) != lipgloss.Width(plain) {
			t.Errorf("%d ms: row width %d, want %d", tc.ms, lipgloss.Width(row), lipgloss.Width(plain))
		}
	}
}
