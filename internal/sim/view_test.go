package sim

import (
	"math"
	"strings"
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
)

// TestCycleViewModeWraps: starts at the zero-value (ViewFollow, ADR
// 0079) and cycles forward through Follow → Tilted → Top → Right →
// Bottom → Left → OrbitFlat → Follow in canonical order: the seven
// map projections only. Issue #348 §4 (ADR 0043) removed ViewLaunch
// and ViewProximity from this cycle entirely: both are toggling jump
// keys now (`V`, `o`), so the wrap never reaches either of them.
func TestCycleViewModeWraps(t *testing.T) {
	w := mustWorld(t)
	if w.ViewMode != ViewFollow {
		t.Fatalf("default ViewMode = %v, want ViewFollow (ADR 0079)", w.ViewMode)
	}
	want := []ViewMode{ViewTilted, ViewTop, ViewRight, ViewBottom, ViewLeft, ViewOrbitFlat, ViewFollow}
	for i, expect := range want {
		w.CycleViewMode()
		if w.ViewMode != expect {
			t.Errorf("after %d cycles: ViewMode = %v, want %v", i+1, w.ViewMode, expect)
		}
	}
}

// TestViewModeStringDistinct: each enumerated mode renders a distinct
// human label. Catches accidental case duplications when new modes
// land.
func TestViewModeStringDistinct(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range AllViewModes {
		s := m.String()
		if s == "" || s == "?" {
			t.Errorf("ViewMode(%d) returned empty / unknown string %q", m, s)
		}
		if seen[s] {
			t.Errorf("duplicate label %q", s)
		}
		seen[s] = true
	}
}

// TestNudgeViewTiltThetaClamps (v0.10.6+): shift+↑/↓ keys come in
// as ±5° nudges through NudgeViewTiltTheta; the clamp must keep
// Theta inside [ViewTiltThetaMinDeg, ViewTiltThetaMaxDeg] so a
// stuck-key spam can't drive the basis into a degenerate state.
func TestNudgeViewTiltThetaClamps(t *testing.T) {
	w := mustWorld(t)
	for i := 0; i < 30; i++ {
		w.NudgeViewTiltTheta(ViewTiltThetaStep)
	}
	if w.ViewTilt.Theta != ViewTiltThetaMaxDeg {
		t.Errorf("after spam up: Theta = %v, want %v", w.ViewTilt.Theta, ViewTiltThetaMaxDeg)
	}
	for i := 0; i < 30; i++ {
		w.NudgeViewTiltTheta(-ViewTiltThetaStep)
	}
	if w.ViewTilt.Theta != ViewTiltThetaMinDeg {
		t.Errorf("after spam down: Theta = %v, want %v", w.ViewTilt.Theta, ViewTiltThetaMinDeg)
	}
	// Round-trip in the middle of the range — no clamp should fire.
	w.NudgeViewTiltTheta(ViewTiltThetaStep * 4) // 0 → 20
	if got := w.NudgeViewTiltTheta(ViewTiltThetaStep); got != 25 {
		t.Errorf("Theta = %v, want 25 (in-range nudge)", got)
	}
}

// TestNudgeViewTiltPhiWraps (ADR 0021 G): { / } keys come in as ±5°
// nudges through NudgeViewTiltPhi; unlike Theta's clamp, Phi must
// wrap at 360° so the player can spin the yaw a full turn in either
// direction without pinning at an edge.
func TestNudgeViewTiltPhiWraps(t *testing.T) {
	w := mustWorld(t)
	// Plain in-range nudge from the 0° default.
	if got := w.NudgeViewTiltPhi(ViewTiltPhiStep); got != 5 {
		t.Errorf("Phi = %v, want 5 (single nudge)", got)
	}
	// A full lap of +5° presses lands back where it started — no clamp.
	for i := 0; i < 72; i++ {
		w.NudgeViewTiltPhi(ViewTiltPhiStep)
	}
	if w.ViewTilt.Phi != 5 {
		t.Errorf("after a full +360° lap: Phi = %v, want 5 (wrap, not clamp)", w.ViewTilt.Phi)
	}
	// Crossing zero downward wraps to the top of the range.
	if got := w.NudgeViewTiltPhi(-ViewTiltPhiStep * 2); got != 355 {
		t.Errorf("Phi = %v, want 355 (5 - 10 wraps below zero)", got)
	}
	// And the result stays normalized to [0, 360) — never 360 itself.
	w.ViewTilt.Phi = 355
	if got := w.NudgeViewTiltPhi(ViewTiltPhiStep); got != 0 {
		t.Errorf("Phi = %v, want 0 (355 + 5 normalizes to 0, not 360)", got)
	}
}

// TestViewModeLabelIsTitleCased (#505): the name shown to the player is
// title-cased; String() stays lowercase because it is an identifier.
func TestViewModeLabelIsTitleCased(t *testing.T) {
	want := map[ViewMode]string{
		ViewFollow: "Follow", ViewTilted: "Tilted", ViewTop: "Top", ViewRight: "Right",
		ViewBottom: "Bottom", ViewLeft: "Left", ViewOrbitFlat: "Orbit-flat",
		ViewLaunch: "Launch", ViewProximity: "Proximity", ViewChase: "Chase",
	}
	for _, m := range AllViewModes {
		if got := m.Label(); got != want[m] {
			t.Errorf("ViewMode(%d).Label() = %q, want %q", m, got, want[m])
		}
		if m.String() != strings.ToLower(m.String()) {
			t.Errorf("String() must stay lowercase, got %q", m.String())
		}
	}
}

// Follow follows your vessel (Jason, 2026-12-14): arriving in it centres the
// vessel whatever was focused; leaving it keeps the focus as it is.
func TestArrivingInFollowCentresYourVessel(t *testing.T) {
	w := mustWorld(t)
	w.ViewMode = ViewOrbitFlat
	w.Focus = Focus{Kind: FocusBody, BodyIdx: 3}
	w.CycleViewMode() // Orbit-flat wraps round to Follow
	if w.ViewMode != ViewFollow {
		t.Fatalf("cycle from Orbit-flat landed on %v, want Follow", w.ViewMode)
	}
	if w.Focus != (Focus{Kind: FocusCraft}) {
		t.Errorf("arriving in Follow: focus %+v, want your vessel", w.Focus)
	}
	w.Focus = Focus{Kind: FocusBody, BodyIdx: 3} // f in Follow still moves it
	w.CycleViewMode()                             // on to Tilted
	if w.Focus != (Focus{Kind: FocusBody, BodyIdx: 3}) {
		t.Errorf("leaving Follow changed the focus to %+v", w.Focus)
	}
}

// TestFollowAnchorRidesWithYourVessel (ADR 0079 amendment 8): Follow follows
// your vessel round the body (Jason, 2026-12-14), so its aim is straight above
// the vessel wherever it is on its orbit, landed or flying.
func TestFollowAnchorRidesWithYourVessel(t *testing.T) {
	w := mustWorld(t)
	c, err := w.SpawnCraft(SpawnSpec{ParentBodyID: "moon", AltitudeM: 50e3})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	w.Tick()
	r0 := c.State.R
	h := r0.Cross(c.State.V).Unit()
	for _, deg := range []float64{0, 1, 30, 60, 179, 300} {
		c.State.R = orbital.Rotate(r0, h, deg*math.Pi/180)
		if got, _ := w.FollowAnchor(); got.Dot(c.State.R.Unit()) < 1-1e-12 {
			t.Errorf("vessel %g deg along: aim not over it", deg)
		}
	}
}

// FollowLiftDeg starts at 35 and > / < step it 5 degrees, from straight down
// at the ground (0) to straight down on the orbit (90), the ends included.
func TestNudgeFollowLift(t *testing.T) {
	w := mustWorld(t)
	if got := w.FollowLiftDeg(); got != 35 {
		t.Fatalf("default lift %g, want 35", got)
	}
	for _, step := range []struct{ delta, want float64 }{{5, 40}, {45, 85}, {5, 90}, {5, 90}, {-90, 0}, {-5, -5}, {-85, -90}, {-5, -90}, {125, 35}} {
		if got := w.NudgeFollowLift(step.delta); got != step.want || w.FollowLiftDeg() != step.want {
			t.Errorf("nudge %+g: lift %g (reads %g), want %g", step.delta, got, w.FollowLiftDeg(), step.want)
		}
	}
}

// #1135: a loaded world opens in the view its save names, every scene key
// leads back to the map view, and a view that cannot open falls back to it.
func TestRestoreView(t *testing.T) {
	pair := func(t *testing.T) *World { return proximityPairWorld(t, orbital.Vec3{X: 500}, orbital.Vec3{}) }
	noTarget := func(t *testing.T) *World { w := pair(t); w.ClearTarget(); return w }
	noVessel := func(t *testing.T) *World { w := mustWorld(t); w.Crafts = nil; return w }
	elsewhere := func(t *testing.T) *World { w := mustWorld(t); w.SystemIdx = 1; return w }
	for _, tc := range []struct {
		name       string
		world      func(t *testing.T) *World
		view, mapV string
		want       ViewMode
	}{
		{"map", mustWorld, "left", "left", ViewLeft},
		{"follow", mustWorld, "follow", "follow", ViewFollow},
		{"launch", mustWorld, "launch", "top", ViewLaunch},
		{"chase", mustWorld, "chase", "top", ViewChase},
		{"proximity", pair, "proximity", "top", ViewProximity},
		{"proximity, target gone", noTarget, "proximity", "top", ViewTop},
		{"launch, no vessel", noVessel, "launch", "top", ViewTop},
		{"chase, no vessel", noVessel, "chase", "top", ViewTop},
		{"chase, vessel elsewhere", elsewhere, "chase", "top", ViewTop},
		{"unknown names", mustWorld, "periscope", "launch", ViewFollow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := tc.world(t)
			w.RestoreView(tc.view, tc.mapV)
			if w.ViewMode != tc.want {
				t.Fatalf("view = %v, want %v", w.ViewMode, tc.want)
			}
			under := w.MapView()
			switch w.ViewMode { // the view's own key leads to the map
			case ViewLaunch:
				w.ToggleLaunchView()
			case ViewProximity:
				w.ToggleProximityView()
			case ViewChase:
				w.ToggleChaseView()
			default:
				return
			}
			if under != ViewTop || w.ViewMode != ViewTop {
				t.Errorf("map under = %v, after the view's key %v, want top", under, w.ViewMode)
			}
		})
	}
}

// A vessel saved on its pad stays in the view it was saved in: the first tick
// does not pull it into the launch view, nor forget where V leads back.
func TestRestoreViewSurvivesFirstTickOnThePad(t *testing.T) {
	for _, view := range []string{"top", "launch"} {
		w := navPadWorld(t)
		w.RestoreView(view, "top")
		w.Tick()
		if w.ViewMode.String() != view || w.MapView() != ViewTop {
			t.Errorf("saved in %s: view %v over %v after a tick", view, w.ViewMode, w.MapView())
		}
	}
}

// A spectate focus is not on the wire: it loads as your own vessel.
func TestRestoreViewDropsGhostFocus(t *testing.T) {
	w := mustWorld(t)
	w.Focus = Focus{Kind: FocusGhost}
	w.RestoreView("top", "top")
	if w.Focus != (Focus{Kind: FocusCraft}) {
		t.Errorf("focus = %+v, want your vessel", w.Focus)
	}
}
