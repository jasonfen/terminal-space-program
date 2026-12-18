//go:build ignore

// genmaps regenerates the embedded surface maps (ADR 0076) from the public
// source images. Run `go run tools/genmaps/main.go -h` for usage. The ignore tag
// keeps packagers that build ./... (nixpkgs) from installing it. Sources:
//
//	earth: NASA Earth Observatory, Blue Marble (public domain, credit NASA)
//	  https://upload.wikimedia.org/wikipedia/commons/4/4d/Whole_world_-_land_and_oceans.jpg (8192x4096)
//	moon:  NASA SVS / LRO CGI Moon Kit lroc_color_poles_2k (public domain, credit NASA)
//	  https://svs.gsfc.nasa.gov/vis/a000000/a004700/a004720/lroc_color_poles_2k.tif
//	  (stdlib has no TIFF reader: convert first, e.g. `sips -s format png src.tif --out src.png`)
//	mars:  USGS Astrogeology, Viking MDIM 2.1 colour mosaic (public domain)
//	  https://commons.wikimedia.org/wiki/Special:FilePath/Mars_Viking_MDIM21_1km_plus_poles.jpg?width=4096
//	  (the left 2:1 part is the equirectangular map; the polar insets are cropped off)
//
// Each source is box-averaged down to 2048x1024 (earth: 4096x2048 from the full 8192x4096,
// ADR 0080; use the original file, not the ?width link, which stops at 3840), every texel is snapped to the
// nearest class anchor, the class's game colour is written, and a majority
// filter removes speckle. Output is a paletted PNG, longitude -180..180 left to
// right, latitude 90..-90 top to bottom.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"log"
	"os"
	"strings"
)

// outW is the default map width; earth uses earthW (ADR 0080 decision 6).
const outW, earthW = 2048, 4096

type class struct {
	out     string   // the game colour written to the map
	anchors []string // source colours that snap to it
}

// Tables are tuned per body; passes is the number of 3x3 majority passes.
var tables = map[string]struct {
	classes  []class
	passes   int
	southIce float64 // earth: land south of this latitude is ice (Antarctica reads grey in the photo)
	radius   int     // majority window is (2r+1)^2; 0 means 1
}{
	"earth": {passes: 2, southIce: -60, classes: []class{
		{"#1F5F94", []string{"#0B0A32", "#1A2A6A", "#2E7E8C"}},
		{"#5C8C4A", []string{"#1E360A", "#283F0A", "#6D653F"}},
		{"#C8A06A", []string{"#F7EBAB", "#F6D09B", "#8B6243", "#B7B1A6", "#9A9790", "#CFC8B8"}},
		{"#E5EEF6", []string{"#FDFDFD"}},
	}},
	"moon": {passes: 2, classes: []class{
		{"#4A4A55", []string{"#3E3F3D", "#55554F"}},
		{"#BFB8AA", []string{"#8E8C86", "#99968F"}},
		{"#EFEAE0", []string{"#CDD0CC"}},
	}},
	"mars": {passes: 3, radius: 2, classes: []class{
		{"#7A3422", []string{"#404151", "#55474E"}},
		{"#B7553A", []string{"#6E5654", "#7A5D58", "#805F57"}},
		{"#D9A07A", []string{"#9A807D", "#AEA1A7"}},
		{"#F0E8E0", []string{"#E0DCDC"}},
	}},
}

func main() {
	body := flag.String("body", "", "earth, moon or mars")
	in := flag.String("in", "", "source image (png or jpeg)")
	out := flag.String("out", "", "output paletted png")
	width := flag.Int("w", 0, "output width, height half of it (default: earth 4096, others 2048)")
	flag.Parse()
	t, ok := tables[*body]
	if !ok || *in == "" || *out == "" {
		flag.Usage()
		os.Exit(2)
	}
	f, err := os.Open(*in)
	if err != nil {
		log.Fatal(err)
	}
	src, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		log.Fatal(err)
	}
	b := src.Bounds()
	if *body == "mars" { // keep the left 2:1 part: the right is polar insets
		b = image.Rect(b.Min.X, b.Min.Y, b.Min.X+2*b.Dy(), b.Max.Y)
	}
	var pal color.Palette
	var anchorRGB [][3]float64
	var anchorClass []int
	for ci, c := range t.classes {
		pal = append(pal, hex(c.out))
		for _, a := range c.anchors {
			r, g, bl, _ := hex(a).RGBA()
			anchorRGB = append(anchorRGB, [3]float64{float64(r >> 8), float64(g >> 8), float64(bl >> 8)})
			anchorClass = append(anchorClass, ci)
		}
	}
	w := *width
	if w == 0 {
		w = outW
		if *body == "earth" {
			w = earthW
		}
	}
	h := w / 2
	idx := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			x0 := b.Min.X + x*b.Dx()/w
			x1 := max(b.Min.X+(x+1)*b.Dx()/w, x0+1)
			y0 := b.Min.Y + y*b.Dy()/h
			y1 := max(b.Min.Y+(y+1)*b.Dy()/h, y0+1)
			var sr, sg, sb, n float64
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					r, g, bl, _ := src.At(xx, yy).RGBA()
					sr, sg, sb, n = sr+float64(r>>8), sg+float64(g>>8), sb+float64(bl>>8), n+1
				}
			}
			sr, sg, sb = sr/n, sg/n, sb/n
			best, bd := 0, 1e18
			for i, a := range anchorRGB {
				d := (a[0]-sr)*(a[0]-sr) + (a[1]-sg)*(a[1]-sg) + (a[2]-sb)*(a[2]-sb)
				if d < bd {
					best, bd = i, d
				}
			}
			idx[y*w+x] = uint8(anchorClass[best])
		}
	}
	if t.southIce != 0 { // class 0 is ocean, the last class is ice
		for y := 0; y < h; y++ {
			if 90-(float64(y)+0.5)*180/float64(h) < t.southIce {
				for x := 0; x < w; x++ {
					if idx[y*w+x] != 0 {
						idx[y*w+x] = uint8(len(pal) - 1)
					}
				}
			}
		}
		// Ice within 58 degrees of the equator is Sahara/Arabia glare, not ice.
		for y := 0; y < h; y++ {
			if lat := 90 - (float64(y)+0.5)*180/float64(h); lat > -58 && lat < 58 {
				for x := 0; x < w; x++ {
					if idx[y*w+x] == uint8(len(pal)-1) {
						idx[y*w+x] = 2
					}
				}
			}
		}
	}
	for p := 0; p < t.passes; p++ {
		idx = majority(idx, w, h, len(pal), max(t.radius, 1))
	}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	copy(img.Pix, idx)
	o, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(o, img); err != nil {
		log.Fatal(err)
	}
	o.Close()
	st, _ := os.Stat(*out)
	fmt.Printf("%s %dx%d %d classes %d bytes\n", *out, w, h, len(pal), st.Size())
}

// majority is a (2r+1)x(2r+1) mode filter, wrapping in longitude; ties keep the centre.
func majority(idx []uint8, w, h, n, r int) []uint8 {
	out := make([]uint8, len(idx))
	cnt := make([]int, n)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			clear(cnt)
			for dy := -r; dy <= r; dy++ {
				yy := y + dy
				if yy < 0 || yy >= h {
					continue
				}
				for dx := -r; dx <= r; dx++ {
					cnt[idx[yy*w+(x+dx+w)%w]]++
				}
			}
			best := idx[y*w+x]
			for i, c := range cnt {
				if c > cnt[best] {
					best = uint8(i)
				}
			}
			out[y*w+x] = best
		}
	}
	return out
}

func hex(s string) color.RGBA {
	var r, g, b uint8
	if _, err := fmt.Sscanf(strings.ToUpper(s), "#%02X%02X%02X", &r, &g, &b); err != nil {
		log.Fatalf("bad colour %q", s)
	}
	return color.RGBA{r, g, b, 255}
}
