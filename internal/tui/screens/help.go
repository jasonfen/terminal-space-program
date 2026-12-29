package screens

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
)

// Help is the keybinding reference overlay. Invoked via F1 from any
// screen; F1 or esc returns. A page taller than the screen scrolls between
// its title and key line (↑/↓ PgUp/PgDn Home/End); long rows wrap.
type Help struct {
	theme Theme
	// vp is the page body: the Bubbles viewport holds the scroll position.
	vp viewport.Model
	// page is -1 on the index (what F1 opens on), 0 on "Your first
	// flight", and n (1-based) on helpSections[n-1]. cursor is the index
	// row (0-based) the up/down + enter path acts on. Grill G1 Q1, #494.
	page   int
	cursor int
	// Head is the clock and status line the App sets per frame.
	Head PageHead
	// direct: opened by F1 from a form onto that form's own page (GK Q3).
	// esc on such a page leaves help for the form at once instead of
	// stepping to the index first, so "F1 or esc puts you back" is true.
	// A digit jump (1-9) drops it: esc then steps to the index (#629 L4).
	direct bool
	// The `/` find (help_find.go). layout is the last Render's, so matches are
	// against the keycaps on screen.
	find    findLine
	hit     int // the cursor's result
	found   bool
	mark    [2]string
	jump    bool
	under   helpView
	restore *int
	layout  keylayout.Layout
}

func NewHelp(th Theme) *Help { return &Help{theme: th, page: helpIndexPage, vp: viewport.New()} }

// helpIndexPage is the page value of the index itself.
const helpIndexPage = -1

type helpSection struct {
	header string
	groups []helpGroup
}

// helpGroup is a run of entries under one heading; title "" draws none.
type helpGroup struct {
	title string
	rows  [][2]string
}

// rows is every entry of the section, headings left out.
func (s helpSection) rows() [][2]string {
	var out [][2]string
	for _, g := range s.groups {
		out = append(out, g.rows...)
	}
	return out
}

// helpSections groups every binding into logical sections (player-facing,
// so no internal version tags). Each entry is one line at the 140-column
// Design Size (#1225); exceptions live in docs/controls.md.
//
// Section ORDER: 1-9 reach only the first nine pages, so those are what a pilot
// wants from the map, the two look-up pages included; F1 on a screen with its
// own page opens that page anyway. READOUT GLOSSARY is grouped by the box a
// readout is in (ADR 0049).
// `q` quits only inside the pause menu; in flight it is radial+
// (Keymap.AttitudeRadialOut), so the menu has its own section (#423).
var helpSections = []helpSection{
	{"GENERAL", []helpGroup{
		{"", [][2]string{
			{"F1 / ?", "help, opened on the page for the screen you are on; F1 or esc goes back"},
			{"/ (in help)", "find on every help page: ↑ / ↓ move, enter opens the row's page; esc to the results, again clears"},
			{"F1 (in a box)", "save, design, invite and spawn number boxes: F1 opens help (? is typed); not ascent or target boxes"},
			{"enter (any screen)", "do the highlighted or typed thing; on the map: nothing, except while [j] inspects"},
			{"esc", "back: a menu-opened screen returns to the menu, a key-opened one returns to the map; on the map: pause menu"},
			{"F5 / F9", "quicksave / quickload on the map, body info and missions (F9 asks first)"},
			{"ctrl+c", "quit: y saves and quits, n quits without saving, esc goes back"},
			{"a card", "↑ / ↓ move the ▸, enter picks; y / n on yes-no cards; esc backs out (quit card: n quits without saving)"},
		}},
		{"KEYS BY HAND", [][2]string{
			{"left hand", "fly: [q] [w] [e] [a] [s] [d] holds, [z] [x] [c] throttle, [r] engine, [b] burn, [tab] nav mode, [space] stage"},
			{"between", "look: [t] target, [f] [g] camera, [v] view, [V] launch view, [G] proximity view"},
			{"right hand", "plan and time: [p] plan menu, [m] planner, [n] new vessel, [,] [.] [/] warp, [;] to a burn, [:] to Ap / Pe"},
			{"right hand, shift", "stack: [Y] deploy, [U] undock, [I] transpose, [J] hand over; [N] end flight"},
		}},
	}},
	{"MANUAL FLIGHT", []helpGroup{
		{"THROTTLE AND ENGINE", [][2]string{
			{"c", "throttle target: all / core / boosters; the throttle keys move the selected one (one throttle: refused)"},
			{"z / x", "selected throttle full / cut"},
			{"Z / X", "selected throttle +10% / -10%"},
			{"alt+z / alt+x", "selected throttle +1% / -1% (alt+Z / alt+X work too)"},
			{"b", "engage / cut the manual burn (main engine); lit: cuts every liquid engine, never a lit solid"},
			{"r", "engine: main / rcs; a Dragon also has superdraco (landing burn, [p n] uses it either way)"},
			{"R", "rcs pulse step: 0.1 / 0.01 / 0.001 m/s (fine trim)"},
		}},
		{"ATTITUDE", [][2]string{
			{"w / s", "attitude prograde / retrograde (rcs: pulse-fire); PORT: up / down across the port"},
			{"a / d", "attitude normal+ / normal- (rcs: pulse-fire); PORT: left / right across the port"},
			{"q / e", "attitude radial+ / radial- (TGT: at / away from target; rcs: pulse); PORT: in / out (q holds Port+)"},
			{"W / S", "attitude surface prograde / retrograde (locks to ground)"},
			{"A", "attitude inertial: hold the nose where it points; arrows then turn it 5° (alt 1°), trims stay 0"},
			{"k", "SAS model: slew / instant"},
		}},
		{"TRIM", [][2]string{
			{"← / →", "pitch trim 5° back from / toward your heading (hold to ramp); PORT: 1° left / right"},
			{"↑ / ↓", "heading trim 5° left / right (pad: from due east; flight: from the nose); PORT: 1° up / down"},
			{"alt+← / alt+→", "pitch trim 1° back from / toward your heading (alt makes any trim fine); PORT: 0.25°"},
			{"alt+b / alt+f", "the same fine pitch trim: Terminal.app and Ghostty send Option+← / → as these"},
			{"alt+↑ / alt+↓", "heading trim 1° left / right (fine); PORT: 0.25°"},
			{"alt", "the Alt key on Windows and Linux; Option on a Mac"},
			{"alt on a Mac", "Ghostty on US layouts as-is, else macos-option-as-alt; Terminal.app: Option as Meta; iTerm2: Esc+"},
			{"alt in Zellij", "Zellij takes alt+f and the alt+arrows; its locked mode (ctrl+g) passes them on"},
			{"planted burn", "ignores the pitch and heading trims: it flies its node's direction; manual burns and pulses keep them"},
			{"|", "reset pitch trim and heading trim to 0 (PORT: the port-face trims; Site+ auto: the aim)"},
		}},
		{"NAV MODE", [][2]string{
			{"tab", "nav mode cycle: Surface → Orbit → Target → Port → Site (modes with no target skipped)"},
			{"trim per mode", "each nav mode keeps its own trim and heading; SURF and ORBIT share one pair"},
			{"tab (self-switch)", "Surface → Orbit climbing through the upper atmosphere (Earth 51 km), back coming down"},
			{"tab (to a target)", "altitude never picks Target, Port or Site; [p n] switches to Site, undocking can bring Port back"},
		}},
		{"POWERED DESCENT", [][2]string{
			{"q (SITE)", "guidance nose (Site+ brake), up in final; throttle stays yours; arrows trim; [p n] flies it all"},
			{"e (SITE)", "hold straight up (Site−), no guidance; under [p n]: sinks in approach and final, else ends [p n]"},
			{"e / q (Site+ auto)", "approach and final: e sinks 1 m/s slower, q faster (booster: e ends [p n]); [z] [x] [Z] [X] throttle"},
			{"q e w s a d (rcs)", "in SITE with RCS armed: pulse fwd / back, up / down, left / right; refused under [p n], free under q"},
			{"alt+e / alt+q", "under Site+ auto, approach and final: the same sink steps, 0.3 m/s a press"},
			{"arrows (Site+ auto)", "← / → aim short / long, ↑ / ↓ left / right; 1 km, 250 m inside 50 km, 25 m inside 5 km; alt ≤10 m; [|] clears"},
		}},
	}},
	{"TIME AND WARP", []helpGroup{
		{"", [][2]string{
			{".", "warp up (1x to 100000x; refused during a rendezvous coast; 10x within 50 m of a vessel)"},
			{",", "warp down (refused during a rendezvous coast; [/] cancels)"},
			{";", "warp to 30 s before the next burn, not a raise (pad: launch window; descent: the brake cue, 'brake at')"},
			{":", "warp to 30 s before the nearer apsis (Ap / Pe); again: the other; a third time: off"},
			{"y", "join a pending rendezvous warp: you fly copilot, they set the pair's warp"},
			{". / , (copilot)", "after the shared coast: release toward following / brake the pair down"},
			{"/", "cancel warp: drop to 1x (also cancels auto-warp / rendezvous warp)"},
			{"warp caps", "10x burning or within 50 m of a vessel; 1000x in an atmosphere; 1x dock magnet; a raise never caps"},
			{"ground", "coasting into the ground: warp glides down, 1x for the last 30 s (5 s in air)"},
			{"0", "pause / resume"},
		}},
	}},
	{"CAMERA AND VIEW", []helpGroup{
		{"FOCUS, ZOOM AND PAN", [][2]string{
			{"f / F", "cycle camera focus forward / back (system → bodies → your vessel; exits spectate)"},
			{"g", "snap a pan back onto what you follow; in the launch view [V]: back to automatic zoom"},
			{"alt+v", "reset camera to the whole system"},
			{"+ / -", "zoom in / out, kept in a save; chase view: camera closer / farther, view narrows (67° to 25°)"},
			{"shift+← / shift+→", "pan the view left / right ([g] or any refocus clears it)"},
			{"shift+↑ / shift+↓", "pan the view up / down (plain arrows are the flight trims)"},
		}},
		{"VIEWS", [][2]string{
			{"v", "cycle view (Follow / Tilted / Top / Right / Bottom / Left / Orbit-flat)"},
			{"north row", "N ↑ up, N ⊙ toward you, N ⊗ away; N ↑ 42°: north tilts 42° toward or away from you"},
			{"plane ◠", "how open your orbit ring looks: plane ◠ 67° open (0° ─ flat line, 90° ○ full circle)"},
			{"V", "launch / surface view: your vessel against a curved horizon; draws the targeted flag ⚑ (again to return)"},
			{"G", "proximity view: side picture, scope top-right; port line, misalign, lateral"},
			{"G (ground target)", "site, flag or landed vessel targeted: landing view, stop ⊙, LANDING chip, OVERHEAD inset"},
			{"F4", "chase view: behind and above your vessel, looking where it is going (again to return)"},
		}},
		{"CAMERA ROTATION", [][2]string{
			{"> / <", "tilt the view up / down 5° (follow from 35°, chase from 14°, tilted 3D); camera only, never the vessel"},
			{"{ / }", "turn the view left / right in 5° steps (follow and tilted views, each keeps its own angle; chase too)"},
		}},
		{"DISPLAY OPTIONS", [][2]string{
			{"F3", "surface marks card: landed v, flags f, wrecks w, ships s, points o, partners p, coverage c"},
			{"F2", "declutter: hide instrument boxes, navball, Centerline scope, OVERHEAD inset; lit ENGINE, PROPELLANT stay"},
			{"F6", "ground in the solid looks: clouds and relief, relief only, clouds only, neither (saved)"},
			{"F8", "look: dots, solid coarse, solid fine; planets, hulls, navball as squares, two colours a cell; your own, saved"},
			{"F7", "tint on COVERAGE's body, else yours if only relays cover it: now, over a lap, off (as [F3] c, saved)"},
			{"F8 (boxes)", "boxes on screen: press F8 again, or use Cascadia Mono, Iosevka, JuliaMono"},
		}},
	}},
	{"MANEUVER PLANNING", []helpGroup{
		{"MANEUVER PLANNER", [][2]string{
			{"m", "open the maneuver planner"},
			{"↑ / ↓", "planner: move through the fields, planned nodes and + new node; tab: fields only"},
			{"pgup / pgdn", "planner: scroll the column when the screen is too short for it"},
			{"enter", "planner: load a planned node, start a + new node; anywhere else: plant the burn"},
			{"ctrl+d", "planner: delete the node under the cursor, or the one you are editing"},
			{"ctrl+k", "planner: clear all planned nodes for the active vessel"},
			{"c", "planner: refused (on the map it is the throttle target); clear all is [ctrl+k]"},
		}},
		{"STANDARD MANEUVERS", [][2]string{
			{"p", "plan menu: every plan on one card, by its letter; dim: refused now, pick it to see why; esc closes"},
			{"p h", "plant transfer to [t] target (plane-aware); refused with a burn planted or another planet's moon"},
			{"p i", "plant plane match ([t] target body / vessel / equatorial)"},
			{"p c", "circularize at the next high point on the climb; in orbit: a card picks high or low point"},
			{"p n", "deorbit to target site: 90% brake (rsv 10%), engage Site+ as auto; falling one-engine stage: boostback"},
			{"p b", "plant the same deorbit burn only, nothing engaged, your hold kept; it fires itself"},
			{"p k", "close on target vessel: plant nudge; too far in phase: open the Rendezvous Planner"},
			{"p r", "refine: on the coast to a body, burn back to the planned arrival, arrival burn re-sized"},
		}},
		{"PORKCHOP PLOT", [][2]string{
			{"p p", "porkchop plot to your target planet"},
			{"o", "porkchop: transfer options (nRev / direction / branch)"},
			{"n / r / b", "porkchop options: cycle nRev / retrograde / short-vs-long"},
			{"click cell", "porkchop: select a (dep, tof) cell, enter plants it"},
		}},
	}},
	{"NAVIGATION", []helpGroup{
		{"MAP AND INFO", [][2]string{
			{"l", "move the body cursor next (info only, not [t] target)"},
			{"h", "move the body cursor previous"},
			{"shift+tab", "switch star system"},
			{"i", "body info on your SOI body; ← / → step, [t] targets the one shown; [p] plans to your target"},
			{"j", "inspect: step a name highlight through what's on the map"},
			{"enter", "inspect: make the highlighted thing your target (esc exits)"},
			{"M", "Missions screen (program / objective progress)"},
			{"O", "Multiplayer screen: players, Δt, invites, sync-to"},
		}},
		{"TARGET MENU", [][2]string{
			{"t / T", "target menu: vessels, sites here, partners, bodies, nearest first; t again takes the row / T clears"},
			{"/ (target menu)", "find: narrow the list by name; enter targets the highlighted row, esc clears, again closes"},
			{"p (target menu)", "point: type latitude then longitude (-89.5 0), enter makes a ⚐ point, esc drops it"},
			{"r / d (target menu)", "rename / delete a site you own"},
			{"+ / - (target menu)", "on a flag you own: add an LZ (nine at most) / take the last one away unless in use"},
			{"← / → (target menu)", "a site with more than one LZ: choose auto or LZ-1 up"},
			{"→ / ← (target menu)", "a vessel with several ports: → shows them, ← folds; enter aims at a port"},
		}},
	}},
	{"READOUT GLOSSARY", []helpGroup{
		{"COMMON READOUTS", [][2]string{
			{"Ap / Pe", "apoapsis / periapsis: height above the surface, like every altitude"},
			{"Δv", "delta-v"},
			{"T- / T+", "T- counts down to an event, T+ counts up since it"},
			{"→", "becomes: from a current value to a planned or resulting one"},
			{"(ORBIT/SURF/TGT)", "frame of a held direction or nav: (orbit, surface, target, SITE or PORT)"},
		}},
		{"ENGINE", [][2]string{
			{"TWR:", "thrust to weight ratio: engines' thrust over vessel weight"},
			{"(max N)", "the same figure at full throttle, when it differs"},
			{"eng:", "engines lit in the landing burn, of the stage's nine: 3/9, or 1/9"},
			{"boosters", "badge and throttle label: the stage lit together with the stage above it"},
			{"core", "the stage above the boosters; a lone stage with a recovery place reads core too"},
			{"MECO / BECO", "main / booster engine cutoff: engines cut themselves off, landing reserve left; MECO core, BECO side boosters"},
			{"DRY T-", "badge with a ship set while no landing works on the climb: time to an empty tank"},
			{"rsv", "reserve above the planned 90% throttle brake: rsv 10% on the brake at row; stop: reads it too"},
			{"raise / lower", "node row under an orbit order: target, altitude now, T- to arrival; ● RAISE on the title"},
			{"⚠ (node)", "the planned burn exceeds the stage's Δv budget"},
		}},
		{"PROPELLANT", [][2]string{
			{"boosters / core", "fuel row: the boosters' fuel and the core's"},
			{"rcs:", "monoprop's Δv, from the RCS thrusters"},
			{"cargo:", "what the vessel carries to deliver; a dash means none"},
			{"hold:", "what its Cargo Hold has received ([u] while docked); 0 kg is empty, a dash means no hold"},
		}},
		{"GUIDANCE", [][2]string{
			{"heading:", "the bearing you have commanded"},
			{"trim:", "hand-flown ← / → lean of the nose down or up off the hold; 15° down on a level hold reads pitch -15°"},
			{"fpa:", "flight path angle: velocity above / below the local horizontal"},
			{"amber (SURF)", "amber frame word on hold:, differing from nav:; it keeps the frame it was pressed in, on purpose"},
			{"Site+", "[q] in SITE holds the guidance nose (Site+ brake, approach, final)"},
			{"Site+ auto", "[p n] flies wait, brake, approach, final to touchdown; a Dragon reads chute after wait"},
			{"ROD", "rate of descent [e] / [q] set under [p n] in approach or final; [e] before that drops the autopilot"},
		}},
		{"NAVBALL", [][2]string{
			{"[MAN] / [AUT]", "MAN turns the nose at a rate-limited slew; AUT (amber) snaps it instantly"},
			{"RCS", "reaction control system: amber when its thrusters, not the main engine, are armed ([r] does the same)"},
			{"hdg", "heading as measured: where the nose points now, as is pitch; the strip under the navball shows the same hdg"},
			{"ball", "local horizon (blue sky, brown ground); locked hold's marker blinks with its rung"},
		}},
		{"NAVIGATION", [][2]string{
			{"incl (min N°)", "on the pad: inclination from your heading, and the floor (launch latitude)"},
			{"e:", "eccentricity: 0 a circle, below 1 an ellipse, 1 or more an escape"},
			{"pro / retro", "prograde or retrograde: which way the orbit runs, on incl:"},
			{"depart:", "angle between the orbit you'd reach and the plane the world beneath you travels in"},
			{"Ap ↑ / ↓", "apoapsis climbing / falling; no arrow while steady"},
			{"plan:", "planned burn's world and node angles; landed with a target and no burn: the next launch window"},
			{"speed:", "in the navball frame: (surface) / (orbit) / (target) / (port)"},
			{"● ORBIT READY [p c]", "apoapsis has cleared the orbit floor: [p c] plants the circularizing burn"},
		}},
		{"TARGET", [][2]string{
			{"TCA:", "time of closest approach; > 4h: still closing when the 4 h search ends"},
			{"Δincl:", "relative inclination to the target's orbital plane"},
			{"τ in:", "time left on the shared rendezvous coast, to the closest approach it warps to"},
		}},
		{"TARGET (flying to a site)", [][2]string{
			{"ground:", "distance to it over the surface"},
			{"bearing:", "true bearing to it"},
			{"TCA:", "time to your next pass over it"},
			{"cross:", "how far to the side you pass or stop, L or R; tagged (pass), then (plan)"},
			{"miss:", "how far along you stop: + long, − short"},
			{"lpd:", "look-down angle to it from your forward line"},
		}},
		{"LANDING", [][2]string{
			{"twr:", "thrust over weight now, (max N) at full throttle; 1.00 hovers"},
			{"alt rate:", "how fast your altitude changes (- falling)"},
			{"fwd vel:", "ground speed along the track you entered the view on"},
			{"lat vel:", "ground speed across that track, R or L"},
			{"aim:", "aimed stop from the site: along + long − short, across R / L"},
		}},
		{"OVERHEAD", [][2]string{
			{"OVERHEAD", "landing view, top-right: looking down, track right, left of track up"},
			{"➤ ⊙ ⚑", "you (dotted: ground velocity; solid: nose lean, engine on or off), the stop and its trace, the flag"},
			{"scale bars", "bottom: along-track scale; left: cross scale (cross is stretched)"},
		}},
		{"STAGES", [][2]string{
			{"◉ ● ○ ◇", "bottom stage first: ◉ burns now or next, ● fuelled and waiting, ○ spent, ◇ no tank"},
		}},
		{"COVERAGE", [][2]string{
			{"COVERAGE", "notice for the site you aimed at, or the lunar rung; body tinted green where linked"},
			{"covered", "hours of the lap its ground is linked, and how many relays it counts"},
			{"gap in / gap now", "time to the next gap, or time left in it; no gap this lap"},
		}},
		{"LAUNCH VIEW", [][2]string{
			{"Q:", "dynamic pressure: aerodynamic stress on the airframe, in kPa"},
		}},
	}},
	{"MAP MARKERS", []helpGroup{
		{"VESSELS AND BURNS", [][2]string{
			{"➤", "your vessel in a cross, blinking your orbit's yellow and pink; other vessels and ghosts dim grey"},
			{"green", "the vessel you have targeted, and its orbit ([t] picks a target)"},
			{"Δ", "a planned burn, in the colour of the dashed orbit after it (blue, mint, amber, pink); click to edit"},
			{"dim / red", "dim ▲ ▼: your target's; other dim: path without your burn; red ⊗ (surface view): can't stop or land"},
		}},
		{"ORBIT AND ENCOUNTERS", [][2]string{
			{"▲", "apoapsis: the highest point of the orbit"},
			{"▼", "periapsis: the lowest point of the orbit"},
			{"◇", "ascending node: you cross your target's orbital plane going north (needs a target)"},
			{"◆", "descending node: the same crossing going south of the target's plane"},
			{"⊕", "perilune: the closest point of your pass by another body"},
			{"✕", "closest approach: one mark on your path, one on the target's, where you pass nearest"},
			{"▷", "entry: your path crosses into a body's sphere of influence"},
			{"◁", "exit: your path crosses back out of it"},
		}},
		{"SURFACE", [][2]string{
			{"⊗", "impact: where a path meets the ground, on the map; the path stops there"},
			{"⊙", "the landing view: where the powered stop ends, at stop:'s height above the ground"},
			{"⌖", "the landing view: where the computer flies to; off the flag, ⚑ shows only inside 10 km"},
			{"⚑", "a flag: where a vessel touched down, in its colour; a partner's is dim ([F3] hides them)"},
			{"▬", "a drone ship, coloured like a flag ([F3] hides them)"},
			{"⚐", "a point: shipped, or yours from [p] in the target menu ([F3] hides them)"},
			{"☠", "a wreck: where a vessel crashed, dim ([F3] hides them)"},
		}},
	}},
	{"VESSEL", []helpGroup{
		{"ACTIVE VESSEL", [][2]string{
			{"n", "New vessel: pick the vessel, then where it starts"},
			{"f", "New vessel: show every system's vessels / only this system's"},
			{"[ / ]", "cycle active vessel"},
			{"1-9", "jump to vessel N (refused when the slot is empty)"},
		}},
		{"STAGING AND DEPLOYMENT", [][2]string{
			{"space", "drop bottom stage, pad included (a chute capsule: arm, then cut); never parts docked vessels"},
			{"Y", "deploy the top carried payload (asks first); keep flying the carrier"},
			{"I", "transpose (asks first): SM → firing core, LM → releasable nose payload"},
			{"N", "end flight: clear a crashed vessel from the slate (asks first)"},
		}},
		{"UNDOCKING AND PAYLOADS", [][2]string{
			{"U", "undock: pick a vessel (0.05 m/s, dockees go too) or S-IVB only; on a friend's stack: free your vessel"},
			{"U (batch)", "carrier built with 2+ payloads: release all in a fan (asks first); refused within 10° of the velocity"},
			{"batch", "a released stack of payloads is one row in the target menu"},
			{"U (cross-player)", "stack owner: release your partner's vessel, even if offline; guest: release your own"},
			{"u", "docked to a Cargo Hold: every cargo load of yours aboard moves into it, one way"},
			{"alt+u", "re-arm docking for the [t] target (or every latch on the active vessel)"},
		}},
		{"ASCENT AND ORBIT RAISING", [][2]string{
			{"p l", "ascent from the pad or in flight: type an altitude (asks first); again: stop"},
			{"↑ / ↓ (in ascent)", "turn the autopilot's plane; it flies pitch (← / → do nothing); a hold key, [z] [x] [Z] [X] or [b] takes over"},
			{"p o", "orbit altitude (electric vessel; asks first, any warp; again: stop); ordinary engine: COMSAT SPACING"},
			{"p o (batch)", "released electric batch: spread them evenly round the orbit; on the carrier again: stop the spread"},
		}},
	}},
	{"DOCKING (port to port)", []helpGroup{
		{"", [][2]string{
			{"ports", "on the nose of crewed modules, tugs, keepers, relays, stations; HALO has four; not launchers, stages, comsats"},
			{"stack port", "a docked stack keeps its free ports; a loaded carrier has none; [t] picks one; the title counts +3 docked"},
			{"the gate", "ports within 0.5 m, 4° of facing, rel speed under 0.1 m/s, all at once"},
			{"centerline", "scope: crosshair = your port, ring = theirs; ◌ = behind; 2 to 64 m"},
			{"chip rows", "misalign: angle between axes; lateral: their port across your face; hold: your attitude"},
			{"magnet", "a 5 s pull closes the last 0.5 m; warp 1x, keys ignored; leaving the gate ends it"},
			{"bump", "hulls touching outside the gate bounce apart; re-approach under 0.1 m/s"},
			{"tab", "cycle to PORT once your target has a port; nothing turns; speed: reads (port)"},
			{"q / e (rcs)", "in PORT with RCS armed: push in / out along the port's axis; w / s up / down, a / d left / right"},
			{"q (main engine)", "in PORT: hold your nose on the port axis (hold: Port+ (PORT)); e holds it away"},
			{"arrows (PORT)", "↑ / ↓ / ← / → tip your nose 1° up / down / left / right across the port face (alt 0.25°); [|] clears"},
			{"navball (PORT)", "pitch / yaw: your nose above or below, right or left of, parallel to their port axis"},
			{"R", "rcs pulse step: 0.1 / 0.01 / 0.001 m/s; the last metres want 0.01 or finer"},
			{"U", "undock: pick a vessel (0.05 m/s, dockees go too) or S-IVB only; on a friend's stack: free your vessel"},
			{"alt+u", "re-arm docking now; else an undocked pair can re-dock only once 5 m apart or after 10 min"},
		}},
	}},
	{"RENDEZVOUS PLANNER (map chip, opens with p k)", []helpGroup{
		{"", [][2]string{
			{"← / →", "walk the Rendezvous: their orbit / your orbit / the crossing"},
			{"↑ / ↓", "walk the Lap Ladder"},
			{"enter", "plant the highlighted row's burn"},
			{"k", "re-solve every row from now (once a row's burn time has passed)"},
			{"esc", "close without planting"},
		}},
	}},
	{"COMSAT SPACING (map list, opens with p o)", []helpGroup{
		{"", [][2]string{
			{"↑ / ↓", "laps to the next slot: more laps cost less Δv and take longer"},
			{"← / →", "satellites in the ring"},
			{"enter", "plant both burns: raise the period to slip back one slot, then return; [Y] releases the next comsat"},
			{"esc", "close without planting"},
		}},
	}},
	{"NEW VESSEL (opens with n)", []helpGroup{
		{"FORM CONTROLS", [][2]string{
			{"steps", "1 the vessel, 2 where it starts; Custom… builds the stack in between"},
			{"↑ / ↓", "move (also k / j, the mouse wheel on step 1); where it starts: tab / shift+tab too"},
			{"enter", "next step; where it starts: spawn the vessel from any row"},
			{"esc", "back one step, every pick kept; vessel step: leave without spawning"},
			{"F1", "help from anywhere on this form; esc or F1 brings you back as you left it"},
		}},
		{"VESSEL SELECTION", [][2]string{
			{"/", "type to find a vessel by name; ↑ / ↓ walk the matches, enter goes on, esc clears"},
			{"f", "show every system's vessels / only this system's"},
		}},
		{"CUSTOM STACK", [][2]string{
			{"a / x / d", "add the picked part / remove the top stage / cycle the dock seam; ← / → pick the part"},
		}},
		{"START CONDITIONS", [][2]string{
			{"← / →", "change the row; Altitude and Inclination: step to the next stop"},
			{"← / → (the Moon)", "one step past the ceiling: frozen ellipse (1,748 x 17,409 km, 57°, 30 h); spawns slot a fifth of a lap apart"},
			{"0-9 / backspace", "Altitude, Inclination, drone ship: a digit opens the number box; type / erase"},
			{"enter (box open)", "keep the typed number"},
			{"esc (box open)", "put the old number back"},
		}},
		{"RECOVERY (pad spawn)", [][2]string{
			{"RECOVER", "a row for each stage that can land: where it flies home; ← / → LZ (if in range), drone ship or none"},
			{"RECOVER drone ship", "type its km downrange along the launch heading; a stage with a place set cuts off at its landing reserve"},
			{"RECOVER ship auto", "km by payload and heading: the ship stays under the fall until the cutoff; type a km; side boosters: 250 km"},
			{"RECOVER heavy", "Falcon Heavy: boosters set to recover, core holds 60% (auto) until BECO; moving the core throttle ends it"},
		}},
	}},
	{"VEHICLE ASSEMBLY (VAB)", []helpGroup{
		{"PART SELECTION", [][2]string{
			{"esc → b", "open the VAB from the pause menu (Build a vessel)"},
			{"tab", "other column (palette / vehicle), the only column switch"},
			{"↑ / ↓", "move cursor in the active column (the wheel does too, here and in the design list)"},
			{"pgup / pgdn", "jump section: previous / next tier or kind (palette) or stage (vehicle)"},
			{"/", "find a part by name; esc clears, enter keeps the filter"},
		}},
		{"BUILD", [][2]string{
			{"← / →", "change part: swap the selected row's part within its kind (engine leads chemistry)"},
			{"a", "add a part or subassembly above the cursor's stage; a component joins the stage"},
			{"n / x", "new empty stage on top / remove one of the component group, or the stage, under the cursor"},
			{"+ / -", "count: raise / lower the count of the component group under the cursor"},
			{"[ / ]", "move the cursor's stage down / up in the stack"},
			{"y", "copy the stage under the cursor, marks included (not the booster mark)"},
			{"enter", "open part into pieces: a whole catalog part becomes its editable parts (no undo key)"},
			{"d", "payload from here up: this stage and above become a payload; [Y] deploys one, [U] undocks all"},
			{"c", "drops with stage below: both drop on one [space]"},
			{"b", "lights with stage above: on [b], as the vessel's boosters"},
			{"t", "Δv goal: set a Σ Δv target (a tank row then hints the count to reach it)"},
		}},
		{"DESIGN FILES", [][2]string{
			{"s / o", "save the design (name it) / open a design, a subassembly or a built-in vessel"},
			{"S", "save from here up as a subassembly (payload or stage)"},
			{"enter (name box)", "keep the typed name and save the design; another design's name asks first; esc cancels"},
			{"enter (Δv box)", "keep the typed Σ Δv goal; esc cancels"},
			{"enter (S card)", "keep the name and save the subassembly; ← / → payload or stage; a taken name asks first"},
			{"/ (design list)", "find: type part of a name; enter loads the highlighted row, esc clears"},
			{"enter (design list)", "load a design, subassembly or built-in vessel (unsaved edits: asks first); esc closes it"},
			{"x (design list)", "delete a design or subassembly (asks first); built-in vessels can't be deleted"},
			{"esc", "leave the VAB (unsaved edits: asks first)"},
		}},
	}},
	{"PAUSE MENU (esc from the map)", []helpGroup{
		{"MENU CONTROLS", [][2]string{
			{"esc", "fly again: the menu stops the clock (PAUSED); closing gives the clock back as it was"},
			{"↑ / ↓", "pick a row (it is highlighted); enter opens it"},
			{"e s l n M O b t h", "beside each row: main menu, save, load, new vessel, missions, multiplayer, build, settings, help"},
			{"e (Main menu)", "autosave, then the start menu; not there for an SSH guest or while hosting"},
			{"q", "quit: the same card as [ctrl+c] (menu only; in flight q is radial+)"},
		}},
		{"SETTINGS", [][2]string{
			{"↑ / ↓ (Settings)", "pick a row (also j / k); tab / shift+tab change section; ↑ past the first, then ← / → change section"},
			{"← / → (Settings)", "step the value both ways; space or enter step forward or tick; the wheel scrolls; esc back"},
			{"Keyboard section", "QWERTY / QWERTZ (moves letters only)"},
		}},
		{"START MENU", [][2]string{
			{"start menu", "what a solo game opens on: ↑ / ↓ and enter, or the letter beside a row (c n l O b t h q)"},
			{"Continue", "the newest autosave that loads, or the flight Main menu left"},
		}},
	}},
	{"SAVES (menu → Save your game / Load a game)", []helpGroup{
		{"", [][2]string{
			{"↑ / ↓", "move the save cursor (the wheel does too)"},
			{"/", "find by name or vessel; ↑ / ↓ and enter work on the matches, esc clears"},
			{"enter", "loading: load (asks first); saving: new save / overwrite (asks first)"},
			{"enter (name box)", "keep the typed name and save; a taken name asks first; esc cancels"},
			{"d", "delete the highlighted save (asks first)"},
			{"a card", "cards open with cancel selected: ↑ / ↓ and enter pick a row, y the first, n or esc cancels"},
			{"r", "rename a named save, to a name no other save has (not quicksave or autosaves)"},
			{"esc", "clear a find, else back to the menu"},
		}},
	}},
	{"MISSIONS (opens with M)", []helpGroup{
		{"", [][2]string{
			{"↑ / ↓", "read another mission's steps (the wheel does too); the active mission stays as it is"},
			{"pgup / pgdn", "scroll the steps on a short screen"},
			{"1", "turn Flight School on / off"},
			{"2", "turn the Challenge ladder on / off"},
		}},
	}},
	{"MULTIPLAYER (opens with O)", []helpGroup{
		{"PLAYERS", [][2]string{
			{"↑ / ↓", "move through the players, then the invites (the wheel does too); tab jumps between them"},
			{"enter", "not in a session: start hosting ([h] does too)"},
			{"~", "chat (flight view): type, then enter broadcasts; @handle DMs, tab completes; esc bails"},
			{"t", "target their ghost vessel; 2+ vessels opens a picker (esc backs out)"},
			{"v", "spectate: fit and camera-follow their ghost's orbit ([f] to return)"},
			{"s", "sync-warp forward to a player ahead of you (forward only)"},
			{"w", "rendezvous warp: ask to rendezvous with them"},
			{"RANGE column", "live distance to them; warps lock inside 35 km with relative speed (rel:) under 100 m/s"},
			{"J", "hand a shared stack to the guest; a guest takes the stick back when the pilot has gone"},
		}},
		{"HOSTING AND ADMIN", [][2]string{
			{"h", "start / stop hosting: accept ssh guests (stop asks first and drops every guest)"},
			{"d", "host and admins: disconnect the selected player (asks first)"},
			{"i / r / x", "host and admins: mint invite / revoke code / kick player (x asks first)"},
			{"enter (invite box)", "keep the typed handle and mint the invite; esc cancels"},
			{"kick", "the player needs a new invite; vessels stay unless you pick kick and delete vessels"},
			{"asks first", "d disconnect, x kick, F4 restart server, h stop hosting: their own amber key line"},
			{"p", "host only: promote the selected player to admin / demote them"},
			{"F4", "host and admins: restart the server (asks first)"},
		}},
	}},
	{"MOUSE", []helpGroup{
		{"", [][2]string{
			{"click body", "move the body cursor to it and name it (as [h] / [l]); the camera stays"},
			{"click vessel", "your vessel: focus it; another vessel: name it (as [j])"},
			{"click node", "a Δ marker: open the planner on that burn; the ENGINE box: open the planner"},
			{"click line", "another's line: name whose orbit it is (as [j]); your own line: open the planner there"},
			{"click empty", "open the planner at the projected orbit point"},
			{"click a box", "the ENGINE box opens the planner; other boxes do nothing"},
			{"wheel", "lists, the target menu and surface marks card: move or scroll; not on the pause menu"},
			{"[»Burn]", "auto-warp to the next burn on / off (same as [;]); [■Burn] while running"},
			{"» after Ap / Pe", "NAVIGATION: warp to 30 s before that apsis; ■ while running, click to cancel (key: [:])"},
		}},
	}},
}

// firstFlight is the "Your first flight" page (grill G1 Q2, #494): the
// flight the game starts you in (the orbit start) first, then the pad, in
// Flight School's own order, each line naming the moment it applies. The
// left column is a key so it is Display-translated to the active layout
// like every other row. Authored outside helpSections on purpose: it
// restates keys already covered there, so the keymap coverage test has
// nothing to learn from it.
var firstFlight = []helpSection{
	{"ORBIT START (you begin in a 500 km orbit around Earth)", []helpGroup{
		{"", [][2]string{
			{"v", "to change your view of the map, cycle the camera"},
			{"t", "twice to target the Moon ([T] clears it)"},
			{"p h", "with the Moon targeted, plant a transfer: burn markers appear (three from this start)"},
			{";", "once a burn is planted, warp to 30 s before it; the burn fires itself"},
			{"space", "when a burn shows STALLED on an empty stage, drop the stage"},
			{"f", "during the trip, move the camera from body to body; - zooms out"},
			{"b", "with no burn planted: light and cut by hand, PROPELLANT's Δv counts down; Flight School clears above 700 km"},
		}},
	}},
	{"PAD START (a Saturn V on the launchpad)", []helpGroup{
		{"", [][2]string{
			{"n", "open New vessel: pick Saturn V, enter, set Start to launchpad"},
			{"z", "on the pad, throttle to full"},
			{"b", "light the engine and lift off ([space] only drops stages)"},
			{"W / →", "above 10 km, W holds your motion over the ground; tip east with → or it keeps climbing straight up"},
			{"space", "when the first stage runs dry, drop it and keep flying"},
			{"p c", "at ● ORBIT READY, plant the circularizing burn; it fires itself"},
			{"p l", "or on the pad: p, l, an altitude, enter, enter, and the autopilot flies it to orbit"},
		}},
	}},
}

const firstFlightTitle = "Your first flight"
const firstFlightWhen = "you are new and want one flight, start to finish"
const firstFlightEnd = "F1 → MANUAL FLIGHT for the rest"

// helpWhen is each section's "when you would open this" clause, shown on
// the index. Keyed by helpSections header; a test pins that every section
// has one.
var helpWhen = map[string]string{
	"GENERAL":            "you want to close this, quit, or quicksave",
	"PAUSE MENU":         "you pressed esc on the map, or are on the start menu: save, load, settings, quit",
	"CAMERA AND VIEW":    "the map is too crowded, too far, or from the wrong angle",
	"TIME AND WARP":      "you are waiting on a burn or an orbit",
	"MANUAL FLIGHT":      "you are flying by hand: throttle, engine, attitude, powered descent",
	"NAVIGATION":         "you want info on a body, a target, or your mission progress",
	"MANEUVER PLANNING":  "you are planning a transfer, a circularization, a deorbit or a node",
	"RENDEZVOUS PLANNER": "you are closing on another vessel and the Rendezvous Planner opened",
	"COMSAT SPACING":     "you pressed p o on a comsat carrier and the spacing list opened",
	"VESSEL":             "you are spawning, switching, staging, undocking, or flying the ascent autopilot",
	"DOCKING":            "you are closing on a port: who has one, the gate, the magnet, the bump",
	"NEW VESSEL":         "you pressed n and are choosing a vessel, a place to start and an altitude",
	"VEHICLE ASSEMBLY":   "you are building your own rocket",
	"MISSIONS":           "you want Flight School or the Challenge ladder on or off",
	"SAVES":              "you are saving, loading, renaming or deleting a save",
	"MULTIPLAYER":        "you are flying with friends: chat, ghosts, sync, hosting",
	"MOUSE":              "you would rather click than type",
	"MAP MARKERS":        "a symbol on the map means nothing to you",
	"READOUT GLOSSARY":   "a code on the HUD (fpa, TCA, e:, τ ...) means nothing to you",
}

// helpIndexTitle is a section header without its parenthetical scope note,
// which the when-clause carries instead.
func helpIndexTitle(header string) string {
	if i := strings.Index(header, " ("); i >= 0 {
		return header[:i]
	}
	return header
}

func helpWhenFor(header string) string { return helpWhen[helpIndexTitle(header)] }

// helpPageCount is the index length: the first-flight page plus every
// section.
func helpPageCount() int { return len(helpSections) + 1 }

// pageTitle names page n (0 = first flight, k = helpSections[k-1]).
func pageTitle(n int) string {
	if n == 0 {
		return firstFlightTitle
	}
	return helpIndexTitle(helpSections[n-1].header)
}

// helpKeyColumn is the key token's column; descriptions wrap beside it.
const helpKeyColumn = 22

// helpIndent is how far entries sit in under a group heading; it comes out of
// the key column, so the text column does not move.
const helpIndent = 2

// renderRows lays rows out textW cells wide: a long description wraps under
// its own text, so nothing is cut.
func (h *Help) renderRows(layout keylayout.Layout, rows [][2]string, textW int, indent ...int) []string {
	in := 0
	if len(indent) > 0 {
		in = indent[0]
	}
	var lines []string
	for _, r := range rows {
		token := keylayout.DisplayToken(layout, r[0])
		lead := strings.Repeat(" ", in) + h.theme.Primary.Render(token) + strings.Repeat(" ", maxInt(1, helpKeyColumn-in-lipgloss.Width(token)))
		marked := h.found && r == h.mark
		for i, part := range wrapText(r[1], textW-helpKeyColumn) {
			if i == 0 && marked {
				// The opened result: ▸ and one primary run, as a list's cursor row.
				gap := strings.Repeat(" ", maxInt(1, helpKeyColumn-helpIndent-lipgloss.Width(token)))
				lines = append(lines, h.theme.Primary.Render("▸ "+token+gap+part))
				continue
			}
			if i > 0 {
				lead = strings.Repeat(" ", helpKeyColumn)
			}
			lines = append(lines, lead+part)
		}
	}
	return lines
}

// sectionLines draws the header (when given) and each group: blank line
// between groups, heading over its entries, entries indented under it.
func (h *Help) sectionLines(layout keylayout.Layout, header string, s helpSection, textW int) []string {
	var lines []string
	if header != "" {
		lines = append(lines, header)
	}
	for i, g := range s.groups {
		if i > 0 {
			lines = append(lines, "")
		}
		if g.title == "" {
			lines = append(lines, h.renderRows(layout, g.rows, textW)...)
			continue
		}
		lines = append(lines, h.theme.Title.Render(g.title))
		lines = append(lines, h.renderRows(layout, g.rows, textW, helpIndent)...)
	}
	return lines
}

// bodyLines is the current page's content, one terminal row per element. Key
// tokens (the left column) are Display-translated to the active layout so a
// QWERTZ player's keycaps match the overlay (ADR 0022); descriptions are left
// untouched so prose like "zoom in" keeps its letters.
func (h *Help) bodyLines(layout keylayout.Layout, textW int) []string {
	if h.page == 0 {
		var lines []string
		for i, s := range firstFlight {
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, h.sectionLines(layout, h.theme.Primary.Render(s.header), s, textW)...)
		}
		lines = append(lines, "")
		for _, l := range wrapText(firstFlightEnd, textW) {
			lines = append(lines, h.theme.Footer.Render(l))
		}
		return lines
	}
	sec := helpSections[h.page-1]
	// The title already names the page (review #555 L4); the first row keeps
	// only a header's parenthetical scope note.
	note := sec.header[len(helpIndexTitle(sec.header)):]
	if note != "" {
		note = h.theme.Dim.Render(note[1:])
	}
	return h.sectionLines(layout, note, sec, textW)
}

// indexRows is the index: a numbered row per page with its when-clause.
// Digits 1-9 jump straight to a page; every row is also reachable with
// up/down + enter (there are more pages than digit keys).
func (h *Help) indexRows() []listRow {
	var rows []listRow
	for n := 0; n < helpPageCount(); n++ {
		when := firstFlightWhen
		if n > 0 {
			when = helpWhenFor(helpSections[n-1].header)
		}
		title := pageTitle(n)
		num := strconv.Itoa(n + 1)
		rows = append(rows, listRow{text: num + strings.Repeat(" ", 3-len(num)) + title +
			strings.Repeat(" ", maxInt(1, 22-lipgloss.Width(title))) + when})
	}
	return rows
}

// Render draws the index or the current page as an open page (ADR 0082),
// width x height being the whole screen.
func (h *Help) Render(width, height int, layout keylayout.Layout) string {
	h.layout = layout
	if h.find.on {
		return h.renderFind(width, height)
	}
	bodyH := pageBodyHeight(height)
	count := strconv.Itoa(helpPageCount())
	if h.page == helpIndexPage {
		return openPage(h.theme, width, height, h.Head, h.theme.Title.Render("Help"), count+" pages",
			renderList(h.theme, h.indexRows(), h.cursor, bodyH),
			[]keyHint{{"↑/↓", "move"}, {"enter", "open"}, {"1-9", "jump"}, {"/", "find"}, {"esc", "close"}})
	}
	textW := width - 2*pageMargin
	lines := h.bodyLines(layout, textW)
	scrolls := len(lines) > bodyH
	viewH := bodyH
	if scrolls {
		viewH = maxInt(1, bodyH-1) // the last row says there is more
	}
	h.vp.SetWidth(textW)
	h.vp.SetHeight(viewH)
	h.vp.SetContentLines(lines)
	h.scrollToPending(layout, lines, textW)

	var body []string
	for _, l := range strings.Split(h.vp.View(), "\n") {
		body = append(body, strings.TrimRight(l, " "))
	}
	if scrolls {
		marker := "▲▼ more"
		switch {
		case h.vp.AtTop():
			marker = "▼ more"
		case h.vp.AtBottom():
			marker = "▲ more"
		}
		body = append(body, h.theme.Primary.Render(marker))
	}
	fact := fmt.Sprintf("Help · page %d of %s · rows %d to %d of %d",
		h.page+1, count, h.vp.YOffset()+1, minInt(h.vp.YOffset()+viewH, len(lines)), len(lines))
	return openPage(h.theme, width, height, h.Head, h.theme.Title.Render(pageTitle(h.page)), fact, body, h.pageKeys(scrolls))
}

// pageKeys is a page's key line.
func (h *Help) pageKeys(scrolls bool) []keyHint {
	var keys []keyHint
	if scrolls {
		keys = []keyHint{{"↑/↓", "scroll"}, {"PgUp/PgDn", "page"}}
	}
	keys = append(keys, keyHint{"/", "find"})
	if h.found {
		back := "close"
		if h.under.direct {
			back = "back to where you were"
		}
		return append(keys, keyHint{"esc", "results"}, keyHint{"F1", back})
	}
	if h.direct {
		return append(keys, keyHint{"esc / F1", "back to where you were"})
	}
	return append(keys, keyHint{"esc", "index"}, keyHint{"F1", "close"})
}

// OpenPage jumps to page n (0 = first flight, k = helpSections[k-1]); out
// of range is ignored.
func (h *Help) OpenPage(n int) {
	if n < 0 || n >= helpPageCount() {
		return
	}
	h.page, h.cursor = n, n
	h.find, h.found = findLine{}, false
	h.vp.GotoTop()
}

// OpenFor opens the page titled title (as pageTitle spells it) in direct
// mode, so esc and F1 both leave help. An unknown title opens the index.
func (h *Help) OpenFor(title string) {
	h.ResetScroll()
	for n := 0; n < helpPageCount(); n++ {
		if pageTitle(n) == title {
			h.OpenPage(n)
			h.direct = true
			return
		}
	}
}

// Back returns from a page to the index and reports true; on the index it
// reports false so the caller closes the overlay.
func (h *Help) Back() bool {
	if h.find.on {
		h.clearFind()
		return true
	}
	if h.found {
		h.found, h.find.on = false, true
		return true
	}
	if h.page == helpIndexPage || h.direct {
		return false
	}
	h.page = helpIndexPage
	h.vp.GotoTop()
	return true
}

// HandleKey scrolls the body, jumps pages and moves the index cursor.
// Called by the app while the help screen is active; F1/esc closing is
// handled by the app (via Back), not here.
func (h *Help) HandleKey(msg tea.KeyPressMsg) {
	if h.find.on {
		h.findKey(msg)
		return
	}
	k := msg.String()
	if k == "/" {
		h.startFind()
		return
	}
	if len(k) == 1 && k[0] >= '1' && k[0] <= '9' {
		h.OpenPage(int(k[0] - '1'))
		// Review #629 L4: a jump leaves the form's own page, so esc no
		// longer means "back to the form"; it steps to the index.
		h.direct = false
		return
	}
	if h.page == helpIndexPage {
		switch k {
		case "up", "k":
			h.cursor = maxInt(0, h.cursor-1)
		case "down", "j":
			h.cursor = minInt(helpPageCount()-1, h.cursor+1)
		case "home", "g":
			h.cursor = 0
		case "end", "G":
			h.cursor = helpPageCount() - 1
		case "enter":
			h.OpenPage(h.cursor)
		}
		return
	}
	switch k {
	case "up", "k":
		h.ScrollBy(-1)
	case "down", "j":
		h.ScrollBy(1)
	case "pgup", "b":
		h.Page(-1)
	case "pgdown", KeySpace:
		h.Page(1)
	case "home", "g":
		h.vp.GotoTop()
	case "end", "G":
		h.vp.GotoBottom()
	}
}

// Wheel moves the index cursor one row, or scrolls a page three.
func (h *Help) Wheel(delta int) {
	if h.find.on {
		h.hit = maxInt(0, minInt(h.hit+delta, len(h.hits())-1))
		return
	}
	if h.page == helpIndexPage {
		h.cursor = maxInt(0, minInt(h.cursor+delta, helpPageCount()-1))
		return
	}
	h.ScrollBy(3 * delta)
}

// ScrollBy moves the window by n rows (clamped). ResetScroll returns to
// the index, called when the overlay opens.
func (h *Help) ScrollBy(n int) {
	if n < 0 {
		h.vp.ScrollUp(-n)
	} else {
		h.vp.ScrollDown(n)
	}
}

func (h *Help) ResetScroll() {
	h.page, h.cursor, h.direct = helpIndexPage, 0, false
	h.find, h.found, h.jump, h.restore = findLine{}, false, false, nil
	h.vp.GotoTop()
}

// Page moves a near-full viewport in dir (±1), overlapping one row.
func (h *Help) Page(dir int) { h.ScrollBy(dir * maxInt(1, h.vp.Height()-1)) }

// clipLine truncates a (possibly ANSI-styled) line to width display
// cells, appending an ellipsis only when it actually cuts.
func clipLine(s string, width int) string {
	if width <= 0 {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
