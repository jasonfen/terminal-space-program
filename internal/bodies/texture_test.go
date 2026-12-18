package bodies

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"
)

func TestTextureValidate(t *testing.T) {
	tests := []struct {
		name    string
		tex     *Texture
		wantErr bool
	}{
		{"nil is valid", nil, false},
		{"empty block is valid", &Texture{}, false},
		{"good full block", &Texture{
			Base:       "#6E5F50",
			Bands:      []TextureBand{{LatMin: -30, LatMax: 30, Color: "#abc"}},
			Continents: []TextureEllipse{{Lat: 15, Lon: 70, LatR: 14, LonR: 18, Color: "#3E7A35"}},
			Craters:    []TextureEllipse{{Lat: -21, Lon: 129, LatR: 3, LonR: 4, Rim: "#fff", Rays: true}},
			Spots:      []TextureEllipse{{Lat: -22, LatR: 8, LonR: 16, Color: "#A03A28"}},
			LimbTint:   "#9DC8FF",
		}, false},
		{"empty color falls back, ok", &Texture{Continents: []TextureEllipse{{LatR: 1, LonR: 1}}}, false},
		{"bad base hex", &Texture{Base: "6E5F50"}, true},
		{"bad base length", &Texture{Base: "#12345"}, true},
		{"bad limb tint", &Texture{LimbTint: "#xyz"}, true},
		{"band empty color", &Texture{Bands: []TextureBand{{LatMin: 0, LatMax: 10}}}, true},
		{"band inverted range", &Texture{Bands: []TextureBand{{LatMin: 30, LatMax: 10, Color: "#fff"}}}, true},
		{"continent zero radius", &Texture{Continents: []TextureEllipse{{Lat: 0, Lon: 0, LatR: 0, LonR: 5, Color: "#fff"}}}, true},
		{"crater bad rim", &Texture{Craters: []TextureEllipse{{LatR: 1, LonR: 1, Rim: "nope"}}}, true},
		{"mask biome bad color", &Texture{Mask: &TextureMask{Biomes: map[string]string{"land": "green"}}}, true},
		{"mask good poly", &Texture{Mask: &TextureMask{
			Biomes: map[string]string{"land": "#4E7A3A"},
			Polys:  []TextureRegion{{Kind: "land", Vertices: []LatLonPair{{0, 0}, {1, 0}, {1, 1}}}},
		}}, false},
		{"mask poly empty kind", &Texture{Mask: &TextureMask{
			Biomes: map[string]string{"land": "#4E7A3A"},
			Polys:  []TextureRegion{{Vertices: []LatLonPair{{0, 0}, {1, 0}, {1, 1}}}},
		}}, true},
		{"mask poly unknown biome", &Texture{Mask: &TextureMask{
			Biomes: map[string]string{"land": "#4E7A3A"},
			Polys:  []TextureRegion{{Kind: "sea", Vertices: []LatLonPair{{0, 0}, {1, 0}, {1, 1}}}},
		}}, true},
		{"mask poly too few vertices", &Texture{Mask: &TextureMask{
			Biomes: map[string]string{"land": "#4E7A3A"},
			Polys:  []TextureRegion{{Kind: "land", Vertices: []LatLonPair{{0, 0}, {1, 0}}}},
		}}, true},
		{"star granulation out of range", &Texture{Star: &TextureStar{Granulation: 2}}, true},
		{"star bad core color", &Texture{Star: &TextureStar{Core: "nope"}}, true},
		{"star granulation ok", &Texture{Star: &TextureStar{Core: "#FFF0C0", Granulation: 0.12, Seed: 42}}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.tex.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidHexColor(t *testing.T) {
	for _, c := range []string{"", "#fff", "#FFFFFF", "#1a2B3c", "#abc"} {
		if !validHexColor(c) {
			t.Errorf("validHexColor(%q) = false, want true", c)
		}
	}
	for _, c := range []string{"fff", "#ff", "#fffff", "#gggggg", "red", "#12 456"} {
		if validHexColor(c) {
			t.Errorf("validHexColor(%q) = true, want false", c)
		}
	}
}

// TestEmbeddedTexturesValidate guards against authoring typos in the
// built-in catalog: every embedded body's texture (once any are
// authored, PR2+) must pass Validate, since the loader only fail-softs
// user overlays — a broken embedded texture should fail CI, not render
// silently flat.
func TestEmbeddedTexturesValidate(t *testing.T) {
	systems, err := loadEmbedded()
	if err != nil {
		t.Fatalf("loadEmbedded: %v", err)
	}
	for _, s := range systems {
		for _, b := range s.Bodies {
			if err := b.Texture.Validate(); err != nil {
				t.Errorf("%s/%s: invalid embedded texture: %v", s.Name, b.ID, err)
			}
		}
	}
}

// pngBytes encodes img for the loader tests.
func pngBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// ADR 0076: a missing or malformed map fails the load with an error that names
// the body and the file, never a blank planet.
func TestAttachMapsFailsLoudly(t *testing.T) {
	pal := color.Palette{color.RGBA{1, 2, 3, 255}, color.RGBA{4, 5, 6, 255}}
	good := pngBytes(t, image.NewPaletted(image.Rect(0, 0, 8, 4), pal))
	for _, c := range []struct {
		name string
		fs   fstest.MapFS
	}{
		{"missing", fstest.MapFS{}},
		{"garbage", fstest.MapFS{"systems/maps/x.png": {Data: []byte("not a png")}}},
		{"not paletted", fstest.MapFS{"systems/maps/x.png": {Data: pngBytes(t, image.NewRGBA(image.Rect(0, 0, 8, 4)))}}},
		{"not 2:1", fstest.MapFS{"systems/maps/x.png": {Data: pngBytes(t, image.NewPaletted(image.Rect(0, 0, 8, 5), pal))}}},
	} {
		systems := []System{{Name: "T", Bodies: []CelestialBody{{ID: "rock", Texture: &Texture{Map: "x.png"}}}}}
		err := attachMaps(c.fs, systems)
		if !errors.Is(err, ErrBadMap) || !strings.Contains(err.Error(), "rock") || !strings.Contains(err.Error(), "x.png") {
			t.Errorf("%s: err = %v, want ErrBadMap naming rock and x.png", c.name, err)
		}
	}
	systems := []System{{Name: "T", Bodies: []CelestialBody{{ID: "rock", Texture: &Texture{Map: "x.png"}}}}}
	if err := attachMaps(fstest.MapFS{"systems/maps/x.png": {Data: good}}, systems); err != nil {
		t.Fatalf("good map: %v", err)
	}
	tx := systems[0].Bodies[0].Texture
	if tx.MapImg == nil || tx.MapImg.Bounds().Dx() != 8 || tx.MapSum == "" {
		t.Errorf("good map not attached: %+v", tx)
	}
	for _, bad := range []string{"../x.png", "a/b.png", ""} { // a path, not a name, is refused
		sys := []System{{Name: "T", Bodies: []CelestialBody{{ID: "rock", Texture: &Texture{Map: bad}}}}}
		if bad != "" && !errors.Is(attachMaps(fstest.MapFS{}, sys), ErrBadMap) {
			t.Errorf("map name %q accepted", bad)
		}
	}
}

// Earth, the Moon and Mars ship a 2048 x 1024 map; no other body does; a user
// overlay naming a map has none to load, so Validate refuses it.
func TestEmbeddedMapsLoad(t *testing.T) {
	systems, err := loadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, s := range systems {
		for _, b := range s.Bodies {
			if b.Texture == nil || b.Texture.Map == "" {
				continue
			}
			got[b.ID] = true
			w := 2048
			if b.ID == "earth" { // four times the texels (ADR 0080 decision 6)
				w = 4096
			}
			if m := b.Texture.MapImg; m == nil || m.Bounds().Dx() != w || m.Bounds().Dy() != w/2 {
				t.Errorf("%s: map not loaded at %dx%d", b.ID, w, w/2)
			}
		}
	}
	for _, id := range []string{"earth", "moon", "mars"} {
		if !got[id] {
			t.Errorf("%s has no map", id)
		}
	}
	for _, s := range systems { // and their relief (ADR 0080 decision 8)
		for _, b := range s.Bodies {
			if !got[b.ID] {
				continue
			}
			if m := b.Texture.ReliefImg; m == nil || m.Bounds().Dx() != 1920 || m.Bounds().Dy() != 960 || b.Texture.ReliefStep <= 0 {
				t.Errorf("%s: relief not loaded at 1920x960 with a step", b.ID)
			}
		}
	}
	if len(got) != 3 {
		t.Errorf("maps on %v, want exactly earth, moon, mars", got)
	}
	if err := (&Texture{Map: "earth.png"}).Validate(); err == nil {
		t.Error("an overlay texture naming a map validated")
	}
}
