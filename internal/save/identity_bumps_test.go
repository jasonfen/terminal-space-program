package save

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Schema bumps with no transform (the chain skips them): each one only adds
// omitempty keys whose absent value is the truth, and exists so an older
// binary refuses the file. TestIdentityBumpsLoadUnchanged pins that a save
// declaring the previous schema, carrying every such key, loads to the same
// payload it was written from. Why each bump happened: the SchemaVersion doc.
func TestIdentityBumpsLoadUnchanged(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	w.Ghosts = []sim.Ghost{{Owner: "SHA256:x", CraftID: 7, PrimaryID: c.Primary.ID}}
	w.SetTargetGhost("SHA256:x", 7) // v10
	c.HeadingTrim = 1.25            // v11
	c.RendezvousPlan = &spacecraft.RendezvousPlan{
		NodeID: 7, TriggerTime: w.Clock.SimTime.Add(time.Minute),
		ArrivalTime: w.Clock.SimTime.Add(time.Hour), TargetCraftID: 3, Fired: true, // v14
	}
	zero := 0.0
	c.BoosterThrottle = &zero                         // v16
	w.NameCounters = map[string]uint64{"Probe": 4}    // v17
	c.BatchID, c.BatchLead = 9, true                  // v17
	c.LiftoffSimTime = w.Clock.SimTime.Add(time.Hour) // v18
	w.GameFolder = "2026-10-27-1843"                  // v19
	hold := spacecraft.BurnPortIn                     // v20: a docked piece's pre-latch hold
	c.DockedComponents = []spacecraft.DockedComponent{{Name: "Core"}, {Name: "Tug", AttitudeMode: &hold}}
	c.NewestSeam = 1                                                                                                                              // v20: where the block docked last begins
	w.Sites = []sim.Site{{ID: 3, Body: "Moon", System: "Sol", LatDeg: 1.5, LonDeg: -2.5, Kind: sim.SiteWreck, Name: "Probe-1 wreck", CraftID: 1}} // v21
	w.NextSiteID = 3
	w.Sites[0].LZCount, w.Sites[0].LZNames = 3, []string{"", "", "Alpha"}                     // v24: a site's LZs
	c.Target.LZ, c.LZClaim = 2, spacecraft.LZClaim{Owner: "SHA256:x", SiteID: 3, N: 2}        // v24: the card's LZ and the held claim
	c.DockedComponents[1].Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-a"} // v26: where the part hangs, the ends docked in flight, the t card's port and the aim
	c.DockedComponents[1].DockedEnds = []string{"top"}
	c.Target.Port, c.PortAim = "1:side-a", "1:side-b"
	st := &c.Stages[0] // v25: recovery, the held reserve, the half mark and a stage's own engine curve
	st.RecoverMode, st.RecoverSiteID, st.HeldKg, st.BoosterHalf = spacecraft.RecoverShipAuto, 3, 1250, true
	st.ThrustVac, st.IspSL, st.IspVac = st.Thrust*1.1, st.Isp*0.9, st.Isp*1.1

	c.DeployedBy = 5 // v28: the carrier, and burns that end on a period
	c.Nodes = append(c.Nodes, sim.ManeuverNode{Mode: spacecraft.BurnRetrograde, DV: 253, TriggerTime: w.Clock.SimTime.Add(time.Hour), EndPeriodSec: 5730.5})
	w.EnsureNodeIDs()
	c.ActiveBurn = &sim.ActiveBurn{DVRemaining: 100, PlannedDV: 253, EndTime: w.Clock.SimTime.Add(time.Minute), EndPeriodSec: 6366.5}

	path := filepath.Join(t.TempDir(), "save.json")
	if err := Save(w, path); err != nil {
		t.Fatal(err)
	}
	want := readFileForTest(t, path)
	if k := want.Payload.Crafts[0]; k.DeployedBy != 5 || len(k.Nodes) != 1 || k.Nodes[0].EndPeriodSec != 5730.5 || k.ActiveBurn == nil || k.ActiveBurn.EndPeriodSec != 6366.5 {
		t.Fatalf("setup: a v28 key is missing: carrier %d nodes %+v burn %+v", k.DeployedBy, k.Nodes, k.ActiveBurn)
	}
	if want.Payload.Crafts[0].BatchID != 9 || want.Payload.Crafts[0].LiftoffSimTimeNano == 0 || want.Payload.GameFolder == "" || want.Payload.NameCounters == nil ||
		want.Payload.Crafts[0].RendezvousPlan == nil || want.Payload.Crafts[0].BoosterThrottle == nil ||
		want.Payload.Crafts[0].HeadingTrim == 0 || want.Payload.Crafts[0].Target == nil ||
		want.Payload.Crafts[0].DockedComponents[1].AttitudeMode == nil || want.Payload.Crafts[0].NewestSeam == 0 || len(want.Payload.Sites) != 1 ||
		want.Payload.Sites[0].LZCount != 3 || want.Payload.Crafts[0].Target.LZ != 2 || want.Payload.Crafts[0].LZClaim == nil ||
		want.Payload.Crafts[0].DockedComponents[1].Mate == nil || want.Payload.Crafts[0].Target.Port == "" || want.Payload.Crafts[0].PortAim == "" ||
		want.Payload.Crafts[0].Stages[0].RecoverMode == 0 || want.Payload.Crafts[0].Stages[0].HeldKg == 0 || want.Payload.Crafts[0].Stages[0].IspVac == 0 || !want.Payload.Crafts[0].Stages[0].BoosterHalf {
		t.Fatalf("setup: a bump's key is missing: batch=%v counters=%v plan=%v booster=%v trim=%v target=%v", want.Payload.Crafts[0].BatchID, want.Payload.NameCounters, want.Payload.Crafts[0].RendezvousPlan, want.Payload.Crafts[0].BoosterThrottle, want.Payload.Crafts[0].HeadingTrim, want.Payload.Crafts[0].Target)
	}

	// Zeroing a field drops its omitempty key: the save an older binary wrote.
	stripBump := map[int]func(p *Payload){
		10: func(p *Payload) { p.Target, p.Crafts[0].Target = nil, nil },
		11: func(p *Payload) { p.Crafts[0].HeadingTrim = 0 },
		14: func(p *Payload) { p.Crafts[0].RendezvousPlan = nil },
		16: func(p *Payload) { p.Crafts[0].BoosterThrottle = nil },
		17: func(p *Payload) { p.NameCounters, p.Crafts[0].BatchID, p.Crafts[0].BatchLead = nil, 0, false },
		18: func(p *Payload) { p.Crafts[0].LiftoffSimTimeNano = 0 },
		19: func(p *Payload) { p.GameFolder = "" },
		20: func(p *Payload) { p.Crafts[0].DockedComponents[1].AttitudeMode, p.Crafts[0].NewestSeam = nil, 0 },
		21: func(p *Payload) { p.Sites, p.NextSiteID = nil, 0 },
		24: func(p *Payload) {
			p.Sites[0].LZCount, p.Sites[0].LZNames, p.Crafts[0].Target.LZ, p.Crafts[0].LZClaim = 0, nil, 0, nil
		},
		25: func(p *Payload) {
			s := &p.Crafts[0].Stages[0]
			// the engine figures are not stripped: a catalog stage gets them back from
			// the catalog on load, so their absence is not an identity (the VAB-built case
			// is TestStageEngineSurvivesTheWire)
			s.RecoverMode, s.RecoverSiteID, s.HeldKg, s.BoosterHalf = 0, 0, 0, false
		},
		26: func(p *Payload) {
			k := &p.Crafts[0].DockedComponents[1]
			k.Mate, k.DockedEnds, p.Crafts[0].Target.Port, p.Crafts[0].PortAim = nil, nil, "", ""
		},
		28: func(p *Payload) {
			k := &p.Crafts[0]
			k.DeployedBy, k.Nodes[0].EndPeriodSec, k.ActiveBurn.EndPeriodSec = 0, 0, 0
		},
	}
	for _, bump := range []int{10, 11, 14, 16, 17, 18, 19, 20, 21, 24, 25, 26, 28} {
		roundTrip(t, want, bump, "keys present")
		absent := want
		absent.Payload = Payload{}
		b, _ := json.Marshal(want.Payload)
		if err := json.Unmarshal(b, &absent.Payload); err != nil {
			t.Fatal(err)
		}
		stripBump[bump](&absent.Payload)
		roundTrip(t, absent, bump, "keys absent")
	}
}

// roundTrip writes want declared as the schema before bump, loads it, saves
// it again, and requires the same payload back at SchemaVersion.
func roundTrip(t *testing.T, want File, bump int, what string) {
	t.Helper()
	f := want
	f.Version = bump - 1
	out, _ := json.Marshal(f)
	old := filepath.Join(t.TempDir(), "old.json")
	if err := os.WriteFile(old, out, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(old)
	if err != nil {
		t.Fatalf("v%d -> v%d (%s): Load: %v", bump-1, bump, what, err)
	}
	again := filepath.Join(t.TempDir(), "again.json")
	if err := Save(loaded, again); err != nil {
		t.Fatal(err)
	}
	got := readFileForTest(t, again)
	if got.Version != SchemaVersion {
		t.Errorf("v%d -> v%d (%s): lands at v%d, want v%d", bump-1, bump, what, got.Version, SchemaVersion)
	}
	if !reflect.DeepEqual(got.Payload, want.Payload) {
		a, _ := json.Marshal(got.Payload)
		b, _ := json.Marshal(want.Payload)
		t.Errorf("v%d -> v%d (%s) changed the payload:\n got  %s\n want %s", bump-1, bump, what, a, b)
	}
}

func readFileForTest(t *testing.T, path string) File {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// ADR 0063 §7: a pre-latch hold of Prograde (0) survives the wire as present,
// distinct from an absent record (nil, read as Inertial), including through the
// cross-player transfer wire (additive JSON).
func TestDockedComponentHoldRoundTripsPresenceNotJustValue(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	prograde := spacecraft.BurnPrograde
	c.DockedComponents = []spacecraft.DockedComponent{{Name: "Core", AttitudeMode: &prograde}, {Name: "Tug"}, {Name: "Top"}}
	c.NewestSeam = 2
	got, err := CraftFromWire(CraftToWireForTransfer(c), w.Systems)
	if err != nil {
		t.Fatal(err)
	}
	dcs := got.DockedComponents
	if got.NewestSeam != 2 {
		t.Errorf("NewestSeam came back %d, want 2", got.NewestSeam)
	}
	if dcs[0].AttitudeMode == nil || *dcs[0].AttitudeMode != spacecraft.BurnPrograde {
		t.Errorf("Prograde record came back %v, want present Prograde", dcs[0].AttitudeMode)
	}
	if dcs[1].AttitudeMode != nil {
		t.Errorf("absent record came back %v, want nil", *dcs[1].AttitudeMode)
	}
}

// ADR 0066 guard 16: a v21 save with sites round-trips them and a target aimed
// at one; a v20 save (no sites keys) loads with none.
func TestSitesAndSiteTargetRoundTrip(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	c.Landed = true
	for _, k := range []sim.SiteKind{sim.SiteFlag, sim.SiteWreck} {
		w.Sites = append(w.Sites, sim.Site{ID: uint64(len(w.Sites) + 1), Body: "Earth", System: "Sol", LatDeg: 28.5 + float64(k),
			LonDeg: -80.6, Kind: k, Name: c.Name + " site", CraftID: c.ID, PlantedAtNano: 111, UpdatedAtNano: 222})
	}
	w.NextSiteID = 2
	w.SetTargetSite(2)
	path := filepath.Join(t.TempDir(), "save.json")
	if err := Save(w, path); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Sites, w.Sites) || got.NextSiteID != 2 {
		t.Errorf("sites came back %+v next %d, want %+v next 2", got.Sites, got.NextSiteID, w.Sites)
	}
	if got.Target.Kind != sim.TargetSite || got.Target.SiteID != 2 || got.ActiveCraft().Target.SiteID != 2 {
		t.Errorf("site target came back %+v, want site 2", got.Target)
	}

	// ADR 0068 guard 7: the shipped zones are in no save's bytes, yet a target
	// on one survives a reload (the id resolves against the Go-side table).
	raw, _ := os.ReadFile(path)
	for _, zone := range []string{"LC-13", "Kern LZ", "Tranquility Base", "Sinus Medii"} {
		if bytes.Contains(raw, []byte(zone)) {
			t.Errorf("save bytes carry the shipped zone %q", zone)
		}
	}
	zoneID := uint64(1)<<62 + 1
	w.SetTargetSite(zoneID)
	if err := Save(w, path); err != nil {
		t.Fatal(err)
	}
	if back, err := Load(path); err != nil || back.Target.SiteID != zoneID || !back.TargetSiteResolves() {
		t.Errorf("a shipped-zone target did not survive: %v %+v", err, back.Target)
	}
	// ADR 0068 S6 (schema 24): the LZ chosen on the card survives a reload.
	w.SetTargetSiteLZ(zoneID, 2)
	if err := Save(w, path); err != nil {
		t.Fatal(err)
	}
	if back, err := Load(path); err != nil || back.Target.SiteID != zoneID || back.Target.LZ != 2 || back.ActiveCraft().Target.LZ != 2 {
		t.Errorf("a chosen LZ did not survive the reload: %v %+v", err, back.Target)
	}
	w.SetTargetSite(2)
	if err := Save(w, path); err != nil {
		t.Fatal(err)
	}

	f := readFileForTest(t, path)
	f.Version, f.Payload.Sites, f.Payload.NextSiteID = 20, nil, 0
	f.Payload.Crafts[0].Target = nil
	out, _ := json.Marshal(f)
	old := filepath.Join(t.TempDir(), "v20.json")
	if err := os.WriteFile(old, out, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(old)
	if err != nil {
		t.Fatalf("v20 load: %v", err)
	}
	if len(loaded.Sites) != 0 || loaded.Target.Kind != sim.TargetNone {
		t.Errorf("v20 save loaded with sites %+v target %+v, want none", loaded.Sites, loaded.Target)
	}
}

// ADR 0069 S11 (schema 25): a Falcon 9 cut off at its landing reserve and saved before
// the drop reloads with the reserve still held and its recovery place, and the drop
// after the load flies it home (the held kg go back in the tank, the LZ is resolved).
func TestCutOffStageSurvivesASaveAndFliesHomeAfterTheLoad(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.Crafts, w.ActiveCraftIdx = nil, -1
	c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Falcon-9-Dragon", ParentBodyID: "earth", Launchpad: true,
		Latitude: sim.DefaultLaunchpadLatitude, LongitudeOffset: sim.DefaultLaunchpadLongitudeEast,
		Recover: []sim.RecoverPick{{Mode: spacecraft.RecoverLZ}}})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	c.Throttle, c.EngineMode, c.AttitudeMode = 1, spacecraft.EngineMain, spacecraft.BurnRadialOut
	w.StartManualBurn()
	t0 := w.Clock.SimTime
	for i := 0; i < 60000 && c.Stages[0].HeldKg == 0; i++ {
		switch el := w.Clock.SimTime.Sub(t0).Seconds(); {
		case el > 8 && el < 14:
			c.PitchTrim = 0.015
		case el >= 14 && c.AttitudeMode == spacecraft.BurnRadialOut:
			c.PitchTrim, c.AttitudeMode = 0, spacecraft.BurnSurfacePrograde
		}
		w.Tick()
	}
	held, site := c.Stages[0].HeldKg, c.Stages[0].RecoverSiteID
	if held <= 0 || site == 0 {
		t.Fatalf("setup: held %v site %v, want a cut stage with a recovery place", held, site)
	}
	path := filepath.Join(t.TempDir(), "save.json")
	if err := Save(w, path); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	bc := back.ActiveCraft()
	if st := bc.Stages[0]; st.HeldKg != held || st.RecoverMode != spacecraft.RecoverLZ || st.RecoverSiteID != site || st.FuelMass != 0 {
		t.Fatalf("reloaded stage: held %v mode %v site %v fuel %v, want %v / LZ / %v / 0", st.HeldKg, st.RecoverMode, st.RecoverSiteID, st.FuelMass, held, site)
	}
	n := len(back.Crafts)
	if _, _, err := back.StageActive(back.ActiveCraftIdx); err != nil {
		t.Fatal(err)
	}
	b := back.Crafts[n]
	if len(back.PendingRecoveryEvents) != 0 || len(b.Nodes) != 2 || !b.Landing.Owns() || b.Stages[0].FuelMass != held {
		t.Errorf("after the load the drop: events %v nodes %d owns %v tank %v (want %v), want a boostback and entry burn planted", back.PendingRecoveryEvents, len(b.Nodes), b.Landing.Owns(), b.Stages[0].FuelMass, held)
	}
}
