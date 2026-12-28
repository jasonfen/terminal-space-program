package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// GK Q5 (#589): the spawn form's key line follows what the keys do at each
// moment, instead of offering a spawn while a typing box is open. Driven
// through App.Update and read from App.View at the 140x40 Design Size.

func spawnApp(t *testing.T) *App {
	t.Helper()
	testStateDirs(t)
	a, err := New(nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	press(a, "n")
	if a.active != screenSpawn {
		t.Fatalf("n did not open the spawn form (active=%v)", a.active)
	}
	return a
}

// keyLineOf is the page's last row.
func keyLineOf(a *App) string {
	lines := strings.Split(ansi.Strip(a.View().Content), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func TestSpawnKeyLineFollowsTheRowAndTheBox(t *testing.T) {
	const (
		box    = "[0-9] type · [backspace] erase · [enter] keep this number · [esc] put the old one back"
		spawns = "[enter] spawn · [esc] back to the vessel"
	)
	for _, c := range []struct {
		name  string
		downs int
		typ   string
		offer string
		drawn string // the number box as drawn, where the value goes
	}{
		{"altitude", 2, "4400", "[0-9] type km", "  4400▏ km"},
		{"inclination", 3, "28.5", "[0-9] type degrees", "  28.5▏°"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := spawnApp(t)
			press(a, "enter")
			if e := keyLineOf(a); strings.Contains(e, "type km") || !strings.Contains(e, spawns) {
				t.Fatalf("setup: on Body the key line = %q", e)
			}
			for range c.downs {
				press(a, "down")
			}
			if e := keyLineOf(a); !strings.Contains(e, c.offer) || !strings.Contains(e, spawns) {
				t.Errorf("on the row the key line = %q, want %q and a spawn", e, c.offer)
			}
			for _, r := range c.typ {
				press(a, string(r))
			}
			if e := keyLineOf(a); e != box {
				t.Errorf("in the box the key line = %q, want %q", e, box)
			}
			if v := ansi.Strip(a.View().Content); !strings.Contains(v, c.drawn) {
				t.Errorf("box %q not drawn:\n%s", c.drawn, v)
			}
			press(a, "esc")
			if e := keyLineOf(a); !strings.Contains(e, spawns) {
				t.Errorf("after esc in the box the key line = %q", e)
			}
		})
	}
}

// The spawn request the form sends is the one v1's one-screen form sent for the
// same picks: the expected values were printed by v1 (5def1cfe) from these
// vessels and choices.
func TestSpawnRequestMatchesTheOneScreenForm(t *testing.T) {
	testStateDirs(t)
	d := spacecraft.Design{Loadout: spacecraft.LoadoutDef{ID: "d1", Name: "Probe Hopper", Parts: []spacecraft.PartRef{{PartID: spacecraft.StageCatalogOrder[1]}}}}
	if err := spacecraft.SaveDesign(d); err != nil {
		t.Fatal(err)
	}
	const (
		cape = " lat=28.6083 lon=-80.604 rec="
		std  = ` body="earth" alt=500000 preset="-" incl=51.6 retro=false`
	)
	keys := func(s string) []string { return strings.Fields(s) }
	for _, c := range []struct {
		name, vessel string
		keys         []string
		want         string
	}{
		// step 2 opens on Body; "down" is Start, "right" from orbit is the pad,
		// and two more "down" are the first Recover row.
		{"pad", "Cargo Dragon", keys("down right"),
			`load="Falcon-9-Cargo-Dragon" design="" stages=[] nose=[]` + std + ` along=false pad=true` + cape + `[{Mode:1 ShipKm:0}]`},
		{"drone ship auto", "Cargo Dragon", keys("down right down down right"),
			`load="Falcon-9-Cargo-Dragon" design="" stages=[] nose=[]` + std + ` along=false pad=true` + cape + `[{Mode:2 ShipKm:0}]`},
		{"drone ship typed", "Cargo Dragon", keys("down right down down right 2 5 0 enter"),
			`load="Falcon-9-Cargo-Dragon" design="" stages=[] nose=[]` + std + ` along=false pad=true` + cape + `[{Mode:2 ShipKm:250}]`},
		{"Falcon Heavy", "Falcon Heavy", keys("down right"),
			`load="Falcon-Heavy" design="" stages=[] nose=[]` + std + ` along=false pad=true` + cape + `[{Mode:1 ShipKm:0} {Mode:2 ShipKm:0}]`},
		{"Falcon Heavy mixed", "Falcon Heavy", keys("down right down down right down right"),
			`load="Falcon-Heavy" design="" stages=[] nose=[]` + std + ` along=false pad=true` + cape + `[{Mode:2 ShipKm:250} {Mode:0 ShipKm:0}]`},
		{"typed orbit", "Apollo TLI", keys("right down down 4 4 0 0 enter down 2 8 . 5 enter down right"),
			`load="Apollo-TLI" design="" stages=[] nose=[] body="mars" alt=4.4e+06 preset="-" incl=28.5 retro=true along=false pad=false` + cape + `[]`},
		{"frozen ellipse", "Apollo TLI", keys("right right right right right right down down " + strings.Repeat("right ", 20)),
			`load="Apollo-TLI" design="" stages=[] nose=[] body="moon" alt=1.7409272e+07 preset="frozen ellipse" incl=51.6 retro=false along=false pad=false` + cape + `[]`},
		{"alongside", "Falcon 9", keys("down left"),
			`load="Falcon-9" design="" stages=[] nose=[]` + std + ` along=true pad=false` + cape + `[]`},
		{"custom", "Custom", keys("a right a right a d enter"),
			`load="" design="" stages=[S-IC/130000/2.16e+06 SRBs/198000/1.27e+06 F9-S1/22200/411000] nose=[1]` + std + ` along=false pad=false` + cape + `[]`},
		{"saved design", "Probe Hopper", nil,
			`load="" design="d1" stages=[] nose=[]` + std + ` along=false pad=false` + cape + `[]`},
		{"saved design, pad", "Probe Hopper", keys("down right"),
			`load="" design="d1" stages=[] nose=[]` + std + ` along=false pad=true` + cape + `[]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, err := New(nil)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			a.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
			press(a, "n")
			press(a, "/")
			for _, r := range c.vessel {
				a.Update(keyRunes(string(r)))
			}
			press(a, "enter")
			for _, k := range c.keys {
				switch k {
				case "left":
					a.Update(keytest.Code(tea.KeyLeft))
				case "right":
					a.Update(keytest.Code(tea.KeyRight))
				default:
					press(a, k)
				}
			}
			if got := specSummary(a.spawnSpec()); got != c.want {
				t.Errorf("request\n got %s\nwant %s", got, c.want)
			}
			n := len(a.world.Crafts)
			press(a, "enter")
			if a.active != screenOrbit || len(a.world.Crafts) != n+1 {
				t.Errorf("enter did not spawn: screen %v vessels %d (%s)", a.active, len(a.world.Crafts), a.statusMsg)
			}
		})
	}
}

func specSummary(s sim.SpawnSpec) string {
	var stages []string
	for _, x := range s.CustomStages {
		stages = append(stages, fmt.Sprintf("%s/%g/%g", x.Name, x.DryMass, x.FuelMass))
	}
	preset := "-"
	if s.Preset != nil {
		preset = s.Preset.Label
	}
	return fmt.Sprintf("load=%q design=%q stages=%v nose=%v body=%q alt=%g preset=%q incl=%g retro=%v along=%v pad=%v lat=%g lon=%g rec=%+v",
		s.LoadoutID, s.DesignID, stages, s.NosePayloadPlan, s.ParentBodyID, s.AltitudeM, preset, s.Inclination, s.Retrograde, s.Alongside, s.Launchpad, s.Latitude, s.LongitudeOffset, s.Recover)
}
