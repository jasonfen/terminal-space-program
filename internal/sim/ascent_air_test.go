package sim

// One-line reason for a new file: ascent_air.go is a new production file.

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// padVessel spawns loadout on a pad at latDeg with the commanded heading
// headingDeg, throttle full, engine out.
func padVessel(t *testing.T, loadout, body string, latDeg, headingDeg float64, picks ...RecoverPick) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w := mustWorld(t)
	w.Crafts, w.ActiveCraftIdx = nil, -1
	lon := DefaultLaunchpadLongitudeEast
	if body != "earth" {
		lon = 0
		for i, s := range w.Systems {
			for _, b := range s.Bodies {
				if b.ID == body {
					w.SystemIdx = i
				}
			}
		}
	}
	c, err := w.SpawnCraft(SpawnSpec{LoadoutID: loadout, ParentBodyID: body, Launchpad: true, Latitude: latDeg, LongitudeOffset: lon, Recover: picks})
	if err != nil {
		t.Fatal(err)
	}
	w.RecomputeCommGraph()
	c.Throttle, c.HeadingTrim = 1, (headingDeg-90)*math.Pi/180
	return w, c
}

func inclDeg(c *spacecraft.Spacecraft) float64 {
	return math.Acos(clampF(planeOf(c).Dot(spinAxisOf(c).Unit()), -1, 1)) * 180 / math.Pi
}

// L and nothing else, from the pad to orbit, for the vessels the pitch program
// has to suit: liquid thrust to weight 1.2 to 1.6, solids, a recovered booster,
// three headings and two sites. wantLeft is the Δv a fixed kick would lose
// (the best kick of a sweep is within 100 m/s above each).
func TestAscentFromThePadToOrbit(t *testing.T) {
	lz := []RecoverPick{{Mode: spacecraft.RecoverLZ}}
	for _, tc := range []struct {
		id, body                      string
		lat, heading, typed, wantLeft float64
		picks                         []RecoverPick
	}{
		{"Falcon-9-Dragon", "earth", DefaultLaunchpadLatitude, 90, 200, 250, lz},
		{"Saturn-V", "earth", DefaultLaunchpadLatitude, 45, 400, 9550, nil},
		{"Apollo-Stack", "earth", DefaultLaunchpadLatitude, 90, 200, 4050, nil},
		{"SLS-Orion", "earth", 45.965, 135, 200, 3900, nil},
		{"Kern-Stack", "kern", 0, 90, 100, 900, nil},
	} {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			w, c := padVessel(t, tc.id, tc.body, tc.lat, tc.heading, tc.picks...)
			_, card := w.AscentPlane()
			if err := w.EngageAscent(tc.typed * 1000); err != nil {
				t.Fatal(err)
			}
			if c.ManualBurn == nil || AscentHoldLabel(c) != "Ascent rise" {
				t.Fatalf("at L: lit %v, %q", c.ManualBurn != nil, AscentHoldLabel(c))
			}
			w.Clock.WarpIdx = 1
			var phases []string
			boosters, n, aoa := []*spacecraft.Spacecraft{}, len(w.Crafts), 0.0
			for t0 := w.Clock.SimTime; c.Ascent.Flying() && !c.Crashed && w.Clock.SimTime.Sub(t0) < 30*time.Minute; {
				w.Tick()
				boosters, n = append(boosters, w.Crafts[n:]...), len(w.Crafts)
				if c.Ascent == nil {
					break
				}
				if l := AscentHoldLabel(c); len(phases) == 0 || phases[len(phases)-1] != l {
					phases = append(phases, l)
				}
				up := c.State.R.Unit()
				if AscentHoldLabel(c) == "Ascent rise" && !c.Landed && c.Ascent.Dir.Dot(up) < 0.9999 {
					t.Fatalf("rise: nose %.4f off up", c.Ascent.Dir.Dot(up))
				}
				if c.Ascent.Flying() && !c.Ascent.Rising && math.Asin(c.Ascent.Dir.Dot(up)) > math.Asin(ascentClimbPitchSin)+1e-3 && !c.Ascent.Air {
					t.Fatalf("closed law pitched %.1f deg up", c.Ascent.PitchRad*180/math.Pi)
				}
				if q := physics.DynamicPressure(c.State.R, c.State.V, c.Primary); q > 20000 && !c.Ascent.Rising {
					flow := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary).Unit()
					aoa = math.Max(aoa, math.Acos(clampF(flow.Dot(c.CurrentAttitudeDir.Unit()), -1, 1))*180/math.Pi)
				}
			}
			pe, ap := orbitKm(c)
			want := []string{"Ascent rise", "Ascent pitch", "Ascent insertion"}
			if len(phases) < 3 || phases[0] != want[0] || phases[1] != want[1] || phases[2] != want[2] {
				t.Errorf("phases %v", phases)
			}
			if aoa > 9 { // 3000 Pa rad at 20 kPa
				t.Errorf("nose %.1f deg off the airflow in thick air", aoa)
			}
			left := ascentStackDeltaV(c)
			if c.Crashed || pe < 99 || math.Abs(ap-tc.typed) > 2 || left < tc.wantLeft || math.Abs(inclDeg(c)-card) > 0.1 {
				t.Errorf("%.0f x %.0f km, left %.0f (want %.0f), incl %.2f card %.2f", pe, ap, left, tc.wantLeft, inclDeg(c), card)
			}
			if tc.picks != nil {
				flyDown(w, boosters...)
				if len(boosters) != 1 || !boosters[0].Landed {
					t.Errorf("booster not home: %d", len(boosters))
				}
			}
			if tc.id == "Saturn-V" {
				finishAscent(t, w, c, tc.typed)
			}
		})
	}
}

// The same vessel makes the same orbit on what it has left at 1x and 10x, and
// an orbit mission ticks for it.
func TestAscentSameAtEveryWarpAndTicksTheOrbitMission(t *testing.T) {
	var left [2]float64
	for warp := range left {
		w, c := padVessel(t, "Falcon-9", "earth", DefaultLaunchpadLatitude, 90)
		w.Missions = []missions.Mission{{ID: "orbit", Program: "challenge", Objectives: []missions.Objective{{Kind: missions.KindCircularizeFromPad, Params: missions.Params{PrimaryID: "earth"}}}}}
		if err := w.EngageAscent(200e3); err != nil {
			t.Fatal(err)
		}
		w.Clock.WarpIdx = warp
		flyAscent(w, c, 30*time.Minute)
		w.Tick()
		left[warp] = c.RemainingDeltaV()
		if w.Missions[0].Status != missions.Passed {
			t.Errorf("warp %d: mission %v", warp, w.Missions[0].Status)
		}
	}
	if math.Abs(left[0]-left[1]) > 100 {
		t.Errorf("1x left %.0f, 10x %.0f", left[0], left[1])
	}
}

// L part way up a hand climb carries on from the flight path: no snap.
func TestAscentTakesOverInTheAir(t *testing.T) {
	// a climb near the program's own, and a flat one that a gravity turn alone
	// flies into the ground
	for _, hand := range []struct{ kick, takeAt float64 }{{0.015, 20e3}, {0.03, 5e3}} {
		w, c := padVessel(t, "Falcon-9-Dragon", "earth", DefaultLaunchpadLatitude, 90, RecoverPick{Mode: spacecraft.RecoverLZ})
		c.EngineMode, c.AttitudeMode = spacecraft.EngineMain, spacecraft.BurnRadialOut
		w.StartManualBurn()
		for t0 := w.Clock.SimTime; c.Altitude() < hand.takeAt; {
			switch el := w.Clock.SimTime.Sub(t0).Seconds(); {
			case el > 8 && el < 14:
				c.PitchTrim = hand.kick
			case el >= 14 && c.AttitudeMode == spacecraft.BurnRadialOut:
				c.PitchTrim, c.AttitudeMode = 0, spacecraft.BurnSurfacePrograde
			}
			w.Tick()
		}
		nose := c.CurrentAttitudeDir.Unit()
		if err := w.EngageAscent(200e3); err != nil {
			t.Fatal(err)
		}
		if d := math.Acos(clampF(nose.Dot(c.Ascent.Dir), -1, 1)) * 180 / math.Pi; d > 5 || AscentHoldLabel(c) != "Ascent pitch" {
			t.Errorf("%v: nose snaps %.1f deg, %q", hand, d, AscentHoldLabel(c))
		}
		w.Clock.WarpIdx = 1
		flyAscent(w, c, 30*time.Minute)
		if pe, ap := orbitKm(c); math.Abs(ap-200) > 2 || pe < 190 {
			t.Errorf("%v: %.0f x %.0f km", hand, pe, ap)
		}
	}
}

// The program's edges, each with its equal case, on a body that does not turn.
func TestAscentPitchProgramEdges(t *testing.T) {
	w, c := padVessel(t, "Falcon-9", "earth", 0, 90)
	c.Primary.SideralRotation, c.Primary.TidallyLocked, c.Landed = 0, false, false
	r := c.Primary.RadiusMeters()
	state := func(alt float64, v orbital.Vec3) {
		c.State.R, c.State.V = orbital.Vec3{X: r + alt}, v
	}
	c.Ascent = &spacecraft.AscentAutopilot{TargetAltM: 200e3, KickRad: 0.1, Rising: true}
	state(100, orbital.Vec3{X: ascentClearSpeed - 0.01})
	if got := ascentProgramPitch(c, 0); got != 1 || !c.Ascent.Rising {
		t.Errorf("under the clear speed: %v", got)
	}
	state(100, orbital.Vec3{X: ascentClearSpeed})
	if got := ascentProgramPitch(c, 0); got != math.Cos(0.1) || c.Ascent.Rising {
		t.Errorf("at the clear speed: %v rising %v, want tipped", got, c.Ascent.Rising)
	}
	v := orbital.Vec3{X: 90, Y: 10}
	c.Ascent.KickRad = math.Acos(v.Dot(c.State.R.Unit()) / v.Norm())
	state(100, v)
	if got := ascentProgramPitch(c, 0); got != v.X/v.Norm() || !c.Ascent.Kicked {
		t.Errorf("tipped as far as the kick: %v, want the flight path", got)
	}

	hand := w.ascentHandoverM(c)
	state(hand-1, orbital.Vec3{X: 100})
	if w.ascentAirOver(c) {
		t.Error("over below the hand-over height")
	}
	state(hand, orbital.Vec3{X: 100})
	if !w.ascentAirOver(c) {
		t.Error("not over at the hand-over height")
	}
	state(1000, orbital.Vec3{X: -100})
	if !w.ascentAirOver(c) {
		t.Error("not over falling")
	}

	// engaging: falling fast and above the line go straight to the closed law
	for _, x := range []struct {
		alt, vr     float64
		air, rising bool
	}{{1000, -100, false, false}, {hand, 100, false, false}, {1000, 100, true, false}, {0, 0, true, true}} {
		c.Ascent = &spacecraft.AscentAutopilot{TargetAltM: 200e3}
		state(x.alt, orbital.Vec3{X: x.vr})
		w.ascentEnterAir(c)
		if c.Ascent.Air != x.air || c.Ascent.Rising != x.rising {
			t.Errorf("at %.0f m vr %.0f: air %v rising %v", x.alt, x.vr, c.Ascent.Air, c.Ascent.Rising)
		}
	}

	// q 60 kPa: the nose is held 3000/q from the airflow, and left alone inside that
	state(1000, orbital.Vec3{X: 330})
	limit := ascentQAlpha / physics.DynamicPressure(c.State.R, c.State.V, c.Primary)
	up, east := orbital.Vec3{X: 1}, orbital.Vec3{Y: 1}
	for _, a := range []float64{limit / 2, limit * 3} {
		got := ascentAlongAir(c, up.Scale(math.Cos(a)).Add(east.Scale(math.Sin(a))))
		if d := math.Acos(clampF(got.Dot(up), -1, 1)); math.Abs(d-math.Min(a, limit)) > 1e-6 {
			t.Errorf("asked %.3f rad off the flow (limit %.3f): %.3f", a, limit, d)
		}
	}
}

// A heavy payload makes orbit with its first stage home, at both warps: the cutoff
// must not come early. What went wrong, second stage dry or booster lost: at 10x
// the reserve line cut on a guessed rate (LZ); a change of engine count read as a rate,
// and the drop's 60 m left out of the forecast, refused the landing (ship).
func TestAscentHeavyDragonsMakeOrbitWithTheBoosterHome(t *testing.T) {
	slowTest(t)
	for _, tc := range []struct {
		id      string
		heading float64
		mode    spacecraft.RecoverMode
		warp    int
		km      float64 // typed ship distance, 0: auto
	}{
		{"Falcon-9-Cargo-Dragon", 90, spacecraft.RecoverLZ, 1, 0},
		{"Falcon-9-Cargo-Dragon", 45, spacecraft.RecoverShip, 1, 0},
		{"Falcon-9-Dragon", 45, spacecraft.RecoverShip, 1, 0},
		{"Falcon-9-Starlink-24", 90, spacecraft.RecoverShip, 0, 0}, // these three burned the first stage
		{"Falcon-9-Starlink-24", 45, spacecraft.RecoverShip, 1, 0}, // dry between two solves
		{"Falcon-9-Starlink-24", 120, spacecraft.RecoverShip, 1, 0},
		{"Falcon-9-Dragon", 45, spacecraft.RecoverShip, 1, 500},      // these two cut on a guessed
		{"Falcon-9-Starlink-24", 90, spacecraft.RecoverShip, 1, 500}, // line, tonnes too early
	} {
		t.Run(fmt.Sprintf("%s %.0f mode %v %.0f km warp %d", tc.id, tc.heading, tc.mode, tc.km, tc.warp), func(t *testing.T) {
			t.Parallel()
			w, c := padVessel(t, tc.id, "earth", DefaultLaunchpadLatitude, tc.heading, RecoverPick{Mode: tc.mode, ShipKm: tc.km})
			if err := w.EngageAscent(200e3); err != nil {
				t.Fatal(err)
			}
			w.Clock.WarpIdx = tc.warp
			flyAscent(w, c, 20*time.Minute)
			if pe, ap := orbitKm(c); pe < 198 || ap > 202 {
				t.Errorf("%.0f x %.0f km, want 200 round", pe, ap)
			}
			if len(w.Crafts) != 2 {
				t.Fatalf("%d vessels, want 2", len(w.Crafts))
			}
			b := w.Crafts[1]
			flyDown(w, b)
			if d := distToLZ(t, w, b, b.Stages[0].RecoverSiteID, 1); !b.Landed || d > SiteLZRadiusM {
				t.Errorf("booster landed=%v %.0f m off (events %v)", b.Landed, d, w.PendingRecoveryEvents)
			}
		})
	}
}
