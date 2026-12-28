// Package sim - the launch autopilot (ADR 0081): the closed law to first
// cutoff, the coast and the finishing burn (through the air: ascent_air.go). A
// new file because it is a second guidance law with its own
// per-vessel state, as landing_autopilot.go is.
//
// The law is a linear-acceleration closed loop, the family of the Saturn V's
// Iterative Guidance Mode and the Shuttle's Powered Explicit Guidance: every
// tick it fits a radial acceleration that is linear in time and arrives at the
// insertion height with no vertical speed when the horizontal speed is made,
// pitches the thrust to supply it against gravity less the centrifugal term,
// and fits the same profile across the orbit plane for yaw.

package sim

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

const (
	ascentLevelAirM      = 25_000.0         // level off this far above the Orbit Floor on a world with air (Earth 200 km)
	ascentLevelAirlessM  = 5_000.0          // and on an airless one (Moon 30 km)
	ascentPerigeeSlackM  = 1_000.0          // the low point at cutoff may sit this far under the level-off height
	ascentFreezeSec      = 20.0             // under this time to go the profile is no longer re-fitted
	ascentMaxPitchSin    = 0.9              // 64 degrees up
	ascentMinPitchSin    = -0.5             // 30 degrees down
	ascentClimbPitchSin  = 0.6              // 37 degrees up, the most for a climb that started in the air
	ascentMaxYawSin      = 0.5              // 30 degrees
	ascentPlaneFromSpeed = 100.0            // m/s over the ground: below it the plane is the commanded heading's
	ascentRoundM         = 5_000.0          // a first cutoff this round needs no finishing burn
	ascentRise           = 10 * time.Second // liftoff with no air: straight up, then the law noses over
	ascentSettle         = 90 * time.Second // terminal mode: time to reach the typed high point before any safe orbit will do
	ascentMinThrustN     = 10_000.0         // a stage with no catalog tier is flown on only with an engine this big
	ascentApoOverM       = 20_000.0         // a high point this far past the typed altitude is an overshoot
	ascentAirlessMarginM = 10_000.0         // least low point over an airless surface (half the typed altitude if less)
	ascentClearM         = 5_000.0          // terminal mode: climb this far clear of the air or ground
	ascentSpeedDead      = 5.0              // terminal mode: m/s of the wanted speed that needs no tangential thrust
	ascentClimbSec       = 60.0             // terminal mode: seconds to close the height to the level-off
	ascentClimbMax       = 150.0            // and the fastest it climbs or sinks doing it, m/s
	ascentClearSpeed     = 50.0             // m/s over the ground: under it a liftoff through air stays straight up
	ascentQAlpha         = 3000.0           // Pa rad: the nose strays at most this over q from the airflow
	ascentNullSec        = 5.0              // and the time constant of the vertical speed
)

// NewAscent refusals, shown as they read.
var (
	ErrAscentOrbit    = errors.New("ascent: already in orbit")
	ErrAscentNoEngine = errors.New("ascent: no engine")
	ErrAscentThrottle = errors.New("ascent: throttle 0%")
	ErrAscentBurning  = errors.New("ascent: planted burn firing")
)

// AscentRefusal is the L key's refusal before any altitude is typed, or nil.
func (w *World) AscentRefusal() error {
	c := w.ActiveCraft()
	if c == nil || c.Crashed {
		return errors.New("ascent: no vessel")
	}
	atm := c.Primary.Atmosphere
	safeR := c.Primary.RadiusMeters()
	if atm != nil {
		safeR += atm.CutoffAltitude
	}
	el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, c.Primary.GravitationalParameter())
	if el.A*(1-el.E) > safeR { // true for a hyperbola too: A<0, E>1
		return ErrAscentOrbit
	}
	if (c.Thrust <= 0 || c.Isp <= 0 || c.ActiveStageFuel() <= 0) && !ascentSpent(c) {
		return ErrAscentNoEngine
	}
	if c.EffectiveThrottle() <= 0 {
		return ErrAscentThrottle
	}
	if c.ActiveBurn != nil {
		return ErrAscentBurning
	}
	if !w.canCommand(c) {
		return errors.New("NO SIGNAL")
	}
	return nil
}

// AscentAltRefusal adds the typed altitude's refusal.
func (w *World) AscentAltRefusal(altM float64) error {
	if err := w.AscentRefusal(); err != nil {
		return err
	}
	if floor := OrbitFloorForCraft(w.ActiveCraft()); altM < floor {
		return fmt.Errorf("ascent: %.0f km is below the %.0f km floor", math.Floor(altM/1000), floor/1000)
	}
	return nil
}

// AscentDefaultAltM is the box's default when nothing was typed before: a
// targeted vessel's orbit altitude, else the Orbit Floor.
func (w *World) AscentDefaultAltM() float64 {
	c := w.ActiveCraft()
	if c == nil {
		return 0
	}
	if w.Target.Kind == TargetCraft || w.Target.Kind == TargetGhost {
		if r, v, ok := w.TargetOrbitRelative(); ok {
			el := orbital.ElementsFromState(r, v, c.Primary.GravitationalParameter())
			if alt := el.A - c.Primary.RadiusMeters(); el.E < 1 && alt > 0 {
				return alt
			}
		}
	}
	return OrbitFloorForCraft(c)
}

// AscentPlane is the heading and inclination (degrees) of the plane an ascent
// started now would hold.
func (w *World) AscentPlane() (headingDeg, inclDeg float64) {
	c := w.ActiveCraft()
	if c == nil {
		return 0, 0
	}
	return planeHeadingIncl(c, ascentPlaneNow(c))
}

func spinAxisOf(c *spacecraft.Spacecraft) orbital.Vec3 {
	a := render.BodyRotationAxisWorld(c.Primary)
	return orbital.Vec3{X: a.X, Y: a.Y, Z: a.Z}
}

// ascentPlaneNow is the unit normal of the plane the vessel is flying, or of
// the commanded heading's while it barely moves over the ground.
func ascentPlaneNow(c *spacecraft.Spacecraft) orbital.Vec3 {
	up := c.State.R.Unit()
	ground := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary)
	if ground.Sub(up.Scale(ground.Dot(up))).Norm() < ascentPlaneFromSpeed {
		if h, ok := spacecraft.HeadingOrbitNormal(c.State.R, spinAxisOf(c), c.HeadingTrim); ok {
			return h.Unit()
		}
	}
	return OrbitState(c).R.Cross(OrbitState(c).V).Unit()
}

// planeHeadingIncl reads plane normal n as the compass bearing flown at the
// vessel and the inclination to the body's equator.
func planeHeadingIncl(c *spacecraft.Spacecraft, n orbital.Vec3) (headingDeg, inclDeg float64) {
	axis, up := spinAxisOf(c).Unit(), c.State.R.Unit()
	if a := n.Dot(axis); a >= -1 && a <= 1 {
		inclDeg = math.Acos(a) * 180 / math.Pi
	}
	east := axis.Cross(up).Unit()
	north := up.Cross(east)
	t := n.Cross(up)
	headingDeg = math.Mod(math.Atan2(t.Dot(east), t.Dot(north))*180/math.Pi+360, 360)
	return headingDeg, inclDeg
}

// AscentHeadingDeg is the heading GUIDANCE shows while the autopilot flies.
func (w *World) AscentHeadingDeg(c *spacecraft.Spacecraft) float64 {
	h, _ := planeHeadingIncl(c, c.Ascent.Normal)
	return h
}

// EngageAscent starts the active vessel's ascent to altM, lighting the engine.
func (w *World) EngageAscent(altM float64) error {
	if err := w.AscentAltRefusal(altM); err != nil {
		return err
	}
	c := w.ActiveCraft()
	normal := ascentPlaneNow(c)
	landed := c.Landed
	w.DisengageLandingAutopilot(c)
	c.EngineMode = spacecraft.EngineMain
	c.PitchTrim, c.HeadingTrim = 0, 0
	// pressed on a spent stage (a reserve cut already taken): drop it first
	w.ascentStage(c)
	w.StartManualBurn()
	if c.ManualBurn == nil {
		return ErrAscentNoEngine
	}
	c.AttitudeMode = spacecraft.BurnPrograde // the hold left behind at cutoff and in a save
	c.Ascent = &spacecraft.AscentAutopilot{TargetAltM: altM, PrimaryID: c.Primary.ID, Normal: normal, Rising: landed}
	w.ascentEnterAir(c)
	w.ascentSteer(c)
	return nil
}

// StopAscent is "Stop the ascent?": engine cut, autopilot off. Its own
// planted finishing burn goes with it: nothing fires behind a "stop".
func (w *World) StopAscent() {
	c := w.ActiveCraft()
	if c == nil || c.Ascent == nil || !w.canCommand(c) {
		return
	}
	if c.Ascent.Coast {
		w.dropFinishingBurn(c)
		c.Ascent = nil
		return
	}
	w.ascentHandBack(c)
	w.StopManualBurn()
}

// ascentHandBack turns the autopilot off when the pilot takes the vessel back:
// the nose stays where it points and the engine stays as it is.
func (w *World) ascentHandBack(c *spacecraft.Spacecraft) {
	if c == nil || c.Ascent == nil || !w.canCommand(c) {
		return
	}
	coast := c.Ascent.Coast
	c.Ascent = nil
	if coast { // the nose is on an ordinary hold already; the planted burn stays, as N's does
		return
	}
	c.AttitudeMode = spacecraft.BurnInertial
	c.HoldInertial()
}

// AscentTurn turns the held plane by rad of compass bearing (up/down arrows).
// Reports whether an ascent took the key.
func (w *World) AscentTurn(rad float64) bool {
	c := w.ActiveCraft()
	if c == nil || !c.Ascent.Flying() {
		return false
	}
	if !w.canCommand(c) {
		return true // the key is the ascent's, and it is refused
	}
	// bearing runs clockwise seen from above: the other way about local up
	c.Ascent.Normal = orbital.Rotate(c.Ascent.Normal, c.State.R.Unit(), -rad).Unit()
	return true
}

// ascentSafeLevelM is the safe low height the ascent levels off at, capped at
// the typed altitude.
func ascentSafeLevelM(c *spacecraft.Spacecraft, targetAltM float64) float64 {
	above := ascentLevelAirlessM
	if c.Primary.Atmosphere != nil {
		above = ascentLevelAirM
	}
	return math.Min(targetAltM, OrbitFloorForCraft(c)+above)
}

// ascentSafeR is the radius the low point must clear: the top of the air, or a
// margin over an airless surface.
func ascentSafeR(c *spacecraft.Spacecraft, targetAltM float64) float64 {
	if atm := c.Primary.Atmosphere; atm != nil {
		return c.Primary.RadiusMeters() + atm.CutoffAltitude
	}
	return c.Primary.RadiusMeters() + math.Min(ascentAirlessMarginM, targetAltM/2)
}

// ascentAim is the orbit steered for, level-off radius by typed radius, and its
// speed at the low point.
func ascentAim(c *spacecraft.Spacecraft, targetAltM float64) (rp, ra, v float64) {
	radius := c.Primary.RadiusMeters()
	// a vessel already higher levels off where it is, never above the typed altitude
	level := math.Min(targetAltM, math.Max(ascentSafeLevelM(c, targetAltM), c.Altitude()))
	rp, ra = radius+level, radius+targetAltM
	return rp, ra, perigeeSpeed(c, rp, ra)
}

func perigeeSpeed(c *spacecraft.Spacecraft, rp, ra float64) float64 {
	return math.Sqrt(2 * c.Primary.GravitationalParameter() * ra / (rp * (ra + rp)))
}

// ascentTerminalAim is the terminal mode's: level off where it is once that is
// safely clear, since climbing to the level-off height throws the low point away.
func ascentTerminalAim(c *spacecraft.Spacecraft, targetAltM float64) (rp, ra, v float64) {
	rp, ra, _ = ascentAim(c, targetAltM)
	clear := ascentSafeR(c, targetAltM) + ascentClearM
	rp = math.Min(rp, math.Max(c.Primary.RadiusMeters()+c.Altitude(), clear))
	return rp, ra, perigeeSpeed(c, rp, ra)
}

// ascentAtCutoff reports whether state s is an orbit to cut on: bound, the low
// point clear of the air or the ground, and the high point at the typed
// altitude. The terminal mode also cuts past it: on the way down to it, or with
// nothing left to gain (the finishing burn rounds off what it got).
func ascentAtCutoff(c *spacecraft.Spacecraft, ap *spacecraft.AscentAutopilot, s physics.StateVector) bool {
	radius := c.Primary.RadiusMeters()
	el := orbital.ElementsFromState(s.R, s.V, c.Primary.GravitationalParameter())
	if el.E >= 1 || el.A <= 0 {
		return false
	}
	rp, ra := el.A*(1-el.E), el.A*(1+el.E)
	if rp < ascentSafeR(c, ap.TargetAltM) {
		return false
	}
	wantRa, level := radius+ap.TargetAltM, radius+ascentSafeLevelM(c, ap.TargetAltM)
	if ap.Terminal {
		_, _, vWant := ascentTerminalAim(c, ap.TargetAltM)
		up := s.R.Unit()
		vr := s.V.Dot(up)
		// cut as the high point crosses the typed altitude, from either side
		crossed := ra >= wantRa-ascentPerigeeSlackM
		if ap.Over {
			crossed = ra <= wantRa+ascentPerigeeSlackM
		}
		return crossed || ap.Settled ||
			math.Abs(vr) < ascentSpeedDead && math.Abs(s.V.Sub(up.Scale(vr)).Norm()-vWant) <= ascentSpeedDead
	}
	return ra >= wantRa && (rp >= level-ascentPerigeeSlackM || el.A >= (wantRa+level)/2 && ra <= wantRa+ascentApoOverM)
}

// ascentTerminal nulls the vertical speed toward the level-off height; what
// thrust is left goes along or against the orbit until the speed is the wanted
// one, then straight up or down.
func ascentTerminal(c *spacecraft.Spacecraft, rp, vtWant, acc, grav float64) {
	ap := c.Ascent
	up := OrbitState(c).R.Unit()
	tHat := ap.Normal.Cross(up).Unit()
	vr, vt := OrbitState(c).V.Dot(up), OrbitState(c).V.Dot(tHat)
	vrWant := clampF((rp-OrbitState(c).R.Norm())/ascentClimbSec, -ascentClimbMax, ascentClimbMax)
	sinP := clampF(((vrWant-vr)/ascentNullSec+grav)/acc, -1, 1)
	cosP := math.Sqrt(1 - sinP*sinP)
	switch {
	case vt > vtWant+ascentSpeedDead:
		cosP = -cosP
	case vt >= vtWant-ascentSpeedDead:
		cosP, sinP = 0, math.Copysign(1, sinP)
	}
	ap.TGo = math.Hypot(vt-vtWant, vr) / acc
	ap.PitchRad = math.Asin(sinP)
	ap.Dir = up.Scale(sinP).Add(tHat.Scale(cosP)).Unit()
}

// ascentLinear is the A and B of an acceleration A+B*t over T that moves the
// position by dr beyond where the present rate carries it and changes the rate
// by dv.
func ascentLinear(dr, dv, T float64) (a, b float64) {
	b = 12 * (dv*T/2 - dr) / (T * T * T)
	return dv/T - b*T/2, b
}

// ascentTimeToGo is the seconds of burn that make dvGo, over every stage the
// autopilot will fly, as the Saturn V's guidance summed them. The lit set's own
// rocket equation when it is enough (or nothing above it will be lit); else the
// stack is burnt down in coarse steps and dropped by the staging rule. A held
// landing reserve cuts a stage early: once that cut is forecast, it counts.
func (w *World) ascentTimeToGo(c *spacecraft.Spacecraft, dvGo float64) float64 {
	core := c.EffectiveThrottle()
	stageTime := func(mass, mdot, thrust, dv float64) float64 {
		return mass / mdot * (1 - math.Exp(-dv/(thrust/mdot)))
	}
	mdot := c.MassFlowRateAt(core)
	mass, thrust := c.TotalMass(), c.Thrust*c.LitThrottle(core)
	t := stageTime(mass, mdot, thrust, dvGo)
	n := 1
	if len(c.DecouplePlan) > 0 {
		n = c.DecouplePlan[0]
	}
	if !ascentMayLight(c.Stages, n) {
		return t // the usual end: the stage going to orbit
	}
	sim := *c
	sim.Stages = slices.Clone(c.Stages)
	plan := c.DecouplePlan
	if secs, ok := w.RecoveryCutIn(c); ok { // the reserve will not be burnt
		if left := mdot * secs; left < sim.Stages[0].FuelMass {
			sim.Stages[0].DryMass += sim.Stages[0].FuelMass - left
			sim.Stages[0].FuelMass = left
		}
	}
	const step = 2.0 // seconds; the time to go only has to be about right
	elapsed := 0.0
	for elapsed < 2000 {
		mass, thrust = sim.TotalMass(), sim.Thrust*sim.LitThrottle(core)
		if mass <= 0 || thrust <= 0 || sim.MassFlowRateAt(core) <= 0 {
			break
		}
		dv := thrust / mass * step
		if dv >= dvGo {
			return elapsed + step*dvGo/dv
		}
		if sim.Stages[0].FuelMass <= 0 {
			n = 1
			if len(plan) > 0 {
				n, plan = plan[0], plan[1:]
			}
			if !ascentMayLight(sim.Stages, n) {
				break
			}
			sim.Stages = sim.Stages[n:]
			sim.SyncFields()
			continue
		}
		sim.BurnFuelAt(core, step)
		dvGo -= dv
		elapsed += step
	}
	return t
}

// ascentSteer writes the commanded nose and the time to go for this tick.
func (w *World) ascentSteer(c *spacecraft.Spacecraft) {
	ap := c.Ascent
	core := c.EffectiveThrottle()
	mass, mdot := c.TotalMass(), c.MassFlowRateAt(core)
	thrust := c.Thrust * c.LitThrottle(core)
	if mass <= 0 || mdot <= 0 || thrust <= 0 {
		return
	}
	mu := c.Primary.GravitationalParameter()
	r := OrbitState(c).R.Norm()
	up := OrbitState(c).R.Unit()
	tHat := ap.Normal.Cross(up).Unit() // prograde level direction in the held plane
	nHat := up.Cross(tHat)
	vr, vt := OrbitState(c).V.Dot(up), OrbitState(c).V.Dot(tHat)
	_, ra, vtWant := ascentAim(c, ap.TargetAltM)
	acc := thrust / mass
	grav := mu/(r*r) - vt*vt/r
	// The speed made, or on an escape path, with no orbit to cut on: no time to
	// go is left to fit a profile over, so steer the vertical speed itself.
	if el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, mu); !ap.Terminal && !ap.Rising && (vt > vtWant+ascentSpeedDead || el.E >= 1) {
		ap.Terminal, ap.Settle = true, w.Clock.SimTime.Add(ascentSettle)
	}
	rp, _, _ := ascentAim(c, ap.TargetAltM)
	if ap.Terminal {
		rp, _, vtWant = ascentTerminalAim(c, ap.TargetAltM)
		el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, mu)
		ap.Over = el.E >= 1 || el.A*(1+el.E) > ra
		ap.Settled = !w.Clock.SimTime.Before(ap.Settle)
		ascentTerminal(c, rp, vtWant, acc, grav)
		return
	}

	endSin := clampF((mu/(rp*rp)-vtWant*vtWant/rp)/acc, -1, 1)
	cosAvg := math.Max((math.Cos(ap.PitchRad)+math.Sqrt(1-endSin*endSin))/2, 0.3)
	dvGo := math.Max(vtWant-vt, 0) / cosAvg
	T := math.Max(w.ascentTimeToGo(c, dvGo), 1)

	if T > ascentFreezeSec || ap.TGo == 0 {
		fit := math.Max(T, ascentFreezeSec)
		ap.A, ap.B = ascentLinear(rp-r-vr*fit, -vr, fit)
	} else {
		ap.A += ap.B * math.Max(ap.TGo-T, 0)
	}
	ap.TGo = T
	maxP := ascentMaxPitchSin
	if ap.Kicked {
		maxP = ascentClimbPitchSin
	}
	sinP := clampF((ap.A+grav)/acc, ascentMinPitchSin, maxP)
	if ap.Air && w.ascentAirOver(c) {
		ap.Air = false
	}
	if ap.Air {
		sinP = ascentProgramPitch(c, w.Clock.BaseStep.Seconds()*w.EffectiveWarp()/2)
	}
	cosP := math.Sqrt(1 - sinP*sinP)

	fit := math.Max(T, ascentFreezeSec)
	y, vy := OrbitState(c).R.Dot(ap.Normal), OrbitState(c).V.Dot(ap.Normal)
	ay, _ := ascentLinear(-y-vy*fit, -vy, fit)
	maxY := ascentMaxYawSin
	if ap.Air {
		maxY = ascentAirYawSin
	}
	sinY := clampF(ay/(acc*cosP), -maxY, maxY)

	ap.PitchRad = math.Asin(sinP)
	ap.Dir = up.Scale(sinP).Add(tHat.Scale(cosP * math.Sqrt(1-sinY*sinY))).Add(nHat.Scale(cosP * sinY)).Unit()
	ap.Dir = ascentAlongAir(c, ap.Dir)
	if ap.Rising && ap.Air { // through air: straight up until clear of the pad
		ap.Dir = up
	} else if ap.Rising {
		if ap.RiseUntil.IsZero() && !c.Landed {
			ap.RiseUntil = w.Clock.SimTime.Add(ascentRise)
		}
		if ap.RiseUntil.IsZero() || w.Clock.SimTime.Before(ap.RiseUntil) {
			ap.Dir = up
		} else {
			ap.Rising = false
		}
	}
}

// ascentMayLight reports whether the autopilot may leave the bottom n stages of
// a stack behind and fly on: never the payload, never the stage it is taking to
// orbit (decision 5). The next engine must be a launcher's (booster, sustainer
// or transfer tier), or a lander's ascent stage over its descent stage (both can
// soft-land). A VAB composition has no tier: its engine must be 10 kN or more.
func ascentMayLight(stages []spacecraft.Stage, n int) bool {
	if len(stages) == 0 || stages[0].Thrust <= 0 || n >= len(stages) {
		return false
	}
	next := stages[n+spacecraft.LitStageIdx(stages[n:])]
	switch {
	case next.Thrust <= 0:
		return false
	case stages[0].CanSoftLand && next.CanSoftLand:
		return true
	}
	switch spacecraft.StageTier(next.Name) {
	case "payload", "tug":
		return false
	case "":
		return next.Thrust >= ascentMinThrustN
	}
	return true
}

// ascentSpent reports whether c's bottom stage has cut (dry, or at its landing
// reserve) and the autopilot may drop it: what `space` would drop, if anything.
func ascentSpent(c *spacecraft.Spacecraft) bool {
	if len(c.Stages) == 0 || c.Stages[0].FuelMass > 0 {
		return false
	}
	n, err := stagePressRefusal(c)
	return err == nil && ascentMayLight(c.Stages, n)
}

// ascentStage drops c's spent stage and lights the next, watched or not.
func (w *World) ascentStage(c *spacecraft.Spacecraft) {
	if !ascentSpent(c) {
		return
	}
	idx := slices.Index(w.Crafts, c)
	dropped := c.Stages[0].Name
	if _, _, err := w.StageActive(idx); err != nil {
		return // no signal: the dry checks below say what it got
	}
	left := "stages"
	if len(c.Stages) == 1 {
		left = "stage"
	}
	w.queueRaiseEvent(c, "dropped %s, %d %s left", dropped, len(c.Stages), left)
	c.DryOrder = false
	// lit here, not by StartManualBurn: that is the pilot's key and would call off their rendezvous warp
	if c.Ascent.Flying() && c.ManualBurn == nil && c.ActiveStageFuel() > 0 && c.Thrust > 0 {
		c.ManualBurn = &ManualBurn{StartTime: w.Clock.SimTime}
	}
}

// tickAscent runs one tick of c's ascent, called for every vessel.
func (w *World) tickAscent(c *spacecraft.Spacecraft) {
	ap := c.Ascent
	if ap == nil {
		return
	}
	if c.Landed && !ap.Rising || c.Crashed || c.Primary.ID != ap.PrimaryID {
		c.Ascent = nil
		return
	}
	for n := 0; n != len(c.Stages); { // staging is by engine cut, in every phase; two sets can cut at once
		n = len(c.Stages)
		w.ascentStage(c)
	}
	switch {
	case ap.Cut:
		w.ascentFirstCutoff(c)
	case ap.Coast:
		w.tickAscentCoast(c)
	case c.ActiveBurn != nil: // a planted burn takes the vessel, and nothing stays lit behind it
		c.ManualBurn, c.Ascent = nil, nil
		w.queueRaiseEvent(c, "ascent off, planted burn")
	case c.ActiveStageFuel() <= 0 || c.Thrust <= 0:
		w.ascentDepleted(c)
	case c.ManualBurn == nil: // the engine was taken (RCS mode, a cut)
		c.Ascent = nil
	default:
		w.ascentSteer(c)
	}
}

func (w *World) ascentDepleted(c *spacecraft.Spacecraft) {
	w.queueRaiseEvent(c, "propellant depleted  %s", apsidesText(c))
	c.Ascent = nil
}

// ascentFirstCutoff is the first of the two burns done: flash it, and unless
// the orbit is round already, plant the finishing burn at the high point (the C
// path) and coast to it.
func (w *World) ascentFirstCutoff(c *spacecraft.Spacecraft) {
	ap := c.Ascent
	ap.Cut, ap.Coast = false, true
	w.queueRaiseEvent(c, "cutoff  %s", apsidesText(c))
	el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, c.Primary.GravitationalParameter())
	if el.E < 1 && el.Apoapsis()-el.Periapsis() <= ascentRoundM {
		c.Ascent = nil
		return
	}
	if c.ActiveStageFuel() <= 0 || c.Thrust <= 0 {
		w.ascentDepleted(c)
		return
	}
	var err error
	w.asVessel(c, func() { _, err = w.PlanCircularizeAtApoapsis() })
	for _, n := range c.Nodes {
		if err == nil && n.AdvisoryKey == AdvisoryKeyCircularize {
			ap.NodeID, ap.Period = n.ID, n.EndPeriodSec
			return
		}
	}
	c.Ascent = nil // nothing planted (no signal, no high point to burn at)
}

// tickAscentCoast waits for the finishing burn and watches it to its end.
func (w *World) tickAscentCoast(c *spacecraft.Spacecraft) {
	ap := c.Ascent
	for _, n := range c.Nodes {
		if n.ID == ap.NodeID {
			return // still to come
		}
	}
	ours := c.ActiveBurn != nil && c.ActiveBurn.EndPeriodSec == ap.Period
	switch {
	case ours && c.ActiveStageFuel() <= 0: // and ascentStage could not drop it
		w.stopFiringBurn(c)
		w.ascentDepleted(c)
	case ours:
		ap.Burning = true
	case ap.Burning: // it has ended
		w.queueRaiseEvent(c, "cutoff  %s", apsidesText(c))
		c.AttitudeMode = spacecraft.BurnPrograde
		c.Ascent = nil
	default: // deleted or replaced by the pilot, or another burn is firing
		c.Ascent = nil
	}
}

// dropFinishingBurn removes the autopilot's own planted or firing burn.
func (w *World) dropFinishingBurn(c *spacecraft.Spacecraft) {
	ap := c.Ascent
	for i, n := range c.Nodes {
		if n.ID == ap.NodeID {
			c.Nodes = append(c.Nodes[:i], c.Nodes[i+1:]...)
			return
		}
	}
	if ap.Burning && c.ActiveBurn != nil {
		w.stopFiringBurn(c)
	}
}

// AscentHoldLabel is the GUIDANCE hold: phase of c's ascent.
func AscentHoldLabel(c *spacecraft.Spacecraft) string {
	if c.Ascent.Coast && c.ActiveBurn == nil {
		return "Ascent coast"
	}
	if c.Ascent.Rising {
		return "Ascent rise"
	}
	if c.Ascent.Air {
		return "Ascent pitch"
	}
	return "Ascent insertion"
}

// apsidesText is an orbit as "200 x 403 km": low point, then high point.
func apsidesText(c *spacecraft.Spacecraft) string {
	el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, c.Primary.GravitationalParameter())
	r := c.Primary.RadiusMeters()
	if el.E >= 1 || el.A <= 0 {
		return fmt.Sprintf("%.0f x escape", (el.A*(1-el.E)-r)/1000)
	}
	return fmt.Sprintf("%.0f x %.0f km", (el.A*(1-el.E)-r)/1000, (el.A*(1+el.E)-r)/1000)
}

// AscentStatus is one line of the ASCENT notice: an ascent on a vessel the
// pilot is not flying.
type AscentStatus struct {
	Name                               string
	TargetAltM, AltM, SpeedMps, TGoSec float64
	PeM, ApM                           float64
	Rising, Air                        bool
}

// AscentStatuses lists the ascents flying on other vessels.
func (w *World) AscentStatuses() []AscentStatus {
	var out []AscentStatus
	active := w.ActiveCraft()
	for _, c := range w.Crafts {
		if c == nil || c == active || !c.Ascent.Flying() { // decision 8: gone at first cutoff
			continue
		}
		el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, c.Primary.GravitationalParameter())
		r := c.Primary.RadiusMeters()
		out = append(out, AscentStatus{
			Name: c.Name, TargetAltM: c.Ascent.TargetAltM, AltM: c.Altitude(), SpeedMps: c.State.V.Norm(),
			TGoSec: c.Ascent.TGo, Rising: c.Ascent.Rising, Air: c.Ascent.Air, PeM: el.A*(1-el.E) - r, ApM: el.A*(1+el.E) - r,
		})
	}
	return out
}
