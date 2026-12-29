package screens

import (
	"regexp"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// TestSpawnCatalogMassesRideTheLadder: every catalog row prints dry / fuel
// mass through ADR 0049's ladder (kg below 1000 kg, then t, unit spaced), so
// no row reads `181000kg` and the Saturn V reads tonnes.
func TestSpawnCatalogMassesRideTheLadder(t *testing.T) {
	old := regexp.MustCompile(`\d{4,} ?kg`)
	glued := regexp.MustCompile(`(dry|fuel) \d+kg`)
	for _, width := range []int{90, 130} {
		plain, _ := catalogPlainRows(t, Theme{}, width)
		tonnes := 0
		for _, row := range plain {
			if glued.MatchString(row) || old.MatchString(row) {
				t.Errorf("width %d: old-dialect mass in row %q", width, row)
			}
			if regexp.MustCompile(`(dry|fuel) \d+(\.\d+)? t\b`).MatchString(row) {
				tonnes++
			}
		}
		if tonnes < 2 {
			t.Errorf("width %d: only %d rows show a tonne mass; instrument cannot see the t rung", width, tonnes)
		}
	}
}

// bodyRow is step 2's Body line.
func bodyRow(t *testing.T, s *SpawnCraft) string {
	t.Helper()
	s.step = stepWhere
	for _, ln := range strings.Split(ansiRE.ReplaceAllString(s.Render(140, 40), ""), "\n") {
		if strings.Contains(ln, " Body ") {
			return ln
		}
	}
	t.Fatal("no Body row; instrument blind")
	return ""
}

// TestSpawnParentBodyHasNoExponent: the Body row reads gravity and radius
// through the readout helpers (ADR 0049), never `μ 3.99e+14`.
func TestSpawnParentBodyHasNoExponent(t *testing.T) {
	s := NewSpawnCraft(Theme{})
	s.Reset([]bodies.CelestialBody{earthLike()}, "earth", nil, bodies.ScaleReal, "", nil)
	row := bodyRow(t, s)
	if !strings.Contains(row, "Earth") || !strings.Contains(row, "R 6371 km") || !strings.Contains(row, "g "+bodyGravity(earthLike())) {
		t.Fatalf("body row = %q", row)
	}
	if strings.Contains(row, "e+") || strings.Contains(row, "μ") {
		t.Errorf("exponent notation in the body row: %q", row)
	}
}

// TestSpawnParentBodyFitsBoxEveryBody: for every body of every shipped
// system, as parent, at the 140x40 Design Size, the Body row shows the
// full name, gravity and radius with no ellipsis and no overflow. Widths are
// display cells, not bytes (the m/s² superscript is two bytes, one cell).
func TestSpawnParentBodyFitsBoxEveryBody(t *testing.T) {
	systems, _, err := bodies.LoadAllWithWarnings()
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, sys := range systems {
		for i, b := range sys.Bodies {
			s := NewSpawnCraft(Theme{})
			s.Reset(sys.Bodies, sys.Bodies[i].ID, nil, bodies.ScaleReal, sys.Name, nil)
			joined := bodyRow(t, s)
			if lipgloss.Width(joined) > 140 || strings.Contains(joined, "…") {
				t.Errorf("%s/%s: body row truncated or too wide: %q", sys.Name, b.EnglishName, joined)
			}
			for _, want := range []string{b.EnglishName, "g " + bodyGravity(b), "R " + readout.Distance(b.RadiusMeters())} {
				if !strings.Contains(joined, want) {
					t.Errorf("%s/%s: row lacks %q: %q", sys.Name, b.EnglishName, want, joined)
				}
			}
			// ADR 0049 decision 4: four significant figures. `24.790` and
			// `274.000` are five and six.
			if m := regexp.MustCompile(`g ([0-9.]+) m/s²`).FindStringSubmatch(joined); m == nil {
				t.Errorf("%s/%s: no gravity reading in %q", sys.Name, b.EnglishName, joined)
			} else if sig := len(strings.TrimLeft(strings.ReplaceAll(m[1], ".", ""), "0")); sig > 4 {
				t.Errorf("%s/%s: gravity %q has %d significant figures, want at most 4", sys.Name, b.EnglishName, m[1], sig)
			}
			checked++
		}
	}
	if checked < 50 {
		t.Fatalf("only %d bodies checked; expected the full catalog (52)", checked)
	}
}
