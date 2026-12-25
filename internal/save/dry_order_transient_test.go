package save

import (
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TestDryOrderIsTransientAcrossSaveLoad (#466): the dry-armed standing
// order is deliberately not persisted (ManualBurn and Throttle are not
// either), so a reloaded vessel has cold engines and no order, and cannot
// pin warp. Pins that a saved dry-armed vessel does not come back armed.
func TestDryOrderIsTransientAcrossSaveLoad(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	c.Stages = []spacecraft.Stage{
		{Name: "Descent", DryMass: 500, FuelMass: 0, FuelCapacity: 20, Thrust: 200000, Isp: 250},
		{Name: "Ascent", DryMass: 800, FuelMass: 4000, FuelCapacity: 4000, Thrust: 100000, Isp: 300},
	}
	c.SyncFields()
	c.Throttle = 1
	c.DryOrder = true
	if !sim.StackDryArmed(c) {
		t.Fatal("setup: not dry-armed")
	}
	path := filepath.Join(t.TempDir(), "save.json")
	if err := Save(w, path); err != nil {
		t.Fatal(err)
	}
	w2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c2 := w2.ActiveCraft()
	if c2.DryOrder || sim.StackDryArmed(c2) {
		t.Error("dry-armed order survived save/load; it is meant to be transient")
	}
	if c2.ManualBurn != nil || w2.AnyCraftThrusting() {
		t.Error("loaded vessel is thrusting")
	}
}

// ADR 0081 slice 6: an ascent survives save and load. Each case flies one
// world from L to the end, writing a save at each phase on the way (saving reads
// the world only, so that flight is the never-saved one), then flies every save
// to the end and compares what is left.
func TestAscentSurvivesSaveAndLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("slow; skipped under -short")
	}
	air := func(c *spacecraft.Spacecraft) bool { return c.Ascent.Air && !c.Ascent.Rising }
	lower := func(c *spacecraft.Spacecraft) bool {
		return !c.Ascent.Air && !c.Ascent.Coast && c.Stages[0].Name != "F9-S2"
	}
	upper := func(c *spacecraft.Spacecraft) bool { return !c.Ascent.Coast && c.Stages[0].Name == "F9-S2" }
	rise := func(c *spacecraft.Spacecraft) bool { return c.Ascent.Rising }
	coast := func(c *spacecraft.Spacecraft) bool { return c.Ascent.Coast && c.ActiveBurn == nil }
	firing := func(c *spacecraft.Spacecraft) bool { return c.Ascent.Coast && c.ActiveBurn != nil }
	nearCut := func(c *spacecraft.Spacecraft) bool { return upTo(c, 120) }
	type phase struct {
		name string
		at   func(*spacecraft.Spacecraft) bool // of the climbing vessel; nil: coreEntry
	}
	// 5 s before the `ship auto` core lights its entry burn, its correction look spent
	coreEntry := func(w *sim.World) bool {
		for _, b := range w.Crafts {
			if b.Role != spacecraft.RoleJettisonedStage || b.Stages[0].RecoverMode != spacecraft.RecoverShipAuto {
				continue
			}
			for _, n := range b.Nodes {
				if lead := n.TriggerTime.Add(-n.Duration / 2).Sub(w.Clock.SimTime); n.AdvisoryKey == sim.AdvisoryKeyEntry && lead > 0 && lead < 5*time.Second {
					return true
				}
			}
		}
		return false
	}
	lz := []sim.RecoverPick{{Mode: spacecraft.RecoverLZ}}
	for _, tc := range []struct {
		name, loadout string
		typedKm       float64
		setup         func(*spacecraft.Spacecraft)
		picks         []sim.RecoverPick
		phases        []phase
	}{
		{"Cargo Dragon to LZ on 045", "Falcon-9-Cargo-Dragon", 200, func(c *spacecraft.Spacecraft) { c.HeadingTrim = -math.Pi / 4 }, lz,
			[]phase{{"rise", rise}, {"pitch", air}, {"insertion, first stage", lower}, {"just before the cutoff", nearCut}, {"insertion, upper stage", upper}}},
		{"Dragon to 400", "Falcon-9-Dragon", 400, nil, lz,
			[]phase{{"insertion, upper stage", upper}, {"coast", coast}, {"finishing burn", firing}}},
		// part throttle and the core hold ended by hand: both reset on a load otherwise
		{"Falcon Heavy at 0.9", "Falcon-Heavy", 400, func(c *spacecraft.Spacecraft) { c.Throttle, c.CoreAutoOff = 0.9, true },
			[]sim.RecoverPick{{Mode: spacecraft.RecoverLZ}, {Mode: spacecraft.RecoverLZ}},
			[]phase{{"pitch", air}, {"coast", coast}}},
		{"Falcon Heavy core to its ship", "Falcon-Heavy", 400, nil, []sim.RecoverPick{{Mode: spacecraft.RecoverLZ}, {Mode: spacecraft.RecoverShip}},
			[]phase{{"core just before its entry burn", nil}}},
		{"Saturn V", "Saturn-V", 200, nil, nil, []phase{{"second stage", func(c *spacecraft.Spacecraft) bool { return !c.Ascent.Air && c.Stages[0].Name == "S-II" }}}},
		{"Moon", "Lander-Crewed", 100, nil, nil, []phase{{"rise", rise}, {"insertion", func(c *spacecraft.Spacecraft) bool { return !c.Ascent.Rising && !c.Ascent.Coast }}, {"coast", coast}}},
		{"late L past the speed", "Apollo-TLI", 400, nil, nil, []phase{{"terminal", func(c *spacecraft.Spacecraft) bool { return c.Ascent.Terminal && !c.Ascent.Coast }}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := ascentWorld(t, tc.loadout, tc.picks)
			c := w.ActiveCraft()
			if tc.setup != nil {
				tc.setup(c)
			}
			if tc.name == "late L past the speed" {
				up := c.State.R.Unit()
				along := c.State.V.Sub(up.Scale(c.State.V.Dot(up))).Unit()
				c.State.V = along.Scale(7870).Add(up.Scale(-400))
			}
			if err := w.EngageAscent(tc.typedKm * 1000); err != nil {
				t.Fatal(err)
			}
			dir, saved := t.TempDir(), 0
			flyOut(t, w, func() {
				if saved < len(tc.phases) && (tc.phases[saved].at == nil && coreEntry(w) || tc.phases[saved].at != nil && c.Ascent != nil && tc.phases[saved].at(c)) {
					if err := Save(w, filepath.Join(dir, tc.phases[saved].name)); err != nil {
						t.Fatal(err)
					}
					saved++
				}
			})
			if saved != len(tc.phases) {
				t.Fatalf("saved %d of %d phases, stuck before %q", saved, len(tc.phases), tc.phases[saved].name)
			}
			want := outcome(w)
			t.Logf("never saved: %s", want)
			for _, p := range tc.phases {
				got, err := Load(filepath.Join(dir, p.name))
				if err != nil {
					t.Fatal(err)
				}
				flyOut(t, got, func() {})
				o := outcome(got)
				t.Logf("saved in %s: %s", p.name, o)
				if !o.near(want) {
					t.Errorf("saved in %s: %s, never saved %s", p.name, o, want)
				}
			}
		})
	}
}

// ascentWorld is loadout alone on its pad (the Moon for a lander, a 170 km orbit
// for Apollo-TLI), throttle full.
func ascentWorld(t *testing.T, loadout string, picks []sim.RecoverPick) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = nil, -1
	spec := sim.SpawnSpec{LoadoutID: loadout, ParentBodyID: "earth", Launchpad: true,
		Latitude: sim.DefaultLaunchpadLatitude, LongitudeOffset: sim.DefaultLaunchpadLongitudeEast, Recover: picks}
	switch loadout {
	case "Lander-Crewed":
		spec = sim.SpawnSpec{LoadoutID: loadout, ParentBodyID: "moon", Launchpad: true, Latitude: 10}
	case "Apollo-TLI":
		spec = sim.SpawnSpec{LoadoutID: loadout, ParentBodyID: "earth", AltitudeM: 170e3, Inclination: 30}
	}
	c, err := w.SpawnCraft(spec)
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	c.Throttle = 1
	return w
}

// flyOut ticks until the ascent is over and every dropped stage is down, at 10x
// and in a quiet coast 100x, calling each tick before it is flown.
func flyOut(t *testing.T, w *sim.World, each func()) {
	t.Helper()
	c := w.ActiveCraft()
	for i := 0; i < 200_000; i++ {
		down := true
		for _, b := range w.Crafts {
			down = down && (b == c || b.Landed || b.Crashed || b.Stages[0].RecoverMode == spacecraft.RecoverNone)
		}
		if c.Ascent == nil && down {
			return
		}
		each()
		w.Clock.WarpIdx = 1
		if c.Ascent != nil && c.Ascent.Coast && c.ActiveBurn == nil && down {
			w.Clock.WarpIdx = 2
		}
		w.Tick()
	}
	t.Fatal("never finished")
}

type vesselEnd struct {
	name           string
	stages         int
	pe, ap, dv     float64
	landed, broken bool
	lat, lon       float64
}

type flightEnd []vesselEnd

func outcome(w *sim.World) (out flightEnd) {
	for _, c := range w.Crafts {
		el := orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter())
		e := vesselEnd{name: c.Name, stages: len(c.Stages), dv: c.RemainingDeltaV(), landed: c.Landed, broken: c.Crashed}
		if c.Landed {
			e.lat, e.lon = c.LandedLatDeg, c.LandedLonDeg
		} else if !c.Crashed {
			r := c.Primary.RadiusMeters()
			e.pe, e.ap = (el.A*(1-el.E)-r)/1000, (el.A*(1+el.E)-r)/1000
		}
		out = append(out, e)
	}
	return out
}

func (f flightEnd) String() string {
	var b strings.Builder
	for _, e := range f {
		if e.landed {
			fmt.Fprintf(&b, "[%s landed %.5f %.5f]", e.name, e.lat, e.lon)
		} else {
			fmt.Fprintf(&b, "[%s %d stg %.2f x %.2f km %.1f m/s crashed=%v]", e.name, e.stages, e.pe, e.ap, e.dv, e.broken)
		}
	}
	return b.String()
}

// near: the same vessels, orbits within 1 km, 10 m/s and about 30 m on the
// ground (1e-4 deg is 11 m).
func (f flightEnd) near(o flightEnd) bool {
	if len(f) != len(o) {
		return false
	}
	for i, a := range f {
		b := o[i]
		if a.name != b.name || a.stages != b.stages || a.landed != b.landed || a.broken != b.broken ||
			math.Abs(a.pe-b.pe) > 1 || math.Abs(a.ap-b.ap) > 1 || math.Abs(a.dv-b.dv) > 10 ||
			math.Abs(a.lat-b.lat) > 3e-4 || math.Abs(a.lon-b.lon) > 3e-4 {
			return false
		}
	}
	return true
}

// A file from before schema 29 (a real one, written mid-climb by the build this
// branch starts from), and an ascent that makes no sense: both load with no
// ascent and the engine off.
func TestAscentLoadsOffWhenAbsentOrNonsense(t *testing.T) {
	w, err := Load(filepath.Join("testdata", "v28_ascent_e7cca748.json"))
	if err != nil {
		t.Fatal(err)
	}
	if c := w.ActiveCraft(); c.Ascent != nil || c.ManualBurn != nil || c.Stages[0].RecoverMode != spacecraft.RecoverLZ {
		t.Errorf("v28: ascent %v burn %v, want none, off", c.Ascent != nil, c.ManualBurn != nil)
	}

	w = ascentWorld(t, "Falcon-9-Dragon", nil)
	if err := w.EngageAscent(200e3); err != nil {
		t.Fatal(err)
	}
	w.Tick()
	c := w.ActiveCraft()
	systems := w.Systems
	back := func(wc Craft) *spacecraft.Spacecraft {
		got, err := CraftFromWire(wc, systems)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := back(CraftToWire(c)); got.Ascent == nil || got.ManualBurn == nil || *got.Ascent != *c.Ascent {
		t.Fatalf("setup: the good ascent loads as %+v, burn %v, want %+v", got.Ascent, got.ManualBurn != nil, c.Ascent)
	}
	for name, spoil := range map[string]func(*AscentWire){
		"another body":      func(a *AscentWire) { a.PrimaryID = "moon" },
		"unknown body":      func(a *AscentWire) { a.PrimaryID = "vulcan" },
		"NaN altitude":      func(a *AscentWire) { a.TargetAltM = math.NaN() },
		"no altitude":       func(a *AscentWire) { a.TargetAltM = 0 },
		"infinite time":     func(a *AscentWire) { a.TGo = math.Inf(1) },
		"no plane":          func(a *AscentWire) { a.Normal = Vec3{} },
		"a long nose":       func(a *AscentWire) { a.Dir = Vec3{X: 5} },
		"throttle 7":        func(a *AscentWire) { a.Throttle = 7 },
		"coast, no burn":    func(a *AscentWire) { a.Coast, a.NodeID = true, 99 },
		"coast, no node id": func(a *AscentWire) { a.Coast = true },
	} {
		wc := CraftToWire(c)
		spoil(wc.Ascent)
		if got := back(wc); got.Ascent != nil || got.ManualBurn != nil {
			t.Errorf("%s: ascent %+v burn %v, want none, off", name, got.Ascent, got.ManualBurn != nil)
		}
	}
	// every field survives, one added later included (Cut lasts less than a tick)
	at := w.Clock.SimTime.Add(time.Second)
	full := spacecraft.AscentAutopilot{TargetAltM: 2e5, PrimaryID: c.Primary.ID, Normal: orbital.Vec3{Z: 1}, Dir: orbital.Vec3{X: 1},
		A: 1, B: 2, TGo: 3, PitchRad: 4, Terminal: true, Over: true, Settle: at, Settled: true, Coast: true, NodeID: 7,
		Period: 5, Burning: true, Rising: true, RiseUntil: at, Air: true, Kicked: true, KickRad: 6, Lift: 7}
	for v, i := reflect.ValueOf(full), 0; i < v.NumField(); i++ {
		if name := v.Type().Field(i).Name; name != "Cut" && v.Field(i).IsZero() {
			t.Errorf("AscentAutopilot.%s is not in this test: save it, then set it here", name)
		}
	}
	good := *c.Ascent
	*c.Ascent = full
	if got := back(CraftToWire(c)); got.Ascent == nil || *got.Ascent != full {
		t.Errorf("loaded %+v, want %+v", got.Ascent, full)
	}
	*c.Ascent = good
	// a number JSON cannot carry drops the ascent, never the save
	c.Ascent.TGo = math.NaN()
	path := filepath.Join(t.TempDir(), "save.json")
	if err := Save(w, path); err != nil {
		t.Fatalf("a NaN ascent stopped the save: %v", err)
	}
	if got, err := Load(path); err != nil || got.ActiveCraft().Ascent != nil {
		t.Errorf("NaN ascent loads: %v", err)
	}
}

// upTo reports that c's first stage holds under tonnes of propellant and has
// not cut: seconds from its landing reserve.
func upTo(c *spacecraft.Spacecraft, tonnes float64) bool {
	return c.Stages[0].Name == "F9-S1" && c.Stages[0].HeldKg == 0 && c.Stages[0].FuelMass < tonnes*1000
}
