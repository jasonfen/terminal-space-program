package spacecraft

import (
	"regexp"
	"testing"
)

// Every part has an outside for the turned hull (ADR 0080 decision 2), and a
// part with nothing published says so here rather than by a missing name.
func TestEveryPartNamesItsShape(t *testing.T) {
	plain := map[string]bool{
		"rcs-tug": true, "nudge-tug": true, "lunar-relay": true,
		"ground-station-lander": true, "endpoint-station": true, "probe-sat-stage": true,
	}
	_, parts, _, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for id, p := range parts {
		used[p.Shape] = true
		if _, ok := PartShapes[p.Shape]; !ok {
			t.Errorf("part %s names shape %q, which is not in shapes.json", id, p.Shape)
		}
		if (p.Shape == ShapePlain) != plain[id] {
			t.Errorf("part %s has shape %q; on the plain list: %v", id, p.Shape, plain[id])
		}
	}
	for name := range PartShapes {
		if !used[name] {
			t.Errorf("no part uses shape %q", name)
		}
	}
}

func TestShapesAreWellFormed(t *testing.T) {
	hex := regexp.MustCompile(`^#[0-9A-F]{6}$`)
	for name, s := range PartShapes {
		if s.Source == "" {
			t.Errorf("%s: no source", name)
		}
		if n := len(s.Outline); n == 1 || n > 1 && s.Outline[n-1][0] != 1 {
			t.Errorf("%s: the outline does not reach the top of the part: %v", name, s.Outline)
		}
		for i, p := range s.Outline {
			if p[0] < 0 || p[0] > 1 || p[1] < 0 || i > 0 && p[0] < s.Outline[i-1][0] {
				t.Errorf("%s: outline point %d (%v) is out of order or out of range", name, i, p)
			}
		}
		for _, b := range s.Bands {
			if b.From < 0 || b.To > 1 || b.From >= b.To || !hex.MatchString(b.Color) {
				t.Errorf("%s: bad band %+v", name, b)
			}
		}
		engine := false
		for _, p := range s.Pieces {
			engine = engine || p.Engine
			ok := hex.MatchString(p.Color)
			switch p.Kind {
			case PiecePlate:
				ok = ok && p.OutM > p.InM && p.ChordM > 0
			case PieceRound:
				ok = ok && p.Z1 > p.Z0 && p.R0M > 0
			case PieceStrut:
				ok = ok && p.OutM > p.InM && p.R0M > 0 && p.R1M > 0
			default:
				ok = false
			}
			if !ok {
				t.Errorf("%s: bad piece %+v", name, p)
			}
		}
		// An outline that starts above the tail leaves room for a nozzle.
		if len(s.Outline) > 0 && s.Outline[0][0] > 0 && !engine {
			t.Errorf("%s: the hull starts at %v with no engine below it", name, s.Outline[0][0])
		}
	}
}
