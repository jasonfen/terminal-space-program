# Controls & flight guide

How to fly the thing, then every key grouped by what it does. The in-game
`F1` overlay is the quick reference; this page is the same list with a little
more explanation. Multiplayer has its own guide in
[multiplayer.md](multiplayer.md).

**Terminal size:** the game is designed for a 140×40 terminal; that's the
size every screen is laid out and reviewed at. It runs down to a hard floor
of 104×24 (below that it refuses to render and shows a "terminal too small"
screen instead); between the floor and the design size, HUD chips shrink to
a compact form and, if a side of the screen still can't fit, collapse
behind a one-row `▸ +N hidden` marker rather than overlap each other.

**Contents**

- [Quick tour](#quick-tour): your first trip to the Moon
- [Surface launches](#surface-launches): flying a Saturn V off the pad
- [Keyboard by hand](#keyboard-by-hand)
- [Keyboard layout](#keyboard-layout): QWERTZ support
- [Start menu](#start-menu)
- [Settings](#settings)
- [Keybindings](#keybindings)
  - [Global](#global)
  - [Camera and views](#camera-and-views)
  - [Time](#time)
  - [Manual flight](#manual-flight)
  - [Targets and the map cursor](#targets-and-the-map-cursor)
  - [Maneuver planning](#maneuver-planning)
  - [Vessels, staging, and docking](#vessels-staging-and-docking)
  - [Multiplayer](#multiplayer)
  - [Mouse](#mouse)
- [Readout glossary](#readout-glossary)
- [Screens](#screens)
  - [New vessel (`n`)](#new-vessel-n)
  - [Maneuver planner (`m`)](#maneuver-planner-m)
  - [Porkchop plot (`p p`)](#porkchop-plot-p-p)
  - [Rendezvous Planner (`p k`)](#rendezvous-planner-p-k)
  - [Vehicle Assembly Building](#vehicle-assembly-building-esc--build-vab)
  - [Missions ladder (`M`)](#missions-ladder-m)
  - [Saves](#saves-esc--save-game--load-game)

## Quick tour

The game opens on the start menu; `n` starts a new flight. You are a vessel called **Apollo TLI-1** in a 500 km circular orbit
around Earth, tilted 51.6° to the equator (so a launch from the KSC pad can
meet it), moving prograde (the direction of travel). It is the S-IVB with the
Lunar Module and the CSM still on top, the way a Saturn V stack sits after
trans-lunar injection; its docking port is the Command Module's nose. Press
`space` once to drop the S-IVB, then `I` for the Apollo transposition. (The
bare S-IVB is still in the New vessel list and on the command line as `S-IVB-1`.) The left panel is the map:
the Sun (or whatever you've focused on) in the middle, planets on their real
orbits, and your vessel as a little chevron pointing the way it's moving (it sits in a small cross and blinks your orbit's yellow and pink, one colour a second). A new game opens in the Right view on 24 February 2000. The
top row carries the date, `T+` (mission elapsed time since your vessel's
liftoff; a dropped stage keeps the mission's) and the warp. The right-hand
panel is your readout: what you're looking at, fuel and attitude, any burns
you've planned, and a preview of where they'll put you.

Speed time up or slow it down with `.` and `,` to watch the planets move;
pause with `0`.

To go somewhere, say the Moon:

1. Press `t` twice to target the Moon: the first press opens the target menu,
   the second takes the highlighted row. (`h` / `l` move a separate map cursor used by the body info
   screen; they don't set your travel target. `shift` + the arrow
   keys **pan** the map.)
2. Press `p h` to plan the trip. Because the Moon orbits the same planet you do,
   the planner works out two ways to get there, plans the cheaper one, and
   flashes both fuel costs, something like
   `combined 4.12 / split 3.95 km/s → planted split`. Burn markers appear, three from a fresh start:
   one to leave your orbit and one to capture at the Moon, each showing its Δv
   (the speed change it costs) and a countdown.
3. Speed time up. From a fresh game the first burn is about 12 days out: a
   new game opens on a fixed date, and the planner waits for the next time the
   Moon lines up with your orbital plane, the cheapest moment to leave. Deeper
   into a game, or after loading a save, it can sit nearer or further out.
   When the countdown hits zero the burn fires on its own; time warp eases off
   around a burn so nothing gets skipped. Your path stretches out
   toward the Moon, still curving under Earth's gravity.
4. The second burn fires near the Moon and drops you into a low orbit around
   it. (The porkchop plot, `p p`, is for trips to other planets. For a moon of
   your own planet, `p h` is the way.)

Prefer to set up a burn by hand? Press `m` for the planner. Choose a direction
(prograde, retrograde, normal, or radial), choose when it fires (a specific
time, or the next high/low point of your orbit, or the next time you cross the
target's orbital plane), set how much Δv you want, and pick a throttle. The
burn's length is worked out for you. A live preview shows the orbit you'll end
up with as you tweak the numbers. Press `enter` to lock it in.

For hands-on, stick-and-throttle flying: `z` to throttle up, the
`w` `s` `a` `d` `q` `e` keys to point the vessel, then `b` to light the engine.

## Surface launches

You can also spawn a Saturn V on the launchpad and fly it to orbit by hand,
just like KSP: tip the rocket slightly east, let your speed build, switch the
autopilot to follow your velocity, and let gravity bend you over into a
gravity turn. The launch readout shows your projected high point, low point,
and the Δv still needed to circularize, so you can fly by watching the numbers.

A good first attempt:

1. Press `n` to open **New vessel**. Choose **Saturn V**, press `enter`,
   set Start to **launchpad**, pick a launch site (28.6° N is Cape
   Canaveral), and press `enter`. The autopilot comes up pointing straight up and already set to
   follow your motion relative to the ground, so `w` does the right thing from
   the start.
2. `z` for full throttle, `b` to light the engine. The first stage lifts off
   at a thrust-to-weight ratio of about 1.24.
3. Above 10 km, tip east with `→`, then `W` (Flight School's turn), held
   through the climb. From a straight-up climb `W` alone keeps climbing
   straight up: it points the rocket along your motion relative to the
   ground. To start bending over sooner, tap `→` a couple of times to tip
   ~5° toward your heading each (east, unless you trimmed it with `↑`/`↓`); the rocket starts building sideways speed.
4. As your ground speed passes ~100 m/s, keep `W` on so the rocket tracks its
   own motion and gravity rounds the climb into orbit for you. If you tipped
   it with `→`, press `|` to clear the pitch trim.
5. When the first stage runs dry, press `space` to drop it. You keep flying the upper
   stage and the stage list advances. Keep burning, drop the next stage, then
   the last one.
6. Watch the projected high point climb. When it clears Earth's orbit floor
   (175 km, the atmosphere's top plus a safety margin) the **● ORBIT
   READY** note appears on NAVIGATION's title. That's your cue to cut the
   throttle (`x`) and coast.
7. Press `p c` to plan a circularizing burn at the top of your arc.
8. Coast up to that point. The planned burn fires on its own and rounds out
   your orbit. Once your low point also clears the floor you're safely in
   orbit, and the LAUNCH readout tracks the gap along the way.

The whole thing runs on numbers, not memorised pitch tables: the high point
climbs as you burn, ORBIT READY tells you when to stop, `p c` sets up the last
burn, and the LAUNCH readout closes the gap. If a stage flames out early, the
readout shows you why before you watch it fall back.

## Keyboard by hand

The left hand flies, the keys between look around, the right hand plans and
controls time.

```text
tab        q w e   r       t f g v   y         u      i     p
nav mode   holds   engine  look      join warp cargo  info  plan menu
           a s d                     h j k l                ;
           holds                     map, SAS               warp to a burn
           z x c   b                 n           m          , . /
           throttle burn             new vessel  planner    time

shift+     W S A   R           T F V  G         Y U I J  N           :
           holds   pulse step  look   proximity stack    end flight  warp to Ap / Pe
```

`p` plan menu, then a letter: `l` ascent, `c` circularize, `i` plane match,
`h` transfer, `p` porkchop, `r` refine, `k` rendezvous, `o` orbit altitude or
comsat spacing, `n` land, `b` deorbit burn only.

## Keyboard layout

The keys below are written for **QWERTY**. If you play on a **QWERTZ** keyboard
(where the physical `Y` and `Z` keys are swapped), open `esc → Settings`,
`tab` to **Keyboard** and switch the layout to QWERTZ. Letter bindings then stay under the same finger as
on QWERTY, and the in-game help overlay (`F1`) relabels itself to match your
keycaps. A question card answers the letter it shows (`y` is the key that types `y`). **Only the letters move** (the swap is `Y` and `Z`, nothing else).
Punctuation does not: `+` `-` `,` `.` `;` `<` `>` `{` `}` `|` `/` `[` `]` are
matched by the character they type, so they sit wherever your keyboard puts that
character, which may not be under the same finger as on QWERTY. The choice is
saved to your config and applies to every game. AZERTY, Dvorak, and free
per-key remapping aren't supported yet.

## Start menu

A solo game with no `--load`, no spawn flag and no `--serve` opens on the start
menu: Continue, New flight, Load a game, Multiplayer, Build a vessel, Settings,
Help, Quit. Nothing autosaves until a flight begins. SSH guests never see it.

| Key | Action |
|---|---|
| `↑` / `↓`, `j` / `k` | Pick a row (the wheel does too) |
| `enter` | Open it |
| `c` `n` `l` `O` `b` `t` `h` | Continue, New flight, Load, Multiplayer, Build, Settings, Help: the letter beside each row, the same as in the pause menu |
| `q` | Quit, asking nothing |
| `esc` | On a screen opened from here: back here, the cursor where it was |

**Continue** loads the newest autosave that loads, or returns to the flight you
left with Main menu. With neither, the row is not there. Hosting (`h` on
Multiplayer) from here begins Continue's flight, or a new one, then hosts.

## Settings

Sections across the top: Display, Chips, Gameplay, Saves, Keyboard. Opens on
Display.

| Key | Action |
|---|---|
| `tab` / `shift+tab` | Next / previous section |
| `↑` / `↓`, `j` / `k` | Pick a row (the wheel does too). `↑` from the first row reaches the section names: `←` / `→` change section there, `↓` goes back to the rows |
| `←` / `→` | Step the value back / forward |
| `space`, `enter` | Step it forward, or tick the box |
| `esc` | Back |

## Keybindings

### Global

| Key | Action |
|---|---|
| `esc` | Back to the screen that opened you: a screen opened from the pause menu (saves, settings, new vessel, missions, multiplayer, help, build) returns to the menu, one opened from the start menu returns there, one opened by a key (missions, spawn, body info, session) returns to the map. On the main view, open the pause menu: a card over the dimmed map with main menu / save / load / new vessel / missions / multiplayer / build / settings / help / quit. While the card is open the clock is stopped (the flight bar reads `PAUSED`); closing it hands the clock back as it was. `↑`/`↓` pick a row (it is highlighted) and `enter` opens it; the letter beside each row (`e` `s` `l` `n` `M` `O` `b` `t` `h` `q`) is a shortcut. A second `esc` from the menu flies |
| `ctrl+C` | Quit: `y` saves and quits, `n` quits without saving, `esc` goes back to where you were. The pause menu's Quit row opens the same card |
| A card | A question over the dimmed map (the quit prompt, `N`, `I`, `Y`, `F9`). `↑`/`↓` move the `▸`, `enter` picks that row, `y` picks the first row, `n` or `esc` is the way out (on the quit card `n` quits without saving and only `esc` goes back). The row you pick acts at once. A click on a row picks it; a click anywhere else does nothing. The clock keeps running under the card |
| `F1` or `?` | Toggle the help overlay. It opens on an index: "Your first flight" first, then every section with a note on when you would want it. `1`-`9` jump to a page (from a form's own page a jump also drops the way back, so `esc` then goes to the index), `↑`/`↓` + `enter` reach the rest, `esc` goes back to the index (and closes from the index), `F1` closes from anywhere. Long pages scroll with `↑`/`↓`, `pgup`/`pgdn`, `home`/`end` or the wheel, and long rows wrap under their own text. `?` opens the same overlay as `F1` everywhere `F1` does. From a form (New vessel, VAB, Multiplayer, planner, porkchop, missions, saves, settings, the pause menu) it opens on that screen's own page; from body info and the map it opens the index, and `F1` or `esc` puts you back exactly where you were: same field, any half-typed number or name kept. Inside a save, design, invite or spawn number box only `F1` opens it (`?` is a typed character there); in the ascent and orbit altitude box and the target menu's boxes neither does |
| `/` (in `F1`) | Find, from the index or any page: type and the rows of every page that match narrow at once, one line each under their page's name (capitals ignored; the key or readout name as your layout shows it, its line of text, the headings and the page name). While it is open every key is text, `j` `k` `g` `b` `;`, digits, `?` and `` ` `` included. `↑`/`↓` or the wheel move, `enter` opens that page with the row marked `▸`, `backspace` deletes. `esc` on that page goes back to the results, again clears them back to where `/` was pressed; `F1` closes help from anywhere |
| `enter` | Does the highlighted or typed thing; each screen's table says what. On the map it does nothing, except while `j` inspects |
| `F2` | Declutter: hide all eight instrument boxes, the navball, the Centerline scope and the OVERHEAD inset together for a clean look at the orbit. Press again to restore. ENGINE and PROPELLANT stay up while an engine is lit, so fuel and a live burn are never hidden mid-burn |
| `F6` | Ground: steps the solid looks' ground pictures through clouds and relief (the default), relief only, clouds only and neither, on every body; relief is the shading from real heights on the Moon, Mars and Earth, clouds are Earth's drifting invented clouds. Earth's close-up light and dark pattern is not part of it and always shows. Dots draws none of them. Your own choice, saved in settings like the look; a flash names it |
| `F8` | Look: cycles every picture through dots (braille, the default), solid coarse (3 rows a cell) and solid fine (4 rows a cell); the solid looks draw planets, moons, hulls and the navball as filled squares with two colours a cell. Your own current orbit is solid all the way round (cut only where a planet or moon covers it); every other line stays dots. Your own choice, saved in settings; with none saved you start on solid fine in Ghostty, kitty, foot and Rex, and on dots everywhere else (tmux and screen included); a flash names the look. A terminal that cannot draw the squares shows boxes: press `F8` again, or use a font that has them (Cascadia Mono, Iosevka, JuliaMono) |
| `F7` | Coverage tint: cycles the green tint on the body your `COVERAGE` notice is about (with no notice up, the body you are at, if relays and no ground station cover it) through now (where the ground is linked this instant), over a lap (three shades: always, part of the lap, never) and off, the same steps as `F3` `c`; a flash names the step. Saved in settings |
| `` ` `` | **Boss key**: instantly swap the screen for a convincing fake developer shell. Type `exit`, `logout`, or `Ctrl+D` to come back where you left off. Left out of the `F1` overlay on purpose |
| `shift+tab` | Switch star system (Sol first, then alphabetical: Alpha Centauri, Kepler-452, Lumen, TRAPPIST-1). A camera toggle only; vessels stay in the system they spawned in |
| `i` | Body info screen, opening on the body you are in the SOI of. There `←`/`→` step the body (`h`/`l` too); flight keys do nothing there or on the mission ladder |
| `M` | Mission ladder: program and objective progress, the active mission's checklist, and locked rungs with what unlocks them. Same as the `[Missions]` button. Flight School (the tutorial) is **on unless switched off**; the Challenge ladder stays opt-in; enable it in `[Menu]` → Settings |
| `O` | Multiplayer. See [Multiplayer](#multiplayer) |

### Camera and views

| Key | Action |
|---|---|
| `shift+↑` `shift+↓` `shift+←` `shift+→` | Pan the map. The camera keeps following your focus, just displaced; `g` or any refocus snaps it back. The plain arrows are the flight trims (see Manual flight), in every flight view; a menu, the mission ladder, body info or the Rendezvous Planner picker keeps them while it is open |
| `+` / `-` | Zoom in / out. Zoom is remembered per focus, per target in the Proximity view (`G`), for the chase view (`F4`) and per vessel in the launch view (`V`), and a save keeps them. Close in on a vessel and its arrow becomes its hull, at true size and seen from your angle, down to 0.15 m a dot |
| `f` / `F` | Cycle what the camera follows, forward / back (whole system → each body → your vessel). Focusing a body your trajectory passes fits the camera to its sphere of influence so the capture curve fills the canvas. Also the way back from spectating another player |
| `g` | Snap a pan back onto what you're following; focus and zoom stay as they are. In the launch view (`V`): back to the automatic zoom |
| `alt+v` | Reset the camera to the whole system (clears any pan) |
| `v` | Cycle the projection: Follow (a loaded game opens in the view it was saved in, and a brand-new game on the Right view; the map centres your vessel and looks down at it from 35° above its orbit, so the orbit shows its curve (straight down once landed); your orbit runs left to right at the same angle all the way round, its north side up (landed: north up and east to the right, like a map); the camera rides round the body with you, so the ground streams beneath you; `f` / `F` still move the centre once you are in Follow) → Tilted (a 3D-style perspective) → Top → Right → Bottom → Left → Orbit-flat. Two rows above the `view:` label read which way north points (`N ↑` up the screen, `N ⊙` toward you, `N ⊗` away; in Tilted and Orbit-flat a degree figure, `N ↑ 42°`, is how far north tilts out of the screen toward or away from you, 0° being flat on the screen, and it is not the orbit ring's `plane` angle) and how open your orbit ring looks (`plane ◠ 67° open`: 0° `─` is a flat line, 90° `○` a full circle); the maneuver planner shows the same cue. The camera re-frames once when focus, view, or system changes and otherwise stays where you put it |
| `>` / `<` | Tilt the view up / down in 5° steps: in Follow, the camera's angle above your orbit (35° to start, 0° looks straight down at the ground, 90° straight down on the orbit, below 0° up from under it to -90°); in Tilted, the 3D tilt. Camera only: a missed shift can move the view, never the vessel |
| `{` / `}` | Turn the view left / right in 5° steps, wrapping (follow and tilted views; each keeps its own angle) |
| `G` | **Proximity view** for the last kilometres of a rendezvous: the target vessel sits dead centre, its direction of travel runs right, the planet is below, so you read your drift the way the physics works. Needs a vessel target; a `CLOSE RANGE` chip reminds you once within 35 km. The side picture takes the full width and draws both hulls at their real widths (a Dragon 4.0 m across, a tug 1.0 m; no engine bell or legs here), with a dotted corridor running 50 m out along the target's port axis; at the 140x40 design size the [Centerline scope](#docking) sits in its top-right corner, over the navball's twin slot. Below that size the scope is dropped. Both vessels' docking ports are marked `○` (theirs in target green, yours in your vessel's colour), every open port of the target is ringed and named (the aimed one bright green), the vessels docked on a station are drawn on it, side visitors included, a port line joins them with its length, and the chip gains `port:`, `misalign:`, `lateral:` and `hold:` rows (see [Docking](#docking)). A target hull that is further out of your plane (across the view's depth) than the two half-widths added is drawn as a dotted outline instead of a filled block, port mark kept; your own hull is always filled. The `range:` row reads one decimal under 10 m (`range: 1.0 m`) and whole metres from 10 m. The plain arrows still trim your vessel here; the PROXIMITY chip's `trim:` row and the bottom legend show it. Press again to return to the map as you left it. On a flag, a landed vessel or a parked partner `G` opens the **landing view** instead: the ground is a line (over a body with air the air above it is tinted by its height over the ground, the launch view's haze at the ground fading to black at the atmosphere's cutoff altitude, whatever your own altitude; zoomed out until the air is under one cell tall, the ground line itself is drawn in the haze colour instead), the target sits at the centre, and you fall in from the left along the dashed powered stop (flown at the 90% brake, or the autopilot's own while it brakes) that ends in a `⊙`; the entry fit frames the range to the target at 2.25 times (50 m floor) and then holds. The LANDING chip takes the PROXIMITY chip's place (41 cells): `range:`, `alt:`, `alt rate:`, `stop:`, `fwd vel:`, `lat vel:`, `lpd:`, `miss:`, `cross:`, `aim:`, `hold:`, `throttle:`, `rcs:`, `monoprop:`, with `twr:` (thrust over weight) under `throttle:`. The side picture shows no crossrange: `cross:` and `lat vel:` carry it, and the OVERHEAD inset in the top-right corner draws it (`F2` hides it); `fwd vel:` and `lat vel:` are measured against the track you entered the view on |
| `F4` | **Chase view**: a camera behind and above your vessel, looking where it is going, over ground that runs to a curved horizon. Your own orbit runs ahead until the ground hides it, other vessels are where they really are and as big as their distance makes them, and the scale bar reads at your vessel. Hovering or just landed it keeps facing the way you last went; on the pad it looks along your heading. `{` `}` swing the camera round the vessel, `>` `<` move it higher and lower, `+` `-` closer and farther, and zoomed in the view narrows too (about 67° to 25° across). Press again to go back to the view you came from. It starts 14° above your vessel. On a Mac keyboard F4 may need `fn` |
| `V` | **Launch / surface view**: your active vessel against a curved horizon, pad marker, and breadcrumb trail, scaled tight at liftoff and pulled back high up. Lifting off routes you here automatically. Draws the targeted flag `⚑`. Press again to return to the map |
| `F3` | **Surface marks** card: show or hide landed vessels (`v`), flags (`f`), wrecks (`w`), ships (`s`), points `⚐` (`o`), partners' marks (`p`) and coverage now (`c`, which cycles now, over a lap, off) on the map; `space` flips the highlighted row. Remembered in Settings. Only the map is filtered: the `t` menu still lists every site, and a mark you have targeted stays drawn |
| `j` | **Inspect**: each press steps a bright highlight onto the next thing drawn (bodies, vessels, other players' ghosts, planned burns, flags and wrecks, the closest-approach `✕`) and names it in a chip. One press past the last item clears it; `esc` clears immediately. Clicking any orbit line or marker jumps the highlight there |
| `enter` | While inspecting: make the highlighted thing your target and clear the highlight. Works on vessels and other players, not just bodies. Things that can't be a target say so |

### Time

| Key | Action |
|---|---|
| `0` | Pause / resume |
| `.` / `,` | Speed time up / down, to 100,000x. Eases off automatically around a burn, and is held to 10x within 50 m of another vessel (see [Docking](#docking)) |
| `;` | Auto-warp to the next burn (any vessel's): warps to 30 s before it fires, ramps down, and hands you 1x to watch it arm. On the pad with a target, it warps to 30 s before the launch window on the `plan:` row instead (the best moment, when there is no exact pass) and turns your heading to the one the row names, so you only have to light the engine. Inside the last 30 s there is nothing left to warp, so `;` just turns the heading to the window's and says so (`heading 045° for the launch window`). `|` still clears both trims. `↑` / `↓` afterwards are yours. `.` / `,` or the `[»Burn]` button cancels it. On a descent with no burn planted it warps to 30 s before the brake cue instead (the `brake at` time on ENGINE's `node:` row), following the cue as the orbit moves and handing you 1x to light the brake; a planted burn still comes first, and under `p n` the autopilot's own warp cap still applies. It chases burns, not a commanded raise (`p o`) |
| `:` | Warp to 30 s before the nearer apsis (`Ap` or `Pe`), then drop to 1x, the same as clicking its `»` in NAVIGATION. Press again to switch to the other apsis, a third time to cancel. Inert during a rendezvous coast |
| `/` | Cancel warp: straight back to 1x from any level, and cancel auto-warp or a rendezvous warp if one is running |
| warp caps | 10x while an engine burns, or within 50 m of another vessel (so two hulls cannot skip through each other); 1000x while any vessel flies inside an atmosphere (so an entry cannot skip through the air); 1x while the dock magnet pulls; a commanded raise (`p o`) never caps warp |
| ground | Coasting into the ground (engine off, periapsis below the surface), warp glides down and is 1x for the last 30 s before impact (5 s inside an atmosphere), so a fall can't be skipped in one step. An apoapsis or periapsis you would hit the ground before reaching is not an `:` target |

During a multiplayer rendezvous warp the manual warp keys and `;` are refused
and `/` is the only cancel; in the terminal phase `,` and `.` become the
copilot's brake. See [multiplayer.md](multiplayer.md#rendezvous-warp).

### Manual flight

| Key | Action |
|---|---|
| `c` | Throttle target: all / core / boosters. The throttle keys below move the selected throttle; the flash names it (`throttle: core`). A vessel with one throttle answers `one throttle` and nothing changes. The target resets to all when the boosters drop |
| `z` / `x` | Selected throttle to full / cut to zero |
| `Z` / `X` | Selected throttle up / down 10% |
| `alt+z` / `alt+x` | Selected throttle up / down 1% (the fine step, like the alt+arrow nose trims; `alt+Z` / `alt+X` work too) |
| `b` | Light / cut the main engine (needs throttle above zero). Lit, it cuts every liquid engine whatever the target, never a lit solid |
| `w` / `s` | Point prograde / retrograde (with / against your motion) |
| `a` / `d` | Point normal+ / normal- (perpendicular to your orbit) |
| `q` / `e` | Point radial+ / radial- (away from / toward the body); in Target mode, at / away from the target |
| `W` / `S` | Point along / against your ground speed (velocity relative to the spinning atmosphere). Use this for the launch gravity turn |
| `A` | Hold the nose where it points now (`hold: Inertial (ORBIT)`); the arrows then turn the held nose instead of trimming: `←` / `→` heading left / right 5°, `↑` / `↓` pitch up / down 5° (`alt` 1°), and `trim:` stays 0°. With RCS armed it still sets the hold and fires no pulse. A Port hold becomes this when the ports latch or PORT drops |
| `→` / `←` | Tip the nose 5° toward / back from your heading on top of whatever the autopilot is doing (hold to ramp); in the Port frame, 1° right / left across the port face instead (see [Docking](#docking)). Works the same in the map, the `V` launch view, the Proximity view (its PROXIMITY chip shows the trim) and every projection. A menu, the mission ladder, body info or the Rendezvous Planner picker takes the arrows while it is open |
| `↑` / `↓` | Turn your commanded heading 5° left / right (north / south from due east; hold to ramp), on the pad or mid-ascent. On the pad it starts from due east, or the heading `;` set; in flight the first press starts from where your nose points, so flying west it no longer swings the thrust back east; in the Port frame, tip the nose 1° up / down across the port face instead |
| `alt+←` / `alt+→` | Fine pitch trim: 1° back from / toward your heading (alt makes any trim fine); in the Port frame 0.25° left / right across the port face |
| `alt+b` / `alt+f` | The same fine pitch trim, for Terminal.app and Ghostty, which send Option+← / Option+→ as these two keys |
| `alt+↑` / `alt+↓` | Fine heading trim: 1° left / right, so you can command the exact heading the pad window names on NAVIGATION's `plan:` row; in the Port frame 0.25° up / down across the port face |
| `alt` | The Alt key on Windows and Linux (WezTerm and most terminals send it as-is); Option on a Mac, see the next row |
| `alt` on a Mac | Ghostty sends Option as alt as-is on US keyboard layouts; on others set `macos-option-as-alt`. Terminal.app and iTerm2 need Option sent as Meta: Terminal.app, Profiles > Keyboard > "Use Option as Meta key"; iTerm2, Profiles > Keys > Left Option key = Esc+ |
| `\|` | Clear the manual tip and the commanded heading (both trims back to 0); in the Port frame, clear the port-face trims; under `Site+ auto`, clear the aim |
| planted burn | A burn planted as a node (`p c`, `p b`, `p n`, the planner) ignores the pitch and heading trims and flies its node's direction, as the navball marker shows it; manual burns, RCS pulses and plain holds keep them |
| `tab` | Autopilot reference: Surface → Orbit → Target → Port → Site (Target needs a targeted vessel; Port needs that vessel, yours or a friend's, to have a docking port; Site needs a flag, wreck or landed vessel aimed on your primary and you off the ground; reaching Port or Site turns nothing, the flash reads `nav: PORT` / `nav: SITE`). It also switches itself: Surface → Orbit climbing through the upper atmosphere (Earth 51 km), Orbit → Surface coming back down. Press `tab` to override; it is kept until the next crossing. Altitude and distance never pick Target, Port or Site, even right beside a target vessel; `p n` switches to Site, and an undocking can bring Port back |
| trim per mode | Each nav mode keeps its own trim and heading; Surface and Orbit share one pair, so the launch heading survives the switch between them. Entering a mode loads its pair (zero the first time), leaving it keeps it for your return; the trims still bend a target hold. Not saved for the modes you are not in |
| `q` in Site | The guidance nose hold (`hold: Site+ brake (SITE)`): the nose goes where the landing guidance says for the phase (brake and approach: the attitude that steers the stop onto the site; final: straight up, held, no lean; the throttle sinks and the arrows trim the nose as on `s`: `←` / `→` lean it 5° (`alt` 1°) and keep their direction after an `↑` / `↓`, the first `↑` / `↓` takes the cross axis from the guidance until `|`, which clears both trims and leaves the hold alone; the forecast behind `miss:` and `cross:` follows the trimmed nose), and nothing else. It never lights, cuts or throttles the engine, never caps warp and holds no rate of descent: those stay yours. `hold:` reads `Site+ wait` until the engine is lit, then `Site+ brake`, `approach`, `final`. A hold key (`w` `s` `a` `d` `e` `W` `S` `A`) replaces it; `b` and `z` `x` `Z` `X` work the engine and leave the hold; `q` again does nothing. `p n` flies the whole landing. Refused with the fact: `site hold: ` and `p n`'s target lines |
| `e` in Site | Holds straight up (`hold: Site− (SITE)`), the landing's back-out attitude, with no guidance, as `e` is `Port−` in PORT. The arrows trim it. Under `p n`, in approach and final, `e` is the sink click instead (see `e` / `q` under `Site+ auto`); in the wait and brake it switches `p n` off |
| `←` `→` `↑` `↓` under `Site+ auto` | Under `p n`'s autopilot the arrows move the aim, not the nose: `←` / `→` short / long along your track, `↑` / `↓` left / right across it, by range to the computer's site: 1 km a press beyond 50 km, 250 m inside that, 25 m inside 5 km (`alt` 10 m, 2.5 m inside 5 km); `aim:` on the LANDING chip reads the offset and the `⌖` moves with it; `|` re-aims the computer's site (clears the offset). Under the `q` nose hold the arrows trim instead |
| `q` `e` `w` `s` `a` `d` in Site with RCS armed | The six letters pulse along the site axes instead of selecting holds: `q` / `e` forward / back along your track, `w` / `s` up / down, `a` / `d` left / right across it, one pulse step each (`p` sets it); `lat vel:` and `monoprop:` on the LANDING chip read the effect. Refused under `p n` (`Site+ auto` owns the engine); free under the `q` nose hold and by hand |
| `e` / `q` under `Site+ auto` | Under `p n`'s autopilot, in approach and final, set the rate of descent: the nose stays the autopilot's and the throttle holds the rate (`hold: Site+ auto ROD −1.0 m/s`), starting from the rate you are falling; `e` sinks 1 m/s slower, `q` 1 m/s faster (`alt+e` / `alt+q` 0.3 m/s). One way: the autopilot does not take the sink back; a hold key or `b` ends it. In the wait and brake `e` is a hold key and `q` takes a handed-over throttle back. A one-burn landing (a booster) has no rate to set: there `e` ends `p n`. `Z` / `X` / `z` / `x` take the throttle and keep the steering. Under the `q` nose hold `e` is a plain hold key. The autopilot lights the brake at the cue at the reserve throttle, steers the stop onto the site and flies to touchdown, on any vessel you are not flying too; `b` (surface retrograde, the engine yours: footer `Site+ off: engine lit by hand`) switches it off, and so does a hold key. Refused with the fact: `site hold: stop −43 km at reserve throttle`, `site hold: thrust under weight`, or `p n`'s own lines. The Event Flash on contact reads the true distance from the flag (`Lander-1 landed 38 m from Flag-1`) |
| `k` | Steering style: smooth turning (default) or instant snap |
| `r` | Switch between the main engine and RCS thrusters; a Dragon cycles main, superdraco, rcs. `superdraco` is eight engines, 568 kN, 235 s, on the same tank: `twr:` and a hand burn read it, a planted burn flies the engine it was planned on: the Dracos for your nodes, the SuperDracos for N's deorbit burn. `p n` lands a Dragon on them whatever `mode:` says |
| `R` | RCS pulse step: cycle the per-press Δv (0.1 → 0.01 → 0.001 m/s) |

The pointing keys only aim the vessel; `b` is what fires the engine. In RCS
mode those same keys also fire one small thruster pulse per press (hold for a
steady stream). Each pulse is 0.1 m/s by default; `p` steps it down for fine
work like nulling an orbital period to the second (see the
[constellation deployment guide](constellation-deploy.md)). The readouts show
which engine is armed, the pulse size, RCS fuel, and how much Δv it's worth.

In the **Port** frame (`tab` offers it once your target has a docking port, and
the navball button reads `[PORT]`) the same six keys point at the other
vessel's port instead of your orbit: with RCS armed `q` pushes you in toward
the port along its axis and `e` pushes you out; `w` / `s` push up / down
across the port's face and `a` / `d` push left / right. With the main engine
selected `q` holds your nose on the port axis (`hold: Port+ (PORT)`, the
docking attitude) and `e` holds it away. The arrow keys turn the nose across
the port face on top of that hold: `↑` / `↓` tip it up / down and `←` / `→`
left / right, 1° a press (`alt` 0.25°), and `|` clears them; the PROXIMITY
chip's `trim:` row reads the lean, `trim: 1° up  2° left (port)`. The frame
drops back to Orbit if you change target or the target loses its port;
a Port hold goes to Inertial with it.

### Targets and the map cursor

Two different things point at bodies. The **target** (`t` / `T`) is what you
plan trips to and what the target readout describes. The **map cursor**
(`h` / `l`) feeds the body info screen (`i`), which opens on the body
you are in the SOI of and steps with `←` / `→`; neither affects your travel target. On the body info screen itself, `t`
targets the body shown (not the next one in the cycle), after which `p h`
(transfer) and `p p` (porkchop) plan to it; the star and the body you orbit
refuse in one phrase.

| Key | Action |
|---|---|
| `t` / `T` | Open the target menu / clear your target. The menu lists VESSELS, SITES on this body, PARTNERS and BODIES, nearest first inside each; a released batch is one row (its nearest member). The ▸ opens on the row one press used to take: your own primary is never offered, so from LEO it is the Moon and from lunar orbit it is Earth. `t` again or `enter` takes the highlighted row, `↑` / `↓` move it, `esc` closes it. `.` and `,` still warp while it is open. On a site you own `r` renames it and `d` asks `delete / keep it`. Four zones ship with the game and are always listed, never renamed or deleted: `LC-13` at the Cape, `Kern LZ` at Kern Space Center, `Tranquility Base` and `Sinus Medii` on the Moon. TARGET and the LANDING chip name the **LZ** you hold (`LC-13 LZ-2`). On body info `t` still targets the body shown. `T` clears |
| `/` (target menu) | Find: opens a find line in the title, `TARGET  find: sou▏`. The list narrows to the rows whose name contains the text, capitals ignored; the `… N more` fold lifts and empty groups go. Every printable key types (including `t r d + - p`), `backspace` deletes, `↑` / `↓` move, `enter` takes the highlighted row, `esc` clears the text and puts the full list back, a second `esc` closes the menu. `/` is cancel warp only with the menu shut |
| `p` (target menu) | Point: opens `point: ▏`; type latitude then longitude in degrees, north and east positive (`-89.5 0`), `enter` makes a point named `point -89.5 0` on this body. Latitude must be -90 to 90; longitude wraps to -180 to 180; anything else keeps the field open. `esc` drops it. A point is a `⚐` site of yours: aim at it, read COVERAGE, plan onto it with `p n` / `p b`; `r` renames it, `d` deletes it; it has no LZs (`+` / `-` do nothing). Saved with the game and shared with partners like a flag. The Moon lists `south pole`, `north pole` and `Von Kármán` in every game, never renamed or deleted. While the find line is up `p` types a letter |
| `r` / `d` (target menu) | On a site you own: rename it / delete it (asks first) |
| `+` / `-` (target menu) | On a flag you own: `+` adds an LZ (nine at most), `-` takes the last one away unless a vessel stands on it or is flying to it; one LZ stays. Not on a wreck, a partner's site or a shipped zone. A partner sees your LZ count |
| `←` / `→` (target menu) | On a site with more than one LZ: choose which, `auto` then `LZ-1` up. `p n`, `p b` and `enter` use it; a taken LZ can be chosen. Saved with the vessel |
| `→` / `←` (target menu) | On a vessel with several ports (an arrow `▷`): `→` shows its ports under it, `←` folds them. A port says `open` or the name of the vessel docked there (dim, skipped by the cursor). `enter` on a port aims there, even if another is closer; `enter` on the vessel aims at the open port nearest your nose. Reopening the menu shows the port you chose, and a save keeps it (schema 26) |
| `l` / `h` | Move the map cursor to the next / previous body |

### Maneuver planning

| Key | Action |
|---|---|
| `m` | Open the [maneuver planner](#maneuver-planner-m) |
| `p h` | Plan a transfer to your target. Refuses while any burn is planted (clear it in `m` first) and for a moon of another planet. To a moon of your current planet it works out two routes and plans the cheaper, showing both costs. To another planet it plans a Hohmann transfer. To a moon's parent planet it plans an escape |
| `p i` | Plan a burn to match your target's orbital tilt (or to level out to the equator with no target) |
| `p c` | Plan a circularizing burn. On the climb (the launch view until you are in orbit, or while `● ORBIT READY [p c]` shows) it plants the burn at the next high point at once; anywhere else it opens the [CIRCULARIZE card](#circularize-p-c) to pick the high point or the low point. Also works inside the planner |
| `p n` | Plan a deorbit burn onto your targeted site, landed vessel or partner's lander: one retro node, lit when the site is 60° ahead along your orbit, sized so that braking at 90% throttle from the brake cue stops on the flag (the cue plans the same 90%, `rsv 10%`; a vessel that cannot brake aims the impact instead). It also puts the navball on SITE and engages the full landing autopilot (`hold: Site+ auto wait`, amber), so the rest is warp with `.`; the clock stays yours. On a vessel with a chute and landing engines (a Dragon) it arms the chute before the plan, burns the deorbit on the SuperDracos, and reads `hold: Site+ auto chute` under the canopy until it cuts the chute and lands on the flag; a chute capsule with no landing engine only gets the deorbit burn. While already descending onto the site (after the deorbit fired, during a hand brake, in a hover) `p n` engages it from the current state with no new burn (footer `Site+ auto: landing from here`). `p n` again re-solves and replaces its own node, still engaged. To fly it by hand, take over with a hold key or `b`. Refused with a reason when no site is targeted, the site is on another body, you are on the ground, another burn is planted, the site is more than 1° off your track (it names when the ground brings it under you, or the latitude your orbit reaches), you have no engine, the orbit is too low for your brake (`deorbit: brake needs 66 km, orbit 50 km`: the altitude your 90% brake needs to reach the site, and yours), or you are not in a state the autopilot can land from (it names the fact). An Apollo stack is refused until it is transposed and the LM undocked: `deorbit: drop the S-IVB, then transpose (D)`, `deorbit: transpose first (D)`, `deorbit: undock the LM first (U)`; a lander still on a stage that cannot land names that stage (`deorbit: drop the Boost first (space)`); any other docked stack whose drop would take a docked vessel reads `deorbit: undock first (U)`. Each refused `p n` or `p b` press also writes a `deorbit refused:` row to the recording. At a site with several **LZs** it takes the lowest free LZ and holds it until touchdown, a retarget or Site+ off, and with none free it is refused with `Flag-1: no free LZ`. Off orbit, on a stage that lands on one engine (a dropped booster on its arc), `p n` plans a **boostback** instead (footer `boostback onto LZ-1 → 1343 m/s in 12s, stop 12 m short, entry 670 m/s`): one horizontal burn that puts the fall on the LZ, then an entry burn on three engines of nine on the way down when the fall needs one (`entry` in the footer), then the one-burn landing. It is refused with the fact when no boostback lands on the site (`no boostback lands on the site`), the stage is short of Δv (`needs 3742 m/s, stage has 2934 m/s`: the Δv of the smallest tank of the same stage that closes a plan) or the landing burn would light too high (`landing burn lights 11.8 km up`) |
| `p b` | Plant the deorbit burn only: the same one retro node, footer line and refusals as `p n` (same targeted site), with nothing engaged. Your hold, the navball and the throttle stay as they are, and the burn fires itself. Off orbit it plants the boostback and its entry burn. Hand procedure: `t`, `p b`, `tab` to `[SITE]`, `q`, coast, then `b` at the brake cue |
| `p k` | Close in on a target vessel. Close and near-matched → plants a small nudge directly, using the closest-approach numbers in the target readout. Too far apart in phase → opens the [Rendezvous Planner](#rendezvous-planner-p-k) instead of refusing. Your planes differ → names `p i` instead of planting anything. Needs a vessel target sharing your planet |
| `p p` | [Porkchop plot](#porkchop-plot-p-p) to your `t` target planet. Refuses with no target, a vessel target, or a body in your own system (your planet, its moons, or the planet your moon orbits): those are `p h` trips |
| `p` | The plan menu: every plan on one card, each with its letter. `p h` here means `p`, then `h`. A dim row would be refused now; picking it says why. `esc` closes it |
| `p r` | Refine the plan: on the coast to a body, plant a correction that brings you back to the capture height at the planned arrival, and re-size the arrival burn. The correction can point any way, lights once the vessel has had time to turn, and replaces a plane change still ahead. Before the departure burn is flown it refuses (`departure burn not flown`), and on the way to another planet it waits until you leave the SOI you departed from (`still in Earth's SOI`) |

### Vessels, staging, and docking

| Key | Action |
|---|---|
| `n` | Open [New vessel](#new-vessel-n) |
| `[` / `]` | Switch which vessel you're flying |
| `1`–`9` | Jump straight to vessel N (nothing happens if the slot is empty) |
| `space` | Drop the bottom stage (only if there's more than one), instantly, on the pad too; the STAGES box names it (`▸ S-IC (1/3) [space]`) and a flash confirms what dropped. On a bare capsule with a parachute this arms the chute instead; it opens on its own 1.8 km above the ground (at once if armed lower). On an open chute `space` cuts it, for good, and the vessel lands on its engine. A Dragon drops its trunk first, then the next press arms the chute. Refused while lit solid boosters burn (`boosters still burning`); a booster stage (the SLS solids) drops as two vessels, `<vessel>-booster1` and `-booster2`. Never parts docked vessels (`U` does): there it does nothing, says nothing, and the box shows no `[space]`; a docked vessel's own stages still drop |
| `Y` | Deploy the top carried payload as its own vessel (satellite, probe, station) while you keep flying the carrier. Asks first (there is no undo). Press again for the next one |
| `I` | Apollo transposition: flip the Service Module to the front to do the flying, leaving the Lunar Module as a nose payload (then `U` to release it). Asks first (there is no undo) |
| `U` | Undock a docked vessel: a list opens (also with only two joined) of every docked vessel but the parent, each with the port it hangs on, the newest selected; `enter` releases that vessel with whatever is docked on it and the rest stays joined. A docked vessel still sitting on its S-IVB (a CSM docked to an LM on its S-IVB) has a second row, `S-IVB only`, that releases the S-IVB by itself. On a stack shared with a friend the same list opens: the friend's vessel row releases it through the ledger as `U` always did, and a row of your own vessels says the friend releases a shared stack from their seat. The vessel you fly can leave too (the side holding it keeps your vessel, its ID, target and hold). It comes back where its hull was drawn, port to port 0.6 m apart, and parts along the seam at 0.05 m/s relative, shared by mass. You keep your vessel, its ID, target and hold. A payload batch asks first and releases every piece. From the guest's seat `U` releases your own vessel from the stack. From the owner's seat it releases your partner's vessel through the dock ledger, connected or not (an absent partner's vessel is parked as a **Parcel** and delivered, safed, when they next connect) |
| `U` (batch) | On a carrier built with two or more payloads (not vessels docked in flight), `U` asks `Release all 24 Starlink?` and releases the whole batch at once. The pieces fan out sideways like a spread deck of cards, a few cm/s apart (the card prints the step between neighbours and the top speed), the carrier recoils the other way, and you keep flying the carrier. They are named `Starlink-1`, `Starlink-2` and so on and join the end of the vessel list. Refused with `release: stack along the velocity; hold radial (q) first` when the stack points within 10° of the velocity line, forward or backward. For one orbit the batch's own pieces do not hold the 10x warp limit on each other |
| `batch` | U releases a stack of payloads at once; it is one row in the target menu. About 30 vessels per player keeps the map quick |
| `p l` | Ascent (in flight at any height, or landed, on any world: it lifts off with the vessel as it stands, so `space` first leaves a descent stage on the ground; the plane is the commanded heading's. On a world with air it rises straight up until 50 m/s over the ground, `hold: Ascent rise`, then flies a pitch program, `hold: Ascent pitch`: a small kick chosen when you start it, then the nose along the airflow up to where the nav ball turns to ORBIT (51 km on Earth), then `hold: Ascent insertion`. Started part way up, it carries on from the present flight path. On an airless world it rises for about 10 s, then noses over). Type an orbit altitude in km (the box starts at the last one you typed, else a targeted vessel's orbit, else the lowest safe orbit) and `enter`; the card gives heading, inclination and Δv aboard. `enter` again lights the engine at your throttle and the vessel steers itself: it levels off about 25 km above the lowest safe orbit (5 km on an airless world), then cuts when the high point is the altitude you typed (`cutoff  202 x 400 km`, low point first). Then it plants the finishing burn at the high point and flies it itself (`hold: Ascent coast` until it lights), flashes `cutoff  400 x 400 km` and turns itself off with the nose prograde; a first cutoff that is already round ends there. It holds the plane it started in; `↑` / `↓` turn it. While it flies the pitch is its own and `←` / `→` do nothing; in its coast, and in an ascent you fly by hand, they trim the pitch as usual. A hold key, `z` `x` `Z` `X` or `b` takes the vessel back; `p l` again asks `Stop the ascent?` and cuts the engine; in the coast it removes the planted finishing burn, while a hold key or `x` there only turns the autopilot off and leaves that burn planted. It keeps flying when you switch away, with an `ASCENT` notice (`F2` hides it). It stages by itself: once a stage's engine has cut (dry, or at its landing reserve) it drops it and lights the next, on any vessel, flashing `F9-S2: dropped F9-S1, 3 stages left`; strapped boosters drop when they are spent, and a marked booster flies home as after `space`. It never drops the payload or the stage it is flying to orbit (that one running dry ends it with `propellant depleted`). `space` still works and keeps it flying. Refused: `ascent: already in orbit`, `ascent: no engine` (a spent stage it may drop is not refused: it drops it first), `ascent: throttle 0%`, `ascent: planted burn firing`, `ascent: 174 km is below the 175 km floor` (the lowest safe orbit). Engaged late, with the speed already made, it levels the climb, gets the low point out of the air and cuts near the typed high point; one it cannot trim in 90 s is cut where it is safe. A planted burn that fires during the climb (`p c` is for after the cutoff) ends it, engine cut: `ascent off, planted burn`. With `NO SIGNAL` it takes no key and flies on. A save keeps it: after a load it carries on, engine lit, at your throttle. A dock, or the vessel changing hands in multiplayer, ends it (a planted finishing burn stays) |
| `p o` | Orbit altitude, or on a vessel with an ordinary engine the [comsat spacing list](#comsat-spacing-p-o). For an electric vessel: type an altitude in km (it starts at the last one you typed) and `enter`; the card prints the Δv, the propellant and the time at full thrust, and asks. An electric vessel (a Starlink, or the Gateway pair on PPE's xenon; a docked stack that is all yours counts) then raises or lowers its own orbit by a spiral, by itself, at any warp; ENGINE shows `▸ raise → 550 km  now 412 km  T-4d06h` and `● RAISE`, and it finishes with `raise complete, 550 km`. `p o` again while it climbs asks `Stop the raise?` and leaves it coasting where it is; `U` or dropping a stage (`space`) stops it too. On a released batch of electric satellites (the carrier or any member) `p o` asks `Spread 24 Starlink at 550 km?` instead and solves every satellite's own start, so they sit evenly round the orbit when the last arrives: the card says when the first and last start and what each climb costs, and a member's card also offers `raise this one`, which takes it out of the schedule. A `SPREAD` notice counts `arrived`, `climbing` and `waiting` and names the next start. `p o` on the carrier while the spread runs asks `Stop the spread?`: the waiting satellites are dropped, the climbing ones finish. Also refused for a spread: `spread: not in one plane` (a member more than 0.5° off the others' plane), `spread: Starlink-3 already at 550 km` (within 1 km), `spread: too slow from this orbit (87 d)` (over 60 days), `spread: not on one orbit` Refused: `raise: no engine`, `raise: orbit not round`, `raise: below the atmosphere`, `raise: not free` (landed, mid-burn, or docked in a stack with another player's vessel) |
| `u` | Hand over cargo. While docked to a stack that has a **Cargo Hold**, every cargo load your vessel carries moves into the hold, at once, one way (nothing comes back). The flash states the mass (`3.307 t cargo handed over`), or the state that stopped it: `not docked`, `no hold aboard`, `no cargo aboard`. Lowercase `u`; `U` is undock. Only the vessel's owner hands over its cargo: docked to a friend's vessel, your `u` is asked of their seat and the answer shows on your session chips |
| `alt+u` | Re-arm docking (Option+u on a Mac with Option as Meta, see MANUAL FLIGHT). After an undock a pair is held apart until their ports are more than 5 m apart or ten minutes pass (the PROXIMITY port row says `latched` while it holds), even if you fly back into the docking gate. `alt+u` clears that hold now: with a vessel targeted, just that pair; otherwise every hold on your active vessel. A pair already holding the gate starts the magnet on the next tick |
| `J` | Transfer control of a cross-player docked stack to the guest docked to it. Multiplayer only; see [multiplayer.md](multiplayer.md#docking-across-players) |
| `N` | End the flight: remove a crashed vessel (asks first) |
| `F5` / `F9` | Quicksave / quickload (`F9` asks first: a card, `enter` picks the highlighted row) to a fixed quick slot, separate from named saves. They work on the map, body info and the missions screen. See [Saves](#saves-esc--save-game--load-game) |

#### Docking

Docking is flown, port to port. Nothing fuses at a distance or by drifting
past: you bring your vessel's docking port to the other vessel's port,
slowly and straight, and the last half metre closes by itself.

- **Who has a port.** One docking port sits on the nose, the end away from the
  engine, of crewed modules and capsules, ascent stages, tugs, keepers,
  relays, stations and the Probe Sat. The Gateway's HALO has four, named axial 1
  (the nose, where PPE docks), axial 2 (forward), radial 1 and radial 2 (its
  sides, in the orbit plane). Launch vehicles, bare upper stages
  (the S-IVB, the ICPS), comsats, relay nodes and science probes have none
  and cannot dock. A lone vessel's ports are its parts'. A docked stack
  keeps every port that is still free: a Gateway with PPE on and a tug on
  radial 1 still has axial 2 and radial 2, and with PPE gone HALO takes four
  visitors. Where two vessels meet they fill the ports you aimed at on `t`
  (the one nearest your nose when you aimed at the vessel); each piece
  gets its ports back when the other leaves (a carrier with payload aboard likewise).
  Any port mates with any port. Targeting a port-less
  vessel in the Proximity view reads `no port`. The title row counts the
  vessels docked in flight: `Gateway-1 +3 docked` (a vessel as spawned, such as a
  Gateway or a Falcon 9 with its Starlinks, shows no count). The docked vessels' names
  are in the `U` list and the `t` rows, not on the map.
- **The gate.** A dock needs all three at once: the two ports within 0.5 m,
  relative speed under 0.1 m/s (port to port: a long stack turning with the
  orbit swings its port, and that counts; a pair holding still in the picture reads
  its gap times the orbit rate, about 0.03 m/s at 25 m), and the two noses within 4° of
  pointing at each other. The Proximity view shows them as the `port:`, `rel speed:` and
  `misalign:` rows, each with a `(need < ...)` reminder while you are inside
  50 m and that term fails; `misalign:` is the angle between the two axes,
  zero whenever the noses are parallel however far off the line you sit.
  `lateral:` splits the miss into up/down and left/right across the port (`↑` `↓` `◂` `▸`).
  `hold:` names the attitude you are holding, as GUIDANCE's `hold:` row does. The port line and the Centerline ring go solid green when the gate
  holds. The 50 m ring is where the close picture starts, no longer a dock.
- **The Centerline scope.** At 140x40 a framed panel in the Proximity view's
  top-right corner looks out of your own docking port along your nose. Its
  title row reads `CENTERLINE  4 m      port 3.33 m`: the disc's width in
  metres, then the port range. Your port is a dotted crosshair whose arms run
  to the disc's rim, with a tick at up, right, down and left. Their port is a
  ring 0.5 m in radius (the gate's port term), drawn where it is across your
  face: up and down, left and right, the same two numbers as `lateral:`. A
  `w` pulse (push up) moves the ring down the disc, because you went up.
  Inside the ring a `+` (the standoff cross) sits off the ring's centre by
  your nose's lean off parallel to their port axis, the two components the
  navball's `pitch` / `yaw` row reads; it reaches the ring's edge at exactly
  the 4° the gate allows, so a cross inside the ring means the alignment term
  holds. The ring is a `○` glyph under 3 cells across and carries no cross
  under 5. The disc ranges itself: its width steps through 2, 4, 8, 16, 32
  and 64 m, out when their port would leave the disc and back in when it
  would fit the next step down with room, never flickering. Beyond 64 m the
  `○` sits on the rim in the port's direction and `lateral:` carries the
  metres. `+` / `-` zoom the side picture only; the scope has no zoom, and
  the scale bar under the side picture is its own. Both hulls are drawn
  end-on as dotted circles: theirs, of their width, around the ring; yours,
  of your width, around the crosshair. Their circle goes solid while the two
  hulls are beside each other (their lengths overlap along the axis), at any
  range, for a friend's vessel too. Circles apart mean you pass clear
  moving along their axis; overlapping circles mean you will bump. When your
  nose leans, your outline stretches into a stadium toward where the bottom
  of your stack projects (stack length times the sine of the lean). The
  outlines are clipped at the rim and never change the step. Once you have
  overshot, so their port is behind the plane through yours, the ring
  becomes `◌` at any scale, the cross is hidden, and the title's range reads
  negative (`port -4.12 m`); the hulls stay. The PROXIMITY chip's `port:` row
  stays unsigned.
- **The magnet.** The tick the gate holds, a five-second pull starts. It moves
  the vessel you are flying (the active one) the last half metre onto the
  port axis and turns its nose square; warp drops to 1x, and your RCS pulses
  and attitude keys are ignored until it finishes (the `port:` row reads
  `capturing`). If the other vessel leaves the gate meanwhile, by turning or
  pulsing away, the magnet lets go and nothing fuses. Completing the pull is
  the dock: the composite stays where the lead vessel's hull was, with the
  partner drawn nose to the seam above it.
- **The PORT frame.** `tab` reaches `[PORT]` once your target has a port. There
  `q` / `e` push in / out along the port's axis, `w` / `s` up / down and
  `a` / `d` left / right across its face (RCS armed), and the main-engine `q`
  hold (`Port+`) puts your nose on the port axis, the docking attitude
  (`hold: Port+ (PORT)` on the chip). Reaching `[PORT]` turns nothing on any
  vessel; the flash reads `nav: PORT`. The navball's text row reads
  `pitch` / `yaw`: how far your nose is above or below, and right or left of,
  parallel to their port axis (the same two components `misalign:` combines).
  The arrow keys act on that same pair: `↑` / `↓` tip your nose 1° up / down
  across the port face and `←` / `→` 1° left / right (`alt` makes it 0.25°),
  on top of the hold and while the letters keep sliding you; the standoff
  cross moves with them and `|` clears them. Only one trim pair is live at a
  time: reaching `[PORT]` sets the surface trims aside (they come back when you
  leave PORT; on the pad they stay live), leaving it (or
  changing target) clears the port-face trims, and the port-face trims are
  not saved.
  The speed readout is then relative to the target and tagged `(port)`.
  `p` steps the pulse down to 0.01 or 0.001 m/s for the last metres.
- **A bad approach bumps.** Hulls that touch outside the gate (too fast, too
  crooked, or not at the ports) bounce: the pair pushes apart at half the
  closing speed, never under 0.05 m/s, and the bottom edge reads
  `bumped <vessel> at <speed>; re-approach under 0.10 m/s`. Nothing breaks.
  Hulls are flat-ended, so nose against nose only touches when the ends
  meet. A hull is as wide as its widest part's published diameter (a Dragon
  4.0 m, an RCS Tug 1.0 m, an S-IVB 6.6 m), so a slim tug can pass close by a
  wide station. Landed vessels and two debris stages never bump. Within 50 m of
  another vessel's hull (hull to hull, not stack bottom to stack bottom) warp is held to 10x, the cap a burn imposes, so hulls cannot
  skip through each other between ticks.
- **Undocking.** `U` lists the docked vessels: the one you pick is released
  where its hull was drawn, port to port 0.6 m apart, opening
  at 0.05 m/s. The pair cannot re-dock until it clears 5 m or ten minutes pass;
  `alt+u` clears that hold now.
- **Alongside spawn.** New vessel's `alongside` start puts the new
  vessel 25 m port to port ahead of your nose, pointing back at you, at your
  velocity: a straight, slow approach, outside the gate, with no bump.
- **Cargo.** A vessel with a **Cargo Hold** (a structure component, 100 kg, built
  in the VAB) receives cargo; nothing else does. Docked to one, press `u` and
  every cargo load your vessel carries moves into the hold, once, one way.
  Undock and each vessel leaves with what its stages hold. A hand-over changes
  where the mass sits, not how much there is. Across players the Dragon's owner
  presses `u`, whoever approached.
- **Across players.** Docking to a friend's vessel is the same skill: the
  approacher flies it, their hull and ports are drawn from what they last
  reported (a friend's station is drawn with its side visitors as plain
  blocks, and its `t` and PARTNERS rows list its ports with the vessels docked
  on them; an older client draws every port on the nose), and `tab` reaches `[PORT]` against their vessel too. A friend whose
  report carries no hull reads `port: unknown` and cannot be captured. See
  [multiplayer.md](multiplayer.md#docking-to-a-friend).

### Multiplayer

Full mechanics (hosting, independent time, rendezvous warp, cross-player
docking, chat) are in [multiplayer.md](multiplayer.md). The keys:

| Key | Where | Action |
|---|---|---|
| `O` | flight view | Open **Multiplayer**: one row per player with online state (`●` online, `○` offline, `◐` away), last-known system, vessel count, range (live distance; warps lock inside 35 km with relative speed (`rel:`) under 100 m/s) and time offset vs you; for the host and admins the invites follow |
| `↑` / `↓`, `k` / `j` | Multiplayer | Move through the players, then the invites (the wheel does too); `tab` jumps between the two |
| `enter` | Multiplayer | Not in a session: start hosting (`h` does too) |
| `~` | flight view | **Chat**. `enter` broadcasts, `esc` bails; a leading `@handle` sends a private line, `tab` completes the handle, and a typo refuses to send. Messages show as chips for ~30 s; nothing is stored |
| `J` | flight view | Transfer control of a docked stack to the guest docked to it (refused if they aren't in the session); from the guest seat on the map, take the stick back when the pilot has gone |
| `t` | Multiplayer | Target a player's vessel (expands to a picker when they have several in your system; `esc` backs out) |
| `v` | Multiplayer | Spectate: fit the camera to their ghost orbit and follow it. `f` returns to your own vessel |
| `s` | Multiplayer | Sync-warp forward to a player's time (forward only; a player behind you syncs to you) |
| `w` | Multiplayer | Agree to a rendezvous warp with them: commits to an encounter when one's found (a planted node's own arrival, or the current course inside 4 h), otherwise arms with no plan yet; they answer `y` on their main screen |
| `y` | flight view | Accept a rendezvous warp |
| `/` | flight view | Cancel a rendezvous warp (either side) |
| `h` | Multiplayer | Host: start hosting from single-player in place, or stop hosting (stop asks first: a card; it drops every guest cleanly and keeps progress) |
| `d` | Multiplayer | Host or admin: disconnect the selected player now. They reconnect at once with the same key (asks first: a card) |
| `i` / `r` | Multiplayer | Host or admin: mint / revoke an invite code. In the invite box `enter` keeps the typed handle and mints, `esc` cancels |
| `x` | Multiplayer | Host or admin: kick the selected player (asks first: a card with `kick`, `kick and delete vessels` and `cancel`). They are dropped now and need a new invite to return; their vessels stay saved unless you pick `kick and delete vessels`, which backs them up first |
| `p` | Multiplayer | Host only: promote the selected player to admin, or demote them |
| `F4` | Multiplayer | Host or admin: restart the server. Everyone is warned and drained with progress saved; on a self-updating host it adopts a newer release. Asks first: a card |

The key line shows the keys that act on the highlighted row plus the page's own; a key pressed on a row it doesn't apply to still answers as before. The keys that ask first (`d` disconnect, `x` kick, `F4` restart server, `h` stop hosting) sit on their own amber line. On a card, `↑`/`↓` + `enter` pick the highlighted row, `y` says yes, `n` or `esc` says no, and a click on a row picks it.

### Mouse

Click, and the wheel in every menu but the pause menu, the target menu (`t`) and the surface marks card (`F3`) (it moves the list or scrolls the page); no dragging, no scroll-to-zoom. Saves, Missions, Multiplayer, the VAB and F1 help have no clickable rows and no `[Back]`; the VAB's cards keep their mouse.

| Click | Action |
|---|---|
| `[»Burn]` (top-right) | Auto-warp on / off: to the next burn, or on the pad to the launch window, or on a descent to the brake cue (same as `;`). Shows `[■Burn]` while running, dimmed with nothing to warp to |
| `»` after `Ap` / `Pe` (NAVIGATION) | Warp to 30 s before that apsis, then drop to 1x, like `[»Burn]`; the countdown beside it takes the click too. Shows `■` while running (click again to cancel), dimmed inside the last 30 s. Only an orbit with a countdown on that apsis has one. Key: `:` |
| `[Menu]` (top-right) | Pause menu, same as `esc`: Main menu `e`, Save your game `s`, Load a game `l`, New vessel `n`, Missions `M`, Multiplayer `O`, Build a vessel `b`, Settings `t`, Help `h`, Quit `q`. Main menu autosaves the flight and opens the start menu; not there for an SSH guest or while hosting |
| Settings → **Empty readings** | What the instrument boxes do with boxes and rows that have nothing to say. **Full**: every box and row always drawn, dashes and all, TARGET included. **Tidy** (default): no TARGET box while nothing is targeted, and NAVIGATION drops its trailing dash rows while TARGET is absent. **Compact**: Tidy, plus every box drops its trailing dash rows. Rows fold from the bottom of a box only; box widths never change |
| Settings → **Recording window** | How much of a vessel's Flight Recording is kept: sim-days, default 7; older rows are dropped from the file as it is written |
| `[Missions]` (top-right) | Mission ladder (same as `M`). Flight School is on unless switched off; the Challenge ladder stays opt-in; enable it in `[Menu]` → Settings |
| A body | Move the body cursor to it (as `h` / `l`), and inspect it; the camera stays |
| A vessel | Yours: follow it with the camera, and inspect it. Another: inspect it |
| A planned burn | Open the planner for that burn (fire time kept), and inspect it |
| An orbit line | Inspect it: the line flares and a chip names whose it is (`enter` targets, `esc` clears). Your **own** orbit line instead plants a burn there |
| Empty space | Open the planner with a new burn at the nearest point on your orbit |
| A readout panel | ENGINE opens the planner; the others do nothing |
| A porkchop cell | Move the cursor there (then `enter` to plan it) |

## Readout glossary

Labels on the HUD are one plain word each, but a handful of codes are
short enough to earn their keep. This is the same block the in-game `F1`
overlay carries, so you can look one up without leaving the game.

| Code | Meaning |
|---|---|
| `fpa:` | Flight path angle: velocity above / below the local horizontal |
| `Q:` | Dynamic pressure: aerodynamic stress on the airframe, in kPa |
| `TCA:` | Time of closest approach, in a rendezvous or flyby; `> 4h` when still closing at the end of the 4 h search (approach reads `—`) |
| `TWR:` | Thrust to weight ratio: engines' thrust over vessel weight |
| `Ap` / `Pe` | Apoapsis / periapsis: height above the surface, like every altitude in the game |
| `Δv` / `Δincl:` | Delta-v / relative inclination to a target's orbital plane |
| `T-` / `T+` | Countdown convention: `T-` counts down to an event, `T+` counts up since it |
| `incl (min N°)` | On the pad: the inclination your commanded heading yields, and the Inclination Floor (your launch latitude, unsigned) it can't go below |
| `depart:` | The angle between the orbit you'd reach and the plane the world beneath you travels in: the plane you leave along |
| `Ap ↑` / `↓` | Apoapsis trend: climbing / falling; no arrow while it's steady |
| `→` | Becomes: between a current value and a planned or resulting one, wherever it appears |
| `⚠` (on a node) | The planned burn exceeds the stage's Δv budget |
| `e:` | Eccentricity: 0 a circle, below 1 an ellipse, 1 or more an escape |
| `τ in:` | Time left on the shared rendezvous coast, to the closest approach it warps to |
| `plan` | The world the planned burn's numbers are measured from, plus its node angles; landed with a target and no burn planted, the next launch window |
| `pro` / `retro` | Prograde or retrograde: which way the orbit runs, tagged on `incl:` |
| `(ORBIT/SURF/TGT)` | The frame a held direction or `nav:` reads in: orbit, surface, target, SITE or PORT (the aimed docking port's frame, see [Docking](#docking)); one spelling everywhere it's named |
| `amber (SURF)` | GUIDANCE `hold:` amber frame word differs from `nav:`; it keeps the frame it was pressed in, on purpose |
| `[MAN]` / `[AUT]` | The navball's attitude tag: MAN turns the nose at a rate-limited slew; AUT (amber) snaps it instantly. Click it to switch |
| `RCS` | Reaction control system, on the navball: amber when the RCS thrusters, not the main engine, are armed (`r` does the same) |
| `rcs` | Monoprop's own delta-v, from the RCS thrusters rather than the main engine |
| `cargo / hold` | cargo is what the vessel carries to deliver; hold is what its Cargo Hold has received (`u` hands cargo over while docked). A dash means none; 0 kg is an empty hold that can receive |
| `raise / lower` | ENGINE's node row while an orbit order runs: the target altitude, the altitude now and `T-` to arrival; `starts in` while it waits. The title carries `● RAISE` on that vessel |
| `COVERAGE` | The notice for the site or landed vessel you aimed at, or for the lunar coverage rung: `covered`, the hours of the lap its ground is linked, then the next gap (`gap in` / `gap now` with the time left / `no gap this lap`) and how many relays at that body it counts. The body is tinted green where the ground is linked this instant (`F7` or `F3` `c` switches it off). Gone when the target clears or the rung passes |
| `ground / miss / lpd` | TARGET against a site, a landed vessel or a landed ghost on your primary, while you fly. `ground:` the distance over the surface; `bearing:` true bearing to it from your sub-point (a dash when you are over it). Before that, `TCA:` replaces `lead:` with the time to your next pass over it (this lap's nearest point, the site turning with its body), and `cross:` reads how far to the side of your track the pass is, tagged `(pass)`, with `miss:` a dash. Once your path meets the ground, or a deorbit burn is planted (`p n`): `miss:` where you would stop along your track for a vessel that can brake (`+` is long, past the site; `−` is short of it), or where the impact lands for one that cannot; `cross:` how far to the side (`p l` or `R`), tagged `(plan)` until the burn is flown; `lpd:` the look-down angle to it from your forward line, the perpendicular to the nose. `range:` stays the straight-line distance |
| `boosters / core` | ENGINE's badge and throttle label, PROPELLANT's fuel row: boosters are the stage lit together with the stage above it, core is that stage above; a lone stage with a recovery place reads core too. The badge carries the group's burn clock (`T-` to its burnout, `DRY` once empty, `DRY T-` to an empty tank while no landing works, with its throttle if liquid); the throttle label reads `core:` or `boosters:` for the throttle `c` selected |
| `MECO` / `BECO` | ENGINE's badge where `DRY` reads on a stage with a recovery place: its engines cut off by themselves with the landing reserve left, `MECO` for the core, `BECO` for side boosters; `T-` counts to the cutoff (`DRY T-` instead while no landing works) and `space` still drops it. Recovery none burns to dry |
| `eng:` | ENGINE's TWR row, during the landing burn: engines lit of the stage's nine, `3/9` (`1/9` on a one-engine landing) |
| `DRY T-` | ENGINE's badge on a stage with a ship set while no landing works on the climb: time to an empty tank |
| `◉ ● ○ ◇` | STAGES pips, bottom stage first: `◉` lit (burns next; every stage of a booster group is lit), `●` fuelled and waiting, `○` spent, `◇` no tank (a pod or payload) |
| `speed` | Speed in the navball frame, named (surface) / (orbit) / (target) / (port), alongside `vert:` and `horiz:` |
| `(max N)` | The same figure at full throttle, when it differs from the current one |
| `Site+` / `Site+ auto` / `ROD` | `q` in SITE holds the guidance nose (`Site+ brake`, `approach`, `final`); `p n` flies everything (`Site+ auto wait` in amber until the brake lights, then `brake`, `approach`, `final` to touchdown; a Dragon reads `Site+ auto chute` between `wait` and `brake`); `ROD` is the descent rate `e` / `q` set under `p n` in approach and final, held by the throttle; under `p n` the arrows move the aim, under `q` they trim |
| `alt rate` | LANDING chip, the landing view: how fast your altitude changes (`-` falling) |
| `fwd vel` / `lat vel` | LANDING chip: your speed over the ground along the track you entered the view on, and across it, tagged `R` or `L` of that line |
| `aim` | LANDING chip: where the stop is aimed against the site, along (`+` long, `−` short) and across (`R` / `L`); `0 m` until you move it. Also the last cell of TARGET's miss row, only once it is set (both axes too wide: along, or across when along is 0) |
| `twr` | LANDING chip: thrust over weight at the current throttle, (max) at full; 1.00 = hover |
| `OVERHEAD` | landing view, top-right: looking down, track right, left of track up; `➤` you with a dotted ground-velocity stub and a solid pointer for the nose's lean (engine on or off), `⊙` the stop and its dashed ground trace, `⚑` the flag; the bottom bar is along-track scale, the left bar is cross scale (cross is stretched) |
| `rsv` | ENGINE's `brake at` row, the cue for a descent: the brake is planned at 90% throttle, so `rsv 10%` is the reserve left for you to add. `stop:` and the `p n` plan read the same brake |
| `heading:` / `hdg` | GUIDANCE `heading:` is the bearing you have commanded; the navball's `pitch` and `hdg` are measured, where the nose points now (they agree on the pad, and differ while the nose slews). The ball is the local horizon in every mode (blue sky, brown ground); the mode only picks which velocity the markers measure. The strip under the navball shows the same `hdg`, 2 cells per 10°. The marker of the hold you have locked blinks with the rung it sits on. `trim:` is how far ←/→ lean the nose when you fly by hand down or up off the hold, so `15° down` on a level prograde nose reads `pitch -15°`; → leans toward your heading, which lowers a prograde nose and raises a retrograde one |
| `● ORBIT READY [p c]` | Apoapsis has cleared this world's orbit floor: press `p c` to plant the circularizing burn |

## Map markers

Each marker on the map is one symbol; the colour says what kind it is. This is the same block the in-game `F1` overlay carries.

| Marker | Meaning |
|---|---|
| `➤` | your vessel in a cross, blinking your orbit's yellow and pink; other vessels and ghosts dim grey |
| `green` | the vessel you have targeted, and its orbit (`t` picks a target) |
| `Δ` | a planned burn, in the colour of the dashed orbit after it (blue, mint, amber, pink); click to edit |
| `▲` | apoapsis: the highest point of the orbit |
| `▼` | periapsis: the lowest point of the orbit |
| `◇` | ascending node: your orbit crosses your target's orbital plane going north (needs a target) |
| `◆` | descending node: the same crossing going south of the target's plane |
| `⊕` | perilune: the closest point of your pass by another body |
| `✕` | closest approach: one mark on your path, one on the target's, where you pass nearest |
| `▷` | entry: your path crosses into a body's sphere of influence |
| `◁` | exit: your path crosses back out of it |
| `⊗` | impact: where a path meets the ground, on the map and in the surface view; the path stops there |
| `⊙` | the landing view: where the powered stop ends, at `stop:`'s height above the ground |
| `⌖` | the landing view: where the computer is flying to; when it differs from the flag the `⚑` shows only inside 10 km |
| `⚑` | a flag: where a vessel touched down, in that vessel's colour; a partner's is dim (`F3` hides them) |
| `▬` | a drone ship, coloured like a flag (`F3` hides them) |
| `⚐` | a point: shipped, or yours from `p` in the target menu (`F3` hides them) |
| `☠` | a wreck: where a vessel crashed, dim (`F3` hides them) |
| `dim / red` | dim ▲ ▼ are your target's; any other dimmed marker is on the path without your burn; a red ⊗ (surface view) is a fall you cannot stop, or can stop but not land from |

## Screens

### New vessel (`n`)

Two steps: the vessel, then where it starts (body, start, launch site or
altitude, inclination, direction). **Custom…** adds a stack step between them.
Only the rows that apply are shown. `F1` here opens the NEW VESSEL help page and
`F1` / `esc` brings you back with the step, row and any typed number kept.

| Key | Action |
|---|---|
| `↑` / `↓` | Move (also `k` / `j`, the mouse wheel on the vessel step); `tab` / `shift+tab` too on where it starts |
| `/` | On the vessel step: type to find a vessel by name; `↑` / `↓` walk the matches, `enter` goes on, `esc` clears |
| `←` / `→` | Where it starts: change the row; on Altitude and Inclination step to the next stop |
| `←` / `→` at the Moon | One step past the ceiling is the frozen ellipse (1,748 x 17,409 km, 57°, 30 h); spawns slot a fifth of a lap apart |
| `enter` | Next step; on where it starts, spawn the vessel from any row |
| `0-9` / `backspace` | On Altitude, Inclination or a drone ship: a digit opens the number box; type / erase (Inclination also takes one decimal point) |
| `enter` (box open) | Keep the typed number |
| `esc` (box open) | Put the old number back |
| `RECOVER` | Pad spawn: a row for each stage that can land, where it flies home from the drop; `←` / `→` LZ (when one is within 100 km), drone ship or none |
| `RECOVER` drone ship | Type its km downrange, along the launch heading; a stage with a place set cuts off at its landing reserve |
| `RECOVER` drone ship auto | Km by payload and heading: the ship stays under the fall until the cutoff; type a km; side boosters: 250 km |
| `RECOVER` heavy | Falcon Heavy: boosters set to recover, the core holds 60% (auto) until BECO; moving the core throttle ends it |
| `esc` | Back one step, every pick kept; on the vessel step, leave without spawning |
| `f` | Vessel step: show every system's vessels / only this system's |
| `a` / `x` / `d` | Stack step: add the picked part / remove the top stage / cycle the dock seam, the nose payload (`←` / `→` pick the part) |

- **Vessels** are grouped by category and filtered to the current system's
  scale class by default; `f` on the vessel step toggles the filter to show every
  system's vessels. Pick **Custom…** to build a quick stack from whole
  modules, or one of your **saved designs** (listed after Custom…) from the
  [VAB](#vehicle-assembly-building-esc--build-vab).
- **Inclination** (circular orbit only) is typed the same way as altitude,
  with a decimal point allowed. Outside the box `←` / `→` step 1°. It runs 0°
  to 180°; above 90° is retrograde. It starts at 51.6°, the default vessel's
  orbit and plane, so a default spawn is a partner you can rendezvous with
  without a plane change.
- **Altitude** is typed, not picked from a list: a digit opens the box,
  `enter` keeps the number, `esc` discards what you typed without closing the
  form. `enter` outside the box launches.
- Outside the box, `←` / `→` step through altitudes derived from the body
  itself: a floor a safe margin above its atmosphere (or 25 km with none), a
  couple of round waypoints, geostationary where the body has one, and a
  ceiling before you'd lose its gravity's grip. They hold at either end
  instead of wrapping. Type past either end and the number is moved back in
  range with a line saying by how much and why.
- A body too small to hold any orbit (Phobos, Deimos) still lists as a place
  to land, not to orbit: `enter` is dead there while Start is `circular orbit`.

### Maneuver planner (`m`)

| Key | Action |
|---|---|
| `↑` / `↓` | Move through the fields (Mode, Fire at, Δv, Throttle, Iterate), then the planned nodes and **+ new node**, and round |
| `tab` / `shift+tab` | Move through the fields only |
| `←` / `→` | Change the field you're on (direction / when / refine) |
| `pgup` / `pgdn` | Scroll the planner's column when the screen is too short to show all of it |
| `space` | Toggle the refine option when you're on that field |
| digits / backspace | Type a Δv or throttle value |
| `enter` | On a planted node: load it for editing. On **+ new node**: start a fresh one. Anywhere else: plant the burn |
| `esc` | Cancel and go back |
| `ctrl+D` | Delete the node under the cursor, or the one you're editing |
| `ctrl+K` | Clear every planned burn for this vessel |
| `c` | Refuses: clear-all is `ctrl+K` now, not this key |
| `p` | Open the plan menu; the plan you pick returns you to the map |

The **Plan Cursor** is the highlighted row under **Planned nodes**: below the fields
`↑`/`↓` move it, the header names which node it's on ("Burn plan, node 2 of 3"), and
**Projected orbit** always shows the orbit *after that node*, never a leftover
draft from an earlier edit. The list ends in a blank **+ new node** row; with
the cursor there or on a field, **Projected orbit** shows the form's own draft
instead, labelled as such. A node whose Δv is more than the vessel can currently afford still
plants (you may be about to refuel, stage, or dock a tug), but its row
carries a `⚠ exceeds budget by …` marker so it never comes as a surprise
(the map's ENGINE box shows the same thing as a bare `⚠` on its title row, beside the `+N [m]` queued count,
with the words in the F1 readout glossary).

Below the planned nodes, **Quick plans** lists the same seven one-key planners as
the map; whichever ones aren't legal right now (no target, no vessel target,
no planted transfer, …) are dimmed, not hidden. Pressing
a dimmed one's key says why.

- The Δv you enter sets the burn's length automatically; vessels with no
  engine fall back to an instant nudge.
- **When** fires at a set time or at the next high point, low point, or
  orbital-plane crossing.
- **Throttle** is saved per burn, so changing your live throttle while
  coasting won't slow a burn you've already planned.
- **Refine** spends a little extra Δv to make up for the fuel lost steering
  and fighting gravity during a long burn, so you end up where an instant burn
  of the same size would have put you. Leave it off for short burns; turn it
  on for low-thrust vessels or big burns.
- The preview updates the resulting orbit as you edit.
- The Δv budget line shows what the whole plan leaves you, not just what the
  vessel has: `Δv 6129 / 7064 m/s (2217 m/s after plan)`, with thrust and Isp after it.

### Porkchop plot (`p p`)

| Key | Action |
|---|---|
| `←` / `→` | Move the departure-day cursor |
| `↑` / `↓` | Move the travel-time cursor |
| `enter` | Plan the transfer for the selected cell |
| `o` | Transfer options: number of laps, prograde/retrograde, short/long path (`n` / `r` / `b` cycle them). Closing re-draws the grid |
| Click a cell | Move the cursor there (then `enter` to plan) |
| `esc` | Back to the map |

The cursor opens on the cheapest cell. A `·` marks cells where no transfer was
found; `enter` does nothing there.

### Rendezvous Planner (`p k`)

A notice on the map, not a separate screen (it holds keyboard focus while
open, so it never shrinks or gets tucked away). It opens when `p k`'s small
nudge isn't enough to close on your target (too far apart in phase) but your
planes already match. Opening it drops warp to 1x (the clock keeps running).
Pick the Rendezvous Orbit: their orbit, yours, or the crossing (you coast to
the point where the two orbits meet and burn there); then pick a lap count on
the **Lap Ladder** for that orbit, more laps for less Δv but a longer
wait. Every row shows its own `burn T-` countdown (about 5 minutes out by
default, so the row stays valid while you read it) and its `wait` from now;
Enter plants exactly the row you read, and `;` afterwards warps to the burn.
A row whose burn time passes before you press Enter refuses; press `k` to re-solve the rows from now. Unaffordable or unsafe rows still show, dimmed, with the reason,
rather than being hidden.

Round orbits of different sizes (say you at 500 km and your partner at 700 km) work too: one burn at the row's burn time puts you on a transfer that reaches their altitude, and the row times the rendezvous at that crossing, the lap count later. Raising burns prograde and lowering burns retrograde (lowering rows are often unsafe, since the transfer dips below your orbit). A stretched orbit on either side is refused with `circularize [C] first`. Orbits within about 0.01% of each other's radius count as the same size.

Once you plant a row, the TARGET box's last line reads the plan (`plan:` the arrival countdown, `miss:` the predicted separation) instead of the 4 hour closest-approach search, from planting until the planned arrival passes (also after the burn has fired).

| Key | Action |
|---|---|
| `←` / `→` | Walk the Rendezvous Orbit: their orbit / your orbit / the crossing |
| `↑` / `↓` | Walk the Lap Ladder |
| `enter` | Plant the highlighted row's burn |
| `k` | Re-solve every row from now (after a row expired) |
| `esc` | Close without planting |

While the picker is open it holds the plain arrows, so the flight trims and the pan are unavailable until you plant or press `esc`.

"Your orbit" computes a plan for your *target*, not you, since this
session has no way to plant a node on someone else's vessel, planting there
is a later slice; the row still shows what that burn would cost.

### Circularize (`p c`)

Off the climb, `p c` opens a card on the map that rounds the orbit off at its high
point (a prograde burn) or its low point (a retrograde burn, which also captures
you on a flyby). The orbit round the body you are in now is the one it reads.

```
Circularize  150 x 400 km
▸ high point  400 km  +72 m/s   in 32m
  low point   150 km  -73 m/s   in 1h17m
```

On a flyby the high point is dimmed and the card opens on the low point:

```
Circularize  flyby, low point 100 km
  high point  none (escape path)
▸ low point   100 km  -811 m/s  in 2h06m
```

`↑` `↓` pick a row, `enter` plants it, `esc` closes without planting. A row that
cannot be planted is dimmed with its reason in place of the numbers: `inside the
air`, `below the ground`, `none (escape path)` or `already round`; `Enter` on it
does nothing (with both refused the card offers only `esc`). The burn is centred on its point and ends when the orbit is round
at that altitude, so a long capture burn still ends round. `p c` again replaces
the planted burn; it never stacks. A low point exactly at the atmosphere cutoff
can be planted; one below it is refused.

### Comsat spacing (`p o`)

On a vessel with an ordinary engine, `p o` opens a list on the map that moves it
one slot round its own orbit, so a comsat carrier can release the next one there
with `Y`. The orbit you are in is the ring; there is no altitude to type.

```
Comsat spacing  period 1h35m30s
  ← 3 satellites, 120.0° apart →
  laps  phasing period        Δv     time
     1  2h07m20s         1271 m/s  2h07m
     2  1h51m25s          724 m/s  3h42m
▸    3  1h46m06s          506 m/s  5h18m
     5  1h41m52s          316 m/s  8h29m
    10  1h38m41s          163 m/s  16h26m
  1013 m/s in all
```

A row is one slot: the period the first burn goes to, the Δv of both burns, and
the time from the first to the second. The last line is that row for the whole
ring. The satellite count opens on the comsats aboard plus the ones this carrier
already released on this orbit.

`enter` plants two burns, the first about 10 minutes out. Each ends when the
orbital period reaches its target, and ENGINE shows the two while it burns
(`▸ Prograde, period 1h38m12s → 1h46m06s`). The second brings you back to the
period of the ring, so every comsat you release comes out on the same one.
Pressing `p o` again before the first burn replaces the plan.

| Key | Action |
|---|---|
| `↑` / `↓` | Laps to the next slot: more laps cost less Δv and take longer |
| `←` / `→` | Satellites in the ring |
| `enter` | Plant both burns |
| `esc` | Close without planting |

A row you cannot fly is dimmed: `(unaffordable)`, or `(leaves Moon's reach)` when
the phasing orbit climbs out of the body's influence. The list does not open
with `spacing: orbit not round: circularize [C] first` (eccentricity above 0.01),
`spacing: no engine`, `spacing: not in orbit`, `spacing: burn in progress`,
`spacing: docked with another player's vessel`, or
`spacing: second burn still to come` (between the two burns).

### Vehicle Assembly Building (`esc → Build a vessel`)

Design a custom vehicle from fine parts and save it to launch later. You
compose **components** (engines, fuel tanks, command cores, antennas,
structure) into stages, stack the stages, and read a live **Δv / TWR / mass**
panel as you go. Saved designs are global across games and show up in the
New vessel list (`n`) alongside the built-in vessels.

The page has three columns, **Parts** (with **Inspect** under it), **Vehicle,
top to bottom** and **Picture**, under a line with the design's name, Σ Δv, mass
and TWR. Only the focused column's cursor is bright. **Picture** draws the
rocket you are building, with the stage under the cursor marked (`▸ S2`). It is the same drawing the pad shows
in the launch view. A stage you built from parts is drawn too: its height and
width come from its mass (a heavier stage is a taller block) and its colour from
its fuel (kerolox terracotta, hydrolox ice blue, hypergolic khaki, solid mauve,
no propellant grey); two neighbours of one fuel are shaded apart. On a narrow
terminal the picture stands under the stage list, and is dropped when the list
needs the rows.

Editing happens **in place** on the vehicle rows, the same idiom as the
maneuver form. The VAB opens focused on the vehicle column with the cursor on
a fresh stage's `engine` placeholder, and `←` / `→` cycles that row's part.
You rarely need the palette: `←` / `→` to pick an engine, `↓` and `←` / `→`
for a tank, `+` / `-` for the count, done.

| Key | Action |
|---|---|
| `tab` | Other column (palette / vehicle) |
| `↑` / `↓`, `k` / `j` | Move the cursor in the active column (the wheel does too) |
| `pgup` / `pgdn` | Jump section: previous / next tier or kind section in the palette, or previous / next stage in the vehicle column |
| `/` | Find: type part of a name (or an ID) and the palette narrows as you type; `esc` clears it and puts the whole list back, `enter` closes the find row and keeps the filter. While it is open every key types, so `?` and the global keys do not fire |
| `←` / `→` | Change part: swap the selected row's part within its kind (engines on an engine row, tanks on a tank row). On an empty stage the placeholder rows cycle from nothing through the catalog. Does nothing on a stage header or in the palette |
| `a` | Add the selected part, subassembly or component: a catalog part becomes a new whole stage directly above the cursor's stage and the cursor moves onto it; a subassembly lands whole with its marks (a payload block with a payload seam under it); a component joins the current stage |
| `n` | Start a new empty stage on top |
| `x` | Remove one of the component group under the cursor, or the whole stage when on a stage header or the stage is empty / a catalog part |
| `+` / `-` | Count: raise / lower the count of the component group under the cursor (`×N`) |
| `[` / `]` | Move the cursor's stage down / up in the stack |
| `y` | Copy stage: duplicate the stage under the cursor, marks included (not the booster mark, there is one booster group per vessel) |
| `enter` | **Open part into pieces** (crack open): the catalog part under the cursor (a stage header) becomes editable components, no undo key, so you can start from an S-IVB or a Falcon booster and tweak it. A flash shows the Δv change; parts with no decomposition stay whole |
| `d` | **Payload from here up** (dock seam): toggle a seam below the stage. Everything above the seam becomes a nose payload released with `Y` (deploy, one at a time) or `U` (undock all) instead of staging; mark several seams for several payloads |
| `c` | **Drops with stage below** (fuse): toggle a fused decouple. The stage drops together with the group below it on one staging press. Refused on a booster stage (`boosters drop alone`) |
| `b` | **Lights with stage above**: toggle the booster mark. This stage lights together with the stage above it on `b` in flight and is the vessel's boosters; the header reads `· lights with S2`, and Σ Δv and TWR follow the pair. Refused with `nothing above` on the top stage, `one booster group` under another mark, and `boosters drop alone` on a stage in a `c` group. The mark saves with the design and with a subassembly |
| `t` | **Δv goal**: set a session **Σ Δv target**. The fact line reads `current / target (delta)`, and with a tank row selected a hint shows how many of that tank close the gap (`+2 → Σ ≈ 9280 ✓`) or that it's unreachable |
| `s` | Name and save the design. A name another design has opens a card, `replace "name"?` (capitals and punctuation ignored); saving the design you have open does not ask |
| `S` | Save from here up: the cursor's stage and everything above it, named, as a **subassembly**. The card shows the name, the role (`←` / `→` flips payload or stage; payload when the bottom stage was marked `d`) and the stages saved with their marks. It joins the palette's `· subassembly ·` section; `Comsat`, `LM` and `CSM+LM` ship there |
| `o` | Open a saved design, one of your subassemblies, or a built-in vessel to start from. The list has three groups, `YOUR DESIGNS`, `SUBASSEMBLIES` and `BUILT IN` (every catalog vessel, in catalog order), and scrolls with the cursor or the wheel; `/` finds by part of a name (`esc` clears). `enter` loads the highlighted row; a built-in opens unsaved (the name reads `(unsaved)`, payload seams in place) and `s` saves it under a new name. With unsaved edits a card asks first, `Open "name"?`, on `keep editing`. `x` opens a card, `Delete design 'name'?` or `Delete subassembly 'name'?`, on `keep it`; on a built-in it says `built-in vessels can't be deleted` |
| `enter` in a box | Name box: keep the typed name and save. Δv goal box: keep the typed Σ Δv. S card: keep the typed name and save the subassembly; a name already taken asks first (`replace "name"?`). `esc` cancels any of them |
| `esc` | Back to the menu the VAB was opened from. With unsaved edits a card asks first, `Leave the VAB?`, on `keep editing`; `ctrl+C`'s quit card says `discards the unsaved VAB edits` |

Rules the VAB enforces:

- A stage holds **one fuel chemistry**. The engine row leads: cycling the
  engine with `←` / `→` can cross chemistries (the stage is briefly flagged),
  and the tank rows then cycle only the new chemistry, so one `←` / `→` per
  tank repairs the mix. Adding a mismatched part with `a` is rejected outright.
- **Cargo Hold** is a structure component (100 kg). A stage that holds one reads
  `· hold` on its header and `hold: yes` in Inspect; a vessel with a hold
  anywhere in its stack can receive cargo handed over with `u`.
- Multiple engines in one stage combine honestly: thrust adds, effective Isp
  is the thrust-weighted blend.
- Soft warnings flag the usual snags (no engine, no command source, lift-off
  TWR below 1) but never block saving. A design with no command source gets a
  probe core on spawn.

Designs are stored as portable files under
`$XDG_CONFIG_HOME/terminal-space-program/designs/` (typically
`~/.config/terminal-space-program/designs/`); copy one into the sibling
`loadouts/` overlay dir to share it as a mod.

### Missions ladder (`M`)

One list, **Flight School** and then **Challenges**, each heading with its own
progress count: `●` the active mission, `○` open, `⚿` locked (with what it
needs), `✓` done, `✗` failed. The highlighted mission's steps show beside the
list, every step's text in full; `●` there is the active mission's current
step. The cursor only reads: it never changes which mission is active, and the
screen opens on the active one. A program that's off shows `turn on` under its
heading. Flight School is on by default; if you'd rather fly unguided, `M`,
`1`, `esc` switches it off for good (the same toggle lives in Settings).

| Key | Action |
|---|---|
| `↑` / `↓`, `k` / `j` | Read another mission (the wheel does too) |
| `pgup` / `pgdn` | Scroll the steps, on a screen too short to show them all |
| `1` | Turn Flight School on / off |
| `2` | Turn the Challenge ladder on / off |
| `esc` | Back to where you opened it |

### Saves (`esc → [Save your game]` / `[Load a game]`)

One browser for every save: your named saves plus the managed quicksave
(`F5`) and the three rotating autosaves, newest first, with when it was
saved, the in-game date, and the vessel you were flying. `[Save your game]` opens
it for saving (with a `New save` row), `[Load a game]` for loading.

A solo launch opens on the [start menu](#start-menu); Continue resumes the
newest autosave. A `--serve` host resumes it without asking.

| Key | Action |
|---|---|
| `↑` / `↓` | Move the save cursor (the wheel does too) |
| `/` | Find by name or vessel as you type, capitals ignored. `↑` / `↓` and `enter` work on the matches, `esc` clears |
| `enter` | Loading: load the save (asks first). Saving: `New save` prompts for a name (prefilled with vessel + in-game day); an existing named save asks first |
| `enter` in the name box | Keep the typed name and save; a taken name asks first; `esc` cancels |
| A card | Opens with `cancel` / `keep it` selected: `↑`/`↓` + `enter` pick a row, `y` the first, `n` or `esc` the way out. A click on a row picks it |
| `d` | Delete the highlighted save (asks first; works on quicksave and autosaves too) |
| `r` | Rename a named save, to a name no other save has. Quicksave and autosave slots are managed and can't be renamed or overwritten by hand |
| `esc` | Clears a find, else back to the menu |
