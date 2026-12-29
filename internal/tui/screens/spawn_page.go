// The new vessel form's three pages (ADR 0082). One-line reason for a new
// file: spawn.go is 1,400 lines and drawing is its own concern.

package screens

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// A step 2 row is the cursor cell, the label, the value and its notes. The
// value sits two cells in, where the cursor row's ‹ goes, so nothing shifts.
const (
	spawnLabelW = 19
	spawnValueW = 32
	// spawnRoleRoom is what a list row leaves spare before it shows its role.
	spawnRoleRoom = 38
)

// Render draws the current step at width x height.
func (s *SpawnCraft) Render(width, height int) string {
	switch s.step {
	case stepStack:
		return s.renderStack(width, height)
	case stepWhere:
		return s.renderWhere(width, height)
	}
	return s.renderVessels(width, height)
}

func (s *SpawnCraft) renderVessels(width, height int) string {
	title := s.theme.Title.Render("Which vessel?")
	if s.find.on {
		title += "   find: " + string(s.find.text) + "▏"
	}
	// 2 margins, the list's indent and the cursor cell.
	rows, cursor := s.vesselRows(width - 2*pageMargin - 4)
	var body []string
	for _, ln := range renderList(s.theme, rows, cursor, pageBodyHeight(height)) {
		body = append(body, "  "+ln)
	}
	if len(rows) == 0 {
		body = []string{"  " + s.theme.Dim.Render(fmt.Sprintf("(no vessel matches %q)", string(s.find.text)))}
	}
	filter := "every system's vessels"
	if s.showAll {
		filter = "this system's vessels"
	}
	keys := []keyHint{{"↑/↓", "move"}, {"enter", "next"}, {"/", "find"}, {"f", filter}, {"esc", "cancel"}}
	if s.find.on {
		keys = []keyHint{{"type", "a name"}, {"↑/↓", "move"}, {"enter", "next"}, {"esc", "clear"}}
	}
	return openPage(s.theme, width, height, s.Head, title, "New vessel · step 1 of 2", body, keys)
}

// vesselName is the picked vessel's name.
func (s *SpawnCraft) vesselName() string {
	switch {
	case s.IsCustomSelected():
		return "Custom"
	case s.IsDesignSelected():
		return s.designs[s.loadoutIdx-s.visibleCatalogCount()-1].Name()
	}
	return spacecraft.Loadouts[s.SelectedLoadoutID()].Name
}

// whereFact is step 2's fact line: which step, and the vessel.
func (s *SpawnCraft) whereFact(width int) string {
	step := "step 2 of 2"
	if s.IsCustomSelected() {
		step = "step 3 of 3"
	}
	parts := []string{"New vessel", step, s.vesselName()}
	if stages := s.selectedCraftStages(); len(stages) > 0 {
		crew := "uncrewed"
		if c, _, _ := spawnCommsProfile(stages); c {
			crew = "crewed"
		}
		noun := "stages"
		if len(stages) == 1 {
			noun = "stage"
		}
		parts = append(parts, crew, fmt.Sprintf("%d %s", len(stages), noun), "dry "+readout.Mass(spacecraft.SumDryMass(stages)))
		if fuel := spacecraft.SumFuelMass(stages); fuel > 0 {
			parts = append(parts, "fuel "+readout.Mass(fuel))
		}
	}
	// Below the Design Size a long name would cut the fact line: the page's
	// own name goes first.
	if fact := strings.Join(parts, " · "); lipgloss.Width(fact) <= width-2*pageMargin {
		return fact
	}
	return strings.Join(parts[1:], " · ")
}

// spawnNote is one note beside a row; a nil style is a plain note.
type spawnNote struct {
	text  string
	style *lipgloss.Style
}

// spawnLines builds rows with their notes wrapped beside them, never cut.
type spawnLines struct {
	th     Theme
	noteW  int
	lines  []string
	cursor int // the cursor row's first line
}

// row adds one row. steps puts ‹ › round the value on the cursor's row; box,
// when a number box is open there, takes the value's place.
func (l *spawnLines) row(focused bool, label, value, box string, steps bool, notes ...spawnNote) {
	mark, lead, cell := "  ", padCells(label, spawnLabelW), "  "+value
	if focused && steps {
		cell = "‹ " + value + " ›"
	}
	cell = padCells(cell, spawnValueW)
	if focused {
		l.cursor = len(l.lines)
		mark = l.th.Primary.Render("▸") + " "
		lead, cell = l.th.Primary.Render(lead), l.th.Primary.Render(cell)
		if box != "" {
			cell = l.th.Warning.Render(padCells("  "+box, spawnValueW))
		}
	}
	var wrapped []string
	for _, n := range notes {
		style := l.th.Dim
		if focused {
			style = l.th.Primary
		}
		if n.style != nil {
			style = *n.style
		}
		ws := []string{n.text}
		if lipgloss.Width(n.text) > l.noteW {
			ws = wrapText(n.text, l.noteW)
		}
		for _, w := range ws {
			wrapped = append(wrapped, style.Render(w))
		}
	}
	first := ""
	if len(wrapped) > 0 {
		first, wrapped = wrapped[0], wrapped[1:]
	}
	l.lines = append(l.lines, mark+lead+cell+first)
	for _, w := range wrapped {
		l.lines = append(l.lines, strings.Repeat(" ", 2+spawnLabelW+spawnValueW)+w)
	}
}

func (s *SpawnCraft) newLines(width int) *spawnLines {
	return &spawnLines{th: s.theme, noteW: maxInt(20, width-2*pageMargin-2-spawnLabelW-spawnValueW)}
}

// windowLines keeps the cursor's line in a body height rows tall.
func windowLines(th Theme, lines []string, cursor, height int) []string {
	if len(lines) <= height {
		return lines
	}
	n := maxInt(1, height-2)
	start := maxInt(0, minInt(cursor-n/2, len(lines)-n))
	var out []string
	if start > 0 {
		out = append(out, th.Dim.Render(fmt.Sprintf("  ▲ %d more", start)))
	}
	out = append(out, lines[start:start+n]...)
	if below := len(lines) - start - n; below > 0 {
		out = append(out, th.Dim.Render(fmt.Sprintf("  ▼ %d more", below)))
	}
	return out
}

func (s *SpawnCraft) renderWhere(width, height int) string {
	l := s.newLines(width)
	rows := s.rows()
	cur := rows[s.cursorRow(rows)]
	for _, r := range rows {
		s.whereRow(l, r, r == cur)
	}
	return openPage(s.theme, width, height, s.Head, s.theme.Title.Render("Where does it start?"), s.whereFact(width),
		windowLines(s.theme, l.lines, l.cursor, pageBodyHeight(height)), s.whereKeys(cur))
}

func (s *SpawnCraft) whereRow(l *spawnLines, r spawnRow, on bool) {
	note := func(text string) spawnNote { return spawnNote{text: text} }
	dim := func(text string) spawnNote { return spawnNote{text, &s.theme.Dim} }
	warn := func(text string) spawnNote { return spawnNote{text, &s.theme.Warning} }
	box := func(editing bool, typed string) string {
		if on && editing {
			return typed
		}
		return ""
	}
	switch r.field {
	case rowBody:
		name, stats := "(none)", ""
		if pb := s.currentParent(); pb != nil {
			name, stats = pb.EnglishName, parentStatsLine(*pb)
		}
		l.row(on, "Body", name, "", true, note(stats))
	case rowStart:
		value := "circular orbit"
		var notes []spawnNote
		switch s.mode() {
		case posAlongside:
			value, notes = "alongside", []spawnNote{note("25 m port to port")}
		case posLaunchpad:
			value, notes = "launchpad", []spawnNote{note("surface, co-rotating")}
		}
		// ADR 0031 / S9: say why the pad is missing from the choices.
		if pb := s.currentParent(); pb != nil && !s.launchpadAllowed() {
			notes = append(notes, note(fmt.Sprintf("launchpad unavailable, can't lift off %s (TWR < 1)", pb.EnglishName)))
		}
		l.row(on, "Start", value, "", true, notes...)
	case rowAlt:
		if s.mode() == posLaunchpad {
			site := sim.LaunchSites[s.latIdx]
			l.row(on, "Launch site", sim.LaunchSiteLabel(s.systemName, site), "", true, note(siteCoords(site)))
			return
		}
		if s.altBandEmpty {
			l.row(on, "Altitude", "——  no orbit here", "", false, spawnNote{"✕ " + s.altNote, &s.theme.Alert})
			return
		}
		value := altKmLabel(s.altM)
		var notes []spawnNote
		if p, body := s.preset, s.currentParent(); p != nil && body != nil {
			value = p.Label
			notes = append(notes,
				note(fmt.Sprintf("%s x %s km · %s° · %d h", sim.CommaKm(p.PeriAltM(*body)), sim.CommaKm(p.ApoAltM(*body)), strconv.FormatFloat(p.InclDeg, 'f', -1, 64), int(math.Round(p.PeriodS(*body)/3600)))),
				dim(p.Note))
		}
		if !s.altEditing {
			if s.altNote != "" {
				notes = append(notes, warn("↳ "+s.altNote))
			}
			if text, isWarning := s.bandWarning(); isWarning {
				notes = append(notes, warn(text))
			} else if text != "" {
				notes = append(notes, dim(text))
			}
		}
		l.row(on, "Altitude", value, box(s.altEditing, s.altInput+"▏ km"), true, notes...)
	case rowIncl:
		if p := s.preset; p != nil {
			l.row(on, "Inclination", strconv.FormatFloat(p.InclDeg, 'f', 1, 64)+"°", "", false, dim("set by the "+p.Label))
			return
		}
		var notes []spawnNote
		if s.inclNote != "" && !s.inclEditing {
			notes = append(notes, warn("↳ "+s.inclNote))
		}
		notes = append(notes, note("0° to 180°, above 90° is retrograde"))
		l.row(on, "Inclination", inclLabel(s.inclDeg), box(s.inclEditing, s.inclInput+"▏°"), true, notes...)
	case rowDir:
		if p := s.preset; p != nil {
			l.row(on, "Direction", "prograde", "", false, dim("set by the "+p.Label))
			return
		}
		value := "prograde"
		if s.retrograde {
			value = "retrograde"
		}
		l.row(on, "Direction", value, "", true)
	case rowRecover:
		p := s.recoverPick(r.group)
		var notes []spawnNote
		switch name := s.recoverLZName(-1); {
		case p.Mode == spacecraft.RecoverLZ:
			notes = append(notes, note("LZ: "+name))
		case name != "" && s.recoverLZName(r.group) == "":
			notes = append(notes, note(name+": no free LZ")) // R2: a full site is not offered
		}
		l.row(on, "Recover "+s.recoverLabel(r.group), recoverValue(p), box(s.recEditing, "drone ship "+s.recInput+"▏ km"), true, notes...)
	}
}

// siteCoords words a launch site's position; the Equator and the pole have no
// meaningful longitude.
func siteCoords(site sim.LaunchSitePreset) string {
	lat, hemi := site.LatitudeDeg, "N"
	if lat < 0 {
		lat, hemi = -lat, "S"
	}
	out := fmt.Sprintf("%.2f° %s", lat, hemi)
	if site.LongitudeEastDeg == 0 && (site.LatitudeDeg == 0 || site.LatitudeDeg == 90) {
		return out
	}
	lon, ew := site.LongitudeEastDeg, "E"
	if lon < 0 {
		lon, ew = -lon, "W"
	}
	return out + fmt.Sprintf(", %.2f° %s", lon, ew)
}

var recoverModeNames = map[spacecraft.RecoverMode]string{spacecraft.RecoverLZ: "LZ", spacecraft.RecoverShip: "drone ship", spacecraft.RecoverNone: "none"}

// whereKeys is the key line for the cursor's row: only the keys that work.
func (s *SpawnCraft) whereKeys(cur spawnRow) []keyHint {
	if s.altEditing || s.inclEditing || s.recEditing {
		return []keyHint{{"0-9", "type"}, {"backspace", "erase"}, {"enter", "keep this number"}, {"esc", "put the old one back"}}
	}
	keys := []keyHint{{"↑/↓", "move"}}
	switch cur.field {
	case rowAlt:
		switch {
		case s.mode() == posLaunchpad:
			keys = append(keys, keyHint{"←/→", "change"})
		case !s.altBandEmpty:
			keys = append(keys, keyHint{"←/→", "step"}, keyHint{"0-9", "type km"})
		}
	case rowIncl:
		if s.preset == nil {
			keys = append(keys, keyHint{"←/→", "step"}, keyHint{"0-9", "type degrees"})
		}
	case rowDir:
		if s.preset == nil {
			keys = append(keys, keyHint{"←/→", "change"})
		}
	case rowRecover:
		var names []string
		for _, m := range s.recoverModes(cur.group) {
			names = append(names, recoverModeNames[m])
		}
		keys = append(keys, keyHint{"←/→", strings.Join(names, " · ")})
		if s.recoverPick(cur.group).Mode == spacecraft.RecoverShip {
			keys = append(keys, keyHint{"0-9", "type km"})
		}
	default:
		keys = append(keys, keyHint{"←/→", "change"})
	}
	if s.mode() != posOrbit || !s.altBandEmpty {
		keys = append(keys, keyHint{"enter", "spawn"})
	}
	if s.IsCustomSelected() {
		return append(keys, keyHint{"esc", "back to the stack"})
	}
	return append(keys, keyHint{"esc", "back to the vessel"})
}

// stackTag says what stage i of the Custom stack is for. seam is the first
// nose-payload stage.
func (s *SpawnCraft) stackTag(i, seam int) string {
	switch {
	case s.nosePayloadCount > 0 && i >= seam:
		return "nose payload"
	case i == 0:
		return "bottom/fires first"
	case s.nosePayloadCount > 0 && i == seam-1:
		return "core survivor"
	case i == len(s.customStages)-1:
		return "top/core"
	}
	return "mid"
}

func (s *SpawnCraft) renderStack(width, height int) string {
	lines := []string{"  Stack, bottom to top"}
	if len(s.customStages) == 0 {
		lines = append(lines, "    "+s.theme.Dim.Render("(empty: pick a part below and press [a] to add)"))
	}
	// v0.14 / ADR 0011: the Dock Seam splits the stack into the firing core
	// (bottom) and the docked nose payload (the top nosePayloadCount stages).
	seam := len(s.customStages) - s.nosePayloadCount
	for i, st := range s.customStages {
		if s.nosePayloadCount > 0 && i == seam {
			lines = append(lines, "    "+s.theme.Warning.Render("── dock seam ──  (below = nose payload, [U]ndock to release)"))
		}
		eng := "RCS-only"
		if st.Thrust > 0 {
			eng = fmt.Sprintf("%s @ %.0fs", readout.ThrustCell(st.Thrust), st.Isp)
		}
		lines = append(lines, fmt.Sprintf("    %d  %s  dry %s  fuel %s  %s  %s", i+1, padCells(st.Name, 9),
			readout.Mass(st.DryMass), readout.Mass(st.FuelMass), eng, s.theme.Dim.Render("("+s.stackTag(i, seam)+")")))
	}
	lines = append(lines, "")
	l := s.newLines(width)
	if m, ok := spacecraft.StageCatalog[s.pickedPartID()]; ok {
		// A multi-stage module (the 2-stage lander) reads as one unit with its
		// bottom stage's engine firing first.
		stages, _ := spacecraft.BuildModule(s.pickedPartID())
		name, eng := m.Name, "RCS-only"
		if lit := spacecraft.LitSetStage(stages); lit.Thrust > 0 {
			eng = fmt.Sprintf("%s @ %.0fs", readout.ThrustCell(lit.Thrust), lit.Isp)
		}
		if len(stages) > 1 {
			name = fmt.Sprintf("%s (%d-stage)", m.Name, len(stages))
		}
		l.row(true, "Part to add", name, "", true, spawnNote{text: fmt.Sprintf("%s   dry %s  fuel %s   %s",
			m.Tier, readout.Mass(spacecraft.SumDryMass(stages)), readout.Mass(spacecraft.SumFuelMass(stages)), eng)})
	}
	cursor := len(lines)
	lines = append(lines, l.lines...)
	keys := []keyHint{{"←/→", "pick part"}, {"a", "add on top"}, {"x", "remove top"}, {"d", "dock seam"}, {"enter", "next"}, {"esc", "back to the vessel"}}
	return openPage(s.theme, width, height, s.Head, s.theme.Title.Render("Build the stack"), "New vessel · step 2 of 3 · Custom",
		windowLines(s.theme, lines, cursor, pageBodyHeight(height)), keys)
}
