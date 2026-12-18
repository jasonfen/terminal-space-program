package render

import (
	"math"
	"testing"
	"time"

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
					if id == "earth" && r == 3000 {
						continue // Earth's ground pattern is on there: ground_pattern_test.go
					}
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

// The chase view's ground (SurfaceShader, by direction) is the map's
// (DiskShader, by disk pixel): the same colour at the same place, at any time,
// far out and close enough for Earth's ground pattern, with the relief on, and
// far out with Earth's clouds (close in the map hides them and the chase view
// does not, so there they are off).
func TestSurfaceShaderMatchesTheDisk(t *testing.T) {
	for _, r := range []int{60, 6000} {
		for _, id := range []string{"earth", "moon", "mars", "titan"} {
			b := solCatalogBody(t, id)
			for _, hours := range []int{0, 7, 1000} {
				at := time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC).Add(time.Duration(hours) * time.Hour)
				cam := normalize(Vec3{0.6, -0.5, 0.4})
				ssLat, ssLon := SubObserverPointDeg(b, at, Vec3{0.2, 0.9, 0.1}, Vec3{})
				light := &SolarLight{SubSolarLatDeg: ssLat, SubSolarLonDeg: ssLon, EclipseFactor: 1, Detail: true, Time: at}
				n := BodyRotationAxisWorld(b)
				up := normalize(add(n, scale(cam, -dot(n, cam))))
				right := cross(up, cam)
				lat, lon := SubObserverPointDeg(b, at, cam, Vec3{})
				tx := b.Texture
				if tx == nil {
					tx = &bodies.Texture{}
				}
				clouds := tx.Clouds
				tx.Clouds = clouds && r < 1000
				disk := DiskShader(b, r, lat, lon, 0, 1, light, true)
				ground := SurfaceShader(b, at, light)
				tx.Clouds = clouds
				// Even steps from an even edge: the disk lights each 2x2 dots at
				// its top-left one, which is then the dot compared.
				bad, all, step := 0, 0, max(4, r/20)&^1
				for dy := -r; dy <= r; dy += step {
					for dx := -r; dx <= r; dx += step {
						x, y := float64(dx)/float64(r), -float64(dy)/float64(r)
						if x*x+y*y > 0.85 { // inside the haze ring
							continue
						}
						p := add(add(scale(right, x), scale(up, y)), scale(cam, math.Sqrt(1-x*x-y*y)))
						all++
						if disk(dx, dy, r) != ground(p, b.RadiusMeters()/float64(r)) {
							bad++
						}
					}
				}
				if bad*100 > all { // a dot on a border or a shade step may round the other way
					t.Errorf("%s at %d dots radius after %d h: %d of %d dots differ from the map's disk", id, r, hours, bad, all)
				}
			}
		}
	}
}
