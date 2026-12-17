package spacecraft

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// Data-driven loadout / parts catalog (ADR 0026, cycle 1 of the Axis B
// vehicle-expansion program). This file is the schema + loader
// FOUNDATION only: it defines the normalized on-disk model (a single
// parts catalog + loadouts that reference parts by ID) and the
// bodies-pattern overlay loader. The embedded data files are empty stubs
// this slice (C1-1); the faithful, golden-tested migration of the ten
// inline Loadouts (loadouts.go) and the StageCatalog (stages_catalog.go)
// into them lands in C1-2 / C1-3. Nothing here changes any existing
// runtime path yet — the hardcoded catalogs remain the source of truth
// until the migration slices wire NewFromLoadout / BuildStage over this
// loader.
//
// Mirrors internal/bodies/systems.go: embedded JSON + a user overlay
// (skip-bad-with-warning), user wins on ID. Per ADR 0026 §4 there is
// deliberately NO save-hash gate — saves persist full Stages[] per craft
// and need the catalog only at spawn time, so the loadout catalog is not
// wired into BodyCatalogHash.

//go:embed data/components.json data/parts.json data/loadouts.json data/shapes.json data/subassemblies/*.json
var catalogFS embed.FS

// Part is a normalized, data-authored atomic stage — engine + tank +
// structure fused, exactly as Stages are atomic today. It is the single
// parts-catalog representation that unifies today's inline Loadout.Stages
// and the separate StageCatalog (ADR 0026 §1). One Part materializes into
// one runtime Stage via ToStage at spawn time. Stages stay atomic this
// cycle; the schema is left forward-compatible so a Part can later declare
// itself a composition of finer components (engine / tank / decoupler /
// antenna) at the VAB cycle (4).
type Part struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// FullName is what the VAB prints when Name is shorthand (F9-S1); the
	// vessel's stage keeps Name, which saves match on (Jason, 2026-12-14).
	FullName string `json:"full_name,omitempty"`
	Glyph    string `json:"glyph,omitempty"`
	Color    string `json:"color,omitempty"`
	// Tier is the configurator's one-word grouping hint ("booster",
	// "sustainer", "transfer", "payload", "tug") — purely descriptive,
	// carried over from StageModule.Tier. Not part of the runtime Stage.
	Tier string `json:"tier,omitempty"`
	// Description is an optional one-line fact the VAB inspector prints under
	// the tier line (ADR 0057 decision 4); purely cosmetic catalog data with
	// no hash weight, like Component.Description. Atomic parts only: a
	// composed part has none.
	Description string `json:"description,omitempty"`

	// Physical numbers (units mirror Stage exactly).
	DryMassKg      float64 `json:"dry_mass_kg"`
	FuelMassKg     float64 `json:"fuel_mass_kg,omitempty"`
	FuelCapacityKg float64 `json:"fuel_capacity_kg,omitempty"`
	ThrustN        float64 `json:"thrust_n,omitempty"`
	IspS           float64 `json:"isp_s,omitempty"`
	// IspSLS / IspVacS / ThrustAt (ADR 0070): the engine's sea-level and
	// vacuum Isp, and which one ThrustN is rated at ("sl" or "vac"). A part
	// that states only isp_s is flat (both equal it). Part.engine fills the
	// unstated side; ThrustVacN is set only by composePart.
	IspSLS               float64 `json:"isp_sl_s,omitempty"`
	IspVacS              float64 `json:"isp_vac_s,omitempty"`
	ThrustAt             string  `json:"thrust_at,omitempty"`
	ThrustVacN           float64 `json:"-"`
	MonopropMassKg       float64 `json:"monoprop_mass_kg,omitempty"`
	MonopropCapacityKg   float64 `json:"monoprop_capacity_kg,omitempty"`
	RCSThrustN           float64 `json:"rcs_thrust_n,omitempty"`
	RCSIspS              float64 `json:"rcs_isp_s,omitempty"`
	BallisticCoefficient float64 `json:"ballistic_coeff,omitempty"`

	// Launch-sprite + flame styling (ViewLaunch chase-cam silhouette).
	LaunchSpriteRowsPx  int `json:"launch_sprite_rows_px,omitempty"`
	LaunchSpriteWidthPx int `json:"launch_sprite_width_px,omitempty"`
	// DiameterM is the published hull diameter in metres (ADR 0061); 0 means
	// the sprite rule (max(width px, 4) x 1.5 m).
	DiameterM float64 `json:"diameter_m,omitempty"`
	// Shape names the part's outside in PartShapes (ADR 0080); empty or
	// ShapePlain is a plain cylinder.
	Shape               string `json:"shape,omitempty"`
	LaunchSpriteColor   string `json:"launch_sprite_color,omitempty"`
	LaunchSpriteHasLegs bool   `json:"launch_sprite_has_legs,omitempty"`
	// LaunchSpriteDerived is set by applyDerivedSprite when it fills any
	// sprite field; never read from a catalog file.
	LaunchSpriteDerived bool   `json:"-"`
	FuelType            string `json:"fuel_type,omitempty"`

	// Capability flags (per-stage, mirror Stage).
	CanSoftLand  bool `json:"can_soft_land,omitempty"`
	HasParachute bool `json:"has_parachute,omitempty"`
	// LandingThrottle (ADR 0069 decision 10) marks the part for a one-burn
	// landing and is the largest throttle the landing burn may use (a Falcon
	// first stage lands on one engine of nine: 1/9). 0 = not marked.
	LandingThrottle float64 `json:"landing_throttle,omitempty"`
	// SuperThrustN / SuperIspS (ADR 0069 decision 6): a second engine on the
	// same tank, selected by ENGINE mode superdraco. 0 = none.
	SuperThrustN float64 `json:"super_thrust_n,omitempty"`
	SuperIspS    float64 `json:"super_isp_s,omitempty"`

	// Forward-compatible attributes consumed by cycle 2 (ADR 0027 — comms).
	// Declared in the schema now so it stays stable; C1 ignores them.
	// CommandSource is "crewed" | "probe" | "none" (empty == none);
	// Antenna declares the part's antenna {kind, power}.
	CommandSource string `json:"command_source,omitempty"`
	// NavSigmaM (ADR 0067 decision 3) is the (along, across) 1-sigma of the
	// landing computer's site error with no link, on the command part. Absent
	// means modern. Hash-free and overlay-moddable like the rest of the part.
	NavSigmaM []float64 `json:"nav_sigma_m,omitempty"`
	Antenna   *Antenna  `json:"antenna,omitempty"`

	// Ports (ADR 0053 §2-3) lists the docking ports this part carries.
	// Today at most one entry, the top end (`"ports": [{"end": "top"}]`); a
	// list so later side ports need no format change. Absent means the part
	// cannot dock, which is also what a user overlay part that omits it
	// reads as. ToStage copies the nose ports onto the Stage (Stage.PartPorts,
	// ADR 0056 decision 7) and the save persists them (schema 15).
	Ports []PartPort `json:"ports,omitempty"`

	// CargoKg (ADR 0057 5.2) is the inert cargo this part carries to deliver;
	// CargoHold (5.1) marks a part whose stage can receive cargo. Neither is
	// dry mass. ToStage copies both onto the Stage.
	CargoKg   float64 `json:"cargo_kg,omitempty"`
	CargoHold bool    `json:"cargo_hold,omitempty"`

	// Components (v0.24 / ADR 0029 §1, the VAB cycle) optionally declares
	// this Part a composition of finer Components by ID. Absent ⇒ the Part
	// is atomic and its inline scalar fields above are authoritative
	// (unchanged, byte-identical). Present ⇒ the scalar fields are DERIVED
	// by aggregateComponents at load time (thrust-weighted Isp, additive
	// mass / capacity, single fuel type per stage). Zero migration: today's
	// catalog declares no components, so every existing Part stays atomic.
	Components []string `json:"components,omitempty"`

	// VabSeed (v0.25 / ADR 0032 §6) is an OPTIONAL component-ID list used
	// ONLY to seed the VAB working stage when the player cracks this atomic
	// part open (enter on its stage header). It NEVER drives runtime stats:
	// composePart / aggregateComponents read Components, never VabSeed, so the
	// part keeps its inline scalar fields authoritative and loadouts, budget
	// evals, and golden tests are unaffected by construction. The cracked
	// stage's aggregate may differ from the part — that delta is shown, not
	// hidden (§6). Hash-free and overlay-moddable like the rest of the
	// parts catalog (ADR 0026 §4).
	VabSeed []string `json:"vab_seed,omitempty"`
}

// PartPort is one docking port on a catalog part. End says where on the
// stack it sits: "top" (the nose, away from the engine), "bottom" (the far
// end), "side-a" / "side-b" (the radial ports, ADR 0074). An entry with any
// other end is ignored by the Stage.
type PartPort struct {
	End string `json:"end"`
}

// PortEndTop is the nose: the end of the stack away from the engine.
const PortEndTop = "top"

// The other port ends (ADR 0074): the stage's far end and the two radial
// sides, side-a being unit(orbit normal x nose) and side-b its opposite.
const (
	PortEndBottom = "bottom"
	PortEndSideA  = "side-a"
	PortEndSideB  = "side-b"
)

// Antenna is the forward-compatible (ADR 0027) per-part antenna attribute:
// kind is "none" | "direct" | "relay"; a direct antenna can use the
// network, a relay antenna can also forward for others. range_m is the
// antenna's rated range in metres — the distance at which it reaches an
// identical antenna (the CommNet combinability model). Declared in the
// cycle-1 schema; cycle 2 reads it.
type Antenna struct {
	Kind   string  `json:"kind"`
	RangeM float64 `json:"range_m,omitempty"`
}

// PartOverride carries the only per-instance knobs a loadout may apply to
// a referenced part (ADR 0026 §1): a fuel fill fraction, a display name,
// and a color. Deliberately NOT arbitrary field overrides — that
// ambiguity is the rejected "hybrid" option. FuelFillFraction is a
// pointer so an absent override is distinguishable from an explicit 0.0
// (empty tank).
type PartOverride struct {
	FuelFillFraction *float64 `json:"fuel_fill_fraction,omitempty"`
	Name             string   `json:"name,omitempty"`
	Color            string   `json:"color,omitempty"`
}

// PartRef is one entry in a loadout's ordered part list: a part ID plus
// an optional per-instance override.
type PartRef struct {
	PartID   string        `json:"part_id"`
	Override *PartOverride `json:"override,omitempty"`
	// LitWithAbove (ADR 0058 decision 1) marks this stage as a Booster: it
	// lights together with the stage above it. Absent means serial.
	LitWithAbove bool `json:"lit_with_above,omitempty"`
}

// LoadoutDef is a data-authored loadout: an ordered list of part
// references (bottom-first, the Stages convention) plus its plans and
// per-loadout tuning. The normalized counterpart of today's inline
// Loadout struct — a loadout references parts by ID rather than inlining
// full Stage literals (ADR 0026 §1).
type LoadoutDef struct {
	ID              string    `json:"id"`
	Name            string    `json:"name,omitempty"`
	Role            string    `json:"role,omitempty"`
	Glyph           string    `json:"glyph,omitempty"`
	Color           string    `json:"color,omitempty"`
	Parts           []PartRef `json:"parts"`
	DecouplePlan    []int     `json:"decouple_plan,omitempty"`
	NosePayloadPlan []int     `json:"nose_payload_plan,omitempty"`
	// NosePayloadNames (ADR 0056 decision 6) is parallel to NosePayloadPlan,
	// top-down: a non-empty entry names that payload group when it is
	// released ("Comsat" -> "Comsat-1"); "" keeps the stage-derived name.
	NosePayloadNames []string `json:"nose_payload_names,omitempty"`
	// SubassemblyRole (ADR 0056 decision 3) is "payload" or "stage" for a
	// loadout that is a Subassembly block. Ignored by the loadout path, so a
	// subassembly file copied into loadouts/ still parses.
	SubassemblyRole   string  `json:"subassembly_role,omitempty"`
	SlewRateDegPerSec float64 `json:"slew_rate_deg_per_sec,omitempty"`
	ScaleClass        string  `json:"scale_class,omitempty"`

	// Category (v0.24 / ADR 0031) is the spawn-form display grouping key
	// (e.g. "launch-vehicles", "satellites-payloads") — the CRAFT TYPE
	// picker headers loadouts under it. Display-only and NOT part of any
	// hash (the loadout catalog has no save-hash gate; catalog.go header),
	// distinct from the functionally-overloaded Role. An absent/unknown key
	// falls into a trailing "Other" bucket in the UI so a loadout never
	// vanishes; the key→label→order mapping is a fixed UI table in the
	// screens package, not data.
	Category string `json:"category,omitempty"`

	// Source is a runtime annotation ("embedded" / "user"), excluded from
	// JSON so it never affects round-trips or any future hash use.
	Source string `json:"-"`
}

// Catalog is the on-disk envelope shared by the embedded data files and
// user overlay files: a list of components, parts and/or loadouts. All
// lists are optional, so a user file may add just components, just parts,
// just loadouts, or any mix (the modding path; v0.24 / ADR 0029 added the
// components list one level below parts).
type Catalog struct {
	Components []Component  `json:"components,omitempty"`
	Parts      []Part       `json:"parts,omitempty"`
	Loadouts   []LoadoutDef `json:"loadouts,omitempty"`
}

// CatalogWarning records a user overlay file that failed to load. Mirrors
// bodies.LoadWarning: embedded-catalog parse failures are hard errors (the
// embedded set must always load); user-file failures are warnings so one
// bad mod never rejects the whole catalog (ADR 0026 §3).
type CatalogWarning struct {
	Path string
	Err  error
}

func (w CatalogWarning) Error() string {
	return fmt.Sprintf("%s: %v", w.Path, w.Err)
}

// ToStage materializes a Part into a runtime Stage — a pure field copy.
// The part's own identity fields ride along (Name / Glyph / Color); the
// loadout-level LoadoutID is stamped by the loadout-assembly path
// (C1-3 NewFromLoadout), not here, since a part doesn't know which
// loadout references it. Tier (configurator metadata) has no Stage
// counterpart and is dropped. The comms attributes (command_source /
// antenna, ADR 0027) DO ride onto the Stage now (cycle 2 / C2-1).
func (p Part) ToStage() Stage {
	tv, sl, vac, isp := p.engine()
	st := Stage{
		DryMass:              p.DryMassKg,
		FuelMass:             p.FuelMassKg,
		FuelCapacity:         p.FuelCapacityKg,
		Thrust:               p.ThrustN,
		Isp:                  isp,
		ThrustVac:            tv,
		IspSL:                sl,
		IspVac:               vac,
		MonopropMass:         p.MonopropMassKg,
		MonopropCap:          p.MonopropCapacityKg,
		RCSThrust:            p.RCSThrustN,
		RCSIsp:               p.RCSIspS,
		BallisticCoefficient: p.BallisticCoefficient,
		Name:                 p.Name,
		Glyph:                p.Glyph,
		Color:                p.Color,
		LaunchSpriteRowsPx:   p.LaunchSpriteRowsPx,
		LaunchSpriteWidthPx:  p.LaunchSpriteWidthPx,
		DiameterM:            p.DiameterM,
		Shape:                p.Shape,
		LaunchSpriteColor:    p.LaunchSpriteColor,
		LaunchSpriteDerived:  p.LaunchSpriteDerived,
		FuelType:             p.FuelType,
		LaunchSpriteHasLegs:  p.LaunchSpriteHasLegs,
		CanSoftLand:          p.CanSoftLand,
		HasParachute:         p.HasParachute,
		LandingThrottle:      p.LandingThrottle,
		SuperThrust:          p.SuperThrustN,
		SuperIsp:             p.SuperIspS,
		CommandSource:        p.CommandSource,
		PartPorts:            topPorts(p.Ports),
		CargoKg:              p.CargoKg,
		CargoHold:            p.CargoHold,
	}
	if len(p.NavSigmaM) == 2 {
		st.NavSigmaAlongM, st.NavSigmaAcrossM = p.NavSigmaM[0], p.NavSigmaM[1]
	}
	if p.Antenna != nil {
		st.AntennaKind = p.Antenna.Kind
		st.AntennaRangeM = p.Antenna.RangeM
	}
	return st
}

// LoadCatalogOverlay re-resolves the runtime catalogs (Loadouts,
// LoadoutOrder, StageCatalog) from the embedded data MERGED with the user
// overlay (the XDG loadouts/ dir), and returns warnings for any malformed
// user files (ADR 0026 §2/§3 — bodies-pattern overlay, skip-bad-with-warning).
//
// Init (buildLoadouts / buildStageCatalog) loads the EMBEDDED catalog only,
// so package-var init and the golden tests stay deterministic. The app
// calls this once at startup to layer in user mods; tests that need only
// the embedded catalog skip it. User parts win on ID; user loadouts append
// (or replace on ID) after the embedded set, so LoadoutOrder lists them
// last. Embedded parse failures already panicked at init, so the error
// from LoadCatalogWithWarnings is not re-surfaced here.
func LoadCatalogOverlay() []CatalogWarning {
	comps, parts, defs, warnings, _ := loadMergedCatalog()
	sc := make(map[string]StageModule, len(parts))
	for id, p := range parts {
		sc[id] = p.toStageModule()
	}
	lo := make(map[string]Loadout, len(defs))
	order := make([]string, 0, len(defs))
	for _, d := range defs {
		lo[d.ID] = resolveLoadout(d, parts)
		order = append(order, d.ID)
	}
	StageCatalog = sc
	Loadouts = lo
	LoadoutOrder = order
	Components = comps
	portIdx = buildPortIndex(parts, defs)
	fleetIdx = buildFleetIndex(defs)
	return warnings
}

// LoadCatalog reads the embedded parts + loadouts catalog, merges any
// user overlay files, and returns the merged set. Warnings from malformed
// user files are dropped — call LoadCatalogWithWarnings to inspect them.
func LoadCatalog() (map[string]Part, []LoadoutDef, error) {
	parts, loadouts, _, err := LoadCatalogWithWarnings()
	return parts, loadouts, err
}

// LoadCatalogWithWarnings is the warning-aware variant. The returned
// warnings slice holds a CatalogWarning per user overlay file that failed
// to parse (and per composed Part that failed aggregation); embedded-catalog
// parse failures surface as a hard error (the embedded set must always
// load). This is the ADR 0026 "LoadAllWithWarnings style" entrypoint,
// mirroring bodies.LoadAllWithWarnings. The returned parts are aggregated:
// a composed Part (ADR 0029) carries its derived scalar stats, so every
// downstream reader (resolveLoadout / ToStage) sees flat fields exactly as
// for an atomic part.
func LoadCatalogWithWarnings() (map[string]Part, []LoadoutDef, []CatalogWarning, error) {
	_, parts, loadouts, warnings, err := loadMergedCatalog()
	return parts, loadouts, warnings, err
}

// loadMergedCatalog is the single internal entrypoint that loads the
// embedded catalog, merges the user overlay (skip-bad-with-warning), and
// aggregates composed parts (ADR 0029 §2). Shared by the public
// LoadCatalog* wrappers and LoadCatalogOverlay so components, parts and
// loadouts are always resolved through one consistent path. Aggregation
// warnings (unknown component / mixed fuel) join the overlay warnings.
func loadMergedCatalog() (map[string]Component, map[string]Part, []LoadoutDef, []CatalogWarning, error) {
	comps, parts, loadouts, err := loadEmbeddedCatalog()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	comps, parts, loadouts, warnings := mergeUserCatalog(comps, parts, loadouts, userCatalogDir())
	parts, aggWarnings := aggregateComponents(parts, comps)
	warnings = append(warnings, aggWarnings...)
	loadouts, markWarnings := dropDoubleMarks(loadouts)
	warnings = append(warnings, markWarnings...)
	return comps, parts, loadouts, warnings, nil
}

// StrayLitMarks returns the indexes (bottom-first) of marks that cannot stand:
// a mark on the top stage has nothing above to light with, and a mark directly
// above another is a second booster group (ADR 0058: one pair per vessel).
// It reads the marks as given, so a run of three marks drops the upper two.
func StrayLitMarks(marks []bool) []int {
	var out []int
	for i, m := range marks {
		if m && (i == len(marks)-1 || (i > 0 && marks[i-1])) {
			out = append(out, i)
		}
	}
	return out
}

// dropDoubleMarks enforces ADR 0058's one booster group per vessel: a part
// whose mark is stray (StrayLitMarks) loses it, with a warning naming the
// loadout (skip-bad, ADR 0026 §3). It copies a loadout's Parts before
// editing, so the caller's defs are untouched.
func dropDoubleMarks(defs []LoadoutDef) ([]LoadoutDef, []CatalogWarning) {
	out := make([]LoadoutDef, len(defs))
	var warns []CatalogWarning
	for k, d := range defs {
		d.Parts = append([]PartRef(nil), d.Parts...)
		marks := make([]bool, len(d.Parts))
		for i, p := range d.Parts {
			marks[i] = p.LitWithAbove
		}
		for _, i := range StrayLitMarks(marks) {
			d.Parts[i].LitWithAbove = false
			warns = append(warns, CatalogWarning{Path: d.ID, Err: fmt.Errorf("part %d: lit_with_above mark dropped (needs a stage above, one booster group per vessel)", i)})
		}
		out[k] = d
	}
	return out, warns
}

func loadEmbeddedCatalog() (map[string]Component, map[string]Part, []LoadoutDef, error) {
	comps := map[string]Component{}
	parts := map[string]Part{}
	var loadouts []LoadoutDef
	// Three embedded files (components + parts + loadouts) folded into one
	// merged catalog; any may hold any list (the shared envelope).
	for _, name := range []string{"data/components.json", "data/parts.json", "data/loadouts.json"} {
		data, err := catalogFS.ReadFile(name)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read embedded %s: %w", name, err)
		}
		var cat Catalog
		if err := json.Unmarshal(data, &cat); err != nil {
			return nil, nil, nil, fmt.Errorf("parse %s: %w", name, err)
		}
		for _, c := range cat.Components {
			comps[c.ID] = c
		}
		for _, p := range cat.Parts {
			parts[p.ID] = p
		}
		for i := range cat.Loadouts {
			cat.Loadouts[i].Source = "embedded"
			loadouts = append(loadouts, cat.Loadouts[i])
		}
	}
	return comps, parts, loadouts, nil
}

// mergeUserCatalog overlays every *.json file in dir onto the embedded
// catalog. A user component / part wins on ID (replaces the embedded
// entry); a user loadout replaces on ID, else appends. A missing dir is
// fine (overlay is optional); a malformed file is skipped with a warning.
// Factored out (and taking dir) so it can be unit-tested against a temp
// dir. Aggregation of composed parts runs AFTER the merge (loadMergedCatalog)
// so a composed part may reference an overlay component.
func mergeUserCatalog(comps map[string]Component, parts map[string]Part, loadouts []LoadoutDef, dir string) (map[string]Component, map[string]Part, []LoadoutDef, []CatalogWarning) {
	if dir == "" {
		return comps, parts, loadouts, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return comps, parts, loadouts, nil
		}
		return comps, parts, loadouts, []CatalogWarning{{Path: dir, Err: err}}
	}
	var warnings []CatalogWarning
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			warnings = append(warnings, CatalogWarning{Path: path, Err: err})
			continue
		}
		var cat Catalog
		if err := json.Unmarshal(data, &cat); err != nil {
			warnings = append(warnings, CatalogWarning{Path: path, Err: err})
			continue
		}
		for _, c := range cat.Components {
			comps[c.ID] = c // user wins on ID
		}
		for _, p := range cat.Parts {
			parts[p.ID] = p // user wins on ID
		}
		for _, l := range cat.Loadouts {
			l.Source = "user"
			replaced := false
			for i := range loadouts {
				if loadouts[i].ID == l.ID {
					loadouts[i] = l
					replaced = true
					break
				}
			}
			if !replaced {
				loadouts = append(loadouts, l)
			}
		}
	}
	return comps, parts, loadouts, warnings
}

// userCatalogDir resolves the user loadout-overlay directory:
// $XDG_CONFIG_HOME/terminal-space-program/loadouts (or
// ~/.config/terminal-space-program/loadouts when XDG is unset). Its own
// subdir mirrors bodies' systems/ layout (ADR 0026 §2) and keeps vehicle
// overlays clear of the bodies overlay.
func userCatalogDir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "terminal-space-program", "loadouts")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "terminal-space-program", "loadouts")
}

// portIndex answers "which ports did a stage of this (loadout, name) carry
// before ports were stored on the Stage" (ADR 0053's runtime lookup). Since
// ADR 0056 the read path is Stage.PartPorts; the index survives only behind
// LookupCatalogPorts, which the v14 to v15 save migration uses to backfill
// every old stage with the port it had. Rebuilt from the merged catalog at
// startup and by LoadCatalogOverlay, so a user overlay part that omits
// `ports` reads port-less.
type portIndex struct {
	// byLoadout is authoritative: loadout ID, then the stage's display
	// name as that loadout resolves it (part name or override name).
	byLoadout map[string]map[string][]PartPort
	// byName is the fallback for stages with no loadout behind them
	// (catalog modules, custom VAB stages carry an empty LoadoutID). A name
	// has ports only when EVERY part of that name carries them, so a
	// collision between a ported and a port-less part reads port-less.
	byName map[string][]PartPort
}

var portIdx = embeddedPortIndex()

// fleetIdx maps a part ID to the fleet its loadouts put it in, for the VAB
// inspector's fleet line (ADR 0056 §1). A part is a Lumen part when at least
// one loadout references it and every loadout that does is stripped-back.
var fleetIdx = embeddedFleetIndex()

func embeddedFleetIndex() map[string]string {
	_, _, defs, err := loadEmbeddedCatalog()
	if err != nil {
		panic("spacecraft: embedded catalog failed to load: " + err.Error())
	}
	return buildFleetIndex(defs)
}

func buildFleetIndex(defs []LoadoutDef) map[string]string {
	refs := map[string]int{}
	lumen := map[string]int{}
	for _, d := range defs {
		for _, ref := range d.Parts {
			refs[ref.PartID]++
			if d.ScaleClass == string(bodies.ScaleStrippedBack) {
				lumen[ref.PartID]++
			}
		}
	}
	out := map[string]string{}
	for id, n := range refs {
		if lumen[id] == n {
			out[id] = "Lumen"
		}
	}
	return out
}

// PartFleet names the fleet a catalog part belongs to ("Lumen"), or "" when
// the part is not exclusive to one.
func PartFleet(id string) string { return fleetIdx[id] }

func embeddedPortIndex() portIndex {
	comps, parts, defs, err := loadEmbeddedCatalog()
	if err != nil {
		panic("spacecraft: embedded catalog failed to load: " + err.Error())
	}
	parts, _ = aggregateComponents(parts, comps)
	return buildPortIndex(parts, defs)
}

func buildPortIndex(parts map[string]Part, defs []LoadoutDef) portIndex {
	idx := portIndex{
		byLoadout: make(map[string]map[string][]PartPort, len(defs)),
		byName:    make(map[string][]PartPort, len(parts)),
	}
	total := map[string]int{}
	ported := map[string]int{}
	for _, p := range parts {
		total[p.Name]++
		if len(topPorts(p.Ports)) > 0 {
			ported[p.Name]++
			idx.byName[p.Name] = topPorts(p.Ports)
		}
	}
	for name, n := range total {
		if ported[name] != n {
			delete(idx.byName, name)
		}
	}
	for _, d := range defs {
		names := make(map[string][]PartPort, len(d.Parts))
		for _, ref := range d.Parts {
			p, ok := parts[ref.PartID]
			if !ok {
				continue
			}
			name := p.Name
			if ref.Override != nil && ref.Override.Name != "" {
				name = ref.Override.Name
			}
			if prev, seen := names[name]; seen && len(prev) > 0 {
				continue
			}
			names[name] = topPorts(p.Ports)
		}
		idx.byLoadout[d.ID] = names
	}
	return idx
}

// topPorts keeps the ports the game knows how to place (the four ends).
func topPorts(in []PartPort) []PartPort {
	var out []PartPort
	for _, p := range in {
		switch p.End {
		case PortEndTop, PortEndBottom, PortEndSideA, PortEndSideB:
			out = append(out, p)
		}
	}
	return out
}

func (idx portIndex) lookup(loadoutID, name string) []PartPort {
	if names, ok := idx.byLoadout[loadoutID]; ok && loadoutID != "" {
		if ports, ok := names[name]; ok {
			return ports
		}
	}
	return idx.byName[name]
}

// LookupCatalogPorts returns the ports a stage with this (loadoutID, name)
// pair carried under the pre-schema-15 name lookup. The v14 to v15 save
// migration is its only caller; the sim never reads it.
func LookupCatalogPorts(loadoutID, name string) []PartPort {
	return portIdx.lookup(loadoutID, name)
}
