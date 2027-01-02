package screens

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// SpawnCraft is the new vessel form opened by `n` (ADR 0082): step 1 picks
// the vessel, step 2 where it starts; the Custom stack builder is its own
// step between them. Enter goes on or spawns, esc goes back a step and keeps
// every pick.
type SpawnCraft struct {
	// Head is what the open page shows above the content, set by the App.
	Head PageHead

	theme    Theme
	step     spawnStep
	fieldIdx int // the step 2 row under the cursor (rowStart … rowRecover)

	loadoutIdx   int
	find         findLine               // step 1's `/` find
	systemName   string                 // set by Reset; names the default launch pad
	posMode      spawnPosMode           // v0.9.2+: tri-state — orbit / launchpad / alongside
	parentBodies []bodies.CelestialBody // populated by Reset
	parentIdx    int

	// ALTITUDE (ADR 0044 / S4): a typed number of whole kilometres, not a
	// preset ladder. altM is the single source of truth — every operation
	// that could change it (Reset's default, a committed typed value, an
	// arrow-stepped sim.OrbitStops entry, a PARENT BODY change) routes
	// through setAltitude, which is the only place this screen calls
	// sim.ClampToOrbitBand. altNote / altBandEmpty are that call's last
	// result, kept in lockstep with altM so Render never has to re-derive
	// them.
	altM         float64 // metres above the parent's mean radius
	altEditing   bool    // the typed-edit box is open (§1 state machine)
	altInput     string  // in-progress digits while altEditing
	altNote      string  // sim.ClampToOrbitBand's note, verbatim (raised/lowered/no-orbit)
	altBandEmpty bool    // true when the current parent has NO legal orbit altitude (Phobos/Deimos)
	// preset (ADR 0065): the authored ellipse stop past the ceiling. While
	// set, altM holds its apolune altitude (so the band sampler reads a
	// number) and INCLINATION/DIRECTION are set by the ellipse. setAltitude
	// clears it, so a typed number, a ceiling step back, or a parent change
	// all leave it.
	preset *sim.OrbitPreset

	// INCLINATION (#566): degrees off the parent's equator, 0..180 (above
	// 90 is retrograde), default the seed's so a default partner shares
	// the seed's plane. Typed like ALTITUDE (same state machine), but the
	// buffer takes a decimal point because 51.6 is the default.
	inclDeg     float64
	inclEditing bool
	inclInput   string
	inclNote    string

	latIdx     int // v0.9.2+: latitude preset cursor when posMode=launchpad
	retrograde bool

	// v0.10.1+ stack configurator. loadoutIdx == len(LoadoutOrder)
	// is the synthetic "Custom…" entry; when it's selected a STACK
	// field (idx 5) becomes reachable. customStages is the working
	// stack bottom-first (Loadout.Stages convention); partIdx is the
	// catalog part-picker cursor over StageCatalogOrder.
	customStages []spacecraft.Stage
	partIdx      int

	// nosePayloadCount (v0.14 / ADR 0011) is the Dock Seam: how many
	// contiguous TOP stages of customStages form a docked nose payload
	// (released by Undock, not Staging) rather than linear firing-core
	// stages. 0 ⇒ a plain linear craft (the historical default). [d]
	// cycles it; adding the composite "CSM+LM" pick pre-sets it to the
	// LM's stage count. Clamped to [0, len-1] so the core keeps ≥1 stage.
	nosePayloadCount int

	// designs (v0.24 / ADR 0029) are the saved VAB designs offered as CRAFT
	// TYPE rows AFTER the synthetic "Custom…" entry — the "design once,
	// launch many" split (the VAB is the design surface, the spawn form the
	// launch surface). Injected at Reset by the App (spacecraft.ListDesigns)
	// so the form has no filesystem side effects and tests stay isolated.
	designs []spacecraft.Design

	// systemScale (v0.24 / ADR 0031 / S10) is the active System's Scale Class,
	// injected at Reset. Catalog loadouts whose Scale() differs are hidden from
	// the CRAFT TYPE picker by default (real fleet in Sol, stripped-back fleet
	// in Lumen) — amending ADR 0014's no-filter rule. The empty value
	// normalizes to ScaleReal, so a system without a Scale Class shows the real
	// fleet.
	systemScale bodies.ScaleClass
	// showAll (v0.24 / ADR 0031 / S10) is the opt-out: when true the scale
	// filter is off and every catalog loadout is listed (ADR 0014's
	// spawn-anywhere escape hatch, now an explicit toggle). Reset to false on
	// each open; flipped by the [f] key.
	showAll bool

	// designStages (ADR 0031 / S11 review fix) caches each saved design's
	// resolved Stages, parallel to designs, resolved ONCE at Reset rather than
	// re-resolving (which re-parses the embedded catalog + stats the overlay
	// dir) on every render/cycle inside the launch gate.
	designStages [][]spacecraft.Stage

	// Grouping memo (ADR 0031 / S10 review fix). groupedLoadouts() is reached
	// many times per render (the row loop + every index accessor); it depends
	// only on the filter inputs (showAll, systemScale), so cache the result and
	// rebuild only when those change. groupsValid guards the never-computed
	// zero value (showAll=false / scale="" is a real state, not "uncomputed").
	groups        []loadoutGroup
	groupsShowAll bool
	groupsScale   bodies.ScaleClass
	groupsValid   bool

	// bandCoverage (#221, ADR 0027 v0.32 amendment §2) samples the live
	// CommNet model for a (bodyID, altitude, antenna) — injected at Reset
	// (the App passes World.CommBandCoverage) so the form itself never
	// derives coverage; a second formula here would drift from the model.
	// nil (tests, no world) ⇒ no warning is ever claimed. bandCache
	// memoises per (parent, altitude, antenna) — sampling costs ~400
	// connectivity solves, fine once per cursor position, wasteful per
	// render frame.
	bandCoverage func(bodyID string, altM, antennaRangeM float64) (float64, bool)
	bandCache    map[bandCacheKey]float64

	// The Recover rows (ADR 0069 decision 12, spawn_recover.go). recoverSet holds
	// the player's choices per vessel (vesselKey), by stage index (absent = the
	// default); recCur is the focused stage group; recEditing / recInput are the
	// ship-distance box.
	recoverLZ  func(parentID string, latDeg, lonDeg float64, need int) (string, bool)
	recoverSet map[string]map[int]spacecraft.RecoverPick
	recCur     int
	recEditing bool
	recInput   string
}

type bandCacheKey struct {
	parentIdx     int
	altM          float64 // ADR 0044 / S4: metres, not a ladder index
	antennaRangeM float64
}

// spawnStep is which of the form's screens is up.
type spawnStep int

const (
	stepVessel spawnStep = iota
	stepStack            // Custom only
	stepWhere
)

// The step 2 rows. rowRecover repeats once per stage group (recCur).
const (
	rowStart = 1 + iota
	rowBody
	rowAlt // altitude in orbit, the launch site on the pad
	rowDir
	_
	rowIncl
	rowRecover
)

// maxInclInputChars caps the typed INCLINATION buffer: "180.00" is the
// longest meaningful entry. Digits and one decimal point only.
const maxInclInputChars = 6

// inclStepDeg is how far a ←/→ step moves INCLINATION.
const inclStepDeg = 1.0

// spawnPosMode enumerates the v0.8.3 / v0.9.2 spawn-position modes.
type spawnPosMode int

const (
	posOrbit     spawnPosMode = iota // pre-v0.8.3 default — circular orbit
	posLaunchpad                     // v0.9.2+ — surface co-rotating, altitude 0
	posAlongside                     // v0.8.3+ — 25 m port to port ahead of the active vessel (ADR 0053)
)

// The ALTITUDE field (ADR 0044 / S4) is a typed number of whole
// kilometres, not a preset ladder — see setAltitude / stepAltitude below.
// The form's LATITUDE field cycles through the shared named-site list
// sim.LaunchSites (v0.17: hoisted to internal/sim so the form and the
// --launch-site CLI flag resolve the same set). Picking "Cape Canaveral"
// lands the craft on KSC LC-39A, not just at "the right latitude."

// NewSpawnCraft constructs the screen.
func NewSpawnCraft(th Theme) *SpawnCraft { return &SpawnCraft{theme: th} }

// moonsAfterPlanets is the Body row's order: each moon right after its planet,
// where the catalog lists every planet and then every moon. A copy: other code
// keeps indexes into the system's own list.
func moonsAfterPlanets(in []bodies.CelestialBody) []bodies.CelestialBody {
	out := make([]bodies.CelestialBody, 0, len(in))
	added := make([]bool, len(in))
	var add func(i int)
	add = func(i int) {
		if added[i] {
			return
		}
		added[i] = true
		out = append(out, in[i])
		for k := range in {
			if in[k].ParentID != "" && in[k].ParentID == in[i].ID {
				add(k)
			}
		}
	}
	for i := range in {
		if in[i].ParentID == "" {
			add(i)
		}
	}
	for i := range in { // a parent this list does not have: keep the body, at the end
		add(i)
	}
	return out
}

// Reset prepares the form for a fresh open. systemBodies is the
// list of bodies in the active system; defaultParentID is the body
// the parent-field cursor lands on initially (typically the active
// craft's current primary). v0.8.2+: replaces the v0.8.2-pre
// no-arg Reset.
func (s *SpawnCraft) Reset(systemBodies []bodies.CelestialBody, defaultParentID string, designs []spacecraft.Design, systemScale bodies.ScaleClass, systemName string, bandCoverage func(bodyID string, altM, antennaRangeM float64) (float64, bool)) {
	s.bandCoverage = bandCoverage
	s.bandCache = map[bandCacheKey]float64{}
	s.step, s.fieldIdx = stepVessel, rowBody
	s.loadoutIdx = 0
	s.find = findLine{}
	s.customStages = nil
	s.partIdx = 0
	s.nosePayloadCount = 0
	s.designs = designs
	// Resolve each design's stages once here (S11 review fix) so the launch
	// gate reads a cached slice instead of re-resolving the catalog per frame.
	s.designStages = make([][]spacecraft.Stage, len(designs))
	for i, d := range designs {
		l, _ := d.Resolve()
		s.designStages[i] = l.Stages
	}
	s.groupsValid = false // invalidate the grouping memo for the new system/scale
	s.recoverSet, s.recCur, s.recEditing, s.recInput = nil, 0, false, ""
	s.systemScale = systemScale
	s.showAll = false
	s.posMode = posOrbit
	s.systemName = systemName
	s.latIdx = sim.DefaultLaunchSiteIndex(systemName) // KSC, except Lumen (equatorial, #461)
	s.retrograde = false
	s.parentBodies = moonsAfterPlanets(systemBodies)
	s.parentIdx = 0
	for i, b := range s.parentBodies {
		if b.ID == defaultParentID {
			s.parentIdx = i
			break
		}
	}
	s.altEditing = false
	s.altInput = ""
	s.inclDeg = spacecraft.SeedInclinationDeg
	s.inclEditing = false
	s.inclInput = ""
	s.inclNote = ""
	// setAltitude must run AFTER parentBodies/parentIdx are set (it clamps
	// against the current parent) — 500km matches the v0.8.1 sister-spawn
	// default and the pre-S4 ladder's default rung.
	s.setAltitude(500_000)
}

// SpawnAction enumerates the form's outcomes.
type SpawnAction int

const (
	SpawnActionNone       SpawnAction = iota
	SpawnActionCancel                 // esc
	SpawnActionConfirm                // enter on step 2: caller reads accessors
	SpawnActionEmptyStack             // enter on an empty Custom stack
)

// visibleCatalogCount is the number of catalog loadout rows currently shown —
// after the scale-class system filter (ADR 0031 / S10). The Custom entry sits
// at this index and saved designs follow it, so all the CRAFT TYPE index math
// keys off this, NOT len(LoadoutOrder) (which is the unfiltered total).
func (s *SpawnCraft) visibleCatalogCount() int {
	return len(s.orderedLoadoutIDs())
}

// loadoutChoiceCount is the number of selectable CRAFT TYPE rows — the visible
// catalog loadouts (after the system filter), the synthetic "Custom…" entry,
// then every saved design (v0.24). Headers are not counted (ADR 0031 / S8/S10).
func (s *SpawnCraft) loadoutChoiceCount() int {
	return s.visibleCatalogCount() + 1 + len(s.designs)
}

// loadoutVisible reports whether a catalog loadout is shown given the active
// system's Scale Class and the show-all toggle (ADR 0031 / S10): with the
// filter on, only loadouts whose Scale() matches the system are shown; show-all
// lists everything. The empty system scale normalizes to ScaleReal.
func (s *SpawnCraft) loadoutVisible(id string) bool {
	return s.showAll || spacecraft.Loadouts[id].Scale() == s.systemScale.Normalize()
}

// craftCategory is one CRAFT TYPE display group (ADR 0031 / S8): a stable key
// authored on each Loadout via the catalog `category` field, and the header
// label shown in the spawn form. The slice order below IS the on-screen group
// order; the key→label→order mapping is a fixed UI table, not data.
type craftCategory struct {
	key   string
	label string
}

var craftCategories = []craftCategory{
	{"launch-vehicles", "Launch Vehicles"},
	{"mission-stacks", "Mission Stacks"},
	{"upper-stages", "Upper Stages"},
	{"landers-capsules", "Landers & Capsules"},
	{"tugs-relays", "Tugs & Relays"},
	{"satellites-payloads", "Satellites & Payloads"},
}

// craftCategoryOtherLabel is the trailing bucket for loadouts whose Category is
// empty or matches no known key — so a future / mod-authored loadout never
// vanishes from the picker (ADR 0031).
const craftCategoryOtherLabel = "Other"

// loadoutGroup is a rendered CRAFT TYPE category: a header label and the
// catalog loadout IDs under it, in display order.
type loadoutGroup struct {
	label string
	ids   []string
}

// groupedLoadouts arranges the VISIBLE catalog loadouts into ordered category
// groups — the spawn form's CRAFT TYPE display and cursor order (ADR 0031).
// Visibility is the scale-class system filter (S10): with the filter on, only
// loadouts matching the active system's scale appear; show-all lists every
// loadout. Within a group, loadouts keep LoadoutOrder order. A loadout whose
// Category matches no known key is collected into a trailing "Other" group, so
// the flattened result is a permutation of the visible set (each appears once).
// Empty groups are omitted.
func (s *SpawnCraft) groupedLoadouts() []loadoutGroup {
	// Memoized on the filter inputs (S10 review fix): a render hits this many
	// times but the grouping changes only when showAll / systemScale change.
	if s.groupsValid && s.groupsShowAll == s.showAll && s.groupsScale == s.systemScale {
		return s.groups
	}
	known := make(map[string]bool, len(craftCategories))
	groups := make([]loadoutGroup, 0, len(craftCategories)+1)
	for _, c := range craftCategories {
		known[c.key] = true
		var ids []string
		for _, id := range spacecraft.LoadoutOrder {
			if spacecraft.Loadouts[id].Category == c.key && s.loadoutVisible(id) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			groups = append(groups, loadoutGroup{label: c.label, ids: ids})
		}
	}
	var other []string
	for _, id := range spacecraft.LoadoutOrder {
		if !known[spacecraft.Loadouts[id].Category] && s.loadoutVisible(id) {
			other = append(other, id)
		}
	}
	if len(other) > 0 {
		groups = append(groups, loadoutGroup{label: craftCategoryOtherLabel, ids: other})
	}
	s.groups, s.groupsShowAll, s.groupsScale, s.groupsValid = groups, s.showAll, s.systemScale, true
	return s.groups
}

// orderedLoadoutIDs is the flattened grouped catalog order — the visible loadout
// IDs in the sequence the CRAFT TYPE cursor walks. The index into this slice is
// loadoutIdx for the catalog rows (0 .. len-1); the Custom entry and saved
// designs follow at visibleCatalogCount() and beyond.
func (s *SpawnCraft) orderedLoadoutIDs() []string {
	ids := make([]string, 0, len(spacecraft.LoadoutOrder))
	for _, g := range s.groupedLoadouts() {
		ids = append(ids, g.ids...)
	}
	return ids
}

// craftLiftsOff reports whether a craft with the given bottom-stage thrust (N)
// and total wet mass (kg) can lift off body — its surface TWR ≥ 1, i.e. thrust
// ≥ weight = m·g with g = μ/R² (ADR 0031 / S9, the physics surface-launch
// gate). A nil body or non-positive mass/radius reads as "can't lift off".
func craftLiftsOff(bottomThrustN, wetMassKg float64, body *bodies.CelestialBody) bool {
	if body == nil || wetMassKg <= 0 {
		return false
	}
	r := body.RadiusMeters()
	if r <= 0 {
		return false
	}
	g := body.GravitationalParameter() / (r * r)
	return bottomThrustN >= wetMassKg*g
}

// selectedCraftStages returns the bottom-first stages of the currently selected
// craft — a catalog loadout, the Custom stack, or a saved design (resolved
// against the live catalog) — for the launch gate. Empty when no craft / no
// stages are determinable.
func (s *SpawnCraft) selectedCraftStages() []spacecraft.Stage {
	switch {
	case s.IsCustomSelected():
		return s.customStages
	case s.IsDesignSelected():
		// Read the stages resolved once at Reset (S11 review fix) — no per-frame
		// catalog re-resolve.
		i := s.loadoutIdx - s.visibleCatalogCount() - 1
		if i >= 0 && i < len(s.designStages) {
			return s.designStages[i]
		}
		return nil
	default:
		return spacecraft.LookupLoadout(s.SelectedLoadoutID()).Stages
	}
}

// launchpadAllowed reports whether POSITION=launchpad is offered for the
// current craft + parent: the craft must lift off the selected parent (surface
// TWR ≥ 1; ADR 0031 / S9). Permissive when the craft's stages can't be
// determined (e.g. an empty Custom stack) — the gate never blocks spuriously.
func (s *SpawnCraft) launchpadAllowed() bool {
	stages := s.selectedCraftStages()
	if len(stages) == 0 {
		return true
	}
	wet := spacecraft.SumDryMass(stages) + spacecraft.SumFuelMass(stages)
	return craftLiftsOff(spacecraft.LitSetStage(stages).Thrust, wet, s.currentParent())
}

// mode is the Start the form will use: the player's pick, except that a vessel
// that cannot lift off this body reads orbit. The pick itself is kept, so
// coming back to a vessel that can brings the pad back.
func (s *SpawnCraft) mode() spawnPosMode {
	if s.posMode == posLaunchpad && !s.launchpadAllowed() {
		return posOrbit
	}
	return s.posMode
}

// IsCustomSelected reports whether the cursor is on the synthetic
// "Custom…" CRAFT TYPE entry — the row right after the visible catalog
// loadouts (the index shifts with the system filter; ADR 0031 / S10). v0.10.1+.
func (s *SpawnCraft) IsCustomSelected() bool {
	return s.loadoutIdx == s.visibleCatalogCount()
}

// IsDesignSelected reports whether the cursor is on a saved-design row (the
// rows after "Custom…"). v0.24 / ADR 0029.
func (s *SpawnCraft) IsDesignSelected() bool {
	v := s.visibleCatalogCount()
	return s.loadoutIdx > v && s.loadoutIdx <= v+len(s.designs)
}

// SelectedDesignID returns the saved design's ID under the cursor, or "" when
// a design row is not selected. v0.24 / ADR 0029.
func (s *SpawnCraft) SelectedDesignID() string {
	if !s.IsDesignSelected() {
		return ""
	}
	return s.designs[s.loadoutIdx-s.visibleCatalogCount()-1].ID()
}

// SelectedLoadoutID returns the loadout ID for the current cursor, or "" when
// the synthetic Custom entry or a saved design is selected (the caller then
// reads SelectedCustomStages / SelectedDesignID instead). v0.10.1+.
func (s *SpawnCraft) SelectedLoadoutID() string {
	if s.IsCustomSelected() || s.IsDesignSelected() {
		return ""
	}
	// Map loadoutIdx through the grouped, filtered display order — the cursor
	// walks the visible grouped sequence (ADR 0031 / S8/S10).
	ids := s.orderedLoadoutIDs()
	if len(ids) == 0 {
		return ""
	}
	if s.loadoutIdx < 0 || s.loadoutIdx >= len(ids) {
		return ids[0]
	}
	return ids[s.loadoutIdx]
}

// SelectedCustomStages returns a copy of the player-assembled stack
// (bottom-first), or nil when Custom is not selected. The spawn
// path treats a nil/empty result as "no custom craft". v0.10.1+.
func (s *SpawnCraft) SelectedCustomStages() []spacecraft.Stage {
	if !s.IsCustomSelected() || len(s.customStages) == 0 {
		return nil
	}
	out := make([]spacecraft.Stage, len(s.customStages))
	copy(out, s.customStages)
	return out
}

// CustomStackEmpty reports Custom-selected-but-no-stages — the one
// confirm state the caller must reject (an empty stack is not a
// spawnable craft). v0.10.1+.
func (s *SpawnCraft) CustomStackEmpty() bool {
	return s.IsCustomSelected() && len(s.customStages) == 0
}

// SelectedParentID returns the body ID the cursor is on, or empty
// if the body list is unset (caller falls back to the active
// craft's primary).
func (s *SpawnCraft) SelectedParentID() string {
	if s.parentIdx < 0 || s.parentIdx >= len(s.parentBodies) {
		return ""
	}
	return s.parentBodies[s.parentIdx].ID
}

// SelectedAltitudeM returns the chosen altitude above the parent's mean
// radius (m) — already clamped into the current parent's Orbit Band (ADR
// 0044 §4/§5) by setAltitude, the only place this screen runs that
// arithmetic. Signature unchanged from the pre-S4 ladder so app.go's call
// site needs no change.
func (s *SpawnCraft) SelectedAltitudeM() float64 {
	return s.altM
}

// SelectedPreset is the frozen-ellipse stop when ALTITUDE sits on it in
// orbit mode, else nil (ADR 0065).
func (s *SpawnCraft) SelectedPreset() *sim.OrbitPreset {
	if s.mode() != posOrbit {
		return nil
	}
	return s.preset
}

// SelectedRetrograde reports whether the player picked retrograde.
func (s *SpawnCraft) SelectedRetrograde() bool { return s.retrograde }

// SelectedAlongside reports whether the player picked the
// "alongside active craft" position. v0.8.3+.
func (s *SpawnCraft) SelectedAlongside() bool { return s.mode() == posAlongside }

// SelectedLaunchpad reports whether the player picked the
// surface-launchpad position. v0.9.2+.
func (s *SpawnCraft) SelectedLaunchpad() bool { return s.mode() == posLaunchpad }

// SelectedLatitudeDeg returns the chosen surface latitude (degrees
// north) when SelectedLaunchpad is true. Defaults to KSC LC-39A
// (28.6083°N) when the cursor is out of range. v0.9.2+.
func (s *SpawnCraft) SelectedLatitudeDeg() float64 {
	if s.latIdx < 0 || s.latIdx >= len(sim.LaunchSites) {
		return 28.6083
	}
	return sim.LaunchSites[s.latIdx].LatitudeDeg
}

// SelectedLongitudeEastDeg returns the chosen surface longitude
// offset (degrees east of pseudo-Greenwich). Defaults to KSC
// (-80.604°E) when the cursor is out of range. v0.9.2+.
func (s *SpawnCraft) SelectedLongitudeEastDeg() float64 {
	if s.latIdx < 0 || s.latIdx >= len(sim.LaunchSites) {
		return -80.604
	}
	return sim.LaunchSites[s.latIdx].LongitudeEastDeg
}

// spawnRow is one step 2 row: a field, and the stage group on a Recover row.
type spawnRow struct{ field, group int }

// rows are step 2's rows top to bottom, only the ones that apply.
func (s *SpawnCraft) rows() []spawnRow {
	switch s.mode() {
	case posAlongside:
		return []spawnRow{{field: rowStart}}
	case posLaunchpad:
		out := []spawnRow{{field: rowBody}, {field: rowStart}, {field: rowAlt}}
		for k := range s.recoverGroups() {
			out = append(out, spawnRow{rowRecover, k})
		}
		return out
	}
	return []spawnRow{{field: rowBody}, {field: rowStart}, {field: rowAlt}, {field: rowIncl}, {field: rowDir}}
}

// cursorRow is the index in rows of the focused row; a row that no longer
// applies puts the cursor on the first.
func (s *SpawnCraft) cursorRow(rows []spawnRow) int {
	for i, r := range rows {
		if r.field == s.fieldIdx && (r.field != rowRecover || r.group == s.recCur) {
			return i
		}
	}
	return 0
}

func (s *SpawnCraft) focus(r spawnRow) { s.fieldIdx, s.recCur = r.field, r.group }

// SelectedInclinationDeg is the typed orbit inclination (degrees, parent
// equatorial frame). Only meaningful in orbit mode.
func (s *SpawnCraft) SelectedInclinationDeg() float64 { return s.inclDeg }

// CapturingText reports whether a number box or the find line is open: the
// App then bypasses the boss key and keyboard-layout normalization.
func (s *SpawnCraft) CapturingText() bool {
	return s.altEditing || s.inclEditing || s.recEditing || s.find.on
}

// HandleKey maps a raw key string to a SpawnAction. An open number box takes
// every key and can neither spawn nor leave the form.
func (s *SpawnCraft) HandleKey(key string) SpawnAction {
	switch {
	case s.altEditing:
		return s.handleAltInputKey(key)
	case s.inclEditing:
		return s.handleInclInputKey(key)
	case s.recEditing:
		return s.handleRecoverInputKey(key)
	case s.step == stepVessel:
		return s.handleVesselKey(key)
	case s.step == stepStack:
		return s.handleStackKey(key)
	}
	return s.handleWhereKey(key)
}

func (s *SpawnCraft) handleVesselKey(key string) SpawnAction {
	if s.find.on {
		switch key {
		case "esc":
			s.find = findLine{}
		case "enter":
			if s.vesselMatches(s.loadoutIdx) {
				s.next()
			}
		case "up", "left":
			s.stepVessel(-1)
		case "down", "right":
			s.stepVessel(+1)
		default:
			if s.find.key(key) && !s.vesselMatches(s.loadoutIdx) {
				for i := range s.loadoutChoiceCount() {
					if s.vesselMatches(i) {
						s.pickVessel(i)
						break
					}
				}
			}
		}
		return SpawnActionNone
	}
	switch key {
	case "esc":
		return SpawnActionCancel
	case "enter":
		s.next()
	case "up", "k", "left", "h":
		s.stepVessel(-1)
	case "down", "j", "right", "l":
		s.stepVessel(+1)
	case "/":
		s.find.on = true
	case "f":
		// ADR 0031 / S10: the scale-class system filter. The old index may now
		// be hidden, so the pick goes back to the top.
		s.showAll = !s.showAll
		s.pickVessel(0)
	}
	return SpawnActionNone
}

// next leaves step 1.
func (s *SpawnCraft) next() {
	s.find = findLine{}
	s.step = stepWhere
	if s.IsCustomSelected() {
		s.step = stepStack
	}
}

func (s *SpawnCraft) handleStackKey(key string) SpawnAction {
	switch key {
	case "esc":
		s.step = stepVessel
	case "enter":
		if s.CustomStackEmpty() {
			return SpawnActionEmptyStack
		}
		s.step = stepWhere
	case "left", "h":
		s.partIdx = wrapIdx(s.partIdx-1, len(spacecraft.StageCatalogOrder))
	case "right", "l":
		s.partIdx = wrapIdx(s.partIdx+1, len(spacecraft.StageCatalogOrder))
	case "a":
		// A module is usually one stage; the "lander" pick expands to the
		// 2-stage LM (Descent + Ascent) so it lands as one vessel.
		if stages, ok := spacecraft.BuildModule(s.pickedPartID()); ok {
			s.customStages = append(s.customStages, stages...)
			// v0.14 / ADR 0011: a composite pick (CSM+LM) marks its own top
			// stages as the docked nose payload. Clamped below.
			if top := spacecraft.ModuleNosePayloadTop(s.pickedPartID()); top > 0 {
				s.nosePayloadCount = top
			}
			s.clampNosePayload()
		}
	case "x":
		if len(s.customStages) > 0 {
			s.customStages = s.customStages[:len(s.customStages)-1]
			s.clampNosePayload()
		}
	case "d":
		// v0.14 / ADR 0011: cycle the Dock Seam, 0 (linear) to len-1, keeping
		// the core at ≥1 stage.
		if len(s.customStages) > 1 {
			s.nosePayloadCount = (s.nosePayloadCount + 1) % len(s.customStages)
		}
	}
	return SpawnActionNone
}

func (s *SpawnCraft) handleWhereKey(key string) SpawnAction {
	rows := s.rows()
	cur := s.cursorRow(rows)
	s.focus(rows[cur])
	switch key {
	case "esc":
		s.step = stepVessel
		if s.IsCustomSelected() {
			s.step = stepStack
		}
	case "enter":
		// ADR 0044 §6: over an Empty Orbit Band the sim would refuse the spawn.
		if s.mode() == posOrbit && s.altBandEmpty {
			return SpawnActionNone
		}
		return SpawnActionConfirm
	case "up", "k", "shift+tab":
		s.focus(rows[wrapIdx(cur-1, len(rows))])
	case "down", "j", "tab":
		s.focus(rows[wrapIdx(cur+1, len(rows))])
	case "left", "h":
		s.cycleField(-1)
	case "right", "l":
		s.cycleField(+1)
	default:
		if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
			s.openBox(key)
		}
	}
	return SpawnActionNone
}

// openBox opens the number box of the focused row with its first digit: only
// Altitude, Inclination and a drone ship's distance take one.
func (s *SpawnCraft) openBox(digit string) {
	switch {
	case s.fieldIdx == rowAlt && s.mode() == posOrbit && !s.altBandEmpty:
		s.altEditing, s.altInput = true, digit
	case s.fieldIdx == rowIncl && s.mode() == posOrbit && s.preset == nil:
		s.inclEditing, s.inclInput = true, digit
	case s.fieldIdx == rowRecover && s.recoverPick(s.recCur).Mode == spacecraft.RecoverShip:
		s.recEditing, s.recInput = true, digit
	}
}

// Wheel moves the step 1 cursor, stopping at the ends.
func (s *SpawnCraft) Wheel(delta int) {
	if s.step != stepVessel {
		return
	}
	for i := s.loadoutIdx + delta; i >= 0 && i < s.loadoutChoiceCount(); i += delta {
		if s.vesselMatches(i) {
			s.pickVessel(i)
			return
		}
	}
}

// clampNosePayload keeps the Dock Seam in range after the stack changes:
// the nose payload may take at most len-1 stages (the core keeps ≥1), and
// an empty/1-stage stack can't have a seam. v0.14 / ADR 0011.
func (s *SpawnCraft) clampNosePayload() {
	if len(s.customStages) < 2 {
		s.nosePayloadCount = 0
		return
	}
	if s.nosePayloadCount > len(s.customStages)-1 {
		s.nosePayloadCount = len(s.customStages) - 1
	}
	if s.nosePayloadCount < 0 {
		s.nosePayloadCount = 0
	}
}

// SelectedNosePayloadPlan returns the Dock Seam as a top-release group
// list for SpawnSpec.NosePayloadPlan (ADR 0011), or nil when no seam is
// set / Custom isn't selected — i.e. a plain linear custom craft. The
// single-entry list mirrors a Loadout's bottom-up DecouplePlan. v0.14.
func (s *SpawnCraft) SelectedNosePayloadPlan() []int {
	if !s.IsCustomSelected() || s.nosePayloadCount <= 0 {
		return nil
	}
	if s.nosePayloadCount >= len(s.customStages) {
		return nil // would leave the core empty — treat as linear
	}
	return []int{s.nosePayloadCount}
}

// pickedPartID returns the catalog ID under the part-picker cursor.
func (s *SpawnCraft) pickedPartID() string {
	if s.partIdx < 0 || s.partIdx >= len(spacecraft.StageCatalogOrder) {
		return ""
	}
	return spacecraft.StageCatalogOrder[s.partIdx]
}

// cycleField nudges the focused step 2 row's value by step (±1).
func (s *SpawnCraft) cycleField(step int) {
	switch s.fieldIdx {
	case rowStart:
		m := spawnPosMode(wrapIdx(int(s.mode())+step, 3))
		// ADR 0031 / S9: skip the pad when the vessel can't lift off this body.
		if m == posLaunchpad && !s.launchpadAllowed() {
			m = spawnPosMode(wrapIdx(int(m)+step, 3))
		}
		s.posMode = m
	case rowBody:
		if len(s.parentBodies) > 0 {
			s.parentIdx = wrapIdx(s.parentIdx+step, len(s.parentBodies))
			// ADR 0044 §4: the typed altitude follows the player across a body
			// change, re-clamped only when the new body can't hold it.
			s.setAltitude(s.altM)
		}
	case rowAlt:
		if s.mode() == posLaunchpad {
			s.latIdx = wrapIdx(s.latIdx+step, len(sim.LaunchSites))
		} else {
			// ADR 0044 §2: arrows walk the body's derived Orbit Stops.
			s.stepAltitude(step)
		}
	case rowDir:
		if s.preset == nil {
			s.retrograde = !s.retrograde
		}
	case rowIncl:
		if s.preset == nil {
			s.setInclination(s.inclDeg + float64(step)*inclStepDeg)
		}
	case rowRecover:
		s.stepRecover(step)
	}
}

func wrapIdx(i, n int) int {
	if n <= 0 {
		return 0
	}
	for i < 0 {
		i += n
	}
	return i % n
}

// currentSystem reconstructs the bodies.System that sim.OrbitBandFor /
// sim.OrbitStops / sim.ClampToOrbitBand need (ParentOf + a Bodies[0]
// fallback for planets with no authored parentId) from the form's flat
// parent list. parentBodies holds the systemBodies Reset received, moons after their planets, so
// this round-trips the same data those functions read — deliberately NOT a
// second injected System reference through Reset, and NOT a re-derivation
// of the band arithmetic itself, which stays in package sim.
func (s *SpawnCraft) currentSystem() bodies.System {
	return bodies.System{Bodies: s.parentBodies}
}

// setAltitude is the ONE place this screen calls sim.ClampToOrbitBand (ADR
// 0044 §4/§5) — every altitude-affecting operation (Reset's 500km default,
// a committed typed value, an arrow-stepped Orbit Stop, a PARENT BODY
// change) routes through here, so altM / altNote / altBandEmpty can never
// drift out of sync with each other or reimplement the sim's arithmetic. A
// nil current parent (bare test fixtures with no body list) is a
// pass-through: no clamp is possible without body data.
func (s *SpawnCraft) setAltitude(altM float64) {
	s.preset = nil
	body := s.currentParent()
	if body == nil {
		s.altM = altM
		s.altNote = ""
		s.altBandEmpty = false
		return
	}
	clamped, note, ok := sim.ClampToOrbitBand(s.currentSystem(), *body, altM)
	s.altM = clamped
	s.altNote = note
	s.altBandEmpty = !ok
}

// setInclination is the one place INCLINATION is written: it clamps into
// [0, 180] and leaves a note saying so when the request was out of range.
func (s *SpawnCraft) setInclination(deg float64) {
	s.inclNote = ""
	switch {
	case deg < 0:
		deg = 0
		s.inclNote = "moved up to 0°, the lowest inclination"
	case deg > 180:
		deg = 180
		s.inclNote = "moved down to 180°, the highest inclination"
	}
	// Whole hundredths: nothing finer is meaningful, and it keeps 51.6
	// exactly 51.6 after a +1/-1 round trip.
	s.inclDeg = math.Round(deg*100) / 100
}

// handleInclInputKey drives the INCLINATION edit box. Like the ALTITUDE
// box, every branch returns SpawnActionNone: a half-typed number never
// launches and Esc only closes the box. Digits and one decimal point.
func (s *SpawnCraft) handleInclInputKey(key string) SpawnAction {
	switch key {
	case "esc":
		s.inclEditing = false
		s.inclInput = ""
	case "enter":
		if s.inclInput != "" {
			if v, err := strconv.ParseFloat(s.inclInput, 64); err == nil {
				s.setInclination(v)
			}
		}
		s.inclEditing = false
		s.inclInput = ""
	case "backspace":
		if n := len(s.inclInput); n > 0 {
			s.inclInput = s.inclInput[:n-1]
		}
	default:
		if len(s.inclInput) < maxInclInputChars && len(key) == 1 &&
			(key[0] >= '0' && key[0] <= '9' || key == "." && !strings.Contains(s.inclInput, ".")) {
			s.inclInput += key
		}
	}
	return SpawnActionNone
}

// inclLabel formats the inclination without trailing zeros: 51.6°, 28.61°, 0°.
func inclLabel(deg float64) string {
	return strconv.FormatFloat(deg, 'f', -1, 64) + "°"
}

// altitudeEpsilonM is the float slack used when comparing the current
// altitude against a candidate sim.OrbitStops value in stepAltitude.
//
// Review finding #9: this used to be 1m — far finer than altKmLabel's
// whole-kilometre display. At Lumen's Mote the synchronous stop sits at
// 42.1387km but displays as "42 km"; a player who reads that and retypes
// 42 lands at exactly 42.000km, 139m away from the real stop. With a 1m
// epsilon that 139m gap reads as "not on the stop", so a `→` from there
// crept forward to the real 42.1387km value — an invisible move that still
// displays "42 km" and looks like the key did nothing. Raising the epsilon
// to half a kilometre makes a re-typed *displayed* value count as being on
// its stop, so stepping from it moves to the NEXT stop over instead of
// re-discovering the one already shown.
//
// This intentionally equals orbitDedupeToleranceM (also 500m), the gap
// dedupeSortedStops guarantees between any two adjacent kept stops (it
// drops a candidate only when strictly closer than that to the one before
// it, so the closest two real stops can ever legally sit is exactly
// 500m apart). At that exact boundary, stepAltitude's strict "<"/">"
// comparison against altM±epsilon can fail to see a real neighbour sitting
// precisely 500m away and hold one stop further out instead — an extra
// arrow press needed at a razor's-edge case, never a wrong destination or
// a dead key. That failure mode is preferable to the 1m epsilon's "the key
// visibly does nothing" bug this constant exists to fix.
const altitudeEpsilonM = 500.0

// stepAltitude moves to the next sim.OrbitStops entry in the given
// direction (ADR 0044 §2): the nearest stop strictly beyond the current
// altitude, so a typed in-between value (e.g. 4400km) steps to a real
// neighbour rather than snapping to a ladder index. Stepping past either
// end HOLDS at that end rather than wrapping — a deliberate S4 change from
// the old seven-rung ladder, which did wrap: the Orbit Stops range now
// spans floor-to-ceiling, which can be several orders of magnitude at a
// single body, so wrapping from a high orbit straight down to the floor
// (or vice versa) would be a far bigger and more disorienting jump than
// the old ladder's wrap ever produced. An Empty band (no stops) leaves the
// altitude untouched — there is nothing to step to.
func (s *SpawnCraft) stepAltitude(dir int) {
	body := s.currentParent()
	if body == nil {
		return
	}
	stops := sim.OrbitStops(s.currentSystem(), *body)
	if len(stops) == 0 {
		return
	}
	if s.preset != nil && dir > 0 {
		return // the last stop: hold
	}
	if s.preset != nil {
		s.setAltitude(stops[len(stops)-1]) // back to the ceiling
		return
	}
	idx := 0
	if dir > 0 {
		idx = len(stops) - 1 // already at/above the top stop: hold
		beyond := false
		for i, v := range stops {
			if v > s.altM+altitudeEpsilonM {
				idx = i
				beyond = true
				break
			}
		}
		if !beyond {
			// ADR 0065: one more step past the ceiling is the body's frozen
			// ellipse, when it has one.
			if ps := sim.OrbitPresetsFor(s.currentSystem(), *body); len(ps) > 0 {
				if s.preset == nil {
					s.setAltitude(ps[0].ApoAltM(*body))
					s.preset = &ps[0]
				}
				return
			}
		}
	} else {
		idx = 0 // already at/below the bottom stop: hold
		for i := len(stops) - 1; i >= 0; i-- {
			if stops[i] < s.altM-altitudeEpsilonM {
				idx = i
				break
			}
		}
	}
	s.setAltitude(stops[idx])
}

// maxAltInputDigits caps the typed ALTITUDE buffer (review finding #6).
// Neptune's Orbit Ceiling — ⅔ of the way to its SOI (ADR 0044 §3) — is the
// largest legal altitude anywhere in the shipped catalog (Sol, Lumen,
// Alpha Centauri, Kepler-452, TRAPPIST-1 combined) at ~57,768,751 km, an
// 8-digit number. 8 digits comfortably exceeds that (any 8-digit buffer
// tops out at 99,999,999km, ~73% more headroom) without leaving room for a
// held digit key to grow the "[%s_] km" line past the modal's width at 80
// columns (an unbounded buffer did exactly that, and commitAltInput's
// strconv.Atoi silently swallowed the resulting overflow). Capping the
// buffer makes that overflow branch structurally unreachable rather than a
// silent no-op — see commitAltInput's doc comment.
const maxAltInputDigits = 8

// handleAltInputKey drives the ALTITUDE edit box while it is open (ADR 0044
// §1). Both of the ADR's invariants are enforced structurally by this
// function's signature alone: every branch returns SpawnActionNone, so —
// (1) a half-typed number can never launch the form (there is no branch
// that returns SpawnActionConfirm), and (2) Esc can never cancel the whole
// form out from under the player (there is no branch that returns
// SpawnActionCancel; Esc only discards the buffer and closes the box).
// Only digits and backspace mutate the buffer; every other key (letters,
// arrows, tab) is ignored outright rather than parsed — sub-kilometre
// precision is deliberately not offered (25km is the smallest legal
// altitude anywhere in the game, so tenths could never matter), and
// non-digit input has no sane partial interpretation to fall back to. A
// digit typed once the buffer already holds maxAltInputDigits characters
// is ignored the same way a non-digit key is (review finding #6) — a held
// key can no longer grow the buffer without bound.
func (s *SpawnCraft) handleAltInputKey(key string) SpawnAction {
	switch key {
	case "esc":
		s.altEditing = false
		s.altInput = ""
	case "enter":
		s.commitAltInput()
		s.altEditing = false
		s.altInput = ""
	case "backspace":
		if n := len(s.altInput); n > 0 {
			s.altInput = s.altInput[:n-1]
		}
	default:
		if len(key) == 1 && key[0] >= '0' && key[0] <= '9' && len(s.altInput) < maxAltInputDigits {
			s.altInput += key
		}
	}
	return SpawnActionNone
}

// commitAltInput parses the typed buffer into a new altitude (ADR 0044
// §1). An empty buffer reverts to the prior value rather than clearing to
// zero or erroring — there is no "no altitude" reading the way VAB's Σ Δv
// target has a "no target" state (vab.go's setTarget), so the empty case
// here just leaves altM untouched and closes the box. A malformed buffer
// can't occur (handleAltInputKey only ever appends digits), so a parse
// error is a no-op rather than a user-facing rejection. The err branch
// below is now structurally unreachable in practice (review finding #6):
// handleAltInputKey caps the buffer at maxAltInputDigits, and an 8-digit
// all-9s string ("99999999") parses cleanly into an int well under
// strconv.Atoi's overflow range on every supported platform, so the
// silent-discard case this comment used to describe as merely unlikely is
// now ruled out by construction.
func (s *SpawnCraft) commitAltInput() {
	if s.altInput == "" {
		return
	}
	km, err := strconv.Atoi(s.altInput)
	if err != nil {
		return
	}
	s.setAltitude(float64(km) * 1000)
}

// altKmLabel formats an altitude (metres) as the whole-kilometre label
// every ALTITUDE state shows. Sub-kilometre precision is deliberately
// never offered (ADR 0044 §1).
//
// Review finding #7: this used to format with a bare "%.0f", showing e.g.
// "32097122 km" directly above a clamp note reading "32,097,122 km" (the
// notes use sim.CommaKm's comma grouping) — two number formats on one
// screen. Uses the same sim.CommaKm formatter as the notes rather than
// growing a second, non-grouped implementation here.
func altKmLabel(altM float64) string {
	return sim.CommaKm(altM) + " km"
}

// vesselMatches reports whether list row idx (a catalog loadout, Custom or a
// saved design) holds the find text in its name; everything matches no text.
func (s *SpawnCraft) vesselMatches(idx int) bool {
	if len(s.find.text) == 0 {
		return true
	}
	ids := s.orderedLoadoutIDs()
	name := "Custom"
	switch {
	case idx < len(ids):
		name = spacecraft.Loadouts[ids[idx]].Name
	case idx > len(ids) && idx-len(ids)-1 < len(s.designs):
		name = s.designs[idx-len(ids)-1].Name()
	}
	return s.find.matches(name)
}

// stepVessel moves the VESSEL TYPE pick step rows, skipping rows the find
// text hides; it stays put when nothing else matches.
func (s *SpawnCraft) stepVessel(step int) {
	n := s.loadoutChoiceCount()
	for i, idx := 0, s.loadoutIdx; i < n; i++ {
		idx = wrapIdx(idx+step, n)
		if s.vesselMatches(idx) {
			s.pickVessel(idx)
			return
		}
	}
}

// pickVessel puts the pick on list row idx. Nothing on step 2 changes.
func (s *SpawnCraft) pickVessel(idx int) {
	s.loadoutIdx, s.recCur = idx, 0
}

// vesselKey names the picked vessel, so its Recover choices stay its own.
func (s *SpawnCraft) vesselKey() string {
	switch {
	case s.IsCustomSelected():
		key := "custom"
		for _, st := range s.customStages {
			key += "|" + st.Name
		}
		return key
	case s.IsDesignSelected():
		return "design|" + s.SelectedDesignID()
	}
	return s.SelectedLoadoutID()
}

// vesselRows is step 1's list: category headings (ADR 0031 / S8), the catalog,
// Custom and the saved designs, plus the row the cursor is on. width is the
// room a row's text has.
func (s *SpawnCraft) vesselRows(width int) (out []listRow, cursor int) {
	idx := 0
	// The trailing role shows only where the one-screen form had room for it
	// beside its field column (spawnRoleRoom), so not at the Design Size.
	level := catalogLevel(s.catalogRows(), width)
	if level == 0 && catalogLevel(s.catalogRows(), width-spawnRoleRoom) > 0 {
		level = 1
	}
	grid := layoutCatalog(s.catalogRows(), level)
	n := 0
	add := func(text, note string) {
		if idx == s.loadoutIdx {
			cursor = len(out)
		}
		out = append(out, listRow{text: text, note: note})
	}
	gridRow := func() {
		g := grid[n]
		note := ""
		if g.tail != "" {
			note = g.tail
		}
		add(g.head+"  ", note)
	}
	for _, g := range s.groupedLoadouts() {
		header := true
		for range g.ids {
			if s.vesselMatches(idx) {
				if header {
					out = append(out, listRow{text: g.label, head: true})
					header = false
				}
				gridRow()
			}
			idx++
			n++
		}
	}
	// Trailing "Custom & Designs" group, never filtered by system (ADR 0031).
	for i := idx; i < s.loadoutChoiceCount(); i++ {
		if s.vesselMatches(i) {
			out = append(out, listRow{text: "Custom & Designs", head: true})
			break
		}
	}
	if s.vesselMatches(idx) {
		add("✎ Custom…  build-your-own  · assemble a stage stack", "")
	}
	idx++
	for i, d := range s.designs {
		resolved := len(s.designStagesAt(i)) > 0
		switch {
		case !s.vesselMatches(idx):
		case resolved:
			gridRow()
		default:
			// R4 #8: an unresolvable design has no stats to show; say why.
			noun := "parts"
			if len(d.Loadout.Parts) == 1 {
				noun = "part"
			}
			add(fmt.Sprintf("✎ %s  saved design  · %d %s, missing from catalog", d.Name(), len(d.Loadout.Parts), noun), "")
		}
		if resolved {
			n++
		}
		idx++
	}
	return out, cursor
}

// catalogRow is one catalog row's facts before layout: the columned figures
// come from the stage stack, the tail (stage count, role) is description.
type catalogRow struct {
	name, crew, role string
	stages           []spacecraft.Stage
}

// catalogRows lists the rows craftTypeLines draws in order: the visible
// loadouts, then each saved design that resolved to stages.
func (s *SpawnCraft) catalogRows() []catalogRow {
	var rows []catalogRow
	for _, g := range s.groupedLoadouts() {
		for _, id := range g.ids {
			l := spacecraft.Loadouts[id]
			rows = append(rows, catalogRow{name: l.Name, crew: crewTag(l), role: l.Role, stages: l.Stages})
		}
	}
	for i, d := range s.designs {
		if ds := s.designStagesAt(i); len(ds) > 0 {
			rows = append(rows, catalogRow{name: "✎ " + d.Name(), crew: "design", role: "saved design", stages: ds})
		}
	}
	return rows
}

// catalogGridRow is one laid-out row: head is the aligned name and figures,
// tail the Dim description after them.
type catalogGridRow struct{ head, tail string }

// padLeftCells right-aligns s in w display cells (lipgloss.Width, never a
// printf width verb, so wide glyphs stay honest).
func padLeftCells(s string, w int) string {
	if gap := w - lipgloss.Width(s); gap > 0 {
		return strings.Repeat(" ", gap) + s
	}
	return s
}

// layoutCatalog lays every row out as a table: name, crew, then dry mass,
// fuel mass and engine each in a column that starts at one cell for every
// row (thrust right-aligned so the " @" lines up), then the Dim tail
// (#595). level compacts as before (M3 / review #555): 0 is full, 1 drops
// the role from the tail (the group header above the rows already names
// it), 2 also drops the "Isp " word. The engine figure is never dropped.
func layoutCatalog(rows []catalogRow, level int) []catalogGridRow {
	type cells struct {
		dry, fuel, thrust, isp, tail string
		rcs                          bool
	}
	cs := make([]cells, len(rows))
	var wName, wCrew, wDry, wFuel, wThr, wIsp int
	maxW := func(w *int, s string) {
		if x := lipgloss.Width(s); x > *w {
			*w = x
		}
	}
	for i, r := range rows {
		c := &cs[i]
		c.dry = readout.Mass(spacecraft.SumDryMass(r.stages))
		if fuel := spacecraft.SumFuelMass(r.stages); fuel > 0 {
			c.fuel = readout.Mass(fuel)
		}
		if lit := spacecraft.LitSetStage(r.stages); lit.Thrust > 0 {
			c.thrust = readout.ThrustCell(lit.Thrust)
			c.isp = fmt.Sprintf("%.0f", lit.Isp)
		} else {
			c.rcs = true
		}
		var tail []string
		if len(r.stages) > 1 {
			tail = append(tail, fmt.Sprintf("%d stages", len(r.stages)))
		}
		if level < 1 && r.role != "" {
			tail = append(tail, r.role)
		}
		c.tail = strings.Join(tail, "  ")
		maxW(&wName, r.name)
		maxW(&wCrew, r.crew)
		maxW(&wDry, c.dry)
		maxW(&wFuel, c.fuel)
		maxW(&wThr, c.thrust)
		maxW(&wIsp, c.isp)
	}
	ispWord := "Isp "
	if level >= 2 {
		ispWord = ""
	}
	engW := wThr + len(" @ ") + len(ispWord) + wIsp + 1 // + "s"; Isp is left-aligned
	if engW < len("RCS-only") {
		engW = len("RCS-only")
	}
	out := make([]catalogGridRow, len(rows))
	wDryCell := len("dry ") + wDry
	wFuelCell := len("fuel ") + wFuel
	for i, r := range rows {
		c := cs[i]
		fuel := ""
		if c.fuel != "" {
			fuel = "fuel " + c.fuel
		}
		eng := "RCS-only"
		if !c.rcs {
			eng = padLeftCells(c.thrust, wThr) + " @ " + ispWord + c.isp + "s"
		}
		head := padCells(r.name, wName) + "  " + padCells(r.crew, wCrew) + "  " +
			padCells("dry "+c.dry, wDryCell) + "  " + padCells(fuel, wFuelCell) + "  " + padCells(eng, engW)
		out[i] = catalogGridRow{head: head, tail: c.tail}
	}
	return out
}

// catalogLevel is the least compaction at which every catalog row fits
// width cells (width<=0: no limit).
func catalogLevel(rows []catalogRow, width int) int {
	if width <= 0 {
		return 0
	}
	for level := 0; level < 2; level++ {
		fits := true
		for _, g := range layoutCatalog(rows, level) {
			w := lipgloss.Width(g.head)
			if g.tail != "" {
				w += 2 + lipgloss.Width(g.tail)
			}
			if w > width {
				fits = false
			}
		}
		if fits {
			return level
		}
	}
	return 2
}

// parentStatsLine is the Body row's note: surface gravity and mean radius.
func parentStatsLine(pb bodies.CelestialBody) string {
	return fmt.Sprintf("g %s  R %s", bodyGravity(pb), readout.Distance(pb.RadiusMeters()))
}

// bandWarning classifies the focused (parent, altitude) against the
// sampled CommNet coverage (#221) FOR THE CRAFT BEING SPAWNED: a crewed
// loadout is never comms-gated so it gets no warning at all, and the
// sampler models the selected craft's own best antenna — a Relay-Tug at
// the Moon links home and must not be warned off the exact spawn the band
// pressure exists to motivate (v0.32 review finding). A value in the
// degraded band names the band AND the fix (relays) for an ordinary
// probe; zero coverage is the out-of-range case and must not advise a
// relay. #283: for a relay-class craft (one that itself carries
// AntennaRelay hardware) the degraded tier is reframed as neutral
// information — "relays advised" is circular when the craft being spawned
// IS the relay, and the ⚠ warns the player off exactly the deployment
// that fixes the gap. The coverage number stays; only the warning framing
// and the fix-suffix go. Empty when the sampler is absent, the position
// mode doesn't orbit, the current parent has no legal orbit altitude at
// all, or coverage is clean — the form never guesses.
//
// ADR 0044 / S4: the cache key is now altitude in metres (bandCacheKey),
// not a ladder index — Render calls this only from altitudeNoteLines,
// which returns before reaching here while the edit box is open, so
// sampling (≈400 connectivity solves) runs on commit, never per keystroke.
//
// Returns the line text plus whether it should render with warning
// styling (⚠ lines) or neutral styling (the relay-class reframe).
func (s *SpawnCraft) bandWarning() (text string, isWarning bool) {
	if s.bandCoverage == nil || s.mode() != posOrbit || s.altBandEmpty {
		return "", false
	}
	if s.parentIdx < 0 || s.parentIdx >= len(s.parentBodies) {
		return "", false
	}
	crewed, antennaRangeM, relayClass := spawnCommsProfile(s.selectedCraftStages())
	if crewed {
		return "", false // crewed vessels are never comms-gated
	}
	key := bandCacheKey{parentIdx: s.parentIdx, altM: s.altM, antennaRangeM: antennaRangeM}
	cov, cached := s.bandCache[key]
	if !cached {
		c, ok := s.bandCoverage(s.parentBodies[s.parentIdx].ID, s.SelectedAltitudeM(), antennaRangeM)
		if !ok {
			return "", false
		}
		cov = c
		s.bandCache[key] = cov
	}
	switch {
	case cov <= 0:
		return "⚠ out of network reach, no signal at this body", true
	case cov < sim.CommBandDegradedThreshold:
		pct := int(cov*100 + 0.5)
		if relayClass {
			return fmt.Sprintf("coverage from here: ~%d%%", pct), false
		}
		return fmt.Sprintf("⚠ degraded comms band, ~%d%% coverage", pct), true
	}
	return "", false
}

// spawnCommsProfile derives the comms-relevant shape of a stage list the
// way vessel construction does: crewed if any stage carries a crewed
// command source, the best stage antenna's rated range (zero → the caller
// lets the sampler assume the EnsureCommandSource direct-basic backfill
// every non-debris vessel receives), and relayClass (#283) — whether the
// BUILT VESSEL, once resolved, actually forwards CommNet traffic.
//
// Review finding on #283/PR #390: relayClass used to be "any stage carries
// AntennaRelay hardware," which diverges from what the vessel resolves to.
// Spacecraft.SyncFields (internal/spacecraft/stage.go) picks the
// longest-ranged antenna across the whole stack as THE vessel's antenna —
// a custom loadout pairing a short relay antenna with a longer-ranged
// Direct dish resolves to Direct, not Relay. And commnet.go's forwarding
// gate additionally requires Controllable (a command source somewhere on
// the stack), not just relay hardware. So relayClass now runs the exact
// same resolution (via SyncFields, reused rather than re-derived) and the
// exact same forwarding condition, so the form and CommNet can't drift
// apart again: relayClass is true only when the resolved antenna is
// AntennaRelay AND the vessel is Controllable — anything else (a
// Direct-winning mixed loadout, or a relay antenna with no command source)
// falls back to the ordinary ⚠ consumer warning.
func spawnCommsProfile(stages []spacecraft.Stage) (crewed bool, antennaRangeM float64, relayClass bool) {
	craft := spacecraft.Spacecraft{Stages: stages}
	craft.SyncFields()
	return craft.Crewed, craft.AntennaRangeM, craft.AntennaKind == spacecraft.AntennaRelay && craft.Controllable
}

// currentParent returns the body the cursor is on, or nil.
func (s *SpawnCraft) currentParent() *bodies.CelestialBody {
	if s.parentIdx < 0 || s.parentIdx >= len(s.parentBodies) {
		return nil
	}
	return &s.parentBodies[s.parentIdx]
}

// crewTag is the spawn-form crewed/uncrewed label for a loadout, derived from
// its Crewed predicate — any stage with a crewed command source (ADR 0031 /
// S9). Plain text (no per-tag color) so it composes with the row's
// selection styling without nested ANSI.
func crewTag(l spacecraft.Loadout) string {
	if l.Crewed() {
		return "crewed"
	}
	return "uncrewed"
}

// designStagesAt returns the cached resolved stages of saved design i.
func (s *SpawnCraft) designStagesAt(i int) []spacecraft.Stage {
	if i < 0 || i >= len(s.designStages) {
		return nil
	}
	return s.designStages[i]
}
