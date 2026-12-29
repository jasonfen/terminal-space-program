package screens

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// helpRow returns the description the overlay prints for a key token,
// searching the authored sections rather than the rendered frame so the
// assertion doesn't depend on scroll position.
func helpRow(t *testing.T, token string) (section, desc string) {
	t.Helper()
	for _, s := range helpSections {
		for _, r := range s.rows() {
			if r[0] == token {
				return s.header, r[1]
			}
		}
	}
	t.Fatalf("no help row for token %q", token)
	return "", ""
}

// helpPhrase is one wording pin on an authored F1 row. section is a header
// prefix ("" = first row with the token anywhere, as helpRow does); token is
// the key cell. has is case-sensitive, hasFold is case-insensitive, anyFold
// needs at least one, not must be absent. before/after assert reading order
// within the row. absent flips the row: it must not exist. exists lists
// further key cells that must be present in the same section.
type helpPhrase struct {
	name, section, token       string
	sectionHasFold             string
	has, hasFold, anyFold, not []string
	group                      string   // heading the row sits under
	doc                        []string // detail that left F1 (#1225), pinned in docs/controls.md
	before, after              string
	absent                     bool
	exists                     []string
}

func helpPhraseRows() []helpPhrase {
	var views []string
	for _, m := range sim.ProjectionViewModes {
		views = append(views, m.Label())
	}
	return []helpPhrase{
		{name: "slash finds across help", section: "GENERAL", token: "/ (in help)", has: []string{"every help page", "enter opens", "esc"}, doc: []string{"| `/` (in `F1`) |"}},
		// #423: q quits only inside the pause menu; on the flight screen it is radial+.
		{name: "no bare q in GENERAL", section: "GENERAL", token: "q", absent: true},
		{name: "q is menu-scoped quit", token: "q", sectionHasFold: "menu", has: []string{"quit"}},
		// #423 / ADR 0052: left leans back from the heading, right toward it, in key order.
		{name: "pitch trim both directions", token: "← / →", before: "back from", after: "toward your heading"},
		{name: "heading trim both directions", section: "MANUAL FLIGHT", token: "↑ / ↓", before: "left", after: "right"},
		{name: "nav mode skip rule", section: "MANUAL FLIGHT", token: "tab", hasFold: []string{"skip"}},
		{name: "body info steps on arrows", section: "NAVIGATION", token: "i", has: []string{"SOI", "← / → step"}, doc: []string{"opening on the body you are in the SOI of", "flight keys do nothing there or on the mission ladder"}},
		{name: "U releases a batch in a fan, refused near the velocity", section: "VESSEL", token: "U (batch)", has: []string{"fan"}, doc: []string{"within 10° of the velocity line", "hold radial (q) first"}},
		// ADR 0059 decision 9: a released batch is one stop for [t]; the map stays quick to about 30 vessels per player.
		{name: "batch is one row in the target menu, about 30 vessels", section: "VESSEL", token: "batch", has: []string{"one row in the target menu"}, doc: []string{"About 30 vessels per player"}},
		// ADR 0066 decision 2: t opens the target menu; t again takes the row; r and d act on your own site.
		{name: "plus and minus add and drop an LZ in the target menu", section: "NAVIGATION", token: "+ / - (target menu)", has: []string{"add an LZ", "nine at most", "take the last one away unless in use"}, doc: []string{"`+` adds an LZ", "takes the last one away unless a vessel stands on it or is flying to it"}},
		{name: "arrows choose an LZ in the target menu", section: "NAVIGATION", token: "← / → (target menu)", has: []string{"more than one LZ"}, doc: []string{"`p n`, `p b` and `enter` use it; a taken LZ can be chosen"}},
		{name: "t opens the target menu", section: "NAVIGATION", token: "t / T", has: []string{"target menu", "sites here", "t again takes the row", "T clears"}},
		// ADR 0066 decision 6: y filters the map's surface marks; the t menu keeps them all.
		{name: "F3 filters surface marks", section: "CAMERA AND VIEW", token: "F3", has: []string{"landed v", "flags f", "wrecks w", "ships s", "points o", "partners p", "coverage c"}, doc: []string{"which cycles now, over a lap, off", "the `t` menu still lists every site"}},
		// ADR 0071: the landing burn's engine count and the tank's clock while no landing works.
		{name: "eng: engines lit of nine", section: "READOUT GLOSSARY", token: "eng:", has: []string{"landing burn", "of the stage's nine", "3/9", "1/9"}},
		{name: "DRY T- is the tank's clock", section: "READOUT GLOSSARY", token: "DRY T-", has: []string{"ship set", "no landing works", "empty tank"}},
		{name: "boosters and MECO rows name DRY T-", section: "READOUT GLOSSARY", token: "MECO / BECO", has: []string{"landing reserve"}, doc: []string{"`DRY T-` instead while no landing works"}},
		// #1020: other vessels draw dim grey (ADR 0041 d1).
		{name: "➤ marker says other vessels dim", section: "MAP MARKERS", token: "➤", has: []string{"other vessels and ghosts dim grey"}},
		{name: "flag and wreck markers", section: "MAP MARKERS", token: "⚑", has: []string{"where a vessel touched down", "[F3] hides"}},
		// ADR 0078 decision 3: the path stops at the ground in a ⊗ on the map; red narrows to the surface view.
		{name: "impact marker is on the map and ends the path", section: "MAP MARKERS", token: "⊗", has: []string{"on the map", "path stops there"}, not: []string{"(surface view)"}},
		{name: "red marker narrowed to the stop burn", section: "MAP MARKERS", token: "dim / red", has: []string{"your target's", "without your burn", "red ⊗", "surface view", "can't stop or land"}, not: []string{"below the surface"}},
		{name: "landing stop marker", section: "MAP MARKERS", token: "⊙", has: []string{"landing view", "powered stop ends"}},
		{name: "o opens the landing view on ground", section: "CAMERA AND VIEW", token: "G (ground target)", has: []string{"targeted", "landing view", "⊙", "LANDING chip"}},
		{name: "glossary names the landing rates", section: "READOUT GLOSSARY", token: "alt rate:", group: "LANDING", has: []string{"- falling"}},
		{name: "glossary names the ground speeds", section: "READOUT GLOSSARY", token: "lat vel:", group: "LANDING", has: []string{"R or L"}},
		{name: "glossary names aim", section: "READOUT GLOSSARY", token: "aim:", group: "LANDING", has: []string{"+ long", "− short"}},
		{name: "point marker", section: "MAP MARKERS", token: "⚐", has: []string{"a point", "shipped, or yours", "[F3] hides"}},
		{name: "ship marker", section: "MAP MARKERS", token: "▬", has: []string{"drone ship", "coloured like a flag", "[F3] hides"}},
		{name: "wreck marker", section: "MAP MARKERS", token: "☠", has: []string{"where a vessel crashed", "dim"}},
		{name: "r and d act on your own site in the menu", section: "NAVIGATION", token: "r / d (target menu)", has: []string{"rename", "delete", "you own"}},
		{name: "p makes a point in the target menu", section: "NAVIGATION", token: "p (target menu)", has: []string{"latitude then longitude"}, doc: []string{"north and east positive", "`south pole`, `north pole` and `Von Kármán`"}},
		{name: "slash finds in the target menu", section: "NAVIGATION", token: "/ (target menu)", has: []string{"find", "narrow", "esc clears"}},
		// ADR 0081: L flies the ascent.
		{name: "L flies the ascent", section: "VESSEL", token: "p l", has: []string{"ascent", "asks first", "stop"}},
		{name: "the ascent hands back", section: "VESSEL", token: "↑ / ↓ (in ascent)", has: []string{"flies pitch", "← / → do nothing", "or [b] takes over"}},
		// ADR 0059 decision 12: L orders an orbit altitude; a raise neither caps warp nor is chased by G.
		{name: "alt+l orders an orbit altitude, asks, again stops", section: "VESSEL", token: "p o", has: []string{"altitude", "any warp", "asks first", "stop"}},
		// ADR 0059 decision 5: on a released batch L spreads it; again on the carrier stops the spread.
		{name: "alt+l on a released batch spreads it", section: "VESSEL", token: "p o (batch)", has: []string{"released electric batch", "spread them evenly", "stop the spread"}},
		// #1169: on an ordinary engine L opens the comsat spacing list.
		{name: "alt+l on an ordinary engine spaces comsats", section: "VESSEL", token: "p o", has: []string{"ordinary engine", "COMSAT SPACING"}},
		{name: "comsat spacing enter plants both burns", section: "COMSAT SPACING", token: "enter", has: []string{"both burns", "period", "[Y] releases"}},
		{name: "a raise never caps warp", section: "TIME AND WARP", token: "warp caps", has: []string{"a raise never caps"}},
		{name: "G chases burns, not a raise", section: "TIME AND WARP", token: ";", has: []string{"not a raise"}},
		{name: "G warps to the brake cue", token: ";", section: "TIME AND WARP", has: []string{"brake cue", "brake at"}},
		{name: "glossary names raise / lower", section: "READOUT GLOSSARY", token: "raise / lower", has: []string{"node row", "T-", "RAISE"}},
		{name: "glossary names COVERAGE", section: "READOUT GLOSSARY", token: "COVERAGE", has: []string{"tinted green"}},
		{name: "glossary names covered", section: "READOUT GLOSSARY", token: "covered", group: "COVERAGE", has: []string{"relays"}},
		{name: "glossary names the gaps", section: "READOUT GLOSSARY", token: "gap in / gap now", group: "COVERAGE", has: []string{"no gap this lap"}},
		{name: "glossary boosters / core names the PROPELLANT row", section: "READOUT GLOSSARY", token: "boosters / core", group: "PROPELLANT", has: []string{"fuel row"}, doc: []string{"PROPELLANT's fuel row"}},
		{name: "glossary names MECO / BECO", section: "READOUT GLOSSARY", token: "MECO / BECO", has: []string{"landing reserve", "core", "side boosters"}, doc: []string{"recovery place", "`T-` counts to the cutoff", "`space` still drops it", "Recovery none burns to dry"}},
		{name: "spawn form / finds a vessel", section: "NEW VESSEL (opens with n)", token: "/", group: "VESSEL SELECTION", has: []string{"type to find a vessel by name", "enter goes on, esc clears"}},
		{name: "spawn form arrows walk the vessel list", section: "NEW VESSEL (opens with n)", token: "↑ / ↓", has: []string{"move (also k / j", "the mouse wheel on step 1", "tab / shift+tab"}},
		{name: "> < raise the follow camera", token: "> / <", has: []string{"follow from 35°", "chase from 14°", "camera only"}, doc: []string{"35° to start", "90° straight down on the orbit, below 0° up from under it to -90°", "in Tilted, the 3D tilt", "starts 14° above your vessel"}},
		{name: "spawn form names the recover row", section: "NEW VESSEL (opens with n)", token: "RECOVER", has: []string{"flies home", "LZ (if in range), drone ship or none", "a row for each stage that can land"}},
		{name: "spawn form names the ship distance", section: "NEW VESSEL (opens with n)", token: "RECOVER drone ship", has: []string{"km downrange", "launch heading", "landing reserve"}},
		{name: "spawn form names ship auto", section: "NEW VESSEL (opens with n)", token: "RECOVER ship auto", has: []string{"by payload and heading", "until the cutoff", "type a km", "side boosters: 250 km"}},
		{name: "spawn form names the Falcon Heavy core throttle", section: "NEW VESSEL (opens with n)", token: "RECOVER heavy", has: []string{"Falcon Heavy", "boosters set to recover", "60% (auto)", "until BECO", "ends it"}},
		{name: "keys by hand, left", section: "GENERAL", token: "left hand", has: []string{"[tab] nav mode", "holds"}, doc: []string{"## Keyboard by hand", "`p` plan menu"}},
		{name: "keys by hand, right", section: "GENERAL", token: "right hand", has: []string{"[p] plan menu", "time"}},
		{name: "N ends a crashed flight", token: "N", anyFold: []string{"end flight", "crashed"}},
		// ADR 0051: F2 hides all eight boxes and the navball.
		{name: "F2 declutter", token: "F2", has: []string{"instrument boxes", "navball", "Centerline scope", "OVERHEAD inset", "ENGINE", "PROPELLANT"}, not: []string{"core column", "chips"}},
		// ADR 0072 slice 1: F8 flips the map's look.
		{name: "F8 look", token: "F8", has: []string{"dots", "solid coarse", "solid fine", "two colours a cell", "hulls", "navball", "your own"}},
		{name: "F7 coverage tint", token: "F7", has: []string{"COVERAGE", "else yours if only relays cover it", "now", "over a lap", "off", "[F3] c", "saved"}},
		{name: "F8 boxes", token: "F8 (boxes)", has: []string{"press F8 again", "Cascadia Mono", "Iosevka", "JuliaMono"}},
		// ADR 0067 S4b: the landing view's inset and the chip's twr: row.
		{name: "glossary names twr", section: "READOUT GLOSSARY", token: "twr:", group: "LANDING", has: []string{"1.00 hovers"}},
		{name: "OVERHEAD marks", section: "READOUT GLOSSARY", token: "➤ ⊙ ⚑", group: "OVERHEAD", has: []string{"nose lean", "engine on or off"}},
		{name: "OVERHEAD scales", section: "READOUT GLOSSARY", token: "scale bars", group: "OVERHEAD", has: []string{"cross scale"}},
		{name: "glossary names OVERHEAD", section: "READOUT GLOSSARY", token: "OVERHEAD", has: []string{"landing view"}},
		{name: "V draws the targeted flag", token: "V", has: []string{"targeted flag"}},
		{name: "K re-solves the planner", section: "RENDEZVOUS PLANNER", token: "k", has: []string{"re-solve"}},
		{name: "{ } turn follow and tilted", token: "{ / }", has: []string{"5° steps", "follow and tilted views", "each keeps its own angle"}},
		{name: "v names the screen's views", token: "v", has: []string{"cycle view (" + strings.Join(views, " / ") + ")"}, doc: []string{"35° above it", "straight down once landed", "your orbit runs left to right at the same angle all the way round", "the camera rides round the body with you, so the ground streams beneath you", "a loaded game opens in the view it was saved in, and a brand-new game on the Right view"}},
		// ADR 0058 decision 14: c is a throttle row on MANUAL FLIGHT; C is documented under MANEUVER PLANNING.
		{name: "c throttle target", section: "MANUAL FLIGHT", token: "c", has: []string{"throttle target", "all / core / boosters", "one throttle"}},
		{name: "no C on MANUAL FLIGHT", section: "MANUAL FLIGHT", token: "C", absent: true},
		{name: "MANEUVER PLANNING C", section: "MANEUVER PLANNING", token: "p c", has: []string{"circularize", "high point", "low point"}, doc: []string{"at the next high point at once", "[CIRCULARIZE card]", "already round", "ends when the orbit is round"}},
		{name: "MANEUVER PLANNING c", section: "MANEUVER PLANNING", token: "c", has: []string{"throttle target"}},
		{name: "MANEUVER PLANNING N", section: "MANEUVER PLANNING", token: "p n", has: []string{"deorbit", "90%"}},
		{name: "MANEUVER PLANNING B", section: "MANEUVER PLANNING", token: "p b", has: []string{"deorbit burn only", "nothing engaged", "hold"}},
		{name: "z/x selected throttle", section: "MANUAL FLIGHT", token: "z / x", has: []string{"selected throttle"}},
		{name: "Z/X selected throttle", section: "MANUAL FLIGHT", token: "Z / X", has: []string{"selected throttle"}},
		{name: "alt+z/x selected throttle", section: "MANUAL FLIGHT", token: "alt+z / alt+x", has: []string{"selected throttle"}},
		{name: "b cuts liquid engines", section: "MANUAL FLIGHT", token: "b", has: []string{"liquid"}},
		// GK Q6 (#589): F1 says what Enter does on every screen that uses it.
		{name: "enter GENERAL", section: "GENERAL", exists: []string{"enter (any screen)"}},
		{name: "enter SPAWN", section: "NEW VESSEL (opens with n)", exists: []string{"enter", "enter (box open)", "esc (box open)"}},
		{name: "enter VAB", section: "VEHICLE ASSEMBLY (VAB)", exists: []string{"enter", "enter (name box)", "enter (Δv box)", "enter (design list)", "x (design list)"}},
		{name: "enter SAVES", section: "SAVES (menu → Save your game / Load a game)", exists: []string{"enter", "enter (name box)"}},
		{name: "enter MULTIPLAYER", section: "MULTIPLAYER (opens with O)", exists: []string{"enter", "enter (invite box)"}},
		{name: "enter PAUSE MENU", section: "PAUSE MENU (esc from the map)", exists: []string{"↑ / ↓ (Settings)", "← / → (Settings)", "Keyboard section"}},
		{name: "enter MANEUVER PLANNING", section: "MANEUVER PLANNING", exists: []string{"enter"}},
		{name: "enter NAVIGATION", section: "NAVIGATION", exists: []string{"enter"}},
		{name: "enter RENDEZVOUS PLANNER", section: "RENDEZVOUS PLANNER (map chip, opens with p k)", exists: []string{"enter"}},
		// DOCKING quotes the sim's own constants, not copies: a retuned gate goes red here.
		{name: "docking gate", section: "DOCKING", token: "the gate", has: []string{
			fmt.Sprintf("%.1f m", sim.DockPortRangeM), fmt.Sprintf("%.1f m/s", sim.DockingVMS), fmt.Sprintf("%.0f°", sim.DockAlignDeg)}, doc: []string{"gap times the orbit rate"}},
		{name: "docking magnet", section: "DOCKING", token: "magnet", has: []string{"a 5 s pull"}},
		{name: "docking U spring", section: "DOCKING", token: "U", has: []string{fmt.Sprintf("%.2f m/s", sim.UndockSpringMS)}},
		{name: "docking bump", section: "DOCKING", token: "bump", has: []string{fmt.Sprintf("re-approach under %g m/s", sim.DockingVMS)}},
		// ADR 0049 stage A3a glossary (readout codes), then later glossary rows.
		{name: "gloss fpa", token: "fpa:", hasFold: []string{"flight path angle"}},
		{name: "gloss Q", token: "Q:", hasFold: []string{"dynamic pressure"}},
		{name: "gloss TCA", token: "TCA:", group: "TARGET", hasFold: []string{"closest approach"}},
		{name: "gloss TWR", token: "TWR:", hasFold: []string{"thrust to weight"}},
		{name: "gloss Ap/Pe", token: "Ap / Pe", hasFold: []string{"height above the surface"}},
		{name: "gloss dv/dincl", token: "Δv", has: []string{"delta-v"}},
		{name: "gloss dincl", token: "Δincl:", hasFold: []string{"relative inclination"}},
		{name: "gloss e", token: "e:", group: "NAVIGATION", has: []string{"eccentricity"}},
		{name: "gloss tau in", token: "τ in:", group: "TARGET", has: []string{"rendezvous coast"}},
		{name: "VAB esc asks", section: "VEHICLE ASSEMBLY", token: "esc", has: []string{"unsaved edits: asks first"}},
		{name: "docking p keeps the fine steps", section: "DOCKING", token: "R", has: []string{"the last metres want 0.01 or finer"}},
		{name: "gloss T-/T+", token: "T- / T+", hasFold: []string{"T- counts down", "T+ counts up"}},
		{name: "gloss Ap arrow", token: "Ap ↑ / ↓", hasFold: []string{"climbing", "falling"}},
		{name: "gloss becomes", token: "→", hasFold: []string{"becomes"}},
		{name: "gloss node warn", token: "⚠ (node)", hasFold: []string{"Δv budget"}},
		{name: "gloss plan", token: "plan:", hasFold: []string{"planned burn's world", "next launch window"}},
		{name: "gloss pro/retro", token: "pro / retro", hasFold: []string{"prograde or retrograde"}},
		{name: "gloss frames", token: "(ORBIT/SURF/TGT)", hasFold: []string{"target, SITE or PORT"}, doc: []string{"one spelling everywhere"}},
		{name: "gloss rcs", token: "rcs:", hasFold: []string{"RCS thrusters"}},
		{name: "gloss speed", token: "speed:", hasFold: []string{"navball frame"}},
		{name: "gloss max N", token: "(max N)", hasFold: []string{"full throttle"}},
		{name: "gloss rsv", token: "rsv", hasFold: []string{"90% throttle", "reserve", "stop:"}},
		{name: "N plans the same 90% brake as the cue", token: "p n", has: []string{"90% brake", "rsv 10%"}, not: []string{"full throttle"}},
		{name: "N and B name the brake-too-low refusal and the recording row", token: "p n", has: []string{"deorbit"}, doc: []string{"deorbit: brake needs 66 km, orbit 50 km"}},
		{name: "B names the refusal row", token: "p b", has: []string{"deorbit burn only"}, doc: []string{"`deorbit refused:`"}},
		{name: "N engages Site+", token: "p n", has: []string{"engage Site+"}, doc: []string{"the clock stays yours"}},
		{name: "gloss ORBIT READY", token: "● ORBIT READY [p c]", hasFold: []string{"orbit floor"}},
		// Wave C review: which heading figure is commanded and which measured.
		{name: "gloss heading", token: "heading:", group: "GUIDANCE", has: []string{"commanded"}},
		{name: "gloss hdg", token: "hdg", group: "NAVBALL", has: []string{"measured", "strip under the navball shows the same hdg"}, doc: []string{"they agree on the pad", "local horizon in every mode"}},
		{name: "gloss ball", token: "ball", group: "NAVBALL", has: []string{"local horizon", "blinks with its rung"}},
		// #592 remainder: the navball's attitude tag and RCS toggle.
		{name: "gloss MAN/AUT", token: "[MAN] / [AUT]", has: []string{"rate-limited", "instant"}},
		{name: "gloss RCS", token: "RCS", has: []string{"thrusters"}},
		// Review #629 M1: hold:'s amber frame word.
		{name: "gloss amber", section: "READOUT GLOSSARY", token: "amber (SURF)", has: []string{"amber", "hold:", "nav:"}},
	}
}

// TestHelpRowPhrases is the one wording table for the F1 overlay: each row
// pins the phrases a review once found missing or wrong. Add a row here, not
// a new test, for the next wording finding. It reads the authored sections
// (not a rendered frame), so it is independent of scroll and width.
func TestHelpRowPhrases(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range helpPhraseRows() {
		t.Run(c.name, func(t *testing.T) {
			var sec *helpSection
			var desc string
			found := false
			for i := range helpSections {
				s := &helpSections[i]
				if c.section != "" && !strings.HasPrefix(s.header, c.section) {
					continue
				}
				if c.token == "" {
					sec = s
					found = true
					break
				}
				for _, r := range s.rows() {
					if r[0] == c.token {
						sec, desc, found = s, r[1], true
						break
					}
				}
				if found {
					break
				}
			}
			if c.absent {
				if found {
					t.Errorf("row %q exists in %q: %q", c.token, sec.header, desc)
				}
				return
			}
			if !found {
				t.Fatalf("no help row for section %q token %q", c.section, c.token)
			}
			for _, k := range c.exists {
				has := false
				for _, r := range sec.rows() {
					has = has || r[0] == k
				}
				if !has {
					t.Errorf("%s has no %q row", sec.header, k)
				}
			}
			if c.sectionHasFold != "" && !strings.Contains(strings.ToLower(sec.header), c.sectionHasFold) {
				t.Errorf("row %q sits under %q, want a header naming %q", c.token, sec.header, c.sectionHasFold)
			}
			for _, w := range c.doc {
				if !strings.Contains(string(doc), w) {
					t.Errorf("docs/controls.md lacks %q", w)
				}
			}
			if c.group != "" {
				under := false
				for _, g := range sec.groups {
					for _, r := range g.rows {
						under = under || g.title == c.group && r[0] == c.token
					}
				}
				if !under {
					t.Errorf("row %q is not under the %q heading", c.token, c.group)
				}
			}
			for _, w := range c.has {
				if !strings.Contains(desc, w) {
					t.Errorf("row %q = %q, lacks %q", c.token, desc, w)
				}
			}
			for _, w := range c.hasFold {
				if !strings.Contains(strings.ToLower(desc), strings.ToLower(w)) {
					t.Errorf("row %q = %q, lacks %q", c.token, desc, w)
				}
			}
			if len(c.anyFold) > 0 {
				ok := false
				for _, w := range c.anyFold {
					ok = ok || strings.Contains(strings.ToLower(desc), w)
				}
				if !ok {
					t.Errorf("row %q = %q, names none of %v", c.token, desc, c.anyFold)
				}
			}
			for _, w := range c.not {
				if strings.Contains(desc, w) {
					t.Errorf("row %q = %q, still says %q", c.token, desc, w)
				}
			}
			if c.before != "" {
				b, a := strings.Index(desc, c.before), strings.Index(desc, c.after)
				if b < 0 || a < 0 || b > a {
					t.Errorf("row %q = %q, want %q before %q", c.token, desc, c.before, c.after)
				}
			}
		})
	}
	// The magnet row quotes five seconds in words; the constant must still be 5.
	if got := sim.DockMagnetDuration.Seconds(); got != 5 {
		t.Errorf("DockMagnetDuration = %v, the DOCKING magnet row says 5 s", sim.DockMagnetDuration)
	}
}

// TestHelpSectionOrder (#425): "how do I fly" (camera, warp, manual
// flight) used to sit six PgDn presses down, behind SAVES and the 13-row
// MULTIPLAYER section. Pins the grilled 2026-09-04 order so a future edit
// can't silently drift it back.
func TestHelpSectionOrder(t *testing.T) {
	want := []string{
		"GENERAL",
		"MANUAL FLIGHT",
		"TIME AND WARP",
		"CAMERA AND VIEW",
		"MANEUVER PLANNING",
		"NAVIGATION",
		"READOUT GLOSSARY",
		"MAP MARKERS",
		"VESSEL",
		"DOCKING (port to port)",
		"RENDEZVOUS PLANNER (map chip, opens with p k)",
		"COMSAT SPACING (map list, opens with p o)",
		"NEW VESSEL (opens with n)",
		"VEHICLE ASSEMBLY (VAB)",
		"PAUSE MENU (esc from the map)",
		"SAVES (menu → Save your game / Load a game)",
		"MISSIONS (opens with M)",
		"MULTIPLAYER (opens with O)",
		"MOUSE",
	}
	var got []string
	for _, s := range helpSections {
		got = append(got, s.header)
	}
	if len(got) != len(want) {
		t.Fatalf("section count = %d, want %d\ngot:  %v\nwant: %v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("section %d: got %q, want %q\nfull order: %v", i, got[i], want[i], got)
		}
	}
}

// TestHelpGlossarySection (ADR 0049 stage A3a): the glossary rows live
// together under their own header, not scattered across other sections.
// ADR 0050 decision 5 made this the ninth entry (`depart`); ADR 0051
// slice 2b added eight more, one per new symbol/word the instrument
// boxes introduced (the Ap trend arrow and → share one line with the
// node ⚠, plan/dir/speed, (max N), and ORBIT READY), for 17. #478
// retired `dir` in favour of `pro / retro` (same row, new token) and
// added two: the frame-spelling entry and the `rcs` line ADR 0049's own
// decision-6 comment always meant to include, for 19. G8 Q3 (#507) added
// `heading: / hdg` (commanded vs measured), for 20, and #592 added the navball's `[MAN] / [AUT]` and `RCS` tags, for 22, and #600 the STAGES pips, for 23, and the amber hold frame word, for 24, and ADR 0057 S4 the `cargo / hold` row, for 25, and ADR 0058 S5 the `boosters / core` row, for 26, and ADR 0059 S5 the `raise / lower` row, for 27, and ADR 0065 S5 the `COVERAGE` row, for 28, and ADR 0066 S4 the `ground / miss / lpd` row, for 29, and ADR 0067 S1 the `rsv` row, for 30, and ADR 0067 S2 the `Site+ / ROD` row, for 31, and ADR 0067 S3 the `alt rate`, `fwd vel / lat vel` and `aim` rows, for 34, and ADR 0067 S4b the `twr` and `OVERHEAD` rows, for 36, and ADR 0071 the `eng:` and `DRY T-` rows (37 to 39), and the `e:` and `τ in:` rows, for 60. Tightened from
// the original loose "at least 7" bound to an exact count so a stray
// addition or removal is caught rather than silently absorbed.
func TestHelpGlossarySection(t *testing.T) {
	for _, s := range helpSections {
		if s.header != "READOUT GLOSSARY" {
			continue
		}
		const want = 60
		if len(s.rows()) != want {
			t.Errorf("READOUT GLOSSARY has %d rows, want exactly %d", len(s.rows()), want)
		}
		return
	}
	t.Fatal("no READOUT GLOSSARY section in helpSections")
}

// TestHelpIndexSectionsHaveWhenClauses (#494): every section is on the
// index with a when-you-would-open-this clause, so a new section can't
// ship as a bare name.
func TestHelpIndexSectionsHaveWhenClauses(t *testing.T) {
	for _, s := range helpSections {
		if strings.TrimSpace(helpWhenFor(s.header)) == "" {
			t.Errorf("section %q has no when-clause on the index", s.header)
		}
	}
	if len(helpWhen) != len(helpSections) {
		t.Errorf("helpWhen has %d entries for %d sections (stale key?)", len(helpWhen), len(helpSections))
	}
}

// TestHelpFirstFlightLayoutTranslation: the page's key column follows the
// active layout like every other row (QWERTZ throttle reads y).
func TestHelpFirstFlightLayoutTranslation(t *testing.T) {
	h := NewHelp(chipTestTheme())
	h.OpenPage(0)
	if out := h.Render(120, 40, keylayout.QWERTZ); !strings.Contains(out, "y   ") || !strings.Contains(out, "on the pad, throttle to full") {
		t.Errorf("first-flight key column not layout-translated:\n%s", out)
	}
}

// markerKeySection returns the F1 section that keys the map's marker glyphs.
func markerKeySection(t *testing.T) helpSection {
	t.Helper()
	for _, s := range helpSections {
		if strings.HasPrefix(s.header, "MAP MARKERS") {
			return s
		}
	}
	t.Fatal("F1 has no MAP MARKERS section")
	return helpSection{}
}

// TestHelpHasMarkerKey (#592): F1 explained readout codes but not the glyphs
// the map draws. Every marker the map stamps (render.MarkerGlyph, the vessel
// chevron) needs a row under its real glyph with a meaning, and the page
// must fit at the design size without truncation.
func TestHelpHasMarkerKey(t *testing.T) {
	sec := markerKeySection(t)
	got := map[string]string{}
	for _, r := range sec.rows() {
		got[r[0]] = r[1]
	}
	glyphs := []string{spacecraft.VesselGlyph}
	for _, mt := range []render.MarkerType{
		render.MarkerApoapsis, render.MarkerPeriapsis, render.MarkerAscendingNode,
		render.MarkerDescendingNode, render.MarkerPerilune, render.MarkerClosestApproach,
		render.MarkerManeuver, render.MarkerSOIEntry, render.MarkerSOIExit, render.MarkerImpact,
	} {
		glyphs = append(glyphs, string(render.MarkerGlyph(mt)))
	}
	for _, g := range glyphs {
		if strings.TrimSpace(got[g]) == "" {
			t.Errorf("MAP MARKERS has no row for the drawn glyph %q", g)
		}
	}
	if _, ok := got["green"]; !ok {
		t.Error("MAP MARKERS does not say what the Target colour is")
	}
	for _, sz := range [][2]int{{140, 40}, {181, 49}} {
		h := NewHelp(chipTestTheme())
		for n := 0; n < helpPageCount(); n++ {
			if pageTitle(n) == helpIndexTitle(sec.header) {
				h.OpenPage(n)
			}
		}
		out := ansi.Strip(h.Render(sz[0], sz[1], keylayout.QWERTY))
		if strings.Contains(out, "…") {
			t.Errorf("%dx%d: the marker page truncates a row:\n%s", sz[0], sz[1], out)
		}
		if !strings.Contains(out, string(render.MarkerGlyph(render.MarkerManeuver))) {
			t.Errorf("%dx%d: the marker page does not render:\n%s", sz[0], sz[1], out)
		}
	}
}

// TestControlsDocMirrorsMarkerKey: docs/controls.md carries every marker row
// F1 does, glyph and meaning, row by row.
func TestControlsDocMirrorsMarkerKey(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	i := strings.Index(doc, "## Map markers")
	j := strings.Index(doc, "## Screens")
	if i < 0 || j < i {
		t.Fatal("docs/controls.md has no Map markers section")
	}
	rows := markerKeySection(t).rows()
	for _, r := range rows {
		if !strings.Contains(doc[i:j], "| `"+r[0]+"` |") {
			t.Errorf("docs/controls.md Map markers lacks a row for %q", r[0])
		}
	}
	// Two-way (review #614 L4): a docs-only row is drift too.
	inF1 := map[string]bool{}
	for _, r := range rows {
		inF1[r[0]] = true
	}
	for _, ln := range strings.Split(doc[i:j], "\n") {
		if !strings.HasPrefix(ln, "| `") {
			continue
		}
		cell := strings.TrimPrefix(ln, "| `")
		k := strings.Index(cell, "` |")
		if k < 0 {
			continue
		}
		if g := cell[:k]; !inF1[g] {
			t.Errorf("docs/controls.md Map markers has a row for %q that F1 lacks", g)
		}
	}
}

// TestMarkerKeyWording pins L1: the words that were wrong.
func TestMarkerKeyWording(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/controls.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range markerKeySection(t).rows() {
		for _, bad := range []string{"planned pass", "planned path", "you gave it"} {
			if strings.Contains(r[1], bad) {
				t.Errorf("F1 marker row %q still says %q", r[0], bad)
			}
		}
	}
	for _, bad := range []string{"planned pass", "planned path", "you gave it"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("docs/controls.md still says %q", bad)
		}
	}
}

// TestHelpManAndRcsRowsSurviveDesignSize (#592 remainder, clarity 26): the
// navball's [MAN] / [AUT] and RCS glossary rows (their wording is in
// TestHelpRowPhrases) must not be cut at the design size.
func TestHelpManAndRcsRowsSurviveDesignSize(t *testing.T) {
	// Both rows must survive the design size untruncated.
	h := NewHelp(chipTestTheme())
	for n := 0; n < helpPageCount(); n++ {
		if pageTitle(n) == helpIndexTitle("READOUT GLOSSARY") {
			h.OpenPage(n)
		}
	}
	if !strings.Contains(ansi.Strip(h.Render(140, 40, keylayout.QWERTY)), "READOUT GLOSSARY") {
		t.Fatal("glossary page did not open by section lookup")
	}
	for _, ln := range strings.Split(ansi.Strip(h.Render(140, 40, keylayout.QWERTY)), "\n") {
		if (strings.Contains(ln, "[MAN] / [AUT]") || strings.Contains(ln, "  RCS  ")) && strings.Contains(ln, "…") {
			t.Errorf("glossary row truncated at 140x40: %q", ln)
		}
	}
}

// TestHelpAmberRowSurvivesDesignSize: the `amber (SURF)` glossary row, as
// rendered on the F1 page at 140x40, ends in its point (the hold keeps its
// frame on purpose) rather than an ellipsis. The sections-level test above
// reads the source text and cannot see a render-time cut.
func TestHelpAmberRowSurvivesDesignSize(t *testing.T) {
	h := NewHelp(chipTestTheme())
	for n := 0; n < helpPageCount(); n++ {
		if pageTitle(n) == helpIndexTitle("READOUT GLOSSARY") {
			h.OpenPage(n)
		}
	}
	found := false
	for _, ln := range strings.Split(ansi.Strip(h.Render(140, 40, keylayout.QWERTY)), "\n") {
		if !strings.Contains(ln, "amber (SURF)") {
			continue
		}
		found = true
		if strings.Contains(ln, "…") {
			t.Errorf("amber (SURF) row truncated at 140x40: %q", ln)
		}
		if !strings.Contains(ln, "on purpose") {
			t.Errorf("amber (SURF) row lost its meaning (on purpose) at 140x40: %q", ln)
		}
	}
	if !found {
		t.Fatal("amber (SURF) row not on the rendered glossary page; instrument blind")
	}
}
