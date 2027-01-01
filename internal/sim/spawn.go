package sim

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

var errNoActiveCraftToCopy = errors.New("spawn: no active vessel to copy")

// DefaultOrbitAltitudeM is the altitude an orbit-placement SpawnSpec gets
// when AltitudeM is unset (<= 0). Exported so callers that need to predict
// SpawnCraft's effective altitude before calling it — the CLI's Orbit Band
// clamp report (ADR 0044 §5) — use the identical default rather than a
// second hand-copied 500e3.
const DefaultOrbitAltitudeM = 500e3

// surfaceSpawnPosVel computes the **primary-relative** position and
// velocity of a point on `primary`'s rotating surface at the given
// (lat, lon). Uses the renderer's body-fixed coordinate system —
// tilted spin axis, J2000 rotation epoch, per-body texture-offset —
// so a spawn at (28.6083°N, -80.604°E) actually lands on the
// rendered Earth's Florida point. v0.9.2+ (lined up to texture
// in the v0.9.2 fix-3 commit).
//
// Returned (R, V) plug straight into `Spacecraft.State` — the
// integrator's per-tick math adds the primary's heliocentric R/V
// itself when transforming to world coords. Don't put helio
// offsets in `c.State`.
//
// Surface co-rotation velocity uses the body's tilted spin
// angular-velocity vector ω = (2π/period)·n_hat — the same one
// `physics.AtmosphereOmega` returns post-v0.11.2 (ADR 0003) so the
// craft's spawn velocity, drag's atmospheric wind, and the landed
// integrator's per-tick R-rotation all agree to FP precision.
//
// Latitude in degrees north positive (clamped to [-90, 90] by the
// caller). Longitude in degrees east positive (real-Earth-style).
func surfaceSpawnPosVel(
	primary bodies.CelestialBody,
	latitudeDeg float64,
	longitudeDeg float64,
	simTime time.Time,
) (orbital.Vec3, orbital.Vec3) {
	radius := primary.RadiusMeters()
	dirRender := render.BodyFixedToWorld(primary, latitudeDeg, longitudeDeg, simTime)
	rRel := orbital.Vec3{
		X: radius * dirRender.X,
		Y: radius * dirRender.Y,
		Z: radius * dirRender.Z,
	}
	omegaRender := render.BodySpinOmegaWorld(primary)
	omega := orbital.Vec3{X: omegaRender.X, Y: omegaRender.Y, Z: omegaRender.Z}
	vRel := omega.Cross(rRel)
	return rRel, vRel
}

// SpawnSpec describes a craft to spawn. v0.8.2 ships these axes:
//   - LoadoutID:    propulsion archetype. Empty → round-robin via
//     nextLoadoutID().
//   - ParentBodyID: which body to orbit. Empty → active craft's
//     current primary.
//   - AltitudeM:    altitude above the parent's mean radius (m).
//     Zero → 500 km default.
//   - Retrograde:   spawn going retrograde rather than prograde.
//   - Alongside:    spawn within the docking gate of the active
//     craft, matching its velocity. Overrides
//     ParentBodyID + AltitudeM + Retrograde.
//     (v0.8.3+ — for docking testing.)
//
// Future patches may add inclination, a phase-angle offset, etc.
type SpawnSpec struct {
	LoadoutID    string
	ParentBodyID string
	AltitudeM    float64
	Retrograde   bool
	// Inclination (v0.17+) tilts the spawned circular orbit off the
	// parent's equator by this many degrees, measured in the body-
	// equatorial frame. Zero (the common case) spawns equatorial,
	// byte-identical to the pre-v0.17 placement. The orbit stays
	// circular; only the plane tilts (ascending node along body-frame
	// +X, the same node line as the default seed vessel, so equal
	// inclinations are coplanar; #566). Used by the --inclination CLI
	// flag and the spawn form's INCLINATION row.
	Inclination float64
	Alongside   bool

	// Preset (ADR 0065) places the vessel on an authored ellipse instead of
	// a circle: AltitudeM, Inclination and Retrograde are ignored, and the
	// vessel is slotted a fifth of a lap behind those already on it.
	Preset *OrbitPreset

	// DesignID (v0.24 / ADR 0029) names a saved VAB design to spawn. When
	// set it takes precedence over LoadoutID / CustomStages: SpawnCraft loads
	// the design from the app-managed store, resolves it against the live
	// catalog (composed parts aggregated, atomic refs resolved, decouple +
	// nose-payload plans carried), and builds the craft — so a design flies
	// identically to an equivalent catalog loadout. Placement is orthogonal.
	DesignID string

	// CustomStages (v0.10.1+) is a player-assembled stage list from
	// the spawn-form stack configurator, bottom-first (same
	// convention as Loadout.Stages). When non-empty it builds the
	// craft via spacecraft.NewFromStages and LoadoutID is ignored —
	// a custom stack has no catalog archetype. Empty (the common
	// case) → the LoadoutID path. Placement (orbit / launchpad /
	// alongside) is orthogonal and still applies.
	CustomStages []spacecraft.Stage

	// NosePayloadPlan (v0.14 / ADR 0011) is the top-release counterpart
	// to a Loadout's bottom-up DecouplePlan: a list of how many
	// contiguous TOP stages of CustomStages form a docked nose payload
	// (released by Undock, not Staging) rather than linear firing-core
	// stages. v0.14 honours a single entry — one nose payload, itself
	// possibly multi-stage (the Apollo LM = [Descent, Ascent]). When set
	// (and CustomStages is non-empty), SpawnCraft splits the stack at the
	// seam, builds the core and payload, and assembles them into a ready
	// docked composite — so a CSM+LM spawns already in the
	// post-transposition shape. Nil/empty ⇒ a plain linear custom craft.
	NosePayloadPlan []int

	// Launchpad (v0.9.2+): when true, spawn at altitude 0 on the
	// parent body's surface co-moving with the rotating ground at
	// `Latitude` / `LongitudeOffset` (degrees, north / east positive).
	// Velocity is ω × r (surface co-rotation), so a craft on the
	// pad sits stationary relative to the ground and feels the
	// ~465 m/s eastward boost at the equator from Earth's spin.
	// Overrides AltitudeM + Retrograde + Alongside; ParentBodyID
	// still selects which body's surface (default: active craft's
	// current primary).
	Launchpad bool
	// Latitude is the surface latitude in degrees north positive.
	// Sub-zero values pick southern hemisphere; |Latitude| > 90 is
	// clamped. v0.9.2+.
	Latitude float64
	// LongitudeOffset (v0.9.2+) is the surface longitude offset in
	// degrees east relative to the body's prime meridian at
	// simTime=0 — our pseudo-Greenwich convention. A value of
	// -80.604 places the pad at Cape Canaveral's Earth-relative
	// longitude. Without this offset the spawn longitude depends
	// only on sim time (the body's rotation phase), so consecutive
	// launches at different sim times spawn at different points.
	// With it, "Cape Canaveral" lands at Cape Canaveral regardless
	// of sim time. The Landed bypass continues to rotate the pad
	// with the body once spawned.
	LongitudeOffset float64

	// Recover (ADR 0069 decision 12) is the pad card's `recover:` choice per
	// stage, indexed like the vessel's stages; launchpad spawns only. Absent or
	// short means none for the stages it does not reach.
	Recover []RecoverPick
}

// DefaultLaunchpadLatitude is the spawn latitude the form uses when
// the player opens it without changing the field. v0.9.2+: pinned
// to LC-39A (Kennedy Space Center, the historical Saturn V launch
// pad) at 28.6083°N. Applied at the form layer, not in SpawnCraft,
// so API callers can explicitly spawn at the equator with
// Latitude=0.
const DefaultLaunchpadLatitude = 28.6083

// DefaultLaunchpadLongitudeEast is the spawn longitude offset (deg
// east of pseudo-Greenwich) for the form's default "Cape Canaveral"
// preset. -80.604° matches LC-39A's Earth-relative longitude.
// v0.9.2+.
const DefaultLaunchpadLongitudeEast = -80.604

// SpawnCraft adds a new craft to the slate using the given spec.
// The new craft is placed in a circular orbit at the requested
// altitude, 90° around the parent body from the active craft's
// position (or +Y if no offset is meaningful). After spawn the new
// craft becomes active. v0.8.2+.
func (w *World) SpawnCraft(spec SpawnSpec) (*spacecraft.Spacecraft, error) {
	c, err := w.spawnCraft(spec)
	if err != nil {
		return nil, err
	}
	// In orbit the engine has its vacuum figures now, not a tick later: a burn
	// planned while paused is sized on them (#1260). A pad vessel cannot plan
	// one and keeps the catalog figures until it ticks.
	if !c.Landed {
		c.SetAmbient(physics.PressureRatio(c.Primary, c.Altitude()))
	}
	return c, nil
}

func (w *World) spawnCraft(spec SpawnSpec) (*spacecraft.Spacecraft, error) {
	// The active craft is only required by the Alongside path (which
	// clones its state) and as the *default* parent body. Launchpad and
	// orbit-at-parent spawns place the craft from the spec alone, so
	// they must work from an empty slate — e.g. spawning a fresh vessel
	// after end-flight removed the last one. The nil guard therefore
	// lives on the Alongside branch, not up here.
	active := w.ActiveCraft()

	var c *spacecraft.Spacecraft
	if spec.DesignID != "" {
		// v0.24 / ADR 0029: spawn a saved VAB design. Resolve it against the
		// live catalog; an unknown or unresolvable design is a surfaced error
		// rather than a silent fallback.
		d, ok, _ := spacecraft.LoadDesign(spec.DesignID)
		if !ok {
			return nil, fmt.Errorf("spawn: design %q not found", spec.DesignID)
		}
		l, warns := d.Resolve()
		if len(l.Stages) == 0 {
			return nil, fmt.Errorf("spawn: design %q failed to resolve (%d warnings)", spec.DesignID, len(warns))
		}
		c = newDesignCraft(l)
	} else if len(spec.CustomStages) > 0 {
		// v0.10.1+: player-assembled stack from the configurator.
		// Ignores LoadoutID — a custom craft is not a catalog
		// archetype. NewFromStages returns nil only on an empty
		// slice, already excluded by the len() guard.
		//
		// v0.14 / ADR 0011: a NosePayloadPlan marks a contiguous TOP
		// group as a docked nose payload, so the stack spawns as an
		// assembled composite (core firing, payload Undock-able) rather
		// than a linear chain. A malformed plan falls back to linear.
		c = newCustomCraft(spec.CustomStages, spec.NosePayloadPlan)
	} else {
		id := spec.LoadoutID
		if id == "" {
			id = w.nextLoadoutID()
		}
		// v0.23 / ADR 0028 C3-3: a carrier loadout with a baked NosePayloadPlan
		// spawns as a deployable composite; an ordinary loadout stays linear.
		c = w.newCatalogCraft(id)
	}
	c.Name = w.nextCraftName(c.Name)

	if spec.Alongside {
		// Alongside clones the active craft's state + system, so it
		// genuinely needs one. (Other paths don't reach here.)
		if active == nil {
			return nil, errNoActiveCraftToCopy
		}
		// ADR 0053 "Settled here" item 5: the partner spawns port to port,
		// alongsidePortGapM ahead of the active vessel's nose and facing it,
		// co-orbiting: a straight, slow approach away from a dock. It used
		// to sit +25 m along world X, which was inside the old 50 m click (it
		// fused 0.6 s after `enter`) and, with hulls drawn at scale, could put
		// a tug inside the active vessel's own hull.
		const alongsidePortGapM = 25.0
		c.Primary = active.Primary
		// v0.16 / ADR 0015: an Alongside spawn clones the active Vessel's
		// state, so it inherits the *active* Vessel's System (not the
		// viewed one); view-follows-active then keeps them co-framed.
		c.SystemIdx = active.SystemIdx
		w.initCraftAttitude(active)
		axis := active.CurrentAttitudeDir.Unit()
		if axis.Norm() == 0 {
			axis = progradeUnit(active)
		}
		Recenter(active)
		// Port offsets from each vessel's engine end, along its own nose. A
		// port-less hull spawns the same way: the nose edge is where a port
		// would be, and it is still just a straight approach.
		noseEdge := func(st []spacecraft.Stage, seams []int) float64 {
			return StackLengthM(st, seams) - dockPortTipInsetM
		}
		c.CurrentAttitudeDir = axis.Scale(-1)
		// Hold that pointing: a SAS slew back to the default prograde would
		// swing the nose off the partner within seconds. Only when the active
		// vessel itself rides prograde (the usual orbital default); otherwise
		// the new vessel keeps whatever its own default is.
		if active.State.V.Norm() > 0 && axis.Dot(active.State.V.Unit()) > 0.996 {
			c.AttitudeMode = spacecraft.BurnRetrograde
		}
		// #795: rigid in the orbital frame, so the partner holds still in the
		// Proximity picture. Equal inertial velocity would drift it 2 to 5 m a
		// minute. The port rel speed then reads the gap times the orbit rate
		// (about 0.028 m/s at 25 m), which falls as the gap closes.
		end := active.EngineEnd().Add(axis.Scale(noseEdge(active.Stages, DockSeams(active)) + alongsidePortGapM + noseEdge(c.Stages, nil)))
		orbitRate := active.State.R.Cross(active.State.V).Scale(1 / active.State.R.Dot(active.State.R))
		c.State = physics.StateVector{V: active.State.V, M: c.TotalMass()}
		PlaceEngineEnd(c, end)
		c.State.V = active.State.V.Add(orbitRate.Cross(c.State.R.Sub(active.State.R)))
		w.stampCraftID(c) // stable identity before the craft enters the slate (ADR 0012)
		w.Crafts = append(w.Crafts, c)
		w.SetActiveCraftIdx(len(w.Crafts) - 1)
		w.StopManualBurn()
		w.focusNewCraft()
		w.initCraftAttitude(c)
		return c, nil
	}

	// Default parent is the active craft's primary; an explicit
	// ParentBodyID overrides. With an empty slate (no active craft) and
	// no/unknown parent id, fall back to the system primary so a
	// post-end-flight spawn still resolves a real body.
	var primary bodies.CelestialBody
	if active != nil {
		primary = active.Primary
	}
	if spec.ParentBodyID != "" {
		sys := w.System()
		if b := sys.FindBody(spec.ParentBodyID); b != nil {
			primary = *b
		}
	}
	if primary.ID == "" {
		if sys := w.System(); len(sys.Bodies) > 0 {
			primary = sys.Bodies[0]
		}
	}

	if spec.Launchpad {
		// v0.9.2+: surface spawn co-rotating with the primary's
		// ground. ω × r gives the eastward kick (~465 m/s at
		// Earth's equator). AltitudeM / Retrograde are ignored —
		// the launchpad path defines its own (R, V).
		//
		// Latitude is taken as-passed: zero is the equator, not a
		// sentinel. The form's default (DefaultLaunchpadLatitude =
		// 28.6083° KSC LC-39A) is applied at the form layer, so
		// API callers can spawn at the equator with Latitude=0
		// explicitly. LongitudeOffset places the pad at a fixed
		// Earth-relative longitude (degrees east of pseudo-Greenwich).
		latDeg := spec.Latitude
		if latDeg > 90 {
			latDeg = 90
		}
		if latDeg < -90 {
			latDeg = -90
		}
		rRel, vRel := surfaceSpawnPosVel(primary, latDeg, spec.LongitudeOffset, w.Clock.SimTime)
		c.Primary = primary
		// v0.16 / ADR 0015: bind the new Vessel to the viewed System.
		c.SystemIdx = w.SystemIdx
		c.State = physics.StateVector{
			R: rRel,
			V: vRel,
			M: c.TotalMass(),
		}
		// v0.9.2+: parked on the surface — the integrator bypasses
		// gravity / drag for Landed craft and recomputes R from
		// (LaunchLatDeg, LaunchLonDeg, simTime) each tick. Cleared
		// automatically when the engine ignites.
		c.Landed = true
		c.LaunchLatDeg = latDeg
		c.LaunchLonDeg = spec.LongitudeOffset
		c.HasLaunchSite = true // #611
		// v0.11.4+ (ADR 0004): mark this Landed-true vessel as on the
		// launchpad. The ViewLaunch auto-route handler gates on
		// `OnPad && Landed=false→true`, so a fresh launchpad spawn
		// fires the route but a post-flight soft-landed touchdown
		// (OnPad already cleared on liftoff) doesn't rip the player
		// into ViewLaunch mid-landing. Cleared in
		// StartManualBurn / planted-burn-fire alongside Landed.
		c.OnPad = true
		// v0.9.2.1+: default attitude is radial+ (vertical) so
		// pressing `b` on the pad ignites pointing up — the natural
		// "lift off" gesture. Playtest revealed that the default
		// AttitudeMode (BurnPrograde) at the surface points along
		// surface co-rotation velocity (~east, horizontal), which
		// would slide the craft along the ground instead of lifting
		// it. Player can override with any attitude key before
		// engaging.
		c.AttitudeMode = spacecraft.BurnRadialOut
		w.stampCraftID(c) // stable identity before the craft enters the slate (ADR 0012)
		w.Crafts = append(w.Crafts, c)
		w.SetActiveCraftIdx(len(w.Crafts) - 1)
		w.StopManualBurn()
		// v0.9.4+: auto-snap NavMode to Surface when launchpad spawn
		// becomes active, mirroring v0.9.3's reconcileNavMode pattern
		// (NavMode auto-snaps to match the frame the player will be
		// flying in). Player can still cycle out via `;`. Idempotent
		// on NavSurface; only lifts NavOrbit. NavTarget never reaches
		// here because SetActiveCraftIdx above already ran
		// reconcileNavMode against the new craft's empty target slot
		// and downgraded NavTarget → NavOrbit.
		if w.NavMode == NavOrbit {
			w.NavMode = NavSurface
		}
		w.focusNewCraft()
		w.initCraftAttitude(c)
		w.applyRecovery(c, spec.Recover, latDeg, spec.LongitudeOffset) // ADR 0069 decisions 12, 13
		return c, nil
	}

	if spec.Preset != nil {
		// ADR 0065: no Orbit Band clamp; a catalog test keeps presets in band.
		r0, v0 := presetState(primary, *spec.Preset, w.presetLast(primary, *spec.Preset))
		c.Primary = primary
		c.SystemIdx = w.SystemIdx
		c.State = physics.StateVector{R: r0, V: v0, M: c.TotalMass()}
		w.stampCraftID(c)
		w.Crafts = append(w.Crafts, c)
		w.SetActiveCraftIdx(len(w.Crafts) - 1)
		w.StopManualBurn()
		w.focusNewCraft()
		w.initCraftAttitude(c)
		return c, nil
	}

	alt := spec.AltitudeM
	if alt <= 0 {
		alt = DefaultOrbitAltitudeM
	}
	// ADR 0044 S3: every orbit-placement spawn obeys the primary's Orbit
	// Band — out-of-band altitudes are moved, never refused; a body with
	// no legal orbit altitude at all (Phobos, Deimos) is refused outright
	// rather than silently substituting somewhere else. Launchpad and
	// Alongside return above and never reach this branch.
	clampedAlt, note, ok := ClampToOrbitBand(w.System(), primary, alt)
	if !ok {
		// Review finding #4: note is already a complete, body-naming sentence
		// ("Mars owns everything outside Phobos's surface..."), not a terse
		// identifier like the "spawn: design %q not found" errors above — a
		// "spawn: " prefix here only doubles up with app.go's own "spawn
		// failed: %v" wrapper, rendering "spawn failed: spawn: Mars owns...".
		return nil, errors.New(note)
	}
	alt = clampedAlt
	mu := primary.GravitationalParameter()
	r := primary.RadiusMeters() + alt
	v := math.Sqrt(mu / r)
	if spec.Retrograde {
		v = -v
	}

	// v0.8.6+: spawn into the primary's equatorial frame (ECI / MCI
	// convention) rather than the world ecliptic, so an Earth-orbit spawn
	// passes over the equator, not the world XY plane (which crosses Earth
	// at ~23 N).
	//
	// v0.17+: tilt the circular orbit off the equator by spec.Inclination.
	// #566: the orbit is built by the same construction as the default
	// seed vessel (spacecraft.RingState: ascending node at body-frame +X),
	// with the spawn placed 90 degrees of argument of latitude past the
	// node, so a spawn at the seed's inclination is COPLANAR with the seed
	// (same plane, not just same inclination) and only phased 90 degrees
	// from it. At i=0 this is exactly the historical {Y: r} / {X: -v}.
	frame := orbital.ReferenceFrameForPrimary(primary)
	spawnR, spawnV := spacecraft.RingState(frame, r, v, 90, spec.Inclination)
	c.Primary = primary
	// v0.16 / ADR 0015: bind the new Vessel to the viewed System.
	c.SystemIdx = w.SystemIdx
	c.State = physics.StateVector{
		R: spawnR,
		V: spawnV,
		M: c.TotalMass(),
	}
	w.stampCraftID(c) // stable identity before the craft enters the slate (ADR 0012)
	w.Crafts = append(w.Crafts, c)
	w.SetActiveCraftIdx(len(w.Crafts) - 1)
	w.StopManualBurn()
	w.focusNewCraft()
	w.initCraftAttitude(c)
	return c, nil
}

// focusNewCraft centers the orbit camera on the just-spawned (now active)
// craft, mirroring NewWorld's seed (Focus = FocusCraft). v0.16 / ADR 0015:
// the browse-to-another-System-then-spawn flow reaches the spawn via
// CycleSystem, which leaves Focus at FocusSystem; without this a launchpad
// spawn's exit-ViewLaunch (releaseLaunchSession restores ViewMode but not
// Focus) would land on the bare system map instead of the craft. Guarded on
// CraftVisibleHere so FocusCraft is only set when it will render (it needs
// the active craft's System to be the viewed one — always true post-spawn,
// since SetActiveCraftIdx has just snapped the view to it).
func (w *World) focusNewCraft() {
	if w.CraftVisibleHere() {
		w.Focus = Focus{Kind: FocusCraft}
	}
}

// newCustomCraft builds the Spacecraft for a player-assembled stack.
// With no nose-payload plan it is a plain linear craft (NewFromStages,
// the v0.10.1 behaviour). With an N-entry plan (v0.14 single payload / v0.23
// ADR 0028 C3-1 generalized to N) it splits the top stages off as docked
// nose payloads: each plan entry is a count of contiguous TOP stages forming
// one payload, ordered **top-down** (entry 0 is the topmost payload, e.g.
// `[2,1]` = a 2-stage top payload over a 1-stage payload, over the carrier
// core). The result is a composite whose Stages are the full stack (carrier
// core at the bottom, firing) with DockedComponents recording the core and
// every payload so Undock (docking.go) releases them and Deploy (ADR 0028 C3-2)
// pops the top payload one press at a time. The composite flies as the core,
// the surviving firing vehicle. A malformed plan (any entry ≤ 0, or the
// payloads consuming the whole stack with no core left) degrades to a linear
// craft rather than erroring, so a stray plan can never strand the spawn.
//
// DockedComponents are ordered **bottom-to-top** — core first, then each
// payload from the bottom of the stack up — so the in-order concatenation of
// component stages equals the composite's Stages. Undock peels stages
// sequentially off that order; Deploy pops the **last** (topmost) component.
//
// This reuses dockedComponentFromStages — the same helper Transpose
// (staging.go) uses to wrap the CSM core and LM nose payload — so a
// spawned composite is byte-for-byte the configuration a hand-flown
// dock or the `I` transpose key produces, and rides the identical
// Undock / save-load machinery (no schema bump).
func newCustomCraft(stages []spacecraft.Stage, nosePayloadPlan []int) *spacecraft.Spacecraft {
	c := spacecraft.NewFromStages(stages)
	if c == nil || len(nosePayloadPlan) == 0 {
		return c
	}
	if !splitNosePayloads(c, nosePayloadPlan, nil) {
		return c // malformed plan — NewFromStages already left it a linear craft
	}
	// Identity: a hand-assembled stack flies as the core (the surviving firing
	// vehicle), not the top-of-stack payload that NewFromStages defaulted the
	// name/marker to. (Catalog carriers keep their authored loadout identity —
	// newCatalogCraft does not run this override.)
	core := c.DockedComponents[0]
	c.Name = core.Name
	c.Glyph = core.Glyph
	c.Color = core.Color
	c.SyncFields()
	return c
}

// splitNosePayloads converts an already-built linear craft into a docked
// composite by attaching a carrier-core component plus one nose-payload
// component per NosePayloadPlan entry (top-down: entry 0 is the topmost
// payload). It mutates only c.DockedComponents (and re-syncs); the caller owns
// identity (Name/Glyph/Color/LoadoutID). Returns false — leaving c untouched —
// when the plan is malformed (any entry ≤ 0, or the payloads consume the whole
// stack leaving no carrier core), so a stray plan degrades to a linear craft.
//
// names is parallel to nosePayloadPlan (top-down): a non-empty entry names that
// payload group in place of the top-stage-derived name (ADR 0056 decision 6).
//
// DockedComponents come out **bottom-to-top** — core first, then each payload
// from the bottom of the stack up — so their in-order stage concatenation
// equals c.Stages: Undock peels stages sequentially off that order, and Deploy
// (ADR 0028 C3-2) pops the last (topmost) component. Reuses
// dockedComponentFromStages, the same helper Transpose uses, so a spawned
// composite is byte-identical to a hand-flown dock and rides the same
// Undock/save-load machinery (no schema bump). v0.23 / ADR 0028 (C3-1/C3-3).
//
// It sets only DockedComponents — which don't feed SyncFields — so it does NOT
// re-sync: the caller already synced at construction (NewFromStages /
// NewFromLoadout) and Stages are untouched here.
func splitNosePayloads(c *spacecraft.Spacecraft, nosePayloadPlan []int, names []string) bool {
	stages := c.Stages
	n := len(stages)
	total := 0
	for _, k := range nosePayloadPlan {
		if k <= 0 {
			return false
		}
		total += k
	}
	if total >= n {
		return false // payloads leave no carrier core
	}

	coreStages := append([]spacecraft.Stage(nil), stages[:n-total]...)
	comps := make([]spacecraft.DockedComponent, 0, len(nosePayloadPlan)+1)
	comps = append(comps, dockedComponentFromStages(coreStages, vehicleNameForStages(coreStages), "custom"))

	// Walk the plan bottom-up: the LAST entry sits just above the core, the
	// FIRST entry is the topmost payload. Peeling upward from the core seam
	// keeps comps in composite-stage order.
	off := n - total
	for i := len(nosePayloadPlan) - 1; i >= 0; i-- {
		k := nosePayloadPlan[i]
		payloadStages := append([]spacecraft.Stage(nil), stages[off:off+k]...)
		off += k
		name := vehicleNameForStages(payloadStages)
		if i < len(names) && names[i] != "" {
			name = names[i] // ADR 0056 decision 6: named after the subassembly added
		}
		comps = append(comps, dockedComponentFromStages(
			payloadStages, name, payloadRoleForStages(payloadStages)))
	}
	c.DockedComponents = comps
	return true
}

// newDesignCraft builds a craft from a saved design's resolved Loadout
// (v0.24 / ADR 0029). Mirrors newCatalogCraft — a baked NosePayloadPlan
// assembles a deployable docked composite, an ordinary design stays linear —
// but builds from a Loadout value (designs live outside the global Loadouts
// map). The design keeps its authored identity (name / glyph / colour) just
// like a catalog carrier.
func newDesignCraft(l spacecraft.Loadout) *spacecraft.Spacecraft {
	c := spacecraft.NewFromLoadoutValue(l)
	if c == nil {
		return c
	}
	if len(l.NosePayloadPlan) > 0 {
		splitNosePayloads(c, l.NosePayloadPlan, l.NosePayloadNames) // no-op on a malformed plan → linear
	}
	return c
}

// newCatalogCraft builds a catalog craft, assembling it into a deployable
// docked composite when the loadout bakes in a NosePayloadPlan (ADR 0028 C3-3 —
// carrier loadouts like "Comsat Carrier x3"). Plain NewFromLoadout otherwise.
// Unlike newCustomCraft it keeps the loadout's authored identity (the carrier
// shows as "Comsat Carrier", not its core stage). v0.23 / ADR 0028 C3-3.
func (w *World) newCatalogCraft(id string) *spacecraft.Spacecraft {
	c := spacecraft.NewFromLoadout(id)
	if c == nil {
		return c
	}
	if plan := spacecraft.LookupLoadout(id).NosePayloadPlan; len(plan) > 0 {
		splitNosePayloads(c, plan, spacecraft.LookupLoadout(id).NosePayloadNames) // no-op on a malformed plan → linear catalog craft
	}
	return c
}

// vehicleNameForStages picks a friendly name for a contiguous stage
// group used as a docked composite component (ADR 0011). It recognises
// the Apollo halves so the CSM+LM composite reads as "CSM" / "LM"; any
// other group falls back to its surviving-core (top) stage name — the
// same identity rule NewFromStages uses.
func vehicleNameForStages(stages []spacecraft.Stage) string {
	has := func(name string) bool {
		for _, s := range stages {
			if s.Name == name {
				return true
			}
		}
		return false
	}
	switch {
	case has("SM") && has("CM"):
		return "CSM"
	case has("Descent") && has("Ascent"):
		return "LM"
	}
	if top := stages[len(stages)-1].Name; top != "" {
		return top
	}
	return "Custom"
}

// payloadRoleForStages assigns a role to a nose-payload component so the
// undocked craft surfaces sensibly — a soft-land-capable payload (the LM)
// becomes a "lander", matching what Transpose records. v0.14.
func payloadRoleForStages(stages []spacecraft.Stage) string {
	for _, s := range stages {
		if s.CanSoftLand {
			return "lander"
		}
	}
	return "payload"
}

// nextCraftName returns a name for the next spawned craft of the
// given prototype name (e.g. "S-IVB-1"). The trailing `-N` suffix
// is bumped so consecutive spawns become "S-IVB-2", "S-IVB-3", …
// regardless of what the user has named existing crafts. v0.8.1+:
// keeps each spawned vessel visually distinguishable in HUDs.
func (w *World) nextCraftName(proto string) string {
	prefix, _ := splitNumericSuffix(proto)
	// ADR 0059 decision 7: the counter stops reuse after a vessel leaves; the
	// slate scan keeps a save from before the counters from duplicating.
	highest := int(w.NameCounters[prefix])
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		p, n := splitNumericSuffix(c.Name)
		if p != prefix {
			continue
		}
		if n > highest {
			highest = n
		}
	}
	highest++
	if w.NameCounters == nil {
		w.NameCounters = map[string]uint64{}
	}
	w.NameCounters[prefix] = uint64(highest)
	return fmt.Sprintf("%s-%d", prefix, highest)
}

// splitNumericSuffix returns ("S-IVB", 3) for "S-IVB-3", or
// (name, 0) if the name has no `-N` tail.
func splitNumericSuffix(name string) (string, int) {
	idx := strings.LastIndex(name, "-")
	if idx < 0 {
		return name, 0
	}
	suffix := name[idx+1:]
	n, err := strconv.Atoi(suffix)
	if err != nil {
		return name, 0
	}
	return name[:idx], n
}

// SpawnSisterCraft is the auto-pick variant of SpawnCraft: it
// delegates with an empty SpawnSpec, which round-robins the
// loadout cycle. Kept as a convenience for tests / the v0.8.1
// rapid-spawn behaviour. v0.8.2+: the orbit screen routes
// through a SpawnCraft form for explicit loadout pick.
func (w *World) SpawnSisterCraft() (*spacecraft.Spacecraft, error) {
	return w.SpawnCraft(SpawnSpec{})
}

// nextLoadoutID picks the next loadout in the spawn-rotation —
// cycling through LoadoutOrder so a player who spawns multiple
// craft sees variety. Counts existing loadouts and returns the
// first one not yet flown, falling back to wrap-around when the
// slate has every type.
func (w *World) nextLoadoutID() string {
	used := make(map[string]int, len(spacecraft.LoadoutOrder))
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		id := c.LoadoutID
		if id == "" {
			id = spacecraft.LoadoutDefaultID
		}
		used[id]++
	}
	// Prefer un-spawned loadouts; once all four are flown, spawn
	// the least-used (which rotates the cycle on subsequent calls).
	bestID := spacecraft.LoadoutOrder[0]
	bestCount := used[bestID]
	for _, id := range spacecraft.LoadoutOrder {
		if used[id] < bestCount {
			bestID = id
			bestCount = used[id]
		}
	}
	return bestID
}
