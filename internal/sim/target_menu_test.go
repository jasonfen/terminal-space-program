package sim

import (
	"fmt"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// ADR 0066 guard 1 (sim half): the row the menu opens on is exactly the
// target one `t` press aimed at before the menu, on three fixtures.
func TestTargetMenuOpensOnWhatOneCyclePressTargeted(t *testing.T) {
	fixtures := map[string]func(t *testing.T) *World{
		"LEO": func(t *testing.T) *World {
			w, err := NewWorld()
			if err != nil {
				t.Fatal(err)
			}
			return w
		},
		"second vessel alongside": func(t *testing.T) *World {
			w, err := NewWorld()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.SpawnCraft(SpawnSpec{Alongside: true}); err != nil {
				t.Fatal(err)
			}
			return w
		},
		"landed with a site": func(t *testing.T) *World {
			w, _, _ := siteWorld(t)
			return w
		},
	}
	for name, mk := range fixtures {
		w := mk(t)
		rows, open := w.TargetMenu()
		if open < 0 || open >= len(rows) {
			t.Fatalf("%s: no opening row (open=%d of %d)", name, open, len(rows))
		}
		w.CycleTarget(true)
		if rows[open].Target != w.Target {
			t.Errorf("%s: menu opens on %q (%+v), one t aimed at %+v", name, rows[open].Name, rows[open].Target, w.Target)
		}
	}
}

func TestTargetMenuGroupsSitesOnThisBodyAndMarksOwn(t *testing.T) {
	w, _, id := siteWorld(t)
	rows, _ := w.TargetMenu()
	var sites int
	last := GroupVessels
	for _, r := range rows {
		if r.Group < last {
			t.Fatalf("groups out of order at %q", r.Name)
		}
		last = r.Group
		if r.SiteID >= shippedZoneIDBase {
			continue // the Moon's own zones and points (ADR 0068 decision 9b, ADR 0078)
		}
		if r.Group == GroupSites {
			sites++
			if !r.Own || r.SiteID != id {
				t.Errorf("site row %+v: want own, id %d", r, id)
			}
		}
	}
	if sites != 1 {
		t.Errorf("site rows = %d, want 1", sites)
	}
}

// ADR 0066 decision 5 / Q4: a partner's site is a PARTNERS row named
// "handle: name", not ownable (no r/d), and aiming at it resolves THEIR site
// even when its id equals one of yours (ids are per-owner counters).
func TestTargetMenuPartnerSiteRowAndTarget(t *testing.T) {
	w, lander, ownID := siteWorld(t) // own site id 1 at (12.5, -33) on the Moon
	partner := Site{ID: ownID, Body: "Moon", System: w.System().Name, LatDeg: -40, LonDeg: 100, Kind: SiteWreck, Name: "Orion site", Owner: "SHA256:ansi"}
	elsewhere := partner
	elsewhere.ID, elsewhere.Body, elsewhere.Name = 7, "Earth", "Far site"
	w.PartnerSites = []PartnerSite{{Site: partner, Handle: "ansi"}, {Site: elsewhere, Handle: "ansi"}}

	rows, _ := w.TargetMenu()
	var got []TargetRow
	for _, r := range rows {
		if r.Group == GroupPartners && r.Kind == TargetSite {
			got = append(got, r)
		}
	}
	if len(got) != 1 || got[0].Name != "ansi: Orion site" || got[0].Own || !got[0].Wreck {
		t.Fatalf("partner site rows = %+v, want one wreck row 'ansi: Orion site', not own (the Earth one is not on this body)", got)
	}

	w.SetTargetPartnerSite(got[0].GhostOwner, got[0].SiteID)
	if w.Target.Kind != TargetSite || w.Target.GhostOwner != "SHA256:ansi" || w.TargetName() != "ansi: Orion site" {
		t.Fatalf("target %+v name %q", w.Target, w.TargetName())
	}
	st, ok := w.TargetState()
	if !ok {
		t.Fatal("partner site target did not resolve")
	}
	r, _ := surfacePointState(lander.Primary, -40, 100, w.Clock.SimTime)
	if d := st.R.Sub(w.BodyPosition(lander.Primary).Add(r)).Norm(); d > 1e-6 {
		t.Errorf("partner site state is %g m from its own lat/lon, want <= 1e-6 (not your site at the same id)", d)
	}
	w.SetTargetSite(ownID)
	if w.TargetName() != lander.Name+" site" || w.Target.GhostOwner != "" {
		t.Errorf("own site %d after a partner's: %+v name %q", ownID, w.Target, w.TargetName())
	}
	w.SetTargetPartnerSite("SHA256:nobody", ownID)
	if w.Target.Kind != TargetNone {
		t.Errorf("an unknown partner pair left target %+v", w.Target)
	}
}

// stationAndTug is a world flying a tug with a Gateway beside it; the Gateway
// is the vessel the menu and the aim are about.
func stationAndTug(t *testing.T) (*World, *spacecraft.Spacecraft, *spacecraft.Spacecraft) {
	t.Helper()
	w, gw := spawnGateway(t, "Gateway", false)
	tug, err := w.SpawnCraft(SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	tug.State.R, tug.State.V = gw.State.R, gw.State.V
	w.SetActiveCraftIdx(1)
	return w, gw, tug
}

func menuPortRows(w *World, name string) (rows []TargetRow, vessel TargetRow) {
	all, _ := w.TargetMenu()
	for _, r := range all {
		if r.IsPort && r.Group == GroupVessels {
			rows = append(rows, r)
		}
		if !r.IsPort && r.Name == name {
			vessel = r
		}
	}
	return
}

// ADR 0074 Q2: a vessel with several ports lists them under it, open or with
// the docked vessel's name; a one-port vessel lists none. Redundant with: none.
func TestTargetMenuListsPortsUnderAVesselWithMoreThanOne(t *testing.T) {
	w, gw, _ := stationAndTug(t)
	ports, v := menuPortRows(w, gw.Name)
	var got []string
	for _, p := range ports {
		got = append(got, fmt.Sprintf("%s=%q", p.Name, p.Docked))
	}
	if want := `[axial 1="PPE" axial 2="" radial 1="" radial 2=""]`; fmt.Sprint(got) != want || v.Ports != 4 {
		t.Errorf("rows %v (Ports %d), want %s (PPE sits on axial 1)", got, v.Ports, want)
	}
	for _, p := range ports {
		if p.Kind != TargetCraft || p.CraftID != gw.ID || p.Target.Port == "" {
			t.Errorf("port row %q does not aim at a port of the Gateway: %+v", p.Name, p.Target)
		}
	}
	// the tug alone has one port and no rows: aim at it from the Gateway's seat
	w.SetActiveCraftIdx(0)
	if rows, tv := menuPortRows(w, "RCS-tug"); len(rows) != 0 || tv.Ports != 0 {
		t.Errorf("a one-port vessel lists %d port rows (Ports %d)", len(rows), tv.Ports)
	}
}

// A port that fills while it is aimed at reads as auto (the nearest), and the
// chosen one is honoured while free, even when another is closer (the equal
// case: no choice gives the nearest). Redundant with: none.
func TestTargetPortIsHonouredWhileFreeAndReadsAutoWhenFull(t *testing.T) {
	w, gw, tug := stationAndTug(t)
	w.SetTargetCraft(0)
	pick := func(key string) int {
		w.SetTargetPort(key)
		ga, gb := VesselPortGeometry(tug), VesselPortGeometry(gw)
		_, j := PortPair(ga, tug.State.R, gb, gw.State.R, -1)
		return j
	}
	auto := pick("")
	if gb := VesselPortGeometry(gw); gb.Ports[auto].Key == "1:side-b" {
		t.Fatal("setup: the nearest port already is side-a")
	}
	if j := pick("1:side-b"); VesselPortGeometry(gw).Ports[j].Key != "1:side-b" {
		t.Errorf("aimed side-b, got %q", VesselPortGeometry(gw).Ports[j].Key)
	}
	if j := pick("1:top"); j != auto { // the PPE end is full: reads as auto
		t.Errorf("a full port chose %d, want auto %d", j, auto)
	}
	if j := pick(""); j != auto {
		t.Errorf("back to auto gave %d, want %d", j, auto)
	}
	w.SetTargetPort("1:side-b")
	w.SetTargetCraft(0) // a new aim forgets the port
	if w.Target.Port != "" || gw.PortAim != "" {
		t.Errorf("retarget kept the port: Target.Port %q, PortAim %q", w.Target.Port, gw.PortAim)
	}
}

// The aim belongs to whoever aimed: two tugs aim at different ports of one
// station; switching to the first and docking mates at ITS port, not the one
// the other tug chose. A tug with no target, and one on auto, inherit nothing.
// Redundant with: none.
func TestTheAimFollowsTheVesselFlownAcrossASwitch(t *testing.T) {
	w, gw := spawnGateway(t, "Gateway", false)
	mk := func() *spacecraft.Spacecraft {
		c, err := w.SpawnCraft(SpawnSpec{LoadoutID: "RCS-tug", ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		c.State.R, c.State.V = gw.State.R, gw.State.V
		return c
	}
	idx := func(c *spacecraft.Spacecraft) int {
		for i, x := range w.Crafts {
			if x == c {
				return i
			}
		}
		t.Fatal("vessel not on the slate")
		return -1
	}
	a, b, none, auto := mk(), mk(), mk(), mk()
	w.SetActiveCraftIdx(idx(a))
	w.SetTargetCraft(idx(gw))
	w.SetTargetPort("1:side-a")
	w.SetActiveCraftIdx(idx(auto))
	w.SetTargetCraft(idx(gw)) // aimed at the station, no port: auto
	w.SetActiveCraftIdx(idx(b))
	w.SetTargetCraft(idx(gw))
	w.SetTargetPort("1:side-b")
	if gw.PortAim != "1:side-b" {
		t.Fatalf("setup: flying B the station reads %q", gw.PortAim)
	}
	w.SetActiveCraftIdx(idx(none))
	if gw.PortAim != "" {
		t.Errorf("a vessel with no target inherited the aim %q", gw.PortAim)
	}
	w.SetActiveCraftIdx(idx(auto))
	if gw.PortAim != "" {
		t.Errorf("a vessel on auto inherited the aim %q", gw.PortAim)
	}
	w.SetActiveCraftIdx(idx(a))
	if gw.PortAim != "1:side-a" {
		t.Fatalf("back on A the station reads %q, want A's own 1:side-a", gw.PortAim)
	}
	w.DockCrafts(idx(a), idx(gw))
	st := w.ActiveCraft()
	var radial []string
	for _, k := range st.DockedComponents {
		if k.Mate != nil && k.Mate.End != "top" && k.Mate.HostEnd == "top" {
			radial = append(radial, k.Mate.End)
		}
	}
	if len(radial) != 1 || radial[0] != "side-a" {
		t.Errorf("A docked on %v, want side-a (the port A chose)", radial)
	}
}

// ADR 0078 decision 4 (shipped points): the Moon lists south pole, north pole
// and Von Kármán under SITES as points: not Own (never renamed or deleted),
// no LZ pick, aimable, and a body with none (Earth) lists none.
func TestTargetMenuListsShippedPoints(t *testing.T) {
	w, _, _ := siteWorld(t)
	rows, _ := w.TargetMenu()
	got := map[string]TargetRow{}
	for _, r := range rows {
		if r.Point {
			got[r.Name] = r
		}
	}
	for _, name := range []string{"south pole", "north pole", "Von Kármán"} {
		r, ok := got[name]
		if !ok || r.Own || r.Group != GroupSites || r.Wreck {
			t.Errorf("%s: row %+v ok=%v, want a shipped (not Own) site-group point", name, r, ok)
		}
	}
	if len(got) != 3 {
		t.Errorf("%d point rows, want 3", len(got))
	}
	w.SetTargetSite(got["south pole"].SiteID)
	if !w.TargetSiteResolves() {
		t.Error("the south pole does not resolve as a target")
	}
	if w.AddLZ(got["south pole"].SiteID) || w.RemoveSite(got["south pole"].SiteID) || w.RenameSite(got["south pole"].SiteID, "x") {
		t.Error("a shipped point was changed")
	}
}
