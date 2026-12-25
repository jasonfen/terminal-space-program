package screens

import (
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// landingFrame renders the landing view at 140x40 for a site aimed from a
// level lunar orbit (moonSiteDescentWorld), stripped of colour.
func landingFrame(t *testing.T, mutate func(*sim.World)) (*OrbitView, *sim.World, string) {
	t.Helper()
	w := moonSiteDescentWorld(t, false)
	if mutate != nil {
		mutate(w)
	}
	if entered, refusal := w.ToggleProximityView(); !entered {
		t.Fatalf("o refused on a site: %q", refusal)
	}
	v := newProximityTestView(t, DesignWidth, DesignHeight)
	return v, w, ansi.Strip(v.Render(w, 0, DesignWidth, DesignHeight))
}

// ADR 0067 decision 8: the landing view draws the ground line and the flag,
// the ⌖ sits on the ⚑ (no nav error until S4) so only the ⚑ shows, the legend
// names the view, and the LANDING chip is 41 cells wide (39 inside) with the
// rows in the ADR's order. Re-measured at 140x40, not inherited (#482).
// ADR 0069 decision 9: a vessel that carries a chute adds the chute: row (its
// state) after aim:, 17 rows against 16.
func TestLandingViewDrawsGroundFlagAndChip(t *testing.T) {
	for _, state := range []string{"idle", "firing", "chute"} {
		t.Run(state, func(t *testing.T) { landingChipCase(t, state) })
	}
}

func landingChipCase(t *testing.T, state string) {
	firing, chute := state == "firing", state == "chute"
	_, _, out := landingFrame(t, func(w *sim.World) {
		c := w.ActiveCraft()
		if firing {
			c.Throttle = 1
			c.ManualBurn = &spacecraft.ManualBurn{StartTime: w.Clock.SimTime}
		}
		if chute {
			c.HasParachute, c.ChuteState = true, spacecraft.ChuteCut
		}
	})
	if !strings.Contains(out, "view: Landing") {
		t.Errorf("legend does not name the landing view\n%s", out)
	}
	if !strings.Contains(out, string(flagGlyph)) {
		t.Errorf("no ⚑ drawn\n%s", out)
	}
	lines := strings.Split(out, "\n")
	top, bottom := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "LANDING") && top < 0 {
			top = i - 1
		}
		// the chip's own bottom corner: the OVERHEAD inset (top-right) has one too
		if top >= 0 && bottom < 0 && i > top+1 && strings.HasPrefix(l, "│╰") {
			bottom = i
		}
	}
	if top < 0 || bottom < 0 {
		t.Fatalf("no LANDING chip\n%s", out)
	}
	// the chip's box starts at the same column on every row; measure the top border
	l := lines[top]
	a := strings.Index(l, "╭")
	b := strings.Index(l, "╮")
	if a < 0 || b < 0 {
		t.Fatalf("no chip border on %q", l)
	}
	if w := lipgloss.Width(l[a : b+len("╮")]); w != proximityChipInnerWidth+2 {
		t.Errorf("LANDING chip is %d cells wide, want %d", w, proximityChipInnerWidth+2)
	}
	body := strings.Join(lines[top:bottom+1], "\n")
	last := -1
	labels := []string{"LANDING", "range:", "alt:", "alt rate:", "stop:", "fwd vel:", "lat vel:", "lpd:", "miss:", "cross:", "aim:", "hold:", "throttle:", "twr:", "rcs:", "monoprop:"}
	rows := len(labels)
	if chute {
		labels = append(labels[:11], append([]string{"chute: "}, labels[11:]...)...)
		rows++
		if !regexp.MustCompile(`chute:\s+CUT\s`).MatchString(body) {
			t.Errorf("chute: row does not read the state\n%s", body)
		}
	}
	for _, label := range labels {
		at := strings.Index(body, label)
		if at < 0 || at < last {
			t.Errorf("chip row %q missing or out of order (at %d after %d)\n%s", label, at, last, body)
		}
		last = at
	}
	if got := bottom - top - 1; got != rows { // the box's rows between its top and bottom borders
		t.Errorf("LANDING chip is %d rows, want %d\n%s", got, rows, body)
	}
}

// The computer's site is the real one with no error, so the ⌖ sits under the ⚑;
// with an error it moves by it (a modern vessel's 3 m is under the cell, an
// Apollo-era 2 km is not), and the ⚑ is revealed at 10 km exactly and not at
// 10 km + 1 m (guard 8, the equal case).
func TestLandingViewComputerSiteAndReveal(t *testing.T) {
	_, w, _ := landingFrame(t, nil)
	st, _ := w.ProximityState()
	if got := computerSiteWorld(st); got != st.TargetWorld {
		t.Errorf("computer's site = %v, want the real site %v while the nav error is zero", got, st.TargetWorld)
	}
	w.ActiveCraft().Landing = &spacecraft.LandingAutopilot{NavSeeded: true, NavAlongM: 2000, AimAcrossM: 300}
	st, _ = w.ProximityState()
	if d := computerSiteWorld(st).Sub(st.TargetWorld).Norm(); d < 2000 || d > 2100 {
		t.Errorf("computer's site is %.0f m from the flag, want hypot(2000, 300) = 2022", d)
	}
	for _, tc := range []struct {
		differs bool
		rangeM  float64
		want    bool
	}{{true, sim.SiteRevealRangeM, true}, {true, sim.SiteRevealRangeM + 1, false}, {false, 400e3, true}} {
		if got := flagRevealed(tc.differs, tc.rangeM); got != tc.want {
			t.Errorf("flagRevealed(differs=%v, %v m) = %v, want %v", tc.differs, tc.rangeM, got, tc.want)
		}
	}
}

// Review-2 L2: the computer's-site error is read for a landed-vessel target
// too, so the ⌖ is drawn there as well (beyond 10 km the real mark is hidden,
// so without it a no-link descent onto a parked lander shows no mark at all).
func TestLandingViewDrawsComputerSiteForLandedVesselTarget(t *testing.T) {
	_, _, out := landingFrame(t, func(w *sim.World) {
		c := w.ActiveCraft()
		parked := *c
		parked.ID, parked.Name = c.ID+1, "parked lander"
		parked.Landed, parked.LandedLatDeg, parked.LandedLonDeg = true, 1, 2
		parked.State.R = c.State.R.Unit().Scale(c.Primary.RadiusMeters())
		parked.State.V = orbital.Vec3{}
		w.Crafts = append(w.Crafts, &parked)
		w.SetTargetCraft(len(w.Crafts) - 1)
		c.Landing = &spacecraft.LandingAutopilot{NavSeeded: true, NavAlongM: 20000}
	})
	if !strings.Contains(out, string(computerSiteGlyph)) {
		t.Errorf("no ⌖ for a landed-vessel target with a 20 km nav error\n%s", out)
	}
}

// Review-2 L6: the OVERHEAD inset reuses the landing scene's stop arc rather
// than tracing the powered stop a second time per frame (3 ms each on a coast
// arc). Same backing array means no second trace.
func TestOverheadInsetReusesTheSceneStopArc(t *testing.T) {
	v, w, _ := landingFrame(t, func(w *sim.World) {
		w.ActiveCraft().State.V = w.ActiveCraft().State.V.Scale(0.2) // a fall that meets the ground
	})
	st, _ := w.ProximityState()
	if !v.stopArcFresh || !v.stopArcOK || len(v.stopArc.Points) < 2 {
		t.Fatalf("setup: the scene drew no stop arc (fresh=%v ok=%v)", v.stopArcFresh, v.stopArcOK)
	}
	if m := v.overheadGather(w, st); len(m.arc) == 0 || &m.arc[0] != &v.stopArc.Points[0] {
		t.Errorf("the inset traced its own stop arc instead of the scene's")
	}
}

// The entry fit is the landing view's own: 2.25 x the range, 50 m floor, and
// the floor's equal case.
func TestProximityFitRadiusSurface(t *testing.T) {
	cases := []struct {
		rangeM, want float64
	}{
		{10_000, 22_500},
		{sim.LandingViewFitFloorM / sim.LandingViewFitFrac, sim.LandingViewFitFloorM}, // the equal case: exactly on the floor
		{10, sim.LandingViewFitFloorM},
	}
	for _, c := range cases {
		got := proximityFitRadius(sim.ProximityState{Surface: true, RangeM: c.rangeM})
		if d := got - c.want; d > 1e-9 || d < -1e-9 {
			t.Errorf("range %g: fit %g, want %g", c.rangeM, got, c.want)
		}
	}
}

// Hint strip: an arrow-free legend under the Site+ hold (the arrows trim under
// q), the move-aim legend under Site+ auto, today's text otherwise.
func TestLandingViewHintStrip(t *testing.T) {
	_, _, plain := landingFrame(t, nil)
	if !strings.Contains(plain, proximityHintStripText) {
		t.Errorf("no hold: the strip should read today's text\n%s", plain)
	}
	if strings.Contains(plain, "move aim") {
		t.Error("move-aim legend shown without Site+")
	}
	_, _, site := landingFrame(t, func(w *sim.World) {
		w.ActiveCraft().AttitudeMode = spacecraft.BurnSite
	})
	if !strings.Contains(site, landingSiteHintStripText) {
		t.Errorf("Site+ hold: the strip should read the arrow-free legend\n%s", site)
	}
	if strings.Contains(site, "move aim") || strings.Contains(site, "[←→↑↓]") {
		t.Errorf("Site+ hold without N: no aim legend, the arrows trim\n%s", site)
	}
	_, _, auto := landingFrame(t, func(w *sim.World) {
		c := w.ActiveCraft()
		c.AttitudeMode = spacecraft.BurnSite
		c.Landing = &spacecraft.LandingAutopilot{Engaged: true}
	})
	if !strings.Contains(auto, landingAimHintStripText) {
		t.Errorf("Site+ auto: the strip should read the move-aim legend\n%s", auto)
	}
}

// lat vel names its side the way cross: does and has none when it rounds to nothing.
func TestLandingLatVel(t *testing.T) {
	for _, c := range []struct {
		mps  float64
		want string
	}{{0.4, "0.40 m/s R"}, {-0.4, "0.40 m/s L"}, {0, "0.00 m/s"}, {0.004, "0.00 m/s"}, {-0.004, "0.00 m/s"}} {
		if got := landingLatVel(c.mps); got != c.want {
			t.Errorf("landingLatVel(%g) = %q, want %q", c.mps, got, c.want)
		}
	}
}

// A long "short by 307.6 km (2436 m/s)" reading (28 cells) is clipped to the
// chip's value column rather than widening the 41-cell chip.
func TestLandingChipStopRowClipsLongReading(t *testing.T) {
	w := fastLowMoonDescentCraft(t, 20000, 2000, 1500)
	w.Sites = append(w.Sites, sim.Site{ID: 1, Body: w.ActiveCraft().Primary.EnglishName, System: w.System().Name, LatDeg: 1, LonDeg: 2, Name: "Test site"})
	w.NextSiteID = 1
	w.SetTargetSite(1)
	if entered, refusal := w.ToggleProximityView(); !entered {
		t.Fatalf("o refused: %q", refusal)
	}
	v := newProximityTestView(t, DesignWidth, DesignHeight)
	out := ansi.Strip(v.Render(w, 0, DesignWidth, DesignHeight))
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "stop:") {
			if !strings.Contains(l, "short by") || !strings.Contains(l, "…│") {
				t.Errorf("stop row = %q, want a clipped short by reading closing the chip border", l)
			}
			return
		}
	}
	t.Fatalf("no stop: row\n%s", out)
}

// P5 (playtest 3): the LANDING chip carries NAVIGATION's stop: reading, directly
// under alt rate:, the same cell (it calls the same builder). The 57-6 LM
// descent gives a tight stop, a short one (NO LAND) and a dry tank; the level
// orbit dashes.
func TestLandingChipStopRowMatchesNavigation(t *testing.T) {
	for _, tc := range []struct {
		name string
		fuel float64 // descent tank kg; <0 keeps the level orbit instead
		want string  // substring of the cell
	}{{"level orbit dashes", -1, "—"}, {"tight", 460, "(Descent)"}, {"short", 250, "(Descent)"}, {"dry", 0, "Descent dry"}} {
		t.Run(tc.name, func(t *testing.T) {
			w := moonSiteDescentWorld(t, false)
			if tc.fuel >= 0 {
				w = lmDescent57(t, tc.fuel)
				w.Sites = append(w.Sites, sim.Site{ID: 1, Body: w.ActiveCraft().Primary.EnglishName, System: w.System().Name, LatDeg: 1, LonDeg: 2, Name: "Test site"})
				w.NextSiteID = 1
				w.SetTargetSite(1)
			}
			if entered, refusal := w.ToggleProximityView(); !entered {
				t.Fatalf("o refused: %q", refusal)
			}
			v := newProximityTestView(t, DesignWidth, DesignHeight)
			out := ansi.Strip(v.Render(w, 0, DesignWidth, DesignHeight))
			_, stop := v.navigationImpactStopCells(w, w.ActiveCraft())
			stop = ansi.Strip(stop)
			if !strings.Contains(stop, tc.want) {
				t.Fatalf("stop cell %q lacks %q", stop, tc.want)
			}
			lines := strings.Split(out, "\n")
			for i, l := range lines {
				if strings.Contains(l, "alt rate:") {
					if !strings.Contains(lines[i+1], "stop:") || !strings.Contains(lines[i+1], stop) {
						t.Fatalf("row under alt rate: = %q, want stop: %q", lines[i+1], stop)
					}
					return
				}
			}
			t.Fatalf("no alt rate: row\n%s", out)
		})
	}
}

// P13: inside 100 m the LANDING chip's alt rate: row ends "  (need < 10)" in the
// Alert colour exactly when the crash rule (>= 10 m/s) would fire, and the
// longest plausible reading still fits the 39-cell chip.
func TestLandingChipAltRateNeedSuffix(t *testing.T) {
	v := NewOrbitView(alertMarkTheme())
	for _, tc := range []struct {
		alt, vDown float64
		want       bool
	}{{50, 9.99, false}, {50, 10, true}, {100, 10, true}, {100.01, 50, false}} {
		w := fastLowMoonDescentCraft(t, tc.alt, tc.vDown, 0)
		got := v.landingSpeedNeed(w.ActiveCraft())
		if want := alertMark + "  (need < 10)" + alertMark; tc.want != (got == want) || (!tc.want && got != "") {
			t.Errorf("alt %v v %v: suffix %q, want present=%v", tc.alt, tc.vDown, got, tc.want)
		}
	}
	row := chipRow("alt rate:", "-999.9 m/s"+strings.ReplaceAll(v.landingSpeedNeed(fastLowMoonDescentCraft(t, 50, 999.9, 0).ActiveCraft()), alertMark, ""))
	if n := lipgloss.Width(row); n > proximityChipInnerWidth {
		t.Errorf("alt rate row %q is %d cells, chip inner width %d", row, n, proximityChipInnerWidth)
	}
}

// shipSGR and targetSGR are the truecolor SGR payloads of the globe's ocean
// (#1F5F94, which termenv rounds to 147) and TARGET green (#3CDC83).
const (
	oceanFG = "38;2;31;95;147"
	oceanBG = "48;2;31;95;147"
	greenFG = "38;2;60;220;131"
	seaBG   = "48;2;14;43;" // the ocean at landingGroundDarken
)

// landingRawFrame renders the landing view at 140x40 in forced truecolor (an
// unforced colour assertion is vacuous: lipgloss is colourless under go test)
// with the aimed site of the given kind, and returns the raw frame.
func landingRawFrame(t *testing.T, kind sim.SiteKind) string {
	t.Helper()
	forceTrueColor(t)
	w := moonSiteDescentWorld(t, false)
	w.Sites[0].Kind = kind
	if entered, refusal := w.ToggleProximityView(); !entered {
		t.Fatalf("o refused on a site: %q", refusal)
	}
	v := newProximityTestView(t, DesignWidth, DesignHeight)
	return v.Render(w, 0, DesignWidth, DesignHeight)
}

// groundRow is the raw landing-view row that holds the site's ⚑ left of the
// OVERHEAD inset.
func groundRow(t *testing.T, raw string) string {
	t.Helper()
	for _, l := range strings.Split(raw, "\n") {
		if r := []rune(ansi.Strip(l)); len(r) > 100 && strings.ContainsRune(string(r[:100]), flagGlyph) {
			return l
		}
	}
	t.Fatal("no ground row with a flag")
	return ""
}

// ADR 0071 decision 8 (amended 2026-11-27): under a ship (site kind point) the
// ground line is ocean blue and the deck, a ▄ either side of the ⚑, is in the
// flag's colour; under a land LZ the line stays dim with no deck. The ship is
// read from the site, not from any stage's recover mode.
func TestLandingViewShipSeaAndDeck(t *testing.T) {
	shipFrame := landingRawFrame(t, sim.SitePoint)
	ship := groundRow(t, shipFrame)
	if !strings.Contains(ship, oceanFG) {
		t.Errorf("ship: ground row has no ocean blue line: %q", ship)
	}
	if !strings.Contains(ansi.Strip(ship), "▄⚑▄") {
		t.Errorf("ship: no deck under the flag: %q", ansi.Strip(ship))
	}
	if !strings.Contains(ship, "\x1b["+greenFG+"m▄") {
		t.Errorf("ship: deck not in the flag's colour: %q", ship)
	}
	if !strings.Contains(shipFrame, seaBG) {
		t.Error("ship: no sea below the line")
	}
	for _, kind := range []sim.SiteKind{sim.SiteFlag, sim.SiteWreck} {
		frame := landingRawFrame(t, kind)
		if strings.Contains(frame, seaBG) {
			t.Errorf("kind %d: sea under a land site", kind)
		}
		land := groundRow(t, frame)
		if strings.Contains(land, oceanFG) || strings.Contains(ansi.Strip(land), "▄") {
			t.Errorf("kind %d: land site got sea or a deck: %q", kind, land)
		}
	}
}

// landingSkyWorld is a vessel altM above `bodyID`, groundKm along the ground
// from a site (so the Landing View frames about that range).
func landingSkyWorld(t *testing.T, bodyID string, altM, groundKm float64) *sim.World {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c := w.ActiveCraft()
	for _, b := range w.System().Bodies {
		if b.ID == bodyID {
			c.Primary = b
		}
	}
	R := c.Primary.RadiusMeters()
	site := sim.Site{ID: 1, Body: c.Primary.EnglishName, System: w.System().Name, LatDeg: 10, LonDeg: 20, Name: "Test site"}
	pos, _, _ := w.SiteWorldPos(site)
	n := pos.Sub(w.BodyPosition(c.Primary))
	n = n.Scale(1 / n.Norm())
	tg := orbital.Vec3{X: n.Y, Y: -n.X}
	tg = tg.Scale(1 / tg.Norm())
	a := groundKm * 1000 / R
	dir := n.Scale(math.Cos(a)).Add(tg.Scale(math.Sin(a)))
	vdir := n.Scale(-math.Sin(a)).Add(tg.Scale(math.Cos(a)))
	r := R + altM
	c.State.R = dir.Scale(r)
	c.State.V = vdir.Scale(math.Sqrt(c.Primary.GravitationalParameter() / r))
	c.CurrentAttitudeDir = vdir
	w.Sites = append(w.Sites, site)
	w.NextSiteID = 1
	w.SetTargetSite(1)
	return w
}

// skyCells counts the canvas cells that carry a background tint other than the
// ground's and the darkest such tint's R+G+B (0 when none), the cells in the
// ground's colour, and whether the bottom row has any tint.
func skyCells(v *OrbitView, ground lipgloss.Color) (n, darkest, groundN int, bottom bool) {
	darkest = 1 << 30
	for row := 0; row < v.canvas.Rows(); row++ {
		for col := 0; col < v.canvas.Cols(); col++ {
			if bg := v.canvas.CellBackground(col, row); bg != "" {
				if bg == ground {
					groundN++
				} else {
					n++
					r, g, b, _ := parseHexColor(string(bg))
					darkest = min(darkest, r+g+b)
				}
				if row == v.canvas.Rows()-1 {
					bottom = true
				}
			}
		}
	}
	if n == 0 {
		darkest = 0
	}
	return n, darkest, groundN, bottom
}

// #1077: the Landing View shows air two ways. Air under one cell tall (the
// globe in view, 4000 km out) is no tint at all: the ground line is drawn in
// the haze colour instead. From one cell up it is tinted cells by real height
// over the ground, whatever the vessel's own altitude, the line stays grey, no
// cell is darker than airMinToneSum and the bottom row (the legend) is clear.
// An airless body is neither: no tint, the grey line. Below the line every body
// is painted in its own ground colour, near and far.
func TestLandingViewShowsAirAsALineFarOutAndAsTintNear(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		alt, gkm float64
		tint     bool
		hazeLine bool
	}{
		{"Earth far out: the line", "earth", 100e3, 4000, false, true},
		{"Earth near", "earth", 5e3, 20, true, false},
		{"Earth in between: a band that ends inside the picture", "earth", 50e3, 600, true, false},
		{"Earth near, vessel above the cutoff", "earth", 200e3, 20, true, false},
		{"the Moon", "moon", 5e3, 20, false, false},
		{"the Moon far out", "moon", 100e3, 1000, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := landingSkyWorld(t, tc.body, tc.alt, tc.gkm)
			if entered, refusal := w.ToggleProximityView(); !entered {
				t.Fatalf("o refused on a site: %q", refusal)
			}
			v := newProximityTestView(t, DesignWidth, DesignHeight)
			v.Render(w, 0, DesignWidth, DesignHeight)
			n, darkest, groundN, bottom := skyCells(v, darkenHex(w.ActiveCraft().Primary.SurfaceColorHex(), landingGroundDarken))
			if groundN < 100 {
				t.Errorf("%d cells of ground below the line, want it painted", groundN)
			}
			if tc.tint && n == 0 {
				t.Fatal("no tint over the air")
			}
			if !tc.tint && n != 0 {
				t.Errorf("%d cells tinted, want none", n)
			}
			if bottom {
				t.Error("the bottom row (legend and scale) is tinted")
			}
			if tc.tint && darkest < airMinToneSum {
				t.Errorf("darkest tint R+G+B %d, want at least %d", darkest, airMinToneSum)
			}
			haze := lipgloss.Color(hazeHex(w.ActiveCraft().Primary))
			if got := v.canvas.CountColor(haze) > 0; got != tc.hazeLine {
				t.Errorf("ground line drawn in the haze colour = %v, want %v", got, tc.hazeLine)
			}
			if !tc.hazeLine && v.canvas.CountColor(render.ColorDim) == 0 {
				t.Error("the ground line is not the grey one")
			}
		})
	}
}

// The rule between the two: under one cell (4 px) of air is a line, exactly one
// cell is tinted. Whole-number values so the equal case is exact.
func TestLandingAirThinRuleEqualCase(t *testing.T) {
	for _, tc := range []struct {
		airM, scale float64
		thin        bool
	}{{8, 0.5, false}, {7.9999, 0.5, true}, {8.0001, 0.5, false}, {0, 1, true}} {
		if got := landingAirThin(tc.airM, tc.scale); got != tc.thin {
			t.Errorf("air %g m at %g px/m: thin = %v, want %v", tc.airM, tc.scale, got, tc.thin)
		}
	}
}

// The sky of the launch view fades to black at the cutoff and not before: one
// metre under it there is still a sky, at it there is none. Airless: none.
func TestSkyRampForFadesToBlackAtTheCutoff(t *testing.T) {
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	var earth, moon bodies.CelestialBody
	for _, b := range w.System().Bodies {
		switch b.ID {
		case "earth":
			earth = b
		case "moon":
			moon = b
		}
	}
	cut := earth.Atmosphere.CutoffAltitude
	if skyRampFor(earth, cut-1) == nil {
		t.Error("no sky one metre under the cutoff")
	}
	if skyRampFor(earth, cut) != nil {
		t.Error("a sky at exactly the cutoff, want black")
	}
	if skyRampFor(moon, 0) != nil {
		t.Error("a sky over the Moon")
	}
	if got := skyRampFor(earth, 0)[0]; got != skyRamp(earth.Atmosphere.Color, 1)[0] {
		t.Errorf("sky at the ground %v is not the launch view's ramp", got)
	}
}

func wcagLum(r, g, b int) float64 {
	f := func(v int) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*f(r) + 0.7152*f(g) + 0.0722*f(b)
}

func wcagRatio(a, b lipgloss.Color) float64 {
	ar, ag, ab, _ := parseHexColor(string(a))
	br, bg, bb, _ := parseHexColor(string(b))
	la, lb := wcagLum(ar, ag, ab), wcagLum(br, bg, bb)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

var landingMarks = map[string]lipgloss.Color{"stop arc": render.ColorPredictedPath, "vessel": vesselBlinkPink, "vessel (yellow blink)": render.ColorCurrentOrbit, "target": render.ColorTarget}

// worstMarkOnSky is the lowest WCAG ratio of the stop arc, the vessel (pink
// and its yellow blink) and the target against every drawn tone (band and
// stretched, every u) of every shipped atmosphere's Landing View sky at the
// given scale, and the pair that sets it.
func worstMarkOnSky(t *testing.T, scale float64) (float64, string) {
	t.Helper()
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	marks := landingMarks
	worst, who, bodiesSeen := 1e9, "", 0
	for _, sys := range systems {
		for _, b := range sys.Bodies {
			if b.Atmosphere == nil {
				continue
			}
			bodiesSeen++
			r, g, bl, _ := parseHexColor(hazeHex(b))
			for i := 0; i <= 100; i++ {
				u := float64(i) / 100
				for _, fade := range []float64{1 - u, 1} {
					tone := skyTone(r, g, bl, u, fade*scale)
					if tr, tg, tb, _ := parseHexColor(string(tone)); tr+tg+tb < airMinToneSum {
						continue // not drawn
					}
					for name, m := range marks {
						if ratio := wcagRatio(m, tone); ratio < worst {
							worst, who = ratio, name+" on "+b.ID+" "+string(tone)
						}
					}
				}
			}
		}
	}
	if bodiesSeen < 7 {
		t.Fatalf("only %d atmospheres seen: the check is not looking", bodiesSeen)
	}
	return worst, who
}

// #1077: the marks stay readable on the Landing View's sky. The stop arc, the
// vessel and the target reach 3:1 on every tone it can show, and the scale is
// the brightest that does (one hundredth brighter, some pair falls under 3:1),
// so the boundary is pinned both sides. Red with the launch view's own scale 1.
func TestLandingSkyKeepsTheMarksAtThreeToOne(t *testing.T) {
	const minRatio = 3.0
	if worst, who := worstMarkOnSky(t, landingAirScale); worst < minRatio {
		t.Errorf("at scale %.2f the worst pair is %s at %.2f:1, want >= %.0f:1", landingAirScale, who, worst, minRatio)
	}
	if worst, _ := worstMarkOnSky(t, landingAirScale+0.01); worst >= minRatio {
		t.Errorf("scale %.2f still keeps every mark at %.0f:1 (worst %.2f): the scale is not the brightest that does", landingAirScale+0.01, minRatio, worst)
	}
	// and on the ground below the line, the sea included
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	grounds := map[string]string{"sea": string(render.ColorEarthOcean)}
	for _, sys := range systems {
		for _, b := range sys.Bodies {
			grounds[b.ID] = b.SurfaceColorHex()
		}
	}
	for id, hex := range grounds {
		for name, m := range landingMarks {
			if ratio := wcagRatio(m, darkenHex(hex, landingGroundDarken)); ratio < minRatio {
				t.Errorf("%s on the ground of %s: %.2f:1, want >= %.0f:1", name, id, ratio, minRatio)
			}
		}
	}
}
