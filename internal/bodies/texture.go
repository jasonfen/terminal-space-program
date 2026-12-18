package bodies

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"strings"
	"sync"
)

// Texture is the optional data-driven surface-texture spec for a body
// (ADR 0024). It replaces the hardcoded per-body Go shaders in
// internal/render: a single generic engine consumes this block, so any
// system — including user overlays in $XDG_CONFIG_HOME — can be
// textured, which the old `switch b.ID` model structurally could not.
//
// The spec carries *typed* feature kinds rather than one flat list, so
// each kind can render kind-specific detail. The presence of a kind
// selects the look; an empty block (or a body with no Texture at all)
// renders as a flat base-color disk.
//
// PR1 (this slice) renders the ellipse kinds (continents / craters /
// spots) and bands. The mask / limb-tint / star kinds are carried in
// the schema from PR1 — so the field round-trips through JSON and is
// covered by the catalog-hash exclusion (see catalog.go) — but are
// consumed by the engine starting in PR3 (ADR 0024 rollout).
//
// Texture is excluded from bodies.CatalogHash: it is cosmetic, not
// semantic, so it must never bump the hash and reject existing saves.
type Texture struct {
	// Map names an embedded equirectangular paletted PNG under systems/maps
	// (ADR 0076): longitude -180..180 left to right, latitude 90..-90 top to
	// bottom. When set, the engine paints each pixel from the map and the
	// shape kinds are not used. Embedded bodies only (a user overlay cannot
	// ship a map, so Validate rejects one there).
	Map string `json:"map,omitempty"`

	// MapImg and MapSum are the decoded map and the sha256 of its PNG bytes,
	// filled by the embedded loader. Never serialised.
	MapImg *image.Paletted `json:"-"`
	MapSum string          `json:"-"`

	// Pattern puts the invented light and dark ground on the map's classes
	// up close (ADR 0080 decision 6), the first class as calm sea. A map
	// body only: without Map it does nothing.
	Pattern bool `json:"pattern,omitempty"`

	// Relief names an embedded height map under systems/maps (ADR 0080
	// decision 8): equirectangular like Map, grey, each level ReliefStep
	// metres above the last (tools/genheights). Shading only: the ground
	// stays a ball. ReliefImg is the decoded map, filled by the loader.
	// Clouds puts the invented drifting clouds over the map (ADR 0080
	// decision 7). A map body only.
	Clouds bool `json:"clouds,omitempty"`

	Relief     string      `json:"relief,omitempty"`
	ReliefStep float64     `json:"reliefStep,omitempty"`
	ReliefImg  *image.Gray `json:"-"`

	// Base is the disk's underlying surface color (hex, e.g. "#6E5F50").
	// Empty falls back to the body's Color.
	Base string `json:"base,omitempty"`

	// Bands are latitude sweeps for gas/ice giants — ordered, first
	// match wins per pixel.
	Bands []TextureBand `json:"bands,omitempty"`

	// Continents are filled ellipse features (maria, albedo regions,
	// land masses). Layered in table order — last match wins.
	Continents []TextureEllipse `json:"continents,omitempty"`

	// Craters are ellipse features with optional rim + rayed ejecta —
	// rendered on top of continents/bands. Last match wins.
	Craters []TextureEllipse `json:"craters,omitempty"`

	// Spots are storm/feature ellipses (e.g. a Great Red Spot)
	// layered over bands. Last match wins.
	Spots []TextureEllipse `json:"spots,omitempty"`

	// Mask is the Earth-class polygon land/ocean/biome mask kind.
	// Carried from PR1; rendered starting PR3.
	Mask *TextureMask `json:"mask,omitempty"`

	// LimbTint is an atmospheric-halo color painted over the outer
	// ring of the disk (hex). Carried from PR1; rendered starting PR3.
	LimbTint string `json:"limbTint,omitempty"`

	// Star is the self-luminous star-surface kind (limb darkening +
	// granulation, light-source exempt). Carried from PR1; rendered
	// starting PR3.
	Star *TextureStar `json:"star,omitempty"`
}

// TextureBand is a latitude sweep: every pixel whose body-latitude is
// in [LatMin, LatMax) takes Color.
type TextureBand struct {
	LatMin float64 `json:"latMin"`
	LatMax float64 `json:"latMax"`
	Color  string  `json:"color"`
}

// TextureEllipse is a lat/lon-axis-aligned ellipse feature. Lat/Lon is
// the center (degrees); LatR/LonR are the semi-axes along latitude and
// longitude (degrees). Color fills the ellipse. For craters, Rim (when
// set) colors the outer ring and Rays marks bright ejecta.
type TextureEllipse struct {
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	LatR  float64 `json:"latR"`
	LonR  float64 `json:"lonR"`
	Color string  `json:"color,omitempty"`
	Rim   string  `json:"rim,omitempty"`
	Rays  bool    `json:"rays,omitempty"`
}

// TextureMask is the Earth-class polygon land/ocean mask kind. Polys
// is a list of named regions (land / desert / ice) given as polygon
// vertex lists; Biomes maps a region kind to a hex color. Carried in
// the schema from PR1; the engine consumes it starting PR3.
type TextureMask struct {
	Polys  []TextureRegion   `json:"polys,omitempty"`
	Biomes map[string]string `json:"biomes,omitempty"`
}

// TextureRegion is one named polygon in a TextureMask.
type TextureRegion struct {
	Kind     string       `json:"kind,omitempty"`
	Vertices []LatLonPair `json:"vertices,omitempty"`
}

// LatLonPair is a single (lat, lon) vertex in degrees.
type LatLonPair struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// TextureStar is the self-luminous star-surface kind: concentric
// limb darkening (bright Core → Surface → darker Limb) with optional
// granulation jitter and sunspots. A body carrying a Star block is
// exempt from day/night shading — it is the light source. Core /
// Surface / Limb are hex colors; empty ones derive from the body's
// Color. Granulation is the surface mottling amplitude (0..1); Seed
// makes the (deterministic) granulation pattern reproducible. Spot is
// the sunspot color; spot *positions* are taken from the texture's
// Spots ellipses.
type TextureStar struct {
	Core        string  `json:"core,omitempty"`
	Surface     string  `json:"surface,omitempty"`
	Limb        string  `json:"limb,omitempty"`
	Spot        string  `json:"spot,omitempty"`
	Granulation float64 `json:"granulation,omitempty"`
	Seed        int64   `json:"seed,omitempty"`
}

// Validate reports the first structural problem in a texture spec, or
// nil when it is renderable. It is intentionally lenient: an empty
// block is valid (flat disk), and absent colors fall back at render
// time. It flags only the cases that would otherwise render as silent
// garbage — malformed hex colors, non-positive ellipse radii, and
// inverted band ranges. Used by the loader to fail-soft on user-overlay
// systems (warn + drop the texture → flat disk) rather than hard-error.
func (t *Texture) Validate() error {
	if t == nil {
		return nil
	}
	if t.Map != "" && t.MapImg == nil {
		return fmt.Errorf("texture: map %q is not available (maps ship only in the embedded catalog)", t.Map)
	}
	if t.Relief != "" && t.ReliefImg == nil {
		return fmt.Errorf("texture: relief %q is not available (maps ship only in the embedded catalog)", t.Relief)
	}
	if !validHexColor(t.Base) {
		return fmt.Errorf("texture: invalid base color %q", t.Base)
	}
	if !validHexColor(t.LimbTint) {
		return fmt.Errorf("texture: invalid limbTint color %q", t.LimbTint)
	}
	for i, b := range t.Bands {
		if !validHexColor(b.Color) || b.Color == "" {
			return fmt.Errorf("texture: band %d has invalid color %q", i, b.Color)
		}
		if b.LatMin >= b.LatMax {
			return fmt.Errorf("texture: band %d has latMin %g >= latMax %g", i, b.LatMin, b.LatMax)
		}
	}
	for kind, set := range map[string][]TextureEllipse{
		"continent": t.Continents,
		"crater":    t.Craters,
		"spot":      t.Spots,
	} {
		for i, e := range set {
			if e.LatR <= 0 || e.LonR <= 0 {
				return fmt.Errorf("texture: %s %d has non-positive radius (latR %g, lonR %g)", kind, i, e.LatR, e.LonR)
			}
			if !validHexColor(e.Color) || !validHexColor(e.Rim) {
				return fmt.Errorf("texture: %s %d has invalid color %q / rim %q", kind, i, e.Color, e.Rim)
			}
		}
	}
	if t.Mask != nil {
		for kind, c := range t.Mask.Biomes {
			if !validHexColor(c) || c == "" {
				return fmt.Errorf("texture: mask biome %q has invalid color %q", kind, c)
			}
		}
		for i, region := range t.Mask.Polys {
			if region.Kind == "" {
				return fmt.Errorf("texture: mask poly %d has empty kind", i)
			}
			if _, ok := t.Mask.Biomes[region.Kind]; !ok {
				return fmt.Errorf("texture: mask poly %d kind %q has no biome color", i, region.Kind)
			}
			if len(region.Vertices) < 3 {
				return fmt.Errorf("texture: mask poly %d (%s) has %d vertices, need >= 3", i, region.Kind, len(region.Vertices))
			}
		}
	}
	if t.Star != nil {
		if t.Star.Granulation < 0 || t.Star.Granulation > 1 {
			return fmt.Errorf("texture: star granulation %g out of [0,1]", t.Star.Granulation)
		}
		for name, c := range map[string]string{"core": t.Star.Core, "surface": t.Star.Surface, "limb": t.Star.Limb, "spot": t.Star.Spot} {
			if !validHexColor(c) {
				return fmt.Errorf("texture: star %s has invalid color %q", name, c)
			}
		}
	}
	return nil
}

// validHexColor reports whether s is empty (allowed — falls back) or a
// "#rgb" / "#rrggbb" hex color. ANSI names/indices are intentionally
// not accepted in the texture schema; textures speak hex.
func validHexColor(s string) bool {
	if s == "" {
		return true
	}
	if s[0] != '#' || (len(s) != 4 && len(s) != 7) {
		return false
	}
	for _, c := range s[1:] {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

// ErrBadMap marks a missing or malformed texture map.
var ErrBadMap = errors.New("bad texture map")

var (
	mapCacheMu sync.Mutex
	mapCache   = map[string]image.Image{} // by sha256 of the PNG bytes
)

// attachMaps loads and decodes every texture map and relief map the systems
// name from systems/maps in fsys. A map must be a paletted PNG and a relief
// map a grey one, both 2:1; any other state is a hard error naming the body
// and the file, so a broken map can never ship as a blank planet. Decoded maps
// are shared read-only.
func attachMaps(fsys fs.FS, systems []System) error {
	for _, s := range systems {
		for _, b := range s.Bodies {
			t := b.Texture
			if t == nil {
				continue
			}
			if t.Map != "" {
				img, sum, err := loadMap(fsys, b.ID, t.Map)
				if err != nil {
					return err
				}
				p, ok := img.(*image.Paletted)
				if !ok {
					return fmt.Errorf("%w: body %s, map %q: not a paletted PNG", ErrBadMap, b.ID, t.Map)
				}
				t.MapImg, t.MapSum = p, sum
			}
			if t.Relief != "" {
				img, _, err := loadMap(fsys, b.ID, t.Relief)
				if err != nil {
					return err
				}
				g, ok := img.(*image.Gray)
				if !ok || t.ReliefStep <= 0 {
					return fmt.Errorf("%w: body %s, relief %q: want a grey PNG and a reliefStep above 0", ErrBadMap, b.ID, t.Relief)
				}
				t.ReliefImg = g
			}
		}
	}
	return nil
}

func loadMap(fsys fs.FS, body, name string) (image.Image, string, error) {
	fail := func(err error) error {
		return fmt.Errorf("%w: body %s, map %q: %v", ErrBadMap, body, name, err)
	}
	if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return nil, "", fail(errors.New("map must be a file name under systems/maps"))
	}
	data, err := fs.ReadFile(fsys, "systems/maps/"+name)
	if err != nil {
		return nil, "", fail(err)
	}
	h := sha256.Sum256(data)
	sum := hex.EncodeToString(h[:])
	mapCacheMu.Lock()
	img := mapCache[sum]
	mapCacheMu.Unlock()
	if img == nil {
		if img, err = png.Decode(bytes.NewReader(data)); err != nil {
			return nil, "", fail(err)
		}
		if w, h := img.Bounds().Dx(), img.Bounds().Dy(); w < 2 || w != 2*h {
			return nil, "", fail(fmt.Errorf("size %dx%d is not 2:1", w, h))
		}
		mapCacheMu.Lock()
		mapCache[sum] = img
		mapCacheMu.Unlock()
	}
	return img, sum, nil
}
