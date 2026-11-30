package screens

import (
	"fmt"
	"os"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// throwaway: print the spawn form at the Design Size.
func TestZZGrillSpawn(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	if os.Getenv("ZZ_ALL") != "" {
		s.showAll = true
	}
	out := stripANSI(s.Render(140, 40))
	fmt.Println(out)
}

func zzSpawn(t *testing.T, spec sim.SpawnSpec) (*sim.World, *spacecraft.Spacecraft) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c, err := w.SpawnCraft(spec)
	if err != nil {
		t.Fatal(err)
	}
	for i, x := range w.Crafts {
		if x == c {
			w.SetActiveCraftIdx(i)
		}
	}
	return w, c
}

// throwaway: a loadout on the Cape pad, launch view at 140x40.
func TestZZGrillPad(t *testing.T) {
	id := os.Getenv("ZZ_LOADOUT")
	if id == "" {
		id = "Falcon-Heavy-Gateway"
	}
	w, _ := zzSpawn(t, sim.SpawnSpec{LoadoutID: id, ParentBodyID: "earth", Launchpad: true, Latitude: 28.6083, LongitudeOffset: -80.604})
	th := launchThemeForTest()
	v := NewLaunchView(th, NewOrbitView(th))
	fmt.Println(stripANSI(v.Render(w, 140, 40)))
}

// throwaway: a loadout in a circular orbit, orbit view at 140x40.
func TestZZGrillOrbit(t *testing.T) {
	id := os.Getenv("ZZ_LOADOUT")
	if id == "" {
		id = "Gateway"
	}
	body := os.Getenv("ZZ_BODY")
	if body == "" {
		body = "earth"
	}
	w, _ := zzSpawn(t, sim.SpawnSpec{LoadoutID: id, ParentBodyID: body, AltitudeM: 500e3})
	for i := 0; i < 3; i++ {
		w.Tick()
	}
	th := launchThemeForTest()
	v := NewOrbitView(th)
	fmt.Println(stripANSI(v.Render(w, 0, 140, 40)))
}

func TestZZGrillSpawnAll(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset(nil, "", nil, "", "", nil)
	fmt.Println(stripANSI(s.Render(140, 0)))
}
