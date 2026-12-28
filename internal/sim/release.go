package sim

import (
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// ReleaseRow is one line of the U list (ADR 0074 decision 4): a docked vessel
// and the port of its neighbour it hangs on, in the player's words.
type ReleaseRow struct {
	Comp int
	Name string
	Port string
}

// sivbStageName keys the S-IVB row: it is the one launch-vehicle stage that
// rides under a docked lander (the CSM docks to an LM still on its S-IVB), and
// no other stage run in the catalog is told apart by its structure (every
// booster, trunk and second stage has the same ports, thrust and command
// source). Transpose keys on stage names the same way.
const sivbStageName = "S-IVB"

// sivbRow is the component k whose own bottom stage is an S-IVB with something
// above it, so the S-IVB can leave by itself.
func sivbRow(c *spacecraft.Spacecraft, k int) bool {
	st := c.DockedComponents[k].Stages
	return len(st) > 1 && st[0].Name == sivbStageName
}

// releaseTree is a composite's mate tree rooted at its parent: the component
// the composite is named for (a dock names the composite for the vessel with
// more ports, so that vessel's own name is the record), else the component with
// the most ports, a tie to the flown one, then the lowest index.
type releaseTree struct {
	parent  int
	par     []int    // toward the parent, -1 for the parent
	parEnd  []string // the end of par[k] at the seam with k
	kidEnd  []string // the end of k at that seam
	flown   int
	members func(k int) []bool
}

func newReleaseTree(c *spacecraft.Spacecraft) *releaseTree {
	n := len(c.DockedComponents)
	if n < 2 || DockSeams(c) == nil {
		return nil
	}
	t := &releaseTree{flown: 0}
	for i, k := range c.DockedComponents {
		if c.ID != 0 && k.CraftID == c.ID {
			t.flown = i
		}
	}
	best, bestN := -1, -1
	for i, k := range c.DockedComponents {
		s, _ := blockPortSpecs(k.Stages)
		if len(s) > bestN || len(s) == bestN && i == t.flown {
			best, bestN = i, len(s)
		}
	}
	for i, k := range c.DockedComponents {
		if k.Name == c.Name {
			best = i
			break
		}
	}
	t.parent = best
	t.par, t.parEnd, t.kidEnd = make([]int, n), make([]string, n), make([]string, n)
	for i := range t.par {
		t.par[i] = -2
	}
	t.par[best] = -1
	queue := []int{best}
	for len(queue) > 0 {
		x := queue[0]
		queue = queue[1:]
		for k := 1; k < n; k++ {
			m := effectiveMate(c.DockedComponents, k)
			switch {
			case m.Host == x && t.par[k] == -2:
				t.par[k], t.parEnd[k], t.kidEnd[k] = x, m.HostEnd, m.End
				queue = append(queue, k)
			case k == x && t.par[m.Host] == -2:
				t.par[m.Host], t.parEnd[m.Host], t.kidEnd[m.Host] = x, m.End, m.HostEnd
				queue = append(queue, m.Host)
			}
		}
	}
	t.members = func(k int) []bool {
		in := make([]bool, n)
		for i := range in {
			for j := i; j >= 0; j = t.par[j] {
				if j == k {
					in[i] = true
					break
				}
				if t.par[j] < 0 {
					break
				}
			}
		}
		return in
	}
	return t
}

// ReleaseRows lists the vessels U may part from the composite at idx: every
// docked vessel but the parent, in dock order (the newest is last). nil when U
// has no list for it (not a composite, a cross-player stack, no tiling record).
func (w *World) ReleaseRows(idx int) []ReleaseRow {
	if idx < 0 || idx >= len(w.Crafts) || w.Crafts[idx] == nil || w.UndockRefusal(idx) != "" {
		return nil
	}
	c := w.Crafts[idx]
	t := newReleaseTree(c)
	if t == nil {
		return nil
	}
	var rows []ReleaseRow
	for k := range c.DockedComponents {
		if k != t.parent {
			rows = append(rows, ReleaseRow{k, c.DockedComponents[k].Name, PortLabel(t.parEnd[k])})
		}
	}
	return rows
}

// SharedRow is one line of the U list on a stack carrying a friend's vessel:
// the vessel, the port it hangs on, and whether it is the friend's (the owner
// seat may release it through the dock ledger) or the owner's own (refused
// here, as today: the friend releases a shared stack from their seat).
type SharedRow struct {
	ReleaseRow
	Guest bool
}

// SharedRows lists the U rows of a cross-player stack at idx: every docked
// vessel but the parent, and the friend's vessel even when it is the parent
// (the owner must always be able to give it back). nil when idx carries no
// guest or has no tiling record.
func (w *World) SharedRows(idx int) []SharedRow {
	if idx < 0 || idx >= len(w.Crafts) || w.Crafts[idx] == nil || !StackHasGuest(w.Crafts[idx]) {
		return nil
	}
	c := w.Crafts[idx]
	t := newReleaseTree(c)
	if t == nil {
		return nil
	}
	var rows []SharedRow
	for k, dc := range c.DockedComponents {
		if k != t.parent || dc.Owner != "" {
			port := ""
			if k != t.parent {
				port = PortLabel(t.parEnd[k])
			}
			rows = append(rows, SharedRow{ReleaseRow{k, dc.Name, port}, dc.Owner != ""})
		}
	}
	return rows
}

// SIVBRows are the extra U rows that part a component's own S-IVB (ReleaseSIVB):
// one for each docked vessel still sitting on its S-IVB. They come after the
// ReleaseRows, which are unchanged.
func (w *World) SIVBRows(idx int) []ReleaseRow {
	if len(w.ReleaseRows(idx)) == 0 {
		return nil
	}
	c := w.Crafts[idx]
	t := newReleaseTree(c)
	var rows []ReleaseRow
	for k := range c.DockedComponents {
		if sivbRow(c, k) {
			rows = append(rows, ReleaseRow{k, sivbStageName + " only", PortLabel(t.parEnd[k])})
		}
	}
	return rows
}

type releaseEdge struct {
	a, b       int
	aEnd, bEnd string
}

// releaseSide is one half of a split: its components in the old order with the
// mate tree re-hung from the first, and their live stages.
type releaseSide struct {
	old    []int
	comps  []spacecraft.DockedComponent
	stages []spacecraft.Stage
}

func buildReleaseSide(c *spacecraft.Spacecraft, in []bool, start []int, edges []releaseEdge) releaseSide {
	var s releaseSide
	at := map[int]int{}
	for k, comp := range c.DockedComponents {
		if in[k] {
			at[k] = len(s.old)
			s.old = append(s.old, k)
			s.comps = append(s.comps, comp)
			s.comps[len(s.comps)-1].Mate = nil
			s.stages = append(s.stages, c.Stages[start[k]:start[k]+len(comp.Stages)]...)
		}
	}
	seen := map[int]bool{0: true}
	for queue := []int{0}; len(queue) > 0; queue = queue[1:] {
		x := queue[0]
		for _, e := range edges {
			ia, oka := at[e.a]
			ib, okb := at[e.b]
			switch {
			case !oka || !okb:
			case ia == x && !seen[ib]:
				seen[ib] = true
				s.comps[ib].Mate = &spacecraft.DockMate{End: e.bEnd, Host: ia, HostEnd: e.aEnd}
				queue = append(queue, ib)
			case ib == x && !seen[ia]:
				seen[ia] = true
				s.comps[ia].Mate = &spacecraft.DockMate{End: e.aEnd, Host: ib, HostEnd: e.bEnd}
				queue = append(queue, ia)
			}
		}
	}
	return s
}

// ReleaseVessel is U's general release (ADR 0074 decision 4): component k and
// everything docked through it leave as one vessel. The side holding the flown
// component keeps c.ID, the slate slot, the hold and the target; the parent's
// side keeps the composite's name, the other side its own. Both sides keep
// their stage order; the pair parts along the seam's port axis, by mass.
func (w *World) ReleaseVessel(idx, k int) bool {
	if idx < 0 || idx >= len(w.Crafts) || w.Crafts[idx] == nil {
		return false
	}
	c := w.Crafts[idx]
	c.ReconcileDockedComponents()
	if w.UndockRefusal(idx) != "" {
		return false
	}
	t := newReleaseTree(c)
	lay, ok := DockLayout(c)
	if t == nil || !ok || k < 0 || k >= len(c.DockedComponents) || k == t.parent {
		return false
	}
	w.StopRaise(idx)
	comps := c.DockedComponents
	start := make([]int, len(comps))
	for i := 1; i < len(comps); i++ {
		start[i] = start[i-1] + len(comps[i-1].Stages)
	}
	var edges []releaseEdge
	for j := 1; j < len(comps); j++ {
		m := effectiveMate(comps, j)
		edges = append(edges, releaseEdge{j, m.Host, m.End, m.HostEnd})
	}
	inB := t.members(k)
	inA := make([]bool, len(inB))
	for i := range inA {
		inA[i] = !inB[i]
	}
	sideA, sideB := buildReleaseSide(c, inA, start, edges), buildReleaseSide(c, inB, start, edges)

	axis := stackAxis(c)
	side := SideDir(axis, c.State.R, c.State.V)
	to3 := func(u, l float64) orbital.Vec3 { return axis.Scale(u).Add(side.Scale(l)) }
	// Where a side's first block was drawn: its bottom sits at that block's
	// Bottom, its nose along the block's Axis.
	place := func(s releaseSide) (orbital.Vec3, orbital.Vec3) {
		p := lay[s.old[0]]
		return c.EngineEnd().Add(to3(p.Bottom.U+p.Axis.U*dockPortTipInsetM, p.Bottom.L+p.Axis.L*dockPortTipInsetM)), to3(p.Axis.U, p.Axis.L)
	}
	host := t.par[k]
	hSpecs, _ := blockPortSpecs(comps[host].Stages)
	_, face := lay[host].endGeom(t.parEnd[k], specT(hSpecs, t.parEnd[k]))
	dir := to3(face.U, face.L) // from the host's port toward the leaving vessel

	flownInB := inB[t.flown]
	oldID, name, v0 := c.ID, c.Name, c.State.V
	make1 := func(s releaseSide, parentSide bool, identity int, flown bool) *spacecraft.Spacecraft {
		r, nose := place(s)
		var v *spacecraft.Spacecraft
		if flown {
			v = c
			v.Stages = s.stages
		} else {
			v = w.restoreComponentCraft(c, comps[identity], s.stages, r, c.State.V)
			v.ID = comps[identity].CraftID
			w.claimCraftID(v)
			v.HoldInertial()
		}
		if s.old[0] != 0 || !flown { // the identity of the vessel that now leads
			id := comps[identity]
			v.LoadoutID, v.Role, v.Glyph, v.Color = id.LoadoutID, id.Role, id.Glyph, id.Color
		}
		v.Name = comps[identity].Name
		if parentSide {
			v.Name = name
		}
		v.CurrentAttitudeDir = nose
		v.DockedComponents, v.NewestSeam = nil, 0
		if flown && (len(s.comps) < 2 || s.old[0] != 0) {
			v.DecouplePlan = nil // the plan was for the stack that was
		}
		if len(s.comps) > 1 {
			v.DockedComponents = s.comps
		}
		spacecraft.EnsureCommandSource(v)
		v.SyncFields()
		v.State.M = v.TotalMass()
		PlaceEngineEnd(v, r)
		return v
	}
	var lead, other, gone, stay *spacecraft.Spacecraft // gone is the side that leaves (B)
	if flownInB {
		other = make1(sideA, true, t.parent, false)
		lead = make1(sideB, false, k, true)
		gone, stay = lead, other
	} else {
		other = make1(sideB, false, k, false)
		lead = make1(sideA, true, t.parent, true)
		gone, stay = other, lead
	}
	lead.ID = oldID
	if mTot := stay.TotalMass() + gone.TotalMass(); mTot > 0 {
		gone.State.V = v0.Add(dir.Scale(stay.TotalMass() / mTot * UndockSpringMS))
		stay.State.V = v0.Add(dir.Scale(-gone.TotalMass() / mTot * UndockSpringMS))
	}
	w.armLocalReArms([]*spacecraft.Spacecraft{lead, other})
	w.Crafts = append(w.Crafts[:idx+1], append([]*spacecraft.Spacecraft{other}, w.Crafts[idx+1:]...)...)
	w.SetActiveCraftIdx(idx)
	w.StopManualBurn()
	if len(lead.DockedComponents) == 0 { // a lone flown vessel flies the hold it had before the latch
		w.restoreHold(lead, comps[t.flown].AttitudeMode, true)
	}
	w.recordSplit([]*spacecraft.Spacecraft{lead, other}, name, false)
	return true
}

// UndockDefaultRow is the row U selects: the seam of the newest dock (the
// block docked last against the rest), the vessel on its far side from the
// parent. Falls back to the last row.
func (w *World) UndockDefaultRow(idx int) int {
	rows := w.ReleaseRows(idx)
	if len(rows) == 0 {
		return -1
	}
	c := w.Crafts[idx]
	t, k0 := newReleaseTree(c), c.NewestSeamStart()
	pick := rows[len(rows)-1].Comp
	for _, r := range rows {
		if (r.Comp >= k0) != (t.par[r.Comp] >= k0) {
			pick = r.Comp
		}
	}
	return pick
}

// ReleaseSIVB is the U row that parts component k's own S-IVB and nothing else
// (the CSM docked to an LM that is still on its S-IVB). The stage becomes a
// vessel of its own with its own fuel, at the place its block was drawn, pushed
// off along the block's axis; the vessels stay docked, the flown one keeps c.ID,
// the slate slot, the hold and the target, and every component that stays keeps
// its place in the world: the stack origin moves with the stage that left.
func (w *World) ReleaseSIVB(idx, k int) bool {
	if idx < 0 || idx >= len(w.Crafts) || w.Crafts[idx] == nil {
		return false
	}
	c := w.Crafts[idx]
	c.ReconcileDockedComponents()
	if w.UndockRefusal(idx) != "" || k < 0 || k >= len(c.DockedComponents) || !sivbRow(c, k) || BoosterSolidsLit(c) {
		return false
	}
	t := newReleaseTree(c)
	lay, ok := DockLayout(c)
	if t == nil || !ok {
		return false
	}
	w.StopRaise(idx)
	comps := append([]spacecraft.DockedComponent(nil), c.DockedComponents...)
	s0 := 0
	for i := 0; i < k; i++ {
		s0 += len(comps[i].Stages)
	}
	n := len(comps[k].Stages)
	axis := stackAxis(c)
	side := SideDir(axis, c.State.R, c.State.V)
	to3 := func(u, l float64) orbital.Vec3 { return axis.Scale(u).Add(side.Scale(l)) }
	p := lay[k]
	at := c.EngineEnd().Add(to3(p.Bottom.U+p.Axis.U*dockPortTipInsetM, p.Bottom.L+p.Axis.L*dockPortTipInsetM))
	nose, away := to3(p.Axis.U, p.Axis.L), to3(-p.Axis.U, -p.Axis.L)
	ref := t.flown // a component that stays whole keeps its world place
	if ref == k {
		ref = 0
		if k == 0 {
			ref = 1
		}
	}
	before := c.EngineEnd().Add(to3(lay[ref].Bottom.U, lay[ref].Bottom.L))

	dropped := append([]spacecraft.Stage(nil), c.Stages[s0])
	dropped[0].ReleaseReserve()
	rest := append([]spacecraft.Stage(nil), c.Stages[s0+1:s0+n]...)
	c.Stages = append(append([]spacecraft.Stage(nil), c.Stages[:s0]...), c.Stages[s0+1:]...)
	delete(w.recRT, c.ID)
	if len(c.DecouplePlan) > 0 {
		if s0 == 0 && c.DecouplePlan[0] == 1 {
			c.DecouplePlan = c.DecouplePlan[1:]
		} else {
			c.DecouplePlan = nil
		}
	}
	wasName := comps[k].Name
	comps[k] = spacecraft.RebuildComponentAround(comps[k], rest)
	if n := rest[spacecraft.LitStageIdx(rest)].Name; n != "" {
		comps[k].Name = n
	}
	c.DockedComponents = comps
	if c.Name == wasName {
		c.Name = comps[k].Name
	}
	c.SyncFields()
	c.State.M = c.TotalMass()
	if lay2, ok := DockLayout(c); ok {
		PlaceEngineEnd(c, before.Sub(to3(lay2[ref].Bottom.U, lay2[ref].Bottom.L)))
	}

	gone := buildJettisonedCraft(dropped, c, at)
	gone.Name = w.nextCraftName(gone.Name)
	gone.CurrentAttitudeDir = nose
	PlaceEngineEnd(gone, at)
	if mTot := c.TotalMass() + gone.TotalMass(); mTot > 0 {
		v0 := c.State.V
		gone.State.V = v0.Add(away.Scale(c.TotalMass() / mTot * UndockSpringMS))
		c.State.V = v0.Add(away.Scale(-gone.TotalMass() / mTot * UndockSpringMS))
	}
	gone.HoldInertial()
	w.stampCraftID(gone)
	w.Crafts = append(w.Crafts, gone)
	w.armLocalReArms([]*spacecraft.Spacecraft{c, gone})
	w.stagedThisSession = true
	w.recordStage(c, dropped)
	return true
}
