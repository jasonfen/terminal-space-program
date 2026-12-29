// Package sim - the mate-tree layout of a docked vessel (ADR 0074). One-line
// reason for a new file: derived geometry from the DockedComponent mate record,
// which no existing slice owns; dockport.go keeps the lone-vessel geometry.

package sim

import (
	"fmt"
	"math"

	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// v2 is a point or direction in the orbit plane: U along the vessel's nose
// axis, L along its side-a direction.
type v2 struct{ U, L float64 }

func (a v2) add(b v2) v2        { return v2{a.U + b.U, a.L + b.L} }
func (a v2) sub(b v2) v2        { return v2{a.U - b.U, a.L - b.L} }
func (a v2) scale(k float64) v2 { return v2{a.U * k, a.L * k} }

// sideOf is the side-a direction of a body whose axis is d: the axis turned a
// quarter about the orbit normal, exactly as SideDir turns the nose.
func sideOf(d v2) v2 { return v2{-d.L, d.U} }

// portSpec is one port a block declares: its end, where along the block's body
// axis it sits (T from the bottom edge, metres) and the stage that carries it.
type portSpec struct {
	End  string
	T    float64
	Name string
}

// blockPortSpecs lists the ports of a run of stages in the order top, bottom,
// side-a, side-b, and the run's drawn length. Top ports are the top stage's,
// bottom ports the first stage's; a radial port sits at the middle of the stage
// that declares it, so it works on a stack of several stages.
func blockPortSpecs(stages []spacecraft.Stage) (specs []portSpec, lenM float64) {
	lenM = float64(StackRows(stages)) * DockStrideM
	if len(stages) == 0 {
		return nil, lenM
	}
	top := stages[len(stages)-1]
	for _, p := range top.Ports() {
		if p.End == spacecraft.PortEndTop {
			specs = append(specs, portSpec{p.End, lenM, top.Name})
		}
	}
	for _, p := range stages[0].Ports() {
		if p.End == spacecraft.PortEndBottom {
			specs = append(specs, portSpec{p.End, 0, stages[0].Name})
		}
	}
	for _, end := range []string{spacecraft.PortEndSideA, spacecraft.PortEndSideB} {
		for k, s := range stages {
			for _, p := range s.Ports() {
				if p.End == end {
					lo := float64(StackRows(stages[:k])+seamGapRows(stages, k)) * DockStrideM
					specs = append(specs, portSpec{end, lo + float64(s.LaunchSpriteRowsPx)*DockStrideM/2, s.Name})
				}
			}
		}
	}
	return specs, lenM
}

// BlockPlace is where one docked component lies, in the vessel's (U, L) plane
// relative to the engine end of component 0. Bottom is the middle of the body's bottom
// edge, Axis the unit direction from the body's bottom to its top (a block
// docked by its nose lies with its Axis pointing at the host).
type BlockPlace struct {
	Comp         int
	Bottom, Axis v2
	LenM, WidthM float64
}

// endGeom is the point and outward facing of a block's port end. t is the
// body coordinate of a radial port (a negative t means mid-block).
func (b BlockPlace) endGeom(end string, t float64) (pt, face v2) {
	if t < 0 {
		t = b.LenM / 2
	}
	switch end {
	case spacecraft.PortEndBottom:
		return b.Bottom, b.Axis.scale(-1)
	case spacecraft.PortEndSideA:
		s := sideOf(b.Axis)
		return b.Bottom.add(b.Axis.scale(t)).add(s.scale(b.WidthM / 2)), s
	case spacecraft.PortEndSideB:
		s := sideOf(b.Axis)
		return b.Bottom.add(b.Axis.scale(t)).sub(s.scale(b.WidthM / 2)), s.scale(-1)
	}
	return b.Bottom.add(b.Axis.scale(b.LenM)), b.Axis
}

// farEnd is the end of a block opposite the one it hangs on: where the legacy
// chain's next block docks.
func farEnd(m *spacecraft.DockMate) string { return spacecraft.FarEnd(m) }

// effectiveMate: see spacecraft.EffectiveMate.
func effectiveMate(comps []spacecraft.DockedComponent, k int) *spacecraft.DockMate {
	return spacecraft.EffectiveMate(comps, k)
}

// DockLayout places every component of a docked vessel from its mate tree.
// ok is false for a lone vessel or a record that does not tile the stages (the
// plain linear stack is drawn then). Stage order is untouched: the layout only
// says where each component's stages lie, so a component docked on component
// 0's bottom end lies below it while its stages stay above in Stages.
func DockLayout(c *spacecraft.Spacecraft) ([]BlockPlace, bool) {
	if DockSeams(c) == nil {
		return nil, false
	}
	comps := c.DockedComponents
	out := make([]BlockPlace, len(comps))
	done := make([]bool, len(comps))
	busy := make([]bool, len(comps))
	var place func(k int) bool
	place = func(k int) bool {
		if done[k] {
			return true
		}
		if busy[k] {
			return false // a cycle in a damaged record
		}
		busy[k] = true
		defer func() { busy[k] = false }()
		specs, lenM := blockPortSpecs(comps[k].Stages)
		pl := BlockPlace{Comp: k, LenM: lenM, WidthM: StackWidthM(comps[k].Stages)}
		if k == 0 && comps[0].Mate == nil {
			pl.Axis, pl.Bottom = v2{1, 0}, v2{-dockPortTipInsetM, 0}
			out[k], done[k] = pl, true
			return true
		}
		m := effectiveMate(comps, k)
		if m == nil || m.Host < 0 || m.Host >= len(comps) || m.Host == k || !place(m.Host) {
			return false
		}
		hSpecs, _ := blockPortSpecs(comps[m.Host].Stages)
		hp, hface := out[m.Host].endGeom(m.HostEnd, specT(hSpecs, m.HostEnd))
		pp := hp.add(hface.scale(DockSeamGapM))
		switch m.End {
		case spacecraft.PortEndTop:
			pl.Axis = hface.scale(-1)
		case spacecraft.PortEndBottom:
			pl.Axis = hface
		case spacecraft.PortEndSideA:
			pl.Axis = v2{-hface.L, hface.U}
		default: // side-b
			pl.Axis = v2{hface.L, -hface.U}
		}
		t := specT(specs, m.End)
		if t < 0 {
			t = lenM / 2
		}
		switch m.End {
		case spacecraft.PortEndTop:
			t = lenM
		case spacecraft.PortEndBottom:
			t = 0
		}
		pl.Bottom = pp.sub(pl.Axis.scale(t))
		switch m.End {
		case spacecraft.PortEndSideA:
			pl.Bottom = pl.Bottom.sub(sideOf(pl.Axis).scale(pl.WidthM / 2))
		case spacecraft.PortEndSideB:
			pl.Bottom = pl.Bottom.add(sideOf(pl.Axis).scale(pl.WidthM / 2))
		}
		out[k], done[k] = pl, true
		return true
	}
	for k := range comps {
		if !place(k) {
			return nil, false
		}
	}
	return out, true
}

// specT is the body coordinate of the port on end, or -1 when the block
// declares none there (the geometry is still defined: the seam is real).
func specT(specs []portSpec, end string) float64 {
	for _, s := range specs {
		if s.End == end {
			return s.T
		}
	}
	return -1
}

// PortKey names a port in Target.Port and the t card: the plain end for
// component 0, "k:end" for a port on component k, so two ports of one vessel
// never share a name.
func PortKey(comp int, end string) string {
	if comp == 0 {
		return end
	}
	return fmt.Sprintf("%d:%s", comp, end)
}

// freeDockPorts lists the ports of a laid-out vessel that nothing is docked
// on, in component order then top, bottom, side-a, side-b.
func freeDockPorts(c *spacecraft.Spacecraft, lay []BlockPlace) []DockPort {
	comps := c.DockedComponents
	taken := map[string]bool{}
	for k := range comps {
		if m := effectiveMate(comps, k); m != nil {
			taken[PortKey(m.Host, m.HostEnd)] = true
			taken[PortKey(k, m.End)] = true
		}
	}
	var out []DockPort
	for k, comp := range comps {
		specs, _ := blockPortSpecs(comp.Stages)
		for _, s := range specs {
			if taken[PortKey(k, s.End)] {
				continue
			}
			pt, face := lay[k].endGeom(s.End, s.T)
			out = append(out, DockPort{Name: s.Name, End: s.End, Comp: k, Key: PortKey(k, s.End),
				OffsetM: pt.U, LateralM: pt.L, DirU: face.U, DirL: face.L})
		}
	}
	return out
}

// declaredPorts is how many ports the vessel's parts declare, free or not: the
// parent rule's "more ports".
func declaredPorts(c *spacecraft.Spacecraft) int {
	if len(c.DockedComponents) == 0 {
		s, _ := blockPortSpecs(c.Stages)
		return len(s)
	}
	n := 0
	for _, comp := range c.DockedComponents {
		s, _ := blockPortSpecs(comp.Stages)
		n += len(s)
	}
	return n
}

// SeamPlace is one mate seam of a laid-out vessel: the middle of the gap, the
// way the host's port faces, and the narrower hull's width, for the joint line.
type SeamPlace struct {
	PointU, PointL, FaceU, FaceL, WidthM float64
}

// DockSeamPlaces lists the seams of a laid-out vessel in component order.
func DockSeamPlaces(c *spacecraft.Spacecraft, lay []BlockPlace) []SeamPlace {
	var out []SeamPlace
	for k := 1; k < len(c.DockedComponents) && k < len(lay); k++ {
		m := effectiveMate(c.DockedComponents, k)
		hSpecs, _ := blockPortSpecs(c.DockedComponents[m.Host].Stages)
		hp, face := lay[m.Host].endGeom(m.HostEnd, specT(hSpecs, m.HostEnd))
		mid := hp.add(face.scale(DockSeamGapM / 2))
		out = append(out, SeamPlace{mid.U, mid.L, face.U, face.L, math.Min(lay[m.Host].WidthM, lay[k].WidthM)})
	}
	return out
}

// HasMates reports whether any component records its own seam (so the picture
// needs the layout, not the straight chain).
func HasMates(c *spacecraft.Spacecraft) bool {
	if c == nil {
		return false
	}
	for _, k := range c.DockedComponents {
		if k.Mate != nil {
			return true
		}
	}
	return false
}

// PortLabel is the name the player reads for a port end: NASA's axial and
// radial with our number (ADR 0074 Q2), the same on every vessel so the ring
// in the picture, the t card row and the docked box agree.
func PortLabel(end string) string {
	switch end {
	case spacecraft.PortEndTop:
		return "axial 1"
	case spacecraft.PortEndBottom:
		return "axial 2"
	case spacecraft.PortEndSideA:
		return "radial 1"
	case spacecraft.PortEndSideB:
		return "radial 2"
	}
	return end
}

// ReportPort is one port of a vessel as the wire says it (relay.PortState):
// the free ports, and the ports a visitor hangs on with the visitor's name.
type ReportPort struct {
	DockPort
	Docked string
}

// ReportPorts lists a laid-out vessel's ports for a report: every free port,
// then every port a visitor is docked on (named for the visitor). A lone
// vessel, or a record that does not tile, lists its free ports as
// VesselPortGeometry derives them.
func ReportPorts(c *spacecraft.Spacecraft) []ReportPort {
	g := VesselPortGeometry(c)
	var out []ReportPort
	for _, p := range g.Ports { // a report measures from the engine end it carries
		p.OffsetM -= g.Base.U
		p.LateralM -= g.Base.L
		out = append(out, ReportPort{DockPort: p})
	}
	lay, ok := DockLayout(c)
	if !ok {
		return out
	}
	t := newReleaseTree(c)
	if t == nil {
		return out
	}
	comps := c.DockedComponents
	for k := 1; k < len(comps); k++ {
		m := effectiveMate(comps, k)
		for _, side := range []struct {
			comp int
			end  string
			by   int
		}{{m.Host, m.HostEnd, k}, {k, m.End, m.Host}} {
			if t.par[side.by] != side.comp { // the vessel hangs by this port: it is the parent's row
				continue
			}
			specs, _ := blockPortSpecs(comps[side.comp].Stages)
			pt, face := lay[side.comp].endGeom(side.end, specT(specs, side.end))
			out = append(out, ReportPort{DockPort: DockPort{Name: specName(specs, side.end), End: side.end,
				Comp: side.comp, Key: PortKey(side.comp, side.end), OffsetM: pt.U, LateralM: pt.L, DirU: face.U, DirL: face.L},
				Docked: comps[side.by].Name})
		}
	}
	return out
}

func specName(specs []portSpec, end string) string {
	for _, s := range specs {
		if s.End == end {
			return s.Name
		}
	}
	return ""
}

// ReportBlock is one component's hull in the stack plane: bottom and top as
// (U along the axis, L along side-a) and the width.
type ReportBlock struct{ U0, L0, U1, L1, W float64 }

// ReportBlocks is the drawn hull of a docked vessel for a report, one block
// per component; nil for a lone vessel (its hull is the one straight segment).
func ReportBlocks(c *spacecraft.Spacecraft) []ReportBlock {
	lay, ok := DockLayout(c)
	if !ok {
		return nil
	}
	out := make([]ReportBlock, len(lay))
	for i, b := range lay {
		top := b.Bottom.add(b.Axis.scale(b.LenM))
		out[i] = ReportBlock{b.Bottom.U, b.Bottom.L, top.U, top.L, b.WidthM}
	}
	return out
}
