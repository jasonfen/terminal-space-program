// Package sim - the rows behind the `t` target menu (ADR 0066 decision 2).
// One-line reason for a new file: a new read-only view over targetCycle,
// Sites and Ghosts that no existing slice owns.

package sim

import (
	"sort"

	"github.com/jasonfen/terminal-space-program/internal/missions"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// TargetGroup is a menu section, in display order.
type TargetGroup int

const (
	GroupVessels TargetGroup = iota
	GroupSites
	GroupPartners
	GroupBodies
)

// TargetRow is one selectable row. Target is what a commit aims at; Own marks
// a site you may rename or delete; Count is the released batch size (>1).
type TargetRow struct {
	Group TargetGroup
	Target
	Name  string
	DistM float64
	Own   bool
	Wreck bool
	Point bool // a SiteFix: a lat/lon with no LZs
	Count int
	LZs   int // the site's LZ count (site rows)
	// Ports is the vessel's port-row count when it has more than one (the card
	// shows a fold arrow); IsPort marks a port row, whose Target.Port names the
	// port and Docked the vessel on it ("" is open).
	Ports  int
	IsPort bool
	Docked string
}

// TargetMenu lists the targets by group, nearest first inside each, plus the
// row `t t` takes: the one a single `t` press aimed at before the menu (the
// step after the current target in targetCycle). open is -1 when it has no row.
func (w *World) TargetMenu() (rows []TargetRow, open int) {
	sys := w.System()
	var from = w.CraftInertial()
	ac := w.ActiveCraft()
	cycle := w.targetCycle()
	for _, t := range cycle {
		switch t.Kind {
		case TargetCraft:
			c, _, ok := w.craftByID(t.CraftID)
			if !ok {
				continue
			}
			n := 0
			if c.BatchID != 0 {
				for _, o := range w.Crafts {
					if o != nil && o.BatchID == c.BatchID && o != ac {
						n++
					}
				}
			}
			dist := w.BodyPosition(c.Primary).Add(c.State.R).Sub(from).Norm()
			ports := vesselPortRows(c)
			if len(ports) < 2 {
				ports = nil
			}
			rows = append(rows, TargetRow{Group: GroupVessels, Target: t, Name: c.Name, Count: n, DistM: dist, Ports: len(ports)})
			for _, p := range ports { // equal DistM and a stable sort keep them under their vessel
				pt := t
				pt.Port = p.Key
				rows = append(rows, TargetRow{Group: GroupVessels, Target: pt, Name: p.Label, DistM: dist, IsPort: true, Docked: p.Docked})
			}
		case TargetBody:
			b := sys.Bodies[t.BodyIdx]
			rows = append(rows, TargetRow{Group: GroupBodies, Target: t, Name: b.EnglishName,
				DistM: w.BodyPosition(b).Sub(from).Norm()})
		}
	}
	if ac != nil {
		for _, s := range w.AllSites() {
			if s.Body != ac.Primary.EnglishName || s.System != sys.Name {
				continue
			}
			r, _ := surfacePointState(ac.Primary, s.LatDeg, s.LonDeg, w.Clock.SimTime)
			rows = append(rows, TargetRow{Group: GroupSites, Target: Target{Kind: TargetSite, SiteID: s.ID},
				Name: s.Name, LZs: s.LZs(), Own: s.Owner == "" && !s.Shipped(), Wreck: s.Kind == SiteWreck, Point: s.Kind == SiteFix,
				DistM: w.BodyPosition(ac.Primary).Add(r).Sub(from).Norm()})
		}
	}
	if ac != nil {
		for _, p := range w.PartnerSites {
			if p.Body != ac.Primary.EnglishName || p.System != sys.Name {
				continue
			}
			r, _ := surfacePointState(ac.Primary, p.LatDeg, p.LonDeg, w.Clock.SimTime)
			rows = append(rows, TargetRow{Group: GroupPartners,
				Target: Target{Kind: TargetSite, SiteID: p.ID, GhostOwner: p.Owner},
				Name:   p.Handle + ": " + p.Name, LZs: p.LZs(), Wreck: p.Kind == SiteWreck, Point: p.Kind == SiteFix,
				DistM: w.BodyPosition(ac.Primary).Add(r).Sub(from).Norm()})
		}
	}
	for _, g := range w.Ghosts {
		gt := Target{Kind: TargetGhost, CraftID: g.CraftID, GhostOwner: g.Owner}
		dist := g.Pos.Sub(from).Norm()
		ports := ghostPortRows(g)
		rows = append(rows, TargetRow{Group: GroupPartners, Target: gt, Name: g.Handle + ": " + g.Name, DistM: dist, Ports: len(ports)})
		for _, p := range ports { // the friend's ports under their vessel, a visitor named on its port (ADR 0074 decision 7)
			pt := gt
			pt.Port = p.Key
			rows = append(rows, TargetRow{Group: GroupPartners, Target: pt, Name: p.Label, DistM: dist, IsPort: true, Docked: p.Docked})
		}
	}
	sort.SliceStable(rows, func(a, b int) bool {
		if rows[a].Group != rows[b].Group {
			return rows[a].Group < rows[b].Group
		}
		return rows[a].DistM < rows[b].DistM
	})
	open = -1
	if len(cycle) > 1 {
		idx := 0
		for i, t := range cycle {
			if t.SameAim(w.Target) {
				idx = i
				break
			}
		}
		next := cycle[(idx+1)%len(cycle)]
		for i, r := range rows {
			if !r.IsPort && r.Target.SameAim(next) {
				open = i
			}
		}
	}
	return rows, open
}

// RecentActions is the event-objective sink as of now (ADR 0025 section 6),
// read by the tui tests that pin a menu commit records cycle_target.
func (w *World) RecentActions() []missions.Action { return w.recentActions }

// PortRow is one line under a vessel in the t card: a port, open or with the
// vessel docked on it.
type PortRow struct {
	Key, Label, Docked string
}

// vesselPortRows lists the ports the t card shows for a vessel: every free
// port, and every port a visitor hangs on (named for the visitor). The ports a
// vessel itself hangs by (its side of a seam toward the parent) are not
// listed: they are the parent's rows. Labels are NASA's axial and radial with
// our number; a port of a component other than the parent also names it.
func vesselPortRows(c *spacecraft.Spacecraft) []PortRow {
	t := newReleaseTree(c)
	if t == nil {
		specs, _ := blockPortSpecs(c.Stages)
		var out []PortRow
		for _, sp := range specs {
			out = append(out, PortRow{sp.End, PortLabel(sp.End), ""})
		}
		return out
	}
	comps := c.DockedComponents
	over := map[string]int{} // port key -> component hanging on it
	for k := 1; k < len(comps); k++ {
		m := effectiveMate(comps, k)
		over[PortKey(m.Host, m.HostEnd)], over[PortKey(k, m.End)] = k, m.Host
	}
	var out []PortRow
	for k, comp := range comps {
		specs, _ := blockPortSpecs(comp.Stages)
		for _, sp := range specs {
			key := PortKey(k, sp.End)
			label := PortLabel(sp.End)
			if k != t.parent {
				label = comp.Name + " " + label
			}
			n, taken := over[key]
			switch {
			case !taken:
				out = append(out, PortRow{key, label, ""})
			case t.par[n] == k:
				out = append(out, PortRow{key, label, comps[n].Name})
			}
		}
	}
	return out
}

// ghostPortRows are the t card rows under a friend's vessel: its open ports
// and the ports a visitor is on, from the report. Fewer than two (one port, or
// a report from an older build) shows no fold, as for a local vessel. A label
// two ports share also names the part it is on.
func ghostPortRows(g Ghost) []PortRow {
	var out []PortRow
	seen := map[string]int{}
	rank := map[string]int{spacecraft.PortEndTop: 0, spacecraft.PortEndBottom: 1, spacecraft.PortEndSideA: 2, spacecraft.PortEndSideB: 3}
	ports := append([]GhostPort(nil), g.Ports...)
	sort.SliceStable(ports, func(i, j int) bool { return rank[ports[i].End] < rank[ports[j].End] }) // open and docked in one order: axial 1, 2, radial 1, 2
	g.Ports = ports
	for _, p := range g.Ports {
		if p.End != "" {
			seen[PortLabel(p.End)]++
		}
	}
	for _, p := range g.Ports {
		if p.End == "" {
			continue
		}
		label := PortLabel(p.End)
		if seen[label] > 1 && p.Name != "" {
			label = p.Name + " " + label
		}
		out = append(out, PortRow{GhostPortKey(p), label, p.Docked})
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// ActivePortRows lists the active vessel's ports the way the t card does for a
// target: open ones, and the vessel docked on each other one (the docked box).
func (w *World) ActivePortRows() []PortRow {
	if c := w.ActiveCraft(); c != nil {
		return vesselPortRows(c)
	}
	return nil
}
