package screens

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// TestComposeLaunchSprite_VerticalClimbSingleStage is the tracer:
// one stage with LaunchSpriteRowsPx = 4 and no authored width emits a
// minRenderedStageWidthPx-wide × 4-tall rectangle of braille
// sub-pixels — the unset-width fallback (defaultSpriteWidthPx = 2)
// still floors to the #424 rendering minimum, all with positive
// screen.Y offset (stack extends UP from the vessel anchor at
// vertical climb).
func TestComposeLaunchSprite_VerticalClimbSingleStage(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx: 4,
		Color:              "#FFD93D",
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{stage}, cmd, basis, 1.0)

	if got, want := len(pixels), 4*minRenderedStageWidthPx; got != want {
		t.Fatalf("got %d pixels, want %d (rows %d × width %d)", got, want, 4, minRenderedStageWidthPx)
	}
	for i, p := range pixels {
		if string(p.Color) != "#FFD93D" {
			t.Errorf("pixel %d color %q, want %q", i, string(p.Color), "#FFD93D")
		}
		if y := p.OffsetWorld.Dot(basis.Y); y < 0 {
			t.Errorf("pixel %d screen.Y=%v; expect ≥ 0 (stack extends up from vessel anchor)", i, y)
		}
	}
}

// TestComposeLaunchSprite_MultiStageStacksBottomToTop verifies the
// Stages[0]=bottom convention: every pixel from the bottom stage
// sits at lower screen.Y than every pixel from the top stage. Two
// rendered stages also means one boundary, so the #424 stage
// separator row fires (both stages < taperThreshold, so no taper);
// its pixels are neither stage's colour and are counted separately.
func TestComposeLaunchSprite_MultiStageStacksBottomToTop(t *testing.T) {
	bottom := spacecraft.Stage{LaunchSpriteRowsPx: 4, Color: "#FF0000"}
	top := spacecraft.Stage{LaunchSpriteRowsPx: 4, Color: "#00FF00"}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{bottom, top}, cmd, basis, 1.0)

	// 4 rows × floored width 4 per stage, plus one 4-wide separator row.
	wantBody := 4 * minRenderedStageWidthPx
	wantSep := minRenderedStageWidthPx
	if got, want := len(pixels), 2*wantBody+wantSep; got != want {
		t.Fatalf("got %d pixels, want %d (2×%d body + %d separator)", got, want, wantBody, wantSep)
	}

	maxBottomY := -1e18
	minTopY := 1e18
	var sepN int
	for _, p := range pixels {
		y := p.OffsetWorld.Dot(basis.Y)
		switch string(p.Color) {
		case "#FF0000":
			if y > maxBottomY {
				maxBottomY = y
			}
		case "#00FF00":
			if y < minTopY {
				minTopY = y
			}
		case string(stageSeparatorColor()):
			sepN++
		default:
			t.Errorf("unexpected color %q on pixel", string(p.Color))
		}
	}
	if !(minTopY > maxBottomY) {
		t.Errorf("top-stage pixels must be above bottom-stage pixels; maxBottomY=%v minTopY=%v", maxBottomY, minTopY)
	}
	if sepN != wantSep {
		t.Errorf("separator pixel count = %d, want %d", sepN, wantSep)
	}
}

// TestComposeLaunchSprite_FortyFiveDegreePitchTiltsStack verifies the
// gravity-turn lean: with cmdWorld at 45° between hAxis and localUp,
// the top of the stack gains screen.X offset in the lean direction
// while still rising in screen.Y. Braille pixels are direction-
// agnostic so this works smoothly at any pitch — no glyph rotation.
func TestComposeLaunchSprite_FortyFiveDegreePitchTiltsStack(t *testing.T) {
	bottom := spacecraft.Stage{LaunchSpriteRowsPx: 4, Color: "#FF0000"}
	top := spacecraft.Stage{LaunchSpriteRowsPx: 4, Color: "#00FF00"}
	cmd := orbital.Vec3{X: 1, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{bottom, top}, cmd, basis, 1.0)

	var bottomXSum, bottomYSum, topXSum, topYSum float64
	var bottomN, topN int
	for _, p := range pixels {
		x := p.OffsetWorld.Dot(basis.X)
		y := p.OffsetWorld.Dot(basis.Y)
		switch string(p.Color) {
		case "#FF0000":
			bottomXSum += x
			bottomYSum += y
			bottomN++
		case "#00FF00":
			topXSum += x
			topYSum += y
			topN++
		}
	}
	bottomCentreX := bottomXSum / float64(bottomN)
	bottomCentreY := bottomYSum / float64(bottomN)
	topCentreX := topXSum / float64(topN)
	topCentreY := topYSum / float64(topN)

	if !(topCentreY > bottomCentreY) {
		t.Errorf("top stage must rise above bottom; bottomY=%v topY=%v", bottomCentreY, topCentreY)
	}
	if !(topCentreX > bottomCentreX) {
		t.Errorf("top stage must lean toward hAxis (cmd has +hAxis component); bottomX=%v topX=%v", bottomCentreX, topCentreX)
	}
	// At 45° pitch the stack-screen direction is equal in X and Y,
	// so the centre-to-centre delta along X equals the delta along Y.
	dx := topCentreX - bottomCentreX
	dy := topCentreY - bottomCentreY
	if math.Abs(dx-dy) > 1e-9 {
		t.Errorf("at 45° pitch dx == dy expected; dx=%v dy=%v", dx, dy)
	}
}

// TestComposeLaunchSprite_Col0LeftOfCol1 pins the screen handedness:
// for a 2-px-wide sprite at vertical climb, the col 0 pixels sit to
// the LEFT of the col 1 pixels in screen. Pinned because the
// width-axis sign was flipped in v0.11.3 first commit (cap mirror
// bug); the braille rewrite preserves the corrected handedness.
func TestComposeLaunchSprite_Col0LeftOfCol1(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx: 1, // single row to isolate width effect
		Color:              "#FFD93D",
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{stage}, cmd, basis, 1.0)
	if got := len(pixels); got != minRenderedStageWidthPx {
		t.Fatalf("got %d pixels for 1 row, want %d", got, minRenderedStageWidthPx)
	}
	// Pixels should span the screen.X range symmetrically: minX
	// must be negative (col 0 is left of centre), maxX positive
	// (col minRenderedStageWidthPx-1 is right of centre).
	minX, maxX := 1e18, -1e18
	for _, p := range pixels {
		x := p.OffsetWorld.Dot(basis.X)
		if x < minX {
			minX = x
		}
		if x > maxX {
			maxX = x
		}
	}
	if !(minX < 0 && maxX > 0) {
		t.Errorf("expected pixels straddling screen.X=0 (col 0 left, col N-1 right); minX=%v maxX=%v", minX, maxX)
	}
}

// TestComposeLaunchSprite_ZeroRowsSkipped verifies a stage with
// LaunchSpriteRowsPx = 0 emits no pixels (the "no sprite" sentinel).
func TestComposeLaunchSprite_ZeroRowsSkipped(t *testing.T) {
	stage := spacecraft.Stage{LaunchSpriteRowsPx: 0, Color: "#FFD93D"}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{stage}, cmd, basis, 1.0)
	if pixels != nil {
		t.Errorf("got %d pixels, want nil (LaunchSpriteRowsPx == 0)", len(pixels))
	}
}

// TestComposeLaunchSprite_NoSpriteReturnsNil verifies the fallback
// contract: when no stage carries a non-zero LaunchSpriteRowsPx the
// function returns nil so the render path falls back to the
// vessel-level single Glyph.
func TestComposeLaunchSprite_NoSpriteReturnsNil(t *testing.T) {
	stages := []spacecraft.Stage{
		{LaunchSpriteRowsPx: 0, Color: "#FFD93D"},
		{LaunchSpriteRowsPx: 0, Color: "#FFD93D"},
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite(stages, cmd, basis, 1.0)
	if pixels != nil {
		t.Errorf("got %d pixels, want nil (no stage has LaunchSpriteRowsPx)", len(pixels))
	}
}

// TestComposeFlame_MidThrottleEmitsMidLength (v0.11.5-followup):
// throttle 0.5 falls in the middle bin and emits 3 cone-tapered
// sub-pixel rows. With no bell the top width defaults to the stage
// width — floored to minRenderedStageWidthPx (#424) — tapering to
// max(1, 4/2) = 2 at the tip, so the cone is 4 + 3 + 2 = 9 pixels.
func TestComposeFlame_MidThrottleEmitsMidLength(t *testing.T) {
	stage := spacecraft.Stage{LaunchSpriteRowsPx: 4}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, 0.5, 0, 0)
	if got, want := len(pixels), 9; got != want {
		t.Fatalf("got %d pixels, want %d (mid bin = 3-row cone tapering 4→3→2)", got, want)
	}
	for i, p := range pixels {
		if y := p.OffsetWorld.Dot(basis.Y); y >= 0 {
			t.Errorf("flame pixel %d screen.Y=%v; expect < 0 (below vessel along -cmd)", i, y)
		}
	}
}

// ADR 0073: xenon (Gateway PPE) has its own flame colour, apart from every other fuel's.
func TestXenonFlameHasItsOwnColour(t *testing.T) {
	xe := flameColorForFuelType(spacecraft.FuelTypeXenon)
	if xe == flameColorForFuelType("") {
		t.Fatal("xenon falls back to the unknown-fuel colour")
	}
	for ft, c := range fuelTypeFlameColor {
		if ft != spacecraft.FuelTypeXenon && c == xe {
			t.Errorf("xenon flame shares %s with %s", c, ft)
		}
	}
}

// TestComposeFlameTwoColourCore (v0.12 Slice 4): a flame wide enough to
// resolve a core paints a hot warm-white centre stripe (flameCoreColor)
// with fuel-coloured edges; a flame too narrow (width < 3) paints a
// single fuel colour with no core.
func TestComposeFlameTwoColourCore(t *testing.T) {
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	fuel := string(flameColorForFuelType(spacecraft.FuelTypeKerolox))

	// Wide flame: full throttle, bell mouth 5 → top rows ≥ 3 wide.
	wide := spacecraft.Stage{LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 3, Thrust: 1e6, FuelType: spacecraft.FuelTypeKerolox}
	var core, edge int
	for _, p := range ComposeFlame([]spacecraft.Stage{wide}, cmd, basis, 1.0, 1.0, 0, 5) {
		switch string(p.Color) {
		case string(flameCoreColor):
			core++
		case fuel:
			edge++
		default:
			t.Errorf("unexpected flame pixel colour %q", string(p.Color))
		}
	}
	if core == 0 {
		t.Error("wide flame should paint a hot core")
	}
	if edge == 0 {
		t.Error("wide flame should keep fuel-coloured edges")
	}

	// Narrow flame: an explicit narrow bellWidth (2) bypasses the
	// stage-width fallback so every row stays ≤ 2 wide → no core.
	// (Since #424 floors the un-belled fallback to
	// minRenderedStageWidthPx = 4, a real stage can no longer produce
	// a narrow flame this way — bellWidth stays the one path in.)
	narrow := spacecraft.Stage{LaunchSpriteRowsPx: 4, Thrust: 1e6, FuelType: spacecraft.FuelTypeKerolox}
	for _, p := range ComposeFlame([]spacecraft.Stage{narrow}, cmd, basis, 1.0, 1.0, 0, 2) {
		if string(p.Color) == string(flameCoreColor) {
			t.Errorf("narrow flame (width ≤ 2) should have no hot core")
		}
	}
}

// TestComposeFlame_ZeroThrottleReturnsNil verifies the no-burn case:
// throttle 0 emits no flame pixels.
func TestComposeFlame_ZeroThrottleReturnsNil(t *testing.T) {
	stage := spacecraft.Stage{LaunchSpriteRowsPx: 4}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, 0, 0, 0)
	if pixels != nil {
		t.Errorf("got %d pixels at throttle 0, want nil", len(pixels))
	}
}

// TestComposeFlame_FrameSwapShiftsPixels verifies the 2-frame pulse:
// frame A and frame B at the same throttle emit pixels at different
// screen.Y positions (frame B is shifted 1 px further from the
// engine base), so the braille dot pattern in each cell visibly
// repaints between frames.
func TestComposeFlame_FrameSwapShiftsPixels(t *testing.T) {
	stage := spacecraft.Stage{LaunchSpriteRowsPx: 4}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	frameA := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, 0.9, 0, 0)
	frameB := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, 0.9, 1, 0)
	if len(frameA) == 0 || len(frameB) == 0 {
		t.Fatalf("expected non-empty frames; A=%d B=%d", len(frameA), len(frameB))
	}
	// Same pixel index in each frame must differ in screen.Y (frame
	// B is shifted by 1 sub-pixel along -cmd, i.e. more negative Y).
	for i := range frameA {
		yA := frameA[i].OffsetWorld.Dot(basis.Y)
		yB := frameB[i].OffsetWorld.Dot(basis.Y)
		if !(yB < yA) {
			t.Errorf("frame B pixel %d must be lower (more negative Y) than frame A; yA=%v yB=%v", i, yA, yB)
		}
	}
}

// TestComposeLaunchSpriteUsesPerStageWidth verifies sub-scope 1 of
// v0.11.5 silhouette polish: each stage paints a rectangle at its own
// Stage.LaunchSpriteWidthPx width. A 6-wide stage emits 6 pixels per
// row; a 2-wide stage emits 2 per row — but #424 floors the rendered
// width at minRenderedStageWidthPx (4), so the 2-wide stage actually
// composes at 4; a mixed-width stack composes both honestly.
func TestComposeLaunchSpriteUsesPerStageWidth(t *testing.T) {
	wide := spacecraft.Stage{LaunchSpriteRowsPx: 2, LaunchSpriteWidthPx: 6, Color: "#FF0000"}
	narrow := spacecraft.Stage{LaunchSpriteRowsPx: 2, LaunchSpriteWidthPx: 2, Color: "#00FF00"}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{wide, narrow}, cmd, basis, 1.0)
	var wideN, narrowN int
	for _, p := range pixels {
		switch string(p.Color) {
		case "#FF0000":
			wideN++
		case "#00FF00":
			narrowN++
		}
	}
	if got, want := wideN, 2*6; got != want {
		t.Errorf("wide stage pixels = %d, want %d (2 rows × 6 wide)", got, want)
	}
	if got, want := narrowN, 2*minRenderedStageWidthPx; got != want {
		t.Errorf("narrow stage pixels = %d, want %d (2 rows × floored width %d)", got, want, minRenderedStageWidthPx)
	}
}

// TestInterStageTaperFiresAboveThreshold (v0.11.5 sub-scope 2):
// two stages both ≥ taperThreshold rows with different widths produce
// a synthetic 1-row band at width round((lower + upper) / 2) in the
// lower stage's colour, sitting between the stage bodies in the
// stack. Widths (6, 4) are both above the #424 rendering floor
// (minRenderedStageWidthPx = 4) so the taper math this test exercises
// stays independent of that floor; the boundary also grows the #424
// stage-separator row (its own, non-lower-coloured pixel), which
// sits ABOVE the taper.
func TestInterStageTaperFiresAboveThreshold(t *testing.T) {
	lower := spacecraft.Stage{LaunchSpriteRowsPx: 10, LaunchSpriteWidthPx: 6, Color: "#FF0000"}
	upper := spacecraft.Stage{LaunchSpriteRowsPx: 10, LaunchSpriteWidthPx: 4, Color: "#00FF00"}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{lower, upper}, cmd, basis, 1.0)
	// Expected counts: lower body = 10×6 = 60, upper body = 10×4 = 40,
	// taper row = round((6+4)/2) = 5 pixels in lower colour, separator
	// row = max(6,4) = 6 pixels in the #424 separator colour.
	const wantTaper = 5
	const wantSep = 6
	wantTotal := 10*6 + 10*4 + wantTaper + wantSep
	if got := len(pixels); got != wantTotal {
		t.Fatalf("got %d total pixels, want %d (60 lower + 40 upper + %d taper + %d separator)", got, wantTotal, wantTaper, wantSep)
	}
	// Count lower-colour pixels and find the highest-y lower pixel —
	// that should be a taper-row pixel sitting above the lower body's
	// top.
	lowerN := 0
	maxLowerY := -1e18
	for _, p := range pixels {
		if string(p.Color) == "#FF0000" {
			lowerN++
			if y := p.OffsetWorld.Dot(basis.Y); y > maxLowerY {
				maxLowerY = y
			}
		}
	}
	if got, want := lowerN, 10*6+wantTaper; got != want {
		t.Errorf("lower-colour pixels = %d, want %d (body + taper)", got, want)
	}
	// Lower body's top row is at y = 9; taper row at y = 10. So the
	// max lower-colour y should be at index 10 (the taper row) — the
	// separator (y = 11, a different colour) doesn't count here.
	if !(maxLowerY > 9.5) {
		t.Errorf("taper must sit ABOVE the lower stage body; maxLowerY=%v, expect > 9.5", maxLowerY)
	}
}

// TestInterStageTaperSuppressedBelowThreshold (v0.11.5 sub-scope 2):
// when one or both stages fall below taperThreshold rows the boundary
// hard-steps — no synthetic taper row is inserted. The #424 stage
// separator is a SEPARATE, unconditional feature (see
// TestComposeLaunchSprite_SeparatorAtEachBoundary) and still fires
// here regardless of the taper threshold.
func TestInterStageTaperSuppressedBelowThreshold(t *testing.T) {
	lower := spacecraft.Stage{LaunchSpriteRowsPx: 5, LaunchSpriteWidthPx: 4, Color: "#FF0000"} // 5 < threshold 6
	upper := spacecraft.Stage{LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 5, Color: "#00FF00"}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{lower, upper}, cmd, basis, 1.0)
	wantSep := 5 // max(lower width 4, upper width 5)
	want := 5*4 + 6*5 + wantSep
	if got := len(pixels); got != want {
		t.Errorf("got %d pixels, want %d (no taper when lower < threshold, but the separator still fires)", got, want)
	}
}

// TestInterStageTaperColourIsLowerStage (v0.11.5 sub-scope 2):
// the synthetic taper row paints in the LOWER stage's colour, so the
// stack reads "stage transitions UP to a narrower top".
func TestInterStageTaperColourIsLowerStage(t *testing.T) {
	lower := spacecraft.Stage{LaunchSpriteRowsPx: 8, LaunchSpriteWidthPx: 4, Color: "#FF0000"}
	upper := spacecraft.Stage{LaunchSpriteRowsPx: 8, LaunchSpriteWidthPx: 2, Color: "#00FF00"}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{lower, upper}, cmd, basis, 1.0)
	// Find pixels with y == 8 (the row immediately above lower's top
	// row at y=7) — those are taper pixels and must all be lower's red.
	for _, p := range pixels {
		y := p.OffsetWorld.Dot(basis.Y)
		if math.Abs(y-8) < 0.01 {
			if string(p.Color) != "#FF0000" {
				t.Errorf("taper-row pixel at y=8 has colour %q, want lower stage %q", string(p.Color), "#FF0000")
			}
		}
	}
}

// TestEngineBellFlaresBottomStage (v0.12 Slice 4): a thrust-bearing
// bottom stage emits a 3-row tapered bell flaring from the throat
// (nearest the body) out to the mouth (at the nozzle exit), all in
// the stage's colour, sitting below the stage base. The multi-row
// taper replaced the v0.11.5 single-row flare. Stage width is
// authored at 2, but #424 floors every resolved stage width at
// minRenderedStageWidthPx (4) — bell geometry goes through that same
// resolver, so the throat here is 4, not 2 (see stageSpriteWidthPx).
func TestEngineBellFlaresBottomStage(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx:  6,
		LaunchSpriteWidthPx: 2,
		Color:               "#FF0000",
		Thrust:              1e6,
	}
	if got, want := EngineBellWidth([]spacecraft.Stage{stage}), 6; got != want {
		t.Errorf("EngineBellWidth = %d, want %d (floored throat 4 + bellExtraWidth 2)", got, want)
	}
	if got, want := EngineBellRows([]spacecraft.Stage{stage}), 3; got != want {
		t.Errorf("EngineBellRows = %d, want %d (mouth-throat ≥ 2 ⇒ tapered)", got, want)
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	bell := ComposeEngineBell([]spacecraft.Stage{stage}, cmd, basis, 1.0)
	// 3 rows: widths 4 + 5 + 6 = 15 pixels.
	if got, want := len(bell), 15; got != want {
		t.Fatalf("bell pixel count = %d, want %d (3 rows: 4+5+6)", got, want)
	}
	// Bucket by row (y = rowAbove in this basis) → width per row.
	widthByRow := map[int]int{}
	for _, p := range bell {
		if string(p.Color) != "#FF0000" {
			t.Errorf("bell pixel colour = %q, want stage colour %q", string(p.Color), "#FF0000")
		}
		y := p.OffsetWorld.Dot(basis.Y)
		if !(y < 0) {
			t.Errorf("bell pixel must sit below stage base (y < 0); got %v", y)
		}
		widthByRow[int(math.Round(y))]++
	}
	// Throat (y=-1, nearest the body) is narrowest; mouth (y=-3, nozzle
	// exit) is widest — a real bell flares toward the exit.
	if widthByRow[-1] != 4 || widthByRow[-2] != 5 || widthByRow[-3] != 6 {
		t.Errorf("taper widths by row = %v, want {-1:4, -2:5, -3:6}", widthByRow)
	}
}

// TestEngineBellRowsGates — the bell stays a single flat row when it
// can't flare (mouth == throat, i.e. a wide stage clamped at bellMaxWidth),
// and is suppressed entirely when there's no bell.
func TestEngineBellRowsGates(t *testing.T) {
	// Width-7 stage: mouth = min(7+2, 7) = 7 = throat → no flare → 1 row.
	wide := spacecraft.Stage{LaunchSpriteRowsPx: 8, LaunchSpriteWidthPx: 7, Thrust: 1e6}
	if got := EngineBellRows([]spacecraft.Stage{wide}); got != 1 {
		t.Errorf("EngineBellRows(width 7) = %d, want 1 (clamped, no room to flare)", got)
	}
	// No thrust → no bell → 0 rows.
	noThrust := spacecraft.Stage{LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 3, Thrust: 0}
	if got := EngineBellRows([]spacecraft.Stage{noThrust}); got != 0 {
		t.Errorf("EngineBellRows(no thrust) = %d, want 0", got)
	}
}

// TestEngineBellSuppressedNoThrust (v0.11.5 sub-scope 3): a pure-
// monoprop bottom stage (Thrust == 0) gets no bell — phantom nozzles
// don't sprout from RCS tugs.
func TestEngineBellSuppressedNoThrust(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx:  6,
		LaunchSpriteWidthPx: 2,
		Color:               "#FF87D7",
		Thrust:              0,
	}
	if got := EngineBellWidth([]spacecraft.Stage{stage}); got != 0 {
		t.Errorf("EngineBellWidth = %d, want 0 (no thrust ⇒ no bell)", got)
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	if bell := ComposeEngineBell([]spacecraft.Stage{stage}, cmd, basis, 1.0); bell != nil {
		t.Errorf("got %d bell pixels for thrust=0 stage, want nil", len(bell))
	}
}

// TestFlameColorMatchesFuelType (v0.11.5 sub-scope 4): each FuelType
// value maps to its catalog-locked palette hex; the bottom stage's
// FuelType drives every EDGE flame pixel's colour. Since #424 floors
// the un-belled fallback width to minRenderedStageWidthPx (4), the
// flame's wider rows are now wide enough to resolve a two-colour
// core (v0.12 Slice 4) — flameCoreColor pixels are expected and
// skipped here; TestComposeFlameTwoColourCore covers the core/edge
// split itself, this test only needs every non-core pixel to carry
// the fuel tint.
func TestFlameColorMatchesFuelType(t *testing.T) {
	cases := []struct {
		fuel string
		want string
	}{
		{spacecraft.FuelTypeKerolox, "#FF7A1F"},
		{spacecraft.FuelTypeHydrolox, "#BFEFFF"},
		{spacecraft.FuelTypeHypergolic, "#FFD96A"},
		{spacecraft.FuelTypeSolid, "#FF4500"},
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	for _, c := range cases {
		stage := spacecraft.Stage{LaunchSpriteRowsPx: 4, FuelType: c.fuel}
		pixels := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, 0.5, 0, 0)
		if len(pixels) == 0 {
			t.Errorf("fuel=%q: expected flame pixels, got none", c.fuel)
			continue
		}
		edgeSeen := false
		for _, p := range pixels {
			if string(p.Color) == string(flameCoreColor) {
				continue
			}
			edgeSeen = true
			if string(p.Color) != c.want {
				t.Errorf("fuel=%q: pixel colour = %q, want %q", c.fuel, string(p.Color), c.want)
				break
			}
		}
		if !edgeSeen {
			t.Errorf("fuel=%q: every pixel was core-coloured, no edge pixel to check", c.fuel)
		}
	}
}

// TestFlameFallsBackToWarningOnUnsetFuelType (v0.11.5 sub-scope 4):
// stages without a FuelType (pre-v0.11.5 saves, RCS-tug, custom
// stacks) keep amber `render.ColorWarning` flame — no regression.
// Core pixels (see TestFlameColorMatchesFuelType) are skipped the
// same way.
func TestFlameFallsBackToWarningOnUnsetFuelType(t *testing.T) {
	stage := spacecraft.Stage{LaunchSpriteRowsPx: 4} // FuelType unset
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, 0.5, 0, 0)
	if len(pixels) == 0 {
		t.Fatal("expected flame pixels, got none")
	}
	edgeSeen := false
	for _, p := range pixels {
		if p.Color == flameCoreColor {
			continue
		}
		edgeSeen = true
		if p.Color != render.ColorWarning {
			t.Errorf("unset FuelType: pixel colour = %q, want render.ColorWarning %q", string(p.Color), string(render.ColorWarning))
			break
		}
	}
	if !edgeSeen {
		t.Error("every pixel was core-coloured, no edge pixel to check")
	}
}

// TestFlameInheritsBellWidth (v0.11.5 sub-scope 3): when bellWidth > 0
// the flame's TOP row paints at bellWidth (the nozzle aperture), then
// tapers down to half-width at the tip — exhaust visibly emerges from
// the nozzle rather than the narrower stage body. v0.11.5-followup
// retuned the flame from a flat rectangle to a cone, so the assertion
// now checks the topmost row's width matches bellWidth.
func TestFlameInheritsBellWidth(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx:  6,
		LaunchSpriteWidthPx: 2,
		Color:               "#FF0000",
		Thrust:              1e6,
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	bellWidth := EngineBellWidth([]spacecraft.Stage{stage})
	flame := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, 0.9, 0, bellWidth)
	// Frame A flame topmost row sits just below the bell. Find the
	// max-Y pixels (topmost row of the cone) and confirm there are
	// bellWidth of them — proving the cone enters at full bell width.
	maxY := -1e18
	for _, p := range flame {
		if y := p.OffsetWorld.Dot(basis.Y); y > maxY {
			maxY = y
		}
	}
	topRowCount := 0
	for _, p := range flame {
		if y := p.OffsetWorld.Dot(basis.Y); y > maxY-0.01 {
			topRowCount++
		}
	}
	if topRowCount != bellWidth {
		t.Errorf("flame top row width = %d, want %d (must inherit bellWidth)", topRowCount, bellWidth)
	}
}

// TestFlameTapersToConeShape (v0.11.5-followup): high-throttle flame
// is at most flameMaxRows = 4 sub-pixel rows and each successive row
// is no wider than the one above it — i.e. the flame strictly tapers
// from the nozzle to the tip. Width at the tip is max(1, topWidth/2).
func TestFlameTapersToConeShape(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx:  6,
		LaunchSpriteWidthPx: 2,
		Thrust:              1e6,
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	bellWidth := EngineBellWidth([]spacecraft.Stage{stage}) // 4 for width=2 stage
	flame := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, 1.0, 0, bellWidth)

	// Bucket pixels by row (rounded screen.Y) so we can inspect the
	// width of each row independently of order.
	rowsByY := map[int]int{}
	for _, p := range flame {
		yBucket := int(math.Round(p.OffsetWorld.Dot(basis.Y)))
		rowsByY[yBucket]++
	}
	if got, want := len(rowsByY), flameMaxRows; got != want {
		t.Fatalf("got %d rows, want %d (high throttle = flameMaxRows)", got, want)
	}
	// Walk rows from top (largest Y, closest to vessel) downward.
	keys := make([]int, 0, len(rowsByY))
	for k := range rowsByY {
		keys = append(keys, k)
	}
	// Sort descending so we go top → tip.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] > keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	tipWidth := bellWidth / 2
	if tipWidth < 1 {
		tipWidth = 1
	}
	if rowsByY[keys[0]] != bellWidth {
		t.Errorf("top row width = %d, want bellWidth = %d", rowsByY[keys[0]], bellWidth)
	}
	if rowsByY[keys[len(keys)-1]] != tipWidth {
		t.Errorf("tip row width = %d, want max(1, bellWidth/2) = %d", rowsByY[keys[len(keys)-1]], tipWidth)
	}
	// Monotonic non-increasing from top to tip.
	for i := 1; i < len(keys); i++ {
		if rowsByY[keys[i]] > rowsByY[keys[i-1]] {
			t.Errorf("row %d (y=%d) width=%d is wider than row above (y=%d) width=%d — cone must taper monotonically",
				i, keys[i], rowsByY[keys[i]], keys[i-1], rowsByY[keys[i-1]])
		}
	}
}

// TestFlameThrottleBinning (v0.11.5-followup): row count scales 2 / 3
// / 4 across the three throttle bins.
func TestFlameThrottleBinning(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx:  6,
		LaunchSpriteWidthPx: 2,
		Thrust:              1e6,
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	bellWidth := EngineBellWidth([]spacecraft.Stage{stage})
	cases := []struct {
		throttle    float64
		wantNRows   int
		description string
	}{
		{0.2, 2, "low bin"},
		{0.5, 3, "mid bin"},
		{0.9, flameMaxRows, "high bin (cap)"},
	}
	for _, c := range cases {
		flame := ComposeFlame([]spacecraft.Stage{stage}, cmd, basis, 1.0, c.throttle, 0, bellWidth)
		rowsByY := map[int]struct{}{}
		for _, p := range flame {
			rowsByY[int(math.Round(p.OffsetWorld.Dot(basis.Y)))] = struct{}{}
		}
		if got := len(rowsByY); got != c.wantNRows {
			t.Errorf("throttle %v (%s): got %d rows, want %d", c.throttle, c.description, got, c.wantNRows)
		}
	}
}

// TestLanderRendersLegsWhenBottomStage (v0.11.5 sub-scope 6): a
// Stages[0] with HasLegs=true emits ≥ 6 sub-pixels splayed about the
// stack axis, with the leg dots straddling the body's width corners
// outward and below the stage base.
func TestLanderRendersLegsWhenBottomStage(t *testing.T) {
	lander := spacecraft.Stage{
		LaunchSpriteRowsPx:  5,
		LaunchSpriteWidthPx: 3,
		Color:               "#5FFF87",
		LaunchSpriteHasLegs: true,
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	legs := ComposeLegs([]spacecraft.Stage{lander}, cmd, basis, 1.0)
	if got := len(legs); got < 6 {
		t.Fatalf("expected ≥ 6 leg sub-pixels, got %d", got)
	}
	var leftN, rightN int
	for _, p := range legs {
		x := p.OffsetWorld.Dot(basis.X)
		y := p.OffsetWorld.Dot(basis.Y)
		if !(y < 0) {
			t.Errorf("leg pixel must sit BELOW stage base (y < 0); got %v", y)
		}
		if x < 0 {
			leftN++
		} else if x > 0 {
			rightN++
		}
		if string(p.Color) != "#5FFF87" {
			t.Errorf("leg colour = %q, want stage colour %q", string(p.Color), "#5FFF87")
		}
	}
	if leftN == 0 || rightN == 0 {
		t.Errorf("legs must straddle stack axis; leftN=%d rightN=%d", leftN, rightN)
	}
	if leftN != rightN {
		t.Errorf("legs must be symmetric about stack axis; leftN=%d rightN=%d", leftN, rightN)
	}
}

// TestLegsSuppressedAboveStagesZero (v0.11.5 sub-scope 6): a stage
// with HasLegs=true that is NOT at Stages[0] gets no legs — only the
// bottom stage's HasLegs flag matters.
func TestLegsSuppressedAboveStagesZero(t *testing.T) {
	booster := spacecraft.Stage{LaunchSpriteRowsPx: 8, LaunchSpriteWidthPx: 4, Color: "#FF8C42"}
	lander := spacecraft.Stage{
		LaunchSpriteRowsPx:  5,
		LaunchSpriteWidthPx: 3,
		Color:               "#5FFF87",
		LaunchSpriteHasLegs: true, // set on upper stage — should be ignored
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	if legs := ComposeLegs([]spacecraft.Stage{booster, lander}, cmd, basis, 1.0); legs != nil {
		t.Errorf("got %d leg pixels for HasLegs upper stage, want nil", len(legs))
	}
}

// TestLegsRotateWithStackDir (v0.11.5 sub-scope 6): under a 45° gravity-
// turn the leg sub-pixels offset along the rotated width-dir basis, not
// the original world basis — so legs lean with the rocket. Verified by
// comparing the same leg's position at vertical vs 45°-tilted cmdWorld.
func TestLegsRotateWithStackDir(t *testing.T) {
	lander := spacecraft.Stage{
		LaunchSpriteRowsPx:  5,
		LaunchSpriteWidthPx: 3,
		Color:               "#5FFF87",
		LaunchSpriteHasLegs: true,
	}
	cmdUp := orbital.Vec3{X: 0, Y: 0, Z: 1}
	cmdTilt := orbital.Vec3{X: 1, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	up := ComposeLegs([]spacecraft.Stage{lander}, cmdUp, basis, 1.0)
	tilt := ComposeLegs([]spacecraft.Stage{lander}, cmdTilt, basis, 1.0)
	if len(up) == 0 || len(tilt) != len(up) {
		t.Fatalf("expected same leg count for both attitudes; up=%d tilt=%d", len(up), len(tilt))
	}
	// At vertical, all leg sub-pixels sit below the corner (y < 0).
	// At 45° tilt, the stack axis swings to (X+Y)/√2 so leg sub-pixels
	// pick up positive-X offset relative to their vertical positions.
	var dxSum float64
	for i := range up {
		dxSum += tilt[i].OffsetWorld.Dot(basis.X) - up[i].OffsetWorld.Dot(basis.X)
	}
	if !(dxSum != 0) {
		t.Errorf("legs failed to rotate with stack direction (dxSum=%v)", dxSum)
	}
}

// TestLaunchSpriteColorOverridesColor (v0.11.5-followup): a stage
// with LaunchSpriteColor set paints the silhouette in that override
// colour while leaving Color (which drives slate HUD identity)
// untouched. Decouples HUD identity from rocket-body identity.
func TestLaunchSpriteColorOverridesColor(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx:  4,
		LaunchSpriteWidthPx: 3,
		Color:               "#FF8C42", // S-IC orange (slate identity)
		LaunchSpriteColor:   "#F5EFE0", // silhouette override (cream)
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{stage}, cmd, basis, 1.0)
	if len(pixels) == 0 {
		t.Fatal("expected sprite pixels, got none")
	}
	for _, p := range pixels {
		if string(p.Color) != "#F5EFE0" {
			t.Errorf("sprite pixel colour = %q, want LaunchSpriteColor override %q (Color %q should not leak through)", string(p.Color), "#F5EFE0", "#FF8C42")
			break
		}
	}
}

// TestLaunchSpriteColorFallsBackToColor (v0.11.5-followup): when
// LaunchSpriteColor is empty, the sprite paints in Color — preserves
// pre-v0.11.5 behaviour for un-catalogued and standalone-loadout stages.
func TestLaunchSpriteColorFallsBackToColor(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx:  4,
		LaunchSpriteWidthPx: 2,
		Color:               "#FFD93D", // no LaunchSpriteColor set
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{stage}, cmd, basis, 1.0)
	if len(pixels) == 0 {
		t.Fatal("expected sprite pixels, got none")
	}
	for _, p := range pixels {
		if string(p.Color) != "#FFD93D" {
			t.Errorf("sprite pixel colour = %q, want fallback to Color %q", string(p.Color), "#FFD93D")
			break
		}
	}
}

// TestEngineBellInheritsLaunchSpriteColor (v0.11.5-followup): the
// engine bell flare uses the same override as the stage body.
func TestEngineBellInheritsLaunchSpriteColor(t *testing.T) {
	stage := spacecraft.Stage{
		LaunchSpriteRowsPx:  6,
		LaunchSpriteWidthPx: 2,
		Color:               "#FF0000",
		LaunchSpriteColor:   "#F5EFE0",
		Thrust:              1e6,
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	bell := ComposeEngineBell([]spacecraft.Stage{stage}, cmd, basis, 1.0)
	if len(bell) == 0 {
		t.Fatal("expected bell pixels, got none")
	}
	for _, p := range bell {
		if string(p.Color) != "#F5EFE0" {
			t.Errorf("bell pixel colour = %q, want LaunchSpriteColor override %q", string(p.Color), "#F5EFE0")
			break
		}
	}
}

// TestComposeLaunchSpriteWidthZeroFallsBackThenFloors verifies BOTH
// generations of the width-resolution fallback stack: a stage with
// LaunchSpriteWidthPx == 0 falls back to defaultSpriteWidthPx (= 2,
// the pre-v0.11.5 universal width — un-catalogued and pre-v0.11.5
// saves), which #424 then floors to minRenderedStageWidthPx (4) like
// every other rendered width. Renamed from
// …DefaultsToTwoWhenWidthZero, which is no longer literally true.
func TestComposeLaunchSpriteWidthZeroFallsBackThenFloors(t *testing.T) {
	if defaultSpriteWidthPx >= minRenderedStageWidthPx {
		t.Fatalf("precondition: defaultSpriteWidthPx (%d) must be below minRenderedStageWidthPx (%d) for this test to prove the floor fires", defaultSpriteWidthPx, minRenderedStageWidthPx)
	}
	stage := spacecraft.Stage{LaunchSpriteRowsPx: 3, Color: "#FFD93D"} // width unset = 0
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	pixels := ComposeLaunchSprite([]spacecraft.Stage{stage}, cmd, basis, 1.0)
	if got, want := len(pixels), 3*minRenderedStageWidthPx; got != want {
		t.Errorf("got %d pixels, want %d (3 rows × floored width %d)", got, want, minRenderedStageWidthPx)
	}
}

// TestComposeCanopy_SitsAboveStack — the deployed-chute canopy paints
// above the top stage (higher screen.Y than every stage pixel at
// vertical climb) and spreads wider than the top stage's body
// (v0.12 Slice 3, ADR 0008).
func TestComposeCanopy_SitsAboveStack(t *testing.T) {
	stages := []spacecraft.Stage{
		{LaunchSpriteRowsPx: 6, LaunchSpriteWidthPx: 3, Color: "#B8C8E0"},
	}
	cmd := orbital.Vec3{X: 0, Y: 0, Z: 1}
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	body := ComposeLaunchSprite(stages, cmd, basis, 1.0)
	canopy := ComposeCanopy(stages, cmd, basis, 1.0)
	if len(canopy) == 0 {
		t.Fatal("ComposeCanopy returned no pixels")
	}
	// Highest body pixel.
	maxBodyY := -1e18
	for _, p := range body {
		if y := p.OffsetWorld.Dot(basis.Y); y > maxBodyY {
			maxBodyY = y
		}
	}
	minCanopyY, maxCanopyX, minCanopyX := 1e18, -1e18, 1e18
	for _, p := range canopy {
		y := p.OffsetWorld.Dot(basis.Y)
		x := p.OffsetWorld.Dot(basis.X)
		if y < minCanopyY {
			minCanopyY = y
		}
		if x > maxCanopyX {
			maxCanopyX = x
		}
		if x < minCanopyX {
			minCanopyX = x
		}
	}
	if minCanopyY <= maxBodyY {
		t.Errorf("canopy bottom (%.2f) should sit above the body top (%.2f)", minCanopyY, maxBodyY)
	}
	// Canopy spans wider than the top stage body — authored width 3,
	// floored to minRenderedStageWidthPx (4) by #424 — by a
	// comfortable margin either way, so this bound holds regardless.
	if span := maxCanopyX - minCanopyX; span <= 2.0 {
		t.Errorf("canopy width span %.2f should exceed the top stage body (2 sub-pixels)", span)
	}
}

// TestComposeCanopy_EmptyStages — defensive: no stages ⇒ no canopy.
func TestComposeCanopy_EmptyStages(t *testing.T) {
	basis := widgets.Basis{
		X: orbital.Vec3{X: 1, Y: 0, Z: 0},
		Y: orbital.Vec3{X: 0, Y: 0, Z: 1},
	}
	if got := ComposeCanopy(nil, orbital.Vec3{Z: 1}, basis, 1.0); got != nil {
		t.Errorf("ComposeCanopy(nil) = %v, want nil", got)
	}
}

// ADR 0059 S1: every fuel type a spawnable stage carries has its own flame
// colour; an unmapped one falls back to the warning amber and is drawn as a
// fault.
func TestEveryFuelTypeHasAFlameColour(t *testing.T) {
	seen := 0
	reported := map[string]bool{}
	for _, id := range spacecraft.LoadoutOrder {
		for _, s := range spacecraft.Loadouts[id].Stages {
			if s.FuelType == "" {
				continue
			}
			seen++
			if _, ok := fuelTypeFlameColor[s.FuelType]; !ok && !reported[s.FuelType] {
				reported[s.FuelType] = true
				t.Errorf("loadout %q stage %q: fuel type %q has no flame colour", id, s.Name, s.FuelType)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no fuel types found: the catalog did not load")
	}
}
