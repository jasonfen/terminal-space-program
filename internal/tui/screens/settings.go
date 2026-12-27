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

	// Head is set by the App before each Render.
	Head PageHead
}

func NewSettingsScreen(th Theme) *SettingsScreen { return &SettingsScreen{theme: th} }

// Reset opens on Display with every cursor at the top.
func (s *SettingsScreen) Reset() { s.section, s.cursor = 0, [settingsSections]int{} }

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
	switch key {
	case "up", "k":
		*cur = (*cur - 1 + len(rows)) % len(rows)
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
		gap := "     "
		if i == 0 {
			gap = ""
		}
		tabs.WriteString(gap)
		under.WriteString(gap)
		if i == s.section {
			tabs.WriteString(s.theme.Primary.Render(name))
			under.WriteString(s.theme.Primary.Render(strings.Repeat("─", lipgloss.Width(name))))
		} else {
			tabs.WriteString(name)
			under.WriteString(strings.Repeat(" ", lipgloss.Width(name)))
		}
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
	return openPage(s.theme, width, height, s.Head, s.theme.Title.Render("Settings"), "", body, []keyHint{
		{"tab", "next section"}, {"↑/↓", "move"}, {"←/→", "change"}, {"space", "toggle"}, {"esc", s.Head.Back}})
}

// autosaveIntervalLabel renders an interval-in-minutes as the Settings
// row's value text: "off" for 0, "N min" otherwise.
func autosaveIntervalLabel(min int) string {
	if min <= 0 {
		return "off"
	}
	return fmt.Sprintf("%d min", min)
}
