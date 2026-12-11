package bodies

import (
	"bytes"
	"encoding/json"
	"testing"
)

// TestHashViewExcludesTexture is the load-bearing save-compat guard for
// ADR 0024: the catalog hash must be identical whether or not bodies
// carry a cosmetic texture block, so adding textures (PR2+) never
// rejects an existing save with ErrCatalogMismatch.
func TestHashViewExcludesTexture(t *testing.T) {
	plain := []System{{
		Name: "Test",
		Bodies: []CelestialBody{
			{ID: "a", Name: "A", MeanRadius: 100},
			{ID: "b", Name: "B", MeanRadius: 200},
		},
	}}
	withTex := []System{{
		Name: "Test",
		Bodies: []CelestialBody{
			{ID: "a", Name: "A", MeanRadius: 100, Texture: &Texture{
				Base:       "#123456",
				Continents: []TextureEllipse{{Lat: 1, Lon: 2, LatR: 3, LonR: 4, Color: "#abcdef"}},
			}},
			{ID: "b", Name: "B", MeanRadius: 200, Texture: &Texture{Base: "#000000"}},
		},
	}}

	a, err := json.Marshal(hashView(plain))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(hashView(withTex))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Errorf("hashView differs with vs. without texture:\n plain: %s\n   tex: %s", a, b)
	}
}

// TestHashViewDoesNotMutateInput confirms hashView copies rather than
// aliases — zeroing texture for the hash must not strip textures off
// the live catalog the renderer reads.
func TestHashViewDoesNotMutateInput(t *testing.T) {
	in := []System{{
		Name:   "Test",
		Bodies: []CelestialBody{{ID: "a", Texture: &Texture{Base: "#123456"}}},
	}}
	_ = hashView(in)
	if in[0].Bodies[0].Texture == nil {
		t.Fatal("hashView zeroed the texture on its input; must copy")
	}
}

// #1077: the air is shown as haze on the disk's edge, in every look. Every
// shipped body with an atmosphere has to carry a limbTint or it shows no air.
func TestEveryShippedAtmosphereBodyHasALimbTint(t *testing.T) {
	systems, err := LoadAll()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, s := range systems {
		for _, b := range s.Bodies {
			if b.Atmosphere == nil {
				continue
			}
			seen++
			if b.Texture == nil || b.Texture.LimbTint == "" {
				t.Errorf("%s/%s has an atmosphere and no limbTint: its edge shows no air", s.Name, b.ID)
			}
		}
	}
	if seen < 7 {
		t.Fatalf("only %d bodies with air found, want the 7 shipped ones: the check is not looking", seen)
	}
}

// ADR 0076: a texture is cosmetic and stays out of the hash, but a map is the
// body's whole surface, so a changed map is a changed catalog.
func TestHashViewCoversMapBytes(t *testing.T) {
	sys := func(sum string) []System {
		return []System{{Name: "T", Bodies: []CelestialBody{{ID: "a", Texture: &Texture{Map: "a.png", Base: "#123456", MapSum: sum}}}}}
	}
	enc := func(s []System) string { b, _ := json.Marshal(hashView(s)); return string(b) }
	if enc(sys("aa")) == enc(sys("bb")) {
		t.Error("hash view is the same for two different map byte sums")
	}
	if enc(sys("aa")) != enc(sys("aa")) {
		t.Error("hash view differs for identical maps")
	}
}
