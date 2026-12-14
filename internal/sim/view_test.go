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
		ViewLaunch: "Launch", ViewProximity: "Proximity",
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

// TestFollowAnchorHoldsAllTheWayRound (ADR 0079 amendments 3 and 6): in orbit
// Follow's aim point never moves while the vessel goes round, at and past
// followReaimDeg too (Jason, 2026-12-14: no reframing), and re-aims at once for
// another vessel or on arriving in Follow.
func TestFollowAnchorHoldsAllTheWayRound(t *testing.T) {
	w := mustWorld(t)
	c, err := w.SpawnCraft(SpawnSpec{ParentBodyID: "moon", AltitudeM: 50e3})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	r0 := c.State.R
	h := r0.Cross(c.State.V).Unit()
	at := func(deg float64) { c.State.R = orbital.Rotate(r0, h, deg*math.Pi/180) }
	near := func(a, b orbital.Vec3) bool { return a.Dot(b) > 1-1e-12 }

	w.updateFollowAnchor()
	for _, deg := range []float64{30, followReaimDeg - 1e-6, followReaimDeg, followReaimDeg + 1e-6, 179, 300, 359} {
		at(deg)
		w.updateFollowAnchor()
		if got, _ := w.FollowAnchor(); !near(got, r0.Unit()) {
			t.Errorf("in orbit, vessel %g deg along: aim moved, want it held over the start all the way round", deg)
		}
	}

	at(followReaimDeg + 30)
	w.ViewMode = ViewOrbitFlat
	w.CycleViewMode() // back to Follow
	if got, _ := w.FollowAnchor(); !near(got, c.State.R.Unit()) {
		t.Error("arriving in Follow: aim not over the vessel")
	}

	w.updateFollowAnchor()
	c2, err := w.SpawnCraft(SpawnSpec{ParentBodyID: "moon", AltitudeM: 80e3, Inclination: 90})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	if w.ActiveCraft() != c2 {
		t.Fatal("second spawn is not the active vessel")
	}
	if got, _ := w.FollowAnchor(); !near(got, c2.State.R.Unit()) {
		t.Error("another vessel: aim still over the first one")
	}
	c2.State.R, c2.State.V = c.State.R, c.State.V // a vessel right where the first one is aimed
	start := c2.State.R.Unit()
	w.updateFollowAnchor()
	c2.State.R = orbital.Rotate(c2.State.R, c2.State.R.Cross(c2.State.V).Unit(), 30*math.Pi/180)
	w.updateFollowAnchor()
	if got, _ := w.FollowAnchor(); !near(got, start) {
		t.Error("another vessel: aim not held over its start")
	}
}

// A landed vessel is carried round by the body's spin, so its aim still swings
// back over it followReaimDeg on; the equal case holds.
func TestFollowAnchorReaimsOverALandedVessel(t *testing.T) {
	w := mustWorld(t)
	c, err := w.SpawnCraft(SpawnSpec{ParentBodyID: "moon", Launchpad: true})
	if err != nil {
		t.Fatalf("SpawnCraft: %v", err)
	}
	if !c.Landed {
		t.Fatal("fixture: the pad spawn is not landed")
	}
	r0 := c.State.R
	n := r0.Cross(orbital.Vec3{Z: 1}).Unit() // swing straight away from the start
	at := func(deg float64) { c.State.R = orbital.Rotate(r0, n, deg*math.Pi/180) }
	near := func(a, b orbital.Vec3) bool { return a.Dot(b) > 1-1e-12 }
	w.updateFollowAnchor()
	at(followReaimDeg - 1e-6)
	w.updateFollowAnchor()
	if got, _ := w.FollowAnchor(); !near(got, r0.Unit()) {
		t.Error("landed, just short of the edge: aim moved")
	}
	at(followReaimDeg + 1e-6)
	w.updateFollowAnchor()
	if got, _ := w.FollowAnchor(); !near(got, c.State.R.Unit()) {
		t.Error("landed, just past the edge: aim not back over the vessel")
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
