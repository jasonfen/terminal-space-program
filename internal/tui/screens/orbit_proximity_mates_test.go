// New file: tests for the new orbit_proximity_mates.go (one test file per prod file).
package screens

import (
	"math"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/widgets"
)

func haloLikeStage(t *testing.T) spacecraft.Stage {
	t.Helper()
	st, ok := spacecraft.BuildStage("rcs-tug")
	if !ok {
		t.Fatal("no rcs-tug")
	}
	st.DiameterM = 3
	st.PartPorts = []spacecraft.PartPort{{End: "top"}, {End: "bottom"}, {End: "side-a"}, {End: "side-b"}}
	return st
}

func matedStation(t *testing.T, mates ...spacecraft.DockMate) *spacecraft.Spacecraft {
	t.Helper()
	tug, _ := spacecraft.BuildStage("rcs-tug")
	comps := []spacecraft.DockedComponent{{Name: "Station", Stages: []spacecraft.Stage{haloLikeStage(t)}}}
	for i := range mates {
		m := mates[i]
		comps = append(comps, spacecraft.DockedComponent{Name: "V", Stages: []spacecraft.Stage{tug}, Mate: &m})
	}
	c := &spacecraft.Spacecraft{DockedComponents: comps, CurrentAttitudeDir: orbital.Vec3{Y: 1}}
	for _, k := range comps {
		c.Stages = append(c.Stages, k.Stages...)
	}
	return c
}

// Hand counted: the station hull runs -0.75..5.25 along the nose; a visitor
// docked by its nose on the station's bottom end lies 0.6 m below it,
// -7.35..-1.35, and its joint line is at the middle of that gap, -1.05.
func TestMatedRectsPlaceAVisitorBelowTheStation(t *testing.T) {
	c := matedStation(t, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "bottom"})
	var visitor, joint *placedRect
	rects := proximityMatedRects(c)
	for i := range rects {
		r := &rects[i]
		switch {
		case r.tailM == r.headM:
			joint = r
		case r.offU < -1:
			visitor = r
		}
	}
	if visitor == nil || joint == nil {
		t.Fatalf("visitor %v joint %v among %d rects", visitor, joint, len(rects))
	}
	lo, hi := visitor.offU+visitor.dirU*visitor.tailM, visitor.offU+visitor.dirU*visitor.headM
	if lo > hi {
		lo, hi = hi, lo
	}
	if math.Abs(lo+7.35) > 1e-9 || math.Abs(hi+1.35) > 1e-9 {
		t.Errorf("visitor spans %.3f..%.3f, want -7.350..-1.350", lo, hi)
	}
	if math.Abs(joint.offU+1.05) > 1e-9 {
		t.Errorf("joint at %.3f, want -1.050", joint.offU)
	}
}

// A visitor on each radial port stands out sideways: the lit width across the
// station's middle is the hull plus 2 x (0.6 m gap + 6 m visitor), 16.2 m,
// where the station alone is 3 m. Both visitors are drawn, on both sides.
func TestMatedHullDrawsBothRadialVisitors(t *testing.T) {
	const scale = 8.0
	width := func(c *spacecraft.Spacecraft) float64 {
		v := newProximityTestView(t, 104, 30)
		frame := orbital.LVLHFrame{AlongTrack: orbital.Vec3{X: 1}, RadialOut: orbital.Vec3{Y: 1}, CrossTrack: orbital.Vec3{Z: 1}}
		v.canvas.SetBasis(widgets.Basis{X: frame.AlongTrack, Y: frame.RadialOut})
		v.canvas.SetScale(scale)
		v.canvas.Center(orbital.Vec3{})
		shown := false
		if !v.drawProximityMated(&shown, c, orbital.Vec3{X: 1}, orbital.Vec3{}, frame) {
			t.Fatal("drawProximityMated refused")
		}
		_, py, _ := v.canvas.Project(orbital.Vec3{})
		mid := py - int(2.25*scale)
		return float64(litExtentAcross(v, mid-1, mid+1)) / scale
	}
	alone := width(matedStation(t, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "top"})) // one on the nose only: width at mid is the station's
	both := width(matedStation(t, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-a"}, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-b"}))
	if math.Abs(alone-3) > 0.7 {
		t.Errorf("station alone drawn %.2f m wide, want about 3", alone)
	}
	if math.Abs(both-16.2) > 0.8 {
		t.Errorf("two radial visitors drawn %.2f m wide, want about 16.2", both)
	}
}

// One radial visitor on side-a goes to the side the sim's SideDir points
// (here screen right), not the other: the picture and the aim share the one
// direction. Nothing is lit to the left of the hull at the middle row.
func TestMatedHullPutsSideAOnTheSimsSide(t *testing.T) {
	const scale = 8.0
	for _, side := range []float64{1, -1} {
		v := newProximityTestView(t, 104, 30)
		frame := orbital.LVLHFrame{AlongTrack: orbital.Vec3{X: 1}, RadialOut: orbital.Vec3{Y: 1}, CrossTrack: orbital.Vec3{Z: 1}}
		v.canvas.SetBasis(widgets.Basis{X: frame.AlongTrack, Y: frame.RadialOut})
		v.canvas.SetScale(scale)
		v.canvas.Center(orbital.Vec3{})
		shown := false
		c := matedStation(t, spacecraft.DockMate{End: "top", Host: 0, HostEnd: "side-a"})
		if !v.drawProximityMated(&shown, c, orbital.Vec3{X: side}, orbital.Vec3{}, frame) {
			t.Fatal("refused")
		}
		px, py, _ := v.canvas.Project(orbital.Vec3{})
		mid := py - int(2.25*scale)
		left, right := 0, 0
		for x := 0; x < v.canvas.Cols()*2; x++ {
			if v.canvas.SubPixelSet(x, mid) {
				if x < px-int(2*scale) {
					left++
				}
				if x > px+int(2*scale) {
					right++
				}
			}
		}
		if (side > 0 && (right == 0 || left != 0)) || (side < 0 && (left == 0 || right != 0)) {
			t.Errorf("SideDir x=%+.0f: lit left %d right %d of the hull", side, left, right)
		}
	}
}
