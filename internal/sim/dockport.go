package sim

import (
	"math"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Docking ports (ADR 0053 §2-3, slice A). A vessel's position (State.R) is
// the BOTTOM of its stack: the composed sprite's row 0 sits at the anchor
// and rows climb along CurrentAttitudeDir. So the nose, and the port on
// it, is R + L*a_hat with L = StackLengthM (composed stack rows x 1.5 m, less
// what each dock seam gives up), not a half
// height from a centre. Nothing here is stored: every call re-derives the
// geometry from the stack, and the port flag from the catalog
// (spacecraft.Stage.Ports).
//
// The row arithmetic mirrors launchStackLayout in tui/screens (sim cannot
// import the screens). Its parity with the drawn sprite is pinned by
// TestDockPortNoseRowsMatchDrawnSprite in that package, so the port a
// pilot reads about is the nose they are looking at.

const (
	// DockStrideM is one launch-sprite row in metres (screens.vesselSubPixelM).
	DockStrideM = 1.5

	// dockTaperThresholdRows / dockDefaultWidthPx / dockMinWidthPx mirror
	// launch_sprite.go's taperThreshold, defaultSpriteWidthPx and
	// minRenderedStageWidthPx.
	// dockPortTipInsetM is how far the port sits inside the hull length
	// L = rows*1.5 m. The composer draws row r as a dot at r*1.5 m from the
	// anchor, so a hull occupies -0.75 m to L-0.75 m along the axis, and its
	// nose, the edge a second hull's nose touches, is at L-0.75 m. ADR 0053
	// decision 2 says R+L*a_hat; that overshoots the drawn nose by half a
	// row, more than the 0.5 m gate and a 1.5 m visible gap between two
	// docked hulls. TestProximityPortMarkLandsOnDrawnNose measures this.
	dockPortTipInsetM = DockStrideM / 2

	// DockSeamGapM is the gap between two docked hulls' facing edges at every
	// dock seam, whatever the stages. Just over the 0.5 m port gate, so a
	// fresh undock sits outside the gate without leaning on the re-arm latch
	// (the #342 rule, TestUndockSeparationClearsDockingGates).
	DockSeamGapM = 0.6

	dockTaperThresholdRows = 6
	dockDefaultWidthPx     = 2
	dockMinWidthPx         = 4
)

// StackRows is the composed sprite's total height in rows, taper and
// separator rows included: the same count launchStackLayout produces.
func StackRows(stages []spacecraft.Stage) int {
	rows := 0
	sideTop := 0
	for i, s := range stages {
		if s.LaunchSpriteRowsPx <= 0 {
			continue
		}
		if boosterPair(stages, i) {
			// Two side columns (ADR 0058 decision 10): no height, taper or
			// separator of their own; they only set a floor on the height.
			sideTop = max(sideTop, rows+s.LaunchSpriteRowsPx)
			continue
		}
		rows += s.LaunchSpriteRowsPx
		if i+1 < len(stages) {
			up := stages[i+1]
			if s.LaunchSpriteRowsPx >= dockTaperThresholdRows && up.LaunchSpriteRowsPx >= dockTaperThresholdRows {
				rows++
			}
			if up.LaunchSpriteRowsPx > 0 {
				rows++
			}
		}
	}
	return max(rows, sideTop)
}

// seamGapRows is the taper plus separator rows launchStackLayout puts between
// stages[seam-1] and stages[seam]: the gap a dock seam replaces with
// DockSeamGapM. 0 for a seam out of range or with no drawn stage below it.
func seamGapRows(stages []spacecraft.Stage, seam int) int {
	if seam <= 0 || seam >= len(stages) {
		return 0
	}
	s, up := stages[seam-1], stages[seam]
	if s.LaunchSpriteRowsPx <= 0 || boosterPair(stages, seam-1) {
		return 0
	}
	rows := 0
	if s.LaunchSpriteRowsPx >= dockTaperThresholdRows && up.LaunchSpriteRowsPx >= dockTaperThresholdRows {
		rows++
	}
	if up.LaunchSpriteRowsPx > 0 {
		rows++
	}
	return rows
}

// StackLengthM is the drawn stack's length in metres, row grid to the top row
// (StackRows x DockStrideM) with each dock seam's gap shrunk to DockSeamGapM.
// With no seams it is exactly StackRows x DockStrideM. Every sim length that
// crosses a seam uses it, and the renderers shift what is above a seam by the
// same amount (screens.joinSeamGaps), so the two cannot drift.
func StackLengthM(stages []spacecraft.Stage, seams []int) float64 {
	l := float64(StackRows(stages)) * DockStrideM
	for _, sm := range seams {
		if g := seamGapRows(stages, sm); g > 0 {
			l -= float64(g)*DockStrideM - DockSeamGapM
		}
	}
	return l
}

// boosterPair mirrors launch_sprite.go's boosterPairAt: stages[i] is marked
// and the stage above it is drawn, so it paints as two columns beside it.
func boosterPair(stages []spacecraft.Stage, i int) bool {
	return stages[i].LitWithAbove && i+1 < len(stages) && stages[i+1].LaunchSpriteRowsPx > 0
}

// StackWidthPx is the widest stage body in sprite pixels (rendered width,
// i.e. after the default and the minimum are applied).
func StackWidthPx(stages []spacecraft.Stage) int {
	maxW := 0
	for i, s := range stages {
		if s.LaunchSpriteRowsPx <= 0 {
			continue
		}
		w := s.LaunchSpriteWidthPx
		if w <= 0 {
			w = dockDefaultWidthPx
		}
		authored := w
		if w < dockMinWidthPx {
			w = dockMinWidthPx
		}
		if boosterPair(stages, i) {
			// Side columns: the extent is core width + 2 columns + 2 gaps.
			col := max(1, authored/2)
			up := stages[i+1].LaunchSpriteWidthPx
			if up <= 0 {
				up = dockDefaultWidthPx
			}
			w = max(up, dockMinWidthPx) + 2*col + 2
		}
		if w > maxW {
			maxW = w
		}
	}
	return maxW
}

// stageWidthM is one stage's hull width in metres: its part's published
// diameter (ADR 0061), else the sprite rule, max(px, 4) x one row.
func stageWidthM(s spacecraft.Stage) float64 {
	if s.DiameterM > 0 {
		return s.DiameterM
	}
	w := s.LaunchSpriteWidthPx
	if w <= 0 {
		w = dockDefaultWidthPx
	}
	return float64(max(w, dockMinWidthPx)) * DockStrideM
}

// boosterColumnWidthM is one side column's width: its published diameter, else
// the px rule's authored/2 columns with no 4-px floor (exactly the old number).
func boosterColumnWidthM(s spacecraft.Stage) float64 {
	if s.DiameterM > 0 {
		return s.DiameterM
	}
	w := s.LaunchSpriteWidthPx
	if w <= 0 {
		w = dockDefaultWidthPx
	}
	return float64(max(1, w/2)) * DockStrideM
}

// StackWidthM is the hull width in metres: the widest drawn stage. A booster
// pair reads core + 2 boosters + 2 gaps of one sprite column (DockStrideM).
func StackWidthM(stages []spacecraft.Stage) float64 {
	maxW := 0.0
	for i, s := range stages {
		if s.LaunchSpriteRowsPx <= 0 {
			continue
		}
		w := stageWidthM(s)
		if boosterPair(stages, i) {
			w = stageWidthM(stages[i+1]) + 2*boosterColumnWidthM(s) + 2*DockStrideM
		}
		maxW = max(maxW, w)
	}
	return maxW
}

// DockPort is one docking port of a vessel, positioned along its stack.
type DockPort struct {
	// Name is the component the port sits on (its top stage's name), what
	// the chip header shows as "port: CM".
	Name string
	// End is the stack end the port is on: "top" (the nose), "bottom",
	// "side-a", "side-b" (spacecraft.PortEnd*).
	End string
	// OffsetM is the port's distance from the vessel position along the
	// attitude axis: the drawn nose, half a row inside the hull length
	// (see dockPortTipInsetM).
	OffsetM float64
	// Comp is the component of a docked vessel the port is on (0 for a lone
	// vessel), Key its Target.Port name (PortKey).
	Comp int
	Key  string
	// LateralM is the port's offset along the side-a direction. DirU / DirL are
	// the direction the port faces, in the (axis, side-a) plane.
	LateralM, DirU, DirL float64
}

// PortGeometry is a vessel's hull and ports, derived from its stack.
type PortGeometry struct {
	// Axis is the unit attitude direction (zero when the vessel's attitude
	// is uninitialised: no shape is known, see Known).
	Axis orbital.Vec3
	// NoseM / WidthM are the hull length (stack bottom to nose) and width.
	NoseM, WidthM float64
	// Ports is the free ports of the vessel, as a list, in the order top,
	// bottom, side-a, side-b.
	Ports []DockPort
	// Side is the unit direction of the side-a port (side-b is its opposite),
	// from SideDir. Zero only on a ghost, which reports top ports alone.
	Side orbital.Vec3
	// TopName is the top stage's name; Stacked is true for more than one
	// stage (a composite or a loaded carrier). Both explain a port-less
	// vessel on the chip ("S-IVB has no port" / "top is Relay Comsat-3").
	TopName string
	Stacked bool
	// PortsInUse is true when the vessel's top stage carries a port that is
	// not free because it sits at a dock seam (a docked composite): Ports is
	// empty, and the chip says the port is in use rather than that there is
	// none.
	PortsInUse bool
	// Com is the center of mass in the (U, L) plane the vessel turns about
	// (#1176). Zero on the ground and on a ghost: the pivot is the position.
	Com v2
	// Known is false when the attitude is uninitialised, so the axis, and
	// everything measured against it, cannot be trusted.
	Known bool
	// Aimed is the Key of the port the aim names (Spacecraft.PortAim), "" for
	// auto; PortPair honours it while that port is free.
	Aimed string
	// Blocks is the drawn hull of a vessel with dock mates: one segment per
	// laid-out component, relative to the stack origin. Empty for a vessel with
	// no mates (its hull is the one straight segment, NoseM long).
	Blocks []HullBlock
}

// HullBlock is one component's hull as an axis segment (relative to R) and width.
type HullBlock struct {
	P0, P1 orbital.Vec3
	W      float64
}

// HasPort reports whether the vessel carries at least one free port.
func (g PortGeometry) HasPort() bool { return len(g.Ports) > 0 }

// PortDir is the unit direction port i faces. The gate's alignment, the
// magnet's turn, the PORT frame and the drawn rings all read this one function.
func (g PortGeometry) PortDir(i int) orbital.Vec3 {
	p := g.Ports[i]
	return g.Axis.Scale(p.DirU).Add(g.Side.Scale(p.DirL))
}

// PortRel is the vector from the vessel position to port i.
func (g PortGeometry) PortRel(i int) orbital.Vec3 {
	p := g.Ports[i]
	return g.Axis.Scale(p.OffsetM).Add(g.Side.Scale(p.LateralM))
}

// ComRel is the vector from the vessel position to its pivot.
func (g PortGeometry) ComRel() orbital.Vec3 {
	return g.Axis.Scale(g.Com.U).Add(g.Side.Scale(g.Com.L))
}

// PortPoint is the world position of port i of a vessel whose position is r.
func (g PortGeometry) PortPoint(r orbital.Vec3, i int) orbital.Vec3 {
	return r.Add(g.PortRel(i))
}

// sideEpsilon is the sine of the angle (about 5.7 degrees) inside which the
// nose is "along the orbit normal" and the in-plane side direction fades to a
// fixed inertial one.
const sideEpsilon = 0.1

// SideDir is the unit direction of the side-a port: in the orbit plane and
// perpendicular to the nose, n x axis with n the orbit normal. The game has no
// roll, so this is a free choice; the normal is undefined where the nose lies
// along it, so inside sideEpsilon the direction fades to X x axis (X the fixed
// inertial x axis, Y if the nose is along X). The fade is continuous, and the
// fallback is inertially fixed, so a station holding Inertial never swings its
// side ports. It is NOT flip-free: no rule of the nose alone can be (a tangent
// field on a sphere has a singular spot), and this one has two, where the nose
// is within asin(sideEpsilon/2) of the normal along the +-X line: the side
// direction turns by pi there, so side-a and side-b swap sides. The orbit
// normal is fixed under Kepler motion, so a held station never reaches them
// by itself (TestSideDirFlipsOnlyAtTheTwoSingularSpots pins where they are).
// A side direction carried along as the nose turns would remove the flip.
// r and v are the vessel's primary-relative position and velocity; zero gives
// the fixed fallback alone.
func SideDir(axis, r, v orbital.Vec3) orbital.Vec3 {
	a := axis.Unit()
	ref := orbital.Vec3{X: 1}
	if math.Abs(a.X) > 0.9 {
		ref = orbital.Vec3{Y: 1}
	}
	fb := ref.Cross(a).Unit()
	n := r.Cross(v).Unit()
	raw := n.Cross(a)
	if n.Norm() == 0 || raw.Norm() >= sideEpsilon {
		if n.Norm() == 0 {
			return fb
		}
		return raw.Unit()
	}
	s := raw.Add(fb.Scale(sideEpsilon - raw.Norm()))
	if s.Norm() < 1e-9 {
		return fb
	}
	return s.Unit()
}

// PortPair picks the two ports that meet: j on b is aimB when it names a free
// port (aimB < 0 is auto), else the port of b nearest a's nose; i on a is then
// the port of a nearest that one. For two single-port vessels it is (0, 0).
func PortPair(ga PortGeometry, ra orbital.Vec3, gb PortGeometry, rb orbital.Vec3, aimB int) (i, j int) {
	if len(ga.Ports) == 0 || len(gb.Ports) == 0 {
		return 0, 0
	}
	if aimB < 0 {
		aimB = portIndexByKey(gb, gb.Aimed)
	}
	if ia := portIndexByKey(ga, ga.Aimed); aimB < 0 && ia >= 0 { // the aim sits on a's side: a's port is fixed, b's nearest to it
		for jj := range gb.Ports {
			if d := gb.PortPoint(rb, jj).Sub(ga.PortPoint(ra, ia)).Norm(); jj == 0 || d < gb.PortPoint(rb, j).Sub(ga.PortPoint(ra, ia)).Norm() {
				j = jj
			}
		}
		return ia, j
	}
	if aimB >= 0 && aimB < len(gb.Ports) {
		j = aimB
	} else {
		best := math.Inf(1)
		for jj := range gb.Ports {
			for ii := range ga.Ports {
				if d := gb.PortPoint(rb, jj).Sub(ga.PortPoint(ra, ii)).Norm(); d < best {
					best, j = d, jj
				}
			}
		}
	}
	best := math.Inf(1)
	for ii := range ga.Ports {
		if d := gb.PortPoint(rb, j).Sub(ga.PortPoint(ra, ii)).Norm(); d < best {
			best, i = d, ii
		}
	}
	return i, j
}

// PortGeometryOf derives a stack's hull and port from its stages and
// attitude. A vessel has a port when its TOP stage's part does. This is the
// raw stack: VesselPortGeometry removes the ports a dock seam consumes, so a
// docked composite or a loaded carrier has none until the partner leaves.
func PortGeometryOf(stages []spacecraft.Stage, attitude orbital.Vec3, seams ...int) PortGeometry {
	return portGeometryOf(stages, attitude, SideDir(attitude, orbital.Vec3{}, orbital.Vec3{}), seams...)
}

func portGeometryOf(stages []spacecraft.Stage, attitude, side orbital.Vec3, seams ...int) PortGeometry {
	g := PortGeometry{
		Side:    side,
		Axis:    attitude.Unit(),
		NoseM:   StackLengthM(stages, seams),
		WidthM:  StackWidthM(stages),
		Stacked: len(stages) > 1,
	}
	g.Known = attitude.Norm() > 1e-9
	if len(stages) == 0 {
		return g
	}
	top := stages[len(stages)-1]
	g.TopName = top.Name
	specs, lenM := blockPortSpecs(stages)
	one := BlockPlace{LenM: lenM, WidthM: g.WidthM, Axis: v2{1, 0}, Bottom: v2{-dockPortTipInsetM, 0}}
	one.LenM = g.NoseM // the stack's drawn length, dock seams shrunk
	for _, sp := range specs {
		if sp.End == spacecraft.PortEndTop {
			sp.T = g.NoseM
		}
		pt, face := one.endGeom(sp.End, sp.T)
		g.Ports = append(g.Ports, DockPort{Name: sp.Name, End: sp.End, Key: sp.End,
			OffsetM: pt.U, LateralM: pt.L, DirU: face.U, DirL: face.L})
	}
	return g
}

// VesselPortGeometry is PortGeometryOf for a live vessel, less the ports a
// dock seam has consumed. A composite (a nose-to-nose fuse, `D`, or a spawn
// nose payload plan) is drawn with every block above a seam flipped so its top
// meets the seam (ADR 0053 "Settled here" item 1). Each seam therefore
// consumes the nose port of the block below it and of the block above it, and
// the far end of the stack is the flipped partner's ENGINE end, which never has
// a port. With one nose port per part that leaves a composite NO free port; it
// exposes only the ports not used at a seam, as a list (review finding 2). A
// lone vessel, or a composite whose seams the record does not tile (an old
// save, drawn linear), exposes its top stage's, and a vessel gets its port back
// when the partner leaves.
func VesselPortGeometry(c *spacecraft.Spacecraft) PortGeometry {
	if c == nil {
		return PortGeometry{}
	}
	seams := DockSeams(c)
	g := portGeometryOf(c.Stages, c.CurrentAttitudeDir, SideDir(c.CurrentAttitudeDir, c.State.R, c.State.V), seams...)
	g.Aimed = c.PortAim
	var lay []BlockPlace
	if len(seams) > 0 {
		inUse := len(g.Ports) > 0 // the top stage's port, as before
		g.Ports = nil
		var ok bool
		if lay, ok = DockLayout(c); ok {
			g.Ports = freeDockPorts(c, lay)
			if g.Known {
				for _, b := range lay {
					top := b.Bottom.add(b.Axis.scale(b.LenM))
					to3 := func(u, l float64) orbital.Vec3 { return g.Axis.Scale(u).Add(g.Side.Scale(l)) }
					g.Blocks = append(g.Blocks, HullBlock{to3(b.Bottom.U, b.Bottom.L), to3(top.U, top.L), b.WidthM})
				}
			}
		}
		g.PortsInUse = inUse && len(g.Ports) == 0
	}
	if !c.Landed && !c.Crashed {
		g.Com = comPlaneOf(c, lay)
	}
	return g
}

// PortFaceBasis is orbital.PortFaceBasis: the pair of directions across a
// port's face (up/down, left/right). The function lives in orbital so the
// spacecraft layer (the PORT-frame burn modes, ADR 0053 slice C) and this
// package (the off-axis readout) share ONE definition of "up" and "right"
// and the readout can never disagree with the keys.
func PortFaceBasis(axis orbital.Vec3, f orbital.LVLHFrame) (up, right orbital.Vec3, ok bool) {
	return orbital.PortFaceBasis(axis, f)
}

// PortAlignmentDeg is the angle between two noses facing each other: 0 when
// vessel A's axis is exactly opposite B's, i.e. angle(a_A, -a_B).
func PortAlignmentDeg(aA, aB orbital.Vec3) float64 {
	c := aA.Unit().Dot(aB.Unit().Scale(-1))
	if c > 1 {
		c = 1
	}
	if c < -1 {
		c = -1
	}
	return math.Acos(c) * 180 / math.Pi
}
