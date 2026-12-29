package screens

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// VAB is the Vehicle Assembly screen (ADR 0029 §5, the Axis B cycle-4
// endgame). The player composes finer Components (engine / tank /
// command-core / antenna / structure) into stages, stacks stages into a
// vehicle, marks N dock seams (nose payloads) and decouple groups, and reads
// live Δv / TWR / mass — then saves the result as a portable Design
// (internal/spacecraft designs store). Reached from the pause menu.
//
// Architecture: a screen sub-model like SpawnCraft / SettingsScreen. It
// reads the live component catalog (injected at Reset) and owns the designs
// store interaction (save / load / delete) — the store is app-managed
// catalog data, not world state, so this does not violate the
// screens-don't-mutate-the-world rule (ADR 0029 §4).
type VAB struct {
	theme Theme
	Head  PageHead // the App's clock, status and way out, set each frame

	// comps is the live component catalog (spacecraft.Components), injected
	// at Reset so the model is testable without touching package globals.
	comps map[string]spacecraft.Component

	// palette is the list the player sees and the cursor walks: paletteAll
	// narrowed by find (ADR 0056 §2). paletteIdx indexes it.
	palette    []vabPaletteItem
	paletteAll []vabPaletteItem
	paletteIdx int
	// find is the palette's name filter, typed after `/`; empty == none.
	find string

	stages   []vabStage
	stageIdx int

	// stackCursor is the single linear cursor over the vehicle column's
	// flattened rows (ADR 0030 §3): stage-header rows and their component
	// groups interleaved in display order, so ↑/↓ walk stages AND their
	// components with no separate horizontal axis. stageIdx is kept synced
	// to the cursor's stage so the existing model ops act on the right stage.
	stackCursor int

	focus vabFocus
	mode  vabMode

	name string
	// openID is the ID of the saved design being edited, "" for a new one:
	// saving over it does not ask, saving over another does.
	openID string
	// clean is the stack (stackKey) as last opened, saved or reset; lose is what
	// the discard card does on yes, non-nil exactly while that card is up.
	clean string
	lose  func() VABAction

	// subs is every subassembly (shipped, then the player's), subByID by ID;
	// the palette's `· subassembly ·` section and the stage names a released
	// payload takes come from here (ADR 0056 decisions 3 and 6).
	subs    []spacecraft.Subassembly
	subByID map[string]spacecraft.Subassembly

	// S mode (ADR 0056 decision 4): the SAVE SUBASSEMBLY card's name, role
	// and the stage the block starts from; subAsk is the replace ask (card) that
	// opens on top of it, and on top of the design name box.
	subName string
	subRole string
	subFrom int
	subAsk  bool
	// loadedSub is the subassembly the vehicle was opened from in `o`, so S on
	// its bottom stage offers the same name and role again.
	loadedSub *loadedSubassembly

	// load-mode picker state: designs, then the player's subassemblies, one
	// cursor (loadIdx) over both.
	designs  []spacecraft.Design
	userSubs []spacecraft.Subassembly
	// builtIns is the o list's BUILT IN group: every catalog Loadout as a
	// Design to open as a starting point (ADR 0056 decision 8), catalog order.
	builtIns []spacecraft.Design
	loadIdx  int
	loadFind findLine // the o list's `/`
	// confirmDelete: the open-design list is asking before it deletes the
	// highlighted design (GK Q2, #589); card is that ask (ADR 0054, #633),
	// non-nil exactly while confirmDelete is set.
	confirmDelete bool
	card          *Card

	// target is the vehicle-level Σ Δv target in m/s (ADR 0032 §8), 0 == none.
	// Session-only: it drives the stats-strip readout and the tank-row hint but
	// is never written into a saved Design, and Reset clears it.
	target float64
	// targetInput is the in-progress typed value while in vabModeTarget.
	targetInput string

	// flash is a transient one-line notice (validation reject / save result).
	flash string
}

// VABAction enumerates the screen's outcomes the App acts on. The screen
// owns save / load / delete against the designs store directly; the App only
// needs to know when to leave.
type VABAction int

const (
	VABActionNone   VABAction = iota
	VABActionCancel           // esc from build mode — back to the menu/orbit
)

// vabFocus selects which pane the up/down keys drive.
type vabFocus int

const (
	focusPalette vabFocus = iota
	focusStack
)

// vabMode is the screen's interaction mode.
type vabMode int

const (
	vabModeBuild     vabMode = iota
	vabModeNaming            // typing a name to save
	vabModeLoad              // picking a saved design to load / delete
	vabModeTarget            // typing a Σ Δv target (ADR 0032 §8)
	vabModeFind              // typing a palette find (ADR 0056 §2)
	vabModeSavingSub         // the SAVE SUBASSEMBLY card (ADR 0056 §4)
)

// loadedSubassembly remembers what `o` opened a vehicle from.
type loadedSubassembly struct{ name, role string }

// CapturingText reports whether a free-text box (the design name, the Σ Δv
// target, the palette find) is open, so `?` types and only F1 opens help (GK
// Q3, #589).
func (v *VAB) CapturingText() bool {
	return v.mode == vabModeNaming || v.mode == vabModeTarget || v.mode == vabModeFind || v.mode == vabModeSavingSub ||
		(v.mode == vabModeLoad && v.loadFind.on)
}

// vabStage is one stage under assembly: either a composition of component
// IDs (the fine-parts path) or a reference to an existing atomic catalog
// Part reused whole. The boundary flags describe the boundary BELOW this
// stage (between it and the stage beneath), so they ride along on add /
// remove without a parallel slice to keep in sync.
type vabStage struct {
	components    []string
	catalogPartID string
	dockSeamBelow bool // a dock seam here → this stage starts a nose-payload group (Undock release)
	decoupleFused bool // this stage decouples together with the group below (one staging press)
	litWithAbove  bool // this stage lights together with the stage above (ADR 0058: it is the vessel's boosters)
	// subassemblyID is the subassembly this stage came in with (ADR 0056
	// decision 3), "" for a stage added by hand. It names what a released
	// payload is called and lets the inspector say where a stage came from.
	subassemblyID string
}

func (vs vabStage) isCatalog() bool { return vs.catalogPartID != "" }

// vabPaletteItem is one entry in the component/part palette.
type vabPaletteItem struct {
	isComponent bool
	id          string
	// subassemblyID is set (and id empty) for a `· subassembly ·` row.
	subassemblyID string
}

// vabKindOrder is the palette grouping order for components.
var vabKindOrder = []string{
	spacecraft.ComponentEngine,
	spacecraft.ComponentTank,
	spacecraft.ComponentCommandCore,
	spacecraft.ComponentAntenna,
	spacecraft.ComponentStructure,
}

// NewVAB constructs the screen.
func NewVAB(th Theme) *VAB { return &VAB{theme: th} }

// Reset opens the VAB fresh with the given live component catalog (typically
// spacecraft.Components). Starts with an empty stack in build mode.
func (v *VAB) Reset(comps map[string]spacecraft.Component) {
	v.comps = comps
	v.stages = nil
	v.stageIdx = 0
	v.stackCursor = 0
	v.paletteIdx = 0
	v.find = ""
	v.loadedSub = nil
	v.subAsk, v.card, v.lose = false, nil, nil
	v.focus = focusStack // vehicle-primary: common edits happen in the vehicle column (ADR 0032 §2)
	v.mode = vabModeBuild
	v.name, v.openID = "", ""
	v.target = 0
	v.targetInput = ""
	v.flash = ""
	v.buildPalette()
	// Auto-seed one empty stage so the vehicle column is immediately editable
	// on entry: the cursor lands on its engine placeholder and ←/→ picks a part
	// with no palette trip and no `n` press. Without this the vehicle-primary
	// default (ADR 0032 §2) focuses an empty column, so reaching the palette
	// needed a stray `tab` first — the placeholder build loop (§5) now runs the
	// moment the screen opens.
	v.newStage()
	v.flash = ""
	v.clean = v.stackKey()
}

// vabPartTiers is the palette order of the catalog-part sections (ADR 0056 §1).
var vabPartTiers = []string{"booster", "sustainer", "transfer", "payload", "tug"}

// vabSkippedParts are the spawn form's two multi-stage picks: BuildModule
// expands them, and a one-stage block of either does not do what its name
// says (ADR 0056 §1; both reach the VAB as subassemblies).
var vabSkippedParts = map[string]bool{"lander": true, "csm-lm": true}

// buildPalette assembles the full palette: components grouped by kind (in
// vabKindOrder, then by ID), then every catalog part grouped by tier (in
// vabPartTiers, then by name), then narrows it by the find text. Walking
// StageCatalog means a part added to the catalog or a user overlay is here
// the next time the VAB opens.
func (v *VAB) buildPalette() {
	v.paletteAll = nil
	byKind := map[string][]string{}
	for id, c := range v.comps {
		byKind[c.Kind] = append(byKind[c.Kind], id)
	}
	for _, k := range vabKindOrder {
		ids := byKind[k]
		sort.Strings(ids)
		for _, id := range ids {
			v.paletteAll = append(v.paletteAll, vabPaletteItem{isComponent: true, id: id})
		}
	}
	byTier := map[string][]string{}
	for id, m := range spacecraft.StageCatalog {
		if vabSkippedParts[id] {
			continue
		}
		byTier[m.Tier] = append(byTier[m.Tier], id)
	}
	tiers := append([]string(nil), vabPartTiers...)
	var extra []string // a tier outside the five (an overlay's own word) sorts after them
	for t := range byTier {
		known := false
		for _, k := range vabPartTiers {
			known = known || k == t
		}
		if !known {
			extra = append(extra, t)
		}
	}
	sort.Strings(extra)
	for _, t := range append(tiers, extra...) {
		ids := byTier[t]
		sort.Slice(ids, func(i, j int) bool {
			ni, nj := spacecraft.StageCatalog[ids[i]].Name, spacecraft.StageCatalog[ids[j]].Name
			if ni != nj {
				return ni < nj
			}
			return ids[i] < ids[j]
		})
		for _, id := range ids {
			v.paletteAll = append(v.paletteAll, vabPaletteItem{isComponent: false, id: id})
		}
	}
	v.refreshSubs()
	for _, sa := range v.subs {
		v.paletteAll = append(v.paletteAll, vabPaletteItem{subassemblyID: sa.ID()})
	}
	v.applyFind()
}

// refreshSubs re-reads the subassembly store (shipped blocks, then the
// player's) into v.subs / v.subByID.
func (v *VAB) refreshSubs() {
	v.subs, _ = spacecraft.ListSubassemblies()
	v.subByID = make(map[string]spacecraft.Subassembly, len(v.subs))
	for _, sa := range v.subs {
		v.subByID[sa.ID()] = sa
	}
}

// matchesFind reports whether a palette item's display name or ID contains
// the find text, case-insensitively.
func (v *VAB) matchesFind(it vabPaletteItem) bool {
	if v.find == "" {
		return true
	}
	_, label := v.paletteItemLabel(it)
	if it.subassemblyID != "" {
		label = v.subByID[it.subassemblyID].Name() // the name, not the "[payload · 2 stages]" tag
	} else if !it.isComponent {
		if m, ok := spacecraft.StageCatalog[it.id]; ok {
			label = m.VABName() + " " + m.Name // either finds it: falcon, f9-s1
		}
	}
	return strings.Contains(strings.ToLower(label+" "+it.id+" "+it.subassemblyID), strings.ToLower(v.find))
}

// applyFind rebuilds the visible palette from paletteAll and re-clamps the
// cursor: it stays on the item it was on when that still matches, else it
// moves to the first match.
func (v *VAB) applyFind() {
	var prev *vabPaletteItem
	if v.paletteIdx >= 0 && v.paletteIdx < len(v.palette) {
		it := v.palette[v.paletteIdx]
		prev = &it
	}
	v.palette = v.palette[:0:0]
	for _, it := range v.paletteAll {
		if v.matchesFind(it) {
			v.palette = append(v.palette, it)
		}
	}
	v.paletteIdx = 0
	if prev != nil {
		for i, it := range v.palette {
			if it == *prev {
				v.paletteIdx = i
				break
			}
		}
	}
}

// --- model operations (key-handling maps onto these; tested directly) ---

// addSelected adds the palette item under the cursor: a component to the
// current stage (creating one if needed), or a catalog part as a new atomic
// stage directly above the cursor's stage.
func (v *VAB) addSelected() {
	if v.paletteIdx < 0 || v.paletteIdx >= len(v.palette) {
		return
	}
	it := v.palette[v.paletteIdx]
	if it.subassemblyID != "" {
		if sa, ok := v.subByID[it.subassemblyID]; ok {
			v.insertBlockAbove(sa)
		}
		return
	}
	if !it.isComponent {
		// Reuse an empty current composed stage (e.g. the auto-seed) rather than
		// orphaning it below a new catalog stage as a phantom zero-mass stage.
		if v.isEmptyComposed(v.stageIdx) {
			v.stages[v.stageIdx] = vabStage{catalogPartID: it.id}
			v.focusStageInStack(v.stageIdx)
			return
		}
		v.insertStageAbove(vabStage{catalogPartID: it.id})
		return
	}
	v.addComponentToCurrent(it.id)
}

// insertStageAbove puts st directly above the cursor's stage (ADR 0056 §5) and
// moves the cursor onto it. With the cursor on the top stage, or on an empty
// stack, that is the same as appending.
func (v *VAB) insertStageAbove(st vabStage) {
	at := v.stageIdx + 1
	if at < 0 || at > len(v.stages) {
		at = len(v.stages)
	}
	v.stages = append(v.stages, vabStage{})
	copy(v.stages[at+1:], v.stages[at:])
	v.stages[at] = st
	v.focusStageInStack(at)
}

// subassemblyStages is a subassembly as working stages, bottom first: its
// composed parts keep their components, every other ref is an atomic catalog
// stage (the discrimination loadDesign makes), each stamped with the block's
// ID, and the block's own seam and fuse marks are applied. The bottom stage
// carries no seam: the role gives it one when the block lands (decision 2).
func subassemblyStages(sa spacecraft.Subassembly) []vabStage {
	return designStages(sa.Design, sa.ID())
}

// designStages turns a design's refs into working stages with its plans
// applied; sub, when non-empty, stamps each stage with that subassembly ID.
func designStages(d spacecraft.Design, sub string) []vabStage {
	byID := map[string]spacecraft.Part{}
	for _, p := range d.Parts {
		byID[p.ID] = p
	}
	var out []vabStage
	for _, ref := range d.Loadout.Parts {
		if p, ok := byID[ref.PartID]; ok {
			out = append(out, vabStage{components: append([]string(nil), p.Components...), subassemblyID: sub, litWithAbove: ref.LitWithAbove})
		} else {
			out = append(out, vabStage{catalogPartID: ref.PartID, subassemblyID: sub, litWithAbove: ref.LitWithAbove})
		}
	}
	applyNosePlan(out, d.Loadout.NosePayloadPlan)
	applyFusePlan(out, d.Loadout.DecouplePlan)
	dropStrayMarks(out)
	return out
}

// insertBlockAbove lands a subassembly whole, with its marks, directly above
// the cursor's stage (ADR 0056 decision 5) and puts the cursor on the block's
// top stage. A payload block gets a payload seam under its bottom stage when
// that stage is not the vehicle's first. An untouched empty stage (the
// auto-seed) is replaced by the block's bottom stage rather than left under it.
func (v *VAB) insertBlockAbove(sa spacecraft.Subassembly) {
	block := subassemblyStages(sa)
	if len(block) == 0 {
		return
	}
	at := v.stageIdx + 1
	if v.isEmptyComposed(v.stageIdx) {
		at = v.stageIdx
		v.stages = append(v.stages[:at:at], v.stages[at+1:]...)
	}
	if at < 0 || at > len(v.stages) {
		at = len(v.stages)
	}
	if sa.Role() == spacecraft.SubassemblyPayload && at >= 1 {
		block[0].dockSeamBelow = true
	}
	ns := make([]vabStage, 0, len(v.stages)+len(block))
	ns = append(ns, v.stages[:at]...)
	ns = append(ns, block...)
	ns = append(ns, v.stages[at:]...)
	v.stages = ns
	dropStrayMarks(v.stages)
	v.focusStageInStack(at + len(block) - 1)
	v.flash = ""
}

// addComponentToCurrent appends a component to the current stage, enforcing
// single-fuel-per-stage (ADR 0029 §3): a chemistry conflict is rejected with
// a flash, not applied. Adding to an atomic catalog stage starts a fresh
// composed stage above the cursor instead (you can't crack open an opaque
// block).
func (v *VAB) addComponentToCurrent(id string) {
	if len(v.stages) == 0 {
		v.stages = append(v.stages, vabStage{})
		v.stageIdx = 0
	}
	if v.stageIdx < 0 || v.stageIdx >= len(v.stages) {
		v.stageIdx = len(v.stages) - 1
	}
	if v.stages[v.stageIdx].isCatalog() {
		v.insertStageAbove(vabStage{components: []string{id}})
		return
	}
	if warn := v.fuelConflict(v.stages[v.stageIdx].components, id); warn != "" {
		v.flash = warn
		return
	}
	v.stages[v.stageIdx].components = append(v.stages[v.stageIdx].components, id)
	v.focusStageInStack(v.stageIdx)
	v.flash = ""
}

// fuelConflict reports a chemistry clash between a stage's existing fuelled
// components and a new one (empty == matches anything).
func (v *VAB) fuelConflict(existing []string, newID string) string {
	nc, ok := v.comps[newID]
	if !ok || nc.FuelType == "" {
		return ""
	}
	cur := v.stageFuelType(existing)
	if cur != "" && cur != nc.FuelType {
		return fmt.Sprintf("can't mix %s with %s in one stage", cur, nc.FuelType)
	}
	return ""
}

// stageFuelType returns the (assumed-consistent) fuel chemistry of a stage's
// components, or empty if none are fuelled.
func (v *VAB) stageFuelType(comps []string) string {
	for _, id := range comps {
		if c, ok := v.comps[id]; ok && c.FuelType != "" {
			return c.FuelType
		}
	}
	return ""
}

// newStage appends an empty composed stage on top, brings focus to the
// vehicle column, and lands the cursor on the stage's first editable row (the
// engine placeholder) so the n → ←/→ → +/− build loop needs no palette trip
// (ADR 0032 §5).
func (v *VAB) newStage() {
	// If the top stage is already an untouched empty composed stage (the
	// auto-seed, or a just-pressed `n`), reuse it instead of stacking another
	// empty phantom — an empty stage contributes nothing but a dead 0-mass
	// slot to a saved / spawned vehicle.
	if n := len(v.stages); n == 0 || !v.isEmptyComposed(n-1) {
		v.stages = append(v.stages, vabStage{})
	}
	v.stageIdx = len(v.stages) - 1
	v.focus = focusStack
	v.focusStageInStack(v.stageIdx)
	rows := v.stackRows()
	if h := v.stackCursor; h+1 < len(rows) && !rows[h+1].isHeader() && rows[h+1].stageIdx == v.stageIdx {
		v.stackCursor = h + 1
	}
}

// isEmptyComposed reports whether stage i exists and is a composed stage with
// no components yet (the auto-seed / a freshly-`n`ed stage) — the state that
// must not be orphaned into a saved design as a phantom zero-mass stage.
func (v *VAB) isEmptyComposed(i int) bool {
	return i >= 0 && i < len(v.stages) && !v.stages[i].isCatalog() && len(v.stages[i].components) == 0
}

// toggleDockSeam flips the dock seam below the current stage (the N-seam
// generalization of the spawn `d`-key; closes ADR 0028 §8). A seam below the
// bottom stage is meaningless, so stage 0 is a no-op.
func (v *VAB) toggleDockSeam() {
	if v.stageIdx >= 1 && v.stageIdx < len(v.stages) {
		v.stages[v.stageIdx].dockSeamBelow = !v.stages[v.stageIdx].dockSeamBelow
	}
}

// toggleDecoupleFuse flips whether the current stage decouples together with
// the group below it (one staging press releases both).
func (v *VAB) toggleDecoupleFuse() {
	i := v.stageIdx
	if i < 1 || i >= len(v.stages) {
		return
	}
	// A marked pair can't sit in a decouple group (ADR 0058 decision 5): the
	// stage itself, or the one below it, carries the mark.
	if !v.stages[i].decoupleFused && (v.stages[i].litWithAbove || v.stages[i-1].litWithAbove) {
		v.flash = "boosters drop alone"
		return
	}
	v.stages[i].decoupleFused = !v.stages[i].decoupleFused
}

// dropStrayMarks clears marks that cannot stand after an edit (a stage moved
// to the top, a removal that put two marks side by side, an opened file):
// the same rule as the catalog loader. Silent: no terse text fits.
func dropStrayMarks(stages []vabStage) {
	marks := make([]bool, len(stages))
	for i, s := range stages {
		marks[i] = s.litWithAbove
	}
	for _, i := range spacecraft.StrayLitMarks(marks) {
		stages[i].litWithAbove = false
	}
}

// toggleLitWithAbove flips whether the current stage lights together with the
// stage above it, making it the vessel's boosters (ADR 0058 decision 9).
// Clearing is always allowed; setting is refused on the top stage, under an
// existing mark, and on a stage in a decouple group.
func (v *VAB) toggleLitWithAbove() {
	i := v.stageIdx
	if i < 0 || i >= len(v.stages) {
		return
	}
	if v.stages[i].litWithAbove {
		v.stages[i].litWithAbove = false
		return
	}
	switch {
	case i == len(v.stages)-1:
		v.flash = "nothing above"
	case i >= 1 && v.stages[i-1].litWithAbove:
		v.flash = "one booster group"
	case v.stages[i].decoupleFused || v.stages[i+1].decoupleFused:
		v.flash = "boosters drop alone"
	default:
		v.stages[i].litWithAbove = true
	}
}

// nosePayloadPlan derives the top-down nose-payload group sizes from the
// dock-seam flags (the ADR 0028 / catalog.go convention: each entry is a
// count of contiguous TOP stages forming one docked payload, ordered
// top-down). Nil when no seams are set.
func (v *VAB) nosePayloadPlan() []int { return nosePlanOf(v.stages) }

// nosePlanOf is nosePayloadPlan over any run of stages. The first stage's own
// seam is never read: a seam under the bottom of a run is meaningless, and a
// saved block carries its role instead (ADR 0056 decision 10.2).
func nosePlanOf(stages []vabStage) []int {
	var seams []int
	for i := 1; i < len(stages); i++ {
		if stages[i].dockSeamBelow {
			seams = append(seams, i)
		}
	}
	if len(seams) == 0 {
		return nil
	}
	// Group sizes bottom-up between consecutive seams; the last runs to the top.
	var bottomUp []int
	for j := 0; j < len(seams); j++ {
		end := len(stages)
		if j+1 < len(seams) {
			end = seams[j+1]
		}
		bottomUp = append(bottomUp, end-seams[j])
	}
	plan := make([]int, len(bottomUp))
	for i := range bottomUp {
		plan[i] = bottomUp[len(bottomUp)-1-i] // reverse → top-down
	}
	return plan
}

// fusePlanOf derives the bottom-up staging group sizes from the
// decouple-fuse flags (catalog.go convention: how many contiguous bottom
// stages each staging press releases; the surviving top core is excluded).
// Nil when every stage decouples singly (the all-ones default).
func fusePlanOf(stages []vabStage) []int {
	n := len(stages)
	if n <= 1 {
		return nil
	}
	fused := false
	var groups []int
	cur := 1
	for i := 1; i < n; i++ {
		if stages[i].decoupleFused {
			cur++
			fused = true
		} else {
			groups = append(groups, cur)
			cur = 1
		}
	}
	groups = append(groups, cur) // top group = surviving core (excluded)
	if !fused {
		return nil // all-ones default
	}
	return groups[:len(groups)-1]
}

// applyNosePayloadPlan sets the dock-seam flags from a top-down plan (the
// inverse of nosePayloadPlan), used when loading a design.
func (v *VAB) applyNosePayloadPlan(plan []int) { applyNosePlan(v.stages, plan) }

// applyNosePlan is applyNosePayloadPlan over any run of stages.
func applyNosePlan(stages []vabStage, plan []int) {
	for i := range stages {
		stages[i].dockSeamBelow = false
	}
	cum := 0
	for _, g := range plan {
		cum += g
		idx := len(stages) - cum
		if idx >= 1 && idx < len(stages) {
			stages[idx].dockSeamBelow = true
		}
	}
}

// applyDecouplePlan sets the decouple-fuse flags from a bottom-up plan (the
// inverse of fusePlanOf), used when loading a design.
func (v *VAB) applyDecouplePlan(plan []int) { applyFusePlan(v.stages, plan) }

// applyFusePlan is applyDecouplePlan over any run of stages.
func applyFusePlan(stages []vabStage, plan []int) {
	for i := range stages {
		stages[i].decoupleFused = false
	}
	if len(plan) == 0 {
		return
	}
	idx := 0
	for _, g := range plan {
		for k := 0; k < g && idx < len(stages); k++ {
			stages[idx].decoupleFused = k > 0
			idx++
		}
	}
	for k := idx; k < len(stages); k++ {
		stages[k].decoupleFused = k > idx // surviving core fuses together
	}
}

// --- resolution + stats ---

// resolveStage materializes one working stage into a runtime Stage: an
// atomic catalog block via BuildStage, or a composition via ComposeStage
// (RCS derived from dry mass, matching the spawn path).
func (v *VAB) resolveStage(vs vabStage) spacecraft.Stage {
	var st spacecraft.Stage
	if vs.isCatalog() {
		st, _ = spacecraft.BuildStage(vs.catalogPartID)
	} else {
		st, _ = spacecraft.ComposeStage(vs.components, v.comps)
	}
	st.LitWithAbove = vs.litWithAbove
	return st
}

// resolvedStages is the whole stack as runtime Stages, bottom→top.
func (v *VAB) resolvedStages() []spacecraft.Stage {
	out := make([]spacecraft.Stage, 0, len(v.stages))
	for _, vs := range v.stages {
		out = append(out, v.resolveStage(vs))
	}
	return out
}

// Stats is the live Δv / TWR / mass readout for the current stack.
func (v *VAB) Stats() spacecraft.VehicleStats {
	return v.statsOf(v.resolvedStages())
}

// statsOf is StackStats with this vehicle's payload seams applied: per-stage Δv
// stops at a seam and Σ is the carrier chain (ADR 0056 decision 9). stages must
// be the resolved form of v.stages (same length, same order).
func (v *VAB) statsOf(stages []spacecraft.Stage) spacecraft.VehicleStats {
	seams := make([]bool, len(v.stages))
	for i, vs := range v.stages {
		seams[i] = vs.dockSeamBelow
	}
	return spacecraft.StackStatsSeams(stages, seams)
}

// Warnings returns the soft (non-blocking) validation notes (ADR 0029 §5):
// empty stack, no engine, no command source (defaults to a probe core on
// spawn per EnsureCommandSource), liftoff TWR < 1.
func (v *VAB) Warnings() []string {
	if len(v.stages) == 0 {
		return []string{"empty stack: add a component or part with [a]"}
	}
	stages := v.resolvedStages()
	var w []string
	// An invalid composed stage (a component missing from the live catalog,
	// e.g. a design loaded after a mod was removed, or a mixed-fuel stage)
	// resolves to a silent zero Stage — surface why instead of showing a
	// blank "no engine / dry 0kg" row with no explanation.
	for i, vs := range v.stages {
		if vs.isCatalog() {
			continue
		}
		if _, warn := spacecraft.ComposeStage(vs.components, v.comps); warn != "" {
			w = append(w, fmt.Sprintf("stage %d invalid: %s", i+1, warn))
		}
	}
	hasEngine, hasCommand := false, false
	for _, st := range stages {
		if st.Thrust > 0 {
			hasEngine = true
		}
		if spacecraft.IsCommandSource(st.CommandSource) {
			hasCommand = true
		}
	}
	if !hasEngine {
		w = append(w, "no engine: vehicle can't maneuver")
	}
	if !hasCommand {
		w = append(w, "no command source: will default to a probe core on spawn")
	}
	if vs := spacecraft.StackStats(stages); vs.LiftoffTWR > 0 && vs.LiftoffTWR < 1 {
		w = append(w, fmt.Sprintf("liftoff TWR %.2f < 1: won't lift off under g₀", vs.LiftoffTWR))
	}
	return w
}

// --- design (de)serialization ---

// toDesign builds the portable Design for the current stack: a composed
// Part per composed stage (design-scoped auto IDs _<slug>_s<n>), an atomic
// reference per catalog stage, plus the decouple + nose-payload plans, and the
// name each payload group takes when it is released (ADR 0056 decision 6).
func (v *VAB) toDesign() spacecraft.Design {
	d := v.toFragment(0, len(v.stages), v.name)
	d.Loadout.NosePayloadNames = v.nosePayloadNames()
	return d
}

// toFragment builds the catalog fragment for stages [from, to): composed
// stages become design-scoped Parts named "<name> S<n>" with the ID
// _<slug>_s<n>, n counting from 1 within the range, and the plans run over
// the range only, so the bottom stage's own seam is not emitted (ADR 0056
// decision 4). Used whole by toDesign and from the cursor up by S.
func (v *VAB) toFragment(from, to int, name string) spacecraft.Design {
	id := slugifyDesign(name)
	run := v.stages[from:to]
	var parts []spacecraft.Part
	refs := make([]spacecraft.PartRef, 0, len(run))
	for i, vs := range run {
		if vs.isCatalog() {
			refs = append(refs, spacecraft.PartRef{PartID: vs.catalogPartID, LitWithAbove: vs.litWithAbove})
			continue
		}
		pid := fmt.Sprintf("_%s_s%d", id, i+1)
		parts = append(parts, spacecraft.Part{
			ID:         pid,
			Name:       fmt.Sprintf("%s S%d", name, i+1),
			Glyph:      spacecraft.VesselGlyph,
			Color:      "#FFD93D",
			Components: append([]string(nil), vs.components...),
		})
		refs = append(refs, spacecraft.PartRef{PartID: pid, LitWithAbove: vs.litWithAbove})
	}
	return spacecraft.Design{
		Loadout: spacecraft.LoadoutDef{
			ID:              id,
			Name:            name,
			Role:            "custom",
			Glyph:           spacecraft.VesselGlyph,
			Color:           "#FFD93D",
			Parts:           refs,
			DecouplePlan:    fusePlanOf(run),
			NosePayloadPlan: nosePlanOf(run),
		},
		Parts: parts,
	}
}

// nosePayloadNames is the per-group name list parallel to nosePayloadPlan
// (top-down): a group that is wholly one payload-role subassembly is named
// after it, every other group is "" and keeps its stage-derived name. A group
// inside a stage-role block (the LM in CSM+LM) is not the block, so it is not
// named after it.
func (v *VAB) nosePayloadNames() []string {
	plan := v.nosePayloadPlan()
	names := make([]string, len(plan))
	any := false
	top := len(v.stages)
	for i, k := range plan {
		lo, hi := v.stages[top-k], v.stages[top-1]
		if sa, ok := v.subByID[hi.subassemblyID]; ok && hi.subassemblyID == lo.subassemblyID && sa.Role() == spacecraft.SubassemblyPayload {
			names[i], any = sa.Name(), true
		}
		top -= k
	}
	if !any {
		return nil
	}
	return names
}

// loadDesign rebuilds the working stack from a saved Design — composed
// stages keep their component lists; non-composed refs become atomic catalog
// stages — then restores the seam / decouple flags.
func (v *VAB) loadDesign(d spacecraft.Design) {
	v.loadedSub = nil
	v.name, v.openID = d.Name(), d.ID()
	byID := map[string]spacecraft.Part{}
	for _, p := range d.Parts {
		byID[p.ID] = p
	}
	v.stages = nil
	for _, ref := range d.Loadout.Parts {
		// A part present in the design's own Parts list is a composed stage
		// (toDesign only emits design-local composed Parts); anything else is
		// a reference to an atomic catalog part. Discriminate on PRESENCE, not
		// component count — an empty composed stage (0 components) is still a
		// composed stage and must not round-trip into a bogus catalog ref.
		if p, ok := byID[ref.PartID]; ok {
			v.stages = append(v.stages, vabStage{components: append([]string(nil), p.Components...), litWithAbove: ref.LitWithAbove})
		} else {
			v.stages = append(v.stages, vabStage{catalogPartID: ref.PartID, litWithAbove: ref.LitWithAbove})
		}
	}
	v.applyNosePayloadPlan(d.Loadout.NosePayloadPlan)
	v.applyDecouplePlan(d.Loadout.DecouplePlan)
	dropStrayMarks(v.stages)
	v.stageIdx = 0
	v.focus = focusStack // a loaded vehicle becomes the active column
	v.focusStageInStack(v.stageIdx)
	v.mode = vabModeBuild
	v.clean = v.stackKey()
}

// stackKey is the stack as text, to compare two states of it. A stage's parts
// are sorted: + then - on one leaves them in another order, the same stage.
func (v *VAB) stackKey() string {
	stages := slices.Clone(v.stages)
	for i := range stages {
		stages[i].components = slices.Sorted(slices.Values(stages[i].components))
	}
	return fmt.Sprintf("%+v", stages)
}

// Unsaved reports that the stack holds parts and edits no save has.
func (v *VAB) Unsaved() bool {
	for i := range v.stages {
		if !v.isEmptyComposed(i) {
			return v.stackKey() != v.clean
		}
	}
	return false
}

// loadBuiltIn opens a catalog loadout as an unsaved starting point: its stages
// and payload seams load as for a design, and the name is cleared so s asks
// for a new one instead of overwriting anything (ADR 0056 decision 8).
func (v *VAB) loadBuiltIn(d spacecraft.Design) {
	v.loadDesign(d)
	v.name, v.openID = "", ""
}

// slugifyDesign turns a free-form design name into a filesystem- and
// ID-safe slug.
func slugifyDesign(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r == ' ' || r == '-' || r == '_':
			return '-'
		default:
			return -1
		}
	}, s)
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if s == "" {
		s = "design"
	}
	return s
}

// --- linear stack cursor, canonical fold, and editing ops (ADR 0030) ---

// vabGroup is a kind-folded run of identical components within a stage
// (canonical fold-all, ADR 0030 §4): every instance of one component ID,
// counted. Groups display ordered by kind (vabKindOrder) then ID.
type vabGroup struct {
	compID string
	kind   string
	count  int
	// placeholder marks a synthetic "engine —" / "tank —" prompt row on a
	// stage missing that propulsion kind (ADR 0032 §5): compID == "", count
	// == 0. ←/→ cycles it from none through the catalog; the first real pick
	// appends the component and the row becomes an ordinary group.
	placeholder bool
}

// vabRow is one navigable row in the vehicle column's flattened display list
// (ADR 0030 §3): a stage header, or a component group under it. group == -1
// marks the stage-header row; group >= 0 indexes that stage's groups.
type vabRow struct {
	stageIdx int
	group    int
}

func (r vabRow) isHeader() bool { return r.group < 0 }

// componentGroups folds a composed stage's flat component list into canonical
// kind-ordered ×N groups (ADR 0030 §4). Nil for an atomic catalog stage — an
// opaque block has no addressable components. Order is physically free to
// canonicalize because aggregation sums regardless of order (ADR 0029 §2).
func (v *VAB) componentGroups(i int) []vabGroup {
	if i < 0 || i >= len(v.stages) || v.stages[i].isCatalog() {
		return nil
	}
	counts := map[string]int{}
	var firstSeen []string
	for _, id := range v.stages[i].components {
		if counts[id] == 0 {
			firstSeen = append(firstSeen, id)
		}
		counts[id]++
	}
	groups := make([]vabGroup, 0, len(firstSeen))
	for _, id := range firstSeen {
		groups = append(groups, vabGroup{compID: id, kind: v.comps[id].Kind, count: counts[id]})
	}
	sort.SliceStable(groups, func(a, b int) bool { return lessVabGroup(groups[a], groups[b]) })
	return groups
}

// placeholderKinds returns the propulsion kinds (engine / tank) that stage i
// should surface as placeholder rows (ADR 0032 §5). A truly-empty composed
// stage prompts for both; once one propulsion kind is present the OTHER stays
// prompted (so the n → ←/→ → +/− loop needs no palette trip), but a stage
// carrying only non-propulsion parts (a structure/core payload) stays clean.
// Nil for atomic catalog stages — an opaque block has no editable rows.
func (v *VAB) placeholderKinds(i int) []string {
	if i < 0 || i >= len(v.stages) || v.stages[i].isCatalog() {
		return nil
	}
	comps := v.stages[i].components
	hasEngine, hasTank := false, false
	for _, id := range comps {
		switch v.comps[id].Kind {
		case spacecraft.ComponentEngine:
			hasEngine = true
		case spacecraft.ComponentTank:
			hasTank = true
		}
	}
	empty := len(comps) == 0
	var ks []string
	if !hasEngine && (empty || hasTank) {
		ks = append(ks, spacecraft.ComponentEngine)
	}
	if !hasTank && (empty || hasEngine) {
		ks = append(ks, spacecraft.ComponentTank)
	}
	return ks
}

// rowGroups is the vehicle column's display/navigation group list for stage i:
// the canonical real groups plus any placeholder rows, sorted into kind order
// so a placeholder slots into its kind's position (ADR 0032 §5). Row-addressed
// ops (swap / quantity / remove) and the renderer index into this list.
func (v *VAB) rowGroups(i int) []vabGroup {
	groups := v.componentGroups(i)
	for _, k := range v.placeholderKinds(i) {
		groups = append(groups, vabGroup{kind: k, placeholder: true})
	}
	sort.SliceStable(groups, func(a, b int) bool { return lessVabGroup(groups[a], groups[b]) })
	return groups
}

// lessVabGroup is the canonical fold order (ADR 0030 §4): by kind, then
// component ID. Shared by componentGroups and rowGroups so the vehicle column
// and its placeholder-augmented view can never sort differently.
func lessVabGroup(a, b vabGroup) bool {
	if ra, rb := kindRank(a.kind), kindRank(b.kind); ra != rb {
		return ra < rb
	}
	return a.compID < b.compID
}

// stackRows builds the vehicle column's navigable rows in DISPLAY order (top
// stage first): each stage header followed by its component groups (real and
// placeholder). The linear stack cursor (stackCursor) indexes this slice.
func (v *VAB) stackRows() []vabRow {
	var rows []vabRow
	for i := len(v.stages) - 1; i >= 0; i-- {
		rows = append(rows, vabRow{stageIdx: i, group: -1})
		for g := range v.rowGroups(i) {
			rows = append(rows, vabRow{stageIdx: i, group: g})
		}
	}
	return rows
}

// currentRow returns the flattened row under the stack cursor (clamped); false
// when the stack is empty.
func (v *VAB) currentRow() (vabRow, bool) {
	rows := v.stackRows()
	if len(rows) == 0 {
		return vabRow{}, false
	}
	v.stackCursor = clampI(v.stackCursor, 0, len(rows)-1)
	return rows[v.stackCursor], true
}

// syncStageIdx keeps the legacy active-stage index aligned with the cursor so
// the existing model ops act on the stage the cursor is in.
func (v *VAB) syncStageIdx() {
	if r, ok := v.currentRow(); ok {
		v.stageIdx = r.stageIdx
	}
}

// headerRowIndex finds the flattened-row index of stage i's header row.
func (v *VAB) headerRowIndex(i int) int {
	for idx, r := range v.stackRows() {
		if r.stageIdx == i && r.isHeader() {
			return idx
		}
	}
	return 0
}

// focusStageInStack moves the stack cursor onto stage i's header (after add /
// new / structural edits so the vehicle view follows the change). It does NOT
// change which column has focus — building stays in the palette.
func (v *VAB) focusStageInStack(i int) {
	v.stageIdx = i
	v.stackCursor = v.headerRowIndex(i)
}

// moveStackCursor moves the linear cursor by step (clamped, no wrap — a
// vehicle has a top and a bottom) and re-syncs the active stage.
func (v *VAB) moveStackCursor(step int) {
	rows := v.stackRows()
	if len(rows) == 0 {
		return
	}
	v.stackCursor = clampI(v.stackCursor+step, 0, len(rows)-1)
	v.syncStageIdx()
}

// removeStageAt splices out stage i.
func (v *VAB) removeStageAt(i int) {
	if i < 0 || i >= len(v.stages) {
		return
	}
	v.stages = append(v.stages[:i], v.stages[i+1:]...)
}

// removeOneComponent removes the first occurrence of compID from stage i.
func (v *VAB) removeOneComponent(i int, compID string) {
	if i < 0 || i >= len(v.stages) {
		return
	}
	cs := v.stages[i].components
	for k, id := range cs {
		if id == compID {
			v.stages[i].components = append(cs[:k], cs[k+1:]...)
			return
		}
	}
}

// removeUnderCursor deletes what the cursor is on: one instance of a component
// group, or the whole stage when the cursor is on a stage header (ADR 0030
// §3) — replacing the baseline's pop-last-only remove.
func (v *VAB) removeUnderCursor() {
	r, ok := v.currentRow()
	if !ok {
		return
	}
	if r.isHeader() {
		v.removeStageAt(r.stageIdx)
	} else {
		groups := v.rowGroups(r.stageIdx)
		// A placeholder row has no real component to remove — leave it be.
		if r.group < len(groups) && !groups[r.group].placeholder {
			v.removeOneComponent(r.stageIdx, groups[r.group].compID)
		}
	}
	dropStrayMarks(v.stages)
	v.clampCursor()
	v.syncStageIdx()
	v.flash = ""
}

// quantityDelta bumps the count of the component group under the cursor up or
// down (ADR 0030 §5) — the cluster ergonomics that pair with the ×N fold.
// Adding one more of the SAME component never conflicts on fuel chemistry.
func (v *VAB) quantityDelta(d int) {
	r, ok := v.currentRow()
	if !ok || r.isHeader() {
		v.flash = "select a component (↑/↓) to change its count"
		return
	}
	groups := v.rowGroups(r.stageIdx)
	if r.group >= len(groups) {
		return
	}
	if groups[r.group].placeholder {
		v.flash = "pick a component (←/→) before setting its count"
		return
	}
	id := groups[r.group].compID
	if d > 0 {
		v.stages[r.stageIdx].components = append(v.stages[r.stageIdx].components, id)
	} else {
		v.removeOneComponent(r.stageIdx, id)
	}
	v.clampCursor()
	v.syncStageIdx()
	v.flash = ""
}

// stageEngineChem returns the fuel chemistry of stage i's engine(s) — the
// chemistry leader that fuelled non-engine rows follow (ADR 0032 §4). Empty
// when the stage has no fuelled engine yet.
func (v *VAB) stageEngineChem(i int) string {
	if i < 0 || i >= len(v.stages) {
		return ""
	}
	for _, id := range v.stages[i].components {
		if c, ok := v.comps[id]; ok && c.Kind == spacecraft.ComponentEngine && c.FuelType != "" {
			return c.FuelType
		}
	}
	return ""
}

// swapCandidates lists the component IDs a row of the given kind may cycle
// through, sorted for a stable order (ADR 0032 §4). The engine kind is the
// chemistry leader — every engine is a candidate. Other fuelled kinds (tanks)
// are filtered to the stage's engine chemistry so a swap never lands them in
// an incompatible state; non-fuelled kinds cycle their whole kind.
func (v *VAB) swapCandidates(i int, kind string) []string {
	chem := v.stageEngineChem(i)
	var ids []string
	for id, c := range v.comps {
		if c.Kind != kind {
			continue
		}
		if kind != spacecraft.ComponentEngine && c.FuelType != "" && chem != "" && c.FuelType != chem {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// replaceGroup swaps every instance of oldID in stage i for newID — a fold
// group cycles as a unit, preserving its ×N count.
func (v *VAB) replaceGroup(i int, oldID, newID string) {
	if i < 0 || i >= len(v.stages) {
		return
	}
	for k, id := range v.stages[i].components {
		if id == oldID {
			v.stages[i].components[k] = newID
		}
	}
}

// swapRow cycles the component of the fold row under the cursor within its
// kind (ADR 0032 §3/§4, the maneuver-form idiom): the engine row leads
// chemistry (cycles all engines), fuelled rows cycle compatible-only, a
// placeholder row cycles from none through the catalog and the first pick adds
// the component. Header rows, the palette, and empty candidate sets are
// no-ops. Only the vehicle column edits — ←/→ in the palette does nothing.
func (v *VAB) swapRow(dir int) {
	if v.focus != focusStack {
		return
	}
	r, ok := v.currentRow()
	if !ok || r.isHeader() {
		return
	}
	groups := v.rowGroups(r.stageIdx)
	if r.group < 0 || r.group >= len(groups) {
		return
	}
	g := groups[r.group]
	cands := v.swapCandidates(r.stageIdx, g.kind)
	if len(cands) == 0 {
		v.flash = fmt.Sprintf("no compatible %s to swap to", g.kind)
		return
	}
	if g.placeholder {
		// Cycle [none, cand0, cand1, …] starting at none; landing back on none
		// keeps the placeholder, any other lands a real component.
		idx := wrapIdx(dir, len(cands)+1)
		if idx == 0 {
			return
		}
		v.stages[r.stageIdx].components = append(v.stages[r.stageIdx].components, cands[idx-1])
		v.syncStageIdx()
		v.flash = ""
		return
	}
	var next string
	switch cur := indexOfStr(cands, g.compID); {
	case cur < 0 && dir >= 0:
		// Current component fell out of the candidate set (e.g. a tank left
		// stranded by a chemistry-crossing engine swap) — step in from the edge
		// so one ←/→ repairs it.
		next = cands[0]
	case cur < 0:
		next = cands[len(cands)-1]
	default:
		next = cands[wrapIdx(cur+dir, len(cands))]
	}
	if next == g.compID {
		return
	}
	v.replaceGroup(r.stageIdx, g.compID, next)
	v.clampCursor()
	v.syncStageIdx()
	v.flash = ""
}

// indexOfStr returns the index of s in xs, or -1.
func indexOfStr(xs []string, s string) int {
	for i, x := range xs {
		if x == s {
			return i
		}
	}
	return -1
}

// stageDV is the isolated Δv of a single resolved stage (a one-stage stack),
// used for the crack-open before/after delta.
func (v *VAB) stageDV(st spacecraft.Stage) float64 {
	return spacecraft.StackStats([]spacecraft.Stage{st}).TotalDV
}

// crackOpen converts the atomic catalog stage under the cursor into its
// authored seed components in place (ADR 0032 §6), so the player can start
// from a shipped part and tweak it. The seam / decouple flags ride along. The
// flash shows the honest Δv delta — the composed aggregate may differ from the
// opaque part (the seed is seed-only, never the part's stats, §6). A part with
// no seed, or a non-catalog / non-header row, is a no-op with an explanatory
// flash. There is no un-crack key: delete + re-add the part reverses it.
func (v *VAB) crackOpen() {
	r, ok := v.currentRow()
	if !ok || !r.isHeader() {
		return // enter only cracks a stage header
	}
	vs := v.stages[r.stageIdx]
	if !vs.isCatalog() {
		return // a composed stage has nothing to crack open
	}
	m, known := spacecraft.StageCatalog[vs.catalogPartID]
	name := vs.catalogPartID
	if known && m.VABName() != "" {
		name = m.VABName()
	}
	if !known || len(m.VabSeed) == 0 {
		v.flash = fmt.Sprintf("%q has no decomposition", name)
		return
	}
	before := v.stageDV(v.resolveStage(vs))
	cracked := vabStage{
		components:    append([]string(nil), m.VabSeed...),
		dockSeamBelow: vs.dockSeamBelow,
		decoupleFused: vs.decoupleFused,
		litWithAbove:  vs.litWithAbove,
		subassemblyID: vs.subassemblyID,
	}
	v.stages[r.stageIdx] = cracked
	after := v.stageDV(v.resolveStage(cracked))
	v.flash = fmt.Sprintf("cracked %q: Δv %.0f→%.0f", name, before, after)
	v.syncStageIdx()
}

// --- Σ Δv target + tank-row hint (ADR 0032 §8) ---

// setTarget parses the typed input into the session Σ Δv target. An empty
// string clears the target; a non-numeric or negative value is rejected with a
// flash and leaves the target unchanged. Returns true when the input was
// accepted (so the caller can leave target mode).
func (v *VAB) setTarget(input string) bool {
	s := strings.TrimSpace(input)
	if s == "" {
		v.target = 0
		v.flash = "Σ Δv target cleared"
		return true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		v.flash = "target must be a number ≥ 0"
		return false
	}
	if f == 0 {
		// A typed 0 clears rather than silently reading as "no target" — the
		// readout / hint both gate on target > 0.
		v.target = 0
		v.flash = "Σ Δv target cleared"
		return true
	}
	v.target = f
	v.flash = fmt.Sprintf("Σ Δv target %.0f m/s", f)
	return true
}

// targetReadout is the vehicle stats strip: the plain Σ Δv line, or — when a
// target is set — the "current / target (delta)" form (ADR 0032 §8).
func (v *VAB) targetReadout(stats spacecraft.VehicleStats) string {
	carrier := ""
	for _, vs := range v.stages {
		if vs.dockSeamBelow {
			carrier = " (carrier)" // Σ is the carrier chain; each payload row reads its own Δv
			break
		}
	}
	if v.target > 0 {
		return fmt.Sprintf("Σ Δv %.0f / %.0f (%+.0f) m/s%s · %.1f t · TWR %.2f",
			stats.TotalDV, v.target, stats.TotalDV-v.target, carrier, stats.TotalMass/1000, stats.LiftoffTWR)
	}
	return fmt.Sprintf("Σ Δv %.0f m/s%s · %.1f t · TWR %.2f",
		stats.TotalDV, carrier, stats.TotalMass/1000, stats.LiftoffTWR)
}

// tankHint is the optional one-line hint under the stats strip when a target is
// set and the cursor is on a tank row (ADR 0032 §8): the count of that tank to
// add to close the Σ gap ("FT-9000: +2 → Σ ≈ 9280 ✓"), or "unreachable with
// <tank>" when the tank's dry-mass asymptote can't reach the target. Empty when
// no target, no tank row selected, or the target is already met.
func (v *VAB) tankHint() string {
	if v.target <= 0 {
		return ""
	}
	r, ok := v.currentRow()
	if !ok || r.isHeader() {
		return ""
	}
	groups := v.rowGroups(r.stageIdx)
	if r.group >= len(groups) {
		return ""
	}
	g := groups[r.group]
	if g.placeholder || v.comps[g.compID].Kind != spacecraft.ComponentTank {
		return ""
	}
	// Resolve the stack once; only the cursor's stage changes as tanks are
	// added, so the other stages are computed a single time and the target
	// stage grows one component per step (not a full re-resolve per step).
	base := v.resolvedStages()
	cur := v.statsOf(base).TotalDV
	if cur >= v.target {
		return "" // met — the strip's (+delta) already says so
	}
	name := v.compName(v.comps[g.compID])
	comps := append([]string(nil), v.stages[r.stageIdx].components...)
	prev := cur
	const maxAdd = 200
	for k := 1; k <= maxAdd; k++ {
		comps = append(comps, g.compID)
		base[r.stageIdx], _ = spacecraft.ComposeStage(comps, v.comps)
		s := v.statsOf(base).TotalDV
		if s >= v.target {
			return fmt.Sprintf("%s: +%d → Σ ≈ %.0f ✓", name, k, s)
		}
		if s <= prev+0.1 { // another whole tank barely moves Σ — asymptote below target
			return fmt.Sprintf("unreachable with %s", name)
		}
		prev = s
	}
	return fmt.Sprintf("unreachable with %s", name)
}

// reorderStage moves the cursor's stage one position toward the top (dir +1)
// or the bottom (dir -1) of the stack (ADR 0030 §5). The whole vabStage rides
// along with its seam / decouple flags, so a seam stays attached to the stage
// it was set on.
func (v *VAB) reorderStage(dir int) {
	r, ok := v.currentRow()
	if !ok {
		return
	}
	i := r.stageIdx
	j := i + dir
	if j < 0 || j >= len(v.stages) {
		return
	}
	v.stages[i], v.stages[j] = v.stages[j], v.stages[i]
	dropStrayMarks(v.stages)
	v.focus = focusStack
	v.focusStageInStack(j)
	v.flash = ""
}

// duplicateStage clones the cursor's stage and inserts the copy directly above
// it (ADR 0030 §5). The clone keeps the stage's marks (dock seam, fused
// decouple), so a copy of a seamed stage is seamed (ADR 0056 decision 10.1).
func (v *VAB) duplicateStage() {
	r, ok := v.currentRow()
	if !ok {
		return
	}
	i := r.stageIdx
	src := v.stages[i]
	clone := vabStage{
		components:    append([]string(nil), src.components...),
		catalogPartID: src.catalogPartID,
		dockSeamBelow: src.dockSeamBelow,
		decoupleFused: src.decoupleFused,
		subassemblyID: src.subassemblyID,
	}
	ns := make([]vabStage, 0, len(v.stages)+1)
	ns = append(ns, v.stages[:i+1]...)
	ns = append(ns, clone)
	ns = append(ns, v.stages[i+1:]...)
	v.stages = ns
	v.focus = focusStack
	v.focusStageInStack(i + 1)
	v.flash = ""
}

// clampCursor re-clamps the stack cursor after a structural edit.
func (v *VAB) clampCursor() {
	rows := v.stackRows()
	v.stackCursor = clampI(v.stackCursor, 0, maxInt(0, len(rows)-1))
}

// jumpSection jumps by a whole section (ADR 0030 §7, PgUp/PgDn): between stage
// headers in the vehicle column, or between kind groups in the palette.
func (v *VAB) jumpSection(dir int) {
	if v.focus == focusStack {
		v.jumpStage(dir)
		return
	}
	v.jumpKind(dir)
}

// jumpStage moves the stack cursor to the previous / next stage header.
func (v *VAB) jumpStage(dir int) {
	rows := v.stackRows()
	if len(rows) == 0 {
		return
	}
	v.stackCursor = clampI(v.stackCursor, 0, len(rows)-1)
	for i := v.stackCursor + dir; i >= 0 && i < len(rows); i += dir {
		if rows[i].isHeader() {
			v.stackCursor = i
			v.syncStageIdx()
			return
		}
	}
}

// jumpKind moves the palette cursor to the first item of the previous / next
// kind section.
func (v *VAB) jumpKind(dir int) {
	if len(v.palette) == 0 {
		return
	}
	var starts []int
	lastKind := "\x00"
	for i, it := range v.palette {
		if k, _ := v.paletteItemLabel(it); k != lastKind {
			starts = append(starts, i)
			lastKind = k
		}
	}
	cur := 0
	for s, idx := range starts {
		if idx <= v.paletteIdx {
			cur = s
		}
	}
	v.paletteIdx = starts[clampI(cur+dir, 0, len(starts)-1)]
}
