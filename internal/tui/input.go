package tui

import (
	"unicode"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
	"github.com/jasonfen/terminal-space-program/internal/tui/screens"
)

// normalizeKey maps a keypress from the player's keyboard layout back to its
// QWERTY-position equivalent before any binding match (ADR 0022). Only
// single printable runes are translated — modifier-prefixed keys (ctrl+…),
// arrows, and function keys carry a non-Runes type and pass through
// untouched, as do runes the active layout doesn't remap. This is the one
// ingest chokepoint that lets DefaultKeymap and every raw-string screen
// handler stay authored in QWERTY.
func normalizeKey(layout keylayout.Layout, m tea.KeyPressMsg) tea.KeyPressMsg {
	if layout == keylayout.QWERTY || m.Mod&(tea.ModCtrl|tea.ModSuper|tea.ModMeta|tea.ModHyper) != 0 {
		return m
	}
	// A printable key carries its character in Text; an alt chord only in Code.
	// m is passed by value, so the caller's message is untouched.
	switch rs := []rune(m.Text); {
	case len(rs) == 1:
		r := keylayout.Normalize(layout, rs[0])
		m.Text, m.Code = string(r), unicode.ToLower(r)
	case m.Text == "" && m.Code < unicode.MaxASCII && unicode.IsPrint(m.Code):
		m.Code = keylayout.Normalize(layout, m.Code)
	}
	return m
}

// Keymap centralises every binding the root model cares about. Screens
// that need additional keys define them locally.
type Keymap struct {
	Quit       key.Binding
	Help       key.Binding
	BodyInfo   key.Binding
	Maneuver   key.Binding
	Missions   key.Binding
	Session    key.Binding
	NextBody   key.Binding
	PrevBody   key.Binding
	NextSystem key.Binding
	// PanLeft / PanRight / PanUp / PanDown (ADR 0042, moved by ADR 0052
	// decision 3): shift+↑↓←→ pan the OrbitView as a focus-relative offset
	// (CONTEXT.md "Pan") — the camera keeps tracking Focus every frame,
	// just displaced. `g` or any refocus clears the offset (see
	// OrbitView.Render's Framing Event reset). Plain ↑↓←→ are the trims
	// (PitchTrim*/HeadingTrim* below); body-browse lives on h/l alone.
	// Surfaces that own the plain arrows while open (the Rendezvous Planner
	// picker) use PickerLeft/Right/Up/Down, never these.
	PanLeft  key.Binding
	PanRight key.Binding
	PanUp    key.Binding
	PanDown  key.Binding
	// PickerLeft / PickerRight / PickerUp / PickerDown (ADR 0052): the plain
	// arrows the Rendezvous Planner picker walks with while it is open. A
	// separate set from Pan* so moving pan to shift+arrows can never move
	// the picker with it.
	PickerLeft  key.Binding
	PickerRight key.Binding
	PickerUp    key.Binding
	PickerDown  key.Binding
	WarpUp      key.Binding
	WarpDown    key.Binding
	// AutoWarp (v0.16 / ADR 0016) toggles Auto-Warp: warp to 30 s before
	// the next burn, then drop to 1×. Selected Warp (WarpUp/WarpDown) is
	// untouched; a manual warp keypress cancels Auto-Warp first.
	AutoWarp key.Binding
	// ApsisWarp (alt+g, 2026-11-03) is the key for NAVIGATION's » beside
	// Ap / Pe: the nearer apsis, then the other, then off.
	ApsisWarp key.Binding
	// CancelWarp drops straight to 1× from any warp state — sets Selected
	// Warp to 1× and disengages Auto-Warp if engaged.
	CancelWarp key.Binding
	Pause      key.Binding
	ZoomIn     key.Binding
	ZoomOut    key.Binding
	Back       key.Binding
	FocusNext  key.Binding
	FocusPrev  key.Binding
	FocusReset key.Binding
	// PanReset (`g`, 2026-10-10) drops the Pan and keeps Focus and zoom;
	// FocusReset moved from `g` to alt+g to make room (Jason: "there should
	// be a reset key for the pan camera function ... make it g, move the
	// reset to system view alt+g"), then to alt+s when alt+g became the
	// apsis warp (Jason, 2026-11-03), then to alt+v: a missed alt on s turned
	// the vessel retrograde (2026-12-29).
	PanReset   key.Binding
	SpawnCraft key.Binding // v0.8.1+: spawn a new craft. Replaced the v0.7.x PlanNode quick-plant default-node debug aid (m/Enter is the proper plant path).
	// ClearNodes used to live on `N` (the case-collision partner of
	// `n` SpawnCraft, which made remembering which one wiped vs
	// spawned a constant trip-up). v0.8.6 dropped the global
	// keybinding; clear-all now lives in the maneuver-form footer
	// alongside per-node delete (`m` then ctrl+k / ctrl+d). Field
	// kept with no key so callers compile during transition; remove
	// in a later cleanup.
	ClearNodes   key.Binding
	// PlanMenu (`p`) opens the card that lists every plan.
	PlanMenu     key.Binding
	PlanTransfer key.Binding
	PlanIncl     key.Binding // v0.7.4+: plane rotation toward selected body's inclination (or equatorial when none); ADR 0045 S4 (#397) added a vessel-target mode that matches a craft/ghost's actual plane (RAAN included) instead of a scalar tilt.
	// PlanCircularize (v0.9.4+) plants a prograde burn at the active
	// craft's next apoapsis sized to circularise the orbit there. The
	// "single keystroke for the natural last step of an ascent"
	// shortcut, mirroring the v0.7.4 `I` plane-match planter.
	PlanCircularize key.Binding
	// PlanDeorbit (ADR 0066 decision 21) plants the retro node that stops the
	// vessel on the targeted site.
	PlanDeorbit key.Binding
	// PlanDeorbitOnly (`B`, ADR 0067 P35) plants the same node as `N` and
	// engages nothing: the hold is left alone and the burn fires itself.
	PlanDeorbitOnly key.Binding
	// PlanRendezvous (v0.10.2+) plants the recommended single-burn
	// nudge that improves closest approach to the current craft
	// target. Mirrors the H/I/C capital-letter plant-burn family;
	// reads from World.RecommendedRendezvousBurn (Lambert-and-project
	// over the 8 velocity-frame axes). No-op without a craft target
	// or when the advisory reports no useful nudge.
	PlanRendezvous key.Binding
	Porkchop       key.Binding
	// v0.8.6: Save / Load moved S / L → F5 / F9 to match the KSP
	// quicksave-quickload muscle memory and to clear the case-
	// collision with `s` (AttitudeRetrograde) and `l` (NextBody).
	Save       key.Binding
	Load       key.Binding
	CycleView  key.Binding

	// v0.7.3+ manual flight controls.
	ThrottleFull key.Binding // throttle to 100 %
	ThrottleCut  key.Binding // throttle 0 % (also stops a manual burn)
	// ThrottleTarget (ADR 0058 decision 3): `c` cycles which throttle the six
	// throttle keys move: all / core / boosters. It took `c` from re-arm
	// docking (now alt+u).
	ThrottleTarget key.Binding
	ThrottleUp     key.Binding // +10 % step
	ThrottleDown   key.Binding // -10 % step
	// ThrottleUpFine / ThrottleDownFine (#460, G6 Q6b; ADR 0052
	// amendment): alt makes any trim fine, so alt+z / alt+x (shift optional) step the
	// throttle +/-1 % where Z / X step 10 %. Needs the terminal to send
	// Option as Meta/Alt on macOS (see the F1 and controls.md note).
	ThrottleUpFine key.Binding
	// SinkFasterFine / SinkSlowerFine: alt+q / alt+e are the fine (0.3 m/s)
	// descent-rate steps under an engaged Site+, beside q / e's 1 m/s.
	SinkFasterFine      key.Binding
	SinkSlowerFine      key.Binding
	ThrottleDownFine    key.Binding
	AttitudePrograde    key.Binding
	AttitudeRetrograde  key.Binding
	AttitudeNormalPlus  key.Binding
	AttitudeNormalMinus key.Binding
	AttitudeRadialOut   key.Binding
	AttitudeRadialIn    key.Binding
	// ToggleBurn (v0.7.3.2+): explicit engage / disengage gate for
	// manual flight. Pre-v0.7.3.2 the attitude keys auto-started the
	// engine, which made accidental burns easy. Now attitude keys
	// only orient; firing requires an explicit `b` press.
	ToggleBurn key.Binding

	// CycleEngine (v0.8.0+): flip between main engine and RCS /
	// monoprop precision thrusters. Bound to `r` for "RCS." In RCS
	// mode the attitude keys (w/s/a/d/q/e) also fire one pulse per
	// keypress in addition to setting the held attitude.
	CycleEngine key.Binding

	// CycleRCSScale (v0.24.5+): step the RCS per-pulse Δv magnitude
	// across 0.1 → 0.01 → 0.001 m/s for fine orbital-period trim. Bound
	// to `p` for "pulse." Only affects RCS-mode pulses.
	CycleRCSScale key.Binding

	// NextCraft / PrevCraft (v0.8.1+): cycle the active craft in the
	// multi-craft slate. No-op when only one craft is loaded.
	NextCraft key.Binding
	PrevCraft key.Binding

	// CraftSlot (v0.12.0+): number-row 1..9 jumps straight to craft
	// index 0..8 (the matched digit is read from the key string).
	// No-op when no craft occupies that slot. `0` stays Pause.
	// Complements the [/] relative cycle once fleets grow past 4.
	CraftSlot key.Binding

	// Undock (v0.8.3+): split the active composite craft back
	// into its docked components.
	Undock key.Binding

	// HandOverCargo (ADR 0057 decision 5.4): lowercase `u`, beside Undock's
	// `U`. While docked to a stack with a Cargo Hold, moves every cargo load
	// the player's own hardware carries into the hold, at once, one way.
	HandOverCargo key.Binding

	// ReArmDock (#372): the flight-view "yes, I meant it" for a same-World
	// docking pair held apart by the localReArm latch (ADR 0038 §5 amended)
	// — clears the latch for the Target (when one is a vessel) or every
	// latch naming the active vessel otherwise, so an ordinary post-undock
	// re-dock doesn't cost a 200 m round trip or a 10-minute wait. Bound to
	// `alt+u` (ADR 0058 decision 3), beside Undock's `U` and HandOverCargo's
	// `u`; it moved off `c`, which is the throttle target. No other flight
	// view or screen binds alt+u (grep of every WithKeys and raw "alt+" string).
	ReArmDock key.Binding

	// Transpose (v0.12 / ADR 0009): one-shot Apollo transposition —
	// reorder the pre-transposition [Descent, Ascent, SM, CM] stack so
	// the SM is the firing core with the LM as a docked nose payload.
	Transpose key.Binding

	// Deploy (v0.23 / ADR 0028): release the top carried payload as its
	// own craft while staying on the carrier (drop-and-continue — the
	// constellation / tug loop). The top-release sibling of Undock, but
	// Undock switches to the released vessel and Deploy keeps the carrier.
	Deploy key.Binding

	// Ascent (ADR 0081): type an orbit altitude and the vessel flies the
	// climb to it; again while it flies: stop.
	Ascent key.Binding

	// SetOrbitAltitude (ADR 0059 decision 4): order the vessel to a typed
	// orbit altitude, or stop the raise under way. Free in every flight view.
	SetOrbitAltitude key.Binding

	// TransferControl (v0.28 S5, ADR 0034 §6): hand a cross-player docked
	// stack from its owner to the guest, instantly (roles swap; refused
	// mid-burn). Bound to `J` — free in the keymap and in the uppercase
	// composite-verb family (U undock / D transpose / Y deploy). Only
	// meaningful while flying a cross-player stack; a no-op otherwise. The
	// F1 overlay + README mirror is the S6 docs pass, not bound here.
	TransferControl key.Binding

	// CycleTarget / ClearTarget (v0.9.0+): unified `World.Target` slot
	// that planted-Hohmann (`H`) and plane-match (`I`) consume in
	// place of the pre-v0.9 implicit body cursor. Cycle order:
	// non-active sibling craft → bodies in current system → none.
	CycleTarget key.Binding
	// SurfaceMarks opens the `y` card (ADR 0066 decision 6).
	SurfaceMarks key.Binding
	ClearTarget  key.Binding

	// CycleNavMode (v0.9.3+): rotate the SAS reference frame through
	// Surface → Orbit → Target → Port → Surface (KSP nav-ball mode cycle, Surface first since 2026-10-08).
	// Skips Target when no craft target is bound, and Port unless the
	// target has a docking port (ADR 0053). The same w/s/a/d/q/e
	// axis keys reinterpret accordingly: in NavTarget, w/s become
	// target-relative prograde/retrograde and q/e become Target/Anti-
	// Target (toward / away); in NavPort, q/e push in/out along the
	// target's port axis, w/s up/down and a/d left/right across its
	// face (and with the main engine, q/e hold the nose on / off the
	// port axis). Bound to `;`. Existing `W` / `S` direct-
	// surface shortcuts stay as nav-mode-bypass.
	CycleNavMode key.Binding

	// Stage (v0.9.1+): KSP-style player-managed sequential decouple.
	// Drops the active craft's bottom stage (Stages[0]) — spawning
	// it as a passive Spacecraft in the slate at the same inertial
	// state — and the upper-stage chain becomes the active craft's
	// new propulsion. Bound to `space` per designdocs/terminal-space-program/v0.9-plan.md
	// resolved scoping #3 (matches KSP muscle memory). v0.9.1
	// retired the `space` binding from Pause; pause now lives on
	// `0` alone. The maneuver form's iterate-toggle (v0.8.6.3)
	// already used `space` inside `m`; the decouple binding is
	// confined to the no-form context so the two don't collide.
	Stage key.Binding

	// AttitudeSurfacePrograde / AttitudeSurfaceRetrograde (v0.9.2+):
	// align thrust to ±(v - ω×r), the velocity relative to the
	// rotating atmosphere. KSP's "surface prograde" SAS mode for
	// ascent gravity-turn flight. Bound to shift+W / shift+S so the
	// existing w/s prograde-orbit attitudes keep their muscle memory.
	AttitudeSurfacePrograde   key.Binding
	AttitudeSurfaceRetrograde key.Binding

	// AttitudeInertial (ADR 0063 §1): hold the nose where it points now.
	AttitudeInertial key.Binding

	// PitchTrimEast / PitchTrimWest (v0.9.2+; ADR 0052 decision 2: on →
	// and ←): lean the nose ±5° toward / back from the commanded heading
	// off the active mode's natural direction (east only at the default
	// due-east heading; spacecraft.ApplyTrims). Used by ascent gravity-turn flight to initiate
	// the pitch-over from vertical. Held → continuous trim ramp at the
	// terminal's key-repeat rate. Reset via PitchTrimReset.
	// ADR 0055 (PORT): with NavMode PORT the arrows (these four, and the
	// alt fine ones below) are not surface trims but port-face trims
	// (App.portTrim): 1° plain, 0.25° alt, up/down/left/right across the
	// port face. One key, one meaning: lean the nose off the hold, in the
	// hold's own frame (ADR 0052 decision 2).
	PitchTrimEast  key.Binding
	PitchTrimWest  key.Binding
	PitchTrimReset key.Binding

	// HeadingTrimNorth / HeadingTrimSouth (v0.42+, ADR 0049 decision
	// 9; ADR 0052 decision 2 moved them to ↑ and ↓): nudge the commanded
	// launch heading ±5° from due east, toward north (↑) or south (↓),
	// the same idiom, step size, and key-repeat ramp as
	// PitchTrimEast/West above. PitchTrimReset (`|`) resets both trims
	// (widened, not a new binding, see its comment).
	HeadingTrimNorth key.Binding
	HeadingTrimSouth key.Binding

	// The alt-modified FINE trims (#460, G6 Q6b; ADR 0052 amendment):
	// alt+arrows are the same four trims in 1° steps, so the exact
	// heading the pad's plan: row names can be commanded.
	// alt+b / alt+f are the same two pitch trims: Terminal.app and Ghostty
	// send Option+Left / Option+Right as ESC b / ESC f (#548 review).
	PitchTrimEastFine    key.Binding
	PitchTrimWestFine    key.Binding
	HeadingTrimNorthFine key.Binding
	HeadingTrimSouthFine key.Binding

	// ToggleInstantSAS (v0.10.0+): flip the manual-flight attitude
	// model between rate-limited slew (MANUAL, the v0.10 default) and
	// the legacy instantaneous "magic SAS" snap (AUTO). This is the
	// locked-decision surfacing for World.InstantSAS — a deliberate,
	// non-silent behaviour switch, mirrored by the navball [SAS]
	// MANUAL/AUTO tag. Bound to `k` (a free key adjacent to the
	// w/s/a/d/q/e attitude cluster); the toggle is a session UI
	// preference and is not persisted.
	ToggleInstantSAS key.Binding

	// TiltUp / TiltDown (v0.10.6+; ADR 0052 decision 4 moved them to `>`
	// and `<`): nudge World.ViewTilt.Theta ±5° while ViewMode ==
	// ViewTilted. Per-press step + clamp lives in
	// sim.World.NudgeViewTiltTheta. Camera only: a missed shift can at
	// worst move the view, never the vessel, the clock or the fleet.
	TiltUp   key.Binding
	TiltDown key.Binding

	// YawLeft / YawRight (ADR 0021 G; ADR 0052 decision 4 moved them to
	// `{` and `}`): nudge World.ViewTilt.Phi ±5° while ViewMode ==
	// ViewTilted, wrapping at 360° (no clamp — sim.World.NudgeViewTiltPhi
	// owns step + wrap). Camera only, like TiltUp/TiltDown.
	YawLeft  key.Binding
	YawRight key.Binding

	// EndFlight (v0.11.4+, ADR 0004): removes a Crashed active
	// vessel from the slate after a y/n confirm prompt. No-op when
	// the active vessel is not Crashed (the prompt only opens when
	// the predicate holds). Auto-switches active to the next vessel
	// in the slate; falls back to Active=nil when the wreckage was
	// the only vessel. Bound to capital `E` — lowercase `e` is
	// AttitudeRadialIn.
	EndFlight key.Binding

	// JumpToLaunchView (v0.11.4+, ADR 0004; toggling since issue #348
	// §4 / ADR 0043): toggling jump into and out of the launch/surface
	// chase-cam view for the active vessel. Press to enter — a fresh
	// altitude-derived Framing Event, same scale the auto-route entry
	// computes — press again to return to the map exactly as it was
	// left. A toggle, not another stop on the `v` cycle, for the same
	// reason ProximityView below is one: cycling six projections to get
	// back would cost too much for a view the player wants to flip in
	// and out of repeatedly. Symmetric with `o`; the two can even stack
	// (jumping to Proximity from inside Launch and back).
	JumpToLaunchView key.Binding

	// ProximityView (ADR 0043 / #348): toggling jump into and out of the
	// target-centred close-range view. Press to enter, press again to
	// return to the map exactly as it was left — a toggle, not another
	// stop on the `v` cycle, because at close range the player wants to
	// flip between "where am I in the orbit" and "where am I relative to
	// them" repeatedly, and a cycle would make the trip back cost six
	// presses. Refused (visibly, with a toast) unless the Target is a
	// vessel or a remote player's ghost.
	//
	// Bound to `o`. Free on the orbit screen, and the last free lowercase
	// letter whose SHIFT partner is inert: `O` opens the read-only session
	// roster, which `Esc` closes with nothing changed. That is the same
	// criterion the Inspect binding recorded when it passed over `c`, `u`
	// and `y` — `C` plants a burn, `U` undocks, `Y` deploys, and `y` is
	// additionally live on this very screen as the rendezvous-invite
	// accept. The `o` / `i` pair also reads as a family: `i` looks closer
	// at the body under the cursor, `o` looks closer at the vessel you're
	// aimed at. Screen-local `o` bindings (porkchop options, VAB open)
	// return before the global switch, so they never collide.
	ProximityView key.Binding

	// ChaseView (ADR 0080 decision 5): toggling jump into and out of the
	// perspective scene behind and above the active vessel. F4 for now; on the
	// session roster, its own screen, F4 restarts the server.
	ChaseView key.Binding

	// Declutter (v0.13+, ADR 0010): toggle the momentary "hide all
	// overlays" view — suppresses every Chip and the navball to expose a
	// clean orbit map. F2 matches the KSP "toggle UI" convention.
	// Transient and unsaved; never hides the slim HUD column.
	Declutter key.Binding

	// Look (ADR 0072): flip how the map draws, dots and solid. The same key
	// in every flight view (ADR 0052); the player's own, saved in settings.
	Look key.Binding
	// Ground steps the solid looks' ground pictures (F6, ADR 0080 decision 9).
	Ground key.Binding
	// Coverage: the coverage tint's now / over a lap / off cycle (the F3
	// card's `c` row) without opening the card.
	Coverage key.Binding

	// Inspect (ADR 0041 §3 / #346): step the on-demand identity
	// highlight through everything the orbit map DREW this frame —
	// vessels, ghosts, bodies, planted nodes, the closest-approach
	// pair, and their orbit lines. The inspected entity flares with a
	// name chip; a further press steps on, and the lap ends by wrapping
	// through "nothing inspected."
	//
	// Bound to `j`. It is free in DefaultKeymap and in every
	// screen-local handler (the screens that use `j` for list
	// navigation — help, settings, controls, saves, session, VAB —
	// all return before the global switch, so they never collide), and
	// it sits in the vim-navigation family this keymap already speaks
	// on the map: `h`/`l` browse bodies, `j` steps the highlight. Its
	// shift partner `J` (transfer control of a cross-player stack)
	// refuses unless you are flying one, so a mis-shift costs nothing —
	// which is why `c`/`u`/`y` were passed over despite also being
	// free (`C` plants a burn, `U` undocks, `Y` deploys).
	Inspect key.Binding

	// InspectCommit (ADR 0041 §3): Enter commits the inspected entity
	// as Target — the same hover→commit contract the body Cursor has,
	// generalised past bodies. Deliberately only meaningful WHILE
	// inspecting (the App gates on OrbitView.Inspecting), so Enter
	// stays a free key on the orbit screen otherwise. Committing also
	// leaves Inspect: the question has been answered and acted on.
	InspectCommit key.Binding

	// BossKey: a single global keypress that swaps the whole screen to a
	// fake developer shell and back. Backtick is chosen because it is a
	// fast key right under Esc that the game does not otherwise use; while
	// the shell is active it is consumed as shell text rather than a
	// trigger, so being printable causes no collision. Deliberately NOT
	// advertised in the help overlay (an empty WithHelp description).
	BossKey key.Binding
}

func DefaultKeymap() Keymap {
	return Keymap{
		Quit: key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "quit (asks to save)")),
		// #425: `?` is the reflex key everyone tries first, so it opens
		// the same overlay as F1 everywhere F1 does. Help text stays
		// "F1" — the overlay itself is what teaches the `?` alias.
		Help:     key.NewBinding(key.WithKeys("f1", "?"), key.WithHelp("F1", "help")),
		BodyInfo: key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "body info")),
		Maneuver: key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "maneuver")),
		Missions: key.NewBinding(key.WithKeys("M"), key.WithHelp("M", "missions (ladder)")),
		Session:  key.NewBinding(key.WithKeys("O"), key.WithHelp("O", "Multiplayer screen")),
		NextBody: key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "next body")),
		PrevBody: key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "prev body")),
		PanLeft:  key.NewBinding(key.WithKeys("shift+left"), key.WithHelp("shift+←", "pan left")),
		PanRight: key.NewBinding(key.WithKeys("shift+right"), key.WithHelp("shift+→", "pan right")),
		PanUp:    key.NewBinding(key.WithKeys("shift+up"), key.WithHelp("shift+↑", "pan up")),
		PanDown:  key.NewBinding(key.WithKeys("shift+down"), key.WithHelp("shift+↓", "pan down")),

		PickerLeft:  key.NewBinding(key.WithKeys("left"), key.WithHelp("←", "walk the rendezvous orbit")),
		PickerRight: key.NewBinding(key.WithKeys("right"), key.WithHelp("→", "walk the rendezvous orbit")),
		PickerUp:    key.NewBinding(key.WithKeys("up"), key.WithHelp("↑", "walk the lap ladder")),
		PickerDown:  key.NewBinding(key.WithKeys("down"), key.WithHelp("↓", "walk the lap ladder")),
		// v0.7.3: NextSystem moved s → tab to free `s` for AttitudeRetrograde.
		NextSystem: key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next system")),
		WarpUp:     key.NewBinding(key.WithKeys("."), key.WithHelp(".", "warp up")),
		WarpDown:   key.NewBinding(key.WithKeys(","), key.WithHelp(",", "warp down")),
		ApsisWarp:  key.NewBinding(key.WithKeys("alt+g"), key.WithHelp("alt+g", "warp to 30 s before the nearer apsis, then the other, then off")),
		AutoWarp:   key.NewBinding(key.WithKeys("G"), key.WithHelp("G", "auto-warp to next burn, launch window or descent brake cue (30s lead; sets the window heading)")),
		CancelWarp: key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "cancel warp — drop to 1× (cancels auto-warp)")),
		// v0.9.1: dropped `space` from Pause; space is now Stage. `0`
		// alone retains the pause binding (it never collided).
		Pause:           key.NewBinding(key.WithKeys("0"), key.WithHelp("0", "pause")),
		ZoomIn:          key.NewBinding(key.WithKeys("+", "="), key.WithHelp("+", "zoom in")),
		ZoomOut:         key.NewBinding(key.WithKeys("-", "_"), key.WithHelp("-", "zoom out")),
		Back:            key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
		FocusNext:       key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "next focus")),
		FocusPrev:       key.NewBinding(key.WithKeys("F"), key.WithHelp("F", "prev focus")),
		FocusReset:      key.NewBinding(key.WithKeys("alt+v"), key.WithHelp("alt+v", "focus: system")),
		PanReset:        key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "pan: back onto your focus")),
		SpawnCraft:      key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "open New vessel (loadout / position / inclination)")),
		ClearNodes:      key.NewBinding(), // v0.8.6: dropped — see ClearNodes field comment.
		PlanMenu:        key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "plan menu")),
		PlanTransfer:    key.NewBinding(key.WithKeys("H"), key.WithHelp("H", "plant transfer to selected body (plane-aware)")),
		PlanIncl:        key.NewBinding(key.WithKeys("I"), key.WithHelp("I", "plant plane match (body / vessel / equatorial)")),
		PlanCircularize: key.NewBinding(key.WithKeys("C"), key.WithHelp("C", "circularize at the high or low point")),
		PlanDeorbit:     key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "plant deorbit burn onto the targeted site")),
		PlanDeorbitOnly: key.NewBinding(key.WithKeys("B"), key.WithHelp("B", "plant deorbit burn only (no hold, no autopilot)")),
		PlanRendezvous:  key.NewBinding(key.WithKeys("K"), key.WithHelp("K", "plant rendezvous nudge to target vessel")),
		Porkchop:        key.NewBinding(key.WithKeys("P"), key.WithHelp("P", "porkchop plot to target planet")),
		Save:            key.NewBinding(key.WithKeys("f5"), key.WithHelp("F5", "quicksave")),
		Load:            key.NewBinding(key.WithKeys("f9"), key.WithHelp("F9", "quickload")),
		CycleView:       key.NewBinding(key.WithKeys("v"), key.WithHelp("v", "cycle view (Follow / Tilted / Top / Right / Bottom / Left / Orbit-flat)")),

		ThrottleFull:        key.NewBinding(key.WithKeys("z"), key.WithHelp("z", "throttle 100%")),
		ThrottleCut:         key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "throttle 0% / cut burn")),
		ThrottleTarget:      key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "throttle target: all / core / boosters")),
		ThrottleUp:          key.NewBinding(key.WithKeys("Z"), key.WithHelp("Z", "throttle +10%")),
		ThrottleDown:        key.NewBinding(key.WithKeys("X"), key.WithHelp("X", "throttle -10%")),
		ThrottleUpFine:      key.NewBinding(key.WithKeys("alt+z", "alt+Z"), key.WithHelp("alt+z", "throttle +1%")),
		ThrottleDownFine:    key.NewBinding(key.WithKeys("alt+x", "alt+X"), key.WithHelp("alt+x", "throttle -1%")),
		SinkFasterFine:      key.NewBinding(key.WithKeys("alt+q"), key.WithHelp("alt+q", "Site+: sink 0.3 m/s faster")),
		SinkSlowerFine:      key.NewBinding(key.WithKeys("alt+e"), key.WithHelp("alt+e", "Site+: sink 0.3 m/s slower")),
		AttitudePrograde:    key.NewBinding(key.WithKeys("w"), key.WithHelp("w", "attitude: prograde")),
		AttitudeRetrograde:  key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "attitude: retrograde")),
		AttitudeNormalPlus:  key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "attitude: normal+")),
		AttitudeNormalMinus: key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "attitude: normal-")),
		AttitudeRadialOut:   key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "attitude: radial+")),
		AttitudeRadialIn:    key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "attitude: radial-")),
		ToggleBurn:          key.NewBinding(key.WithKeys("b"), key.WithHelp("b", "engage / cut manual burn")),
		CycleEngine:         key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "engine: main / rcs")),
		CycleRCSScale:       key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "rcs pulse step (fine)")),
		NextCraft:           key.NewBinding(key.WithKeys("]"), key.WithHelp("]", "next vessel")),
		PrevCraft:           key.NewBinding(key.WithKeys("["), key.WithHelp("[", "prev vessel")),
		CraftSlot:           key.NewBinding(key.WithKeys("1", "2", "3", "4", "5", "6", "7", "8", "9"), key.WithHelp("1-9", "jump to vessel N")),
		Undock:              key.NewBinding(key.WithKeys("U"), key.WithHelp("U", "undock active composite")),
		HandOverCargo:       key.NewBinding(key.WithKeys("u"), key.WithHelp("u", "hand over cargo")),
		ReArmDock:           key.NewBinding(key.WithKeys(screens.ReArmKeyLabel), key.WithHelp(screens.ReArmKeyLabel, "re-arm docking (clear the local re-arm latch)")),
		Transpose:           key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "transpose (SM → firing core, LM → nose payload)")),
		Deploy:              key.NewBinding(key.WithKeys("Y"), key.WithHelp("Y", "deploy top payload (keep carrier)")),
		Ascent:              key.NewBinding(key.WithKeys("L"), key.WithHelp("L", "ascent to orbit")),
		SetOrbitAltitude:    key.NewBinding(key.WithKeys("alt+l"), key.WithHelp("alt+l", "orbit altitude, or comsat spacing on an ordinary engine")),
		TransferControl:     key.NewBinding(key.WithKeys("J"), key.WithHelp("J", "transfer control of a cross-player stack")),
		CycleTarget:         key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "cycle target (body / vessel)")),
		SurfaceMarks:        key.NewBinding(key.WithKeys("f3"), key.WithHelp("F3", "surface marks filter")),
		ClearTarget:         key.NewBinding(key.WithKeys("T"), key.WithHelp("T", "clear target")),
		CycleNavMode:        key.NewBinding(key.WithKeys(";"), key.WithHelp(";", "nav: surface / orbit / target")),
		Stage:               key.NewBinding(key.WithKeys(screens.KeySpace), key.WithHelp("space", "decouple bottom stage")),

		AttitudeSurfacePrograde:   key.NewBinding(key.WithKeys("W"), key.WithHelp("W", "attitude: surface prograde")),
		AttitudeSurfaceRetrograde: key.NewBinding(key.WithKeys("S"), key.WithHelp("S", "attitude: surface retrograde")),
		AttitudeInertial:          key.NewBinding(key.WithKeys("A"), key.WithHelp("A", "attitude: inertial (hold the nose where it points)")),
		PitchTrimEast:             key.NewBinding(key.WithKeys("right"), key.WithHelp("→", "pitch trim 5° toward your heading")),
		PitchTrimWest:             key.NewBinding(key.WithKeys("left"), key.WithHelp("←", "pitch trim 5° back from your heading")),
		HeadingTrimNorth:          key.NewBinding(key.WithKeys("up"), key.WithHelp("↑", "heading trim -5° (toward north)")),
		HeadingTrimSouth:          key.NewBinding(key.WithKeys("down"), key.WithHelp("↓", "heading trim +5° (toward south)")),
		PitchTrimEastFine:         key.NewBinding(key.WithKeys("alt+right", "alt+f"), key.WithHelp("alt+→", "pitch trim 1° toward your heading")),
		PitchTrimWestFine:         key.NewBinding(key.WithKeys("alt+left", "alt+b"), key.WithHelp("alt+←", "pitch trim 1° back from your heading")),
		HeadingTrimNorthFine:      key.NewBinding(key.WithKeys("alt+up"), key.WithHelp("alt+↑", "heading trim -1° (toward north)")),
		HeadingTrimSouthFine:      key.NewBinding(key.WithKeys("alt+down"), key.WithHelp("alt+↓", "heading trim +1° (toward south)")),
		// #425: moved off `?` (now the Help alias below) to `|` — "vertical
		// bar = straight up" is the mnemonic Jason gave for the reset.
		// ADR 0049 decision 9 widened it to reset heading trim too.
		PitchTrimReset:   key.NewBinding(key.WithKeys("|"), key.WithHelp("|", "reset pitch + heading trim")),
		ToggleInstantSAS: key.NewBinding(key.WithKeys("k"), key.WithHelp("k", "SAS model: slew / instant (MANUAL/AUTO)")),
		TiltUp:           key.NewBinding(key.WithKeys(">"), key.WithHelp(">", "tilt +5° (ViewTilted)")),
		TiltDown:         key.NewBinding(key.WithKeys("<"), key.WithHelp("<", "tilt -5° (ViewTilted)")),
		YawLeft:          key.NewBinding(key.WithKeys("{"), key.WithHelp("{", "yaw -5° (Follow, ViewTilted)")),
		YawRight:         key.NewBinding(key.WithKeys("}"), key.WithHelp("}", "yaw +5° (Follow, ViewTilted)")),
		EndFlight:        key.NewBinding(key.WithKeys("E"), key.WithHelp("E", "end flight (Crashed vessel)")),
		JumpToLaunchView: key.NewBinding(key.WithKeys("V"), key.WithHelp("V", "launch / surface view on your active vessel (toggles)")),
		ProximityView:    key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "proximity view — close-range picture of your target (toggles)")),
		ChaseView:        key.NewBinding(key.WithKeys("f4"), key.WithHelp("F4", "chase view (toggles)")),
		Declutter:        key.NewBinding(key.WithKeys("f2"), key.WithHelp("F2", "declutter (hide overlays)")),
		Look:             key.NewBinding(key.WithKeys("f8"), key.WithHelp("F8", "look (dots / solid coarse / solid fine)")),
		Ground:           key.NewBinding(key.WithKeys("f6"), key.WithHelp("F6", "ground (clouds and relief / relief / clouds / neither)")),
		Coverage:         key.NewBinding(key.WithKeys("f7"), key.WithHelp("F7", "coverage tint (now / over a lap / off)")),
		Inspect:          key.NewBinding(key.WithKeys("j"), key.WithHelp("j", "inspect: step identity highlight (esc exits)")),
		InspectCommit:    key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "inspect: commit inspected entity as target")),
		BossKey:          key.NewBinding(key.WithKeys("`"), key.WithHelp("`", "")),
	}
}
