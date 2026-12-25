package screens

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jasonfen/terminal-space-program/internal/sim"
)

// TargetMenu is the `t` card (ADR 0066 decision 2): the targets grouped as
// VESSELS, SITES ON THE <body>, PARTNERS, BODIES, nearest first inside each.
// It is a new overlay screen: the pause card's shape, but the clock keeps
// running. The App owns when it opens and what a commit does.
type TargetMenu struct {
	theme    Theme
	body     string
	rows     []sim.TargetRow
	expanded bool         // the SITES `… N more` row was opened
	cursor   int          // index into items()
	lz       map[int]int  // chosen LZ per row index (0 = auto), ADR 0068 decision 6
	unfolded map[int]bool // vessel rows whose ports show (folded by default), ADR 0074 Q2
	// rename is the text field state; renaming is true while it is up.
	renaming bool
	renameID uint64
	input    []rune
	// finding is true while the `/` find line is up; find is its text (ADR 0077).
	finding bool
	find    []rune
	now     func() time.Time // the highlighted name's marquee clock; tests pin it
	// pointing is true while the `p` point field is up; point is its text (ADR 0078).
	pointing bool
	point    []rune
}

// TargetMenuAction is what a key asks the App to do.
type TargetMenuAction int

const (
	TargetMenuNone TargetMenuAction = iota
	TargetMenuClose
	TargetMenuCommit   // aim at Row()
	TargetMenuDelete   // ask to delete Row() (an own site)
	TargetMenuRename   // rename Row()'s site to RenameText()
	TargetMenuAddLZ    // add an LZ to Row()'s site (an own flag)
	TargetMenuDropLZ   // take Row()'s last LZ away
	TargetMenuAddPoint // add a point at PointLatLon()
)

const (
	targetMenuSiteCap   = 5  // sites listed before `… N more`
	targetMenuBodyLines = 14 // list lines before the card scrolls
	targetMenuNameRunes = 24
)

func NewTargetMenu(th Theme) *TargetMenu { return &TargetMenu{theme: th, now: time.Now} }

// Open fills the card from the World and puts the cursor on the opening row.
func (m *TargetMenu) Open(w *sim.World) {
	var open int
	m.rows, open = w.TargetMenu()
	m.body = ""
	if c := w.ActiveCraft(); c != nil {
		m.body = strings.ToUpper(c.Primary.EnglishName)
	}
	m.expanded, m.renaming, m.input = false, false, nil
	m.finding, m.find = false, nil
	m.pointing, m.point = false, nil
	m.lz = map[int]int{}
	for i, r := range m.rows { // reopening shows the LZ already chosen
		if r.Kind == sim.TargetSite && r.Target.SameAim(w.Target) {
			m.lz[i] = w.Target.LZ
		}
	}
	m.unfolded = map[int]bool{}
	chosen := -1 // reopening shows the port already chosen
	for i, r := range m.rows {
		if r.IsPort && r.Docked == "" && r.Target.Port != "" && r.Target.Port == w.Target.Port && r.Target.SameAim(w.Target) {
			chosen = i
			m.unfolded[m.vesselOf(i)] = true
		}
	}
	m.cursor = 0
	if open >= 0 {
		for i, it := range m.items() {
			if it.more == 0 && it.row == open {
				m.cursor = i
			}
		}
	}
	m.reveal(open)
	if chosen >= 0 {
		for i, it := range m.items() {
			if it.more == 0 && it.row == chosen {
				m.cursor = i
			}
		}
	}
}

// vesselOf is the vessel row a port row hangs under.
func (m *TargetMenu) vesselOf(i int) int {
	for i > 0 && m.rows[i].IsPort {
		i--
	}
	return i
}

// selectable is false on a port that has a vessel docked on it: the cursor skips it.
func selectable(r sim.TargetRow) bool { return !(r.IsPort && r.Docked != "") }

// step moves the cursor one item, skipping the ports that are full.
func (m *TargetMenu) step(d int) {
	n := len(m.items())
	for k := 0; k < n; k++ {
		m.cursor = (m.cursor + d + n) % n
		if it := m.items()[m.cursor]; it.more > 0 || selectable(m.rows[it.row]) {
			return
		}
	}
}

// Refresh rebuilds the rows after a delete or rename, keeping the cursor in range.
func (m *TargetMenu) Refresh(w *sim.World) {
	m.rows, _ = w.TargetMenu()
	m.lz = map[int]int{}
	if n := len(m.items()); m.cursor >= n {
		m.cursor = n - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

// reveal expands the sites list when the opening row would hide behind `… N more`.
func (m *TargetMenu) reveal(open int) {
	if open < 0 {
		return
	}
	for _, it := range m.items() {
		if it.more == 0 && it.row == open {
			return
		}
	}
	m.expanded = true
	for i, it := range m.items() {
		if it.more == 0 && it.row == open {
			m.cursor = i
		}
	}
}

type targetItem struct {
	row   int // index into rows
	more  int // hidden sites, when this item is the `… N more` row
	group sim.TargetGroup
}

// items is the selectable lines in order: every row, with the sites past the
// cap folded into one `… N more` item until it is opened.
func (m *TargetMenu) items() []targetItem {
	var out []targetItem
	sites := 0
	fold := !m.expanded && len(m.find) == 0 // typed text lifts the sites fold (ADR 0077)
	for i, r := range m.rows {
		if r.IsPort && !m.unfolded[m.vesselOf(i)] {
			continue
		}
		if !m.matches(i) {
			continue
		}
		if r.Group == sim.GroupSites && fold {
			if sites == targetMenuSiteCap {
				continue
			}
			sites++
		}
		out = append(out, targetItem{row: i, group: r.Group})
	}
	if fold {
		total := 0
		last := -1
		for i, r := range m.rows {
			if r.Group == sim.GroupSites {
				total++
				last = i
			}
		}
		if total > targetMenuSiteCap {
			// insert after the last shown site row
			at := 0
			for i, it := range out {
				if it.group == sim.GroupSites {
					at = i + 1
				}
			}
			more := targetItem{row: last, more: total - targetMenuSiteCap, group: sim.GroupSites}
			out = append(out[:at], append([]targetItem{more}, out[at:]...)...)
		}
	}
	return out
}

// matches is the find rule (ADR 0077 decision 2): the row's name contains the
// text, capitals ignored, like the VAB's. A port row follows its vessel row.
func (m *TargetMenu) matches(i int) bool {
	if len(m.find) == 0 {
		return true
	}
	return strings.Contains(strings.ToLower(m.rows[m.vesselOf(i)].Name), strings.ToLower(string(m.find)))
}

// firstSelectable puts the cursor on the first line the arrows can land on.
func (m *TargetMenu) firstSelectable() {
	m.cursor = 0
	for i, it := range m.items() {
		if it.more > 0 || selectable(m.rows[it.row]) {
			m.cursor = i
			return
		}
	}
}

// TypingField is true while a name or point field is up: `.` and `,` type there
// (a decimal point), they do not warp. The find line leaves them warping (ADR 0077).
func (m *TargetMenu) TypingField() bool { return m.renaming || m.pointing }

// CapturingText is true while the rename field or the find line is up.
func (m *TargetMenu) CapturingText() bool { return m.renaming || m.finding || m.pointing }

// Row is the highlighted row, ok=false on a `… N more` item or an empty card.
func (m *TargetMenu) Row() (sim.TargetRow, bool) {
	it := m.items()
	if m.cursor < 0 || m.cursor >= len(it) || it[m.cursor].more > 0 {
		return sim.TargetRow{}, false
	}
	r := m.rows[it[m.cursor].row]
	r.Target.LZ = m.lz[it[m.cursor].row]
	return r, true
}

// pickable is true on a site row with more than one LZ: the arrows act there.
func pickable(r sim.TargetRow) bool {
	return r.Kind == sim.TargetSite && !r.Wreck && !r.Point && r.LZs > 1
}

// RenameText is the typed name.
func (m *TargetMenu) RenameText() string { return strings.TrimSpace(string(m.input)) }

// HandleKey maps a key string to an action. Up/down move, enter and `t`
// take the highlighted row (or open `… N more`), esc closes, `r` renames and
// `d` deletes a site you own. Every other key is swallowed by the App.
func (m *TargetMenu) HandleKey(s string) TargetMenuAction {
	if m.renaming {
		switch {
		case s == "esc":
			m.renaming, m.input = false, nil
		case s == "enter":
			if m.RenameText() == "" {
				return TargetMenuNone
			}
			m.renaming = false
			return TargetMenuRename
		case s == "backspace":
			if len(m.input) > 0 {
				m.input = m.input[:len(m.input)-1]
			}
		case s == "space" || s == KeySpace:
			m.typeRune(' ')
		case utf8.RuneCountInString(s) == 1:
			r, _ := utf8.DecodeRuneInString(s)
			m.typeRune(r)
		}
		return TargetMenuNone
	}
	if m.pointing {
		switch {
		case s == "esc":
			m.pointing, m.point = false, nil
		case s == "enter":
			if _, _, ok := m.PointLatLon(); ok {
				m.pointing = false
				return TargetMenuAddPoint
			}
		case s == "backspace":
			if len(m.point) > 0 {
				m.point = m.point[:len(m.point)-1]
			}
		case s == "space" || s == KeySpace:
			m.typePoint(' ')
		case utf8.RuneCountInString(s) == 1:
			r, _ := utf8.DecodeRuneInString(s)
			m.typePoint(r)
		}
		return TargetMenuNone
	}
	if m.finding {
		switch {
		case s == "esc":
			keep, had := -1, false // the full list comes back with the cursor still on its row
			if it := m.items(); m.cursor >= 0 && m.cursor < len(it) && it[m.cursor].more == 0 {
				keep, had = it[m.cursor].row, true
			}
			m.finding, m.find = false, nil
			m.firstSelectable()
			for i, it := range m.items() {
				if had && it.more == 0 && it.row == keep {
					m.cursor = i
				}
			}
			return TargetMenuNone
		case s == "enter":
			if len(m.items()) == 0 {
				return TargetMenuNone
			}
			return TargetMenuCommit
		case s == "backspace":
			if len(m.find) > 0 {
				m.find = m.find[:len(m.find)-1]
				m.firstSelectable()
			}
			return TargetMenuNone
		case s == "space" || s == KeySpace:
			m.typeFind(' ')
			return TargetMenuNone
		case s != "up" && s != "down" && s != "left" && s != "right" && utf8.RuneCountInString(s) == 1:
			r, _ := utf8.DecodeRuneInString(s)
			m.typeFind(r)
			return TargetMenuNone
		}
	}
	n := len(m.items())
	switch s {
	case "p":
		m.pointing, m.point = true, nil
	case "/":
		m.finding = true
	case "esc":
		return TargetMenuClose
	case "up":
		if n > 0 {
			m.step(-1)
		}
	case "down":
		if n > 0 {
			m.step(1)
		}
	case "left", "right":
		if r, ok := m.Row(); ok && (r.Ports > 0 || r.IsPort) { // a vessel's ports open and fold
			i := m.items()[m.cursor].row
			v := m.vesselOf(i)
			if m.unfolded == nil {
				m.unfolded = map[int]bool{}
			}
			switch {
			case s == "right" && r.Ports > 0:
				m.unfolded[i] = true
			case s == "left":
				m.unfolded[v] = false
				for k, it := range m.items() {
					if it.more == 0 && it.row == v {
						m.cursor = k
					}
				}
			}
		} else if r, ok := m.Row(); ok && pickable(r) {
			i := m.items()[m.cursor].row
			if m.lz == nil {
				m.lz = map[int]int{}
			}
			if s == "right" {
				m.lz[i] = min(m.lz[i]+1, r.LZs)
			} else {
				m.lz[i] = max(m.lz[i]-1, 0)
			}
		}
	case "enter", "t":
		if n == 0 {
			return TargetMenuNone
		}
		if m.items()[m.cursor].more > 0 {
			m.expanded = true
			return TargetMenuNone
		}
		return TargetMenuCommit
	case "+", "-":
		if r, ok := m.Row(); ok && r.Own && r.Group == sim.GroupSites && !r.Wreck && !r.Point {
			if s == "+" {
				return TargetMenuAddLZ
			}
			return TargetMenuDropLZ
		}
	case "r", "d":
		if r, ok := m.Row(); ok && r.Own && r.Group == sim.GroupSites {
			if s == "d" {
				return TargetMenuDelete
			}
			m.renaming, m.renameID, m.input = true, r.SiteID, []rune(r.Name)
		}
	}
	return TargetMenuNone
}

// PointLatLon parses the point field: two numbers, degrees, north and east
// positive. ok=false for anything else or a latitude outside [-90, 90]; the
// longitude is wrapped later by World.AddPoint.
func (m *TargetMenu) PointLatLon() (lat, lon float64, ok bool) {
	f := strings.Fields(string(m.point))
	if len(f) != 2 {
		return 0, 0, false
	}
	lat, e1 := strconv.ParseFloat(f[0], 64)
	lon, e2 := strconv.ParseFloat(f[1], 64)
	if e1 != nil || e2 != nil || math.IsNaN(lat) || math.IsNaN(lon) || math.IsInf(lon, 0) || lat < -90 || lat > 90 {
		return 0, 0, false
	}
	return lat, lon, true
}

// SelectSite puts the cursor on a site's row (a point just made), opening the
// sites fold if it hides it.
func (m *TargetMenu) SelectSite(id uint64) {
	m.expanded = true
	for i, it := range m.items() {
		if it.more == 0 && !m.rows[it.row].IsPort && m.rows[it.row].Kind == sim.TargetSite && m.rows[it.row].SiteID == id && m.rows[it.row].GhostOwner == "" {
			m.cursor = i
		}
	}
}

func (m *TargetMenu) typePoint(r rune) {
	if len(m.point) < targetMenuNameRunes && r >= ' ' {
		m.point = append(m.point, r)
	}
}

func (m *TargetMenu) typeFind(r rune) {
	if len(m.find) < targetMenuNameRunes && r >= ' ' {
		m.find = append(m.find, r)
		m.firstSelectable()
	}
}

func (m *TargetMenu) typeRune(r rune) {
	if len(m.input) < targetMenuNameRunes && r >= ' ' {
		m.input = append(m.input, r)
	}
}

var targetGroupTitle = map[sim.TargetGroup]string{
	sim.GroupVessels: "VESSELS", sim.GroupPartners: "PARTNERS", sim.GroupBodies: "BODIES",
}

func targetGlyph(r sim.TargetRow) string {
	switch {
	case r.Kind == sim.TargetSite && r.Wreck:
		return "☠"
	case r.Kind == sim.TargetSite && r.Point:
		return "⚐"
	case r.Kind == sim.TargetSite:
		return "⚑"
	case r.Group == sim.GroupVessels:
		return "➤"
	case r.Group == sim.GroupPartners:
		return "◌"
	}
	return "●"
}

// targetDist is a distance in metres as the card shows it: m under a km,
// one decimal under 10 km, whole km with thousands commas, then Mkm from a million km.
func targetDist(m float64) string {
	switch km := m / 1000; {
	case m < 1000:
		return fmt.Sprintf("%.0f m", m)
	case km < 10:
		return fmt.Sprintf("%.1f km", km)
	case km >= 1e6:
		return fmt.Sprintf("%.1f Mkm", km/1e6)
	default:
		s := fmt.Sprintf("%.0f", km)
		for i := len(s) - 3; i > 0; i -= 3 {
			s = s[:i] + "," + s[i:]
		}
		return s + " km"
	}
}

// Render draws the card: a rounded CardW box, groups with their rows, the
// footer. The list scrolls to keep the cursor in view past targetMenuBodyLines.
func (m *TargetMenu) Render() string {
	const inner = CardW - 2
	var lines []string // body lines
	curLine := 0
	var group sim.TargetGroup = -1
	portNameCol := 12 // wide enough for the longest port name, "HALO radial 1" on a Gateway on a Gateway
	for _, r := range m.rows {
		if r.IsPort {
			portNameCol = max(portNameCol, utf8.RuneCountInString("  "+r.Name))
		}
	}
	for i, it := range m.items() {
		if it.group != group {
			group = it.group
			title := targetGroupTitle[group]
			if group == sim.GroupSites {
				title = "SITES ON THE " + m.body
			}
			lines = append(lines, "  "+m.theme.Dim.Render(title))
		}
		cur := "  "
		if i == m.cursor {
			cur = m.theme.Primary.Render("▸") + " "
			curLine = len(lines)
		}
		if it.more > 0 {
			lines = append(lines, "  "+cur+m.theme.Dim.Render(fmt.Sprintf("… %d more", it.more)))
			continue
		}
		r := m.rows[it.row]
		if r.IsPort { // a port under its vessel: the name, then open or who is docked
			state, st := "open", m.theme.Dim
			if r.Docked != "" {
				state = r.Docked
			} else if i == m.cursor {
				st = m.theme.Primary
			}
			label := padCells("  "+r.Name, portNameCol)
			if i == m.cursor {
				label = m.theme.Primary.Render(label)
			} else if r.Docked != "" {
				label = m.theme.Dim.Render(label)
			}
			lines = append(lines, "  "+cur+label+" "+st.Render(state))
			continue
		}
		name := r.Name
		if r.Ports > 0 { // the fold arrow: ▷ ports hidden, ▽ shown
			if m.unfolded[it.row] {
				name = "▽ " + name
			} else {
				name = "▷ " + name
			}
		}
		if r.Count > 1 {
			name = fmt.Sprintf("%s (x%d)", name, r.Count)
		}
		if r, _ := m.Row(); i == m.cursor && pickable(r) {
			sel := "auto"
			if n := m.lz[it.row]; n > 0 {
				sel = fmt.Sprintf("LZ-%d", n)
			}
			name = marquee(name, 11, m.now()) + " ◂ " + sel + " ▸"
		}
		if i == m.cursor {
			name = marquee(name, 20, m.now())
		} else {
			name = padCells(name, 20)
		}
		if i == m.cursor {
			name = m.theme.Primary.Render(name)
		} else if r.Group == sim.GroupPartners {
			name = m.theme.Dim.Render(name)
		}
		d := targetDist(r.DistM)
		lines = append(lines, "  "+cur+name+" "+targetGlyph(r)+" "+strings.Repeat(" ", max(0, 9-len(d)))+m.theme.Dim.Render(d))
	}
	if len(lines) == 0 {
		lines = []string{"  " + m.theme.Dim.Render("no targets")}
		if len(m.find) > 0 {
			lines = []string{"  " + m.theme.Dim.Render(fmt.Sprintf("(no target matches %q)", string(m.find)))}
		}
	}
	if len(lines) > targetMenuBodyLines {
		top := curLine - targetMenuBodyLines/2
		top = max(0, min(top, len(lines)-targetMenuBodyLines))
		lines = lines[top : top+targetMenuBodyLines]
	}
	footer := "[/] find [p] point [enter] target" // t still targets; / and p are the ones to tell (Jason 2026-12-14/15); ↑/↓ need no telling and do not fit
	r, ok := m.Row()
	title := "TARGET"
	if m.finding {
		title += "  find: " + string(m.find) + "▏"
	}
	switch {
	case m.renaming:
		footer = "name: " + string(m.input) + "▏"
	case m.pointing:
		footer = "point: " + string(m.point) + "▏"
	case m.finding:
		footer = "[↑/↓] [enter] target  [esc] clear"
	case ok && r.Own && r.Group == sim.GroupSites && pickable(r):
		footer = "[←/→] [+/-] LZ [r] rename [d] delete" // one line, Jason 2026-11-11: esc still closes
	case ok && r.Own && r.Group == sim.GroupSites && !r.Wreck && !r.Point:
		footer = "[+/-] LZ [r] rename [d] delete"
	case ok && r.Own && r.Group == sim.GroupSites:
		footer = "[r] rename [d] delete [esc] close"
	case ok && pickable(r):
		footer = "[↑/↓] pick [←/→] LZ [enter] target"
	case ok && (r.Ports > 0 || r.IsPort):
		footer = "[→/←] ports [/] find [p] point"
	}
	body := append([]string{""}, lines...)
	body = append(body, "", "  "+m.theme.Footer.Render(footer))
	return strings.Join(formBox(m.theme, "  "+m.theme.Title.Render(title), body, CardW), "\n")
}
