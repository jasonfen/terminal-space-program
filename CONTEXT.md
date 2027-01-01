# Terminal Space Program

A terminal-native orbital-mechanics rocket simulator: a single Go binary running
a Bubble Tea TUI over a patched-conic physics core. This glossary defines the
domain language shared by the simulation, the TUI, and the planner.

## Language

**Vessel**:
A craft in the simulation — the thing flying through space, performing burns,
and being targeted by the camera. Each Vessel has its own state (position,
velocity, mass, stages, target binding, nav mode). The slate of Vessels is
held by `World.Crafts`; exactly one is the Active Vessel at any time.
_Avoid_: Spacecraft, Craft, Ship, Rocket. The Go type is currently named
`Spacecraft` and field shorthands say `Craft` (`Crafts`, `ActiveCraftIdx`,
`FocusCraft`); these are legacy and should drift toward `Vessel`.

### Vessel construction & lifecycle

**Loadout**:
A template/recipe for a Vessel — `ID`, `Name`, `Role`, `Glyph`, `Color`,
and a list of Stages. The catalog (`internal/spacecraft/loadouts.go`) of
designs the player picks from at spawn time; `NewFromLoadout` instantiates
a Vessel from one. Loadouts also carry per-vehicle tuning like
`SlewRateDegPerSec`.
_Avoid_: Template, Blueprint. (**Design** is now a *distinct* noun — a
player-saved VAB vehicle, v0.24 / ADR 0029 — so don't call a built-in Loadout
a Design.)

**Stage**:
One decoupleable propulsion module on a Vessel. Convention: `Stages[0]` is
the *bottom* stage (the next to be jettisoned, and what the chute, legs and
drag are read from; its engine is the one flown unless an inert stage sits
under a powered one, see **Lit Stage**) and `Stages[len-1]` is the *top* stage (the player's "core" — the only one
left after every lower stage has been decoupled). Carries dry mass, fuel
mass/capacity, thrust, Isp, and ballistic coefficient. **Staging** is the
act of jettisoning `Stages[0]`; the popped stage spawns as its own passive
Vessel. Single-stage Vessels can't be staged (no-op + status flash). A
Stage may be marked **Lit With the Stage Above** (see **Booster**).
_Avoid_: Booster (one kind of stage, not all stages), Tank, Section.

**Lit Stage**:
The stage a Vessel is flying with: the lowest **Stage** with an engine, or
the bottom Stage when none has one. The engine, its tank and its thrusters
are the lit stage's; the bottom Stage (`Stages[0]`) is what `space` drops
and what the chute, legs and drag are read from. The two are the same on
every catalog vessel, and differ on any VAB stack with an inert stage
under a powered one. When the lit stage is a **Booster** stage, the stage
above it is lit too: the **Lit Set** is the lit stage plus each stage
above it while the one below is marked **Lit With the Stage Above**.
The Vessel's thrust is the set's sum and its Isp the thrust-weighted
blend (`Isp_eff = ΣF_i / Σ(F_i / Isp_i)`, as **Aggregation**); each lit
tank drains at its own rate. On screen: a `◉` pip in STAGES for every
stage in the set; the `▸` name is still the bottom stage (ADR 0058).
_Avoid_: Active stage (ambiguous with the active Vessel), Firing stage
(the old name for the bottom stage), Engine stage, Parallel stage (say
Lit Set).

**Booster** / **Core** (ADR 0058):
Role words for the two halves of a **Lit Set**. The **Booster** stage is
the one marked **Lit With the Stage Above**; the **Core** is the stage
above it. A solid booster (`FuelType` solid) runs at 100% from ignition
to burnout and cannot be throttled, cut, relit or dropped while lit
(`space` refuses: `boosters still burning`); a liquid booster has its own
throttle (see **Throttle Target**) and drops any time, shutting down on
separation. Dry boosters stay attached until `space`. A booster stage
models a pair: its drop spawns two passive Vessels named
`<vessel>-booster1` / `-booster2`, each half the stage; a liquid pair's
halves keep their remaining fuel and their legs (`CanSoftLand`) for a
later recovery (ADR 0064, #726). On screen:
ENGINE's title badge (`· boosters T-1m02s`, `· boosters DRY`,
`· boosters 100% T-1m47s`) and the throttle row's label (`core:` /
`boosters:`). Stage names (`SRBs`, `Core`, `Side Boosters`) stay on
STAGES and the drop flash; the catalog's `booster` *tier* is a palette
grouping, not this. The Falcon Heavy's pair (`fh-boosters`, "Side
Boosters", ADR 0064) is two `f9-s1` summed over a plain `f9-s1` core.
_Avoid_: Strap-on, Side stage, SRB (one kind of booster), Sustainer (the
tier word), Side cores (SpaceX's own word is "side boosters").

**Lit With the Stage Above** (ADR 0058):
The mark that makes a Stage a **Booster**: authored on a Loadout's part
reference (`lit_with_above`), toggled in the VAB with `b` on the lower
stage (header tag ` · lights with S2`), copied onto the Stage and saved
with it. Absent means the stack is serial, as every unmarked vessel is.
One marked stage per Vessel; a marked stage cannot also be in a
**Decouple Plan** group.
_Avoid_: Parallel flag, Asparagus, Crossfeed (not modelled: tanks never
feed each other).

**Throttle Target** (ADR 0058):
Which throttle the six throttle keys move: `all` (the core, and the
boosters follow it), `core`, or `boosters`. `c` cycles it and flashes
the new target (`throttle: core`). Snaps back to `all` when the boosters
drop and on load; never saved. On a Vessel with one throttle (every
Vessel without a liquid **Booster**) `c` flashes `one throttle` and does
nothing. `x` zeroes the target; `b` cuts every liquid engine whatever
the target.
_Avoid_: Throttle mode, Engine group selector, Selected engine.

**Surface Staging**:
A **Staging** event performed while the Vessel is **Landed** — the
player decouples the bottom stage on the ground rather than in flight.
The canonical case is the 2-stage Lander: with the Vessel sitting on
the surface, jettisoning the descent stage (`Stages[0]`) leaves it as
a **Landed** *passive* Vessel (intentionally-abandoned hardware, not
**Crashed**) at the same surface point, while the ascent stage
(`Stages[1]`, now the new bottom) becomes the player's active core for
return-to-orbit. Distinct from orbital Staging only in spawn placement:
the jettisoned stage is pinned to the surface (co-rotating via the
landed integrator) instead of nudged onto a retrograde inertial offset.
A Landed Vessel is never auto-fused by proximity (the dock check skips
any pair where **either** craft is Landed), so the shed descent stage
and the parked ascent stage don't re-merge — neither while both sit on
the ground nor at the moment the ascent ignites and lifts off while
still co-located with the descent.
_Avoid_: Surface decouple, Ground staging, Lander separation.

**Decouple Plan**:
An optional per-Loadout, bottom-up list of group sizes describing how
many contiguous bottom Stages each **Staging** press releases as a
single craft. Default (absent) is all-ones — one Stage per press, the
historical behaviour. The Apollo Stack declares `[1, 1, 1, 2]` (ADR
0009): drop S-IC, S-II, S-IVB individually to reach the
pre-transposition stack `[Descent, Ascent, SM, CM]`, then the trailing
`2` releases the LM (Descent + Ascent) as a single 2-stage craft. The
plan is copied onto the Vessel at spawn and consumed positionally (each
press pops the next entry's worth of Stages and advances). A released
multi-Stage craft inherits **no** plan, so its own internal boundaries
are ordinary single-Stage separations — the extracted 2-stage LM later
**Surface Stages** its descent Stage alone with no special-casing.
The trailing `2` is what makes the **canonical manual flip** work: it
drops the whole LM as one craft, leaving the `[SM, CM]` core firing the
SPS, ready to slew and re-dock. Staging the LM one Stage at a time
(the bug from the `[1,1,1]` interim) would strand the Descent and split
the lander. The one-shot **Transposition** key (`I`) is the alternative
at the same `[Descent, Ascent, SM, CM]` state: it reorders to `[SM, CM,
Descent, Ascent]` and registers the LM as a docked **nose payload** that
**Undock** releases (clearing the unconsumed trailing `2` so the core
doesn't later pop as a group). The mission survivor is the **Command
Module**, not the fused CSM.
_Avoid_: Decouple group, Staging sequence, Separation script.

**Nose Payload Plan**:
The spawn-time, top-release counterpart to the **Decouple Plan**: a
bottom-up list naming how many contiguous *top* Stages of a custom build
or **Loadout** form each docked **nose payload**, ordered top-down. At
spawn the builder splits the stack at each **Dock Seam** entry, builds
the carrier core and each payload as separate Vessels, and **Docks** them
into a ready **Composite** — so a player-assembled CSM+LM spawns *already*
in the post-**Transposition** shape (SM firing core, LM an **Undock**-able
nose payload), with no flip to fly. Where the Decouple Plan releases
bottom Stages via **Staging**, the Nose Payload Plan pre-assembles the top
group(s) and hands release to **Undock** (in-flight docking composites) or
**Deploy** (carried payloads — v0.23 / ADR 0028). Default (absent) ⇒ a
plain linear Vessel, the historical custom-build behaviour. A multi-entry
plan (e.g. `[1,1,1]`) assembles a **Payload Stack** — a carrier with N
stacked docked payloads; a single-entry plan is byte-identical to v0.14
behaviour.
_Avoid_: Payload plan, Top decouple plan, Reverse staging.

**Dock Seam**:
The marker in the spawn configurator's stack list that designates the
contiguous top group as a docked **nose payload** (the editor-side
expression of the **Nose Payload Plan**). A pre-seamed **CSM+LM** module
pick drops the four Apollo Stages `[SM, CM, Descent, Ascent]` with the
seam set between `CM` and `Descent`, so the spawned Composite fires the
SM and carries the LM as an Undockable payload.
The player-facing words (VAB key list, F1) are **payload from here up** (`d`).
_Avoid_: Payload boundary, Split point, Stack divider.

**Part**:
The normalized, data-authored catalog stage (`internal/spacecraft/catalog.go`,
ADR 0026): one **Part** materializes into one runtime **Stage** via `ToStage`
at spawn, and a **Loadout** references Parts by ID rather than inlining Stage
literals. A Part is **atomic** when its scalar stats (dry mass, fuel, thrust,
Isp, …) are authored inline, or **composed** when it instead declares a
`components` list and its stats are **derived by Aggregation** at load time
(v0.24 / ADR 0029). The two are indistinguishable downstream — both become one
flat Stage — so the runtime never knows which it was; today's whole catalog is
atomic, so the migration to composability cost zero changes. Embedded + user
overlay catalog files supply Parts (user wins on ID).
_Avoid_: Stage (a Part *becomes* a Stage, but a Part is catalog data, a Stage
is runtime state), Component (the finer noun below), Module.

**Component** (v0.24 / ADR 0029):
The finest catalog noun — one level below a **Part**. A composed Part lists
Components by ID; **Aggregation** collapses them into the Part's flat scalars.
Five **Component Kinds** ship: **engine** (thrust / Isp / fuel type), **tank**
(fuel capacity / fuel type), **command-core** (a control point — crewed or
probe — plus optional soft-land / parachute), **antenna** (direct / relay +
range), and **structure** (inert dry mass: adapters, fairings, ballast; this
kind includes the **Docking Port** component, 50 kg, whose port rides
**Aggregation** onto the Stage, and the **Cargo Hold** component, 100 kg, whose
flag rides it the same way). The **VAB** composes vehicles from Components. **NB:** this is a *different* noun
from a **Docked Component** (an element of a **Composite**) — see Flagged
ambiguities.
_Avoid_: Part (a Component is finer — many compose one Part), Docked Component
(unrelated — that's a composite element), Module.

**Aggregation** (v0.24 / ADR 0029):
The load-time pass that derives a composed **Part**'s flat **Stage** scalars
from its **Components**: dry mass and tank capacity are **additive** (Σ);
multiple engines combine honestly — thrust adds (`Thrust = ΣF_i`) and the
effective Isp is the **thrust-weighted** parallel-engine blend `Isp_eff = ΣF_i
/ Σ(F_i / Isp_i)` (exact for a single fuel pool); command-source and antenna
attributes ride up. A stage holds **one fuel chemistry** — a mixed-chemistry
Part is a catalog warning and the VAB rejects it in the editor — which keeps
the single-`FuelMass`-pool runtime and the burn integrator untouched.
_Avoid_: Composition (the act, not the math), Summing (only mass/capacity sum —
Isp is thrust-weighted, not summed).

**Vehicle Assembly (VAB)**:
The in-game builder screen (`internal/tui/screens/vab.go`, v0.24 / ADR 0029),
reached from the pause menu (`Esc → [Build a vessel]`). The player composes
**Components** into stages, stacks stages into a vehicle, marks **Dock Seams**
(N **Nose Payloads**) and fused decouple groups (**Fuse**, player-facing **drops with stage below**, `c`), and reads a live **Δv / TWR /
mass** line — then saves the result as a **Design**. Like every screen it
reads shared state and routes mutations elsewhere; here it owns the **Designs
Store** I/O directly (designs are app-managed catalog data, not World state).
Since v0.25 / ADR 0032 the editing model is **In-Place Row Editing** (below):
the screen opens focused on the vehicle column with the cursor on a fresh
stage's **Placeholder Row**, and common edits happen on the rows without
visiting the palette.
_Avoid_: Editor, Configurator (that name belongs to the New vessel quick stack
builder — coarser, whole-modules-only, not persistent), Workshop.

**In-Place Row Editing** (v0.25 / ADR 0032):
The VAB editing idiom — the maneuver-form pattern (`tab` moves focus, `←/→`
changes the focused field's value) applied to the kind-folded vehicle rows.
`←/→` **swaps the selected row's Component within its kind** (cycle engines on
an engine row, tanks on a tank row); `tab`/`shift+tab` is the sole column
switch. The bag model and **Design** schema are unchanged — only the
interaction over them.
_Avoid_: Slot form (rejected — a strict 1-engine+1-tank form can't hold the
honest multi-engine cluster), Modal picker.

**Chemistry Leader** (v0.25 / ADR 0032):
The rule that resolves the tank↔engine chemistry deadlock during **In-Place
Row Editing**: the **engine row cycles ALL engines** and so *leads* the stage's
fuel chemistry; **fuelled (tank) rows cycle compatible-only**, following the
engine. A chemistry-crossing engine swap lands and leaves the stage
soft-invalid (the **Aggregation** mixed-fuel warning) until each tank row is
re-cycled to the new chemistry — one `←/→` per tank. The `[a]` add path still
rejects mismatches outright.
_Avoid_: Permissive cycling (rejected — tanks would spend most of the cycle
invalid), Whole-stage rechem key.

**Placeholder Row** (v0.25 / ADR 0032):
A synthetic `engine —` / `tank —` prompt row the VAB shows on a stage missing
that propulsion kind, so `←/→` fills it in from nothing through the catalog
with no palette trip. A truly-empty stage shows both; once one propulsion kind
is present the *other* stays prompted; a non-propulsion (structure/core-only)
stage shows none. Modeled as a **vabGroup** with an empty `compID`; not a real
Component until picked.
_Avoid_: Empty slot, Ghost part.

**Crack-Open** + **Vab Seed** (v0.25 / ADR 0032):
Crack-Open is the `enter`-on-a-catalog-stage-header action that converts an
atomic catalog **Part** into its editable seed **Components** in place (seam /
decouple flags ride along), with a flash showing the honest Δv delta. The player-facing words are **open part into pieces** (`enter`). The seed
is a **Vab Seed** — an optional `vab_seed` component-ID list on a **Part** that
is **seed-only and never stat-bearing**: **Aggregation** reads `components`,
never `vab_seed`, so the part keeps its authored scalars and loadouts / budget
evals / golden tests are untouched by construction. The cracked aggregate may
differ from the part; that delta is shown, not hidden.
_Avoid_: Decompose (implies the part's *stats* come from the seed — they never
do), Explode.

**Σ Δv Target** (v0.25 / ADR 0032):
A session-only vehicle-level Δv goal (`t`), not persisted into a **Design**.
The stats strip renders `current / target (delta)`; with a tank row selected a
**hint** shows the count of that tank to add to close the gap (`+2 → Σ ≈ 9280
✓`) or reports it unreachable. Computed against whole-stack Σ (adding a tank to
one stage lowers every stage below it). A hint, deliberately not a solver.
_Avoid_: Optimizer, Solver (there is no engine suggestion or multi-variable
solve).

**Design** (v0.24 / ADR 0029):
A saved custom vehicle built in the **VAB**: a **Loadout** plus the **composed
Parts** it references, serialized as a self-contained catalog fragment. A
Design is **catalog data, not save state** — global across games, no
save-schema bump — and lives in the **Designs Store**. At spawn it resolves
against the live catalog into a flyable Loadout (composed Parts aggregated,
atomic refs resolved, plans carried), so a Design flies identically to a
built-in Loadout, and the New vessel screen lists Designs alongside the built-ins
(design once, launch many). A first-class noun, distinct from a built-in
**Loadout**.
_Avoid_: Loadout (a Design is a *player-saved* vehicle that resolves to its own
Loadout, outside the built-in catalog namespace), Blueprint, Craft file.

**Subassembly** (ADR 0056):
A named block of one or more consecutive stages, saved from the **VAB** with
`S` ("from here up": the cursor's stage and everything above it) and added
whole with `a` from the palette's `· subassembly ·` section. It carries its
internal **Dock Seam** and **Fuse** marks and a role for the whole block: a
**payload** (released with `Y`, one at a time, or `U`) or a **stage** (fires in
the chain). The same catalog fragment as a **Design** plus `subassembly_role`,
stored under `$XDG_CONFIG_HOME/terminal-space-program/subassemblies/`; seven
ship (Comsat, Starlink, LM, CSM+LM, Dragon, Cargo Dragon, Orion) as embedded data a user file can replace by ID. A
released payload block is named after the subassembly (`Comsat-1`), and so is
a vessel that stages down to exactly a shipped block (`Gateway`, not `PPE`).
Any other stage drop leaves the vessel's name alone (`Apollo TLI-1` all the way).
_Avoid_: Design (a whole vehicle the New vessel screen lists), Part (one catalog
stage), Module, Block, Kit, Bundle, Sub-assembly (hyphenated).

**Designs Store** (v0.24 / ADR 0029):
The app-managed directory of saved **Designs**
(`$XDG_CONFIG_HOME/terminal-space-program/designs/`), kept distinct from the
hand-authored modder overlay (`loadouts/`) so app-written files never override
a built-in by ID collision. The **VAB** owns its writes and deletes. A Design
file is a portable catalog fragment — copy it into the sibling `loadouts/`
overlay to publish it as a mod.
_Avoid_: Save dir (that is the game-save location — the **Saves directory**,
`saves/`), Catalog (the embedded / built-in set).

**BUILT IN** (ADR 0056):
The VAB `o` list's third group, after `YOUR DESIGNS` and `SUBASSEMBLIES`: every
catalog **Loadout**, in catalog order, opened as a starting point. It loads
unsaved (the name on the fact line reads `(unsaved)`, payload seams in place), `s` saves
it as a **Design** under a new name, and `x` on it is refused (`built-in
vessels can't be deleted`). The list scrolls with the cursor, and `/` finds
by part of a name.
_Avoid_: Template, Preset, Stock design.

**Craft Category** (v0.24 / ADR 0031):
A display-only, hash-excluded grouping label on a **Loadout** that clusters
the New vessel screen's vessel list (step 1) under ~6 non-selectable headers: **Launch
Vehicles**, **Mission Stacks** (crewed and uncrewed; ADR 0057), **Upper
Stages**, **Landers & Capsules**, **Tugs & Relays**, **Satellites & Payloads**. A trailing
**Custom & Designs** group holds the inline stack builder and saved VAB
**Designs** and is never filtered. Distinct from **Role**, which is
functionally overloaded (drives command-source defaulting) and must not be
repurposed for display. An unknown or absent `category` falls into "Other."
_Avoid_: Role (that is a behaviour-driving field, not a display group),
Group (ambiguous — use Craft Category when referring to the picker grouping).

**Surface-Launch Gate** (v0.24 / ADR 0031):
The physics predicate that determines whether `Start = launchpad` is
offered in the New vessel screen: the selected craft's bottom stage must achieve
**TWR ≥ 1** against the selected parent body's surface gravity. Derived
dynamically — no stored flag — so the gate is body-aware ("Moon yes, Earth
no" for a lander), auto-correct for new craft added to the catalog, and
never out of sync with actual launch capability. When the gate fails, the
launchpad option is skipped or shown as unavailable.
_Avoid_: Launch flag, Launchable badge (static alternatives — rejected
because they can't express body-dependent launch ability).

**Orbit Band** — **Orbit Floor** / **Orbit Ceiling** (ADR 0044):
The range of spawn altitudes a given body can actually hold. The **Orbit
Floor** is `Atmosphere.CutoffAltitude + 25 km` — one flat rule, airless
bodies simply having a cutoff of zero (Earth 175 km, Mars 125 km, the Moon
25 km). The **Orbit Ceiling** is ⅔ of the way from the surface to the SOI
boundary, computed via `physics.SOIRadius` against `System.ParentOf` with
the star as fallback. A **star** has a floor but no ceiling — `SOIRadius`
returns 0 for a system primary, and that zero *is* the no-ceiling signal —
so stars instead carry an authored **stand-off** floor (heat, not air),
hash-excluded from `CatalogHash` like **Texture**. Only Sol and Lumen are
actually authored (10,000,000 km / 500,000 km); the ADR didn't cover the
other five shipped systems' seven stars, so an unauthored star falls back
to **10× its own mean radius** as a stand-in until someone authors it. A
typed spawn altitude outside the band is **clamped and the move is
stated, both ends, with units** (`raised from 60 km to 175 km: Earth's
air reaches 150 km`) — the CLI `--altitude` path prints only this note, so
it must be self-contained; an airless body reads `25 km is as close as any
orbit gets` rather than the nonsensical "air reaches 0 km." Never refused,
never moved silently. Where floor > ceiling the body has **no Orbit Band
at all** and cannot be orbited — Phobos (SOI 7.2 km, inside its own 11.1 km
surface) and Deimos; such a body stays in the Body row's choices so it can
still be landed on.
_Avoid_: Altitude presets / the altitude ladder (deleted in ADR 0044 —
`altitudePresets` was one Earth-shaped list applied to every body), Minimum
safe altitude (the floor is not a safety claim; an in-band orbit can still
be a bad idea).

**Orbit Floor gates ORBIT READY** (ADR 0051 decision 10, re-grill Q7):
a second role for the same **Orbit Floor** above, replacing the old flat
`sim.LaunchMissionFloorM` (200 km on every world) as the threshold at
which the `● ORBIT READY [p c]` cue lights on NAVIGATION's title (and on
the LAUNCH strip). Earth's threshold drops from 200 km to 175 km; every
airless world reads 25 km. The floor's number is never shown to the
player anywhere, on the cue, the strip, the Pe cell or MISSION: the cue
lighting is the floor made visible, by the maintainer's own ruling
("this doesn't need to be narrated to the player"). Also gates the one
Flight School objective that used to carry its own hardcoded 200 km.
_Avoid_: mission floor, 200 km floor, `LaunchMissionFloorM` (the
retired constant).

**Orbit Stops** (ADR 0044):
The per-body altitudes `←`/`→` walks in the New vessel screen once the altitude
ladder is gone — **floor, up to two round interior waypoints, synchronous
(when it lands inside the band), ceiling (when the body has one)** — up to
five, derived from the body's own numbers rather than authored. The
synchronous stop is genuinely derived, `a = (μT²/4π²)^⅓ − R` from the
rotation period (a tidally-locked body uses its orbital period instead —
same formula), which is why Earth's lands on 35793 km with nobody typing
"GEO." The two interior waypoints are the nearest round `1 / 2 / 5 × 10ⁿ`
kilometre altitude, snapped in log space, to the points ⅓ and ⅔ of the way
(also in log space) from floor to ceiling — kept only if they land strictly
inside the band. This rule was decided during implementation; it is *not*
what the ADR's own §2 example table shows, which turned out to be
hand-illustrated rather than reproducible from any formula (see the ADR's
implementation-deviations amendment). Stops that fall outside the band or
collide with another after clamping are dropped, so a body may offer fewer
than five. Arrows for the neighbourhood; `Enter` opens the typed box for an
exact figure.
_Avoid_: Presets (they are computed per body, not a table), Rungs (the
ladder metaphor belongs to the deleted `altitudePresets`).
A body may offer an **Orbit Preset** past its ceiling (ADR 0065); it is
not a stop and is authored, not derived.

**Orbit Preset** (ADR 0065):
An authored orbit a body offers on the New vessel screen past its Orbit Ceiling:
the full element set (a, e, inclination, argument of periapsis), stepped
to with `→` from the top **Orbit Stop** and shown by name with its
perilune x apolune, inclination and period. Authored in
`internal/sim/data/orbit_presets.json`, never in the bodies file (the
bodies file feeds `body_catalog_hash`). The one shipped preset is the
Moon's **Frozen Ellipse**. Spawns onto a preset are **slotted**: the
first at apolune, each later one a fifth of a lap behind the last vessel
already on that ellipse, so five spawns make a ring. On the form the
INCLINATION and DIRECTION rows read `set by the frozen ellipse`;
`--altitude frozen` is the CLI spelling.
_Avoid_: preset altitude (it is not an altitude), orbit template, named
orbit (ambiguous with the Orbit Stops' synchronous stop).

**Frozen Ellipse** (ADR 0065):
The Moon's **Orbit Preset**: 1,748 x 17,409 km, 57°, apolune over the
south pole, 30h00m46s, the LCRNS reference orbit. "Frozen" names the real
orbit's property (Earth's pull holds its eccentricity and argument of
perilune); in the game no orbit is perturbed, so every ellipse is frozen
and the name is a fact about the reference, not a mechanism. A relay on
it spends 27 of every 30 hours over the southern far side with Earth in
view.
_Avoid_: ELFO (fine in sources, not in game text), frozen orbit (bare;
say which), halo (a different orbit family).

**System Filter** / **Show-All Toggle** (v0.24 / ADR 0031):
The New vessel mechanism that hides off-**Scale Class** craft by default
(see **Scale Class**). The filter keys on Scale Class — `real` craft appear
in Sol (and any future Earth-class system); `stripped-back` craft appear in
Lumen (and any future stripped-back system). The `[f]` key is the **show-all
toggle**: when on, every catalog Loadout is listed regardless of scale;
Custom & Designs entries are always exempt (user content is never filtered).
Amends ADR 0014's no-filter rule, preserved as an opt-out, not removed.
_Avoid_: Hard filter (the filter is an opt-out, not a hard gate), Per-system
binding (the filter keys on Scale Class, not a per-loadout system list).

**Lumen Fleet** (v0.24 / ADR 0031):
The full-parity roster of **stripped-back** counterpart Loadouts for the
Lumen system — one role-for-role equivalent of every Sol catalog entry,
named in the **Lumen computing/typography theme** (extending the Kern Stack
precedent: Vector V, Raster Launch System, Packet 9, Buffer, Spool, Socket
Lander, Token Pod, Nudge Tug, Thread Relay, Heartbeat Keeper, Uplink Relay,
Relay Node, Endpoint Station, Scalar Probe, Node Carrier ×3, Scan Pack).
Each vehicle is sized to Lumen's ~3.4 km/s-to-orbit budget and validated by
a Δv eval test; each part's **Hull diameter** is exactly its real counterpart's (the vessels are the same size as Earth's), the one dimension that is not hand-tuned. Together with the **Kern Stack** they give Lumen a complete,
flyable fleet visible by default when the New vessel screen is opened in that
system.
_Avoid_: Lumen analogs (implies copies — these are in-universe vehicles with
their own names), Kern-named variants (the Kern Stack is one vehicle; the
fleet is named in the broader computing-term theme).

**Service Module (SM)**:
The propulsive half of the Apollo command-and-service module: carries the
SPS engine and all its storable propellant. Performs lunar-orbit
insertion (**LOI**), mid-course corrections, and trans-Earth injection
(**TEI** — the Apollo-specific Earth-return burn, distinct from the
general **Moon Return** planner). Has no heat shield and is **never
recovered** — jettisoned
during re-entry prep. After **Transposition** it is the bottom/firing
Stage of the surviving stack, pushing the **Command Module** plus the LM
nose payload.
Orion's **European Service Module (ESM)** is the second instance: the
`ESM` part under the `Orion` crew module (ADR 0060), with the AJ10 engine
and the 8,600 kg tank, dropped by `space` before reentry the same way.
_Avoid_: CSM (that name fuses SM+CM — keep them distinct), Service stage.

**Command Module (CM)**:
The crew capsule half of the command-and-service module: heat shield,
parachutes, RCS only, **no main engine**. The single piece that returns
and splashes down — the true surviving core of a lunar mission. Modelled
on the existing parachute-recovered **Capsule** (ADR 0008): a passive,
engineless Stage that re-enters under chute after the **Service Module**
is jettisoned.
Orion's crew module (`orion-cm`, named `Orion`) is the second instance:
chute, crewed command, the Dragon's antenna and a top port (ADR 0060).
_Avoid_: Capsule (that's the standalone Loadout; the CM is the Apollo
Stack's instance of the same recovery model), Command stage, Re-entry pod.

**Transposition**:
The post-TLI restructure of the lunar stack that makes the **Service
Module** the firing core with the **Lunar Module** as a releasable
**nose payload** — the in-sim analogue of Apollo's transposition-and-
docking. Happens during trans-lunar coast with **no Burn pending** (the
S-IVB does the *full* TLI solo first, then is discarded), which is why
it cannot be folded into TLI as a single continuous push. Resolves the
"wrong-engine" problem: without it the linear bottom-first chain fires
the LM Descent for LOI; after it the SM fires LOI as the real CSM did.
_Avoid_: Flip, Restage, Dock-around.

**Launch Sprite**:
The per-Stage **braille-pixel silhouette** rendered by the ViewLaunch
chase-cam, conveying a Vessel's stack composition during launch. Each
Stage paints a (`LaunchSpriteWidthPx` × `LaunchSpriteRowsPx`) filled
rectangle of braille dots via `PlotColored` in the Stage's catalog
color, both dimensions in sub-pixel (= half-cell) units. Stages stack
bottom-to-top from `Stages[0]` (lowest in screen, firing engine) to
`Stages[len-1]` (payload, highest) along the Vessel's
`CurrentAttitudeDir` projected into the chase-cam basis — so a
gravity-turned rocket leans smoothly at any pitch (braille dots are
direction-agnostic, so no glyph-rotation problem). Per-Stage identity
reads from color + height + width. The launch view draws the **Turned
hull** since ADR 0080 slice 2; the silhouette's code stays until that has
been flown, and the VAB still uses it.

The Vessel's position is the bottom of the stack (row 0 at the anchor), so
the nose, and the **Docking Port**, sit `rows x 1.5 m` along
`CurrentAttitudeDir`; a **Docked Component** above a **Dock Seam** is drawn
nose to the seam.

Stage convention: `LaunchSpriteRowsPx` / `LaunchSpriteWidthPx` are
*stylised* (chosen so the stack reads well at typical pad-launch
zoom), not derived from real metres. Zero `LaunchSpriteRowsPx` means
"no sprite, fall back to the Vessel-level `Glyph`." Zero
`LaunchSpriteWidthPx` falls back to a 2-sub-pixel default
(the pre-v0.11.5 universal width). Practical width range [1, 5].
The sprite's width is stylised for the launch chase-cam and the VAB (floored
at 4 sub-pixels, #424); it is not the hull's width. The **Hull diameter** is,
and the **Turned hull** draws each stage at that width instead of the
sprite's.

**Hull diameter** (ADR 0061):
The width of a hull in metres, a catalog fact on the part (`diameter_m` in
`parts.json`, copied onto the Stage as `DiameterM` when it is built, never
saved: restored from the catalog on load like the sprite fields). Every
shipped part carries its real vessel's published figure, or a named real
analogue's for an Earth-side fictional part, or exactly the mirrored real
vessel's for a **Lumen Fleet** part (a Dragon 4.0 m, an Apollo CM 3.91 m, an
S-IVB 6.60 m, the RCS Tug and Nudge Tug 1.0 m, the Endpoint Station 4.76 m).
A part with no number (a VAB parts-built stage, an overlay part) reads the
**Launch Sprite** rule, `max(width px, 4) x 1.5 m`. A vessel's hull is one
cylinder of its widest part's diameter (a CSM on an LM on an S-IVB is 6.60 m
end to end); a booster pair composes core + two boosters + two 1.5 m gaps.
Read by the **Bump**, the `range:` row, the 50 m rules, both **Hull
outlines** and a friend's `width_m` on the wire. The width adds no mass:
published masses already include the structure. Never printed; felt in
flight only.
_Avoid_: Width px (the sprite's), Beam, Hull size, Scale (that is **Scale
Class**).

**Engine Bell**: a synthetic flare painted between `Stages[0]`'s bottom
edge and the flame, in the stage's color, at mouth width
`min(stage.width + 2, 7)`. Renders whenever `Stages[0]` has
`launchSpriteWidthPx ≥ 2`, `launchSpriteRowsPx ≥ 4`, and `Thrust > 0`
(a pure-monoprop RCS-tug as bottom stage gets no bell). Inferred from
geometry, not authored — no catalog field. v0.12 Slice 4 replaced
the v0.11.5 single flat row with a **3-row taper** (`EngineBellRows`)
flaring linearly from the stage *throat* width at the top (nearest the
body) to the *mouth* width at the bottom (the nozzle exit) — a more
authentic nozzle silhouette. A bell with no room to flare (mouth
clamped to the throat width, e.g. a 7-wide stage) stays a single flat
row. The bell is *hardware*, so it renders regardless of throttle; the
flame attaches just below the whole bell stack and inherits the mouth
width so exhaust visibly emerges from the nozzle.

**Inter-stage Taper**: an optional synthetic 1-row taper between
adjacent stages of different `LaunchSpriteWidthPx`, painted at
`round((lower.width + upper.width) / 2)` in the lower stage's color.
Renders only when *both* adjacent stages have
`LaunchSpriteRowsPx ≥ 6` (the `taperThreshold`) — short stages hard-
step. The catalog author controls whether the overall envelope reads
as "stepped rocket" or smooths toward a triangle by tuning which
stage boundaries match in width (= no taper) vs differ.

**Landing Legs**: a Lander-class hardware feature painted as two
diagonal lines of sub-pixels splaying outward and downward from
`Stages[0]`'s bottom corners to foot-pad positions roughly level with
or just past the flame tip. Mirrored about the stack axis; constants
`legSpreadX = 2` sub-pixels outward and `legSpreadY = 3` sub-pixels
downward give the iconic LM splay. Renders only when `Stages[0]` has
`LaunchSpriteHasLegs == true` (opt-in catalog flag). Painted in the
stage's color (legs = descent-stage hardware). Defined in the
`(stack-dir, width-dir)` basis so the legs lean with the rocket
during gravity-turns, preserving the direction-agnostic invariant.

Below `Stages[0]`'s engine bell a **flame** of the same braille
primitive extends along `-CurrentAttitudeDir`, a basic cone whose
height is throttle-binned (2 / 3 / 4 sub-pixel rows, capped at
`flameMaxRows`) and whose width tapers from the bell mouth at the top
to half that at the tip, pulsed by a wall-clock 100 ms frame shift.
Flame color is looked up from `Stages[0].FuelType` via a fixed palette
(see [[#maneuver--thrust|Fuel Type]]); empty / unknown FuelType falls
back to amber `render.ColorWarning` for backward compatibility with
un-catalogued stages. v0.12 Slice 4 made the plume **two-colour**: a
hot warm-white core (`flameCoreColor`) down the central
`flameCoreWidth(w)` columns of each row wide enough to resolve one
(≥ 3 sub-pixels), with the fuel tint on the edges — the white-hot
Mach-diamond read. The core is a warm cream, deliberately a step off
the cold pure-white of the [[#attitude--rcs|RCS]] **RCS Puff** so the
white-vs-coloured "RCS = cold puff, main engine = hot plume" contrast
below still holds. The flame renders only while the Vessel has an
active `ManualBurn` or `ActiveBurn` — pad-spawn loadout-default
Throttle=1.0 alone does not paint flame.

**RCS Puff**: small bright-white dots painted at recent RCS-pulse
positions in both ViewLaunch and OrbitView. Two-shade (bright-white
origin dot near the craft, dim-grey tip dot farther along the
exhaust direction) so the puff visibly points away from the craft.
Source: `World.RCSPuffs()` ring buffer; renders for any vessel,
fades out by age-fraction. The white-vs-FuelType-coloured-flame
contrast encodes "RCS = small cold puff, main engine = hot coloured
plume" without an explicit HUD readout.

History: the v0.11.3 first cut used multi-line ASCII glyphs
(`╔╗ ║║ ▓▓ ╚╝`); the playtest showed box-drawing characters smear at
gravity-turn angles (the 2-col-wide width axis runs perpendicular to
a near-horizontal stack and the cells split across terminal rows).
The braille pivot replaced the ASCII string with `LaunchSpriteRowsPx
int` mid-cycle (v0.11.3). v0.11.5 added per-stage width, taper, bell,
fuel-type flame colour, white RCS puffs, and Lander landing-legs as a
bundled silhouette-polish slice.
_Avoid_: Sprite (bare — collides with the launch-tower LUT sprite and
the body-texture sprites; qualify as Launch Sprite in launch-render
contexts), Stage art, Rocket art.

**Active Vessel**:
The single Vessel the player is currently flying — indexed by
`World.ActiveCraftIdx`. Only the Active Vessel responds to controls
(throttle, attitude, staging), and most TUI screens default their bindings
to it. Other Vessels in the slate are *passive*: still propagated by the
integrator (each against its own [[#bodies--systems|System]] — see that
entry), still rendered when their System is in view, still subject to
maneuver nodes that fire on schedule — but inert to live input until the
player switches active. The camera follows the Active Vessel's System: a
switch (cycle key, numbered slot, docking / end-flight auto-switch) snaps
the viewed System to the incoming Vessel's, so the Vessel being flown is
always in frame (ADR 0015,
`designdocs/terminal-space-program/adr/0015-vessels-bound-to-system.md`).
_Avoid_: Current craft, Selected vessel (Selection means Cursor), Player
vessel.

### Selection & view

These three are easily confused but independent. The Camera (Focus) can be on
one thing while the active Vessel's Target is on another, and the Cursor is
ephemeral browsing state that only becomes a Target on commit.

**Focus**:
What the OrbitView camera is centered on — `FocusSystem` (heliocentric overview),
`FocusCraft` (active Vessel), or `FocusBody` (a body). World-level view state,
not per-Vessel. Independent of Target, and independent of
[[#view--projection|ViewMode]] — Focus picks *what* the camera centres on; ViewMode
picks *which projection* it uses.
_Avoid_: Camera, View (informal synonyms — `Focus` is the canonical name).

**Cursor**:
The body the player is currently hovering in the OrbitView browse list,
before committing it. Ephemeral TUI state (`selectedIdx`). Becomes a Target
when the player commits it; otherwise has no effect on simulation or planner.
_Avoid_: Selection, Highlight.

**Inspect** (ADR 0041):
The on-demand identity highlight in the OrbitView: stepping a key (or
clicking) moves it through drawn entities — Vessels, ghosts, orbit lines,
markers — and the inspected entity flares with a name chip. Committing it
makes it the Target: the same hover→commit contract as Cursor, generalized
beyond bodies. Ephemeral TUI state; answers "whose is this line" so that
color never has to carry identity.
_Avoid_: Hover, Selection.

**Look** (ADR 0072):
How every picture the game draws turns its pixels into characters. **Dots** is braille and draws in
any terminal. **Solid, coarse** and **Solid, fine** draw filled areas (a Body's disk, a hull, the
ground, the navball) as solid squares with two colours a cell, at 3 or 4 rows a cell; lines stay
dots, except the player's own current orbit, which is solid all the way round and cut only where a
disk covers it. The player flips it with F8 and it is theirs alone; with none saved a new player
starts on solid fine in terminals known to draw it (Ghostty, kitty, foot, Rex), dots elsewhere and
in tmux or screen, never solid coarse; a guest's look is on their roster row. A look the terminal cannot draw shows
boxes; the game does not detect this.
_Avoid_: glyph set, render mode, theme, font.

**Turned hull** (ADR 0080):
A Vessel drawn as a solid shape at true size from the camera's angle: foreshortened, engines from
behind, its sunlit side bright. The map, the **Proximity View**, the launch view and the **Chase view** all draw it, in
place of the arrow or glyph once it is 6 dots long (3 cells in the Proximity View). Each part's
outside (its outline and its big pieces: nozzles, wings, legs, fins) is data in `shapes.json`,
taken from published figures; a part with none is a plain cylinder. Solar wings and legs stay
folded while the part rides on another, and wings turn to the Sun. It moves nothing: docking ports,
drag and masses come from the part, never from the picture. Ghosts are still arrows on the map, and plain grey cylinders of their
reported size in the Proximity View.
_Avoid_: model, mesh, 3D vessel; Launch Sprite (the VAB's flat picture), Hull outline.

**Line Class** (ADR 0041):
Which of three families a drawn trajectory belongs to, carried by line
style alone: **Real** (solid — a live orbit; bright for the active
Vessel, dim for anyone else), **Planned** (dashed — node legs,
predictions, encounter arcs), **Scenery** (dotted — body orbits, the SOI
Ring). Color stays semantic (targeting, alarm state) and is never
identity. The active Vessel's Real orbit is its own yellow (the Vessel
marker's colour) and the Target's is TARGET green (2026-10-10; the active
orbit was pale slate, which read as Earth's atmosphere edge at a low
orbit). Solid ink (Real orbits, Vessels, markers) wins any cell it shares
with a body's disk, the launch view's lit horizon line,
or Scenery, so a line crossing a planet stays a line in its own colour: the
cell shows only the line's dots, and the planet keeps every cell and dot the
line does not touch (no dark border; Jason 2026-10-10, GM Q5). Dotted and
dashed ink (Planned legs, the CommNet beam) yields over a body as it always
did: its gaps turned the cells it crossed into a wavy zig-zag. Scenery
yields like the body it circles. A marker that would land on a body drawn 3
dots or smaller steps one cell off its edge (the body keeps its cell, the
marker its colour).
The launch view's ground and sky are not ink at all (#639): they are a tint,
a background colour on every cell of the canvas (haze at the horizon fading
to deep blue overhead, black past the atmosphere's Cutoff Altitude, none over
an airless Body), so every dot of every class draws over them unchanged and a
dashed climb path keeps its cells.
On the map the air is the haze on a body's disk edge (its texture's `limbTint`),
in every look; there is no ring outside the body (#1077). The Landing View draws
the launch view's haze above its ground line, tinted by real height over the
ground (haze at the ground, black at the Cutoff Altitude, nothing above or below,
not by your own altitude, never a tint darker than a dark terminal, the legend
row clear; air taller than the canvas is stretched to its top). Air under one
cell tall is not tinted: the ground line is drawn in the haze colour instead
(a cell and up is tint, with the grey line).
In a solid look a line over a body shows with the body behind it.
_Avoid_: Line type, Stroke.

**Pan** (ADR 0042):
The player's view offset from the tracked Focus — shift+arrows slide the view
while center tracking continues, displaced; cleared by `g` (which keeps Focus
and zoom; alt+g is the jump to the whole system) or any refocus. Purely view
state; never moves Focus or Target.
_Avoid_: Scroll, Offset camera.

**Zoom Memory** (ADR 0042):
Each focus target remembers the zoom multiplier the player last used on
it; returning restores it, and a resize refits the base while keeping the
multiplier. Amends the original ADR 0021 rule that reset manual zoom at
every Framing Event. **Proximity View** keeps a parallel set of slots
keyed by Target rather than Focus (ADR 0043) — its camera is pinned to
the Target, and separate slots are what let the jump out and back restore
the map's own multiplier untouched. A save keeps every slot, and each
Vessel's launch-view zoom (which is not handed to another player with the
Vessel). The Proximity slot zooms the side
picture only; the **Centerline scope** has no zoom.

**Chase view** (ADR 0080):
The perspective scene behind and above your Vessel, looking along its travel: over the ground when
low, round the orbit when high, and along its heading on the pad. It keeps the way it last went through
a hover or a touchdown. The ground runs to a curved horizon under the body's own air; your own orbit
runs ahead until the ground hides it; other Vessels round the same body stand where they are, each at
the size its distance gives it. Toggled by `F4`; `{ }` swing the camera, `> <` raise and lower it,
`+ -` move it. A ViewMode and a scene like the **Proximity View**, with its own **Zoom Memory** slot
per Vessel: boxes, navball and flight keys are the map's.
_Avoid_: chase-cam (the launch view's old nickname), follow view (a map projection).

**Proximity View** (ADR 0043):
The target-relative close-range ViewMode: the frame is pinned to the
Target in LVLH orientation (orbital prograde screen-right, the primary
screen-down), showing both vessels as **Turned hulls** at true scale, the predicted relative drift path, range rings, and the
dock gate as a place on screen; a Target hull out of the picture's plane is
drawn as a dotted **Hull outline**. The picture for the last kilometers that the world-frame
OrbitView cannot hold steady. Entered and left by a toggling jump key
(`G`); entry is a Framing Event fitted from current range (2.25 x the range
between the vessels' anchors, 25 m at least, so entering inside the gate shows
hulls, not glyphs; the 50 m gate ring is then clipped top and bottom). Target-gated —
only a Vessel or a remote player's ghost can be the centre — but NOT a
stop on the [[#view--projection|ViewMode]] `v` cycle at all (issue #348
§4): that cycle walks the six map projections only, so an unavailable
Target simply means the toggle key refuses rather than the cycle
skipping a slot. It is a ViewMode, not a screen: chips, navball and
every flight key behave exactly as they do on the map, and at Design Size
the **Centerline scope** sits in its top-right corner whenever the pair has
a port; it keeps its own Zoom Memory slot (the side picture's; the scope
ranges itself; keyed by Target, not Focus) so the jump out and
back leaves the map's zoom and pan untouched. The PROXIMITY chip's `range:`
row is the hull-to-hull gap, to one decimal under 10 m (`range: 1.0 m`), the
second recorded exception to the whole-metre rule after `port:`. The launch/surface chase-cam
(`V`) is the same shape — its own toggling jump key, altitude-derived
entry scale, also outside the `v` cycle — and the two can stack (jumping
to Proximity from inside the chase-cam and back).
On a surface target (a **Site** or landed vessel) `G` opens the **Landing View** instead.
_Avoid_: Docking view, RPO screen.

**Centerline scope** (ADR 0055, amended 2026-10-23; was **Centerline view**):
The framed panel in the top-right corner of the **Proximity View** at
Design Size and above (34 x 17, the slot NAVIGATION and TARGET fill on the
map, ending where the navball begins; it grows with height like the navball):
a round disc looking out of your own **Docking Port** along your nose, in
the port face's frame (up = the face's up, right = its right, the same basis
the `lateral:` row and the PORT-frame pulses read). Your port is a dotted
crosshair across the whole disc; the Target's port is a **ring** of the port
gate's radius (0.5 m) drawn where it is across your face, a `○` glyph under
3 cells across, dashed until the **Docking Gate** holds and solid after; a
**Standoff cross** inside the ring slides off its centre by the alignment
lean. Both hulls are drawn end-on as **Hull outlines**, the Target's solid while
the hulls are **Alongside**. The disc ranges
itself in **Scope steps** (2, 4, 8, 16, 32, 64 m across) and prints the step
and the port range on its title row, `CENTERLINE  4 m      port 3.33 m`;
`+` / `-` zoom the side picture only. While the Target's port is behind the
plane through your own port the ring is the **Reverse glyph** `◌`, the cross
is hidden and the title's port range reads negative. Shown whenever the pair
has a port, in every nav mode; below Design Size it is the first thing
Compact Form drops; the side picture keeps its dotted **corridor**, 50 m out
along the Target's port axis. Named for the Shuttle's ODS centerline camera;
the reticle is the COAS's, the rim ticks the ODS monitor's.
_Avoid_: Centerline view (the right-half form, v0.57 to v0.59), Port view
(the surface `V` view's future sibling), Docking camera, DPAI, Radar.

**Standoff cross**:
The small `+` inside the **Centerline scope**'s ring that shows which way
your nose leans off parallel to the Target's port axis, displaced from the
ring's centre by the lean (up / right of the face, the **Misalign** pair),
reaching the ring's edge exactly at the 4° **Docking Gate** term. Centred
= straight. The Apollo docking target's standoff cross, read the same way.
Hidden while the ring is the **Reverse glyph**; drawn only when the ring is 5
cells across or more (the 2 m and 4 m steps).
_Avoid_: Tick, Lean mark, Alignment vector.

**Hull outline** (ADR 0055 A5, amended 2026-10-25):
Two forms of the same cylinder. In the **Centerline scope**, the dotted circle
drawn for each hull end-on: the Target's, of its **Hull diameter** around its
port ring (always a true circle, since its axis is the scope's view axis),
**solid while the two hulls are Alongside and dotted otherwise**; yours, of
your diameter around the crosshair, stretched toward where your stack bottom
projects when your nose leans (a stadium, by stack length x sin of the lean).
Circles apart = you pass clear of the other body translating along the
Target's axis; overlapping = you bump. In the **Proximity View**'s side
picture, the dotted rectangle (nose by width) the Target's hull becomes when
the two hull axes are further apart across the picture's depth (cross-track)
than the two radii added: a hull out of your plane, which this flat picture
cannot otherwise show and which you cannot touch by moving in it; above or
below you it stays a drawn hull. A friend's vessel takes both forms from its
reported `width_m` and `nose_m`. Read from the same cylinders as the **Bump**
and the `range:` row; clipped at the scope's rim; never filled; never drives
the **Scope step**. A tug's 1.0 m circle coincides with its 0.5 m port ring.
Not a cockpit term: the game's bump cylinder, drawn; the dashed box is the
engineering drawing's hidden line.
_Avoid_: Silhouette (the side picture's drawn hull), Keep-out ring, Footprint,
Ghost box.

**Alongside** (ADR 0055 B2):
Two hulls whose spans along their (near-parallel) axes overlap: the other
hull is beside you, not ahead of or behind your hull's ends. Spans that only
touch (a nose on a tail, the docked state) are not alongside; hulls crossed
at more than 45 degrees never are. Shown by the Target's **Hull outline**
going solid in the **Centerline scope**; the Soyuz VSK-4's peripheral tubes
showed the station only when it was beside the crew. The same spans the
**Bump** reads for its axial gap.
_Avoid_: Abeam (the issue's word; the game's rows say "beside you"),
Overlapping (the circles' word, a different test), Alongside spawn (the
`Alongside` SpawnSpec flag places a vessel; this is a state of two hulls).

**Scope step** (ADR 0055 A4):
The **Centerline scope**'s width in metres, one of 2, 4, 8, 16, 32, 64,
printed on its title row. The disc steps out when the Target's port ring
would leave it (its far edge past 95% of the radius) and in when it would
fit the next step down with room (under 45%); on entry it starts at the
smallest step that holds the ring. Beyond 64 m the `○` sits on the rim in
the port's direction. A radar scope's range scale; nothing to press.
_Avoid_: Zoom (that is the side picture's, ADR 0042), Range (the `range:`
row), Fit (the **Framing Event**'s word).

**Reverse glyph** (ADR 0055 A6):
`◌`, the **Centerline scope**'s ring while the Target's port is behind the
plane through your own port (you have overshot); the **Standoff cross** is
hidden with it and the scope's title reads the port range negative (`port
-4.12 m`). The navball's anti-target glyph, reused for the same meaning. The
PROXIMITY box's `port:` row stays unsigned.
_Avoid_: Behind marker, Overshoot flag.

**Camera Contract**:
The rule that camera fit (center + zoom) is solely the player's: the sim
may fit the canvas only once per **Framing Event**, and ambient sim-state
changes (a SOI Pass appearing, an approach closing) never move the camera
(ADR 0021). Three closed carve-outs answer player-initiated events:
ViewLaunch auto-route on launch, the burn-frozen center during a Burn,
and system-follows-active-vessel on vessel switch.
_Avoid_: Auto-fit policy (names a mechanism, not the rule), Camera lock.

**Framing Event**:
A player action that changes the camera's framing context — a Focus
change, a ViewMode change, or a System switch — and the only occasions
the sim may fit the canvas. The fit *value* may read sim state (focusing
a Body with an active SOI Pass fits to its SOI Ring); the fit *timing*
may not. Manual zoom composes over the fitted base; per **Zoom Memory**
(ADR 0042) each focus target restores the multiplier last used on it.
_Avoid_: Refit, Auto-frame (the per-frame behavior ADR 0021 retired).

**Target**:
What the active Vessel has committed as its aim slot — consumed by the
maneuver planner, navball, and inclination/transfer planners. Each Vessel
stores its own Target (`TargetNone` / `TargetBody` / `TargetCraft` /
`TargetSite`), so per-Vessel target binding persists across active-Vessel
switches. `TargetNone` is the zero value and means consumers fall back to
their kind-less defaults.

**Target Menu** (ADR 0066; replaces the **Target Cycle** of #425): the card
`t` opens over the live map, grouped VESSELS, SITES ON THE <body>,
PARTNERS, BODIES, **nearest first** inside each group (the #425 order,
kept: the moons of the Vessel's current Primary lead BODIES, a **Batch**
is one row, the Vessel's own Primary is never listed). `↑/↓` and `enter`
pick; **`t` again takes the highlighted row**, so `t t` is what one `t`
did before (the Moon from LEO, the partner after an undock); `esc`
closes; `T` clears. SITES shows the five nearest **Sites** and a `… N
more` row that opens the full list in place; on your own Site `r`
renames and `d` deletes (a `delete / keep it` card). Warp keys still work
while it is open. On body info `t` still targets the body shown.
_Avoid_: Target cycle (retired), Aim, Lock, Selection, Picker (the
rendezvous and roster pickers are other things).

**Site** (ADR 0066):
A named point on a Body's surface and a **Target** kind of its own
(`TargetSite`): a **flag** where a Vessel touched down (`Lander-1 site`,
planted by every soft touchdown, never by a pad spawn), a **wreck** where
one crashed (`Lander-2 wreck`, outlives **End Flight**), a named **point**
(the coverage rung's south pole), later a **zone** (#726). It has a body,
a latitude and longitude, a kind, a name, the planting Vessel's ID and
two wall-clock stamps; it is saved with the game (schema 21), drawn as
`⚑` / `☠` on the disk, named by **Inspect**, and listed under SITES in the
**Target Menu**. Its target state is the co-rotating surface point, the
landed integrator's own formula, so Δincl and plane nodes read against it
as against a parked Vessel (the launch window and the Rendezvous Planner
refuse a Site). A partner's Site comes from the **Site Ledger** and sits
under PARTNERS. Only the owner renames or deletes.
Landing aim (ADR 0067): a Site has a real position and, for the vessel
landing on it, a **Computer's Site**; the real `⚑` is drawn only inside
`SiteRevealRangeM` (10 km of ground range) when the two differ, and `lpd:`
keeps reading the real Site.
_Avoid_: Waypoint, Marker (a Site is state, a marker is ink), Landing
site (one kind of Site), Flag (the glyph, not the noun).

**LZ (landing zone)** (ADR 0068):
A numbered landing place at a **Site**: `LZ-1`, `LZ-2`. A flag is its own LZ-1;
the shipped zones (`LC-13`, `Kern LZ`, `Tranquility Base`, `Sinus Medii`) have two.
An LZ is a circle 86 m across (`SiteLZRadiusM` 43); a touchdown inside one plants
no flag. `p n`, `p b` and `q` claim the lowest free LZ at the press; a vessel
standing in the circle, or holding a claim, takes it. On screen the name is the
site's, a space, the LZ's (`Flag-1 LZ-2`).
_Avoid_: Pad (the launch pad only), Landing site.

**Recovery place / `recover:`** (ADR 0069 decisions 12, 13):
The pad card's choice per droppable stage (one that can land: legs, a command
source and an engine): an **LZ** at a site near the pad, a **drone ship**, or
none. Saved on the stage. At the drop the stage takes the place as its own
target and `p n` is pressed on it, the pilot's `t` target untouched. A drone ship
is a site with one LZ stationed a typed distance downrange of the pad along the
launch heading, named `Drone Ship`; it follows the vessel's ground track until the
cutoff and never moves after it.
**Ship auto** (ADR 0071 decision 3): what `drone ship` starts at on every stage but a
booster pair (which starts at 250 km), no distance typed (stored as the pick's distance
0): the flight sets it, by payload, heading and climb. Under a payload over 17 t (Starlink
x24) the row itself starts on it. The ship starts 250 km out and, from
the first moment a landing works without a boostback, takes where the stage's fall
would stop; the stage burns to the smallest reserve that lands and the ship stops at
MECO. A fall faster than 2,000 m/s at 70 km gets an entry burn of at least 100 m/s.
_Avoid_: Booster target, Return site.

**Landing reserve / MECO / BECO** (ADR 0069 decision 15):
With a recovery place set, the bottom stage's engines cut off by themselves when it
has just enough propellant left for the way home (boostback, entry burn, landing
burn, the landing margin and `RecoveryPadKg`). The reserve is held in the stage's
dry mass until the drop. The ENGINE badge counts `T-` to the cutoff and reads
`MECO` for the core, `BECO` for side boosters, where it reads `DRY` otherwise.
Recovery none burns to dry.

**Three-engine landing burn** (ADR 0071 decision 1; `ThreeEngineLandingThrottle`):
A recovering Merlin stage lands on one engine of nine (`landing_throttle` 1/9). When
the one-engine reserve solve has not closed and a three-engine plan does, the
stage's landing throttle becomes 3/9 at the cutoff and the dropped stage flies its
landing on three. A stage whose one-engine plan closes first never changes. The
cutoff is then the three-engine plan's own reserve line, so it comes later and
holds less than a one-engine cutoff would. No readout names the count yet.
_Avoid_: Triple burn, extra engines.

**Landing Autopilot** (ADR 0067; `Site+`):
The vessel flies its own landing on the targeted **Site**: `p n` plants the
deorbit burn, puts the navball on `[SITE]` and engages it; it coasts to the
brake cue, then **brake**, **approach** (path steeper than 45 degrees) and
**final** (ground speed under 3 m/s: 3 m/s sink at 100 m, 1 m/s under 30 m),
to touchdown, on any vessel that can brake, active or not. The hold row reads
`Site+ auto <phase> (SITE)`, `wait` before the light, in amber. `q` in
`[SITE]` is a different thing: a guidance **nose hold** (retrograde through the
brake, straight up in final) that leaves engine and throttle to the pilot.
`e` is `Site−`, straight up. `Z`/`X` or `z`/`x` hand the throttle to the pilot;
`b` or any hold key takes the autopilot off; `q` flies the nose hold again.
Under `p n`, `e`/`q` click the descent rate (**ROD**, 1 m/s, `alt` 0.3). A reach
test refuses a site it cannot make (`OutOfReachAuthorityFrac`, 0.10 of the
stopping distance); while it flies, `miss:` and `cross:` read its own
forecast, and warp is capped at 10x while it burns. Real terms: Apollo
P64 to P66 (ROD is P66).
_Avoid_: Auto-land.

**Reserve** (ADR 0067; `rsv`):
The share of throttle the brake plan keeps in hand: the cue, `stop:`, `p n` and
the autopilot all plan the brake at `1 - BrakeReserveFrac` (90%) for every
vessel, and the ENGINE row says so, `▸ brake at 73.2 km  T-16m44s  rsv 10%`.
Before it, the cue assumed 100% and a pilot lighting at the cue ended 43 km
short on the Lander.

**One-burn landing** (ADR 0069 decision 10; `landing_throttle` on the part):
A part marked for it (the Falcon 9 first stage and Side Boosters at 1/9, one
engine of nine; Packet-1; Dragon at 1) lands on one burn timed to end at the
ground at 2 m/s (`OneBurnContactMps`). The cue and `p n` plan at the reserve
throttle of the **landing throttle**, the autopilot never asks for more, and
there is no descent-rate schedule, no `e`/`q` clicks and no second try. Landers
(LM-class) are unmarked and keep the schedule on every body. A Dragon's mark is
inert until it has landing engines (slice 6).

**Computer's Site** (ADR 0067):
Where the vessel's guidance thinks the **Site** is: the real Site plus an
offset drawn once when the deorbit burn is planted, from a hash of the vessel,
the Site and the burn tick, so every peer draws the same. By era: a vessel
with a `nav_sigma_m` on its command part (Apollo-era crewed) and no COMMS link
at the burn draws 2 km along and 1 km across (1 sigma); with a link, or on a
modern or uncrewed vessel, 3 m. TARGET's `miss:` / `cross:` read it; the
landing view draws it as `⌖` beside the real `⚑`. The first link between the
burn and the brake corrects it once (the ground update, footer
`⚑ update: site moved <d>`). Real term: Apollo 12's landing-site update (Noun 69).
_Avoid_: Nav error (the mechanism, not the thing the pilot sees).

**Aim Point** (ADR 0067):
The landing aim the pilot has moved off the Computer's Site, in metres along
and across the track. Under `p n`, arrows move it by ground range to the site
(1 km beyond 50 km, 250 m to 5 km, 25 m inside; `alt` 10 m, 2.5 m inside
5 km) and `|` clears it; read as `aim:` on the LANDING chip and, while set,
as the third cell of TARGET's `miss:` row. Under the `q` nose hold the same
arrows trim the nose instead (**Pitch Trim**).

**Landing View** (ADR 0067):
`G` with a **Site** or landed vessel targeted: the **Proximity View**'s
horizon-frame sibling, a side picture through the track plane at the site
(ground arc under the air's haze over a body with air, the body below it painted in its ground colour, ocean under a drone ship, the stop arc ending at `⊙`, `⚑` / `⌖`, the vessel sprite), the
LANDING chip (`alt rate:`, `fwd vel:`, `lat vel:`, `stop:`, `twr:`,
`throttle:`, `hold:`, `aim:`) and the OVERHEAD inset in the top-right corner
(along-track true scale, cross axis on its own bar; `F2` hides it). The track
axis is latched at entry so the picture holds still. `V` draws the targeted
`⚑` too. Fitted from straight-line range, 2.25 x, 50 m at least.

**Inertial** (hold, ADR 0063):
The attitude hold that keeps the nose where it points now, chosen with `A`.
Frame tag `ORBIT`, label `Inertial`; its direction is the vessel's own current
attitude, so the slew is a no-op, and the navball draws no hold marker for it.
Under it the arrow keys turn the held direction instead of trimming (←/→ heading
about the local radial, ↑/↓ pitch, same step as the trims, alt fine); the
vessel slews there and holds, and the trim rows stay 0°. The held direction is
not saved: after a load the hold is the current nose. A `Port` hold becomes
Inertial when the ports latch (a docked stack exposes no port) and when PORT
drops. Real term: Shuttle DAP `INRTL`. Not a planted-node mode.
_Avoid_: Free drift, SAS off (TSP models no spin, so they would look the same).

**NavMode**:
What the navball's markers measure against. The ball itself is the local
horizon in every NavMode (blue sky, brown ground, pitch above the horizon,
compass heading), as in KSP; the mode only picks the velocity the prograde and
retrograde markers use. Five values:
**NavOrbit** (orbital velocity), **NavSurface**
(velocity over the Primary's rotating surface), **NavTarget**
(velocity relative to the target, only meaningful when a TargetCraft Target is bound),
**NavPort** (the aimed **Docking Port**'s frame: in and out along its axis,
up/down and left/right across its face; `tab` offers it only when the Target
has a port, the self-switch never enters it, and it drops to NavOrbit when
the Target changes or loses its port, and a `Port` hold resets to **Inertial**
when it does), **NavSite** (`SITE`, ADR 0067: the surface target's horizon frame,
up, along the track and across it; `tab` offers it only with a Site or landed
vessel aimed and the vessel off the ground, and it drops when that stops being
true). `Port+` is the hold that puts your nose on the port axis, the
docking attitude. Reaching PORT turns nothing on any vessel; the flash reads
`nav: PORT`. In PORT the navball's text row reads `pitch` / `yaw` to the port
axis (see **Misalign**) instead of the surface `pitch` / `hdg`, and the arrow
keys trim the nose across the port face (see **Pitch Trim**).
Like Target, each Vessel remembers its own NavMode (ADR 0067 P22): `tab` on one
never changes another's, and on switching to a Vessel its frame comes back,
dropping to ORBIT if it can no longer offer it (no target, port or site).

**NAVIGATION's `speed:` follows NavMode and names it** (#601, ADR 0051 13d):
`0.00 m/s (surface)` on the pad (speed over the turning ground),
`7617 m/s (orbit)` in orbit (the number insertion and Δv use),
`3.00 m/s (target)` relative to the Target. **`tab` cycles by hand and NavMode
also moves itself, KSP's way, on crossings only:** SURF to ORBIT climbing
through 6 atmosphere scale heights (clamped to the atmosphere cutoff; Earth
51 km; airless bodies 10 km, at most a tenth of the radius), ORBIT back to
SURF descending through 80% of that altitude. **It never moves itself to TGT**
(Jason, review #629): near a rendezvous target the frame stays put and `tab`
reaches TGT by hand. An automatic switch is an edge, not a level, and only
leaves the frame it is meant to leave, so a manual `tab` choice is kept until the
next crossing.
Not saved: after a load the crossing memory re-seeds silently.

**Every `hold:` row names the frame it holds in** (ADR 0050) —
`Prograde (ORBIT)`, `Radial+ (SURF)`, `Target+ (TGT)` — read off the
**held mode**, never the live NavMode, so it can't contradict itself: a
frame-locked mode (Surface* modes, Target*/AntiTarget) always tags its
own frame even when NavMode itself reads differently, while a
frame-agnostic mode (Prograde, Retrograde, RadialOut/In,
NormalPlus/Minus) tags the current NavMode. Retired (ADR 0051): the
row used to live on three separate chips (ATTITUDE, SURFACE, DESCENT),
one per phase; it is now GUIDANCE's own `hold:` row, one instrument,
always drawn.
_Avoid_: Navball mode, Nav frame.

### Maneuver & thrust

The plan is the **Maneuver Node**; the execution is the **Burn**; the visual
preview of what the node will do is the **Projected Orbit**. These three are
distinct lifecycle stages of the same intent.

**Maneuver Node**:
A planted future intent — delta-v vector, trigger event, optional target
binding, burn mode. The plan, not the execution. Player plants, edits, and
deletes nodes; the simulator fires them when the trigger event arrives.
_Avoid_: Burn (a Node is not a Burn until it fires), Plan, Waypoint.

**Burn**:
The execution of thrust: the engine is firing, the integrator has switched
from Verlet to RK4, and mass is decreasing per the rocket equation. Two
sub-modes exist in code — *Active Burn* (a Maneuver Node firing on schedule)
and *Manual Burn* (the player throttling directly without a node) — but
both are Burns. Warp is clamped during a Burn.
_Avoid_: Maneuver (that's the plan), Thrust (an instantaneous force, not
the firing episode), Ignition (only the start of a Burn).

**Projected Orbit**:
The orbit the Vessel will be on after a planted Maneuver Node fires —
computed in the post-burn reference frame and rendered as a dashed track
on the OrbitView. Updates live as the player edits the Node.
_Avoid_: Predictor (that's the internal package name, not the player-facing
artifact), Preview Orbit, Predicted Orbit.

**Plan Cursor** (grilled 2026-09-04, #428):
The highlighted row of the planner's Planned nodes list. ↑/↓ move one ▸
through the fields and then this list. The Projected Orbit is always the orbit after the Node under the
Plan Cursor; Enter loads that Node for editing (the header says which),
ctrl+d deletes it. The list ends with a blank **new-node row**: with the
cursor there or on a field the panel projects the form's **Draft** (the not-yet-planted
values in the fields) and is labelled as such. A Draft is never shown as
if it were a planted Node. Clearing every Node is ctrl+k only; `c` in
the planner refuses and points at ctrl+k, so a flight-view letter
can't destroy a plan one screen later.
_Avoid_: Selected node (Selection is the map Cursor), Active node (the
one that is firing), Edit mode (bare).

**Over-budget Node**:
A planted Maneuver Node whose Δv exceeds the Vessel's remaining Δv
budget. It plants anyway (planning a burn you can't yet afford is
legitimate: you may refuel, stage or dock a tug), but its row in every
Node list carries an alert-coloured marker with the shortfall ("⚠
exceeds budget by 1521 m/s") and planting it raises an Event Flash. An
Objective that credits "plant a transfer" must not credit an
Over-budget Node.
_Avoid_: Invalid node, Unaffordable (as a refusal: the game warns, it
does not refuse).

**Plan Menu**:
The card `p` opens on the map, in the planner and on body info: every plan by
its own letter (`l` ascent, `c` circularize, `i` plane match, `h` transfer, `p`
porkchop, `r` refine, `k` rendezvous, `o` orbit altitude or comsat spacing, `n`
land, `b` deorbit burn only). A plan that would refuse now is dimmed; picking
it says why. Written `p h` in text: `p`, then `h`.
_Avoid_: Quick plans, Auto-planners (bare), Shortcuts, Macros.

**Burn Mode**:
The direction selector for a Maneuver Node or Manual Burn. Two families:

- *Self-relative* — direction is a function of the Vessel's own state.
  Six modes: **Prograde** / **Retrograde** (along ±velocity), **NormalPlus** /
  **NormalMinus** (along ±orbit-normal h), **RadialOut** / **RadialIn**
  (away from / toward Primary).
- *Target-relative* — direction is a function of the Vessel's state and a
  bound TargetCraft (target binding captured at plant time, snapshotted
  for finite burns). The conceptual model is the full 6×2 product —
  every self-relative mode has a target-relative twin computed against
  closing kinematics. Currently implemented: **TargetPrograde** / **TargetRetrograde**
  (along ± closing velocity) and **Target** (toward target). The other
  three (TargetNormalPlus/Minus, TargetRadialOut/In) are not yet
  implemented but would round out the product.

Target-relative modes are unselectable when no TargetCraft is bound.

A third, narrow family sits outside the self/target product:

- *Fixed-inertial* — **BurnVector** (v0.12+), a plant-only mode that
  fires along a unit direction captured in the inertial frame *at
  plant time* and held fixed (it does not re-derive from live state
  like the others). It exists to carry an arbitrary 3D departure Δv —
  specifically the fused-Lambert combined-transfer departure (see
  Transfer Plan), where the impulse folds a plane change into the
  raise and so points along no self-relative axis. The Vessel slews
  to the captured direction like any planted node.

_Avoid_: Vector mode (now ambiguous with BurnVector — say "Burn Mode"
for the selector, "BurnVector" for the fixed-inertial value), Heading,
Direction.

**Trigger Event**:
The condition that fires a Maneuver Node. Six options:

- *Absolute* — fires at a wall-clock-equivalent T+ time set at plant.
- *NextPeri* / *NextApo* — fires at the next periapsis / apoapsis crossing.
- *NextAN* / *NextDN* — fires at the next Ascending / Descending Node.
- *NextClosestApproach* — fires at the next closest approach to a bound
  TargetCraft. Only selectable when `World.Target.Kind == TargetCraft` at
  plant time; uses the same target snapshot mechanism as target-relative
  Burn Modes.

Non-Absolute events are lazy-resolved on the first tick after plant
(frozen once resolved so the Node can't chase a moving target time).
_Avoid_: Trigger condition, Firing rule.

**Trigger Time**:
The burn-**CENTER** moment recorded on a Maneuver Node — the planner's
intended firing point, not the burn start. For an Impulsive Burn
(Duration = 0) center == start == TriggerTime. For a Finite Burn the
integrator actually starts engine ignition at TriggerTime − Duration/2,
so the burn is centered on TriggerTime. Resolving a non-Absolute
Trigger Event writes the resolved instant into TriggerTime.
_Avoid_: BurnTime, FireTime (both read as "start of burn" — wrong by
half a Duration).

**Impulsive Burn** / **Finite Burn**:
Two execution modes for a Maneuver Node, selected by `Duration`:

- *Impulsive Burn* — `Duration == 0`. Instantaneous Δv applied at
  Trigger Time. The legacy v0.1 path; still used for planning math
  where finite-burn cosine loss is negligible.
- *Finite Burn* — `Duration > 0`. Sustained engine fire lasting up to
  Duration, or until DV is delivered, whichever first. RK4 propagation
  with rocket-equation mass loss. Warp is clamped to ≤10× during a
  Finite Burn.

A Manual Burn (player throttling without a Node) is always finite in
the same sense — the integrator runs the same RK4 path — but doesn't
carry a Duration field because the player decides when to cut off.
_Avoid_: Instant burn, Continuous burn.

**Fuel Type**:
The propellant-chemistry family of a Stage's main engine. Enumerable
and small: **Kerolox** (RP-1 / LOX — F-1, Merlin), **Hydrolox** (LH2 /
LOX — J-2, RS-25, RL-10), **Hypergolic** (Aerozine 50 / N2O4 — LM
descent, SPS), **Solid** (APCP — SLS SRB). Stored on the Stage as
catalog data, not derived from physical numbers. Drives the Launch
Sprite's flame colour via a fixed palette (kerolox = orange, hydrolox
= pale cyan, hypergolic = yellow-amber, solid = orange-red), so a
Saturn V's S-IC reads orange while its hydrolox upper stages read
pale-cyan — visible mid-flight stage character without HUD reads.
Distinct from [[#attitude--rcs|Monopropellant]], which names the RCS
propellant family rather than a main-engine fuel.
_Avoid_: Propellant Class (verbose), Engine Type (engine = hardware,
fuel-type = chemistry), Fuel (bare — means "main-engine propellant
mass" elsewhere in the codebase).

### Bodies & systems

**Body**:
A thing in space with gravity — the umbrella noun covering stars, planets,
and moons. The physics core treats all Bodies uniformly (mass, orbital
elements, SOI radius); Planet vs Moon distinction lives in the catalog
layer and drives planner selection, not the integrator.
_Avoid_: CelestialBody (the Go type name — verbose, leaks the package
boundary into prose).

**Planet**:
A Body whose Primary is the System's star. Carries a `Moons []Moon` list.
Interplanetary transfers between Planets use Hohmann / porkchop / Lambert
planners from heliocentric orbit.
_Avoid_: World (overloaded — `sim.World` is the simulator state, not a
planet).

**Moon**:
A Body whose Primary is a Planet (encoded as `AroundPlanet` on the
catalog entry). Encounters with Moons use the dedicated `moon_escape`
planner, not the heliocentric transfer planners — the math and the UI
flow are different. The moon→parent direction of that planner is the
targeted **Moon Return** (ADR 0013); the legacy `PlanMoonEscape`
function name is retained.
_Avoid_: Satellite (ambiguous with player-launched vessels), Subplanet.

**Primary**:
The Body that another Body or Vessel orbits — the gravitational parent
in the SOI hierarchy. Relative, not absolute: the Sun is Earth's
Primary, Earth is the Moon's Primary. Used to name reference frames
("rebase to the destination's primary frame") and to walk the
patched-conic SOI tree.
_Avoid_: Parent (ambiguous with scene-graph parents), Center,
Barycenter (the System's index-0 body may be a star, not a barycenter).

**System**:
A named collection of Bodies orbiting a common Primary — Sol, Lumen,
or a user-supplied overlay. Loaded from embedded `systems/*.json` plus
user files in `$XDG_CONFIG_HOME`; user files win on `systemName`
collision. Save files carry a `body_catalog_hash` so loading a save
under a different System catalog fails fast.

**Each Vessel is bound to exactly one System, fixed at spawn, for its
lifetime** — there is no interstellar transfer, SOI transitions are always
within one System, and [[#docking--coupling|Docking]] cannot cross Systems
(the same-SOI gate). The simulator integrates each Vessel against *its own*
System regardless of which System the camera is currently viewing, so a
parked Vessel in one System keeps orbiting correctly while the player flies
another in a second System. A Vessel's System is the System that was in view
when it was spawned (an *Alongside* spawn inherits the Active Vessel's System
instead, since it clones that Vessel's state). This lifts the original v0.1
"spacecraft restricted to Sol" cap (ADR 0015,
`designdocs/terminal-space-program/adr/0015-vessels-bound-to-system.md`).
_Avoid_: Galaxy, Universe, World. Home System / Host System (a Vessel does
not travel *between* Systems — the binding is permanent, not a base to
return to).

**Scale Class**:
A coarse size/difficulty tag shared by a System and a Loadout: **real**
(Sol-scale — Earth-class bodies, ~9.4 km/s to orbit) vs **stripped-back**
(Lumen-scale — ~1/10-linear bodies with Earth-like surface gravity,
~3.4 km/s to orbit, modelled on the Kerbal Space Program stock system).
Purely a classification: the integrator derives all dynamics from a
Body's mass and radius, so a System needs no Scale Class to work. The
tag drives the New vessel screen's **system filter** (v0.24 / ADR 0031) and the
per-craft Δv-to-orbit hint: the spawn picker shows only Loadouts whose
Scale Class matches the active System's by default, so Sol shows the
real fleet and Lumen shows the stripped-back fleet. The **System Filter**
is an opt-out — a show-all toggle (`[f]`) reveals every Loadout and
preserves the spawn-anywhere escape hatch as an explicit choice. (Prior to
ADR 0031, craft were **not** filtered; the old "best for" hint was the only
signal.) **Lumen** is the canonical stripped-back System; the **Kern Stack**
plus the full **Lumen Fleet** (v0.24 / ADR 0031) are its scale-matched
vehicles. Cite ADR 0031 for the filter reversal.
_Avoid_: Difficulty, Tier (overloaded), Realism mode.

**Sphere of Influence (SOI)**:
The spherical region around a Body inside which that Body's gravity
dominates and the patched-conic approximation treats it as the sole
attractor. The SOI boundary is where the integrator hands off from
one Primary to another (`internal/physics/soi`). Player-visible: the
HUD announces entries and exits, and warp clamps near boundaries.
_Avoid_: Hill sphere (mathematically distinct), Gravity well.

**SOI Pass**:
The predicted transit of the active Vessel's *live, unburned* trajectory
through a Body's **Sphere of Influence** — the always-on forecast of
where the current orbit will carry the Vessel *next*, drawn ahead of
arrival regardless of whether a **Target** is set or a Capture Burn is
planted. Detected by forward-propagating the live state across SOI
boundaries (the same SOI-segment predictor the planted-node legs use),
bounded a few **patches** deep. Characterised by its **Perilune** (the
closest approach to the passed Body) and **Time to Perilune**. A SOI Pass
whose Perilune falls below the Body's surface is an **Impact**. Once the
player plants a Capture Burn at Perilune the Pass becomes a closed
Capture Orbit — a different prediction (the node leg), not a SOI Pass.
After SOI entry the Pass persists as the *in-SOI residence* variant
(#157): while the Vessel is inside a non-root Body's SOI on a
trajectory that leaves it, the same picture — ring, Local-to-Body arc,
Perilune + SOI Exit markers, chip — draws around the current Primary
(no Entry marker; that crossing is in the past) and continues past the
exit into the onward path. A captured orbit (bound, apoapsis inside
the SOI) quiets it.
Distinct from **Encounter** (craft-to-craft — see Encounter math) and
from the **Target** slot (a SOI Pass renders whether or not the Body is
targeted). The HUD reports it as the SOI PASS block; on the orbit canvas
the in-SOI arc draws as a **Local-to-Body Arc** inside the Body's
**SOI Ring**, and the **Perilune** point carries a marker (the unified
marker glyph system).
Design: ADR 0019 (`adr/0019-soi-pass-forward-prediction.md`) in the
planning vault; markers per ADR 0020 (`adr/0020-unified-orbital-marker-glyphs.md`);
arc frame + camera per ADR 0021 (`adr/0021-player-owned-camera-local-to-body-arcs.md`).
_Avoid_: Encounter (reserved for craft-to-craft), Intercept / Approach
(Closest Approach is the craft-to-craft term), Conic patch (Patch names
the arc, not the event).

**Perilune**:
The **periapsis** of a SOI Pass measured in the passed Body's frame —
the lowest point of the predicted flyby. "Perilune" is used as the
general body-relative periapsis on any Body (not only Moons), reported as
an altitude above that Body's surface. Computed by the moon-frame
`targetPerilune` helper (hyperbolic elements, `rp = a·(1−e)`); paired
with **Time to Perilune**, the seconds until the Vessel reaches it.
_Avoid_: Periapsis (correct but unqualified — Perilune names the
body-relative apsis of the predicted Pass specifically).

**Local-to-Body Arc**:
How any predicted trajectory segment inside a foreign SOI is drawn:
sampled relative to the encounter Body and anchored at the Body's
*current* position, so the hyperbola wraps the Body's drawn disk and
converges to truth as arrival nears (ADR 0021 — KSP's local-to-body
conic mode). Replaces drawing those samples at their heliocentric
positions, where the Body's own motion smears the arc into an unreadable
streak many times the SOI. Applies to every foreign-SOI segment — live
Pass arc, counterfactual, and planted-node legs — so the pictures at one
Body never disagree. The arc meets the heliocentric transfer leg with a
deliberate break at the SOI boundary, made legible by the **SOI Ring**.
_Avoid_: Rebased arc (mechanism, not the name), Encounter arc
(Encounter is reserved for craft-to-craft), Relative mode (the KSP
setting this deliberately is *not*).

**SOI Ring**:
The dim dotted ring drawn at a Body's parent-relative **Sphere of
Influence** radius while a SOI Pass to it exists — including the
in-SOI escape-residence case (#157): while the active Vessel sits
*inside* a non-root Body's SOI on a trajectory that leaves it
(hyperbolic, or bound with apoapsis at/past the SOI radius), the ring
persists around the current Primary, so SOI entry doesn't switch the
boundary off mid-transit. Gives the **Local-to-Body Arc** its scale
and a boundary to visibly enter and exit on; carries the SOI Entry and
SOI Exit marker glyphs (ADR 0020 family, per ADR 0021). Quiet bodies —
no active Pass, or a captured orbit wholly inside the SOI — draw no
ring.
_Avoid_: SOI circle, Influence boundary (informal).

### Launch & landing

How a Vessel sits on (and gets put on) the surface of a Body. The
runtime state is **Landed**; the spawn-time placement that creates a
Landed Vessel is **Launchpad**; the physics fallback when an aerobraking
Vessel penetrates the surface is **Surface Contact** (which, despite
appearances, does *not* set Landed — see Flagged ambiguities).

**Landed**:
A Vessel state in which the integrator bypasses gravity, drag, and
thrust, and instead recomputes the Vessel's position each tick from
its body-fixed touchdown coordinates (`LandedLatDeg` / `LandedLonDeg`
when non-zero — for soft-landed vessels — falling back to
`LaunchLatDeg` / `LaunchLonDeg`, the original spawn site) using the
Primary's current rotation phase. Position rides the Primary's
body-fixed frame; velocity is set to ω × r each tick so a future
un-Landed transition releases the Vessel with full surface co-rotation
velocity — the ~465 m/s eastward boost at Earth's equator. Player
concept: the Vessel is *parked on the ground, moving with the ground*.

Every soft touchdown (either route below) also plants a flag **Site** at
the touchdown point (ADR 0066); a Launchpad spawn does not.

Set by:
- A **Launchpad** spawn (also sets [[#launchpad|OnPad]] true).
- A controlled-descent **Touchdown** — a Vessel with `CanSoftLand`
  arriving at the surface with `|V| < V_CRIT` and nose-aligned with
  local-vertical satisfies the touchdown predicate at the
  `physics.ClampToSurface` site and becomes Landed without the OnPad
  flag (v0.11.4+).
- A **Parachute**-decelerated Touchdown — a Vessel *without*
  `CanSoftLand` whose chute is **deployed** and which arrives with
  `|V| < V_CRIT` (nose-alignment waived) also becomes Landed (v0.12+,
  ADR 0008). The second non-engine route into Landed. See
  [[#parachute|Parachute]].

Cleared by engine ignition — either a Manual Burn (player presses
`b`) or a planted Maneuver Node firing on schedule. The clearing
transition releases the Vessel into normal integration with the
surface co-rotation velocity it had at the moment of ignition.
_Avoid_: On the pad (loses generality — Landed is a runtime state,
not a place; soft-landed Vessels are Landed too), Parked, Surface
Park, Grounded.

**Heading Trim** (grilled 2026-09-09, ADR 0049; resolves #453):
The player's control over which way an ascent goes. A commanded launch
heading, default 090° (due east), nudged ±5° per tap with `↑` / `↓`
(toward north / south) on the pad or mid-ascent, the same idiom as
**Pitch Trim** (`←` / `→`); both work in every flight view, and `|`
resets both trims. Each nav mode keeps its own pair (SURF and ORBIT share one; session-only for the modes not live). Holding `alt` makes any trim fine: `alt+↑` / `alt+↓`
are 1° heading steps, `alt+←` / `alt+→` 1° pitch (and `alt+z` / `alt+x`
1% throttle), so the exact heading a **Launch Window** names can be
commanded. Persisted on the Vessel. The hold is steered onto the commanded
heading first, then Pitch Trim leans it within that heading's vertical
plane (`spacecraft.ApplyTrims`, 2026-10-09). The earlier order, pitch
about local north and then a steer onto the heading, re-aimed `←`'s lean
onto the heading too, so off due east `←` and `→` tipped the same way.
Auto-Warp to a **Launch Window** sets it to the window's heading. Heading
away from east harvests less of the surface co-rotation velocity, which
is the only Δv cost. Shown as `heading: 090°` on GUIDANCE, identically
Landed or in flight, on an atmospheric world or an airless one alike
(ADR 0050 decision 9 — Luna, Glyph and every other airless world
previously showed no heading/inclination information at all while
Landed). Retired (ADR 0051): the row used to live on the SURFACE chip
(atmospheric pads) or the DESCENT chip (airless pads, which had no
SURFACE chip at all); GUIDANCE is now the one instrument box for both.
_Avoid_: Yaw trim (yaw is the camera control in the tilted view),
launch azimuth (as a player-facing label; the row says `heading:`),
Locked.

**Launch Autopilot** (ADR 0081, #1197):
The pilot's one number, an orbit altitude (`p l`), flown to a round orbit by the
Vessel itself: from the pad or an airless surface, or taken over part way up.
It holds the plane of the commanded heading, drops spent stages (never the
payload), cuts at a safe low orbit and flies the finishing burn at the high
point. Through air it flies a **pitch program** (straight up, one small
**kick**, then the nose along the airflow), above it a closed guidance law.
`hold:` names the phase: `Ascent rise`, `Ascent pitch`, `Ascent insertion`,
`Ascent coast`.
_Avoid_: Autolaunch, launch assist, gravity turn (only the middle of it is one).

**Pitch Trim** (2026-10-09, playtest; amends ADR 0049 decision 4):
A standing lean of the nose off the active hold, `→` / `←` in 5° steps
(`alt` for 1°), reset with `|`. `→` leans toward the commanded heading
(see **Heading Trim**), `←` back from it, in that heading's vertical
plane. Read on GUIDANCE's and the Proximity view's `trim:` row as **up**
or **down** against the hold, worked out from where the nose actually
moves (`World.TrimNoseDownDeg`): `→` reads `15° down` on the pad and on a
prograde climb, and `15° up` against a retrograde hold, where it raises the
nose. `15° down` on a level prograde nose is the navball's `pitch -15°`.
_Avoid_: East / west (true only at a due-east heading; Jason trimmed to a
045° window and still read "east"), downrange (overflows GUIDANCE's
7-cell value and moved the left boxes), prograde / retrograde (those name
holds, and `→` moves the nose *away* from a prograde marker), a signed
`+15°` (read as contradicting the navball's `pitch -15°`, #548).

**Pitch Trim in SITE** (ADR 0067 P33; amends the entry above):
Under the `q` nose hold `←` / `→` lean the guidance nose 5° (`alt` 1°) as on
any hold, and the first `↑` / `↓` takes the cross axis from the guidance
until `|` hands both back; `miss:` / `cross:` include the trim. Under `p n`
(`Site+ auto`) the arrows move the **Aim Point** instead.

**Pitch Trim in PORT** (ADR 0055 slice 3; amends the entry above):
With NavMode PORT the arrows are port-face trims instead: `PortPitchTrim` /
`PortYawTrim`, `↑` / `↓` up / down and `←` / `→` left / right, 1° a press
(`alt` 0.25°), applied after the hold as a vector lean in the port face's
basis, and read on the `trim:` row as `1° up  2° left (port)`. `|` clears
them. Session-only (never saved); one trim pair is live at a time: entering
PORT zeroes the surface pair, leaving PORT or changing target zeroes the
port pair. The **Magnet** ignores the pair.

**Launch Window** (grilled 2026-10-03, G6, #460): While Landed with a
target set, the next time the rotating pad sweeps through the target's
orbital plane, and the heading that pass wants. Shown on NAVIGATION's
`plan:` row (which has no planted plan to show on the pad):
`plan:  window T-11h03m at 045°, lead +12°`. The time does not move with
the commanded **Heading Trim**; it is the nearest pass and rolls to the
other pass (the mirror heading, e.g. 135°) once the first is gone, and the
heading follows the target's own direction of travel. `lead` is the target's
lead angle at that pass. When the pad's latitude is above the plane's tilt
(KSC to the Moon) no heading ever lines up, and the row reads the best
the pad will do instead, `window best 9.17° T-2h46m`. TARGET's `Δincl:` keeps
ticking for the heading actually commanded. Auto-Warp (`;` / `[»Burn]`)
on the pad warps to 30 s before the window (the best moment when there is
no pass) and sets the **Heading Trim** to the heading the row names, to the
whole degree, once at engage (`↑` / `↓` during the warp stick); inside the last 30 s
there is nothing to warp to, so `;` only turns the heading to the window's
and says so (`heading 045° for the launch window`, #582 L3; `|` still
clears both trims); with no
pass, that is the heading the best figure is measured for (due east for a
prograde target).
_Avoid_: Launch azimuth, none (the no-pass row never says "none"),
launch window as the word for a transfer window (those are Porkchop
plots).

**Inclination Floor** (grilled 2026-09-09, ADR 0049; extended by ADR
0050; placement updated by ADR 0051):
The lowest inclination reachable from a pad: |launch latitude|. Any
inclination at or above it, prograde or retrograde, is reachable by
choosing a **Heading Trim**; due east gives the floor itself. The
Landed `incl:` row, on NAVIGATION (the SURFACE and DESCENT chips it
used to live on are both retired), shows the inclination the commanded
heading yields with the floor as a tag, `incl: 28.6° (min 28.6°)`, and
never says "locked", since nothing is. `Δincl:` moved to the TARGET
box only (ADR 0051 decision 11, ending the duplicate the pad and the
in-flight TARGET chip used to both carry): the plane angle an ascent
lit *now* would leave to the Target's plane, which sweeps with the
Primary's rotation so pad warp visibly changes it, drawn for every
vessel (a dash cell with no target) rather than only appearing once
one is set.

**`Δincl:` reads against a targeted vessel as well as a body** (ADR
0050 decision 6): withheld unless the target shares the Active
Vessel's Primary (`TargetSharesActivePrimary` — a vessel target in a
different SOI would otherwise mix its own orbit with its Primary's
motion, reading as a fast-opening window that isn't one), and withheld
at a pole on either end, own vessel or target (`orbital.PlaneNormalOK`,
a *relative* `|r×v|` threshold rather than the old exact-zero test — a
real pole is never exactly zero, so the old guards let a shipped North
Pole preset through as floating-point noise). A **landed** vessel
target has no orbit to measure, so the figure is its due-east launch
plane (`r×v` for its co-rotation state), as is a surface site's; the
row reads the bare angle (`Δincl: 53.59°`), since a `(due east)` tag
pushed `lead:` off its column.
_Avoid_: Launch lat (the old row label), locked, minimum inclination
(say Inclination Floor).

**Depart** (grilled 2026-09-10, ADR 0050; placement updated by ADR
0051):
The `depart:` row, alongside every `incl:` row, on NAVIGATION's fifth
row (with `e:`, one instrument box, Landed or in flight):
the angle between the orbit you'd reach (or are in) and the plane the
world beneath you travels in, e.g. Luna's own orbit around Earth for a
Luna pad, the ecliptic for an Earth pad (Earth's orbital inclination to
the ecliptic is ~0.00005°, so the two agree there). This is the plane a
departure actually wants — leaving Luna for Earth wants Luna's orbit
plane, leaving Earth for Mars wants the ecliptic — not the ecliptic
everywhere, which is frozen on every moon. On the pad it carries
`(best N°)`, the lowest value reachable by waiting, mirroring the
**Inclination Floor**'s `(min N°)` sitting directly above it; in
orbit the suffix is dropped, since an orbital plane is fixed under
two-body coast so the value on screen is already the best one.
The cell (not the row) reads `—` where the world's spin axis and its
own orbital-plane normal sit within 0.005° of each other, so nothing
can move: frozen on Kern, Cursor, Shell and Pipe; alive on Earth, Mars,
Mercury, Luna, Glyph, Ember, Rust and Daemon. Under ADR 0051's two
readings per row the row itself always exists, for `e:` regardless of
what `depart:` reads, so "hide the row" (ADR 0050's original wording)
has only one reading left: the dash. Ninth F1 READOUT GLOSSARY entry.
`dir:` used to be this row's third cell (prograde/retrograde, which way
the orbit runs); #478 A3 moved it onto `incl:` instead as a `pro`/
`retro` tag and dropped the cell, since direction belongs with the
angle it describes.
_Avoid_: Ecliptic (the reference is the *local* world's own orbital
plane, not always the ecliptic — false on a moon), Departure angle
(bare), Hidden row (say Dash cell; the row is never hidden, only the
`depart:` value).

**OnPad**:
A flag on a Vessel that's *currently* sitting at its original
Launchpad spawn awaiting first ignition. Set true by a **Launchpad**
spawn, cleared on the first `Landed=false` transition (i.e., the
moment the rocket first leaves the pad). Distinct from **Landed**:
a soft-landed Vessel that returned from flight is Landed=true,
OnPad=false. Used to gate the [[#view--projection|ViewLaunch]] auto-
route handler, which fires only on `OnPad && Landed-transition` —
soft-land touchdowns don't drag the player into a chase-cam view.
v0.11.4+.
_Avoid_: PreLaunch, AwaitingIgnition (verbose), Fresh.

**Crashed**:
A terminal Vessel state caused by a destructive surface arrival —
contact velocity above `V_CRIT`, off-vertical attitude, or a Vessel
without `CanSoftLand` regardless of how gently it touched. Set at
the `physics.ClampToSurface` site when the Touchdown predicate fails.
Integration is skipped (no gravity, no drag, no slew) and, since ADR
0066, the wreck is pinned to its impact latitude and longitude like a
**Landed** Vessel (before that its inertial position was frozen and the
ground turned under it; a wreck from an older save, with no stored
coordinates, still drifts, #881); rendering uses the composed-stage sprite
in `ColorDim` with no engine flame, and a `☠` **Site** of kind wreck is
planted at the point.
Crashed Vessels persist in the slate as visible wreckage at the
impact point until the player invokes **End Flight** (`N` key,
confirm prompt) to remove them from the world; the wreck Site stays.

Player concept: the Vessel is destroyed; the wreckage is a marker,
not a controllable craft. Auto-switch active to the next Vessel in
the slate on end-flight; falls back to no active Vessel if the
wreckage was the only one. v0.11.4+.
_Avoid_: Destroyed (used in casual prose but not the canonical
state name), Killed, Dead, Wreckage (the *visible artefact* of a
Crashed Vessel, not the state itself).

**Launchpad**:
A Vessel spawn variant that places the new Vessel on the surface of a
Body at altitude 0, co-rotating with the ground. Distinct from the
default *orbital* spawn (drops the Vessel into a circular orbit at
altitude) and the *alongside* spawn (clones the active Vessel's state
with a small offset for docking practice). Selected from the spawn
form's Start row (circular orbit / launchpad / alongside).

Side effects of a Launchpad spawn, all baked into the spawn path:

- Sets the Vessel to **Landed** so the integrator begins the body-fixed
  bypass on the first tick.
- Initializes attitude to **RadialOut** (straight up — vertical ascent)
  so pressing `b` ignites pointing skyward; the prior default of
  Prograde points along surface co-rotation velocity (eastward along
  the ground), which would slide the Vessel sideways rather than
  lift it off.
- Auto-snaps [[#attitude--rcs|NavMode]] from NavOrbit to NavSurface
  (idempotent on NavSurface; never lifts NavTarget here because the
  active-Vessel switch has already downgraded NavTarget when the
  new Vessel has no bound TargetCraft).

Where on the Body the Vessel is placed is a separate decision — see
**Launch Site**.
_Avoid_: Pad spawn, Surface spawn (ambiguous with future non-launchpad
surface placements), Ground spawn.

**Launch Site**:
A (latitude, longitude) pair on a Body that a **Launchpad** spawn
places the Vessel at. The New vessel screen ships a preset cycle — default
is "KSC" (28.6083°N, -80.604°E east of the Body's prime meridian),
matching Kennedy Space Center's LC-39A. Lumen's default is instead the
Equator preset, labelled "Kern Space Center" (`sim.LaunchSiteLabel`; the
catalog is untouched, so `body_catalog_hash` does not move). Latitude is degrees north
positive; longitude is degrees east positive of the Body's
**pseudo-Greenwich** prime meridian (the longitude line that aligns
with world +X at simTime = 0). Without an explicit longitude offset
a Vessel's spawn longitude would depend only on sim time (the Body's
rotation phase), so successive launches at different sim times would
spawn at different points; with it, KSC stays at KSC regardless of
the clock. A Vessel has a Launch Site only if it was spawned onto a pad
(or jettisoned from a landed one); a Vessel spawned in orbit has none, and
the launch view shows no downrange for it.

Currently a UI-layer preset list (the New vessel screen), not a first-class
named entity in the simulation — once spawned, the Vessel carries only
the resolved `LaunchLatDeg` / `LaunchLonDeg` numbers, not the site
name.
_Avoid_: Spawn site, Launch coordinates, Pad location, KSC (a specific
Launch Site, not the general term).

**Surface Contact**:
The physics event that fires inside the integrator when a Vessel's
sub-step puts |R| below the Primary's mean radius. As of v0.11.4 the
clamp site evaluates the **Touchdown** predicate (`CanSoftLand`
catalog gate + `|V_impact| < V_CRIT` + nose-alignment > NOSE_TOL)
and routes to one of two outcomes:

- **Touchdown** — predicate satisfied → Vessel becomes **Landed**
  at the impact (lat, lon).
- **Crash** — predicate fails on velocity / attitude / capability →
  Vessel becomes **Crashed**. A non-`CanSoftLand` Vessel that grazes
  the surface gently lands here too — it is Crashed, not a third
  state.

The classification is exhaustive: every Surface Contact resolves to
Landed or Crashed. ADR 0004 originally shipped a vestigial third
"fallback" bucket (zero-V, neither flag set) as a defensive
placeholder; v0.11.x playtest confirmed it never occurs in practice
(`TestImpactorTrajectoryHitsSurfacePredicate` pins this), and v0.12.0
deleted it.

Without the clamp the gravity singularity at r → 0 would slingshot
the Vessel back out at huge velocity.
_Avoid_: Crash (use **Crashed** for the runtime state; **Surface
Contact** is the physics event that decides which outcome fires),
Ground hit, Impact (acceptable casual prose, but Surface Contact
is the canonical term for the integrator event).

**Touchdown** / **Crash**:
The two outcomes of a Vessel arriving at a Body's surface,
distinguished by the kinematic + capability predicate evaluated at
the **Surface Contact** site:

- **Touchdown** — a controlled arrival within velocity and
  orientation tolerances. Two routes qualify, each with its own
  gates: the **engine route** —
  `vessel.CanSoftLand && |V_impact| < V_CRIT && nose·local_up >
  NOSE_TOL` (a Vessel designed to thrust in); and the **chute route**
  (v0.12+, ADR 0008) — `chuteDeployed && |V_impact| < V_CRIT`, which
  **waives** the nose-alignment gate because a [[#parachute|Parachute]]
  is the stabiliser, not the pilot's attitude. Either produces a
  **Landed** Vessel that co-rotates with the ground, preserves fuel and
  stage state, and can re-ignite for liftoff (the same end-state a
  **Launchpad** spawn creates, but earned through controlled descent
  rather than spawned in).
- **Crash** — an arrival outside those tolerances — excess descent
  velocity, off-vertical attitude (engine route), or a Vessel with
  neither `CanSoftLand` nor a deployed chute regardless of how gently
  it touched. Produces a **Crashed** Vessel (terminal state, removed
  via End Flight).

Differentiated in code as of v0.11.4 (see ADR 0004 in the planning vault,
`designdocs/terminal-space-program/adr/0004-crashed-landed-lifecycle.md`);
the chute route added v0.12+ (see ADR 0008,
`designdocs/terminal-space-program/adr/0008-parachutes-atmospheric-descent-recovery.md`).
Constants `V_CRIT = 10 m/s`, `NOSE_TOL = 0.7` (≈ 45° from
local-vertical); both retunable.
_Avoid_: Soft landing / Hard landing (longer; "Landing" alone
overloads with the cluster heading), Successful landing / Unsuccessful
landing (asymmetric and verbose).

**Parachute**:
A capsule-class recovery device giving a Vessel *without*
[[#touchdown--crash|CanSoftLand]] a non-engine route to a soft
**Touchdown** via aerodynamic deceleration (v0.12+, ADR 0008). Two
parts, mirroring the `CanSoftLand` capability/state split:

- *Capability* — a per-**Stage** catalog flag (`HasParachute`),
  synced to a Vessel-level mirror from `Stages[0]` like
  [[#touchdown--crash|CanSoftLand]] and
  [[#ballistic-coefficient-bc|Ballistic Coefficient]]. Rides the
  hardware across a decouple. Today's bearers: the `csm` stage and a
  standalone re-entry capsule loadout.
- *Deploy state* — a runtime enum on the Vessel (beside **Landed** /
  **Crashed**): **Stowed** → **Armed** → **Deployed**, one-way,
  Deployed terminal. There is **no torn / failure state** — the chute
  is forgiving (over-speed tearing was considered and cut).

Lifecycle: the player **arms** the chute through the ordinary
[[#vessel-construction--lifecycle|Stage]] (`space`) action — it is
"just another staging action," not a new key. Because the chute rides
the surviving *top* stage and `space` pops the *bottom*, arming is the
final staging action once the Vessel is its bare chute-bearing stage;
allowed in any conditions, including vacuum. An armed chute
**auto-deploys** the first tick dynamic pressure
`q = 0.5 · ρ · |v_rel|²` reaches `ChuteDeployQMin`. While **Deployed**,
`EffectiveBallisticCoefficient()` returns a fixed `ChuteDeployedBC`
(≈0.3 m²/kg) — an absolute replace (the canopy swamps the capsule's own
drag), so terminal velocity `v_term = √(2g/(ρ·BC))` ≈ 7.4 m/s at Earth
sea level, **mass-independent** and comfortably under `V_CRIT`. Rendered
as a HUD state + descent-rate readout, plus a synthetic braille canopy
above the top stage in [[#launch-sprite|ViewLaunch]].
_Avoid_: Chute (fine in code/prose shorthand; **Parachute** is the
canonical noun), Drogue (a specific reefed-stage chute the model
doesn't have yet), Airbrake (a different drag device).

### Atmosphere & drag

How a Body's gaseous envelope decelerates a Vessel moving through it.
Cluster anchors: **Atmosphere** is the per-Body model; **Drag** is the
force it produces; **Ballistic Coefficient** is the per-Vessel
tunability. The codebase's BC is the *inverse* of aerospace-standard
BC — see Flagged ambiguities.

**Atmosphere**:
A per-Body exponential-density model of its gaseous envelope —
optional, absent for vacuum Bodies (most Moons, asteroids). Parametrised
by **Scale Height**, **Surface Density**, and **Cutoff Altitude**;
density falls off exponentially with altitude up to the cutoff, then is
treated as identically zero (a hard edge, not a smooth taper). Drives
**Drag** on Vessels passing through it and the haze tint the renderer
paints near the limb.
_Avoid_: Air (informal — exception: **Air-Relative Velocity**), Atmo
(in prose), Sky.

**Atmospheric Density** (ρ):
Mass per unit volume of the **Atmosphere** at a given altitude,
computed from the Body's model: ρ(h) = ρ₀ · exp(-h / H), zero above
**Cutoff Altitude**. The multiplicative scalar in the **Drag**
acceleration; halving ρ halves Drag. Reads ρ₀ = **Surface Density** and
H = **Scale Height** from the Body's catalog entry.
_Avoid_: Air density (acceptable casual prose), Density (ambiguous
with body mass density).

**Scale Height** (H):
The altitude increment over which **Atmospheric Density** drops by a
factor of 1/e. Larger H = thicker atmosphere reaching higher; Earth's
H ≈ 8.5 km, so density at 17 km is ~14% of sea level. Per-Body, set in
the catalog.
_Avoid_: H (in prose; reserve for formulas), Density scale.

**Surface Density** (ρ₀):
**Atmospheric Density** at altitude 0 — the anchor of the exponential
profile. Per-Body, set in the catalog. Player-relevant mainly at
liftoff, where it sets the maximum **Drag** a launching Vessel sees.
_Avoid_: Sea-level density (correct on Earth but most Bodies don't have
a sea), Ground density.

**Cutoff Altitude**:
The altitude above a Body at which **Atmospheric Density** is treated as
identically zero — no Drag, no haze contribution. A hard sentinel, not
a smooth taper; physically the atmosphere extends further but the
contribution is negligible. Per-Body, set in the catalog. Player concept:
"above the cutoff" = in vacuum.
_Avoid_: Kármán line (Earth-specific term loaded with historical and
regulatory baggage; the simulator's cutoff is purely numerical), Top
of atmosphere.

**Drag**:
The retarding acceleration on a Vessel moving through a Body's
**Atmosphere**, opposing the **Air-Relative Velocity**:
a = −0.5 · ρ · |v_rel|² · BC · v̂_rel. Magnitude scales with the square
of relative speed and linearly with **Atmospheric Density** and
**Ballistic Coefficient**. Zero outside the atmosphere (vacuum Body,
altitude above **Cutoff Altitude**, or BC ≤ 0).
_Avoid_: Air resistance (correct everyday prose, but Drag is the
canonical term), Friction (wrong — drag is dynamic-pressure, not
contact friction).

**Air-Relative Velocity** (v_rel):
The Vessel's velocity relative to the co-rotating **Atmosphere** —
v_rel = v − ω × r, where ω is the Primary's spin angular-velocity
vector and r is the Vessel's position. The vector **Drag** opposes;
a Vessel sitting motionless in inertial frame at Earth's equator has
|v_rel| ≈ 465 m/s eastward and feels Drag against that flow. For an
orbiting Vessel, |v_rel| is slightly less than inertial speed when
prograde and slightly more when retrograde (Earth's surface rotates
~6% as fast as LEO orbital speed).

**Engineering caveat:** the ω used by Drag is **Z-aligned** (the
atmosphere is modelled as co-rotating about world +Z at one sidereal
period), *not* the tilted spin axis used elsewhere — notably the
**Launchpad**-spawn surface co-rotation velocity, which uses the full
tilted axis. The two ω's agree for zero-tilt Bodies; for tilted ones
(Earth at ~23.4°) they disagree by a few percent in magnitude plus a
Z component. A launchpad-spawned Vessel's spawn velocity (tilted ω × r)
therefore drifts slightly from Drag's "wind" (Z-aligned ω × r); the
residual aerodynamic force at altitude 0 is typically negligible. Drag
keeps the approximation for back-compat with v0.8.4.
_Avoid_: Wind-relative velocity (misleading — the atmosphere co-rotates,
it doesn't blow), Atmospheric velocity (ambiguous — reads as "the
atmosphere's velocity"), Relative velocity (overloaded — encounter math
uses "relative velocity" between two Vessels).

**Ballistic Coefficient** (BC):
The per-Stage tunability of **Drag** — how draggy a Vessel is per unit
dynamic pressure. Defined in this codebase as `BC = C_D · A / m` (units
m²/kg), the multiplicative factor in the Drag acceleration, so **higher
BC means draggier**. This is the *inverse* of the aerospace-standard
BC (`BC = m / (C_D · A)`, kg/m², higher = less draggy because a heavier
projectile sheds speed slower) — see Flagged ambiguities for the
reciprocal-conversion rule when importing values from aerospace tables.

Per-Stage primarily — each **Stage** carries its own BC so a Saturn V
launch can model a heavier draggier boost stage and a sleeker upper
stage without one field on the Vessel. The effective BC the integrator
multiplies is the **bottom stage's** (`Stages[0]`) — the
currently-firing / outermost stage is the one in the flow. Falls back
to a Vessel-level legacy field for saves predating per-Stage BC, then
to the default 0.01 m²/kg (the S-IVB-1 baseline — a "generic launcher"
draggability anchor). A Vessel with `BC ≤ 0` feels no Drag at all.
A **deployed** [[#parachute|Parachute]] short-circuits this whole
chain — `EffectiveBallisticCoefficient()` returns a fixed
`ChuteDeployedBC` (≈0.3 m²/kg) outright while the chute is up (v0.12+,
ADR 0008).
_Avoid_: Drag coefficient (collides with the aerospace dimensionless
C_D), Drag factor (no inheritance), B-coefficient.

**Aerobraking**:
Using **Drag** deliberately to lose orbital energy — apoapsis reduction
without spending Δv. In the strict sense: a series of shallow periapsis
passes that gradually lower apoapsis over many orbits. Real-mission
technique (Mars Reconnaissance Orbiter spent ~6 months aerobraking
down to its science orbit); KSP players use it for fuel-light planetary
captures.

Drag is drag — the simulator has no dedicated "aerobraking mode." Two
related variants share the same physics, differentiated only by **how
much** Drag is applied, **for how long**, and what **external
adjustments** (periapsis-raise burns, attitude trims) the player makes
between passes:

- **Aerocapture** — a single *deep* pass that converts an arrival
  hyperbola into a captured orbit on first contact. The aggressive
  variant; the entire energy delta happens in one atmospheric arc.
- **Re-entry** — descent through the atmosphere intended to reach the
  surface (controlled or otherwise). The Vessel does not come back out;
  the pass ends in **Surface Contact**.

Pre-condition for any of the three: a low enough periapsis to dip below
**Cutoff Altitude**. None has dedicated planner or HUD support — the
player flies the geometry, the integrator does the rest.
_Avoid_: Aerobrake (verb, fine in prose; the noun is Aerobraking),
Atmospheric braking (correct but verbose).

### Attitude & RCS

How the Vessel points itself, rotates between commanded headings, and
uses its secondary propulsion system. Distinct from Maneuver & thrust:
that section covers *where* the Δv goes; this one covers *how the
nose gets there*.

**Attitude**:
The Vessel's physical nose direction — a unit vector
(`CurrentAttitudeDir`) in the same frame as its state. Distinct from
velocity: a Vessel can coast prograde while pointing radial-out.
Two states matter:

- *Actual attitude* — where the nose actually points right now.
- *Commanded direction* — where the player has told it to point,
  selected via **AttitudeMode** (a [[#maneuver--thrust|Burn Mode]] value
  reused for live manual flight) and recomputed each tick from the
  Vessel's current state.

Slew chases commanded; Cosine Loss is what you pay if the engine
fires before they line up. Persisted in saves so a slew-in-progress
restores correctly across reloads.
_Avoid_: Orientation, Heading, Nose vector, Pointing.

**Slew**:
The act of rotating Attitude toward the commanded direction. Constant
angular velocity in sim-time, capped at the loadout's **Slew Rate**
(deg/s, default 15°/s — ≈12 s for a 180° flip). At very high Warp,
sim-time `dt` per Tick is large enough that the slew completes in
one Tick — the accepted "effectively instant at high warp" behaviour.
Two refinements:

- *Lead-compensated slew* — for a planted Maneuver Node, the slew
  auto-starts `slew_angle / SlewRate` before Trigger Time so the
  Vessel is aligned at ignition. Preserves planted-node Δv accuracy
  without forcing the player to manage timing.
- *InstantSAS* — a player override that snaps Attitude to the
  commanded direction immediately, skipping the slew. The "magic
  SAS" escape hatch.
_Avoid_: Rotate, Reorient.

**Cosine Loss**:
The Δv loss when the engine fires while Attitude is misaligned with
the commanded direction by angle θ — only `cos(θ)` of the integrated
Δv goes along the intended axis; the rest pushes off-axis and is
wasted. The intended consequence of the slew-then-burn model: a
player who starts a Burn before alignment is complete loses real Δv,
and lead-compensated slew on planted nodes is the escape hatch that
preserves planner accuracy.
_Avoid_: Steering loss (correct in aerospace but ambiguous —
"steering loss" also covers gravity-turn losses).

**RCS**:
The Vessel's Reaction Control System — low-thrust monopropellant
thrusters used for fine attitude work and proximity ops, separate
from the main engine. Player engages via **EngineMode** (`EngineMain`
vs `EngineRCS`); planted Maneuver Nodes always use the main engine
regardless of EngineMode. In RCS mode, each attitude key press fires
a discrete pulse delivering a fixed Δv quantum (0.1 m/s in v0.10);
holding a key streams pulses. Fuel comes from a separate
**Monopropellant** ("Monoprop") tank with its own capacity, distinct
from the main-engine fuel on `Stages[0]`.
_Avoid_: Thrusters (ambiguous — main engine also thrusts), Cold-gas
(implementation flavor not enforced), Maneuvering jets.

### Docking & coupling

How two Vessels fuse into one and how that fusion comes apart.
Cluster anchors: **Docking** / **Undocking** are the actions; the
result is a **Composite**; the threshold that fires Docking is the
**Docking Gate**, tested between two **Docking Ports**, and closed by
the **Magnet**; pre-Docking identities are preserved as **Docked
Components**. "Component" and "Stage" are easily confused — see
Flagged ambiguities.

**Docking** / **Undocking**:
The act of fusing two Vessels into one **Composite** (Docking) and the
inverse (Undocking). Docking fires when the **Docking Gate** holds at a
**Docking Port** for one tick and the **Magnet** then closes the last half
metre; it never fires at a distance. Undocking fires on `U` against a
Composite and opens the newest **Dock Seam** only (ADR 0063): the last
vessel docked leaves, the rest stays joined. On an authored **Batch** `U`
asks first and numbers the pieces (ADR 0059).

Docking keeps the lead partner's position (its hull does not move), takes
the momentum-conserving velocity, sums the pools and concatenates the
roles; the lead's identity (name, glyph, colour, Nodes, Burn, attitude
mode) survives and the partner becomes a **Docked Component** stacked above
the **Dock Seam**, drawn nose to the seam.

Undocking (ADR 0074) is a general release: `U` opens a list of every docked
vessel but the **Parent** (also with only two joined), each with the port it
hangs on, and the one chosen leaves with whatever is docked through it while
the rest stays joined. It leaves in place, where its hull was drawn, pointing
back along its seam, with a 0.05 m/s **Spring Release** shared by
mass; the live per-stage fuel comes back with it (the legacy prorate applies
only to pre-ADR-0009 saves). The side holding the flown vessel keeps its ID,
slot, target and hold, and the released one gets the ID it docked with (so a
target on it resolves again). The flown vessel resumes the hold it flew before
the latch (`Inertial` when the record predates schema 20); the released one holds
`Inertial`, so its port does not swing with the orbit while you back off.
Composite-level state (Nodes, active Burn, Manual Burn, engine mode) is dropped
on a split. The pair is held apart by the
**Re-arm Latch** until its ports clear 5 m or ten minutes pass, or `alt+u`
clears it. A stack shared with a friend lists the same rows; each seat may
release only what it could before (the owner releases the friend's vessel
through the dock ledger, the friend releases their own).
_Avoid_: Demate (as the verb for this), Fuse / Split, Couple / Decouple (collides with
**Stage** decoupling).

**Composite**:
A Vessel formed by **Docking** two or more pre-Dock Vessels. From the
simulator's perspective a Composite is a Vessel like any other —
same type, same `World.Crafts` slot, same integrator path; the
"composite-ness" is a property (`len(DockedComponents) ≥ 2`), not a
separate kind of entity.

Load-bearing structural rule: the Composite's bottom stage
(`Stages[0]`) is **unchanged from the lead partner's pre-Dock
bottom** — the active partner's currently-firing engine. The
partner's stages stack on **top** of the lead's. Two consequences:

- The player keeps firing the same engine they were firing before
  Docking — no mid-flight engine swap.
- The stage-stack ordering matches the natural along-Stage-boundary
  Undocking flow: the partner's stages, appended on top, peel off as
  a unit when Undocking fires.

_Avoid_: Composite Vessel (acceptable long form when ambiguity
threatens), Stack (collides with the **Stage** stack — the propulsion
ordering), Docked Vessel (emphasises the act, not the state).

**Docking Gate**:
The threshold at which **Docking** starts, tested every tick between the
two **Docking Ports** of a pair in the same SOI, neither Landed, not two
debris stages, not latched. Three terms, all required on the same tick:

- **Port range**: port to port within 0.5 m.
- **Docking Velocity**: relative speed under 0.1 m/s, read at the ports: the
  velocity of each port point (the vessel's velocity plus the
  attitude-rate term, since a stack pivots about its center of mass), the same
  number as the chip's `rel speed:` and `closing:` and the Proximity ring.
- **Alignment**: the two noses within 4° of pointing at each other, read on
  the chip as `misalign:` (see **Misalign**); the lateral miss across the
  port face is `lateral:` (see **Lateral**).

The **Docking Distance** (50 m) survives as the ring on the Proximity View,
the Proximity fit floor, the warp-cap zone and every "clear of the pair"
push; it is no longer a capture distance. The Alongside spawn (the third
New vessel Start after orbital and **Launchpad**) places a new
Vessel 25 m port to port ahead of the active Vessel's nose, pointing back
at it: a straight, slow approach away from a dock, never inside the gate.
Same-SOI is a hard prerequisite: two Vessels whose Primary IDs differ do
not dock even if their inertial positions coincide. Against a friend's
Vessel the gate is the same, measured from the approacher's side against the
**Ghost**'s last reported hull and port.
_Avoid_: Docking window (collides with launch / transfer windows, which are
time intervals), Docking envelope, Docking threshold.

**Docking Port**:
A place on a Vessel where it can dock, each one on a **Port End**. Most parts
have the one at the nose (`top`, the end away from the engine) and the
Gateway's HALO has four. A catalog part lists its `ports` and a composed stage
gets one from the **Docking Port** component (a **Component** of kind
structure); the ports are copied onto the runtime Stage when it is built
and saved with it (schema 15), never looked up by name. A Vessel whose stages
have no ports cannot dock at all, and a loaded carrier has none until its last
payload is deployed. A **Composite** exposes the ports that are still free on
any of its parts: a station with visitors on its sides still has its other
ends. Any port mates with any port, no sizes. A port sits at the drawn end of its part
(half a sprite row inside `rows x 1.5 m` from the Vessel's position at the
nose; the radial ones on the part's side, in the orbit plane). On screen: `· port` on the VAB stage header,
`port: nose` in the VAB's Inspect, and a `○` on the hull in the Proximity
View, TARGET green for the aimed one, your vessel's colour for yours; every
open port of the target is ringed and named there.
_Avoid_: Docking node, Hatch, Clamp, Part (the catalog word), derived port
(the pre-schema-15 rule).

**Misalign**:
The **Docking Gate**'s alignment term as the PROXIMITY chip prints it,
`misalign: 5° off  (need < 4°)`: the angle between your axis and the reverse
of the Target's. Zero whenever the noses are parallel, however far off the
line you sit. Its two components across the port face, up and right, are
`MisalignUpDeg` / `MisalignRightDeg` on the Proximity state, and read as the
navball's `pitch` / `yaw` row in PORT (positive = nose above / right of
parallel). IDSS "pitch/yaw misalignment".
_Avoid_: Align / alignment (the old row label), Angle off, Attitude error.

**Lateral**:
The Target's port across your port face, up/down and left/right in metres,
`lateral: 17.7 m ↓  0.0 m ◂`: the sliding cue, the two numbers the
`w` / `s` / `a` / `d` PORT pulses move. IDSS and Shuttle "lateral
misalignment".
_Avoid_: Off-axis (the old row label), Offset, Miss distance.

**Port Line**:
The dashed line between the two **Docking Ports** in the Proximity View,
labelled with its length. It turns solid TARGET green the tick the
**Docking Gate** holds and stays so through the **Magnet**'s pull. Never
disagrees with the gate: the same predicate drives both.
_Avoid_: Capture line, Dock vector.

**Magnet**:
The five seconds between the **Docking Gate** holding and the **Composite**
existing. The flown Vessel (the active one if it is in the pair, else the
lighter) is pulled the last half metre onto the port axis at 1x warp with
its hands off (RCS pulses and attitude keys ignored, its slew suspended,
`port: ... capturing` on the chip); the other Vessel is not moved. If the
other Vessel leaves the gate during the pull the Magnet lets go and nothing
fuses. Completing the pull is the Docking. Cross-player, the approacher
flies it: the same gate and Magnet run against a **Ghost**'s reported port in
the approacher's own World, the Magnet moves only the approacher (the friend
is not asked and nothing of theirs moves), and the ledger Claim is filed when
the pull completes, not when the gate first holds.
_Avoid_: Soft capture, Auto-dock, Snap.

**Approacher**:
The one seat of a cross-player pair that runs the **Magnet** and, when it
completes, files the Claim and so owns the **Composite**; the other seat is
hands-off, unmoved, and rides in the approacher's stack. Both seats name the
same approacher without a round trip, from intent each publishes on the host:
the rendezvous initiator (ADR 0037) first, else the seat that has the other's
vessel targeted, else the lower (owner fingerprint, vessel ID). Never tick
order, and never the physics: a port gate is symmetric, so relative motion
cannot say who closed on whom. Once a pull runs, the pair is latched to its
puller until the pull completes or lets go.
_Avoid_: Docker (the ledger's word for the same seat), Initiator (the
rendezvous seat, which is only the first tie-break).

**Bump**:
What happens when two hulls touch outside the **Docking Gate**: the pair
pushes apart along the line of contact at half the closing speed (never
under 0.05 m/s), momentum-conserving, with a bottom-edge caption naming the
partner and the speed (`bumped <name> at <speed>; re-approach under
0.10 m/s`). Hulls are flat-ended cylinders of each vessel's **Hull diameter** (one
cylinder per vessel, its widest part), so nose against nose touches
only when the ends actually meet. It needs a closing speed (hulls already
parting do not bump), happens once per contact, and never involves a
Landed Vessel or two debris stages. No damage. Inside 50 m of another
non-debris hull (the gap between the hulls, not between the two stack
bottoms, so the far end of a 55 m stack counts) warp is capped at 10x, like a burn, so hulls cannot alias
through each other. Cross-player, only the bumper moves: against a **Ghost** the friend's hull
is immovable and the friend is not told.
_Avoid_: Collision, Crash (reserved for ground impact), Bounce.

**Re-arm Latch**:
The hold that keeps a just-undocked pair from re-docking at once. It lifts
when the pair's ports clear 5 m, after ten minutes
of sim time, or when the player presses `alt+u`. Local to the World that
undocked; the cross-player equivalent lives in the dock ledger.
_Avoid_: Cooldown, Dock lock.

**Docked Component**:
A snapshot of one pre-Docking Vessel's identity preserved on a
**Composite** so a future **Undocking** can restore it. Records
name, loadout, role, glyph, color, dry mass, fuel + monoprop
capacities, and main / RCS engine numbers — the identity-and-shape
fields. **Not** state: position, velocity, planted Maneuver Nodes,
and active Burns are *not* preserved per-component; while joined
the Docked Components all share the Composite's state, and on
Undocking each restored Vessel re-emerges near the Composite's
current state with no inherited Nodes or Burns.

Chained Docking flattens components: a Composite that Docks with
another Composite produces a single flat `DockedComponents` list
covering every original identity. Where each one sits is its **Mate**,
not its list position, and which of its seams were made by docking in
flight is its **Flight-Dock Mark**.
_Avoid_: Component (bare, ambiguous — see Flagged ambiguities for
the **Stage** / Component collision), Module (overloaded with stage
modules in aerospace), Sub-vessel.

**Port End**:
One of the four named ends of a part where a **Docking Port** can sit: `top`
(the nose, axial 1), `bottom` (axial 2), `side-a` (radial 1) and `side-b`
(radial 2). The names are stable, so a port choice never dangles when ports
fill or free up; the player-facing words are axial 1 and 2, radial 1 and 2.
Radial ports lie in the orbit plane, where the flat Proximity View shows them.
_Avoid_: Port index, Port number (a list position changes as ports fill).

**Mate**:
The record `DockedComponent.Mate{End, Host, HostEnd}` of which port of which
other **Docked Component** one component hangs on. The components form a tree
of Mates; the drawing (`DockLayout`) is derived from it, never stored. No Mate
(nil) is the legacy chain: the component sits on the previous one's far end,
top to top. Saved from schema 26; an older save reads every composite as the
chain.
_Avoid_: Link, Joint (a Dock Seam is the spawn-time marker; the seam of a
docked pair is the Mate between two parts).

**Flight-Dock Mark**:
The ends of a **Docked Component** (`DockedEnds`) whose seam was made by two
vessels docking in flight. It marks the end, not child or host, so it stays
true when a release re-roots the tree. `space` never parts a seam that has the
mark, the title's `+N docked` counts the marked seams, and a seam without the
mark (a spawned stack or pack, a vessel's own stages) falls back to the older
CraftID rule. Saved from schema 26.
_Avoid_: Dock flag, Docked tag.

**Parent**:
The vessel of a **Composite** that keeps its name: the one with more ports,
the one you were flying on a tie. A Dragon docking to `Gateway-1` is
`Gateway-1`; each vessel that leaves gets its own name back. Only the name and
the `U` list's missing row depend on it; the flown vessel's ID rule is
unchanged.
_Avoid_: Host (the Mate's word for the part another hangs on), Lead.

**S-IVB Row**:
The second row of the `U` list, `S-IVB only`, for a docked vessel still sitting
on its S-IVB (a CSM docked to an LM on its S-IVB): it releases the S-IVB by
itself and leaves the CSM and the LM docked. Keyed on the stage name `S-IVB`
with stages above it in the same component; no other vessel's own stages gain
a row.
_Avoid_: Stage release (that is `space`).

**Dock Event**:
An HUD-flash record stashed on `World.LastDockEvent` when a Docking
fires, so the screen layer can briefly announce the fuse without
polling. Carries the wall-clock time, the lead and partner slate
indices at the moment of fusion, and the resulting Composite's name.
Single-slot — the most recent event overwrites any unread one; the
HUD consumes-and-clears (sets to nil) once the flash has been
rendered. The notification, not the act.
_Avoid_: Docking notification, Fuse record, Dock notice.

**Spring Release**:
The 0.05 m/s relative push along the opened **Dock Seam** on **Undocking**,
shared by mass (momentum-conserving, ADR 0063), applied where the hulls stood: the pieces
come back port to port 0.6 m apart (the dock seam gap, whatever the stages),
nothing is teleported. Enough to open a
gap the pilot can see within seconds, small enough that each restored orbit
is essentially unchanged. The **Re-arm Latch**, not the push, is what
prevents an immediate re-dock.
_Avoid_: Undock push, Separation impulse, Decouple kick.

### Deployable payloads & CommNet

How a Carrier Vessel releases a carried payload (v0.23 / ADR 0028)
and how uncrewed vessels maintain command through the relay network
(v0.23 / ADR 0027). The section covers both cycles because Deploy
depends on CommNet: the payloads that make Deploy useful (relay sats,
ground stations) are CommNet nodes.

**Deployable Payload**:
A **Loadout** (or sub-stack) carried inside a **Composite** and
intended to be released mid-flight as its own **Vessel** using the
**Deploy** verb. A payload is defined entirely by its parts — a relay
antenna makes it a relay node, soft-land legs + a relay antenna make it
a **Ground Station**, a probe core makes it an uncrewed probe. There is
**no Deployable/IsPayload flag** on the Docked Component; the player's
choice of verb (Deploy vs Undock) determines behaviour (ADR 0028
decision 4).
_Avoid_: Satellite (ambiguous with passive Vessels), Cargo (inert tonnage
handed over while docked, its own entry).

**Cargo** (ADR 0057):
Inert tonnage a Stage carries to deliver (`cargo_kg` on a Part, `CargoKg` on the
Stage), with no content this cycle. Part of the Vessel's mass (`Spacecraft.Cargo`
joins `TotalMass`), not its dry mass. Handed over with `u` while docked into a
**Cargo Hold**. A Cargo Dragon carries 2,507 kg in the capsule and 800 kg in the
trunk; the crewed Dragon carries the trunk's 800 kg.
_Avoid_: Payload (a Vessel released by `Y`), Manifest, Supplies, Downmass.

**Cargo Hold** (ADR 0057):
The flag (`cargo_hold` on a Component or Part, `CargoHold` on the Stage) that
lets a Stage receive **Cargo**; the `Cargo Hold` structure component (100 kg)
is the way to build one. What a hold has received is its `HoldKg`. A stage with
one reads `· hold` on its VAB header and `hold: yes` in INSPECT. No capacity.
Endpoint Station is not one.
_Avoid_: Station (a role word; nothing is keyed on it), Bay, Container.

**Hand Over** (verb, ADR 0057):
`u` while docked: every **Cargo** load the pressing player's hardware carries
moves into the stack's lowest **Cargo Hold** at once; the flash states the
mass, or one of three facts (`not docked`, `no hold aboard`, `no cargo
aboard`). One way. Across players it is the Dragon's owner's key whoever
approached: a rider's `u` is asked of the stack owner's seat through the dock
ledger.
_Avoid_: Transfer (the `[J]` control transfer), Unload, Deliver.

**Deploy** (verb / action):
The player action that releases the **topmost** nose payload from a
**Carrier** Composite and **keeps the carrier as the active Vessel** —
drop-and-continue. Bound to `Y`. Emits the `deploy` semantic **Action**
(ADR 0025 vocabulary). Distinct from **Undock** (`U`): Undock releases
and *switches* the active Vessel to the released component, and is used
for in-flight docking composites that rendezvoused and docked. Deploy
reuses the same Undock release mechanism (separation push, Spring Release,
new craft ID stamped) — the only code difference is which Vessel stays
active. Deploy is blocked on a Vessel with no carried payload (guard
prompt rather than no-op). A **Batch** (two or more payloads) is released
all at once with `U` instead, which asks first, numbers the pieces and
records `deploy` once per piece (ADR 0059).
_Avoid_: Undock (distinct verb — different active-craft post-release
behaviour and different tutorial/objective vocabulary), Release (valid
prose, but Deploy is the canonical noun for this specific verb).

**Carrier**:
A **Vessel** (typically a relay tug or upper stage) whose **Nose Payload
Plan** carries one or more **Deployable Payloads**. The Carrier stays
active after each **Deploy** press, allowing a single launch to deploy a
full constellation: `Y` one at a time, or `U` all at once on a **Batch**
(ADR 0059). After a batch release the carrier carries its **Batch Id** as
the lead, and `p o` on it opens the **Spread**. `Lunar Relay Carrier x3` is the
second catalog carrier (ADR 0065): the same NTR Tug with three Lunar
Relays, dropped one per pass on the **Frozen Ellipse**. No special
type or flag — "Carrier" is a descriptive role (see **Role**) for any
Vessel that has a Payload Stack mounted on its nose.
_Avoid_: Tug (the relay-tug loadout is a Carrier, but not all Carriers
are tugs), Mothership (informal).

**Payload Stack**:
A **Composite** assembled at spawn from a multi-entry **Nose Payload
Plan** (e.g. `[1,1,1]` — three single-stage payloads), producing a
carrier core with N stacked docked payloads ordered top-down. The player
deploys them one by one from the top with repeated **Deploy** presses; a
single-entry plan is byte-identical to the v0.14 single-payload behaviour.
Distinct from the **Stage** stack (the propulsion chain on the carrier
core itself).
_Avoid_: Payload manifest (that implies an inert-cargo model; this is
docked-component identity), Multi-payload stack (verbose; Payload Stack
is the canonical noun).

**Batch** (ADR 0059):
A **Payload Stack** with two or more payloads above its lead, released
all at once with `U` after a card, whatever built it (the catalog
`Falcon 9 + Starlink x24`, a VAB stack of `Starlink` subassemblies, the
Comsat Carrier x3). The pieces leave by the **Batch Fan**, not the
docking spring; they are numbered by the world's **Name Counter**,
appended to the end of the slate so digit slots keep their vessels, each
records a `deploy` **Action**, and every piece and the carrier carry one
**Batch Id** minted from the craft-id counter. The **Re-arm Latch** holds
every pair apart as it does for an undocked pair (300 latches for 24
Starlinks and their carrier). The release refuses while the stack is
within 10° of the velocity line (hold radial, `q`, first). A composite
with one component above the lead is not a Batch: `U` undocks it as
before, spring and all. For `t` a Batch is one stop (its nearest member);
`j` still walks every member.
_Avoid_: Constellation (what a Batch becomes once spread; several
launches may share one), Group (the real-world launch designation,
`Group 6-61`, not a game noun), Stack (the pre-release Composite).

**Batch Fan** (ADR 0059):
How a **Batch** separates: the composite is treated as tumbling end over
end at 2.5e-3 rad/s (one turn in 42 min) about its centre of mass,
perpendicular to the stack, in the plane of the stack and the velocity;
at release each piece keeps the sideways speed of its height in the
stack (0.75 cm/s between neighbours; for 24 Starlinks 2.06 cm/s for the
first satellite up to 19.31 cm/s for the last, relative to the carrier,
with the centre of mass 35.2 m up the stack) and the carrier recoils the
other way. Momentum is conserved; the residual spin is not modelled;
nothing is random. The pieces keep the composite's attitude mode through
the release (otherwise they slew and touch); at 10° off the velocity the
nearest pair still passes at 0.35 m, with no bump. For one orbital period
after the release the Batch's pieces do not hold the 50 m warp clamp on
each other or the carrier (a stored instant on each piece); any other
hull inside 50 m clamps as always.
_Avoid_: Spring Release (the docked pair's 0.05 m/s axial push, which a
Batch does not use), Spin-up, Ejection, Deployer.

**Batch Id** (ADR 0059):
The number stamped on a **Batch**'s carrier (`BatchLead`) and members at
release, from `World.NextCraftID`. It groups the members for the **Target
Cycle** and the **Spread**; a singly spawned, staged or deployed Vessel
has none.
_Avoid_: Group id, Launch id, Constellation id.

**Name Counter** (ADR 0059):
The per-world, per-prefix counter behind every numbered Vessel name
(`Starlink-25`, `Relay Comsat-4`, `S-IVB-3`): the next number is the
larger of the counter and the highest suffix on the slate, plus one, and a
number is never reused once a Vessel carrying it is gone. Persisted in the
save (`name_counters`, save schema 17); a save without it primes from the
slate. Each World counts on its own, so two players can both own a
`Starlink-1`.
_Avoid_: Serial (the catalogue's `STARLINK-NNNN` is the model, not the
word), Registry, Tail number.

**Ascent** (ADR 0081):
The launch autopilot's flight of one **Vessel** to a typed orbit altitude,
started with `p l` on the pad, in flight, or landed (on an airless world:
straight up about 10 s, then over). It
levels off low and cuts the engine when the high point is that altitude
(first cutoff), then plants the finishing **Burn** at the high point, coasts
(warp free) and flies it to a round orbit before turning itself off. It drops
each spent stage and lights the next, never the payload or the stage it is
taking to orbit; by hand nothing drops until `space`. It holds
the plane it started in, is never cut on an escape path or a low point in the
air or the ground, and ends if a planted burn fires mid-climb. While it steers, warp stays at 10x.
A save keeps it, engine lit; a dock or the Vessel changing hands ends it.
_Avoid_: Raise (that is the **Commanded Raise**), Autopilot alone (the
landing one is `Site+ auto`).

**Commanded Raise** (ADR 0059):
An order on an electric Vessel (full-thrust acceleration under 1 mm/s²: a
Hall or ion thruster, not the Ion Keeper's 2,500 N) to climb or descend to
a typed circular altitude by itself. Set with `p o` (an altitude box, then a
card). The Vessel flies an analytic tangential-thrust spiral, propagated
per tick in closed form like a Kepler coast, so warp is never capped: it
is not a **Burn** (no `ActiveBurn`, no 10x cap, `;` ignores it). The lit
tank's propellant is debited as it goes (argon on a Starlink, xenon on the
Gateway pair; the mass falls with it; 290 km to 550 km takes 146.7 m/s,
5.0 kg and 8d01h at 0.17 N). `U` or dropping a stage (`space`) stops it. It ends with an
Event Flash (`raise complete, 550 km`; a descent reads `lower complete,
N km`), on `p o` again (`raise stopped at 412 km`) or when the tank is dry
(`argon exhausted at 412 km`, `xenon exhausted at 412 km` on a xenon one). ENGINE's title reads `● RAISE` and its node
row `▸ raise → 550 km  now 412 km  T-4d06h` (`starts in 4h12m` while the
order waits); a descent reads `lower →` and wears the same badge.
Refused, with the reason flashed, on a chemical engine (`raise: thrust
too high for a spiral`), no engine, an orbit with e > 0.05, a target
below the atmosphere or beyond half the SOI, a vessel that is landed,
mid-burn or docked in a stack with another player's vessel (`raise: not
free`; a docked stack that is all yours is accepted, the lit stage's thrust
decides), and for a probe with no link
(`NO SIGNAL`). A node burn pauses a running raise; it resumes after.
_Avoid_: Autopilot (it is an order the sat executes, not a hold), Burn
(it is not one; nothing caps warp), Spiral (the mechanism, fine in prose),
Electric burn, Low-thrust burn.

**Spread** (ADR 0059):
One command on a **Batch** (`p o` on its carrier or a member, an altitude
box, then a card) that gives every member a **Commanded Raise** to one
altitude and solves each member's start time from its own longitude,
mean motion and climb (its final angle in the target orbit's frame is
linear in its wait), so the members arrive 360°/N apart around the orbit.
Slots go to the members in cyclic order of their start-now phases, with
the member taken as the zero-wait anchor that makes the campaign
shortest, so no wait is negative and the first start is now. For a batch
just released this is close to one start every (360° / N) / (n_start −
n_end): 4,038 s (1.12 h) a slot for 24 from 290 km to 550 km, 21,826 s
(6.06 h) from 500 km; the card prints the first and last start. A SPREAD
notice stands while any member is waiting or climbing. A member raised by
hand leaves the schedule; `p o` on the carrier again asks to stop it, which
drops the waiting orders and lets the climbing ones finish. Refused when
the members are not in one plane (0.5°) or on one orbit, when one is
already at the target (within 1 km), when one's raise would be refused,
or when the campaign would exceed 60 days. Distinct from carrier-driven
**Comsat Spacing**, where a chemical carrier flies phasing orbits and drops
comsats one by one with `Y`.
_Avoid_: Auto-phasing, Deployment
(the release is one press; the Spread is the timing), Phasing (fine for
the mechanism; the command is Spread), Constellation planner.

**Comsat Spacing** (#1169):
`p o` on a Vessel with an ordinary engine: a list of lap counts, like the **Lap
Ladder**, that plans the two burns moving a **Carrier** one slot round its own
orbit so it can **Deploy** the next comsat there. Works on orbital period only:
burn 1 ends at the *phasing period*, T x (mN + 1) / (mN) for N satellites and m
laps, and burn 2 ends back at the ring's period, set by the first comsat this
Carrier released on this orbit (`Spacecraft.DeployedBy`). Both are nodes with
`EndPeriodSec` set. The comsats never burn.
_Avoid_: Constellation planner (#1168, the idea of a fully automatic one),
Spread (the electric **Batch** command).

**Argon** (ADR 0059):
The fifth `FuelType` (`argon`), the propellant of the `starlink` part's
Hall thruster (0.17 N at Isp 2,400 s; 20 kg aboard, 5.0 kg per raise from
290 km to 550 km). Reads in PROPELLANT like any tank; sprite colour
`#9FA8FF`.
_Avoid_: Krypton (the first-generation gas, not modelled), Electric
propellant. Xenon is its own `FuelType`, the Gateway pair's propellant
(PPE, 2.33 N at 2,670 s).

**Role**:
A descriptive UI string on `Spacecraft` and `Loadout` (`"relay-sat"`,
`"science-probe"`, `"ground-station-lander"`, etc.) used only for player
labels and spawn hints — **no behaviour is keyed on it**. Capabilities
come from parts (a relay antenna confers relay behaviour; legs + relay
confer ground-station behaviour), not from the Role string. Role is the
observable shorthand for "what this craft does," not a behavioural
taxonomy. Pre-v0.23 uses of Role (e.g. "Command Module" for the Apollo CM
re-entry role) follow the same rule.
_Avoid_: Craft type (implies a behavioural enum, which this is not),
Vessel class (same problem), Kind (in this context; Kind is already the
Objective family discriminator).

**Relay Sat**:
A descriptive **Role** for an orbiting relay-antenna **Vessel** —
typically one deployed from a **Carrier** via **Deploy**. Its relay
behaviour comes from having `antenna: {kind: relay}` on its probe stage;
once in range and unoccluded it automatically joins the **CommNet** relay
graph as a forwarding node, extending coverage without any player "enable
relay" action. The relay comsat loadout is the canonical starter unit. The `starlink`
part is a relay sat with a 5,000 km antenna: it forwards for its siblings
and for low-orbit vessels outside the home blanket, never for the Moon
(ADR 0059 decision 1). The `lunar-relay` part is a relay sat for the Moon:
280 kg, the Starlink's argon thruster, a 100,000 km antenna that reaches a
DSN dish from lunar apolune and a lander from the whole lap.
_Avoid_: Relay satellite (verbose; Relay Sat is the canonical short form
in prose), Relay drone, Comm sat.

**Ground Station** (player-deployed):
A **Vessel** with a relay antenna that has **Landed** on a Body's surface —
automatically a body-fixed relay node in the **CommNet** graph, with no
"establish station" action required. Distinct from the **DSN ground-station
ring** (catalog stations baked into `ground_stations.json`, always present)
and from a **Launch Site** (a (lat, lon) spawn preset). A player deploys
one by flying a Ground-Station Lander loadout — soft-land legs + a relay
antenna + a probe core on one stage — to a Body's surface and touching
down; once **Landed**, the relay-antenna craft is immediately a body-fixed
relay node, with no staging or "establish station" step. The relay graph
treats Landed Vessels with relay antennas identically to DSN stations —
they are body-fixed (co-rotating) relay nodes, in the live graph and in
the coverage sampler (ADR 0066). Two surface points are not in line of
sight of each other, so a landed relay covers a **Site** only at its own
point (#880).
_Avoid_: DSN (that's the catalog ring), Station (overloaded with space
stations), Network node (engineering term, not player-facing).

**CommNet** (Communications Network):
The relay graph that determines whether an uncrewed **Vessel** can be
commanded. Computed once per tick from all antenna-equipped Vessels plus
the **DSN ground-station ring**, plus every partner **Ghost** with a relay
antenna as a forwarding node (ADR 0066; never a source or a sink); each
probe Vessel's reachability is BFS
from that Vessel through relay hops to any ground station. **Crewed**
Vessels are never gated (they always have `Controllable = true`);
uncrewed **probe** Vessels require a relay chain to be commandable.
A **home-telemetry blanket** (v0.24.1) short-circuits the LOS test for a
probe in a low orbit of a body that hosts ground stations: within
`nearHomeRadiiFactor` (1.5) × the primary's radius of its centre (≈ 0.5 R
altitude — ~3,200 km at Earth, ~300 km at Kern), the probe is connected
regardless of occlusion, modelling the dense near-body network. Without it
a low / equatorial orbit can't see the mid-latitude DSN ring at all (the
body occludes every station) and would read NO SIGNAL right after launch.
Implemented in `internal/sim/commnet.go`; exposed on `World.CommGraph`
(v0.23 / ADR 0027).
_Avoid_: Signal network, Radio network, KSP CommNet (same metaphor but a
different implementation — no antennas-combine formula this cycle).

**Command Source**:
The per-**Stage** declaration of how a Vessel gets command authority.
Three values: **crewed** (a crewed pod — always commandable, never relay-
gated; `CommandCrewed`), **probe** (an uncrewed probe core — commandable
only via a **CommNet** relay chain; `CommandProbe`), and none/empty (no
command authority — a propulsion-only stage, debris). A Vessel is
`Controllable` iff any stage is a command source; `Crewed` iff any stage
is `crewed`. Old saves without explicit `command_source` fields get a
default backfill so they remain fully controllable (no migration).
_Avoid_: Pilot, Control authority (verbose), Command capability.

**Antenna** (direct vs relay):
The per-**Stage** communications hardware declaration. Two functional
kinds (besides `none`):
- **Direct** (`AntennaDirect`) — can receive commands from and report to
  a ground station directly, but **cannot forward** traffic for other
  Vessels. Reaches up to the direct-basic tier range.
- **Relay** (`AntennaRelay`) — can use the network *and* forward traffic
  for others, making the Vessel a potential relay hop. The `Controllable`
  check gates forwarding so a dead probe can't silently relay for others.

Both carry an `AntennaRangeM` (metres) that constrains link distance.
Three informal tiers used in catalog comments: **direct-basic**
(LEO-to-geostationary range; Station-Keeper), **relay-cislunar** (Moon
and below; Relay-Tug and Relay Comsat), **deep-space** (Mars-class
distances). These tiers are named conventions in catalog annotations, not
an enum in code.

Every commandable Vessel carries at least one antenna: `EnsureCommandSource`
backfills a **direct-basic** antenna onto any non-debris Vessel that carries
none — probe *and* crewed pod (v0.24). A probe without one would be
permanently uncommandable under **command gating**; a **Crewed** Vessel is
never gated, so for it the basic antenna is presence-only (it shows on the
**CommNet** as a non-forwarding node, and the comms chip stays hidden), but
"all Vessels carry an antenna" keeps the network model uniform.
_Avoid_: Omni vs High-gain (KSP's distinction — this model uses direct
vs relay), Antenna power (the field is called `range_m` in the catalog
JSON, not a watts/power figure).

**DSN ground-station ring**:
The catalog default **CommNet** anchor: a ring of three fixed ground
stations embedded in `ground_stations.json` at ~120° longitude separation,
each with a high station-class relay range (`DefaultGroundStationRangeM`,
5,000,000 km — above the relay-cislunar tier, below deep-space). One ring
sits on **each home body with launch infrastructure** — Earth in Sol (the
real Goldstone / Madrid / Canberra sites) and **Kern** in Lumen (Stdin /
Stdout / Stderr, the three standard streams) — so a Vessel launched in
either system can reach the network (v0.24). The connectivity graph only
includes stations whose body is in the active craft's system, so the rings
never cross-talk. Loaded at world init into `World.GroundStations`.
Player-deployed **Ground Stations** extend a ring; the DSN rings cannot be
removed by the player. User overlays can add or replace stations by `key`.
_Avoid_: DSN ring (bare acronym — "DSN ground-station ring" on first use;
DSN ring fine thereafter), Home network, Default stations.

**Command gating / NO SIGNAL**:
The control-authority enforcement layer (v0.23 / ADR 0027 C2-5). When a
probe Vessel has no **CommNet** connection (`!World.CanCommandCraft(c)`),
all command-mutating World methods (plant/edit/delete node, throttle, stage,
set attitude/NavMode) return early without effect and emit a transient
"NO SIGNAL" status flash. Planning reads (predictions, porkchop), camera,
and warp are **not** gated — the player can still observe and plan, just
not command. Crewed Vessels are never gated.
_Avoid_: Signal loss (implies something broke; gating is intentional
design), Comms blackout (implies a transient — gating is permanent until
connectivity is restored).

**Disconnect Reason** (v0.32 / #221, ADR 0027 amendment):
The classification carried beside a disconnected probe's `Connected:
false` in the **CommGraph** — *blocked* (the network is in link range
but no unoccluded path exists → "needs a relay")
or *out of range* (nothing in range at all → "needs a stronger
antenna"; both named by the fix since #482 pinned COMMS's width). Exactly two reasons by design: the minimum set that
is never actively wrong advice. The comms chip renders the reason
under `⚠ NO SIGNAL`; an unclassified disconnect renders the bare form
rather than guess. The finer diagnosis (no antenna fitted, relay chain
broken upstream) is explicitly deferred.
_Avoid_: Error code, failure mode (it advises the player, it does not
report a fault).

**Degraded Band** (v0.32 / #221):
The real coverage gap between a home body's **Home Telemetry Blanket**
edge and the altitude where line-of-sight to the mid-latitude DSN ring
becomes reliable — ~40-minute blackouts per orbit. Deliberate, not a
bug: it is the pressure that makes relay constellations worth building,
and it is never retuned away. Its altitudes are **per-primary** (Earth
degrades at 5,000–10,000 km; Kern, ~10× smaller, at 500–2,000 km —
exactly inverted), so the New vessel screen's band warning is computed by
sampling the live connectivity model per parent body
(`World.CommBandCoverage`), never from a hardcoded table.
_Avoid_: Dead zone (suggests no fix exists — relays fix it), coverage
bug.

**Relay forwarding**:
The property of an **AntennaRelay** node that allows it to pass command
traffic onward to other Vessels in the **CommNet** graph. Only Vessels
that are both `AntennaKind == relay` and `Controllable` can forward; a
dead probe with a relay antenna is a dead end (it can receive but not
forward). A **DSN ground-station ring** station is always a forwarding
endpoint (the source of authority, not a relay hop). Forwarding is
purely topological: the relay graph finds the shortest hop chain from a
probe to any ground station; the relay path is rendered on the orbit
canvas as a styled line (v0.23 ADR 0027 C2-7).
_Avoid_: Retransmit (correct in RF but not player vocabulary), Relay
hop (fine in prose for one segment of the chain; relay forwarding
describes the property).

**Coverage objectives** (`relay_coverage` / `establish_contact` / `lunar_coverage`):
Three mission **Kinds** (ADR 0027 / ADR 0025 / ADR 0065) that evaluate the **CommNet**
graph:
- **`relay_coverage`** — passes when ≥N relay-antenna Vessels in the
  slate all have `HasConnection == true`. Used for constellation
  missions ("deploy and connect 3 relay sats").
- **`establish_contact`** — passes when the active Vessel currently has
  `HasConnection == true`. Instantaneous + pass-and-stick, like
  `reach_altitude`.
- **`lunar_coverage`** — passes when **Site Coverage** of the named site
  over the next lap reaches `pass_frac` (1.0 for Far Side Relay).
  Slate-wide like the other two; forward-sampled, no accumulator.

All three are slate-wide (the first two read `World.CommGraph`, the third
the **Site Coverage** memo) and require no per-craft
binding — the relay graph's reachability covers the durable "is the relay
still connected?" check as long as coverage holds.
_Avoid_: Connectivity objective (valid description; `relay_coverage` and
`establish_contact` are the canonical Kind strings), Coverage check.

**Site Coverage** (ADR 0065):
The forward-sampled lap behind `lunar_coverage` and the COVERAGE
**Notice**: from the relays at a body as they stand, the sim steps one
lap ahead (30 h at one-minute samples for the Moon) and asks the
production **CommNet** solver, at each sample, whether a direct-basic
probe at a surface site (the south pole) would be connected. The
fraction of covered samples is the objective's number and the notice's
hours; the first uncovered sample is the notice's `gap in`, searched
round the lap (the sample after the last is the first, a lap on). One
memo, recomputed only when the relays' elements or the sim hour change
and at most once per two seconds of wall clock; nothing runs unless a
rung with a `lunar_coverage` objective is current.
_Avoid_: coverage percentage (say covered hours of the lap in game text),
dwell (the deferred accumulator kind; Site Coverage has no accumulator),
footprint.

### Orbital geometry

**Ascending Node**:
The point where the Vessel's orbit pierces the reference plane (the
primary's equator for body-bound orbits, the ecliptic for heliocentric
orbits) moving north. Used by inclination-change planning.
_Avoid_: AN (in prose), "the node going up". Always qualify — bare
"Node" means [[#maneuver--thrust|Maneuver Node]] in this glossary.

**Descending Node**:
The southbound mirror of the Ascending Node — where the orbit pierces
the reference plane going south. Inclination burns happen at one of
these two points.
_Avoid_: DN (in prose), bare "Node".

### Time & warp

**Warp**:
The time-acceleration factor the player selects (1×, 10×, 100×, up to
many orders of magnitude in coast). Distinguish two values:

- *Selected Warp* — what the player picked. The displayed value.
- *Effective Warp* — what the simulator actually applies this tick,
  after clamps: burn cap (max 10× while a Burn is active), SOI
  step-size guard (per-tick step can't exceed a fraction of SOI
  radius — prevents integrator blow-up in short-period orbits), and
  node-approach ramp (warp ramps down as a Maneuver Node trigger
  time nears so the integrator can't alias past it).

Effective ≤ Selected always; when they differ, the HUD reflects the
effective rate. Preserve every clamp when touching warp code — each
exists for a specific failure mode. A **Commanded Raise** never caps warp
(ADR 0059).
_Avoid_: Time acceleration, Speed, Fast-forward.

**Auto-Warp**:
A player-engaged time-warp *driver* — the one actor that *raises* Selected
Warp on the player's behalf, as opposed to the clamps, which only lower
Effective Warp. Engaged with a single control (key or a title-bar button),
it accelerates time toward an upcoming Burn, then ramps back down and hands
control to the player a fixed lead — 30 s of sim-time — before that Burn's
start, leaving the sim at 1× so the player can watch the Burn arm and fire.

- It never adds a new way to skip a Burn window: each Tick it simply takes
  the fastest rate the existing Effective-Warp clamps already allow, so the
  node-approach ramp and the step-size guard remain the hard safety net.
- It aims at the soonest Burn (earliest *burn start*) among the Vessels in
  the active Vessel's System as of the moment it was engaged — System-scoped
  so it never warps to an off-screen Burn in another System (ADR 0015) —
  then follows that specific Maneuver Node if its timing shifts. It
  disengages on arrival, if the player touches warp manually, or if that
  Node is removed.
- On the pad with a target it aims at the **Launch Window** instead
  (#572), and is the one Auto-Warp that also steers: it sets the
  **Heading Trim** to the window's heading when engaged (#574). It
  disengages if the target is cleared or the Vessel lifts off. Inside the
  window's last 30 s, `;` does not engage: it re-trims the heading and says so.
- It ignores a **Commanded Raise**: a raise is not a Burn and has no start
  to warp to (ADR 0059).

Distinct from the *node-approach ramp* (a clamp that caps Effective Warp
near any Burn so the integrator can't alias past it): the ramp is passive
and applies to every Burn; Auto-Warp actively steers time toward one and
then steps aside.
_Avoid_: Warp-to (verb-y — name the feature), Time-skip, Autopilot
(reserved for attitude/throttle control, never time).

**Clock**:
The simulator's time source. Holds `BaseStep` (wall-paced base tick
interval, ~0.05 s), the currently Selected Warp, and the accumulating
sim-time. The Clock advances one *Tick* of size `BaseStep × Effective
Warp` each physics step — Tick is the atomic unit, Clock is the noun
other systems read from.
_Avoid_: Timer (different semantics — timers count down), SimTime,
GameTime.

### Multiplayer time

The nouns for the subspace multiplayer model (ADR 0034, design-level).
One shared world, per-player time: players disagree about "now", never
about where a body is at a given time.

**Session**:
(The `O` page that shows and runs one is called **Multiplayer** to the player.)
A hosted multiplayer world — one body catalog plus the roster of
players and their vessels, stored by a server that runs no physics and
holds no clock.
_Avoid_: Lobby, Server (the machine, not the world).

**Host**:
The player whose machine runs a Session — its root operator. Carries
invite and removal authority, and is the only role that may *delegate*
that authority by promoting a player to **Admin** (and demoting them
again). There is exactly one Host per Session; the role never transfers
and the Host can never be removed.
_Avoid_: Owner, op, superuser.

**Admin**:
A player the Host has promoted to carry the Session's administrative
capability: mint and revoke invites, remove players, restart the server.
An Admin cannot delegate — only the Host promotes and demotes — and
cannot remove the Host, another Admin, or themselves. Escalation stays
single-rooted: every Admin traces back to the one Host, and no chain of
promotions can outflank them.
_Avoid_: Moderator, co-host, operator, mod.

**Subspace**:
The sim-time a player currently occupies within a Session. Warp is
independent across Subspaces; vessels physically interact only within
the same Subspace.
_Avoid_: Timeline, time branch, temporal layer (a Subspace is a time
coordinate, not a world fork).

**Frontier**:
The maximum Subspace time across all vessels in a Session — the world's
"now". New players join at the Frontier.
_Avoid_: Latest subspace, head.

**Ghost**:
The render-only appearance of a vessel from another Subspace: its
last-reported orbit evaluated at the viewer's sim-time. Honest but
stale — correct while the owner coasts, corrected on their next report.
It carries the reported attitude, hull length and **Hull diameter**
(`width_m`), and ports, so the
Proximity View can draw the friend's hull and port and the approacher can
dock to it (see **Magnet**); a Ghost with none of these (an older report)
draws as a diamond with `port: unknown` and cannot be captured. Otherwise
never physically interactive: a bump off a Ghost moves only the bumper.
Its hull takes the same cues as a local one: the dotted **Hull outline** when
out of your plane, a solid scope circle when **Alongside**.
A **landed** Ghost (ADR 0066) is placed by body rotation at the viewer's
clock from its reported latitude and longitude, exact however far the
two clocks are apart; it draws Dim with no orbit line, is a target, and
never couples or docks. A Ghost with a relay antenna is the one
exception to render-only: it is a **CommNet** node that forwards for
everyone (never a command source, never a station), so a lander links
through a partner's relay and COVERAGE, the **Linked Now** tint and COMMS
count the same relays.
_Avoid_: Shadow, phantom, remote vessel (a Ghost is a projection, not
the vessel).

**Site Ledger** (ADR 0066):
The session's record of every player's **Sites**, in `session.json`
(`sites`, MetaVersion 6) beside the dock cross-ref, flushed on every
verb and seeded at start like the dock ledger. Sites enter it from the
owner's seat the frame a touchdown or crash is classified (the server
runs no physics); the verbs (`Plant`, `Rename`, `Remove`) are owner-only.
On connect a player's own Sites reconcile with the ledger per Site by
stamp, newest wins, missing ones published or put back; a save carries
only its owner's Sites, so a session save loaded solo shows your flags
and nobody else's. A plain kick or disconnect keeps a player's Sites for
the session's life; `kick and delete vessels` drops them.
_Avoid_: Flag store, Shared save, Site table.

**Persisted Report** (ADR 0066):
The server's copy of each player's last craft report, written to
`reports/<sha256(fp)>.json` in the session directory when it arrives and
seeded back into the relay store at start with the owner marked offline
(the host's own report is never written: its world starts fresh).
So every absent player's **Ghosts** (orbiting, landed, relays) survive a
server restart, placed at the viewer's clock, until the owner's next
report replaces them. `kick and delete vessels` and `--reset-fleet`
remove the file. ADR 0034's "frozen offline ghosts" freeze past restarts.
_Avoid_: Ghost save, Snapshot (the live store's read), Payload (the
player's whole World, a different file).

**Sync**:
The forward-only verb for joining another player's Subspace: the player
who is behind Auto-Warps to the other's sim-time, living through every
clamp, node, and SOI transition en route. There is no backward Sync.
Collapsing Δt this way is the prerequisite for **Rendezvous Warp**: you
Sync into the same Subspace, then coast to the encounter together.
_Avoid_: Time-jump, teleport, rewind.

**Proximity Co-Warp**:
The **proximity-gated** trigger of Co-Warp: it couples same-Subspace
vessels inside the proximity gate — close in both range *and* relative
velocity, so a fast flyby never couples. While coupled, Effective Warp
becomes the minimum over the coupled players and Subspace splits are
blocked until separation. Coupling releases only beyond a wider band
than it engages (hysteresis), so boundary drift can't flap it. A member
of the Effective-≤-Selected clamp family. Its sibling trigger is
**Rendezvous Warp**, which reaches the same coupled state before the
gate, by mutual consent.
_Avoid_: Warp lock (it doesn't pin to 1× — the standing on-screen surface
is the **Time Lock** line), warp vote.

**Rendezvous Warp**:
The **mutual-consent** trigger of Co-Warp: it couples two *same-Subspace*
players *before* the proximity gate so they can fast-forward a whole
rendezvous together instead of desyncing on independent warp. Each
player **Engages** it toward the other — a **Multiplayer** page row action to
initiate, a main-screen key to join a pending one; there is no separate
accept verb, the responder Engages the same Rendezvous Warp. Once both
have Engaged, the arm is an **Agreement** — a standing mutual intent,
"we are rendezvousing", not a commitment to one encounter. The pair's Subspaces
rate-lock and Auto-Warp coasts to the committed **Time of Closest
Approach** (the initiator's TCA, carried in the request, is the first
one), but reaching it is a *waypoint*, not the end: outside proximity
couple range the next encounter is re-derived — a passive flyby is a
legitimate waypoint — and the coast continues, the earlier of the two
sides' re-derived τs winning so both stay aimed at the same waypoint.
Every maneuver of the approach sequence is thus flown rate-locked, with
no Sync between maneuvers. Each waypoint is *held* while coasted at: a
degrading encounter warns but never re-targets mid-coast. The Agreement
ends exactly two ways — the pair **docks**, or either player cancels
(both release at the same synced sim-time). A waypoint arriving inside
the proximity gate does *not* end it: the Auto-Warp driver ends there
and the ship is handed back, but the Agreement is **demoted, not
ended**, into the **Terminal Phase**, and the pair stays time-locked
through the braking burns and the creep across the gate. There is no
distance tripwire — a pilot who swings 100 km wide is still
rendezvousing, and the lock holds while they fly back. Prerequisite:
same Subspace — a diverged pair **Syncs** first.
If, when the pair Engages, neither a planted node nor the current-course
search finds an encounter, the Agreement still forms, with **no plan
yet** (ADR 0045 S7, #400): the pair is coupled (ordinary min-wins
warp) but Auto-Warp has no TCA to coast toward. The initiator is told to
pick a Rendezvous with `p k` and Engage again to commit it (the new arm
replaces the empty one); the accepter holds for the initiator's call and
adopts the committed waypoint when it relays. The RENDEZVOUS readout names
this state as its own ("no plan yet"), distinct from the Terminal Phase,
which is a demotion from a real coast.
_Avoid_: Rendezvous request / handshake (there is no offer/accept step),
Co-Sync (conflates with **Sync**), Warp lock (the standing on-screen
surface is the **Time Lock** line).

**Agreement** (v0.33 / ADR 0037):
The standing mutual intent that exists once both players have **Engaged**
a **Rendezvous Warp** — the rendezvous-specific narrowing of
**Commitment**. Every Agreement is a Commitment (it earns a **Reprieve**;
it strands the other player if it dies), but not every Commitment is an
Agreement — a **Docked-as-Guest** craft riding another player's Stack is
the other kind. An Agreement fixes the **Pilot in Command** / **Copilot**
seats at invite time, survives the τ handoff into the **Terminal Phase**,
and ends only on dock or explicit cancel. Blessed as a term despite
**Commitment**'s general caution against it: it names the *relationship*,
which really is mutual and standing. The caution still binds the verb —
there is no offering or accepting an Agreement, both sides simply Engage
the same Rendezvous Warp.
_Avoid_: Contract, pact, handshake. Do not stretch *Agreement* to cover
the docked kind of Commitment.

**Terminal Phase** (v0.33 / ADR 0037):
The stretch of a rendezvous from the τ handoff to contact: the Auto-Warp
driver has ended and the ship is back in the pilot's hands, but the
**Agreement** is demoted rather than ended, so the pair stays time-locked
through the braking burns, the waits between them, and the creep across
the proximity gate. Named because it is the phase the standing intent was
invented for — before ADR 0037 it was the one stretch that lost shared
time, and the first completed multiplayer dock spent ~32 real minutes in
it, most of them stuck at 1×.
_Avoid_: Final approach (**Approach** is already avoided under **Closest
Approach**), endgame, close phase.

**Pilot in Command** (v0.33 / ADR 0037):
The seat held by the player who *initiated* the **Rendezvous Warp**. They
fly the pair's clock for the life of the **Agreement**: the pair's rate is
their selected warp, and their pause holds the pair outright. Seats are
fixed at invite time and never swap. Inside an Agreement this replaces
min-wins; a plain **Proximity Co-Warp** between players with no Agreement
has no Pilot in Command and keeps slower-wins.
_Avoid_: Leader, master, driver (that names the Auto-Warp mechanism),
Host (that is the Session role, unrelated).

**Copilot** (v0.33 / ADR 0037):
The accepter's seat in an **Agreement**. Their warp keys default to
following the **Pilot in Command**; they may **Brake** the pair down or
cancel out, but can never push it faster — a hands-on pilot's clock can
never be yanked forward. The `[y]` join prompt says which seat you are
taking. Because the Copilot *derives* rather than min-wins, two players
cannot ratchet each other down on stale reports.
_Avoid_: Follower, second, passenger (avoided under **Docked-as-Guest**),
Guest (that is the docking role, not a time seat).

**Brake** (v0.33 / ADR 0037):
The **Copilot**'s only authority over the pair's time — a lower selection
wins downward inside an **Agreement**, while a higher one never wins
upward. A Copilot pause is a Brake like any other; a **Pilot in Command**
pause is not a Brake but a hold, by seat authority. Either side's active
burn brakes the pair to the burn cap automatically, and the physical clamp
family (approach ramp, subspace step cap) still floors everything beneath
both seats.
_Avoid_: Veto, override (it only ever slows), min-wins (that is the
no-Agreement rule this replaces).

**Time Lock** (v0.33 / ADR 0037):
The standing on-screen line naming a live constraint on the player's warp
— who holds it and at what rate — so a lock is never unexplained. Inside
an **Agreement** the RENDEZVOUS chip carries it, adding your seat and
*what* is holding the rate when it isn't you ("held: fenbot burning",
"held: copilot braking"); without one, a plain **Proximity Co-Warp** gets
the minimal standing TIME LOCK line. The blessed exception to the
glossary's ban on *lock*: it names this **surface**, never the coupling
itself — vessels still **couple**, and a **Commitment** is still not a
lock. Standing state gets a standing display; the v0.30 lesson (silent
no-ops read as broken) applied to warp.
_Avoid_: Warp lock (names a mechanism and wrongly implies pinning to 1×),
warp vote, "lock" as a bare synonym for coupling or **Commitment**.

**Docked-as-Guest**:
The state of a player one of whose craft rides as a component in a
Stack owned by another player. The guest's Subspace is co-warp
coupled to the stack (min-wins — the guest can always drop to 1× and
burn, never out-warp the owner), they may fly any other craft they
own meanwhile, and they can always get their own component back: a
guest who docked in undocks directly (their component is
top-anchored and returns live), while a guest by role-swap — the
former owner after a **Transfer Control** — exits by the two-step
(hand control back, then the other party releases), because only
the top-anchored correspondence survives staging. The owning player
— the active approacher at dock time — simulates and flies the
whole stack, and can always release an absent guest's component as
a **Parcel**.
_Avoid_: Passenger (implies no agency), hostage, rider.

**Transfer Control**:
The verb that hands an entire cross-player docked Stack from its
owner to the guest, instantly — the roles swap. Refused while the
stack is mid-burn, and when the recipient has no live Session
(handing someone the stick needs someone there to take it; the
refusal says so). The mirror case grants instead of refusing: a
guest requesting control of a stack whose *owner's* Session is not
live takes the stick immediately — giving the stick needs a live
recipient, taking it back from an empty seat needs nobody's
permission.
_Avoid_: Handover request (there is no offer/accept step).

**Parcel**:
A craft parked durably on the dock ledger for delivery to a player
who is not there to receive it live: an absent guest's component
released by the owner, or a stack reclaimed from an absent owner's
empty seat. A Parcel survives server restarts, arrives in the
neutral-safe **Undocking** configuration Kepler-propagated across
the Subspace gap, and announces itself with a chip when its owner
next connects. A dock record holding an undelivered Parcel is
healthy, not dangling.
_Avoid_: Mailbox / inbox (nothing is addressed or browsed — delivery
is automatic on connect), escrow, limbo craft.

**Spectate**:
The camera verb for watching another player: frame their Ghost and
its orbit once, then track it at the viewer's own sim-time. Purely a
view — no interaction, no time coupling; a spectated burn appears as
the Ghost's orbit re-shaping when reports land.
_Avoid_: Observe mode, follow-cam (it's one Framing Event plus focus,
not a new mode).

**Commitment**:
A live mutual obligation between two players that outlives either one's
attention: an Engaged **Rendezvous Warp** through to its committed Time
of Closest Approach, or a **Docked-as-Guest** craft riding another
player's Stack. Distinguished from **Proximity Co-Warp**, which forms by
itself whenever two players drift close and strands nobody when it
lapses — a Commitment is entered deliberately, and leaves the other
player waiting if it dies.
_Avoid_: Contract, pact, lock (bare — the standing warp display is the
**Time Lock**, a specific surface, not a synonym for Commitment).
**Agreement** is *not* avoided but it is narrower: it names the
Rendezvous Warp kind only (see its entry), so every Agreement is a
Commitment and a Docked-as-Guest craft is a Commitment that is not an
Agreement. The old caution stands for the verb — nothing is offered or
accepted, both sides simply Engage.

**Reprieve**:
A stay on a Session's disconnection. A Session whose player has gone
silent keeps simulating for as long as it carries a live **Commitment**,
so a closed laptop on one side doesn't strand the other mid-coast or tear
a docked craft out of their Stack. Bounded at both ends: a Rendezvous
Warp's Reprieve expires at its committed Time of Closest Approach, a
dock's after a fixed span, and any Reprieve ends as soon as its
Commitment resolves. A player may always displace their own reprieved
Session by reconnecting.
_Avoid_: Hold (already means nearly the opposite under **Rendezvous
Warp** — freezing the leader's clock for a lagging partner), grace
period, keepalive, linger.

**Away**:
The state of a Session that is still simulating with nobody at the
controls: its player has gone silent, but their craft keep flying, keep
holding the join frontier, and keep whatever **Commitment** earned them a
**Reprieve**. Distinct from *offline*, where the Session is gone
entirely, and from the Reprieve itself, which is what holds an Away
Session up — an Away Session with no Commitment is simply about to be
reaped. Measured on a short leash (a minute of silence), because it
drives display only; the decision to displace an Away Session for a
reconnecting player uses a far stricter test.
_Avoid_: Idle (the Session is anything but — it is warping), AFK,
asleep, disconnected (it is still connected, which is the whole
problem).

**Chat** (v0.32 / ADR 0035):
The live co-op coordination channel between the players of a Session —
**not a messaging system**. `~` opens a one-line input on the flight
view; enter broadcasts, a leading `@handle` sends a private line
(tab-completed against the online roster; a miss refuses to send rather
than fall back to broadcast). Transient by design: lines live in their
own capped server-side ring (never the presence ring — chat volume must
not evict session moments), render as chips for ~30 s, and nothing is
stored — a reconnecting player has no history, deliberately. The sim
keeps running while typing (flight keys become text — accepted cost),
and chat is **never CommNet-gated**: it is two people talking, not two
vessels transmitting, and matters most during exactly the blackouts the
**Degraded Band** creates. Lines are stamped in wall clock only — with
per-player **Subspace** time there is no coherent sim-time stamp for a
message between players whose clocks disagree.
_Avoid_: Messaging, DM system (the `@handle` form is an addressed line,
not a mailbox), comms (reserved for CommNet).

### Transfer planning

The vocabulary for moving a Vessel from one orbit to another — typically
interplanetary, but the same terms apply for intra-Primary transfers
(moon-to-moon, parking-to-elliptical).

**Transfer Plan**:
The two-burn output of an auto-planted transfer: a **Departure** burn
fired at periapsis of the Vessel's Parking Orbit around the origin
Primary, and an **Arrival** burn fired at the destination's SOI /
Capture Orbit radius after a coast. Each burn becomes a Maneuver Node
in its respective Primary's Reference Frame. Carries the coast time
between burns (`TransferDt`).

For the intra-Primary case (e.g. LEO→Luna) the Departure is no longer
a pure-prograde periapsis kick: the planner fuses the plane change
into the transfer and picks, by total Δv, between two shapes — a
**combined** transfer (one `BurnVector` Departure, solved by a Lambert
arc, that folds plane + raise together) and a **split** transfer (a
near-coplanar raise plus a `BurnPlaneChange` node placed where the
Vessel crosses the target's orbital plane — the **line of nodes** —
which is both a cheap place to change planes and the *only* place a
plane change leaves the Vessel actually *in* the target's plane).
A correct Transfer Plan must arrive **coplanar** with the target (≈0°
relative inclination) **and at the Capture Orbit radius** — a safe
periapsis (`destination radius + 200 km`), not the target's *centre*.
Coplanar alone is insufficient: a transfer solved to the target's
centre arrives with a sub-surface perilune (a collision) while its
Capture Burn Δv is sized for a periapsis it never reaches. So the
planted arrival is aimed at an **in-plane offset** chosen so the
natural flyby perilune lands at the Capture Orbit radius, **prograde**
around the target (the affordable capture direction — see GH #68): the
combined Departure offsets its Lambert aim point, the split trims the
raise's far apsis off the target's orbit ring by the impact parameter
(GH #159 — pre-fix the split's node-aligned rendezvous dead-centred,
a radial plunge when coplanar). The Δv *comparison* between the two
stays centre-aimed so the offset never flips strategy selection. The
HUD shows both candidate costs. This retires the old
`p i`-plane-match-then-`p h` dance as a *requirement* (the manual tools
remain available).
_Avoid_: Trajectory (the whole flight path; the Plan is the burns).
The planner's internal `TransferNode` is not glossary-worthy — it's a
handoff struct (see Flagged ambiguities). **Do not** conflate "plane
change at apoapsis" with "plane change at the line of nodes": changing
velocity at apoapsis rotates the orbit but does *not* move the Vessel
into the target's plane unless apoapsis already lies on the line of
nodes — the distinction is load-bearing for arrival (see GH #67).

**Moon Return**:
The moon→parent direction of an auto-planted **Transfer Plan**: a
targeted **Departure** that injects a Vessel from a lunar **Parking
Orbit** onto a parent-frame arc reaching a chosen perigee, with a
zero-Δv **Arrival** marker at that perigee (the player finishes the
capture by hand — aerobrake or powered). Unlike the outbound transfer,
the Departure is a single **BurnVector** sized so the post-SOI
parent-frame orbit's perigee is `parent radius + 200 km`, aimed so v∞
leaves the SOI **retrograde to the moon's orbital motion, in the moon's
orbital plane** — the cheapest controllable target (arrival inclination
≈ the moon's plane). Folding the plane change into the one departure
burn lets a (possibly inclined) Parking Orbit still inject cleanly; and
because the target plane is the moon's *own* plane, there is **no
around-parent phasing wait** — only a short intra-moon wait for the
parking-orbit point that aims v∞ correctly. Replaces the v0.6.3
minimum-escape objective, which spent the least to leave the SOI but
dumped the Vessel in ≈ the moon's own orbit (perigee ~300 000 km),
~590 m/s of avoidable departure waste plus uncontrolled phasing
(ADR 0013, `adr/0013-moon-return-targeted-injection.md`). The legacy
code function is still `PlanMoonEscape`.
_Avoid_: Moon Escape (the retired minimum-escape objective — the planner
now targets a perigee), TEI (that names the Apollo **Service Module**'s
specific Earth-return burn, not this general planner — though a Moon
Return *is* a TEI for the Earth / Luna case).

**Line of Nodes**:
The line where the Vessel's orbital plane intersects the target's
orbital plane — the only two points in the orbit where the Vessel is
*in* the target's plane. A plane change executed here rotates the
Vessel's plane onto the target's while leaving its position on the
shared line, so the post-burn orbit is coplanar with the target. The
**split** Transfer Plan places its `BurnPlaneChange` here (at the
transfer apoapsis *and* on a node — the two must coincide for the
transfer to arrive), which is why the cheap apoapsis plane change also
produces a coplanar arrival. Direction is `n̂_vessel × n̂_target` (the
cross of the two plane normals).
_Avoid_: Ascending/descending node alone (those name the two specific
crossing points; the Line of Nodes is the axis through both), Node
(overloaded — see Maneuver Node and Flagged ambiguities).

**Parking Orbit** / **Capture Orbit**:
The bounding circular orbits at each end of a Transfer Plan. The
**Parking Orbit** is the circular orbit around the origin Primary the
Vessel departs *from* (Departure burn at its periapsis). The **Capture
Orbit** is the circular orbit around the destination Primary the
Vessel arrives *into* (Arrival burn drops the hyperbolic approach
onto this circle). Both are specified by radius — the planner uses
them to compute v∞ on both sides of the transfer.
_Avoid_: Initial / final orbit, Source / target orbit.

**Porkchop**:
The 2D Δv grid plotted in the porkchop screen: departure date along
one axis, time-of-flight along the other, total Δv (Departure +
Arrival) as colour at each cell. Cells where the Lambert solver
fails to converge render as "impossible" pixels (NaN). The visual
intuition is that low-Δv regions form pork-chop-shaped contours —
hence the name. v0.10.5+ supports multiple porkchops stacked by N-rev
count and short/long-branch selection.
_Avoid_: Porkchop chart, Δv map (both fine in casual prose;
"Porkchop" alone is the canonical noun).

**Time of Flight (TOF)**:
The coast duration of a transfer — from Departure burn to Arrival
burn. Distinct from Trigger Time (which marks *when* a burn fires).
On the Porkchop, TOF is the vertical axis.
_Avoid_: Transit time, Cruise time, Coast time (Coast Time is fine
prose but TOF is the planner's name).

**Multi-rev Transfer**:
A Lambert solution that completes N ≥ 1 full revolutions around the
Primary before reaching the destination position. Unlocks transfers
at longer TOFs than the single-rev (N=0) solution can express, often
at lower Δv if the geometry aligns. Each N has two Lambert roots
(see Short / Long Branch); the porkchop UI lets the player walk N
and pick a branch. v0.10.5+.
_Avoid_: N-rev (fine in code; "Multi-rev" reads better in prose),
Multi-orbit transfer.

**Short Way** / **Long Way**:
A single-revolution (N=0) Lambert distinction: the transfer arc
either sweeps less than 180° (short way) or more than 180° (long way)
around the Primary, in the prograde sense. The picker is geometric:
`(r1 × r2) · ẑ ≥ 0` selects short way for prograde, reversed for
retrograde. Not exposed in the UI — the solver picks based on
position geometry.
_Avoid_: Short branch (different concept — see Flagged ambiguities).

**Short Branch** / **Long Branch**:
A multi-rev (N ≥ 1) Lambert distinction: for each N there are two
time-of-flight solutions flanking the minimum-energy critical-z
root. **Short Branch** is the lower-z root (more eccentric ellipse);
**Long Branch** is the higher-z root. The v0.10.5 porkchop UI exposes
both as picker options. Meaningless at N = 0 (single root); the flag
is ignored there.
_Avoid_: Short way (different concept — see Flagged ambiguities).

**Lambert**:
The orbital mechanics problem of finding the Keplerian arc connecting
two position vectors in a specified time of flight, around a given
Primary — and the solver that does it. The math engine underneath
Porkchop, single transfers, and inclination matching. Implementation
is Curtis Algorithm 5.2 (universal-variables formulation,
Newton-Raphson on z). `LambertSolve` is the single-rev entry;
`LambertSolveRev` is the multi-rev version with the branch flag.
_Avoid_: Lambert solver (fine; "Lambert" alone names both the problem
and the solver), Lambert arc.

**v∞ (v-infinity)**:
The hyperbolic excess velocity at a Primary's SOI boundary — the
asymptotic speed of a Vessel relative to the Primary, far from it,
on a hyperbolic trajectory. The bridging concept between intra-SOI
patched-conic math and inter-SOI heliocentric Lambert math: the
heliocentric arc tells you v∞ at each end, and the per-Primary
Escape / Capture Burn formulas convert v∞ into a Parking-Orbit Δv.
_Avoid_: Hyperbolic excess speed (correct but verbose), v_inf
(reserve for code/ASCII contexts).

**Escape Burn** / **Capture Burn**:
The Δv that converts between a circular orbit around a Primary and a
hyperbolic trajectory with a specified v∞. **Escape Burn** is at
Parking-Orbit periapsis, prograde, taking circular → hyperbolic
escape. **Capture Burn** is the mirror at Capture-Orbit periapsis,
retrograde, taking hyperbolic approach → circular. By symmetry the
magnitudes match; the directions and Primary contexts differ. These
are the per-Primary halves of the patched-conic Transfer Plan; the
heliocentric Lambert leg sits between them.
_Avoid_: Burn-to-escape, Insertion burn (Insertion is fine prose for
Capture in some contexts but ambiguous with orbit-insertion missions).

### Encounter math

The geometric vocabulary for two Vessels coming together — and the
single-burn advisory pipeline that helps the player make it happen.
"Encounter" here means **craft-to-craft**, not SOI entry — see Flagged
ambiguities.

**Encounter**:
The geometric event of two Vessels coming within close range along
their predicted trajectories, regardless of whether the approach is
purposeful. Characterised by three quantities: **Closest Approach**
(the minimum distance), **Time of Closest Approach** (when that
minimum happens), and **Relative Velocity at Encounter** (how fast
the two are moving past each other at that instant). The HUD's TARGET
block reports all three live for the active Vessel against its bound
TargetCraft. Distinct from **Rendezvous**: an Encounter just *happens*;
a Rendezvous is a Vessel deliberately pursuing one.
_Avoid_: Flyby (implies passing without intent to dock — too narrow),
Pass (vague), Conjunction (overloaded with astronomical alignment).

**Closest Approach** (CA):
The minimum distance between two Vessels along their forward-propagated
trajectories over a finite horizon. Computed by `NextClosestApproach`:
Verlet-propagate both Vessels through the horizon at ~50 samples per
(shorter) period, find the minimum sample, then **parabolically refine**
the sub-grid minimum from its two bracketing samples. Refinement is
load-bearing — without it, the HUD readout snaps to the ~period/50 grid
and jumps by a whole grid step as the true minimum drifts across a
boundary frame-to-frame; with it the readout is continuous in the
inputs and stable enough to judge *"is my approach improving or
worsening?"* The advisory machinery distinguishes two CA values:
**Current CA** (the no-burn answer) and **Achievable CA** (the
post-**Nudge** answer); see **Rendezvous Advisory**.
_Avoid_: Min range, Minimum distance (correct but verbose; CA is the
canonical noun), Approach distance (ambiguous about which moment).

**Time of Closest Approach** (TCA):
The time-from-now at which **Closest Approach** is reached, in seconds.
Returned alongside CA from `NextClosestApproach`; the HUD typically
renders it as a countdown ("CA in 4m 12s"). Parabolic refinement runs
on time as well as distance — the reported TCA is the parabola's
vertex time, not the nearest sample's time, so it stays continuous
frame-to-frame as the true encounter drifts.
_Avoid_: Encounter time, Time to encounter (acceptable casual prose),
CA time (acronym soup).

**Relative Velocity at Encounter** (v_rel):
The velocity vector of one Vessel relative to the other at the
**Time of Closest Approach** — `v_rel = vA − vB` evaluated at TCA.
Magnitude `|v_rel|` is the live HUD readout that tells the player
whether they're closing on or opening away from the encounter, and at
what speed. **Disambiguating prefix:** this is *Encounter* v_rel,
distinct from the **Air-Relative Velocity** used by **Drag** (same
symbol, different physics — see Air-Relative Velocity's `_Avoid_`
line).
_Avoid_: Relative velocity (overloaded — always qualify as "at
Encounter" or "v_rel between Vessels"), Closing velocity (technically
only the range-rate component, not the full vector).

**DOCK READY**:
The green state of the Proximity ring and the **Port Line**, and the HUD
badge on the TARGET box: the **Docking Gate** holding at the port
(0.5 m / 0.1 m/s / 4°), not a 50 m range. The HUD announces the gate
condition in advance so the player knows the **Magnet** is about to take
the last half metre (without it, the player would only see the
**Composite** *after* the fact, via the **Dock Event** flash). A
*current-state* readout, not a projection — reads off the live ports, not
**Closest Approach**. A pair with no port on either side never shows it.
_Avoid_: Dock soon, Capture imminent, Docking ready (the rendered
label is two words, no "ing").

**Rendezvous**:
The act of a Vessel deliberately pursuing an **Encounter** with another
Vessel — typically to dock with it. The player drives the rendezvous;
the simulator supplies the live readouts (CA, TCA, |v_rel|, DOCK READY)
and the optional **Rendezvous Advisory**. The advisory pipeline plus
the v0.10.0 target-relative **Burn Modes** together comprise the
rendezvous tooling shipped through the v0.10 cycle. Cross-SOI
rendezvous (chaser and target in different SOIs) is out of scope for
the current tooling.
_Avoid_: Approach (too generic — also covers planetary flybys),
Intercept (military / kinetic connotation), Catch (informal only).

**Rendezvous Planner** (ADR 0045 S2/S5/S6, #398/#399):
The map's escalation path when `p k`'s own single-burn **Nudge** can't
close the gap: too far apart in phase, but the two orbits' *shapes*
already match (a **Shape-Match Gate** pass). Opens as the `RENDEZVOUS
PLAN` picker, a **Notice** that holds keyboard focus (it never folds or
shrinks while open); the help overlay's own section is `RENDEZVOUS
PLANNER`. Distinct from `p k`'s direct nudge, which plants immediately
with no picker when the gap is already small. Code and player text use
the same word: `planner.RendezvousOrbit`, `RecommendRendezvousLadder`,
`ErrRendezvousSizeMismatch`, `OpenRendezvousPicker`.
_Avoid_: Meeting Planner, Meeting Plan (retired: the term is Rendezvous
throughout, including code, saves and the wire).

**Rendezvous Orbit** (ADR 0045 §2, `planner.RendezvousOrbit`):
Which craft's orbit the **Rendezvous Planner**'s rendezvous point lives
on: **"their orbit"** (the target holds, the active craft burns to
arrive), **"your orbit"** (the active craft holds, the burn is for the
*partner*, so planting it on a remote craft is out of scope), or
**"the crossing"** (`planner.RendezvousCrossing`, G4 Q3, #416: the active
craft coasts to the point where the two orbits meet and burns there; two
orbits with no single crossing refuse with `ErrRendezvousNoCrossing`).
A first solver (PR #412) was reverted for planting burns that only
matched at one instant; the shipped one is a different construction. The
picker's `←`/`→` walk these three.
_Avoid_: Meeting Place (retired), Meeting point (ambiguous with
**Closest Approach**), Rally point.

**Rendezvous Burn** (ADR 0045 §2, `sim.PlanRendezvousBurn`):
The single node a **Lap Ladder** row plants: a burn on the mover that
puts it at the **Rendezvous Orbit**'s point at the row's arrival time.
Tagged `sim.AdvisoryKeyRendezvousBurn` so a repeat press replaces its own
node, and carries its plan (arrival, orbit label, lap count) so Engage can
commit to the plan's own arrival. Persisted since save schema v12 as
`rendezvous_arrival_sec` / `rendezvous_orbit_label` / `rendezvous_laps`
(v11 saves migrate).
_Avoid_: Meeting Burn (retired).

**Lap Ladder** (ADR 0045 §2):
The picker's `↑`/`↓` list of **Rendezvous Burn** options, one row per lap
count, cheaper (lower Δv) with more laps and a longer wait, the same
"waiting is cheap, Δv is dear" trade **Arrival Speed** documents for
the ordinary Nudge. An unaffordable or otherwise unsafe row still
shows, dimmed, with its reason (`ErrRendezvousUnaffordable`,
`ErrRendezvousUnsafePeriapsis`, `ErrRendezvousNoSolution`), rather than
being hidden, so the trade stays visible even when it isn't legal
right now. Round orbits of different sizes get rows too (one burn at
the row's burn time onto a transfer that reaches the other altitude; orbits
within 1e-4 of each other's radius count as the same size). Refused
outright, structurally, only when the orbits differ in *shape*:
`ErrRendezvousShapeMismatch`, surfaced as `orbits differ in shape:
circularize [C] first`. (The old radius-outside-apsides refusal,
`ErrRendezvousSizeMismatch`, is gone.) Each row's burn lies about five
minutes ahead (the lead time) and shows its own `burn T-` countdown; `p k`
inside the open picker re-solves every row from now.
_Avoid_: Meeting Ladder, Burn ladder (bare).

**Rendezvous Advisory**:
The single-burn recommendation surfaced by `RecommendRendezvousNudge`
when a useful **Nudge** is available. Carries the Δv magnitude, the
recommended axis (one of the eight velocity-frame axes — six
self-relative **Burn Modes** plus TargetPrograde and TargetRetrograde),
the axis unit vector, the **Current CA** and **Achievable CA**, the
post-burn **Time of Closest Approach**, the **Arrival Speed**, and the
full Lambert ideal Δv (always ≥ the recommended scalar — the gap shows
how much the axis-projection lost). When no useful Nudge exists, the
advisory returns `Ok=false` with a `Reason` tag the HUD surfaces
verbatim ("no improvement available", "burn too large: use H/I/m",
"burn drops periapsis unsafely", "orbit shape mismatch", etc.). HUD
recompute is sim-time-throttled to
500 ms per cache hit — at warp the recompute rate naturally tracks
how fast the trajectories are changing.
_Avoid_: Burn recommendation (generic — covers any planner output),
Rendezvous plan (too strong; an advisory is a *single-burn nudge*,
not a full plan).

**Nudge** / **Rendezvous Nudge**:
A small single-burn Δv along one of the eight velocity-frame axes,
intended to improve **Closest Approach** without re-shaping the orbit.
The output of the **Rendezvous Advisory** pipeline. "Nudge" is the
canonical short form; "Rendezvous Nudge" is the long form when context
needs disambiguation (e.g. distinguishing from a transfer-plan
midcourse correction). Four gates filter what counts as a Nudge: the
**Shape-Match Gate** (are these two orbits even the same *kind* of
problem?), the **Improvement Floor** (is it worth recommending?), the
**Nudge Ceiling** (is it small enough to call a nudge?), and the
**Orbit-Safety Gate** (does it leave the chaser's orbit intact?). The
Shape-Match Gate runs first, before any Lambert work; the other three
judge a candidate burn that already exists.
_Avoid_: Correction (ambiguous with mid-course corrections on a
transfer leg), Trim (collides with **PitchTrim**), Bump.

**Shape-Match Gate** (v0.34 / ADR 0039):
The first filter in the **Rendezvous Advisory** pipeline, and the only
one that runs *before* any Lambert work: if the two orbits' eccentricities
differ by more than **0.05**, no **Nudge** is offered at all. Failure tag
surfaced verbatim: "orbit shape mismatch"; the player sees "orbits differ
in shape — circularize [C] or plan a transfer [H] first". Needed because
a position-only nudge answers "where", not "what shape" — between orbits
of genuinely different shape each burn improves **Closest Approach**
slightly while making the next one worse, so iterating `p k` diverges
instead of converging (#290). Keyed on eccentricity rather than
semi-major axis deliberately: a pure *size* mismatch produces a large Δv
that the **Nudge Ceiling** already catches, so gating on size too would
refuse twice for one reason. Tuned wide rather than tight — a missed
mismatch still falls through to the other three gates, while a
false positive would refuse a rendezvous that would have worked.
_Avoid_: Eccentricity gate (names the implementation, not the question),
Shape filter, Orbit-mismatch check.

**Arrival Speed** (v0.34 / ADR 0039):
The relative speed |v_rel| at the **Closest Approach** a **Nudge** would
achieve — what you will be closing at when you get there. Reported
alongside the CA it belongs to ("CA 9 km, arriving ~540 m/s") and
populated only on a successful advisory. **Pure information: it never
gates anything.** That is the doctrine of ADR 0039 — Δv is cheap and
waiting is the real cost, so *arriving hot is fine*; the pilot needs to
know how much hand-flying the arrival implies, not to be refused for it.
Before v0.34 this was invisible at plan time, so a plan that looked good
by CA alone could commit you to an arrival you had no fuel to kill.
_Avoid_: Closing speed (informal), Approach velocity, v_rel (the raw
symbol — fine in code, not in prose).

**Improvement Floor**:
The two-prong gate that decides whether a **Rendezvous Advisory** is
worth surfacing: either **CA improvement ≥ 10%**, or **Δv ≥ 0.5 m/s
AND CA improvement ≥ 100 m absolute**. Either prong qualifies; both
failing means the recommended Nudge isn't materially better than
coasting, so the advisory returns `Ok=false`, `Reason="no improvement
available"`. Two prongs because percent-improvement is meaningful at
long range (1 km → 900 m is a real win) but breaks down at very close
range (100 m → 90 m is also 10% but unimportant when the goal is
sub-50 m); the absolute prong picks up the cases where percent math
collapses.
_Avoid_: Recommendation threshold (vague), Worth-recommending gate.

**Nudge Ceiling**:
The 300 m/s upper bound on Δv that a **Rendezvous Advisory** will
recommend. Above this magnitude the single-burn projection is no
longer a "nudge" — it's a major orbit-shape change that belongs in
the manual planners (H Hohmann, I Inclination, m Maneuver Node), not
in the auto-recommender. Without this ceiling the gate would happily
plant a 1.7 km/s K-burn whenever it improved CA by ≥10%, because the
Lambert lookahead converges on whatever transfer fits T_k even when
the orbits are wildly mismatched. v0.10.3+.
_Avoid_: Max nudge, DV ceiling.

**Orbit-Safety Gate**:
The filter that rejects a candidate **Nudge** if it would compromise
the chaser's orbit — specifically, drop the post-burn periapsis below
`primary + 50 km` or by more than 100 km from the pre-burn value.
Needed because the axis projection in the **Rendezvous Advisory**
pipeline is lossy: the perturbed orbit is *not* the Lambert transfer,
just the chaser's orbit plus a scalar push on one axis, so a large
retrograde or radial-in nudge can nominally "improve CA" while
dropping the chaser's periapsis into the atmosphere. Failure tag
surfaced verbatim: "burn drops periapsis unsafely". v0.10.3+.
_Avoid_: Periapsis floor (only half the rule), Safety check (too
generic).

### Objectives

**Objective**:
The atomic pass/fail predicate evaluated against live World state each
tick — the smallest goal unit. Carries a `Kind` (which predicate to run),
`Params` (kind-specific tuning, e.g. `MinAltitudeM`, `RangeM`), and a
three-state `Status` machine: **InProgress → Passed | Failed** (terminal
states sticky; `Evaluate` idempotent). Objectives come in two **families**:
*state* objectives — instantaneous world-state predicates (Kinds
**ReachAltitude**, **Circularize**, **OrbitInsertion**, **CircularizeFromPad**,
**SOIFlyby**, **LandAtBody**, **Rendezvous**, **Dock**, **ReturnToBody**) —
and *event* objectives (Kind **Event**), which match a semantic **Action**
(below) fired while the Objective was active rather than a world-state
predicate, for teaching controls that leave no world trace. An Objective
may declare opt-in `FailOn` conditions (**crashed**, **out_of_fuel**) — the
only path that produces Failed; declare none and it never fails (retry
forever). Evaluated against the Active Vessel.

**Mission**:
An ordered list of Objectives plus metadata — the player-facing goal
("Reach the Moon" as a checklist of sub-steps). The Mission carries the
sequencing memory (an Objective is evaluated only once every earlier one
has Passed) so each Objective stays memoryless: "Luna landing & return"
is one Mission whose ordered Objectives are `[LandAtBody] → [ReturnToBody]`.
Has its own rolled-up `Status` — Passes when every Objective has Passed,
Fails the moment any Objective Fails. Seeded from an embedded starter
catalog (+ user overlay) at world init; round-trips through save.

**Program**:
A lightweight campaign grouping — *not* a third container type. A Mission
carries a `Program` tag (**tutorial**, **challenge**) plus `Requires` /
`Unlocks` edges to other Missions, so the tutorial and any campaign are
both gated Mission chains. `Requires` gates *evaluation*, not just display:
a Mission whose prerequisites haven't Passed is skipped by the evaluator,
so a later rung can't latch out of order. Each Program is toggled in
Settings. **Flight School** (the tutorial Program's player-facing name)
is **on unless switched off** (grilled 2026-09-04, #425): a player who has
never made a choice about it, on a fresh install *or* an existing one,
sees it; only an explicit off in Settings silences it, and that choice
persists. The **Challenge ladder** stays opt-in. The tutorial is meant to
advertise itself as a feature, not wait to be found.
_Avoid_: Default-off tutorial, "enable the tutorial" (it is already on),
Campaign (see Named save).

**Flight Recording** (ADR 0062, #800):
The Active Vessel's always-on flight log, one file per vessel at
`saves/recordings/<id>-<name>.txt` (a guest's under the host's
`session/recordings/<handle>/`), written a row at a time as it happens.
Every row has the same columns: sim date and `T+` from liftoff, altitude,
speed, mass, throttle, stages left, SOI body, the attitude hold as the
GUIDANCE box names it, pitch and heading trim, apoapsis and periapsis,
the target block (a targeted vessel's name, range, relative speed, closest
approach and its TCA, plane angle and lead, as the TARGET box reads them;
`-` with no target), then the event. A numbers row lands every 1 sim-second while thrusting
and every 60 while coasting, never more than one per wall-second at any
warp; every **Action** verb and every lifecycle moment (liftoff, stage,
SOI change, burn start / complete / stalled, dock, undock, release, bump,
touchdown, crash, save load, active-vessel switch) is a row of its own,
the curated ones carrying their numbers ("throttle_cut: orbit 250 x 250
km"). The bar is that a reader reconstructs the flight's story from it
("liftoff Cape Canaveral, circularized 250 km, target Moon, Hohmann
planted, SOI → Moon, crash"). It records; it never flies the vessel.
_Avoid_: Black box (the nickname, fine in prose), Telemetry (CommNet
signal), Log, Replay (parked; automation is a separate idea, see the
backlog).

**Recording window** (ADR 0062 decision 9):
How much of a Flight Recording is kept: a rolling window of sim-days
(default 7, a Settings row under SAVES). Rows older than the window are
dropped from the vessel's one file by an atomic rewrite (header kept),
at most once a wall-minute and only once the oldest row is more than a
day past the window; milestones drop with the rest. The window is
anchored on the row being written, so a rewind (save load) never deletes
the timeline it abandoned; those rows stay until the live clock has
passed them by a window.

**Action**:
A semantic gameplay verb the player triggers (e.g. `open_maneuver`,
`stage`, `plan_transfer`), recorded *downward* from the input layer via
`World.RecordAction` once a keybinding resolves to it — never the raw
keystroke, so event Objectives survive rebinding and layout presets.
Events flow `tui → sim → missions`; the `missions` package never imports
upward. The curated set is ~20 gameplay verbs; pure camera / nav / meta
bindings are excluded.

**Player surface**:
The missions screen (`M`, or the `[Missions]` button) is a gated **ladder**
on an **Open Page**: one list with two headings, Flight School and Challenges,
each with its own N/M count (grilled 2026-09-04, #426; ADR 0082), and the
highlighted mission's steps beside it, every step's text in full. `●` is the
active Mission, `○` an **available rung** (unlocked, not the active one), `⚿` a
**locked rung** (with what unlocks it), `✓` / `✗` done and failed. The cursor
only reads; it opens on the active Mission. The active rung is always the
first unlocked one; choosing or
abandoning a rung is deferred (needs persisted state). An in-flight
**checklist chip** (ADR 0010) shows the active Mission's current Objective
plus N/M progress, flashes a Failed Mission for ~4 s before advancing, and
surfaces the step's instruction inline for tutorial Missions; a countable
Objective (relay coverage) shows its live count there ("relays online
1/3"). `1` and `2` switch Flight School and the Challenge ladder on and off;
a Program that is off shows "turn on" under its heading. Switching Flight
School off is the **Opt-out**: a player who would rather fly unguided does it
in three presses (M, 1, esc), and it persists exactly as the Settings toggle
does; the first rung's text points at it. Nothing on the screen points at
Settings.
_Avoid_: Dismiss (the chip has no dismiss key of its own), Skip tutorial
(there is no skip; off is off until switched back on).
_Avoid_: Quest, Achievement; and don't swap the two core terms — the
inversion is load-bearing (an Objective is one predicate; a Mission bundles
several ordered Objectives). The pre-v0.21 naming, where a single predicate
was itself called a "Mission," is retired.

**Flight School** (grilled 2026-09-04, #426):
The tutorial Program as the player meets it: five rungs, in order
*Orientation* (cycle the view; bind the **Moon** as Target, not just any
Target), *Plan a Burn* (open the planner; plant a transfer **to the Moon
that the Vessel can afford**, the ADR 0047 consequence: an over-budget
plan is allowed but earns no credit), *Fly It* (warp to or fire the burn,
climb above 700 km), *Off the Pad* (spawn on the launchpad, throttle up,
light the engine, pitch east above 10 km, stage when the first stage runs dry, plan and fly the circularizing burn), and
*Docking* (spawn a partner in orbit, target it, plant the rendezvous
burn, dock). Each rung's Objectives carry the instruction as text, one
step per Objective; that is the tutorial teaching, not the instrument
coaching ADR 0048 ruled out. Passing the last rung shows a **Sendoff**
("Flight School complete") that offers the Challenge ladder with one
key; the challenge ladder's last rung gets a Sendoff without the offer.
No VAB rung (no build Action exists yet).
_Avoid_: Tutorial (fine as the Program tag; Flight School is what the
player sees), Onboarding (the wider #425 story: Hint Strip, `?`, menu),
Ascent coach (rejected in ADR 0048).

### View & projection

How 3D Vessel / Body / orbit geometry gets squashed onto the 2D
Bubble Tea braille canvas. Cluster anchors: **ViewMode** is the
player-facing enum (which projection the orbit and maneuver screens
use); **Basis** is the engineering noun underneath (the pair of
world-space unit vectors the canvas projects through). Two Basis
families exist: **Cardinal Views** (fixed world-axis pairs for
Top / Right / Bottom / Left) and the **Perifocal Basis** that backs
**Orbit-Flat View**; the **Depth Axis** falls out of either as
`X × Y`. "Basis" collides with [[#engineering-vocabulary|Reference
Frame]] — see Flagged ambiguities.

**ViewMode**:
The world-level projection selector — which canvas projection the
orbit and maneuver screens use to flatten 3D geometry onto the
braille canvas. Ten values, two shapes (issue #348 §4, ADR 0043).
Seven are pure projections, cycled via `v` in this order: **ViewFollow**
(the default, ADR 0079), **ViewTilted**
( 3D-style perspective using the active Vessel's
perifocal basis with a player-tunable polar tilt and yaw),
**ViewTop** (drop world Z), **ViewRight** (look from +X),
**ViewBottom** (Top with Y inverted), **ViewLeft** (Right mirrored),
**ViewOrbitFlat** (project onto the active Vessel's orbit plane) —
per the **Camera Contract** (ADR 0021), none of these ever picks
the camera's center or zoom, only which projection. The other three —
**ViewLaunch** (the chase-cam, auto-routed on pad launch, or
player-jumped), **Proximity View** and the **Chase view** — are scenes, not cycle stops:
each is its own toggling jump key (`V`, `G`, `F4`) that re-centres and
re-scales the camera on entry as its own Framing Event, and pressing
the key again returns to the map exactly as it was left. The v0.17.3
**ViewTarget** and v0.18.0 **ViewSOIPass** modes — which also set
center and zoom — are retired by ADR 0021; encounter readability
comes from the **Local-to-Body Arc** plus plain body Focus instead.
Stored on `World.ViewMode` so the orbit screen and the
maneuver-planner mini-canvas share the same angle without
per-screen coordination. A save keeps it: a loaded game opens in the
view it was saved in, every scene key leads back to the map view under
it, and a view that cannot open falls back to that map view. Turn, tilt
and pan are not saved. A save that names no view opens in Follow on the
active Vessel.

Distinct from [[#selection--view|Focus]] — Focus picks *what* the
camera centres on (a system, a Body, a Vessel); ViewMode picks
*which projection* the camera uses. They compose independently: any
Focus target can be rendered under any ViewMode. The same word
"view" attaches loosely to Focus (camera centring), to ViewMode
(projection), and to the OrbitView screen itself; the canonical
names are Focus / ViewMode / OrbitView respectively.
_Avoid_: View mode (verbose; `ViewMode` is one word in code and the
canonical noun in prose), Camera angle (describes what ViewMode
controls, not what it *is*), Projection mode.

**Cardinal Views**:
The four world-axis ViewModes — **ViewTop**, **ViewRight**,
**ViewBottom**, **ViewLeft** — each a fixed orthographic projection
onto a pair of world axes. ViewTop is the v0.1 default (drop world
Z, plot (X, Y) — equatorial orbits read as ellipses, inclined
orbits foreshorten). ViewRight looks from +X toward origin (canvas
X+ = world Y+, canvas Y+ = world Z+; equatorial orbits read edge-on
as a horizontal line through the Body's silhouette — useful for the
"watch the craft swing around the back of the planet" geometry Top
hides). ViewBottom mirrors Top vertically; ViewLeft mirrors Right
horizontally. The cardinal cycle (Top → Right → Bottom → Left) is a
90°-rotation circuit around the system, with **Orbit-Flat View**
landing afterwards as punctuation before wrapping.
_Avoid_: Cardinal projections (verbose), World-axis views
(descriptive but not canonical), Orthographic views (all ViewModes
are orthographic — this doesn't distinguish them from ViewOrbitFlat).

**Orbit-Flat View** (ViewOrbitFlat):
The fifth ViewMode — projects onto the active Vessel's orbit plane
via the **Perifocal Basis** (x̂, ŷ), so an inclined orbit renders
as a clean ellipse with no foreshortening — the way the geometry
would read if `i = 0`. The view the Cardinal Views can't produce
because they're tied to world axes. Out-of-plane points project to
their in-plane shadow (orbit-normal component dropped).

Falls back to ViewTop's basis whenever the perifocal projection is
undefined or actively unhelpful: no active Vessel, hyperbolic
orbit (e ≥ 1), degenerate orbit (a ≤ 0 or NaN), or the active
Vessel is **Landed** — a Landed Vessel's `(r, v)` describes a
co-rotating orbit that would lock the camera to the Body and freeze
the surface texture; ViewTop fallback lets the player see the
ground turning underneath while parked.
_Avoid_: Perifocal view (correct but jargon-heavy for the
player-facing label), Orbit view (collides with the OrbitView
screen), Flat view (under-specified).

**Basis**:
A pair of world-space unit vectors `(X, Y)` on the `widgets.Canvas`
that maps world coordinates to canvas pixels: `screen.x = (world −
center) · Basis.X`, `screen.y = (world − center) · Basis.Y`. The
projection primitive — every render path picks a Basis and the
canvas does ortho projection from it. The bridge from **ViewMode**
to Basis is `viewBasis(w)` in the orbit screen, which resolves each
ViewMode to a specific Basis (Cardinal Views to fixed world-axis
pairs, Orbit-Flat to the active Vessel's **Perifocal Basis**).
`DefaultBasis()` is the ViewTop pair (X = (1,0,0), Y = (0,1,0)) —
also the fallback any non-Top ViewMode degrades to when its inputs
go bad.

Distinct from [[#engineering-vocabulary|Reference Frame]] —
Reference Frame defines how Keplerian elements `(i, Ω, ω)` are
*interpreted* (Ecliptic vs Body-Equatorial); Basis defines how
*world coordinates* are *projected* to canvas pixels. Same math
word, different layer. See Flagged ambiguities.
_Avoid_: Projection matrix (a Basis is two vectors, not a 4×4),
Camera basis (close, but "Basis" alone is the canonical noun in
this codebase), View basis (confusable with ViewMode).

**Perifocal Basis**:
The orbit-plane unit vectors `(x̂, ŷ)` derived from a Vessel's
Keplerian elements: x̂ points toward periapsis; ŷ is 90° prograde
from x̂ in the orbit plane. Computed by `PerifocalBasis(el)`
(Vallado §2.6 — the first two columns of the perifocal-to-inertial
rotation matrix). Together they span the orbit plane; projecting an
inertial point onto `(x̂, ŷ)` yields its in-plane coordinates.

Used as the canvas **Basis** for **Orbit-Flat View** (where the
result is the foreshortening-free ellipse) and as the math
underneath the maneuver planner's per-node Projected Orbit redraw,
which evaluates positions in the post-burn perifocal frame. The
`p` / `q` axis labels used inside `PerifocalToInertial` name the
same pair — `(x̂, ŷ)` is the player-facing prose form.
_Avoid_: Orbit basis (informal; PerifocalBasis is the conventional
aerospace term), Perifocal frame (the *frame* is the 3D triad in
`internal/orbital/frame.go`; the *Basis* is the 2D pair pulled out
of it).

**Depth Axis**:
The unit vector pointing toward the camera, computed as `Basis.X ×
Basis.Y`. Points with positive `(world − center) · DepthAxis()`
are in front of the basis plane through center; negative is behind.
Cardinal Views derive their depth axes consistently from the cross
product (Top → +Z, Right → +X, etc.). Used by the orbit renderer
for back-of-body occlusion in side views and by the view-aware
body-texture pipeline (v0.8.5.7+), which needs a camera direction
that — under Orbit-Flat — is the active Vessel's orbit-plane normal
rather than a cardinal world axis.
_Avoid_: Camera direction (correct but ambiguous — a camera also
has up and right), Out-of-screen axis, Normal (overloaded with
orbit-normal h in [[#maneuver--thrust|Burn Mode]] math).

**Body Texture**:
The per-pixel surface a Body paints inside its disk — continents,
craters, cloud bands, the day/night terminator — as opposed to the
flat single-color disk a texture-less Body renders as. Resolved from
a Body's **Texture Spec** and projected orthographically about the
**Sub-Observer Point** (the lat/lon facing the camera), then darkened
by the day/night **Shade** factor. Gated by a minimum pixel radius:
below it a Body is too few pixels to texture and stays a solid disk,
so textures only resolve as you approach.
_Avoid_: Sprite (reserved for the Vessel's [[#vessel-construction--lifecycle|Launch Sprite]]),
Skin, Map (collides with the OrbitView map).

**Texture Spec**:
A Body's declarative description of its surface, carried in the system
JSON (ADR 0024): a base color plus typed **Feature Kinds**. The same
spec drives every system, including user overlays — surfaces are
content, not code. Cosmetic only: a Texture Spec never affects physics
or Body references and is excluded from the Catalog Hash, so editing
one never rejects a save.
_Avoid_: Texture map (implies a bitmap; the spec is vector/parametric),
Material (graphics-pipeline jargon this game doesn't use).

**Feature Kind**:
One of the typed surface elements a **Texture Spec** lists, each with
its own look: **continents** (filled albedo regions, terrestrial),
**craters** (rimmed, optionally rayed impact marks, airless bodies),
**bands** (latitude cloud sweeps, gas/ice giants), **spots** (discrete
storms like a Great Red Spot), **mask** (a rasterised land/ocean/
desert/ice polygon grid with latitude biomes, Earth-class terrestrials),
and **star** (limb darkening + granulation; a star is the light source
and is exempt from Shade). A Body mixes whichever kinds fit its
**archetype**.
_Avoid_: Feature type (Kind is the canonical noun here), Layer
(implies strict paint order the schema doesn't mandate).

### HUD & overlays

How orbit-screen information is placed: eight fixed **Instrument Box**es
in two columns, transient **Notice**s in a bay between them, and a
momentary hide-all gesture. ADR 0010 in the planning vault
(`designdocs/terminal-space-program/adr/0010-hud-column-canvas-chips-and-settings.md`)
recorded the original chip-and-column model; ADR 0051
(`designdocs/terminal-space-program/adr/0051-instrument-layout-contract.md`)
replaced it with the fixed layout below after a 2026-09-13 review found
flight data scattered and duplicated across a dozen chips that came and
went with the phase. The terms in this subsection are ADR 0051's unless
marked otherwise; where an older term is now retired, its entry says so
and points at what replaced it.

**Instrument Box**:
One of the eight fixed boxes named for the subsystem it reads: ENGINE
(throttle, lit state, elapsed time, mode, TWR, the next burn), PROPELLANT
(fuel, mass, Δv, Δv→circ, monoprop, rcs), GUIDANCE (hold, nav,
heading, trim, fpa, orbit fpa), NAVIGATION (altitude, vert, horiz,
speed, Ap, Pe, incl (carrying a pro/retro tag), period, depart, e,
impact, stop, the **Plan row**), COMMS, TARGET, STAGES, and MISSION.
#478 dropped NAVIGATION's own `dir` row, moving direction onto `incl`
as a tag, and shortened PROPELLANT's `RCS Δv` label to `rcs`. A box
never changes corner
or column and never disappears; only its rows fill or read `—` (a
**Dash cell**). The same eight boxes, same rows, same places, in both
the orbit map and the LAUNCH view. At or above the **Design Size** a
box never shrinks, drops, or moves; below it, **Graceful Shrink**
governs as it always did.
**Exception (#480):** TARGET alone disappears outright, box and slot
both, when no target is set, rather than reading a dash cell. Safe
only because TARGET is the last box in the right column, so nothing
above or below it ever moves. This does not extend to any other box
(rejected on the record for COMMS/STAGES/MISSION); see the 2026-09-28
amendment to ADR 0051 in the planning vault.
_Avoid_: Panel (the Navball), Chip (a Notice, below), Block, HUD block.

**Slot**:
The fixed place an **Instrument Box** occupies in its column for the
whole flight, in ADR 0051's order (left: ENGINE, PROPELLANT, GUIDANCE,
COMMS, STAGES, MISSION; right: NAVIGATION, TARGET). A box switched off
in the **Settings screen** leaves its slot blank at its declared
maximum height rather than closing the stack up; `F2` **Declutter**
clears all eight slots at once instead.
_Avoid_: Corner (the stacker's placement anchor, a mechanism term),
Position.

**Notice**:
A box that is not an instrument: it comes and goes with an event (a
planned encounter, a frame change, a session event, a crash, a chute,
the Rendezvous picker) and renders in the **Notice bay**, never in a
column. Standing Alerts (below) are Notices; Event Flashes are not
(they are the border row); no CommNet signal is a COMMS row, not a
Notice. Retired (ADR 0051): what "**Chip**" used to name (Target,
Stages, Nodes, Launch, Capture) is now split between the eight
Instrument Boxes (Target, Stages and the rest became boxes) and the
Notice class (Capture, Frame Transition, SOI Pass and the other
event-driven overlays stayed contextual). "Chip" as a bare word now
means Notice.
_Avoid_: Chip (bare; the word now names the Notice class specifically),
Alert (bare; say Standing Alert), Popup, Widget, card, badge.
Examples include a rung's coverage (COVERAGE, ADR 0065), stacked after SPREAD.

**Notice bay**:
The region at the bottom middle of the map, between the two Instrument
Box columns and the Navball, above the **Hint Strip** (63 columns by
17 rows at the Design Size). Notices stack upward, newest at the
bottom, each with its full body; when the stack would exceed the bay's
budget the oldest fold behind a `▸ +N more` line rather than ever paint
over a box. Exempt from **Graceful Shrink**'s side budgets. Below the
Design Size the bay is exempt from the stacker too and may paint over
a box, per ADR 0046's floor rule.
_Avoid_: Notice corner, canvas centre (the first-drafted placement,
refuted: the canvas centre was never actually free), overlay slot.

**Playable Floor** / **Design Size** (grilled 2026-09-04, #422):
Two terminal sizes with different contracts. The **Playable Floor** is
the hard gate below which the game refuses to render at all and shows
the "terminal too small" screen instead (104×24 today; the width is set
by the widest fixed element the orbit screen composes). The **Design
Size** is the size every screen is laid out, reviewed and golden-tested
at, and the size the README and the too-small screen tell players to
use (140×40). A screen that looks wrong *at or above* the Design Size
is a bug; between the Floor and the Design Size the contract is
**Graceful Shrink**, not fidelity. A UX review run at the Floor measures
the shrink contract, not the game.
_Avoid_: Minimum size (ambiguous between the two), 80×24 (below the
Floor; it only ever shows the gate), "the prod tmux size" (the `--serve`
host happens to sit at the Floor, but the Floor is a rendering gate,
not a player target).

**Graceful Shrink** / **Compact Form**:
The contract for Notices between the Playable Floor and the Design
Size: a Notice **shrinks before it vanishes and never overlaps**. Below
ADR 0051 the eight fixed **Instrument Box**es never shrink or drop at
or above the Design Size at all; between the Playable Floor and the
Design Size they still fold the way every Chip used to (a known gap
flagged by the slices 2 to 4 review: the boxes have no dedicated
Compact Form of their own down there yet, so they can currently crowd
out a Notice that needs the room). Each *side* (left, right) is one
column, so a top-corner stack and a bottom-corner stack can never
collide; the Navball keeps its rows. Only when every Notice on a side
is already Compact and the column still overflows does one drop, and
then a one-row **Hidden Stub** ("▸ +2 hidden") stands where it was, so
a missing readout is never silent. A numeric field that must be cut is
cut on the right, never on the left (a left-clipped number reads as a
different, plausible number). The title bar is deliberately outside
this contract: it clips from the right below the Design Size and is
not budgeted.
_Avoid_: Drop / hide for space (the pre-#422 behaviour, where a
critical Chip clamped onto the canvas painted over its neighbour),
Collapse (bare; say Compact Form), Responsive.

**Surface Marks** (ADR 0066):
The per-kind show/hide for what the map draws on a Body's ground: landed
Vessels, flags, wrecks, partners' marks, and the coverage tint (**Linked
Now**). `F3` opens a checklist card over the live map (`y` stays the
rendezvous respond key); `space` or a row's letter flips it; all on by
default; remembered in Settings. The filter affects the map only: a
hidden kind stays in the **Target Menu** and targetable, and a targeted
hidden mark draws alone. **Declutter** (F2) is a separate switch: it
clears boxes, and it also hides the **Linked Now** tint, but never a map
mark.
_Avoid_: Map filter, Layers, Declutter (F2 is boxes, this is marks).

**Linked Now** (ADR 0066):
The map's faint tint on the targeted **Site**'s Body where the ground is
linked to a ground station this instant, through whatever the **CommNet**
links. One tint, drawn as a cell background under the texture, on the
focused disk only; a view of the moment, never a pass criterion (ADR
0027): the COVERAGE notice's lap figures are the truth of coverage. Shown
with the notice; the `coverage now` row of **Surface Marks** and F2 hide
it.
_Avoid_: Coverage map (that would be the lap), Footprint (a relay's
line of sight whether linked or not).

**Declutter**:
The momentary "hide all overlays" action (`F2`). Retired and rewritten
by ADR 0051 decision 16: it now clears all eight **Instrument Box**es
and the Navball together (the columns vanish and return as one unit,
so nothing moves), except ENGINE and PROPELLANT stay up while an
engine is lit (the **Engine-lit cue**'s own rule that fuel and a live
burn are never hidden mid-burn, carried over from the old
force-showing Nodes chip). Transient and unsaved: it does not change
the persisted Settings. Named twice on screen while it's on (grilled
2026-09-06): the canvas footer's view label gets a trailing
`· declutter`, and the title bar carries a Dim `[F2 declutter]` tag
beside the warp readout, both gone the instant F2 clears it. The
Launch View shares the same state and gets the same title-bar tag.
_Avoid_: Hide UI, clean mode, F2 mode, toggle overlays.

**Engine-lit cue** (grilled 2026-09-06, "burn state is invisible";
revised after the v0.41.0 playtest found the original whole-screen
treatment too loud; moved again by ADR 0051): the set of
always-visible signals that an engine is actually producing thrust
right now, as opposed to merely set to some throttle. Two parts, both
gated on live thrust (`AnyCraftThrusting`: a live `ActiveBurn` or
`ManualBurn` on any craft in the slate) and never on the throttle
*setting*: ENGINE's `throttle:` row carries a trailing `(idle)` (Dim)
or `● FIRING` (Warning) suffix for the active craft specifically, and
ENGINE's own title carries a `● BURN` badge in Warning, the
whole-slate signal, since `AnyCraftThrusting` walks every craft, not
just the active one, so this still answers "why is warp capped" even
when the burning craft isn't the one on screen. Both clear the tick
thrust stops. Retired (ADR 0051): this used to live on the VESSEL
chip, now retired; ENGINE is the one instrument box for it. A node
burn's throttle cell carries no clock of its own (the node row already
has one); a manual burn keeps its `T+` elapsed reading, since it has no
node row to duplicate.
_Avoid_: "engine on"/"engine off" (ambiguous with the throttle setting),
LIT (that's the Launch pad's separate pre-ignition `twr:` row indicator,
ADR 0048 §3, not this cue), VESSEL chip (retired).

**Announcement** — **Event Flash** / **Standing Alert** (grilled 2026-09-04, #421/#427):
How the game tells the player something happened, in two tiers by
whether it is still true. An **Event Flash** is the transient line in
the bottom border (a few seconds, then gone) for things that are over
the moment they happen: a Burn fired or finished, a Stage dropped, a
dock or undock, a save. Refusals ("undock: nothing is docked") are Event
Flashes too; every Flash goes through one helper in one voice: verb,
what, and the number that matters ("node 1 burned — 3054 m/s, 2
remaining"). A **Standing Alert** is an alert-coloured **Notice** (ADR
0051 retired "Chip" as the word for this) that persists for as long as
its state does: VESSEL DESTROYED (naming the exits, `N` end flight /
`F9` quickload). No CommNet signal is not a Standing Alert any more: on
a vessel the link actually command-gates it is COMMS's own alert-coloured
row (`⚠ NO SIGNAL`); on a crewed vessel COMMS reads the real link state
in the ordinary colour with no alarm at all (`no signal` in Dim), since
nothing gates on it yet. A Flash must never be the only notice of a
state that persists (the ADR 0044 lesson: transient feedback does not
replace a standing warning).
_Avoid_: Toast, notification, status message (bare), banner (say
Standing Alert), log (there is no event history; a missed Flash is
missed), Chip (say Notice).

**Hint Strip** (grilled 2026-09-04, #425):
The one dim row of key hints on the bottom row of the orbit map, to the
right of the `view:` label: `[F1] help · [t] target · [m] plan · [n] new
vessel · [./,] warp · [tab] system`. It is the map's *legend*, not a
coach: fixed content, always shown, never rotates, never phase-gated,
and it does not go away when Flight School is passed or switched off.
Step-by-step instruction is the **MISSION** box's job. Sits on the last
canvas row, so it never collides with an **Event Flash** (which rides the
border row below it). Clips on the right below the **Design Size**; it is
not a numeric field, so right-clipping is safe. `?` opens the same help
overlay as F1 everywhere F1 does. The **Proximity View** swaps in its
own strip (`[←→↑↓] trim · [o] map · [F1] help · [t] target · [./,]
warp`) so the arrows' meaning there is on screen.
_Avoid_: Footer (the pre-v0.13 cheat-sheet row, which was removed),
Cheat sheet, Key bar, Rotating hints (rejected: a moving row that
duplicates the MISSION box).

**Scale Bar** (grilled 2026-10-11, GS Q7, #602):
A rounded distance on the bottom canvas row, right-aligned, drawn as
`├──────┤ 200 Mm`: a 1, 2 or 5 x 10^n distance spanning at least six
cells, its unit on the ADR 0049 distance ladder (`m`, `km`, `Mm`, `Gm`,
`AU`) with a round value's trailing `.0` dropped (`1 km`, not `1.000 km`;
round AU values past 0.1 AU). On the **Proximity View**, the orbit map in
every projection, and the launch view; it updates with `+`/`-` and with
every Framing Event. One scale holds in all of them: every projection is
orthographic with a unit horizontal axis, so the bar measures the
screen's horizontal axis, at any depth, in the tilted views too (only the
vertical axis foreshortens). The bar goes after the **Hint Strip**, or one
row up when a long label fills the row; it never covers a key hint, and is
dropped before it would.
_Avoid_: Ruler, zoom readout.

**Open Page** (ADR 0082): a full-screen menu with no border and no boxes:
title top left, date, warp and `PAUSED` top right, one dim fact line, the
content at a four-cell margin, one status line (where an **Event Flash**
lands) and one dim key line on the last row naming only the keys that work on
the highlighted row. No **Title Row**, no `[Back]`, no row clicks. The start
menu, Saves, Settings, New vessel, Missions, Multiplayer and F1 help
(`screens/openpage.go`).

**Title Row** (grilled 2026-10-04, G9, B11 / #508):
Row 0 of every screen but an **Open Page**, one template: the **Wordmark** with the version,
then the screen and its context (the map: system, active vessel, focus;
a form: its name, e.g. `Settings`), the clock and warp (`PAUSED` while the
clock is stopped), and the way out on the right, in a fixed-width button
zone so the clock sits in the same column on every screen: `[»Burn]
[Menu] [Missions]` on the map, Proximity and the launch view, `[Back]`
(the click twin of `esc`) on everything else. Built by `renderTitleRow`
(`screens/chrome.go`). Clips on the right below the **Design Size**
(ADR 0046 decision 3). The pause menu keeps the flight Title Row.
_Avoid_: Title bar (the pre-B11 name, when each screen drew its own),
header.

**Wordmark** (G9 Q2): `Terminal Space Program`, title case, bold cyan,
followed by the version (`v0.49.0`; `dev` in an unreleased build). The
slug `terminal-space-program` stays the binary and the save directory name.

**Form Box** (G9 Q4): the one box language. Every form screen lives in the
same rounded frame as the map, each section is a titled rounded box (the
title on the first inner row, the focused field's title bold), rules are
gone, and the key legend rides the frame's bottom edge. Built by `formFrame`
/ `formBox` (`screens/chrome.go`).

**Flash Row** (#599, review #555 L1): the one row under a form's key legend
that an **Event Flash** overlays, so a flash never
covers the legend. One mechanism for every form: `App.formScreen` renders the
form one row shorter and leaves the last screen row blank; the maneuver
planner, which draws its own legend row, ends its own render with that blank
row (`formTitled`). A new form screen goes through `formScreen` and gets the
row for free; guard `TestFormLegendSurvivesFlash`. Only Event Flashes reach
it today: the confirm prompts (quickload, End Flight, transpose, deploy) are
armed on the orbit screen, not on a form.

**Back rule** (G9 Q3): `esc` and `[Back]` (where there is one) go to the screen that opened you.
A screen opened from the pause menu (Saves, Settings, New vessel, Missions,
Multiplayer, Help, VAB) returns to the menu, and one opened from the **Start
menu** returns there; one opened by a key (Missions, Spawn, Body info,
Session, the planner) returns to the map; a second `esc` from the pause menu
flies. Loading a save lands on the map.

**Start menu** (ADR 0082): the open page a solo game opens on when the command
line asks for nothing. No flight has begun while it, or a screen opened from
it, is up: the World does not tick and nothing autosaves, so Continue (the
newest autosave that loads) can't be overwritten. The pause menu's **Main
menu** row autosaves and returns here, and Continue then returns to that
flight. SSH guests never see it.

**Pause card** (G9 Q6): the pause menu, a 40x16 card centred over the
dimmed map. Opening it stops the clock (`Clock.Paused`, per client) and the
flight bar reads `PAUSED`; closing it hands the clock back as it was.

**Orientation Cue** (G9 Q7): the two rows above `view:` on the map and in
the maneuver planner: `N` plus a direction (`↑` up the screen, `⊙` toward
you, `⊗` away) and `plane` and the angle the ring looks open (`◠ 67° open`; 0° `─` a flat line,
90° `○` a full circle), so six
near-identical projections can be told apart.

**Readout Contract** (grilled 2026-09-09, ADR 0049; extended by ADR
0051):
The one way every number on a flight surface reads, so no two panels
disagree on the arithmetic. Four rules. Durations are two adjacent
units (`45s`, `2m07s`, `4h43m`, `3d05h`), signed the launch way: `T-`
until an event, `T+` since it; only `period:` keeps seconds, only the
mission stopwatch is a clock. Distances, altitudes and masses climb an
SI ladder at four significant figures (`m`, `km`, `Mm`, `Gm`, then
`AU`; `kg` then `t`; thrust in `kN`), the rung always printed. Off the
ladder, four significant figures and at most two decimals (`5519 m/s`,
`0.12 m/s`, `28.60°`), steering angles integer (`090°`). Labels are one
short word; a sub-surface periapsis keeps its signed depth and turns
the row Warning. `Δv:` reads stage / vehicle. The F1 READOUT GLOSSARY
(`help.go`) grew from 9 lines to 17 under ADR 0051: `fpa`, `Q`, `TCA`,
`TWR`, `Ap`/`Pe`, `Δv`/`Δincl`, `T-`/`T+`, `incl (min N°)`, `depart`
from ADR 0049/0050, plus the **Trend arrow** and **Plan arrow** (one
shared line), `⚠` on a node, `plan`, `dir`, `speed`, `(max N)`, and
`● ORBIT READY [p c]` from ADR 0051, then to 19 under #478: `dir`
retired in favour of `pro`/`retro` (the tag that replaced its own
`dir:` cell on `incl:`), plus two new lines, `(ORBIT/SURF/TGT)` (one
frame spelling everywhere it's named) and `rcs` (finally given the line
ADR 0049 always meant it to have). Four further bare codes still
survive with no glossary line of their own: `CA:`, `e:`, `τ`, the
AN/DN angle.
_Avoid_: Units setting (there is none; the contract is not a
preference), `alt` suffix, `budget`, raw seconds, decimal hours,
thousands separators, variable-name labels (`v_vert`, `t_to_apo`),
`|v_rel|`, `sas`.

**Trend arrow** (ADR 0051 decision 10, re-grill Q3):
`↑` on the Ap cell while apoapsis climbs, `↓` while it falls, nothing
while it's steady. A Readout Contract symbol.
_Avoid_: the words climbing/steady/falling on the instrument, `→` for
steady (that glyph means something else, below).

**Plan arrow** (ADR 0051 decision 10, re-grill Q3):
`→` between a current value and a planned or resulting one, wherever it
appears: NAVIGATION's Ap/Pe/incl/period cells while a burn is planned
(`Ap: 500.0 km → 729.6 km`), FRAME TRANSITION's `Earth → Moon`, the
title's `warp 4x→2x`, inside the label `Δv→circ:`. One glyph, one
meaning, "becomes," everywhere it sits; it does not mean "steady" (the
**Trend arrow** owns that, with no glyph at all) after an early draft
collided the two on the same Ap cell.
_Avoid_: PROJECTED ORBIT box (retired, below), preview row, `⇒`.

**Plan row** (ADR 0051 decision 15, re-grill Q1):
NAVIGATION's permanent tenth row, `plan:`, reading `—` until a burn is
planted and then the world the planned numbers are measured from, plus
the node angles: `plan: Moon encounter  AN 355.0°  DN 175.0°`, or
`Earth orbit` / `Earth escape` / `equatorial` where there's no
encounter, no node angles, or an equatorial result respectively.
Always drawn (a permanent row, not one that appears when a burn is
planted) so that NAVIGATION's other nine rows never move when a plan
is added or cleared.
_Avoid_: node-angle row, AN/DN row, primary row.

**Title badge** (ADR 0051):
A short state word on an Instrument Box's title instead of a row:
`● BURN` (ENGINE), `DOCK READY` (TARGET), `● ORBIT READY [p c]` and a
world's name (NAVIGATION on the map), a landed site
(`landed 28.61°, -80.60°`) or a descent alarm (`⚠ TIGHT`,
`⚠ NO STOP`), all on NAVIGATION's title, mutually exclusive by phase.
_Avoid_: header flag, suffix (that's a cell's own parenthetical).

**Braking start** (ADR 0051 decision 12, re-grill Q2):
The latest safe moment to light the engine on a descent, read on
ENGINE's `node:` row (`▸ braking burn at 406 m  T-57s`) while one
exists. Outranks a queued node on that same row; outranked by a live
burn. Retired: the alarm words (`TIGHT`, `CAN'T STOP (...)`) moved off
the NAVIGATION `stop:` cell onto its title, in a **Title badge**,
shortened to `⚠ TIGHT` / `⚠ NO STOP` where the full form wouldn't fit.
A fuel-limited stop names the stage it judges: `⚠ NO STOP · S-IC dry,
S-II aboard`; ENGINE's throttle row reads `✕ DRY` while the lit stage is
dry and `space` relights the next one.
_Avoid_: burn at (the retired row label), stop margin.

**Launch strip**:
The LAUNCH view's one-row `T+ … downrange: … Q: … (max …)` line under
the picture, carrying `● ORBIT READY [p c]` at the end while the cue
applies (ADR 0051 decision 3). It dropped its own `vert:` reading
(NAVIGATION's is the only one, so the two views can't disagree the way
the old strip and the old ORBIT chip once did). Distinct from the
map's **Hint Strip**, which stays fixed and unrelated.
_Avoid_: HUD strip, status line.

**Settings screen**:
The menu-reached page of player preferences, in sections (ADR 0082):
Display, Chips, Gameplay, Saves, Keyboard. Chips holds each toggleable
Notice's or **Instrument Box**'s default visibility. A box switched off leaves its slot blank
at its declared maximum height (**Slot**) rather than closing the
stack up. Retired (ADR 0051): the per-chip ids for VESSEL, the old
Launch/Descent/Attitude/Projected-Orbit chips are gone, replaced by one
id per Instrument Box; `ChipNodes` is kept only for click-to-open
routing, no longer a player-facing toggle. Persisted to a global
`settings.json` under `$XDG_CONFIG_HOME`, separate from the **Theme**,
and independent of any save game.
_Avoid_: Options, preferences pane, config menu.

### Engineering vocabulary

Terms below are dev/agent-facing — they don't appear in player UI but are
load-bearing in code reviews, ADRs, and bug discussions.

**Reference Frame**:
The orthonormal basis that an orbit's Keplerian elements (i, Ω, ω) are
interpreted relative to. The codebase has two: the Ecliptic Frame for
heliocentric orbits and the Body-Equatorial Frame for body-bound orbits.
**Rule:** body-bound orbits use the Primary's equatorial frame;
heliocentric orbits use the ecliptic frame; never mix them.
`internal/orbital/frame.go` is the boundary — every conversion lives
there. The Maneuver Node predictor frame-rebases per node so a
post-burn orbit reads in the correct frame for its post-burn Primary.
_Avoid_: Coordinate system (broader concept). Note: "Basis" is a
distinct rendering-layer concept — the `widgets.Canvas` projection
pair — see Flagged ambiguities.

**Ecliptic Frame**:
The world inertial frame (`IdentityFrame`): Ex=+X, Ey=+Y, Ez=+Z. The
ecliptic plane coincides with world XY by construction, so heliocentric
orbits express their elements directly without rotation.
_Avoid_: World frame (the renderer's "world space" is the same basis
but a different concept — positions, not orbital elements), Inertial
frame (true but ambiguous — Body-Equatorial is also inertial).

**Body-Equatorial Frame**:
A Reference Frame whose Z-axis is a Body's spin axis (constructed from
its `AxialTilt` and `AxialAzimuth`). Used for orbits bound to that
Body — a 0° inclination orbit lies in the Body's equator, matching how
operational mission planners express elements. Collapses to the
Ecliptic Frame for zero-tilt Bodies.
_Avoid_: Body frame (ambiguous with rotating body-fixed frames used by
surface code), Equatorial frame (ambiguous about which body).

**Propagation Mode**:
The integrator the simulator runs on a Vessel for a given Tick. Three
modes, selected per-Vessel per-Tick:

- *Verlet* — symplectic, used for free flight (coast). Conserves energy
  over long arcs; the default for any Vessel not burning and not warp-
  locked.
- *RK4* — used during an active Burn, with rocket-equation mass loss
  applied each substep. Switched in by the Burn lifecycle.
- *Kepler Step* — analytic propagation used when warp is high enough
  that step-by-step Verlet would alias. Caller (`canKeplerStep`)
  checks SOI distance and burn state before switching; SOI crossings
  are caller's responsibility.

The mode switch is automatic — no glossary term for "switching modes"
because the choice is a derived consequence of (burn? warp? SOI margin?),
not a player or planner decision.
_Avoid_: Integrator (often correct, but ambiguous — every mode is an
integrator), Stepper.

### Persistence & saves

**Save** (v0.26 / ADR 0033):
A persisted snapshot of the game **World** — a versioned JSON envelope
(header **Meta** + `Payload`) written as one file in the **Saves
directory**. Replaces the pre-v0.26 single fixed `save.json` slot.
_Avoid_: Slot (there is no longer a fixed number of them), Save file
(correct but overloaded — the envelope, not the directory).

**Saves directory** (v0.26 / ADR 0033):
The app-managed folder holding every **Save**,
`$XDG_STATE_HOME/terminal-space-program/saves/`. The directory *is* the
source of truth — the browser lists it by parsing each envelope's **Meta**
header, with no sidecar index to fall out of sync.
_Avoid_: Save dir (fine informally), Slot folder.

**Named save** (v0.26 / ADR 0033):
A **Save** with a player-chosen **Save name**, created via **Save-As** and
never overwritten except by explicit player action on that exact row. The
deliberate lane, as opposed to the managed **Quicksave** / **Autosave**
lanes.
_Avoid_: Manual save (rejected — naming is the distinguishing feature, and
"Named" reads cleanly against Quicksave/Autosave), Profile, Campaign (the
game has no campaign layer — Saves are flat and independent).

**Save name** (v0.26 / ADR 0033):
The human-readable display label stored in a **Save**'s envelope **Meta**.
**Not** unique (two Saves may share a name, told apart by saved-at
timestamp) and **not** the on-disk filename (filenames are opaque; rename is
a pure Meta rewrite). Defaults on Save-As to *active vessel + in-game day*.
_Avoid_: Slug, Filename, Title.

**Quicksave** (v0.26 / ADR 0033):
The single reserved **Save** written by **F5** and loaded instantly by
**F9**; ephemeral, always overwritten in place, never a **Named save**.
_Avoid_: Snapshot, F5 save.

**Autosave** (v0.26 / ADR 0033):
A reserved *rotating* **Save** lane (a ring of 3: `autosave-1/2/3`, oldest
overwritten) written on a real-time interval + on quit. Event-driven
autosave (SOI entry, staging, landing) is a deferred follow-on.
_Avoid_: Backup, Checkpoint (reserved for a possible future event-driven
lane).

## Example dialogue

A walkthrough of how the vocabulary interacts in a typical planning
conversation, between a player (P) and a dev (D):

> **P:** I planted a Node to circularize at the Mun, but the Projected
> Orbit is way off — it shows me escaping back to Kerbol.
>
> **D:** What's your Trigger Event?
>
> **P:** Next Apo.
>
> **D:** And what's the Node's PrimaryID — Kerbin or Mun?
>
> **P:** Kerbin, I planted it before SOI entry.
>
> **D:** That's the bug. You're inside Mun's Sphere of Influence now, so
> the integrator is propagating in Mun's Body-Equatorial Frame, but the
> Node still thinks its Δv vector is in Kerbin's frame. The Burn fires
> rotated by Kerbin's tilt relative to Mun's spin axis. Replant the Node
> from inside Mun's SOI and the Projected Orbit will line up.
>
> **P:** Why doesn't it auto-rebase?
>
> **D:** The Predictor does — that's why the Projected Orbit redraws
> correctly across SOI transitions. But the Maneuver Node's stored Δv
> vector is fixed at plant time, in the Reference Frame of its
> PrimaryID. Rebasing the *stored* vector is destructive; the player
> might have wanted the original Kerbin-frame intent.
>
> **P:** OK. While I have you — my Vessel won't stage. I press space
> and nothing happens.
>
> **D:** How many Stages?
>
> **P:** Just the one.
>
> **D:** Single-stage Vessels can't be staged — `StageActive` no-ops
> rather than jettisoning your core. That's by design.
>
> **P:** Right. And the Burn is at >10× Warp; can I bump it higher?
>
> **D:** No. Selected Warp goes higher but Effective Warp clamps to 10×
> for the duration of any Finite Burn. The HUD shows Effective.
>
> **P:** And after the Burn, my Mission status — does it auto-complete
> when I hit the right orbit?
>
> **D:** Each Tick the Objectives in your active Mission evaluate in order
> against your Active Vessel's state in its Primary's frame — yours is a
> one-Objective Mission (the Objective's Kind is OrbitInsertion). When the
> Objective passes, its Status flips Passed and sticks, and the Mission
> rolls up to Passed. Only the Active Vessel counts.

## Flagged ambiguities

**"Node"** is overloaded in aerospace and in this codebase:

- **Maneuver Node** — the planted plan (`spacecraft.ManeuverNode`).
- **Ascending Node / Descending Node** — the orbital-geometry concept
  (`orbital/events.go`).

**Resolution:** bare "Node" in prose means **Maneuver Node** (frequency-weighted
default — players plant maneuver nodes constantly; orbital nodes come up only
in inclination contexts). For the orbital concept, always qualify: "Ascending
Node" or "Descending Node". The planner-internal `TransferNode` struct stays
out of prose entirely — call it a "planner-layer plan" if it must be named.

**"Short"** is overloaded in Lambert transfer math:

- **Short Way / Long Way** — a *single-rev* (N=0) geometric distinction:
  does the transfer arc sweep less or more than 180° around the Primary.
  The solver picks based on position geometry; not a player choice.
- **Short Branch / Long Branch** — a *multi-rev* (N≥1) solver-root
  distinction: which of two TOF roots flanking the minimum-energy
  critical-z to converge on. The v0.10.5 porkchop UI exposes this as
  a picker.

**Resolution:** never use bare "short" in transfer-planning prose. Always
qualify as "short way" (single-rev geometry) or "short branch" (multi-rev
root). Same for "long". When in doubt, consider whether N=0 or N≥1: if
N=0 it's way; if N≥1 it's branch.

**"Landed"** (and the looser "landing", "landed at", "sitting on the
surface") collapses operationally distinct things — keep them apart:

- **Landed** (the runtime state) — the integrator-bypass mode that
  co-rotates the Vessel with the ground (`Spacecraft.Landed = true`).
  Reachable via a **Launchpad** spawn *or* a **Touchdown** (v0.11.4+,
  ADR 0004).
- **Surface Contact** (the physics event) — the clamp that fires when
  an arriving Vessel penetrates the surface. It zeros V, projects R
  back to the radius, and (v0.11.4+) routes to Landed or Crashed via
  the Touchdown predicate. It is the *event* that decides the outcome,
  not a resting state of its own.
- **Touchdown** (the controlled outcome, v0.11.4+) — a Surface Contact
  by a `CanSoftLand` Vessel within velocity + attitude tolerance →
  sets **Landed**.
- **Crash** (the destructive outcome, v0.11.4+) — any other Surface
  Contact → sets **Crashed** (inert wreckage, removed via `[E]`
  end-flight).

**Resolution:** capital-L **Landed** in prose means the runtime
state — the co-rotating integrator-bypass mode. **Surface Contact** is
the integrator event that decides which outcome fires; **Touchdown**
and **Crash** are those two outcomes (v0.12.0 removed the vestigial
third "neither flag" fallback — see the **Surface Contact** glossary
entry). Never say bare "landed" for a Crashed Vessel. When in doubt: a
Landed Vessel co-rotates with the ground; a Crashed Vessel is inert
wreckage.

**"Ballistic Coefficient"** uses two reciprocal conventions across
domains:

- **This codebase**: `BC = C_D · A / m` (units m²/kg). Higher BC =
  draggier. The factor the integrator multiplies in
  `a = −0.5 · ρ · |v_rel|² · BC · v̂_rel`. Per **Stage**; default
  0.01 m²/kg (S-IVB-1).
- **Aerospace literature / KSP / standard textbooks**: `BC = m / (C_D · A)`
  (units kg/m²). Higher BC = less draggy — a heavy bullet has a high BC
  and barely slows.

**Resolution:** a BC quoted from any aerospace source must be **inverted
and unit-converted** (kg/m² → m²/kg, i.e. take the reciprocal) before
being entered as a Stage's `BallisticCoefficient` field. The codebase's
choice is deliberate — it names what the integrator actually multiplies,
not what the literature defines — but the consequence is that "high BC"
in code review means the opposite of "high BC" in an aerospace paper.
Always confirm which convention the speaker is using before discussing
specific values.

**"Component"** is a three-way collision — two runtime senses plus, from
v0.24, a catalog one:

- **Stage** — one element of a Vessel's decoupleable propulsion stack
  (`Stages[i]`). Carries dry mass, fuel, thrust, Isp, ballistic
  coefficient. Indexed bottom-up: `Stages[0]` is the currently-firing
  engine. Player concept: *one fire-and-jettison unit of the rocket*.
- **Docked Component** — one element of a **Composite**'s
  `DockedComponents`. Carries identity-and-shape fields (name, loadout,
  dry mass, capacities, engine numbers) but **not** state, Maneuver
  Nodes, or Burns. Used by **Undocking** to restore the pre-Dock
  Vessels. Player concept: *the original ship I docked in*.
- **Component** (catalog, v0.24 / ADR 0029) — the finest *catalog* noun:
  an engine / tank / command-core / antenna / structure that **composes
  into a Part** via **Aggregation**. It is build-time catalog data, not a
  runtime element of a Vessel at all. Player concept: *a part I bolt onto
  a stage in the VAB*.

The first two are "parts of a Vessel" at different abstraction levels; the
third is catalog data one level *below* a Stage (Components → a composed
**Part** → one **Stage**). A Composite has both runtime senses: its
**Stages** are the concatenated propulsion stack (lead's + partner's,
appended on top), its **Docked Components** are the original Vessel
identities it can decompose back into. Docking does **not** add one Docked
Component per Stage — it adds *one per pre-Dock Vessel*, even if that Vessel
had multiple stages.

**Resolution:** "Stage" is the unambiguous term for the runtime propulsion
unit. Qualify bare "component" as **Docked Component** (a composite element)
or **catalog Component** (a VAB build-part) when ambiguity threatens — they
never appear in the same breath, since one is runtime and the other is
build-time. A diagnostic: if you see `len(c.Stages) == 3 &&
len(c.DockedComponents) == 2`, that's a Composite of two pre-Dock Vessels
whose stage counts sum to 3 (probably 1+2 or 2+1).

**"Encounter"** has two distinct meanings split across domains:

- **Craft-to-craft Encounter** (this codebase) — the geometric event
  of two Vessels coming within close range, characterised by **Closest
  Approach**, **Time of Closest Approach**, and **Relative Velocity at
  Encounter**. The `NextClosestApproach` function and the HUD's TARGET
  block use this meaning.
- **SOI encounter** (aerospace literature, KSP) — a Vessel entering
  another Body's sphere of influence (e.g. "Apollo's lunar encounter").
  The codebase calls these *SOI entry / exit* or *SOI transition*,
  not "encounters" — they happen on the patched-conic boundary, not
  between Vessels.

**Resolution:** in this codebase, bare "encounter" means *craft-to-craft*.
For the patched-conic event, always qualify as "SOI entry" or "SOI
transition". Aerospace-fluent readers should re-orient on first read:
the rendezvous tooling lives under "encounter math," not the SOI
tooling.

**"Basis"** has two distinct meanings split across rendering and
orbital-math layers:

- **Canvas Basis** (this codebase, `widgets.Basis`) — the `(X, Y)`
  pair of world-space unit vectors that the `widgets.Canvas` projects
  world coordinates through to land on canvas pixels. A 2D projection
  primitive on the rendering layer; lives in `internal/tui/widgets/canvas.go`.
- **Reference Frame** (this codebase, `orbital.Frame`; standard aerospace
  usage of "basis") — the orthonormal triad that Keplerian elements
  `(i, Ω, ω)` are interpreted relative to. A 3D coordinate definition on
  the orbital-math layer; lives in `internal/orbital/frame.go`.

**Resolution:** bare "Basis" in code-review prose means the *Canvas Basis*
— the rendering-layer projection primitive. For the orbital-element
interpretation context, use "Reference Frame," "Ecliptic Frame," or
"Body-Equatorial Frame." The two never substitute for each other: a
Canvas Basis is two vectors plus a projection rule; a Reference Frame
is the triad those vectors live in (or, more precisely, the triad
the orbital elements being projected were interpreted in). The
**Perifocal Basis** is the canvas-Basis flavour pulled out of the
perifocal *frame* — same word collision in miniature, and the entry
above names it carefully.

**A Rendezvous Warp's Reprieve bound vs. the Agreement's lifetime** now
disagree, and the disagreement is unresolved:

- **Reprieve** (ADR 0036) bounds a Rendezvous Warp's stay on
  disconnection at *its committed Time of Closest Approach*.
- **Agreement** (ADR 0037 §1) no longer ends at τ — it is demoted into
  the **Terminal Phase** and runs on to dock or explicit cancel. ADR 0037
  states the existing lifetime rules "carry over unchanged," and the
  shipped code does not move the Reprieve bound.

**Not resolved here.** Read literally, an away partner's Reprieve can
lapse at τ while the Agreement that earned it still stands — so the
Terminal Phase is the one stretch of a Commitment that does not hold up
an **Away** Session. That may well be intended (the Terminal Phase is
hands-on flying by construction, and a partner who has gone silent
through it is not coming back to brake), but no ADR says so. Do not
assume either reading in code or prose; ask before relying on it.

"Lap" in game text means one period of the vessel's own orbit (the Frozen
Ellipse's 30 h for Far Side Relay); the rung authors it as `lap_s`, it is
not derived from the live orbit. If a later preset has a different period,
the rung text must say which lap.
