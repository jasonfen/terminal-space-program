package sim

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// comsatCarrier is a Comsat Carrier x3 flying a round 550 km Earth orbit.
func comsatCarrier(t *testing.T) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w := mustWorld(t)
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "Comsat-Carrier-3", ParentBodyID: "earth", AltitudeM: 550e3})
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = []*spacecraft.Spacecraft{c}, 0
	return w, c
}

// flySpacing ticks until both spacing burns are done, at the given warp.
func flySpacing(t *testing.T, w *World, c *spacecraft.Spacecraft, warp float64) {
	t.Helper()
	for w.Clock.Warp() < warp {
		w.Clock.WarpUp()
	}
	for n := 0; len(c.Nodes) > 0 || c.ActiveBurn != nil; n++ {
		if n > 2e6 {
			t.Fatal("the spacing burns never finished")
		}
		w.Tick()
	}
	for w.Clock.Warp() > 1 {
		w.Clock.WarpDown()
	}
}

// The whole ring of three, flown with the player's keys: Y, then L twice with a
// Y after each. Every comsat's period matches the first one's within 0.001 min
// and every slot is within 0.5 degrees, at 1, 3 and 10 laps and at 1x.
func TestComsatSpacingFliesTheWholeRing(t *testing.T) {
	for _, tc := range []struct {
		laps int
		warp float64
	}{{1, 1000}, {3, 1000}, {10, 1000}, {3, 100000}, {1, 1}} {
		t.Run(fmt.Sprintf("%d laps at %.0fx", tc.laps, tc.warp), func(t *testing.T) {
			w, c := comsatCarrier(t)
			for drop := 1; drop <= 3; drop++ {
				if !w.Deploy(w.ActiveCraftIdx) {
					t.Fatalf("drop %d refused", drop)
				}
				if drop == 3 {
					break
				}
				list, err := w.ComsatSpacing(0)
				if err != nil || list.Satellites != 3 {
					t.Fatalf("after drop %d: %d satellites, %v; want 3 at every drop", drop, list.Satellites, err)
				}
				if err := w.PlanComsatSpacing(0, tc.laps); err != nil {
					t.Fatal(err)
				}
				flySpacing(t, w, c, tc.warp)
			}
			first := w.Crafts[1]
			h := first.State.R.Cross(first.State.V).Unit()
			for i, k := range w.Crafts[1:] {
				behind := math.Atan2(k.State.R.Cross(first.State.R).Dot(h), first.State.R.Dot(k.State.R)) * 180 / math.Pi
				if off := math.Remainder(behind-120*float64(i), 360); math.Abs(off) > 0.5 {
					t.Errorf("%s is %.2f° off its slot", k.Name, off)
				}
				if d := (orbitPeriodSec(k) - orbitPeriodSec(first)) / 60; math.Abs(d) > 0.001 {
					t.Errorf("%s's period is %.4f min off the first one's", k.Name, d)
				}
			}
		})
	}
}

// The list is the website's phasing planner (js/orbital.js phasingPlan) for the
// same orbit: 550 km over Earth, three satellites.
func TestComsatSpacingListMatchesTheWebsite(t *testing.T) {
	w, c := comsatCarrier(t)
	list, err := w.ComsatSpacing(3)
	if err != nil {
		t.Fatal(err)
	}
	mu, r := c.Primary.GravitationalParameter(), orbitalA(c)
	T := 2 * math.Pi * math.Sqrt(r*r*r/mu)
	for i, laps := range []int{1, 2, 3, 5, 10} {
		row := list.Rows[i]
		factor := float64(laps*3+1) / float64(laps*3)
		aPhase := r * math.Pow(factor, 2.0/3)
		dv := 2 * (math.Sqrt(mu*(2/r-1/aPhase)) - math.Sqrt(mu/r))
		if row.Laps != laps || math.Abs(row.PeriodSec-T*factor) > 1e-3 || math.Abs(row.DV-dv) > 1e-3 ||
			math.Abs(row.Time.Seconds()-float64(laps)*T*factor) > 1e-2 || row.Reason != "" {
			t.Errorf("row %d = %+v, want period %.3f s, Δv %.3f", i, row, T*factor, dv)
		}
	}
	// The agreed screen's figures for 3 laps: 106.1 min, 506 m/s, 5.3 h.
	if r := list.Rows[2]; math.Abs(r.PeriodSec/60-106.1) > 0.05 || math.Abs(r.DV-506) > 1 || math.Abs(r.Time.Hours()-5.3) > 0.05 {
		t.Errorf("3 laps reads %.1f min, %.0f m/s, %.1f h; want 106.1, 506, 5.3", r.PeriodSec/60, r.DV, r.Time.Hours())
	}
}

func TestComsatSpacingRefusals(t *testing.T) {
	refusal := func(w *World) string {
		if _, err := w.ComsatSpacing(0); err != nil {
			return err.Error()
		}
		return ""
	}
	w, c := comsatCarrier(t)
	mass := c.State.M
	for _, tc := range []struct {
		e    float64
		want string
	}{{0.0099, ""}, {0.01, ""}, {0.0101, "spacing: orbit not round: circularize [p c] first"}} {
		c.State = eccentricAt(c, 550e3, tc.e)
		if got := refusal(w); got != tc.want {
			t.Errorf("e %v: %q, want %q", tc.e, got, tc.want)
		}
	}
	c.State = circularAt(c, 550e3)
	c.State.M = mass

	for _, tc := range []struct {
		name string
		set  func()
		undo func()
		want string
	}{
		{"landed", func() { c.Landed = true }, func() { c.Landed = false }, "spacing: not in orbit"},
		{"mid-burn", func() { c.ManualBurn = &ManualBurn{} }, func() { c.ManualBurn = nil }, "spacing: burn in progress"},
		{"another player's part", func() { c.DockedComponents[1].Owner = "SHA256:x" }, func() { c.DockedComponents[1].Owner = "" }, "spacing: docked with another player's vessel"},
		{"no engine", func() { c.Thrust = 0 }, c.SyncFields, "spacing: no engine"},
	} {
		tc.set()
		if got := refusal(w); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		tc.undo()
	}
	if got := refusal(w); got != "" {
		t.Fatalf("the plain carrier is refused: %q", got)
	}
}

// A row costing exactly what the tank holds can be flown; one costing more is
// marked and Enter on it plants nothing.
func TestComsatSpacingAffordableLimit(t *testing.T) {
	w, c := comsatCarrier(t)
	list, err := w.ComsatSpacing(3)
	if err != nil {
		t.Fatal(err)
	}
	want := list.Rows[0].DV // 1 lap, the dearest
	// Trim the tank until the vessel holds exactly that Δv.
	lo, hi := 0.0, c.Stages[0].FuelMass
	for i := 0; i < 200; i++ {
		c.Stages[0].FuelMass = (lo + hi) / 2
		c.SyncFields()
		if c.RemainingDeltaV() < want {
			lo = c.Stages[0].FuelMass
		} else {
			hi = c.Stages[0].FuelMass
		}
	}
	set := func(kg float64) string {
		c.Stages[0].FuelMass = kg
		c.SyncFields()
		l, err := w.ComsatSpacing(3)
		if err != nil {
			t.Fatal(err)
		}
		return l.Rows[0].Reason
	}
	if got := set(hi); got != "" {
		t.Errorf("a row costing exactly the Δv aboard reads %q", got)
	}
	if got := set(hi - 1); got != "unaffordable" {
		t.Errorf("a row costing more than the Δv aboard reads %q", got)
	}
	if err := w.PlanComsatSpacing(3, 1); err == nil || err.Error() != "spacing: unaffordable" || len(c.Nodes) != 0 {
		t.Errorf("planning it: %v, %d nodes", err, len(c.Nodes))
	}
}

// A phasing orbit that climbs out of the body's reach is marked, not planned.
func TestComsatSpacingStaysInReach(t *testing.T) {
	w, c := comsatCarrier(t)
	moon := w.Systems[0].FindBody("moon")
	soi := physics.SOIRadius(*moon, *w.Systems[0].ParentOf(*moon))
	c.Primary = *moon
	c.State = circularAt(c, 0.8*soi-moon.RadiusMeters())
	list, err := w.ComsatSpacing(3)
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Rows[0].Reason; got != "leaves Moon's reach" {
		t.Errorf("1 lap from 0.8 of the Moon's reach reads %q", got)
	}
	if got := list.Rows[4].Reason; got != "" {
		t.Errorf("10 laps reads %q, want it flyable", got)
	}
}

// L again before the first burn replaces the plan; once the first burn has
// flown it refuses until the second has.
func TestComsatSpacingReplansOnlyBeforeTheFirstBurn(t *testing.T) {
	w, c := comsatCarrier(t)
	for _, laps := range []int{10, 1} {
		if err := w.PlanComsatSpacing(3, laps); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.Nodes) != 2 {
		t.Fatalf("%d nodes after planning twice, want the second plan's two", len(c.Nodes))
	}
	if gap := c.Nodes[1].TriggerTime.Sub(c.Nodes[0].TriggerTime).Minutes(); math.Abs(gap-127.3) > 0.1 {
		t.Errorf("burns are %.1f min apart, want 1 lap of 127.3", gap)
	}
	for i := 0; i < 1e6 && (len(c.Nodes) == 2 || c.ActiveBurn != nil); i++ {
		w.Tick()
	}
	c.State = circularAt(c, 550e3) // round, so only the planted burn can refuse it
	if err := w.PlanComsatSpacing(3, 1); err == nil || !strings.Contains(err.Error(), "second burn still to come") || len(c.Nodes) != 1 {
		t.Errorf("between the burns: %v, %d nodes", err, len(c.Nodes))
	}
}

// The ring is what this carrier released on this orbit: its first comsat's
// period is the one to come back to, and the count opens on aboard plus released.
func TestComsatRingIsThisCarriersOnThisOrbit(t *testing.T) {
	w, c := comsatCarrier(t)
	w.Deploy(0)
	k := w.Crafts[1]
	at := func(altM float64) { // round, in the carrier's plane
		up := circularAt(k, altM)
		k.State.R, k.State.V = c.State.R.Unit().Scale(up.R.Norm()), c.State.V.Unit().Scale(up.V.Norm())
	}
	read := func() (int, float64) {
		l, err := w.ComsatSpacing(0)
		if err != nil {
			t.Fatal(err)
		}
		return l.Satellites, l.PeriodSec
	}
	for _, altM := range []float64{555e3, 595e3} { // 0.11% and 0.98% off in period
		at(altM)
		if n, p := read(); n != 3 || math.Abs(p-orbitPeriodSec(k)) > 0.5 { // the 75 m release offset is 0.2 s
			t.Errorf("a comsat at %.0f km: %d satellites on period %.2f, want 3 on its %.2f", altM/1e3, n, p, orbitPeriodSec(k))
		}
	}
	at(555e3)
	in := k.State
	for name, set := range map[string]func(){
		"another carrier's comsat": func() { k.DeployedBy = c.ID + 1000 },
		"a ring 50 km up":          func() { at(600e3) }, // 1.08% off
		"a ring in another plane":  func() { k.State.V = orbital.Rotate(k.State.V, k.State.R.Unit(), 0.02) },
	} {
		set()
		if n, p := read(); n != 2 || p != orbitPeriodSec(c) {
			t.Errorf("%s: %d satellites on period %.2f, want the 2 aboard on the carrier's own %.2f", name, n, p, orbitPeriodSec(c))
		}
		k.DeployedBy, k.State = c.ID, in
	}
	c.DockedComponents, w.Crafts = nil, w.Crafts[:1]
	if n, _ := read(); n != 3 {
		t.Errorf("a vessel with no comsats opens on %d satellites, want 3", n)
	}
}

// L keeps the raise on a Starlink, on PPE and on a released batch and its
// carrier; a chemical carrier gets the spacing list.
func TestKeepsRaiseOnElectricAndBatch(t *testing.T) {
	_, sat := raiseSat(t, 550e3)
	if !KeepsRaise(sat) {
		t.Error("a Starlink lost its raise")
	}
	sat.Stages = []spacecraft.Stage{spacecraft.NewFromLoadout("Gateway").Stages[0]}
	sat.SyncFields()
	if !KeepsRaise(sat) {
		t.Error("PPE lost its raise")
	}
	_, c := comsatCarrier(t)
	if KeepsRaise(c) {
		t.Error("the comsat carrier is sent to the raise")
	}
	c.BatchID = 7
	if !KeepsRaise(c) {
		t.Error("a released batch's carrier lost its spread")
	}
}

// A period burn whose nose never comes round ends on its window, at twice the
// planned burn and a little, instead of thrusting on.
func TestPeriodBurnHasABackstop(t *testing.T) {
	w, c := comsatCarrier(t)
	if err := w.PlanComsatSpacing(3, 3); err != nil {
		t.Fatal(err)
	}
	c.Nodes[0].Mode = spacecraft.BurnNormalPlus // sideways: the period barely moves
	n := c.Nodes[0]
	for i := 0; i < 1e6 && c.ActiveBurn == nil; i++ {
		w.Tick()
	}
	for i := 0; i < 1e6 && c.ActiveBurn != nil; i++ {
		w.Tick()
	}
	if ran, most := w.Clock.SimTime.Sub(n.BurnStart()), 2*n.Duration+spacingBurnSlack+time.Second; ran > most {
		t.Errorf("a %v burn off its heading ran %v, want it cut by %v", n.Duration, ran, most)
	}
}
