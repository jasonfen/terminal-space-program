package screens

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// HandleKey routes a raw key to the active mode. The VAB owns its own keymap
// (handled here, like SpawnCraft) so its keys never fall through to the
// orbit flight controls.
func (v *VAB) HandleKey(key string) VABAction {
	if v.lose != nil {
		id, done := v.answerCard(key)
		if !done {
			return VABActionNone
		}
		act := v.lose
		v.lose, v.card = nil, nil
		if id != rowDiscard {
			return VABActionNone
		}
		return act()
	}
	switch v.mode {
	case vabModeNaming:
		return v.handleNamingKey(key)
	case vabModeLoad:
		return v.handleLoadKey(key)
	case vabModeTarget:
		return v.handleTargetKey(key)
	case vabModeFind:
		return v.handleFindKey(key)
	case vabModeSavingSub:
		return v.handleSubKey(key)
	default:
		return v.handleBuildKey(key)
	}
}

func (v *VAB) handleBuildKey(key string) VABAction {
	switch key {
	case "esc":
		return v.orAskDiscard("Leave the VAB?", "leave", func() VABAction { return VABActionCancel })
	// ←/→ (and h/l for vim parity) edit the focused vehicle row — swap its
	// component within kind (ADR 0032 §3). They no longer switch columns.
	case "left", "h":
		v.swapRow(-1)
	case "right", "l":
		v.swapRow(+1)
	// tab / shift+tab are the only column switch now (ADR 0032 §3).
	case "tab", "shift+tab":
		if v.focus == focusPalette {
			v.focus = focusStack
		} else {
			v.focus = focusPalette
		}
	case "up", "k":
		v.moveCursor(-1)
	case "down", "j":
		v.moveCursor(+1)
	case "pgup":
		v.jumpSection(-1)
	case "pgdown":
		v.jumpSection(+1)
	case "a":
		v.addSelected()
	case "n":
		v.newStage()
	case "x":
		v.removeUnderCursor()
	case "+", "=":
		v.quantityDelta(+1)
	case "-", "_":
		v.quantityDelta(-1)
	case "]":
		v.reorderStage(+1)
	case "[":
		v.reorderStage(-1)
	case "y":
		v.duplicateStage()
	case "enter":
		v.crackOpen()
	case "d":
		v.toggleDockSeam()
	case "c":
		v.toggleDecoupleFuse()
	case "b":
		v.toggleLitWithAbove()
	case "t":
		v.enterTargetMode()
	case "s":
		v.flash = ""
		v.mode = vabModeNaming
	case "S":
		v.enterSaveSub()
	case "o":
		v.enterLoadMode()
	case "/":
		v.flash = ""
		v.focus = focusPalette
		v.mode = vabModeFind
	}
	return VABActionNone
}

// handleFindKey drives the palette find row (ADR 0056 §2): printable keys
// type, backspace deletes, up/down and PgUp/PgDn move the cursor over the
// narrowed list, enter closes the row keeping the filter, esc clears it and
// puts the whole list back. Nothing else reaches the VAB commands.
func (v *VAB) handleFindKey(key string) VABAction {
	switch key {
	case "esc":
		v.find = ""
		v.mode = vabModeBuild
		v.applyFind()
	case "enter":
		v.mode = vabModeBuild
	case "backspace":
		if r := []rune(v.find); len(r) > 0 {
			v.find = string(r[:len(r)-1])
			v.applyFind()
		}
	case "up":
		v.moveCursor(-1)
	case "down":
		v.moveCursor(+1)
	case "pgup":
		v.jumpKind(-1)
	case "pgdown":
		v.jumpKind(+1)
	default:
		if r, ok := typed(key); ok {
			v.find += string(r)
			v.applyFind()
		}
	}
	return VABActionNone
}

// enterTargetMode opens the Σ Δv target numeric input, pre-filling the current
// target (ADR 0032 §8).
func (v *VAB) enterTargetMode() {
	if v.target > 0 {
		v.targetInput = strconv.FormatFloat(v.target, 'f', 0, 64)
	} else {
		v.targetInput = ""
	}
	v.flash = ""
	v.mode = vabModeTarget
}

// handleTargetKey drives the Σ Δv target input (maneuver-form idiom): digits +
// one decimal point, enter to set (empty clears), esc to cancel.
func (v *VAB) handleTargetKey(key string) VABAction {
	switch key {
	case "esc":
		v.mode = vabModeBuild
	case "enter":
		if v.setTarget(v.targetInput) {
			v.mode = vabModeBuild
		}
	case "backspace":
		if r := []rune(v.targetInput); len(r) > 0 {
			v.targetInput = string(r[:len(r)-1])
		}
	default:
		if len(key) == 1 {
			if c := key[0]; (c >= '0' && c <= '9') || c == '.' {
				v.targetInput += key
			}
		}
	}
	return VABActionNone
}

// moveCursor drives the single linear cursor in the active column: the
// flattened stage/group cursor in the vehicle column (clamped, no wrap), or
// the palette list (wraps).
func (v *VAB) moveCursor(step int) {
	if v.focus == focusStack {
		v.moveStackCursor(step)
		return
	}
	if len(v.palette) > 0 {
		v.paletteIdx = wrapIdx(v.paletteIdx+step, len(v.palette))
	}
}

func (v *VAB) handleNamingKey(key string) VABAction {
	if v.subAsk {
		if id, done := v.answerCard(key); done {
			v.subAsk, v.card = false, nil
			if id == rowSubReplace {
				v.saveDesign()
			}
		}
		return VABActionNone
	}
	switch key {
	case "esc":
		v.mode = vabModeBuild
	case "enter":
		if strings.TrimSpace(v.name) == "" {
			v.flash = "name can't be empty"
			return VABActionNone
		}
		// Saving the design you opened over itself is an edit; another one's
		// name asks, as S does for a subassembly.
		id := slugifyDesign(v.name)
		v.refreshDesigns()
		if i := slices.IndexFunc(v.designs, func(d spacecraft.Design) bool { return d.ID() == id }); (i >= 0 || spacecraft.DesignFileExists(id)) && id != v.openID {
			name := strings.TrimSpace(v.name) // a file the list can't read has no name to show
			if i >= 0 {
				name = v.designs[i].Name()
			}
			v.flash = ""
			v.askReplace(name, "")
			return VABActionNone
		}
		v.saveDesign()
	case "backspace":
		if r := []rune(v.name); len(r) > 0 {
			v.name = string(r[:len(r)-1])
		}
	default:
		// Named keys (arrows, "tab", …) are ignored.
		if r, ok := typed(key); ok {
			v.name += string(r)
		}
	}
	return VABActionNone
}

func (v *VAB) saveDesign() {
	if err := spacecraft.SaveDesign(v.toDesign()); err != nil {
		v.flash = "save failed: " + err.Error()
	} else {
		v.openID, v.clean = slugifyDesign(v.name), v.stackKey()
		v.flash = fmt.Sprintf("saved design %q", v.name)
	}
	v.mode = vabModeBuild
}

// askReplace raises the card for saving under a name that is taken.
func (v *VAB) askReplace(name, note string) {
	v.subAsk = true
	v.card = NewCard(v.theme, fmt.Sprintf("replace %q?", name), note, []CardRow{
		{ID: rowSubReplace, Label: "replace", Key: "y", Letters: []string{"y", "Y"}},
		{ID: rowDesignOut, Label: "keep it", Key: "n  esc", Letters: []string{"n", "N", "esc"}},
	}, 1)
}

func (v *VAB) handleLoadKey(key string) VABAction {
	if v.confirmDelete {
		return v.cardKey(key)
	}
	n := v.loadCount()
	if v.loadFind.on {
		switch key {
		case "esc":
			v.loadFind = findLine{}
			return VABActionNone
		case "up":
			v.loadStep(-1, true)
			return VABActionNone
		case "down":
			v.loadStep(+1, true)
			return VABActionNone
		case "enter":
			if !slices.Contains(v.loadShown(), v.loadIdx) {
				return VABActionNone // nothing matches
			}
		default:
			if v.loadFind.key(key) {
				if shown := v.loadShown(); len(shown) > 0 && !slices.Contains(shown, v.loadIdx) {
					v.loadIdx = shown[0]
				}
			}
			return VABActionNone
		}
	}
	switch key {
	case "esc":
		v.mode = vabModeBuild
	case "/":
		v.flash = ""
		v.loadFind.on = n > 0
	case "up":
		v.loadStep(-1, true)
	case "down":
		v.loadStep(+1, true)
	case "enter":
		if v.loadIdx >= 0 && v.loadIdx < n {
			return v.orAskDiscard(fmt.Sprintf("Open %q?", v.loadName(v.loadIdx)), "open", v.openRow)
		}
	case "x":
		if _, builtIn := v.loadedBuiltInRow(); builtIn {
			v.flash = "built-in vessels can't be deleted"
		} else if v.loadIdx >= 0 && v.loadIdx < n {
			v.raiseDelete()
		}
	}
	return VABActionNone
}

// openRow loads the `o` list's highlighted row.
func (v *VAB) openRow() VABAction {
	name := v.loadName(v.loadIdx)
	if sa, ok := v.loadedSubRow(); ok {
		v.loadSubassembly(sa)
	} else if d, ok := v.loadedBuiltInRow(); ok {
		v.loadBuiltIn(d)
	} else {
		v.loadDesign(v.designs[v.loadIdx])
	}
	v.flash = fmt.Sprintf("loaded %q", name)
	return VABActionNone
}

// orAskDiscard runs act, asking first when it would lose unsaved edits.
func (v *VAB) orAskDiscard(title, verb string, act func() VABAction) VABAction {
	if !v.Unsaved() {
		return act()
	}
	v.lose = act
	v.card = NewCard(v.theme, title, "discards the unsaved edits", []CardRow{
		{ID: rowDiscard, Label: verb, Key: "y", Letters: []string{"y", "Y"}},
		{ID: rowDesignOut, Label: "keep editing", Key: "n  esc", Letters: []string{"n", "N", "esc"}},
	}, 1)
	return VABActionNone
}

// loadName is the name of the `o` list's entry i (designs, then
// subassemblies, then built-ins).
func (v *VAB) loadName(i int) string {
	if i < len(v.designs) {
		return v.designs[i].Name()
	}
	if i -= len(v.designs); i < len(v.userSubs) {
		return v.userSubs[i].Name()
	}
	return v.builtIns[i-len(v.userSubs)].Name()
}

// loadShown is the entries the `o` list shows: all, or the find's matches.
func (v *VAB) loadShown() []int {
	var out []int
	for i := range v.loadCount() {
		if !v.loadFind.on || v.loadFind.matches(v.loadName(i)) {
			out = append(out, i)
		}
	}
	return out
}

// loadStep moves the `o` cursor over the shown entries, wrapping for the arrow
// keys and stopping at the ends for the wheel.
func (v *VAB) loadStep(d int, wrap bool) {
	shown := v.loadShown()
	if len(shown) == 0 {
		return
	}
	i := max(0, slices.Index(shown, v.loadIdx)) + d
	if wrap {
		i = wrapIdx(i, len(shown))
	}
	v.loadIdx = shown[clampI(i, 0, len(shown)-1)]
}

// Wheel moves the focused list's cursor, stopping at its ends; a card and the
// typed boxes hold it still.
func (v *VAB) Wheel(delta int) {
	switch {
	case v.ActiveCard() != nil:
	case v.mode == vabModeLoad:
		v.loadStep(delta, false)
	case v.mode != vabModeBuild && v.mode != vabModeFind:
	case v.focus == focusStack:
		v.moveStackCursor(delta)
	case len(v.palette) > 0:
		v.paletteIdx = clampI(v.paletteIdx+delta, 0, len(v.palette)-1)
	}
}

// loadCount is the rows `o` lists: the designs, the player's subassemblies,
// then the built-in vessels.
func (v *VAB) loadCount() int { return len(v.designs) + len(v.userSubs) + len(v.builtIns) }

// loadedBuiltInRow is the built-in vessel under the `o` cursor, when it is on
// one.
func (v *VAB) loadedBuiltInRow() (spacecraft.Design, bool) {
	i := v.loadIdx - len(v.designs) - len(v.userSubs)
	if i < 0 || i >= len(v.builtIns) {
		return spacecraft.Design{}, false
	}
	return v.builtIns[i], true
}

// loadedSubRow is the subassembly under the `o` cursor, when it is on one.
func (v *VAB) loadedSubRow() (spacecraft.Subassembly, bool) {
	i := v.loadIdx - len(v.designs)
	if i < 0 || i >= len(v.userSubs) {
		return spacecraft.Subassembly{}, false
	}
	return v.userSubs[i], true
}

// loadSubassembly opens a subassembly as the vehicle to edit, unsaved: its
// role and name are offered again by S on the bottom stage (ADR 0056 decision
// 10.4).
func (v *VAB) loadSubassembly(sa spacecraft.Subassembly) {
	v.loadDesign(sa.Design)
	v.name, v.openID = "", ""
	v.loadedSub = &loadedSubassembly{name: sa.Name(), role: sa.Role()}
}

const (
	rowDesignDelete = "delete"
	rowDesignOut    = "out"
	rowSubReplace   = "replace"
	rowDiscard      = "discard"
)

// raiseDelete opens the delete card on the highlighted design or subassembly
// (ADR 0054 inventory row 5). The verb destroys data, so it opens on the way
// out.
func (v *VAB) raiseDelete() {
	v.confirmDelete = true
	kind, name := "design", ""
	if v.loadIdx < len(v.designs) {
		name = v.designs[v.loadIdx].Name()
	} else if sa, ok := v.loadedSubRow(); ok {
		kind, name = "subassembly", sa.Name()
	}
	v.card = NewCard(v.theme, "Delete "+kind+" '"+name+"'?", "This cannot be undone.", []CardRow{
		{ID: rowDesignDelete, Label: "delete", Key: "y", Letters: []string{"y", "Y"}},
		{ID: rowDesignOut, Label: "keep it", Key: "n  esc", Letters: []string{"n", "N", "esc"}},
	}, 1)
}

// ActiveCard is the ask on screen, or nil. The App composites it over the
// dimmed screen and routes clicks to it.
func (v *VAB) ActiveCard() *Card {
	if v.lose != nil || (v.mode == vabModeLoad && v.confirmDelete) || ((v.mode == vabModeSavingSub || v.mode == vabModeNaming) && v.subAsk) {
		return v.card
	}
	return nil
}

// answerCard feeds a key to the open card: up/down move the ▸, enter picks the
// highlighted row, y / n / esc pick directly, every other key is swallowed. done
// is true once a row is answered, with that row's ID.
func (v *VAB) answerCard(key string) (id string, done bool) {
	row := 0
	switch key {
	case "up", "k":
		v.card.Up()
		return "", false
	case "down", "j":
		v.card.Down()
		return "", false
	case "enter":
		row = v.card.Choice()
	default:
		var ok bool
		if row, ok = v.card.Letter(key); !ok {
			return "", false
		}
	}
	return v.card.RowID(row), true
}

// cardKey answers the delete card.
func (v *VAB) cardKey(key string) VABAction {
	if v.card == nil {
		v.confirmDelete = false
		return VABActionNone
	}
	id, done := v.answerCard(key)
	if !done {
		return VABActionNone
	}
	v.confirmDelete, v.card = false, nil
	if id != rowDesignDelete {
		return VABActionNone
	}
	if v.loadIdx >= 0 && v.loadIdx < len(v.designs) {
		did := v.designs[v.loadIdx].ID()
		if err := spacecraft.DeleteDesign(did); err == nil {
			v.refreshDesigns()
			if did == v.openID { // the screen now holds the only copy
				v.openID, v.clean = "", ""
			}
			v.flash = fmt.Sprintf("deleted %q", did)
		} else {
			v.flash = "delete failed: " + err.Error()
		}
	} else if sa, ok := v.loadedSubRow(); ok {
		if err := spacecraft.DeleteSubassembly(sa.ID()); err == nil {
			v.refreshDesigns()
			v.buildPalette()
			v.flash = fmt.Sprintf("deleted %q", sa.ID())
		} else {
			v.flash = "delete failed: " + err.Error()
		}
	}
	return VABActionNone
}

func (v *VAB) enterLoadMode() {
	v.refreshDesigns()
	v.builtIns = builtInDesigns()
	v.loadIdx = 0
	v.loadFind = findLine{}
	v.confirmDelete, v.card = false, nil
	v.mode = vabModeLoad
	v.flash = ""
}

// builtInDesigns is every catalog Loadout as a Design, in LoadoutOrder (the
// embedded fleet in file order, then overlay loadouts). The VAB has no
// Scale Class filter here (ADR 0056 open question 8): the list is the whole
// catalog, as the palette is.
func builtInDesigns() []spacecraft.Design {
	_, defs, err := spacecraft.LoadCatalog()
	if err != nil {
		return nil
	}
	byID := make(map[string]spacecraft.LoadoutDef, len(defs))
	for _, d := range defs {
		byID[d.ID] = d
	}
	out := make([]spacecraft.Design, 0, len(spacecraft.LoadoutOrder))
	for _, id := range spacecraft.LoadoutOrder {
		if d, ok := byID[id]; ok {
			out = append(out, spacecraft.Design{Loadout: d})
		}
	}
	return out
}

func (v *VAB) refreshDesigns() {
	designs, _ := spacecraft.ListDesigns()
	v.designs = designs
	// Only the player's subassemblies are listed: a shipped block has nothing
	// to do from here, it is in the palette (ADR 0056 decision 8).
	v.userSubs = nil
	all, _ := spacecraft.ListSubassemblies()
	for _, sa := range all {
		if !sa.Shipped() {
			v.userSubs = append(v.userSubs, sa)
		}
	}
	if v.loadIdx >= v.loadCount() {
		v.loadIdx = 0
	}
}

// enterSaveSub opens the SAVE SUBASSEMBLY card on the cursor's stage and
// everything above it (ADR 0056 decision 4). The role starts as the seam under
// the bottom stage says: payload when it was marked `d`, else stage.
func (v *VAB) enterSaveSub() {
	if len(v.stages) == 0 {
		v.flash = "nothing to save"
		return
	}
	from := clampI(v.stageIdx, 0, len(v.stages)-1)
	for i := from; i < len(v.stages); i++ {
		if v.isEmptyComposed(i) {
			v.flash = fmt.Sprintf("S%d is empty", i+1)
			return
		}
	}
	v.subFrom, v.subName, v.subRole = from, "", spacecraft.SubassemblyStage
	if v.stages[from].dockSeamBelow {
		v.subRole = spacecraft.SubassemblyPayload
	}
	if from == 0 && v.loadedSub != nil {
		v.subName, v.subRole = v.loadedSub.name, v.loadedSub.role
	}
	v.flash = ""
	v.subAsk, v.card = false, nil
	v.mode = vabModeSavingSub
}

// handleSubKey drives the SAVE SUBASSEMBLY card: printable keys type the name,
// ←/→ flips the role, enter saves (asking first over an existing name), esc
// cancels.
func (v *VAB) handleSubKey(key string) VABAction {
	if v.subAsk {
		if v.card == nil {
			v.subAsk = false
			return VABActionNone
		}
		id, done := v.answerCard(key)
		if !done {
			return VABActionNone
		}
		v.subAsk, v.card = false, nil
		if id == rowSubReplace {
			v.saveSubassembly()
		}
		return VABActionNone
	}
	switch key {
	case "esc":
		v.mode = vabModeBuild
	case "left", "right":
		if v.subRole == spacecraft.SubassemblyPayload {
			v.subRole = spacecraft.SubassemblyStage
		} else {
			v.subRole = spacecraft.SubassemblyPayload
		}
	case "enter":
		name := strings.TrimSpace(v.subName)
		if name == "" {
			v.flash = "name can't be empty"
			return VABActionNone
		}
		v.flash = ""
		old, ok := v.subByID[slugifyDesign(name)]
		if !ok && spacecraft.SubassemblyFileExists(slugifyDesign(name)) {
			v.askReplace(name, "")
			return VABActionNone
		}
		if ok {
			note := ""
			if old.Shipped() {
				note = fmt.Sprintf("replaces the built-in %q", old.Name())
			}
			v.askReplace(old.Name(), note)
			return VABActionNone
		}
		v.saveSubassembly()
	case "backspace":
		if r := []rune(v.subName); len(r) > 0 {
			v.subName = string(r[:len(r)-1])
		}
	default:
		if r, ok := typed(key); ok {
			v.subName += string(r)
		}
	}
	return VABActionNone
}

// saveSubassembly writes the block from subFrom up to the player's store and
// puts it in the palette.
func (v *VAB) saveSubassembly() {
	name := strings.TrimSpace(v.subName)
	frag := v.toFragment(v.subFrom, len(v.stages), name)
	frag.Loadout.SubassemblyRole = v.subRole
	if err := spacecraft.SaveSubassembly(spacecraft.Subassembly{Design: frag}); err != nil {
		v.flash = "save failed: " + err.Error()
	} else {
		v.flash = fmt.Sprintf("saved subassembly %q", name)
		if v.subFrom == 0 { // the whole vehicle
			v.clean = v.stackKey()
		}
		v.buildPalette()
	}
	v.mode = vabModeBuild
}

// TitleScreen is the Title Row's screen name for the VAB's current mode
// (B11 / G9 Q1).
func (v *VAB) TitleScreen() string {
	switch v.mode {
	case vabModeNaming:
		return "Save design"
	case vabModeLoad:
		return "Load design"
	case vabModeTarget:
		return "Σ Δv target"
	case vabModeSavingSub:
		return "Save subassembly"
	}
	return "Vehicle Assembly (VAB)"
}

// Render draws the current mode as an open page (ADR 0082). width x height is
// the whole screen.
func (v *VAB) Render(width, height int) string {
	switch v.mode {
	case vabModeLoad:
		return v.renderLoad(width, height)
	case vabModeSavingSub:
		return v.renderSavingSub(width, height)
	default:
		return v.renderBuild(width, height)
	}
}

// packLines joins parts with sep into as few lines of w cells as they need,
// never splitting a part.
func packLines(parts []string, sep string, w int) []string {
	var out []string
	for _, p := range parts {
		if n := len(out); n > 0 && lipgloss.Width(out[n-1]+sep+p) <= w {
			out[n-1] += sep + p
		} else {
			out = append(out, p)
		}
	}
	return out
}

// page is openPage for the VAB: facts, key hints and the status wrap onto more
// rows rather than being cut. body is told how many rows it has.
func (v *VAB) page(width, height int, title string, facts []string, keys []keyHint, body func(rows int) []string) string {
	height = maxInt(pageChromeRows, height)
	avail := maxInt(1, width-2*pageMargin)
	indent := strings.Repeat(" ", pageMargin)
	// openPage draws the last key line; the ones over it go in above.
	keyRows := v.keyRows(keys, avail)
	var above []string
	for _, ln := range keyRows[:len(keyRows)-1] {
		above = append(above, ln) // openPage indents them
	}

	// The App's flash is the newer news; else the VAB's own.
	var status []string
	if v.Head.Status != "" {
		status = []string{v.Head.Status}
	} else {
		for _, ln := range wrapText(v.flash, avail) {
			status = append(status, v.theme.Warning.Render(ln))
		}
	}
	head := v.Head
	head.Status = ""
	if len(status) > 0 {
		head.Status = status[len(status)-1]
	}

	factRows := packLines(facts, v.theme.Dim.Render(" · "), avail)
	fact := ""
	var lines []string
	if len(factRows) > 0 {
		fact, lines = factRows[0], factRows[1:]
	}
	// A status of three rows or more takes body rows; two use the gap above it.
	room := maxInt(0, pageBodyHeight(height)-len(above)-maxInt(0, len(status)-2)-len(lines))
	lines = append(lines, body(room)...)
	if n := room + len(factRows) - 1; len(lines) > n && n >= 0 {
		lines = lines[:n]
	}
	// keyRows' last line is drawn here, over openPage's own single-dot one.
	out := strings.Split(openPage(v.theme, width, height, head, v.theme.Title.Render(title), fact, lines, nil, above...), "\n")
	out[height-1] = clipLine(indent+keyRows[len(keyRows)-1], width)
	for i, ln := range status[:maxInt(0, len(status)-1)] {
		if row := height - 3 - len(above) - (len(status) - 1) + i; row > 3 {
			out[row] = clipLine(indent+ln, width)
		}
	}
	return strings.Join(out, "\n")
}

// keyRows packs the key hints into lines, two spaces apart where they need
// more than one: every build key fits three lines at the Design Size.
func (v *VAB) keyRows(keys []keyHint, w int) []string {
	if one := keyLine(v.theme, keys); lipgloss.Width(one) <= w {
		return []string{one} // one line reads as on every page
	}
	hints := make([]string, len(keys))
	for i, k := range keys {
		hints[i] = keyLine(v.theme, []keyHint{k})
	}
	return packLines(hints, "  ", w)
}

// facts is the build page's fact line: design name, Σ Δv, mass, TWR. The box
// being typed into (name, Σ Δv goal) sits where its value shows.
func (v *VAB) facts() []string {
	stats := v.Stats()
	typing := func(s string) string { return v.theme.Warning.Render(s + "▏") }
	name := v.name
	if name == "" {
		name = "(unsaved)"
	}
	if v.mode == vabModeNaming {
		name = typing(v.name)
	}
	out := []string{v.theme.Dim.Render("design: ") + name}
	for i, part := range strings.Split(v.targetReadout(stats), " · ") {
		if i == 0 && v.mode == vabModeTarget {
			carrier := ""
			if _, after, ok := strings.Cut(part, "m/s"); ok {
				carrier = after
			}
			out = append(out, v.theme.Dim.Render(fmt.Sprintf("Σ Δv %.0f / ", stats.TotalDV))+typing(v.targetInput)+v.theme.Dim.Render(" m/s"+carrier))
			continue
		}
		out = append(out, v.theme.Dim.Render(part))
	}
	return out
}

// buildKeys is the build page's key lines: every key of the mode it is in.
func (v *VAB) buildKeys() []keyHint {
	switch v.mode {
	case vabModeNaming:
		return []keyHint{{"enter", "save"}, {"esc", "cancel"}}
	case vabModeTarget:
		return []keyHint{{"enter", "set"}, {"empty ⏎", "clear"}, {"esc", "cancel"}}
	case vabModeFind:
		return []keyHint{{"type", "a name"}, {"↑/↓", "move"}, {"PgUp/Dn", "jump section"}, {"enter", "keep"}, {"esc", "clear"}}
	}
	return v.allKeys()
}

// allKeys is the build screen's keys.
func (v *VAB) allKeys() []keyHint {
	return []keyHint{
		{"tab", "other column"}, {"↑/↓", "move"}, {"←/→", "change part"}, {"PgUp/Dn", "jump section"},
		{"a", "add above cursor"}, {"n", "new stage"}, {"x", "remove"}, {"+/-", "count"},
		{" [ / ] ", "move stage down / up"}, {"y", "copy stage"}, {"enter", "open part into pieces"},
		{"d", "payload from here up"}, {"esc", v.Head.Back}, {"c", "drops with stage below"}, {"b", "lights with stage above"},
		{"t", "Δv goal"}, {"s", "save"}, {"S", "save from here up"}, {"o", "open"}, {"/", "find part"},
	}
}

// Column widths: the picture stands beside the stage list from vabBesideW
// cells of body, under it below that.
const (
	vabBesideW    = 124
	vabColGap     = 2
	vabPartsMinW  = 43 // the longest catalog part row
	vabPartsMaxW  = 46
	vabVehMinW    = 52
	vabPictureMax = 24
	vabUnderMinH  = 8 // fewest picture rows under the stage list
)

func (v *VAB) renderBuild(width, height int) string {
	keys := v.buildKeys()
	avail := maxInt(1, width-2*pageMargin)
	// find and the typed boxes have fewer keys; the columns stay where they were.
	spare := len(v.keyRows(v.allKeys(), avail)) - len(v.keyRows(keys, avail))
	return v.page(width, height, v.TitleScreen(), v.facts(), keys, func(rows int) []string {
		return v.columns(avail, rows-maxInt(0, spare))
	})
}

// columns is the three areas side by side: parts (Inspect under them), the
// vehicle and the picture.
func (v *VAB) columns(w, rows int) []string {
	head := func(s string) string { return v.theme.Dim.Render(s) }
	partsW := clampI(w*42/100, vabPartsMinW, vabPartsMaxW)
	vehW := maxInt(24, w-partsW-vabColGap)
	beside := w >= vabBesideW
	if beside {
		vehW = vabVehMinW + (w-132)/2
		vehW = clampI(vehW, vabVehMinW-8, 72)
	}

	title := "Parts"
	switch {
	case v.mode == vabModeFind:
		title += "   find: " + v.find + "▏"
	case v.find != "":
		title += "   find: " + v.find
	}
	insp := v.renderInspector(partsW)
	// Inspect keeps eight rows so the part list does not jump with it.
	listH := maxInt(6, rows-2-maxInt(8, len(insp))) // a short screen clips Inspect, not the list
	list := v.renderPalette(partsW, listH)
	left := append([]string{head(title)}, list...)
	for len(left) < 1+listH {
		left = append(left, "")
	}
	left = append(append(left, ""), insp...)

	mid := append([]string{head("Vehicle, top to bottom")}, v.renderVehicleColumn(vehW, rows-1)...)
	var right []string
	if beside {
		picW := w - partsW - vehW - 2*vabColGap
		right = append([]string{head("Picture")}, v.renderPicture(picW, clampI(minInt(rows-1, listH), 0, vabPictureMax))...)
	} else if room := rows - len(mid) - 2; room >= vabUnderMinH {
		mid = append(append(mid, "", head("Picture")), v.renderPicture(vehW, minInt(room, vabPictureMax))...)
	}

	out := make([]string, maxInt(len(left), maxInt(len(mid), len(right))))
	cell := func(col []string, i int) string {
		if i < len(col) {
			return col[i]
		}
		return ""
	}
	gap := strings.Repeat(" ", vabColGap)
	for i := range out {
		out[i] = padCells(cell(left, i), partsW) + gap + padCells(cell(mid, i), vehW)
		if beside {
			out[i] += gap + cell(right, i)
		}
	}
	return out
}

// renderPalette is the part list, w wide and at most rows tall, on the shared
// list: a kind glyph (colored, the shared legend, ADR 0030 §6) and the name
// plus, for fuelled parts, the chemistry in text (#597); full stats live in
// Inspect. Its cursor is bright only while the column has focus.
func (v *VAB) renderPalette(w, rows int) []string {
	if len(v.palette) == 0 {
		msg := "(catalog parts only)"
		if v.find != "" {
			msg = fmt.Sprintf("(no part matches %q)", v.find)
		}
		var out []string
		for _, ln := range wrapText(msg, w-2) {
			out = append(out, "  "+v.theme.Dim.Render(ln))
		}
		return out
	}
	lit := v.focus == focusPalette && (v.mode == vabModeBuild || v.mode == vabModeFind)
	var list []listRow
	cursor := 0
	lastKind := "\x00"
	for i, it := range v.palette {
		kind, label := v.paletteItemLabel(it)
		if kind != lastKind {
			list = append(list, listRow{head: true, text: "· " + kind + " ·"})
			lastKind = kind
		}
		glyph, room := "", w-2
		if it.isComponent {
			if ft := v.comps[it.id].FuelType; ft != "" {
				label += " · " + ft
			}
			glyph, room = v.componentGlyph(it.id), w-4
			if i != v.paletteIdx || !lit { // the bright row is one colour
				glyph = v.componentStyle(it.id).Render(glyph)
			}
			glyph += " "
		}
		if i == v.paletteIdx {
			cursor = len(list)
		}
		list = append(list, listRow{text: glyph + truncWidth(label, room), unlit: !lit})
	}
	return renderList(v.theme, list, cursor, rows)
}

// renderInspector is the Inspect block, w wide, describing the item under the
// cursor of the FOCUSED column: the palette item, or the vehicle row
// (component group or stage) when the vehicle column has focus (#501, ADR 0030
// §7). Text wraps.
func (v *VAB) renderInspector(w int) []string {
	if w < 12 {
		return nil
	}
	inner := w - 2 // the block's indent
	var body []string
	add := func(s string) { body = append(body, "  "+s) }
	addText := func(text string) {
		for _, ln := range wrapText(text, inner) {
			add(ln)
		}
	}

	switch {
	case v.focus == focusStack && v.inspectStackRow(inner, add, addText):
	case v.paletteIdx < 0 || v.paletteIdx >= len(v.palette):
		return nil
	default:
		it := v.palette[v.paletteIdx]
		if it.subassemblyID != "" {
			v.inspectSubassembly(it.subassemblyID, add, addText)
		} else if it.isComponent {
			v.inspectComponent(it.id, inner, add, addText)
			v.inspectAddLine(add, addText)
		} else if m, ok := spacecraft.StageCatalog[it.id]; ok {
			addText(partDisplayName(it.id))
			tier := "catalog part · " + m.Tier
			if f := spacecraft.PartFleet(it.id); f != "" {
				tier += " · " + f + " fleet"
			}
			addText(tier)
			addText(m.Description)
			addText("adds as a new opaque stage above the cursor")
		} else {
			addText(it.id)
		}
	}

	return append([]string{v.theme.Dim.Render("Inspect")}, body...)
}

// inspectSubassembly describes a palette subassembly: its role and stage
// count, then its dry mass and the Δv of its own chain (ADR 0056 decision 10.6).
func (v *VAB) inspectSubassembly(id string, add func(string), addText func(string)) {
	sa, ok := v.subByID[id]
	if !ok {
		addText(id)
		return
	}
	block := subassemblyStages(sa)
	stages := make([]spacecraft.Stage, len(block))
	seams := make([]bool, len(block))
	dry, rcs, burns := 0.0, false, false
	for i, vs := range block {
		stages[i] = v.resolveStage(vs)
		seams[i] = vs.dockSeamBelow
		dry += stages[i].DryMass
		rcs = rcs || stages[i].RCSThrust > 0
		burns = burns || stages[i].Thrust > 0
	}
	addText(sa.Name())
	addText(sa.Role() + " · " + stageCount(len(block)))
	switch {
	case burns:
		addText(fmt.Sprintf("%.0f kg dry · Δv %.0f m/s", dry, spacecraft.StackStatsSeams(stages, seams).TotalDV))
	case rcs:
		addText(fmt.Sprintf("%.0f kg dry · RCS only", dry))
	default:
		addText(fmt.Sprintf("%.0f kg dry · no engine", dry))
	}
	addText("adds above the cursor")
}

// inspectComponent writes the component's name line, stats and description.
func (v *VAB) inspectComponent(id string, inner int, add func(string), addText func(string)) {
	c := v.comps[id]
	for i, ln := range wrapText(v.compName(c), inner-2) {
		lead := "  "
		if i == 0 {
			lead = v.componentStyle(id).Render(v.componentGlyph(id)) + " "
		}
		add(lead + ln)
	}
	switch c.Kind {
	case spacecraft.ComponentEngine:
		addText(fmt.Sprintf("engine · %s", c.FuelType))
		thrust := fmt.Sprintf("%.0f kN", c.ThrustN/1000)
		if c.ThrustN < 1000 {
			thrust = readout.ThrustCell(c.ThrustN) // ADR 0073 decision 8: never "0 kN"
		}
		addText(fmt.Sprintf("%s · Isp %.0f s · dry %.0f kg", thrust, c.RatedIsp(), c.DryMassKg))
	case spacecraft.ComponentTank:
		addText(fmt.Sprintf("tank · %s", c.FuelType))
		addText(fmt.Sprintf("%.0f kg fuel · dry %.0f kg", c.FuelCapacityKg, c.DryMassKg))
	case spacecraft.ComponentCommandCore:
		addText(fmt.Sprintf("command-core · %s · dry %.0f kg", c.CommandSource, c.DryMassKg))
	case spacecraft.ComponentAntenna:
		addText(fmt.Sprintf("antenna · %s · dry %.0f kg", c.AntennaKind, c.DryMassKg))
	default:
		addText(fmt.Sprintf("structure · dry %.0f kg", c.DryMassKg))
	}
	addText(c.Description)
}

// inspectStackRow describes the vehicle row under the stack cursor; false when
// the stack is empty (the caller falls back to the palette item).
func (v *VAB) inspectStackRow(inner int, add func(string), addText func(string)) bool {
	r, ok := v.currentRow()
	if !ok {
		return false
	}
	if r.isHeader() {
		i := r.stageIdx
		stats := v.Stats()
		parts := []string{fmt.Sprintf("Stage S%d", i+1), v.stageLabel(v.stages[i])}
		if i < len(stats.StageDV) {
			parts = append(parts, fmt.Sprintf("Δv %.0f m/s", stats.StageDV[i]))
		}
		for _, ln := range packLines(parts, " · ", inner) {
			addText(ln)
		}
		if v.resolveStage(v.stages[i]).HasPort() {
			addText("port: nose") // ADR 0056 decision 7
		}
		if v.resolveStage(v.stages[i]).CargoHold {
			addText("hold: yes") // ADR 0057 decision 5.1
		}
		if sa, ok := v.subByID[v.stages[i].subassemblyID]; ok {
			addText(fmt.Sprintf("from %q", sa.Name())) // ADR 0056 decision 3
		}
		return true
	}
	groups := v.rowGroups(r.stageIdx)
	if r.group >= len(groups) {
		return false
	}
	g := groups[r.group]
	if g.placeholder {
		addText(g.kind + ": empty slot")
		addText(fmt.Sprintf("[←/→] picks %s %s for S%d", aOrAn(g.kind), g.kind, r.stageIdx+1))
		return true
	}
	v.inspectComponent(g.compID, inner, add, addText)
	if g.count > 1 {
		addText(fmt.Sprintf("×%d in S%d", g.count, r.stageIdx+1))
	} else {
		addText(fmt.Sprintf("in S%d", r.stageIdx+1))
	}
	return true
}

// inspectAddLine previews where the selected palette item would land and
// whether it is fuel-compatible with the active stage.
func (v *VAB) inspectAddLine(add, addText func(string)) {
	it := v.palette[v.paletteIdx]
	if len(v.stages) == 0 {
		addText("adds to a new stage")
		return
	}
	i := clampI(v.stageIdx, 0, len(v.stages)-1)
	if v.stages[i].isCatalog() {
		addText("starts a new stage (block is opaque)")
		return
	}
	if warn := v.fuelConflict(v.stages[i].components, it.id); warn != "" {
		for _, ln := range wrapText("✗ "+warn, vabPartsMinW-2) {
			add(v.theme.Warning.Render(ln))
		}
		return
	}
	addText(fmt.Sprintf("adds to S%d", i+1))
}

// partDisplayName is a catalog part's name, followed by its ID in brackets
// when another part shares the name (three S-IVBs, three Ascents), so two
// rows never read the same.
func partDisplayName(id string) string {
	m, ok := spacecraft.StageCatalog[id]
	if !ok {
		return id
	}
	for other, o := range spacecraft.StageCatalog {
		if other != id && o.VABName() == m.VABName() {
			return m.VABName() + " (" + id + ")"
		}
	}
	return m.VABName()
}

// paletteItemLabel returns the kind (section header / jump key) and the short
// display name for a palette entry. Full stats are in the inspector.
func (v *VAB) paletteItemLabel(it vabPaletteItem) (kind, label string) {
	if it.subassemblyID != "" {
		sa, ok := v.subByID[it.subassemblyID]
		if !ok {
			return "subassembly", it.subassemblyID
		}
		tag := sa.Role()
		if n := len(sa.Loadout.Parts); n > 1 {
			tag += fmt.Sprintf(" · %d stages", n)
		}
		return "subassembly", fmt.Sprintf("%s [%s]", sa.Name(), tag)
	}
	if !it.isComponent {
		m, ok := spacecraft.StageCatalog[it.id]
		if !ok {
			return "catalog part", it.id
		}
		return m.Tier, fmt.Sprintf("%s [%s]", partDisplayName(it.id), m.Tier)
	}
	c := v.comps[it.id]
	return c.Kind, v.compName(c)
}

// seamLine marks a payload seam between two stages.
const seamLine = "── payload seam ([Y] deploys, [U] undocks) ──"

// wrapUnder wraps text to w cells after lead, later lines indented to it.
func wrapUnder(lead, text string, w int) []string {
	indent := strings.Repeat(" ", lipgloss.Width(lead))
	if lipgloss.Width(lead+text) <= w {
		return []string{lead + text}
	}
	lines := wrapText(text, w-len(indent))
	for i := range lines {
		if i == 0 {
			lines[i] = lead + lines[i]
		} else {
			lines[i] = indent + lines[i]
		}
	}
	return lines
}

// renderVehicleColumn is the middle column: the tank hint, the glyph vehicle
// view (stage headers with their kind-folded component groups, seam and
// decouple markers) and the soft-validation warnings (ADR 0030 §1-§4), at most
// h rows (0: all).
func (v *VAB) renderVehicleColumn(w, h int) []string {
	var lines []string
	warning := func(lead, text string) {
		for _, ln := range wrapUnder(lead, text, w) {
			lines = append(lines, v.theme.Warning.Render(ln))
		}
	}
	stats := v.statsOf(v.resolvedStages())
	if hint := v.tankHint(); hint != "" {
		warning("  ↳ ", hint)
	}
	if len(v.stages) == 0 {
		for _, ln := range wrapText("(empty: [n] new stage · [tab] palette · [a] add)", w) {
			lines = append(lines, v.theme.Dim.Render(ln))
		}
		return lines
	}
	rows := v.stackRows()
	var body []string     // scrollable lines; cursorLine indexes the cursor's row
	var blockStart []bool // parallel to body: true where a stage block begins (dock seam or header)
	push := func(starts bool, ls ...string) {
		for i, ln := range ls {
			body = append(body, ln)
			blockStart = append(blockStart, starts && i == 0)
		}
	}
	lit := v.focus == focusStack && v.mode == vabModeBuild
	cursorLine := 0
	for idx, r := range rows {
		cursorOn := idx == v.stackCursor
		sel := cursorOn && lit
		seamed := false
		// A dock seam below the stage above (i+1) sits between it and this
		// stage: render the divider just before this header (top-down).
		if up := r.stageIdx + 1; r.isHeader() && up < len(v.stages) && v.stages[up].dockSeamBelow {
			for i, ln := range wrapUnder("", seamLine, w) {
				push(i == 0, v.theme.Warning.Render(ln))
			}
			seamed = true
		}
		if cursorOn {
			cursorLine = len(body)
		}
		if r.isHeader() {
			push(!seamed, v.stageHeaderLines(r.stageIdx, stats, sel, cursorOn, w)...)
		} else if groups := v.rowGroups(r.stageIdx); r.group < len(groups) {
			push(false, v.groupLines(groups[r.group], sel, cursorOn, w)...)
		}
	}
	var tail []string
	for _, warn := range v.Warnings() {
		for _, ln := range wrapUnder("⚠ ", warn, w) {
			tail = append(tail, v.theme.Warning.Render(ln))
		}
	}
	if h > 0 {
		body = v.windowRows(body, blockStart, cursorLine, h-len(lines)-len(tail), w)
	}
	lines = append(lines, body...)
	return append(lines, tail...)
}

// snapToBlock nudges a window start onto a stage-block boundary so the first
// visible row is a stage header, not an orphaned component (R4 #5). It
// prefers moving up to the owning header, then down to the next header, and
// at the very bottom the window may come up a row or two short. When neither
// keeps the cursor visible it leaves the start alone (cursor wins).
func snapToBlock(blockStart []bool, start, cursor, size, total int) int {
	if start <= 0 || start >= len(blockStart) || blockStart[start] {
		return start
	}
	for b := start - 1; b >= 0; b-- {
		if blockStart[b] {
			if b+size <= total && cursor < b+size {
				return b
			}
			break
		}
	}
	for b := start + 1; b < len(blockStart) && b <= cursor; b++ {
		if blockStart[b] {
			return b
		}
	}
	return start
}

// windowRows shows at most n of rows, scrolled so cursorLine stays visible,
// with a dim "↑/↓ N more" row on each clipped side (the cue rows count against
// n). Rows pass through untouched when they already fit.
func (v *VAB) windowRows(rows []string, blockStart []bool, cursorLine, n, w int) []string {
	if n < 3 || len(rows) <= n {
		return rows
	}
	// Reserve a cue row per side that ends up clipped; settle by trial.
	for _, cues := range []int{0, 1, 2} {
		size := n - cues
		start := clampI(cursorLine-size/2, 0, len(rows)-size)
		start = snapToBlock(blockStart, start, cursorLine, size, len(rows))
		end := clampI(start+size, 0, len(rows))
		up, down := start > 0, end < len(rows)
		if need := btoi(up) + btoi(down); need > cues {
			continue
		}
		out := append([]string(nil), rows[start:end]...)
		if up {
			out = append([]string{v.theme.Dim.Render(truncWidth(fmt.Sprintf("  ↑ %d more", start), w))}, out...)
		}
		if down {
			out = append(out, v.theme.Dim.Render(truncWidth(fmt.Sprintf("  ↓ %d more", len(rows)-end), w)))
		}
		return out
	}
	return rows[:n]
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// stageHeaderLines renders one stage header: its number, fuel chemistry (or
// catalog name), engine summary, per-stage Δv, and its marks.
func (v *VAB) stageHeaderLines(i int, stats spacecraft.VehicleStats, sel, cursorOn bool, w int) []string {
	st := v.resolveStage(v.stages[i])
	eng := "no engine"
	if st.Thrust > 0 {
		eng = fmt.Sprintf("%s@%.0fs", readout.ThrustCell(st.Thrust), st.Isp)
	}
	chem := "—"
	if v.stages[i].isCatalog() {
		chem = "catalog"
		if m, ok := spacecraft.StageCatalog[v.stages[i].catalogPartID]; ok {
			chem = m.VABName()
		}
	} else if ft := v.stageFuelType(v.stages[i].components); ft != "" {
		chem = ft
	}
	tag := ""
	if v.stages[i].decoupleFused && i >= 1 {
		tag = " ⛓"
	}
	if st.LitWithAbove && i+1 < len(v.stages) {
		tag += fmt.Sprintf(" · lights with S%d", i+2) // ADR 0058 decision 9
	}
	if st.HasPort() {
		tag += " · port" // ADR 0056 decision 7: the stage carries a nose port
	}
	if st.CargoHold {
		tag += " · hold" // ADR 0057 decision 5.1: the stage can receive cargo
	}
	lines := wrapUnder(fmt.Sprintf("S%d  ", i+1), fmt.Sprintf("%s · %s · Δv %.0f%s", chem, eng, stats.StageDV[i], tag), w-2)
	for n, ln := range lines {
		marker := "  "
		if n == 0 && cursorOn {
			marker = "▸ "
		}
		switch {
		case sel:
			lines[n] = v.theme.Primary.Render(marker + ln)
		case n == 0 && cursorOn:
			lines[n] = v.theme.Dim.Render(marker) + ln
		default:
			lines[n] = marker + ln
		}
	}
	return lines
}

// groupLines renders one kind-folded component group: a kind-colored glyph, the
// component name, and a ×N count when clustered (ADR 0030 §4).
func (v *VAB) groupLines(g vabGroup, sel, cursorOn bool, w int) []string {
	var glyph, name string
	var style lipgloss.Style
	if g.placeholder {
		// "engine —" / "tank —": a dim prompt row ←/→ fills in (ADR 0032 §5).
		glyph, style = glyphForKind(g.kind), v.theme.Dim
		name = g.kind + " —"
	} else {
		glyph, style = v.componentGlyph(g.compID), v.componentStyle(g.compID)
		name = v.compName(v.comps[g.compID])
		if g.count > 1 {
			name += fmt.Sprintf(" ×%d", g.count)
		}
	}
	if sel {
		name = "‹ " + name + " ›" // the one "left/right swaps this" mark (B11 / G9 Q5)
	}
	lines := wrapUnder("", name, w-6)
	for n, ln := range lines {
		lead := "      "
		if n == 0 {
			marker := "    "
			if cursorOn {
				marker = "  ▸ "
			}
			switch {
			case sel:
				lead = marker + glyph + " "
			case cursorOn:
				lead = v.theme.Dim.Render(marker) + style.Render(glyph) + " "
			default:
				lead = marker + style.Render(glyph) + " "
			}
		}
		if sel {
			lines[n] = v.theme.Primary.Render(lead + ln)
		} else {
			lines[n] = lead + ln
		}
	}
	return lines
}

// truncWidth truncates plain (un-styled) text to a display width, appending an
// ellipsis. Apply BEFORE styling so ANSI codes aren't counted or cut.
func truncWidth(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r))+1 > w {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// wrapText word-wraps plain text to a column width, returning the lines (empty
// for an empty string). Used by the inspector for descriptions.
func wrapText(s string, w int) []string {
	if strings.TrimSpace(s) == "" || w <= 0 {
		return nil
	}
	var lines []string
	var cur string
	for _, word := range strings.Fields(s) {
		switch {
		case cur == "":
			cur = word
		case lipgloss.Width(cur)+1+lipgloss.Width(word) <= w:
			cur += " " + word
		default:
			lines = append(lines, cur)
			cur = word
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// wrapFooterHints word-wraps a footer key-hint row ("[key] description  [key]
// description  …", hints separated by two spaces) to a column width,
// returning the lines. Unlike wrapText, the wrap unit is a whole hint —
// "[s] save", not "[s]" and "save" separately — so a hint's key and its
// description can never land on different lines. #373: the VAB's second
// footer row (132 chars) used to be emitted as one un-wrapped string and got
// cut off mid-token at 104 columns, hiding "[s] save" / "[o] open" outright.
func wrapFooterHints(s string, w int) []string {
	if strings.TrimSpace(s) == "" || w <= 0 {
		return nil
	}
	hints := strings.Split(s, "  ")
	var lines []string
	var cur string
	for _, h := range hints {
		switch {
		case cur == "":
			cur = h
		case lipgloss.Width(cur)+2+lipgloss.Width(h) <= w:
			cur += "  " + h
		default:
			lines = append(lines, cur)
			cur = h
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func (v *VAB) compName(c spacecraft.Component) string {
	if c.Name != "" {
		return c.Name
	}
	return c.ID
}

// stageLabel summarizes a working stage for the stack list.
func (v *VAB) stageLabel(vs vabStage) string {
	if vs.isCatalog() {
		if m, ok := spacecraft.StageCatalog[vs.catalogPartID]; ok {
			return m.VABName() + " (catalog)"
		}
		return vs.catalogPartID
	}
	if len(vs.components) == 0 {
		return "(empty)"
	}
	if len(vs.components) == 1 {
		return "1 component"
	}
	return fmt.Sprintf("%d components", len(vs.components))
}

// renderSavingSub is the save-from-here-up page (ADR 0056 decision 4): the
// name, the role, and the stages that will be saved with their marks.
func (v *VAB) renderSavingSub(width, height int) string {
	run := v.stages[v.subFrom:]
	mass := 0.0
	for _, st := range v.resolvedStages()[v.subFrom:] {
		mass += st.DryMass + st.FuelMass + st.MonopropMass
	}
	facts := []string{
		v.theme.Dim.Render(fmt.Sprintf("%s, from S%d up", stageCount(len(run)), v.subFrom+1)),
		v.theme.Dim.Render(massLabel(mass)),
	}
	keys := []keyHint{{"←/→", "payload or stage"}, {"enter", "save"}, {"esc", "cancel"}}
	return v.page(width, height, v.TitleScreen(), facts, keys, func(rows int) []string {
		lines := []string{
			v.theme.Primary.Render("▸ name  ") + v.theme.Warning.Render(v.subName+"▏"),
			"  role  ‹ " + v.subRole + " ›",
			"",
		}
		room := maxInt(1, rows-len(lines))
		preview := v.renderRangePreview(v.subFrom, clampI(width-2*pageMargin, 28, 72))
		if len(preview) > room {
			hidden := len(preview) - (room - 1)
			preview = append(preview[:room-1], v.theme.Dim.Render(fmt.Sprintf("  ▼ %d more", hidden)))
		}
		return append(lines, preview...)
	})
}

// renderRangePreview draws stages [from, top] top first, each header with its
// component groups and the payload seam rows between them.
func (v *VAB) renderRangePreview(from, w int) []string {
	stats := v.statsOf(v.resolvedStages())
	var out []string
	for i := len(v.stages) - 1; i >= from; i-- {
		if i+1 < len(v.stages) && v.stages[i+1].dockSeamBelow {
			for _, ln := range wrapUnder("", seamLine, w) {
				out = append(out, v.theme.Warning.Render(ln))
			}
		}
		out = append(out, v.stageHeaderLines(i, stats, false, false, w)...)
		for _, g := range v.rowGroups(i) {
			out = append(out, v.groupLines(g, false, false, w)...)
		}
	}
	return out
}

// massLabel is a mass in tonnes from 1000 kg up, else kilograms.
func massLabel(kg float64) string {
	if kg >= 1000 {
		return fmt.Sprintf("%.1f t", kg/1000)
	}
	return fmt.Sprintf("%.0f kg", kg)
}

// renderLoad is the Load design page: the designs, the player's
// subassemblies and the built-ins on the shared list, with `/` find.
func (v *VAB) renderLoad(width, height int) string {
	var rows []listRow
	cursor := -1
	shown := v.loadShown()
	i := 0 // index over all three groups
	group := func(heading, empty string, n int, text func(int) string) {
		start := len(rows)
		rows = append(rows, listRow{head: true, text: heading})
		if n == 0 && !v.loadFind.on {
			rows = append(rows, listRow{head: true, text: "  " + empty})
		}
		for j := range n {
			if slices.Contains(shown, i) {
				if i == v.loadIdx {
					cursor = len(rows)
				}
				rows = append(rows, listRow{text: text(j)})
			}
			i++
		}
		if v.loadFind.on && len(rows) == start+1 {
			rows = rows[:start] // no match in this group
		}
	}
	group("YOUR DESIGNS", "(no saved designs yet)", len(v.designs), func(j int) string {
		return fmt.Sprintf("%s  (%s)", v.designs[j].Name(), stageCount(len(v.designs[j].Loadout.Parts)))
	})
	group("SUBASSEMBLIES", "(none saved yet)", len(v.userSubs), func(j int) string {
		sa := v.userSubs[j]
		return fmt.Sprintf("%s  (%s · %s)", sa.Name(), sa.Role(), stageCount(len(sa.Loadout.Parts)))
	})
	group("BUILT IN", "(none)", len(v.builtIns), func(j int) string {
		return fmt.Sprintf("%s  (%s)", v.builtIns[j].Name(), stageCount(len(v.builtIns[j].Loadout.Parts)))
	})

	title := v.TitleScreen()
	keys := []keyHint{{"↑/↓", "move"}, {"enter", "load"}, {"/", "find"}, {"x", "delete"}, {"esc", "back to the VAB"}}
	if v.loadFind.on {
		title += "   find: " + string(v.loadFind.text) + "▏"
		keys = []keyHint{{"type", "a name"}, {"↑/↓", "move"}, {"enter", "load"}, {"esc", "clear"}}
	}
	return v.page(width, height, title, nil, keys, func(room int) []string {
		if len(shown) == 0 && v.loadFind.on {
			return []string{"  " + v.theme.Dim.Render(fmt.Sprintf("(no design matches %q)", string(v.loadFind.text)))}
		}
		return renderList(v.theme, rows, cursor, room)
	})
}

// stageCount is "1 stage" / "3 stages".
func stageCount(n int) string {
	if n == 1 {
		return "1 stage"
	}
	return fmt.Sprintf("%d stages", n)
}

// aOrAn picks the article for a part kind ("an engine", "a tank").
func aOrAn(word string) string {
	if word != "" && strings.ContainsRune("aeiouAEIOU", rune(word[0])) {
		return "an"
	}
	return "a"
}
