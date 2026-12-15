package save_test

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// slsSaveWorld is the default world with a marked SLS as the active craft.
func slsSaveWorld(t *testing.T) (*sim.World, *spacecraft.Spacecraft) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := spacecraft.NewFromLoadout(spacecraft.LoadoutSLSBlock1ID)
	c.Primary = w.Crafts[0].Primary
	c.State = w.Crafts[0].State
	c.SyncFields()
	c.State.M = c.TotalMass()
	w.Crafts[0] = c
	w.ActiveCraftIdx = 0
	if !c.Stages[0].LitWithAbove {
		t.Fatal("setup: SLS bottom stage is not marked")
	}
	return w, c
}

func saveLoad(t *testing.T, w *sim.World) *sim.World {
	t.Helper()
	path := filepath.Join(t.TempDir(), "save.json")
	if err := save.Save(w, path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := save.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return got
}

// ADR 0058 guard 12: the mark and a set BoosterThrottle of 0 survive a save;
// a nil throttle stays nil.
func TestBoosterMarkAndZeroThrottleRoundTrip(t *testing.T) {
	w, c := slsSaveWorld(t)
	zero := 0.0
	c.BoosterThrottle = &zero
	got := saveLoad(t, w).ActiveCraft()
	if !got.Stages[0].LitWithAbove || got.Stages[1].LitWithAbove {
		t.Errorf("marks after the wire = %v/%v, want true/false", got.Stages[0].LitWithAbove, got.Stages[1].LitWithAbove)
	}
	if got.BoosterThrottle == nil || *got.BoosterThrottle != 0 {
		t.Errorf("BoosterThrottle after the wire = %v, want a set 0", got.BoosterThrottle)
	}

	c.BoosterThrottle = nil
	if got := saveLoad(t, w).ActiveCraft(); got.BoosterThrottle != nil {
		t.Errorf("nil BoosterThrottle came back as %v", *got.BoosterThrottle)
	}
}

// A saved SLS comes back lit as a pair: both tanks drain once the burn starts.
func TestSavedSLSReloadsLitAndBothTanksDrain(t *testing.T) {
	w, c := slsSaveWorld(t)
	c.Throttle = 1
	c.EngineMode = spacecraft.EngineMain
	w.StartManualBurn()
	for i := 0; i < 3; i++ {
		w.Tick()
	}
	got := saveLoad(t, w)
	r := got.ActiveCraft()
	if n := len(spacecraft.LitStages(r.Stages)); n != 2 {
		t.Fatalf("LitStages after load has %d stages, want 2", n)
	}
	r.Throttle = 1
	r.EngineMode = spacecraft.EngineMain
	srb0, core0 := r.Stages[0].FuelMass, r.Stages[1].FuelMass
	got.StartManualBurn()
	if r.ManualBurn == nil {
		t.Fatal("burn did not start after load")
	}
	got.Tick()
	if r.Stages[0].FuelMass >= srb0 || r.Stages[1].FuelMass >= core0 {
		t.Errorf("tanks after one tick: SRB %v->%v core %v->%v, want both draining",
			srb0, r.Stages[0].FuelMass, core0, r.Stages[1].FuelMass)
	}
}

// A v15 envelope (written before the mark existed) loads unmarked with no
// booster throttle, as ADR 0058 decision 13 says: the mark is not re-derived
// from the catalog. The fixture holds an SLS.
func TestV15SaveLoadsUnmarked(t *testing.T) {
	w, err := save.Load("testdata/v15_main_23e28e0.json")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c := craftNamed(t, w, "SLS-Block1-1")
	for i, s := range c.Stages {
		if s.LitWithAbove {
			t.Errorf("stage %d (%s) loaded marked from a v15 save", i, s.Name)
		}
	}
	if c.BoosterThrottle != nil {
		t.Error("v15 save loaded with a BoosterThrottle")
	}
}

// Every fixture in testdata still loads (a migration bug bricks a save).
func TestEveryFixtureStillLoads(t *testing.T) {
	paths, _ := filepath.Glob("testdata/*.json")
	if len(paths) < 2 {
		t.Fatalf("found %d fixtures, want at least the v14 and v15", len(paths))
	}
	for _, p := range paths {
		if _, err := save.Load(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// The writer stamps 27 (typed points, SiteFix), so a v26 reader refuses the
// file; a version past ours is refused here, and a v26 file still loads.
func TestWriterStampsV27AndNewerIsRefused(t *testing.T) {
	if save.SchemaVersion != 27 {
		t.Fatalf("SchemaVersion = %d, want 27", save.SchemaVersion)
	}
	w, _ := slsSaveWorld(t)
	path := filepath.Join(t.TempDir(), "save.json")
	if err := save.Save(w, path); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var f save.File
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.Version != 27 {
		t.Errorf("written version = %d, want 27", f.Version)
	}
	if _, err := save.Load(path); err != nil {
		t.Errorf("v27 load = %v", err)
	}
	for _, v := range []int{26, 28} {
		f.Version = v
		raw, _ = json.Marshal(f)
		_ = os.WriteFile(path, raw, 0o644)
		_, err := save.Load(path)
		if v == 26 && err != nil {
			t.Errorf("v26 load = %v, want it to load", err)
		}
		if v == 28 && !errors.Is(err, save.ErrSchemaMismatch) {
			t.Errorf("v28 load = %v, want ErrSchemaMismatch", err)
		}
	}
}

// A handed-over or docked SLS (relay/serve use CraftToWireForTransfer) keeps
// its mark and a set 0 booster throttle.
func TestTransferWireKeepsBoosterMark(t *testing.T) {
	_, c := slsSaveWorld(t)
	zero := 0.0
	c.BoosterThrottle = &zero
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	got, err := save.CraftFromWire(save.CraftToWireForTransfer(c), w.Systems)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Stages[0].LitWithAbove || got.BoosterThrottle == nil || *got.BoosterThrottle != 0 {
		t.Errorf("transfer lost the booster state: mark=%v throttle=%v", got.Stages[0].LitWithAbove, got.BoosterThrottle)
	}
}

// R9: a burn planned on the SuperDracos (N's plan, then a hold key) and saved
// mid-burn reloads on the SuperDracos and still delivers its full dv. The node
// carries no AdvisoryKey, so only the saved Engine can say which engine.
func TestSuperDracoBurnSavedMidBurnKeepsItsEngine(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Dragon", ParentBodyID: "earth", AltitudeM: 200e3})
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range w.Crafts {
		if x == c {
			w.SetActiveCraftIdx(i)
		}
	}
	c.Stages = c.Stages[len(c.Stages)-1:]
	c.SyncFields()
	c.Crewed, c.Controllable = true, true
	const dv = 159.0
	isp := c.Stages[c.LitStage()].SuperIsp
	m0 := c.TotalMass()
	c.OnLandingBrake(func() {
		w.PlanNode(sim.ManeuverNode{TriggerTime: w.Clock.SimTime.Add(30 * time.Second), Mode: spacecraft.BurnPrograde, DV: dv, Duration: c.BurnTimeForDV(dv), PrimaryID: c.Primary.ID})
	})
	for i := 0; i < 20*60 && c.ActiveBurn == nil; i++ {
		w.Tick()
	}
	if c.ActiveBurn == nil {
		t.Fatal("the node never fired")
	}
	for i := 0; i < 20; i++ { // a second into the burn
		w.Tick()
	}
	w = saveLoad(t, w)
	c = w.ActiveCraft()
	if c.ActiveBurn == nil {
		t.Fatal("the burn did not survive the save")
	}
	for i := 0; i < 20*60 && c.ActiveBurn != nil; i++ {
		w.Tick()
	}
	want := m0 * (1 - math.Exp(-dv/(isp*9.80665)))
	if got := m0 - c.TotalMass(); got < 0.9*want || got > 1.1*want {
		t.Errorf("burn used %.1f kg across the reload, want %.1f kg on the SuperDracos (Isp %.0f)", got, want, isp)
	}
}

// #1012: the burn's engine is not on the wire, so the loader puts N's own nodes
// (deorbit, entry, correction) back on the SuperDracos; a node with no advisory key
// stays on the main engine (a Dragon's hold-key burn is the pilot's choice).
func TestSaveLoadPutsNsAdvisoryNodesOnTheSuperDracos(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Dragon", ParentBodyID: "earth", AltitudeM: 200e3})
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range w.Crafts {
		if x == c {
			w.SetActiveCraftIdx(i)
		}
	}
	c.Stages = c.Stages[len(c.Stages)-1:]
	c.SyncFields()
	c.Crewed, c.Controllable = true, true
	if !c.HasSuperDraco() {
		t.Fatal("setup: the Dragon has no SuperDracos")
	}
	keys := []string{sim.AdvisoryKeyDeorbit, sim.AdvisoryKeyEntry, sim.AdvisoryKeyCorrection, ""}
	for i, k := range keys {
		w.PlanNode(sim.ManeuverNode{TriggerTime: w.Clock.SimTime.Add(time.Duration(i+1) * time.Hour), Mode: spacecraft.BurnPrograde, DV: 10, Duration: c.BurnTimeForDV(10), PrimaryID: c.Primary.ID, AdvisoryKey: k})
	}
	if len(c.Nodes) != len(keys) {
		t.Fatalf("setup: %d nodes planted, want %d", len(c.Nodes), len(keys))
	}
	for _, n := range c.Nodes {
		if n.Engine != spacecraft.EngineMain {
			t.Fatalf("setup: node %q planned on engine %v, want the main engine so the loader has work to do", n.AdvisoryKey, n.Engine)
		}
	}
	w = saveLoad(t, w)
	c = w.ActiveCraft()
	if len(c.Nodes) != len(keys) {
		t.Fatalf("%d nodes after load, want %d", len(c.Nodes), len(keys))
	}
	for _, n := range c.Nodes {
		want := spacecraft.EngineSuperDraco
		if n.AdvisoryKey == "" {
			want = spacecraft.EngineMain
		}
		if n.Engine != want {
			t.Errorf("node %q on engine %v after load, want %v", n.AdvisoryKey, n.Engine, want)
		}
	}
}

// ADR 0074 decision 8 (schema 26): a save from main (v25, a Gateway docked with
// a Dragon) loads as the legacy chain it always was, with no mate and no mark;
// a composite with a mate and a mark that is saved keeps both. (Until schema 26
// the mate was the one thing a reload lost, and this test pinned that.)
func TestV25CompositeLoadsAsTheChainAndSchema26KeepsMates(t *testing.T) {
	w, err := save.Load("testdata/v25_main_c9904a7.json")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c := craftNamed(t, w, "Gateway-1")
	if len(c.DockedComponents) != 2 || len(c.Stages) != 4 || c.DockedComponents[0].Name != "Gateway-1" || c.DockedComponents[1].Name != "Dragon-1" {
		t.Fatalf("v25 composite loaded as %d components, %d stages", len(c.DockedComponents), len(c.Stages))
	}
	for i, k := range c.DockedComponents {
		if k.Mate != nil || k.DockedEnds != nil {
			t.Errorf("component %d loaded with a mate or a mark from a v25 save", i)
		}
	}
	fuel := func(c *spacecraft.Spacecraft) (f float64) {
		for _, s := range c.Stages {
			f += s.FuelMass
		}
		return
	}
	f0 := fuel(c)
	c.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-a"}
	c.DockedComponents[1].DockedEnds = []string{"top"}
	path := filepath.Join(t.TempDir(), "s.json")
	if err := save.Save(w, path); err != nil {
		t.Fatal(err)
	}
	back, err := save.Load(path)
	if err != nil {
		t.Fatalf("reload with a mate: %v", err)
	}
	r := craftNamed(t, back, "Gateway-1")
	if len(back.Crafts) != len(w.Crafts) || len(r.DockedComponents) != 2 || len(r.Stages) != 4 || fuel(r) != f0 ||
		r.DockedComponents[0].Name != "Gateway-1" || r.DockedComponents[1].Name != "Dragon-1" {
		t.Errorf("reload lost something: %d vessels, %d components, %d stages, fuel %.3f vs %.3f", len(back.Crafts), len(r.DockedComponents), len(r.Stages), fuel(r), f0)
	}
	m := r.DockedComponents[1].Mate
	if m == nil || *m != *c.DockedComponents[1].Mate || len(r.DockedComponents[1].DockedEnds) != 1 {
		t.Errorf("the mate and the mark did not survive a schema 26 save: %+v %v", m, r.DockedComponents[1].DockedEnds)
	}
}

// A damaged mate record (a host out of range, a part hosted on itself, a
// loop) loads as the legacy chain, with every name and stage still there; it
// never loops the layout. Equal case: the last valid host index is accepted.
func TestCorruptMatesLoadAsTheChain(t *testing.T) {
	for name, mates := range map[string][2]*spacecraft.DockMate{
		"host out of range": {nil, {End: "top", Host: 2, HostEnd: "bottom"}},
		"negative host":     {nil, {End: "top", Host: -1, HostEnd: "bottom"}},
		"hosted on itself":  {nil, {End: "top", Host: 1, HostEnd: "bottom"}},
		"a loop":            {{End: "top", Host: 1, HostEnd: "bottom"}, {End: "top", Host: 0, HostEnd: "bottom"}},
		"last valid host":   {nil, {End: "top", Host: 0, HostEnd: "bottom"}},
	} {
		w, err := save.Load("testdata/v25_main_c9904a7.json")
		if err != nil {
			t.Fatal(err)
		}
		c := craftNamed(t, w, "Gateway-1")
		c.DockedComponents[0].Mate, c.DockedComponents[1].Mate = mates[0], mates[1]
		path := filepath.Join(t.TempDir(), "s.json")
		if err := save.Save(w, path); err != nil {
			t.Fatal(err)
		}
		back, err := save.Load(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r := craftNamed(t, back, "Gateway-1")
		got := r.DockedComponents[1].Mate != nil
		if got != (name == "last valid host") || len(r.DockedComponents) != 2 || len(r.Stages) != 4 {
			t.Errorf("%s: mate kept %v, %d components, %d stages", name, got, len(r.DockedComponents), len(r.Stages))
		}
		_ = sim.ReportBlocks(r) // the layout terminates
	}
}
