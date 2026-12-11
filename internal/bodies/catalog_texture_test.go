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

// ADR 0076 wanted the catalog hash to cover map bytes. It does not: Earth, the
// Moon and Mars would then hash differently from every committed save fixture and
// every player's save, rejecting them all (ErrCatalogMismatch). A map is cosmetic
// like the shapes it replaced, so the hash must ignore it, same as any texture.
func TestHashViewIgnoresMapBytes(t *testing.T) {
	sys := func(tex *Texture) []System {
		return []System{{Name: "T", Bodies: []CelestialBody{{ID: "a", Texture: tex}}}}
	}
	enc := func(s []System) string { b, _ := json.Marshal(hashView(s)); return string(b) }
	plain := enc(sys(nil))
	for _, tex := range []*Texture{{Map: "a.png", MapSum: "aa"}, {Map: "a.png", MapSum: "bb"}} {
		if enc(sys(tex)) != plain {
			t.Errorf("hash view changes with map %+v", tex)
		}
	}
}
