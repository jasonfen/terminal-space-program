package sim

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// v0.21 Slice 2 (ADR 0025) — the sim→missions seam. missionEvalContext
// snapshots Active-Vessel + world state into the read-only EvalContext the
// evaluator consumes. These tests prove every field is wired from real
// World state (including the resource/outcome fields no kind reads yet).

func TestMissionEvalContextSnapshotsActiveCraft(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	// Arrange a distinctive landed + noded + targeted + staged state.
	c.Landed = true
	c.LandedLatDeg, c.LandedLonDeg = 28.6, -80.6
	c.Crashed = false
	c.Nodes = append(c.Nodes, ManeuverNode{PrimaryID: c.Primary.ID})
	w.Target = spacecraft.Target{Kind: spacecraft.TargetBody, BodyIdx: 1}
	w.stagedThisSession = true

	ctx := w.missionEvalContext()

	if ctx.PrimaryID != c.Primary.ID {
		t.Errorf("PrimaryID: got %q want %q", ctx.PrimaryID, c.Primary.ID)
	}
	if !ctx.Landed {
		t.Error("Landed not propagated")
	}
	if ctx.SurfaceLatDeg != 28.6 || ctx.SurfaceLonDeg != -80.6 {
		t.Errorf("surface coords: got (%v,%v) want (28.6,-80.6)", ctx.SurfaceLatDeg, ctx.SurfaceLonDeg)
	}
	if ctx.FuelKg != c.ActiveStageFuel() {
		t.Errorf("FuelKg: got %v want %v", ctx.FuelKg, c.ActiveStageFuel())
	}
	if ctx.MonopropKg != c.Monoprop {
		t.Errorf("MonopropKg: got %v want %v", ctx.MonopropKg, c.Monoprop)
	}
	if ctx.DvBudget != c.RemainingDeltaV() {
		t.Errorf("DvBudget: got %v want %v", ctx.DvBudget, c.RemainingDeltaV())
	}
	if !ctx.HasNode {
		t.Error("HasNode not set with a planted node")
	}
	if !ctx.HasTarget {
		t.Error("HasTarget not set with a body target")
	}
	if !ctx.Staged {
		t.Error("Staged not propagated")
	}
}

// TestMissionEvalContextRendezvousRelativeState — a craft target feeds the
// instantaneous range / closing speed used by the rendezvous kind. A
// co-located twin yields ~0 separation and ~0 relative speed.
func TestMissionEvalContextRendezvousRelativeState(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	active := w.ActiveCraft()
	twin := *active // co-located second vessel, same primary/state
	twin.ID = active.ID + 1000
	w.Crafts = append(w.Crafts, &twin)
	w.Target = spacecraft.Target{Kind: spacecraft.TargetCraft, CraftID: twin.ID}

	ctx := w.missionEvalContext()
	if !ctx.HasTargetCraft {
		t.Fatal("HasTargetCraft not set with a craft target")
	}
	if ctx.TargetRangeM > 1 {
		t.Errorf("co-located range: got %v m, want ~0", ctx.TargetRangeM)
	}
	if ctx.TargetRelSpeedMs > 0.001 {
		t.Errorf("co-located rel speed: got %v m/s, want ~0", ctx.TargetRelSpeedMs)
	}
}

// TestTickPassesLandAtBody — the integration path: a land_at_body mission
// passes through Tick→evaluateMissions once the active craft is Landed on
// the named primary.
func TestTickPassesLandAtBody(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	w.Missions = []missions.Mission{{
		ID: "land-anywhere",
		Objectives: []missions.Objective{
			{Kind: missions.KindLandAtBody, Params: missions.Params{PrimaryID: c.Primary.ID}},
		},
	}}
	c.Landed = true
	w.Tick()
	if w.Missions[0].Status != missions.Passed {
		t.Fatalf("land_at_body after landing: got %v, want Passed", w.Missions[0].Status)
	}
}

// TestMissionEvalContextTargetBodyID — #426: TargetBodyID resolves the
// bound World.Target body by catalog ID (not the raw body-slice index) so
// the missions package can gate an event objective on "aimed at the Moon"
// without duplicating the sys.Bodies[idx] lookup.
func TestMissionEvalContextTargetBodyID(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	moonIdx := findBodyIdx(t, w, "moon")
	w.Target = spacecraft.Target{Kind: spacecraft.TargetBody, BodyIdx: moonIdx}
	if got := w.missionEvalContext().TargetBodyID; got != "moon" {
		t.Errorf("TargetBodyID with Moon bound: got %q, want %q", got, "moon")
	}

	mercuryIdx := findBodyIdx(t, w, "mercury")
	w.Target = spacecraft.Target{Kind: spacecraft.TargetBody, BodyIdx: mercuryIdx}
	if got := w.missionEvalContext().TargetBodyID; got != "mercury" {
		t.Errorf("TargetBodyID with Mercury bound: got %q, want %q", got, "mercury")
	}

	// No target bound at all: empty.
	w.Target = spacecraft.Target{}
	if got := w.missionEvalContext().TargetBodyID; got != "" {
		t.Errorf("TargetBodyID with no target: got %q, want empty", got)
	}
}

// TestMissionEvalContextTargetIsCraft — TargetIsCraft reflects whether the
// bound Target is a craft, independent of whether it resolves to a relative
// state (unlike HasTargetCraft, which also requires resolution).
func TestMissionEvalContextTargetIsCraft(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if w.missionEvalContext().TargetIsCraft {
		t.Error("TargetIsCraft should start false with no target")
	}
	moonIdx := findBodyIdx(t, w, "moon")
	w.Target = spacecraft.Target{Kind: spacecraft.TargetBody, BodyIdx: moonIdx}
	if w.missionEvalContext().TargetIsCraft {
		t.Error("TargetIsCraft should be false when a body is targeted")
	}
	active := w.ActiveCraft()
	twin := *active
	twin.ID = active.ID + 1000
	w.Crafts = append(w.Crafts, &twin)
	w.Target = spacecraft.Target{Kind: spacecraft.TargetCraft, CraftID: twin.ID}
	if !w.missionEvalContext().TargetIsCraft {
		t.Error("TargetIsCraft should be true when a craft is targeted")
	}
}

// TestMissionEvalContextHasOverBudgetNode — #426: true when ANY node on the
// active craft exceeds its remaining Δv budget (ADR 0047 §2), false when the
// queue is empty or every node is affordable. Uses the SAME
// ManeuverNode.OverBudget predicate the NODES/planner chips use.
func TestMissionEvalContextHasOverBudgetNode(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	if w.missionEvalContext().HasOverBudgetNode {
		t.Error("empty node queue should not be flagged over-budget")
	}
	c.Nodes = []spacecraft.ManeuverNode{{DV: 10}}
	if w.missionEvalContext().HasOverBudgetNode {
		t.Error("an affordable node should not be flagged over-budget")
	}
	c.Nodes = []spacecraft.ManeuverNode{{DV: c.RemainingDeltaV() + 1521}}
	if !w.missionEvalContext().HasOverBudgetNode {
		t.Error("an over-budget node should be flagged")
	}
}

// findBodyIdx returns the index into w.System().Bodies of the body with the
// given catalog ID, failing the test if it's not found.
func findBodyIdx(t *testing.T, w *World, id string) int {
	t.Helper()
	for i, b := range w.System().Bodies {
		if b.ID == id {
			return i
		}
	}
	t.Fatalf("no body with id %q in the loaded system", id)
	return -1
}

// TestStageActiveLatchesStagedFlag — decoupling a stage latches the
// session staged flag the outcome context reads.
func TestStageActiveLatchesStagedFlag(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if w.stagedThisSession {
		t.Fatal("stagedThisSession should start false")
	}
	c := w.ActiveCraft()
	if len(c.Stages) < 2 {
		// Give the active craft a second stage so StageActive has something
		// to drop (the default loadout may be single-stage).
		c.Stages = append([]spacecraft.Stage{c.Stages[0]}, c.Stages...)
		c.SyncFields()
	}
	if _, _, err := w.StageActive(w.ActiveCraftIdx); err != nil {
		t.Fatalf("StageActive: %v", err)
	}
	if !w.stagedThisSession {
		t.Error("stagedThisSession not latched after StageActive")
	}
}

// missionEvalContext fields that mirror one craft flag each. Rows:
//   - OnPad (#426): mirrors the active craft's own OnPad flag, feeding the
//     tut-launch / tut-dock spawn-location gates (both polarities).
//   - surface fallback: with no soft-touchdown coords, the surface position
//     falls back to the launchpad-spawn site (mirrors integrateLanded).
//   - total fuel: out_of_fuel reads TotalFuelKg, the summed propellant across
//     every stage (c.Fuel), NOT the active-stage fuel.
func TestMissionEvalContextWiresCraftFields(t *testing.T) {
	cases := []struct {
		name string
		// run arranges the craft, snapshots the context, and returns "" or a failure.
		run func(w *World, c *spacecraft.Spacecraft) string
	}{
		{"on pad", func(w *World, c *spacecraft.Spacecraft) string {
			c.OnPad = true
			if !w.missionEvalContext().OnPad {
				return "OnPad true on the active craft should propagate"
			}
			c.OnPad = false
			if w.missionEvalContext().OnPad {
				return "OnPad false on the active craft should propagate"
			}
			return ""
		}},
		{"surface falls back to launch site", func(w *World, c *spacecraft.Spacecraft) string {
			c.LaunchLatDeg, c.LaunchLonDeg = 45, 10
			c.LandedLatDeg, c.LandedLonDeg = 0, 0 // no touchdown coords
			ctx := w.missionEvalContext()
			if ctx.SurfaceLatDeg != 45 || ctx.SurfaceLonDeg != 10 {
				return fmt.Sprintf("fallback to launch site: got (%v,%v) want (45,10)", ctx.SurfaceLatDeg, ctx.SurfaceLonDeg)
			}
			return ""
		}},
		{"total fuel", func(w *World, c *spacecraft.Spacecraft) string {
			if ctx := w.missionEvalContext(); ctx.TotalFuelKg != c.Fuel {
				return fmt.Sprintf("TotalFuelKg: got %v want %v (summed all-stage fuel)", ctx.TotalFuelKg, c.Fuel)
			}
			return ""
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, err := NewWorld()
			if err != nil {
				t.Fatalf("NewWorld: %v", err)
			}
			if msg := tc.run(w, w.ActiveCraft()); msg != "" {
				t.Error(msg)
			}
		})
	}
}

func ellipseRelay(w *World, omegaDeg, mDeg float64) *spacecraft.Spacecraft {
	moon := siteBody(w, "moon")
	mu := moon.GravitationalParameter()
	a, e, inc, om, ar := 11316e3, 0.692, 57*math.Pi/180, omegaDeg*math.Pi/180, 90*math.Pi/180
	E := orbital.SolveKepler(mDeg*math.Pi/180, e)
	nu := orbital.TrueAnomaly(E, e)
	p := a * (1 - e*e)
	r := p / (1 + e*math.Cos(nu))
	rp := orbital.Vec3{X: r * math.Cos(nu), Y: r * math.Sin(nu)}
	vp := orbital.Vec3{X: -math.Sqrt(mu/p) * math.Sin(nu), Y: math.Sqrt(mu/p) * (e + math.Cos(nu))}
	rot := func(v orbital.Vec3) orbital.Vec3 {
		// Rz(ar), Rx(inc), Rz(om)
		x, y, z := v.X*math.Cos(ar)-v.Y*math.Sin(ar), v.X*math.Sin(ar)+v.Y*math.Cos(ar), v.Z
		y, z = y*math.Cos(inc)-z*math.Sin(inc), y*math.Sin(inc)+z*math.Cos(inc)
		return orbital.Vec3{X: x*math.Cos(om) - y*math.Sin(om), Y: x*math.Sin(om) + y*math.Cos(om), Z: z}
	}
	c := spacecraft.NewFromLoadout("Relay-Tug")
	c.Primary = moon
	c.AntennaKind, c.AntennaRangeM, c.Controllable = spacecraft.AntennaRelay, 1e8, true
	c.State = physics.StateVector{R: rot(rp), V: rot(vp), M: c.State.M}
	w.Crafts = append(w.Crafts, c)
	w.EnsureCraftIDs()
	return c
}

// TestFarSideRelayThreshold (ADR 0065 guard 13): two relays on the 1,748 x
// 17,409 km, 57 deg ellipse half a lap apart read the full lap at the south
// pole through the production solver, at twelve epochs over a sidereal month
// and four node longitudes; one relay does not. Measured 2026-11-04: two
// relays min 1.0000 (so the rung's pass_frac stays 1.0), one relay 0.856 to 0.860.
// The callback missionEvalContext hands the evaluator reads the same sampler.
func TestFarSideRelayThreshold(t *testing.T) {
	slowTest(t)
	wall := time.Unix(1000, 0)
	siteCovWallNow = func() time.Time { wall = wall.Add(time.Hour); return wall }
	defer func() { siteCovWallNow = time.Now }()
	rung := func() missions.Objective {
		cat, err := missions.DefaultCatalog()
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range cat.Missions {
			if m.ID == "chal-far-side-relay" {
				return m.Objectives[1]
			}
		}
		t.Fatal("rung missing")
		return missions.Objective{}
	}()
	for _, om := range []float64{0, 90, 180, 270} {
		for k := 0; k < 12; k++ {
			for _, ms := range [][]float64{{180}, {180, 0}} {
				w := mustWorld(t)
				w.Clock.SimTime = w.Clock.SimTime.Add(time.Duration(float64(k) * 27.3217 * 86400 / 12 * float64(time.Second)))
				for _, m := range ms {
					ellipseRelay(w, om, m)
				}
				got := rung.Evaluate(w.missionEvalContext())
				want := missions.InProgress
				if len(ms) == 2 {
					want = missions.Passed
				}
				if got != want {
					cov, _ := w.SiteCoverage("moon", -90, 0, 108000, 60)
					t.Errorf("node %v epoch %d, %d relays: %v want %v (frac %.4f)", om, k, len(ms), got, want, cov.Fraction())
				}
			}
		}
	}
}
