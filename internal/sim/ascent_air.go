// Package sim - the launch autopilot through the air (ADR 0081, slice 5). A new
// file because ascent_autopilot.go is past 600 lines and this is the other half
// of the climb: the pitch program flown open loop, and the choice of its one
// number.

package sim

import (
	"math"
	"slices"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

const (
	ascentAirYawSin  = 0.25 // 15 degrees of yaw while the pitch program flies
	ascentFailed     = -5e6 // a forecast under this did not make orbit
	ascentMaxKickDeg = 9.0
	ascentLiftCost   = 10.0 // m/s a degree: a take-over moves the nose only for what it buys
)

// ascentHandoverM is the height the pitch program ends at: the nav ball's own
// line between climbing through air and flying an orbit (Earth 51 km).
func (w *World) ascentHandoverM(c *spacecraft.Spacecraft) float64 {
	return w.NavAutoAscentAltitudeFor(c.Primary)
}

// ascentAirOver reports whether the pitch program is done: at the hand-over
// height, falling, or with the high point already at the typed altitude (a
// vessel with thrust to spare would loft past it).
func (w *World) ascentAirOver(c *spacecraft.Spacecraft) bool {
	if c.Ascent.Rising {
		return false
	}
	return c.Altitude() >= w.ascentHandoverM(c) || c.State.V.Dot(c.State.R) < 0
}

// ascentEnterAir puts an ascent started under the hand-over height on the pitch
// program. Falling, it goes straight to the closed law, which can pitch up.
func (w *World) ascentEnterAir(c *spacecraft.Spacecraft) {
	ap := c.Ascent
	if c.Primary.Atmosphere == nil || c.Altitude() >= w.ascentHandoverM(c) {
		return
	}
	v := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary)
	if !c.Landed && v.Dot(c.State.R) < 0 && v.Norm() >= ascentClearSpeed {
		return
	}
	ap.Air, ap.Rising = true, c.Landed || v.Norm() < ascentClearSpeed
	tilt := 0.0
	if !ap.Rising {
		tilt = math.Acos(clampF(v.Unit().Dot(c.State.R.Unit()), -1, 1))
	}
	if tilt < ascentMaxKickDeg*math.Pi/180 {
		ap.KickRad = w.ascentSolve(c, ap, 0.5, ascentMaxKickDeg, 0.5, 0, func(a *spacecraft.AscentAutopilot, x float64) { a.KickRad = x })
	}
	// Already tipped as far as that: the number is instead how far the nose is
	// held above the flight path (a flat hand climb dives on a gravity turn).
	if !ap.Rising && tilt >= ap.KickRad {
		ap.Kicked = true
		ap.Lift = w.ascentSolve(c, ap, -3, 15, 1.5, ascentLiftCost, func(a *spacecraft.AscentAutopilot, x float64) { a.Lift = x })
	}
}

// ascentProgramPitch is the pitch program's commanded elevation: straight up
// until clear of the pad, tipped by KickRad until the flight path has tipped as
// far, then along the flight path (a gravity turn). The path read is the one
// lead seconds on, the middle of the tick the command flies: read at the tick's
// start, the nose lags half a tick and every warp flies a different climb.
func ascentProgramPitch(c *spacecraft.Spacecraft, lead float64) (sinP float64) {
	ap := c.Ascent
	v := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary)
	speed := v.Norm()
	if ap.Rising {
		if c.Landed || speed < ascentClearSpeed {
			return 1
		}
		ap.Rising = false
	}
	r := c.State.R.Norm()
	a := c.State.R.Scale(-c.Primary.GravitationalParameter() / (r * r * r)).
		Add(c.CurrentAttitudeDir.Scale(c.Thrust * c.LitThrottle(c.EffectiveThrottle()) / c.TotalMass()))
	v = v.Add(a.Scale(lead))
	speed = v.Norm()
	sinFPA := clampF(v.Dot(c.State.R.Unit())/speed, -1, 1)
	if !ap.Kicked && math.Acos(sinFPA) < ap.KickRad {
		return math.Cos(ap.KickRad)
	}
	ap.Kicked = true
	return math.Sin(math.Asin(sinFPA) + ap.Lift)
}

// ascentAlongAir holds dir within ascentQAlpha/q of the airflow, so no phase
// swings the nose across it while the air is thick.
func ascentAlongAir(c *spacecraft.Spacecraft, dir orbital.Vec3) orbital.Vec3 {
	q := physics.DynamicPressure(c.State.R, c.State.V, c.Primary)
	if q <= ascentQAlpha/math.Pi {
		return dir
	}
	flow := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary).Unit()
	angle := math.Acos(clampF(flow.Dot(dir), -1, 1))
	limit := ascentQAlpha / q
	if angle <= limit {
		return dir
	}
	axis := flow.Cross(dir)
	if axis.Norm() == 0 {
		return flow
	}
	return orbital.Rotate(flow, axis.Unit(), limit)
}

// ascentSolve flies the climb ahead for a spread of the program's one number
// (degrees lo to hi, then half a step either side of the best) and takes the one
// with the most Δv left at first cutoff. Flown once, at engage.
func (w *World) ascentSolve(c *spacecraft.Spacecraft, ap *spacecraft.AscentAutopilot, lo, hi, step, cost float64, set func(*spacecraft.AscentAutopilot, float64)) float64 {
	best, bestScore := 0.0, math.Inf(-1)
	try := func(deg float64) float64 {
		x, a := deg*math.Pi/180, *ap
		set(&a, x)
		sc := w.ascentForecast(c, a) - cost*math.Abs(deg)
		if sc > bestScore {
			best, bestScore = x, sc
		}
		return sc
	}
	for d := lo; d <= hi; d += step {
		if try(d) < ascentFailed && bestScore > ascentFailed {
			break // past the best: further only loses
		}
	}
	mid := best * 180 / math.Pi
	try(mid - step/2)
	try(mid + step/2)
	return best
}

// ascentReserveKg is what the forecast expects the landing cutoff to hold back.
// shortcut: a fit to Falcon stage flights, not the recovery solve (50 to 300 ms
// a time); a very different booster gets a kick a little off the best.
func ascentReserveKg(c *spacecraft.Spacecraft) float64 {
	st := c.Stages[0]
	if st.RecoverMode == spacecraft.RecoverNone || st.HeldKg > 0 || st.Isp <= 0 {
		return 0
	}
	dv := 2800.0 // a ship: entry and landing
	if !st.RecoverMode.IsShip() {
		up := c.State.R.Unit()
		ground := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary)
		dv = 1400 + 1.1*ground.Sub(up.Scale(ground.Dot(up))).Norm() // and the way back
	}
	return st.DryMass * (math.Exp(dv/(st.Isp*stdGravityMps2)) - 1)
}

// ascentForecast flies a copy of c up with the same pitch program, law and
// staging rule, on a coarse step. More is better: the Δv left at first cutoff,
// or for a climb that runs dry or falls, far below that by how badly.
func (w *World) ascentForecast(c *spacecraft.Spacecraft, a spacecraft.AscentAutopilot) float64 {
	const dryScore, crashScore = 2 * ascentFailed, 4 * ascentFailed
	s := *c
	s.Ascent, s.ID, s.Landed = &a, 0, false
	s.Stages = slices.Clone(c.Stages)
	mu := s.Primary.GravitationalParameter()
	radius := s.Primary.RadiusMeters()
	for t := 0.0; t < 1200; {
		dt := 1.0
		s.SetAmbient(physics.PressureRatio(s.Primary, s.Altitude()))
		up := s.State.R.Unit()
		if a.Air && w.ascentAirOver(&s) {
			a.Air = false
		}
		var dir orbital.Vec3
		if a.Air && !a.Kicked {
			dt = 0.25 // the kick is read off the flight path: coarse steps blur it
		}
		if a.Air {
			s.CurrentAttitudeDir = a.Dir // the forecast's nose turns at once
			sinP := ascentProgramPitch(&s, dt/2)
			tHat := a.Normal.Cross(up).Unit()
			dir = ascentAlongAir(&s, up.Scale(sinP).Add(tHat.Scale(math.Sqrt(1-sinP*sinP))))
			if a.Rising {
				dir = up
			}
			a.Dir = dir
		} else {
			dt = 2
			w.ascentSteer(&s)
			dir = a.Dir
		}
		mass := s.TotalMass()
		thrust := s.Thrust * s.LitThrottle(s.EffectiveThrottle())
		bc := s.EffectiveBallisticCoefficient()
		accel := func(r, v orbital.Vec3) orbital.Vec3 {
			m := r.Norm()
			return r.Scale(-mu / (m * m * m)).Add(dir.Scale(thrust / mass)).Add(physics.DragAccel(r, v, s.Primary, bc))
		}
		a0 := accel(s.State.R, s.State.V)
		am := accel(s.State.R.Add(s.State.V.Scale(dt/2)), s.State.V.Add(a0.Scale(dt/2)))
		s.State.R = s.State.R.Add(s.State.V.Scale(dt)).Add(a0.Scale(dt * dt / 2))
		s.State.V = s.State.V.Add(am.Scale(dt))
		s.BurnFuelAt(s.EffectiveThrottle(), dt)
		t += dt
		if s.State.R.Norm() < radius {
			return crashScore + t
		}
		if ascentAtCutoff(&s, &a, s.State) {
			return ascentStackDeltaV(&s)
		}
		if kg := ascentReserveKg(&s); kg > 0 && s.Stages[0].FuelMass <= kg {
			s.Stages[0].HeldKg, s.Stages[0].FuelMass = s.Stages[0].FuelMass, 0
			s.SyncFields()
		}
		if s.Stages[0].FuelMass <= 0 {
			if !ascentSpent(&s) {
				break
			}
			n := 1
			if len(s.DecouplePlan) > 0 {
				n, s.DecouplePlan = s.DecouplePlan[0], s.DecouplePlan[1:]
			}
			s.Stages = s.Stages[n:]
			s.SyncFields()
		}
	}
	el := orbital.ElementsFromState(s.State.R, s.State.V, mu)
	return dryScore + (el.A*(1-el.E) - radius)
}

// ascentStackDeltaV is the Δv left in every stage the autopilot may still light.
func ascentStackDeltaV(c *spacecraft.Spacecraft) float64 {
	s := *c
	s.Stages = slices.Clone(c.Stages)
	dv := s.RemainingDeltaV()
	for ascentMayLight(s.Stages, 1) && (len(s.DecouplePlan) == 0 || s.DecouplePlan[0] == 1) {
		s.Stages = s.Stages[1:]
		if len(s.DecouplePlan) > 0 {
			s.DecouplePlan = s.DecouplePlan[1:]
		}
		s.SyncFields()
		dv += s.RemainingDeltaV()
	}
	return dv
}
