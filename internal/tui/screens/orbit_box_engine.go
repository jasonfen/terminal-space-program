package screens

import (
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// orbit_box_engine.go, the ENGINE instrument box (ADR 0051 decision 1,
// slice 2a): throttle with the lit state and elapsed time, mode, TWR
// (current with the max-throttle figure, decision 13b), and the node row
// with its three-way precedence (decision 12, re-grill Q2/Q4): a live
// burn, then the latest safe braking start while one exists, then a
// queued node, else a dash. Replaces buildAttitudeChip's engine:/manual:
// rows and buildLaunchChip/buildDescentChip's twr:/engine: rows, and
// folds in the live-burn head buildNodesChip used to carry
// (activeBurnLines) plus its queued-node line (nextQueuedNodeLine) for
// the ACTIVE craft only, a per-vessel instrument box has no reason to
// show a different vessel's queue the way the old fleet-wide NODES chip
// did.
//
// Every row is always present (decision 2): with no active craft at all,
// every cell reads a dash rather than the box vanishing.
func (v *OrbitView) buildEngineBox(w *sim.World) []string {
	c := w.ActiveCraft()
	title := v.theme.Primary.Render("ENGINE") + v.vesselBurnBadge(w) + v.vesselRaiseBadge(c)
	title += v.engineBoosterBadge(w, c)
	title = v.engineTitleWithQueue(title, w, c)
	if c == nil {
		return []string{
			title,
			chipRow2(engineCols, "throttle:", "—", "mode:", "—"),
			v.engineTWRCell(nil),
			v.engineNodeLine(w, nil),
		}
	}
	label, throttle := engineThrottleTarget(c)
	modeLabel, mode := v.engineModeCell(c)
	return []string{
		title,
		chipRow2(engineCols, label, v.engineThrottleLabelAt(w, c, throttle), modeLabel, mode),
		v.engineTWRCell(c),
		v.engineNodeLine(w, c),
	}
}

// engineModeBlinkMs is each half of the mode: blink.
const engineModeBlinkMs = 300

// BlinkEngineMode blinks ENGINE's mode: cell for d: `b` was pressed in rcs mode,
// where it lights nothing.
func (v *OrbitView) BlinkEngineMode(d time.Duration) { v.modeBlinkUntil = v.blinkClock().Add(d) }

// engineModeCell is the mode: label and value, amber in the lit half of a blink.
// Leaving rcs ends the blink.
func (v *OrbitView) engineModeCell(c *spacecraft.Spacecraft) (label, value string) {
	label, value = "mode:", c.EngineMode.String()
	left := v.modeBlinkUntil.Sub(v.blinkClock()).Milliseconds()
	if c.EngineMode == spacecraft.EngineRCS && left > 0 && left/engineModeBlinkMs%2 == 0 {
		return v.theme.Warning.Render(label), v.theme.Warning.Render(value)
	}
	return label, value
}

// engineTitleWithQueue right-aligns the queued node's over-budget "⚠" and
// the "+N [m]" overflow count on the title row (#482 review F1): they
// used to trail the node row, where a 4-digit Retrograde node over budget
// with several queued grew the box past its tier. The title row has the
// room, so nothing here can widen the box. Shown only while the node row
// is describing a queued node (no live burn, no braking start), i.e. the
// same conditions the old trailing suffix appeared under.
func (v *OrbitView) engineTitleWithQueue(title string, w *sim.World, c *spacecraft.Spacecraft) string {
	if c == nil || v.engineNodeBranch(w, c) != nodeBranchQueued {
		return title
	}
	suffix := ""
	if _, isOver := c.Nodes[0].OverBudget(c); isOver {
		suffix = v.theme.Alert.Render("⚠")
	}
	if len(c.Nodes) > 1 {
		if suffix != "" {
			suffix += " "
		}
		suffix += v.theme.Dim.Render(fmt.Sprintf("+%d [m]", len(c.Nodes)-1))
	}
	if suffix == "" {
		return title
	}
	pad := tierTopLeftWidth - 2 - lipgloss.Width(title) - lipgloss.Width(suffix)
	if pad < 2 {
		pad = 2
	}
	return title + strings.Repeat(" ", pad) + suffix
}

// engineThrottleLabelAt renders the throttle row's value: the commanded
// throttle setting is always shown (never gated), with a trailing state
// telling whether an engine is actually lit right now and, while it is,
// how long it has been firing. Mirrors the pre-ADR-0051 throttleRow/
// buildLaunchChip elapsed logic, now unified onto one row instead of
// split across VESSEL's "(idle)"/"● FIRING" and SURFACE's "● LIT".
//
// Only a manual burn carries a clock here (T+, elapsed since ignition):
// a node (ActiveBurn) burn used to print T- (time remaining) instead,
// the opposite direction under the identical "● FIRING" glyph with no
// label saying which convention applied (review finding 5, 2026-09-25).
// A node burn's own remaining time already reads on the node row
// (engineBurnLine's "... left"), so this cell drops its clock there
// rather than showing a second, oppositely-signed one; a manual burn has
// no node row to carry that information, so it keeps its own.
// It takes a chosen group's throttle (the throttle target's, ADR 0058
// decision 6).
func (v *OrbitView) engineThrottleLabelAt(w *sim.World, c *spacecraft.Spacecraft, throttle float64) string {
	base := fmt.Sprintf("%.0f%%", throttle*100)
	if c.AsFlown().CoreAuto() && c.EffectiveThrottleTarget() != spacecraft.ThrottleBoosters {
		base += " (auto)" // the Falcon Heavy hold: the core flies 60 % until BECO
	}
	if sim.StackDryArmed(c) {
		// #466 (G5 Q1): the throttle is a standing order; the lit tank is
		// dry, so say so. [space] relights the next engine at this setting.
		return base + " " + v.theme.Warning.Render("✕ DRY")
	}
	if c.Raise != nil && c.Raise.Started && c.ManualBurn == nil {
		return "100%" // the order thrusts at full throttle whatever the setting
	}
	if !sim.StackMidBurn(c) {
		return base + v.theme.Dim.Render(" idle")
	}
	firing := v.theme.Warning.Render("● FIRING")
	elapsed := ""
	if c.ManualBurn != nil {
		elapsed = " " + readout.Countdown(-(w.Clock.SimTime.Sub(c.ManualBurn.StartTime)))
	}
	return base + " " + firing + elapsed
}

// engineThrottleTarget is the throttle row's label and value for the
// throttle target (ADR 0058 decision 6): throttle: (all, and every vessel
// with one throttle), core:, boosters:. The one deliberate exception to
// ADR 0051's fixed labels; the label is the selector's state.
func engineThrottleTarget(c *spacecraft.Spacecraft) (label string, throttle float64) {
	c = c.AsFlown()
	if c.CoreAuto() && c.EffectiveThrottleTarget() == spacecraft.ThrottleAll {
		return "core:", c.EffectiveThrottle()
	}
	switch c.EffectiveThrottleTarget() {
	case spacecraft.ThrottleCore:
		return "core:", c.EffectiveThrottle()
	case spacecraft.ThrottleBoosters:
		return "boosters:", c.BoosterThrottleEff()
	}
	return "throttle:", c.EffectiveThrottle()
}

// engineBoosterBadge is the title badge tail while a booster group burns
// (ADR 0058 decision 6): "· boosters T-1m02s" (solid), "· boosters DRY",
// "· boosters 100% T-1m47s" (liquid, with its throttle). With the target on
// the boosters the badge shows the core instead ("· core 60%  T-1m47s");
// the percentage pads to four cells so the clock keeps its column. The
// clock is the group's lowest lit tank at its own flow; nothing is shown
// for a group at 0%.
//
// With a recovery place set on the bottom stage (ADR 0069 decision 15) the
// stage cuts off at its landing reserve: its clock counts to the cutoff once
// the climb has found the window, and where DRY reads the call-out reads, BECO
// for side boosters and MECO for the core. A lone stage reads as the core.
func (v *OrbitView) engineBoosterBadge(w *sim.World, c *spacecraft.Spacecraft) string {
	if c == nil {
		return ""
	}
	set := spacecraft.LitStages(c.Stages)
	recov := len(c.Stages) > 0 && (c.Stages[0].RecoverMode != spacecraft.RecoverNone || c.Stages[0].HeldKg > 0)
	if len(set) < 2 && !recov {
		return ""
	}
	if !sim.StackMidBurn(c) && !(recov && c.Stages[0].HeldKg > 0) {
		return ""
	}
	flown := c.AsFlown()
	idx, label, th, liquid := set[0], "boosters", flown.BoosterThrottleEff(), c.Stages[set[0]].FuelType != spacecraft.FuelTypeSolid
	if len(set) < 2 {
		label, th = "core", flown.EffectiveThrottle()
	} else if c.EffectiveThrottleTarget() == spacecraft.ThrottleBoosters {
		idx, label, th, liquid = set[len(set)-1], "core", flown.EffectiveThrottle(), true
	}
	if !liquid {
		th = 1 // a solid is pinned at 100% and shows no percentage
	}
	cut := idx == 0 && recov // the stage whose reserve the solve tracks
	text := " · " + label
	if c.Stages[idx].FuelMass <= 0 {
		if cut && c.Stages[idx].HeldKg > 0 {
			return v.theme.Warning.Render(text + " " + sim.CutoffWord(c.Stages[idx]))
		}
		return v.theme.Warning.Render(text + " DRY")
	}
	if liquid {
		pct := fmt.Sprintf("%.0f%%", th*100)
		text += " " + pct + strings.Repeat(" ", max(0, 4-len(pct)))
	}
	if cut && c.Stages[0].RecoverMode.IsShip() && !w.RecoveryLandingWorks(c) && (c.Landing == nil || !c.Landing.Engaged) {
		// no landing works: the clock is the tank's, not a cutoff's (ADR 0071 decision 6); a stage already under the landing autopilot is past its climb, no DRY clock
		if secs, ok := c.StageTimeToDry(idx, th); ok {
			text += " DRY " + readout.Countdown(time.Duration(secs*float64(time.Second)))
		}
	} else if cut {
		if secs, ok := w.RecoveryCutIn(c); ok {
			text += " " + readout.Countdown(time.Duration(secs*float64(time.Second)))
		}
	} else if secs, ok := c.StageTimeToDry(idx, th); ok {
		text += " " + readout.Countdown(time.Duration(secs*float64(time.Second)))
	}
	return v.theme.Warning.Render(strings.TrimRight(text, " "))
}

// engineTWRCell renders the TWR row (decision 13b): the current-throttle
// figure, with the max-throttle figure alongside it. There is no lift
// verdict (#648): a max below 1.0 is the tell on its own, and a verdict
// read as a fault on every vessel coasting in orbit. Whether the "(max N)"
// suffix still prints once the throttle is already at maximum is not
// ruled by the ADR (decision 13b's open note); this build choice omits
// it there (nothing new to say when current equals max), a reversible
// call, not a measured one.
func (v *OrbitView) engineTWRCell(c *spacecraft.Spacecraft) string {
	row := chipRowAt(readout.LabelTWR, engineTWRValue(c), engineCols.value1)
	if lit, total, ok := sim.LandingEngines(c); ok {
		row = chipCellAt(row, "eng:", fmt.Sprintf("%d/%d", lit, total), engineCols.label2, engineCols.gap2)
	}
	return row
}

// engineTWRValue is the TWR figure's text, shared with the LANDING chip's
// twr: row so the two cannot drift.
func engineTWRValue(c *spacecraft.Spacecraft) string {
	if c == nil || c.TotalMass() <= 0 {
		return "—"
	}
	thrust, _ := c.ManualEngine()
	if thrust <= 0 {
		return "—"
	}
	g := c.Primary.GravitationalParameter() / (c.Primary.RadiusMeters() * c.Primary.RadiusMeters())
	flown := c.AsFlown()
	cur := thrust * flown.LitThrottle(flown.EffectiveThrottle()) / (c.TotalMass() * g)
	max := thrust / (c.TotalMass() * g)
	curLabel := fmt.Sprintf("%.2f", cur)
	maxLabel := fmt.Sprintf("%.2f", max)
	if curLabel == maxLabel {
		return curLabel
	}
	return fmt.Sprintf("%s (max %s)", curLabel, maxLabel)
}

// engineNodeLine picks ENGINE's node row per its three-way precedence
// (ADR 0051 decision 12, re-grill Q2): a live burn on the active craft
// outranks the latest safe braking start, which outranks a queued node,
// which outranks a dash. cachedDescentStop already returns hasBurnAt ==
// false once the burn is under way (issue #377), so checking the live
// burn first and returning early is enough to make "once the burn is
// under way the braking start hides" true without any extra state here.
func (v *OrbitView) engineNodeLine(w *sim.World, c *spacecraft.Spacecraft) string {
	if c == nil {
		return chipRowAt("node:", "—", engineCols.value1)
	}
	switch v.engineNodeBranch(w, c) {
	case nodeBranchBurn:
		line, _ := v.engineBurnLine(w, c)
		return chipRowAt("node:", line, engineCols.value1)
	case nodeBranchRaise:
		return chipRowAt("node:", v.engineRaiseLine(w, c), engineCols.value1)
	case nodeBranchBraking:
		stopDat := v.cachedDescentStop(w, c)
		return chipRowAt("node:", brakeAtLine(stopDat.burnAt.AltitudeM, stopDat.burnAt.InSec), engineCols.value1)
	case nodeBranchQueued:
		return chipRowAt("node:", v.engineQueuedNodeLine(w, c), engineCols.value1)
	}
	return chipRowAt("node:", "—", engineCols.value1)
}

// brakeAtLine is the braking-start row; rsv names the throttle the cue leaves
// in reserve (ADR 0067 decision 7), so it is never read as a full-power plan.
func brakeAtLine(altM, inSec float64) string {
	return fmt.Sprintf("%s brake at %s  %s  rsv %.0f%%", hudNodeMarker,
		readout.Distance(altM), readout.Countdown(secondsToDuration(inSec)), sim.BrakeReserveFrac*100)
}

// nodeBranch names which of the node row's four states is showing.
type nodeBranch int

const (
	nodeBranchDash nodeBranch = iota
	nodeBranchBurn
	nodeBranchBraking
	nodeBranchQueued
	nodeBranchRaise // a commanded orbit raise or lower (ADR 0059 decision 4)
)

// engineNodeBranch is the ONE place the precedence lives, shared by the
// node row and the title row's queue suffix so they can never disagree.
func (v *OrbitView) engineNodeBranch(w *sim.World, c *spacecraft.Spacecraft) nodeBranch {
	if c == nil {
		return nodeBranchDash
	}
	if c.ActiveBurn != nil {
		return nodeBranchBurn
	}
	if c.Raise != nil {
		return nodeBranchRaise
	}
	if _, descending := sim.DescentCorridorFor(c, sim.DescentPredictHorizon); descending {
		if v.cachedDescentStop(w, c).hasBurnAt {
			return nodeBranchBraking
		}
	}
	if len(c.Nodes) > 0 {
		return nodeBranchQueued
	}
	return nodeBranchDash
}

// nodeModeLabel is the burn mode as the node row spells it: "Surface" and
// "Target" abbreviate to "Surf" / "Tgt" here only (#482 review F1, the
// row is width-pinned); every other surface keeps BurnMode.String().
func nodeModeLabel(m spacecraft.BurnMode) string {
	s := m.String()
	s = strings.Replace(s, "Surface", "Surf", 1)
	return strings.Replace(s, "Target", "Tgt", 1)
}

// engineBurnLine is engineNodeLine's live-burn branch: the active
// craft's OWN ActiveBurn (a manual burn with no node carries no entry
// here, the throttle row already says it's firing). Adapted from the
// retired activeBurnLines/buildNodesChip, dropping the "vessel N" tag
// (this box is already scoped to the active craft, so it would be
// redundant), ok is false when nothing is burning.
//
// #478 A1: "Δv" and "burning," both drop from the live-burn line — the
// ▸ glyph and the trailing countdown already say it's firing, so
// spelling that out again cost cells without saying anything new. The
// line stays rendered in the theme's Warning colour (the same amber
// "● FIRING" already uses on the throttle row) so the glyph and the
// colour carry the cue together; never a literal colour, so a future
// theme swap still lands here.
func (v *OrbitView) engineBurnLine(w *sim.World, c *spacecraft.Spacecraft) (string, bool) {
	if c == nil || c.ActiveBurn == nil {
		return "", false
	}
	ab := c.ActiveBurn
	if c.BurnStalled() {
		return v.theme.Warning.Render(fmt.Sprintf("%s %s, Δv %s  ⚠ STALLED",
			hudNodeMarker, nodeModeLabel(ab.Mode), readout.DeltaV(ab.DVRemaining))), true
	}
	if ab.EndPeriodSec > 0 { // #1169: this burn ends on the period, so that is what to watch
		return v.theme.Warning.Render(fmt.Sprintf("%s %s, period %s → %s",
			hudNodeMarker, nodeModeLabel(ab.Mode), readout.Period(sim.OrbitPeriod(c)), secondsPeriod(ab.EndPeriodSec))), true
	}
	remaining := ab.EndTime.Sub(w.Clock.SimTime).Seconds()
	if remaining < 0 {
		remaining = 0
	}
	return v.theme.Warning.Render(fmt.Sprintf("%s %s %s, %s left",
		hudNodeMarker, nodeModeLabel(ab.Mode), readout.DeltaV(ab.DVRemaining), readout.Duration(secondsToDuration(remaining)))), true
}

// engineQueuedNodeLine is engineNodeLine's queued-node branch: the
// active craft's first planted node (c.Nodes[0]). Filler words are cut
// ("in 1h00m", not "#1 ignition in 1h00m"; "next approach"), frame modes
// abbreviate (nodeModeLabel), and the over-budget "⚠" and the "+N [m]"
// queued count live on ENGINE's title row (engineTitleWithQueue), so the
// row stays inside the top-left tier (#482 review F1, ADR 0051 W1).
func (v *OrbitView) engineQueuedNodeLine(w *sim.World, c *spacecraft.Spacecraft) string {
	n := c.Nodes[0]
	if !n.IsResolved() {
		// An apsis node on an orbit with no apsides waits for good reason;
		// say so, as the planner row does (wave 1 known issue 5).
		label := nodeEventLabel(n.Event)
		if sim.ApsisEventUndefined(c, n.Event) {
			label += " (undefined)"
			// The top-left tier is pinned (tierTopLeftWidth, border
			// included) and the reason must stay: in the one frame-mode,
			// five-digit-Δv combination that would not fit, the Δv yields.
			full := fmt.Sprintf("%s %s  %s  %s", hudNodeMarker, label, nodeModeLabel(n.Mode), readout.DeltaV(n.DV))
			if engineCols.value1+lipgloss.Width(full) > tierTopLeftWidth-2 {
				return fmt.Sprintf("%s %s  %s", hudNodeMarker, label, nodeModeLabel(n.Mode))
			}
			return full
		}
		return fmt.Sprintf("%s %s  %s  %s", hudNodeMarker, label, nodeModeLabel(n.Mode), readout.DeltaV(n.DV))
	}
	dt := n.BurnStart().Sub(w.Clock.SimTime)
	if dt < 0 {
		dt = 0
	}
	return fmt.Sprintf("%s in %s  %s  %s", hudNodeMarker, readout.Duration(dt), nodeModeLabel(n.Mode), readout.DeltaV(n.DV))
}

// nodeEventLabel is the trigger event as the node row spells it: the
// long "next closest approach" shortens to "next approach" here only.
func nodeEventLabel(e spacecraft.TriggerEvent) string {
	if e == spacecraft.TriggerNextClosestApproach {
		return "next approach"
	}
	return e.String()
}

// vesselRaiseBadge is ENGINE's title badge while the active vessel has a
// commanded raise (ADR 0059 decision 4). Per vessel, unlike the slate-wide
// `● BURN`: a raise never caps warp, so nothing else needs the badge.
func (v *OrbitView) vesselRaiseBadge(c *spacecraft.Spacecraft) string {
	if c == nil || c.Raise == nil {
		return ""
	}
	return v.theme.Warning.Render("  ● RAISE")
}

// engineRaiseLine is the node row's raise branch: "▸ raise → 550 km  now 412
// km  T-4d06h" while it climbs (T- is the speed still to shed at the current
// acceleration), "▸ raise → 550 km  starts in 4h12m" while it waits, "lower"
// for a lower target.
func (v *OrbitView) engineRaiseLine(w *sim.World, c *spacecraft.Spacecraft) string {
	o := c.Raise
	mu := c.Primary.GravitationalParameter()
	el := orbital.ElementsFromState(sim.OrbitState(c).R, sim.OrbitState(c).V, mu)
	nowAlt := el.A - c.Primary.RadiusMeters()
	verb := "raise"
	if o.TargetAltM < nowAlt {
		verb = "lower"
	}
	head := fmt.Sprintf("%s %s → %s", hudNodeMarker, verb, AltitudeKm(o.TargetAltM))
	if !o.Started {
		return v.theme.Warning.Render(fmt.Sprintf("%s  starts in %s", head, readout.Duration(o.StartAt.Sub(w.Clock.SimTime))))
	}
	line := fmt.Sprintf("%s  now %s", head, fmt.Sprintf("%.0f km", nowAlt/1000))
	if aT := c.Thrust / c.TotalMass(); aT > 0 {
		dv := math.Abs(math.Sqrt(mu/el.A) - math.Sqrt(mu/(c.Primary.RadiusMeters()+o.TargetAltM)))
		line += "  " + readout.Countdown(secondsToDuration(dv/aT))
	}
	return v.theme.Warning.Render(line)
}
