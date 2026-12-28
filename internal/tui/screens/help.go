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
}

func NewHelp(th Theme) *Help { return &Help{theme: th, page: helpIndexPage, vp: viewport.New()} }

// helpIndexPage is the page value of the index itself.
const helpIndexPage = -1

type helpSection struct {
	header string
	rows   [][2]string
}

// helpSections groups every binding into logical sections (player-facing,
// so no internal version tags). Long descriptions wrap under their own text.
//
// Section ORDER (grilled 2026-09-04, #425): GENERAL, PAUSE MENU,
// CAMERA & VIEW, TIME & WARP, MANUAL FLIGHT, NAVIGATION, PLAN BURNS,
// RENDEZVOUS PLANNER, COMSAT SPACING, VESSEL, VEHICLE ASSEMBLY (VAB), SAVES, MULTIPLAYER,
// MOUSE, READOUT GLOSSARY: puts "how do I fly" (camera, warp, manual
// flight) right after GENERAL / PAUSE MENU instead of six PgDn presses
// down behind SAVES and the 13-row MULTIPLAYER section (issue #425
// evidence). READOUT GLOSSARY sits last: a lookup appendix for the codes
// on the HUD, not a "how do I fly" section (ADR 0049 stage A3a).
var helpSections = []helpSection{
	{"GENERAL", [][2]string{
		{"F1 / ?", "help, opened on the page for the screen you are on; F1 or esc puts you back exactly where you were"},
		{"F1 (in a box)", "inside a name or number box only F1 opens help (? is a typed character there); what you typed is kept"},
		{"enter (any screen)", "does the highlighted or typed thing (each page says what); on the map nothing, except while [j] inspects"},
		{"esc", "back to the screen that opened you: a screen opened from the pause menu returns to the menu (from the start menu, to the start menu), one opened by a key returns to the map (esc on the map opens the pause menu)"},
		{"F5 / F9", "quicksave / quickload (F9 asks first: a card, enter picks the highlighted row)"},
		{"ctrl+c", "quit: Save before quitting? y saves and quits, n asks Are you sure? (y quits without saving, n goes back to the first card), esc goes back to where you were"},
		{"a card", "a question over the dimmed map: ↑ / ↓ move the ▸, enter picks that row, y picks the first row, n or esc is the way out; an action row asks once more on the same card before it acts, and there y says yes and n or esc says no; the way out acts at once; the two quit cards act at once on every row"},
	}},
	// `q` quits only inside the pause menu; in flight it is radial+
	// (Keymap.AttitudeRadialOut), so it gets a menu-scoped section of its
	// own rather than a line in GENERAL (#423).
	{"PAUSE MENU (esc from the map)", [][2]string{
		{"esc", "fly again: the menu stops the clock while it is open (the flight bar reads PAUSED) and closing it gives the clock back as it was; esc again from a screen the menu opened returns here"},
		{"↑ / ↓", "pick a row (it is highlighted); [enter] opens it"},
		{"e s l n M O b t h", "beside each row: main menu, save, load, new vessel, missions, multiplayer, build (VAB), settings, help"},
		{"e (Main menu)", "autosaves the flight, then the start menu; Continue returns to it; not there for an SSH guest or while hosting"},
		{"q", "quit: the same two cards as ctrl+c (menu only; in flight q is radial+); esc on either returns here"},
		{"in Settings", "sections Display, Chips, Gameplay, Saves, Keyboard: tab / shift+tab change section, ↑ / ↓ (j / k) pick a row; ↑ from the first row reaches the section names, then ← / → change section"},
		{"Settings: change", "← / → step the value both ways; space or enter step it forward or tick the box; the wheel scrolls; esc back"},
		{"Keyboard section", "QWERTY / QWERTZ (moves letters only)"},
		{"start menu", "what a solo game opens on: ↑ / ↓ and enter choose, or the letter beside a row (c n l O b t h q); nothing autosaves until a flight begins"},
		{"Continue", "the newest autosave that loads, or the flight Main menu left; hosting from here begins it first"},
	}},
	{"CAMERA & VIEW", [][2]string{
		{"f / F", "cycle camera focus forward / back (system → bodies → vessels; exits spectate)"},
		{"g", "snap a pan back onto what you're following (keeps focus and zoom); in the launch view (V): back to automatic zoom"},
		{"alt+s", "reset camera to the whole system"},
		{"+ / -", "zoom in / out, kept in a save (close on a vessel, its arrow becomes its hull); chase view: camera closer / farther, and the view narrows (67° to 25°)"},
		{"v", "cycle view (Follow / Tilted / Top / Right / Bottom / Left / Orbit-flat), projections only; Follow centres your vessel and looks down at it from 35° above its orbit (straight down once landed), your orbit running left to right at the same angle all the way round (landed: north up, east right), riding round the body with your vessel, so the ground streams beneath it, a loaded game opens in the view it was saved in, and a brand-new game on the Right view; two rows above \"view:\" read which way north points (N ↑ up, N ⊙ toward you, N ⊗ away; a degree figure, N ↑ 42°, is how far north tilts toward or away from you, 0° flat on the screen) and how open your orbit ring looks (plane ◠ 67° open: 0° ─ is a flat line, 90° ○ a full circle)"},
		{"V", "launch / surface view: chase-cam on your active vessel; draws the targeted flag ⚑ (press again to return)"},
		{"o", "proximity view: side picture, scope top-right; port line, misalign, lateral; their hull dotted = out of your plane"},
		{"F4", "chase view: behind and above your vessel, looking where it is going (press again to go back)"},
		{"o (on ground)", "flag/landed vessel: landing view + sky, stop ⊙, LANDING chip, OVERHEAD inset; twr:, cross: / lat vel: crossrange"},
		{"shift+← / shift+→", "pan the view left / right (displaces the tracked center; [g] or any refocus clears it)"},
		{"shift+↑ / shift+↓", "pan the view up / down (plain arrows are the flight trims, see MANUAL FLIGHT)"},
		{"> / <", "tilt the view up / down in 5° steps (follow view: the camera above or below your orbit, 90° to -90°, from 35°; chase view: above or below your vessel, from 14°; tilted view: the 3D tilt); moves the camera, never the vessel"},
		{"{ / }", "turn the view left / right in 5° steps, wraps 360° (follow and tilted views; each keeps its own angle); chase view: swing round your vessel"},
		{"F3", "surface marks: show or hide landed vessels [v], flags [f], wrecks [w], ships [s], points [o], partners' marks [p], coverage now [c] on the map (space flips the row, [c] cycles now, over a lap, off; [t] still lists them all)"},
		{"F2", "declutter: hide the instrument boxes, navball, Centerline scope, OVERHEAD inset (ENGINE, PROPELLANT stay while lit)"},
		{"F6", "ground in the solid looks: clouds and relief, relief only, clouds only, neither. Your own choice, saved. Earth's close-up pattern stays"},
		{"F8", "look: dots, solid coarse, solid fine. Planets, hulls, navball draw as squares, two colours a cell. Your own orbit is solid, every other line stays dots. Your own choice, saved; a new player starts on solid fine where the terminal is known to draw it, else dots"},
		{"F7", "coverage tint on the body your COVERAGE notice is about, else the body you are at if relays and no ground station cover it: now (green where the ground is linked this instant), over a lap (three shades), off; the same steps as [F3] c, saved"},
		{"F8 (boxes)", "boxes on screen: your terminal cannot draw the squares. Press F8 again, or use Cascadia Mono, Iosevka, JuliaMono"},
	}},
	{"TIME & WARP", [][2]string{
		{".", "warp up (1× … 100000×; inert during a rendezvous coast; held to 10× within 50 m of another vessel)"},
		{",", "warp down (inert during a rendezvous coast; [/] cancels)"},
		{"G", "auto-warp to 30 s before the next burn (on the pad: the launch window, and sets the heading it wants; inside the last 30 s it only turns the heading; on a descent with no burn planted: the brake cue, the ENGINE row's 'brake at'), then 1× (inert during a rendezvous coast; it chases burns, not a raise)"},
		{"alt+g", "warp to 30 s before the nearer apsis (Ap / Pe), then 1×; again: the other apsis; a third time: off"},
		{"y", "join a pending rendezvous warp: you fly copilot, they set the pair's warp"},
		{". / ,", "as rendezvous copilot: release toward following / brake the pair down"},
		{"/", "cancel warp: drop to 1× (also cancels auto-warp / rendezvous warp)"},
		{"warp caps", "10× burning or within 50 m of a vessel; 1000× in an atmosphere; 1× while the dock magnet pulls; a raise never caps"},
		{"ground", "coasting into the ground (periapsis below the surface): warp glides down, 1× for the last 30 s"},
		{"0", "pause / resume"},
	}},
	{"MANUAL FLIGHT", [][2]string{
		{"c", "throttle target: all / core / boosters; the throttle keys move the selected one (one throttle: no-op)"},
		{"z / x", "selected throttle full / cut"},
		{"Z / X", "selected throttle +10% / -10%"},
		{"alt+z / alt+x", "selected throttle +1% / -1% (fine, like the alt+arrow nose trims; alt+Z / alt+X work too)"},
		{"w / s", "attitude prograde / retrograde (rcs: pulse-fire); PORT: up / down across the port"},
		{"a / d", "attitude normal+ / normal- (rcs: pulse-fire); PORT: left / right across the port"},
		{"q / e", "attitude radial+ / radial- (rcs: pulse-fire); PORT: in / out along the port (main engine: q holds Port+)"},
		{"W / S", "attitude surface prograde / retrograde (locks to ground)"},
		{"A", "attitude inertial: hold the nose where it points; arrows then turn it 5° (alt 1°), trims stay 0"},
		{"← / →", "pitch trim 5° back from / toward your heading (hold to ramp); in PORT 1° left / right across the port face"},
		{"↑ / ↓", "heading trim 5° left / right (pad: from due east; flight: from the nose); in PORT 1° up / down across the port face"},
		{"alt+← / alt+→", "pitch trim 1° back from / toward your heading (fine: alt makes any trim fine); in PORT 0.25°"},
		{"alt+b / alt+f", "the same fine pitch trim: Terminal.app and Ghostty send Option+← / → as these"},
		{"alt+↑ / alt+↓", "heading trim 1° left / right (fine); name the pad window's exact heading; in PORT 0.25°"},
		{"alt", "the Alt key on Windows and Linux (WezTerm and most terminals send it as-is); Option on a Mac, see below"},
		{"alt on a Mac", "Ghostty works as-is; Terminal.app: Profiles > Keyboard > Use Option as Meta key; iTerm2: Left Option = Esc+"},
		{"planted burn", "ignores the pitch and heading trims: it flies its node's direction; manual burns and pulses keep them"},
		{"|", "reset pitch trim and heading trim to 0 (in PORT, the port-face trims; Site+ auto: the aim)"},
		{"b", "engage / cut the manual burn (main engine); lit, it cuts every liquid engine, never a lit solid"},
		{"r", "engine: main / rcs; a Dragon also has superdraco (landing burn, N uses it either way)"},
		{"p", "rcs pulse step: 0.1 / 0.01 / 0.001 m/s (fine trim)"},
		{"k", "SAS model: slew / instant"},
		{";", "NavMode cycle: Surface → Orbit → Target → Port → Site (a frame with nothing to aim at is skipped)"},
		{"trim per mode", "each nav mode keeps its own trim and heading; SURF and ORBIT share one pair"},
		{"; (self-switch)", "Surface → Orbit climbing through the upper atmosphere (Earth 51 km); Orbit → Surface coming back down. ; overrides"},
		{"; (to a target)", "Target, Port and Site are chosen by hand only; they never switch themselves"},
		{"q (SITE)", "in SITE: guidance nose (Site+ brake), up in final; throttle stays yours; arrows trim; N flies it all"},
		{"e (SITE)", "in SITE: hold straight up (Site\u2212), no guidance; under N, e sinks"},
		{"e / q (Site+ auto)", "under N, approach and final: e sinks 1 m/s slower, q faster; z x Z X take the throttle"},
		{"q e w s a d (rcs)", "in SITE with RCS armed: pulse fwd / back, up / down, left / right; refused under N, free under q"},
		{"alt+e / alt+q", "under Site+ auto, approach and final: the same sink steps, 0.3 m/s a press"},
		{"arrows (Site+ auto)", "under N: ←/→ aim short/long, ↑/↓ left/right; 1 km, 250 m inside 50 km, 25 m inside 5 km; alt ≤10 m; | clears"},
	}},
	{"NAVIGATION", [][2]string{
		{"l", "move the body cursor next (info only, not [t] target)"},
		{"h", "move the body cursor previous"},
		{"tab", "switch star system"},
		{"i", "body info screen, opening on the body you are in the SOI of (there ←/→ step the body, [t] targets the shown body, then [H] / [P] plan to it; flight keys do nothing there or on the mission ladder)"},
		{"j", "inspect: step a name highlight through what's on the map"},
		{"enter", "inspect: make the highlighted thing your target (esc exits)"},
		{"M", "missions ladder (program / objective progress)"},
		{"O", "session roster (multiplayer: players, Δt, invites, sync-to)"},
	}},
	{"PLAN BURNS", [][2]string{
		{"m", "open the maneuver planner"},
		{"↑ / ↓", "planner: move through the fields, then the planned nodes and + new node; tab moves through the fields only"},
		{"pgup / pgdn", "planner: scroll the column when the screen is too short for it"},
		{"enter", "planner: on a planted node loads it for editing, on + new node starts a fresh one, anywhere else plants the burn"},
		{"ctrl+d", "planner: delete the node under the cursor, or the one you are editing"},
		{"ctrl+k", "planner: clear ALL planned nodes for the active vessel"},
		{"c", "planner: refuses (on the map it is the throttle target), clear all is ctrl+k"},
		{"H", "plant transfer to [t] target (plane-aware); refuses if a burn is planted (clear in [m]) or for another planet's moon"},
		{"I", "plant plane match ([t] target body / vessel / equatorial); also works inside the planner"},
		{"C", "circularize: on the climb (the launch view, or ● ORBIT READY) it plants the burn at the next high point at once; in orbit a small card picks the high point (prograde) or the low point (retrograde, works on a flyby too): ↑ / ↓ pick, enter plants, esc closes, a row that cannot be planted is dimmed with its reason (inside the air, below the ground, none (escape path), already round); the burn ends when the orbit is round at that altitude; C again replaces it; also works inside the planner"},
		{"N", "deorbit onto the targeted site: plant one retro burn that puts your 90% brake's stop point on the flag (the brake cue plans the same 90%, rsv 10%); and engage Site+ on [SITE] as auto (the clock stays yours); N again re-solves, or engages from here mid-descent; also works inside the planner; refused with the fact, e.g. deorbit: brake needs 66 km, orbit 50 km when the orbit is too low for your brake to reach the site, and an Apollo stack until it is transposed and the LM undocked, e.g. transpose first (D), or a lander on a stage that cannot land, e.g. drop the Boost first (space); at a site with several LZs it takes the lowest free LZ and holds it until touchdown, a retarget or Site+ off, and with none free it is refused, e.g. Flag-1: no free LZ; off orbit, on a stage that lands on one engine (a dropped booster on its arc), N plans a boostback instead (boostback onto LZ-1 → 1343 m/s in 12s, stop 12 m short, entry 670 m/s): one horizontal burn that puts the fall on the LZ, then an entry burn on three engines of nine on the way down when the fall needs one, then the one-burn landing; refused with the fact, e.g. needs 3742 m/s, stage has 2934 m/s when the stage is short of Δv, no boostback lands on the site, or landing burn lights 11.8 km up"},
		{"B", "plant the deorbit burn only: the same one retro node and footer line as N (and the same refusals; each refused press also writes a deorbit refused: row to the recording) onto the targeted site, with nothing engaged; your hold, the navball and the throttle stay as they are, and the burn fires itself; off orbit it plants the boostback and its entry burn"},
		{"K", "close on target vessel: plant nudge, or open the Rendezvous Planner if too far in phase; also works inside the planner"},
		{"R", "refine plan (re-Lambert the arrival); also works inside the planner"},
		{"P", "porkchop plot to your TARGET planet; also works inside the planner"},
		{"o", "porkchop: transfer options (nRev / direction / branch)"},
		{"n / r / b", "porkchop options: cycle nRev / retrograde / short-vs-long"},
		{"click cell", "porkchop: select a (dep, tof) cell, enter plants it"},
	}},
	{"RENDEZVOUS PLANNER (map chip, opens from K)", [][2]string{
		{"← / →", "walk the Rendezvous: their orbit / your orbit / the crossing"},
		{"↑ / ↓", "walk the Lap Ladder"},
		{"enter", "plant the highlighted row's burn"},
		{"K", "re-solve every row from now (once a row's burn time has passed)"},
		{"esc", "close without planting"},
	}},
	{"COMSAT SPACING (map list, opens from alt+l)", [][2]string{
		{"↑ / ↓", "laps to the next slot: more laps cost less Δv and take longer"},
		{"← / →", "satellites in the ring"},
		{"enter", "plant both burns: the first raises the period so you slip back one slot, the second brings it back. Then Y releases the next comsat"},
		{"esc", "close without planting"},
	}},
	{"VESSEL", [][2]string{
		{"n", "new vessel (spawn form): pick the vessel, then where it starts"},
		{"f", "spawn form: toggle scale-class system filter (show all ↔ filter to this system)"},
		{"[ / ]", "cycle active vessel"},
		{"1-9", "jump to vessel N (no-op when the slot is empty)"},
		{"U", "undock: pick a docked vessel, it leaves at 0.05 m/s with its dockees; S-IVB alone; friend's: you free theirs"},
		{"U (batch)", "a carrier with two or more payloads: asks, then releases them all in a fan, parting sideways at cm/s; refused within 10° of the velocity ([q] radial first)"},
		{"batch", "U releases a stack of payloads at once; it is one row in the target menu. About 30 vessels per player keeps the map quick"},
		{"U (cross-player)", "release your partner's vessel from a shared stack; theirs comes back even if they're offline"},
		{"L", "ascent from the pad or in flight: type an altitude; asks first, lifts off, stages, rounds off; again: stop"},
		{"↑ / ↓ (ascent)", "turn the plane it holds; ←/→ do nothing; a hold key, z x Z X or b takes the vessel back"},
		{"alt+l", "orbit altitude: type an altitude and an electric vessel raises or lowers its orbit by itself at any warp; asks first; again while it climbs: stop. On a released batch it spreads every satellite evenly round the orbit, each starting at its own time; on the carrier again: stop the spread. With an ordinary engine (a comsat carrier) it opens the COMSAT SPACING list instead"},
		{"u", "hand over cargo: while docked to a stack with a Cargo Hold, every cargo load aboard moves into it, one way; the flash states the mass"},
		{"alt+u", "re-arm docking: clear the local re-arm latch for the [t] target (or every latch naming the active vessel) so a just-undocked pair can dock again"},
		{"Y", "deploy the top carried payload (keep flying the carrier); asks first"},
		{"D", "transpose: SM → firing core, LM → releasable nose payload; asks first"},
		{"t / T", "target menu: vessels, sites here, partners, bodies, nearest first; t again takes the row / T clears; LC-13 at the Cape, Kern LZ, Tranquility Base and Sinus Medii are listed in every game, and TARGET names the LZ you hold, e.g. LC-13 LZ-2"},
		{"/ (target menu)", "find: type to narrow the list to names containing the text (capitals ignored), enter targets the highlighted row, esc clears, esc again closes; . and , still warp"},
		{"p (target menu)", "point: opens point: , type latitude then longitude in degrees, north and east positive (-89.5 0), enter makes a ⚐ point of yours, esc drops it; r renames and d deletes it. The Moon lists south pole, north pole and Von Kármán"},
		{"r / d (target menu)", "rename / delete a site you own"},
		{"+ / - (target menu)", "on a flag you own: + adds an LZ (nine at most), - takes the last one away unless a vessel stands on it or is flying to it; one LZ stays; not on a wreck, a partner's site or LC-13, Kern LZ, Tranquility Base, Sinus Medii"},
		{"←/→ (target menu)", "on a site with more than one LZ: choose which, auto then LZ-1 up; N, B and enter use it; a taken LZ can be chosen"},
		{"→/← (target menu)", "on a vessel with several ports: → shows its ports (open, or the vessel docked there), ← folds; enter on a port aims there, on the vessel at the nearest"},
		{"space", "decouple bottom stage, instantly, pad included (the STAGES box names it; bare chute capsule: arm the chute; a Dragon drops its trunk first, then the next press arms the chute; on an open chute: cut it, for good); refused while lit solid boosters burn; a booster stage drops as two vessels; never parts docked vessels (U does): there it does nothing, says nothing, and the box shows no [space]"},
		{"E", "end flight: clear a crashed vessel from the slate (asks first)"},
	}},
	{"DOCKING (port to port)", [][2]string{
		{"ports", "on the nose of crewed modules, tugs, keepers, relays, stations; HALO has four; not launchers, stages, comsats"},
		{"stack port", "a docked stack keeps its free ports; a loaded carrier has none; [t] picks one; the title counts +3 docked"},
		{"the gate", "ports within 0.5 m, 4° of facing, rel speed under 0.1 m/s (still in the picture = gap × orbit rate); all at once"},
		{"centerline", "scope: crosshair = your port, ring = theirs, circles apart = clear, theirs solid = beside you; ◌ = behind; 2-64 m"},
		{"chip rows", "misalign: angle between the axes; lateral: their port across your face (↑ ↓ ◂ ▸); hold: the attitude you hold"},
		{"magnet", "a five-second pull closes the last half metre once the gate holds; warp 1×, keys ignored; leaving the gate ends it"},
		{"bump", "hulls touching outside the gate bounce apart; re-approach under 0.10 m/s; warp capped at 10× within 50 m of a hull"},
		{";", "cycle to PORT once your target has a port; nothing turns; speed: then reads (port), relative to the target"},
		{"q / e (rcs)", "in PORT with RCS armed: push in / out along the port's axis; w / s up / down, a / d left / right"},
		{"q (main engine)", "in PORT: hold your nose on the port axis, the docking attitude (hold: Port+ (PORT) on the chip); e holds it away"},
		{"arrows (PORT)", "in PORT ↑ / ↓ / ← / → tip your nose 1° up / down / left / right across the port face (alt 0.25°); | clears"},
		{"navball (PORT)", "pitch / yaw: how far your nose is above or below, right or left of, parallel to their port axis"},
		{"p", "rcs pulse step: 0.1 / 0.01 / 0.001 m/s; the last metres want 0.01 or finer"},
		{"U", "undock: pick a docked vessel, it leaves at 0.05 m/s with its dockees; S-IVB alone; friend's: you free theirs"},
		{"alt+u", "re-arm docking: an undocked pair re-docks once its ports are 5 m apart or after ten minutes; [alt+u] clears it now"},
	}},
	{"SPAWN FORM (n)", [][2]string{
		{"steps", "1 the vessel, 2 where it starts; Custom… builds the stack in between"},
		{"↑ / ↓", "move (also k / j, the mouse wheel on step 1); tab / shift+tab too on where it starts"},
		{"/", "on the vessel step: type to find a vessel by name; ↑ / ↓ walk the matches, enter goes on, esc clears"},
		{"← / →", "where it starts: change the row; on Altitude and Inclination step to the next stop"},
		{"← / → at the Moon", "one step past the ceiling is the frozen ellipse (1,748 x 17,409 km, 57°, 30 h); spawns slot a fifth of a lap apart"},
		{"enter", "next step; on where it starts, spawn the vessel from any row"},
		{"0-9 / backspace", "on Altitude, Inclination or a drone ship: a digit opens the number box; type / erase (Inclination also takes one decimal point)"},
		{"enter (box open)", "keep the typed number"},
		{"esc (box open)", "put the old number back"},
		{"RECOVER", "pad spawn: a row for each droppable stage, where it flies home from the drop; ← / → LZ, drone ship or none"},
		{"RECOVER drone ship", "type its km downrange, along the launch heading; a stage with a place set cuts off at its landing reserve"},
		{"RECOVER ship auto", "km by payload and heading: the ship stays under the fall until the cutoff; type a km. Side boosters: 250 km"},
		{"RECOVER heavy", "Falcon Heavy: boosters set to recover, the core holds 60 % (auto) until BECO; moving the core throttle ends it"},
		{"esc", "back one step, every pick kept; on the vessel step, leave without spawning"},
		{"f", "vessel step: show every system's vessels / only this system's"},
		{"a / x / d", "stack step: add the picked part / remove the top stage / cycle the dock seam (nose payload); ← / → pick the part"},
		{"F1", "help from anywhere on this form; esc or F1 brings you back with the step, row and any typed number as you left them"},
	}},
	{"VEHICLE ASSEMBLY (VAB)", [][2]string{
		{"esc → b", "open the VAB from the pause menu (Build)"},
		{"tab", "other column (palette ↔ vehicle), the only column switch"},
		{"← / →", "change part: swap the selected vehicle row's part within its kind (engine leads chemistry)"},
		{"↑ / ↓", "move cursor in the active column (the wheel does too, here and in the design list)"},
		{"PgUp / PgDn", "jump section: next / previous tier or kind (palette) or stage (vehicle)"},
		{"/", "find: type part of a name, the palette narrows as you type; esc clears, enter keeps the filter"},
		{"a", "add a part or subassembly above the cursor's stage (a block keeps its marks); a component joins the stage"},
		{"n / x", "new empty stage on top / remove component group or stage under cursor"},
		{"+ / -", "count: raise / lower the count of the component group under the cursor"},
		{"[ / ]", "move the cursor's stage down / up in the stack"},
		{"y", "copy stage: duplicate the stage under the cursor, marks included (not the booster mark)"},
		{"enter", "open part into pieces: a whole catalog part becomes its editable parts (no undo key)"},
		{"d", "payload from here up: this stage and all above become a payload, released with [Y] (deploy one) or [U] (undock all)"},
		{"c", "drops with stage below: this stage drops together with the one below on one [space]"},
		{"b", "lights with stage above: this stage lights with the one above on [b] and is the vessel's boosters"},
		{"t", "Δv goal: set a Σ Δv target (a tank row then hints the count to reach it)"},
		{"s / o", "save the design (name it) / open a design, a subassembly or a built-in vessel"},
		{"S", "save from here up: this stage and all above, named, as a subassembly for the palette (payload or stage)"},
		{"enter (name box)", "keep the typed name and save the design; esc cancels"},
		{"enter (Δv box)", "keep the typed Σ Δv goal; esc cancels"},
		{"enter (S card)", "keep the typed name and save the subassembly; ←/→ flips payload or stage; a taken name asks first"},
		{"/ (design list)", "find: type part of a name; enter loads the highlighted row, esc clears"},
		{"enter (design list)", "load the highlighted design, subassembly or built-in vessel (a built-in opens unsaved); esc closes the list"},
		{"x (design list)", "delete a design or subassembly: a card asks twice, opening on keep it; built-in vessels can't be deleted"},
	}},
	{"MISSIONS (ladder screen, open with M)", [][2]string{
		{"↑ / ↓", "read another mission's steps (the wheel does too); the active mission stays as it is"},
		{"pgup / pgdn", "scroll the steps on a short screen"},
		{"1", "turn Flight School on / off"},
		{"2", "turn the Challenge ladder on / off"},
	}},
	{"SAVES (menu → Save / Load Game)", [][2]string{
		{"↑ / ↓", "move the save cursor (the wheel does too)"},
		{"/", "find by name or vessel as you type, capitals ignored; ↑ / ↓ and enter work on the matches, esc clears"},
		{"enter", "load-mode: load (a card asks first) · save-mode: new save / overwrite (a card asks first)"},
		{"enter (name box)", "keep the typed name and save; a taken name asks to overwrite; esc cancels"},
		{"d", "delete the highlighted save (a card asks first)"},
		{"a card", "opens on the way out: ↑ / ↓ + enter pick a row, y the first, n or esc the way out; an action row asks once more"},
		{"r", "rename a named save, to a name no other save has (quicksave / autosaves can't be renamed)"},
		{"esc", "clears a find, else back to the menu"},
	}},
	{"MULTIPLAYER (open with O)", [][2]string{
		{"↑ / ↓", "move through the players, then the invites (the wheel does too); tab jumps between them"},
		{"enter", "not in a session: start hosting (h does too)"},
		{"~", "chat (flight view): type + enter broadcasts; @handle DMs, tab completes; esc bails"},
		{"t", "target their ghost vessel; 2+ vessels opens a picker ([esc] backs out)"},
		{"v", "spectate: fit + camera-follow their ghost's orbit ([f] to return)"},
		{"s", "sync-warp forward to a player ahead of you (forward only)"},
		{"w", "rendezvous warp: agree to rendezvous with them; commits to an encounter when one's found, otherwise arms with no plan yet"},
		{"RANGE column", "live distance to them; warps lock inside 35 km at under 100 m/s closing"},
		{"h", "start / stop hosting: accept ssh guests (stop asks first and drops every guest cleanly)"},
		{"d", "host + admins: disconnect the selected player now; they reconnect at once with the same key (asks first)"},
		{"i / r / x", "host + admins: mint invite / revoke code / kick player (x asks first)"},
		{"enter (invite box)", "keep the typed handle and mint the invite; esc cancels"},
		{"x (what it does)", "kicked: dropped now, needs a new invite; vessels stay unless you pick kick and delete vessels (backed up first)"},
		{"asks first", "d disconnect, x kick, F4 restart server, h stop hosting: they have their own amber key line"},
		{"p", "host only: promote the selected player to admin / demote them"},
		{"F4", "host + admins: restart the server (warns everyone, drops them cleanly, they reconnect); asks first"},
		{"J", "hand a cross-player stack to the guest (refused if they aren't in the session); from the guest seat, take the stick back when the pilot has gone (map)"},
	}},
	{"MOUSE", [][2]string{
		{"click body", "focus that body"},
		{"click vessel", "focus that vessel"},
		{"click node", "open the planner for that node (canvas glyph or NODES row)"},
		{"click line", "inspect: name whose orbit that is (same highlight as [j])"},
		{"click empty", "open the planner at the projected orbit point"},
		{"click HUD", "open body info"},
		{"wheel", "every menu, the target card and the surface marks card: move the list or scroll the page"},
		{"[»Burn]", "toggle auto-warp to the next burn (same as G, inert during a rendezvous coast); [■Burn] while running, dimmed when none planned"},
		{"» after Ap / Pe", "NAVIGATION: warp to 30 s before that apsis, then 1× (the countdown clicks too); ■ while running, click to cancel (key: alt+g)"},
	}},
	// ADR 0049 (Readout Contract) decision 6: labels are one short word,
	// but five codes survive on the HUD (CA:, e:, τ, the AN/DN angle,
	// rcs; corrected by the ADR 0050 audit from an earlier "six" here),
	// so each gets a line here rather than being spelled out on every
	// chip. Order matches the ADR and CONTEXT.md's Readout Contract
	// entry.
	//
	// ADR 0051 slice 2b adds eight more entries, one per new symbol or
	// word the eight instrument boxes introduced: the Ap trend arrow
	// and the → "becomes" rule share one line (re-grill Q3), the node
	// row's ⚠ (re-grill Q4), plan/dir/speed (decisions 15/14/13d), the
	// (max N) full-throttle wording (decision 13b/C5), and ORBIT
	// READY's cue (decision 10, re-grill Q7: no floor number, by
	// rule).
	//
	// #478 adds two more and replaces one: `dir` retires (NAVIGATION's
	// dir: cell is gone, A3) in favour of `pro / retro`, the tag that
	// replaced it on incl:; `(ORBIT) / (SURF) / (TGT)` documents the one
	// spelling every frame uses everywhere it's named (hold:'s tag,
	// nav:, the navball [MODE] button); and `rcs` finally gets the line
	// the decision-6 comment above always meant it to have (it survived
	// the ADR 0049 rename table but was never actually added here).
	{"READOUT GLOSSARY", [][2]string{
		{"fpa", "flight path angle: velocity above / below the local horizontal"},
		{"Q", "dynamic pressure: aerodynamic stress on the airframe, in kPa"},
		{"TCA", "time of closest approach, in a rendezvous or flyby; > 4h: still closing when the 4 h search ends"},
		{"TWR", "thrust to weight ratio: engines' thrust over vessel weight"},
		{"Ap / Pe", "apoapsis / periapsis: height above the surface, like every altitude in the game"},
		{"Δv / Δincl", "delta-v / relative inclination to a target's orbital plane"},
		{"T- / T+", "countdown convention: T- counts down to an event, T+ counts up since it"},
		{"incl (min N°)", "on the pad: the inclination your commanded heading yields, and the Inclination Floor (|launch latitude|) it can't go below"},
		{"depart", "the angle between the orbit you'd reach and the plane the world beneath you travels in: the plane you leave along"},
		{"Ap ↑ / ↓", "apoapsis trend: climbing / falling; no glyph while it's steady"},
		{"→", "becomes: between a current value and a planned or resulting one, wherever it appears"},
		{"⚠ (node)", "on a planned burn: it exceeds the stage's Δv budget"},
		{"plan", "the world the planned burn's numbers are measured from, plus its node angles"},
		{"pro / retro", "prograde or retrograde: which way the orbit runs, tagged on incl:"},
		{"(ORBIT/SURF/TGT)", "the frame a held direction or nav: reads in: orbit, surface, target or PORT; one spelling everywhere it's named"},
		{"amber (SURF)", "GUIDANCE hold: amber frame word differs from nav:; it keeps the frame it was pressed in, on purpose"},
		{"[MAN] / [AUT]", "the navball's attitude tag: MAN turns the nose at a rate-limited slew; AUT (amber) snaps it instantly"},
		{"RCS", "navball toggle: amber when the RCS thrusters, not the main engine, are armed ([r] does the same)"},
		{"rcs", "monoprop's own Δv, from the RCS thrusters rather than the main engine"},
		{"cargo / hold", "cargo is what the vessel carries to deliver; hold is what its Cargo Hold has received ([u] hands cargo over while docked). A dash means none; 0 kg is an empty hold that can receive"},
		{"raise / lower", "ENGINE's node row while an orbit order runs: the target altitude, the altitude now and T- to arrival; \"starts in\" while it waits. The title carries ● RAISE on that vessel"},
		{"COVERAGE", "the notice for the site or landed vessel you aimed at, or for the lunar coverage rung: \"covered\", the hours of the lap its ground is linked, then the next gap (\"gap in\" / \"gap now\" with the time left / \"no gap this lap\") and how many relays at that body it counts. The body is tinted green where the ground is linked this instant ([F7] or [F3] c switches it off). Gone when the target clears or the rung passes"},
		{"ground / miss / lpd", "TARGET against a site, a landed vessel or a landed ghost on your primary, while you fly. ground: the distance over the surface; bearing: true bearing to it from your sub-point (a dash when you are over it). Before that, TCA: replaces lead: with the time to your next pass over it (this lap's nearest point, the site turning with its body), and cross: reads how far to the side of your track the pass is, tagged (pass), with miss: a dash. Once your path meets the ground, or a deorbit burn is planted (N): miss: where you would stop along your track for a vessel that can brake (+ is long, past the site; − is short of it), or where the impact lands for one that cannot; cross: how far to the side (L or R), tagged (plan) until the burn is flown; lpd: the look-down angle to it from your forward line, the perpendicular to the nose. range: stays the straight-line distance"},
		{"boosters / core", "ENGINE's badge and throttle label, PROPELLANT's fuel row: boosters are the stage lit together with the stage above it, core is that stage above. The badge carries the group's burn clock (T- to its burnout, DRY once empty, DRY T- to an empty tank while no landing works, with its throttle if liquid); the throttle label reads core: or boosters: for the throttle `c` selected"},
		{"MECO / BECO", "ENGINE's badge where DRY reads on a stage with a recovery place: its engines cut off by themselves with the landing reserve left, MECO for the core, BECO for side boosters; T- counts to the cutoff (DRY T- instead while no landing works) and space still drops it. Recovery none burns to dry"},
		{"eng:", "ENGINE's TWR row, during the landing burn: engines lit of the stage's nine, 3/9 (1/9 on a one-engine landing)"},
		{"DRY T-", "ENGINE's badge on a stage with a ship set while no landing works on the climb: time to an empty tank"},
		{"◉ ● ○ ◇", "STAGES pips, bottom stage first: ◉ lit (burns next; every stage of a booster group is lit), ● fuelled and waiting, ○ spent, ◇ no tank (a pod or payload)"},
		{"speed", "in the navball frame, named (surface) / (orbit) / (target) / (port), alongside vert: and horiz:"},
		{"(max N)", "the same figure at full throttle, when it differs from the current one"},
		{"Site+ / auto / ROD", "q in SITE holds the guidance nose (Site+ brake, approach, final); N flies everything (Site+ auto wait, brake, approach, final to touchdown; a Dragon reads Site+ auto chute between wait and brake); ROD is the descent rate e / q set under N, held by the throttle; under N the arrows move the aim, under q they trim"},
		{"alt rate", "LANDING chip, the landing view: how fast your altitude changes (- falling)"},
		{"fwd vel / lat vel", "LANDING chip: your speed over the ground along the track you entered the view on, and across it, tagged R or L of that line"},
		{"aim", "LANDING chip: where the stop is aimed against the site, along (+ long, − short) and across (R / L); 0 m until you move it. Also the last cell of TARGET's miss row, only once it is set (both axes too wide: along, or across when along is 0)"},
		{"twr", "LANDING chip: thrust over weight at the current throttle, (max) at full; 1.00 = hover"},
		{"OVERHEAD", "landing view, top-right: looking down, track right, left of track up; ➤ you with a dotted ground-velocity stub and a solid thrust pointer, ⊙ the stop and its dashed ground trace, ⚑ the flag; the bottom bar is along-track scale, the left bar is cross scale (cross is stretched)"},
		{"rsv", "ENGINE's brake at row, the cue for a descent: the brake is planned at 90% throttle, so rsv 10% is the reserve left for you to add. stop: and the N plan read the same brake"},
		{"heading: / hdg", "GUIDANCE heading: is the bearing you have commanded; the navball's pitch and hdg are measured, where the nose points now (they agree on the pad, and differ while the nose slews). The ball is the local horizon in every mode (blue sky, brown ground); the mode only picks which velocity the markers measure. The strip under the navball shows the same hdg, 2 cells per 10°. The marker of the hold you have locked blinks with the rung it sits on. trim: is how far ←/→ lean the nose down or up off the hold, so 15° down on a level prograde nose reads pitch -15°; → leans toward your heading, which lowers a prograde nose and raises a retrograde one"},
		{"● ORBIT READY [C]", "apoapsis has cleared this world's orbit floor: press [C] to plant the circularising burn"},
	}},
	{"MAP MARKERS", [][2]string{
		{"➤", "your vessel in a cross, blinking your orbit's yellow and pink; other vessels and ghosts dim grey"},
		{"green", "the vessel you have targeted, and its orbit ([t] picks a target)"},
		{"Δ", "a planned burn, in the colour of the dashed orbit after it (blue, mint, amber, pink); click to edit"},
		{"▲", "apoapsis: the highest point of the orbit"},
		{"▼", "periapsis: the lowest point of the orbit"},
		{"◇", "ascending node: your orbit crosses your target's orbital plane going north (needs a target)"},
		{"◆", "descending node: the same crossing going south of the target's plane"},
		{"⊕", "perilune: the closest point of your pass by another body"},
		{"✕", "closest approach: one mark on your path, one on the target's, where you pass nearest"},
		{"▷", "entry: your path crosses into a body's sphere of influence"},
		{"◁", "exit: your path crosses back out of it"},
		{"⊗", "impact: where a path meets the ground, on the map and in the surface view; the path stops there"},
		{"⊙", "the landing view: where the powered stop ends, on the ground"},
		{"⌖", "the landing view: where the computer is flying to; when it differs from the flag the ⚑ shows only inside 10 km"},
		{"⚑", "a flag: where a vessel touched down, in that vessel's colour; a partner's is dim ([F3] hides them)"},
		{"▬", "a drone ship, coloured like a flag ([F3] hides them)"},
		{"⚐", "a point: shipped, or yours from p in the target menu ([F3] hides them)"},
		{"☠", "a wreck: where a vessel crashed, dim ([F3] hides them)"},
		{"dim / red", "a dimmed marker is on the path without your burn; a red ⊗ (surface view) is a fall the stop burn cannot arrest"},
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
	{"ORBIT START (you begin in a 500 km orbit around Earth)", [][2]string{
		{"v", "to change your view of the map, cycle the camera"},
		{"t", "press [t] twice to target the Moon ([T] clears it)"},
		{"H", "with the Moon targeted, plant a transfer: two burn markers appear"},
		{"G", "once a burn is planted, warp to 30 s before it; the burn fires itself"},
		{"b", "to fly the burn by hand instead, light the engine at the burn marker and cut it when the node row's Δv reads 0; the Flight School step clears once you are above 700 km"},
	}},
	{"THE PAD (a Saturn V on the launchpad)", [][2]string{
		{"n", "open the spawn form: pick Saturn V, enter, set Start to launchpad"},
		{"z", "on the pad, throttle to full"},
		{"b", "light the engine and lift off ([space] only drops stages)"},
		{"W", "above 10 km, point along your motion over the ground and hold it through the turn"},
		{"space", "when the first stage runs dry, drop it and keep flying"},
		{"C", "at ● ORBIT READY, plant the circularising burn; it fires itself"},
		{"L", "or on the pad: L, an altitude, enter, enter, and the autopilot flies it to orbit"},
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
	"CAMERA & VIEW":      "the map is too crowded, too far, or from the wrong angle",
	"TIME & WARP":        "you are waiting on a burn or an orbit",
	"MANUAL FLIGHT":      "you are flying by hand: throttle, engine, pointing the nose",
	"NAVIGATION":         "you want info on a body, a target, or your mission progress",
	"PLAN BURNS":         "you are planning a transfer, a circularisation or a node",
	"RENDEZVOUS PLANNER": "you are closing on another vessel and the planner opened",
	"COMSAT SPACING":     "you pressed alt+l on a comsat carrier and the spacing list opened",
	"VESSEL":             "you are spawning, switching, staging or undocking",
	"DOCKING":            "you are closing on a port: who has one, the gate, the magnet, the bump",
	"SPAWN FORM":         "you pressed n and are choosing a vessel, a place to start and an altitude",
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

// renderRows lays rows out textW cells wide: a long description wraps under
// its own text, so nothing is cut.
func (h *Help) renderRows(layout keylayout.Layout, rows [][2]string, textW int) []string {
	var lines []string
	for _, r := range rows {
		token := keylayout.DisplayToken(layout, r[0])
		lead := h.theme.Primary.Render(token) + strings.Repeat(" ", maxInt(1, helpKeyColumn-lipgloss.Width(token)))
		for i, part := range wrapText(r[1], textW-helpKeyColumn) {
			if i > 0 {
				lead = strings.Repeat(" ", helpKeyColumn)
			}
			lines = append(lines, lead+part)
		}
	}
	return lines
}

func (h *Help) sectionLines(layout keylayout.Layout, s helpSection, textW int) []string {
	lines := []string{h.theme.Primary.Render(s.header)}
	return append(lines, h.renderRows(layout, s.rows, textW)...)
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
			lines = append(lines, h.sectionLines(layout, s, textW)...)
		}
		lines = append(lines, "")
		for _, l := range wrapText(firstFlightEnd, textW) {
			lines = append(lines, h.theme.Footer.Render(l))
		}
		return lines
	}
	sec := helpSections[h.page-1]
	if sec.header == helpIndexTitle(sec.header) {
		// The title already says it (review #555 L4); a header with a
		// parenthetical keeps its row because it adds the when-clause.
		return h.renderRows(layout, sec.rows, textW)
	}
	// The title already names the page; the row keeps only the scope note
	// in parentheses, so "SPAWN FORM" is not followed by "SPAWN FORM (n)".
	note := sec.header[len(helpIndexTitle(sec.header))+1:]
	lines := []string{h.theme.Dim.Render(note)}
	return append(lines, h.renderRows(layout, sec.rows, textW)...)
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
	bodyH := pageBodyHeight(height)
	count := strconv.Itoa(helpPageCount())
	if h.page == helpIndexPage {
		return openPage(h.theme, width, height, h.Head, h.theme.Title.Render("Help"), count+" pages",
			renderList(h.theme, h.indexRows(), h.cursor, bodyH),
			[]keyHint{{"↑/↓", "move"}, {"enter", "open"}, {"1-9", "jump"}, {"esc", "close"}})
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
	k := msg.String()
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
