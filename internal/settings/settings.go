// Package settings holds the player's global UI preferences — currently
// the default visibility of each orbit-screen Chip — persisted to a
// standalone settings.json under $XDG_CONFIG_HOME/terminal-space-program/.
//
// This is application preference, not game state: it lives in global
// config (the theme.json precedent), applies across all saves, and is
// deliberately kept out of the save envelope (ADR 0010, rejected
// alternative "Persist prefs in the save file"). It is also kept separate
// from theme.json — colour and visibility are distinct concerns.
//
// The package is pure data + persistence with no UI and no upward
// dependency: the tui reads a Settings value and the Settings screen
// mutates it through SetChip; nothing here imports the tui.
package settings

import (
	"strings"
	"time"
)

// Chip identifies one toggle-able orbit-screen Chip — the contextual
// blocks that ADR 0010 moves out of the slim HUD column and onto canvas
// corners. The string value is the stable JSON key in settings.json.
//
// The Navball is intentionally absent: it is a Panel, not a Chip
// (CONTEXT.md §"HUD & overlays"), and whether it gains a Settings toggle
// is a live v0.13 open question. If it does, adding a ChipNavball const
// to AllChips is sufficient — the on-disk map tolerates the new key.
type Chip string

const (
	// The eight ADR 0051 instrument-box ids, in the boxes' own ruled
	// order (decision 1: left ENGINE/PROPELLANT/GUIDANCE/COMMS/STAGES/
	// MISSION, right NAVIGATION/TARGET). ChipTarget, ChipStages and
	// ChipMissions predate the ADR and are re-pointed here to name the
	// boxes that absorbed their old chips, rather than adding synonyms;
	// ChipComms likewise, unchanged in spelling since COMMS was already
	// its own chip. ChipEngine, ChipPropellant, ChipGuidance and
	// ChipNavigation are new: the four boxes that had no single
	// predecessor chip to re-point.
	ChipEngine     Chip = "engine"
	ChipPropellant Chip = "propellant"
	ChipGuidance   Chip = "guidance"
	ChipNavigation Chip = "navigation"
	ChipComms      Chip = "comms" // v0.23 (ADR 0027): CommNet link status; re-pointed to the COMMS box
	ChipTarget     Chip = "target"
	ChipStages     Chip = "stages"
	ChipMissions   Chip = "missions" // v0.21 (ADR 0025): re-pointed to the MISSION box

	// ChipNodes no longer names a Settings-toggleable chip (the NODES
	// box retired into ENGINE's node row, decision 1) but the constant
	// stays: orbit_chip_builders.go still stamps it onto ENGINE's
	// builtChip purely so app.go's click routing can recognise "the
	// player clicked the node row" and open the maneuver planner, a
	// HitChip lookup that has nothing to do with visibility. Deliberately
	// absent from AllChips/chipLabels below: ChipEngine is the box's
	// real visibility id now.
	ChipNodes Chip = "nodes"

	// Notice ids (ADR 0051 decision 7 / the notice bay): untouched by
	// this ADR, still their own Settings toggles.
	ChipChute           Chip = "chute"
	ChipCapture         Chip = "capture"
	ChipFrameTransition Chip = "frameTransition"
	ChipSOIPass         Chip = "soiPass"

	// Surface marks (ADR 0066 decision 6): the `y` card's rows. They filter
	// what the orbit map draws, never what the `t` menu lists.
	ChipMarksLanded   Chip = "marks.landed"
	ChipMarksFlags    Chip = "marks.flags"
	ChipMarksWrecks   Chip = "marks.wrecks"
	ChipMarksShips    Chip = "marks.ships"
	ChipMarksPoints   Chip = "marks.points" // ADR 0078: the ⚐ points
	ChipMarksPartners Chip = "marks.partners"
	ChipCoverageNow   Chip = "coverage.now" // wired by the coverage overlay slice
)

// Note: the eight ADR 0051 instrument boxes are NOT toggleable off the
// same way a notice is: a player can switch one off in Settings (its
// slot goes blank rather than closing up, decision 16), but F2 Declutter
// hides all eight together regardless of individual Settings choices,
// except ENGINE and PROPELLANT, which stay through Declutter while an
// engine is lit (ADR 0010's fuel/live-burn-never-hidden rule, decision
// 16). See orbit_chip_builders.go (navigationBoxesInOrder) and
// CONTEXT.md §"HUD & overlays".

// AllChips is the canonical, display-ordered list of toggle-able Chips.
// The Settings screen (slice 3) iterates this — never the underlying map,
// whose iteration order is unspecified — so toggles render in a stable
// order. Append-only: order is part of the UI contract.
var AllChips = []Chip{
	ChipEngine,
	ChipPropellant,
	ChipGuidance,
	ChipNavigation,
	ChipComms,
	ChipTarget,
	ChipStages,
	ChipMissions,
	ChipChute,
	ChipCapture,
	ChipFrameTransition,
	ChipSOIPass,
	ChipMarksLanded,
	ChipMarksFlags,
	ChipMarksWrecks,
	ChipMarksPartners,
	ChipCoverageNow,
	ChipMarksShips, // appended: the list is append-only
	ChipMarksPoints,
}

// chipLabels maps each Chip to the human-readable name the Settings
// screen shows. Kept here so the player-facing chip vocabulary lives in
// one place next to the identifiers.
var chipLabels = map[Chip]string{
	ChipEngine:          "Engine",
	ChipPropellant:      "Propellant",
	ChipGuidance:        "Guidance",
	ChipNavigation:      "Navigation",
	ChipComms:           "Comms",
	ChipTarget:          "Target",
	ChipStages:          "Stages",
	ChipMissions:        "Mission checklist",
	ChipChute:           "Chute",
	ChipCapture:         "Capture preview",
	ChipFrameTransition: "Frame transition",
	ChipSOIPass:         "SOI pass",
	ChipMarksLanded:     "Landed vessels",
	ChipMarksFlags:      "Flags",
	ChipMarksWrecks:     "Wrecks",
	ChipMarksShips:      "Ships",
	ChipMarksPoints:     "Points",
	ChipMarksPartners:   "Partners' marks",
	ChipCoverageNow:     "Coverage now",
}

// Label returns the display name for c, falling back to the raw key for
// any Chip without an explicit label (so a future const can't silently
// render blank).
func (c Chip) Label() string {
	if l, ok := chipLabels[c]; ok {
		return l
	}
	return string(c)
}

// Settings is the on-disk shape of settings.json. The zero value is a
// valid all-defaults configuration (every Chip visible), which is exactly
// what an absent file represents. A top-level struct (rather than a bare
// map) reserves room for future, non-visibility preferences — units, and
// so on — without a breaking change.
type Settings struct {
	// ChipVisibility records only the Chips the player has explicitly
	// overridden. A Chip absent from the map (or a nil map) is visible by
	// default, so the defaults-all-on behaviour costs zero bytes on disk
	// and unknown keys from a newer build are tolerated and ignored.
	ChipVisibility map[Chip]bool `json:"chips,omitempty"`

	// TutorialEnabled gates the built-in Flight School program (ADR 0025 §2
	// / v0.21 Slice 7). On unless switched off (grilled 2026-09-04, #425):
	// a nil pointer — an absent field, true for both a fresh install and
	// every pre-#425 install, since omitempty on the old plain-bool field
	// dropped `false` and there was never an on-disk way to tell "never
	// decided" from "chose off" — reads as on. A legacy on-disk
	// `"tutorialEnabled": true` also still reads as on. Only an explicit
	// stored `false`, set via SetTutorialEnabled(false) from the Settings
	// screen, silences it, and that choice persists across restarts.
	// Read through TutorialOn(), never dereference directly.
	TutorialEnabled *bool `json:"tutorialEnabled,omitempty"`

	// ChallengesEnabled gates the Challenge ladder program. Stays opt-in:
	// the zero value (false) is off, and a fresh sandbox shows no
	// challenges until the player opts in via the Settings screen.
	// omitempty keeps the default-off state costing zero bytes on disk.
	ChallengesEnabled bool `json:"challengesEnabled,omitempty"`

	// KeyboardLayout names the player's physical keyboard layout (ADR 0022),
	// e.g. "qwerty" or "qwertz". The tui maps it to a keylayout.Layout to
	// normalize keypresses to QWERTY positions before binding-matching.
	// Empty (the common case / absent field) means QWERTY. Stored as a raw
	// string so this package keeps zero dependency on keylayout — the tui
	// owns resolution and validation.
	KeyboardLayout string `json:"keyboardLayout,omitempty"`

	// AutosaveIntervalMin is the wall-clock interval, in real minutes,
	// between periodic autosaves into the rotating ring (v0.26 S4 /
	// ADR 0033 §E). A pointer so the two meaningful "empty" states stay
	// distinct under omitempty: nil (absent field — the common case)
	// means the 5-minute default, while an explicit 0 means "off"
	// (interval autosave disabled; the on-quit autosave still fires).
	// Read through AutosaveInterval / AutosaveIntervalMinutes rather
	// than dereferencing directly.
	AutosaveIntervalMin *int `json:"autosaveIntervalMin,omitempty"`

	// RecordingWindowDays is how many sim-days of a vessel's Flight
	// Recording are kept (ADR 0062 decision 9). A pointer so an absent
	// field means the default; read through RecordingWindow.
	RecordingWindowDays *int `json:"recordingWindowDays,omitempty"`

	// EmptyReadings is the Empty readings choice (ADR 0051 W6, #482):
	// what the instrument boxes do with boxes and rows that have nothing
	// to say. Stored as a raw string so a hand-edited or newer-build value
	// never fails the load; read through EmptyReadingsMode, which maps an
	// absent or unknown value to the Tidy default.
	EmptyReadings string `json:"emptyReadings,omitempty"`

	// CoverageLap is the `y` card's coverage row on its "over a lap" step
	// (ADR 0078 decision 5). The row cycles now, over a lap, off; "now" is the
	// default and rides ChipCoverageNow, so this is set only while on the lap
	// step (ChipCoverageNow is false then, so the two tints never draw at once).
	CoverageLap bool `json:"coverageLap,omitempty"`

	// LookName is the player's Look (ADR 0072): how the map turns pixels
	// into characters. Raw string so a hand-edited or newer-build value
	// never fails the load; read through LookMode, which maps an absent or
	// unknown value to Dots.
	LookName string `json:"look,omitempty"`

	// LookDefault is the look a player who never chose one starts on (#1077):
	// set at start-up from the terminal (DetectLook), never written to
	// settings.json, and never consulted once LookName holds a value, so a
	// saved look, saved "dots" included, always wins.
	LookDefault Look `json:"-"`

	// GroundName is F6's choice of ground pictures in the solid looks (ADR
	// 0080 decision 9): clouds and relief, relief only, clouds only, or
	// neither. Raw string like LookName; read through GroundMode, which maps
	// an absent or unknown value to both.
	GroundName string `json:"ground,omitempty"`
}

// Ground is which of the solid looks' ground pictures show (ADR 0080
// decision 9). Earth's close-up pattern is not one of them: it always shows.
type Ground string

const (
	GroundAll    Ground = "clouds-relief"
	GroundRelief Ground = "relief"
	GroundClouds Ground = "clouds"
	GroundNone   Ground = "none"
)

// GroundSteps is F6's cycle order.
var GroundSteps = []Ground{GroundAll, GroundRelief, GroundClouds, GroundNone}

// Label is the choice as the flash and the Settings row show it.
func (g Ground) Label() string {
	switch g {
	case GroundRelief:
		return "relief only"
	case GroundClouds:
		return "clouds only"
	case GroundNone:
		return "neither"
	}
	return "clouds and relief"
}

// Relief and Clouds say whether the choice shows each.
func (g Ground) Relief() bool { return g == GroundAll || g == GroundRelief }
func (g Ground) Clouds() bool { return g == GroundAll || g == GroundClouds }

// GroundMode returns the effective choice: the saved one, both for anything
// absent or unrecognised.
func (s Settings) GroundMode() Ground {
	switch g := Ground(s.GroundName); g {
	case GroundRelief, GroundClouds, GroundNone:
		return g
	}
	return GroundAll
}

// NextGround returns the step after cur, wrapping.
func NextGround(cur Ground) Ground {
	for i, g := range GroundSteps {
		if g == cur {
			return GroundSteps[(i+1)%len(GroundSteps)]
		}
	}
	return GroundSteps[1]
}

// SetGround records an explicit choice, persisted verbatim.
func (s *Settings) SetGround(g Ground) { s.GroundName = string(g) }

// Look is how every picture turns its pixels into characters (ADR 0072).
type Look string

const (
	// LookDots is braille: draws in any terminal, and the default.
	LookDots Look = "dots"
	// LookSolidCoarse draws filled areas as sextant squares, 3 rows a cell.
	LookSolidCoarse Look = "solid-coarse"
	// LookSolidFine draws filled areas as octant squares, 4 rows a cell.
	LookSolidFine Look = "solid-fine"
)

// LookSteps is F8's cycle order.
var LookSteps = []Look{LookDots, LookSolidCoarse, LookSolidFine}

// Label is the look's name as the flash and the Settings row show it.
func (l Look) Label() string {
	switch l {
	case LookSolidCoarse:
		return "solid, coarse"
	case LookSolidFine:
		return "solid, fine"
	}
	return "dots"
}

// LookMode returns the effective Look: the saved one; with nothing saved,
// LookDefault (solid fine or dots); Dots for anything unrecognised.
func (s Settings) LookMode() Look {
	switch l := Look(s.LookName); l {
	case LookSolidCoarse, LookSolidFine:
		return l
	case "":
		if s.LookDefault == LookSolidFine {
			return LookSolidFine
		}
	}
	return LookDots
}

// DetectLook is the look a new player starts on (#1077, ADR 0072 decision 6):
// solid fine where the terminal is known to draw the octant squares (Ghostty,
// kitty, foot, Rex), dots everywhere else. Never solid coarse. tmux and
// screen start in dots whatever sits behind them: they pass TERM_PROGRAM
// through but not what the squares need. getenv is os.Getenv, or a fake.
func DetectLook(getenv func(string) string) Look {
	if getenv("TMUX") != "" || getenv("STY") != "" {
		return LookDots
	}
	term := getenv("TERM")
	for _, p := range []string{"tmux", "screen"} {
		if strings.HasPrefix(term, p) {
			return LookDots
		}
	}
	switch getenv("TERM_PROGRAM") {
	case "ghostty", "rex":
		return LookSolidFine
	}
	for _, p := range []string{"xterm-ghostty", "xterm-kitty", "foot"} {
		if strings.HasPrefix(term, p) {
			return LookSolidFine
		}
	}
	if getenv("KITTY_WINDOW_ID") != "" || getenv("GHOSTTY_RESOURCES_DIR") != "" {
		return LookSolidFine
	}
	return LookDots
}

// NextLook returns the step after cur, wrapping; an unknown cur reads as Dots.
func NextLook(cur Look) Look {
	for i, l := range LookSteps {
		if l == cur {
			return LookSteps[(i+1)%len(LookSteps)]
		}
	}
	return LookSteps[1%len(LookSteps)]
}

// SetLook records an explicit choice, persisted verbatim.
func (s *Settings) SetLook(l Look) { s.LookName = string(l) }

// EmptyReadingsMode is the three-way Empty readings choice.
type EmptyReadingsMode string

const (
	// EmptyFull draws every box and every row, dashes and all.
	EmptyFull EmptyReadingsMode = "full"
	// EmptyTidy (the default) drops TARGET with no target and folds
	// NAVIGATION's trailing dash rows while TARGET is absent.
	EmptyTidy EmptyReadingsMode = "tidy"
	// EmptyCompact is Tidy plus every box dropping its trailing dash rows.
	EmptyCompact EmptyReadingsMode = "compact"
)

// EmptyReadingsSteps is the Settings row's cycle order.
var EmptyReadingsSteps = []EmptyReadingsMode{EmptyFull, EmptyTidy, EmptyCompact}

// Label is the Settings row's display text.
func (m EmptyReadingsMode) Label() string {
	switch m {
	case EmptyFull:
		return "Full"
	case EmptyCompact:
		return "Compact"
	}
	return "Tidy"
}

// EmptyReadingsMode returns the effective choice: Tidy when the field is
// absent, empty or holds anything unrecognised.
func (s Settings) EmptyReadingsMode() EmptyReadingsMode {
	switch EmptyReadingsMode(s.EmptyReadings) {
	case EmptyFull:
		return EmptyFull
	case EmptyCompact:
		return EmptyCompact
	}
	return EmptyTidy
}

// NextEmptyReadings returns the step after cur (Full, Tidy, Compact,
// wrapping), treating an unrecognised cur as Tidy.
func NextEmptyReadings(cur EmptyReadingsMode) EmptyReadingsMode {
	for i, m := range EmptyReadingsSteps {
		if m == cur {
			return EmptyReadingsSteps[(i+1)%len(EmptyReadingsSteps)]
		}
	}
	return EmptyCompact // unknown reads as Tidy, whose next step is Compact
}

// SetEmptyReadings records an explicit choice, persisted verbatim.
func (s *Settings) SetEmptyReadings(m EmptyReadingsMode) { s.EmptyReadings = string(m) }

// DefaultAutosaveIntervalMin is the periodic-autosave default (real
// minutes) when the player hasn't set one — ADR 0033 §E's 5 minutes.
const DefaultAutosaveIntervalMin = 5

// AutosaveIntervalSteps is the cycle the Settings screen's
// autosave-interval row walks, in order: off, then increasing real-
// minute intervals. Display-ordered and append-sensitive like AllChips.
var AutosaveIntervalSteps = []int{0, 1, 5, 10, 15, 30}

// NextAutosaveIntervalMin returns the step after cur in
// AutosaveIntervalSteps, wrapping from the last back to the first
// (off). A cur outside the canonical list — a hand-edited
// settings.json — re-enters the cycle at the first step rather than
// being unreachable forever.
func NextAutosaveIntervalMin(cur int) int {
	for i, v := range AutosaveIntervalSteps {
		if v == cur {
			return AutosaveIntervalSteps[(i+1)%len(AutosaveIntervalSteps)]
		}
	}
	return AutosaveIntervalSteps[0]
}

// AutosaveIntervalMinutes returns the effective periodic-autosave
// interval in real minutes: the default when unset, 0 when disabled.
// A hand-edited negative value clamps to 0 (off) rather than yielding
// a nonsense negative duration.
func (s Settings) AutosaveIntervalMinutes() int {
	if s.AutosaveIntervalMin == nil {
		return DefaultAutosaveIntervalMin
	}
	if *s.AutosaveIntervalMin < 0 {
		return 0
	}
	return *s.AutosaveIntervalMin
}

// AutosaveInterval returns the effective interval as a duration; 0
// means interval autosave is disabled.
func (s Settings) AutosaveInterval() time.Duration {
	return time.Duration(s.AutosaveIntervalMinutes()) * time.Minute
}

// SetAutosaveIntervalMin records an explicit interval (0 = off). A
// fresh pointer per call, so Settings values copied around the tui
// never alias each other's interval.
func (s *Settings) SetAutosaveIntervalMin(m int) {
	v := m
	s.AutosaveIntervalMin = &v
}

// DefaultRecordingWindowDays is the Flight Recording window default.
const DefaultRecordingWindowDays = 7

// RecordingWindowSteps is the Settings row's cycle order, in sim-days.
var RecordingWindowSteps = []int{1, 3, 7, 14, 30}

// NextRecordingWindowDays returns the step after cur, wrapping from the
// last to the first; an off-list value re-enters at the first step.
func NextRecordingWindowDays(cur int) int {
	for i, v := range RecordingWindowSteps {
		if v == cur {
			return RecordingWindowSteps[(i+1)%len(RecordingWindowSteps)]
		}
	}
	return RecordingWindowSteps[0]
}

// RecordingWindow returns the effective window in sim-days: the default
// when unset or below 1.
func (s Settings) RecordingWindow() int {
	if s.RecordingWindowDays == nil || *s.RecordingWindowDays < 1 {
		return DefaultRecordingWindowDays
	}
	return *s.RecordingWindowDays
}

// SetRecordingWindowDays records an explicit window (fresh pointer, so
// copies never alias).
func (s *Settings) SetRecordingWindowDays(d int) {
	s.RecordingWindowDays = &d
}

// Default returns the all-defaults Settings: every Chip visible, no
// overrides recorded. This is the in-memory equivalent of a missing
// settings.json and preserves the pre-ADR-0010 behaviour where every
// block showed.
func Default() Settings {
	return Settings{}
}

// ChipEnabled reports whether Chip c should be shown by default. Absent
// from the override map means visible — so a missing file, a partial
// file, and an unknown key all resolve to the all-on default.
//
// This answers only the Settings half of the slice-2 render rule
// (enabled && relevant && !declutter); relevance and declutter live in
// the tui.
func (s Settings) ChipEnabled(c Chip) bool {
	if s.ChipVisibility == nil {
		return true
	}
	v, ok := s.ChipVisibility[c]
	if !ok {
		return true
	}
	return v
}

// CycleCoverage steps the coverage row now -> over a lap -> off -> now.
func (s *Settings) CycleCoverage() {
	switch {
	case s.CoverageLap: // lap -> off
		s.CoverageLap = false
		s.SetChip(ChipCoverageNow, false)
	case s.ChipEnabled(ChipCoverageNow): // now -> lap
		s.CoverageLap = true
		s.SetChip(ChipCoverageNow, false)
	default: // off -> now
		s.SetChip(ChipCoverageNow, true)
	}
}

// SetChip records an explicit visibility for c, allocating the override
// map on first use. The Settings screen calls this on a toggle, then
// persists via Save.
func (s *Settings) SetChip(c Chip, enabled bool) {
	if s.ChipVisibility == nil {
		s.ChipVisibility = make(map[Chip]bool, len(AllChips))
	}
	s.ChipVisibility[c] = enabled
}

// TutorialOn reports whether Flight School should run. Absent from disk
// (nil pointer) means on — covering both a fresh install and any install
// from before #425, which never had a way to record "never decided"
// separately from "chose off". Only an explicit stored false silences it.
func (s Settings) TutorialOn() bool {
	if s.TutorialEnabled == nil {
		return true
	}
	return *s.TutorialEnabled
}

// SetTutorialEnabled records an explicit on/off choice for Flight
// School, persisted verbatim (never reset back to nil) so the choice
// survives restarts. A fresh pointer per call, mirroring
// SetAutosaveIntervalMin, so copies of Settings never alias.
func (s *Settings) SetTutorialEnabled(on bool) {
	v := on
	s.TutorialEnabled = &v
}
