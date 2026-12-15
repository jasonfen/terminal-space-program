package sim

import (
	"sync"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
)

// A tidally locked body's lon 0 must face its parent, or marks, landings and
// the near-side texture disagree (#1142). The phase model in render starts
// from an arbitrary angle, so every locked body gets the epoch offset that
// puts its parent (at its mean position) under lon 0 at render.RotationEpoch, from the same ephemeris
// the world uses (so all locked bodies are right by construction).
var (
	lockedOffsetsOnce sync.Once
	lockedOffsets     map[string]float64
)

func lockedOffsetFor(b bodies.CelestialBody) (float64, bool) {
	lockedOffsetsOnce.Do(func() {
		lockedOffsets = map[string]float64{}
		systems, err := bodies.LoadAll()
		if err != nil {
			return
		}
		for _, sys := range systems {
			calc := orbital.ForSystem(sys)
			for _, lb := range sys.Bodies {
				if !lb.TidallyLocked || lb.ParentID == "" || lb.SemimajorAxis == 0 {
					continue
				}
				M := calc.CalculateMeanAnomaly(lb, render.RotationEpoch())
				// The mean position, not the true one: a spinning body turns at the mean
				// rate, so lon 0 then swings by the equation of centre (libration) either
				// side of the parent instead of starting off-centre.
				r := orbital.PositionAtTrueAnomaly(orbital.ElementsFromBody(lb), M)
				lockedOffsets[lb.ID] = render.NearSideOffsetDeg(lb, render.Vec3{X: -r.X, Y: -r.Y, Z: -r.Z})
			}
		}
	})
	d, ok := lockedOffsets[b.ID]
	return d, ok
}

func init() { render.LockedEpochOffsetDeg = lockedOffsetFor }
