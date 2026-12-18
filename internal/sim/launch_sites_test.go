package sim

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/render"
)

// TestDefaultLaunchSitePerSystem (#461): Lumen defaults to the equator,
// every other system (including unknown and empty) to KSC.
func TestDefaultLaunchSitePerSystem(t *testing.T) {
	cases := map[string]string{
		"Lumen": "Equator", "lumen": "Equator",
		"Sol": "KSC", "": "KSC", "Kepler-452": "KSC", "TRAPPIST-1": "KSC", "Alpha Centauri": "KSC", "nonesuch": "KSC",
	}
	for sys, want := range cases {
		if got := DefaultLaunchSite(sys).Key; got != want {
			t.Errorf("DefaultLaunchSite(%q) = %s, want %s", sys, got, want)
		}
	}
}

// TestDefaultLaunchSiteKeyMissingFailsLoudly (review LOW 97): a default-site
// key that names no preset used to fall through to a magic index 1; it must
// now fail loudly, and every mapped key (and KSC) must exist.
func TestDefaultLaunchSiteKeyMissingFailsLoudly(t *testing.T) {
	for sys, key := range systemDefaultSiteKey {
		if _, ok := launchSiteIndex(LaunchSites, key); !ok {
			t.Errorf("system %q default key %q is not in LaunchSites", sys, key)
		}
	}
	if _, ok := launchSiteIndex(LaunchSites, "KSC"); !ok {
		t.Fatal("KSC preset missing")
	}
	saved := systemDefaultSiteKey["lumen"]
	systemDefaultSiteKey["lumen"] = "NoSuchPad"
	defer func() {
		systemDefaultSiteKey["lumen"] = saved
		if recover() == nil {
			t.Fatal("DefaultLaunchSiteIndex with an unknown key did not panic (silent fallback)")
		}
	}()
	DefaultLaunchSiteIndex("lumen")
}

// TestLaunchSiteLabelNamesKern (review LOW 98): Lumen's default pad reads as
// the Kern Space Center, every other pad keeps its preset name.
func TestLaunchSiteLabelNamesKern(t *testing.T) {
	eq, _ := LaunchSiteByName("Equator")
	if got := LaunchSiteLabel("Lumen", eq); got != "Kern Space Center" {
		t.Errorf("Lumen default pad label = %q, want Kern Space Center", got)
	}
	if got := LaunchSiteLabel("Sol", eq); got != "Equator" {
		t.Errorf("Sol Equator label = %q, want Equator", got)
	}
	ksc, _ := LaunchSiteByName("KSC")
	if got := LaunchSiteLabel("Lumen", ksc); got != ksc.Name {
		t.Errorf("Lumen KSC label = %q, want %q", got, ksc.Name)
	}
}

// Every launch site and landing zone on Earth that is on land is drawn on land
// at every zoom (ADR 0080: the ground pattern on the old map once put the KSC
// pad in the sea). The Equator and North Pole presets are at sea.
func TestEarthSitesAreDrawnOnLand(t *testing.T) {
	w := mustWorld(t)
	var earth bodies.CelestialBody
	for _, b := range w.System().Bodies {
		if b.ID == "earth" {
			earth = b
		}
	}
	if earth.ID == "" {
		t.Fatal("no Earth")
	}
	at := w.Clock.SimTime
	type place struct {
		name     string
		lat, lon float64
	}
	var places []place
	for _, s := range LaunchSites {
		if s.Key != "Equator" && s.Key != "North-Pole" {
			places = append(places, place{s.Name, s.LatitudeDeg, s.LongitudeEastDeg})
		}
	}
	for _, s := range shippedZones {
		if s.Body == "Earth" {
			places = append(places, place{s.Name, s.LatDeg, s.LonDeg})
		}
	}
	if len(places) < 4 {
		t.Fatalf("setup: %d places", len(places))
	}
	was := earth.Texture.Clouds // land or sea is the question here, not the weather
	earth.Texture.Clouds = false
	t.Cleanup(func() { earth.Texture.Clouds = was })
	for _, p := range places {
		up := render.BodyFixedToWorld(earth, p.lat, p.lon, at)
		light := &render.SolarLight{EclipseFactor: 1, Detail: true} // day or night, land stays green and sea blue
		ground := render.SurfaceShader(earth, at, light)
		for _, m := range []float64{30e3, 15e3, 2e3, 100, 5} {
			c := string(ground(up, m))
			r, g, b := hexByte(c[1:3]), hexByte(c[3:5]), hexByte(c[5:7])
			if b > r && b > g {
				t.Errorf("%s at %v m a dot is drawn %s: sea", p.name, m, c)
			}
		}
	}
}

func hexByte(s string) int {
	v, _ := strconv.ParseUint(s, 16, 8)
	return int(v)
}

// At the map's closest zooms there is no cloud over a launch site or landing
// zone on Earth (ADR 0080 decision 7): from 5 km a dot in (the equal case) the
// ground is drawn as with no clouds at all. Some site must be under cloud at
// 20 km a dot at the hour tested, or the check saw nothing.
func TestNoCloudOverAnEarthSiteUpClose(t *testing.T) {
	w := mustWorld(t)
	var earth bodies.CelestialBody
	for _, b := range w.System().Bodies {
		if b.ID == "earth" {
			earth = b
		}
	}
	type place struct{ lat, lon float64 }
	var places []place
	for _, s := range LaunchSites {
		if s.Key != "Equator" && s.Key != "North-Pole" {
			places = append(places, place{s.LatitudeDeg, s.LongitudeEastDeg})
		}
	}
	for _, s := range shippedZones {
		if s.Body == "Earth" {
			places = append(places, place{s.LatDeg, s.LonDeg})
		}
	}
	r := earth.RadiusMeters()
	draw := func(p place, mPerDot float64, at time.Time, clouds bool) string {
		was := earth.Texture.Clouds
		earth.Texture.Clouds = clouds
		defer func() { earth.Texture.Clouds = was }()
		px := int(math.Round(r / mPerDot))
		light := &render.SolarLight{SubSolarLatDeg: p.lat, SubSolarLonDeg: p.lon, EclipseFactor: 1, Detail: true, Time: at}
		return string(render.DiskShader(earth, px, p.lat, p.lon, 0, 1, light, true)(0, 0, px))
	}
	cloudy := 0
	for h := 0; h < 48; h++ {
		at := w.Clock.SimTime.Add(time.Duration(h) * time.Hour)
		for _, p := range places {
			if draw(p, 20e3, at, true) != draw(p, 20e3, at, false) {
				cloudy++
			}
			for _, m := range []float64{5e3, 1e3, 50} {
				if got, clear := draw(p, m, at, true), draw(p, m, at, false); got != clear {
					t.Fatalf("%v h, %.4f %.4f at %v m a dot: %s under cloud, %s clear", h, p.lat, p.lon, m, got, clear)
				}
			}
		}
	}
	if cloudy == 0 {
		t.Fatal("setup: no site was under cloud at 20 km a dot in 48 hours")
	}
}
