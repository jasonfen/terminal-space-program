// Package relay is the multiplayer store (v0.27 S4, ADR 0034): a
// no-physics, no-clock report/subscribe hub. Sessions report their
// craft as messages; subscribers read the latest report per player
// and evaluate ghosts at their own sim-time. Everything crossing this
// interface is a plain serialisable value — the ssh-only MVP keeps
// the store in shared memory, and the v2 WebSocket layer must be a
// pure transport swap over these same messages (store discipline,
// ADR 0034 addendum).
package relay

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
)

// CraftState is one vessel on the wire: primary-relative state vector
// at the owner's subspace time (the exact representation the save
// envelope uses, and what physics.KeplerStep propagates for ghost
// evaluation), plus the addressing a viewer needs (system, SOI
// primary) and display identity. Landed craft carry no meaningful
// orbit — flagged so renderers skip them while rosters still count
// them.
type CraftState struct {
	ID      uint64       `json:"id"`
	Name    string       `json:"name"`
	Glyph   string       `json:"glyph,omitempty"`
	System  string       `json:"system"`
	Primary string       `json:"primary"`
	R       orbital.Vec3 `json:"r"`
	V       orbital.Vec3 `json:"v"`
	Landed  bool         `json:"landed,omitempty"`

	// ADR 0066 decision 4: a landed craft's body-fixed spot (degrees, north
	// and east positive) so a viewer places it by body rotation at its own
	// clock. Absent from an older build's report: a landed craft without
	// them is skipped as before. The antenna and Controllable ride along so
	// a partner's relay can be read later (S8); all omitempty.
	LatDeg        float64 `json:"lat_deg,omitempty"`
	LonDeg        float64 `json:"lon_deg,omitempty"`
	AntennaKind   string  `json:"antenna_kind,omitempty"`
	AntennaRangeM float64 `json:"antenna_range_m,omitempty"`
	Controllable  bool    `json:"controllable,omitempty"`

	// The hull, for docking against a ghost (ADR 0053 decision 9, slice E).
	// All additive and optional: a report from a build that predates them,
	// or a landed craft, decodes to the zero value, which every reader takes
	// as "no shape known" (the Proximity diamond, "port: unknown", never
	// capturable). Attitude is the unit nose direction in the same
	// primary-relative axes as R and V; NoseM is the hull length (stack
	// bottom to nose, the sim.PortGeometry the vessel derives for itself) and
	// WidthM its width. Ports is a LIST (decision 2): today zero or one entry.
	Attitude orbital.Vec3 `json:"attitude,omitzero"`
	NoseM    float64      `json:"nose_m,omitempty"`
	WidthM   float64      `json:"width_m,omitempty"`
	Ports    []PortState  `json:"ports,omitempty"`
	Blocks   []BlockState `json:"blocks,omitempty"`
}

// PortState is one docking port on the wire: where it sits along the stack
// (metres from the vessel position along Attitude, the same offset
// sim.DockPort.OffsetM derives) and the component it is on, for the chip's
// "port: CM".
//
// ADR 0074 decision 7 adds four additive, omitempty fields. End is the port's
// end of its component (top, bottom, side-a, side-b), LateralM its offset along
// the side-a direction, FaceU / FaceL the way it faces in the (axis, side-a)
// plane, Docked the name of the vessel docked on it ("" is an open port). A
// report without them reads as an open axial port at OffsetM, as before.
type PortState struct {
	OffsetM  float64 `json:"offset_m"`
	Name     string  `json:"name,omitempty"`
	End      string  `json:"end,omitempty"`
	LateralM float64 `json:"lateral_m,omitempty"`
	FaceU    float64 `json:"face_u,omitempty"`
	FaceL    float64 `json:"face_l,omitempty"`
	Docked   string  `json:"docked,omitempty"`
}

// BlockState is one component's hull of a docked vessel in the stack plane:
// bottom and top as (U along the axis, L along side-a) and the width. A
// friend's station is drawn from these (visitors as plain blocks); a report
// without them is one straight hull of NoseM, as before.
type BlockState struct {
	U0 float64 `json:"u0"`
	L0 float64 `json:"l0,omitempty"`
	U1 float64 `json:"u1"`
	L1 float64 `json:"l1,omitempty"`
	W  float64 `json:"w"`
}

// CraftReport is one player's full craft set at a moment of their
// subspace time — set-replace semantics, so a vanished craft (staged
// away, ended flight) disappears by omission. Identity is the ssh key
// fingerprint; handles live in the session roster (sessiondir) and
// are joined by the UI, not duplicated onto the wire.
type CraftReport struct {
	Owner string `json:"owner"`

	// Handle is the reporter's display name as the reporter last knew it
	// (ADR 0054 decision 5). A ghost is normally named from the live roster;
	// this is the fallback for an owner whose roster row is gone (a kicked
	// player), so their ghost keeps its name. Additive: absent on reports
	// from older builds, which then draw unnamed as before.
	Handle string `json:"handle,omitempty"`

	SubspaceTime time.Time    `json:"subspace_time"`
	Crafts       []CraftState `json:"crafts"`

	// ReportedAt is the WALL-clock instant the reporter sent this report
	// (#417). SubspaceTime is the reporter's sim clock AT that instant;
	// consumers that need the clock NOW extrapolate it by EffWarp times
	// the wall time since ReportedAt (sim.ExtrapolateSubspaceTime). A zero
	// time means unstamped (reports predating the field decode to zero, and
	// omitempty never omits a time.Time, so a zero stamp serialises as
	// 0001-01-01T00:00:00Z and reads back zero): read SubspaceTime verbatim.
	ReportedAt time.Time `json:"reported_at,omitempty"`

	// ActiveCraftID names which of Crafts the reporter is actually
	// flying (#288). Without it a consumer can only read a fixed slot,
	// which told partners a four-craft pilot was at the Sun for a whole
	// session because slot 0 held a heliocentric craft. Zero (omitted)
	// means "unmarked" — ActiveCraft falls back to the first slot, the
	// pre-#288 behaviour.
	ActiveCraftID uint64 `json:"active_craft_id,omitempty"`

	// EffWarp is the reporter's current Effective warp — the post-clamp
	// rate its World actually stepped this report (v0.28 S1, ADR 0034 §5).
	// Proximity co-warp reads it to take the min over coupled players, so
	// a partner's 10× burn cap propagates. A plain float, serialisable
	// like everything else crossing this interface (store discipline).
	EffWarp float64 `json:"eff_warp,omitempty"`

	// RendezvousTarget / RendezvousTau carry the reporter's outgoing
	// Rendezvous Warp intent (v0.29 S1, ADR 0034 v0.29 addendum): the
	// fingerprint they have Engaged toward and the committed encounter
	// sim-time. Empty when not armed. CoWarpPeersFrom turns a report whose
	// RendezvousTarget names the viewer into CoWarpPeer.ArmedTowardViewer,
	// so the mutual-arm couple trigger can fire; the responder reads the
	// τ to adopt the initiator's authoritative encounter time. Plain
	// serialisable values — store discipline preserved.
	RendezvousTarget string    `json:"rendezvous_target,omitempty"`
	RendezvousTau    time.Time `json:"rendezvous_tau,omitempty"`
	RendezvousCA     float64   `json:"rendezvous_ca,omitempty"` // committed predicted approach at τ (m) — the responder's adopted baseline

	// RendezvousOrbit / RendezvousLaps (ADR 0045 S7, #400)
	// carry the reporter's chosen Rendezvous Orbit + lap count alongside
	// RendezvousTau/CA, when their commit came from a planted Rendezvous
	// Burn node — agreement state the accepter's chip names (and cannot
	// change; see sim.RendezvousArm's doc comment). Empty/zero otherwise,
	// including the whole "agreed, no plan yet" state (RendezvousTau the
	// zero time), which by definition never had one.
	RendezvousOrbit string `json:"rendezvous_orbit,omitempty"`
	RendezvousLaps  int    `json:"rendezvous_laps,omitempty"`

	// RendezvousInitiator / RendezvousRate / RendezvousBurning carry the
	// reporter's SEAT and its contribution to the pair's rate in a
	// rendezvous agreement's terminal phase (ADR 0037 §2). The initiator
	// publishes their selected warp, the copilot their brake, either folded
	// with their own burn cap; 0 means "this seat imposes no ceiling".
	//
	// The role must be unambiguous under reconnect, so it rides the wire
	// explicitly rather than being inferred from who Engaged first — a
	// reconnecting session rebuilds its arm from its own state, and two
	// sides guessing from report order could disagree about who is in
	// command. A peer that publishes neither bit (an older build) leaves
	// the seats unresolved, and the pair keeps min-wins.
	//
	// RendezvousRate is a SELECTION, never a post-clamp rate: the receiving
	// side's own rate is derived from it, so relaying a derived value back
	// would close the #248 loop and ratchet the pair to 1×.
	RendezvousInitiator bool    `json:"rendezvous_initiator,omitempty"`
	RendezvousRate      float64 `json:"rendezvous_rate,omitempty"`
	RendezvousBurning   bool    `json:"rendezvous_burning,omitempty"`

	// Paused marks a deliberately paused reporter (Clock.Paused), as
	// opposed to an EffWarp of 0 from a hold or clamp — the rendezvous
	// hold-the-leader logic keys on it (v0.29 review).
	Paused bool `json:"paused,omitempty"`
}

// ActiveCraft returns the craft the reporter is flying — the one a
// partner means by "where are they" (#288) and the one any verb aimed at
// the player acts through. Falls back to the first slot when the report
// carries no marker or names a craft that has since left the set, so an
// unmarked report reads exactly as it did before the marker existed.
// ok=false only for a genuinely empty slate.
func (r CraftReport) ActiveCraft() (CraftState, bool) {
	if len(r.Crafts) == 0 {
		return CraftState{}, false
	}
	for _, cs := range r.Crafts {
		if cs.ID == r.ActiveCraftID {
			return cs, true
		}
	}
	return r.Crafts[0], true
}

// Store holds the latest report per owner and fans new reports out to
// subscribers. It never inspects craft physics and holds no clock of
// its own (ADR 0034: the server stores and relays, nothing else).
type Store struct {
	mu      sync.RWMutex
	reports map[string]CraftReport
	subs    map[int]chan CraftReport
	nextSub int
}

func NewStore() *Store {
	return &Store{
		reports: map[string]CraftReport{},
		subs:    map[int]chan CraftReport{},
	}
}

// Report replaces the owner's craft set and notifies subscribers. A
// subscriber that has fallen behind misses intermediate reports, not
// the latest state — Snapshot always has that.
func (s *Store) Report(r CraftReport) {
	s.mu.Lock()
	s.reports[r.Owner] = r
	chans := make([]chan CraftReport, 0, len(s.subs))
	for _, ch := range s.subs {
		chans = append(chans, ch)
	}
	s.mu.Unlock()
	for _, ch := range chans {
		select {
		case ch <- r:
		default: // slow subscriber: drop — Snapshot recovers
		}
	}
}

// Seed loads reports without notifying subscribers (server start, from the
// persisted reports/ directory). A report already held wins.
func (s *Store) Seed(rs []CraftReport) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rs {
		if _, ok := s.reports[r.Owner]; !ok {
			s.reports[r.Owner] = r
		}
	}
}

// Forget removes an owner's report, so no ghost of theirs is built from it
// again (ADR 0054 slice E, kick and delete vessels). Report never evicts on
// disconnect on purpose (a kicked friend's ghost keeps its name); a purge is
// the one case that does. Subscribers are not told: they hold reports, not a
// roster, and every ghost slate is rebuilt from Snapshot each tick.
func (s *Store) Forget(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.reports, owner)
}

// Snapshot returns the latest report per owner, excluding one (a
// viewer never ghosts itself). Reports are copied; callers may hold
// them across frames.
func (s *Store) Snapshot(excludeOwner string) []CraftReport {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]CraftReport, 0, len(s.reports))
	for owner, r := range s.reports {
		if owner == excludeOwner {
			continue
		}
		cp := r
		cp.Crafts = append([]CraftState(nil), r.Crafts...)
		out = append(out, cp)
	}
	return out
}

// Frontier is the maximum subspace time across every stored report.
// It backs --reset-fleet's epoch (internal/serve/resetfleet.go),
// which wants every clock aligned forward to the furthest-advanced
// session. It is NOT where a new player joins — see Earliest for
// that (ADR 0034 §7 amendment / ADR 0045 S3). ok is false while the
// store is empty.
func (s *Store) Frontier() (time.Time, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var max time.Time
	ok := false
	for _, r := range s.reports {
		if !ok || r.SubspaceTime.After(max) {
			max = r.SubspaceTime
			ok = true
		}
	}
	return max, ok
}

// Earliest is the minimum subspace time across every stored report
// whose owner satisfies live — where a new player joins (ADR 0034 §7
// amendment / ADR 0045 S3, closing #247/#396): joining behind the
// group is recoverable with Sync, which is forward-only, so joining
// ahead of anyone actually playing is the trap to avoid, not joining
// behind.
//
// Report never evicts on disconnect, so the store keeps every
// owner's last report indefinitely; Frontier's max-fold tolerates
// that (a stale entry can't raise a maximum live players have
// already passed), but a min-fold is dominated by it — a player who
// played briefly and left would permanently drag every new joiner to
// their stale clock. live is the caller's liveness check, so a
// departed owner's lingering report is excluded from the fold; the
// store itself tracks no notion of "live" (ADR 0034: it stores and
// relays, nothing else — that bookkeeping belongs to whoever tracks
// sessions, e.g. serve's presence).
//
// ok is false when no report satisfies live; the caller falls back
// to the furthest-behind persisted payload
// (sessiondir.Store.EarliestSimTime).
//
// live is called once per stored report WHILE s.mu is held (RLock) —
// it must not touch the store (no Report/Snapshot/Earliest/Frontier
// call back in, directly or transitively), or a liveness source that
// itself reads the relay store deadlocks. The only production caller
// (Server.isOnline) locks presence.mu instead, a separate lock, so
// this is safe today; a nil live would panic, so one is substituted
// silently.
func (s *Store) Earliest(live func(owner string) bool) (time.Time, bool) {
	if live == nil {
		live = func(string) bool { return true }
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var min time.Time
	ok := false
	for owner, r := range s.reports {
		if !live(owner) {
			continue
		}
		if !ok || r.SubspaceTime.Before(min) {
			min = r.SubspaceTime
			ok = true
		}
	}
	return min, ok
}

// Subscribe returns a channel of future reports and a cancel func.
// The channel is buffered; a subscriber that stalls drops messages
// rather than blocking reporters.
func (s *Store) Subscribe() (<-chan CraftReport, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextSub
	s.nextSub++
	ch := make(chan CraftReport, 16)
	s.subs[id] = ch
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, id)
	}
}

// UnmarshalJSON decodes a CraftReport, also accepting the pre-rename
// rendezvous_meeting_place / rendezvous_meeting_laps keys (the vocabulary
// settled on "rendezvous"), so a report from an older build still carries
// its chosen orbit and lap count. The new keys win when both are present.
// Encoding always writes the new keys. Remove the legacy read one release
// after this ships.
func (r *CraftReport) UnmarshalJSON(b []byte) error {
	type plain CraftReport
	aux := struct {
		*plain
		LegacyOrbit string `json:"rendezvous_meeting_place"`
		LegacyLaps  int    `json:"rendezvous_meeting_laps"`
	}{plain: (*plain)(r)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if r.RendezvousOrbit == "" {
		r.RendezvousOrbit = aux.LegacyOrbit
	}
	if r.RendezvousLaps == 0 {
		r.RendezvousLaps = aux.LegacyLaps
	}
	return nil
}
