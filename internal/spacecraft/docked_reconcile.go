package spacecraft

import "fmt"

// ReconcileDockedComponents keeps the composite's docked-component breakdown
// in step with the live stack after stages left it from the BOTTOM (staging,
// a Decouple Plan group, a dropped Dragon trunk, a lit-stage drop). The
// components are bottom-to-top, so the stages that left are the leading ones:
// they are trimmed off the front of the component list, a component whose
// stages are all gone is removed, and a component that lost only some is
// rebuilt around what remains (its flat mirrors and bottom-stage identity).
//
// Without this the components sum to more stages than the stack holds, the
// tiling check Undock relies on fails, and Undock drops to the legacy flat
// rebuild that carries no probe core, antenna or port (#707).
//
// It touches nothing unless every component records its stages and they
// claim MORE than the live stack (fewer, or a component without a breakdown,
// is not a bottom drop and cannot be repaired from here). Once fewer than two
// components remain the vessel is no longer a composite and the list is
// cleared, as Deploy does (unless the one left is a cross-player guest's). Reports whether it changed anything. Idempotent.
func (c *Spacecraft) ReconcileDockedComponents() bool {
	if c == nil || len(c.DockedComponents) == 0 {
		return false
	}
	sum := 0
	for _, dc := range c.DockedComponents {
		if len(dc.Stages) == 0 {
			return false
		}
		sum += len(dc.Stages)
	}
	excess := sum - len(c.Stages)
	if excess <= 0 {
		return false
	}
	comps := append([]DockedComponent(nil), c.DockedComponents...)
	for excess > 0 && len(comps) > 0 {
		n := len(comps[0].Stages)
		if n <= excess {
			excess -= n
			comps = comps[1:]
			c.NewestSeam-- // the marked block moved down with the components
			continue
		}
		comps[0] = RebuildComponentAround(comps[0], comps[0].Stages[excess:])
		excess = 0
	}
	// Mates name components by index and form a tree: cut it where the front
	// components went (see RerootMates). A stack with no mates anywhere is the
	// plain legacy chain and stays record-less.
	if popped := len(c.DockedComponents) - len(comps); popped > 0 && anyMate(c.DockedComponents) {
		cut := RerootMates(c.DockedComponents, popped, popped)
		for i := range comps {
			if m := cut[popped+i].Mate; m != nil {
				comps[i].Mate = &DockMate{End: m.End, Host: m.Host - popped, HostEnd: m.HostEnd}
			} else {
				comps[i].Mate = nil
			}
		}
	}
	// A lone survivor tagged with a cross-player Owner stays: it is the only
	// record that the stack is now a guest's alone (the ledger hands it back).
	if len(comps) < 2 && !(len(comps) == 1 && comps[0].Owner != "") {
		comps = nil
	}
	c.DockedComponents = comps
	if c.NewestSeam < 0 {
		c.NewestSeam = 0
	}
	return true
}

// NewestSeamStart is the index of the first component of the block docked
// last (ADR 0063 §4): NewestSeam when it is a real seam (1..n-1), else the
// last component. 0 for a vessel with fewer than two components.
func (c *Spacecraft) NewestSeamStart() int {
	n := len(c.DockedComponents)
	if n < 2 {
		return 0
	}
	if c.NewestSeam >= 1 && c.NewestSeam < n {
		return c.NewestSeam
	}
	return n - 1
}

// RebuildComponentAround returns dc re-recorded around the stages that are
// left of it: same name, role, owner and craft ID, with the flat mirrors and
// the bottom-stage identity (loadout, glyph, colour) taken from the survivors.
func RebuildComponentAround(dc DockedComponent, left []Stage) DockedComponent {
	tmp := &Spacecraft{Stages: append([]Stage(nil), left...)}
	tmp.SyncFields()
	bottom := tmp.Stages[0]
	out := tmp.AsDockedComponent()
	out.Name, out.Role = dc.Name, dc.Role
	out.Owner, out.CraftID = dc.Owner, dc.CraftID
	out.AttitudeMode = dc.AttitudeMode // the pre-latch hold survives a stage drop while docked
	out.Mate = dc.Mate
	out.DockedEnds = dc.DockedEnds
	out.LoadoutID, out.Glyph, out.Color = bottom.LoadoutID, bottom.Glyph, bottom.Color
	return out
}

// PartsOfStages summarises the hardware a group of stages carries as one
// stage's worth: the strongest command source (crewed over probe), the
// longest-ranged antenna, and every docking port. Used by Undock's flat
// fallback so collapsing a component to a single stage never strips its parts.
func PartsOfStages(stages []Stage) (command, antennaKind string, antennaRangeM float64, ports []PartPort) {
	for _, st := range stages {
		switch {
		case st.CommandSource == CommandCrewed:
			command = CommandCrewed
		case st.CommandSource == CommandProbe && command != CommandCrewed:
			command = CommandProbe
		}
		if st.AntennaKind != AntennaNone && (st.AntennaRangeM > antennaRangeM ||
			(st.AntennaRangeM == antennaRangeM && st.AntennaKind == AntennaRelay)) {
			antennaKind, antennaRangeM = st.AntennaKind, st.AntennaRangeM
		}
		ports = append(ports, st.PartPorts...)
	}
	return command, antennaKind, antennaRangeM, ports
}

func anyMate(comps []DockedComponent) bool {
	for _, k := range comps {
		if k.Mate != nil {
			return true
		}
	}
	return false
}

// FarEnd is the end of a component opposite the one it docked by (top for the
// root, which has no mate).
func FarEnd(m *DockMate) string {
	if m == nil || m.End == PortEndBottom {
		return PortEndTop
	}
	return PortEndBottom
}

// EffectiveMate is component k's seam: its own record, or for a record-less
// component the legacy chain: nose to the far end of component k-1. nil for 0.
func EffectiveMate(comps []DockedComponent, k int) *DockMate {
	if k <= 0 {
		return nil
	}
	if m := comps[k].Mate; m != nil {
		return m
	}
	var prev *DockMate
	if k-1 > 0 {
		prev = EffectiveMate(comps, k-1)
	}
	return &DockMate{End: PortEndTop, Host: k - 1, HostEnd: FarEnd(prev)}
}

// RerootMates returns comps with every Mate rewritten so the tree hangs from
// root, over the components first.. only (those below first are gone). Each
// seam keeps its two ends; only which side is "child" changes. A component the
// seams no longer reach (its host was among those gone) docks nose first on the
// first free end of the lowest-numbered component already placed, so the result
// is always one tree over comps[first:], whatever was cut. Component first-1 and
// below are left with a nil mate and no meaning.
func RerootMates(comps []DockedComponent, root, first int) []DockedComponent {
	type edge struct {
		child, host  int
		end, hostEnd string
	}
	var edges []edge
	for k := first + 1; k < len(comps); k++ {
		m := EffectiveMate(comps, k)
		if m.Host >= first {
			edges = append(edges, edge{k, m.Host, m.End, m.HostEnd})
		}
	}
	out := append([]DockedComponent(nil), comps...)
	for i := range out {
		out[i].Mate = nil
	}
	seen := map[int]bool{root: true}
	used := map[string]bool{} // "k:end" in use by a seam that survives the cut
	for _, e := range edges {
		used[fmt.Sprintf("%d:%s", e.child, e.end)] = true
		used[fmt.Sprintf("%d:%s", e.host, e.hostEnd)] = true
	}
	freeEnd := func(k int) string {
		for _, end := range []string{PortEndTop, PortEndBottom, PortEndSideA, PortEndSideB} {
			if !used[fmt.Sprintf("%d:%s", k, end)] {
				return end
			}
		}
		return PortEndTop
	}
	link := func(child, host int, end, hostEnd string) {
		seen[child] = true
		out[child].Mate = &DockMate{End: end, Host: host, HostEnd: hostEnd}
	}
	grow := func(queue []int) {
		for len(queue) > 0 {
			p := queue[0]
			queue = queue[1:]
			for _, e := range edges {
				switch {
				case e.host == p && !seen[e.child]:
					link(e.child, p, e.end, e.hostEnd)
					queue = append(queue, e.child)
				case e.child == p && !seen[e.host]:
					link(e.host, p, e.hostEnd, e.end)
					queue = append(queue, e.host)
				}
			}
		}
	}
	grow([]int{root})
	for k := first; k < len(comps); k++ {
		if seen[k] {
			continue
		}
	attach:
		for h := first; h < len(comps); h++ {
			if !seen[h] {
				continue
			}
			if end := freeEnd(h); !used[fmt.Sprintf("%d:%s", h, end)] {
				ce := freeEnd(k)
				link(k, h, ce, end)
				used[fmt.Sprintf("%d:%s", k, ce)], used[fmt.Sprintf("%d:%s", h, end)] = true, true
				break attach
			}
		}
		grow([]int{k}) // whatever hangs on the loose piece comes with it
	}
	return out
}

// MarkDockedEnd records end on a copy-safe basis: it adds end to c's DockedEnds
// once.
func (c *DockedComponent) MarkDockedEnd(end string) {
	for _, e := range c.DockedEnds {
		if e == end {
			return
		}
	}
	c.DockedEnds = append(append([]string(nil), c.DockedEnds...), end)
}

func (c DockedComponent) hasDockedEnd(end string) bool {
	for _, e := range c.DockedEnds {
		if e == end {
			return true
		}
	}
	return false
}

// SeamIsDock says whether component k's seam to its host was made by docking:
// the mark on either end of the seam, else (a record with no mark, an old
// save) when either side was a vessel of its own, CraftID set. A seam of a
// spawned stack or pack, whose components have no CraftID, is not a dock.
func SeamIsDock(comps []DockedComponent, k int) bool {
	m := EffectiveMate(comps, k)
	if m == nil {
		return false
	}
	return comps[k].hasDockedEnd(m.End) || comps[m.Host].hasDockedEnd(m.HostEnd) ||
		comps[k].CraftID != 0 || comps[m.Host].CraftID != 0
}

// DockedCount is how many vessels were docked on: the seams that SeamIsDock.
func DockedCount(comps []DockedComponent) int {
	n := 0
	for k := 1; k < len(comps); k++ {
		if SeamIsDock(comps, k) {
			n++
		}
	}
	return n
}
