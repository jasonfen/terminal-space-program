// Package sim — the descent half of the surface view (issue #348 §3,
// ADR 0043). Pure forecasts the launch/surface screen renders: where
// the current trajectory meets the ground (PredictImpact), whether a
// full-throttle stop burn started now would arrest it in time
// (PredictPoweredStop), and the latest moment that burn can still start
// (PredictBurnAt) — DescentCorridorFor bundles the cheap, gate-defining
// half of the block; the two powered forecasts are expensive enough
// (issue #377) that callers are expected to cache them (ADR 0017; see
// screens.LaunchView's descentStopCache).
//
// PredictImpact reuses the predictor's ONE propagator — predictStep,
// analytic Kepler where the arc is Kepler-eligible and drag-aware Verlet
// everywhere else — so the drawn descent arc agrees with the orbit map's
// dashed trajectory AND with the craft's actual flight. PredictPoweredStop
// / PredictBurnAt integrate with physics.StepRK4 instead (thrust is a
// non-conservative force Kepler propagation can't carry), but still
// through exactly one accel closure (poweredStopAccel) shared by every
// termination test inside them — the same #66 two-drift-sites rule this
// file has always followed, just a second single site rather than a
// second propagator layered on the first.
//
// PredictImpact is ballistic-from-now: it propagates the CURRENT state
// without assuming any future thrust, exactly like the orbit map's
// projected orbit. That is what makes the impact marker live under a
// burn — every tick the burn reshapes the state, and the next frame's
// forecast is taken from the reshaped state, so the marker slides along
// the ground as the player thrusts. PredictPoweredStop / PredictBurnAt
// are the deliberate exception: they DO model a hypothetical future
// burn (100% throttle, current stage only) because "can this still be
// stopped" is unanswerable without it.

package sim

import (
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

const (
	// DescentPredictHorizon is how far ahead the surface view looks for
	// ground contact. Past it the forecast reports "no impact" and the
	// corridor instruments stand down — a craft whose trajectory clears
	// the surface for the next 45 minutes is not on a descent, whatever
	// its instantaneous radial rate says (the routine case: an eccentric
	// parking orbit falling toward periapsis). One horizon for every
	// descent readout and decision (the deorbit planner, the autopilot cue
	// and auto-warp use it too), so a readout never blanks while G has a
	// target (fix L).
	DescentPredictHorizon = 45 * time.Minute

	// impactSubStepCap bounds the forecast's integrator sub-step in
	// seconds. predictMaxSubStep alone (period/100, capped at 120 s) is
	// far too coarse near the ground: an impacting arc is never
	// Kepler-eligible (canKeplerStepState rejects a sub-surface
	// periapsis), so every step is Verlet, and a 120 s Verlet step at
	// descent speeds walks kilometres between surface tests. 2 s keeps a
	// full-horizon forecast under ~1000 steps — cheap enough to redo
	// every frame, which is what "live under thrust" requires.
	impactSubStepCap = 2.0

	// impactMaxSubSteps caps total integrator work per forecast so a
	// degenerate state (tiny period → tiny sub-step) can't stall the
	// render loop. Hitting the cap coarsens dt rather than truncating
	// the horizon, so the forecast still spans DescentPredictHorizon.
	impactMaxSubSteps = 1024

	// impactPathSamples is the target number of points on the drawn arc.
	// The arc is inked as a dashed polyline (ClassPlanned), which
	// interpolates between points, so this only has to be dense enough
	// that the curve doesn't facet — not one point per pixel.
	impactPathSamples = 180

	// surfaceRefineIters / surfaceRefineEpsilon bisect the contact time
	// inside the sub-step that detected it, the same trick
	// refineCrossingTime uses on an SOI crossing. Without it the impact
	// point quantizes to wherever a 2 s step happened to land — tens to
	// hundreds of metres of marker jitter frame to frame.
	surfaceRefineIters   = 40
	surfaceRefineEpsilon = 1e-3
)

// ImpactPrediction is the ballistic-from-now ground-contact forecast:
// where the current trajectory meets the primary's surface, when, and
// how fast. Positions are PRIMARY-RELATIVE (body at the origin), the
// same frame the surface view's canvas draws in and the same frame
// craft.State.R lives in.
type ImpactPrediction struct {
	// Point is the contact position, projected exactly onto the
	// primary's mean radius so the marker lands on the drawn ground
	// line rather than a metre under it.
	Point orbital.Vec3
	// Path is the sampled trajectory from the craft's current position
	// (Path[0]) to Point (the last element) — the raw material for the
	// dashed arc to ground.
	Path []orbital.Vec3
	// GroundPath / GroundPoint are Path / Point as the GROUND will see them:
	// each sample turned back about the spin axis by the body's rotation over
	// its elapsed time, so they sit on today's ground (flag, pad, coast) where
	// the vessel will actually meet it. Path / Point stay inertial for the
	// physics callers; only the surface view draws these.
	GroundPath  []orbital.Vec3
	GroundPoint orbital.Vec3
	// TimeToImpact is the flight time from now to contact.
	TimeToImpact time.Duration
	// SpeedMps is the SURFACE-relative speed at contact (v − ω×r via
	// physics.AirRelativeVelocity — the same quantity the surface-arrival
	// classifier and the chute gate measure), not the inertial speed.
	SpeedMps float64
}

// PredictImpact forward-propagates the craft's current state until it
// meets the primary's surface, returning ok=false when the trajectory
// clears the ground for the whole horizon (or the inputs are
// degenerate). Thrust is deliberately NOT modelled: the forecast answers
// "where do I land if I stop flying now", which is the question a
// descent instrument exists to answer, and it re-derives from the live
// state every frame so an active burn visibly walks the answer.
func PredictImpact(c *spacecraft.Spacecraft, horizon time.Duration) (ImpactPrediction, bool) {
	fc, setupOK := forwardBallisticPath(c, horizon)
	if !setupOK || !fc.ImpactFound {
		return ImpactPrediction{}, false
	}
	return ImpactPrediction{
		Point:        fc.Impact,
		Path:         fc.Path,
		GroundPath:   fc.GroundPath,
		GroundPoint:  fc.GroundImpact,
		TimeToImpact: fc.TimeToImpact,
		SpeedMps:     fc.SpeedMps,
	}, true
}

// ballisticForecast is forwardBallisticPath's result: the sampled path
// plus, when the horizon actually finds one, ground contact. Shared by
// PredictImpact (descent, ADR 0043 §3 first half) and PredictAscentPath
// (ascent, §3 second half / issue #348, internal/sim/ascent.go) — see
// forwardBallisticPath's doc comment for why the loop itself lives in
// exactly one place.
type ballisticForecast struct {
	Path         []orbital.Vec3
	Impact       orbital.Vec3
	ImpactFound  bool
	TimeToImpact time.Duration
	SpeedMps     float64
	// GroundPath / GroundImpact: Path / Impact in the body-fixed frame of now
	// (see ImpactPrediction.GroundPath).
	GroundPath   []orbital.Vec3
	GroundImpact orbital.Vec3

	// samples parallels Path at the same cadence but carries the full
	// (state, elapsed-seconds) pair rather than just the plotted
	// position — PredictBurnAt's candidate start states (issue #377 §2).
	// Unexported: PredictImpact never surfaces it, and nothing outside
	// this file needs a burn-at candidate that isn't already resolved
	// into a BurnAtCue. Reusing forwardBallisticPath's own walk means
	// the "latest start" search costs zero extra propagation over what
	// the dashed arc already computes — only extra bookkeeping.
	samples []ballisticSample
}

// ballisticSample is one point on a ballistic-coast forecast, keeping
// the full state (not just position) plus how far into the forecast it
// sits. PredictBurnAt bisects over a slice of these instead of
// re-propagating (issue #377 §2).
type ballisticSample struct {
	state      physics.StateVector
	elapsedSec float64
}

// forwardBallisticPath is the one forward-propagation loop behind both
// the descent and ascent halves of the surface view (ADR 0043 §3 / issue
// #348): it walks the craft's current state forward via predictStep —
// the repo's single propagator — until either ground contact or the
// horizon runs out, and returns the full sampled path either way.
// PredictImpact discards the path when no contact is found inside the
// horizon; PredictAscentPath needs exactly that path (a climbing vessel,
// or one that has already reached a stable-enough orbit, is the common
// case where no contact is ever found) — this is what makes both
// instrument sets agree on where this trajectory goes, instead of a
// second propagator drifting apart from this one (the #66 lesson
// documented at the top of this file).
//
// setupOK is false only for the degenerate-input cases PredictImpact has
// always refused: a nil craft, missing primary radius/mu, a non-positive
// horizon, or a craft state already at/under the surface.
func forwardBallisticPath(c *spacecraft.Spacecraft, horizon time.Duration) (ballisticForecast, bool) {
	return forwardBallisticPathSampled(c, horizon, false)
}

// forwardBallisticPathSampled is forwardBallisticPath with the sample cadence
// a choice: dense samples every sub-step instead of every steps/impactPathSamples
// (about 18 s over the 20 min horizon). A one-burn landing's whole fall is
// shorter than that interval, so the coarse cadence left it one sample and no
// cue (ADR 0069 slice 5); false is the historical cadence, bit for bit.
func forwardBallisticPathSampled(c *spacecraft.Spacecraft, horizon time.Duration, dense bool) (ballisticForecast, bool) {
	if c == nil {
		return ballisticForecast{}, false
	}
	primary := c.Primary
	radius := primary.RadiusMeters()
	mu := primary.GravitationalParameter()
	total := horizon.Seconds()
	if radius <= 0 || mu <= 0 || total <= 0 {
		return ballisticForecast{}, false
	}
	// #1176: the path is the center of mass's; the engine end, hull below it
	// on an upright vessel, meets the ground. What is drawn is the engine end.
	state := OrbitState(c)
	hull := comHeight(c)
	contact := radius + hull
	drawn := func(r orbital.Vec3) orbital.Vec3 { return r.Sub(r.Unit().Scale(hull)) }
	if r := state.R.Norm(); r <= contact || math.IsNaN(r) {
		return ballisticForecast{}, false
	}
	bc := c.EffectiveBallisticCoefficient()
	// a chute worked to the light (ADR 0069 decision 8): bare drag until the
	// canopy opens at ChuteOpenAltM, the canopy's below it
	pathBC := func(st physics.StateVector) float64 { return bc }
	if c.WorksChute() {
		bare := c.BareBallisticCoefficient()
		pathBC = func(st physics.StateVector) float64 {
			if st.R.Norm()-radius <= ChuteOpenAltM {
				return spacecraft.ChuteDeployedBC
			}
			return bare
		}
	}

	dt := predictMaxSubStep(orbitalPeriod(state, mu))
	if dt > impactSubStepCap {
		dt = impactSubStepCap
	}
	steps := int(math.Ceil(total / dt))
	if steps > impactMaxSubSteps {
		steps = impactMaxSubSteps
		dt = total / float64(steps)
	}
	if steps < 1 {
		return ballisticForecast{}, false
	}
	sampleEvery := steps / impactPathSamples
	if sampleEvery < 1 || dense {
		sampleEvery = 1
	}

	path := make([]orbital.Vec3, 0, impactPathSamples+2)
	path = append(path, drawn(state.R))
	ground := append(make([]orbital.Vec3, 0, impactPathSamples+2), drawn(state.R))
	samples := make([]ballisticSample, 0, impactPathSamples+2)
	samples = append(samples, ballisticSample{state: state, elapsedSec: 0})
	elapsed, weight := 0.0, 0.0
	air := primary.Atmosphere != nil
	for i := 0; (!air && i < steps) || (air && elapsed < total && i < impactMaxAirSubSteps); i++ {
		pre := state
		h := dt
		if air {
			h = airSubStep(state, dt, primary)
		}
		stepBC := pathBC(pre)
		tau, mid, ok := 0.0, pre, false
		if c.WorksChute() && air {
			tau, mid, ok = chuteOpeningWithin(pre, h, radius, func(s physics.StateVector, d float64) physics.StateVector {
				return predictStep(s, mu, d, primary, stepBC)
			})
		}
		if ok { // the canopy opens where the path crosses ChuteOpenAltM
			state = predictStep(mid, mu, h-tau, primary, spacecraft.ChuteDeployedBC)
		} else {
			state = predictStep(state, mu, h, primary, stepBC)
		}
		if state.R.Norm() < contact {
			hit, tau := refineSurfaceCrossing(pre, mu, h, primary, stepBC, contact)
			if dense && (elapsed > samples[len(samples)-1].elapsedSec || len(samples) < 2) { // a fall inside its first step still has a start to light from
				// the last state above the ground: a fall shorter than one cadence still has a cue to search
				samples = append(samples, ballisticSample{state: pre, elapsedSec: elapsed})
			}
			elapsed += tau
			point := hit.R
			if n := point.Norm(); n > 0 {
				point = point.Scale(radius / n)
			}
			path = append(path, point)
			gp := unspin(point, primary, elapsed)
			return ballisticForecast{
				Path:         path,
				GroundPath:   append(ground, gp),
				GroundImpact: gp,
				Impact:       point,
				ImpactFound:  true,
				TimeToImpact: time.Duration(elapsed * float64(time.Second)),
				SpeedMps:     physics.AirRelativeVelocity(hit.R, hit.V, primary).Norm(),
				samples:      samples,
			}, true
		}
		elapsed += h
		// weight counts steps in units of dt, so a run of full steps samples
		// exactly every sampleEvery-th one (airless: bit for bit as before) and
		// the short steps inside the air do not multiply the samples.
		weight += h / dt
		if weight >= float64(sampleEvery) {
			weight -= float64(sampleEvery)
			path = append(path, drawn(state.R))
			ground = append(ground, unspin(drawn(state.R), primary, elapsed))
			samples = append(samples, ballisticSample{state: state, elapsedSec: elapsed})
		}
	}
	return ballisticForecast{Path: path, GroundPath: ground, samples: samples}, true
}

// unspin turns an inertial primary-relative position back by the body's
// rotation over elapsed seconds: where today's ground must be for that point to
// be over it at elapsed. A body with no spin returns p unchanged.
func unspin(p orbital.Vec3, b bodies.CelestialBody, elapsedSec float64) orbital.Vec3 {
	om := render.BodySpinOmegaWorld(b)
	mag := math.Sqrt(om.X*om.X + om.Y*om.Y + om.Z*om.Z)
	if mag == 0 || elapsedSec == 0 {
		return p
	}
	axis := orbital.Vec3{X: om.X / mag, Y: om.Y / mag, Z: om.Z / mag}
	return orbital.Rotate(p, axis, -mag*elapsedSec)
}

// impactMaxAirSubSteps bounds the forecast's walk on a body with air, where the
// steps inside the atmosphere are short and the count is the time asked for
// rather than steps.
const impactMaxAirSubSteps = 20000

// airSubStep is the forecast's sub-step from state on a body with air: the
// live integrator's own step (atmosphereMaxStepSec) once the vessel is inside
// the atmosphere or one coarse step from it. A coarse Verlet step through the
// air walked the stop point 1.4 km on a Mars entry (ADR 0069 slice 1).
func airSubStep(state physics.StateVector, dt float64, primary bodies.CelestialBody) float64 {
	if dt <= atmosphereMaxStepSec {
		return dt
	}
	if state.R.Norm()-primary.RadiusMeters()-primary.Atmosphere.CutoffAltitude < state.V.Norm()*dt {
		return atmosphereMaxStepSec
	}
	return dt
}

// refineSurfaceCrossing bisects surface contact inside (0, dt]: pre is
// the state at the start of the detecting sub-step (known above the
// surface) and propagating it by dt is known to land below. Returns the
// state at the earliest detected contact and the offset tau ∈ (0, dt]
// that produced it. Each probe re-integrates from pre by the trial
// offset — one propagator call, never a partial re-walk — so the refined
// state is on the same curve the sub-step loop drew.
func refineSurfaceCrossing(pre physics.StateVector, mu, dt float64, primary bodies.CelestialBody, bc, radius float64) (physics.StateVector, float64) {
	lo, hi := 0.0, dt
	state := predictStep(pre, mu, hi, primary, bc)
	for i := 0; i < surfaceRefineIters && hi-lo > surfaceRefineEpsilon; i++ {
		mid := (lo + hi) / 2
		s := predictStep(pre, mu, mid, primary, bc)
		if s.R.Norm() < radius {
			hi, state = mid, s
		} else {
			lo = mid
		}
	}
	return state, hi
}

// MarginState is the burn-margin alarm ladder. The surface view renders
// it as a label AND a colour swap on the MARGIN row, never as a subtle
// shade alone — a silent state reads as broken.
type MarginState int

const (
	// MarginNone means the margin is undefined for this state (not
	// descending, on the ground, no mass). Rendered as an em dash.
	MarginNone MarginState = iota
	// MarginOK: comfortably more stopping capability than needed.
	MarginOK
	// MarginTight: enough to stop, but with little to spare — the
	// suicide-burn window is closing.
	MarginTight
	// MarginInsufficient: the stack CANNOT null this descent rate in the
	// altitude left. The alarm state.
	MarginInsufficient
)

// MarginLimiter names which of the two capabilities binds the margin:
// the thrust available to decelerate, or the propellant left to spend on
// it. Reported so the alarm says what to fix, not just that something is
// wrong.
type MarginLimiter int

const (
	LimitNone MarginLimiter = iota
	LimitThrust
	LimitFuel
	// LimitLanding (#465): the stage can halt but could not then descend
	// the margin it stops with.
	LimitLanding
)

func (l MarginLimiter) String() string {
	switch l {
	case LimitThrust:
		return "thrust"
	case LimitFuel:
		return "fuel"
	case LimitLanding:
		return "landing"
	}
	return ""
}

// BurnMargin answers the descent question "can the remaining thrust kill
// this velocity in the altitude left", as a ratio of capability to
// requirement (≥ 1 means yes). DeriveMarginState fills it from the
// integrated stop burn (PredictPoweredStop, issue #377); Limiter says
// which capability, thrust or propellant, bound the Ratio.
type BurnMargin struct {
	Ratio        float64
	State        MarginState
	Limiter      MarginLimiter
	NetAccelMps2 float64 // F/m − g_local, the deceleration actually available
	ReqAccelMps2 float64 // v²/2h, the deceleration the stop requires
	ReqDVMps     float64 // the stop burn's Δv cost (+Inf when it can't be flown)
	AvailDVMps   float64 // the stack's remaining Δv
}

// stdGravityMps2 is standard gravity, used to convert Isp (seconds) to
// exhaust velocity / mass-flow (Isp·g0). Duplicated locally rather than
// imported from spacecraft — planner/finiteburn.go's stdGravity const
// does the same, for the same reason (sim already imports spacecraft for
// the *spacecraft.Spacecraft type, but the constant itself isn't
// exported, and duplicating one float64 beats exporting it just for
// this).
const stdGravityMps2 = 9.80665

// PoweredStopOutcome names which of PredictPoweredStop's termination
// conditions the integration actually hit (issue #377 §1) — reported
// instead of just a pass/fail so the corridor's alarm can say what
// stopped the stop, not only that it didn't happen.
type PoweredStopOutcome int

const (
	// StopUndetermined is the zero value: PredictPoweredStop refused
	// (ok=false, the step cap was hit before any of the three real
	// outcomes below resolved) — "don't know", not "can't".
	StopUndetermined PoweredStopOutcome = iota
	// StopStopped: surface-relative speed reached ~0 before the ground.
	// MarginM is the altitude left, ≥ 0.
	StopStopped
	// StopCrashed: r crossed the surface before speed reached ~0.
	// ImpactSpeedMps is the surface-relative speed at that crossing;
	// MarginM is the altitude at which speed FINALLY would have reached
	// ~0 had the ground not been there (found by letting the same
	// integration run on past the crossing — no second propagator, no
	// hand-derived correction, just not stopping early) — so it comes
	// out ≤ 0, reading as "short by |MarginM|" rather than a negative
	// altitude (issue #377 §3).
	StopCrashed
	// StopFuelLimited: the current (bottom, firing) stage's propellant
	// ran out before either of the above. No auto-staging inside the
	// forecast (issue #377 §1) — a stop that needs a decouple is
	// reported as fuel-limited, not silently solved by staging for the
	// pilot. MarginM is the altitude AT the instant fuel ran out
	// (informational — "still this far up when the tank ran dry"), not
	// a stopping-distance shortfall the way StopCrashed's is.
	StopFuelLimited
)

func (o PoweredStopOutcome) String() string {
	switch o {
	case StopStopped:
		return "stopped"
	case StopCrashed:
		return "crashed"
	case StopFuelLimited:
		return "fuel-limited"
	}
	return "undetermined"
}

// PoweredStopPrediction is PredictPoweredStop's result: what happened
// when the current (or a candidate future) state was integrated forward
// under a full-throttle, surface-relative-retrograde stop burn.
type PoweredStopPrediction struct {
	Outcome PoweredStopOutcome
	// MarginM is signed altitude, metres: positive means the stop
	// completed with that much altitude still in hand (StopStopped);
	// non-positive means it didn't (StopCrashed — read as "short by
	// |MarginM|", never as a negative altitude, per issue #377 §3).
	// StopFuelLimited's MarginM is the altitude at the exhaustion
	// instant instead (see StopFuelLimited's doc).
	MarginM float64
	// ImpactSpeedMps is the surface-relative speed at the ground
	// crossing. Zero unless Outcome == StopCrashed.
	ImpactSpeedMps float64
	// ElapsedSec is the flight time from the integration's start to
	// termination.
	ElapsedSec float64
	// StopR is the primary-relative position where a StopStopped brake ended
	// (ADR 0066 decision 21: the stop point a deorbit burn aims at). Zero
	// for every other outcome.
	StopR orbital.Vec3
	// DVUsedMps is the Δv the rocket-equation accounting actually spent
	// reaching termination (bounded by the stage's available Δv).
	DVUsedMps float64
	// FuelLeftKg is the stage propellant the integration has left at termination.
	FuelLeftKg float64

	// LandApplies (#465, G5 Q3): the landing cost below is meaningful. True
	// for a StopStopped outcome over an airless primary (a stop that ends
	// in a hover and a drop; with an atmosphere drag does part of that
	// work and the figure would over-warn, so it stays off).
	LandApplies bool
	// LandDVMps is the Δv this stage needs to descend MarginM from rest at
	// the post-stop mass: free-fall speed sqrt(2·g·h) times a/(a−g) for
	// the suicide burn that kills it (a = thrust/post-stop mass).
	// +Inf when a <= g (the stage cannot out-thrust gravity there).
	LandDVMps float64
	// StageDVMps is the lit stage's rocket-equation Δv when the forecast
	// started; StageDVAfterStopMps what is left once the stop is done.
	StageDVMps          float64
	StageDVAfterStopMps float64
}

// stopSubStepSeconds is PredictPoweredStop's RK4 sub-step. Finer than
// forwardBallisticPath's impactSubStepCap (2 s): the accel closure here
// captures mass/fuel at the START of each outer step and holds it fixed
// across the step (the same per-step-snapshot trick
// planner.SimulateFiniteBurn uses), so the step needs to be short enough
// that a stage's mass doesn't change much within one — 1 s keeps that
// error well under the modelling error everywhere else in this forecast.
const stopSubStepSeconds = 1.0

// stopMaxSubSteps bounds PredictPoweredStop's total integrator work, the
// same discipline impactMaxSubSteps applies to the ballistic forecast:
// hitting the cap coarsens dt (spreading it across `horizon`) rather than
// silently truncating the search, and if that's still not enough the
// forecast refuses (ok=false) instead of guessing. A 1.6 km/s stop is
// ~800 s of flight at a typical lander's TWR (issue #377) — 2048 steps at
// 1 s each covers that many times over before the horizon-driven
// coarsening even engages.
const stopMaxSubSteps = 2048

// stopSpeedFloorMps is PredictPoweredStop's "stopped" tolerance. Exactly
// zero is a target the discrete integrator will straddle rather than
// land on, and it's also the direction singularity for the retrograde
// thrust closure (a zero-length vRel has no direction to burn along) —
// this is small enough to read as "stopped" against the speeds this
// forecast deals in (hundreds to low thousands of m/s) while staying
// comfortably clear of that singularity.
const stopSpeedFloorMps = 0.5

// stopAdaptiveShrinkFrac / stopAdaptiveMinDt bound the adaptive step
// shrink documented at its call site in the integration loop: a step
// removes at most this fraction of the current speed (at the craft's
// unthrottled accel ceiling), and never shrinks the step below
// stopAdaptiveMinDt seconds — without a floor, a craft sitting exactly
// on the singularity (vRel == 0, no direction to burn along, aAvail
// effectively infinite relative to a zero speedPre) would compute a
// zero-length step and stall the loop instead of burning through steps
// toward the sub-count cap.
const (
	stopAdaptiveShrinkFrac = 0.5
	stopAdaptiveMinDt      = 0.01
)

// stopStepSizeSeconds picks one outer-loop sub-step for
// predictPoweredStopFrom's integration: no larger than dt, capped
// further so a step never outruns the current stage's remaining fuel
// (fuelTimeLeftSec = fuelKg/mdot — mass bookkeeping already clamps
// `burned` to what's left regardless, but a step WIDER than that would
// still integrate full thrust, via poweredStopAccel, for longer than the
// tank can actually sustain it: an impulse the mass side never paid
// for), and, near the stop-speed floor, capped again so a step can't
// remove more than stopAdaptiveShrinkFrac of the current speed (see
// stopAdaptiveShrinkFrac's doc).
//
// The adaptive cap has its own floor, stopAdaptiveMinDt, so it can't
// shrink to zero and stall the loop at the vRel==0 singularity — but
// that floor must never be allowed to WIDEN the step back out past the
// fuel cap. A prior version applied the floor unconditionally
// (`stepDt = capDt` after raising capDt to the floor), so a step already
// shortened to a few ms by an almost-exhausted tank could get stretched
// back out to stopAdaptiveMinDt — up to 5x longer than the tank
// sustains at the sizes involved. Numerically small (stopAdaptiveMinDt
// is 10 ms) but wrong in kind, and the kind of wrong that stops being
// negligible if the floor is ever raised. The `< stepDt` re-check below
// is what keeps the floor-raise from ever widening the step past
// whatever cap (dt or the fuel cap) was already in force.
func stopStepSizeSeconds(dt, fuelTimeLeftSec, speedPre, aAvail float64) float64 {
	stepDt := dt
	if fuelTimeLeftSec < stepDt {
		stepDt = fuelTimeLeftSec
	}
	if speedPre > 0 && aAvail > 0 {
		if capDt := stopAdaptiveShrinkFrac * speedPre / aAvail; capDt < stepDt {
			if capDt < stopAdaptiveMinDt {
				capDt = stopAdaptiveMinDt
			}
			if capDt < stepDt {
				stepDt = capDt
			}
		}
	}
	return stepDt
}

// poweredStopAccel is the ONE accel closure behind every termination
// test inside PredictPoweredStop / PredictBurnAt (this file's own #66
// rule, restated for the powered half): two-body gravity, drag exactly
// as forwardBallisticPath applies it, plus thrust along surface-relative
// retrograde at full magnitude thrustN/massKg (zero once thrustN or
// massKg is non-positive — no fuel, no thrust). Surface-relative, not
// inertial (issue #377 §1): the goal is zero speed OVER THE GROUND, so
// this uses physics.AirRelativeVelocity, matching descentKinematics.
func poweredStopAccel(r, v orbital.Vec3, mu float64, primary bodies.CelestialBody, bc, thrustN, massKg, pitchUp float64, trim *stopTrim) orbital.Vec3 {
	accel := physics.Accel(r, mu).Add(physics.DragAccel(r, v, primary, bc))
	if thrustN <= 0 || massKg <= 0 {
		return accel
	}
	vRel := physics.AirRelativeVelocity(r, v, primary)
	n := vRel.Norm()
	if n == 0 {
		return accel
	}
	dir := vRel.Scale(-1 / n)
	if pitchUp != 0 {
		// the landing autopilot's pitch-up (ADR 0067): the thrust leans from
		// retrograde toward local up by pitchUp radians, in their plane
		up := r.Unit()
		if perp := up.Sub(dir.Scale(up.Dot(dir))); perp.Norm() > 1e-12 {
			dir = dir.Scale(math.Cos(pitchUp)).Add(perp.Unit().Scale(math.Sin(pitchUp)))
		}
	}
	if trim != nil {
		dir = spacecraft.ApplyTrims(dir, r, trim.spin, trim.pitchRad, trim.headingRad).Unit()
	}
	return accel.Add(dir.Scale(thrustN / massKg))
}

// stopTrim is the pilot's lean on the q nose hold folded into the stop forecast
// (ADR 0067 P33): the same ApplyTrims the nose takes, so miss: reads the trimmed
// brake. nil is no trim.
type stopTrim struct {
	pitchRad, headingRad float64
	spin                 orbital.Vec3
}

// landingStopTrim is c's trims when they steer the forecast: the q hold is
// engaged without the autopilot owning the nose and a trim is set.
func landingStopTrim(c *spacecraft.Spacecraft) *stopTrim {
	ap := c.Landing
	if ap == nil || !ap.Engaged || ap.Owns() || (c.PitchTrim == 0 && c.HeadingTrim == 0) {
		return nil
	}
	axis := render.BodyRotationAxisWorld(c.Primary)
	return &stopTrim{c.PitchTrim, c.HeadingTrim, orbital.Vec3{X: axis.X, Y: axis.Y, Z: axis.Z}}
}

// bisectPoweredCrossing refines exactly when, within (0, dt], a powered
// sub-step first satisfies `hit` — the same bisection trick
// refineSurfaceCrossing uses on the ballistic forecast, adapted to an
// arbitrary predicate so PredictPoweredStop can share it between the
// ground-crossing test and the stop-speed test. pre is the state at the
// start of the detecting step (known NOT to satisfy hit); propagating it
// by dt is known TO satisfy hit. Every probe re-integrates from pre by a
// trial offset via the SAME accelFn the outer loop used for this step —
// one propagator, never a partial re-walk.
func bisectPoweredCrossing(pre physics.StateVector, dt float64, accelFn func(r, v orbital.Vec3, t float64) orbital.Vec3, hit func(physics.StateVector) bool) (physics.StateVector, float64) {
	lo, hi := 0.0, dt
	state := physics.StepRK4(pre, hi, accelFn, 0)
	for i := 0; i < surfaceRefineIters && hi-lo > surfaceRefineEpsilon; i++ {
		mid := (lo + hi) / 2
		s := physics.StepRK4(pre, mid, accelFn, 0)
		if hit(s) {
			hi, state = mid, s
		} else {
			lo = mid
		}
	}
	return state, hi
}

// PredictPoweredStop integrates a reserve-throttle (1 - BrakeReserveFrac), current-stage-only,
// surface-relative-retrograde stop burn forward from the craft's CURRENT
// state (issue #377 §1) — physics.StepRK4 through poweredStopAccel, the
// planner.SimulateFiniteBurn precedent for iterating a powered burn as a
// forecast, applied here to "when do I stop" instead of "hit this target
// apoapsis". ok=false only on the same degenerate inputs
// forwardBallisticPath has always refused, or on the step-cap refusal
// (StopUndetermined) documented on that constant.
func PredictPoweredStop(c *spacecraft.Spacecraft, horizon time.Duration) (PoweredStopPrediction, bool) {
	if c == nil {
		return PoweredStopPrediction{}, false
	}
	return predictPoweredStopFrom(OrbitState(c), c, horizon)
}

// predictPoweredStopFrom is PredictPoweredStop generalised to an
// arbitrary starting state so PredictBurnAt can ask "if I start the stop
// burn from THIS point on the ballistic coast instead of right now, does
// it still work" without a second implementation.
func predictPoweredStopFrom(state physics.StateVector, c *spacecraft.Spacecraft, horizon time.Duration) (PoweredStopPrediction, bool) {
	return predictPoweredStopFromAt(state, c, horizon, brakeThrottle(c))
}

// predictPoweredStopFromAt is predictPoweredStopFrom braking at a fraction of
// full thrust (ADR 0066 decision 21 brakes at 90 %, so the pilot has throttle
// authority left over). throttle 1 is the historical full-throttle stop.
func predictPoweredStopFromAt(state physics.StateVector, c *spacecraft.Spacecraft, horizon time.Duration, throttle float64) (PoweredStopPrediction, bool) {
	return predictPoweredStopFromAtPitch(state, c, horizon, throttle, 0)
}

// predictPoweredStopFromAtPitch is predictPoweredStopFromAt with the thrust
// leaned pitchUp radians from retrograde toward local up: the landing
// autopilot's second knob beside the throttle (ADR 0067). 0 is the plain stop.
func predictPoweredStopFromAtPitch(state physics.StateVector, c *spacecraft.Spacecraft, horizon time.Duration, throttle, pitchUp float64) (PoweredStopPrediction, bool) {
	return predictPoweredStopTraced(state, c, horizon, throttle, pitchUp, nil, nil)
}

// stopSample is one point of the powered stop's path: the inertial position
// and the seconds since the integration began.
type stopSample struct {
	R orbital.Vec3
	T float64
}

// predictPoweredStopTraced is predictPoweredStopFromAtPitch that also appends
// the integrator's path to trace when it is non-nil (the landing view draws
// it, ADR 0067 decision 8). A nil trace is the plain forecast, bit for bit.
func predictPoweredStopTraced(state physics.StateVector, c *spacecraft.Spacecraft, horizon time.Duration, throttle, pitchUp float64, trim *stopTrim, trace *[]stopSample) (PoweredStopPrediction, bool) {
	if c == nil {
		return PoweredStopPrediction{}, false
	}
	primary := c.Primary
	radius := primary.RadiusMeters()
	mu := primary.GravitationalParameter()
	total := horizon.Seconds()
	if radius <= 0 || mu <= 0 || total <= 0 {
		return PoweredStopPrediction{}, false
	}
	// #1176: state is the center of mass; radius from here on is where it
	// stands when the engine end is on the ground, so margins read the engine
	// end's height. Positions handed back are the engine end's.
	hull := comHeight(c)
	radius += hull
	drawn := func(r orbital.Vec3) orbital.Vec3 { return r.Sub(r.Unit().Scale(hull)) }
	if r := state.R.Norm(); r <= radius || math.IsNaN(r) {
		return PoweredStopPrediction{}, false
	}
	bc := c.EffectiveBallisticCoefficient()
	if c.WorksChute() {
		bc = c.BareBallisticCoefficient() // the autopilot cuts the chute at the light
	}
	thrustFull := c.Thrust * throttle
	ispSec := c.Isp
	massKg := c.TotalMass()
	fuelKg := c.ActiveStageFuel()
	if massKg <= 0 {
		return PoweredStopPrediction{}, false
	}
	// No engine, no Isp, or the firing stage is already dry: the stop
	// can't even begin. Fuel-limited from the first instant, current
	// altitude reported as "where that happened" (issue #377 §1).
	if thrustFull <= 0 || ispSec <= 0 || fuelKg <= 0 {
		return PoweredStopPrediction{
			Outcome: StopFuelLimited,
			MarginM: state.R.Norm() - radius,
		}, true
	}
	mdot := thrustFull / (ispSec * stdGravityMps2)
	startMassKg, startFuelKg := massKg, fuelKg
	// ADR 0070: mass flow is fixed, thrust follows the air the burn is in.
	// Read the engine at each step's altitude, so a stop that ends at the
	// ground is forecast with the ground's thrust, not the vacuum's.
	engine := c.EngineCurve()

	dt := stopSubStepSeconds
	steps := int(math.Ceil(total / dt))
	if steps > stopMaxSubSteps {
		steps = stopMaxSubSteps
		dt = total / float64(steps)
	}
	if steps < 1 {
		return PoweredStopPrediction{}, false
	}

	var crossedGround bool
	var impactSpeed float64
	elapsed := 0.0
	dvUsed := 0.0
	if trace != nil {
		*trace = append(*trace, stopSample{drawn(state.R), 0})
	}

	for i := 0; i < steps; i++ {
		if tAt, _ := engine(physics.PressureRatio(primary, state.R.Norm()-radius)); tAt > 0 {
			thrustFull = tAt * throttle
		}
		speedPre := physics.AirRelativeVelocity(state.R, state.V, primary).Norm()
		aAvail := thrustFull / massKg
		stepDt := stopStepSizeSeconds(dt, fuelKg/mdot, speedPre, aAvail)
		massSnap := massKg
		accelFn := func(r, v orbital.Vec3, _ float64) orbital.Vec3 {
			return poweredStopAccel(r, v, mu, primary, bc, thrustFull, massSnap, pitchUp, trim)
		}
		pre := state
		state = physics.StepRK4(state, stepDt, accelFn, 0)
		elapsed += stepDt
		burned := mdot * stepDt
		if burned > fuelKg {
			burned = fuelKg
		}
		fuelKg -= burned
		massKg -= burned
		dvUsed += (thrustFull / massSnap) * stepDt
		if trace != nil {
			*trace = append(*trace, stopSample{drawn(state.R), elapsed})
		}

		if !crossedGround && state.R.Norm() < radius {
			crossedGround = true
			hit, _ := bisectPoweredCrossing(pre, stepDt, accelFn, func(s physics.StateVector) bool {
				return s.R.Norm() < radius
			})
			impactSpeed = physics.AirRelativeVelocity(hit.R, hit.V, primary).Norm()
		}

		vRel := physics.AirRelativeVelocity(state.R, state.V, primary)
		if vRel.Norm() <= stopSpeedFloorMps {
			stopState, tau := bisectPoweredCrossing(pre, stepDt, accelFn, func(s physics.StateVector) bool {
				return physics.AirRelativeVelocity(s.R, s.V, primary).Norm() <= stopSpeedFloorMps
			})
			outcome := StopStopped
			if crossedGround {
				outcome = StopCrashed
			}
			res := PoweredStopPrediction{
				Outcome:        outcome,
				MarginM:        stopState.R.Norm() - radius,
				ImpactSpeedMps: impactSpeed,
				StopR:          drawn(stopState.R),
				ElapsedSec:     elapsed - stepDt + tau,
				DVUsedMps:      dvUsed,
				FuelLeftKg:     fuelKg,
			}
			if outcome == StopStopped && primary.Atmosphere == nil {
				res.LandApplies = true
				g := mu / (stopState.R.Norm() * stopState.R.Norm())
				res.LandDVMps = landDVMps(g, res.MarginM, thrustFull/massKg)
				res.StageDVMps = ispSec * stdGravityMps2 * math.Log(startMassKg/(startMassKg-startFuelKg))
				if fuelKg > 0 {
					res.StageDVAfterStopMps = ispSec * stdGravityMps2 * math.Log(massKg/(massKg-fuelKg))
				}
			}
			return res, true
		}

		if fuelKg <= 1e-9 {
			outcome := StopFuelLimited
			if crossedGround {
				// Ground already breached — that already dominates the
				// verdict. What we can no longer do, having spent every
				// last kilogram, is keep searching for the natural
				// (below-ground) zero-speed point StopCrashed's MarginM
				// documents; best effort is wherever the integration
				// stands at this instant.
				outcome = StopCrashed
			}
			return PoweredStopPrediction{
				Outcome:        outcome,
				MarginM:        state.R.Norm() - radius,
				ImpactSpeedMps: impactSpeed,
				ElapsedSec:     elapsed,
				DVUsedMps:      dvUsed,
			}, true
		}
	}
	return PoweredStopPrediction{}, false
}

// BurnAtCue is the "burn at" row (issue #377 §2): the latest point on
// the current ballistic coast from which starting a PredictPoweredStop
// burn still lands with non-negative margin — the standard suicide-burn
// boundary. AltitudeM / InSec describe that point.
type BurnAtCue struct {
	AltitudeM float64
	InSec     float64
	// State is the coast state at the cue (the stop-point forecast starts
	// there; ADR 0066 decision 21).
	State physics.StateVector
}

// burnAtRefineIters bounds PredictBurnAt's continuous refinement once
// the coarse sample-index bisection has bracketed the crossing between
// two adjacent forwardBallisticPath samples. Each iteration LERPs a
// candidate state between the bracket's two ALREADY-COMPUTED samples —
// "use those samples as candidate start states instead of
// re-propagating" (issue #377 §2) — and spends one more
// predictPoweredStopFrom call testing it.
const burnAtRefineIters = deorbitRefineIters // the HUD cue must agree with the N plan's light (ADR 0067 S1)

// lerpBallisticSample linearly interpolates between two adjacent
// ballistic samples. Not a re-propagation: over one sample interval
// (a small fraction of the coast, per forwardBallisticPath's sampling)
// the ballistic R/V curve is close enough to straight that a lerp is a
// good candidate state to test, and PredictBurnAt's bisection only ever
// needs a candidate to TEST — the final answer's precision comes from
// how many bisection rounds ran, not from this interpolation being
// exact.
func lerpBallisticSample(a, b ballisticSample, frac float64) ballisticSample {
	return ballisticSample{
		state: physics.StateVector{
			R: a.state.R.Add(b.state.R.Sub(a.state.R).Scale(frac)),
			V: a.state.V.Add(b.state.V.Sub(a.state.V).Scale(frac)),
			M: a.state.M,
		},
		elapsedSec: a.elapsedSec + (b.elapsedSec-a.elapsedSec)*frac,
	}
}

// PredictBurnAt finds the latest safe stop-burn start on the craft's
// current ballistic coast (issue #377 §2). Stop margin is monotone in
// start time (start later, stop lower), so this bisects rather than
// scanning: forwardBallisticPath already samples the whole coast to draw
// the dashed arc, and those samples are the candidate start states here
// too — no second propagator, no re-walking the coast from scratch.
//
// ok=false when there is no future safe start to cue: either the coast
// never finds ground contact within horizon (forwardBallisticPath itself
// refuses), or the CURRENT instant is already unsafe — the corridor's own
// Margin.State (CAN'T STOP) already carries that alarm, and a "burn at:
// Xs ago" row would only muddy it.
func PredictBurnAt(c *spacecraft.Spacecraft, horizon time.Duration) (BurnAtCue, bool) {
	cue, _, ok := burnAtCue(c, horizon, brakeThrottle(c), burnAtRefineIters)
	return cue, ok
}

// PredictPoweredStopAtCue is the stop forecast of the brake lit at cue, the
// latest safe light: what ADR 0069 decision 3 has stop: read while that cue is
// still ahead on a body with air, where lit-now can read can't-stop for a
// whole entry coast that a later light stops.
func PredictPoweredStopAtCue(c *spacecraft.Spacecraft, cue BurnAtCue, horizon time.Duration) (PoweredStopPrediction, bool) {
	if c == nil {
		return PoweredStopPrediction{}, false
	}
	return predictPoweredStopFrom(cue.State, c, horizon-time.Duration(cue.InSec*float64(time.Second)))
}

// burnAtCue is PredictBurnAt for a brake at a fraction of full thrust, with a
// caller-chosen number of refinement rounds (the deorbit solver wants the cue
// to a fraction of a second; the HUD cue is happy with three). impactFound
// says whether the coast met the ground inside the horizon: without it the
// cue is only "the end of the sample", not a descent.
func burnAtCue(c *spacecraft.Spacecraft, horizon time.Duration, throttle float64, refineIters int) (cue BurnAtCue, impactFound, ok bool) {
	if c == nil {
		return BurnAtCue{}, false, false
	}
	fc, setupOK := forwardBallisticPathSampled(c, horizon, oneBurn(c))
	if !setupOK || len(fc.samples) < 2 {
		return BurnAtCue{}, false, false
	}
	impactFound = fc.ImpactFound
	radius := c.Primary.RadiusMeters() + comHeight(c) // the cue's altitude is the engine end's

	safeAt := func(s ballisticSample) bool {
		remaining := horizon - time.Duration(s.elapsedSec*float64(time.Second))
		if remaining <= 0 {
			return false
		}
		pred, ok := predictPoweredStopFromAt(s.state, c, remaining, throttle)
		return ok && pred.Outcome == StopStopped && pred.MarginM >= 0
	}

	loIdx, hiIdx := 0, len(fc.samples)-1
	air := c.Primary.Atmosphere != nil && impactFound
	safe0 := safeAt(fc.samples[0])
	// An airless body: earlier is always safer, so a light at the top of the
	// coast that cannot stop means nothing later can.
	if !safe0 && !air {
		return BurnAtCue{}, impactFound, false
	}
	if safeAt(fc.samples[hiIdx]) {
		// Even the very end of the sampled coast is still stoppable (a
		// shallow / slow descent) — best effort: the latest candidate we
		// actually have.
		last := fc.samples[hiIdx]
		return BurnAtCue{AltitudeM: last.state.R.Norm() - radius, InSec: last.elapsedSec, State: last.state}, impactFound, true
	}
	if air {
		// With air, later is safer (the air does the braking), but a weak brake
		// (three engines) runs dry in the thick middle of the coast, so the safe
		// set is not contiguous and a bisection from a safe first sample can
		// converge on the fuel-limited edge 100+ km up. The light is the LAST safe
		// sample (ADR 0069 decision 2, ADR 0071).
		for loIdx = hiIdx - 1; loIdx > 0 && !safeAt(fc.samples[loIdx]); loIdx-- {
		}
		if loIdx == 0 && !safe0 {
			return BurnAtCue{}, impactFound, false
		}
	} else {
		for hiIdx-loIdx > 1 {
			mid := (loIdx + hiIdx) / 2
			if safeAt(fc.samples[mid]) {
				loIdx = mid
			} else {
				hiIdx = mid
			}
		}
	}
	hiIdx = loIdx + 1

	lo, hi := fc.samples[loIdx], fc.samples[hiIdx]
	loFrac, hiFrac := 0.0, 1.0
	// The cue quantum is bracket/2^iters; at the burn's ~1.6 km/s a coarse one
	// steps the stop point tens of metres (miss: jumped 85 m), so refine until
	// it is under CueQuantumS, never fewer rounds than the caller asked for.
	if span := hi.elapsedSec - lo.elapsedSec; span > CueQuantumS {
		if n := int(math.Ceil(math.Log2(span / CueQuantumS))); n > refineIters {
			refineIters = n
		}
	}
	for i := 0; i < refineIters; i++ {
		mid := (loFrac + hiFrac) / 2
		if safeAt(lerpBallisticSample(lo, hi, mid)) {
			loFrac = mid
		} else {
			hiFrac = mid
		}
	}
	best := lerpBallisticSample(lo, hi, loFrac)
	return BurnAtCue{AltitudeM: best.state.R.Norm() - radius, InSec: best.elapsedSec, State: best.state}, impactFound, true
}

// marginTightAltitudeFrac is the fraction of CURRENT altitude below
// which a StopStopped margin still reads TIGHT rather than OK — issue
// #377 §4's suggested "~10% of current altitude".
const marginTightAltitudeFrac = 0.10

// landTightSpareFrac: a StopStopped margin whose landing would leave under
// this fraction of the stage's starting Δv reads TIGHT (G5 Q3, "~10%").
const landTightSpareFrac = 0.10

// burnAtImminentSec is how soon the "burn at" cue can be before a
// StopStopped margin promotes to TIGHT on that grounds alone — issue
// #377 §4's "or the start cue is inside a few seconds".
const burnAtImminentSec = 5.0

// DeriveMarginState maps a PredictPoweredStop result (plus, when
// available, the PredictBurnAt cue) onto the OK / TIGHT / CAN'T STOP
// alarm ladder the surface view's arc colour and alarm
// (screens/launch.go) key off (issue #377 §4). Pure and cheap — no
// integration here, so callers can call this every frame straight off a
// CACHED Stop/BurnAt pair without re-triggering the expensive forecasts.
//
//   - StopUndetermined (stopOK false): the integration couldn't resolve
//     within its step budget. Read as CAN'T STOP, not "unknown" — an
//     instrument that flatters the pilot on "I don't know" is worse than
//     none (BurnMargin's own doc comment makes the same call for its
//     degenerate case).
//   - StopCrashed / StopFuelLimited: CAN'T STOP from THIS stage, full
//     stop. Limiter names which one bound it — thrust (ran into the
//     ground before killing the speed) or fuel (ran dry first) — the
//     terminal condition the integration actually hit, better evidence
//     than a two-ratio comparison ever was.
//   - StopStopped: OK, unless the margin is thin (< ~10% of current
//     altitude) or the latest safe start is only seconds away, either of
//     which promotes to TIGHT.
func DeriveMarginState(stop PoweredStopPrediction, stopOK bool, currentAltitudeM float64, burnAt BurnAtCue, hasBurnAt bool) BurnMargin {
	if !stopOK {
		return BurnMargin{State: MarginInsufficient, Limiter: LimitThrust}
	}
	switch stop.Outcome {
	case StopCrashed:
		return BurnMargin{State: MarginInsufficient, Limiter: LimitThrust, ReqDVMps: stop.DVUsedMps}
	case StopFuelLimited:
		return BurnMargin{State: MarginInsufficient, Limiter: LimitFuel, ReqDVMps: stop.DVUsedMps}
	case StopStopped:
		tight := hasBurnAt && burnAt.InSec >= 0 && burnAt.InSec < burnAtImminentSec
		if currentAltitudeM > 0 && stop.MarginM < currentAltitudeM*marginTightAltitudeFrac {
			tight = true
		}
		// #465 (G5 Q3): green means this stage can LAND you, not merely halt
		// you. After the stop the vessel hangs at MarginM; descending that
		// costs LandDVMps at the post-stop mass. Red if the stage could not
		// arrive; TIGHT if it would arrive with under landTightSpareFrac of
		// the Δv it started the forecast with.
		if stop.LandApplies {
			spare := stop.StageDVAfterStopMps - stop.LandDVMps
			if spare < 0 || math.IsInf(stop.LandDVMps, 1) {
				return BurnMargin{State: MarginInsufficient, Limiter: LimitLanding, ReqDVMps: stop.DVUsedMps}
			}
			if spare < landTightSpareFrac*stop.StageDVMps {
				tight = true
			}
		}
		state := MarginOK
		if tight {
			state = MarginTight
		}
		return BurnMargin{State: state, Limiter: LimitNone, ReqDVMps: stop.DVUsedMps}
	}
	return BurnMargin{State: MarginNone}
}

// descentRateFloorMps is the surface-relative descent rate below which
// the corridor stands down. Above zero so a craft parked on a pad, or
// one the pilot has already brought to a hover, doesn't flicker the
// instruments on numerical dust.
const descentRateFloorMps = 0.1

// DescentCorridor is the surface view's descent instrument block:
// altitude, descent rate, time to impact, plus the impact forecast the
// arc and the ground marker are drawn from.
//
// HorizontalRateMps / FlightPathAngleDeg are the two readings the older
// airless-body DESCENT chip carried that the corridor's own four numbers
// don't imply. They live here so the surface view can show ONE block
// during a descent instead of two that disagree about sign conventions —
// the corridor says `descent: 40 m/s` where DESCENT said `v_vert: -40.0
// m/s`, and having both on screen at once was the duplication this
// resolves. FlightPathAngleDeg / HasFPA still render as their own `fpa`
// row alongside `burn at` / `stop margin` — issue #377's pinned mock
// sketched only the two new rows, not the whole block, so dropping
// `fpa` was read too literally the first time round.
//
// Stop / StopOK and BurnAt / HasBurnAt are DescentCorridorFor's OWN
// fields but are NOT populated by it — they are the expensive half
// (PredictPoweredStop / PredictBurnAt, issue #377) that callers are
// expected to cache (ADR 0017) and merge in themselves. See
// screens.LaunchView's descentStopCache / cachedDescentStop: it calls
// DescentCorridorFor for the cheap gate + numbers, then separately (and
// cached) fills these two fields plus Margin before handing the struct to
// the renderer. Margin is still String()able / colour-drivable exactly as
// before (MarginState / MarginLimiter survive unchanged) — only ITS
// source changed, from the old frozen-scalar estimate to
// DeriveMarginState reading the integrated Stop/BurnAt result.
type DescentCorridor struct {
	AltitudeM      float64
	DescentRateMps float64 // surface-relative, positive = falling
	// HorizontalRateMps is the surface-relative speed ACROSS the ground —
	// the component the descent rate says nothing about, and the one that
	// decides a touchdown from a smear when the vertical rate is already
	// nulled.
	HorizontalRateMps float64
	// FlightPathAngleDeg is the surface-relative velocity's angle out of
	// the local horizontal: 0 = flying level, −90 = straight down.
	// HasFPA is false below the speed floor where the angle is numerical
	// dust rather than a heading.
	FlightPathAngleDeg float64
	HasFPA             bool
	Impact             ImpactPrediction

	// Stop / StopOK: PredictPoweredStop's result for the CURRENT state —
	// not populated by DescentCorridorFor (see the type doc). StopOK
	// false means the integration hit its step cap without resolving
	// (refused, not a definite answer).
	Stop   PoweredStopPrediction
	StopOK bool
	// BurnAt / HasBurnAt: PredictBurnAt's "latest safe start" cue — not
	// populated by DescentCorridorFor (see the type doc). HasBurnAt is
	// false both when no future start is safe (already past the point of
	// no return — StopOK's own Margin.State already carries that alarm)
	// and, by convention, once the burn is under way (issue #377: "burn
	// at hides once the burn is under way").
	BurnAt    BurnAtCue
	HasBurnAt bool
	Margin    BurnMargin
}

// fpaSpeedFloorMps is the surface-relative speed below which the flight
// path angle stops meaning anything — at a metre per second of total
// motion the ratio of two near-zero components is noise, not a heading.
// Carried over verbatim from the DESCENT chip's own threshold so the
// folded rows read identically to the ones they replace.
const fpaSpeedFloorMps = 1.0

// DescentCorridorFor builds the CHEAP half of the corridor for a craft,
// or reports ok=false when the craft isn't in a descent worth
// instrumenting. The gate is deliberately the FORECAST, not the phase:
// instruments appear exactly when the current trajectory reaches the
// ground inside the horizon while the craft is falling. That keeps them
// off an ascent (climbing, so no descent rate) and off a stable parking
// orbit (falling toward periapsis, but never reaching the surface), with
// no separate phase predicate to drift out of step with the picture on
// the canvas.
//
// This does NOT compute Stop / BurnAt / Margin (issue #377): those need
// PredictPoweredStop and PredictBurnAt, each up to ~1000 RK4 sub-steps
// (and the burn-at search multiplies that ~8-10x), so running them here
// would make this function exactly the kind of per-frame cost ADR 0017 /
// #363 exist to keep off the render path. Callers that need the full
// block (screens.LaunchView) call this for the cheap gate + numbers, then
// separately — and CACHED — call PredictPoweredStop / PredictBurnAt /
// DeriveMarginState and merge the result in. Callers that only need the
// gate (the `descending` bool alone, e.g. NAVIGATION's title alarm gate)
// pay nothing extra at all: the returned Stop/BurnAt/Margin fields are
// simply left zero-valued.
func DescentCorridorFor(c *spacecraft.Spacecraft, horizon time.Duration) (DescentCorridor, bool) {
	k, ok := descentKinematics(c)
	if !ok {
		return DescentCorridor{}, false
	}
	impact, ok := PredictImpact(c, horizon)
	if !ok {
		return DescentCorridor{}, false
	}
	return DescentCorridor{
		AltitudeM:          k.altM,
		DescentRateMps:     k.descentRate,
		HorizontalRateMps:  k.horizRate,
		FlightPathAngleDeg: k.fpaDeg,
		HasFPA:             k.hasFPA,
		Impact:             impact,
	}, true
}

// descentKinematics is DescentCorridorFor's CHEAP half: everything
// derivable from the craft's current state alone, with no forward
// propagation. Split out so callers that only need "is this thing
// falling?" — the DESCENDING hint's crossing state machine — can ask
// without paying for an impact forecast they'd throw away. ok=false on
// exactly the states DescentCorridorFor has always refused before it
// reaches PredictImpact.
type descentKinematicsResult struct {
	altM        float64
	descentRate float64
	horizRate   float64
	fpaDeg      float64
	hasFPA      bool
	gLocal      float64
}

func descentKinematics(c *spacecraft.Spacecraft) (descentKinematicsResult, bool) {
	if c == nil || c.Landed || c.Crashed {
		return descentKinematicsResult{}, false
	}
	mu := c.Primary.GravitationalParameter()
	if mu <= 0 || c.Primary.RadiusMeters() <= 0 {
		return descentKinematicsResult{}, false
	}
	rNorm := c.State.R.Norm()
	alt := c.Altitude()
	if rNorm <= 0 || alt <= 0 {
		return descentKinematicsResult{}, false
	}
	rHat := c.State.R.Scale(1 / rNorm)
	vRel := physics.AirRelativeVelocity(c.State.R, c.State.V, c.Primary)
	vVert := vRel.Dot(rHat)
	descentRate := -vVert
	if !(descentRate >= descentRateFloorMps) {
		return descentKinematicsResult{}, false
	}
	horiz := vRel.Sub(rHat.Scale(vVert)).Norm()
	res := descentKinematicsResult{
		altM:        alt,
		descentRate: descentRate,
		horizRate:   horiz,
		gLocal:      mu / (rNorm * rNorm),
	}
	if vRel.Norm() > fpaSpeedFloorMps {
		res.fpaDeg = math.Atan2(vVert, horiz) * 180 / math.Pi
		res.hasFPA = true
	}
	return res, true
}

// LitStageName is the name of the stage the stop forecast judges: the
// bottom, firing stage (#465, G5 Q2: the margin names whose tank it is).
// "stage" when the craft has none or it is unnamed.
func LitStageName(c *spacecraft.Spacecraft) string {
	if c == nil || len(c.Stages) == 0 || c.Stages[0].Name == "" {
		return "stage"
	}
	return c.Stages[0].Name
}

// NextFuelStageName is the first stage ABOVE the lit one that still holds
// propellant, the way out of a dry lit stage ("Descent dry, Ascent
// aboard"). ok is false when nothing above has fuel. The forecast never
// stages for the pilot; this only names what a stage press would light.
func NextFuelStageName(c *spacecraft.Spacecraft) (string, bool) {
	if c == nil {
		return "", false
	}
	for i := 1; i < len(c.Stages); i++ {
		if c.Stages[i].FuelMass > 0 && c.Stages[i].Thrust > 0 {
			if c.Stages[i].Name == "" {
				return "stage", true
			}
			return c.Stages[i].Name, true
		}
	}
	return "", false
}

// landDVMps is the Δv of a constant-thrust suicide burn from rest at height h
// under gravity g with engine acceleration a: free-fall to v0^2 = 2gh(a-g)/a,
// then burn for v0/(a-g), costing a*v0/(a-g) = sqrt(2gh) * sqrt(a/(a-g)).
// +Inf when the engine cannot out-thrust gravity.
func landDVMps(g, h, a float64) float64 {
	if a <= g {
		return math.Inf(1)
	}
	return math.Sqrt(2*g*h) * math.Sqrt(a/(a-g))
}

// oneBurnFuelLeft is the propellant a one-burn landing law (apOneBurn) leaves at
// the ground when it lights from start and pulls onto aim (the point the plan
// puts on the site). The law itself is flown: thrust = gravity's share up plus
// the deceleration that spends the path exactly, capped at the landing throttle,
// plus the sideways pull. The constant-throttle brake the stop point uses stops
// in the fewest seconds; the law eases off as the fall slows, pays a long tail at
// about 1 g and a pull of up to 25 degrees off retro, which cost the 1-2 t the
// brake forecast never saw. ok=false when the tank runs dry before the ground.
func oneBurnFuelLeft(start physics.StateVector, c *spacecraft.Spacecraft, aim orbital.Vec3) (left float64, ok bool) {
	_, _, left, ok = oneBurnRun(start, c, &aim)
	return left, ok
}

func oneBurnRun(start physics.StateVector, c *spacecraft.Spacecraft, aim *orbital.Vec3) (contact orbital.Vec3, elapsed, left float64, ok bool) {
	primary := c.Primary
	hull := comHeight(c) // #1176: start is the center of mass
	radius, mu := primary.RadiusMeters()+hull, primary.GravitationalParameter()
	bc := c.EffectiveBallisticCoefficient()
	if c.WorksChute() {
		bc = c.BareBallisticCoefficient()
	}
	engine := c.EngineCurve()
	tVac, iVac := engine(0)
	if radius <= 0 || tVac <= 0 || iVac <= 0 {
		return orbital.Vec3{}, 0, 0, false
	}
	mdotFull := tVac / (iVac * stdGravityMps2)
	capThr := c.LandingThrottle()
	mass, fuel := c.TotalMass(), c.ActiveStageFuel()
	const dt = 0.25
	st := start
	for i := 0; i < 8000 && fuel > 0; i++ {
		alt := st.R.Norm() - radius
		if alt <= 0.05 {
			return st.R.Sub(st.R.Unit().Scale(hull)), float64(i) * dt, fuel, true
		}
		up := st.R.Unit()
		vRel := physics.AirRelativeVelocity(st.R, st.V, primary)
		v, vz := vRel.Norm(), vRel.Dot(up)
		g := mu / (st.R.Norm() * st.R.Norm())
		tAir, _ := engine(physics.PressureRatio(primary, alt))
		tv := up.Scale(g)
		tgo := 1.0
		if v > OneBurnContactMps && vz < 0 {
			s := alt * v / -vz
			tv = tv.Add(vRel.Scale(-1 / v).Scale((v*v - OneBurnContactMps*OneBurnContactMps) / (2 * s)))
			tgo = math.Max(s/((v+OneBurnContactMps)/2), 1)
		} else if vz > -OneBurnContactMps {
			tv = up.Scale(math.Max(g-OneBurnLetDownGain*(OneBurnContactMps+vz), 0))
		}
		lat := vRel.Sub(up.Scale(vz)).Scale(-3 / tgo)
		if aim != nil && tgo > 3 && fuel >= 1.5*tgo*mass*g/(iVac*stdGravityMps2) {
			e := aim.Unit().Scale(radius).Sub(st.R)
			lat = lat.Add(e.Sub(up.Scale(e.Dot(up))).Scale(6 / (tgo * tgo)))
		}
		if lim := tv.Norm() * math.Tan(apMaxTiltRad); lat.Norm() > lim {
			lat = lat.Unit().Scale(lim)
		}
		tv = tv.Add(lat)
		thr := 0.0
		if tAir > 0 {
			thr = math.Min(tv.Norm()*mass/tAir, capThr)
		}
		var dir orbital.Vec3
		if tv.Norm() > 0 {
			dir = tv.Unit()
		}
		m := mass
		accel := func(r, vel orbital.Vec3, _ float64) orbital.Vec3 {
			return physics.Accel(r, mu).Add(physics.DragAccel(r, vel, primary, bc)).Add(dir.Scale(thr * tAir / m))
		}
		st = physics.StepRK4(st, dt, accel, 0)
		burn := math.Min(thr*mdotFull*dt, fuel)
		fuel -= burn
		mass -= burn
	}
	return orbital.Vec3{}, 0, 0, false
}
