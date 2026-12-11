package screens

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/charmbracelet/lipgloss"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

// SpritePixel is one braille sub-pixel of a composed launch sprite —
// a world-frame offset from the vessel anchor (`c.State.R + bodyPos`)
// plus the color the render path should PlotColored at that position.
// No glyph: braille dots are direction-agnostic, so a tilted rocket
// renders smoothly at any pitch without per-glyph rotation
// (v0.11.3 playtest pivot from ASCII glyphs to braille pixels — see
// designdocs/terminal-space-program/v0.11-plan.md "Resolved at slice-open").
type SpritePixel struct {
	OffsetWorld orbital.Vec3
	Color       lipgloss.Color
}

// defaultSpriteWidthPx is the fallback width used by stages whose
// LaunchSpriteWidthPx is zero (un-catalogued stages, pre-v0.11.5 saves).
// 1 cell = 2 sub-pixel cols, so 2 px = 1 cell wide — the pre-v0.11.5
// universal constant. Per-stage width comes from Stage.LaunchSpriteWidthPx
// (v0.11.5+).
const defaultSpriteWidthPx = 2

// Flame palette (v0.11.5 sub-scope 4). Bottom-stage FuelType drives
// the flame tint; throttle still drives flame length (length-binned
// in ComposeFlame). Unset/empty FuelType falls back to amber
// ColorWarning so un-catalogued and pre-v0.11.5 stages keep their
// original colour. Hex values eyeballed against the existing catalog
// stage colours so e.g. hypergolic doesn't clash with S-IVB's
// `#FFD93D` body fill.
var fuelTypeFlameColor = map[string]lipgloss.Color{
	spacecraft.FuelTypeKerolox:    lipgloss.Color("#FF7A1F"), // orange (F-1, Merlin)
	spacecraft.FuelTypeHydrolox:   lipgloss.Color("#BFEFFF"), // pale cyan (J-2, RS-25, RL-10)
	spacecraft.FuelTypeHypergolic: lipgloss.Color("#FFD96A"), // yellow-amber (LM, SPS)
	spacecraft.FuelTypeSolid:      lipgloss.Color("#FF4500"), // orange-red (SLS SRB)
	spacecraft.FuelTypeArgon:      lipgloss.Color("#9FA8FF"), // blue-violet plasma (Starlink Hall thruster)
	spacecraft.FuelTypeXenon:      lipgloss.Color("#B49FFF"), // violet-blue plasma (Gateway PPE Hall thrusters)
}

// flameColorForFuelType returns the flame tint for the given FuelType,
// falling back to render.ColorWarning when unset or unknown. v0.11.5.
func flameColorForFuelType(fuel string) lipgloss.Color {
	if c, ok := fuelTypeFlameColor[fuel]; ok {
		return c
	}
	return render.ColorWarning
}

// flameCoreColor is the hot-core tint painted down the centre of a wide
// enough flame (v0.12 Slice 4). A warm cream — reads as the white-hot
// Mach-diamond core against the fuel-coloured outer plume, but kept a
// step off pure white so it stays distinct from the cold-white RCS puff
// (the white-vs-coloured contrast CONTEXT.md's RCS Puff entry relies on).
const flameCoreColor = lipgloss.Color("#FFEFC2")

// flameCoreWidth returns the sub-pixel width of the hot core for a flame
// row of total width w: zero below 3 (too narrow to resolve a core, so
// the row stays a single fuel colour), else a thin central third. The
// core narrows with the row as the cone tapers toward the tip. v0.12
// Slice 4.
func flameCoreWidth(w int) int {
	if w < 3 {
		return 0
	}
	return (w + 1) / 3
}

// minRenderedStageWidthPx (issue #424 / ADR 0048 §4) floors every
// resolved stage width at 4 sub-pixel columns (2 terminal cells).
// Below that a stage's rectangle was 1-2 sub-pixel columns wide —
// even snapped vertical (see snapNearVertical) a rectangle that thin
// reads as a scatter of dots rather than a block once braille packs
// it 2-per-cell. This is the single resolver every geometry function
// in this file goes through (body rect, bell throat, taper, legs,
// composedStackMaxWidth), so a stage that renders 4-wide has its
// bell/taper/legs sized off that SAME 4-wide throat — not a phantom
// narrower "as authored" width that would make the ornamentation
// visually disagree with the body it's attached to.
const minRenderedStageWidthPx = 4

// stageSpriteWidthPx resolves the width a stage should render at, with
// the unset-zero fallback to defaultSpriteWidthPx baked in (v0.11.5+),
// then floored to minRenderedStageWidthPx (v0.40 / #424).
func stageSpriteWidthPx(s spacecraft.Stage) int {
	w := s.LaunchSpriteWidthPx
	if w <= 0 {
		w = defaultSpriteWidthPx
	}
	if w < minRenderedStageWidthPx {
		w = minRenderedStageWidthPx
	}
	return w
}

// stageSpriteColor resolves the silhouette colour for a stage:
// LaunchSpriteColor when set, else Color. Decouples slate HUD identity
// (Color) from rocket-body identity (LaunchSpriteColor) so a
// 5-stage Apollo Stack can paint a unified palette without changing
// the per-stage HUD colours. v0.11.5-followup.
func stageSpriteColor(s spacecraft.Stage) lipgloss.Color {
	if s.LaunchSpriteColor != "" {
		return lipgloss.Color(s.LaunchSpriteColor)
	}
	return lipgloss.Color(s.Color)
}

// taperThreshold (v0.11.5) is the minimum LaunchSpriteRowsPx on BOTH
// adjacent stages for an inter-stage boundary to grow a synthetic
// 1-row taper. Below the threshold the boundary hard-steps — the
// catalog author opts in by sizing stages tall enough that taper is
// the natural read of their transition.
const taperThreshold = 6

// Engine-bell gates (v0.11.5 sub-scope 3). The bell is a synthetic
// 1-row flare between Stages[0]'s base and the flame, persistent
// regardless of throttle — it represents nozzle hardware. Bell width
// = min(stages[0].width + 2, bellMaxWidth). Suppressed for tiny
// stages or pure-monoprop bottom stages so an RCS-tug doesn't sprout
// a phantom main-engine nozzle.
const (
	bellMinStageWidth = 2 // Stages[0] LaunchSpriteWidthPx ≥ this for bell
	bellMinStageRows  = 4 // Stages[0] LaunchSpriteRowsPx ≥ this for bell
	bellExtraWidth    = 2 // bell width = stage width + this (clamped)
	bellMaxWidth      = 7 // hard cap so a 5-wide booster doesn't get a 7-wide bell
)

// EngineBellWidth returns the bell width (in sub-pixels) for the
// given stack, or 0 when the bell is suppressed by the gates above.
// v0.11.5 sub-scope 3.
func EngineBellWidth(stages []spacecraft.Stage) int {
	if len(stages) == 0 {
		return 0
	}
	s := stages[0]
	if s.Thrust <= 0 {
		return 0
	}
	if s.LaunchSpriteRowsPx < bellMinStageRows {
		return 0
	}
	width := stageSpriteWidthPx(s)
	if width < bellMinStageWidth {
		return 0
	}
	w := width + bellExtraWidth
	if w > bellMaxWidth {
		w = bellMaxWidth
	}
	return w
}

// bellTaperRows is the height (sub-pixel rows) of a flared engine bell.
// v0.11.5 shipped a single flat row; v0.12 Slice 4 tapers the bell over
// 3 rows from the stage throat out to the nozzle mouth for a more
// authentic flare.
const bellTaperRows = 3

// EngineBellRows returns how many sub-pixel rows the engine bell
// occupies below Stages[0]: 0 when suppressed (see EngineBellWidth),
// bellTaperRows when the mouth is at least 2 sub-pixels wider than the
// stage throat (room for a visible flare), else 1 (a flat row — a wide
// stage whose mouth is clamped at bellMaxWidth has no room to taper).
// The flame anchors below this whole stack. v0.12 Slice 4.
func EngineBellRows(stages []spacecraft.Stage) int {
	mouth := EngineBellWidth(stages)
	if mouth == 0 {
		return 0
	}
	throat := stageSpriteWidthPx(stages[0])
	if mouth-throat >= 2 {
		return bellTaperRows
	}
	return 1
}

// Landing-leg geometry constants (v0.11.5 sub-scope 6). Legs splay
// outward by legSpreadX sub-pixels along the width axis and downward
// by legSpreadY sub-pixels along the negative stack axis from each
// of Stages[0]'s bottom corners. Mirrored about the stack axis so a
// width-3 stage gets symmetric legs from (xPx=-1, row=0) and
// (xPx=+1, row=0). The foot pad is one extra sub-pixel beyond the
// leg's foot to give a visible base.
const (
	legSpreadX = 2 // outward in width axis (sub-pixels)
	legSpreadY = 3 // downward in stack axis (sub-pixels)
	legNDots   = 4 // interpolated dots along each leg, foot inclusive
)

// ComposeLegs paints landing-leg sub-pixels for Stages[0] when
// LaunchSpriteHasLegs is set, returning nil otherwise. Legs sit
// around the engine bell — bell occupies the centre, legs splay to
// the sides — so the exhaust visually fires through the gap between
// them. Painted in Stages[0].Color, geometry defined in the
// (stack-dir, width-dir) basis so legs rotate with the rocket
// through gravity turns. v0.11.5 sub-scope 6.
func ComposeLegs(stages []spacecraft.Stage, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64) []SpritePixel {
	if len(stages) == 0 || !stages[0].LaunchSpriteHasLegs {
		return nil
	}
	s := stages[0]
	width := stageSpriteWidthPx(s)
	pxSize := scaleMPerPx
	stackX, stackY := stackDirScreen(cmdWorld, basis)
	widthX, widthY := stackY, -stackX
	color := stageSpriteColor(s)

	emit := func(rowAbove, xPx float64) SpritePixel {
		screenSX := rowAbove*pxSize*stackX + xPx*pxSize*widthX
		screenSY := rowAbove*pxSize*stackY + xPx*pxSize*widthY
		offset := basis.X.Scale(screenSX).Add(basis.Y.Scale(screenSY))
		return SpritePixel{OffsetWorld: offset, Color: color}
	}

	pixels := make([]SpritePixel, 0, 2*(legNDots+1))
	for _, sign := range [...]float64{-1, +1} {
		xCorner := sign * float64(width-1) / 2.0
		// Leg dots: nDots evenly spaced along the leg from the corner
		// (d=1) out to the foot (d=legNDots).
		for d := 1; d <= legNDots; d++ {
			frac := float64(d) / float64(legNDots)
			xPx := xCorner + sign*float64(legSpreadX)*frac
			rowAbove := -float64(legSpreadY) * frac
			pixels = append(pixels, emit(rowAbove, xPx))
		}
		// Foot pad: 1 extra sub-pixel further outward at the foot's
		// row level — gives a visible 2-px foot rather than a leg
		// tapering to a single point.
		footX := xCorner + sign*float64(legSpreadX+1)
		footY := -float64(legSpreadY)
		pixels = append(pixels, emit(footY, footX))
	}
	return pixels
}

// ComposeEngineBell paints the engine-bell flare below Stages[0]'s base
// in Stages[0]'s colour. v0.12 Slice 4: a multi-row taper (EngineBellRows
// rows) flaring linearly from the stage throat at the top (rowAbove −1,
// nearest the body) out to the mouth width (EngineBellWidth) at the
// bottom (the nozzle exit). A single-row bell (EngineBellRows == 1)
// reproduces the v0.11.5 flat flare at the mouth width. Returns nil when
// the bell is suppressed.
func ComposeEngineBell(stages []spacecraft.Stage, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64) []SpritePixel {
	rows := EngineBellRows(stages)
	if rows == 0 {
		return nil
	}
	mouth := EngineBellWidth(stages)
	throat := stageSpriteWidthPx(stages[0])
	pxSize := scaleMPerPx
	stackX, stackY := stackDirScreen(cmdWorld, basis)
	widthX, widthY := stackY, -stackX
	color := stageSpriteColor(stages[0])

	var pixels []SpritePixel
	for r := 0; r < rows; r++ {
		// r = 0 is the top row (rowAbove −1, throat width); r = rows-1 is
		// the bottom (nozzle exit, mouth width). Linear flare in between.
		rowAbove := -1.0 - float64(r)
		w := mouth
		if rows > 1 {
			w = int(math.Round(float64(throat) + float64(mouth-throat)*float64(r)/float64(rows-1)))
		}
		for col := 0; col < w; col++ {
			xPx := float64(col) - float64(w-1)/2.0
			screenSX := rowAbove*pxSize*stackX + xPx*pxSize*widthX
			screenSY := rowAbove*pxSize*stackY + xPx*pxSize*widthY
			offset := basis.X.Scale(screenSX).Add(basis.Y.Scale(screenSY))
			pixels = append(pixels, SpritePixel{
				OffsetWorld: offset,
				Color:       color,
			})
		}
	}
	return pixels
}

// ComposeLaunchSprite builds the composed-from-stages rocket sprite
// as a list of braille sub-pixels. Stages stack bottom-to-top from
// Stages[0] along the projection of cmdWorld into the chase-cam
// basis (so a gravity-turned rocket leans visibly); each stage
// contributes a `width × Stage.LaunchSpriteRowsPx` filled
// rectangle of pixels in the stage's catalog color, where width
// resolves per-stage from Stage.LaunchSpriteWidthPx (v0.11.5+;
// zero falls back to defaultSpriteWidthPx). Returns nil when no
// stage has a non-zero LaunchSpriteRowsPx — caller falls back to
// the vessel's single Glyph render.
//
// Each "pixel" is one braille sub-cell dot (`scaleMPerPx` metres
// across); the canvas's PlotColored accumulates dots per cell and
// renders the resulting braille char.
//
// seams (ADR 0053 "Settled here" item 1) are the stage indices where a docked
// component begins, ascending (sim.DockSeams of a composite; none for a lone
// vessel). Each docked component above a seam is drawn NOSE TO THE SEAM,
// flipped: its stages run in reverse order up the stack, so the joined picture
// is the two hulls as they sat the tick before the dock. The total height is
// shortened by what each seam's gap gives up (joinSeamGaps), which is what
// sim.StackLengthM says, so the nose, and the port on it, stay where sim puts them.
func ComposeLaunchSprite(stages []spacecraft.Stage, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64, seams ...int) []SpritePixel {
	return composeLaunchSprite(stages, cmdWorld, basis, scaleMPerPx, false, seams)
}

// ComposeLaunchSpriteBanded is ComposeLaunchSprite for the solid looks (#1103):
// every engined stage gets a dark interstage and engine section (bandedRects).
func ComposeLaunchSpriteBanded(stages []spacecraft.Stage, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64, seams ...int) []SpritePixel {
	return composeLaunchSprite(stages, cmdWorld, basis, scaleMPerPx, true, seams)
}

func composeLaunchSprite(stages []spacecraft.Stage, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64, banded bool, seams []int) []SpritePixel {
	pxSize := scaleMPerPx // one braille sub-pixel = scaleMPerPx world metres
	stackX, stackY := stackDirScreen(cmdWorld, basis)
	// Width axis: perpendicular to stack in screen, rotated −90° so
	// col 0 sits LEFT of col 1 (pinned by
	// TestComposeLaunchSprite_Col0LeftOfCol1).
	widthX, widthY := stackY, -stackX

	var pixels []SpritePixel
	rects := launchStackLayout(stages)
	if banded {
		rects = bandedRects(rects, stages)
	}
	for _, r := range flipDockedBlocks(rects, seams) {
		first, last := 0, r.rows
		if r.kind == rectSeam {
			first, last = 0, 1
		}
		for row := first; row < last; row++ {
			rowAbove := float64(row+r.rowBase) + r.shiftRows
			if r.kind == rectSeam {
				rowAbove = r.seamLineRow()
			}
			for col := 0; col < r.width; col++ {
				xPx := float64(col) - float64(r.width-1)/2.0
				screenSX := rowAbove*pxSize*stackX + xPx*pxSize*widthX
				screenSY := rowAbove*pxSize*stackY + xPx*pxSize*widthY
				offset := basis.X.Scale(screenSX).Add(basis.Y.Scale(screenSY))
				if r.xOffset != 0 {
					offset = offset.Add(sideShift(r.xOffset, pxSize, widthX, widthY, basis))
				}
				pixels = append(pixels, SpritePixel{
					OffsetWorld: offset,
					Color:       r.color,
				})
			}
		}
	}
	if len(pixels) == 0 {
		return nil
	}
	return pixels
}

// flipDockedBlocks reflects every docked block of a composed stack nose to
// the seam below it. A block is the run of rects whose stage index falls in
// [seams[k], seams[k+1]) (the last one runs to the top), minus the trailing
// taper/separator rects of its last stage, which are the gap to the NEXT
// block and stay put. Rows within a block mirror: a rect at rowBase rb, n
// rows tall, in a block spanning [lo, hi) lands at lo + (hi - rb - n):
// its distance from the block's top becomes its distance from the block's
// bottom. The gap at each seam becomes one rectSeam (joinSeamGaps). The
// rects are returned as a copy; seams out of range or non-ascending are
// ignored.
func flipDockedBlocks(rects []stackRect, seams []int) []stackRect {
	if len(seams) == 0 {
		return rects
	}
	out := append([]stackRect(nil), rects...)
	for k, start := range seams {
		end := math.MaxInt
		if k+1 < len(seams) {
			end = seams[k+1]
		}
		if start <= 0 || end <= start {
			continue
		}
		inBlock := func(r stackRect) bool {
			if r.stage < start || r.stage >= end {
				return false
			}
			// The gap above the block's last stage (taper/separator to the
			// next block) belongs to the seam, not the block.
			return !(k+1 < len(seams) && r.stage == end-1 && (r.kind == rectTaper || r.kind == rectSeparator))
		}
		lo, hi := math.MaxInt, 0
		for _, r := range out {
			if inBlock(r) {
				if r.rowBase < lo {
					lo = r.rowBase
				}
				if top := r.rowBase + r.rows; top > hi {
					hi = top
				}
			}
		}
		if hi <= lo {
			continue
		}
		for i, r := range out {
			if inBlock(r) {
				out[i].rowBase = lo + (hi - r.rowBase - r.rows)
			}
		}
	}
	return joinSeamGaps(out, seams)
}

// joinSeamGaps replaces the taper/separator rects in the gap below each seam
// with one rectSeam, in dockSeamColor: the renderers draw it as a thin line
// across the middle of the gap, so the joint reads as a joint, not an adapter.
// The gap itself shrinks to sim.DockSeamGapM: every rect above it takes the
// difference as a negative shiftRows (cumulative over seams), the same amount
// sim.StackLengthM takes off the stack.
func joinSeamGaps(rects []stackRect, seams []int) []stackRect {
	out := rects[:0:0]
	seamAt := map[int]int{} // lower stage index -> index of its rectSeam in out
	for _, r := range rects {
		if (r.kind != rectTaper && r.kind != rectSeparator) || !slices.Contains(seams, r.stage+1) {
			out = append(out, r)
			continue
		}
		i, ok := seamAt[r.stage]
		if !ok {
			seamAt[r.stage] = len(out)
			out = append(out, stackRect{stage: r.stage, kind: rectSeam, rowBase: r.rowBase, rows: r.rows, width: r.width, color: dockSeamColor()})
			continue
		}
		j := &out[i]
		top := max(j.rowBase+j.rows, r.rowBase+r.rows)
		j.rowBase = min(j.rowBase, r.rowBase)
		j.rows = top - j.rowBase
		j.width = max(j.width, r.width)
	}
	for _, g := range slices.Clone(out) {
		if g.kind != rectSeam {
			continue
		}
		shrink := float64(g.rows) - seamGapRows
		for i := range out {
			if out[i].rowBase >= g.rowBase+g.rows {
				out[i].shiftRows -= shrink
			}
		}
	}
	return out
}

// seamGapRows is sim.DockSeamGapM in sprite rows.
const seamGapRows = sim.DockSeamGapM / vesselSubPixelM

// seamLineRow is where a rectSeam's line sits: the middle of the shrunken gap,
// which starts half a row below the gap's first row.
func (r stackRect) seamLineRow() float64 {
	return float64(r.rowBase) + r.shiftRows - 0.5 + seamGapRows/2
}

// tailRows is the rect's bottom in rows, shift included.
func (r stackRect) tailRows() float64 { return float64(r.rowBase) + r.shiftRows }

// stackRectKind says what a stackRect is: a stage body, the inter-stage
// taper band, or the dark separator row.
type stackRectKind int

const (
	rectBody stackRectKind = iota
	rectTaper
	rectSeparator
	// rectSide is one of the two columns of a marked booster stage (ADR 0058
	// decision 10), drawn beside the stage above at xOffset from the axis.
	rectSide
	// rectSeam is the gap below a dock seam (joinSeamGaps), drawn as a
	// thin line at the centre of the shrunken gap (seamLineRow).
	rectSeam
)

// stackRect is one filled rectangle of the composed launch sprite:
// rowBase sub-pixel rows above the stack's bottom, rows tall, width wide,
// centred on the stack axis. stage is the index into the stage slice the
// rectangle belongs to (a taper or separator belongs to the LOWER stage).
type stackRect struct {
	stage   int
	kind    stackRectKind
	rowBase int
	rows    int
	width   int
	color   lipgloss.Color
	// shiftRows moves the rect down (negative) by what the dock seams below
	// it gave up (joinSeamGaps). Zero for a stack with no seams.
	shiftRows float64
	// xOffset shifts the rect's centre off the stack axis (rectSide only).
	xOffset float64
}

// launchStackLayout is the single place that decides where every stage,
// taper and separator sits in the composed rocket. ComposeLaunchSprite (the
// launch view and Proximity view) emits pixels from it, composedStackRows
// takes its height from it, and the VAB picture (#596) reads the per-stage
// spans from it, so the three can never disagree about the drawing.
//
// Stages with LaunchSpriteRowsPx <= 0 are skipped. Inter-stage taper
// (v0.11.5 sub-scope 2): when both adjacent stages have LaunchSpriteRowsPx
// >= taperThreshold, a 1-row band in the lower stage's colour at
// round((lower.width + upper.width) / 2). Stage separator (issue #424 /
// ADR 0048 §4): an unconditional 1-row dark band between two drawn stages,
// wide enough to cap both. A stage whose colour equals the stage below it
// is shaded darker so adjacent blocks always read as two (#596: parts-built
// stages of one chemistry share a colour), but only when at least one of the
// two is parts-built (LaunchSpriteDerived): authored catalog stages paint
// exactly their authored colour.
func launchStackLayout(stages []spacecraft.Stage) []stackRect {
	var out []stackRect
	rowOffset := 0
	var prevColor lipgloss.Color
	var prevDerived bool
	for i, s := range stages {
		if s.LaunchSpriteRowsPx <= 0 {
			continue
		}
		if pair := boosterPairAt(stages, i); pair {
			// ADR 0058 decision 10: a marked stage draws as two columns beside
			// the stage above, base level with it. It takes no height of its
			// own and grows no taper or separator, so the stack above starts
			// where it would have without the boosters.
			colW := boosterColumnWidthPx(s)
			off := float64(stageSpriteWidthPx(stages[i+1]))/2 + float64(colW)/2 + 1
			for _, sign := range [...]float64{-1, +1} {
				out = append(out, stackRect{stage: i, kind: rectSide, rowBase: rowOffset, rows: s.LaunchSpriteRowsPx, width: colW, color: stageSpriteColor(s), xOffset: sign * off})
			}
			continue
		}
		width := stageSpriteWidthPx(s)
		color := stageSpriteColor(s)
		if prevColor != "" && color == prevColor && (prevDerived || s.LaunchSpriteDerived) {
			color = shadeHex(color, adjacentShade)
		}
		prevColor = color
		prevDerived = s.LaunchSpriteDerived
		out = append(out, stackRect{stage: i, kind: rectBody, rowBase: rowOffset, rows: s.LaunchSpriteRowsPx, width: width, color: color})
		rowOffset += s.LaunchSpriteRowsPx
		if i+1 < len(stages) && taperRowBetween(s, stages[i+1]) > 0 {
			upWidth := stageSpriteWidthPx(stages[i+1])
			taperWidth := (width + upWidth + 1) / 2 // round half-up
			out = append(out, stackRect{stage: i, kind: rectTaper, rowBase: rowOffset, rows: 1, width: taperWidth, color: color})
			rowOffset++
		}
		if i+1 < len(stages) && separatorRowBetween(s, stages[i+1]) > 0 {
			upWidth := stageSpriteWidthPx(stages[i+1])
			sepWidth := width
			if upWidth > sepWidth {
				sepWidth = upWidth
			}
			out = append(out, stackRect{stage: i, kind: rectSeparator, rowBase: rowOffset, rows: 1, width: sepWidth, color: stageSeparatorColor()})
			rowOffset++
		}
	}
	return out
}

// Stage bands (#1103, ADR 0075 decision 4). A stage with an engine and at least
// bandMinRows rows paints a dark interstage at its top (a tenth of its rows,
// at least 1) and a darker-still engine section at its bottom (a fifth, at
// least 1), in shades of the stage's own colour. Both come from the stage's
// own LaunchSpriteRowsPx, so a taller stage gets taller bands.
const (
	bandMinRows        = 8
	interstageShade    = 0.85
	engineSectionShade = 0.7
)

// bandedRects splits each engined body or booster-column rect into engine
// section (bottom), plain hull and interstage (top), keeping the stage index
// and rowBase arithmetic so flipDockedBlocks mirrors the pieces as it does the
// whole. Stages without an engine, and short ones, pass through unchanged.
func bandedRects(rects []stackRect, stages []spacecraft.Stage) []stackRect {
	out := make([]stackRect, 0, len(rects)+4)
	for _, r := range rects {
		if (r.kind != rectBody && r.kind != rectSide) || r.rows < bandMinRows || stages[r.stage].Thrust <= 0 {
			out = append(out, r)
			continue
		}
		top := max(1, r.rows/10)
		bot := max(1, r.rows/5)
		eng, mid, inter := r, r, r
		eng.rows, eng.color = bot, shadeHex(r.color, engineSectionShade)
		mid.rowBase, mid.rows = r.rowBase+bot, r.rows-bot-top
		inter.rowBase, inter.rows, inter.color = r.rowBase+r.rows-top, top, shadeHex(r.color, interstageShade)
		out = append(out, eng, mid, inter)
	}
	return out
}

// adjacentShade is how much darker (fraction toward black) a stage is
// painted when the stage below it has the same colour.
const adjacentShade = 0.28

// shadeHex darkens a #RRGGBB colour by frac toward black. Anything that is
// not a 7-char hex colour is returned unchanged.
func shadeHex(c lipgloss.Color, frac float64) lipgloss.Color {
	s := string(c)
	if len(s) != 7 || s[0] != '#' {
		return c
	}
	var rgb [3]int
	for i := 0; i < 3; i++ {
		v, err := strconv.ParseUint(s[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return c
		}
		rgb[i] = int(math.Round(float64(v) * (1 - frac)))
	}
	return lipgloss.Color(fmt.Sprintf("#%02X%02X%02X", rgb[0], rgb[1], rgb[2]))
}

// Canopy geometry constants (v0.12 Slice 3, ADR 0008). A deployed
// parachute paints a synthetic braille dome above the top stage,
// connected by a short shroud-line gap — reusing the (stack-dir,
// width-dir) basis seam the bell / legs / flame already use so the
// canopy leans with the vessel through any attitude.
const (
	canopyGapRows    = 2  // shroud-line rows between the capsule top and canopy skirt
	canopyRows       = 3  // dome height in sub-pixels
	canopyMinWidth   = 5  // skirt width floor (sub-pixels)
	canopyMaxWidth   = 11 // skirt width cap so a wide stack doesn't get an absurd canopy
	canopyShroudDots = 3  // interpolated dots per shroud line
)

// canopyColor is the canopy tint — a pale off-white that reads as
// fabric against the metal stage bodies and the coloured flame.
const canopyColor = lipgloss.Color("#F5F0E0")

// taperRowBetween returns the number of synthetic inter-stage taper
// rows painted between two vertically-adjacent stages: 1 when both
// clear taperThreshold, else 0. The single source of truth for the
// taper rule, shared by ComposeLaunchSprite (which emits the taper
// band) and composedStackRows (which only needs the height) so the two
// can't drift — if they disagreed, ComposeCanopy would anchor at the
// wrong height. v0.12 Slice 3 (ADR 0008).
func taperRowBetween(lower, upper spacecraft.Stage) int {
	if lower.LaunchSpriteRowsPx >= taperThreshold && upper.LaunchSpriteRowsPx >= taperThreshold {
		return 1
	}
	return 0
}

// stageSeparatorColor (issue #424 / ADR 0048 §4) is the dark boundary
// line ComposeLaunchSprite paints between every pair of adjacent
// rendered stages. Reuses render.ColorDim — already the tower/pad
// "this is inert structure" vocabulary (see drawLaunchTower's former
// use, now launchTowerColor) — rather than inventing a near-black
// tone that could round to the terminal's own background under
// 256-colour quantization and vanish outright. A function, not a
// cached package var: render.ColorDim is itself a live theme setting
// (applyUIOverrides can reassign it after this package's vars have
// already initialized), so caching its value at init time would
// freeze the separator at the DEFAULT dim colour even when the
// player's theme overrides "dim" — read it fresh on every call, same
// as every other render.ColorDim call site in this file.
func stageSeparatorColor() lipgloss.Color {
	return render.ColorDim
}

// dockSeamColor paints the joint line between two docked hulls (the 0.6 m gap
// the undock releases them apart by), so the joint reads as a joint. The
// target green, which the DOCK READY callout already uses for "joined at the
// port". Read fresh for the same theme reason as stageSeparatorColor.
func dockSeamColor() lipgloss.Color {
	return render.ColorTarget
}

// separatorRowBetween returns 1 whenever `upper` is itself a rendered
// stage (LaunchSpriteRowsPx > 0), else 0. Unlike taperRowBetween this
// is unconditional — every boundary between two drawn stages gets a
// separator regardless of height — so it's a distinct predicate, not
// a threshold variant of the taper rule. Shared by ComposeLaunchSprite
// (emits the row) and composedStackRows (needs only the height) so
// the two can't drift, same discipline as taperRowBetween.
func separatorRowBetween(lower, upper spacecraft.Stage) int {
	if upper.LaunchSpriteRowsPx > 0 {
		return 1
	}
	return 0
}

// composedStackRows returns the total sub-pixel height of the composed
// launch sprite, including inter-stage taper AND separator rows —
// mirrors the rowOffset accumulation in ComposeLaunchSprite so
// ComposeCanopy can anchor itself just above the top stage.
func composedStackRows(stages []spacecraft.Stage) int {
	rows := 0
	for _, r := range launchStackLayout(stages) {
		if top := r.rowBase + r.rows; top > rows {
			rows = top
		}
	}
	return rows
}

// sideShift is the world offset of x sub-pixels along the width axis. Side
// rects and booster flames add it after the axis-centred offset is built,
// leaving that arithmetic (and so every serial sprite's bits) untouched.
func sideShift(x, pxSize, widthX, widthY float64, basis widgets.Basis) orbital.Vec3 {
	return basis.X.Scale(x * pxSize * widthX).Add(basis.Y.Scale(x * pxSize * widthY))
}

// boosterPairAt reports whether stages[i] draws as two side columns: it is
// marked LitWithAbove and the stage above it is drawn (a lone marked stage,
// such as a dropped booster half, is an ordinary column).
func boosterPairAt(stages []spacecraft.Stage, i int) bool {
	return stages[i].LitWithAbove && stages[i].LaunchSpriteRowsPx > 0 &&
		i+1 < len(stages) && stages[i+1].LaunchSpriteRowsPx > 0
}

// boosterColumnWidthPx is one side column's width: max(1, authored/2), taken
// before the 4-px floor (SRB 5 -> 2, a 3-wide liquid booster -> 1).
func boosterColumnWidthPx(s spacecraft.Stage) int {
	w := s.LaunchSpriteWidthPx
	if w <= 0 {
		w = defaultSpriteWidthPx
	}
	return max(1, w/2)
}

// coreStages is the stack the bell and the core flame belong to: past the
// marked booster stage when the bottom stage draws as a pair, else the stack
// itself (Stages[0] owns the bell and flame, as ever).
func coreStages(stages []spacecraft.Stage) []spacecraft.Stage {
	if len(stages) > 1 && boosterPairAt(stages, 0) {
		return stages[1:]
	}
	return stages
}

// composedStackMaxWidth returns the widest stage body (sub-pixels) among
// the stages that contribute to the composed sprite (LaunchSpriteRowsPx >
// 0), or 0 when none do. Paired with composedStackRows to size the
// sprite's on-screen footprint for the glyph-floor check in
// drawComposedRocket (v0.16). Bell/legs/canopy can extend slightly wider,
// but the body width is what governs whether the silhouette resolves above
// a single cell.
func composedStackMaxWidth(stages []spacecraft.Stage) int {
	maxW := 0
	for _, r := range launchStackLayout(stages) {
		if w := int(2*math.Abs(r.xOffset)) + r.width; w > maxW {
			maxW = w
		}
	}
	return maxW
}

// vesselSpriteBelowCellFloor reports whether the composed launch sprite for
// stages, at the given chase-cam scale (metres per braille pixel — the
// reciprocal of renderScene's canvas SetScale), would render no larger than
// a single terminal cell (canvasCellPxW×canvasCellPxH braille sub-pixels).
// Past that floor the silhouette collapses to one or two lit dots, so the
// caller paints the vessel's glyph instead (v0.16). Returns false when
// there is no composed sprite (rows == 0) or scale is non-positive, leaving
// the existing nil-sprite / guard paths in control. The sub-pixel stride is
// the fixed vesselSubPixelM, so the on-screen footprint is
// rows·vesselSubPixelM / scaleMPerPx braille pixels tall.
func vesselSpriteBelowCellFloor(stages []spacecraft.Stage, scaleMPerPx float64) bool {
	rows := composedStackRows(stages)
	if rows <= 0 || scaleMPerPx <= 0 {
		return false
	}
	pxPerM := 1.0 / scaleMPerPx
	heightPx := float64(rows) * vesselSubPixelM * pxPerM
	widthPx := float64(composedStackMaxWidth(stages)) * vesselSubPixelM * pxPerM
	return heightPx <= canvasCellPxH && widthPx <= canvasCellPxW
}

// ComposeCanopy paints a deployed-parachute canopy above the top stage:
// a 3-row braille dome at canopyWidth, plus two converging shroud lines
// bridging the canopyGapRows gap down to the top stage's shoulders.
// Geometry is defined in the (stack-dir, width-dir) basis so the canopy
// leans with the vessel through gravity turns, like the bell / legs.
// The caller gates this on craft.ChuteState == ChuteDeployed. Returns
// nil when there is no composed stack to sit above. v0.12 Slice 3
// (ADR 0008).
func ComposeCanopy(stages []spacecraft.Stage, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64) []SpritePixel {
	totalRows := composedStackRows(stages)
	if totalRows == 0 {
		return nil
	}
	topWidth := stageSpriteWidthPx(stages[len(stages)-1])

	canopyW := topWidth*2 + 3
	if canopyW < canopyMinWidth {
		canopyW = canopyMinWidth
	}
	if canopyW > canopyMaxWidth {
		canopyW = canopyMaxWidth
	}

	pxSize := scaleMPerPx
	stackX, stackY := stackDirScreen(cmdWorld, basis)
	widthX, widthY := stackY, -stackX
	emit := func(rowAbove, xPx float64) SpritePixel {
		screenSX := rowAbove*pxSize*stackX + xPx*pxSize*widthX
		screenSY := rowAbove*pxSize*stackY + xPx*pxSize*widthY
		offset := basis.X.Scale(screenSX).Add(basis.Y.Scale(screenSY))
		return SpritePixel{OffsetWorld: offset, Color: canopyColor}
	}

	baseRow := float64(totalRows + canopyGapRows) // canopy skirt sits here
	var pixels []SpritePixel
	// Dome: narrows toward the top (a rounded canopy) — widest at the
	// skirt (r=0), losing 2 sub-pixels of width per row up.
	for r := 0; r < canopyRows; r++ {
		w := canopyW - 2*r
		if w < 1 {
			w = 1
		}
		rowAbove := baseRow + float64(r)
		for col := 0; col < w; col++ {
			xPx := float64(col) - float64(w-1)/2.0
			pixels = append(pixels, emit(rowAbove, xPx))
		}
	}
	// Shroud lines: two lines from the canopy skirt corners down to the
	// top stage's shoulder corners across the gap.
	skirtX := float64(canopyW-1) / 2.0
	shoulderX := float64(topWidth-1) / 2.0
	for _, sign := range [...]float64{-1, +1} {
		for d := 1; d <= canopyShroudDots; d++ {
			frac := float64(d) / float64(canopyShroudDots+1) // 0<frac<1 along the gap
			rowAbove := baseRow - frac*float64(canopyGapRows)
			xPx := sign * (skirtX + frac*(shoulderX-skirtX))
			pixels = append(pixels, emit(rowAbove, xPx))
		}
	}
	return pixels
}

// flameMaxRows is the cap on flame height in sub-pixel rows
// (v0.11.5-followup). Replaces the pre-followup 12-row max — a tall
// rectangle read as a clunky bar of exhaust; capping at 4 and tapering
// the width (see ComposeFlame) gives a basic-cone silhouette that
// scales by throttle without dominating the canvas.
const flameMaxRows = 4

// ComposeFlame builds exhaust-flame pixels extending below Stages[0]
// along the -cmdWorld direction as a basic cone tapering from the
// nozzle width at the top to half that width at the tip. Width and
// starting row depend on whether the engine bell is rendered:
//
//   - bellWidth > 0: top row paints at bellWidth, starts at
//     rowAbove = -2 (the bell occupies rowAbove = -1).
//   - bellWidth == 0: top row paints at Stages[0]'s resolved width
//     and starts at rowAbove = -1 (un-belled fallback path).
//
// Row count is throttle-binned, capped at flameMaxRows = 4:
//
//   - throttle ≤ 0 or no stages: returns nil.
//   - 0 < throttle ≤ 1/3: 2 sub-pixel rows.
//   - 1/3 < throttle ≤ 2/3: 3 sub-pixel rows.
//   - 2/3 < throttle:      4 sub-pixel rows.
//
// Width tapers linearly across rows from the top (top width) to
// max(1, topWidth/2) at the tip — basic cone shape, centred on the
// stack axis. frameIdx selects one of two pulse offsets — frame B
// shifts the flame 1 sub-pixel further from the engine so the dot
// pattern in each braille cell visibly repaints at the ~100 ms
// wall-clock cadence. Colour comes from Stages[0].FuelType via
// flameColorForFuelType (v0.11.5 sub-scope 4); unset falls back to
// render.ColorWarning.
func ComposeFlame(stages []spacecraft.Stage, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64, throttle float64, frameIdx int, bellWidth int) []SpritePixel {
	if throttle <= 0 || len(stages) == 0 {
		return nil
	}
	topWidth := bellWidth
	topRow := -1.0
	if topWidth == 0 {
		// Un-belled: flame attaches directly under the stage base.
		topWidth = stageSpriteWidthPx(stages[0])
	} else {
		// Belled: the flame starts just below the whole bell stack, whose
		// height (1 or bellTaperRows) the bell renderer owns — keep the
		// two in lockstep so the flame doesn't float or overlap the bell.
		topRow = -1.0 - float64(EngineBellRows(stages))
	}
	return flameCone(topWidth, topRow, 0, flameColorForFuelType(stages[0].FuelType), cmdWorld, basis, scaleMPerPx, throttle, frameIdx)
}

// ComposeBoosterFlames paints the two side-column flames of a marked bottom
// stage (ADR 0058 decision 10), each in the booster's fuel colour, under its
// own column. throttle is the booster group's (1 for solids), so the flame
// follows its own group, not the core's. Nil when the bottom stage is not
// drawn as a pair or throttle <= 0.
func ComposeBoosterFlames(stages []spacecraft.Stage, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx float64, throttle float64, frameIdx int) []SpritePixel {
	if len(stages) == 0 || !boosterPairAt(stages, 0) || throttle <= 0 {
		return nil
	}
	colW := boosterColumnWidthPx(stages[0])
	off := float64(stageSpriteWidthPx(stages[1]))/2 + float64(colW)/2 + 1
	color := flameColorForFuelType(stages[0].FuelType)
	var out []SpritePixel
	for _, sign := range [...]float64{-1, +1} {
		out = append(out, flameCone(colW, -1, sign*off, color, cmdWorld, basis, scaleMPerPx, throttle, frameIdx)...)
	}
	return out
}

// flameCone is the cone ComposeFlame documents, from its parts: topWidth wide
// at topRow (rows above the base, negative below), centred xOff sub-pixels
// off the stack axis, in color.
func flameCone(topWidth int, topRow, xOff float64, flameColor lipgloss.Color, cmdWorld orbital.Vec3, basis widgets.Basis, scaleMPerPx, throttle float64, frameIdx int) []SpritePixel {
	var nRows int
	switch {
	case throttle <= 1.0/3.0:
		nRows = 2
	case throttle <= 2.0/3.0:
		nRows = 3
	default:
		nRows = flameMaxRows
	}

	pxSize := scaleMPerPx
	stackX, stackY := stackDirScreen(cmdWorld, basis)
	widthX, widthY := stackY, -stackX
	tipWidth := topWidth / 2
	if tipWidth < 1 {
		tipWidth = 1
	}

	// Frame B shifts flame 1 sub-pixel further from engine base so
	// the cells repaint their braille dot pattern between frames at
	// the 100 ms cadence.
	frameShift := 0.0
	if frameIdx%2 == 1 {
		frameShift = 1.0
	}

	pixels := make([]SpritePixel, 0, nRows*topWidth)
	for r := 0; r < nRows; r++ {
		rowAbove := topRow - float64(r) - frameShift
		var w int
		if nRows <= 1 {
			w = topWidth
		} else {
			frac := float64(r) / float64(nRows-1)
			w = int(math.Round(float64(topWidth)*(1-frac) + float64(tipWidth)*frac))
		}
		if w < 1 {
			w = 1
		}
		// v0.12 Slice 4: two-colour plume — a hot warm-white core down the
		// central flameCoreWidth(w) columns, fuel tint on the edges. The
		// core narrows with the row as the cone tapers, so it reads as a
		// bright spine fading to the tip.
		coreW := flameCoreWidth(w)
		coreLo := (w - coreW) / 2
		for col := 0; col < w; col++ {
			xPx := float64(col) - float64(w-1)/2.0
			screenSX := rowAbove*pxSize*stackX + xPx*pxSize*widthX
			screenSY := rowAbove*pxSize*stackY + xPx*pxSize*widthY
			offset := basis.X.Scale(screenSX).Add(basis.Y.Scale(screenSY))
			if xOff != 0 {
				offset = offset.Add(sideShift(xOff, pxSize, widthX, widthY, basis))
			}
			color := flameColor
			if coreW > 0 && col >= coreLo && col < coreLo+coreW {
				color = flameCoreColor
			}
			pixels = append(pixels, SpritePixel{
				OffsetWorld: offset,
				Color:       color,
			})
		}
	}
	return pixels
}

// nearVerticalSnapDeg (issue #424 / ADR 0048 §4) is the angular
// tolerance, in degrees off screen-vertical, within which the stack
// axis snaps to EXACTLY vertical instead of the raw projected
// direction. A vessel standing "vertical" on the pad is almost never
// perfectly aligned to the canvas basis — physics jitter and
// floating-point noise tip CurrentAttitudeDir a fraction of a degree
// off true. Left unsnapped, that fraction bleeds a small
// row-dependent horizontal term into every pixel's screen.X
// (screenSX = rowAbove·pxSize·stackX in emitRect below): row 0 and
// row 20 land at very slightly different fractional columns, and
// because Canvas.Project rounds each plotted pixel independently,
// rows a few sub-pixels apart can round to DIFFERENT absolute
// columns — the "scattered, half-filled... changes pattern every
// row" TV-static read #424 reported. Snapping removes the
// row-dependent term entirely: with stackX forced to 0, screenSX
// becomes a pure function of the column index and every row's pixel
// in a given column lands on the identical fractional coordinate, so
// it rounds identically too. "A couple of degrees" per the ADR.
const nearVerticalSnapDeg = 2.5

// snapNearVertical returns (0, sign(y)) when the unit vector (x, y)
// sits within nearVerticalSnapDeg of the screen-vertical axis in
// EITHER direction (nose up or, degenerately, nose down), else
// returns (x, y) unchanged. Direction-agnostic by construction: any
// attitude outside the snap cone renders exactly as before — the
// original continuous braille sub-pixel rasteriser, untouched — so a
// vehicle mid gravity-turn keeps smoothly leaning rather than
// suddenly popping between a "vertical" and a "tilted" renderer (ADR
// 0048 explicitly rejected a two-renderer split for this reason).
func snapNearVertical(x, y float64) (float64, float64) {
	angleDeg := math.Atan2(math.Abs(x), math.Abs(y)) * 180 / math.Pi
	if angleDeg > nearVerticalSnapDeg {
		return x, y
	}
	if y < 0 {
		return 0, -1
	}
	return 0, 1
}

// stackDirScreen returns the unit-vector projection of cmdWorld into
// the chase-cam basis's (X, Y) screen plane. Falls back to (0, 1) —
// pure vertical stacking — when the projection magnitude is below
// 1e-9 (cmd parallel to the depth axis, or zero). Near-vertical
// results are snapped to exactly vertical (see snapNearVertical /
// nearVerticalSnapDeg) so a standing rocket's stage columns render
// solid instead of aliasing (#424).
func stackDirScreen(cmdWorld orbital.Vec3, basis widgets.Basis) (x, y float64) {
	x = cmdWorld.Dot(basis.X)
	y = cmdWorld.Dot(basis.Y)
	mag := math.Sqrt(x*x + y*y)
	if mag < 1e-9 {
		return 0, 1
	}
	return snapNearVertical(x/mag, y/mag)
}

// boosterFlameThrottle is the flame length driver of a marked bottom stage's
// side columns: 0 when its tank is dry (burned out), 1 for pinned solids, else
// the liquid booster group's own throttle.
func boosterFlameThrottle(c *spacecraft.Spacecraft) float64 {
	b := c.Stages[0]
	if b.FuelMass <= 0 {
		return 0
	}
	if b.FuelType == spacecraft.FuelTypeSolid {
		return 1
	}
	return c.BoosterThrottleEff()
}
