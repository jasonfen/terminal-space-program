// ADR 0051 slice 2a, decision 9 rule C: TARGET's encounter half must
// withhold for a Landed or Crashed ACTIVE craft, using `!Landed &&
// !Crashed`, not the old craftHasOrbit, which the audit found true for
// co-rotation wreckage (C32). This is the box's load-bearing rule.

package screens

import (
	"math"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TestTargetBoxNoTargetIsAllDashes tests buildTargetBox itself, not
// whether its output ever reaches the screen: the builder still
// produces the all-dash form on a no-target World, since callers that
// need its width for clearance math (e.g. LaunchView's
// airScaleColumnBound) call it unconditionally. Since #480, the caller
// that assembles the visible frame (navigationBoxesInOrder) no longer
// places this box at all when nothing is targeted, see
// TestTargetBoxAbsentWithNoTargetPresentWhenSet in
// orbit_target_absence_test.go for that rendered-frame guard, and the
// 2026-09-28 amendment to ADR 0051 in the planning vault for why this
// is safe for TARGET alone.
func TestTargetBoxNoTargetIsAllDashes(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.Target = sim.Target{Kind: sim.TargetNone}
	lines := v.buildTargetBox(w)
	if len(lines) != 5 {
		t.Fatalf("buildTargetBox returned %d lines, want 5 (title + 4 rows)", len(lines))
	}
	if !strings.Contains(lines[0], "TARGET") || !strings.Contains(lines[0], "—") {
		t.Errorf("title with no target = %q, want TARGET  —", lines[0])
	}
	for i, row := range lines[1:] {
		if !strings.Contains(row, "—") {
			t.Errorf("row %d with no target = %q, want dash cells", i+1, row)
		}
	}
}

// TestTargetBoxRuleCWithholdsEncounterHalfWhenCrashed: a Crashed active
// craft (co-rotation wreckage, audit C32) must not show a closing/rel/
// lead/TCA/approach reading, craftHasOrbit reads true for this state,
// so this test would pass vacuously under the OLD predicate; it only
// passes because rule C explicitly checks Crashed.
func TestTargetBoxRuleCWithholdsEncounterHalfWhenCrashed(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Landed = false
	c.Crashed = true
	// A crashed craft's stale co-rotation-like state still reads
	// craftHasOrbit == true today (audit C32); confirm that premise so
	// this test is actually exercising rule C's OWN Crashed check, not
	// merely re-testing something craftHasOrbit already handled.
	if !craftHasOrbit(c) {
		t.Fatal("setup: expected craftHasOrbit to read true for this crashed craft (audit C32's own premise)")
	}
	// A real vessel target with a non-zero relative state, so the
	// encounter cells would print REAL numbers if rule C didn't withhold
	// them, without this, the row reads a dash for the unrelated reason
	// that nothing is targeted at all, and the test proves nothing.
	targetCopy := *c
	targetCopy.ID = c.ID + 1
	targetCopy.Name = "target vessel"
	targetCopy.Landed = false
	targetCopy.Crashed = false
	targetCopy.State.R.X += 5000
	w.Crafts = append(w.Crafts, &targetCopy)
	w.SetTargetCraft(len(w.Crafts) - 1)
	if w.Target.Kind != sim.TargetCraft {
		t.Fatalf("setup: SetTargetCraft did not set a craft target: %+v", w.Target)
	}

	lines := v.buildTargetBox(w)
	rangeRow := lines[1]
	if !strings.HasSuffix(strings.TrimRight(rangeRow, " "), "—") {
		t.Errorf("range row for a Crashed active craft = %q, want rel: — as the trailing cell (rule C withholds the encounter half)", rangeRow)
	}
	tcaRow := lines[4]
	if !strings.HasSuffix(strings.TrimRight(tcaRow, " "), "—") {
		t.Errorf("TCA/approach row for a Crashed active craft = %q, both must be dashed", tcaRow)
	}
}

// TestTargetBoxOwnOrbitalShapeSurvivesWhileLanded: rule C withholds the
// ENCOUNTER half only, the target's own Ap/Pe/incl/Δincl describe the
// target, not the active craft's trajectory, and must still show while
// the active craft is Landed.
func TestTargetBoxOwnOrbitalShapeSurvivesWhileLanded(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Landed = true
	w.Target = sim.Target{Kind: sim.TargetBody, BodyIdx: 1}
	lines := v.buildTargetBox(w)
	shapeRow := lines[2] // Ap/Pe/incl row
	if strings.Count(shapeRow, "—") == 3 {
		t.Errorf("target orbital-shape row while Landed = %q, want the target's own Ap/Pe/incl still populated (only the encounter half is withheld)", shapeRow)
	}
}

// ADR 0063 section 3: after the dock the aim slot still holds the partner's
// retired ID; the box names it with a docked badge and keeps every row dashed.
func TestTargetBoxNamesDockedPartner(t *testing.T) {
	w := portedPairWorld(t, []string{"rcs-tug"}, []string{"nudge-tug"}, orbital.Vec3{X: 0.3}, 0)
	partner := w.Crafts[1].Name
	w.DockCrafts(0, 1)
	v := NewOrbitView(launchThemeForTest())
	lines := v.buildTargetBox(w)
	if !strings.Contains(lines[0], partner+" · docked") {
		t.Errorf("title = %q, want %q", lines[0], partner+" · docked")
	}
	for i, row := range lines[1:] {
		if !strings.Contains(row, "—") {
			t.Errorf("row %d = %q, want dash cells", i+1, row)
		}
	}
}

// stillClosingAt4hWorld targets a copy of the active vessel 10° ahead in an
// orbit 1 km higher: the active vessel gains ~0.08° a lap, so the gap is
// still closing when the 4 h closest-approach search ends.
func stillClosingAt4hWorld(t *testing.T) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	c.Landed, c.Crashed = false, false
	k := c.State.R.Cross(c.State.V)
	k = k.Scale(1 / k.Norm())
	ang := 10 * math.Pi / 180
	rot := func(v orbital.Vec3) orbital.Vec3 {
		return v.Scale(math.Cos(ang)).Add(k.Cross(v).Scale(math.Sin(ang))).Add(k.Scale(k.Dot(v) * (1 - math.Cos(ang))))
	}
	r := c.State.R.Norm()
	tc := *c
	tc.ID, tc.Name = c.ID+1, "target vessel"
	tc.State.R = rot(c.State.R).Scale((r + 1000) / r)
	tc.State.V = rot(c.State.V).Scale(math.Sqrt(r / (r + 1000)))
	w.Crafts = append(w.Crafts, &tc)
	w.SetTargetCraft(len(w.Crafts) - 1)
	return w
}

// TestTargetBoxSaysBeyondWhenStillClosingAt4h (2026-11-03): the search's
// minimum on its far edge is not an approach; TCA reads "> 4h" and approach
// a dash instead of 4:00:00 and the gap at the edge.
func TestTargetBoxSaysBeyondWhenStillClosingAt4h(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w := stillClosingAt4hWorld(t)
	row := strings.TrimRight(ansi.Strip(v.buildTargetBox(w)[4]), " ")
	if !strings.Contains(row, "> 4h") || !strings.HasSuffix(row, "—") {
		t.Errorf("TCA/approach row = %q, want TCA \"> 4h\" and approach —", row)
	}
}

// ADR 0066 decision 4: a landed ghost's co-rotation state looks like an
// ellipse; TARGET dashes Ap/Pe/incl for it as for a landed local vessel, and
// reads them for the same ghost in orbit (the equal case).
func TestTargetBoxDashesApPeInclForLandedGhost(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	relR := orbital.Vec3{X: 7.1e6}
	relV := orbital.Vec3{Y: 7400}
	w.Ghosts = []sim.Ghost{{Owner: "SHA256:gern", CraftID: 7, Name: "Aloft",
		PrimaryID: c.Primary.ID, Pos: w.BodyPosition(c.Primary).Add(relR), RelPos: relR, Vel: relV}}
	w.SetTargetGhost("SHA256:gern", 7)
	shape := func() string { return v.buildTargetBox(w)[2] }
	if got := shape(); strings.Contains(got, "—") {
		t.Fatalf("control: orbiting ghost shape row has dashes: %q", got)
	}
	w.Ghosts[0].Landed = true
	// ADR 0066 decision 9: the dead Ap/Pe/incl row now carries ground:/bearing:
	// for a landed ghost on the active primary; no orbit shape is invented.
	if got := ansi.Strip(shape()); !strings.Contains(got, "ground:") || strings.Contains(got, "Ap:") {
		t.Errorf("landed ghost shape row = %q, want ground:/bearing:, no Ap:", got)
	}
}

// moonSiteDescentWorld: the active vessel flying over the Moon with a site
// aimed; fall=false is a level circular orbit (never meets the ground), true
// is a near-stop that falls onto it.
func moonSiteDescentWorld(t *testing.T, fall bool) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	for _, b := range w.System().Bodies {
		if b.ID == "moon" {
			c.Primary = b
		}
	}
	r := c.Primary.RadiusMeters() + 100000
	vc := math.Sqrt(c.Primary.GravitationalParameter() / r)
	c.State.R = orbital.Vec3{X: r}
	c.State.V = orbital.Vec3{Y: vc}
	if fall {
		c.State.V = orbital.Vec3{Y: 0.2 * vc}
	}
	c.CurrentAttitudeDir = orbital.Vec3{X: 1}
	// The site sits 1 deg north and 2 deg east of the ground under the vessel (the
	// fixture used to hard-code lon 2, which only lay under it while the Moon's lon 0
	// was not on the near side).
	lat, lon := render.WorldToBodyFixed(c.Primary, render.Vec3{X: 1}, w.Clock.SimTime)
	w.Sites = append(w.Sites, sim.Site{ID: 1, Body: c.Primary.EnglishName, System: w.System().Name, LatDeg: lat + 1, LonDeg: lon + 2, Name: "Test site"})
	w.NextSiteID = 1
	w.SetTargetSite(1)
	return w
}

// ADR 0066 decisions 9 and 10: a site target on the active primary while
// flying reads ground/bearing from orbit, dashes miss/cross and keeps lead:
// until the path meets the ground, then lpd:, miss: and cross: read numbers.
func TestTargetBoxLandBesideRows(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	fall := func(f bool) func(*testing.T) *sim.World {
		return func(t *testing.T) *sim.World { return moonSiteDescentWorld(t, f) }
	}
	cases := []struct {
		name         string
		build        func(*testing.T) *sim.World
		wantLead     string
		wantNoLpd    bool
		missCrossNum bool
		wantPlanTag  bool // ADR 0066 decision 21: a planted deorbit reads its stop, tagged
		wantPass     bool // ADR 0078 decision 1: TCA: and a (pass) cross offset, miss: a dash
	}{
		{"orbit: ground and bearing, TCA and the pass offset, miss dash", fall(false), "TCA:", true, false, false, true},
		{"falling: lpd, miss and cross read numbers", fall(true), "lpd:", false, true, false, false},
		{"deorbit planted: the planned stop, tagged (plan), lead kept", moonSitePlanWorld, "lead:", true, true, true, false},
	}
	for _, tc := range cases {
		w := tc.build(t)
		lines := v.buildTargetBox(w)
		if len(lines) != 5 {
			t.Fatalf("%s: %d lines, want 5 (the box never moves)", tc.name, len(lines))
		}
		if g := ansi.Strip(lines[2]); !strings.Contains(g, "ground:") || !strings.Contains(g, "bearing:") || strings.Contains(g, "—") {
			t.Errorf("%s: ground row = %q, want two numbers", tc.name, g)
		}
		if l := ansi.Strip(lines[3]); !strings.Contains(l, tc.wantLead) || (tc.wantNoLpd && strings.Contains(l, "lpd:")) {
			t.Errorf("%s: lead row = %q, want %q", tc.name, l, tc.wantLead)
		}
		m := ansi.Strip(lines[4])
		hasNum := !strings.Contains(m, "—")
		if !strings.Contains(m, "miss:") || !strings.Contains(m, "cross:") || hasNum != tc.missCrossNum {
			t.Errorf("%s: miss row = %q, numbers wanted=%v", tc.name, m, tc.missCrossNum)
		}
		if pass := strings.HasSuffix(strings.TrimRight(m, " "), "(pass)"); pass != tc.wantPass {
			t.Errorf("%s: miss row = %q, (pass) suffix wanted=%v", tc.name, m, tc.wantPass)
		}
		if tc.wantPass && (!strings.Contains(ansi.Strip(lines[3]), "T-") || strings.Contains(m, "miss:  —") == false) {
			t.Errorf("%s: TCA row %q / miss row %q, want a T- countdown and a dash miss:", tc.name, ansi.Strip(lines[3]), m)
		}
		for i, ln := range lines {
			if lipgloss.Width(ln) > tierRightWidth {
				t.Errorf("%s: row %d is %d cells, over the tier's %d (the box never grows)", tc.name, i, lipgloss.Width(ln), tierRightWidth)
			}
		}
		if tagged := strings.HasSuffix(strings.TrimRight(m, " "), "(plan)"); tagged != tc.wantPlanTag {
			t.Errorf("%s: miss row = %q, (plan) tag wanted=%v", tc.name, m, tc.wantPlanTag)
		}
	}
}

// moonSitePlanWorld is a Lander in a 100 km equatorial orbit with a site on its
// ground track 60 degrees ahead and a deorbit planted onto it (N).
func moonSitePlanWorld(t *testing.T) *sim.World {
	t.Helper()
	w := moonSiteDescentWorld(t, false)
	c := w.ActiveCraft()
	st, _ := spacecraft.BuildModule(spacecraft.StageModuleLanderID)
	c.Stages = st
	c.SyncFields()
	c.Crewed, c.Controllable = true, true
	c.State.M = c.TotalMass()
	ahead := orbital.Vec3{X: math.Cos(math.Pi / 3), Y: math.Sin(math.Pi / 3)}
	lat, lon := render.WorldToBodyFixed(c.Primary, render.Vec3{X: ahead.X, Y: ahead.Y}, w.Clock.SimTime)
	w.Sites[0].LatDeg, w.Sites[0].LonDeg = lat, lon
	if _, err := w.PlanDeorbitOntoSite(); err != nil {
		t.Fatalf("PlanDeorbitOntoSite: %v", err)
	}
	return w
}

// Landed (not flying) the rows keep the box's plain Ap/TCA labels.
func TestTargetBoxLandBesideAbsentWhileLanded(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w := moonSiteDescentWorld(t, false)
	w.ActiveCraft().Landed = true
	for _, row := range v.buildTargetBox(w) {
		if strings.Contains(row, "ground:") || strings.Contains(row, "miss:") {
			t.Errorf("landed vessel shows a land-beside row: %q", ansi.Strip(row))
		}
	}
}

// ADR 0066 decision 7: a site that no longer resolves keeps the lock and the
// title says so, as for an unresolved ghost (F4).
func TestTargetBoxVanishedSiteSaysNotYetResolved(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w := moonSiteDescentWorld(t, false)
	w.Target = sim.Target{Kind: sim.TargetSite, SiteID: 99, GhostOwner: "p"}
	if title := ansi.Strip(v.buildTargetBox(w)[0]); !strings.Contains(title, "pending target lock (not yet resolved)") {
		t.Errorf("title = %q, want the pending name plus (not yet resolved)", title)
	}
}

// F8 (ADR 0066 batch review): miss: is signed, + long and U+2212 short, so its
// value never overruns label2 and cross: starts where bearing: does (ADR 0051
// decision 4). Own function: the table above drives a World, this one a LandBeside
// by value so 9.99 km, 10 km and 999 km are exact. The zero case reads "0 m"
// unsigned, like cross: does.
func TestLandMissRowSignAndAlignment(t *testing.T) {
	col := func(row, label string) int {
		s := ansi.Strip(row)
		return lipgloss.Width(s[:strings.Index(s, label)])
	}
	ground := chipRow2(targetCols, "ground:", "67.80 km", "bearing:", "63°")
	for _, tc := range []struct {
		missM float64
		want  string
	}{
		{9990, "+9.990 km"}, {10000, "+10.00 km"}, {999e3, "+999.0 km"},
		{-9990, "\u22129.990 km"}, {-10000, "\u221210.00 km"}, {-999e3, "\u2212999.0 km"},
		{0, "miss:  0 m"}, {-0.4, "miss:  0 m"}, {0.4, "miss:  0 m"}, // a value that rounds to 0 m has no side
	} {
		for _, planned := range []bool{false, true} {
			row := ansi.Strip(landMissRow(sim.LandBeside{MissOK: true, MissM: tc.missM, CrossM: 30310, Planned: planned}, nil))
			if !strings.Contains(row, tc.want) || strings.Contains(row, "long") || strings.Contains(row, "short") {
				t.Errorf("miss %g plan=%v: row %q, want %q and no long/short word", tc.missM, planned, row, tc.want)
			}
			if c, b := col(row, "cross:"), col(ground, "bearing:"); c != b {
				t.Errorf("miss %g plan=%v: cross: at col %d, bearing: at %d: %q", tc.missM, planned, c, b, row)
			}
			if planned && !strings.HasSuffix(row, "(plan)") {
				t.Errorf("miss %g: row %q lost its (plan) tag", tc.missM, row)
			}
			if math.Abs(tc.missM) < 1 {
				if got := ansi.Strip(landCrossLabel(sim.LandBeside{MissOK: true, CrossM: tc.missM})); got != "0 m" {
					t.Errorf("cross %g: %q, want an unsided 0 m", tc.missM, got)
				}
			}
		}
	}
}

// The F1 glossary row says what the miss: sign means (docs/controls.md is pinned
// in help_keymap_test.go).
func TestHelpGlossaryMissSign(t *testing.T) {
	for _, s := range helpSections {
		for _, r := range s.rows {
			if strings.HasPrefix(r[0], "ground / miss") {
				if !strings.Contains(r[1], "+ is long, past the site; \u2212 is short of it") || !strings.Contains(r[1], "TCA: replaces lead:") || !strings.Contains(r[1], "tagged (pass)") {
					t.Errorf("F1 miss row lacks the sign meaning or the TCA/(pass) cells: %q", r[1])
				}
				return
			}
		}
	}
	t.Fatal("F1 has no ground / miss row")
}

// The landing aim shows as aim: on TARGET's miss/cross row, only while it is
// set, spelled as the LANDING chip spells it when that fits the third cell,
// else along (or across when along is 0). ADR 0051: the box keeps 5 lines and
// no row grows past the tier (a wider row widens the box and shifts its edge).
func TestTargetBoxAimCell(t *testing.T) {
	for _, tc := range []struct {
		name          string
		along, across float64
		want          string // "" = no aim cell
	}{
		{"none", 0, 0, ""},
		{"along only", -10, 0, "aim:   −10 m"},
		{"across only", 0, 10, "aim:   10 m R"},
		{"across only left", 0, -10, "aim:   10 m L"},
		{"both too wide: along", -10, 10, "aim:   −10 m"},
		{"worst case both: along", -1250, 250, "aim:   −1.250 km"},
		{"tiny across", 0, 0.4, "aim:   0 m"}, // set but rounds to 0 m: the cell still says so
	} {
		v := NewOrbitView(launchThemeForTest())
		w := moonSiteDescentWorld(t, false)
		w.ActiveCraft().Landing = &spacecraft.LandingAutopilot{AimAlongM: tc.along, AimAcrossM: tc.across}
		rows := v.buildTargetBox(w)
		if len(rows) != targetBoxMaxLines {
			t.Fatalf("%s: %d rows, want %d", tc.name, len(rows), targetBoxMaxLines)
		}
		last := ansi.Strip(rows[len(rows)-1])
		if tc.want == "" && strings.Contains(last, "aim:") {
			t.Errorf("%s: unexpected aim cell in %q", tc.name, last)
		}
		if tc.want != "" && !strings.Contains(last, tc.want) {
			t.Errorf("%s: row %q lacks %q", tc.name, last, tc.want)
		}
		if got := lipgloss.Width(last); got > tierRightWidth-2 {
			t.Errorf("%s: row is %d cells, wider than the tier's %d: it would widen the box", tc.name, got, tierRightWidth-2)
		}
	}
	if full := landAimLabel(-10, 10); full != "−10 m  10 m R" {
		t.Errorf("shared spelling = %q", full)
	}
}
