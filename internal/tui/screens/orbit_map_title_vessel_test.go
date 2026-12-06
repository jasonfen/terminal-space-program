// ADR 0051 decision 6 as amended by #1019: the map title always names the
// active vessel, once. `focus:` appears only when the camera is NOT on it.

package screens

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/version"
)

// TestMapTitleNamesActiveVesselOnceAndFocusOnlyOffIt pins every row of the
// #1019 table. Camera focus is independent of the active vessel (a camera
// on a body, the system, or a ghost), so the name must come from the ACTIVE
// VESSEL, not the focus. The own-vessel row compares by focus kind (the
// camera is on the active vessel), never by name: "Falcon Heavy-1" is a
// prefix of the active "Falcon Heavy-1-booster2".
func TestMapTitleNamesActiveVesselOnceAndFocusOnlyOffIt(t *testing.T) {
	const active = "Falcon Heavy-1-booster2"
	tests := []struct {
		name      string
		focus     func(w *sim.World) sim.Focus
		wantFocus string // "" = no `focus:` at all
	}{
		{"camera on your vessel", func(*sim.World) sim.Focus { return sim.Focus{Kind: sim.FocusCraft} }, ""},
		{"camera on a body", func(w *sim.World) sim.Focus {
			for i, b := range w.System().Bodies {
				if b.EnglishName == "Moon" {
					return sim.Focus{Kind: sim.FocusBody, BodyIdx: i}
				}
			}
			t.Fatal("setup: no Moon in the default system")
			return sim.Focus{}
		}, "focus: Moon"},
		{"camera on the whole system", func(*sim.World) sim.Focus { return sim.Focus{Kind: sim.FocusSystem} }, "focus: System-wide"},
		{"camera on another player's vessel", func(w *sim.World) sim.Focus {
			w.Ghosts = []sim.Ghost{{Owner: "SHA256:gern", CraftID: 7, Handle: "gern", Name: "gern's ship"}}
			return sim.Focus{Kind: sim.FocusGhost, GhostOwner: "SHA256:gern", GhostCraftID: 7}
		}, "focus: spectating gern"},
		{"camera on a body while flying a second local vessel", func(w *sim.World) sim.Focus {
			// The vessel you are not flying keeps `focus:` (the camera is on a
			// body); the active one is named once and is the second slate entry.
			other := *w.ActiveCraft()
			other.Name = "Falcon Heavy-1"
			w.Crafts = append([]*spacecraft.Spacecraft{&other}, w.Crafts...)
			w.SetActiveCraftIdx(1)
			return sim.Focus{Kind: sim.FocusBody, BodyIdx: 1}
		}, "focus: "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := NewOrbitView(launchThemeForTest())
			v.Resize(200, DesignHeight)
			w, err := sim.NewWorld()
			if err != nil {
				t.Fatalf("NewWorld: %v", err)
			}
			w.ActiveCraft().Name = active
			w.Focus = tc.focus(w)

			// 200 wide so the left field is not cut (the 140-column cut is left as decided in #1019).
			title := strings.Split(v.Render(w, 0, 200, DesignHeight), "\n")[0]
			t.Logf("title: %s", strings.TrimRight(title, " "))
			v.Resize(DesignWidth, DesignHeight)
			t.Logf("at 140: %s", strings.TrimRight(strings.Split(v.Render(w, 0, DesignWidth, DesignHeight), "\n")[0], " "))
			if n := strings.Count(title, active); n != 1 {
				t.Errorf("active vessel named %d times, want once: %q", n, title)
			}
			if tc.wantFocus == "" {
				if strings.Contains(title, "focus:") {
					t.Errorf("camera on your vessel must show no focus: %q", title)
				}
			} else if !strings.Contains(title, tc.wantFocus) {
				t.Errorf("title lacks %q: %q", tc.wantFocus, title)
			}
		})
	}
}

// ADR 0074 settled 1: a composite's title reads `Gateway-1 +3 docked`; short of
// room the NAME is cut first (to dockedNameMin cells beside the long tail), then
// the tail shortens to `+3` and the name takes the room back; the count is never
// cut. The equal-width rows pin each cut. Redundant with: none. (Lives here, not
// in a chrome test, because chrome.go has none and this file pins the title.)
func TestDockedTitleNameCutsNameFirstThenTheTailNeverTheCount(t *testing.T) {
	_, fit := dockedTitleName("Sol · ", "Gateway-1", 3, "")
	const full = "Sol · Gateway-1 +3 docked" // 25 cells
	for _, tc := range []struct {
		avail int
		want  string
	}{
		{25, full},                       // equal: nothing cut
		{24, "Sol · Gateway… +3 docked"}, // one short: the name gives a cell
		{20, "Sol · Gat… +3 docked"},     // name down to dockedNameMin (4 cells)
		{19, "Sol · Gateway-1 +3"},       // the long tail no longer fits with 4 name cells: short tail, whole name back
		{14, "Sol · Gate… +3"},
		{10, "Sol · … +3"},
	} {
		got := fit(tc.avail)
		if got != tc.want || lipgloss.Width(got) > tc.avail {
			t.Errorf("avail %d: %q (%d cells), want %q", tc.avail, got, lipgloss.Width(got), tc.want)
		}
	}
	if _, f := dockedTitleName("Sol · ", "Kern-1", 0, ""); f(100) != "Sol · Kern-1" {
		t.Errorf("a lone vessel gets a count: %q", f(100))
	}
	// With parts after the name (`focus:`) and a `VESSEL n/m` in the head, those
	// go BEFORE the count does (review L3 F4): it was cut from the right, count first.
	_, fit2 := dockedTitleName("Sol · VESSEL 1/2 · ", "Gateway-1", 3, " · focus: Earth")
	for _, tc := range []struct {
		avail int
		want  string
	}{
		{53, "Sol · VESSEL 1/2 · Gateway-1 +3 docked · focus: Earth"}, // equal: nothing cut
		{52, "Sol · VESSEL 1/2 · Gateway… +3 docked · focus: Earth"},
		{46, "Sol · VESSEL 1/2 · Gateway-1 +3 · focus: Earth"}, // short tail beside the whole focus
		{38, "Sol · VESSEL 1/2 · … +3 · focus: Earth"},
		{37, "Sol · VESSEL 1/2 · Gateway… +3 docked"}, // the focus goes before the count shortens again
		{31, "Sol · VESSEL 1/2 · Gateway-1 +3"},
		{22, "Sol · VESSEL 1… · … +3"}, // the head gives way last; the count is whole
	} {
		if got := fit2(tc.avail); got != tc.want || lipgloss.Width(got) > tc.avail {
			t.Errorf("avail %d: %q (%d cells), want %q", tc.avail, got, lipgloss.Width(got), tc.want)
		}
	}
	// The whole title at 140 columns on a release build, a launched vessel with a
	// second vessel in the list, F2 declutter on or the camera on Earth.
	old := version.Version
	t.Cleanup(func() { version.Version = old })
	version.Version = "v0.73.0"
	for _, tc := range []struct {
		name               string
		declutter, onEarth bool
		proximity          bool
	}{
		{"plain", false, false, false},
		{"declutter", true, false, false},
		{"focus Earth", false, true, false},
		{"declutter, Proximity", true, false, true},
		{"focus Earth, Proximity", false, true, true},
	} {
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatal(err)
		}
		c := w.ActiveCraft()
		c.Name = "Gateway-1"
		c.DockedComponents = make([]spacecraft.DockedComponent, 5) // two parts, three tugs docked on
		for k := 2; k < 5; k++ {
			c.DockedComponents[k].CraftID = uint64(k)
		}
		c.LiftoffSimTime = w.Clock.SimTime.Add(-time.Hour) // launched: the T+ clock takes room
		if _, err := w.SpawnCraft(sim.SpawnSpec{AltitudeM: 400e3}); err != nil {
			t.Fatal(err)
		}
		w.ActiveCraftIdx = 0
		if tc.onEarth {
			for i, b := range w.System().Bodies {
				if b.EnglishName == "Earth" {
					w.Focus = sim.Focus{Kind: sim.FocusBody, BodyIdx: i}
				}
			}
		}
		if tc.proximity {
			w.ViewMode = sim.ViewProximity
		}
		v := NewOrbitView(launchThemeForTest())
		v.declutter = tc.declutter
		v.Resize(DesignWidth, DesignHeight)
		title := strings.TrimRight(ansi.Strip(strings.Split(v.Render(w, 0, DesignWidth, DesignHeight), "\n")[0]), " ")
		if !strings.Contains(title, " +3") || !strings.Contains(title, "Sol") {
			t.Errorf("%s: the count or the system name is gone: %q", tc.name, title)
		}
	}
}

// The map and Proximity titles at 140 columns carry `+N docked` for a composite
// and the count survives F2 declutter. Redundant with: none.
func TestMapTitleShowsTheDockedCountAt140(t *testing.T) {
	v := NewOrbitView(launchThemeForTest())
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	c.Name = "Gateway-1"
	c.DockedComponents = make([]spacecraft.DockedComponent, 5) // Gateway's two parts, three tugs docked on
	for k := 2; k < 5; k++ {
		c.DockedComponents[k].CraftID = uint64(k)
	}
	for _, cols := range []int{200, DesignWidth} {
		v.Resize(cols, DesignHeight)
		title := strings.TrimRight(strings.Split(v.Render(w, 0, cols, DesignHeight), "\n")[0], " ")
		t.Logf("%d: %s", cols, title)
		if !strings.Contains(title, "Gateway-1 +3 docked") {
			t.Errorf("%d cols: title lacks `Gateway-1 +3 docked`: %q", cols, title)
		}
	}
	// Short of room (F2 declutter adds 16 cells on the right) the long name is
	// cut and the count stays whole.
	c.Name = "Falcon Heavy-1-booster2"
	v.declutter = true
	v.Resize(DesignWidth, DesignHeight)
	title := strings.Split(v.Render(w, 0, DesignWidth, DesignHeight), "\n")[0]
	if !strings.Contains(title, "… +3 docked") {
		t.Errorf("cut name, whole count expected: %q", title)
	}
}

// A vessel as spawned shows no count, whatever its parts: every loadout in the
// catalog, with the title read at 200 columns. Redundant with: none.
func TestTitleShowsNoCountForAVesselAsSpawned(t *testing.T) {
	for _, id := range spacecraft.LoadoutOrder {
		w, err := sim.NewWorld()
		if err != nil {
			t.Fatal(err)
		}
		w.Crafts, w.ActiveCraftIdx = nil, -1
		if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3}); err != nil || len(w.Crafts) != 1 {
			continue
		}
		v := NewOrbitView(launchThemeForTest())
		v.Resize(200, DesignHeight)
		if title := strings.Split(v.Render(w, 0, 200, DesignHeight), "\n")[0]; strings.Contains(title, "docked") {
			t.Errorf("%s as spawned: %q", id, title)
		}
	}
}
