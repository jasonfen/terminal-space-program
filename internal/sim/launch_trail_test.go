// Package sim — v0.11.0 Slice 1 regression suite for the
// LaunchTrail breadcrumb sampler. Tests exercise the 1 s sim-time
// cadence, the 256-point FIFO cap, and survival across a manual
// cycle out + back. Clearing-on-route / clearing-on-release /
// clearing-on-hand-off are already covered by launch_route_test.go.
package sim

import (
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TestLaunchTrailCadence — after the first empty-buffer sample, the
// next sample requires ≥1 s of sim-time to have elapsed. Warp up so
// one tick advances sim-time by 5 s, then verify exactly one extra
// sample appears per subsequent tick.
func TestLaunchTrailCadence(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// Warp 100× → 5 s per tick (BaseStep 50 ms × 100). Comfortably
	// above the 1 s cadence so each post-route tick produces a sample.
	w.Clock.WarpUp() // 10×
	w.Clock.WarpUp() // 100×

	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}

	w.Tick() // route + first sample.
	if len(w.LaunchTrail) != 1 {
		t.Fatalf("after route: trail = %d, want 1", len(w.LaunchTrail))
	}
	w.Tick() // gap = 5 s ≥ 1 s → second sample.
	if len(w.LaunchTrail) != 2 {
		t.Errorf("after second tick (5 s gap): trail = %d, want 2", len(w.LaunchTrail))
	}
	w.Tick() // third sample.
	if len(w.LaunchTrail) != 3 {
		t.Errorf("after third tick: trail = %d, want 3", len(w.LaunchTrail))
	}
}

// TestLaunchTrailFIFOCap — the FIFO cap (256) holds across overflow.
// Pre-fills the trail to capacity with synthetic older samples, then
// ticks once to force an append; the trail must stay at exactly 256
// and the new sample must be at the end (oldest evicted from front).
func TestLaunchTrailFIFOCap(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.Clock.WarpUp() // 10×
	w.Clock.WarpUp() // 100× — 5 s/tick, comfortably over the cadence gate.

	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}

	w.Tick() // route + first real sample.
	realSample := w.LaunchTrail[0]

	// Pre-fill the front with older synthetic samples so the trail
	// is exactly at the cap before the next sampler call.
	for len(w.LaunchTrail) < launchTrailCap {
		oldest := w.LaunchTrail[0]
		filler := oldest
		filler.SampledAt = oldest.SampledAt.Add(-time.Second)
		w.LaunchTrail = append([]TrailPoint{filler}, w.LaunchTrail...)
	}
	if len(w.LaunchTrail) != launchTrailCap {
		t.Fatalf("setup: pre-fill produced %d samples, want %d", len(w.LaunchTrail), launchTrailCap)
	}

	w.Tick() // 5 s gap → appends a new sample, FIFO evicts oldest.

	if len(w.LaunchTrail) != launchTrailCap {
		t.Errorf("after FIFO overflow: trail = %d, want exactly %d (cap)",
			len(w.LaunchTrail), launchTrailCap)
	}
	// The pre-existing real sample should still be present somewhere
	// in the trail (we evicted only the oldest synthetic). Verify by
	// checking the second-to-last sample's SampledAt matches it.
	if w.LaunchTrail[launchTrailCap-2].SampledAt != realSample.SampledAt {
		t.Errorf("real sample evicted unexpectedly — eviction order wrong")
	}
}

// TestLaunchTrailSurvivesManualCycleOut — manual `v` cycle out of
// ViewLaunch clears the sentinel but must NOT clear LaunchTrail.
// Player intuition: cycle out to OrbitView mid-ascent to read
// instruments, cycle back to ViewLaunch and the breadcrumbs are
// still there. Locks the asymmetry vs the switch-end release /
// hand-off, which DO clear.
func TestLaunchTrailSurvivesManualCycleOut(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.Clock.WarpUp()
	w.Clock.WarpUp() // 100×

	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}

	w.Tick() // 1 sample.
	w.Tick() // 2 samples.
	w.Tick() // 3 samples.
	nBefore := len(w.LaunchTrail)
	if nBefore < 2 {
		t.Fatalf("setup: expected ≥2 trail samples, got %d", nBefore)
	}

	w.CycleViewMode()

	if w.LaunchSessionActive {
		t.Error("setup invariant: manual cycle should have cleared session sentinel")
	}
	if len(w.LaunchTrail) != nBefore {
		t.Errorf("trail cleared by manual cycle: %d → %d, want %d preserved",
			nBefore, len(w.LaunchTrail), nBefore)
	}
}

// TestLaunchTrailStopsAtTheOrbitFloor: the trail is Earth-fixed, so far
// out it spirals with the planet (the swirl seen at 359,000 km during a
// Moon plane change, 2026-12-01). It samples only below the Orbit Floor;
// at the floor exactly it does not.
func TestLaunchTrailStopsAtTheOrbitFloor(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	w.Tick() // route + first sample
	c := w.ActiveCraft()
	floor := OrbitFloorForCraft(c)
	for _, tc := range []struct {
		name string
		altM float64
		want int // samples added
	}{
		{"below the floor", floor - 1, 1},
		{"at the floor", floor, 0},
		{"lunar distance", 359e6, 0},
	} {
		c.State.R = orbital.Vec3{X: c.Primary.RadiusMeters() + tc.altM} // on an axis so the equal case is exact
		if c.Altitude() != tc.altM {
			t.Fatalf("%s: setup altitude %.9f, want %.9f", tc.name, c.Altitude(), tc.altM)
		}
		w.Clock.SimTime = w.Clock.SimTime.Add(2 * time.Second)
		n := len(w.LaunchTrail)
		w.maybeSampleLaunchTrail()
		if got := len(w.LaunchTrail) - n; got != tc.want {
			t.Errorf("%s (alt %.0f m): %d samples added, want %d", tc.name, tc.altM, got, tc.want)
		}
	}
}

// Review B4: once the trail stops sampling in orbit, the last Earth crumbs
// must not be redrawn on the next body. The first sample on a new primary
// drops the old body's crumbs.
func TestLaunchTrailDropsCrumbsFromTheLastBody(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if _, err := w.SpawnCraft(SpawnSpec{
		LoadoutID:    spacecraft.LoadoutSaturnVID,
		ParentBodyID: "earth",
		Launchpad:    true,
		Latitude:     28.6,
	}); err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	w.Tick()
	if len(w.LaunchTrail) == 0 {
		t.Fatal("setup: no Earth crumbs")
	}
	c := w.ActiveCraft()
	for _, tc := range []struct {
		name  string
		altM  float64
		wantN int
	}{
		{"lunar orbit above the Moon's floor", 100e3, 0},
		{"under the Moon's floor", 10e3, 1},
	} {
		c.Primary = bodyForTest(t, w, "moon")
		c.State.R = orbital.Vec3{X: c.Primary.RadiusMeters() + tc.altM}
		w.Clock.SimTime = w.Clock.SimTime.Add(2 * time.Second)
		w.maybeSampleLaunchTrail()
		if got := len(w.LaunchTrail); got != tc.wantN {
			t.Errorf("%s: %d crumbs, want %d", tc.name, got, tc.wantN)
		}
		for _, p := range w.LaunchTrail {
			if p.BodyID != "moon" {
				t.Errorf("%s: crumb from %q kept on the Moon", tc.name, p.BodyID)
			}
		}
		// next row starts from a fresh Earth trail
		c.Primary = bodyForTest(t, w, "earth")
		w.LaunchTrail = []TrailPoint{{BodyID: "earth", SampledAt: w.Clock.SimTime}}
	}
}
