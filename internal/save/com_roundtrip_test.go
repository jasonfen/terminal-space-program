// New file, one reason: the engine end on the wire (#1176) is one contract for
// every vessel, and no existing round-trip file owns the position.

package save

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// A save carries the engine end, not the center of mass, so a save, a load and
// a second save leave every hull where it was, on the ground and in flight.
func TestSaveCarriesTheEngineEndAndMovesNoHull(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Falcon-9", ParentBodyID: "earth", Launchpad: true, Latitude: sim.DefaultLaunchpadLatitude}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Falcon-9", ParentBodyID: "earth", AltitudeM: 400e3}); err != nil {
		t.Fatal(err)
	}
	w.Tick()
	path := filepath.Join(t.TempDir(), "s.json")
	was := w
	for round := 0; round < 3; round++ {
		if err := Save(was, path); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, c := range w.Crafts {
			g := got.Crafts[i]
			// an engine end of a side-docked stack reads the side direction again: micrometres
			if d := g.EngineEnd().Sub(c.EngineEnd()).Norm(); d > 1e-6 {
				t.Errorf("round %d: %s hull moved %.6f m", round, c.Name, d)
			}
			if d := g.State.R.Sub(c.State.R).Norm(); d > 1e-6 {
				t.Errorf("round %d: %s center of mass moved %.6f m", round, c.Name, d)
			}
			if off := c.State.R.Sub(c.EngineEnd()).Norm(); (off < 1) != c.Landed {
				t.Errorf("%s landed %v is %.2f m from its engine end: nothing is tested", c.Name, c.Landed, off)
			}
		}
		was = got
	}
}

// A save written before #1176 holds the engine end: its hulls load where they
// were, and the first tick does not move them.
func TestOldSaveLoadsWithItsHullsWhereTheyWere(t *testing.T) {
	flying := 0
	for _, f := range []string{"v14_main_872bc16.json", "v15_main_23e28e0.json", "v25_main_c9904a7.json", "radial_dock_playtest_20261203.json"} {
		path := filepath.Join("testdata", f)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var env struct {
			Payload struct {
				Crafts []Craft `json:"crafts"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		w, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(env.Payload.Crafts) != len(w.Crafts) || len(w.Crafts) == 0 {
			t.Fatalf("%s: %d vessels in the file, %d loaded", f, len(env.Payload.Crafts), len(w.Crafts))
		}
		for i, c := range w.Crafts {
			if d := c.EngineEnd().Sub(vec3To(env.Payload.Crafts[i].R)).Norm(); d > 1e-5 {
				t.Errorf("%s: %s loads %.6f m from where it was saved", f, c.Name, d)
			}
			r := c.State.R
			sim.Recenter(c)
			if c.State.R != r {
				t.Errorf("%s: %s moves %.6f m on its first tick", f, c.Name, c.State.R.Sub(r).Norm())
			}
			if c.State.R != c.EngineEnd() && c.CurrentAttitudeDir != (orbital.Vec3{}) {
				flying++
			}
		}
	}
	if flying == 0 {
		t.Fatal("no flying vessel in the fixtures: nothing is tested")
	}
}
