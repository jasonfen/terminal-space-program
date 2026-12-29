// Package save persists and restores the simulation World as JSON.
//
// The on-disk envelope ships a richer header from day one — version,
// generator, clock_t0, body_catalog_hash, payload — so future schema
// migrations and the v0.6 multiplayer `session` block can land without
// bumping every caller. See designdocs/terminal-space-program/state-of-game.md §3 v0.4.0 for the
// rationale.
package save

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jasonfen/terminal-space-program/internal/atomicfile"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/version"
)

// SchemaVersion is the on-disk version that Save writes today. v0.4.0
// shipped v1; v0.6.0 bumped to v2 to add ManeuverNode.Event for the
// burn-at-next scheduler; v0.6.5 bumped to v3 to add Payload.Missions
// for the mission-scaffold slice; v0.7.6 bumped to v4 to add
// per-node Throttle. v0.8.0 left the version at 4 — the new RCS
// fields ride along as omitempty additions, with the loader filling
// defaults for older saves. v0.8.1 bumped to v5 — the first
// non-additive migration: `Craft *Craft` → `Crafts []Craft` +
// `ActiveCraftIdx`. v0.9.1 bumps to v6 — Craft.Stages becomes the
// source of truth for propulsion + mass; pre-v6 craft entries
// migrate by wrapping the v5 flat fields into a single-element
// Stages slice (see migrateV5Craft). Load accepts any version in
// [1, SchemaVersion]; pre-v6 envelopes are translated on load.
// Bumps that need real migration logic should add a dedicated
// upgrade pass keyed off File.Version. v0.14.x bumps to v7 — vessels
// gain a stable Spacecraft.ID and every target (world cursor, per-craft
// binding, planted-node + in-flight-burn target slots) references a
// craft by ID instead of slate index (ADR 0012, GH #87). v6 envelopes
// migrate on load via migrateV6PayloadToV7, which assigns IDs by slate
// position and rewrites the stored indices to IDs. v0.16 bumps to v8
// (ADR 0015) — every Craft gains `system_idx`, the per-Vessel System
// binding. The v7→v8 migration derives each craft's SystemIdx from which
// loaded System contains its PrimaryID (Sol/0 fallback), so existing Sol
// craft and any craft spawned by the buggy interim Lumen build both
// migrate correctly; see migrateV7PayloadToV8. v0.21 bumps to v9
// (ADR 0025) — the mission shape inverts from a single typed predicate to
// a Mission of ordered Objectives + campaign metadata. The v8→v9 migration
// re-seeds: it drops the old single-predicate progress so the load path
// reseeds the new ladder from the catalog; see migrateV8PayloadToV9.
// #294 review finding 6 bumps to v10 — Target.Kind's vocabulary
// widened to include TargetGhost with the fix's fingerprint-preserving
// GhostOwner field, and the shape those bytes decode to (a live,
// resolvable-again ghost lock) is new: an older binary that doesn't know
// TargetGhost would decode the unfamiliar Kind value into whatever its
// own enum has at that ordinal (or, on ghost_owner: an unrecognised JSON
// key it silently drops), reconstructing a target it can never resolve
// and has no code path to explain to the player — exactly the class of
// "old binary silently mangles new shape" the repo's schema-bump rule
// exists to prevent. there is no migration (the
// wire shape itself needs none — TargetGhost has round-tripped
// working bytes since the fix landed); the version bump's only job is to
// make an old binary refuse a v10 envelope instead.
// ADR 0049 decision 8 (#453) bumps to v11 — Craft gains HeadingTrim, the
// player-commanded launch heading PitchTrim previously had no way to
// express (pitch trim only ever rotated about local north, so every
// ascent was pinned due east). HeadingTrim stores a signed offset from
// due east (zero = no trim, PitchTrim's own shape), so the due-east
// default is Go's zero value and no migration function is needed
// (identity) — an old save's ascent behaviour is unchanged on load with no
// field transform needed, the same shape as the v10 bump.
// v12 renames the planted Rendezvous Burn node's persisted keys
// (meeting_arrival_sec / meeting_place_label / meeting_laps become
// rendezvous_arrival_sec / rendezvous_orbit_label / rendezvous_laps) and
// its advisory_key value ("meeting-burn" becomes "rendezvous-burn"), when
// the vocabulary settled on rendezvous; migrateV11PayloadToV12 rewrites
// an old envelope's nodes, values unchanged.
// v13 refreshes Flight School's tut-launch ladder in saves (#525: the
// lift-off rung moved from [space] to [b] and a staging rung was added);
// refreshMissions (mission_refresh.go) now does that for every mission on load.
// v14 adds Craft.RendezvousPlan (the last Rendezvous Burn planted from the
// picker, kept after the node fires so the TARGET chip can keep reading the
// plan's arrival); the bump is an identity (no migration function).
// ADR 0056 decision 7 (and #611) bump to v15 - the first non-identity
// migration since v12. Every Stage (Craft.Stages and every
// DockedComponent.Stages) gains Ports, the stage's own docking ports, which
// until now were looked up by (loadout, name) at read time and never saved;
// migrateV14PayloadToV15 backfills each old stage with the ports that lookup
// returned, so no vessel loses or gains a port. Craft also gains
// HasLaunchSite, true for a vessel with a launch pad (the launch view's
// downrange is measured from it; #611); the migration derives it from the
// old save (see migrateV14PayloadToV15).
// ADR 0057 decision 5.6 adds cargo_kg, hold_kg and cargo_hold to the same
// Stage inside v15 with no bump of their own: omitempty additions whose absent
// value (0 / false) is the truth for every older stage, so nothing migrates.
// ADR 0058 decision 13 bumps to v16 - Stage gains lit_with_above (the Booster
// mark: the stage lights together with the one above) and Craft gains
// booster_throttle (a pointer: 0 means boosters cut, absent means they follow
// the core). Absent decodes to serial / follows-core, the truth for every
// save before this ADR, so no migration function is needed; the
// bump exists so a v15 binary refuses a v16 envelope instead of silently
// dropping the keys and flying a mid-booster-phase SLS serial from the SRBs.
// ADR 0059 decision 10 bumps to v17 - Payload.name_counters and Craft.batch_id,
// batch_lead, batch_clamp_exempt_until_unix_nano and raise. Absent decodes to no
// counters (primed from the slate on first use), no batch, no order, so
// no migration function is needed; the bump exists so a v16 binary
// refuses a v17 envelope instead of dropping a satellite's raise order.
// ADR 0062 decision 2 bumps to v18 - Craft.liftoff_sim_time (UnixNano). Absent
// decodes to the zero time, the truth for every earlier save, so no migration
// function is needed; the bump exists so a v17 binary refuses a v18 envelope
// instead of dropping the instant the Flight Recorder's T+ clock counts from.
// ADR 0062 / v0.63.3 bumps to v19 - Payload.game_folder, the Flight Recording
// folder the game writes into. Absent decodes to "" (a load starts a new
// folder), the truth for every earlier save, so no migration function is
// needed; the bump exists so a v18 binary refuses a v19 envelope instead of
// dropping the folder and splitting a game's recordings across two.
// ADR 0063 §7 bumps to v20 - DockedComponent.attitude_mode, the hold a piece
// flew before the latch. Absent decodes to nil (the undock reads it as Inertial),
// the truth for every earlier save, so no migration function is needed; the
// bump exists so a v19 binary refuses a v20 envelope instead of dropping the
// holds and swinging every released piece to prograde.
//
// ADR 0066 bumps to v21 - Payload.sites / next_site_id and Target.site_id:
// your flags and wrecks and a target aimed at one. Absent decodes to no sites,
// the truth for every earlier save; migrateV20PayloadToV21 only primes the id
// counter. The bump makes a v20 binary refuse a v21 envelope instead of
// dropping the sites and a site target.
//
// ADR 0067 bumps to v22 - Craft.landing, the Site+ landing autopilot (engaged,
// phase, ROD, aim offset, and the navigation-error pair reserved at zero for
// slice 4). Absent decodes to not engaged with zero offsets, the truth for
// every earlier save; migrateV21PayloadToV22 drops any autopilot a v21 envelope
// carries (none can). The bump makes a v21 binary refuse a v22 envelope instead
// of dropping a booster's mid-brake state.
//
// ADR 0067 P22 bumps to v23 - Craft.nav_mode, each vessel's own navball frame.
// Absent decodes to ORBIT; migrateV22PayloadToV23 copies the old envelope
// nav_mode onto the active vessel (the others start on ORBIT). The envelope
// key is read for that and no longer written. The bump makes a v22 binary
// refuse a v23 envelope instead of dropping every vessel's frame.
//
// ADR 0068 S6 bumps to v24 - Site.lz_count / lz_names, Target.lz and
// Craft.lz_claim: a site's LZs, the LZ chosen on the t card and the LZ a vessel
// holds. All additive: a v23 save reads one LZ, auto and no claim, so there is
// no transform and no migrate function.
//
// ADR 0069 S11 bumps to v25 - Stage.recover_mode / recover_site_id (the pad's
// `recover:` choice per stage), held_kg (the reserve held at cutoff),
// booster_half (a split booster's mark, so a reload does not infer it from the
// thrust) and thrust_vac / isp_sl / isp_vac (ADR 0070's engine figures for a
// stage the catalog does not name). All additive and omitempty: a v24 save
// reads every stage as recovery none, nothing held, no half mark (the thrust
// rule still finds a half) and the catalog's Isp pair, so there is no transform
// and no migrate function; the bump makes a v24 binary refuse a v25 envelope
// instead of dropping a stage's recovery.
//
// Schema 26 (ADR 0074 decision 8): a docked part's mate (which port of which
// part it hangs on), the ends of it whose seam was made by docking in flight,
// the t card's port choice and the vessel's port aim. All additive and omitempty:
// a v25 save reads every composite as the legacy chain with no marks (the
// CraftID rule still decides what `space` may part), the t card on auto. No
// transform for those; the bump makes a v25 binary refuse the file instead of
// silently flattening a station's side visitors to a chain. One transform:
// migrateV25PayloadToV26 gives a Gateway already in a save HALO's new ports.
//
// Schema 27 (ADR 0079, typed points): Site.kind gains 4, SiteFix, a typed
// lat/lon with no LZs. No transform (a v26 save has no kind 4); the bump makes
// a v26 binary refuse the file instead of reading a point as a landing base.
//
// Schema 28 (#1169, comsat spacing): end_period_sec on a node and on a running
// burn, the orbital period that ends it, and Craft.deployed_by, the carrier that
// released the vessel with Y. All additive and omitempty: a v27 save has burns
// that end on their dv and comsats with no carrier on record, so there is no
// transform; the bump makes a v27 binary refuse the file instead of flying a
// spacing burn by its estimate.
//
// Schema 29 (ADR 0081): Craft.ascent, the launch autopilot, with the lit engine
// and throttle it flies on, Craft.recovery, the landing-reserve solver's
// memory, and a landing's spent correction look. Absent decodes to no ascent and the engine off, the
// truth for every earlier save, so there is no transform; the bump makes a v28
// binary refuse the file instead of dropping an ascent mid climb.
//
// #1135 bumps to v30 - Payload.view / map_view (ViewMode names) and zooms
// (Zoom Memory, keyed as focus and target are written), and Craft.launch_zoom.
// All additive: a v29 save names no view and opens in Follow on the active
// vessel with no remembered zooms, so there is no migrate function.
const SchemaVersion = 30

// AscentWire is spacecraft.AscentAutopilot on the wire (schema v29), plus what
// it flies on that a load otherwise resets: the lit engine, the throttle and
// the Falcon Heavy core hold. Cut is not here: the tick that sets it clears it.
type AscentWire struct {
	TargetAltM float64 `json:"target_alt_m"`
	PrimaryID  string  `json:"primary_id"`
	Normal     Vec3    `json:"normal"`
	Dir        Vec3    `json:"dir"`
	A          float64 `json:"a,omitempty"`
	B          float64 `json:"b,omitempty"`
	TGo        float64 `json:"tgo,omitempty"`
	PitchRad   float64 `json:"pitch_rad,omitempty"`
	Terminal   bool    `json:"terminal,omitempty"`
	Over       bool    `json:"over,omitempty"`
	SettleNano int64   `json:"settle_unix_nano,omitempty"`
	Settled    bool    `json:"settled,omitempty"`
	Coast      bool    `json:"coast,omitempty"`
	NodeID     uint64  `json:"node_id,omitempty"`
	Period     float64 `json:"period_sec,omitempty"`
	Burning    bool    `json:"burning,omitempty"`
	Rising     bool    `json:"rising,omitempty"`
	RiseNano   int64   `json:"rise_until_unix_nano,omitempty"`
	Air        bool    `json:"air,omitempty"`
	Kicked     bool    `json:"kicked,omitempty"`
	KickRad    float64 `json:"kick_rad,omitempty"`
	Lift       float64 `json:"lift,omitempty"`

	LitNano     int64   `json:"lit_since_unix_nano,omitempty"` // 0: engine off
	Throttle    float64 `json:"throttle"`
	CoreAutoOff bool    `json:"core_auto_off,omitempty"`
}

// LandingWire is spacecraft.LandingAutopilot on the wire (schema v22). Only
// state that cannot be re-derived is saved: the brake's pitch-up, track plane
// and stopping distance re-converge on the next tick.
type LandingWire struct {
	Engaged      bool    `json:"engaged,omitempty"`
	Nose         bool    `json:"nose,omitempty"` // fix E: additive in v22; absent = full autopilot
	Phase        int     `json:"phase,omitempty"`
	ROD          bool    `json:"rod,omitempty"`
	RODRateMps   float64 `json:"rod_rate_mps,omitempty"`
	ThrottleHeld bool    `json:"throttle_held,omitempty"`
	AimAlongM    float64 `json:"aim_along_m,omitempty"`
	AimAcrossM   float64 `json:"aim_across_m,omitempty"`
	NavAlongM    float64 `json:"nav_along_m,omitempty"`
	NavAcrossM   float64 `json:"nav_across_m,omitempty"`
	NavSeeded    bool    `json:"nav_seeded,omitempty"`
	NavFixed     bool    `json:"nav_fixed,omitempty"` // additive in v22 (ADR 0004: omitempty, no bump); absent = an update may still fire
	SawBoost     bool    `json:"saw_boost,omitempty"` // schema v29: a boostback was queued
	Corrected    bool    `json:"corrected,omitempty"` // schema v29: the one correction look is spent
}

// RaiseWire is spacecraft.RaiseOrder on the wire (StartAt as UnixNano).
type RaiseWire struct {
	TargetAltM  float64 `json:"target_alt_m"`
	StartAtNano int64   `json:"start_at_unix_nano,omitempty"`
	Started     bool    `json:"started,omitempty"`
	BatchID     uint64  `json:"batch_id,omitempty"`
}

// RendezvousPlan is spacecraft.RendezvousPlan on the wire (times as UnixNano).
type RendezvousPlan struct {
	NodeID           uint64  `json:"node_id,omitempty"`
	TriggerTimeNano  int64   `json:"trigger_time_nano"`
	ArrivalTimeNano  int64   `json:"arrival_time_nano"`
	SeparationM      float64 `json:"separation_m"`
	TargetCraftID    uint64  `json:"target_craft_id,omitempty"`
	TargetGhostOwner string  `json:"target_ghost_owner,omitempty"`
	Fired            bool    `json:"fired,omitempty"`
	BurnActive       bool    `json:"burn_active,omitempty"`
}

// File is the on-disk envelope.
//
// Meta (v0.26 / ADR 0033, schema v9 additive — NO bump, §J) is the
// saves-browser header: display name, wall-clock SavedAt, in-game
// epoch, active vessel, system. nil for legacy envelopes (the
// single-slot Save writer stamps none) — a v9 save lacking Meta still
// loads, and ReadHeader derives SavedAt from ClockT0 for ordering.
// SchemaVersion tracks the Payload shape; envelope-level bookkeeping
// rides along additively.
type File struct {
	Version         int     `json:"version"`
	Generator       string  `json:"generator"`
	ClockT0         int64   `json:"clock_t0"`
	BodyCatalogHash string  `json:"body_catalog_hash"`
	Meta            *Meta   `json:"meta,omitempty"`
	Payload         Payload `json:"payload"`
}

// Payload carries the live simulation state. Anything derivable from
// the catalog (Systems, Calculator) is reconstructed on Load.
//
// v0.8.1 / schema v5: `Craft *Craft` (singular pointer) replaced by
// `Crafts []Craft` (slice) + `ActiveCraftIdx`. Pre-v5 saves with a
// non-nil singular `Craft` field are translated by `migrateV4ToV5`
// in save_migrate.go on load.
type Payload struct {
	SystemIdx      int                `json:"system_idx"`
	SimTimeNano    int64              `json:"sim_time_unix_nano"`
	BaseStepNano   int64              `json:"base_step_nano"`
	WarpIdx        int                `json:"warp_idx"`
	Paused         bool               `json:"paused"`
	Focus          Focus              `json:"focus"`
	Target         *Target            `json:"target,omitempty"`   // v0.9.0+ unified target slot. nil pointer (zero/None) → omitted on the wire.
	NavMode        int                `json:"nav_mode,omitempty"` // v0.9.3+ KSP-style SAS reference frame. NavOrbit=0 omitted; older saves load with NavOrbit.
	Craft          *Craft             `json:"craft,omitempty"`    // v1–v4 singular form; migrated to Crafts on load.
	Crafts         []Craft            `json:"crafts,omitempty"`
	ActiveCraftIdx int                `json:"active_craft_idx,omitempty"`
	NextCraftID    uint64             `json:"next_craft_id,omitempty"` // v0.14.x / schema v7: monotonic craft-ID counter (ADR 0012).
	NameCounters   map[string]uint64  `json:"name_counters,omitempty"` // schema v17 (ADR 0059 decision 7): highest number handed out per name prefix.
	GameFolder     string             `json:"game_folder,omitempty"`   // schema v19: Flight Recording folder of this game.
	Sites          []Site             `json:"sites,omitempty"`         // schema v21 (ADR 0066): your own flags and wrecks.
	NextSiteID     uint64             `json:"next_site_id,omitempty"`  // schema v21: monotonic site-id counter.
	SaveID         string             `json:"save_id,omitempty"`       // #891: identity of this game for the session site ledger. Additive omitempty, no schema bump; an older save gets one on load.
	NextNodeID     uint64             `json:"next_node_id,omitempty"`  // v0.16: monotonic node-ID counter (ADR 0016). Additive omitempty, no schema bump; EnsureNodeIDs reprimes on load.
	Nodes          []Node             `json:"nodes,omitempty"`
	ActiveBurn     *ActiveBurn        `json:"active_burn,omitempty"`
	Missions       []missions.Mission `json:"missions,omitempty"`
	View           string             `json:"view,omitempty"`     // schema v30 (#1135): the view the game was saved in.
	MapView        string             `json:"map_view,omitempty"` // schema v30: the map projection under View, where its key leads back.
	Zooms          []ZoomMemory       `json:"zooms,omitempty"`    // schema v30: sim.World.Zooms.
}

// ZoomMemory is sim.ZoomEntry on the wire (schema v30).
type ZoomMemory struct {
	SystemIdx int     `json:"system_idx"`
	Focus     Focus   `json:"focus"`
	Target    *Target `json:"target,omitempty"`
	Proximity bool    `json:"proximity,omitempty"`
	Chase     bool    `json:"chase,omitempty"`
	Zoom      float64 `json:"zoom"`
}

// Focus mirrors sim.Focus by value.
type Focus struct {
	Kind    int `json:"kind"`
	BodyIdx int `json:"body_idx"`
}

// Target mirrors sim.Target by value. v0.9.0+. The zero value
// (Kind=0=TargetNone, BodyIdx=0) is suppressed by the payload's
// `omitempty` tag, so saves predating v0.9.0 round-trip without
// writing the field — and load fills sim.World.Target with the zero
// value, matching pre-target behaviour.
//
// CraftID (v0.14.x / schema v7, ADR 0012) is the target craft's stable
// Spacecraft.ID. CraftIdx is the retired pre-v7 0-based slate index,
// retained only to read v6 saves; migrateV6PayloadToV7 converts it to
// CraftID. v7 saves write CraftID and leave CraftIdx zero.
//
// GhostOwner (#294 fix, additive/omitempty — no schema bump) carries a
// TargetGhost's remote-player fingerprint. A ghost target used to
// normalise to no-target on save (the owner fingerprint was never
// wired onto this struct at all), which was invisible in single-player
// but meant a guest's cross-player rendezvous lock silently vanished
// on every reconnect that round-tripped through disk — most visibly
// the [u] restart-to-adopt flow. See CraftToWire/CraftFromWire.
type Target struct {
	Kind       int    `json:"kind"`
	BodyIdx    int    `json:"body_idx,omitempty"`
	CraftIdx   int    `json:"craft_idx,omitempty"` // pre-v7 (read-only for migration)
	CraftID    uint64 `json:"craft_id,omitempty"`  // v7+ stable ID
	GhostOwner string `json:"ghost_owner,omitempty"`
	SiteID     uint64 `json:"site_id,omitempty"` // schema v21 (ADR 0066)
	LZ         int    `json:"lz,omitempty"`      // schema v24 (ADR 0068): 0 = auto
	Port       string `json:"port,omitempty"`    // schema v26 (ADR 0074): the t card's port, "" = auto
}

// MateWire is spacecraft.DockMate on the wire (schema v26).
type MateWire struct {
	End     string `json:"end"`
	Host    int    `json:"host"`
	HostEnd string `json:"host_end"`
}

// LZClaimWire is spacecraft.LZClaim on the wire (schema v24).
type LZClaimWire struct {
	Owner  string `json:"owner,omitempty"`
	SiteID uint64 `json:"site_id"`
	N      int    `json:"n"`
}

// Site is sim.Site on the wire (schema v21).
type Site struct {
	ID            uint64   `json:"id"`
	Body          string   `json:"body"`
	System        string   `json:"system"`
	LatDeg        float64  `json:"lat_deg"`
	LonDeg        float64  `json:"lon_deg"`
	Kind          int      `json:"kind,omitempty"`
	Name          string   `json:"name"`
	CraftID       uint64   `json:"craft_id,omitempty"`
	Owner         string   `json:"owner,omitempty"`
	PlantedAtNano int64    `json:"planted_at_nano,omitempty"`
	UpdatedAtNano int64    `json:"updated_at_nano,omitempty"`
	LZCount       int      `json:"lz_count,omitempty"` // schema v24 (ADR 0068): absent = one LZ
	LZNames       []string `json:"lz_names,omitempty"`
}

// Vec3 is the wire form of orbital.Vec3.
type Vec3 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

// Craft mirrors spacecraft.Spacecraft. Primary is referenced by ID;
// the rehydrated value is looked up across loaded systems on Load.
//
// Monoprop / MonopropCapacity / RCSThrust / RCSIsp (v0.8.0+, schema
// v4) are omitempty so v1–v3 saves round-trip cleanly: absent → 0.0
// in JSON, populated from spacecraft.DefaultRCSLoadout(DryMass) at
// load time so older saves inherit RCS without a migration.
//
// Stages (v0.9.1+, schema v6) is the source of truth for propulsion
// + mass. Pre-v6 saves omit the field; the load path wraps the v5
// flat fields (DryMass / Fuel / Isp / Thrust / Monoprop / etc.)
// into a single-element Stages slice via migrateV5Craft so the
// rehydrated Spacecraft has Stages populated regardless of save
// vintage. The flat fields stay on the wire for v6 too — they're
// derived shadow-mirror values that round-trip with the same numbers
// SyncFields would compute, so a v6 save loaded into a hypothetical
// v5 reader (none in production, but possible for tooling) would
// still see a coherent craft.
type Craft struct {
	ID               uint64  `json:"id,omitempty"`         // v0.14.x / schema v7: stable Spacecraft.ID (ADR 0012). Pre-v7 saves omit it; migrateV6PayloadToV7 assigns one per slate position.
	SystemIdx        int     `json:"system_idx,omitempty"` // v0.16 / schema v8: per-Vessel System binding (ADR 0015). Index into the name-sorted-Sol-first systems. Sol=0 omitted. Pre-v8 saves derive it from PrimaryID via migrateV7PayloadToV8. Distinct from Payload.SystemIdx (the world-level viewed system).
	Name             string  `json:"name"`
	DryMass          float64 `json:"dry_mass"`
	Fuel             float64 `json:"fuel"`
	Isp              float64 `json:"isp"`
	Thrust           float64 `json:"thrust"`
	PrimaryID        string  `json:"primary_id"`
	R                Vec3    `json:"r"`
	V                Vec3    `json:"v"`
	M                float64 `json:"m"`
	Monoprop         float64 `json:"monoprop,omitempty"`
	MonopropCapacity float64 `json:"monoprop_capacity,omitempty"`
	RCSThrust        float64 `json:"rcs_thrust,omitempty"`
	RCSIsp           float64 `json:"rcs_isp,omitempty"`
	LoadoutID        string  `json:"loadout_id,omitempty"`
	Role             string  `json:"role,omitempty"`
	Glyph            string  `json:"glyph,omitempty"`
	Color            string  `json:"color,omitempty"`
	// v0.9.1+: per-stage breakdown, bottom-first. omitempty so pre-
	// v6 saves don't write the field and v6 saves of single-stage
	// craft still wire it out for consumers that want stage-level
	// detail.
	Stages []Stage `json:"stages,omitempty"`
	// v0.8.3+: docked-composite components for Undock to restore.
	// Empty for non-composite craft.
	DockedComponents []DockedComponent `json:"docked_components,omitempty"`
	// NewestSeam (schema v20, ADR 0063 §4): where the block docked last begins.
	// Absent decodes to 0, which reads as the last component.
	NewestSeam int `json:"newest_seam,omitempty"`
	// PortAim (schema v26, ADR 0074 decision 5): the port of this vessel the
	// active target aims at, so a reload keeps the aim the t card showed.
	PortAim string `json:"port_aim,omitempty"`
	// v0.8.1+ — per-craft burn state. Pre-v5 saves had Nodes /
	// ActiveBurn / etc. on the Payload (one shared list); the
	// migration on load splits the singular into the active craft's
	// fields.
	Nodes        []Node      `json:"nodes,omitempty"`
	ActiveBurn   *ActiveBurn `json:"active_burn,omitempty"`
	AttitudeMode int         `json:"attitude_mode,omitempty"`
	EngineMode   int         `json:"engine_mode,omitempty"`

	// Target (v0.9.3 polish): per-craft target binding. Pre-polish
	// saves had a single payload-level Target; the load path now
	// migrates that into the active craft's slot when no per-craft
	// targets are present. omitempty so legacy saves with no target
	// AND fresh untargeted craft both round-trip without writing the
	// field.
	Target *Target `json:"target,omitempty"`

	// PitchTrim (v0.9.2+, schema v6 additive): signed pitch-trim
	// offset in radians applied on top of the active BurnMode.
	// omitempty so legacy saves with no trim load with PitchTrim=0
	// (= no trim, the v0.9.2-pre behaviour).
	PitchTrim float64 `json:"pitch_trim,omitempty"`

	// HeadingTrim (v0.42+, schema v10 -> v11, ADR 0049 decision 8):
	// signed heading offset in radians from due east (PitchTrim's own
	// "zero means no trim" shape, not an absolute bearing — see
	// spacecraft.Spacecraft.HeadingTrim's doc comment). omitempty so
	// legacy saves (and any pre-v11 save, which carries no such key
	// at all) load with HeadingTrim=0, which under this shape already
	// IS the ADR's due-east default — no migration transform needed,
	// same precedent as PitchTrim's own omitempty comment above.
	HeadingTrim float64 `json:"heading_trim,omitempty"`

	// SiteTrimBack (additive, omitempty): see spacecraft.Spacecraft.
	SiteTrimBack bool `json:"site_trim_back,omitempty"`

	// RendezvousPlan (schema v13 -> v14, Wave B review MEDIUM 2): the last
	// Rendezvous Burn planted from the picker, kept after the node fires.
	// Absent (nil) for any vessel with no plan, including every pre-v14 save.
	RendezvousPlan *RendezvousPlan `json:"rendezvous_plan,omitempty"`

	// CurrentAttitudeDir (v0.10.0+, schema v6 additive): the craft's
	// physical nose unit vector. Slew makes attitude load-bearing —
	// a craft can be caught mid-slew — so the real nose must round-
	// trip or a reload teleports it. Pre-v0.10.0 saves lack the key →
	// decodes to a zero Vec3 → the slew integrator's first-tick snap
	// guard seeds it from the commanded direction (no teleport, no
	// slew-from-garbage). No schema bump (additive). SlewRate is NOT
	// persisted — it is re-derived from the loadout on load.
	CurrentAttitudeDir Vec3 `json:"current_attitude_dir,omitempty"`

	// Landed (v0.9.2+, schema v6 additive): true when the craft is
	// parked on its primary's surface co-rotating with the ground.
	// Pre-v0.9.2 saves load with Landed=false (= normal integration,
	// the v0.9.2-pre behaviour).
	Landed bool `json:"landed,omitempty"`

	// LaunchLatDeg / LaunchLonDeg (v0.9.2+, schema v6 additive):
	// body-fixed (lat, lon) of the launchpad spawn. Only meaningful
	// when Landed=true.
	LaunchLatDeg float64 `json:"launch_lat_deg,omitempty"`
	LaunchLonDeg float64 `json:"launch_lon_deg,omitempty"`

	// HasLaunchSite (schema v15, #611): true when LaunchLatDeg/LaunchLonDeg
	// are a real launch pad rather than the zero value of an orbit spawn.
	// The launch view shows a downrange figure only when set. Schema <15
	// saves are backfilled by migrateV14PayloadToV15.
	HasLaunchSite bool `json:"has_launch_site,omitempty"`

	// BoosterThrottle (ADR 0058, schema v16): the liquid boosters' own
	// throttle. A pointer because 0 (boosters cut) is a real value; nil
	// follows the core. The throttle target is session state, not saved.
	BoosterThrottle *float64 `json:"booster_throttle,omitempty"`

	// BatchID / BatchLead / BatchClampExemptUntilNano / Raise (ADR 0059
	// decisions 4, 6, 8, schema v17). Absent decodes to no batch, no
	// exemption, no order.
	// LiftoffSimTime (schema v18, ADR 0062): UnixNano, absent = never lifted off.
	LiftoffSimTimeNano int64 `json:"liftoff_sim_time,omitempty"`

	BatchID                   uint64       `json:"batch_id,omitempty"`
	BatchLead                 bool         `json:"batch_lead,omitempty"`
	DeployedBy                uint64       `json:"deployed_by,omitempty"` // schema v28 (#1169): the carrier that released it with Y
	BatchClampExemptUntilNano int64        `json:"batch_clamp_exempt_until_unix_nano,omitempty"`
	Raise                     *RaiseWire   `json:"raise,omitempty"`
	Landing                   *LandingWire `json:"landing,omitempty"` // schema v22 (ADR 0067)
	Ascent                    *AscentWire  `json:"ascent,omitempty"`  // schema v29 (ADR 0081)
	// Recovery (schema v29) is the landing-reserve solver's memory, only for a
	// vessel saved mid ascent with its engine lit; never on a handed-over one.
	Recovery   *sim.RecoveryMemory `json:"recovery,omitempty"`
	LZClaim    *LZClaimWire        `json:"lz_claim,omitempty"`    // schema v24 (ADR 0068): absent = no claim
	NavMode    int                 `json:"nav_mode,omitempty"`    // schema v23 (ADR 0067 P22): this vessel's navball frame; ORBIT=0 omitted
	LaunchZoom float64             `json:"launch_zoom,omitempty"` // schema v30 (#1135): Spacecraft.LaunchZoom

	// Crashed / CanSoftLand / OnPad / LandedLatDeg / LandedLonDeg
	// (v0.11.4+, schema v6 additive — no bump, per ADR 0004). All
	// `omitempty`-default-false so pre-v0.11.4 saves round-trip
	// cleanly: existing in-flight vessels load with Crashed=false /
	// CanSoftLand=false / OnPad=false (= normal integration, no
	// soft-land qualification, no auto-route gate), which matches
	// pre-lifecycle behaviour. New vessels saved with these set
	// restore the destructive / soft-landed / on-pad state on load.
	Crashed      bool    `json:"crashed,omitempty"`
	CanSoftLand  bool    `json:"can_soft_land,omitempty"`
	OnPad        bool    `json:"on_pad,omitempty"`
	LandedLatDeg float64 `json:"landed_lat_deg,omitempty"`
	LandedLonDeg float64 `json:"landed_lon_deg,omitempty"`

	// ChuteState (v0.12 Slice 3 / ADR 0008, schema v6 additive — no
	// bump): the runtime parachute deploy state (0=Stowed, 1=Armed,
	// 2=Deployed). omitempty so pre-Slice-3 saves round-trip without
	// the field: absent ⇒ 0 ⇒ Stowed, correct for any vessel saved
	// before this slice. The per-Stage HasParachute capability rides
	// the Stage DTO; SyncFields re-derives the flat Spacecraft mirror.
	ChuteState int `json:"chute_state,omitempty"`

	// DecouplePlan (v0.12 Slice 2 / ADR 0007, schema v6 additive — no
	// bump): the remaining bottom-up staging group sizes. omitempty so
	// pre-v0.12 saves and craft with no plan (the common single-pop
	// case) round-trip without writing the field: absent ⇒ nil ⇒
	// single-pop. Persisted (not derived from the catalog) so a
	// mission saved mid-staging — e.g. an Apollo Stack with S-IC
	// already dropped, plan [1,1,2] remaining — restores the correct
	// grouping for the still-pending LM extraction.
	DecouplePlan []int `json:"decouple_plan,omitempty"`
}

// Stage mirrors spacecraft.Stage on the wire. v0.9.1+. All numeric
// fields are omitempty so a single-stage craft with default RCS pool
// + zero monoprop residual still serialises compactly.
type Stage struct {
	LoadoutID            string  `json:"loadout_id,omitempty"`
	Name                 string  `json:"name,omitempty"`
	Glyph                string  `json:"glyph,omitempty"`
	Color                string  `json:"color,omitempty"`
	DryMass              float64 `json:"dry_mass,omitempty"`
	FuelMass             float64 `json:"fuel_mass,omitempty"`
	FuelCapacity         float64 `json:"fuel_capacity,omitempty"`
	Thrust               float64 `json:"thrust,omitempty"`
	Isp                  float64 `json:"isp,omitempty"`
	MonopropMass         float64 `json:"monoprop_mass,omitempty"`
	MonopropCap          float64 `json:"monoprop_cap,omitempty"`
	RCSThrust            float64 `json:"rcs_thrust,omitempty"`
	RCSIsp               float64 `json:"rcs_isp,omitempty"`
	BallisticCoefficient float64 `json:"ballistic_coefficient,omitempty"`

	// CanSoftLand (v0.11.4-followup, schema v6 additive — no bump
	// per ADR 0004): per-Stage soft-land flag, round-tripped on the
	// wire so a saved Falcon-9 S1 (or Apollo-Stack Lander stage)
	// loads with the right surface-arrival-predicate gate even after
	// SyncFields re-derives the flat Spacecraft.CanSoftLand mirror.
	// Pre-v0.11.4 saves load with the field absent → default-false,
	// which matches every pre-v0.11.4 catalog stage.
	CanSoftLand bool `json:"can_soft_land,omitempty"`

	// HasParachute (v0.12 Slice 3 / ADR 0008, schema v6 additive — no
	// bump): per-Stage parachute capability, round-tripped on the wire
	// so a saved capsule (or the Apollo CSM stage) loads with the right
	// chute-route gate after SyncFields re-derives the flat
	// Spacecraft.HasParachute mirror. Pre-Slice-3 saves load with the
	// field absent → default-false, matching every pre-Slice-3 stage.
	HasParachute bool `json:"has_parachute,omitempty"`

	// CommandSource / Antenna (v0.23 / ADR 0027, schema v9 additive — NO
	// bump): per-Stage comms attributes, round-tripped so a saved probe
	// or relay sat reloads with its connectivity role intact. Pre-comms
	// saves load with these absent → empty, and the load-time
	// EnsureCommandSource backfill stamps a default command source on the
	// surviving core so old vessels stay controllable.
	//
	// AntennaRangeM is a rated range in metres (v0.22.x combinability model,
	// ADR 0027 §2 amendment), renamed from the original antenna_power_w. A
	// pre-amendment save carries antenna_power_w (now an ignored key) → this
	// field loads as 0; wireStagesToSim backfills the rated range from the
	// antenna kind so those saves keep working without a schema bump.
	CommandSource string  `json:"command_source,omitempty"`
	AntennaKind   string  `json:"antenna_kind,omitempty"`
	AntennaRangeM float64 `json:"antenna_range_m,omitempty"`

	// Ports (ADR 0056 decision 7, schema v15): the stage's own docking
	// ports. Authoritative after load: a stage with no "ports" key has no
	// port. Schema <15 saves are backfilled by migrateV14PayloadToV15.
	Ports []PortWire `json:"ports,omitempty"`

	// CargoKg / HoldKg / CargoHold (ADR 0057 decision 5.6, schema v15
	// additive: NO bump, by ADR 0004's rule for omitempty additions): the
	// stage's cargo to deliver, what its Cargo Hold has received, and the
	// hold flag. Absent decodes to 0 / false, exactly the truth for every
	// stage saved before cargo existed, so there is nothing to migrate.
	CargoKg   float64 `json:"cargo_kg,omitempty"`
	HoldKg    float64 `json:"hold_kg,omitempty"`
	CargoHold bool    `json:"cargo_hold,omitempty"`

	// NavSigmaAlongM / NavSigmaAcrossM (ADR 0067 decision 3, schema 23
	// additive, NO bump: omitempty): the landing computer's no-link error, so
	// a VAB-built, edited or loadout-less stack keeps its era. Absent = 0 =
	// the catalog-run fallback in Spacecraft.NavSigma.
	NavSigmaAlongM  float64 `json:"nav_sigma_along_m,omitempty"`
	NavSigmaAcrossM float64 `json:"nav_sigma_across_m,omitempty"`

	// LitWithAbove (ADR 0058, schema v16): the Booster mark. Absent = serial.
	LitWithAbove bool `json:"lit_with_above,omitempty"`

	// LandingThrottle (ADR 0069 decision 10, additive, NO bump: omitempty):
	// the one-burn landing mark. Absent = 0 = unmarked, the schedule landing.
	LandingThrottle float64 `json:"landing_throttle,omitempty"`

	// SuperThrust / SuperIsp (ADR 0069 decision 6, additive, NO bump: omitempty):
	// the SuperDraco engine of a Dragon. Absent = none.
	SuperThrust float64 `json:"super_thrust,omitempty"`
	SuperIsp    float64 `json:"super_isp,omitempty"`

	// RecoverMode / RecoverSiteID / HeldKg / BoosterHalf (ADR 0069 decisions 11,
	// 12, 15, schema 25): the pad's recovery choice for this stage, the reserve
	// held at cutoff, and the booster-half mark. Absent = none / 0 / false.
	RecoverMode   int     `json:"recover_mode,omitempty"`
	RecoverSiteID uint64  `json:"recover_site_id,omitempty"`
	HeldKg        float64 `json:"held_kg,omitempty"`
	BoosterHalf   bool    `json:"booster_half,omitempty"`

	// ThrustVac / IspSL / IspVac (ADR 0070, schema 25): the engine's catalog
	// figures, so a stage the catalog does not name (a VAB-built one) keeps its
	// Isp curve across a reload. Absent = flat, or looked up by RestoreEngine.
	ThrustVac float64 `json:"thrust_vac,omitempty"`
	IspSL     float64 `json:"isp_sl,omitempty"`
	IspVac    float64 `json:"isp_vac,omitempty"`
}

// PortWire mirrors spacecraft.PartPort on the wire.
type PortWire struct {
	End string `json:"end"`
}

// Node mirrors sim.ManeuverNode. Event (v0.6.0+, schema v2) is
// omitempty so v1 saves round-trip cleanly: the field is absent on
// disk and unmarshals to zero (TriggerAbsolute), which matches the
// pre-v0.6 behaviour. v2 saves with non-zero Event encode the integer
// directly. Throttle (v0.7.6+, schema v4) is omitempty so v1–v3
// saves round-trip cleanly — absent → 0.0 in JSON, mapped to 1.0
// (full throttle, the prior universal behaviour) in worldFromPayload.
type Node struct {
	TriggerTimeNano int64   `json:"trigger_time_unix_nano"`
	Mode            int     `json:"mode"`
	DV              float64 `json:"dv"`
	DurationNano    int64   `json:"duration_nano"`
	PrimaryID       string  `json:"primary_id"`
	Event           int     `json:"event,omitempty"`
	// Engine (R9, additive under schema 25, no bump): the engine the burn was planned for; absent = main, then the load rule.
	Engine   int     `json:"engine,omitempty"`
	Throttle float64 `json:"throttle,omitempty"`
	// TargetCraftIdx is the retired pre-v7 one-based slate idx the node
	// was bound to. Retained only to read v6 saves; migrateV6PayloadToV7
	// converts it to TargetCraftID.
	TargetCraftIdx int `json:"target_craft_idx,omitempty"`
	// ID (v0.16, ADR 0016) is the node's stable identity. Additive
	// omitempty — older saves omit it and load as 0; EnsureNodeIDs
	// back-fills on load. No schema bump (same precedent as PlaneChangeRad).
	ID uint64 `json:"id,omitempty"`
	// TargetCraftID (v0.14.x / schema v7, ADR 0012) is the bound target
	// craft's stable Spacecraft.ID. Zero = no target. v7 saves write
	// this and leave TargetCraftIdx zero.
	TargetCraftID uint64 `json:"target_craft_id,omitempty"`
	// PlaneChangeRad (v0.12.x, schema v6 additive) — the signed rotation
	// angle for a BurnPlaneChange node (the `I` inclination plant + the
	// Slice 5 split-strategy plane change). Pre-v0.12 saves omit it;
	// absent → 0, the correct value for non-plane-change nodes. Was
	// dropped on save before v0.12 (a latent v0.10.4 gap); the split
	// strategy makes it load-bearing, so it now round-trips.
	PlaneChangeRad float64 `json:"plane_change_rad,omitempty"`
	// BurnDirUnit (v0.12.x, schema v6 additive) — the captured inertial
	// thrust direction for a BurnVector node (the fused-Lambert combined
	// departure). Additive/omitempty, following the CurrentAttitudeDir
	// precedent; absent → zero vector for non-BurnVector nodes. No migration.
	BurnDirUnit Vec3 `json:"burn_dir_unit,omitempty"`
	// AdvisoryKey (#293, additive omitempty) mirrors
	// spacecraft.ManeuverNode.AdvisoryKey — which single-keystroke
	// advisory planter ("rendezvous-nudge" / "circularize") planted this
	// node, so a repeat press still replaces its own reloaded node
	// instead of stacking behind it. Absent → "", the correct value for
	// every node type that predates this field. No migration.
	AdvisoryKey string `json:"advisory_key,omitempty"`
	// TargetGhostOwner (#294 review finding 5, additive omitempty) mirrors
	// spacecraft.ManeuverNode.TargetGhostOwner — the remote player's
	// fingerprint a target-relative node was planted against. Used to be
	// dropped unconditionally on save (DropGhostRef in CraftToWire) on the
	// same now-reversed theory as Target.GhostOwner: the fingerprint IS
	// meaningful within the session it was set in, and a reconnect that
	// re-latches Craft.Target back onto the same ghost should re-latch a
	// planted node's target too, instead of leaving the node's ref silently
	// zeroed while the standing target lock recovers around it. Absent → "",
	// harmless on every save predating this field (a local-craft or
	// untargeted node's TargetGhostOwner was always "").
	TargetGhostOwner string `json:"target_ghost_owner,omitempty"`
	// RendezvousArrivalSec / RendezvousOrbitLabel / RendezvousLaps (ADR 0045 S7,
	// #400, additive omitempty) mirror spacecraft.ManeuverNode's fields of
	// the same name — the Rendezvous Planner plan a planted Rendezvous Burn
	// node carries, so a reloaded save's node still lets Engage commit to
	// the plan's own arrival (RendezvousCommitWithPlan's Source 2)
	// instead of losing it. Absent → the zero value, correct for every
	// node type that predates this field (including every non-Rendezvous-
	// Burn node). These carried meeting_* keys through schema v11; v12
	// renamed them (see save_migrate_v11_to_v12.go).
	RendezvousArrivalSec float64 `json:"rendezvous_arrival_sec,omitempty"`
	RendezvousOrbitLabel string  `json:"rendezvous_orbit_label,omitempty"`
	RendezvousLaps       int     `json:"rendezvous_laps,omitempty"`

	// Read-only shadows of the schema v11 keys, so an old envelope's values
	// decode instead of being dropped as unknown keys. Never written:
	// FoldLegacyMeetingKeys moves them into the fields above and zeroes
	// them, so omitempty keeps them off disk. Load runs it via
	// migrateV11PayloadToV12; the server's parked dock payloads run it in
	// relay.craftFromWire. Remove with the migration.
	V11MeetingArrivalSec float64 `json:"meeting_arrival_sec,omitempty"`
	V11MeetingPlaceLabel string  `json:"meeting_place_label,omitempty"`
	V11MeetingLaps       int     `json:"meeting_laps,omitempty"`
	// EndPeriodSec (schema v28, #1169): the orbital period, in seconds, that
	// ends this burn; absent = it ends on dv.
	EndPeriodSec float64 `json:"end_period_sec,omitempty"`
}

// DockedComponent mirrors spacecraft.DockedComponent. v0.8.3+.
type DockedComponent struct {
	Name             string  `json:"name"`
	LoadoutID        string  `json:"loadout_id,omitempty"`
	Role             string  `json:"role,omitempty"`
	Glyph            string  `json:"glyph,omitempty"`
	Color            string  `json:"color,omitempty"`
	DryMass          float64 `json:"dry_mass"`
	FuelCapacity     float64 `json:"fuel_capacity,omitempty"`
	MonopropCapacity float64 `json:"monoprop_capacity,omitempty"`
	Isp              float64 `json:"isp,omitempty"`
	Thrust           float64 `json:"thrust,omitempty"`
	RCSThrust        float64 `json:"rcs_thrust,omitempty"`
	RCSIsp           float64 `json:"rcs_isp,omitempty"`
	// CanSoftLand / HasParachute (v0.12 Slice 3 / ADR 0008, schema v6
	// additive — no bump): the surface-arrival capability flags, so a
	// composite saved with a chute-bearing or soft-land component
	// restores those capabilities on undock after reload. omitempty;
	// absent → false, matching pre-Slice-3 components.
	CanSoftLand  bool `json:"can_soft_land,omitempty"`
	HasParachute bool `json:"has_parachute,omitempty"`
	// Stages (v0.12 / ADR 0009, schema v6 additive — no bump): the
	// component's full per-stage breakdown, so a multi-stage docked
	// component (the Apollo LM = Descent + Ascent, or the SM+CM core
	// after transposition) round-trips and Undock can rebuild it as a
	// multi-stage craft. omitempty; absent → nil, which makes
	// sim.Undock fall back to the legacy single-stage rebuild —
	// matching every pre-ADR-0009 composite.
	Stages []Stage `json:"stages,omitempty"`
	// Owner / CraftID (v0.28 S5, ADR 0034 cross-player docking): the
	// component's ownership provenance. Owner is a guest player's
	// fingerprint when this component rides in the docker's stack; empty
	// for a same-player composite. CraftID is the component's pre-dock
	// stable ID, handed back on cross-player undock. Additive omitempty,
	// no schema bump — absent → "" / 0, exactly a single-World composite,
	// so every pre-v0.28 save and all local docking round-trips unchanged.
	Owner   string `json:"owner,omitempty"`
	CraftID uint64 `json:"craft_id,omitempty"`
	// AttitudeMode (schema v20, ADR 0063 §7): the hold the piece flew the tick
	// before the latch. A pointer so an absent key (an older save) stays nil,
	// which the undock reads as Inertial, never as Prograde (0).
	AttitudeMode *int `json:"attitude_mode,omitempty"`
	// Mate / DockedEnds (schema v26, ADR 0074 decision 8): where the part hangs
	// in the stack and which of its ends were docked in flight.
	Mate       *MateWire `json:"mate,omitempty"`
	DockedEnds []string  `json:"docked_ends,omitempty"`
}

// ActiveBurn mirrors sim.ActiveBurn. Throttle (v0.7.6+, schema v4)
// is omitempty so v1–v3 saves with an in-flight burn round-trip
// cleanly: absent → 0.0 unmarshals → world.go's stepThrust defaults
// to 1.0 (the universal pre-v0.7.6 behaviour).
type ActiveBurn struct {
	Engine      int     `json:"engine,omitempty"` // as Node.Engine
	Mode        int     `json:"mode"`
	DVRemaining float64 `json:"dv_remaining"`
	EndTimeNano int64   `json:"end_time_unix_nano"`
	PrimaryID   string  `json:"primary_id"`
	Throttle    float64 `json:"throttle,omitempty"`
	// TargetCraftIdx — retired pre-v7 slate idx (see Node.TargetCraftIdx);
	// read-only for v6 migration. TargetCraftID (v7+, ADR 0012) is the
	// burn's bound target stable ID, mirrored onto in-flight finite burns
	// so a save mid-rendezvous-burn reloads still tracking its target.
	TargetCraftIdx int    `json:"target_craft_idx,omitempty"`
	TargetCraftID  uint64 `json:"target_craft_id,omitempty"`
	// PlaneChangeRad / BurnDirUnit (v0.12.x, schema v6 additive) — mirror
	// the ManeuverNode fields onto an in-flight burn so a save mid
	// plane-change / BurnVector burn reloads with the direction intact.
	PlaneChangeRad float64 `json:"plane_change_rad,omitempty"`
	BurnDirUnit    Vec3    `json:"burn_dir_unit,omitempty"`
	// TargetGhostOwner (#294 review finding 5, additive omitempty) mirrors
	// the Node field above onto a running burn, for the same reason: a
	// reconnect mid an in-flight target-relative finite burn should
	// re-latch the burn's own ref, not just Craft.Target.
	TargetGhostOwner string `json:"target_ghost_owner,omitempty"`
	// PlannedDV (ADR 0048, additive omitempty) mirrors the spacecraft
	// field: the firing node's original Δv, kept for the burn-finished
	// Event Flash's wording. Absent (zero) on a save written before this
	// field existed — CraftFromWire falls back to DVRemaining in that
	// case (#447 review finding 8: a bare zero here would otherwise read
	// as "node 1 burned — 0 m/s", a false statement about a burn that
	// just delivered real Δv, not merely a less precise one), and
	// app.go's flash drops the "— N m/s" clause entirely if even that
	// fallback comes back 0. No migration needed either way.
	PlannedDV float64 `json:"planned_dv,omitempty"`
	// NodeIndex (ADR 0048, additive omitempty) mirrors the spacecraft
	// field: the firing node's 0-based ordinal, for the "node #N" wording
	// on the finish flash. Absent (zero) on an older save reads as "node
	// 1" — a guess, not a migration hazard; nothing downstream trusts
	// this index for anything but display text.
	NodeIndex int `json:"node_index,omitempty"`
	// EndPeriodSec (schema v28) mirrors the Node field onto a running burn.
	EndPeriodSec float64 `json:"end_period_sec,omitempty"`
}

// Errors returned by Load.
var (
	ErrSchemaMismatch  = errors.New("save: schema version mismatch")
	ErrCatalogMismatch = errors.New("save: written against another body catalog")
	ErrCraftPrimary    = errors.New("save: vessel primary not found in loaded systems")
)

// DefaultPath returns the platform-appropriate save path. Honors
// $XDG_STATE_HOME on linux/macOS; falls back to ~/.local/state. Windows
// users can set $XDG_STATE_HOME explicitly.
func DefaultPath() (string, error) {
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "terminal-space-program", "save.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".local", "state", "terminal-space-program", "save.json"), nil
}

// Save serialises w to path, creating parent directories as needed.
// Atomic on POSIX: writes to a sibling tmpfile and renames into place.
//
// This is the legacy single-slot writer — it stamps no Meta, keeping
// the pre-v0.26 envelope shape byte-compatible for downgraded
// binaries (ADR 0033 §G leaves the old save.json untouched as a
// safety net). The saves-directory lanes (saves.go) stamp Meta via
// the same buildFile + writeFileAtomic path.
func Save(w *sim.World, path string) error {
	f, err := buildFile(w, nil)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, f)
}

// buildFile assembles the on-disk envelope for w, stamping the given
// Meta header (nil for the legacy Meta-less shape).
func buildFile(w *sim.World, meta *Meta) (File, error) {
	hash, err := bodies.CatalogHash()
	if err != nil {
		return File{}, err
	}
	return File{
		Version:         SchemaVersion,
		Generator:       fmt.Sprintf("tsp %s", version.Version),
		ClockT0:         time.Now().UnixNano(),
		BodyCatalogHash: hash,
		Meta:            meta,
		Payload:         payloadFromWorld(w),
	}, nil
}

// writeFileAtomic marshals the envelope and writes it via the shared
// tmp + atomic-rename path — every saves-directory writer reuses this
// (ADR 0033: no new write mechanics).
func writeFileAtomic(path string, f File) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal save: %w", err)
	}
	return writeAtomic(path, data)
}

// writeAtomic writes data to path atomically on POSIX: parent dirs
// created, sibling tmpfile, rename into place.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create save dir: %w", err)
	}
	// shortcut: no directory fsync after the rename (guards losing the rename, not truncation); add if a lost autosave bites.
	return atomicfile.Write(path, data, 0o644)
}

// Load reads path, validates the envelope, and returns a fresh World
// hydrated from the payload. Errors with ErrSchemaMismatch on version
// drift, ErrCatalogMismatch on body-catalog drift, or ErrCraftPrimary
// when the craft references a primary that no longer exists.
func Load(path string) (*sim.World, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read save: %w", err)
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse save: %w", err)
	}
	// v0.6.0: accept any version in [1, SchemaVersion]. New fields land
	// on the wire as omitempty / zero-value-defaulting, so older saves
	// just unmarshal with the defaults. Bumps that need real migration
	// should switch on f.Version explicitly here.
	if f.Version < 1 || f.Version > SchemaVersion {
		return nil, fmt.Errorf("%w: got %d, want 1..%d", ErrSchemaMismatch, f.Version, SchemaVersion)
	}
	systems, err := bodies.LoadAll()
	if err != nil {
		return nil, err
	}
	currentHash, err := bodies.CatalogHash()
	if err != nil {
		return nil, err
	}
	if f.BodyCatalogHash != currentHash {
		return nil, ErrCatalogMismatch
	}
	// v0.14.x / schema v7 (ADR 0012): pre-v7 saves bind targets by slate
	// index; rewrite them to stable craft IDs on the wire payload before
	// rehydration so worldFromPayload reads the ID fields uniformly.
	if f.Version < 7 {
		migrateV6PayloadToV7(&f.Payload)
	}
	// v0.16 / schema v8 (ADR 0015): derive each craft's per-Vessel
	// SystemIdx from which loaded System contains its PrimaryID. Needs
	// the loaded systems, so it runs here rather than on the payload
	// alone. v8+ saves already carry SystemIdx and skip this.
	if f.Version < 8 {
		migrateV7PayloadToV8(&f.Payload, systems)
	}
	// v0.21 / schema v9 (ADR 0025): the mission shape inverted (single
	// predicate → Mission of ordered Objectives). Drop the old
	// single-predicate progress so worldFromPayload reseeds the new ladder
	// from the catalog. Payload-only, so it runs here on the wire payload.
	if f.Version < 9 {
		migrateV8PayloadToV9(&f.Payload)
	}
	// schema v12: the Rendezvous Burn node's keys were renamed from
	// meeting_*; fold an old envelope's values into the new fields.
	if f.Version < 12 {
		migrateV11PayloadToV12(&f.Payload)
	}
	// schema v13 refreshed tut-launch's ladder (#525); every catalog
	// mission is now refreshed on load by refreshMissions, so that gate is
	// a no-op.
	// schema v15 (ADR 0056 decision 7, #611): stages store their ports and
	// crafts record whether they have a launch site; backfilled from the
	// old lookup and the old coordinates.
	if f.Version < 15 {
		migrateV14PayloadToV15(&f.Payload)
	}
	// schema v21 (ADR 0066): sites and Target.SiteID are additive; the
	// migration primes the id counter past any site already present.
	if f.Version < 21 {
		migrateV20PayloadToV21(&f.Payload)
	}
	// schema v22 (ADR 0067): the landing autopilot is additive; a v21 envelope
	// carries none.
	if f.Version < 22 {
		migrateV21PayloadToV22(&f.Payload)
	}
	// schema v23 (ADR 0067 P22): the frame moves from the envelope onto the
	// active vessel.
	if f.Version < 23 {
		migrateV22PayloadToV23(&f.Payload)
	}
	// schema v26 (ADR 0074): a Gateway saved before HALO's three new ports
	// gets them.
	if f.Version < 26 {
		migrateV25PayloadToV26(&f.Payload)
	}
	// Identity bumps (v10, v11, v14, v16, v17) have no transform: absent keys
	// decode to the truth, and TestIdentityBumpsLoadUnchanged pins that.
	w, err := worldFromPayload(f.Payload, systems)
	if err != nil {
		return nil, err
	}
	// schema v21 (#881): a wreck from before the impact point was stored has
	// none; adopt the sub-point under it now and plant its wreck site.
	if f.Version < 21 {
		w.AdoptOldWrecks()
	}
	return w, nil
}

func payloadFromWorld(w *sim.World) Payload {
	p := Payload{
		SystemIdx:    w.SystemIdx,
		SimTimeNano:  w.Clock.SimTime.UnixNano(),
		BaseStepNano: int64(w.Clock.BaseStep),
		WarpIdx:      w.Clock.WarpIdx,
		Paused:       w.Clock.Paused,
		Focus: Focus{
			Kind:    int(w.Focus.Kind),
			BodyIdx: w.Focus.BodyIdx,
		},
	}
	// v0.9.3 polish: per-craft target replaces the payload-level
	// Target slot. Each craft writes its own Target onto its Craft
	// record (see the loop below); the payload-level Target field
	// is no longer written. Read path retains backwards-compat
	// support for older saves that wrote the payload-level field.
	// v0.9.3+: persist NavMode. NavOrbit=0 round-trips as omitempty so
	// pre-v0.9.3 saves (which never carried the field) load with the
	// default-frame behaviour they were written under.
	// Schema v23: the frame is per vessel (Craft.nav_mode, written below); the
	// envelope key is read-only, for the v22 migration.
	// v0.8.1+: Crafts becomes the wire form. Each craft carries its
	// own Nodes / ActiveBurn / AttitudeMode / EngineMode (per-craft
	// burn state). Pre-v5 saves had these on the Payload; the load
	// path migrates the singular form into the active craft's
	// fields.
	for _, c := range w.Crafts {
		if c == nil {
			continue
		}
		// The per-craft projection lives in craft_wire.go so ONE craft can be
		// persisted on its own (ADR 0040's durable dock payloads).
		wc := CraftToWire(c)
		if c == w.ActiveCraft() {
			wc.NavMode = int(w.NavMode) // the live frame is the active vessel's; switch-away stored the rest
		}
		if wc.Ascent != nil && wc.Ascent.LitNano != 0 {
			wc.Recovery = w.RecoveryMemoryOf(c.ID)
		}
		if wc.Landing != nil {
			wc.Landing.SawBoost, wc.Landing.Corrected = w.CorrectionLook(c.ID)
		}
		p.Crafts = append(p.Crafts, wc)
	}
	p.ActiveCraftIdx = w.ActiveCraftIdx
	p.NextCraftID = w.NextCraftID
	p.NameCounters = maps.Clone(w.NameCounters)
	p.GameFolder = w.GameFolder
	for _, st := range w.Sites {
		p.Sites = append(p.Sites, Site{ID: st.ID, Body: st.Body, System: st.System, LatDeg: st.LatDeg, LonDeg: st.LonDeg,
			Kind: int(st.Kind), Name: st.Name, CraftID: st.CraftID, Owner: st.Owner,
			PlantedAtNano: st.PlantedAtNano, UpdatedAtNano: st.UpdatedAtNano,
			LZCount: st.LZCount, LZNames: st.LZNames})
	}
	p.NextSiteID = w.NextSiteID
	p.SaveID = w.SaveID
	p.NextNodeID = w.NextNodeID
	p.Missions = missions.Clone(w.Missions)
	p.View, p.MapView = w.ViewMode.String(), w.MapView().String()
	for _, e := range w.Zooms {
		if e.Slot.Focus.Kind == sim.FocusGhost {
			continue // Focus on the wire cannot name a ghost
		}
		z := ZoomMemory{
			SystemIdx: e.Slot.SystemIdx,
			Focus:     Focus{Kind: int(e.Slot.Focus.Kind), BodyIdx: e.Slot.Focus.BodyIdx},
			Proximity: e.Slot.Proximity,
			Chase:     e.Slot.Chase,
			Zoom:      e.Zoom,
		}
		if e.Slot.Target != (sim.Target{}) {
			z.Target = targetToWire(e.Slot.Target)
		}
		p.Zooms = append(p.Zooms, z)
	}
	return p
}

func worldFromPayload(p Payload, systems []bodies.System) (*sim.World, error) {
	if p.SystemIdx < 0 || p.SystemIdx >= len(systems) {
		return nil, fmt.Errorf("save: system_idx %d out of range (have %d systems)", p.SystemIdx, len(systems))
	}
	// Clamp a corrupt/out-of-range warp_idx at load. WarpUp/WarpDown
	// keep the index in bounds during play, but a hand-edited or old
	// save can carry a value outside [0, len(WarpFactors)) — left
	// unchecked it panics WarpFactors[idx] on the first Tick
	// (clock.go:52). Mirrors the SystemIdx (above) and ActiveCraftIdx
	// (below) load-time guards; clamp to 1× rather than erroring so a
	// corrupted save still opens. (#90)
	warpIdx := p.WarpIdx
	if warpIdx < 0 || warpIdx >= len(sim.WarpFactors) {
		warpIdx = 0
	}
	simT := time.Unix(0, p.SimTimeNano).UTC()
	clock := &sim.Clock{
		SimTime: simT,
		// RotationTime is the drawn spin's clock; it always equals
		// SimTime, so it is not saved.
		RotationTime: simT,
		WarpIdx:      warpIdx,
		Paused:       p.Paused,
		BaseStep:     time.Duration(p.BaseStepNano),
	}
	w := &sim.World{
		Systems:   systems,
		SystemIdx: p.SystemIdx,
		Clock:     clock,
		ViewTilt:  sim.DefaultViewTilt(), // not persisted; NewWorld seeds it, so a load must too
		Focus: sim.Focus{
			Kind:    sim.FocusKind(p.Focus.Kind),
			BodyIdx: p.Focus.BodyIdx,
		},
	}
	// v0.23 / ADR 0027: the CommNet ground-station catalog is transient —
	// loaded from the embedded ring + user overlay, never written to the
	// save (it is catalog data, not player state). NewWorld loads it, so a
	// world rehydrated from a save must too: without it the connectivity
	// solve has no station sinks, so every unmanned craft reads NO SIGNAL
	// and CanCommandCraft refuses new commands to it.
	w.GroundStations, _ = sim.LoadGroundStations()
	// v0.9.3 polish: per-craft Target supersedes the payload-level
	// slot. Per-craft restores happen below, in the wireCrafts loop.
	// The payload-level field is read here only for backwards-compat
	// — assigned to the active craft after Crafts are loaded (see the
	// reconcile block past the loop).
	w.Calculator = orbital.ForSystem(w.System())

	// v0.8.1+: load path translates the pre-v5 singular Craft field
	// into the Crafts slice, and distributes pre-v5 payload-level
	// Nodes / ActiveBurn into the active craft's fields. v5 saves
	// arrive with everything already nested under each Craft.
	wireCrafts := p.Crafts
	if p.Craft != nil && len(wireCrafts) == 0 {
		wireCrafts = []Craft{*p.Craft}
	}
	for _, wc := range wireCrafts {
		// Per-craft rehydration lives in craft_wire.go (ADR 0040) — the same
		// entrypoint a durable dock payload restores through.
		c, err := CraftFromWire(wc, systems)
		if err != nil {
			return nil, err
		}
		w.Crafts = append(w.Crafts, c)
		if c.Ascent != nil && c.ManualBurn != nil {
			w.SetRecoveryMemory(c.ID, wc.Recovery)
		}
		if wc.Landing != nil {
			w.SetCorrectionLook(c, wc.Landing.SawBoost, wc.Landing.Corrected)
		}
	}
	w.NextCraftID = p.NextCraftID
	w.NameCounters = maps.Clone(p.NameCounters)
	w.GameFolder = p.GameFolder
	for _, st := range p.Sites {
		w.Sites = append(w.Sites, sim.Site{ID: st.ID, Body: st.Body, System: st.System, LatDeg: st.LatDeg, LonDeg: st.LonDeg,
			Kind: sim.SiteKind(st.Kind), Name: st.Name, CraftID: st.CraftID, Owner: st.Owner,
			PlantedAtNano: st.PlantedAtNano, UpdatedAtNano: st.UpdatedAtNano,
			LZCount: st.LZCount, LZNames: st.LZNames})
	}
	w.NextSiteID = p.NextSiteID
	if w.SaveID = p.SaveID; w.SaveID == "" {
		w.SaveID = sim.NewSaveID()
	}
	w.NextNodeID = p.NextNodeID
	if p.ActiveCraftIdx >= 0 && p.ActiveCraftIdx < len(w.Crafts) {
		w.ActiveCraftIdx = p.ActiveCraftIdx
	}
	// v0.9.3 polish: backwards-compat. Pre-polish saves serialised a
	// single payload-level Target slot. Migrate it onto the active
	// craft so legacy saves load with the binding the player set
	// pre-polish. Skip when any craft already carries a per-craft
	// Target (a polish-era save) so we don't clobber.
	if p.Target != nil {
		legacyTarget := spacecraft.Target{
			Kind:    spacecraft.TargetKind(p.Target.Kind),
			BodyIdx: p.Target.BodyIdx,
			CraftID: p.Target.CraftID, // migrateV6PayloadToV7 fills this from CraftIdx for old saves
		}
		anyPerCraft := false
		for _, c := range w.Crafts {
			if c != nil && c.Target.Kind != spacecraft.TargetNone {
				anyPerCraft = true
				break
			}
		}
		if !anyPerCraft {
			if active := w.ActiveCraft(); active != nil {
				active.Target = legacyTarget
			}
		}
	}
	// Sync world-level live cursor to the active craft's stored
	// target so readers (`w.Target.Kind == sim.TargetCraft` etc.)
	// see the right binding immediately after load.
	if active := w.ActiveCraft(); active != nil {
		w.Target = active.Target
		w.NavMode = sim.NavMode(active.NavFrame) // schema v23; reconciled on the first tick
	}
	// Pre-v5 payload-level Nodes / ActiveBurn → active craft's
	// fields. The migration assumes pre-v5 saves had a single craft
	// (which is correct: pre-v5 World had a single Craft pointer).
	if active := w.ActiveCraft(); active != nil {
		for _, n := range p.Nodes {
			var trig time.Time
			if n.TriggerTimeNano != 0 {
				trig = time.Unix(0, n.TriggerTimeNano).UTC()
			}
			active.Nodes = append(active.Nodes, sim.ManeuverNode{
				TriggerTime:    trig,
				Mode:           spacecraft.BurnMode(n.Mode),
				DV:             n.DV,
				Duration:       time.Duration(n.DurationNano),
				PrimaryID:      n.PrimaryID,
				Event:          sim.TriggerEvent(n.Event),
				Throttle:       n.Throttle,
				TargetCraftID:  n.TargetCraftID,
				PlaneChangeRad: n.PlaneChangeRad,
				BurnDirUnit:    vec3To(n.BurnDirUnit),
			})
		}
		if p.ActiveBurn != nil && active.ActiveBurn == nil {
			active.ActiveBurn = &sim.ActiveBurn{
				Mode:           spacecraft.BurnMode(p.ActiveBurn.Mode),
				DVRemaining:    p.ActiveBurn.DVRemaining,
				EndTime:        time.Unix(0, p.ActiveBurn.EndTimeNano).UTC(),
				PrimaryID:      p.ActiveBurn.PrimaryID,
				Throttle:       p.ActiveBurn.Throttle,
				TargetCraftID:  p.ActiveBurn.TargetCraftID,
				PlaneChangeRad: p.ActiveBurn.PlaneChangeRad,
				BurnDirUnit:    vec3To(p.ActiveBurn.BurnDirUnit),
			}
		}
	}
	// v0.14.x / ADR 0012: stamp any craft that still lacks a stable ID
	// (a pre-v5 singular-craft save migrated into the slate) and prime
	// NextCraftID past every ID in play, so a post-load spawn can't mint
	// a colliding ID.
	w.EnsureCraftIDs()
	// v0.16 / ADR 0016: stamp any planted node still lacking a stable ID
	// (a save written before the ID field, or a pre-v5 migrated node) and
	// prime NextNodeID past every ID in play, so a post-load plant can't
	// mint a colliding node ID. Mirrors EnsureCraftIDs above.
	w.EnsureNodeIDs()
	// v0.6.5: missions persist with status. v9+ saves carry an explicit
	// (possibly-empty) Missions slice in the nested shape; pre-v9 saves are
	// re-seeded — migrateV8PayloadToV9 nils Missions so this branch loads
	// the current ladder fresh (embedded + user overlay, via LoadAll,
	// matching NewWorld). A failed catalog load is non-fatal — missions are
	// additive.
	// Saved missions that exist in the catalog are refreshed from it
	// (text, gates, fail_on) with their progress carried; see refreshMissions.
	if cat, err := missions.LoadAll(); err == nil {
		if p.Missions != nil {
			w.Missions = refreshMissions(p.Missions, cat.Missions)
		} else {
			w.Missions = missions.Clone(cat.Missions)
		}
	} else if p.Missions != nil {
		w.Missions = missions.Clone(p.Missions)
	}
	for _, z := range p.Zooms {
		slot := sim.ZoomSlot{
			SystemIdx: z.SystemIdx,
			Focus:     sim.Focus{Kind: sim.FocusKind(z.Focus.Kind), BodyIdx: z.Focus.BodyIdx},
			Proximity: z.Proximity,
			Chase:     z.Chase,
		}
		if z.Target != nil {
			slot.Target = targetFromWire(*z.Target)
		}
		w.SetZoom(slot, z.Zoom)
	}
	// Last: whether a view can open depends on the slate and target above.
	if p.View == "" {
		w.CentreOnYourVesselInFollow()
	} else {
		w.RestoreView(p.View, p.MapView)
	}
	return w, nil
}

func vec3From(v orbital.Vec3) Vec3 { return Vec3{X: v.X, Y: v.Y, Z: v.Z} }
func vec3To(v Vec3) orbital.Vec3   { return orbital.Vec3{X: v.X, Y: v.Y, Z: v.Z} }
