package sim

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// The [H] Moon transfer sweep behind the 2026-10-17 diagnosis (v0.57.0):
// every lunar-capable loadout from a 500 km 51.6 deg spawn at seven
// epochs, flown with G through the capture. It measures rates, it does
// not assert; the guards are in moon_plane_change_frame_test.go. Run with
//
//	DIAG_SWEEP=1 go test ./internal/sim -run TestDiagFastSweep -v
//
// (DIAG_LOADOUTS=a,b narrows it; "default" is the seed vessel, "fresh"
// the fresh game's lunar-window start.)

// TestDiagFastSweep: per loadout x epoch, the PC frame, the flown PC's
// speed vs the impulsive model, HUD vs flown perilune, capture timing and
// the captured orbit. Gated on DIAG_SWEEP=1.
func TestDiagFastSweep(t *testing.T) {
	if os.Getenv("DIAG_SWEEP") == "" {
		t.Skip("set DIAG_SWEEP=1")
	}
	ids := []string{"default", "fresh", "Apollo-TLI", "S-IVB-1", "Comsat-Carrier-3", "RCS-tug", "ICPS", "Relay-Tug", "Science-Probe", "Apollo-Stack", "Kern-Stack", "Capsule", "Lander"}
	if v := os.Getenv("DIAG_LOADOUTS"); v != "" && v != "none" {
		ids = strings.Split(v, ",")
	}
	tally := map[string]int{}
	pcFrames := map[string]int{}
	defer func() {
		t.Logf("SWEEP TALLY outcomes %v, plane change ignited in %v", tally, pcFrames)
	}()
	for _, id := range ids {
		for _, d := range []int{0, 3, 7, 11, 15, 19, 23} {
			if id == "fresh" && d > 0 {
				break
			}
			w := mustWorld(t)
			if id == "fresh" {
				w.OpenFreshGame()
			} else {
				w.Clock.SimTime = w.Clock.SimTime.Add(time.Duration(d) * 24 * time.Hour)
			}
			if id != "default" && id != "fresh" {
				if _, err := w.SpawnCraft(SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 500e3, Inclination: spacecraft.SeedInclinationDeg}); err != nil {
					t.Logf("%s: spawn %v", id, err)
					break
				}
				w.ActiveCraftIdx = len(w.Crafts) - 1
			}
			c := w.ActiveCraft()
			mi := moonIndex(w)
			w.SetTargetBody(mi)
			dvHave := c.RemainingDeltaV()
			if _, err := w.PlanTransfer(mi); err != nil {
				t.Logf("%-17s +%2dd: PlanTransfer refused: %v", id, d, err)
				continue
			}
			need := 0.0
			var capT time.Time
			for _, n := range c.Nodes {
				if n.PrimaryID == "moon" {
					capT = n.TriggerTime
					continue
				}
				need += n.DV
			}
			if need > dvHave {
				t.Logf("%-17s +%2dd: plan needs %.0f m/s, vessel has %.0f: skipped (cannot reach)", id, d, need, dvHave)
				break
			}
			strategy := w.LastTransfer.Strategy
			pcFrame, pcV := "-", ""
			hud, flownPe, tpCap, capPe := math.NaN(), math.NaN(), math.NaN(), math.NaN()
			crashedBeforeCapture := false
			burn := func() {
				for k := 0; k < 3; k++ {
					tickUntil(w, 5_000_000, func() bool { return c.ActiveBurn == nil || c.BurnStalled() || c.Crashed })
					if !c.BurnStalled() {
						return
					}
					w.StageActive(w.ActiveCraftIdx)
				}
			}
			for leg := 0; leg < 6 && len(c.Nodes) > 0 && !c.Crashed; leg++ {
				if w.AutoWarp == nil && !w.EngageAutoWarp() {
					break
				}
				tickUntil(w, 5_000_000, func() bool { return w.AutoWarp == nil || c.Crashed })
				next := c.Nodes[0]
				n := len(c.Nodes)
				tickUntil(w, 5_000_000, func() bool { return len(c.Nodes) < n || c.Crashed })
				if c.Crashed {
					crashedBeforeCapture = true
					break
				}
				switch {
				case next.Mode == spacecraft.BurnPlaneChange:
					pcFrame = c.Primary.ID
					pre := c.State
					burn()
					model := pre.V.Add(spacecraft.NodeBurnDirection(next, pre.R, pre.V).Scale(next.DV)).Norm()
					pcV = fmt.Sprintf("|v| %.0f->%.0f (model %.0f, theta %.0f)", pre.V.Norm(), c.State.V.Norm(), model, next.PlaneChangeRad*180/math.Pi)
					w.EngageAutoWarp() // cross into the Moon's sphere at warp, as a player does
					tickUntil(w, 5_000_000, func() bool { return c.Primary.ID == "moon" || c.Crashed })
					if c.Primary.ID == "moon" {
						el := orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter())
						flownPe = (el.Periapsis() - c.Primary.RadiusMeters()) / 1e3
					}
				case next.PrimaryID == "moon":
					if c.Primary.ID == "moon" {
						tp, _ := orbital.TimeToPeriapsisHyperbolic(orbital.Vec3State{R: c.State.R, V: c.State.V}, c.Primary.GravitationalParameter())
						tpCap = tp / 3600
					}
					burn()
					if c.Primary.ID == "moon" {
						el := orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter())
						capPe = (el.Periapsis() - c.Primary.RadiusMeters()) / 1e3
					}
				default:
					burn()
					hud = hudMoonPerilune(w)
				}
			}
			_ = capT
			outcome := "captured clear"
			switch {
			case crashedBeforeCapture || (c.Crashed && math.IsNaN(capPe)):
				outcome = "IMPACT before capture"
			case math.IsNaN(capPe):
				outcome = "no capture"
			case capPe < 0:
				outcome = "captured, Pe BELOW surface"
			}
			tally[outcome]++
			pcFrames[pcFrame]++
			t.Logf("%-17s +%2dd %-8s dv %5.0f/%5.0f PC@%-5s %-40s HUD Pe %6.0f flown Pe %6.0f capture %+5.2fh from perilune -> Pe %6.0f km: %s",
				id, d, strategy, need, dvHave, pcFrame, pcV, hud, flownPe, -tpCap, capPe, outcome)
		}
	}
}

// flyToMoonEntry flies the fresh game's planned Moon transfer through its
// plane change and returns the world on the coast before Moon entry.
func flyToMoonEntry(t *testing.T) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w := mustWorld(t)
	w.OpenFreshGame()
	c := w.ActiveCraft()
	mi := moonIndex(w)
	w.SetTargetBody(mi)
	if _, err := w.PlanTransfer(mi); err != nil {
		t.Fatal(err)
	}
	for left := len(c.Nodes) - 1; left >= 1; left-- {
		w.EngageAutoWarp()
		if _, ok := tickUntil(w, 5_000_000, func() bool { return len(c.Nodes) == left && c.ActiveBurn == nil }); !ok {
			t.Fatalf("burn never finished, %d nodes left", len(c.Nodes))
		}
	}
	if c.Primary.ID != "earth" {
		t.Fatalf("already at %s before the coast", c.Primary.ID)
	}
	return w, c
}

// TestMoonEntrySameAtEveryWarp (#635): the switch to the Moon's gravity
// happens where the path crosses its sphere, so the pass is the same however
// fast the coast is warped.
func TestMoonEntrySameAtEveryWarp(t *testing.T) {
	var refPeri time.Time
	var refPe float64
	for idx, factor := range WarpFactors {
		w, c := flyToMoonEntry(t)
		w.Clock.WarpIdx = idx
		if _, ok := tickUntil(w, 5_000_000, func() bool { return c.Primary.ID == "moon" }); !ok {
			t.Fatalf("%vx: never entered", factor)
		}
		tp, _ := orbital.TimeToPeriapsisHyperbolic(orbital.Vec3State{R: c.State.R, V: c.State.V}, c.Primary.GravitationalParameter())
		peri := w.Clock.SimTime.Add(time.Duration(tp * float64(time.Second)))
		pe := orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter()).Periapsis()
		if idx == 0 {
			refPeri, refPe = peri, pe
			continue
		}
		if d := peri.Sub(refPeri).Abs(); d > 2*time.Second {
			t.Errorf("%vx: perilune %v away from the 1x pass", factor, d)
		}
		if d := math.Abs(pe - refPe); d > 1e3 {
			t.Errorf("%vx: perilune altitude %.1f km away from the 1x pass", factor, d/1e3)
		}
	}
}

// TestFreshMoonCaptureClearOfSurface (#635): the default flight, warped burn
// to burn, captures into an orbit well clear of the Moon.
func TestFreshMoonCaptureClearOfSurface(t *testing.T) {
	w, c := flyToMoonEntry(t)
	w.EngageAutoWarp()
	tickUntil(w, 5_000_000, func() bool { return len(c.Nodes) == 0 || c.Crashed })
	for i := 0; i < 3; i++ {
		tickUntil(w, 5_000_000, func() bool { return c.ActiveBurn == nil || c.BurnStalled() || c.Crashed })
		if c.BurnStalled() {
			w.StageActive(w.ActiveCraftIdx)
		}
	}
	el := orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter())
	pe := (el.Periapsis() - c.Primary.RadiusMeters()) / 1e3
	if c.Crashed || c.ActiveBurn != nil || c.Primary.ID != "moon" || el.E >= 1 || pe < 100 {
		t.Errorf("capture ended at %s, Pe %.0f km, e %.3f, crashed %v; want a lunar orbit above 100 km", c.Primary.ID, pe, el.E, c.Crashed)
	}
}
