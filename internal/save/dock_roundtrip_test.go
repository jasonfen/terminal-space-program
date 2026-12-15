package save_test

// New file, one-line reason: booster_roundtrip_test.go is about boosters and
// this is one table of stack scenarios (ADR 0074 decision 8) over save/load.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// stackWorld spawns a lone station (idx 0) of the given loadout at 400 km.
func stackWorld(t *testing.T, id string) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = nil, -1
	if _, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3}); err != nil {
		t.Fatal(err)
	}
	w.SetActiveCraftIdx(0)
	return w
}

// dockOn spawns a vessel of loadout id beside the station (idx 0) and docks it
// on the station's n-th free port (the station flown, or the visitor when
// lead). The station stays Crafts[0] unless the visitor leads.
func dockOn(t *testing.T, w *sim.World, id string, n int, lead bool) {
	t.Helper()
	st := w.Crafts[0]
	ports := sim.VesselPortGeometry(st).Ports
	if n >= len(ports) {
		t.Fatalf("station has %d free ports, want port %d", len(ports), n)
	}
	key := ports[n].Key
	v, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	v.State = st.State
	vi, si := len(w.Crafts)-1, 0
	w.SetActiveCraftIdx(vi)
	w.SetTargetCraft(si)
	w.SetTargetPort(key)
	if lead {
		w.DockCrafts(vi, si)
	} else {
		w.SetActiveCraftIdx(si)
		w.DockCrafts(si, vi)
	}
	if len(w.Crafts) != 1 {
		t.Fatalf("%d vessels after the dock on %q, want 1", len(w.Crafts), key)
	}
}

// picture is everything the save must keep about a stack: the drawn blocks,
// the free ports and the visitors' names on the others, the flight-dock
// count, the aim, the t card's port, the S-IVB rows, the U rows, and what
// space answers (taken last: it presses on the world it is given).
func picture(w *sim.World) string {
	var b strings.Builder
	for _, c := range w.Crafts {
		fmt.Fprintf(&b, "%s count=%d aim=%q ports=%v blocks=%v rows=%v sivb=%v\n", c.Name,
			spacecraft.DockedCount(c.DockedComponents), c.PortAim, sim.ReportPorts(c), sim.ReportBlocks(c),
			w.ReleaseRows(indexOf(w, c)), w.SIVBRows(indexOf(w, c)))
		for k, dc := range c.DockedComponents {
			fmt.Fprintf(&b, "  %d %s mate=%v ends=%v\n", k, dc.Name, dc.Mate, dc.DockedEnds)
		}
	}
	fmt.Fprintf(&b, "target=%v port=%q\n", w.Target.Kind, w.Target.Port)
	return b.String()
}

func indexOf(w *sim.World, c *spacecraft.Spacecraft) int {
	for i, x := range w.Crafts {
		if x == c {
			return i
		}
	}
	return -1
}

// spaceAnswer presses space until it stops answering and reports the errors
// and what is left; it changes w.
func spaceAnswer(w *sim.World) string {
	var b strings.Builder
	for i := 0; i < 6; i++ {
		_, _, err := w.StageActive(w.ActiveCraftIdx)
		switch {
		case err == nil:
			b.WriteString("dropped;")
		case errors.Is(err, sim.ErrStageAtDock):
			b.WriteString("at-dock;")
		default:
			b.WriteString(err.Error() + ";")
		}
	}
	fmt.Fprintf(&b, " vessels=%d stages=%d", len(w.Crafts), len(w.ActiveCraft().Stages))
	return b.String()
}

func reload(t *testing.T, w *sim.World) *sim.World {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.json")
	if err := save.Save(w, p); err != nil {
		t.Fatal(err)
	}
	out, err := save.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// ADR 0074 decision 8: a composite saved and loaded comes back with the same
// picture, ports, count, aim and space answer (before schema 26 it came back
// as a legacy chain with no marks: side visitors fell onto the top, the count
// and the space rule fell back to the CraftID rule). Redundant with:
// TestV25CompositeLoadsUnchangedAndMatesAreTheOnlyLoss (rewritten below).
func TestStackScenariosSurviveASaveAndLoad(t *testing.T) {
	cases := map[string]func(t *testing.T) *sim.World{
		"HALO with four visitors": func(t *testing.T) *sim.World { // PPE came with the Gateway, three tugs fill the rest
			w := stackWorld(t, "Gateway")
			for i := 0; i < 3; i++ {
				dockOn(t, w, "RCS-tug", 0, false)
			}
			return w
		},
		"PPE undocked with visitors left on": func(t *testing.T) *sim.World {
			w := stackWorld(t, "Gateway")
			dockOn(t, w, "RCS-tug", 0, false)
			dockOn(t, w, "RCS-tug", 0, false)
			for _, r := range w.ReleaseRows(0) {
				if r.Name == "PPE" && !w.ReleaseVessel(0, r.Comp) {
					t.Fatal("setup: PPE would not release")
				}
			}
			return w
		},
		"a tug leading": func(t *testing.T) *sim.World {
			w := stackWorld(t, "Gateway")
			dockOn(t, w, "RCS-tug", 1, true)
			return w
		},
		"the S-IVB case": func(t *testing.T) *sim.World {
			w := stackWorld(t, "Apollo-TLI")
			dockOn(t, w, "RCS-tug", 0, false)
			if len(w.SIVBRows(w.ActiveCraftIdx)) != 1 {
				t.Fatal("setup: no S-IVB row")
			}
			return w
		},
		"the t card's aimed port on a vessel not docked yet": func(t *testing.T) *sim.World {
			w := stackWorld(t, "Gateway")
			v, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
			if err != nil {
				t.Fatal(err)
			}
			v.State = w.Crafts[0].State
			w.SetActiveCraftIdx(1)
			w.SetTargetCraft(0)
			w.SetTargetPort("1:side-b")
			if w.Crafts[0].PortAim != "1:side-b" || w.Target.Port == "" {
				t.Fatalf("setup: aim %q target port %q", w.Crafts[0].PortAim, w.Target.Port)
			}
			return w
		},
		"Gateway on Gateway": func(t *testing.T) *sim.World {
			w := stackWorld(t, "Gateway")
			dockOn(t, w, "Gateway", 0, false)
			return w
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			w := build(t)
			want := picture(w)
			got := picture(reload(t, w))
			if got != want {
				t.Errorf("the picture changed over a save and load:\n--- before\n%s--- after\n%s", want, got)
			}
			w2 := reload(t, w)
			if len(w.Crafts) == 1 {
				if a, b := spaceAnswer(w), spaceAnswer(w2); a != b {
					t.Errorf("space answers %q before the save, %q after", a, b)
				}
			}
		})
	}
}

// The migration from 25 is identity: a v25 save from main loads, lays out the
// way the legacy chain always did (no mate, no mark: the CraftID rule decides
// what space may part), and saved again is the same payload at version 26 with
// no new key written for it. Every v25 fixture is held to it. Redundant with: none.
func TestV25SavesLoadAndLayOutAsBefore(t *testing.T) {
	paths, _ := filepath.Glob("testdata/v25_*.json")
	if len(paths) == 0 {
		t.Fatal("no v25 fixture")
	}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var in save.File
		if err := json.Unmarshal(raw, &in); err != nil || in.Version != 25 {
			t.Fatalf("%s: version %d (%v), want a v25 file", p, in.Version, err)
		}
		w, err := save.Load(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		for _, c := range w.Crafts {
			for k, dc := range c.DockedComponents {
				if dc.Mate != nil || dc.DockedEnds != nil {
					t.Errorf("%s: %s part %d read a mate or a mark out of a v25 save", p, c.Name, k)
				}
			}
		}
		before := picture(w)
		out := filepath.Join(t.TempDir(), "again.json")
		if err := save.Save(w, out); err != nil {
			t.Fatal(err)
		}
		raw2, _ := os.ReadFile(out)
		var again save.File
		if err := json.Unmarshal(raw2, &again); err != nil || again.Version != save.SchemaVersion {
			t.Fatalf("%s: resaved at version %d (%v)", p, again.Version, err)
		}
		// the load normalises a few things on its own (a vessel with no ID gets
		// one, next_craft_id follows), the same as on the v25 binary: what the
		// bump must not touch is the docked parts, byte for byte, and a second
		// round trip must be a fixed point.
		// Re-pinned for the Gateway migration (review L2 F7): a Gateway stage's ports are
		// backfilled from the catalog (TestV25GatewayLoadsWithHALOsFourPorts pins that),
		// so they are set aside on both sides here.
		unport := func(comps []save.DockedComponent) []save.DockedComponent {
			out := append([]save.DockedComponent(nil), comps...)
			for i := range out {
				out[i].Stages = append([]save.Stage(nil), out[i].Stages...)
				for j := range out[i].Stages {
					if out[i].Stages[j].LoadoutID == "Gateway" {
						out[i].Stages[j].Ports = nil
					}
				}
			}
			return out
		}
		for ci := range in.Payload.Crafts {
			a, _ := json.Marshal(unport(again.Payload.Crafts[ci].DockedComponents))
			b, _ := json.Marshal(unport(in.Payload.Crafts[ci].DockedComponents))
			if string(a) != string(b) {
				t.Errorf("%s: v25 -> v26 changed the docked parts of %s:\n got  %s\n want %s", p, in.Payload.Crafts[ci].Name, a, b)
			}
		}
		w2, err := save.Load(out)
		if err != nil {
			t.Fatal(err)
		}
		if after := picture(w2); after != before {
			t.Errorf("%s: the layout changed over the bump:\n%s\n%s", p, before, after)
		}
		out2 := filepath.Join(t.TempDir(), "third.json")
		if err := save.Save(w2, out2); err != nil {
			t.Fatal(err)
		}
		raw3, _ := os.ReadFile(out2)
		var third save.File
		_ = json.Unmarshal(raw3, &third)
		if !reflect.DeepEqual(third.Payload, again.Payload) {
			t.Errorf("%s: a second round trip is not a fixed point", p)
		}
	}
}

// The transfer wire (CraftToWireForTransfer, what the dock ledger parks and a
// host restart reads back through SeedFull) carries the mates and marks too:
// a parked stack with a side visitor comes back with the same picture.
// Redundant with: none.
func TestTransferWireKeepsTheMatesAndMarks(t *testing.T) {
	w := stackWorld(t, "Gateway")
	dockOn(t, w, "RCS-tug", 0, false)
	dockOn(t, w, "RCS-tug", 0, false)
	c := w.Crafts[0]
	systems := w.Systems
	back, err := save.CraftFromWire(save.CraftToWireForTransfer(c), systems)
	if err != nil {
		t.Fatal(err)
	}
	for k := range c.DockedComponents {
		a, b := c.DockedComponents[k], back.DockedComponents[k]
		if fmt.Sprint(a.Mate, a.DockedEnds) != fmt.Sprint(b.Mate, b.DockedEnds) {
			t.Errorf("part %d: mate/marks %v %v came back %v %v", k, a.Mate, a.DockedEnds, b.Mate, b.DockedEnds)
		}
	}
	if spacecraft.DockedCount(back.DockedComponents) != 2 || fmt.Sprint(sim.ReportPorts(back)) != fmt.Sprint(sim.ReportPorts(c)) {
		t.Errorf("the transfer wire changed the stack: count %d, ports %v want %v", spacecraft.DockedCount(back.DockedComponents), sim.ReportPorts(back), sim.ReportPorts(c))
	}
}

// The save picker and the header reader read old files and new: a v15 and a v25
// fixture and a save this build writes all list as readable. Redundant with: none.
func TestPickerListsOldAndNewSaves(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	dir, err := save.SavesDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"v15_main_23e28e0.json", "v25_main_c9904a7.json"} {
		raw, err := os.ReadFile(filepath.Join("testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := stackWorld(t, "Gateway")
	dockOn(t, w, "RCS-tug", 0, false)
	info, err := save.WriteNamed(w, "side visitor")
	if err != nil {
		t.Fatal(err)
	}
	list, err := save.List()
	if err != nil || len(list) != 3 {
		t.Fatalf("listed %d saves (%v), want 3", len(list), err)
	}
	for _, e := range list {
		if e.Unreadable {
			t.Errorf("%s listed unreadable: %s", e.ID, e.Note)
		}
		if _, err := save.ReadHeader(filepath.Join(dir, e.ID)); err != nil {
			t.Errorf("%s: header: %v", e.ID, err)
		}
	}
	if _, err := save.LoadID(info.ID); err != nil {
		t.Errorf("the new save does not load by ID: %v", err)
	}
}

// A Gateway already in a v25 save is given HALO's four ports on load, the number a
// newly spawned one has; the PPE and every other stage keep what they were saved
// with (review L2 F7).
func TestV25GatewayLoadsWithHALOsFourPorts(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = nil, -1
	fresh, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Gateway", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{}
	for _, s := range fresh.Stages {
		want[s.Name] = len(s.Ports())
	}
	if want["HALO"] != 4 {
		t.Fatalf("a new HALO has %d ports, test premise is 4", want["HALO"])
	}
	lw, err := save.Load("testdata/v25_main_c9904a7.json")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, c := range lw.Crafts {
		for _, s := range c.Stages {
			if s.LoadoutID == "Gateway" {
				seen++
				if got := len(s.Ports()); got != want[s.Name] {
					t.Errorf("loaded %s has %d ports, a new one has %d", s.Name, got, want[s.Name])
				}
			}
		}
		for _, k := range c.DockedComponents {
			for _, s := range k.Stages {
				if s.LoadoutID == "Gateway" && len(s.Ports()) != want[s.Name] {
					t.Errorf("docked record of %s has %d ports, a new one has %d", s.Name, len(s.Ports()), want[s.Name])
				}
			}
		}
	}
	if seen != 2 {
		t.Fatalf("saw %d Gateway stages in the save, want PPE and HALO", seen)
	}
}
