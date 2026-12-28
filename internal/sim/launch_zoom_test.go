// Package sim — v0.11.0 Slice 1 NudgeLaunchZoom tests. Exercise the
// ×0.8 / ×1.25 multiplicative step, the first-from-auto pin path,
// the 1.0 m/cell floor, and the no-active-craft no-op.
package sim

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// First `+` from auto (LaunchZoom == 0) pins to the supplied
// auto-scale and then applies the ×0.8 zoom-in step in one call —
// matches the plan-grill expectation that the first press both pins
// and zooms by one stop.
func TestNudgeLaunchZoomFirstPlusFromAutoPins(t *testing.T) {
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
	w.ActiveCraft().LaunchZoom = 0
	w.NudgeLaunchZoom(+1, 100.0)
	want := 100.0 * 0.8
	if math.Abs(w.ActiveCraft().LaunchZoom-want) > 1e-9 {
		t.Errorf("LaunchZoom = %g, want %g", w.ActiveCraft().LaunchZoom, want)
	}
}

// After the first pin, subsequent `+` and `-` presses multiply by
// 0.8 and 1.25 (reciprocals — a +/- pair returns to origin within
// float epsilon).
func TestNudgeLaunchZoomPlusMinusReciprocals(t *testing.T) {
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
	w.ActiveCraft().LaunchZoom = 50.0
	w.NudgeLaunchZoom(+1, 0)
	w.NudgeLaunchZoom(-1, 0)
	if math.Abs(w.ActiveCraft().LaunchZoom-50.0) > 1e-9 {
		t.Errorf("after +/-: LaunchZoom = %g, want 50.0", w.ActiveCraft().LaunchZoom)
	}
}

// The closest zoom is 0.2 m a dot (#1162): a press past it stops there, and one
// more at the floor stays there.
func TestNudgeLaunchZoomStopsAtTheClosest(t *testing.T) {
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
	w.ActiveCraft().LaunchZoom = 0.3
	for _, want := range []float64{0.24, 0.2, 0.2} {
		w.NudgeLaunchZoom(+1, 0)
		if math.Abs(w.ActiveCraft().LaunchZoom-want) > 1e-9 {
			t.Errorf("LaunchZoom = %g, want %g", w.ActiveCraft().LaunchZoom, want)
		}
	}
}

// releaseLaunchSession stamps LastLaunchReleaseEvent with the
// PrevViewMode label so the App's status flash can surface the
// `"ORBIT READY — returning to <prev view>"` toast and then clear
// the event. Same pattern as LastDockEvent. v0.11.0+ grill
// resolution 9.
func TestReleaseLaunchSessionStampsToastEvent(t *testing.T) {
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
	w.ViewMode = ViewTop
	w.routeToLaunchView()
	if !w.LaunchSessionActive || w.PrevViewMode != ViewTop {
		t.Fatalf("setup: session not opened correctly (active=%v, prev=%v)",
			w.LaunchSessionActive, w.PrevViewMode)
	}
	w.releaseLaunchSession()
	if w.LastLaunchReleaseEvent == nil {
		t.Fatal("LastLaunchReleaseEvent = nil, want stamped on release")
	}
	if got := w.LastLaunchReleaseEvent.PrevView; got != "Top" {
		t.Errorf("PrevView label = %q, want %q", got, "Top")
	}
}

// No active craft — the helper is a no-op rather than panicking on
// nil-deref. Reasonable: zoom keys with no active vessel have
// nothing meaningful to zoom.
func TestNudgeLaunchZoomNoActiveCraft(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// NewWorld auto-seeds an LEO craft; clear the slate to test
	// the no-active-craft path.
	w.Crafts = nil
	w.ActiveCraftIdx = 0
	w.NudgeLaunchZoom(+1, 100.0) // must not panic
}
