package widgets

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/bits"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
)

// trueColour forces 24-bit output for the test: lipgloss renders no escapes
// under `go test` otherwise and every colour/background assertion would be
// vacuous.
func trueColour(t *testing.T) {
	t.Helper()
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

// noBackdropScene is a deterministic frame that exercises every String()
// branch that exists without a background layer: a backdrop disk, solid and
// sparse lines, a pinned-colour label, a plain overlay glyph and untagged
// dots.
func noBackdropScene() *Canvas {
	c := NewCanvas(40, 12)
	c.SetScale(1)
	c.Clear()
	c.FillColoredDiskTagged(orbital.Vec3{X: -10}, 9, CellTag{Color: "#6B8E4E", BodyID: "x", Backdrop: true})
	c.PlotDenseLineColored(orbital.Vec3{X: -30, Y: 3}, orbital.Vec3{X: 30, Y: -5}, "#E8C547", 1)
	c.PlotDenseLineColored(orbital.Vec3{X: -30, Y: -12}, orbital.Vec3{X: 30, Y: 12}, "#3DDC84", 3)
	c.PlotColoredTagged(orbital.Vec3{X: 20, Y: 15}, CellTag{Color: "#FF0000", IsVessel: true})
	c.SetCellLabelColored(2, 1, "label", lipgloss.Color("#9DC8FF"))
	c.SetCellOverlay(orbital.Vec3{X: 14, Y: 0}, '@')
	c.dc.Set(3, 40)
	return c
}

// TestNoBackdropCanvasIsByteIdenticalToBeforeTheBackdropLayer pins the exact
// bytes a canvas with no background set produced BEFORE #639 added the layer
// (hash taken from main at 1c8b97c). Every other screen draws on this canvas;
// none may gain or lose a byte.
func TestNoBackdropCanvasIsByteIdenticalToBeforeTheBackdropLayer(t *testing.T) {
	trueColour(t)
	out := noBackdropScene().String()
	if len(out) < 200 {
		t.Fatalf("scene rendered almost nothing (%d bytes); fixture is broken", len(out))
	}
	sum := sha256.Sum256([]byte(out))
	got := hex.EncodeToString(sum[:])
	const want = "9f874cbc34de95b047c5883dff9482feaf91c38506f8a54a43090d8047e17068"
	if got != want {
		t.Errorf("no-backdrop output changed: sha256 %s, want %s\n%q", got, want, out)
	}
}

// opens counts SGR open sequences (everything but the reset) in s.
func opens(s string) int {
	return strings.Count(s, "\x1b[") - strings.Count(s, "\x1b[0m")
}

const (
	bgA    = render.Color("#102030") // 16;32;48
	bgB    = render.Color("#304050") // 48;64;80
	sgrBgA = "48;2;16;32;48"
	sgrBgB = "48;2;48;64;80"
)

func TestBackgroundOnlyCellRendersASpaceWithThatBackground(t *testing.T) {
	trueColour(t)
	c := NewCanvas(10, 5)
	c.Clear()
	c.SetCellBackground(3, 2, bgA)
	out := c.String()
	if !strings.Contains(out, sgrBgA+"m \x1b[0m") {
		t.Errorf("a bg-only cell should render as a space inside a 48;2 sequence, got %q", out)
	}
	if got := c.CellBackground(3, 2); got != bgA {
		t.Errorf("CellBackground = %q, want %q", got, bgA)
	}
	if got := c.CellBackground(4, 2); got != "" {
		t.Errorf("neighbour has bg %q, want none", got)
	}
}

func TestDotsDrawOverTheirCellBackgroundInOneSequence(t *testing.T) {
	trueColour(t)
	c := NewCanvas(10, 5)
	c.SetScale(1)
	c.Clear()
	c.SetCellBackground(5, 2, bgA)
	c.PlotColoredTagged(orbital.Vec3{}, CellTag{Color: "#FF0000", IsVessel: true}) // centre pixel -> cell (5,2)
	out := c.String()
	i := strings.Index(out, sgrBgA)
	if i < 0 || !strings.Contains(out, "38;2;255;0;0") {
		t.Fatalf("want fg red and bg A both present, got %q", out)
	}
	open := out[strings.LastIndex(out[:i], "\x1b["):]
	open = open[:strings.Index(open, "m")+1]
	if !strings.Contains(open, "38;2;255;0;0") || !strings.Contains(open, sgrBgA) {
		t.Errorf("fg and bg should share one open sequence, got %q", open)
	}
}

func TestRunsCoalesceOnForegroundAndBackgroundTogether(t *testing.T) {
	trueColour(t)
	build := func(second render.Color) string {
		c := NewCanvas(10, 5)
		c.SetScale(1)
		c.Clear()
		// Two adjacent cells, same red dot colour, bg per arg.
		c.SetCellBackground(4, 2, bgA)
		c.SetCellBackground(5, 2, second)
		c.PlotColoredTagged(orbital.Vec3{X: -1}, CellTag{Color: "#FF0000", IsVessel: true}) // cell 4
		c.PlotColoredTagged(orbital.Vec3{X: 1}, CellTag{Color: "#FF0000", IsVessel: true})  // cell 5
		return c.String()
	}
	if n := opens(build(bgA)); n != 1 {
		t.Errorf("same fg and same bg should coalesce into 1 run, got %d opens", n)
	}
	if n := opens(build(bgB)); n != 2 {
		t.Errorf("same fg but different bg must split into 2 runs, got %d opens", n)
	}
}

func TestOverlayGlyphKeepsItsCellBackground(t *testing.T) {
	trueColour(t)
	c := NewCanvas(20, 5)
	c.Clear()
	for x := 0; x < 20; x++ {
		c.SetCellBackground(x, 1, bgA)
	}
	c.SetCellLabelColored(2, 1, "tower", lipgloss.Color("#E8E8E8"))
	out := c.String()
	if !strings.Contains(out, "48;2;16;32;48") || !strings.Contains(out, "tower") {
		t.Fatalf("label missing: %q", out)
	}
	i := strings.Index(out, "tower")
	open := out[strings.LastIndex(out[:i], "\x1b["):i]
	if !strings.Contains(open, sgrBgA) || !strings.Contains(open, "38;2;232;232;232") {
		t.Errorf("label run should carry its fg and the cell bg, got %q", open)
	}
}

func TestClearResetsTheBackgroundLayer(t *testing.T) {
	trueColour(t)
	c := NewCanvas(10, 5)
	c.Clear()
	c.SetCellBackground(1, 1, bgA)
	c.Clear()
	if got := c.CellBackground(1, 1); got != "" {
		t.Errorf("bg survived Clear: %q", got)
	}
	if out := c.String(); strings.Contains(out, "48;") {
		t.Errorf("bg escape survived Clear: %q", out)
	}
}

// The layer is paint, not ink: it must never vote in a cell's colour or
// answer a hit test.
func TestBackgroundNeverVotesOrHits(t *testing.T) {
	trueColour(t)
	scene := func(withBG bool) *Canvas {
		c := noBackdropScene()
		if withBG {
			for y := 0; y < 12; y++ {
				for x := 0; x < 40; x++ {
					c.SetCellBackground(x, y, bgB)
				}
			}
		}
		return c
	}
	a, b := scene(false), scene(true)
	for _, col := range []render.Color{"#6B8E4E", "#E8C547", "#3DDC84", "#FF0000", bgB} {
		if x, y := a.CountColor(col), b.CountColor(col); x != y {
			t.Errorf("CountColor(%s) changed with a bg layer: %d -> %d", col, x, y)
		}
	}
	for y := 0; y < 12; y++ {
		for x := 0; x < 40; x++ {
			if a.HitAt(x, y) != b.HitAt(x, y) {
				t.Fatalf("HitAt(%d,%d) changed with a bg layer", x, y)
			}
		}
	}
}

// backdropCanvas is 40x20 cells (80x80 px), scale 1, with the camera sitting
// `above` pixels over the top of a sphere of radius r: horizon at pixel row
// 40+above in the middle column, curving away at the sides.
func backdropCanvas(r, above float64) *Canvas {
	c := NewCanvas(40, 20)
	c.SetScale(1)
	c.Center(orbital.Vec3{Y: r + above})
	c.Clear()
	return c
}

var testRamp = []render.Color{"#0000F0", "#0000A0", "#000050"} // horizon -> top

func TestBackdropSkyFillsToTheTopAndGroundToTheBottom(t *testing.T) {
	c := backdropCanvas(1000, 8) // flat-ish horizon at px row 48 -> cell row 12
	c.FillHorizonBackdrop(orbital.Vec3{}, 1000, "#203018", testRamp)
	for x := 0; x < 40; x++ {
		if got := c.CellBackground(x, 0); got != testRamp[2] {
			t.Fatalf("top row col %d bg = %q, want the ramp's top colour %q", x, got, testRamp[2])
		}
		if got := c.CellBackground(x, 19); got != "#203018" {
			t.Fatalf("bottom row col %d bg = %q, want ground", x, got)
		}
	}
	skyRows := 0
	for y := 0; y < 20; y++ {
		if c.CellBackground(20, y) != "#203018" {
			skyRows++
		}
	}
	if skyRows != 12 {
		t.Errorf("sky spans %d cell rows above the horizon, want 12 (all the way up)", skyRows)
	}
	// The sky is a gradient: horizon end is the ramp's first colour.
	if got := c.CellBackground(20, 11); got != testRamp[0] && got != testRamp[1] {
		t.Errorf("cell just above the horizon = %q, want near the horizon colour", got)
	}
}

func TestBackdropHorizonCurvesAndColumnsOffTheDomeAreAllSky(t *testing.T) {
	c := backdropCanvas(30, 5) // dome: centre col horizon at px 45, edges lower
	c.FillHorizonBackdrop(orbital.Vec3{}, 30, "#203018", testRamp)
	// Row 14 (mid px 58): ground under the dome's crown, still sky near its flank.
	if c.CellBackground(20, 14) != "#203018" {
		t.Errorf("crown column at row 14 should be ground, got %q", c.CellBackground(20, 14))
	}
	if g := c.CellBackground(6, 14); g == "#203018" || g == "" {
		t.Errorf("flank column at row 14 should still be sky (horizon curves down), got %q", g)
	}
	// Row 16 (mid px 66): the flank has now crossed its horizon.
	if c.CellBackground(6, 16) != "#203018" {
		t.Errorf("flank column at row 16 should be ground, got %q", c.CellBackground(6, 16))
	}
	// Off the dome entirely: space-side, all sky to the bottom.
	if g := c.CellBackground(0, 19); g == "#203018" || g == "" {
		t.Errorf("column off the sphere should be sky at the bottom, got %q", g)
	}
}

// Ground is the body's disk and nothing else. Zoomed out until the whole body
// is on screen its underside is round too (it used to fill down to a flat
// bottom as wide as the body), and near the surface no cell on the horizon is
// left black between ground and sky.
func TestBackdropGroundIsTheDiskAndSkyTheRest(t *testing.T) {
	for _, tc := range []struct{ r, above, cy float64 }{
		{12, 4, 56},        // whole body on screen
		{999.6, 2.4, 1042}, // horizon 0.4 px below a cell's centre
	} {
		for _, ramp := range [][]render.Color{testRamp, nil} {
			c := backdropCanvas(tc.r, tc.above)
			c.FillHorizonBackdrop(orbital.Vec3{}, tc.r, "#203018", ramp)
			for y := 0; y < 20; y++ {
				for x := 0; x < 40; x++ {
					d := math.Hypot(float64(2*x)+0.5-40, float64(4*y+2)-tc.cy)
					got := c.CellBackground(x, y)
					if showsSky := y < horizonSkyRows(x, 40, tc.cy, tc.r*tc.r); (got == "#203018") != (d <= tc.r && !showsSky) {
						t.Errorf("r %v: cell (%d,%d) at %.2f from the centre = %q", tc.r, x, y, d, got)
					}
					if got != "#203018" && (got == "") != (ramp == nil) {
						t.Errorf("r %v: cell (%d,%d) off the body = %q with a %d colour sky", tc.r, x, y, got, len(ramp))
					}
				}
			}
		}
	}
}

// Wherever the horizon falls in a cell, what shows above its light strip is sky
// and what shows under it is ground: a cell the horizon crossed high up had the
// dark ground behind its top dots, a black line that came and went on a climb.
func TestHorizonHasNoDarkLineAboveTheStrip(t *testing.T) {
	for _, r := range []float64{1e6, 300} { // flat, curved
		for above := 0.0; above <= 8; above += 0.25 {
			c := backdropCanvas(r, above)
			c.FillHorizonBackdrop(orbital.Vec3{}, r, "#203018", testRamp)
			c.FillHorizonBands(orbital.Vec3{}, r, []HorizonBand{{Color: "#90B080", Rows: 2}}, nil)
			for px := range 80 {
				first := 0
				for first < 80 && !c.SubPixelSet(px, first) {
					first++
				}
				if want := 40 + above + r - math.Sqrt(r*r-float64((px-40)*(px-40))); math.Abs(float64(first)-want) > 1 {
					t.Fatalf("r %v, %v up, column %d: the strip starts on row %d, want %.2f", r, above, px, first, want)
				}
				strip := 0
				for py := range 80 {
					ground := c.CellBackground(px/2, py/4) == "#203018"
					switch set := c.SubPixelSet(px, py); {
					case set:
						strip++
					case ground != (py > first):
						t.Fatalf("r %v, %v up, column %d: row %d is ground %v, the horizon is on row %d", r, above, px, py, ground, first)
					}
				}
				if strip < 2 || strip > 5 {
					t.Fatalf("r %v, %v up, column %d: the strip is %d dots, want 2 to 5", r, above, px, strip)
				}
			}
		}
	}
}

// A horizon that bows by less than half a dot across the canvas is one straight
// line wherever it falls between two dot rows: rounding each column apart let a
// wide run of columns flip a row before the rest, so the light strip wobbled on
// a climb (Jason, 2026-12-21, Falcon 9 in the launch view). Includes the radii
// that put the crown exactly on a half dot.
func TestHorizonStaysOneLineWhileItBarelyCurves(t *testing.T) {
	for r := 5000.0; r <= 5001; r += 0.01 { // the edge columns sit 0.16 dot lower than the crown
		c := backdropCanvas(r, 3)
		c.FillHorizonBackdrop(orbital.Vec3{}, r, "#203018", testRamp)
		c.FillHorizonBands(orbital.Vec3{}, r, []HorizonBand{{Color: "#90B080", Rows: 2}}, nil)
		rows := map[int]bool{}
		for px := range 80 {
			first := 0
			for first < 80 && !c.SubPixelSet(px, first) {
				first++
			}
			rows[first] = true
		}
		if len(rows) != 1 {
			t.Fatalf("r %.2f: the strip starts on rows %v across the canvas, want one row", r, rows)
		}
	}
}

// As the camera climbs the sky's gradient only ever slides one way, and a row
// of sky is one colour while the horizon barely curves: measured from a horizon
// rounded off the camera's rounded centre, cells stepped to the next colour and
// back, and neighbouring columns apart (Jason, 2026-12-21, "the sky gradient is
// still a little flickery"). Includes the steps that put the crown on a half dot.
func TestSkyGradientSlidesOneWayAndRowsStayOneColour(t *testing.T) {
	ramp := make([]render.Color, 64)
	index := map[render.Color]int{}
	for i := range ramp {
		ramp[i] = render.Color(fmt.Sprintf("#0000%02X", 64+i))
		index[ramp[i]] = i
	}
	const r = 5000.3 // the edge columns sit 0.16 dot below the crown
	last := map[int]int{}
	for above := 4.0; above <= 12; above += 0.05 {
		// The camera climbs and zooms out together, as on a launch: the horizon
		// sinks on screen (above x scale grows) while the body's radius in dots
		// shrinks, so the rounded centre's error no longer moves with it.
		sc := 1 / (1 + above/200)
		c := NewCanvas(40, 20)
		c.SetScale(sc)
		c.Center(orbital.Vec3{Y: r + above})
		c.Clear()
		c.FillHorizonBackdrop(orbital.Vec3{}, r, "#203018", ramp)
		for row := 0; row < 8; row++ {
			got := index[c.CellBackground(0, row)]
			for col := 1; col < 40; col++ {
				if g := index[c.CellBackground(col, row)]; g != got {
					t.Fatalf("%.2f up, row %d: column 0 is step %d, column %d step %d", above, row, got, col, g)
				}
			}
			if prev, ok := last[row]; ok && got < prev {
				t.Fatalf("%.2f up, row %d: the sky went back from step %d to %d", above, row, prev, got)
			}
			last[row] = got
		}
	}
}

func TestBackdropWithoutARampLeavesTheSkyBlack(t *testing.T) {
	c := backdropCanvas(1000, 8)
	c.FillHorizonBackdrop(orbital.Vec3{}, 1000, "#203018", nil)
	if got := c.CellBackground(20, 0); got != "" {
		t.Errorf("no ramp should mean no sky bg, got %q", got)
	}
	if got := c.CellBackground(20, 19); got != "#203018" {
		t.Errorf("ground still fills, got %q", got)
	}
}

// styledRunBG must emit exactly what lipgloss renders for the same
// foreground/background pair, on a cold and a warm cache.
func TestStyledRunBGMatchesLipgloss(t *testing.T) {
	trueColour(t)
	var s inkScratch
	for _, tc := range []struct {
		fg lipgloss.TerminalColor
		bg render.Color
	}{{nil, bgA}, {lipgloss.Color("#FF0000"), bgA}, {lipgloss.Color("#FF0000"), ""}, {lipgloss.Color("#FF0000"), bgB}} {
		st := lipgloss.NewStyle()
		if tc.fg != nil {
			st = st.Foreground(tc.fg)
		}
		if tc.bg != "" {
			st = st.Background(lipgloss.Color(tc.bg))
		}
		want := st.Render("ab")
		for pass := 0; pass < 2; pass++ {
			if got := s.styledRunBG(tc.fg, tc.bg, "ab"); got != want {
				t.Errorf("styledRunBG(%v,%q) pass %d = %q, lipgloss %q", tc.fg, tc.bg, pass, got, want)
			}
		}
	}
}

// #1077: the Landing View's air is tinted by real height above the ground, not
// by canvas height. On a flat-ish ground (horizon at px row 48) a cell is tinted
// when any pixel of it is above the ground and its lowest pixel is under the
// air's top; nothing wholly below the ground, nothing at or above the top.
func airTone(u float64, stretched bool) render.Color {
	if stretched {
		return "#STRETCH"
	}
	return render.Color(fmt.Sprintf("u%.2f", u))
}

func tintedRows(c *Canvas, col int) (rows []int) {
	for y := 0; y < 20; y++ {
		if c.CellBackground(col, y) != "" {
			rows = append(rows, y)
		}
	}
	return
}

// Cell row 11 holds pixel rows 44..47 (the ground line is at row 48, so it is
// wholly above it: heights 1..4), row 12 holds 48..51: the cell with the ground
// line in it, tinted because its top pixel touches the line (a cell with any part
// above the ground is tinted, so there is no hole around the site).
func TestAirByHeightTintsOnlyBetweenGroundAndTop(t *testing.T) {
	cases := []struct {
		air  float64
		want []int
	}{
		{12.0001, []int{9, 10, 11, 12}}, // row 12 holds the ground line itself
		{9.0001, []int{9, 10, 11, 12}},  // row 9's lowest pixel is 9 px up: just inside
		{8.9999, []int{10, 11, 12}},     // and just outside (the equal case: a cell whose lowest pixel is at the top is not tinted)
		{5.0001, []int{10, 11, 12}},
		{4.9999, []int{11, 12}},
	}
	for _, tc := range cases {
		c := backdropCanvas(1e6, 8)
		c.FillAirByHeight(orbital.Vec3{}, 1e6, tc.air, airTone)
		got := tintedRows(c, 20)
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("air %g px: rows %v tinted, want %v", tc.air, got, tc.want)
		}
	}
}

// Air under one cell tall is not tinted (the caller draws it as a coloured
// line); air taller than the canvas is stretched so it still fades to the top;
// the bottom row is never tinted; a cell the tone function refuses is left
// alone.
func TestAirByHeightThinTallBottomRowAndRefusedTone(t *testing.T) {
	c := backdropCanvas(1e6, 8)
	c.FillAirByHeight(orbital.Vec3{}, 1e6, 3.9999, airTone)
	if got := tintedRows(c, 20); len(got) != 0 {
		t.Errorf("thin air tinted rows %v, want none", got)
	}
	c = backdropCanvas(1e6, 8)
	c.FillAirByHeight(orbital.Vec3{}, 1e6, 4, airTone)
	if got := tintedRows(c, 20); len(got) == 0 {
		t.Error("air of exactly one cell tinted nothing")
	}
	c = backdropCanvas(1e6, 8)
	c.FillAirByHeight(orbital.Vec3{}, 1e6, 1e5, airTone)
	if got := tintedRows(c, 20); len(got) != 13 || got[0] != 0 || got[12] != 12 {
		t.Errorf("tall air: rows %v, want 0..12", got)
	}
	if got := c.CellBackground(20, 0); got != "#STRETCH" {
		t.Errorf("tall air top tone %q, want the stretched tone", got)
	}
	// Ground at the bottom of the canvas: the sky reaches row 19, which stays clear.
	c = backdropCanvas(1e6, 60) // the ground is below the canvas
	c.FillAirByHeight(orbital.Vec3{}, 1e6, 1e5, airTone)
	if c.CellBackground(20, 19) != "" || c.CellBackground(20, 18) == "" {
		t.Errorf("bottom row %q, row above %q: want the last row clear and the one above tinted", c.CellBackground(20, 19), c.CellBackground(20, 18))
	}
	c = backdropCanvas(1e6, 8)
	c.FillAirByHeight(orbital.Vec3{}, 1e6, 1e5, func(float64, bool) render.Color { return "" })
	if got := tintedRows(c, 20); len(got) != 0 {
		t.Errorf("refused tone tinted rows %v", got)
	}
}

// Zoomed out, the ground is a dome: no cell whose lowest pixel is a cell or more
// above the air's top is tinted, and none lying wholly inside the sphere.
func TestAirByHeightOnADomeStaysWithinOneCellOfTheAir(t *testing.T) {
	const r, air = 30.0, 6.0
	c := backdropCanvas(r, 5)
	c.FillAirByHeight(orbital.Vec3{}, r, air, airTone)
	n := 0
	for row := 0; row < 20; row++ {
		for col := 0; col < 40; col++ {
			if c.CellBackground(col, row) == "" {
				continue
			}
			n++
			dx, dy := float64(2*col)+0.5-40, float64(row*4+2)-(40+5+r)
			if h := math.Hypot(dx, dy) - r; h < -2 || h > air+2 {
				t.Fatalf("cell (%d,%d) tinted at height %.2f px, want within a cell of 0..%g", col, row, h, air)
			}
		}
	}
	if n == 0 {
		t.Fatal("no air tinted on the dome")
	}
}

// A Joint pixel wins its cell's colour, and the cell shows only the joint's
// dots: the line stays one dot thick instead of painting the whole 2x4 cell
// green with the hull dots beside it. Redundant with: none.
func TestJointCellShowsOnlyTheLineDots(t *testing.T) {
	trueColour(t)
	c := NewCanvas(20, 6)
	c.SetScale(1)
	c.Clear()
	hull := CellTag{Color: "#FF0000", IsVessel: true}
	for y := -8; y <= 8; y++ {
		if y != 0 {
			c.PlotDenseLineTagged(orbital.Vec3{X: -8, Y: float64(y)}, orbital.Vec3{X: 8, Y: float64(y)}, hull)
		}
	}
	c.PlotDenseLineTagged(orbital.Vec3{X: -8}, orbital.Vec3{X: 8}, CellTag{Color: "#3DDC84", IsVessel: true, Joint: true})
	var green, red int
	colour := ""
	for _, m := range regexp.MustCompile(`\x1b\[([0-9;]*)m([^\x1b]*)`).FindAllStringSubmatch(c.String(), -1) {
		colour = m[1]
		if colour == "0" {
			colour = ""
		}
		for _, r := range m[2] {
			if r < 0x2800 || r > 0x28FF {
				continue
			}
			switch {
			case strings.Contains(colour, "60;220;131"):
				green++
				if n := bits.OnesCount8(uint8(r - 0x2800)); n < 1 || n > 2 {
					t.Errorf("joint cell %q has %d dots lit, want the line's 1 or 2", r, n)
				}
			case strings.Contains(colour, "255;0;0"):
				red++
			}
		}
	}
	if green < 4 || red == 0 {
		t.Errorf("%d joint cells and %d hull cells drawn, want a line of cells and hull around it", green, red)
	}
}

// A coverage tint (SetCellTint) over a body in a solid look lifts the body's
// block colours by the tint, since the block covers the cell's background
// there. A line over the body keeps its own colour, as it does in dots. A
// plain background (the surface view's ground) is not a tint and leaves the
// body alone. In dots a tint is just the cell's background.
func TestTintLiftsSolidBodyBlocks(t *testing.T) {
	trueColour(t)
	lifted := rgb("#7BAE7E") // bodyHex #6B8E4E + bgA #102030
	scene := func(l Look, tint bool) [][]styledCell {
		c := planetScene(l)
		for y := 0; y < 12; y++ {
			for x := 0; x < 40; x++ {
				if tint {
					c.SetCellTint(x, y, bgA)
				} else {
					c.SetCellBackground(x, y, bgA)
				}
			}
		}
		return parseCells(c.String())
	}
	for _, l := range solidLooks {
		var lift, plainBody, lineKept int
		for _, row := range scene(l, true) {
			for _, cell := range row {
				if cell.fg == lifted || cell.bg == lifted {
					lift++
				}
				if cell.fg == rgb(bodyHex) || cell.bg == rgb(bodyHex) {
					plainBody++
				}
				if cell.fg == rgb(lineHex) && cell.bg == lifted {
					lineKept++
				}
			}
		}
		if lift < 20 || plainBody != 0 || lineKept == 0 {
			t.Errorf("look %d tinted: %d lifted body cells (want >= 20), %d untinted body cells (want 0), %d line-over-body cells keeping the line colour (want > 0)", l, lift, plainBody, lineKept)
		}
		for _, row := range scene(l, false) {
			for _, cell := range row {
				if cell.fg == lifted || cell.bg == lifted {
					t.Fatalf("look %d: a plain background lifted the body", l)
				}
			}
		}
	}
	dots := planetScene(LookDots)
	plain := planetScene(LookDots)
	for x := 0; x < 40; x++ {
		dots.SetCellTint(x, 3, bgA)
		plain.SetCellBackground(x, 3, bgA)
	}
	if dots.String() != plain.String() {
		t.Error("dots: a tint must draw exactly as a background")
	}
}
