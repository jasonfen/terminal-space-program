package render

import (
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// TestColorForKnownBodies: every body in Sol must carry a Color field
// in its JSON. Catches the case where a moon is added to sol.json but
// its color value is missed. Pre-v0.7.1 this checked the bodyPalette
// table; the table is now a fallback only.
func TestColorForKnownBodies(t *testing.T) {
	sys, err := bodies.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	for _, s := range sys {
		if s.Name != "Sol" {
			continue
		}
		for _, b := range s.Bodies {
			if b.Color == "" {
				t.Errorf("Sol body %q (%s) has no Color field — add `color` to its sol.json entry",
					b.ID, b.EnglishName)
			}
		}
	}
}

// TestColorForJSONFieldMatchesPaletteTable: transitional check while
// the bodyPalette table still exists. For every Sol body, the JSON
// color must match the legacy table entry — drift between the two
// sources of truth indicates someone updated one without the other.
// Drop this test alongside the bodyPalette table in v0.8.
func TestColorForJSONFieldMatchesPaletteTable(t *testing.T) {
	sys, err := bodies.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	for _, s := range sys {
		if s.Name != "Sol" {
			continue
		}
		for _, b := range s.Bodies {
			tableC, ok := bodyPalette[b.ID]
			if !ok {
				continue
			}
			if string(tableC) != b.Color {
				t.Errorf("Sol body %q: JSON color %q != table %q", b.ID, b.Color, string(tableC))
			}
		}
	}
}

// TestColorForPrefersJSONField: when a body carries an explicit Color,
// ColorFor must return it verbatim, ignoring the table fallback.
func TestColorForPrefersJSONField(t *testing.T) {
	b := bodies.CelestialBody{
		ID:       "earth",
		BodyType: "Planet",
		Color:    "#123456",
	}
	got := ColorFor(b)
	if string(got) != "#123456" {
		t.Errorf("ColorFor with explicit Color = %q, want #123456", string(got))
	}
}

// TestColorForFallsBackToTable: a body without a Color field must
// resolve via the bodyPalette table (preserves backward compat for
// test fixtures and any callers constructing CelestialBody literals).
func TestColorForFallsBackToTable(t *testing.T) {
	b := bodies.CelestialBody{
		ID:       "earth",
		BodyType: "Planet",
		// Color intentionally empty
	}
	got := ColorFor(b)
	want := bodyPalette["earth"]
	if got != want {
		t.Errorf("ColorFor with empty Color = %q, want table value %q", string(got), string(want))
	}
}

// TestGlyphForBodyTypes: v0.5.12 — different body types resolve to
// distinct identity glyphs. Star → ☉, gas giant → ◉, terrestrial → ●,
// moon → ○.
func TestGlyphForBodyTypes(t *testing.T) {
	star := bodies.CelestialBody{BodyType: "Star"}
	gas := bodies.CelestialBody{BodyType: "Planet", MeanRadius: 70000}
	terr := bodies.CelestialBody{BodyType: "Planet", MeanRadius: 6371}
	moon := bodies.CelestialBody{BodyType: "Moon"}
	cases := []struct {
		b    bodies.CelestialBody
		want rune
	}{
		{star, '☉'},
		{gas, '◉'},
		{terr, '●'},
		{moon, '○'},
	}
	for _, c := range cases {
		got := GlyphFor(c.b)
		if got != c.want {
			t.Errorf("%+v → %q, want %q", c.b, got, c.want)
		}
	}
}

// TestBodyRingsForSaturn: v0.5.11 — Saturn has rendered rings; other
// bodies don't.
func TestBodyRingsForSaturn(t *testing.T) {
	if _, _, ok := BodyRings("saturn"); !ok {
		t.Error("BodyRings(\"saturn\") should return ok=true")
	}
	if _, _, ok := BodyRings("earth"); ok {
		t.Error("BodyRings(\"earth\") should return ok=false (no rings)")
	}
}

// TestBodyRingBandsSaturnLayout: v0.8.5.7 — Saturn returns multiple
// ring bands in radial order with a Cassini Division gap between
// the B and A rings.
func TestBodyRingBandsSaturnLayout(t *testing.T) {
	bands := BodyRingBands("saturn")
	if len(bands) < 4 {
		t.Fatalf("Saturn ring bands: got %d, want at least 4 (C/B/A/F)", len(bands))
	}
	// Bands monotonic + non-overlapping in radial order.
	for i := 0; i < len(bands); i++ {
		if bands[i].InnerR >= bands[i].OuterR {
			t.Errorf("band %d: inner %v >= outer %v", i, bands[i].InnerR, bands[i].OuterR)
		}
		if i > 0 && bands[i].InnerR < bands[i-1].OuterR {
			t.Errorf("band %d overlaps band %d", i, i-1)
		}
	}
	// Cassini Division: gap between B (band 1) and A (band 2).
	if bands[2].InnerR <= bands[1].OuterR {
		t.Errorf("Cassini Division missing: B outer = %v, A inner = %v",
			bands[1].OuterR, bands[2].InnerR)
	}
	// BodyRings returns the union span.
	innerR, outerR, ok := BodyRings("saturn")
	if !ok {
		t.Fatal("BodyRings(saturn) returned ok=false but BodyRingBands has bands")
	}
	if innerR != bands[0].InnerR {
		t.Errorf("BodyRings inner %v != first band inner %v", innerR, bands[0].InnerR)
	}
	if outerR != bands[len(bands)-1].OuterR {
		t.Errorf("BodyRings outer %v != last band outer %v", outerR, bands[len(bands)-1].OuterR)
	}
}

// TestBodyRingBandsNoRingedBodies: bodies without rings return an
// empty slice (not nil-vs-empty inconsistency).
func TestBodyRingBandsNoRingedBodies(t *testing.T) {
	for _, id := range []string{"earth", "jupiter", "uranus", "neptune", "mars"} {
		if bands := BodyRingBands(id); len(bands) != 0 {
			t.Errorf("%s should have no ring bands; got %d", id, len(bands))
		}
	}
}

// TestStellarTintBuckets: spot-check that StellarTint returns
// distinct colors across the temperature ladder. Catches accidental
// collapse of the bucket boundaries (e.g. wrong threshold ordering).
func TestStellarTintBuckets(t *testing.T) {
	cases := []struct {
		tempK float64
		name  string
	}{
		{2500, "M-dwarf"},
		{4500, "K"},
		{5778, "G (sun)"},
		{6800, "F"},
		{9000, "A"},
		{20000, "B/O"},
	}
	seen := make(map[string]string)
	for _, c := range cases {
		got := string(StellarTint(c.tempK))
		if prev, ok := seen[got]; ok {
			t.Errorf("StellarTint collision: %s and %s both → %s",
				prev, c.name, got)
		}
		seen[got] = c.name
	}
}

// #1005: on a 256-colour terminal a green may fade to grey but never turns
// olive, dark ocean never turns navy, and a desert stays tan. Earth's own map
// colours, at every step from night to noon.
func TestNearest256KeepsEarthsHues(t *testing.T) {
	at := func(c Color) (n, r, g, b int) {
		i := Nearest256(lipgloss.Color(string(c)))
		r16, g16, b16, _ := i.RGBA()
		return int(i.(ansi.IndexedColor)), int(r16 >> 8), int(g16 >> 8), int(b16 >> 8)
	}
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	greens := 0
	for _, s := range systems {
		for _, b := range s.Bodies {
			if b.ID != "earth" {
				continue
			}
			for _, base := range compileBodyTexture(b).mapColors {
				for f := 5; f <= 100; f += 5 {
					c := Shade(base, float64(f)/100)
					r0, g0, b0, _ := lipgloss.Color(string(c)).RGBA()
					if g0 <= r0 || g0 <= b0 {
						continue
					}
					greens++
					if n, r, g, b := at(c); !(r == g && g == b) && (g <= r || g <= b) {
						t.Errorf("green %s draws as %d #%02x%02x%02x, neither green nor grey", c, n, r, g, b)
					}
				}
			}
		}
	}
	if greens < 20 {
		t.Fatalf("only %d green shades checked: Earth's map colours are not being read", greens)
	}
	for c, want := range map[Color]int{
		"#304927": 238, // the issue's olive land (58 by rounding)
		"#5C8C49": 65,
		"#1F5F94": 24,
		"#000000": 16,
		"#FFFFFF": 231,
	} {
		if n, _, _, _ := at(c); n != want {
			t.Errorf("%s draws as %d, want %d", c, n, want)
		}
	}
	for _, c := range []ansi.IndexedColor{3, 16, 255} {
		if got := Nearest256(c); got != c {
			t.Errorf("palette number %d became %v", c, got)
		}
	}
}
