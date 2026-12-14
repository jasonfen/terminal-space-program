package screens

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// SpawnCraft is the modal form opened by `n` on the orbit screen.
// v0.8.2+: four fields — craft type, parent body, altitude, and
// direction (prograde / retrograde). v0.8.3+ added a POSITION
// toggle (orbit / alongside). v0.9.2+ extended POSITION with a
// third option (launchpad) and the ALTITUDE field doubles as a
// LATITUDE picker when launchpad is selected. Tab cycles field
// focus; ←/→ edit the focused field; Enter spawns; Esc cancels.
type SpawnCraft struct {
	theme    Theme
	fieldIdx int // 0=loadout, 1=position, 2=parent, 3=alt/lat, 4=direction, 5=stack(custom only)

	loadoutIdx int
	// finding is true while VESSEL TYPE's `/` find line is up; find is its
	// text (the t card's find line, Jason 2026-12-14).
	finding      bool
	find         []rune
	systemName   string                 // set by Reset; names the default launch pad
	posMode      spawnPosMode           // v0.9.2+: tri-state — orbit / alongside / launchpad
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
	altM       float64 // metres above the parent's mean radius
	altEditing bool    // the typed-edit box is open (§1 state machine)
	altInput   string  // in-progress digits while altEditing
	// altLeftBox arms the ADR's third mockup frame: the player has just
	// stepped back out of the edit box, so the next Enter LAUNCHES rather
	// than reopening it. Any other key clears it, so the arming can never
	// outlive the moment — a player who tabs away and back gets "Enter to
	// edit" again, and can never launch by an Enter they meant for the box.
	altLeftBox   bool
	altNote      string // sim.ClampToOrbitBand's note, verbatim (raised/lowered/no-orbit)
	altBandEmpty bool   // true when the current parent has NO legal orbit altitude (Phobos/Deimos)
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
	inclLeftBox bool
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

	// The `recover:` row (ADR 0069 decision 12, spawn_recover.go). recoverSet holds
	// the player's choices by stage index (absent = the default); recCur is the
	// focused stage group; recEditing / recInput / recLeftBox are the ship-distance
	// box, as ALTITUDE's.
	recoverLZ  func(parentID string, latDeg, lonDeg float64, need int) (string, bool)
	recoverSet map[int]spacecraft.RecoverPick
	recCur     int
	recEditing bool
	recInput   string
	recLeftBox bool
}

type bandCacheKey struct {
	parentIdx     int
	altM          float64 // ADR 0044 / S4: metres, not a ladder index
	antennaRangeM float64
}

// stackFieldIdx is the form-field index of the STACK editor — only
// reachable (Tab includes it) when the Custom loadout is selected.
const stackFieldIdx = 5

// inclFieldIdx is the form-field index of INCLINATION (#566): a typed
// number of degrees shown as a second row inside the POSITION box, only
// reachable in orbit mode.
const inclFieldIdx = 6

// maxInclInputChars caps the typed INCLINATION buffer: "180.00" is the
// longest meaningful entry. Digits and one decimal point only.
const maxInclInputChars = 6

// inclStepDeg is how far a ←/→ step moves INCLINATION.
const inclStepDeg = 1.0

// spawnPosMode enumerates the v0.8.3 / v0.9.2 spawn-position modes.
type spawnPosMode int

const (
	posOrbit     spawnPosMode = iota // pre-v0.8.3 default — circular orbit
	posAlongside                     // v0.8.3+ — 25 m port to port ahead of the active vessel (ADR 0053)
	posLaunchpad                     // v0.9.2+ — surface co-rotating, altitude 0
)

// The ALTITUDE field (ADR 0044 / S4) is a typed number of whole
// kilometres, not a preset ladder — see setAltitude / stepAltitude below.
// The form's LATITUDE field cycles through the shared named-site list
// sim.LaunchSites (v0.17: hoisted to internal/sim so the form and the
// --launch-site CLI flag resolve the same set). Picking "Cape Canaveral"
// lands the craft on KSC LC-39A, not just at "the right latitude."

// NewSpawnCraft constructs the screen.
func NewSpawnCraft(th Theme) *SpawnCraft { return &SpawnCraft{theme: th} }

// Reset prepares the form for a fresh open. systemBodies is the
// list of bodies in the active system; defaultParentID is the body
// the parent-field cursor lands on initially (typically the active
// craft's current primary). v0.8.2+: replaces the v0.8.2-pre
// no-arg Reset.
func (s *SpawnCraft) Reset(systemBodies []bodies.CelestialBody, defaultParentID string, designs []spacecraft.Design, systemScale bodies.ScaleClass, systemName string, bandCoverage func(bodyID string, altM, antennaRangeM float64) (float64, bool)) {
	s.bandCoverage = bandCoverage
	s.bandCache = map[bandCacheKey]float64{}
	s.fieldIdx = 0
	s.loadoutIdx = 0
	s.finding, s.find = false, nil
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
	s.recoverSet, s.recCur, s.recEditing, s.recInput, s.recLeftBox = nil, 0, false, "", false
	s.systemScale = systemScale
	s.showAll = false
	s.posMode = posOrbit
	s.systemName = systemName
	s.latIdx = sim.DefaultLaunchSiteIndex(systemName) // KSC, except Lumen (equatorial, #461)
	s.retrograde = false
	s.parentBodies = systemBodies
	s.parentIdx = 0
	for i, b := range systemBodies {
		if b.ID == defaultParentID {
			s.parentIdx = i
			break
		}
	}
	s.altEditing = false
	s.altInput = ""
	s.altLeftBox = false
	s.inclDeg = spacecraft.SeedInclinationDeg
	s.inclEditing = false
	s.inclInput = ""
	s.inclLeftBox = false
	s.inclNote = ""
	// setAltitude must run AFTER parentBodies/parentIdx are set (it clamps
	// against the current parent) — 500km matches the v0.8.1 sister-spawn
	// default and the pre-S4 ladder's default rung.
	s.setAltitude(500_000)
}

// SpawnAction enumerates the form's outcomes.
type SpawnAction int

const (
	SpawnActionNone    SpawnAction = iota
	SpawnActionCancel              // esc
	SpawnActionConfirm             // enter — caller reads accessors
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
	if s.posMode != posOrbit {
		return nil
	}
	return s.preset
}

// SelectedRetrograde reports whether the player picked retrograde.
func (s *SpawnCraft) SelectedRetrograde() bool { return s.retrograde }

// SelectedAlongside reports whether the player picked the
// "alongside active craft" position. v0.8.3+.
func (s *SpawnCraft) SelectedAlongside() bool { return s.posMode == posAlongside }

// SelectedLaunchpad reports whether the player picked the
// surface-launchpad position. v0.9.2+.
func (s *SpawnCraft) SelectedLaunchpad() bool { return s.posMode == posLaunchpad }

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

// fieldOrder returns the field indices in visual (top-to-bottom) order,
// which is also the Tab order. The STACK editor (stackFieldIdx) renders
// directly below CRAFT TYPE (idx 0) and only exists while Custom is
// selected, so it slots in right after 0 — not at the end where its
// numeric index would otherwise put it. (Tabbing by numeric index made
// Tab from Custom jump past the visually-adjacent STACK picker to
// POSITION, only reaching STACK on the 5th tab — the reported bug.)
func (s *SpawnCraft) fieldOrder() []int {
	order := []int{0}
	if s.IsCustomSelected() {
		order = append(order, stackFieldIdx)
	}
	order = append(order, 1)
	if s.posMode == posOrbit {
		order = append(order, inclFieldIdx) // #566: the row under POSITION
	}
	order = append(order, 2, 3, 4)
	if s.recoverOffered() {
		order = append(order, recoverFieldIdx) // ADR 0069: the row under DIRECTION on the pad
	}
	return order
}

// SelectedInclinationDeg is the typed orbit inclination (degrees, parent
// equatorial frame). Only meaningful in orbit mode.
func (s *SpawnCraft) SelectedInclinationDeg() float64 { return s.inclDeg }

// CapturingText reports whether the ALTITUDE typed-edit box is currently
// open — the free-text surface App.capturingText() (app.go) must query
// (review finding #5) so the global boss-key intercept and keyboard-layout
// normalization are bypassed while a digit is being typed here, the same
// way they already are for the boss shell and the Saves browser's
// name-entry field. Named/shaped to match SavesScreen.CapturingText and
// SessionScreen.CapturingText.
func (s *SpawnCraft) CapturingText() bool {
	return s.altEditing || s.inclEditing || s.recEditing || s.finding
}

// HandleKey maps a raw key string to a SpawnAction. Tab cycles
// fields; ←/→ edit the focused field (↑/↓ too on VESSEL TYPE); Enter commits; Esc cancels.
//
// ADR 0044 / S4: while the ALTITUDE typed-edit box is open, this function
// hands off entirely to handleAltInputKey — a dedicated routine that can
// only ever return SpawnActionNone, so a half-typed number can never launch
// and Esc can never cancel the whole form out from under a box the player
// meant to keep (see handleAltInputKey's doc comment for both invariants).
func (s *SpawnCraft) HandleKey(key string) SpawnAction {
	if s.altEditing {
		return s.handleAltInputKey(key)
	}
	if s.inclEditing {
		return s.handleInclInputKey(key)
	}
	if s.recEditing {
		return s.handleRecoverInputKey(key)
	}
	if s.finding {
		return s.handleFindKey(key)
	}
	// Navigation follows fieldOrder (visual order). Locate the current
	// field in it; if the focus is no longer reachable — e.g. the player
	// cycled off Custom while parked on STACK — snap back to CRAFT TYPE so
	// a stale idx can't strand the cursor.
	order := s.fieldOrder()
	cur := 0
	found := false
	for i, f := range order {
		if f == s.fieldIdx {
			cur, found = i, true
			break
		}
	}
	if !found {
		s.fieldIdx, cur = order[0], 0
	}
	// Any key other than Enter disarms the just-left-the-box state, so the
	// "Enter now launches" frame lasts exactly as long as the player's
	// attention stayed on it — tab away, step an arrow, change the parent,
	// and Enter goes back to opening the box.
	if key != "enter" {
		s.altLeftBox = false
		s.inclLeftBox = false
		s.recLeftBox = false
	}
	switch key {
	case "esc":
		return SpawnActionCancel
	case "enter":
		// ADR 0044 §6: over an Empty Orbit Band (Phobos/Deimos) with
		// POSITION on orbit, Enter is dead everywhere in the form — the sim
		// would refuse the spawn, so the form must never confirm it. This
		// guard is field-independent on purpose: the player could be
		// focused on VESSEL TYPE or DIRECTION and still be parked on a
		// no-orbit body.
		if s.posMode == posOrbit && s.altBandEmpty {
			return SpawnActionNone
		}
		// ADR 0044 §1: focused on ALTITUDE in orbit mode, Enter is the edit
		// box's own key rather than the form's launch key — you step into
		// the box on purpose. Once you have stepped back out of it, the
		// very next Enter launches (the ADR's third mockup frame), so the
		// natural type-number-then-go gesture is Enter, digits, Enter,
		// Enter. altLeftBox is cleared by literally any other key below, so
		// this armed state cannot survive a change of mind.
		if s.fieldIdx == 3 && s.posMode == posOrbit && !s.altLeftBox {
			s.beginAltEdit()
			return SpawnActionNone
		}
		// #566: same gesture on INCLINATION.
		if s.fieldIdx == inclFieldIdx && s.posMode == posOrbit && !s.inclLeftBox && s.preset == nil {
			s.inclEditing = true
			s.inclInput = ""
			return SpawnActionNone
		}
		// ADR 0069 decision 13: on a `ship` choice Enter opens the distance box,
		// as ALTITUDE's; stepped back out, the next Enter launches.
		if s.fieldIdx == recoverFieldIdx && s.recoverOffered() && !s.recLeftBox && s.recoverPick(min(s.recCur, len(s.recoverGroups())-1)).Mode == spacecraft.RecoverShip {
			s.recEditing, s.recInput = true, ""
			return SpawnActionNone
		}
		return SpawnActionConfirm
	case " ", "space":
		if s.fieldIdx == recoverFieldIdx && s.recoverOffered() {
			s.recCur = (s.recCur + 1) % len(s.recoverGroups())
		}
	case "down", "up":
		// The vessel list reads top to bottom, so on VESSEL TYPE ↑/↓ walk it;
		// the other fields are stacked, so there ↑/↓ step field to field.
		step := 1
		if key == "up" {
			step = -1
		}
		if s.fieldIdx == 0 {
			s.cycleField(step)
		} else {
			s.fieldIdx = order[(cur+step+len(order))%len(order)]
		}
	case "/":
		if s.fieldIdx == 0 {
			s.finding = true
		}
	case "tab":
		s.fieldIdx = order[(cur+1)%len(order)]
	case "shift+tab":
		s.fieldIdx = order[(cur-1+len(order))%len(order)]
	case "left", "h":
		s.cycleField(-1)
	case "right", "l":
		s.cycleField(+1)
	case "a":
		// Add the picked catalog module on top of the working stack.
		// Form-local: only meaningful on the STACK field. A module is
		// usually one stage; the "lander" pick expands to the 2-stage LM
		// (Descent + Ascent) so it lands as one vessel.
		if s.fieldIdx == stackFieldIdx && s.IsCustomSelected() {
			if id := s.pickedPartID(); id != "" {
				if stages, ok := spacecraft.BuildModule(id); ok {
					s.customStages = append(s.customStages, stages...)
					// v0.14 / ADR 0011: a composite pick (CSM+LM) marks its
					// own top stages as the docked nose payload, so the
					// player gets the assembled composite without setting
					// the seam by hand. Clamped below.
					if top := spacecraft.ModuleNosePayloadTop(id); top > 0 {
						s.nosePayloadCount = top
					}
					s.clampNosePayload()
				}
			}
		}
	case "x":
		// Remove the top (last-added) stage.
		if s.fieldIdx == stackFieldIdx && s.IsCustomSelected() && len(s.customStages) > 0 {
			s.customStages = s.customStages[:len(s.customStages)-1]
			s.clampNosePayload()
		}
	case "d":
		// v0.14 / ADR 0011: cycle the Dock Seam — how many TOP stages form
		// the docked nose payload. Walks 0 (linear) → 1 → … → len-1 → 0,
		// keeping the core at ≥1 stage.
		if s.fieldIdx == stackFieldIdx && s.IsCustomSelected() && len(s.customStages) > 1 {
			s.nosePayloadCount = (s.nosePayloadCount + 1) % len(s.customStages)
		}
	case "f":
		// ADR 0031 / S10: toggle the scale-class system filter (filter to the
		// current system ↔ show all systems' craft). No-op in the Custom STACK
		// editor so it can't yank the player mid-build — the sibling stack keys
		// [a]/[x]/[d] are likewise field-guarded (S11 review fix). Re-point to
		// the top of the freshly-filtered list (the old index may now be hidden
		// / out of range) and keep the current field focus. Re-validate the
		// launch gate so a launchpad selection can't survive onto a craft that
		// can't lift off the parent — the same snap-back cycleField applies.
		if s.fieldIdx != stackFieldIdx {
			s.showAll = !s.showAll
			s.loadoutIdx = 0
			if s.posMode == posLaunchpad && !s.launchpadAllowed() {
				s.posMode = posOrbit
			}
		}
	}
	return SpawnActionNone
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

// cycleField nudges the focused field's value by step (typically
// ±1). Each field has its own wrap-around behaviour. v0.8.3+:
// added the position toggle (orbit / alongside). v0.9.2+: position
// is now a tri-state cycle (orbit / alongside / launchpad), and
// field 3 doubles as latitude when posMode=launchpad.
func (s *SpawnCraft) cycleField(step int) {
	switch s.fieldIdx {
	case 0:
		// +1 row for "Custom…", + the saved designs (v0.24). v0.10.1+.
		s.stepVessel(step) // the stages change: the recover choices go with them
	case stackFieldIdx:
		// STACK field: ←/→ moves the catalog part-picker cursor.
		s.partIdx = wrapIdx(s.partIdx+step, len(spacecraft.StageCatalogOrder))
	case 1:
		s.posMode = spawnPosMode(wrapIdx(int(s.posMode)+step, 3))
		// ADR 0031 / S9: skip launchpad in the cycle when the selected craft
		// can't lift off the selected parent (one extra step in the same
		// direction — only launchpad is gated, so one suffices).
		if s.posMode == posLaunchpad && !s.launchpadAllowed() {
			s.posMode = spawnPosMode(wrapIdx(int(s.posMode)+step, 3))
		}
	case 2:
		if len(s.parentBodies) > 0 {
			s.parentIdx = wrapIdx(s.parentIdx+step, len(s.parentBodies))
			// ADR 0044 §4: the typed altitude follows the player across a
			// parent change, re-clamped only when the new body can't hold
			// it. setAltitude is idempotent when the value is already
			// in-band, so this is a no-op (empty note) in the common case.
			s.setAltitude(s.altM)
		}
	case 3:
		if s.posMode == posLaunchpad {
			s.latIdx = wrapIdx(s.latIdx+step, len(sim.LaunchSites))
		} else {
			// ADR 0044 §2: arrows walk the body's derived Orbit Stops
			// rather than a hardcoded ladder.
			s.stepAltitude(step)
		}
	case 4:
		if s.preset == nil {
			s.retrograde = !s.retrograde
		}
	case inclFieldIdx:
		if s.preset == nil {
			s.setInclination(s.inclDeg + float64(step)*inclStepDeg)
		}
	case recoverFieldIdx:
		s.stepRecover(step)
	}
	// ADR 0031 / S9: a launchpad selection the new craft/parent can't support
	// (after cycling CRAFT TYPE or PARENT) snaps back to orbit, so the form
	// never confirms a pad spawn for a craft that can't lift off.
	if s.posMode == posLaunchpad && !s.launchpadAllowed() {
		s.posMode = posOrbit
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
// parent list. parentBodies is exactly the systemBodies Reset received, so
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
		s.inclLeftBox = true
	case "enter":
		if s.inclInput != "" {
			if v, err := strconv.ParseFloat(s.inclInput, 64); err == nil {
				s.setInclination(v)
			}
		}
		s.inclEditing = false
		s.inclInput = ""
		s.inclLeftBox = true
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

// inclinationLines is the INCLINATION row (plus its feedback) inside the
// POSITION box, orbit mode only.
func (s *SpawnCraft) inclinationLines() []string {
	var line string
	switch {
	case s.inclEditing:
		line = s.theme.Warning.Render(fmt.Sprintf("incl: [%s_]°", s.inclInput))
	default:
		line = "incl: " + s.fieldValue(inclFieldIdx, inclLabel(s.inclDeg))
		if s.preset != nil {
			// No "incl: " prefix: it would not fit the 38-cell POSITION box (ADR 0065 guard 6 text).
			line = s.theme.Dim.Render(strconv.FormatFloat(s.preset.InclDeg, 'f', 1, 64) + "°  set by the " + s.preset.Label)
		}
		if s.fieldIdx == inclFieldIdx && s.inclLeftBox {
			line += "  " + s.theme.Footer.Render("Enter now launches")
		}
	}
	out := []string{"  " + line}
	if s.preset != nil {
		return out
	}
	if s.inclNote != "" && !s.inclEditing {
		out = append(out, "    "+s.theme.Warning.Render("↳ "+s.inclNote))
	}
	return append(out, "  "+s.theme.Dim.Render("0° to 180°, above 90° is retrograde"))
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

// beginAltEdit opens the ALTITUDE typed-edit box (ADR 0044 §1) with an
// empty buffer — the mockup's box always starts fresh ("[4400_] km" typed
// from nothing, not "500" backspaced away first), and it keeps
// commitAltInput's empty-buffer case unambiguous: an Enter with nothing
// typed always means "leave it alone," never "I meant to keep editing the
// old digits."
func (s *SpawnCraft) beginAltEdit() {
	s.altEditing = true
	s.altInput = ""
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
		s.altLeftBox = true
	case "enter":
		s.commitAltInput()
		s.altEditing = false
		s.altInput = ""
		s.altLeftBox = true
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

// handleFindKey is VESSEL TYPE's find line: typed text narrows the list to the
// names that contain it and picks the first, arrows walk the matches, enter
// keeps the pick and esc clears the text (both close the line). Never spawns.
func (s *SpawnCraft) handleFindKey(key string) SpawnAction {
	switch key {
	case "esc", "enter":
		s.finding, s.find = false, nil
	case "backspace":
		if len(s.find) > 0 {
			s.find = s.find[:len(s.find)-1]
		}
	case "up", "left":
		s.cycleField(-1)
	case "down", "right":
		s.cycleField(+1)
	case "space", " ":
		s.typeFind(' ')
	default:
		if utf8.RuneCountInString(key) == 1 {
			r, _ := utf8.DecodeRuneInString(key)
			s.typeFind(r)
		}
	}
	return SpawnActionNone
}

// typeFind adds a character to the find text and, if the pick no longer
// matches, moves it to the first vessel that does.
func (s *SpawnCraft) typeFind(r rune) {
	if len(s.find) >= targetMenuNameRunes || r < ' ' {
		return
	}
	s.find = append(s.find, r)
	if !s.vesselMatches(s.loadoutIdx) {
		for i := range s.loadoutChoiceCount() {
			if s.vesselMatches(i) {
				s.pickVessel(i)
				return
			}
		}
	}
}

// vesselMatches reports whether list row idx (a catalog loadout, Custom or a
// saved design) holds the find text in its name; everything matches no text.
func (s *SpawnCraft) vesselMatches(idx int) bool {
	if len(s.find) == 0 {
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
	return strings.Contains(strings.ToLower(name), strings.ToLower(string(s.find)))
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

// pickVessel puts the pick on list row idx; the recover choices go with the
// old stages.
func (s *SpawnCraft) pickVessel(idx int) {
	s.loadoutIdx = idx
	s.recoverSet, s.recCur = nil, 0
}

// craftTypeLines flattens the CRAFT TYPE catalog — category headers (ADR
// 0031 / S8), the "Custom & Designs" group, the synthetic Custom entry,
// and any saved designs — into widgets.WindowLines suitable for
// widgets.Window, plus the line index the cursor (loadoutIdx) sits on.
// This is exactly the content the pre-#373 Render loop emitted inline;
// factoring it out is what lets Render window it instead of emitting
// every line.
func (s *SpawnCraft) craftTypeLines(avail int) (lines []widgets.WindowLine, cursorLine int) {
	idx := 0
	rows := s.catalogRows()
	level := catalogLevel(rows, avail-3) // 3 = craftRow's bullet cells
	grid := layoutCatalog(rows, level)
	n := 0
	for _, g := range s.groupedLoadouts() {
		header := true
		for range g.ids {
			if !s.vesselMatches(idx) { // the find line hides it
				idx++
				n++
				continue
			}
			if header {
				lines = append(lines, widgets.WindowLine{Text: "  " + s.theme.Primary.Render(g.label), IsHeader: true})
				header = false
			}
			// No row bullet: the ➤ glyph is the vessel's mark on the map,
			// not a list bullet (B11 / G9 Q5).
			if idx == s.loadoutIdx {
				cursorLine = len(lines)
			}
			lines = append(lines, widgets.WindowLine{Text: s.craftRowSplit(idx, grid[n].head, grid[n].tail)})
			idx++
			n++
		}
	}
	// Trailing "Custom & Designs" group — never filtered (ADR 0031). idx is now
	// visibleCatalogCount(), so the Custom row lands on the Custom index.
	tail := false
	for i := idx; i < s.loadoutChoiceCount(); i++ {
		tail = tail || s.vesselMatches(i)
	}
	if tail {
		lines = append(lines, widgets.WindowLine{Text: "  " + s.theme.Primary.Render("Custom & Designs"), IsHeader: true})
	}
	if s.vesselMatches(idx) {
		if idx == s.loadoutIdx {
			cursorLine = len(lines)
		}
		lines = append(lines, widgets.WindowLine{Text: s.craftRow(idx, "✎ Custom…  build-your-own  · assemble a stage stack")})
	}
	idx++
	for i, d := range s.designs {
		if !s.vesselMatches(idx) {
			if len(s.designStagesAt(i)) > 0 {
				n++
			}
			idx++
			continue
		}
		if idx == s.loadoutIdx {
			cursorLine = len(lines)
		}
		if len(s.designStagesAt(i)) > 0 {
			lines = append(lines, widgets.WindowLine{Text: s.craftRowSplit(idx, grid[n].head, grid[n].tail)})
			n++
		} else {
			// R4 #8: an unresolvable design has no stats to show; say why.
			noun := "parts"
			if len(d.Loadout.Parts) == 1 {
				noun = "part"
			}
			row := fmt.Sprintf("✎ %s  saved design  · %d %s, missing from catalog", d.Name(), len(d.Loadout.Parts), noun)
			lines = append(lines, widgets.WindowLine{Text: s.craftRow(idx, row)})
		}
		idx++
	}
	if len(lines) == 0 {
		lines = append(lines, widgets.WindowLine{Text: "  " + s.theme.Dim.Render(fmt.Sprintf("(no vessel matches %q)", string(s.find)))})
	}
	return lines, cursorLine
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

// craftTypeRowsFor picks the CRAFT TYPE window's row budget for a given
// terminal height: whatever is left after fixedLines (every other line Render emits — the
// title, VESSEL TYPE header, POSITION/PARENT BODY/ALTITUDE/DIRECTION, the
// footer, and the STACK editor when Custom is selected) so the rest of the
// form is never pushed off screen by the catalog window itself. height<=0
// means "no budget" (tests, and any caller with nothing to fit into) —
// the catalog renders unwindowed, matching the pre-#373 behavior. Never
// drops below 1 so the cursor's own row always renders.
func craftTypeRowsFor(height, fixedLines int) int {
	if height <= 0 {
		return 0 // widgets.Window treats <=0 as "show everything"
	}
	avail := height - fixedLines
	if avail < 1 {
		avail = 1
	}
	return avail
}

// spawnLegend is the key legend on the frame's bottom edge.
const spawnLegend = "[tab] field · [←/→] cycle · [f] system filter · [enter] spawn · [esc] cancel"

// The other two moments of the number fields (GK Q5, #589): the bottom edge
// follows what Enter and Esc do right now.
const (
	spawnLegendVessel      = "[tab] field · [↑/↓] vessel · [/] find · [f] system filter · [enter] spawn · [esc] cancel"
	spawnLegendFind        = "[type] a name · [↑/↓] pick · [enter] keep it · [esc] clear"
	spawnLegendNumberField = "[tab] field · [←/→] step · [enter] type a number · [f] system filter · [esc] cancel"
	spawnLegendRecover     = "[tab] field · [←/→] LZ · ship · none · [space] next stage · [f] system filter · [enter] spawn · [esc] cancel"
	spawnLegendRecoverShip = "[tab] field · [←/→] LZ · ship · none · [space] next stage · [enter] type km · [esc] cancel"
	spawnLegendNumberBox   = "[0-9] type · [backspace] erase · [enter] keep this number · [esc] put the old one back"
)

// legend picks the bottom edge for the form's current moment: a typing box is
// open (Enter keeps, Esc puts the old number back); focused on ALTITUDE or
// INCLINATION with Enter about to open a box; otherwise Enter spawns.
func (s *SpawnCraft) legend() string {
	switch {
	case s.finding:
		return spawnLegendFind
	case s.altEditing || s.inclEditing || s.recEditing:
		return spawnLegendNumberBox
	case s.fieldIdx == recoverFieldIdx && s.recoverOffered() && !s.recLeftBox && s.recoverPick(min(s.recCur, len(s.recoverGroups())-1)).Mode == spacecraft.RecoverShip:
		return spawnLegendRecoverShip
	case s.fieldIdx == recoverFieldIdx:
		return spawnLegendRecover
	case s.fieldIdx == 0:
		return spawnLegendVessel
	case s.posMode == posOrbit && !s.altBandEmpty &&
		((s.fieldIdx == 3 && !s.altLeftBox) || (s.fieldIdx == inclFieldIdx && !s.inclLeftBox)):
		return spawnLegendNumberField
	}
	return spawnLegend
}

// Render returns the form inside the shared frame (B11 / G9 Q4): the
// VESSEL TYPE catalog in a box on the left (windowed to the box), the
// POSITION / PARENT BODY / ALTITUDE (or LAUNCH SITE) / DIRECTION fields as
// titled boxes on the right, the STACK editor under the catalog when
// Custom is selected, and the legend on the bottom edge. width x height
// is the whole framed block (the App's Title Row sits above it); height<=0
// disables the windowing clamp (shows the whole catalog), handy for tests
// and any caller with no height budget.
func (s *SpawnCraft) Render(width, height int) string {
	lw, rw := spawnWidths(width)

	right := s.positionBoxes(rw)

	// Field 0: the ADR 0031 / S10 system-filter note over the windowed
	// catalog (category headers, loadouts, Custom & Designs), see
	// craftTypeLines/widgets.Window.
	var head []string
	// The system's Δv-to-orbit, stated once for the whole list (#504); it
	// used to trail every row, where it read as that vessel's figure.
	head = append(head, "  "+s.theme.Dim.Render(scaleHint(s.systemScale.Normalize())))
	if s.showAll {
		head = append(head, "  "+s.theme.Dim.Render(
			"showing all systems' vessels · [f] filter to this system"))
	} else if hidden := len(spacecraft.LoadoutOrder) - s.visibleCatalogCount(); hidden > 0 {
		noun := "vessels"
		if hidden == 1 {
			noun = "vessel"
		}
		head = append(head, "  "+s.theme.Dim.Render(fmt.Sprintf(
			"%d %s from other systems hidden · [f] show all", hidden, noun)))
	}
	head = append(head, "")

	var stack []string
	if s.IsCustomSelected() {
		stack = formBox(s.theme, s.boxTitle(stackFieldIdx, "STACK (bottom → top)"), s.stackLines(), lw)
	}

	catalogLines, cursorLine := s.craftTypeLines(lw - 2)
	// box overhead: top edge + title + bottom edge; the frame adds two rows.
	budget := craftTypeRowsFor(height, 5+len(head)+len(stack))
	rendered := widgets.Window(catalogLines, cursorLine, budget)
	// Safety net: widgets.Window's pinned header + "N more" markers add up
	// to 3 lines on top of budget (documented on Window), which
	// craftTypeRowsFor's estimate doesn't account for. Drop marker/pin
	// lines first (cheapest to lose) before ever touching a content row,
	// so the cursor's own row is the last thing trimmed.
	if height > 0 {
		if over := 5 + len(head) + len(stack) + len(rendered) - height; over > 0 {
			trimmed := rendered[:0]
			dropped := 0
			for _, r := range rendered {
				if dropped < over && r.Kind != widgets.LineContent {
					dropped++
					continue
				}
				trimmed = append(trimmed, r)
			}
			rendered = trimmed
		}
	}
	ls := append([]string{}, head...)
	for _, r := range rendered {
		ls = append(ls, r.Text)
	}
	title := s.boxTitle(0, "VESSEL TYPE")
	if s.finding {
		title += "  find: " + string(s.find) + "▏"
	}
	left := formBox(s.theme, title, ls, lw)
	left = append(left, stack...)

	return formFrame(s.theme, joinBoxes(left, right, lw, 1), width, height, s.theme.Footer.Render(s.legend()))
}

// spawnWidths splits a framed block of the given width into the catalog
// column and the field-box column (a one-cell gutter between).
func spawnWidths(width int) (lw, rw int) {
	inner := width - 2*frameInset
	rw = clampI(inner*29/100, 40, 48)
	return inner - rw - 1, rw
}

// boxTitle is a field box's title: bold cyan (the Title style) while the
// field has focus, plain cyan otherwise, so focus needs no triangle of its
// own (B11 / G9 Q5). formBox renders titles in Primary; the focused one
// carries its own bold on top.
func (s *SpawnCraft) boxTitle(idx int, label string) string {
	if s.fieldIdx == idx {
		return s.theme.Title.Render(label)
	}
	return label
}

// stackLines is the STACK editor's body, shown only when Custom is
// selected (v0.10.1+): the working stack bottom to top, the catalog
// part-picker, and the add/remove key hints. Field idx 5 (stackFieldIdx).
func (s *SpawnCraft) stackLines() []string {
	var lines []string
	if len(s.customStages) == 0 {
		lines = append(lines, "  "+s.theme.Dim.Render("(empty: pick a part below and press [a] to add)"))
	} else {
		// v0.14 / ADR 0011: the Dock Seam splits the stack into the
		// linear firing core (bottom) and the docked nose payload (top
		// nosePayloadCount stages). seam == len means no seam (linear).
		seam := len(s.customStages) - s.nosePayloadCount
		for i := len(s.customStages) - 1; i >= 0; i-- {
			if s.nosePayloadCount > 0 && i == seam-1 {
				lines = append(lines, "  "+s.theme.Warning.Render(
					"── dock seam ──  (above = nose payload, [U]ndock to release)"))
			}
			st := s.customStages[i]
			var tag string
			switch {
			case s.nosePayloadCount > 0 && i >= seam:
				tag = "nose payload"
			case i == 0:
				tag = "bottom/fires first"
			case s.nosePayloadCount > 0 && i == seam-1:
				tag = "core survivor"
			case i == len(s.customStages)-1:
				tag = "top/core"
			default:
				tag = "mid"
			}
			eng := fmt.Sprintf("%s @ %.0fs", readout.ThrustCell(st.Thrust), st.Isp)
			if st.Thrust == 0 {
				eng = "RCS-only"
			}
			lines = append(lines, "  "+s.theme.Primary.Render(
				fmt.Sprintf("%s  dry %s fuel %s  %s  (%s)",
					padCells(st.Name, 7), readout.Mass(st.DryMass), readout.Mass(st.FuelMass), eng, tag)))
		}
	}
	// Catalog part-picker line.
	lines = append(lines, "")
	pid := s.pickedPartID()
	if m, ok := spacecraft.StageCatalog[pid]; ok {
		// Show combined mass/engine for the module the pick contributes —
		// a multi-stage module (the 2-stage lander) reads as one unit
		// with its bottom stage's engine firing first.
		stages, _ := spacecraft.BuildModule(pid)
		name := m.Name
		eng := "RCS-only"
		if lit := spacecraft.LitSetStage(stages); lit.Thrust > 0 {
			eng = fmt.Sprintf("%s @ %.0fs", readout.ThrustCell(lit.Thrust), lit.Isp)
		}
		if len(stages) > 1 {
			name = fmt.Sprintf("%s (%d-stage)", m.Name, len(stages))
		}
		pickLabel := fmt.Sprintf("%s  [%s]  dry %s fuel %s  %s",
			name, m.Tier,
			readout.Mass(spacecraft.SumDryMass(stages)), readout.Mass(spacecraft.SumFuelMass(stages)), eng)
		lines = append(lines, "  "+s.fieldValue(stackFieldIdx, "part: "+pickLabel))
	}
	lines = append(lines, "  "+s.theme.Footer.Render(
		"[←/→] pick part  [a] add on top  [x] remove top  [d] dock seam"))
	return lines
}

// parentStatsLine is the PARENT BODY box's second line: surface gravity and
// mean radius through the readout helpers, `g 9.807 m/s²  R 6371 km`.
func parentStatsLine(pb bodies.CelestialBody) string {
	return fmt.Sprintf("g %s  R %s", bodyGravity(pb), readout.Distance(pb.RadiusMeters()))
}

// positionBoxes is the right-hand column: one titled box per field.
func (s *SpawnCraft) positionBoxes(rw int) []string {
	var out []string
	box := func(idx int, title string, lines []string) {
		out = append(out, formBox(s.theme, s.boxTitle(idx, title), lines, rw)...)
	}
	width := rw
	// Field 1: position mode, a tri-state cycle. orbit (uses PARENT
	// + ALTITUDE + DIRECTION below); alongside (25 m port to port ahead
	// of the active nose, outside the gate; all three ignored);
	// launchpad (surface, parent + LATITUDE only, direction ignored).
	var posLabel string
	switch s.posMode {
	case posAlongside:
		posLabel = "alongside (25 m port to port)"
	case posLaunchpad:
		posLabel = "launchpad (surface, co-rotating)"
	default:
		posLabel = "circular orbit"
	}
	posLines := []string{"  " + s.fieldValue(1, posLabel)}
	if s.posMode == posOrbit {
		posLines = append(posLines, s.inclinationLines()...)
	}
	// ADR 0031 / S9: when the selected craft can't lift off the selected
	// parent, the cycle skips launchpad: note why, so the missing option
	// doesn't read as a bug.
	if !s.launchpadAllowed() {
		note := "launchpad unavailable, TWR < 1 on this body"
		if pb := s.currentParent(); pb != nil {
			note = fmt.Sprintf("launchpad unavailable, can't lift off %s (TWR < 1)", pb.EnglishName)
		}
		for _, ln := range wrapText(note, rw-6) {
			posLines = append(posLines, "  "+s.theme.Dim.Render(ln))
		}
	}
	box(1, "POSITION", posLines)

	// Field-3 + field-4 dim/disable masks vary by mode:
	// - orbit:     all three orbit-defining fields enabled
	// - alongside: parent + alt + direction all dimmed
	// - launchpad: parent + latitude (replaces alt) enabled,
	//              direction dimmed
	dimParent := s.posMode == posAlongside
	dimAlt := s.posMode != posOrbit
	dimDir := s.posMode != posOrbit

	// Field 2: parent body, a single-line cycle.
	// The name rides the cycle row; gravity and radius sit on their own
	// line, because the longest names (18 cells) leave no room for both
	// readouts inside the 32-cell label budget at the 140x40 Design Size.
	parentLabel := "(none)"
	var parentLines []string
	if pb := s.currentParent(); pb != nil {
		parentLabel = pb.EnglishName
	}
	parentLines = append(parentLines, "  "+s.fieldValueDimmed(2, parentLabel, dimParent))
	if pb := s.currentParent(); pb != nil {
		parentLines = append(parentLines, "  "+s.theme.Dim.Render(parentStatsLine(*pb)))
	}
	box(2, "PARENT BODY", parentLines)

	// Field 3: altitude (orbit) or launch site (launchpad), a preset cycle.
	if s.posMode == posLaunchpad {
		site := sim.LaunchSites[s.latIdx]
		siteName := sim.LaunchSiteLabel(s.systemName, site)
		hemi := "N"
		latAbs := site.LatitudeDeg
		if latAbs < 0 {
			hemi = "S"
			latAbs = -latAbs
		}
		lonHemi := "E"
		lonAbs := site.LongitudeEastDeg
		if lonAbs < 0 {
			lonHemi = "W"
			lonAbs = -lonAbs
		}
		// Special case: Equator + North Pole have no meaningful
		// longitude (great circle / pole): show coords without
		// the longitude when the offset is 0 to keep the label
		// readable.
		var siteLabel string
		if site.LongitudeEastDeg == 0 && (site.LatitudeDeg == 0 || site.LatitudeDeg == 90) {
			siteLabel = fmt.Sprintf("%s  (%.2f° %s)", siteName, latAbs, hemi)
		} else {
			siteLabel = fmt.Sprintf("%s  (%.2f° %s, %.2f° %s)",
				siteName, latAbs, hemi, lonAbs, lonHemi)
		}
		box(3, "LAUNCH SITE", []string{"  " + s.fieldValueDimmed(3, siteLabel, false)})
	} else {
		altLines := []string{"  " + s.altitudeValueLine(dimAlt)}
		if !dimAlt {
			altLines = append(altLines, s.altitudeNoteLines(width)...)
		}
		box(3, "ALTITUDE", altLines)
	}

	// Field 4: direction, a toggle. Ignored in launchpad mode.
	dirLabel := "prograde"
	if s.retrograde {
		dirLabel = "retrograde"
	}
	dirLine := s.fieldValueDimmed(4, dirLabel, dimDir)
	if s.preset != nil && !dimDir {
		dirLine = s.theme.Dim.Render("prograde  set by the " + s.preset.Label)
	}
	box(4, "DIRECTION", []string{"  " + dirLine})
	if s.recoverOffered() {
		box(recoverFieldIdx, "RECOVER", s.recoverLines())
	}
	return out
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
	if s.bandCoverage == nil || s.posMode != posOrbit || s.altBandEmpty {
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
		return fmt.Sprintf("⚠ degraded comms band, ~%d%% coverage, relays advised", pct), true
	}
	return "", false
}

// altitudeValueLine renders field 3's value in orbit/alongside mode (ADR
// 0044 §1/§6): the dimmed (ignored) label in alongside mode, the typed-edit
// box while it's open, a "no orbit here" placeholder over an Empty Orbit
// Band, or the normal focused/unfocused cycle-field display otherwise.
func (s *SpawnCraft) altitudeValueLine(dimmed bool) string {
	label := altKmLabel(s.altM)
	if dimmed {
		return s.fieldValueDimmed(3, label, true)
	}
	if s.altEditing {
		return s.theme.Warning.Render(fmt.Sprintf("[%s_] km", s.altInput))
	}
	if s.altBandEmpty {
		return s.theme.Dim.Render("——  no orbit here")
	}
	if s.preset != nil {
		label = s.preset.Label
	}
	val := s.fieldValue(3, label)
	if s.fieldIdx == 3 && s.altLeftBox {
		val += "  " + s.theme.Footer.Render("Enter now launches")
	}
	return val
}

// altitudeNoteLines renders the feedback line(s) under ALTITUDE (ADR 0044
// §4/§6). An Empty Orbit Band's ✕ explanation (from sim.ClampToOrbitBand's
// note, verbatim, word-wrapped to width) wins outright since Enter is dead
// there and nothing else applies. Otherwise the clamp move (↳, also
// verbatim) and the comms band warning (⚠) are independent facts about the
// SAME number and both render when both are live, clamp first.
//
// Review finding #2: this used to let the clamp note win outright, on the
// premise (the ADR's own scope-exclusion note) that "the ↳ line replaces
// the vertical space the ⚠ line already occupies." That reasoning holds
// for a TRANSIENT clamp — the player just typed or arrowed past an edge,
// the note explains the bounce, and it will go quiet again once they move
// off it. It does not hold for a body whose Orbit Band ceiling sits below
// the 500km Reset default (Enceladus at 157km, Lumen's Mote at 75km): the
// form opens ALREADY clamped, so altNote is non-empty from the very first
// frame, and the comms warning — a standing property of the spawn, not
// feedback about a keypress — never rendered at all unless the player
// happened to nudge an arrow first. Showing both (one extra line, in the
// already-tracked #373 form-height budget) means a comms-relevant spawn at
// a low-ceiling body is never silently hidden behind a number.
func (s *SpawnCraft) altitudeNoteLines(width int) []string {
	if s.altEditing {
		return nil
	}
	if s.altBandEmpty {
		innerWidth := width - 6
		wrapped := wrapText(s.altNote, innerWidth)
		out := make([]string, 0, len(wrapped))
		for i, ln := range wrapped {
			text := "✕ " + ln
			if i > 0 {
				text = "  " + ln
			}
			out = append(out, "    "+s.theme.Alert.Render(text))
		}
		return out
	}
	var out []string
	if s.preset != nil {
		if body := s.currentParent(); body != nil {
			p := s.preset
			out = append(out,
				"    "+fmt.Sprintf("%s x %s km · %s° · %d h", sim.CommaKm(p.PeriAltM(*body)), sim.CommaKm(p.ApoAltM(*body)), strconv.FormatFloat(p.InclDeg, 'f', -1, 64), int(p.PeriodS(*body)/3600+0.5)),
				"    "+s.theme.Dim.Render(p.Note))
		}
	}
	if s.altNote != "" {
		for i, ln := range wrapText("↳ "+s.altNote, width-6) {
			if i > 0 {
				ln = "  " + ln
			}
			out = append(out, "    "+s.theme.Warning.Render(ln))
		}
	}
	if warn, isWarning := s.bandWarning(); warn != "" {
		style := s.theme.Warning
		if !isWarning {
			style = s.theme.Dim
		}
		for i, ln := range wrapText(warn, width-6) {
			if i > 0 {
				ln = "  " + ln
			}
			out = append(out, "  "+style.Render(ln))
		}
	}
	return out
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

// craftRow renders one selectable CRAFT TYPE row (a catalog loadout, the
// Custom entry, or a saved design) at selectable index `idx`: the cursor
// marker plus the row's selection styling — warning when the cursor is on it
// and CRAFT TYPE is focused, primary when selected-but-unfocused, dim
// otherwise. Factored from the three formerly-duplicated row blocks (ADR 0031
// / S8). Group headers are rendered inline by Render and are not rows.
func (s *SpawnCraft) craftRow(idx int, label string) string {
	marker := "  "
	row := s.theme.Dim.Render(label)
	if s.loadoutIdx == idx {
		marker = s.theme.Primary.Render("▸") + " "
		if s.fieldIdx == 0 {
			row = s.theme.Warning.Render(label)
		} else {
			row = s.theme.Primary.Render(label)
		}
	}
	return " " + marker + row
}

// craftRowSplit is craftRow for a columned catalog row: head in the row's
// state style (plain unselected, Primary / Warning when selected), tail in
// Dim always, so the description recedes behind the figures (#595).
func (s *SpawnCraft) craftRowSplit(idx int, head, tail string) string {
	marker := "  "
	row := head
	if s.loadoutIdx == idx {
		marker = s.theme.Primary.Render("▸") + " "
		if s.fieldIdx == 0 {
			row = s.theme.Warning.Render(head)
		} else {
			row = s.theme.Primary.Render(head)
		}
	}
	if tail != "" {
		row += "  " + s.theme.Dim.Render(tail)
	}
	return " " + marker + row
}

// fieldValue returns the rendered value, with cycle hints when the
// field is focused.
func (s *SpawnCraft) fieldValue(idx int, label string) string {
	// ‹ value › is the one "left/right changes this" mark (B11 / G9 Q5).
	if s.fieldIdx == idx {
		return s.theme.Warning.Render("‹ " + label + " ›")
	}
	return "‹ " + label + " ›"
}

// fieldValueDimmed is fieldValue with an "inactive" state — used
// for orbit-defining fields when POSITION = alongside makes them
// irrelevant. v0.8.3+.
func (s *SpawnCraft) fieldValueDimmed(idx int, label string, dimmed bool) string {
	if dimmed {
		return s.theme.Dim.Render(label + "  (ignored)")
	}
	return s.fieldValue(idx, label)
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

// scaleHint maps a normalized ScaleClass to the spawn list's header line
// (the system's Δv to orbit). The Δv-to-orbit figures come from ADR 0014: ~9.4 km/s for the
// real (Sol) fleet, ~3.4 km/s for the stripped-back (Lumen) fleet. An
// unrecognized tag falls through to the real-scale wording so a future
// overlay class never renders blank.
func scaleHint(scale bodies.ScaleClass) string {
	switch scale {
	case bodies.ScaleStrippedBack:
		return "this system: stripped-back scale, ~3.4 km/s to orbit"
	default:
		return "this system: real scale, ~9.4 km/s to orbit"
	}
}
