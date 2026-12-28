package relay

import (
	"fmt"
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// Heartbeat is the maximum quiet interval (wall clock) between a
// session's reports. Change detection below catches every orbit
// change on the tick it happens, so the heartbeat's only job is
// bounding subspace-time staleness for the roster's Δt display — a
// coasting ghost's ORBIT is exact regardless (Kepler evaluation).
// 5s keeps Δt readable without meaningful traffic; a playtest may
// move it (v0.27 plan: tunable const with rationale).
const Heartbeat = 5 * time.Second

// Element-change tolerances for "did the orbit actually change".
// State vectors move every tick along a coast, but the derived
// Keplerian elements are constant apart from integrator drift —
// Verlet truncation wobbles them slightly, so exact comparison would
// re-report every tick. These bounds sit well above that drift and
// well below anything a real burn, stage, or SOI transition does.
const (
	relTolA   = 1e-6 // semimajor axis, relative
	absTolE   = 1e-6 // eccentricity, absolute
	absTolAng = 1e-6 // i / Ω / ω, radians
)

// Reporter watches one session's World and reports its craft set on
// element-changing events (burn end, staging, SOI transition — all
// of which move the derived elements) plus the heartbeat. It carries
// no goroutine: the session's own tick loop drives Tick, so reports
// happen at tick boundaries with no cross-goroutine World access.
type Reporter struct {
	Owner string

	// Handle is stamped onto every report (ADR 0054): the owner's display
	// name, so a ghost keeps its name after the roster row is gone. The
	// serve wrapper refreshes it from the roster each tick.
	Handle string

	store        *Store
	lastWall     time.Time
	lastKeys     []craftKey
	lastEffWarp  float64
	lastRzTarget string // last-reported Rendezvous Warp target (v0.29 S1) — a change forces a report
	// lastRzTau is the last-reported committed τ — a re-commit toward the
	// SAME partner must also propagate promptly (v0.29 review).
	lastRzTau time.Time
	// lastRzOrbit is the last-reported Rendezvous Orbit label (ADR
	// 0045 S7, #400) — a plant-then-re-Engage that happens to land the
	// SAME τ (unlikely, but not provably impossible: two different
	// Rendezvous Orbits can coincide on arrival time) must still propagate
	// promptly, not wait for the heartbeat.
	lastRzOrbit  string
	lastPaused   bool    // last-reported pause state — the partner's hold-the-leader keys on it (v0.29 review)
	lastRzRate   float64 // last-reported seat rate (ADR 0037 §2) — the partner clamps to it, so a change must not wait for the heartbeat
	lastRzSeat   bool    // last-reported initiator seat — cheap, and a re-arm can flip it
	lastActiveID uint64  // last-reported active craft (#288) — a switch moves no orbit, so nothing else would trigger a report
}

// effWarpRelTol is the relative change in Effective warp that forces a
// re-report between heartbeats (v0.28 S1). Effective warp changes without
// any element change — a partner picks a lower warp, or a co-warp min
// kicks in — and proximity co-warp needs that promptly, not only at the
// 5 s heartbeat, or two coupled players drift out of the same subspace.
// A relative tolerance ignores the sub-percent jitter the period-guard
// clamp shows against Verlet element drift while still firing on any real
// warp-factor step (all ≥2×).
const effWarpRelTol = 1e-3

// craftKey is the per-craft change-detection signature.
type craftKey struct {
	id      uint64
	system  string
	primary string
	landed  bool
	el      orbital.Elements
	// attitude is the reported nose direction (ADR 0053 slice E): a turn
	// moves no orbit, but the partner's port gate reads the pointing, so a
	// turn past attitudeTolDeg must reach them before the heartbeat.
	attitude orbital.Vec3
	// shape is the reported ports and blocks: a visitor docking or leaving
	// moves no orbit but changes what a friend sees and can dock to, so it
	// must reach them before the heartbeat (ADR 0074 decision 7).
	shape string
}

func NewReporter(store *Store, owner string) *Reporter {
	return &Reporter{Owner: owner, store: store}
}

// Tick inspects the world and reports if anything orbit-shaped
// changed or the heartbeat elapsed. now is wall clock (heartbeat
// cadence must not warp with sim time).
func (r *Reporter) Tick(w *sim.World, now time.Time) {
	keys, states := snapshotWorld(w)
	effWarp := w.EffectiveWarp()
	// Rendezvous Warp arm (v0.29 S1): an arm/disarm must reach the partner
	// promptly (they can't Engage back if they never see it), so a change
	// in the outgoing intent forces a report the same way an EffWarp change
	// does — not gated behind the heartbeat.
	var rzTarget string
	var rzTau time.Time
	var rzCA float64
	var rzOrbit string
	var rzLaps int
	if w.RendezvousArm != nil {
		rzTarget = w.RendezvousArm.TargetOwner
		rzTau = w.RendezvousArm.Tau
		rzCA = w.RendezvousArm.CommittedCA
		rzOrbit = w.RendezvousArm.RendezvousOrbitLabel
		rzLaps = w.RendezvousArm.RendezvousLaps
	}
	// Seat + rate (ADR 0037 §2): in the terminal phase the partner's clock
	// is a function of this number, so it has to travel as promptly as the
	// arm does — a warp key whose effect waits up to a heartbeat is the
	// unresponsive-keys complaint (#302) rebuilt on the wire.
	rzSeat := w.RendezvousInitiatorSeat()
	rzRate := w.RendezvousSeatRate()
	rzBurning := w.RendezvousSeatBurning()
	paused := w.Clock.Paused
	// Active craft (#288): switching craft changes no orbit, so the
	// element-based change detector below is blind to it — but the roster's
	// LOCATION and every verb aimed at this player read through it. Force a
	// report the same way an arm change does, or a partner is told where
	// someone used to be until the next heartbeat.
	var activeID uint64
	if active := w.ActiveCraft(); active != nil {
		activeID = active.ID
	}
	due := r.lastWall.IsZero() || now.Sub(r.lastWall) >= Heartbeat ||
		r.lastRzTarget != rzTarget || !r.lastRzTau.Equal(rzTau) || r.lastPaused != paused ||
		r.lastActiveID != activeID ||
		r.lastRzRate != rzRate || r.lastRzSeat != rzSeat || r.lastRzOrbit != rzOrbit
	// A nose that has turned past attitudeTolDeg since the last report moves
	// no orbit, but the partner's port gate reads the pointing (ADR 0053
	// slice E). Rate-limited: a vessel slewing at 15 deg/s would otherwise
	// report fifteen times a second.
	if !due && now.Sub(r.lastWall) >= attitudeMinInterval && !attitudesClose(r.lastKeys, keys) {
		due = true
	}
	if !due && keysEqual(r.lastKeys, keys) && !effWarpChanged(r.lastEffWarp, effWarp) {
		return
	}
	r.lastWall = now
	r.lastKeys = keys
	r.lastEffWarp = effWarp
	r.lastRzTarget = rzTarget
	r.lastRzTau = rzTau
	r.lastRzOrbit = rzOrbit
	r.lastPaused = paused
	r.lastActiveID = activeID
	r.lastRzRate, r.lastRzSeat = rzRate, rzSeat
	r.store.Report(CraftReport{
		Owner:            r.Owner,
		Handle:           r.Handle,
		SubspaceTime:     w.Clock.SimTime,
		ReportedAt:       now,
		Crafts:           states,
		ActiveCraftID:    activeID,
		EffWarp:          effWarp,
		RendezvousTarget: rzTarget,
		RendezvousTau:    rzTau,
		RendezvousCA:     rzCA,

		RendezvousOrbit: rzOrbit,
		RendezvousLaps:  rzLaps,

		RendezvousInitiator: rzSeat,
		RendezvousRate:      rzRate,
		RendezvousBurning:   rzBurning,

		Paused: paused,
	})
}

// effWarpChanged reports whether the Effective warp moved beyond the
// relative tolerance since the last report — the co-warp re-report
// trigger (see effWarpRelTol).
func effWarpChanged(prev, cur float64) bool {
	scale := math.Max(math.Abs(prev), math.Abs(cur))
	if scale == 0 {
		return false
	}
	return math.Abs(cur-prev) > effWarpRelTol*scale
}

// snapshotWorld converts the world's craft slate into wire states
// plus change-detection keys. Craft state is primary-relative already
// (spacecraft convention), so it goes onto the wire as-is.
func snapshotWorld(w *sim.World) ([]craftKey, []CraftState) {
	keys := make([]craftKey, 0, len(w.Crafts))
	states := make([]CraftState, 0, len(w.Crafts))
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		system := ""
		if c.SystemIdx >= 0 && c.SystemIdx < len(w.Systems) {
			system = w.Systems[c.SystemIdx].Name
		}
		// A wreck is on the ground at its crater: it crosses the wire as a
		// parked craft so a viewer pins it by rotation (F5).
		onGround := c.Landed || c.Crashed
		var el orbital.Elements
		if !onGround {
			el = orbital.ElementsFromState(c.State.R, c.State.V, c.Primary.GravitationalParameter())
		}
		keys = append(keys, craftKey{
			id:      c.ID,
			system:  system,
			primary: c.Primary.ID,
			landed:  onGround,
			el:      el,
		})
		cs := CraftState{
			ID:      c.ID,
			Name:    c.Name,
			Glyph:   c.Glyph,
			System:  system,
			Primary: c.Primary.ID,
			R:       c.EngineEnd(), // #1176: a report carries the engine end, V the center of mass's
			V:       c.State.V,
			Landed:  onGround,

			AntennaKind:   c.AntennaKind,
			AntennaRangeM: c.AntennaRangeM,
			Controllable:  c.Controllable,
		}
		if onGround {
			cs.LatDeg, cs.LonDeg = c.SurfaceLatLon()
		}
		// The hull, as the vessel derives it for itself (sim.PortGeometry),
		// so a ghost's port is the one its owner would measure. A landed
		// craft, or one whose attitude is uninitialised, sends none: "no
		// shape known" (ADR 0053 decision 9).
		if g := sim.VesselPortGeometry(c); !onGround && g.Known {
			cs.Attitude, cs.NoseM, cs.WidthM = g.Axis, g.NoseM, g.WidthM
			for _, p := range sim.ReportPorts(c) {
				cs.Ports = append(cs.Ports, PortState{OffsetM: p.OffsetM, Name: p.Name, End: p.End,
					LateralM: p.LateralM, FaceU: p.DirU, FaceL: p.DirL, Docked: p.Docked})
			}
			for _, b := range sim.ReportBlocks(c) {
				cs.Blocks = append(cs.Blocks, BlockState{b.U0, b.L0, b.U1, b.L1, b.W})
			}
			keys[len(keys)-1].attitude = g.Axis
			keys[len(keys)-1].shape = fmt.Sprint(cs.Ports, cs.Blocks)
		}
		states = append(states, cs)
	}
	return keys, states
}

func keysEqual(a, b []craftKey) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].id != b[i].id || a[i].system != b[i].system ||
			a[i].primary != b[i].primary || a[i].landed != b[i].landed {
			return false
		}
		if (a[i].shape != b[i].shape && a[i].shape != "" && b[i].shape != "") || !elementsClose(a[i].el, b[i].el) {
			return false
		}
	}
	return true
}

// attitudeTolDeg is how far a reported nose may turn before the change forces
// a report. The docking gate's alignment term is 4 degrees, so one degree
// keeps a ghost's reported pointing well inside it; a SAS-holding vessel
// turns at its orbit rate (about 0.065 deg/s in LEO), a report every ~15 s.
const attitudeTolDeg = 1.0

// attitudeMinInterval is the shortest wall-clock gap between two reports
// triggered by a turning nose alone.
const attitudeMinInterval = time.Second

// attitudesClose reports whether every craft's nose still points where the
// last report said it did (a craft that appeared or vanished is the element
// detector's business, not this one's).
func attitudesClose(prev, cur []craftKey) bool {
	for _, c := range cur {
		for _, p := range prev {
			if p.id == c.id && !attitudeClose(p.attitude, c.attitude) {
				return false
			}
		}
	}
	return true
}

// attitudeClose reports whether two reported noses point the same way within
// attitudeTolDeg. A vessel gaining or losing a known attitude is a change.
func attitudeClose(x, y orbital.Vec3) bool {
	nx, ny := x.Norm(), y.Norm()
	if nx == 0 || ny == 0 {
		return nx == ny
	}
	c := x.Dot(y) / (nx * ny)
	return c >= math.Cos(attitudeTolDeg*math.Pi/180)
}

func elementsClose(x, y orbital.Elements) bool {
	scaleA := math.Max(math.Abs(x.A), math.Abs(y.A))
	if scaleA > 0 && math.Abs(x.A-y.A) > relTolA*scaleA {
		return false
	}
	return math.Abs(x.E-y.E) <= absTolE &&
		math.Abs(x.I-y.I) <= absTolAng &&
		math.Abs(x.Omega-y.Omega) <= absTolAng &&
		math.Abs(x.Arg-y.Arg) <= absTolAng
}
