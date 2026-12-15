package sim

// One-line reason for a new test file: locked_meridian.go is a new prod file.

import (
	"math"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
)

// #1142: every tidally locked body's lon 0 faces its parent (within real
// libration) at the epoch, a week on and 400 days on, in every system.
func TestLockedBodyLonZeroFacesParent(t *testing.T) {
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, sys := range systems {
		calc := orbital.ForSystem(sys)
		for _, b := range sys.Bodies {
			if !b.TidallyLocked || b.SemimajorAxis == 0 {
				continue
			}
			for _, d := range []int{0, 7, 400} {
				at := render.RotationEpoch().Add(time.Duration(d) * 24 * time.Hour)
				r := bodyPositionIn(sys, calc, b, at).Sub(bodyPositionIn(sys, calc, *sys.ParentOf(b), at))
				u := r.Unit()
				_, lon := render.WorldToBodyFixed(b, render.Vec3{X: -u.X, Y: -u.Y, Z: -u.Z}, at)
				// Real libration: the equation of centre swings the parent by up to 2e + 1.25e^2 rad.
				e := b.Eccentricity
				if lim := 3 + (2*e+1.25*e*e)*180/math.Pi; math.Abs(lon) > lim {
					t.Errorf("%s/%s +%dd: the point under the parent is lon %.1f, want within %.0f of 0 (3 + libration, the equation of centre)", sys.Name, b.EnglishName, d, lon, lim)
				}
			}
			n++
		}
	}
	if n != 16 {
		t.Errorf("checked %d locked bodies, want 16", n)
	}
}

// The equal case: an unlocked body keeps its hand-set offset (Earth's canonical
// view at the epoch reads lon -30 and sits on world +X, ADR 0003).
func TestUnlockedBodyEpochOffsetUnchanged(t *testing.T) {
	earth := bodies.CelestialBody{ID: "earth", SideralRotation: 23.9345, AxialTilt: 23.44}
	lat, lon := render.SubObserverPointDeg(earth, render.RotationEpoch(), render.CameraDirRight, render.Vec3{})
	v := render.BodyFixedToWorld(earth, lat, lon, render.RotationEpoch())
	if math.Abs(lon+30) > 1e-9 || math.Abs(v.X-1) > 1e-9 {
		t.Errorf("Earth at the epoch: lon %.3f, world %+v, want -30 and +X", lon, v)
	}
}
