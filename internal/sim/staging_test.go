package sim

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// stageNames returns the Name of each stage, for readable failure output.
func stageNames(stages []spacecraft.Stage) []string {
	out := make([]string, len(stages))
	for i, s := range stages {
		out[i] = s.Name
	}
	return out
}

// TestStageActiveOnSaturnVPopsBottomStage — Saturn-V starts as a
// 3-stage craft. Pressing space jettisons S-IC; the active craft
// becomes 2-stage (S-II + S-IVB). A new passive craft appears at
// the end of the slate carrying the dropped S-IC's residual fuel +
// position/velocity.
//
// Also pins, on the same staging: the new bottom stage (S-II) becomes the
// firing engine (flat Thrust + Isp reflect S-II's 5,140 kN / 421 s), and the
// jettisoned stage inherits the active craft's CurrentAttitudeDir at decouple
// time (v0.11.3), so its launch-view sprite renders at the angle it shed at
// with no snap-to-vertical or zero-cmd jitter.
func TestStageActiveOnSaturnVPopsBottomStage(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	// Replace the default LEO craft with a Saturn-V to exercise the
	// 3-stage path. NewFromLoadout handles Stages population.
	saturn := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
	saturn.Primary = w.Crafts[0].Primary
	saturn.State = w.Crafts[0].State
	// A non-trivial pitched attitude (gravity-turn moment): the nose points
	// 45° between +X and +Z. Magnitude doesn't have to be unit for the
	// inheritance check.
	saturn.CurrentAttitudeDir = orbital.Vec3{X: 0.5, Y: 0, Z: 0.5}
	w.Crafts[0] = saturn
	w.ActiveCraftIdx = 0
	crewTendActive(w)

	if saturn.Thrust != 35100000 {
		t.Errorf("pre-stage S-IC thrust: got %.0f, want 35,100,000", saturn.Thrust)
	}
	parentCmd := saturn.CurrentAttitudeDir
	beforeStageCount := len(saturn.Stages)
	beforeBottomFuel := saturn.Stages[0].FuelMass
	beforeEnd := saturn.EngineEnd()
	beforeVel := saturn.State.V

	newActive, jettIdx, err := w.StageActive(0)
	if err != nil {
		t.Fatalf("StageActive: %v", err)
	}
	if newActive != 0 {
		t.Errorf("newActive: got %d, want 0 (active stays in place)", newActive)
	}
	active := w.Crafts[newActive]
	if len(active.Stages) != beforeStageCount-1 {
		t.Errorf("active stage count: got %d, want %d (one popped)",
			len(active.Stages), beforeStageCount-1)
	}
	if jettIdx != len(w.Crafts)-1 {
		t.Errorf("jettisoned idx: got %d, want %d (end of slate)",
			jettIdx, len(w.Crafts)-1)
	}
	jett := w.Crafts[jettIdx]
	if len(jett.Stages) != 1 {
		t.Errorf("jettisoned single-stage: got %d", len(jett.Stages))
	}
	if jett.Stages[0].FuelMass != beforeBottomFuel {
		t.Errorf("jettisoned fuel: got %.0f, want %.0f (residual from active)",
			jett.Stages[0].FuelMass, beforeBottomFuel)
	}
	// v0.9.1.1+: jettisoned stage spawns offset retrograde from the
	// active craft so checkDocking doesn't immediately re-fuse the
	// pair. Position offset must exceed DockingDistM (50 m); velocity
	// offset must exceed DockingVMS (0.1 m/s).
	posDelta := jett.EngineEnd().Sub(beforeEnd).Norm()
	if posDelta <= 50 {
		t.Errorf("jettisoned position offset = %.1f m, want > 50 m (outside DockingDistM)", posDelta)
	}
	velDelta := jett.State.V.Sub(beforeVel).Norm()
	if velDelta <= 0.1 {
		t.Errorf("jettisoned velocity offset = %.3f m/s, want > 0.1 m/s (outside DockingVMS)", velDelta)
	}
	if jett.Throttle != 0 {
		t.Errorf("jettisoned should be passive (Throttle=0): got %v", jett.Throttle)
	}
	if active.Thrust != 5140000 {
		t.Errorf("post-stage thrust (S-II): got %.0f, want 5,140,000", active.Thrust)
	}
	if active.Isp != 421 {
		t.Errorf("post-stage Isp (S-II): got %.0f, want 421", active.Isp)
	}
	if jett.CurrentAttitudeDir != parentCmd {
		t.Errorf("jettisoned CurrentAttitudeDir: got %+v, want %+v (parent's at decouple)",
			jett.CurrentAttitudeDir, parentCmd)
	}
}

// A stage drop does not rename the vessel (Jason, 2027-01-01). Replaces the
// rename check in TestStageActiveOnSaturnVPopsBottomStage.
func TestVesselKeepsItsNameWhenItDropsAStage(t *testing.T) {
	for _, tc := range []struct {
		loadout, rename string // rename: the name it flies under, "" = as spawned
		want            []string
	}{
		{"Saturn-V", "", []string{"Saturn V-1", "Saturn V-1"}},
		{"Kern-Stack", "", []string{"Kern Stack-1", "Kern Stack-1", "Kern Stack-1"}},
		// Down to exactly a shipped block: the block's own name, which then stays.
		{"Falcon-Heavy-Gateway", "", []string{"Falcon Heavy + Gateway-1", "Falcon Heavy + Gateway-1", "Gateway"}},
		{"Falcon-Heavy-Europa-Clipper", "", []string{"Falcon Heavy + Clipper-1", "Falcon Heavy + Clipper-1", "Europa Clipper"}}, // a block of one part
		{"Falcon-9-Dragon", "", []string{"Falcon 9 - Crew Dragon-1", "Dragon", "Dragon"}},
		// Named for the stage it drops (an older save): not after it is gone.
		{"Saturn-V", "S-IC", []string{"S-II", "S-IVB"}},
		{"Saturn-V", "S-IC-2", []string{"S-II", "S-IVB"}},
	} {
		w := mustWorld(t)
		w.Crafts, w.ActiveCraftIdx = nil, -1
		c, err := w.SpawnCraft(SpawnSpec{LoadoutID: tc.loadout, ParentBodyID: "earth", AltitudeM: 400e3})
		if err != nil {
			t.Fatal(err)
		}
		if tc.rename != "" {
			c.Name = tc.rename
		}
		for i, want := range tc.want {
			if _, _, err := w.StageActive(0); err != nil {
				t.Fatalf("%s drop %d: %v", tc.loadout, i+1, err)
			}
			if c.Name != want {
				t.Errorf("%s (%q) after drop %d: %q, want %q", tc.loadout, tc.rename, i+1, c.Name, want)
			}
		}
	}

	// Apollo: transposing makes it CSM, undocking makes the lander LM, and
	// both keep those names as they stage. By hand (a second press) the LM
	// drops whole and is LM too.
	for _, byHand := range []bool{false, true} {
		w := mustWorld(t)
		c := w.Crafts[0]
		launch := c.Name
		stage := func(i int) {
			t.Helper()
			if _, _, err := w.StageActive(i); err != nil {
				t.Fatal(err)
			}
		}
		stage(0)
		if c.Name != launch {
			t.Errorf("S-IVB gone: %q, want %q", c.Name, launch)
		}
		csm, lm := "CSM", "LM"
		if byHand {
			csm, lm = launch, "LM-1"
			stage(0)
		} else {
			if err := w.Transpose(0); err != nil {
				t.Fatal(err)
			}
			if !w.Undock(0) {
				t.Fatal("undock refused")
			}
		}
		li := slices.IndexFunc(w.Crafts, func(v *spacecraft.Spacecraft) bool { return v.Stages[0].Name == "Descent" })
		if li < 0 {
			t.Fatal("no LM")
		}
		lander := w.Crafts[li]
		for range 2 { // whole, then without the descent stage and the SM
			if w.Crafts[0].Name != csm || lander.Name != lm {
				t.Errorf("by hand %v: %q and %q, want %q and %q", byHand, w.Crafts[0].Name, lander.Name, csm, lm)
			}
			if len(lander.Stages) == 2 {
				stage(li)
				stage(0)
			}
		}
	}
}

// TestStageActiveSingleStageRefuses — single-stage craft (the bare S-IVB-1;
// the default start vessel has been the five-stage Apollo TLI since ADR 0053)
// has no lower stage to drop. StageActive must return ErrStageOnlyOne and
// leave the slate unchanged.
func TestStageActiveSingleStageRefuses(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	useBareStage(w)
	if len(w.Crafts[0].Stages) != 1 {
		t.Fatalf("bare S-IVB-1 should be single-stage, got %d stages",
			len(w.Crafts[0].Stages))
	}
	beforeSlate := len(w.Crafts)
	_, _, err = w.StageActive(0)
	if !errors.Is(err, ErrStageOnlyOne) {
		t.Errorf("StageActive on single-stage craft: got %v, want ErrStageOnlyOne", err)
	}
	if len(w.Crafts) != beforeSlate {
		t.Errorf("slate size changed after refused stage: got %d, want %d",
			len(w.Crafts), beforeSlate)
	}
}

// TestStageActiveBadIdx — out-of-range craftIdx returns ErrStageNoCraft.
func TestStageActiveBadIdx(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	if _, _, err := w.StageActive(99); !errors.Is(err, ErrStageNoCraft) {
		t.Errorf("StageActive(99): got %v, want ErrStageNoCraft", err)
	}
	if _, _, err := w.StageActive(-1); !errors.Is(err, ErrStageNoCraft) {
		t.Errorf("StageActive(-1): got %v, want ErrStageNoCraft", err)
	}
}

// TestStageActiveDoesNotImmediatelyReDock — regression for the
// v0.9.1 staging bug: pre-fix, the jettisoned stage spawned at
// the active craft's exact (R, V), inside both docking gates
// (DockingDistM=50 m, DockingVMS=0.1 m/s), and the very next tick
// fused the pair right back into one craft.
//
// Verify that after StageActive, running the docking proximity
// check leaves the slate at 2 craft (active + jettisoned) and not
// 1 (re-fused composite).
func TestStageActiveDoesNotImmediatelyReDock(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	saturn := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
	saturn.Primary = w.Crafts[0].Primary
	saturn.State = w.Crafts[0].State
	w.Crafts[0] = saturn
	w.ActiveCraftIdx = 0
	crewTendActive(w)

	if _, _, err := w.StageActive(0); err != nil {
		t.Fatalf("StageActive: %v", err)
	}
	if len(w.Crafts) != 2 {
		t.Fatalf("post-stage slate count: got %d, want 2", len(w.Crafts))
	}
	// Run checkDocking explicitly — pre-fix this would fuse the pair.
	w.checkDocking()
	if len(w.Crafts) != 2 {
		t.Errorf("post-stage + post-checkDocking slate count: got %d, want 2 "+
			"(jettisoned stage was re-fused into active: staging separation "+
			"insufficient to clear DockingDistM/DockingVMS gates)",
			len(w.Crafts))
	}
}

// TestApolloStackManualFlipDropsLMAsOneCraft — regression for the
// LM-splits-when-staging playtest bug. At the pre-transposition stack
// [Descent, Ascent, SM, CM], pressing space (the canonical manual-flip
// first step) must drop the LM as a SINGLE 2-stage [Descent, Ascent]
// craft and leave the [SM, CM] core firing the SPS — NOT peel the
// descent and ascent off one stage at a time (which would split the
// lander). The DecouplePlan's trailing "2" group is what keeps it whole.
func TestApolloStackManualFlipDropsLMAsOneCraft(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	stack := spacecraft.NewFromLoadout(spacecraft.LoadoutApolloStackID)
	stack.Primary = w.Crafts[0].Primary
	stack.State = w.Crafts[0].State
	w.Crafts[0] = stack
	w.ActiveCraftIdx = 0
	crewTendActive(w)

	// Drop the three Saturn stages → pre-transposition [Descent, Ascent, SM, CM].
	for i := 0; i < 3; i++ {
		if _, _, err := w.StageActive(0); err != nil {
			t.Fatalf("Saturn drop #%d: %v", i, err)
		}
	}
	pre := w.Crafts[0]
	if len(pre.Stages) != 4 || pre.Stages[0].Name != "Descent" {
		t.Fatalf("pre-transposition stack = %d stages, bottom %q; want [Descent,Ascent,SM,CM]",
			len(pre.Stages), pre.Stages[0].Name)
	}

	// One more press: the trailing "2" releases the LM as a 2-stage craft.
	_, lmIdx, err := w.StageActive(0)
	if err != nil {
		t.Fatalf("LM drop: %v", err)
	}
	lm := w.Crafts[lmIdx]
	if len(lm.Stages) != 2 || lm.Stages[0].Name != "Descent" || lm.Stages[1].Name != "Ascent" {
		t.Errorf("dropped LM = %d-stage %v, want 2-stage [Descent, Ascent] (lander must not split)",
			len(lm.Stages), stageNames(lm.Stages))
	}
	// The surviving core is [SM, CM] with the SPS firing.
	core := w.Crafts[0]
	if len(core.Stages) != 2 || core.Stages[0].Name != "SM" || core.Thrust != 91000 {
		t.Errorf("surviving core = %v Thrust=%.0f, want [SM, CM] firing SPS (91000)",
			stageNames(core.Stages), core.Thrust)
	}
}

// TestTransposeClearsDecouplePlan — after a one-shot transpose (D), the
// leftover loadout plan (the trailing LM "2" group, unconsumed because
// the player transposed instead of staging the LM off) must be cleared.
// Otherwise the next space press would pop the [SM, CM] core as a group
// instead of jettisoning the SM alone after TEI.
func TestTransposeClearsDecouplePlan(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	stack := spacecraft.NewFromLoadout(spacecraft.LoadoutApolloStackID)
	stack.Primary = w.Crafts[0].Primary
	stack.State = w.Crafts[0].State
	w.Crafts[0] = stack
	w.ActiveCraftIdx = 0
	crewTendActive(w)

	for i := 0; i < 3; i++ {
		if _, _, err := w.StageActive(0); err != nil {
			t.Fatalf("Saturn drop #%d: %v", i, err)
		}
	}
	// After 3 drops the unconsumed plan is the trailing [2].
	if got := w.Crafts[0].DecouplePlan; len(got) != 1 || got[0] != 2 {
		t.Fatalf("pre-transpose leftover plan = %v, want [2]", got)
	}
	if err := w.Transpose(0); err != nil {
		t.Fatalf("Transpose: %v", err)
	}
	if got := w.Crafts[0].DecouplePlan; got != nil {
		t.Errorf("post-transpose DecouplePlan = %v, want nil (cleared)", got)
	}
	// A space press now jettisons the SM alone (single-pop), not [SM, CM].
	_, _, err = w.StageActive(0)
	if err != nil {
		t.Fatalf("post-transpose stage: %v", err)
	}
	if dropped := w.Crafts[len(w.Crafts)-1]; len(dropped.Stages) != 1 || dropped.Stages[0].Name != "SM" {
		t.Errorf("post-transpose stage dropped %v, want single SM", stageNames(dropped.Stages))
	}
}

// TestTransposeRejectsWrongShape — Transpose only fires on the
// pre-transposition [Descent, Ascent, SM, CM] stack. Called on a fresh
// full Apollo Stack (the launch vehicle still attached) it must refuse
// with ErrTransposeNotReady rather than reorder a launch-config stack.
func TestTransposeRejectsWrongShape(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	stack := spacecraft.NewFromLoadout(spacecraft.LoadoutApolloStackID)
	stack.Primary = w.Crafts[0].Primary
	stack.State = w.Crafts[0].State
	w.Crafts[0] = stack
	w.ActiveCraftIdx = 0
	crewTendActive(w)

	if err := w.Transpose(0); !errors.Is(err, ErrTransposeNotReady) {
		t.Errorf("Transpose on full stack: err = %v, want ErrTransposeNotReady", err)
	}
	// Stack must be untouched (still 7 stages, S-IC at bottom).
	if len(w.Crafts[0].Stages) != 7 || w.Crafts[0].Stages[0].Name != "S-IC" {
		t.Errorf("rejected transpose mutated the stack: %d stages, bottom %q",
			len(w.Crafts[0].Stages), w.Crafts[0].Stages[0].Name)
	}
}

// TestApolloStackDecoupleChainThenTranspose — the v0.12 / ADR 0009
// Apollo-Stack is [S-IC, S-II, S-IVB, Descent, Ascent, SM, CM] with a
// DecouplePlan [1,1,1]. Three single decouples drop S-IC → S-II → S-IVB,
// leaving the pre-transposition stack [Descent, Ascent, SM, CM]. The
// transpose key (D) then reorders it to [SM, CM, Descent, Ascent] (SM =
// firing core) with the LM registered as a docked nose payload, which
// Undock releases as a 2-stage LM craft, leaving the SM/CM core.
//
// The same walk pins two more contracts:
//   - CanSoftLand tracks the *current bottom stage* (ADR 0004 "playable as
//     designed" loop, reached via ADR 0009 transposition): false through the
//     ascent / coast / TLI chain, true only while Descent is Stages[0], false
//     again for the transposed composite (SM bottom, no landing gear); after
//     undock the released LM carries it and the SM/CM core re-derives false
//     via SyncFields.
//   - (hardening, ADR 0027) the undocked LM stays flyable: its Descent/Ascent
//     stages carried no catalog command source and Undock, unlike every other
//     craft-construction path, once skipped the EnsureCommandSource backfill,
//     leaving it Controllable=false. The LM is crewed, so it must not be
//     reduced to a relay-gated probe either.
func TestApolloStackDecoupleChainThenTranspose(t *testing.T) {
	w, err := NewWorld()
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	stack := spacecraft.NewFromLoadout(spacecraft.LoadoutApolloStackID)
	stack.Primary = w.Crafts[0].Primary
	stack.State = w.Crafts[0].State
	w.Crafts[0] = stack
	w.ActiveCraftIdx = 0
	crewTendActive(w)

	if len(stack.Stages) != 7 {
		t.Fatalf("Apollo-Stack should start 7-stage, got %d", len(stack.Stages))
	}
	if stack.CanSoftLand {
		t.Errorf("Apollo Stack at spawn: CanSoftLand=true, want false (S-IC is bottom)")
	}

	// First three presses drop single launch-vehicle stages.
	for i, name := range []string{"S-IC", "S-II", "S-IVB"} {
		_, jettIdx, err := w.StageActive(0)
		if err != nil {
			t.Fatalf("decouple %d (%s): %v", i, name, err)
		}
		jett := w.Crafts[jettIdx]
		if len(jett.Stages) != 1 || jett.Stages[0].Name != name {
			t.Errorf("decouple %d dropped %d-stage %q, want 1× %q",
				i, len(jett.Stages), jett.Stages[0].Name, name)
		}
		// After the third drop the bottom is Descent, the only point where
		// the composite can soft-land.
		active := w.Crafts[0]
		wantSoftLand := i == 2
		if active.CanSoftLand != wantSoftLand {
			t.Errorf("after decouple %d (bottom %q): CanSoftLand=%v, want %v",
				i, active.Stages[0].Name, active.CanSoftLand, wantSoftLand)
		}
	}

	// After the three Saturn drops the active craft is the
	// pre-transposition stack [Descent, Ascent, SM, CM].
	pre := w.Crafts[0]
	wantPre := []string{"Descent", "Ascent", "SM", "CM"}
	if len(pre.Stages) != len(wantPre) {
		t.Fatalf("pre-transposition stack: %d stages, want %d", len(pre.Stages), len(wantPre))
	}
	for i, n := range wantPre {
		if pre.Stages[i].Name != n {
			t.Errorf("pre-transposition stage %d = %q, want %q", i, pre.Stages[i].Name, n)
		}
	}

	// Transpose: reorder so the SM is the firing core, LM becomes a
	// docked nose payload.
	if err := w.Transpose(0); err != nil {
		t.Fatalf("Transpose: %v", err)
	}
	core := w.Crafts[0]
	wantPost := []string{"SM", "CM", "Descent", "Ascent"}
	for i, n := range wantPost {
		if core.Stages[i].Name != n {
			t.Errorf("post-transposition stage %d = %q, want %q", i, core.Stages[i].Name, n)
		}
	}
	if core.Stages[0].Name != "SM" || core.Thrust != 91000 {
		t.Errorf("firing engine after transpose: Stages[0]=%q Thrust=%.0f, want SM/91000",
			core.Stages[0].Name, core.Thrust)
	}
	if len(core.DockedComponents) != 2 {
		t.Fatalf("transposed composite: %d docked components, want 2 (core + LM)", len(core.DockedComponents))
	}
	if core.CanSoftLand {
		t.Errorf("post-transposition composite (SM bottom): CanSoftLand=true, want false")
	}

	// Undock releases the LM as a 2-stage [Descent, Ascent] craft; the
	// SM/CM core survives and still fires the SPS.
	if !w.Undock(0) {
		t.Fatal("Undock after transpose returned false")
	}
	var lm, csm *spacecraft.Spacecraft
	for _, c := range w.Crafts {
		switch {
		case len(c.Stages) == 2 && c.Stages[0].Name == "Descent":
			lm = c
		case len(c.Stages) == 2 && c.Stages[0].Name == "SM":
			csm = c
		}
	}
	if lm == nil {
		t.Fatal("no 2-stage [Descent, Ascent] LM craft after undock")
	}
	if lm.Stages[1].Name != "Ascent" || lm.Stages[0].Thrust <= 0 {
		t.Errorf("LM after undock: stages [%q,%q] Thrust=%.0f, want [Descent,Ascent] firing",
			lm.Stages[0].Name, lm.Stages[1].Name, lm.Stages[0].Thrust)
	}
	if lm.DecouplePlan != nil {
		t.Errorf("undocked LM DecouplePlan = %v, want nil (single-pop boundaries)", lm.DecouplePlan)
	}
	if !lm.CanSoftLand {
		t.Errorf("released LM craft: CanSoftLand=false, want true (Descent bottom carries the flag)")
	}
	if !lm.Controllable {
		t.Error("the undocked LM must be controllable (flyable to the surface)")
	}
	if !lm.Crewed {
		t.Error("the Apollo LM is crewed, it must not depend on a CommNet relay to command")
	}
	if csm == nil || csm.Stages[1].Name != "CM" || csm.Thrust != 91000 {
		t.Fatalf("surviving CSM core after undock not [SM,CM] firing: %+v", csm)
	}
	if csm.CanSoftLand {
		t.Errorf("surviving SM/CM core: CanSoftLand=true, want false (no landing gear)")
	}
}

// TestJettisonedStagesDoNotRedock (#467): two stages shed in quick
// succession both spawn stagingSeparationM behind the active vessel with the
// same push, so they sit inside both docking gates of EACH OTHER. With no
// re-arm latch between shed stages, checkDocking fused them into a composite
// ("docked with S-IVB-1, now 1 vessel, 3 components" in lunar orbit).
func TestJettisonedStagesDoNotRedock(t *testing.T) {
	doubleStage := func(t *testing.T) *World {
		t.Helper()
		w, err := NewWorld()
		if err != nil {
			t.Fatalf("NewWorld: %v", err)
		}
		saturn := spacecraft.NewFromLoadout(spacecraft.LoadoutSaturnVID)
		saturn.Primary = w.Crafts[0].Primary
		saturn.State = w.Crafts[0].State
		w.Crafts[0] = saturn
		w.ActiveCraftIdx = 0
		crewTendActive(w)
		for n := 0; n < 2; n++ {
			if _, _, err := w.StageActive(0); err != nil {
				t.Fatalf("StageActive #%d: %v", n+1, err)
			}
		}
		if len(w.Crafts) != 3 {
			t.Fatalf("post-stage slate count: got %d, want 3", len(w.Crafts))
		}
		return w
	}
	assertApart := func(t *testing.T, w *World, label string) {
		t.Helper()
		for k := 0; k < 3; k++ {
			if _, _, docked := w.checkDocking(); docked {
				t.Fatalf("%s: shed stages re-docked; slate now %d vessels", label, len(w.Crafts))
			}
		}
		if len(w.Crafts) != 3 {
			t.Errorf("%s: slate count after checkDocking: got %d, want 3", label, len(w.Crafts))
		}
	}

	t.Run("immediately", func(t *testing.T) {
		assertApart(t, doubleStage(t), "fresh")
	})
	t.Run("past ReArmCeiling", func(t *testing.T) {
		w := doubleStage(t)
		assertApart(t, w, "fresh")
		w.Clock.SimTime = w.Clock.SimTime.Add(ReArmCeiling + time.Minute)
		assertApart(t, w, "after ceiling")
	})
	t.Run("after load drops latches", func(t *testing.T) {
		w := doubleStage(t)
		w.localReArms = nil // what a save/load does: latches are transient
		assertApart(t, w, "after load")
	})
}

// TestJettisonedStageCanStillDockWithFlownVessel: only debris-debris is
// excluded from docking; a shed stage next to a vessel someone flies still
// captures (a deliberate rendezvous with a spent stage stays possible). The
// pair here is ported on both sides, one marked as shed debris, sitting in
// the gate; the debris-debris control beside it proves the exclusion is the
// only thing in the way.
func TestJettisonedStageCanStillDockWithFlownVessel(t *testing.T) {
	p := newPortPair(t, "rcs-tug", "rcs-tug", 0.3, 0, 0)
	p.b.Role = spacecraft.RoleJettisonedStage
	if !startsMagnet(p.w) {
		t.Fatalf("shed stage in the gate with the flown vessel did not begin a capture")
	}
	q := newPortPair(t, "rcs-tug", "rcs-tug", 0.3, 0, 0)
	q.a.Role, q.b.Role = spacecraft.RoleJettisonedStage, spacecraft.RoleJettisonedStage
	if startsMagnet(q.w) {
		t.Fatalf("two shed stages in the gate began a capture: debris must never dock debris")
	}
}

// Guard B1 (ADR 0073 review): space on a spiralling vessel stops the order
// (same flash as U); what remains burns nothing on the next ticks at high warp.
func TestStagingStopsRaiseOrder(t *testing.T) {
	cases := map[string]func(t *testing.T) (*World, *spacecraft.Spacecraft){
		"gateway pair docked back by hand": func(t *testing.T) (*World, *spacecraft.Spacecraft) {
			w, _ := gatewayAt(t, 200e3)
			if !w.Undock(w.ActiveCraftIdx) {
				t.Fatal("U refused")
			}
			w.DockCrafts(0, 1)
			c := w.Crafts[w.ActiveCraftIdx]
			c.State = circularAt(c, 200e3)
			w.CommGraph = &CommGraph{Connected: map[uint64]bool{c.ID: true}}
			return w, c
		},
		"plain two-stage vessel": func(t *testing.T) (*World, *spacecraft.Spacecraft) {
			w := mustWorld(t)
			d := spacecraft.NewFromLoadout("Dragon")
			c := spacecraft.NewFromStages(append([]spacecraft.Stage{stageOf(t, "ppe")}, d.Stages...))
			c.Name = "Custom"
			c.Primary = *w.Systems[0].FindBody("Earth")
			c.State = circularAt(c, 400e3)
			w.Crafts = []*spacecraft.Spacecraft{c}
			w.EnsureCraftIDs()
			w.SetActiveCraftIdx(0)
			w.CommGraph = &CommGraph{Connected: map[uint64]bool{c.ID: true}}
			return w, c
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			w, c := mk(t)
			if err := w.CommandRaise(w.ActiveCraftIdx, (orbitalA(c)-c.Primary.RadiusMeters())+300e3); err != nil {
				t.Fatalf("L: %v", err)
			}
			w.Tick()
			w.PendingRaiseEvents = nil
			_, _, err := w.StageActive(w.ActiveCraftIdx)
			if name == "gateway pair docked back by hand" {
				// ADR 0074 settled 7 replaced the old row: space no longer parts a dock,
				// so the press is refused and the order stays.
				if !errors.Is(err, ErrStageAtDock) || c.Raise == nil {
					t.Errorf("hand-docked pair: err %v, order kept %v, want ErrStageAtDock and the order kept", err, c.Raise != nil)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(w.PendingRaiseEvents) != 1 || !strings.Contains(w.PendingRaiseEvents[0].Text, "raise stopped at ") {
				t.Errorf("flash = %+v, want one `raise stopped at N km`", w.PendingRaiseEvents)
			}
			w.CommGraph = &CommGraph{Connected: map[uint64]bool{}}
			for _, v := range w.Crafts {
				w.CommGraph.Connected[v.ID] = true
			}
			fuel0 := map[uint64]float64{}
			for _, v := range w.Crafts {
				fuel0[v.ID] = v.ActiveStageFuel()
			}
			w.Clock.WarpIdx = len(WarpFactors) - 1
			for i := 0; i < 20; i++ {
				w.Tick()
			}
			for _, v := range w.Crafts {
				if v.Raise != nil {
					t.Errorf("%s holds an order after space", v.Name)
				}
				if v.ActiveStageFuel() != fuel0[v.ID] {
					t.Errorf("%s burned %.2f kg after space", v.Name, fuel0[v.ID]-v.ActiveStageFuel())
				}
			}
		})
	}
}

// dockSpawned spawns two catalog vessels in one place and docks them by hand,
// flying `flown` (0 or 1) as the lead, as the docking gate does.
func dockSpawned(t *testing.T, ids [2]string, flown int) (*World, *spacecraft.Spacecraft) {
	t.Helper()
	w, a := spawnGateway(t, ids[0], false)
	b, err := w.SpawnCraft(SpawnSpec{LoadoutID: ids[1], ParentBodyID: "earth", AltitudeM: 400e3})
	if err != nil {
		t.Fatal(err)
	}
	b.State.R, b.State.V = a.State.R, a.State.V
	ia, ib := 0, 1
	if flown == 1 {
		ia, ib = 1, 0
	}
	w.SetActiveCraftIdx(ia)
	w.DockCrafts(ia, ib)
	if len(w.Crafts) != 1 {
		t.Fatalf("%d vessels after the dock, want 1", len(w.Crafts))
	}
	return w, w.ActiveCraft()
}

// ADR 0074 settled 7: space parts nothing at a docking joint, whichever side
// is flown and however the vessels came together; a vessel's own stages (a
// flown Dragon's trunk) still drop. Includes the equal case (a one-stage lead,
// the drop is exactly its whole component) and multi-stage vessels both sides.
// Redundant with: none.
func TestSpaceDoesNothingAtADockingJoint(t *testing.T) {
	cases := []struct {
		ids   [2]string
		flown int
		okay  int // presses that must drop a stage of the flown vessel
	}{
		{[2]string{"Gateway", "Dragon"}, 0, 0},  // PPE+HALO group of 2 used to leave with the Dragon
		{[2]string{"Gateway", "Dragon"}, 1, 1},  // the trunk goes, then the capsule would part the joint
		{[2]string{"Dragon", "Dragon"}, 0, 1},   // multi-stage on both sides
		{[2]string{"RCS-tug", "RCS-tug"}, 0, 0}, // one stage each: the exact-component case
		{[2]string{"RCS-tug", "Dragon"}, 0, 0},
		// both sides spawned as packs (no CraftID anywhere): the flight dock's mark decides
		{[2]string{"Gateway", "Gateway"}, 0, 0},
		{[2]string{"Gateway", "Comsat-Carrier-3"}, 0, 0},
		{[2]string{"Comsat-Carrier-3", "Gateway"}, 0, 3}, // the carrier's own stages go, then the joint holds
		{[2]string{"Survey-Pack", "Gateway"}, 0, 2},
	}
	for _, tc := range cases {
		w, c := dockSpawned(t, tc.ids, tc.flown)
		n, name, nvessels, ncomp := len(c.Stages), c.Name, len(w.Crafts), len(c.DockedComponents)
		for i := 0; i < tc.okay; i++ {
			if _, _, err := w.StageActive(w.ActiveCraftIdx); err != nil {
				t.Fatalf("%v flown %d press %d refused: %v", tc.ids, tc.flown, i+1, err)
			}
		}
		n -= tc.okay
		nvessels += tc.okay
		name, ncomp = w.ActiveCraft().Name, len(w.ActiveCraft().DockedComponents) // own stages that went take their components and the lit name with them
		for i := 0; i < 3; i++ {
			_, _, err := w.StageActive(w.ActiveCraftIdx)
			if !errors.Is(err, ErrStageAtDock) {
				t.Fatalf("%v flown %d: press at the joint gave %v, want ErrStageAtDock", tc.ids, tc.flown, err)
			}
		}
		c = w.ActiveCraft()
		if len(c.Stages) != n || len(w.Crafts) != nvessels || len(c.DockedComponents) != ncomp {
			t.Errorf("%v flown %d: %d stages %d vessels %d comps, want %d / %d / %d", tc.ids, tc.flown, len(c.Stages), len(w.Crafts), len(c.DockedComponents), n, nvessels, ncomp)
		}
		if c.Name != name {
			t.Errorf("%v flown %d: renamed %q to %q", tc.ids, tc.flown, name, c.Name)
		}
	}
}

// Launch stacks and deployment packs record components with no vessel behind
// them (CraftID 0): space keeps dropping their stages one at a time, a stack
// whose first component holds four stages (Falcon-Heavy-Gateway's PPE core)
// included. Redundant with: none.
func TestSpaceStillDropsStagesOfSpawnedStacksAndPacks(t *testing.T) {
	for _, tc := range []struct {
		id    string
		drops int
	}{{"Comsat-Carrier-3", 1}, {"Falcon-Heavy-Gateway", 3}} {
		w, c := spawnGateway(t, tc.id, false)
		if len(c.DockedComponents) < 2 {
			t.Fatalf("%s: %d components, the case needs a component record", tc.id, len(c.DockedComponents))
		}
		for i := 0; i < tc.drops; i++ {
			if _, _, err := w.StageActive(w.ActiveCraftIdx); err != nil {
				t.Errorf("%s press %d: %v", tc.id, i+1, err)
			}
		}
	}
}

// A visitor mated on the PPE end hangs on component 0: dropping component 0
// would part that dock even though stage order puts it first.
func TestDropPartsDockedVesselsReadsTheMateTree(t *testing.T) {
	tug := func(n string) spacecraft.Stage { s := stageOf(t, "rcs-tug"); s.Name = n; return s }
	mk := func(id uint64) *spacecraft.Spacecraft {
		a, b, v := compOf("P", tug("p")), compOf("H", tug("h")), compOf("V", tug("v"))
		v.CraftID = id
		v.Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "top"}
		b.Mate = &spacecraft.DockMate{End: "top", Host: 0, HostEnd: "bottom"}
		return composite(a, b, v)
	}
	if !dropPartsDockedVessels(mk(7), 1) {
		t.Error("a visitor docked on the first component: dropping it should part the dock")
	}
	if dropPartsDockedVessels(mk(0), 1) {
		t.Error("the same shape from a spawn (no vessel behind the visitor) is a stack")
	}
	// The flight-dock mark is what says "dock" for packs with no CraftID: on the
	// seam's end it parts the dock, on an end the seam does not use it does not.
	marked := func(end string) *spacecraft.Spacecraft {
		c := mk(0)
		c.DockedComponents[2].MarkDockedEnd(end)
		return c
	}
	if !dropPartsDockedVessels(marked("top"), 1) {
		t.Error("a marked seam (end top) must part the dock")
	}
	if dropPartsDockedVessels(marked("bottom"), 1) {
		t.Error("a mark on an end the seam does not use must not count")
	}
}
