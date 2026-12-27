package screens

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// Missions is the mission screen (ADR 0025 Slice 5) on the open page (ADR
// 0082): both ladders in one list, and the highlighted mission's steps beside
// it. The cursor only reads; nothing here changes the Active Mission.
type Missions struct {
	theme Theme
	Head  PageHead

	pick    string // ID of the highlighted mission
	paneTop int    // first steps line shown, when they don't all fit
}

func NewMissions(th Theme) *Missions { return &Missions{theme: th} }

// ladderCategory is the render bucket each mission falls into on the ladder
// screen (ADR 0025 Slice 5). Drives the marker, styling, and whether the
// rung gets the active card.
type ladderCategory int

const (
	ladderCompleted ladderCategory = iota // Passed
	ladderActive                          // first unlocked InProgress — gets the card
	ladderAvailable                       // unlocked InProgress, but not the active one
	ladderLocked                          // InProgress with unmet requires
	ladderFailed                          // Failed
)

// ladderRow is one classified rung in the render-model. Objectives is
// populated only for the active row (the card needs the full checklist);
// Hint carries the "needs: …" requirement text for a locked rung.
type ladderRow struct {
	Name       string
	Category   ladderCategory
	Hint       string
	Objectives []missions.Objective
}

// classifyLadder is the pure render-model for one program's rung list: it
// buckets each mission and computes locked-rung hints, given the catalog's
// current per-mission Status. activeID names the mission the caller has
// already decided owns the top-of-screen active card (typically
// World.ActiveMission().ID, computed once across BOTH programs — #426 item
// F split the single interleaved ladder into a FLIGHT SCHOOL list and a
// CHALLENGES list, so "the first unlocked InProgress mission in THIS
// program" is no longer the right notion of active; the caller decides once,
// globally, and this just marks whichever row matches). A mission is locked
// when any mission ID in its Requires is not yet Passed; its hint names the
// unmet prerequisites. v0.21 Slice 5 (ADR 0025 §2/§"Locked rungs"); split by
// program #426.
func classifyLadder(ms []missions.Mission, activeID string) []ladderRow {
	passed := missions.PassedSet(ms)
	nameByID := make(map[string]string, len(ms))
	for i := range ms {
		nameByID[ms[i].ID] = ms[i].Name
	}
	rows := make([]ladderRow, 0, len(ms))
	for i := range ms {
		m := ms[i]
		row := ladderRow{Name: m.Name}
		switch {
		case m.Status == missions.Passed:
			row.Category = ladderCompleted
		case m.Status == missions.Failed:
			row.Category = ladderFailed
		case activeID != "" && m.ID == activeID:
			row.Category = ladderActive
			row.Objectives = m.Objectives
		case !m.RequirementsMet(passed):
			row.Category = ladderLocked
			row.Hint = lockedHint(m, nameByID, passed)
		default:
			row.Category = ladderAvailable
		}
		rows = append(rows, row)
	}
	return rows
}

// lockedHint builds the "needs: A, B" requirement text for a locked rung,
// naming the prerequisite missions that have not yet Passed (falling back to
// the raw ID when a requirement names an unknown mission).
func lockedHint(m missions.Mission, nameByID map[string]string, passed map[string]bool) string {
	var need []string
	for _, id := range m.Requires {
		if passed[id] {
			continue
		}
		n := nameByID[id]
		if n == "" {
			n = id
		}
		need = append(need, n)
	}
	if len(need) == 0 {
		return ""
	}
	return "needs: " + strings.Join(need, ", ")
}

// Reset opens the screen on the Active Mission.
func (m *Missions) Reset(w *sim.World) {
	m.pick, m.paneTop = "", 0
	if a := w.ActiveMission(); a != nil {
		m.pick = a.ID
	}
}

// Move steps the cursor through the missions of the ladders that are on.
func (m *Missions) Move(w *sim.World, delta int) {
	ids := m.selectable(w)
	if i := m.cursorIn(w, ids); i >= 0 {
		m.pick, m.paneTop = ids[clamp(i+delta, 0, len(ids)-1)], 0
	}
}

// ScrollPane moves the steps pane on a screen too short to show them all.
func (m *Missions) ScrollPane(delta int) { m.paneTop = maxInt(0, m.paneTop+delta) }

func (m *Missions) selectable(w *sim.World) []string {
	var ids []string
	for _, program := range []string{missions.ProgramTutorial, missions.ProgramChallenge} {
		if !w.MissionProgramEnabled(program) {
			continue
		}
		for _, mi := range programMissions(w.Missions, program) {
			ids = append(ids, mi.ID)
		}
	}
	return ids
}

// cursorIn is the highlighted mission's place in ids: the picked one, else the
// Active Mission, else the first. -1 when no ladder is on.
func (m *Missions) cursorIn(w *sim.World, ids []string) int {
	active := ""
	if a := w.ActiveMission(); a != nil {
		active = a.ID
	}
	for _, want := range []string{m.pick, active} {
		for i, id := range ids {
			if id == want {
				return i
			}
		}
	}
	if len(ids) == 0 {
		return -1
	}
	return 0
}

// programMissions filters ms to the ones tagged with the given Program, in
// catalog order. An untagged mission (Program == "") never appears in either
// list; the shipped catalog tags every mission.
func programMissions(ms []missions.Mission, program string) []missions.Mission {
	var out []missions.Mission
	for _, mi := range ms {
		if mi.Program == program {
			out = append(out, mi)
		}
	}
	return out
}

const (
	missionNameW  = 32
	missionListW  = 78 // mark, name and the longest "needs: …"
	missionNarrow = 40 // the list without its "needs:"; the pane says it
	missionPaneW  = 40 // narrowest pane that leaves the list its "needs:"
)

// Render draws the page. width x height is the whole screen.
func (m *Missions) Render(w *sim.World, width, height int) string {
	title := m.theme.Title.Render("Missions")
	if len(w.Missions) == 0 {
		return openPage(m.theme, width, height, m.Head, title, "",
			[]string{m.theme.Dim.Render("(no missions loaded)")}, []keyHint{{"esc", m.Head.Back}})
	}
	bodyH := pageBodyHeight(height)

	activeID, fact := "", "no active mission"
	if a := w.ActiveMission(); a != nil {
		activeID = a.ID
		fact = "active: " + a.Name
		if n := len(a.Objectives); n > 0 {
			fact += fmt.Sprintf(" · step %d of %d", minInt(currentStep(a.Objectives)+1, n), n)
		}
	} else if text, _, ok := w.LadderSendoff(); ok {
		fact = text
	}

	ids := m.selectable(w)
	picked := ""
	if i := m.cursorIn(w, ids); i >= 0 {
		picked = ids[i]
	}
	notes := width-2*pageMargin-missionListW >= missionPaneW
	listW := missionNarrow
	if notes {
		listW = missionListW
	}

	var rows []listRow
	cursor := -1
	var sel *missions.Mission
	var selHint string
	for _, p := range []struct{ program, heading, label, key string }{
		{missions.ProgramTutorial, "Flight School", "Flight School", "1"},
		{missions.ProgramChallenge, "Challenges", "the Challenge ladder", "2"},
	} {
		ms := programMissions(w.Missions, p.program)
		passed := 0
		for i := range ms {
			if ms[i].Status == missions.Passed {
				passed++
			}
		}
		if len(rows) > 0 {
			rows = append(rows, listRow{head: true})
		}
		rows = append(rows, listRow{head: true, text: fmt.Sprintf("  %s  %d/%d", p.heading, passed, len(ms))})
		if !w.MissionProgramEnabled(p.program) {
			rows = append(rows, listRow{head: true, text: fmt.Sprintf("  [%s] turn on %s", p.key, p.label)})
			continue
		}
		// The whole catalog is classified, so a prerequisite in the other
		// ladder is named, not shown as its ID.
		byName := map[string]ladderRow{}
		for i, r := range classifyLadder(w.Missions, activeID) {
			byName[w.Missions[i].ID] = r
		}
		for i := range ms {
			r := byName[ms[i].ID]
			on := ms[i].ID == picked
			if on {
				cursor, sel, selHint = len(rows), &ms[i], r.Hint
			}
			rows = append(rows, m.ladderListRow(r, on, notes))
		}
	}

	list := renderList(m.theme, rows, cursor, bodyH)
	var pane []string
	if sel != nil {
		if notes {
			selHint = ""
		}
		pane = m.stepsPane(*sel, sel.ID == activeID, selHint, width-2*pageMargin-listW)
	}
	scrolls := len(pane) > bodyH
	if scrolls {
		m.paneTop = minInt(m.paneTop, len(pane)-(bodyH-1))
		pane = append(append([]string{}, pane[m.paneTop:m.paneTop+bodyH-1]...), m.theme.Dim.Render("pgup / pgdn: more steps"))
	}
	body := make([]string, maxInt(len(list), len(pane)))
	for i := range body {
		left := ""
		if i < len(list) {
			left = list[i]
		}
		if i < len(pane) {
			left = padCells(left, listW) + pane[i]
		}
		body[i] = left
	}

	keys := []keyHint{{"↑/↓", "move"}}
	if scrolls {
		keys = append(keys, keyHint{"pgup/pgdn", "steps"})
	}
	keys = append(keys, keyHint{"1", "Flight School on/off"}, keyHint{"2", "Challenge ladder on/off"}, keyHint{"esc", m.Head.Back})
	return openPage(m.theme, width, height, m.Head, title, fact, body, keys)
}

// ladderListRow is one mission in the list. The cursor's row is plain so the
// list can light all of it, locked or not.
func (m *Missions) ladderListRow(r ladderRow, on, notes bool) listRow {
	mark, name := "○", r.Name
	switch r.Category {
	case ladderCompleted:
		mark = "✓"
	case ladderActive:
		mark = "●"
	case ladderFailed:
		mark, name = "✗", r.Name+"  (failed)"
	case ladderLocked:
		mark = lockGlyph
	}
	text := mark + " " + name
	if notes && r.Hint != "" {
		text = mark + " " + padCells(name, missionNameW) + "  " + r.Hint
	}
	if !on {
		switch r.Category {
		case ladderLocked:
			return listRow{text: text, dim: true}
		case ladderFailed:
			return listRow{text: m.theme.Alert.Render(text)}
		}
	}
	return listRow{text: text}
}

// currentStep is the index of the first step not yet passed or failed, or
// len(objectives).
func currentStep(objectives []missions.Objective) int {
	for i, o := range objectives {
		if o.Status != missions.Passed && o.Status != missions.Failed {
			return i
		}
	}
	return len(objectives)
}

// stepsPane is every step of mi with its text in full, wrapped to width. Only
// the Active Mission has a current step (●).
func (m *Missions) stepsPane(mi missions.Mission, active bool, needs string, width int) []string {
	var out []string
	add := func(st lipgloss.Style, mark, text string) {
		for i, line := range wrapText(text, width-lipgloss.Width(mark)) {
			if i > 0 {
				mark = strings.Repeat(" ", lipgloss.Width(mark))
			}
			out = append(out, mark+st.Render(line))
		}
	}
	add(lipgloss.NewStyle().Bold(true), "", mi.Name) // not cyan: one bright row
	add(m.theme.Dim, "", needs)
	out = append(out, "")
	current := currentStep(mi.Objectives)
	for i, o := range mi.Objectives {
		mark := "· "
		switch {
		case o.Status == missions.Passed:
			mark = "✓ "
		case o.Status == missions.Failed:
			mark = "✗ "
		case active && i == current:
			mark = "● "
		}
		add(lipgloss.NewStyle(), mark, o.Label())
		if o.Description != o.Label() {
			add(m.theme.Dim, "  ", o.Description)
		}
	}
	return out
}

// lockGlyph marks a locked rung — a single-width dingbat (U+26BF SQUARED
// KEY) chosen alongside the game's existing single-width HUD glyph set
// (✓ ✗ ▸ ● ◇ ⚠ ·) rather than an emoji lock (🔒/🔓/⛔ all measure
// double-width via lipgloss.Width, which would throw off column math
// elsewhere the way none of the existing glyphs do). #426 item F.
const lockGlyph = "⚿"
