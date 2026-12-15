package tui

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

func pressKey(a *App, r rune) (tea.Model, tea.Cmd) {
	return a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
}

// #282: guarded keys refuse inconsistently — some (the settings host-guard)
// toast a clear reason, others do nothing at all. [E] end-flight on a live
// (non-crashed) vessel was one of the two named cases: it swallowed the key
// with no feedback, so a player couldn't tell "not applicable now" from
// "broken" or "host-gated". Every branch of the end-flight trigger must now
// say something.
func TestEndFlightRefusesLiveVessel(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := a.world.ActiveCraft()
	if c == nil {
		t.Fatal("fresh world has no active craft")
	}
	c.Crashed = false

	pressKey(a, 'E')

	if cardKindUp(a, cardEndFlight) {
		t.Fatal("[E] armed the end-flight confirm on a live vessel")
	}
	if a.statusMsg != "end flight: vessel is not wreckage" {
		t.Errorf("statusMsg = %q, want %q", a.statusMsg, "end flight: vessel is not wreckage")
	}
}

// TestEndFlightArmsConfirmForCrashedVessel is the control: the existing
// happy path (Crashed vessel opens the y/n prompt) must still work
// unchanged by the refusal fix.
func TestEndFlightArmsConfirmForCrashedVessel(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := a.world.ActiveCraft()
	if c == nil {
		t.Fatal("fresh world has no active craft")
	}
	c.Crashed = true

	pressKey(a, 'E')

	if !cardKindUp(a, cardEndFlight) {
		t.Fatal("[E] on a crashed vessel did not arm the end-flight confirm")
	}
}

// TestEndFlightRefusesNoVessel covers the other ActiveCraft() nil edge —
// reachable after end-flight has already removed the last vessel from the
// slate. "vessel is not wreckage" would be a nonsensical thing to say when
// there is no vessel at all, so this gets its own reason.
func TestEndFlightRefusesNoVessel(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.Crafts = nil
	a.world.ActiveCraftIdx = 0

	pressKey(a, 'E')

	if cardKindUp(a, cardEndFlight) {
		t.Fatal("[E] armed the end-flight confirm with no active craft")
	}
	if a.statusMsg != "end flight: no vessel" {
		t.Errorf("statusMsg = %q, want %q", a.statusMsg, "end flight: no vessel")
	}
}

// #282 review finding: [K] plan-rendezvous-nudge was originally fixed by
// adding an `a.active != screenOrbit` guard alongside the (correct)
// CraftVisibleHere() guard. That was wrong — on main, K carries no
// `a.active == screenOrbit` check (unlike its sibling planning keys), and
// the KeyMsg dispatcher only lets screenOrbit/screenBodyInfo/screenMissions
// fall through to this switch (every other screen — Menu, Spawn, Settings,
// Controls, VAB, Saves, Session, Maneuver, Help, Porkchop, Boss — early-
// returns above it). So K has always worked from body-info and missions too;
// the "orbit view only" refusal silently narrowed a working keybinding
// instead of fixing a silent no-op. These tests pin that K still reaches
// PlanRendezvousNudge (rather than being refused up front) from those two
// screens — using a fresh world with no target, so the reachable code path
// is proven by getting the domain error ("no vessel target") rather than
// the screen-gate refusal.
func TestPlanRendezvousReachesPlannerFromBodyInfo(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.active = screenBodyInfo

	pressKey(a, 'K')

	if a.statusMsg != "rendezvous: no vessel target — [t] to target it" {
		t.Errorf("statusMsg = %q, want %q (K must reach PlanRendezvousNudge from body-info, not be screen-gated)", a.statusMsg, "rendezvous: no vessel target — [t] to target it")
	}
	if a.active != screenBodyInfo {
		t.Errorf("active screen changed to %v", a.active)
	}
}

func TestPlanRendezvousReachesPlannerFromMissions(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.active = screenMissions

	pressKey(a, 'K')

	if a.statusMsg != "rendezvous: no vessel target — [t] to target it" {
		t.Errorf("statusMsg = %q, want %q (K must reach PlanRendezvousNudge from missions, not be screen-gated)", a.statusMsg, "rendezvous: no vessel target — [t] to target it")
	}
	if a.active != screenMissions {
		t.Errorf("active screen changed to %v", a.active)
	}
}

// TestPlanRendezvousRefusesCraftNotVisibleFromBodyInfoAndMissions pins that
// the legitimate #282 guard (CraftVisibleHere) still applies uniformly no
// matter which of the three reachable screens (orbit/body-info/missions) K
// is pressed from — that guard was always load-bearing, unlike the removed
// screen gate.
func TestPlanRendezvousRefusesCraftNotVisibleFromBodyInfoAndMissions(t *testing.T) {
	cases := []struct {
		name   string
		screen screenID
	}{
		{"body-info", screenBodyInfo},
		{"missions", screenMissions},
	}
	for _, tc := range cases {
		screen := tc.screen
		t.Run(tc.name, func(t *testing.T) {
			a, err := New(nil)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if len(a.world.Systems) < 2 {
				t.Skip("need a second loaded system to browse away from the craft's own")
			}
			a.world.CycleSystem() // browse away from the active craft's bound system
			if a.world.CraftVisibleHere() {
				t.Fatal("test setup: craft is still visible after CycleSystem")
			}
			a.active = screen

			pressKey(a, 'K')

			if a.statusMsg != "rendezvous: vessel not in this system" {
				t.Errorf("statusMsg = %q, want %q", a.statusMsg, "rendezvous: vessel not in this system")
			}
		})
	}
}

func TestPlanRendezvousRefusesCraftNotVisible(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(a.world.Systems) < 2 {
		t.Skip("need a second loaded system to browse away from the craft's own")
	}
	a.active = screenOrbit
	a.world.CycleSystem() // browse away from the active craft's bound system
	if a.world.CraftVisibleHere() {
		t.Fatal("test setup: craft is still visible after CycleSystem")
	}

	pressKey(a, 'K')

	if a.statusMsg != "rendezvous: vessel not in this system" {
		t.Errorf("statusMsg = %q, want %q", a.statusMsg, "rendezvous: vessel not in this system")
	}
}

// #282 sweep: PlanTransfer [H], PlanIncl [I], PlanCircularize [C], and
// RefinePlan [R] share PlanRendezvous's exact "if CraftVisibleHere() { ...
// }" no-else shape in the same input path — same silent no-op when the
// player is browsing a system their vessel isn't bound to. Table-driven
// since the fix is identical for each key.
func TestPlanningKeysRefuseWhenCraftNotVisible(t *testing.T) {
	cases := []struct {
		name string
		key  rune
		want string
	}{
		{"PlanTransfer", 'H', "transfer: vessel not in this system"},
		{"PlanIncl", 'I', "inclination: vessel not in this system"},
		{"PlanCircularize", 'C', "circularize: vessel not in this system"},
		{"PlanRendezvous", 'K', "rendezvous: vessel not in this system"},
		{"PlanDeorbit", 'N', "deorbit: vessel not in this system"},
		{"RefinePlan", 'R', "refine: vessel not in this system"},
		{"Maneuver", 'm', "maneuver: vessel not in this system"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := New(nil)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if len(a.world.Systems) < 2 {
				t.Skip("need a second loaded system to browse away from the craft's own")
			}
			a.active = screenOrbit
			a.world.CycleSystem()
			if a.world.CraftVisibleHere() {
				t.Fatal("test setup: craft is still visible after CycleSystem")
			}
			startScreen := a.active

			pressKey(a, tc.key)

			if a.statusMsg != tc.want {
				t.Errorf("statusMsg = %q, want %q", a.statusMsg, tc.want)
			}
			if a.active != startScreen {
				t.Errorf("active screen changed to %v on a refused key", a.active)
			}
		})
	}
}

// TestPorkchopRefusesReasons: the porkchop key on the orbit screen has two
// independent state guards (a visible vessel and a selected body) that used
// to fail silently together. Each must name itself.
func TestPorkchopRefusesReasons(t *testing.T) {
	t.Run("craft not visible", func(t *testing.T) {
		a, err := New(nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if len(a.world.Systems) < 2 {
			t.Skip("need a second loaded system to browse away from the craft's own")
		}
		a.active = screenOrbit
		a.selectedBody = 1
		a.world.CycleSystem()

		pressKey(a, 'P')

		if a.statusMsg != "porkchop: vessel not in this system" {
			t.Errorf("statusMsg = %q, want %q", a.statusMsg, "porkchop: vessel not in this system")
		}
		if a.active != screenOrbit {
			t.Errorf("active screen changed to %v on a refused [P]", a.active)
		}
	})

	t.Run("no target", func(t *testing.T) {
		a, err := New(nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		a.active = screenOrbit
		a.world.ClearTarget()
		a.selectedBody = 2 // a cursor on a body must not stand in for a target

		pressKey(a, 'P')

		want := "porkchop: no target, press t to aim at a planet"
		if a.statusMsg != want {
			t.Errorf("statusMsg = %q, want %q", a.statusMsg, want)
		}
		if a.active != screenOrbit {
			t.Errorf("active screen changed to %v on a refused [P]", a.active)
		}
	})
}

// TestRendezvousRefusalLabelsOnce (see app_rendezvous_refusal_test.go)
// already pins that a K refusal must carry the "rendezvous:" label exactly
// once. Sanity-check here that the surviving visibility guard obeys the
// same rule when triggered from a non-orbit screen (missions), not just
// from orbit.
func TestPlanRendezvousRefusalLabelStillSingular(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(a.world.Systems) < 2 {
		t.Skip("need a second loaded system to browse away from the craft's own")
	}
	a.world.CycleSystem()
	if a.world.CraftVisibleHere() {
		t.Fatal("test setup: craft is still visible after CycleSystem")
	}
	a.active = screenMissions
	pressKey(a, 'K')
	if n := strings.Count(a.statusMsg, "rendezvous:"); n != 1 {
		t.Errorf("status %q carries the rendezvous label %d times, want exactly 1", a.statusMsg, n)
	}
}

// item-3 UX batch (controls finding 10): [G] auto-warp
// used to no-op silently when no burn was eligible. It must now refuse
// out loud like every sibling guard.
func TestAutoWarpRefusesNoEligibleBurn(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.world.AutoWarpEligible() {
		t.Skip("fresh world unexpectedly has an eligible burn")
	}

	pressKey(a, 'G')

	if a.statusMsg != "auto-warp: no burn planned to warp to" {
		t.Errorf("statusMsg = %q, want %q", a.statusMsg, "auto-warp: no burn planned to warp to")
	}
	if a.world.AutoWarpEngaged() {
		t.Fatal("[G] engaged Auto-Warp with no eligible burn")
	}
}

// item-3 UX batch (controls finding 10): a number key for an empty
// vessel slot used to no-op silently. A fresh world has exactly one
// craft at slot 1, so slot 2 must refuse.
func TestCraftSlotRefusesEmptySlot(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(a.world.Crafts) != 1 {
		t.Skip("fresh world does not have exactly one craft")
	}

	pressKey(a, '2')

	if a.statusMsg != "vessel: no vessel in slot 2" {
		t.Errorf("statusMsg = %q, want %q", a.statusMsg, "vessel: no vessel in slot 2")
	}
}

// TestCraftSlotJumpsOccupiedSlot is the control: the existing happy
// path (slot 1, which always exists) must still work unchanged.
func TestCraftSlotJumpsOccupiedSlot(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	pressKey(a, '1')

	if a.statusMsg != "" {
		t.Errorf("statusMsg = %q, want no refusal for an occupied slot", a.statusMsg)
	}
}

// item-3 UX batch (controls findings 6 / 10): tilt / yaw used to no-op
// silently outside the tilted view — the review found that
// indistinguishable from a broken key. Table-driven since the fix is
// identical for all four. ADR 0052 decision 4 moved them from
// shift+arrows to > < (tilt) and { } (yaw).
func TestTiltAndYawRefuseOutsideTiltedView(t *testing.T) {
	cases := []struct {
		name string
		key  rune
		want string
	}{
		{"TiltUp", '>', "tilt: only in the follow or tilted view, [v] cycles"},
		{"TiltDown", '<', "tilt: only in the follow or tilted view, [v] cycles"},
		{"YawLeft", '{', "yaw: only in the follow or tilted view, [v] cycles"},
		{"YawRight", '}', "yaw: only in the follow or tilted view, [v] cycles"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := New(nil)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			// A fresh world defaults to ViewTilted (see
			// TestYawKeysNudgePhi) — force a non-tilted view so this
			// exercises the refusal path, not the nudge path.
			a.world.ViewMode = sim.ViewTop

			pressRune(a, tc.key)

			if a.statusMsg != tc.want {
				t.Errorf("statusMsg = %q, want %q", a.statusMsg, tc.want)
			}
		})
	}
}

// TestTiltWorksInTiltedView is the control: the existing happy path
// (tilt nudges θ while ViewTilted is active) must still work unchanged
// by the outside-the-view refusal fix.
func TestTiltWorksInTiltedView(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.ViewMode = sim.ViewTilted

	pressRune(a, '>')

	if !strings.HasPrefix(a.statusMsg, "view: Tilted") {
		t.Errorf("statusMsg = %q, want a %q-prefixed tilt readout", a.statusMsg, "view: Tilted")
	}
}

// In Follow, > and < raise and lower the camera above your orbit in 5 degree
// steps from 35 (Jason, 2026-12-14: why can't I change the camera's
// inclination?), and say where it is; Tilted's own angle is left alone.
func TestTiltRaisesTheFollowCamera(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.world.ViewMode = sim.ViewFollow
	theta := a.world.ViewTilt.Theta
	pressRune(a, '>')
	if got := a.world.FollowLiftDeg(); got != 40 {
		t.Errorf("> in Follow: camera %g deg above the orbit, want 40", got)
	}
	if a.statusMsg != "view: Follow 40° above your orbit" {
		t.Errorf("statusMsg = %q, want the Follow lift readout", a.statusMsg)
	}
	pressRune(a, '<')
	pressRune(a, '<')
	if got := a.world.FollowLiftDeg(); got != 30 {
		t.Errorf("< < in Follow: camera %g deg, want 30", got)
	}
	// below the orbit too (Jason, 2026-12-15): 0 still reads above, then below
	for i := 0; i < 6; i++ {
		pressRune(a, '<')
	}
	if a.statusMsg != "view: Follow 0° above your orbit" {
		t.Errorf("at 0: statusMsg = %q", a.statusMsg)
	}
	pressRune(a, '<')
	if got := a.world.FollowLiftDeg(); got != -5 || a.statusMsg != "view: Follow 5° below your orbit" {
		t.Errorf("one more <: lift %g, statusMsg %q, want -5 and 5° below", got, a.statusMsg)
	}
	if a.world.ViewTilt.Theta != theta {
		t.Errorf("Follow's tilt moved Tilted's angle to %g", a.world.ViewTilt.Theta)
	}
}

// Audit 2026-10-18 #2: the w/s/a/d/q/e, W/S and A attitude keys dereferenced
// ActiveCraft() with no nil check, so any of them on an empty slate (after
// end-flight removed the last vessel) crashed the process.
func TestAttitudeKeysRefuseNoVessel(t *testing.T) {
	for _, r := range []rune{'w', 's', 'a', 'd', 'q', 'e', 'W', 'S', 'A'} {
		a, err := New(nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		a.world.Crafts = nil
		a.world.ActiveCraftIdx = 0

		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("key %q panicked on an empty slate: %v", r, p)
				}
			}()
			pressKey(a, r)
		}()
	}
}

// ADR 0066 decision 21: N plants the deorbit burn and flashes it; the footer
// lines are facts only; a second burn blocks it but its own node does not.
func TestDeorbitKeyFlashAndRefusals(t *testing.T) {
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.active = screenOrbit
	w := a.world
	c := w.ActiveCraft()
	for _, b := range w.System().Bodies {
		if b.ID == "moon" {
			c.Primary = b
		}
	}
	st, _ := spacecraft.BuildModule(spacecraft.StageModuleLanderID)
	c.Stages = st
	c.SyncFields()
	c.Nodes, c.Landed, c.Crewed, c.Controllable = nil, false, true, true
	r := c.Primary.RadiusMeters() + 100000
	c.State.R = orbital.Vec3{X: r}
	c.State.V = orbital.Vec3{Y: math.Sqrt(c.Primary.GravitationalParameter() / r)}
	c.State.M = c.TotalMass()
	lat, lon := render.WorldToBodyFixed(c.Primary, render.Vec3{X: 0.5, Y: math.Sqrt(3) / 2}, w.Clock.SimTime)
	w.Sites = append(w.Sites, sim.Site{ID: 1, Body: c.Primary.EnglishName, System: w.System().Name, LatDeg: lat, LonDeg: lon, Name: "Lander-1 site"})
	w.NextSiteID = 1

	w.RecordingsDir = t.TempDir()
	if err := w.OpenActiveRecording(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.CloseRecording)
	refusedRows := func() int { // Fix J: one recording row per refused press, none for a plant
		n := 0
		files, _ := filepath.Glob(filepath.Join(w.RecordingsDir, "*.txt"))
		for _, f := range files {
			b, _ := os.ReadFile(f)
			n += strings.Count(string(b), "deorbit refused: ")
		}
		return n
	}
	pressKey(a, 'N')
	if a.statusMsg != "deorbit: no site targeted, press t" {
		t.Errorf("no target: %q", a.statusMsg)
	}
	if n := refusedRows(); n != 1 {
		t.Errorf("refused rows after a refusal = %d, want 1", n)
	}
	w.SetTargetSite(1)
	pressKey(a, 'N')
	if n := refusedRows(); n != 1 {
		t.Errorf("a plant wrote a refusal row: %d", n)
	}
	if !strings.HasPrefix(a.statusMsg, "deorbit onto Lander-1 site → ") || !strings.Contains(a.statusMsg, " m/s retro in ") || !strings.Contains(a.statusMsg, ", stop ") {
		t.Errorf("flash = %q, want deorbit onto <site> → N m/s retro in T, stop D long|short", a.statusMsg)
	}
	if len(c.Nodes) != 1 {
		t.Fatalf("%d nodes, want 1", len(c.Nodes))
	}
	w.PlanNode(sim.ManeuverNode{Mode: spacecraft.BurnRetrograde, DV: 10, Event: spacecraft.TriggerNextApo, AdvisoryKey: sim.AdvisoryKeyEntry}) // a boostback's entry burn is N's too
	pressKey(a, 'N')                                                                                                                           // its own node does not block it
	if len(c.Nodes) != 1 || strings.Contains(a.statusMsg, "already planted") {
		t.Errorf("second N: %d nodes, %q, want it to replace its own node", len(c.Nodes), a.statusMsg)
	}
	w.PlanNode(sim.ManeuverNode{Mode: spacecraft.BurnPrograde, DV: 10, Event: spacecraft.TriggerNextApo})
	pressKey(a, 'N')
	if !strings.HasPrefix(a.statusMsg, "deorbit: a burn is already planted (") || !strings.HasSuffix(a.statusMsg, "); clear it in [m] first") {
		t.Errorf("with another burn: %q", a.statusMsg)
	}
	if n := refusedRows(); n != 2 {
		t.Errorf("refused rows after the second refusal = %d, want 2", n)
	}
}

// The off-track refusal words: the angle and when the ground brings the site
// under the track, or the latitude the orbit never leaves.
func TestDeorbitRefusalWords(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&sim.DeorbitOffTrackError{OffDeg: 4.2, Reaches: true, UnderIn: 7*time.Hour + 40*time.Minute}, "site 4.2° off your track, under it in 7h40m"},
		{&sim.DeorbitOffTrackError{OffDeg: 80, LatDeg: -78, ReachDeg: 51.6}, "site at 78°S, your orbit reaches 51.6°"},
		{sim.ErrDeorbitFalling, "already falling, fly miss:"},
		{&sim.BoostbackNoLandingError{CueAltM: 163225}, "landing burn lights 163.2 km up"}, // ADR 0069 decision 14
		{sim.ErrBoostbackNoSolution, "no boostback lands on the site"},
		{&sim.BoostbackShortError{Need: 3742, Have: 2934}, "needs 3742 m/s, stage has 2934 m/s"},
	} {
		if got := deorbitRefusal(tc.err); got != tc.want {
			t.Errorf("deorbitRefusal = %q, want %q", got, tc.want)
		}
	}
	// the boostback footer (decision 14): same shape as the deorbit's, no "retro"
	for _, tc := range []struct {
		plan sim.DeorbitPlan
		want string
	}{
		{sim.DeorbitPlan{Site: "LZ-1", DV: 1343, In: 4 * time.Second, LongM: -12, Boostback: true}, "boostback onto LZ-1 → 1343 m/s in 4s, stop 12 m short"},
		{sim.DeorbitPlan{Site: "LZ-1", DV: 1343, In: 4 * time.Second, LongM: -12, Boostback: true, EntryDV: 670}, "boostback onto LZ-1 → 1343 m/s in 4s, stop 12 m short, entry 670 m/s"},
		{sim.DeorbitPlan{Site: "LZ-1", DV: 1343, In: 4 * time.Second, LongM: -12}, "deorbit onto LZ-1 → 1343 m/s retro in 4s, stop 12 m short"},
	} {
		if got := deorbitFlash(&tc.plan); got != tc.want {
			t.Errorf("deorbitFlash = %q, want %q", got, tc.want)
		}
	}
}
