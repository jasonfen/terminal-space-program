package screens

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// navball_panel.go — the framed, KSP-style navball overlay for the
// orbit view. v0.9.6-polish moved the navball out of the HUD column
// into a rounded-border panel composited bottom-right over the
// canvas; the redesign drops the redundant "NAVBALL" label, adds a
// top [MODE]/RCS toggle row, and stacks the eight SAS controls
// (prograde/retrograde, normal±, radial±, target±) as a vertical
// glyph column down the left, mirroring KSP's SAS icon stack.
//
// The panel is opaque (it occludes the map slice behind it). Click
// dispatch is wired app-side (see HitNavballControl /
// dispatchNavballControl).

// NavballControlID identifies a clickable region in the navball
// panel. The zero value navballControlNone means "no hit".
type NavballControlID int

const (
	navballControlNone NavballControlID = iota
	NavballControlMode                  // cycle NavMode (surface / orbit / target / port)
	NavballControlSAS                   // toggle InstantSAS (MANUAL slew <-> AUTO instant)
	NavballControlPrograde
	NavballControlRetrograde
	NavballControlNormalPlus
	NavballControlNormalMinus
	NavballControlRadialOut
	NavballControlRadialIn
	NavballControlRCS         // toggle EngineMain <-> EngineRCS
	NavballControlTargetPlus  // hold toward target (BurnTarget)
	NavballControlTargetMinus // hold away from target (BurnAntiTarget)
)

// navballControlBox is the absolute screen-cell rectangle of one
// clickable control, recorded each render so the app's mouse handler
// can map a click back to an intent. Rows/cols are inclusive-start,
// exclusive-end, in final-frame screen coordinates.
type navballControlBox struct {
	id               NavballControlID
	colStart, colEnd int
	row              int
}

// navball panel geometry (KSP-style). A compact top toggle row
// ([MODE] + RCS), then a disk with a vertical stack of eight SAS buttons
// hugging the far left. The disk is shorter than the button stack at the
// Design Size, so it is centred vertically. The disk and panel scale with
// canvas height (navballGeometry, ADR 0051 W5); the constants below are
// the Design Size values and the parts that never scale.
const (
	// Design Size disk (140x40, canvas 37 rows). Doubled from the original
	// 12x6: the small disk made markers hard to read and the 1-cell glyph
	// buttons hard to click. Cells are about 2:1, so cols = 2 x rows keeps
	// the disk round.
	navballBaseDiskRows = 12
	navballBaseDiskCols = 2 * navballBaseDiskRows
	// navballMaxDiskRows: at 10 degrees a row the rim of an 18 row disk is
	// 90 degrees from the nose; a bigger disk would show more than a
	// hemisphere (ground ring on the pad, markers vanishing inside the rim).
	navballMaxDiskRows  = 18
	navballLabelW       = 3                     // label field, e.g. "PRO" / "T- "
	navballBtnW         = 1 + 1 + navballLabelW // glyph + sep + label = 5
	navballBtnRows      = 2                     // each SAS button is at least 2 rows tall
	navballGlyphColW    = navballBtnW + 1       // + 1 gutter to the disk = 6
	navballBaseBodyRows = 8 * navballBtnRows    // 8 buttons x 2 rows = 16
	// Rows of body the panel keeps beyond the disk: at the Design Size the
	// 16-row button stack around a 12-row disk.
	navballBodyExtra = navballBaseBodyRows - navballBaseDiskRows // 4
	// Border (2) + toggle row (1).
	navballChromeRows = 3
)

// navballGeom is the navball panel's size at one canvas height.
type navballGeom struct {
	diskCols, diskRows int
	bodyRows           int // rows below the toggle row, inside the border
	innerW             int
	panelW, panelH     int // outer size, border included
	diskRegionW        int
	diskTopPad         int
}

// navballFullRightStackRows is the height NAVIGATION + TARGET occupy at
// their maximum line counts (the Full Empty readings setting, both boxes
// drawn with every row), borders included, stacked from canvas row 0 with
// chipGap between them. The navball is budgeted against this and not the
// live boxes, so pressing t or changing Empty readings never resizes it.
func navballFullRightStackRows() int {
	return (navigationBoxMaxLines + 2) + chipGap + (targetBoxMaxLines + 2)
}

// navballMaxPanelRows is the tallest panel that still sits below the full
// right stack. canvasRows is canvas rows, not terminal rows. The panel is
// lifted one row off the bottom (the "view:" label row, see
// composeNavballOverlay).
func navballMaxPanelRows(canvasRows int) int {
	return canvasRows - 1 - navballFullRightStackRows()
}

// bayMinWrapWidth is the narrowest the notice bay may be squeezed to: the
// content width of a bottom-left box (the tier's outer width less its
// 2-cell border), so a notice keeps at least the room MISSION's wrapped
// rows get. Derived from tierBottomLeftWidth, not a separate number.
const bayMinWrapWidth = tierBottomLeftWidth - 2

// navballMaxPanelCols is the widest panel that still leaves the bay
// bayMinWrapWidth cells between the bottom-left tier's right edge and the
// panel (composeChips: wrapWidth = navballLeft - bayLeftBound - 2, with
// bayLeftBound = tierBottomLeftWidth). cCols is canvas columns, not
// terminal columns.
func navballMaxPanelCols(cCols int) int {
	return cCols - tierBottomLeftWidth - 2 - bayMinWrapWidth
}

// navballGeometry sizes the panel for a canvas cCols wide and canvasRows
// tall. Unchanged (24x12 disk, 34x19 panel) at the Design Size; grows by
// heightScaledCells above it, capped so the panel never reaches the rows
// NAVIGATION and TARGET can occupy and never squeezes the notice bay
// below bayMinWrapWidth.
func navballGeometry(cCols, canvasRows int) navballGeom {
	return navballGeometryCapped(canvasRows, navballMaxPanelRows(canvasRows), navballMaxPanelCols(cCols))
}

// navballGeometryCapped is navballGeometry with the panel height and
// width caps passed in, so tests can drive them at sizes the real ones
// never bind at.
func navballGeometryCapped(canvasRows, maxPanelRows, maxPanelCols int) navballGeom {
	rows := heightScaledCells(navballBaseDiskRows, canvasRows)
	if maxDisk := maxPanelRows - navballChromeRows - navballBodyExtra; rows > maxDisk {
		rows = maxDisk
	}
	// panelW = glyph column + disk + 2 (disk padding) + 2 (border).
	if maxDisk := (maxPanelCols - navballGlyphColW - 4) / 2; rows > maxDisk {
		rows = maxDisk
	}
	if rows > navballMaxDiskRows {
		rows = navballMaxDiskRows
	}
	if rows < navballBaseDiskRows {
		rows = navballBaseDiskRows // never below the Design Size disk
	}
	g := navballGeom{diskRows: rows, diskCols: 2 * rows}
	g.bodyRows = rows + navballBodyExtra
	g.innerW = navballGlyphColW + g.diskCols + 2
	g.panelW = g.innerW + 2
	g.panelH = navballChromeRows + g.bodyRows
	g.diskRegionW = g.innerW - navballGlyphColW
	g.diskTopPad = (g.bodyRows - g.diskRows) / 2
	return g
}

// buttonRow reports which SAS button owns body row j, and whether j is the
// button's first row (where its face is drawn). The eight buttons share
// the body rows evenly, so a taller panel keeps one continuous column with
// every row clickable. At the Design Size (16 rows) each button is exactly
// 2 rows, as before.
func (g navballGeom) buttonRow(j int) (button int, first bool) {
	n := len(navballAxisRow)
	button = j * n / g.bodyRows
	first = j == 0 || (j-1)*n/g.bodyRows != button
	return button, first
}

// axisButton is one vertical SAS button: a marker glyph + a short
// text label. The glyph mirrors the on-ball marker (KSP convention)
// in that marker's colour so the column reads as the same icon
// family as the disk; the label makes it legible, since a lone
// glyph can't be enlarged in a fixed-cell terminal.
type axisButton struct {
	id    NavballControlID
	glyph rune
	label string
	color render.Color
}

// navballAxisRow is the fixed top→bottom ordering of the SAS button
// column. Eight buttons: prograde / retrograde, normal ±, radial ±,
// target ±. Glyphs + colours come from the shared sim/render
// constants so the buttons and the disk markers can't drift apart.
var navballAxisRow = []axisButton{
	{NavballControlPrograde, sim.NavballGlyphPrograde, "PRO", render.ColorNavballMarkerPrograde},
	{NavballControlRetrograde, sim.NavballGlyphRetrograde, "RET", render.ColorNavballMarkerPrograde},
	{NavballControlNormalPlus, sim.NavballGlyphNormalPlus, "N+", render.ColorNavballMarkerNormal},
	{NavballControlNormalMinus, sim.NavballGlyphNormalMinus, "N-", render.ColorNavballMarkerNormal},
	{NavballControlRadialOut, sim.NavballGlyphRadialOut, "R+", render.ColorNavballMarkerRadial},
	{NavballControlRadialIn, sim.NavballGlyphRadialIn, "R-", render.ColorNavballMarkerRadial},
	{NavballControlTargetPlus, sim.NavballGlyphTarget, "T+", render.ColorNavballMarkerTarget},
	{NavballControlTargetMinus, sim.NavballGlyphAntiTarget, "T-", render.ColorNavballMarkerTarget},
}

func navModeLabel(m sim.NavMode) string { return m.Tag() }

// sasTagLabel is the manual-flight attitude-model tag shown between
// [MODE] and RCS. MAN = rate-limited slew (v0.10.0 default,
// instantSAS=false); AUT = legacy instantaneous snap. Kept to 3
// glyphs so the bracketed tag matches the [TGT]/[SURF] visual weight.
// v0.10.0+.
func sasTagLabel(instantSAS bool) string {
	if instantSAS {
		return "AUT"
	}
	return "MAN"
}

// buildNavballPanel renders the framed panel string and returns it
// together with the control layout relative to the panel's own
// top-left (0,0). The caller offsets these by the panel's screen
// position to get absolute hit boxes.
//
// disk is the already-rendered NavballString (navballDiskCols ×
// g.diskRows). mode drives the [MODE] button label; rcsActive
// colours the RCS toggle (Warning when on, Dim when off). noseLine is the
// measured nose line (navballReadoutLabel, "" for none), drawn in the disk
// region of the first button's face row, beside "⊕ PRO" (G8 Q3).
//
// Every assembled line is exactly g.innerW cells wide so the
// caller's splitStyledCells / overlayStyledBlock splice stays
// aligned (the historical right-border-drop invariant).
func (v *OrbitView) buildNavballPanel(g navballGeom, disk string, mode sim.NavMode, instantSAS, rcsActive bool, noseLine string, hdg float64, hdgOK bool) (string, []navballControlBox) {
	pad := func(s string, w int) string {
		n := lipgloss.Width(s)
		if n >= w {
			return s
		}
		return s + strings.Repeat(" ", w-n)
	}
	center := func(s string, w int) string {
		n := lipgloss.Width(s)
		if n >= w {
			return s
		}
		left := (w - n) / 2
		return strings.Repeat(" ", left) + s + strings.Repeat(" ", w-n-left)
	}

	var boxes []navballControlBox
	btnStyle := lipgloss.NewStyle().Foreground(v.theme.Primary.GetForeground())

	// Inner row 0 (panel row 1): [MODE] left, [SAS] centred, RCS
	// right. [MODE] cycles NavMode; [SAS] toggles the manual-flight
	// attitude model (MAN slew / AUT instant — World.InstantSAS);
	// RCS toggles the thruster. The disk speaks for itself, no label.
	modeLabel := "[" + navModeLabel(mode) + "]"
	sasLabel := "[" + sasTagLabel(instantSAS) + "]"
	rcsLabel := "RCS"
	rcsStyle := v.theme.Dim
	if rcsActive {
		rcsStyle = v.theme.Warning
	}
	// MAN (slew) is the v0.10 default → neutral; AUT (instant) is the
	// legacy opt-out → Warning, so the non-default model is never
	// silent (the locked-decision "not silent" requirement).
	sasStyle := btnStyle
	if instantSAS {
		sasStyle = v.theme.Warning
	}

	mw := lipgloss.Width(modeLabel)
	sw := lipgloss.Width(sasLabel)
	rw := lipgloss.Width(rcsLabel)
	// modeLabel hugs inner col 0; rcsLabel ends flush at innerW;
	// sasLabel sits centred between, clamped off both neighbours so
	// the three never collide on a wide [ORBIT] mode label.
	rcsStart := g.innerW - rw
	sasStart := (g.innerW - sw) / 2
	if sasStart < mw+1 {
		sasStart = mw + 1
	}
	if sasStart+sw > rcsStart-1 {
		sasStart = rcsStart - 1 - sw
	}
	gap1 := sasStart - mw
	gap2 := rcsStart - (sasStart + sw)
	if gap1 < 1 {
		gap1 = 1
	}
	if gap2 < 1 {
		gap2 = 1
	}
	boxes = append(boxes,
		navballControlBox{
			id:       NavballControlMode,
			colStart: 1, // +1 left border; mode starts at inner col 0
			colEnd:   1 + mw,
			row:      1, // +1 top border; toggle is panel row 1
		},
		navballControlBox{
			id:       NavballControlSAS,
			colStart: 1 + sasStart,
			colEnd:   1 + sasStart + sw,
			row:      1,
		},
		navballControlBox{
			id:       NavballControlRCS,
			colStart: 1 + rcsStart,
			colEnd:   1 + rcsStart + rw,
			row:      1,
		},
	)
	toggleLine := pad(btnStyle.Render(modeLabel)+
		strings.Repeat(" ", gap1)+sasStyle.Render(sasLabel)+
		strings.Repeat(" ", gap2)+rcsStyle.Render(rcsLabel), g.innerW)
	lines := []string{toggleLine}

	// Body: navballBodyRows rows. Left column = a stack of SAS
	// buttons, each navballBtnRows tall (a big click target) showing
	// "<glyph> <LABEL>"; then a 1-cell gutter; then the disk region.
	// The disk is centred vertically within the taller button stack;
	// off-disk body rows still carry their button so the column is
	// continuous. The button face is drawn on the first row of each
	// pair, the rest blank — but every row of the pair gets a hit
	// box (same id) so the whole 2-row block is clickable.
	diskLines := strings.Split(disk, "\n")
	var strip []string
	if hdgOK {
		t, l := headingStrip(g.diskRegionW, hdg)
		strip = []string{t, l}
	}
	for j := 0; j < g.bodyRows; j++ {
		bi, first := g.buttonRow(j)
		b := navballAxisRow[bi]
		face := strings.Repeat(" ", navballBtnW)
		if first { // top row of the button carries the face
			label := b.label
			if len(label) < navballLabelW {
				label += strings.Repeat(" ", navballLabelW-len(label))
			}
			face = lipgloss.NewStyle().Foreground(lipgloss.Color(string(b.color))).Render(string(b.glyph)) +
				" " + btnStyle.Render(label) // 1 + 1 + navballLabelW = navballBtnW
		}
		region := strings.Repeat(" ", g.diskRegionW)
		if j == 0 && noseLine != "" {
			region = center(noseLine, g.diskRegionW)
		}
		if di := j - g.diskTopPad; di >= 0 && di < g.diskRows && di < len(diskLines) {
			region = center(diskLines[di], g.diskRegionW)
		}
		// The heading strip sits in the two blank rows under the disk.
		if strip != nil {
			if si := j - (g.diskTopPad + g.diskRows); si == 0 || si == 1 {
				region = strip[si]
			}
		}
		lines = append(lines, face+" "+region) // btnW + gutter + regionW = innerW
		boxes = append(boxes, navballControlBox{
			id:       b.id,
			colStart: 1,               // +1 left border; face at inner col 0
			colEnd:   1 + navballBtnW, // full button width is clickable
			row:      j + 2,           // +1 top border, +1 toggle row
		})
	}

	content := strings.Join(lines, "\n")
	panel := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(v.theme.Primary.GetForeground()).
		Render(content)
	return panel, boxes
}

// headingStrip draws the two-row compass scale under the disk, w cells wide
// with the nose heading hdg under the "▼" at column w/2 (the ball's centre
// column). 5 degrees per cell (2 cells per 10 degrees, the ball's own scale
// at its centre); ticks every 10 degrees, labels every 30, a label that
// would be cut at an edge is dropped. Rounding: the scale shifts by
// floor(hdg/5 + 0.5) whole cells, so a heading exactly between two cells
// always lands on the higher one (stable, no flicker at 2.5 degrees).
func headingStrip(w int, hdg float64) (ticks, labels string) {
	const cells = 72 // 360 / 5
	mod := func(a int) int { return ((a % cells) + cells) % cells }
	shift := mod(int(math.Floor(hdg/5 + 0.5)))
	c := w / 2
	grid := lipgloss.NewStyle().Foreground(lipgloss.Color(string(render.ColorNavballGrid)))
	tk := make([]string, w)
	lb := make([]string, w)
	for x := range tk {
		tk[x], lb[x] = " ", " "
		if mod(x-c+shift)%2 == 0 {
			tk[x] = grid.Render("╵")
		}
	}
	tk[c] = lipgloss.NewStyle().Foreground(lipgloss.Color(string(render.ColorNavballCentreRung))).Render("▼")
	names := [12]string{"N", "030", "060", "E", "120", "150", "S", "210", "240", "W", "300", "330"}
	for k, n := range names {
		off := mod(6*k - shift)
		if off >= cells/2 {
			off -= cells
		}
		start := c + off - len(n)/2
		if start < 0 || start+len(n) > w {
			continue
		}
		for i, r := range n {
			lb[start+i] = grid.Render(string(r))
		}
	}
	return strings.Join(tk, ""), strings.Join(lb, "")
}

// splitStyledCells splits an ANSI-styled line into exactly one
// self-contained string per visible terminal cell, so len(result)
// always equals the line's display width and a cell-boundary splice
// stays aligned. It tracks the active SGR run rather than assuming a
// fixed escape/rune layout: the canvas emits one rune per styled run
// (`CSI…m<rune>CSI0m`) while lipgloss emits whole multi-rune runs
// (`CSI…m<rune><rune>…CSI0m`, e.g. a border edge or "NAVBALL").
// Both collapse to the same per-rune cell here — `activeSGR + rune
// (+ reset if styled)`. An earlier layout-based parser mis-handled
// multi-rune runs (a stray zero-width reset cell per run), inflating
// the count and shoving right-edge cells off the splice — the
// missing panel border bug.
//
// It works on the line's bytes and hands back pieces of the line itself where
// it can (a plain cell always; a styled cell when the line already holds it as
// `set, rune, reset`, which is how the canvas writes a cell whose colours
// differ from its neighbours'). The HUD splices about 60 canvas rows a frame,
// and building each cell from runes cost 23 microseconds a row when every cell
// has its own colours (#1118).
func splitStyledCells(s string) []string {
	const sgrReset = "\x1b[m"
	cells := make([]string, 0, min(len(s), 160)) // a line is rarely wider
	// active is the SGR in force. While it is one unbroken piece of s it is
	// s[activeAt:activeEnd]; activeEnd is -1 once it had to be joined up.
	active, activeAt, activeEnd := "", 0, -1
	// last is the cell built for the rune s[lastAt:lastEnd] under the SGR still
	// in force: a run of one rune in one style (a filled row) is one string.
	last, lastAt, lastEnd := "", -1, 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			lastAt = -1
			// One CSI sequence: ESC, '[', parameters, a final byte @ to ~.
			j := i + 1
			if j < len(s) && s[j] == '[' {
				j++
			}
			params, isReset := j, false
			for j < len(s) {
				c := s[j]
				j++
				if c >= '@' && c <= '~' {
					isReset = c == 'm' && (j-1 == params || s[params:j-1] == "0")
					break
				}
			}
			switch {
			case isReset:
				active, activeEnd = "", -1
			case active == "":
				active, activeAt, activeEnd = s[i:j], i, j
			case activeEnd == i:
				active, activeEnd = s[activeAt:j], j // stacked styles, side by side
			default:
				active, activeEnd = active+s[i:j], -1
			}
			i = j
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		cell := s[i : i+size]
		if r == utf8.RuneError && size == 1 {
			cell = string(utf8.RuneError) // a stray byte: one cell, as []rune made it
		}
		switch {
		case active == "":
		case activeEnd == i && r != utf8.RuneError && strings.HasPrefix(s[i+size:], sgrReset):
			cell = s[activeAt : i+size+len(sgrReset)]
		case lastAt >= 0 && s[lastAt:lastEnd] == s[i:i+size]:
			cell = last
		default:
			cell = active + cell + sgrReset
			last, lastAt, lastEnd = cell, i, i+size
		}
		cells = append(cells, cell)
		i += size
	}
	return cells
}

// overlayStyledBlock splices block over base, placing the block's
// top-left at (atRow, atCol) in cell coordinates. base lines are
// assumed to be exactly baseCols cells wide (the canvas pads them).
// Both base and block may carry ANSI styling; the splice is
// cell-aware so styling on either side stays intact. Rows/cols that
// fall outside base are clipped.
func overlayStyledBlock(base []string, block string, atRow, atCol, baseCols int) []string {
	out := make([]string, len(base))
	copy(out, base)
	for r, bl := range strings.Split(block, "\n") {
		ri := atRow + r
		if ri < 0 || ri >= len(out) {
			continue
		}
		baseCells := splitStyledCells(out[ri])
		for len(baseCells) < baseCols {
			baseCells = append(baseCells, " ")
		}
		blockCells := splitStyledCells(bl)
		var b strings.Builder
		for c := 0; c < len(baseCells); c++ {
			oc := c - atCol
			if oc >= 0 && oc < len(blockCells) {
				b.WriteString(blockCells[oc])
			} else {
				b.WriteString(baseCells[c])
			}
		}
		out[ri] = b.String()
	}
	return out
}

// navballPanelMarkers is a thin pass-through kept here so the panel's
// data dependency on sim is colocated with its rendering. It exists
// to make the Render() call site read as panel-scoped.
func navballPanelDisk(g navballGeom, w *sim.World, subLat, subLon float64, look widgets.Look, rungFrame bool) string {
	markers := w.NavballMarkers()
	for i := range markers {
		markers[i].RungFrame = rungFrame // the held marker's blink phase
	}
	return render.NavballStringBlocks(g.diskCols, g.diskRows, subLat, subLon, markers, widgets.SolidBlock(look))
}

// navballDiskQuantDeg buckets a marker's position in the ball memo: one dot
// on the ball is 2.5 degrees (10 degrees a 4-dot row), so 0.05 degrees is a
// fiftieth of a dot.
const navballDiskQuantDeg = 0.05

// navballDiskMemo is the last ball drawn and what it was drawn from.
type navballDiskMemo struct {
	key  string
	disk string
}

// cachedNavballPanelDisk is navballPanelDisk behind a one-slot memo: the ball
// is redrawn only when the (already dead-banded) sub-observer, a marker, the
// look or the blink phase changes. With a steady attitude that is no frame.
func (v *OrbitView) cachedNavballPanelDisk(g navballGeom, w *sim.World, subLat, subLon float64, look widgets.Look, rungFrame bool) string {
	markers := w.NavballMarkers()
	for i := range markers {
		markers[i].RungFrame = rungFrame
	}
	if key := navballDiskKey(g, subLat, subLon, look, rungFrame, markers); v.navDisk.key != key || v.navDisk.disk == "" {
		v.navDisk = navballDiskMemo{key: key, disk: render.NavballStringBlocks(g.diskCols, g.diskRows, subLat, subLon, markers, widgets.SolidBlock(look))}
		v.navDiskComputes++
	}
	return v.navDisk.disk
}

// navballDiskKey names everything NavballStringBlocks reads: the ball size,
// the sub-observer, the look, the blink phase and each marker's position
// (bucketed), glyph, colour and held flag.
func navballDiskKey(g navballGeom, subLat, subLon float64, look widgets.Look, rungFrame bool, markers []render.NavballMarker) string {
	b := make([]byte, 0, 64+24*len(markers))
	b = strconv.AppendInt(b, int64(g.diskCols), 10)
	b = append(b, 'x')
	b = strconv.AppendInt(b, int64(g.diskRows), 10)
	b = append(b, '|')
	b = strconv.AppendUint(b, math.Float64bits(subLat), 16)
	b = append(b, '|')
	b = strconv.AppendUint(b, math.Float64bits(subLon), 16)
	b = append(b, '|')
	b = strconv.AppendInt(b, int64(look), 10)
	if rungFrame {
		b = append(b, 'r')
	}
	for i := range markers {
		m := &markers[i]
		b = append(b, '|')
		latQ := int64(math.Round(m.LatDeg / navballDiskQuantDeg))
		lonQ := int64(math.Round(m.LonDeg / navballDiskQuantDeg))
		half := int64(180 / navballDiskQuantDeg)
		if latQ >= half/2 || latQ <= -half/2 {
			lonQ = 0 // a pole is one point: its longitude is rounding noise
		} else if lonQ == -half {
			lonQ = half // -180 and 180 are one meridian
		}
		b = strconv.AppendInt(b, latQ, 10)
		b = append(b, '/')
		b = strconv.AppendInt(b, lonQ, 10)
		b = append(b, '/')
		b = strconv.AppendInt(b, int64(m.Glyph), 10)
		b = append(b, '/')
		b = append(b, m.Color...)
		if m.Held {
			b = append(b, 'h')
		}
	}
	return string(b)
}

// navballReadoutLabel is the measured nose line shown beside "⊕ PRO"
// (G8 Q3, #507): the slewed nose's elevation above the local horizon and
// its compass bearing, "pitch +62°  hdg 088°". It reads the raw nose, not
// the ball's sticky dead-band, so it updates as the nose moves. Distinct
// from GUIDANCE's heading:, which is the commanded bearing. "" when the
// nose has no defined reading.
//
// In PORT (ADR 0055 decision 3) the surface reading names nothing the pilot
// is doing, so the row reads the nose's lean across the port face instead,
// "pitch +5°  yaw -2°": above / below and right / left of parallel to the
// target's port axis, the pair ProximityState derives for the Centerline
// view too.
func navballReadoutLabel(w *sim.World) string {
	if w.NavMode == sim.NavPort && w.TargetHasPort() {
		if st, ok := w.ProximityState(); ok && st.HasPort {
			return fmt.Sprintf("pitch %+d°  yaw %+d°", int(math.Round(st.MisalignUpDeg)), int(math.Round(st.MisalignRightDeg)))
		}
	}
	pitch, hdg, ok := w.NavballNoseReading()
	if !ok {
		return ""
	}
	return fmt.Sprintf("pitch %+d°  hdg %s", int(math.Round(pitch)), readout.Heading(hdg))
}

// navballNoseLine is navballReadoutLabel with the pitch term in the Alert
// colour when the nose is outside the contact tolerance (sim.NoseOutsideContactTol,
// inside 100 m). Colour only: the row has no room for words. Not in the PORT
// reading, whose pitch is the lean across the port face.
func (v *OrbitView) navballNoseLine(w *sim.World) string {
	line := navballReadoutLabel(w)
	c := w.ActiveCraft()
	i := strings.Index(line, "  hdg")
	if c == nil || i < 0 || !sim.NoseOutsideContactTol(c) {
		return line
	}
	return v.theme.Alert.Render(line[:i]) + line[i:]
}
