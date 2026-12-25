package screens

import (
	"github.com/jasonfen/terminal-space-program/internal/keylayout"
)

// ControlsScreen is the menu-reached input-settings screen (ADR 0022).
// Slice 1 holds a single row — the keyboard-layout selector — cycling
// QWERTY ↔ QWERTZ. It is the designated home for a future full per-action
// remap, hence its own screen rather than a row on the chip-toggle Settings
// screen.
//
// Like Settings and Menu, the screen is decoupled from the sim / settings
// persistence: it owns only the cursor + click ranges and emits a
// ControlsAction the App turns into a real layout change + persist. The
// active layout is passed into Render, so the App's settings stay the single
// source of truth.
type ControlsScreen struct {
	theme  Theme
	cursor int // index into rows; only the layout row exists in slice 1

	layoutBtn buttonRange
}

func NewControlsScreen(th Theme) *ControlsScreen { return &ControlsScreen{theme: th} }

// Reset returns the cursor to the top. Called by the App on entry.
func (c *ControlsScreen) Reset() { c.cursor = 0 }

// ControlsAction enumerates the screen's outcomes. The App performs the
// actual cycle + persist so the screen stays decoupled from settings.Save.
type ControlsAction int

const (
	ControlsActionNone        ControlsAction = iota // unhandled key / click
	ControlsActionCancel                            // esc / [Back] — return to orbit
	ControlsActionCycleLayout                       // advance keyboard layout to the next
)

// HandleKey maps a raw key string to a ControlsAction. Up/down (and k/j)
// move the cursor; space / enter / ← / → cycle the layout on the layout
// row; esc backs out. With one row, up/down are inert but kept so the
// navigation matches the Settings screen.
//
// Note: the App ingest-normalizes keypresses (ADR 0022) before this sees
// them, but every key here is a non-letter (arrows, space, esc) or k/j —
// none are remapped — so the selector behaves identically on any layout.
func (c *ControlsScreen) HandleKey(key string) ControlsAction {
	switch key {
	case "up", "k", "down", "j":
		// One row today; movement is a no-op but reserved.
	case KeySpace, "enter", "left", "right":
		return ControlsActionCycleLayout
	case "esc":
		return ControlsActionCancel
	}
	return ControlsActionNone
}

// HandleClick maps a (col, row) click to a ControlsAction. A click on the
// title-row [Back] cancels; a click anywhere on the layout row cycles it.
func (c *ControlsScreen) HandleClick(col, row int) ControlsAction {
	col, row = col-frameInset, row-frameInset // frame-relative -> body
	if c.layoutBtn.Hit(col, row) {
		return ControlsActionCycleLayout
	}
	return ControlsActionNone
}

// controlsLegend is the key legend on the frame's bottom edge.
const controlsLegend = "[←/→ space] change layout · [esc] back"

// Render returns the keyboard-layout screen inside the shared form frame
// (B11 / G9 Q4): one KEYBOARD box holding the layout selector. width x
// height is the whole framed block; a click range is recorded in body
// coordinates.
func (c *ControlsScreen) Render(layout keylayout.Layout, width, height int) string {
	boxW := clampI(width-2*frameInset, 40, 80)
	var ls []string
	// Layout selector row, a click target the width of the box.
	value := "‹ " + keylayout.Label(layout) + " ›"
	c.layoutBtn = buttonRange{row: 2 + len(ls), colStart: 0, colEnd: boxW, set: true}
	ls = append(ls, c.theme.Primary.Render("▸")+" "+c.theme.Primary.Render("Keyboard layout: "+value))
	ls = append(ls, "")
	for _, ln := range []string{
		"  Bindings are authored for QWERTY key positions. QWERTZ swaps the",
		"  physical Y and Z keys. Letter bindings follow the swap: they stay",
		"  under the same finger, and the help (F1) relabels itself.",
		"",
		"  Punctuation does not move. + - , . ; < > { } | / [ ] are matched by",
		"  the character they type, so they sit wherever your keyboard puts",
		"  that character, which may not be under the same finger as on QWERTY.",
	} {
		ls = append(ls, c.theme.Dim.Render(ln))
	}
	return formFrame(c.theme, formBox(c.theme, "KEYBOARD", ls, boxW), width, height, c.theme.Footer.Render(controlsLegend))
}
