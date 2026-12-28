// New file, one reason: the replay needs save.Load and a fixture, and the sim
// package cannot import save.

package save

import (
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Replay of the first multi-port docking flight (2026-12-03, autosave from
// 11:18:58 and the recorded RCS pulses): the tug flies to Gateway's radial 2
// and the hulls used to touch 0.5 m before the port, bumping at 11:27:53 at
// 0.012 m/s, with the 0.5 m dock gate not yet holding. Now the approach does
// not bump (the aim is not saved, radial 2 was inferred from the recording).
// One pulse is added to the recording, in at 11:24:20: the station turns at
// 8.2e-4 rad/s, and about its center of mass instead of its engine end (#1176)
// its side port came at the tug 4 mm/s slower, which left the recorded flight
// 2.3 m short at 11:28.
// Redundant with: none.
func TestReplayOfTheRadialDockFlightDoesNotBump(t *testing.T) {
	type pulse struct {
		at string
		m  spacecraft.BurnMode
	}
	up, l, r, in, out := spacecraft.BurnPortUp, spacecraft.BurnPortLeft, spacecraft.BurnPortRight, spacecraft.BurnPortIn, spacecraft.BurnPortOut
	ps := []pulse{{"11:19:06", up}, {"11:20:49", r}, {"11:21:28", up}, {"11:24:20", in}, {"11:24:41", up}, {"11:25:26", out}, {"11:25:32", out}, {"11:25:45", in}, {"11:26:06", l}, {"11:26:08", l}, {"11:26:31", r}, {"11:26:37", r}, {"11:27:48", l}}
	w, err := Load("testdata/radial_dock_playtest_20261203.json")
	if err != nil {
		t.Fatal(err)
	}
	w.SetTargetPort("1:side-b")
	c := w.ActiveCraft()
	c.EngineMode = spacecraft.EngineRCS
	c.RCSFineLevel = 1
	w.Clock.WarpIdx = 0
	n0 := len(w.Crafts)
	k := 0
	end := time.Date(2000, 2, 24, 11, 28, 20, 0, time.UTC)
	for w.Clock.SimTime.Before(end) {
		for k < len(ps) && w.Clock.SimTime.Format("15:04:05") >= ps[k].at {
			w.FireRCSPulse(ps[k].m)
			k++
		}
		w.Tick()
		if w.LastBumpEvent != nil {
			t.Fatalf("bumped at %s, %.3f m/s", w.Clock.SimTime.Format("15:04:05"), w.LastBumpEvent.SpeedMS)
		}
	}
	if k != len(ps) {
		t.Errorf("fired %d of %d recorded pulses", k, len(ps))
	}
	if len(w.Crafts) != n0-1 {
		t.Errorf("vessels %d -> %d: the tug did not dock", n0, len(w.Crafts))
	}
}
