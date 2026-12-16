package render

import (
	"testing"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
)

// solCatalogBody fetches a body from the embedded Sol system by id.
// The per-body texture data lives in sol.json (ADR 0024 PR4), so tests
// that exercise textured Sol bodies load the real catalog rather than
// constructing a bare body — a bare CelestialBody{ID:"earth"} carries
// no Texture and renders flat.
func solCatalogBody(t *testing.T, id string) bodies.CelestialBody {
	t.Helper()
	systems, err := bodies.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	for _, s := range systems {
		if s.Name != "Sol" {
			continue
		}
		for _, b := range s.Bodies {
			if b.ID == id {
				return b
			}
		}
	}
	t.Fatalf("Sol body %q not found", id)
	return bodies.CelestialBody{}
}

func TestBodyHasTextureGate(t *testing.T) {
	earth := solCatalogBody(t, "earth")
	mars := solCatalogBody(t, "mars")
	jupiter := solCatalogBody(t, "jupiter")
	// Venus carries no texture block (not among the 12 migrated bodies).
	venus := solCatalogBody(t, "venus")

	if BodyHasTexture(earth, EarthTextureMinRadius-1) {
		t.Error("Earth below threshold should not use texture")
	}
	if !BodyHasTexture(earth, EarthTextureMinRadius) {
		t.Error("Earth at threshold should use texture")
	}
	if !BodyHasTexture(earth, 64) {
		t.Error("Earth at large radius should use texture")
	}
	if !BodyHasTexture(mars, 64) {
		t.Error("Mars should use texture")
	}
	if !BodyHasTexture(jupiter, 64) {
		t.Error("Jupiter should use texture")
	}
	if BodyHasTexture(venus, 64) {
		t.Error("Venus should not use texture (no texture block)")
	}
}

// A lit pixel is its surface colour darkened by the light at that same pixel
// (#1118: the shader places each pixel once and uses the place for both). The
// two are compared pixel for pixel over map, shape and flat bodies, a disc and
// the ground at surface zoom, and views that include the pole-on one, where the
// longitude is undefined and the two halves must still agree on which pixel is
// which.
func TestLitShaderIsSurfaceThenLight(t *testing.T) {
	venus := solCatalogBody(t, "venus") // no texture: the flat lit path
	n, shaded := 0, 0
	for _, id := range []string{"earth", "moon", "europa", "venus"} {
		b := solCatalogBody(t, id)
		for _, view := range [][4]float64{{0, 0, 0, 1}, {23.4, -30, 1, 0}, {-67, 170, 0.6, 0.8}, {90, 0, 0, 1}} {
			subLat, subLon, upX, upY := view[0], view[1], view[2], view[3]
			for _, light := range []*SolarLight{
				{SubSolarLatDeg: subLat, SubSolarLonDeg: subLon, EclipseFactor: 1},
				{SubSolarLatDeg: 10, SubSolarLonDeg: subLon + 88, EclipseFactor: 1, NightFloor: NightFloorSolid},
				{SubSolarLatDeg: -20, SubSolarLonDeg: subLon + 180, EclipseFactor: 0.3},
			} {
				for _, r := range []int{0, BodyTextureMinRadius, 40, 3000} {
					lit := DiskShader(b, r, subLat, subLon, upX, upY, light, true)
					bare := TextureFor(b, r, subLat, subLon, upX, upY, nil)
					if r < FlatLitMinRadius {
						if lit != nil {
							t.Fatalf("%s r=%d: a disk too small to light got a shader", id, r)
						}
						continue
					}
					for dy := -min(r, 70); dy <= min(r, 70); dy += 3 {
						for dx := -min(r, 130); dx <= min(r, 130); dx += 3 {
							surface := ColorFor(venus)
							if haze := AtmosphereHazeColor(venus); id != "venus" {
								surface = bare(dx, dy, r)
							} else if haze != "" && inLimbRing(dx, dy, r) {
								surface = haze
							}
							want := Shade(surface, light.FactorAt(dx, dy, r, subLat, subLon, upX, upY))
							if got := lit(dx, dy, r); got != want {
								t.Fatalf("%s r=%d view %v light %+v pixel (%d,%d): lit %q, surface %q then light gives %q", id, r, view, *light, dx, dy, got, surface, want)
							}
							n++
							if want != surface {
								shaded++
							}
						}
					}
				}
			}
		}
	}
	// The comparison must have seen both lit-as-is and darkened pixels.
	if n < 100000 || shaded < n/10 || shaded > n*9/10 {
		t.Fatalf("compared %d pixels, %d darkened: the sample does not cover day and night", n, shaded)
	}
}
