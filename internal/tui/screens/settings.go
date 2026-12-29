package screens

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
	"github.com/jasonfen/terminal-space-program/internal/settings"
)

// SettingsScreen is the menu-reached page of player preferences, in sections
// (ADR 0082). Edits write through to the shared settings.Settings via the App,
// which persists them at once; there is no apply button.
//
// Like Menu, the screen is decoupled from the sim / config packages: it owns
// only the cursors and emits a SettingsAction the App turns into a real
// change + persist. The values are read from what is passed into Render, so
// the App stays the single source of truth.
type SettingsScreen struct {
	theme   Theme
	section int
	cursor  [settingsSections]int // each section keeps its own
	onBar   bool                  // the cursor is on the section names, above the rows

	// Head is set by the App before each Render.
	Head PageHead
}

func NewSettingsScreen(th Theme) *SettingsScreen { return &SettingsScreen{theme: th} }

// Reset opens on Display with every cursor at the top.
func (s *SettingsScreen) Reset() { s.section, s.cursor, s.onBar = 0, [settingsSections]int{}, false }

// SettingsAction enumerates the screen's outcomes.
type SettingsAction int

const (
	SettingsActionNone                 SettingsAction = iota // unhandled key
	SettingsActionCancel                                     // esc: back to the opener
	SettingsActionToggle                                     // step the returned Chip's visibility
	SettingsActionToggleTutorial                             // flip the tutorial mission program (Slice 7)
	SettingsActionToggleChallenges                           // flip the challenge mission program (Slice 7)
	SettingsActionCycleAutosave                              // step the autosave interval (v0.26 S4 / ADR 0033 §E)
	SettingsActionCycleEmptyReadings                         // step Full / Tidy / Compact (ADR 0051 W6, #482)
	SettingsActionCycleRecordingWindow                       // step the Flight Recording window (ADR 0062)
	SettingsActionCycleLook                                  // step the Look, dots / solid (ADR 0072)
	SettingsActionCycleGround                                // step the ground pictures, clouds / relief (ADR 0080)
	SettingsActionCycleLayout                                // step the keyboard layout (ADR 0022)
)

const (
	sectionDisplay = iota
	sectionChips
	sectionGameplay
	sectionSaves
	sectionKeyboard
	settingsSections
)

var sectionNames = [settingsSections]string{"Display", "Chips", "Gameplay", "Saves", "Keyboard"}

// sectionActions is the section's rows as actions. Chips is one toggle per
// settings.AllChips entry.
func sectionActions(section int) []SettingsAction {
	switch section {
	case sectionDisplay:
		return []SettingsAction{SettingsActionCycleLook, SettingsActionCycleGround, SettingsActionCycleEmptyReadings}
	case sectionGameplay:
		return []SettingsAction{SettingsActionToggleTutorial, SettingsActionToggleChallenges}
	case sectionSaves:
		return []SettingsAction{SettingsActionCycleAutosave, SettingsActionCycleRecordingWindow}
	case sectionKeyboard:
		return []SettingsAction{SettingsActionCycleLayout}
	}
	out := make([]SettingsAction, len(settings.AllChips))
	for i := range out {
		out[i] = SettingsActionToggle
	}
	return out
}

// HandleKey maps a raw key string to a SettingsAction. back asks for the step
// the other way (←). Chip is set for SettingsActionToggle only.
func (s *SettingsScreen) HandleKey(key string) (action SettingsAction, chip settings.Chip, back bool) {
	rows := sectionActions(s.section)
	cur := &s.cursor[s.section]
	if s.onBar {
		switch key {
		case "left":
			key = "shift+tab"
		case "right":
			key = "tab"
		case "down", "j", "enter", KeySpace:
			s.onBar, *cur = false, 0
			return SettingsActionNone, "", false
		case "up", "k":
			s.onBar, *cur = false, len(rows)-1
			return SettingsActionNone, "", false
		}
	}
	switch key {
	case "up", "k":
		if *cur == 0 {
			s.onBar = true
		} else {
			*cur--
		}
	case "down", "j":
		*cur = (*cur + 1) % len(rows)
	case "tab":
		s.section = (s.section + 1) % settingsSections
	case "shift+tab":
		s.section = (s.section - 1 + settingsSections) % settingsSections
	case KeySpace, "enter", "right", "left":
		if s.section == sectionChips {
			chip = settings.AllChips[*cur]
		}
		return rows[*cur], chip, key == "left"
	case "esc":
		return SettingsActionCancel, "", false
	}
	return SettingsActionNone, "", false
}

// Wheel moves the section's cursor, stopping at the ends.
func (s *SettingsScreen) Wheel(delta int) {
	if s.onBar {
		if delta > 0 {
			s.onBar, s.cursor[s.section] = false, 0
		}
		return
	}
	s.cursor[s.section] = maxInt(0, minInt(s.cursor[s.section]+delta, len(sectionActions(s.section))-1))
}

// settingsLabelW is where a row's `‹` sits; the value itself is two cells on,
// so it never shifts as the cursor passes. settingsValueW pads a value that a
// description follows.
const (
	settingsLabelW = 20
	settingsValueW = 22
)

// Render draws the open page at width x height.
func (s *SettingsScreen) Render(prefs settings.Settings, layout keylayout.Layout, width, height int) string {
	cur := s.cursor[s.section]
	if s.onBar {
		cur = -1
	}
	var note []string
	var rows []listRow
	value := func(label, v, desc string) {
		cell := "  " + v
		if len(rows) == cur {
			cell = "‹ " + v + " ›"
		}
		if desc != "" {
			cell = padCells(cell, settingsValueW+2)
		}
		rows = append(rows, listRow{text: padCells(label, settingsLabelW) + cell, note: desc})
	}
	check := func(on bool, label string) {
		box := "[ ] "
		if on {
			box = "[x] "
		}
		rows = append(rows, listRow{text: box + label})
	}
	switch s.section {
	case sectionDisplay:
		value("Look (F8)", prefs.LookMode().Label(), "")
		value("Ground (F6)", prefs.GroundMode().Label(), "")
		value("Empty readings", prefs.EmptyReadingsMode().Label(),
			"Full: every row. Tidy: no empty TARGET. Compact: no trailing dash rows.")
	case sectionChips:
		note = []string{"Default visibility of each orbit-screen chip."}
		for _, c := range settings.AllChips {
			// Coverage has three steps, so its lap step reads ticked with its
			// own label rather than an unticked "now".
			if c == settings.ChipCoverageNow && prefs.CoverageLap {
				check(true, "Coverage over a lap")
				continue
			}
			check(prefs.ChipEnabled(c), c.Label())
		}
	case sectionGameplay:
		note = []string{"Flight School is on by default. Challenge ladder is opt-in."}
		check(prefs.TutorialOn(), "Tutorial")
		check(prefs.ChallengesEnabled, "Challenge ladder")
	case sectionSaves:
		note = []string{"Autosave ring and Flight Recording."}
		value("Autosave interval", autosaveIntervalLabel(prefs.AutosaveIntervalMinutes()), "")
		value("Recording window", fmt.Sprintf("%d sim-days", prefs.RecordingWindow()), "")
	case sectionKeyboard:
		value("Keyboard layout", keylayout.Label(layout), "")
	}

	var tabs, under strings.Builder
	for i, name := range sectionNames {
		// The gap holds the bar's own ‹ ›, so no name shifts as the cursor passes.
		left, right := "  ", "   "
		if i == s.section && s.onBar {
			left, right = s.theme.Primary.Render("‹ "), s.theme.Primary.Render(" › ")
		}
		under.WriteString("  ")
		tabs.WriteString(left)
		if i == s.section {
			tabs.WriteString(s.theme.Primary.Render(name))
			under.WriteString(s.theme.Primary.Render(strings.Repeat("─", lipgloss.Width(name))))
		} else {
			tabs.WriteString(name)
			under.WriteString(strings.Repeat(" ", lipgloss.Width(name)))
		}
		tabs.WriteString(right)
		under.WriteString("   ")
	}
	body := []string{tabs.String(), under.String(), ""}
	dim := func(lines ...string) {
		for _, ln := range lines {
			body = append(body, "  "+s.theme.Dim.Render(ln))
		}
	}
	if note != nil {
		dim(note...)
		body = append(body, "")
	}
	body = append(body, renderList(s.theme, rows, cur, pageBodyHeight(height)-len(body))...)
	if s.section == sectionKeyboard {
		body = append(body, "")
		dim("QWERTZ swaps Y and Z. Letter keys stay under the same finger and F1 relabels itself.",
			"Punctuation keys are matched by the character they type.")
	}
	keys := []keyHint{{"tab", "next section"}, {"↑/↓", "move"}, {"←/→", "change"}, {"space", "toggle"}, {"esc", s.Head.Back}}
	if s.onBar {
		keys = []keyHint{{"←/→", "section"}, {"↓", "settings"}, {"esc", s.Head.Back}}
	}
	return openPage(s.theme, width, height, s.Head, s.theme.Title.Render("Settings"), "", body, keys)
}

// autosaveIntervalLabel renders an interval-in-minutes as the Settings
// row's value text: "off" for 0, "N min" otherwise.
func autosaveIntervalLabel(min int) string {
	if min <= 0 {
		return "off"
	}
	return fmt.Sprintf("%d min", min)
}
