package tui

import (
	"os"
	"strings"
	"testing"
)

// TestControlsDocNamesThrottleTarget (ADR 0058 decision 14 / guard 15.[13]):
// docs/controls.md carries the `c` throttle-target row and the "selected
// throttle" wording on the throttle keys, mirroring F1.
func TestControlsDocNamesThrottleTarget(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| `c` | Throttle target", "selected throttle", "never a lit solid"} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("docs/controls.md lacks %q", want)
		}
	}
}

// TestControlsDocNamesBatchRow (ADR 0059 decision 9): docs/controls.md mirrors
// F1's VESSEL `batch` row word for word and says what `t` does with a batch.
func TestControlsDocNamesBatchRow(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		// ADR 0081: the ascent and the raise key it moved.
		"| `p l` | Ascent (in flight at any height",
		"| `p o` | Orbit altitude, or on a vessel with an ordinary engine",
		"| `batch` | U releases a stack of payloads at once; it is one row in the target menu. About 30 vessels per player keeps the map quick |",
		"a released batch is one row (its nearest member)",
		// ADR 0066 S2: the target menu rows and the quick start.
		"| `t` / `T` | Open the target menu / clear your target. The menu lists VESSELS, SITES on this body, PARTNERS and BODIES",
		"| `/` (target menu) | Find: opens a find line in the title, `TARGET  find: sou▏`.",
		"`.` and `,` still warp while it is open.",
		"| `p` (target menu) | Point: opens `point: ▏`;",
		"| `r` / `d` (target menu) |",
		"| `+` / `-` (target menu) | On a flag you own: `+` adds an LZ (nine at most)",
		"| `←` / `→` (target menu) | On a site with more than one LZ: choose which, `auto` then `LZ-1` up.",
		// ADR 0066 S3: the y card and the flag and wreck markers.
		"| `F3` | **Surface marks** card: show or hide landed vessels (`v`), flags (`f`), wrecks (`w`), ships (`s`), points `⚐` (`o`), partners' marks (`p`) and coverage now (`c`, which cycles now, over a lap, off)",
		"| `▬` | a drone ship, coloured like a flag (`F3` hides them) |",
		"| `⚐` | a point: shipped, or yours from `p` in the target menu (`F3` hides them) |",
		"| `⚑` | a flag: where a vessel touched down",
		"| `i` | Body info screen, opening on the body you are in the SOI of. There `←`/`→` step the body (`h`/`l` too); flight keys do nothing there or on the mission ladder |",
		"| `☠` | a wreck: where a vessel crashed",
		"| `⊗` | impact: where a path meets the ground, on the map and in the surface view; the path stops there |",
		"| `dim / red` | dim ▲ ▼ are your target's; any other dimmed marker is on the path without your burn; a red ⊗ (surface view) is a fall you cannot stop, or can stop but not land from |",
		// ADR 0066 S9: the COVERAGE notice follows the target; the overlay row.
		"| `COVERAGE` | The notice for the site or landed vessel you aimed at, or for the lunar coverage rung",
		"tinted green where the ground is linked this instant (`F7` or `F3` `c` switches it off)",
		"| `F7` | Coverage tint: cycles the green tint on the body your `COVERAGE` notice is about (with no notice up, the body you are at, if relays and no ground station cover it) through now",
		"Press `t` twice to target the Moon",
		"| `eng:` | ENGINE's TWR row, during the landing burn: engines lit of the stage's nine, `3/9` (`1/9` on a one-engine landing) |",
		"| `DRY T-` | ENGINE's badge on a stage with a ship set while no landing works on the climb: time to an empty tank |",
		"`DRY T-` to an empty tank while no landing works",
		"(`DRY T-` instead while no landing works)",
		"| `➤` | your vessel in a cross, blinking your orbit's yellow and pink; other vessels and ghosts dim grey |",
		"| `>` / `<` | Tilt the view up / down in 5° steps: in Follow, the camera's angle above your orbit (35° to start, 0° looks straight down at the ground, 90° straight down on the orbit, below 0° up from under it to -90°); in Tilted, the 3D tilt. Camera only: a missed shift can move the view, never the vessel |",
		"| `F4` | **Chase view**: a camera behind and above your vessel, looking where it is going",
		"`{` `}` swing the camera round the vessel, `>` `<` move it higher and lower, `+` `-` closer and farther",
		"| `RECOVER` drone ship auto | Km by payload and heading: the ship stays under the fall until the cutoff; type a km; side boosters: 250 km |",
		"| `↑` / `↓` | Move (also `k` / `j`, the mouse wheel on the vessel step); `tab` / `shift+tab` too on where it starts |",
		"| `/` | On the vessel step: type to find a vessel by name; `↑` / `↓` walk the matches, `enter` goes on, `esc` clears |",
		"Never parts docked vessels (`U` does): there it does nothing, says nothing, and the box shows no `[space]`; a docked vessel's own stages still drop |",
		"has a second row, `S-IVB only`, that releases the S-IVB by itself",
		"On a stack shared with a friend the same list opens",
		// ADR 0074 part 10: ports as ends, the title count, the picture, the save.
		"The Gateway's HALO has four, named axial 1",
		"keeps every port that is still free",
		"`Gateway-1 +3 docked`",
		"every open port of the target is ringed and named",
		"and a save keeps it (schema 26)",
		"a friend's station is drawn with its side visitors as plain",
		"| `→` / `←` (target menu) | On a vessel with several ports (an arrow `▷`): `→` shows its ports under it, `←` folds them.",
		"`enter` on a port aims there, even if another is closer; `enter` on the vessel aims at the open port nearest your nose.",
		"| `RECOVER` heavy | Falcon Heavy: boosters set to recover, the core holds 60% (auto) until BECO; moving the core throttle ends it |",
	} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("docs/controls.md lacks %q", want)
		}
	}
}

// TestControlsMdHasRecordingWindowRow (ADR 0062 decision 9): docs/controls.md
// carries the Settings Recording window row. New function: no existing
// test pins Settings rows of controls.md by name.
func TestControlsMdHasRecordingWindowRow(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| Settings → **Recording window** | How much of a vessel's Flight Recording is kept: sim-days, default 7; older rows are dropped from the file as it is written |"} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("docs/controls.md lacks %q", want)
		}
	}
}

// ADR 0063 §1: docs/controls.md carries the `A` Inertial row and the
// Port-hold fallback sentence. New function: each controls.md row here is
// pinned by its own test.
func TestControlsDocNamesInertialHold(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| `A` | Hold the nose where it points now (`hold: Inertial (ORBIT)`)", "the arrows then turn the held nose instead of trimming", "a Port hold goes to Inertial with it"} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("docs/controls.md lacks %q", want)
		}
	}
}

// ADR 0063 §4/§8: the `U` row and the Undocking paragraph of docs/controls.md
// say newest seam, 0.05 m/s and the 5 m re-arm, and no longer 0.15 m/s / 100 m.
func TestControlsDocUndockRowsAreCurrent(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| `U` | Undock a docked vessel: a list opens (also with only two joined)", "0.05 m/s relative, shared by mass", "opening\n  at 0.05 m/s. The pair cannot re-dock until it clears 5 m"} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("docs/controls.md lacks %q", want)
		}
	}
	for _, stale := range []string{"0.15 m/s", "clears 100 m"} {
		if strings.Contains(string(doc), stale) {
			t.Errorf("docs/controls.md still says %q", stale)
		}
	}
}

// TestControlsDocNamesApsisWarpButton: docs/controls.md mirrors F1's
// MOUSE row for the » after NAVIGATION's Ap / Pe.
func TestControlsDocNamesApsisWarpButton(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"| `»` after `Ap` / `Pe` (NAVIGATION) | Warp to 30 s before that apsis",
		"| `:` | Warp to 30 s before the nearer apsis",
		"On an open chute `space` cuts it, for good",
		"| `alt+v` | Reset the camera to the whole system",
		"| ground | Coasting into the ground (engine off, periapsis below the surface), warp glides down",
	} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("docs/controls.md lacks %q", want)
		}
	}
}

// TestControlsDocNamesBrakeCueWarp (fix I): the G row says it warps to the
// brake cue on a descent. New function: no existing controls.md pin covers G.
func TestControlsDocNamesBrakeCueWarp(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := "warps to 30 s before the brake cue"; !strings.Contains(string(doc), want) {
		t.Errorf("docs/controls.md lacks %q", want)
	}
}

// TestControlsDocNamesLookRow (ADR 0072 decision 2): the F8 row names all three
// looks, says the look is the player's own, and what boxes on screen mean.
// A new controls.md row gets its own pin (repo convention), scoped to the row.
func TestControlsDocNamesLookRow(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	row := ""
	for _, ln := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(ln, "| `F8` |") {
			row = ln
		}
	}
	for _, want := range []string{"| `F8` | Look:", "solid coarse", "solid fine", "Your own", "hulls", "navball", "press `F8` again", "Cascadia Mono"} {
		if !strings.Contains(row, want) {
			t.Errorf("docs/controls.md F8 row lacks %q", want)
		}
	}
}

// TestControlsDocNamesGroundRow (ADR 0080 decision 9): the F6 row names the
// four steps, that the pattern is not one, and that the choice is the
// player's own. A new controls.md row gets its own pin, scoped to the row.
func TestControlsDocNamesGroundRow(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	row := ""
	for _, ln := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(ln, "| `F6` |") {
			row = ln
		}
	}
	for _, want := range []string{"| `F6` | Ground:", "clouds and relief", "relief only", "clouds only", "neither", "pattern", "always shows", "Your own"} {
		if !strings.Contains(row, want) {
			t.Errorf("docs/controls.md F6 row lacks %q", want)
		}
	}
}

// TestControlsDocNamesCircularizeCard (#1167): docs/controls.md mirrors F1's C
// row and carries the CIRCULARIZE card section.
func TestControlsDocNamesCircularizeCard(t *testing.T) {
	doc, err := os.ReadFile("../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[CIRCULARIZE card](#circularize-p-c)", "### Circularize (`p c`)", "high point  none (escape path)", "ends when the orbit is round", "`p c` again replaces"} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("docs/controls.md lacks %q", want)
		}
	}
}
