package sim

import (
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// The bump (ADR 0053 decision 8, slice D). Two hulls that touch outside the
// docking gate bounce: the pair is pushed apart along the line between the
// closest points of the two hull segments, momentum-conserving, so it opens
// at half the contact speed (never under bumpFloorMS). Nothing breaks. The
// bottom edge says what happened (BumpEvent, consumed by App.flashBump).
//
// Local vessels only. Cross-player (slice E) must run this same test against
// a ghost's reported hull (relay.CraftState nose_m / width_m / attitude) and
// push ONLY the bumper, treating the ghost as immovable:
// dv_A = +n*(s + s'). The bumped seat is not told this cycle (ADR 0053
// "Settled here" item 2); the bumpOverlap latch below keys on vessel IDs, so
// E needs a key that a ghost can have too.

const (
	// bumpFloorMS keeps two hulls from resting inside each other: the pair
	// always opens at least this fast.
	bumpFloorMS = 0.05

	// bumpMinNormalM is the closest-point distance under which the contact
	// normal is taken from the line between the two positions instead.
	bumpMinNormalM = 0.05
)

// BumpEvent records the latest hull contact outside the docking gate for
// the bottom-edge caption. Same one-shot contract as DockEvent: App reads
// and clears World.LastBumpEvent.
type BumpEvent struct {
	When time.Time
	// PartnerName is the vessel the active vessel bumped (the second of the
	// pair when neither is active).
	PartnerName string
	// SpeedMS is the closing speed along the line of contact at the touch.
	SpeedMS float64
	// Latched is true when the touch met the whole port gate and only the
	// re-arm latch refused it, so the caption names the latch and not the
	// approach speed.
	Latched bool
}

// bumpPairInGate reports whether the pair is in a state where the dock
// takes the touch instead of a bump: the port gate holds (docking_magnet.go,
// the same predicate the fuse and the Proximity ring read) and the pair is
// not re-arm latched, or a magnet pull is running on this pair.
func bumpPairInGate(w *World, a, b *spacecraft.Spacecraft) bool {
	if m := w.dockMagnet; m != nil {
		if (m.pullerID == a.ID && m.otherID == b.ID) || (m.pullerID == b.ID && m.otherID == a.ID) {
			return true
		}
	}
	return dockPairGateHolds(a, b) && !w.isLocalReArmed(a.ID, b.ID)
}

func bumpKey(a, b *spacecraft.Spacecraft) [2]uint64 {
	if a.ID > b.ID {
		return [2]uint64{b.ID, a.ID}
	}
	return [2]uint64{a.ID, b.ID}
}

// hullSegment is a vessel's hull as the axis segment from the tail of the
// bottom row to the drawn nose, plus its width. The stack is laid out from its
// engine end (dockport.go), and a hull spans -half a row to L - half a row
// along the axis.
func hullSegment(c *spacecraft.Spacecraft) (p0, p1 orbital.Vec3, width float64, ok bool) {
	return hullSegmentOf(c.State.R, VesselPortGeometry(c))
}

// hullSegmentOf is hullSegment for a hull given as a position and its derived
// geometry, so a ghost's reported hull and the
// Proximity scene read the same segment.
func hullSegmentOf(r orbital.Vec3, g PortGeometry) (p0, p1 orbital.Vec3, width float64, ok bool) {
	if !g.Known || g.NoseM <= 0 {
		return orbital.Vec3{}, orbital.Vec3{}, 0, false
	}
	r = g.EngineEnd(r)
	p0 = r.Sub(g.Axis.Scale(dockPortTipInsetM))
	p1 = r.Add(g.Axis.Scale(g.NoseM - dockPortTipInsetM))
	return p0, p1, g.WidthM, true
}

// hullSeg is one hull as an axis segment and a width.
type hullSeg struct {
	p0, p1 orbital.Vec3
	w      float64
}

// hullSegsOf is a hull as axis segments: one per laid-out component for a
// vessel with dock mates (the drawn blocks, so empty space past them is not
// solid and a radial visitor is a hull of its own), else the one straight
// segment. nil when the shape is unknown.
func hullSegsOf(r orbital.Vec3, g PortGeometry) []hullSeg {
	if g.Known && len(g.Blocks) > 0 {
		blocks := mergeInlineBlocks(append([]HullBlock(nil), g.Blocks...))
		out := make([]hullSeg, len(blocks))
		for i, b := range blocks {
			out[i] = hullSeg{r.Add(b.P0), r.Add(b.P1), b.W}
		}
		return out
	}
	if p0, p1, w, ok := hullSegmentOf(r, g); ok {
		return []hullSeg{{p0, p1, w}}
	}
	return nil
}

// mergeInlineBlocks joins blocks that lie on one line and meet at a joint (a
// gap no wider than a dock seam) into one segment as wide as the widest, so a
// straight stack is the single hull it always was (the drawn blocks stay
// as they are): two blocks with a 0.6 m
// gap let a fast hit slide from one block's contact to the other's without a
// second bump. Side blocks stay separate.
func mergeInlineBlocks(bs []HullBlock) []HullBlock {
	const tol = 1e-6
	for again := true; again; {
		again = false
	scan:
		for i := range bs {
			for j := i + 1; j < len(bs); j++ {
				a, b := bs[i], bs[j]
				u := a.P1.Sub(a.P0)
				if u.Norm() == 0 || b.P1.Sub(b.P0).Norm() == 0 {
					continue
				}
				u = u.Unit()
				if u.Cross(b.P1.Sub(b.P0).Unit()).Norm() > tol || b.P0.Sub(a.P0).Cross(u).Norm() > tol {
					continue
				}
				a0, a1 := 0.0, a.P1.Sub(a.P0).Dot(u)
				b0, b1 := b.P0.Sub(a.P0).Dot(u), b.P1.Sub(a.P0).Dot(u)
				loA, hiA, loB, hiB := math.Min(a0, a1), math.Max(a0, a1), math.Min(b0, b1), math.Max(b0, b1)
				if math.Max(loA, loB)-math.Min(hiA, hiB) > DockSeamGapM+tol {
					continue
				}
				lo, hi := math.Min(loA, loB), math.Max(hiA, hiB)
				bs[i] = HullBlock{a.P0.Add(u.Scale(lo)), a.P0.Add(u.Scale(hi)), math.Max(a.W, b.W)}
				bs = append(bs[:j], bs[j+1:]...)
				again = true
				break scan
			}
		}
	}
	return bs
}

func hullSegs(c *spacecraft.Spacecraft) []hullSeg {
	return hullSegsOf(c.State.R, VesselPortGeometry(c))
}

// segsTouch reports whether any hull of a touches any of b, and the contact
// normal (b to a) of the first pair that does.
func segsTouch(sa, sb []hullSeg) (bool, orbital.Vec3) {
	for _, x := range sa {
		for _, y := range sb {
			if t, nh := hullContact(x.p0, x.p1, x.w, y.p0, y.p1, y.w); t {
				return true, nh
			}
		}
	}
	return false, orbital.Vec3{}
}

// vesselHullsTouch is segsTouch for two live vessels; known is false when
// either shape is.
func vesselHullsTouch(a, b *spacecraft.Spacecraft) (touch bool, n orbital.Vec3, known bool) {
	sa, sb := hullSegs(a), hullSegs(b)
	if len(sa) == 0 || len(sb) == 0 {
		return false, orbital.Vec3{}, false
	}
	touch, n = segsTouch(sa, sb)
	return touch, n, true
}

// nearestHullPair is the pair of hull segments with the smallest gap.
func nearestHullPair(sa, sb []hullSeg) (x, y hullSeg, gap float64) {
	gap = math.Inf(1)
	for _, p := range sa {
		for _, q := range sb {
			if d := segPairGap(p, q); d < gap {
				x, y, gap = p, q, d
			}
		}
	}
	return
}

func segPairGap(a, b hullSeg) float64 {
	axial, lateral, _, _, parallel := hullRelation(a.p0, a.p1, a.w, b.p0, b.p1, b.w)
	if !parallel {
		gap, _ := steepGap(a.p0, a.p1, a.w, b.p0, b.p1, b.w)
		return math.Max(0, gap)
	}
	return math.Hypot(axial, lateral)
}

// HullDistanceM is the gap between two hulls' SURFACES: how far apart the
// vessels ARE, as opposed to how far apart their anchors are (State.R is
// inside a stack, so a 55 m stack's nose is tens of metres from it; ADR 0053
// decision 8's "inside 50 m" is a statement about the hulls, review finding
// 4). It is the one measure behind every "near another hull" rule: the warp
// cap, the bump scan, the Proximity ring, the need reminders and the chip's
// range: row, and it reads 0 when the hulls touch. Hulls within 45 degrees of
// parallel are flat-ended cylinders: the gap is the axial gap between their
// spans combined with the lateral gap between their sides (axis distance less
// the radii). Steeper pairs use the axis-segment distance less the radii. A
// hull whose shape is unknown (attitude uninitialised) falls back to the
// anchor distance, the best that can be said.
func HullDistanceM(aR orbital.Vec3, ga PortGeometry, bR orbital.Vec3, gb PortGeometry) float64 {
	return hullGapOf(aR, hullSegsOf(aR, ga), bR, hullSegsOf(bR, gb))
}

// hullGapOf is HullDistanceM for hulls already laid out (sa at aR, sb at bR).
func hullGapOf(aR orbital.Vec3, sa []hullSeg, bR orbital.Vec3, sb []hullSeg) float64 {
	if len(sa) == 0 || len(sb) == 0 {
		return aR.Sub(bR).Norm()
	}
	_, _, gap := nearestHullPair(sa, sb)
	return gap
}

// hullTouchEpsilonM is the micrometre the Proximity box rule uses: spans within
// it of touching are touching, not overlapping.
const hullTouchEpsilonM = 1e-6

// hullRelation is the geometry under HullDistanceM for two known hulls. n is
// the vector between the axis segments' closest points (yours minus theirs).
// parallel is true within hullNearParallelCos of parallel; only then are the
// other results meaningful: axialGap is the clamped gap between the axial
// spans, lateralGap the axis distance less the radii (clamped), and overlap
// is true when the spans STRICTLY overlap, so spans that exactly touch are
// not alongside (the same strictness as hullsTouch).
func hullRelation(a0, a1 orbital.Vec3, wa float64, b0, b1 orbital.Vec3, wb float64) (axialGap, lateralGap float64, overlap bool, n orbital.Vec3, parallel bool) {
	pa, pb := segmentClosest(a0, a1, b0, b1)
	n = pa.Sub(pb)
	ua, ub := a1.Sub(a0).Unit(), b1.Sub(b0).Unit()
	cos := ua.Dot(ub)
	if math.Abs(cos) < hullNearParallelCos {
		return 0, 0, false, n, false
	}
	if cos < 0 {
		ub = ub.Scale(-1)
	}
	u := ua.Add(ub).Unit()
	ta0, ta1 := a0.Sub(b0).Dot(u), a1.Sub(b0).Dot(u)
	tb1 := b1.Sub(b0).Dot(u)
	loA, hiA := math.Min(ta0, ta1), math.Max(ta0, ta1)
	loB, hiB := math.Min(0, tb1), math.Max(0, tb1)
	raw := math.Max(loA, loB) - math.Min(hiA, hiB)
	lateralGap = math.Max(0, n.Sub(u.Scale(n.Dot(u))).Norm()-(wa+wb)/2)
	return math.Max(0, raw), lateralGap, raw < -hullTouchEpsilonM, n, true
}

// craftHullDistanceM is HullDistanceM for two live vessels.
func craftHullDistanceM(a, b *spacecraft.Spacecraft) float64 {
	return HullDistanceM(a.State.R, VesselPortGeometry(a), b.State.R, VesselPortGeometry(b))
}

// segmentClosest returns the closest points between segments p0-p1 and
// q0-q1 (Ericson, Real-Time Collision Detection 5.1.9).
func segmentClosest(p0, p1, q0, q1 orbital.Vec3) (cp, cq orbital.Vec3) {
	d1, d2, r := p1.Sub(p0), q1.Sub(q0), p0.Sub(q0)
	a, e, f := d1.Dot(d1), d2.Dot(d2), d2.Dot(r)
	const eps = 1e-12
	var s, t float64
	clamp := func(x float64) float64 { return math.Max(0, math.Min(1, x)) }
	switch {
	case a <= eps && e <= eps:
	case a <= eps:
		t = clamp(f / e)
	default:
		c := d1.Dot(r)
		if e <= eps {
			s = clamp(-c / a)
		} else {
			b := d1.Dot(d2)
			den := a*e - b*b
			if den > eps {
				s = clamp((b*f - c*e) / den)
			}
			t = (b*s + f) / e
			if t < 0 {
				t, s = 0, clamp(-c/a)
			} else if t > 1 {
				t, s = 1, clamp((b-c)/a)
			}
		}
	}
	return p0.Add(d1.Scale(s)), q0.Add(d2.Scale(t))
}

// hullsTouch is the contact test between two hulls given as axis segments
// with widths. Each hull is a FLAT-ENDED cylinder, not a capsule: radius
// W/2 applies alongside a hull, and there is no rounded cap beyond the nose
// or below the base. So when the closest points of the two axes are both
// segment ENDS (nose against nose, nose against tail), the hulls touch only
// if they actually overlap axially, not merely because the ends are within
// the radii of each other. Without that, two coaxial noses would "touch"
// metres apart and a straight, slow, aligned approach could never reach a
// 0.5 m port gate. (ADR 0053 decision 8 says "closer than (W_A+W_B)/2" on
// the segments, which is the capsule; that formula is wrong at the ends.)
// n is the closest-point vector pa - pb (B to A); it is zero for coaxial
// overlap, where the caller falls back to the line between positions.
func hullsTouch(a0, a1 orbital.Vec3, wa float64, b0, b1 orbital.Vec3, wb float64) (bool, orbital.Vec3) {
	pa, pb := segmentClosest(a0, a1, b0, b1)
	n := pa.Sub(pb)
	if n.Norm() >= (wa+wb)/2 {
		return false, n
	}
	const eps = 1e-9
	endA, noseA := segmentEnd(pa, a0, a1)
	endB, noseB := segmentEnd(pb, b0, b1)
	if endA && endB {
		// Nose of A: B's point must not lie beyond it. Tail: not behind it.
		ua, ub := a1.Sub(a0).Unit(), b1.Sub(b0).Unit()
		if along := pb.Sub(pa).Dot(ua); (noseA && along > eps) || (!noseA && along < -eps) {
			return false, n
		}
		if along := pa.Sub(pb).Dot(ub); (noseB && along > eps) || (!noseB && along < -eps) {
			return false, n
		}
	}
	return true, n
}

// hullNearParallelCos is the |cos| of the axis angle above which two hulls are
// treated as lying (anti)parallel for the contact test: within 45 degrees.
const hullNearParallelCos = 0.7071

// hullContact is the contact test AND the contact normal for two hulls
// (flat-ended cylinders as axis segments with widths). It returns whether they
// touch and, when they do, the unit normal pointing from B to A (the
// direction A is pushed), or the zero vector when no usable normal exists and
// the caller should fall back to the line between the positions. A
// cross-player bump against a ghost's reported hull calls this same helper.
//
// For hulls lying within 45 degrees of parallel the contact is decided by
// LEAST PENETRATION, not by the closest-point line between the axes: with the
// noses laterally off the same line by more than a few cm (a crooked or
// off-centre nose-first hit) that line is the mostly LATERAL nose-to-nose
// offset, while the real contact is the end FACE, so the closing speed along
// it read ~0 and the hulls passed through (review finding 1). Here the axial
// overlap (how far the entering end has crossed the other's face plane) is
// compared with the lateral depth ((wa+wb)/2 - axis distance); the smaller
// one is the face the hulls are really touching, so a nose-first approach
// bounces along the axis, and a side hit, whose axial overlap is long, keeps
// the lateral normal. Touch needs axial overlap, which keeps the flat-ended
// rule (two noses never touch with a positive gap between them). Hulls at a
// steeper angle (a nose into a flank) use hullsTouch and its closest-point
// normal unchanged.
func hullContact(a0, a1 orbital.Vec3, wa float64, b0, b1 orbital.Vec3, wb float64) (bool, orbital.Vec3) {
	ua, ub := a1.Sub(a0).Unit(), b1.Sub(b0).Unit()
	cos := ua.Dot(ub)
	if math.Abs(cos) < hullNearParallelCos || ua.Norm() == 0 || ub.Norm() == 0 {
		pa, pb := segmentClosest(a0, a1, b0, b1)
		endA, _ := segmentEnd(pa, a0, a1)
		endB, _ := segmentEnd(pb, b0, b1)
		if endA && endB { // nose against nose or tail: the flat-ended end rules of hullsTouch
			touch, n := hullsTouch(a0, a1, wa, b0, b1, wb)
			if !touch || n.Norm() < bumpMinNormalM {
				return touch, orbital.Vec3{}
			}
			return true, n.Unit()
		}
		gap, n := steepGap(a0, a1, wa, b0, b1, wb)
		if gap >= 0 {
			return false, orbital.Vec3{}
		}
		if n.Norm() < bumpMinNormalM {
			return true, orbital.Vec3{}
		}
		return true, n.Unit()
	}
	pa, pb := segmentClosest(a0, a1, b0, b1)
	n := pa.Sub(pb)
	rsum := (wa + wb) / 2
	if n.Norm() >= rsum {
		return false, orbital.Vec3{}
	}
	if cos < 0 {
		ub = ub.Scale(-1)
	}
	u := ua.Add(ub).Unit()
	// Axial intervals along u, relative to b0 to keep the numbers small.
	ta0, ta1 := a0.Sub(b0).Dot(u), a1.Sub(b0).Dot(u)
	tb0, tb1 := 0.0, b1.Sub(b0).Dot(u)
	loA, hiA := math.Min(ta0, ta1), math.Max(ta0, ta1)
	loB, hiB := math.Min(tb0, tb1), math.Max(tb0, tb1)
	overlap := math.Min(hiA, hiB) - math.Max(loA, loB)
	if overlap <= 1e-9 {
		return false, orbital.Vec3{}
	}
	if overlap <= rsum-n.Norm() {
		if (loA+hiA)/2 >= (loB+hiB)/2 {
			return true, u
		}
		return true, u.Scale(-1)
	}
	if n.Norm() < bumpMinNormalM {
		return true, orbital.Vec3{}
	}
	return true, n.Unit()
}

// steepGap is the surface gap (negative when touching) of two hulls at a steep
// angle, and the vector from B to A to push along. Where the closest points of
// the axes are an END of one hull and the middle of the other (a nose into a
// flank) the end is the drawn FLAT face, not a capsule cap rounded by half its
// width: the gap is how far the face's nearest point is from the flank's axis,
// less its radius. Everything else (flank against flank, nose against nose) is
// the capsule gap, as before.
func steepGap(a0, a1 orbital.Vec3, wa float64, b0, b1 orbital.Vec3, wb float64) (gap float64, n orbital.Vec3) {
	pa, pb := segmentClosest(a0, a1, b0, b1)
	n = pa.Sub(pb)
	gap = n.Norm() - (wa+wb)/2
	endA, _ := segmentEnd(pa, a0, a1)
	endB, _ := segmentEnd(pb, b0, b1)
	switch {
	case endA && !endB:
		return faceGap(pa, a1.Sub(a0).Unit(), wa/2, b0, b1, wb/2)
	case endB && !endA:
		g, nn := faceGap(pb, b1.Sub(b0).Unit(), wb/2, a0, a1, wa/2)
		return g, nn.Scale(-1)
	}
	return gap, n
}

// faceGap is the gap between the flat end face of one hull (centre e, axis
// direction ua, radius ra) and the flank of the other (axis b0-b1, radius rb),
// and the vector from the flank's axis to the face's nearest point. Seen along
// the flank's axis the face is an ellipse (semi-axes ra across both axes and
// ra*|ua.ub| the other way: a face square on to the flank is a line), and the
// face touches when that ellipse comes within rb of the axis. A nose square on
// to the flank therefore touches at the flank's surface, not half its width
// earlier, and an off-centre one touches where its face meets the surface.
func faceGap(e, ua orbital.Vec3, ra float64, b0, b1 orbital.Vec3, rb float64) (float64, orbital.Vec3) {
	ub := b1.Sub(b0).Unit()
	d := e.Sub(b0)
	d = d.Sub(ub.Scale(d.Dot(ub))) // from the flank's axis to the face centre, across it
	w := ua.Cross(ub)
	if w.Norm() < 1e-9 { // axes parallel: not a steep pair; the capsule gap
		return d.Norm() - ra - rb, d
	}
	w = w.Unit()
	v := ua.Sub(ub.Scale(ua.Dot(ub))).Unit()
	av, aw := ra*math.Abs(ua.Dot(ub)), ra
	cv, cw := d.Dot(v), d.Dot(w)
	if av > 0 && (cv/av)*(cv/av)+(cw/aw)*(cw/aw) <= 1 || av == 0 && cv == 0 && math.Abs(cw) <= aw {
		return -rb, d // the axis runs through the face
	}
	best, bv, bw := math.Inf(1), cv, cw
	const steps = 128
	for i := 0; i < steps; i++ {
		t := 2 * math.Pi * float64(i) / steps
		pv, pw := cv+av*math.Cos(t), cw+aw*math.Sin(t)
		if h := math.Hypot(pv, pw); h < best {
			best, bv, bw = h, pv, pw
		}
	}
	if av == 0 { // a line: its closest point is exact
		bw = math.Max(-aw, math.Min(aw, -cw)) + cw
		bv = cv
		best = math.Hypot(bv, bw)
	}
	return best - rb, v.Scale(bv).Add(w.Scale(bw))
}

// segmentEnd reports whether p sits on an end of segment p0-p1, and if so
// whether it is the p1 (nose) end.
func segmentEnd(p, p0, p1 orbital.Vec3) (isEnd, isP1 bool) {
	const tol = 1e-9
	if p.Sub(p1).Norm() <= tol {
		return true, true
	}
	if p.Sub(p0).Norm() <= tol {
		return true, false
	}
	return false, false
}

// hullLayout is one vessel's geometry laid out once for a whole pair scan
// (#1145): the port geometry, the hull segments at the vessel's position, and
// reach, how far any hull point (its half width included) or port is from the
// anchor State.R. Threaded through the pair loops as an argument, never
// memoised in a package variable (every seat's World shares the package).
type hullLayout struct {
	g     PortGeometry
	segs  []hullSeg
	reach float64
}

func layoutOf(c *spacecraft.Spacecraft) hullLayout {
	g := VesselPortGeometry(c)
	l := hullLayout{g: g, segs: hullSegsOf(c.State.R, g)}
	for _, s := range l.segs {
		l.reach = math.Max(l.reach, math.Max(s.p0.Sub(c.State.R).Norm(), s.p1.Sub(c.State.R).Norm())+s.w/2)
	}
	for i := range g.Ports {
		l.reach = math.Max(l.reach, g.PortRel(i).Norm())
	}
	return l
}

func layoutsOf(cs []*spacecraft.Spacecraft) []hullLayout {
	out := make([]hullLayout, len(cs))
	for i, c := range cs {
		if c != nil {
			out[i] = layoutOf(c)
		}
	}
	return out
}

// prefilterSlackM keeps the prefilter on the safe side of float rounding at
// the threshold (anchors are ~1e7 m from the origin, a double resolves 2e-9 m).
const prefilterSlackM = 1e-3

// beyondReach reports that no hull point or port of the two vessels can be
// within limit of each other: the anchors are further apart than limit plus
// both reaches. Strict, so a pair exactly at the threshold is never skipped.
func beyondReach(a, b *spacecraft.Spacecraft, la, lb hullLayout, limit float64) bool {
	return a.State.R.Sub(b.State.R).Norm()-la.reach-lb.reach > limit+prefilterSlackM
}

// checkBumps runs the contact test over every pair of flying vessels inside
// DockingDistM (hull to hull, HullDistanceM) and bumps the ones whose hulls touch
// outside the gate. Edge-triggered through World.bumpOverlap: a pair bumps
// once per contact, not once per tick it stays overlapped.
func (w *World) checkBumps() {
	if len(w.Crafts) < 2 {
		return
	}
	lay := layoutsOf(w.Crafts)
	for i := 0; i < len(w.Crafts); i++ {
		a := w.Crafts[i]
		if a == nil {
			continue
		}
		for j := i + 1; j < len(w.Crafts); j++ {
			b := w.Crafts[j]
			if b == nil || a.SystemIdx != b.SystemIdx || a.Primary.ID != b.Primary.ID {
				continue
			}
			// Two landed vessels are never tested; exactly one is the
			// immovable side (ADR 0068 decision 10). Debris never meets debris.
			if a.Landed && b.Landed {
				continue
			}
			if a.Landed || b.Landed {
				if beyondReach(a, b, lay[i], lay[j], DockingDistM) {
					continue // bumpAgainstStanding would return on its own distance test
				}
				va, vb := a.State.V, b.State.V
				if a.Landed {
					w.bumpAgainstStanding(a, b) // locals only: a is the outer loop's vessel
				} else {
					w.bumpAgainstStanding(b, a)
				}
				if a.State.V != va || b.State.V != vb {
					lay[i], lay[j] = layoutOf(a), layoutOf(b) // the side direction reads V
				}
				continue
			}
			if a.Role == spacecraft.RoleJettisonedStage && b.Role == spacecraft.RoleJettisonedStage {
				continue
			}
			key := bumpKey(a, b)
			dr := a.State.R.Sub(b.State.R)
			// Out of reach: the hull gap below is past the ring, same branch.
			if beyondReach(a, b, lay[i], lay[j], DockingDistM) || hullGapOf(a.State.R, lay[i].segs, b.State.R, lay[j].segs) > DockingDistM {
				delete(w.bumpOverlap, key)
				continue
			}
			sa, sb := lay[i].segs, lay[j].segs
			if len(sa) == 0 || len(sb) == 0 {
				continue
			}
			touch, nh := segsTouch(sa, sb)
			if !touch {
				delete(w.bumpOverlap, key)
				continue
			}
			if w.bumpOverlap[key] || bumpPairInGate(w, a, b) {
				continue
			}
			// No usable contact normal (collinear axes carrying only
			// integrator-noise lateral offset): fall back to the line
			// between the positions.
			if nh.Norm() == 0 {
				if dr.Norm() < 1e-9 {
					continue
				}
				nh = dr.Unit()
			}
			s := -a.State.V.Sub(b.State.V).Dot(nh)
			if s <= 0 {
				continue // already parting: nothing to bounce
			}
			mA, mB := a.TotalMass(), b.TotalMass()
			if mA <= 0 || mB <= 0 {
				continue
			}
			sp := math.Max(s/2, bumpFloorMS)
			kick := s + sp
			a.State.V = a.State.V.Add(nh.Scale(kick * mB / (mA + mB)))
			b.State.V = b.State.V.Sub(nh.Scale(kick * mA / (mA + mB)))
			lay[i], lay[j] = layoutOf(a), layoutOf(b) // the side direction reads V
			if w.bumpOverlap == nil {
				w.bumpOverlap = map[[2]uint64]bool{}
			}
			w.bumpOverlap[key] = true
			partner := b
			if b == w.ActiveCraft() {
				partner = a
			}
			var when time.Time
			if w.Clock != nil {
				when = w.Clock.SimTime
			}
			w.LastBumpEvent = &BumpEvent{When: when, PartnerName: partner.Name, SpeedMS: s, Latched: dockPairGateHolds(a, b) && w.isLocalReArmed(a.ID, b.ID)}
			// Both hulls were hit, so each recorded vessel's file gets the row.
			w.recordBump(a, b.Name, s, w.LastBumpEvent.Latched)
			w.recordBump(b, a.Name, s, w.LastBumpEvent.Latched)
		}
	}
}

// bumpAgainstStanding is the bump between a flying vessel and a landed one
// (ADR 0068 decision 10). The standing vessel is immovable, as a ghost is
// (CheckGhostBumps): the mover alone takes s + max(s/2, floor) along the
// contact normal. The normal is horizontal, from the standing hull's axis to
// the mover (straight up when the mover is on the axis, a roof landing), and
// the contact is not latched: each tick still closing is pushed again.
// Landed vessels are not docked or magnet-pulled, so no gate is consulted.
func (w *World) bumpAgainstStanding(st, mv *spacecraft.Spacecraft) {
	if st.Crashed || mv.Crashed || craftHullDistanceM(mv, st) > DockingDistM {
		return
	}
	sm, ss := hullSegs(mv), hullSegs(st)
	if len(sm) == 0 || len(ss) == 0 {
		return
	}
	if touch, _ := segsTouch(sm, ss); !touch {
		return
	}
	up := st.State.R.Unit()
	d := mv.State.R.Sub(st.State.R)
	n := d.Sub(up.Scale(d.Dot(up)))
	if n.Norm() < bumpMinNormalM {
		n = up
	} else {
		n = n.Unit()
	}
	s := -mv.State.V.Sub(st.State.V).Dot(n)
	if s <= 0 {
		return
	}
	mv.State.V = mv.State.V.Add(n.Scale(s + math.Max(s/2, bumpFloorMS)))
	var when time.Time
	if w.Clock != nil {
		when = w.Clock.SimTime
	}
	partner := st
	if st == w.ActiveCraft() {
		partner = mv
	}
	w.LastBumpEvent = &BumpEvent{When: when, PartnerName: partner.Name, SpeedMS: s}
	w.recordBump(mv, st.Name, s, false)
	w.recordBump(st, mv.Name, s, false)
}

// setDownBeside moves a touchdown point out of every other landed vessel's
// footprint (ADR 0068 decision 10): a point closer to a landed hull's axis
// than half the two widths slides out along the line from that axis to just
// clear it (exactly half the widths still counts as clear). Returns the point
// as lat/lon, unchanged when nothing is in the way. shortcut: one pass in
// slate order, so a nudge into a third hull is not re-checked; rare at LZ
// spacing, revisit if sites pack tighter.
func (w *World) setDownBeside(c *spacecraft.Spacecraft, lat, lon float64) (float64, float64) {
	r := c.State.R.Norm()
	wc := VesselPortGeometry(c).WidthM
	moved := false
	for _, o := range w.Crafts {
		if o == nil || o == c || !o.Landed || o.Crashed || o.SystemIdx != c.SystemIdx || o.Primary.ID != c.Primary.ID {
			continue
		}
		up := o.State.R.Unit()
		d := c.State.R.Sub(o.State.R)
		dh := d.Sub(up.Scale(d.Dot(up)))
		clear := (wc + VesselPortGeometry(o).WidthM) / 2
		if dh.Norm() >= clear {
			continue
		}
		dir := up.Cross(orbital.Vec3{X: 1}).Unit() // arbitrary tangent when dead on the axis
		if dh.Norm() > bumpMinNormalM {
			dir = dh.Unit()
		}
		p := o.State.R.Add(dir.Scale(clear)).Unit()
		c.State.R = p.Scale(r)
		moved = true
	}
	if !moved {
		return lat, lon
	}
	u := c.State.R.Unit()
	return render.WorldToBodyFixed(c.Primary, render.Vec3{X: u.X, Y: u.Y, Z: u.Z}, w.Clock.SimTime)
}

// activeNearOtherHull reports whether the active vessel is inside
// DockingDistM (hull to hull) of another non-debris hull in the same frame: the zone where
// warp is capped at burnWarpCap so two hulls cannot skip through each other
// between ticks (ADR 0053 decision 8). Landed vessels are exempt, as they
// are from docking and bumping.
func (w *World) activeNearOtherHull() bool {
	a := w.ActiveCraft()
	if a == nil || a.Landed {
		return false
	}
	for _, b := range w.Crafts {
		if b == nil || b == a || b.Landed || b.Role == spacecraft.RoleJettisonedStage {
			continue
		}
		if a.SystemIdx != b.SystemIdx || a.Primary.ID != b.Primary.ID {
			continue
		}
		// ADR 0059 decision 6: a batch does not clamp warp against its own
		// pieces for one orbit after the release. Foreign hulls still do.
		if a.BatchID != 0 && a.BatchID == b.BatchID && w.Clock != nil && w.Clock.SimTime.Before(a.BatchClampExemptUntil) {
			continue
		}
		if craftHullDistanceM(a, b) <= DockingDistM {
			return true
		}
	}
	return false
}
