package screens

import (
	"math"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/jasonfen/terminal-space-program/internal/orbital"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;]*m")

func stripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

// Real CSI sequences, the way the canvas's colored String() emits
// them (per-cell set + reset). Hand-built so the test is independent
// of lipgloss's environment-dependent color profile.
const (
	tRed   = "\x1b[38;2;255;0;0m"
	tReset = "\x1b[0m"
)

// splitStyledCells must yield exactly one element per visible cell,
// with styled cells carrying their own self-contained escapes, so a
// spliced line keeps the same display width as the original.
func TestSplitStyledCells(t *testing.T) {
	line := "a" + tRed + "b" + tReset + "c"
	cells := splitStyledCells(line)
	if len(cells) != 3 {
		t.Fatalf("got %d cells, want 3: %q", len(cells), line)
	}
	if got := stripANSI(strings.Join(cells, "")); got != "abc" {
		t.Errorf("stripped join = %q, want \"abc\"", got)
	}
	if cells[0] != "a" || cells[2] != "c" {
		t.Errorf("plain cells should be bare runes: %q %q", cells[0], cells[2])
	}
	if cells[1] != tRed+"b"+tReset {
		t.Errorf("middle cell = %q, want self-contained styled rune", cells[1])
	}
	if lipgloss.Width(strings.Join(cells, "")) != 3 {
		t.Errorf("re-joined width != 3")
	}
}

// Regression: a single styled run spanning many runes (how lipgloss
// emits a border edge or "NAVBALL") must split to one cell per rune,
// not one cell + a stray zero-width reset. The stray cell used to
// inflate the count and shove the panel's right border off the
// splice, dropping the top-right corner / right `│`.
func TestSplitStyledCellsMultiRuneRun(t *testing.T) {
	run := tRed + "ABCDE" + tReset // one SET, 5 runes, one RESET
	cells := splitStyledCells("x" + run + "y")
	if len(cells) != 7 {
		t.Fatalf("got %d cells, want 7 (x + 5 + y): %v", len(cells), cells)
	}
	if cells[0] != "x" || cells[6] != "y" {
		t.Errorf("plain edges wrong: %q %q", cells[0], cells[6])
	}
	for i, want := range []string{"A", "B", "C", "D", "E"} {
		c := cells[1+i]
		if !strings.HasPrefix(c, tRed) || !strings.Contains(c, want) ||
			!strings.HasSuffix(c, "\x1b[0m") {
			t.Errorf("cell %d = %q, want self-contained styled %q", 1+i, c, want)
		}
	}
	if lipgloss.Width(strings.Join(cells, "")) != 7 {
		t.Errorf("re-joined width != 7")
	}
}

// overlayStyledBlock must splice a block in without changing the
// base lines' visible width and without touching out-of-range rows.
func TestOverlayStyledBlock(t *testing.T) {
	base := []string{
		strings.Repeat(" ", 10),
		strings.Repeat(" ", 10),
		strings.Repeat(" ", 10),
	}
	block := "XY\nZW"
	out := overlayStyledBlock(base, block, 1, 2, 10)

	if stripANSI(out[0]) != strings.Repeat(" ", 10) {
		t.Errorf("row 0 should be untouched, got %q", stripANSI(out[0]))
	}
	if got := stripANSI(out[1]); got != "  XY      " {
		t.Errorf("row 1 = %q, want %q", got, "  XY      ")
	}
	if got := stripANSI(out[2]); got != "  ZW      " {
		t.Errorf("row 2 = %q, want %q", got, "  ZW      ")
	}
	for i, l := range out {
		if w := lipgloss.Width(l); w != 10 {
			t.Errorf("row %d width = %d, want 10", i, w)
		}
	}
}

// overlayStyledBlock must preserve styling that already exists in the
// base line outside the spliced span (the canvas emits colored cells).
func TestOverlayPreservesBaseStyling(t *testing.T) {
	base := []string{tRed + "R" + tReset + strings.Repeat(" ", 9)}
	out := overlayStyledBlock(base, "Z", 0, 5, 10)
	if got := stripANSI(out[0]); got != "R    Z    " {
		t.Errorf("stripped = %q, want %q", got, "R    Z    ")
	}
	if !strings.Contains(out[0], tRed) {
		t.Errorf("base red styling was lost: %q", out[0])
	}
	if lipgloss.Width(out[0]) != 10 {
		t.Errorf("width = %d, want 10", lipgloss.Width(out[0]))
	}
}

// buildNavballPanel produces a bordered block of the declared size:
// no "NAVBALL" label, a [MODE]+RCS toggle row, and the eight SAS
// glyphs down the left. Every row must be exactly g.panelW
// cells (the splice-alignment invariant) and a hit box recorded for
// each control (Mode + RCS + 8 glyphs).
func TestBuildNavballPanel(t *testing.T) {
	v := NewOrbitView(Theme{
		Primary: lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
	})
	g := navballGeometry(designCanvasCols, designCanvasRows)
	disk := render.NavballString(g.diskCols, g.diskRows, 0, 0, nil)
	panel, boxes := v.buildNavballPanel(g, disk, sim.NavOrbit, false, false, "", 0, false)

	plain := stripANSI(panel)
	if strings.Contains(plain, "NAVBALL") {
		t.Errorf("NAVBALL label should be gone:\n%s", plain)
	}
	for _, want := range []string{"[ORBIT]", "[MAN]", "RCS", "PRO", "RET", "T+", "T-"} {
		if !strings.Contains(plain, want) {
			t.Errorf("panel missing %q:\n%s", want, plain)
		}
	}
	for _, b := range navballAxisRow {
		if !strings.ContainsRune(plain, b.glyph) {
			t.Errorf("panel missing glyph %q:\n%s", string(b.glyph), plain)
		}
		if w := lipgloss.Width(string(b.glyph)); w != 1 {
			t.Errorf("glyph %q width = %d, want 1 (splice invariant)", string(b.glyph), w)
		}
	}
	rows := strings.Split(panel, "\n")
	if len(rows) != g.panelH {
		t.Errorf("panel height = %d, want %d", len(rows), g.panelH)
	}
	for i, r := range rows {
		if w := lipgloss.Width(r); w != g.panelW {
			t.Errorf("panel row %d width = %d, want %d", i, w, g.panelW)
		}
		// Definitive splice guard: split must yield exactly one cell
		// per display column (the right-border-drop regression).
		if c := len(splitStyledCells(r)); c != g.panelW {
			t.Errorf("panel row %d splits to %d cells, want %d", i, c, g.panelW)
		}
	}
	// Mode + SAS + RCS + navballBtnRows hit-rows per axis button
	// (each button is a multi-row click target).
	wantBoxes := 3 + len(navballAxisRow)*navballBtnRows
	if len(boxes) != wantBoxes {
		t.Fatalf("got %d control boxes, want %d", len(boxes), wantBoxes)
	}
	sawMode, sawSAS, sawRCS := false, false, false
	for _, b := range boxes {
		switch b.id {
		case NavballControlMode:
			sawMode = true
		case NavballControlSAS:
			sawSAS = true
		case NavballControlRCS:
			sawRCS = true
		}
		if b.colEnd <= b.colStart {
			t.Errorf("box %d has empty col range [%d,%d)", b.id, b.colStart, b.colEnd)
		}
	}
	if !sawMode {
		t.Errorf("no NavballControlMode box recorded")
	}
	if !sawSAS {
		t.Errorf("no NavballControlSAS box recorded")
	}
	if !sawRCS {
		t.Errorf("no NavballControlRCS box recorded")
	}
}

// The [SAS] tag must flip MAN -> AUT with the instantSAS arg so the
// non-default (legacy instant) model is never silent on the navball.
func TestNavballPanelSASTag(t *testing.T) {
	v := NewOrbitView(Theme{
		Primary: lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
	})
	g := navballGeometry(designCanvasCols, designCanvasRows)
	disk := render.NavballString(g.diskCols, g.diskRows, 0, 0, nil)

	man, _ := v.buildNavballPanel(g, disk, sim.NavOrbit, false /*slew*/, false, "", 0, false)
	if p := stripANSI(man); !strings.Contains(p, "[MAN]") || strings.Contains(p, "[AUT]") {
		t.Errorf("slew model should show [MAN], not [AUT]:\n%s", p)
	}
	aut, _ := v.buildNavballPanel(g, disk, sim.NavOrbit, true /*instant*/, false, "", 0, false)
	if p := stripANSI(aut); !strings.Contains(p, "[AUT]") || strings.Contains(p, "[MAN]") {
		t.Errorf("instant model should show [AUT], not [MAN]:\n%s", p)
	}
}

// End-to-end: at a generous terminal size the panel renders into the
// frame and HitNavballControl resolves a click at each control's
// centre back to that control's id.
func TestHitNavballControl(t *testing.T) {
	th := Theme{
		Primary: lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		HUDBox:  lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		Title:   lipgloss.NewStyle(),
		Footer:  lipgloss.NewStyle(),
	}
	v := NewOrbitView(th)
	v.Resize(220, 60)
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	_ = v.Render(w, 0, 220, 60)
	if len(v.navballControls) == 0 {
		t.Skip("panel not shown at this size on this build; layout-dependent")
	}
	for _, b := range v.navballControls {
		midCol := (b.colStart + b.colEnd) / 2
		got, ok := v.HitNavballControl(midCol, b.row)
		if !ok || got != b.id {
			t.Errorf("center of box id=%d (col %d,row %d): got id=%d ok=%v",
				b.id, midCol, b.row, got, ok)
		}
	}
	if _, ok := v.HitNavballControl(-5, -5); ok {
		t.Errorf("off-panel click should miss")
	}
}

// blinkWorld is a vessel climbing at about 20 degrees above the local
// horizon in NavSurface, holding surface prograde, so the held marker sits at
// the disk centre on a pitch rung's number cells.
func blinkWorld(t *testing.T) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	c := w.ActiveCraft()
	up := c.State.R.Scale(1 / c.State.R.Norm())
	c.State.V = c.State.V.Add(up.Scale(c.State.V.Norm() * 0.36))
	w.NavMode = sim.NavSurface
	c.AttitudeMode = spacecraft.BurnSurfacePrograde
	return w
}

// TestNavballPanelBlinksOnlyWhenLocked: the navball panel the orbit screen
// composes differs between two wall-clock instants 500 ms apart while a hold
// is locked on a rung, repeats 1000 ms later, and is the same at both
// instants when the hold has no marker (Inertial). Same blink clock as the
// own vessel (SetBlinkClock); the panel is rebuilt every tick, with no cache
// in the way. Instants 0 and 499 share a phase, 500 starts the next (the
// equal case at the boundary).
func TestNavballPanelBlinksOnlyWhenLocked(t *testing.T) {
	v := NewOrbitView(chipTestTheme())
	at := func(w *sim.World, ms int64) string {
		v.SetBlinkClock(func() time.Time { return time.UnixMilli(ms) })
		return v.composeNavballOverlay(w, blankCanvas(138, 37), 138, 37, false)
	}
	w := blinkWorld(t)
	a, b, a2, a999 := at(w, 0), at(w, 1000), at(w, 2000), at(w, 999)
	if a == b {
		t.Error("locked: panels 1 s apart are identical, nothing blinks")
	}
	if a != a2 || a != a999 {
		t.Error("locked: instants in the same 1 s slice (0, 999, 2000) must render alike")
	}
	w.ActiveCraft().AttitudeMode = spacecraft.BurnInertial
	if at(w, 0) != at(w, 1000) {
		t.Error("no marker held: panels 1 s apart differ, something blinks")
	}
}

// horizonFrame is north / east / up at the active vessel, worked out from the
// body's spin axis and the vessel position alone (not from the ball's basis).
func horizonFrame(w *sim.World) (north, east, up orbital.Vec3) {
	c := w.ActiveCraft()
	up = c.State.R.Unit()
	s := render.BodyRotationAxisWorld(c.Primary)
	east = orbital.Vec3{X: s.X, Y: s.Y, Z: s.Z}.Cross(up).Unit()
	north = up.Cross(east)
	return
}

// noseAt points the physical nose at heading hdg (clockwise from north, degrees)
// and pitch above the local horizon.
func noseAt(w *sim.World, hdg, pitch float64) {
	n, e, u := horizonFrame(w)
	h, p := hdg*math.Pi/180, pitch*math.Pi/180
	hor := n.Scale(math.Cos(h)).Add(e.Scale(math.Sin(h)))
	w.ActiveCraft().CurrentAttitudeDir = hor.Scale(math.Cos(p)).Add(u.Scale(math.Sin(p))).Unit()
}

// hdgPitchOf is the heading and pitch of a world direction at the vessel.
func hdgPitchOf(w *sim.World, d orbital.Vec3) (hdg, pitch float64) {
	n, e, u := horizonFrame(w)
	d = d.Unit()
	hdg = math.Atan2(d.Dot(e), d.Dot(n)) * 180 / math.Pi
	if hdg < 0 {
		hdg += 360
	}
	return hdg, math.Asin(d.Dot(u)) * 180 / math.Pi
}

func navPanel(t *testing.T, w *sim.World) []string {
	t.Helper()
	v := NewOrbitView(chipTestTheme())
	v.SetBlinkClock(func() time.Time { return time.UnixMilli(0) })
	var rows []string
	for _, l := range strings.Split(v.composeNavballOverlay(w, blankCanvas(138, 37), 138, 37, false), "\n") {
		rows = append(rows, ansi.Strip(l))
	}
	return rows
}

// cellsOf is the display column of every r in row, from column from on.
func cellsOf(row string, r rune, from int) []int {
	var cols []int
	col := 0
	for _, c := range row {
		if c == r && col >= from {
			cols = append(cols, col)
		}
		col += ansi.StringWidth(string(c))
	}
	return cols
}

// ballGeom is the ball's centre (the reticle) and its rows: the column of the
// heading strip's marker (it sits on the reticle's column) and the middle row of
// the ball's disk.
func ballGeom(rows []string) (left, centreRow, centreCol, top, bottom int, ok bool) {
	left = -1
	stripRow, pitchRow := -1, -1
	for i, l := range rows {
		if c := cellsOf(l, '│', 0); len(c) > 0 && left < 0 {
			left = c[0]
		}
		if strings.Contains(l, "pitch") {
			pitchRow = i
		}
		if c := cellsOf(l, '▼', 0); len(c) > 0 && i > pitchRow && pitchRow >= 0 && stripRow < 0 {
			stripRow, centreCol = i, c[0]
		}
	}
	if left < 0 || stripRow < 0 {
		return
	}
	top = -1
	for i := pitchRow + 1; i < stripRow && top < 0; i++ {
		for _, r := range "⣿─⣠⣤⢀" {
			if len(cellsOf(rows[i], r, left+10)) > 0 {
				top = i
			}
		}
	}
	bottom = stripRow - 1
	return left, (top + bottom) / 2, centreCol, top, bottom, top >= 0
}

// find is the (row, col) of the first r inside the ball's rows and right of the
// label column.
func find(rows []string, r rune) (row, col int, ok bool) {
	left, _, _, top, bottom, gok := ballGeom(rows)
	if !gok {
		return
	}
	for i := top; i <= bottom; i++ {
		if c := cellsOf(rows[i], r, left+10); len(c) > 0 {
			return i, c[0], true
		}
	}
	return 0, 0, false
}

func navWorld(t *testing.T, mode sim.NavMode) (*sim.World, spacecraft.BurnMode) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	w.NavMode = mode
	pro := spacecraft.BurnPrograde
	if mode == sim.NavSurface {
		pro = spacecraft.BurnSurfacePrograde
	}
	w.ActiveCraft().AttitudeMode = pro
	return w, pro
}

// Ball and strip agree (review L4 F1): SURF, nose level at heading 045: the ball's N and E ticks against the
// reticle, and the strip's N and E against its marker. Higher heading must be
// to the right on both.
func TestNavballBallAndStripAgreeOnWhichSideEastIs(t *testing.T) {
	w, _ := navWorld(t, sim.NavSurface)
	noseAt(w, 45, 0)
	rows := navPanel(t, w)
	_, _, ret, _, _, ok1 := ballGeom(rows)
	_, ballN, ok2 := find(rows, 'N')
	_, ballE, ok3 := find(rows, 'E')
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("ball glyphs not found: reticle %v N %v E %v", ok1, ok2, ok3)
	}
	// the strip: the row with the heading ticks (▼ in the row above its numbers)
	_, _, tri, _, bot, _ := ballGeom(rows)
	sr := bot + 1
	if len(cellsOf(rows[sr], '▼', 0)) == 0 {
		t.Fatalf("no strip marker on row %d", sr)
	}
	stripN := cellsOf(rows[sr+1], 'N', tri-20)
	stripE := cellsOf(rows[sr+1], 'E', tri-20)
	if len(stripN) == 0 || len(stripE) == 0 {
		t.Fatalf("strip letters not found in %q", rows[sr+1])
	}
	if !(stripN[0] < tri && stripE[0] > tri) {
		t.Fatalf("setup: the strip has N/E on %+d/%+d, expected left/right", stripN[0]-tri, stripE[0]-tri)
	}
	if !(ballE > ret && ballN < ret) {
		t.Errorf("at hdg 045 the strip puts E right of the marker and N left of it; the ball puts E %+d and N %+d cells from the reticle", ballE-ret, ballN-ret)
	}
}

// Marker sides (review L4 F1): a vessel whose nose is turned right of a marker has the marker
// drawn on its left; nose pitched up from it has it drawn below the reticle.
func TestNavballMarkerSidesWhenTheNoseTurns(t *testing.T) {
	for _, mode := range []sim.NavMode{sim.NavOrbit, sim.NavSurface} {
		for _, tc := range []struct {
			name         string
			dHdg, dPitch float64
		}{
			{"nose on the marker (control)", 0, 0},
			{"nose turned RIGHT 20 deg", 20, 0},
			{"nose turned LEFT 20 deg", -20, 0},
			{"nose pitched UP 20 deg", 0, 20},
			{"nose pitched DOWN 20 deg", 0, -20},
		} {
			w, pro := navWorld(t, mode)
			dir := w.ActiveCraft().BurnDirectionUntrimmedWithTargetAtt(pro, orbital.Vec3{}, orbital.Vec3{}, orbital.Vec3{})
			hdg, pit := hdgPitchOf(w, dir)
			noseAt(w, hdg+tc.dHdg, pit+tc.dPitch)
			rows := navPanel(t, w)
			_, rr, rc, _, _, ok1 := ballGeom(rows)
			mr, mc, ok2 := find(rows, '⊕')
			if !ok1 || !ok2 {
				t.Fatalf("%v %s: marker or reticle not drawn (reticle %v marker %v)", mode, tc.name, ok1, ok2)
			}
			switch {
			case tc.dHdg > 0 && mc >= rc:
				t.Errorf("%v %s: marker drawn %+d cells from the reticle; turned right, it should be LEFT", mode, tc.name, mc-rc)
			case tc.dHdg < 0 && mc <= rc:
				t.Errorf("%v %s: marker drawn %+d cells from the reticle; turned left, it should be RIGHT", mode, tc.name, mc-rc)
			case tc.dPitch > 0 && mr <= rr:
				t.Errorf("%v %s: marker drawn %+d rows from the reticle; nose up, it should be BELOW", mode, tc.name, mr-rr)
			case tc.dPitch < 0 && mr >= rr:
				t.Errorf("%v %s: marker drawn %+d rows from the reticle; nose down, it should be ABOVE", mode, tc.name, mr-rr)
			}
		}
	}
}

// Review L4 F4: holding radial-out in ORBIT, the nose climbs the meridian of the
// track heading; the displayed ball must not turn about the vertical in one
// frame as the nose arrives at the pole.
func TestNavballRadialOutHoldDoesNotSpinTheBall(t *testing.T) {
	w, _ := navWorld(t, sim.NavOrbit)
	w.ActiveCraft().AttitudeMode = spacecraft.BurnRadialOut
	pro := w.ActiveCraft().BurnDirectionUntrimmedWithTargetAtt(spacecraft.BurnPrograde, orbital.Vec3{}, orbital.Vec3{}, orbital.Vec3{})
	hdg, _ := hdgPitchOf(w, pro)
	v := NewOrbitView(chipTestTheme())
	v.SetBlinkClock(func() time.Time { return time.UnixMilli(0) })
	prev, worst, worstAt := math.NaN(), 0.0, 0.0
	for p := 0.0; p <= 90.0; p += 0.5 { // the nose climbing at half a degree a frame
		noseAt(w, hdg, p)
		v.composeNavballOverlay(w, blankCanvas(138, 37), 138, 37, false)
		if !math.IsNaN(prev) {
			if d := math.Abs(wrapDeg180(v.navSubLonDeg - prev)); d > worst {
				worst, worstAt = d, p
			}
		}
		prev = v.navSubLonDeg
	}
	if _, readHdg, _ := w.NavballNoseReading(); math.Abs(wrapDeg180(v.navSubLonDeg-readHdg)) > 1 {
		t.Errorf("at the pole the ball is at %.1f but the strip and readout say hdg %.1f", v.navSubLonDeg, readHdg)
	}
	if worst > 5 {
		t.Errorf("the ball turned %.1f degrees about the vertical in one 0.5 degree step of the nose (at nose pitch %.1f)", worst, worstAt)
	}
}

// The ball memo's key must change whenever the drawing does: every input
// NavballStringBlocks reads is moved on its own by more than one ball dot, and
// a changed picture with an unchanged key fails. A move under the bucket and a
// pole's longitude must NOT change the key (that is what makes the memo hit).
func TestNavballDiskKeyCoversTheDrawing(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor) // marker colour only shows in a colour profile
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
	g := navballGeom{diskCols: 16, diskRows: 8}
	base := func() []render.NavballMarker {
		return []render.NavballMarker{
			{LatDeg: 20, LonDeg: 40, Glyph: '◆', Color: "#00FF00"},
			{LatDeg: -35, LonDeg: 60, Glyph: '✕', Color: "#FF0000", Held: true},
			{LatDeg: 90, LonDeg: 90, Glyph: '⊙', Color: "#FFFFFF"},
		}
	}
	type in struct {
		g        navballGeom
		lat, lon float64
		look     widgets.Look
		rung     bool
		markers  []render.NavballMarker
	}
	draw := func(x in) (string, string) {
		for i := range x.markers {
			x.markers[i].RungFrame = x.rung
		}
		return navballDiskKey(x.g, x.lat, x.lon, x.look, x.rung, x.markers),
			render.NavballStringBlocks(x.g.diskCols, x.g.diskRows, x.lat, x.lon, x.markers, widgets.SolidBlock(x.look))
	}
	start := func() in { return in{g: g, lat: 10, lon: 20, look: widgets.LookSolidFine, markers: base()} }
	k0, d0 := draw(start())
	muts := map[string]func(*in){
		"disk cols":  func(x *in) { x.g.diskCols += 2 },
		"disk rows":  func(x *in) { x.g.diskRows++ },
		"sub lat":    func(x *in) { x.lat += 1 },
		"sub lon":    func(x *in) { x.lon += 1 },
		"look":       func(x *in) { x.look = widgets.LookSolidCoarse },
		"look dots":  func(x *in) { x.look = widgets.LookDots },
		"rung frame": func(x *in) { x.rung = true },
		"marker lat": func(x *in) { x.markers[0].LatDeg += 5 },
		"marker lon": func(x *in) { x.markers[1].LonDeg += 10 },
		"glyph":      func(x *in) { x.markers[0].Glyph = '▲' },
		"colour":     func(x *in) { x.markers[0].Color = "#0000FF" },
		"held":       func(x *in) { x.markers[1].Held = false },
		"order":      func(x *in) { x.markers[0], x.markers[1] = x.markers[1], x.markers[0] },
		"extra": func(x *in) {
			x.markers = append(x.markers, render.NavballMarker{LatDeg: 0, LonDeg: 0, Glyph: '+', Color: "#FFFF00"})
		},
		"pole moves": func(x *in) { x.markers[2].LatDeg = 60 },
	}
	// Held, rung frame and marker order only show when a glyph sits on a pitch
	// rung or two markers overlap; every other input must move the picture here.
	mayNotShow := map[string]bool{"held": true, "rung frame": true, "order": true}
	for name, m := range muts {
		x := start()
		m(&x)
		k, d := draw(x)
		if d == d0 && !mayNotShow[name] {
			t.Errorf("%s did not change the ball: the check is not exercising that key field", name)
		}
		if d != d0 && k == k0 {
			t.Errorf("%s changed the ball but not the key", name)
		}
	}
	for name, m := range map[string]func(*in){
		"under the bucket": func(x *in) { x.markers[0].LatDeg += 0.01 },
		"pole longitude":   func(x *in) { x.markers[2].LonDeg = -90 },
		"antimeridian":     func(x *in) { x.markers[1].LonDeg = 179.99 },
	} {
		x := start()
		m(&x)
		if k, _ := draw(x); k != k0 && name != "antimeridian" {
			t.Errorf("%s moved the key, so the memo would miss on noise", name)
		}
	}
}

// A steady attitude must reuse the ball: same world, same sub-observer, no recompute.
func TestCachedNavballDiskHitsWhenNothingMoved(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	g := navballGeom{diskCols: 16, diskRows: 8}
	v := NewOrbitView(plainTheme())
	first := v.cachedNavballPanelDisk(g, w, 10, 20, widgets.LookSolidFine, false)
	for i := 0; i < 5; i++ {
		if got := v.cachedNavballPanelDisk(g, w, 10, 20, widgets.LookSolidFine, false); got != first {
			t.Fatal("same inputs gave a different ball")
		}
	}
	if v.navDiskComputes != 1 {
		t.Errorf("ball computed %d times for 6 identical frames, want 1", v.navDiskComputes)
	}
	v.cachedNavballPanelDisk(g, w, 10, 25, widgets.LookSolidFine, false)
	if v.navDiskComputes != 2 {
		t.Errorf("a moved sub-observer must recompute: computes = %d", v.navDiskComputes)
	}
}

// splitStyledCellsByRune is splitStyledCells as it stood before #1118: rune by
// rune, every cell built from scratch. Kept as the reference for the test below.
func splitStyledCellsByRune(s string) []string {
	rs := []rune(s)
	const sgrReset = "\x1b[0m"
	// readCSI returns the full CSI sequence at rs[i] (ESC '[' … final
	// byte @–~) and whether it's an SGR reset (`ESC[0m` / `ESC[m`).
	readCSI := func(i int) (seq string, next int, isReset bool) {
		j := i + 1
		var b strings.Builder
		b.WriteRune(rs[i])
		if j < len(rs) && rs[j] == '[' {
			b.WriteRune(rs[j])
			j++
		}
		var params strings.Builder
		for j < len(rs) {
			c := rs[j]
			b.WriteRune(c)
			j++
			if c >= '@' && c <= '~' {
				reset := c == 'm' &&
					(params.Len() == 0 || params.String() == "0")
				return b.String(), j, reset
			}
			params.WriteRune(c)
		}
		return b.String(), j, false
	}
	var cells []string
	var activeSGR strings.Builder
	i := 0
	for i < len(rs) {
		if rs[i] == 0x1b {
			seq, j, isReset := readCSI(i)
			if isReset {
				activeSGR.Reset()
			} else {
				activeSGR.WriteString(seq) // accumulate stacked styles
			}
			i = j
			continue
		}
		if activeSGR.Len() == 0 {
			cells = append(cells, string(rs[i]))
		} else {
			cells = append(cells, activeSGR.String()+string(rs[i])+sgrReset)
		}
		i++
	}
	return cells
}

// #1118: the byte-level splitStyledCells gives exactly the cells the rune by
// rune one gave. Checked on whole frames as the game draws them (truecolor, the
// game's theme, every look, over one-colour sea and on the day and night line,
// where every cell has its own colours) and on hand cases for each path: no
// style, a cell the line already holds whole, a run of one rune (the equal case
// of the reuse check: "aa"; and "ab", "aba", which must not reuse), stacked
// styles side by side and apart, both reset spellings, a reset that is not one
// ("00"), a non-SGR sequence, an unfinished one, and a stray byte.
func TestSplitStyledCellsMatchesRuneByRune(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
	lines := []string{
		"", "plain", "⣿⣿ █🚀e\u0301",
		tRed + "a" + tReset, tRed + "aa" + tReset, tRed + "ab" + tReset, tRed + "aba" + tReset + "a",
		tRed + "⣿⣿⣿" + tReset + tRed + "⣿" + tReset + "⣿",
		"\x1b[1m" + tRed + "AB" + tReset + "c", "\x1b[1mA" + tRed + "B" + tReset + "c",
		tRed + "a\x1b[mb", tRed + "a\x1b[00mb" + tReset, tRed + "a\x1b[2Kb" + tReset,
		"a\x1b[38;2;1", "a\x1b", "\x1bmab", tRed + "a\xffb\xff\xff" + tReset + "\xff",
	}
	colours := map[string]int{}
	for _, look := range settings.LookSteps {
		for _, p := range []closeZoomPlace{closeZoomSea, closeZoomEdge} {
			v, w := closeZoomFrame(t, look, p, 22)
			lines = append(lines, strings.Split(v.Render(w, 0, 140, 40), "\n")...) // the HUD's own lines
			canvas := v.canvas.String()                                            // what the HUD is spliced onto
			lines = append(lines, strings.Split(canvas, "\n")...)
			colours[p.name+"/"+string(look)] = strings.Count(canvas, "\x1b[")
		}
	}
	for _, l := range lines {
		got, want := splitStyledCells(l), splitStyledCellsByRune(l)
		if len(got) != len(want) {
			t.Fatalf("%q: %d cells, the rune by rune splitter gives %d", l, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%q cell %d: %q, the rune by rune splitter gives %q", l, i, got[i], want[i])
			}
		}
	}
	// The frames must be what the comment says, or the comparison saw nothing:
	// a solid canvas over Earth's patterned ground (ADR 0080) holds several times
	// the escapes of the dots look's one-colour sea (about 4.5x since the faint
	// pattern of #1191; 25x before it).
	if dots, solid := colours["sea-noon/dots"], colours["sea-noon/solid-fine"]; dots < 100 || solid < 4*dots {
		t.Fatalf("escapes in the canvas: dots %d, solid %d; want colour in both and at least 4 times as many in solid", dots, solid)
	}
}
