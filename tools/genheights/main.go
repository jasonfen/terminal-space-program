//go:build ignore

// genheights makes the relief height maps (ADR 0080 decision 8) under
// internal/bodies/systems/maps: equirectangular 8-bit grey PNGs, longitude
// -180..180 left to right, latitude 90..-90 top to bottom, each value the
// height above the lowest point in steps of -step metres (the body's
// reliefStep in its texture). Sources (public domain):
//
//	moon:  NASA SVS CGI Moon Kit, LOLA ldem_16_uint.tif (5760x2880, uint16 half-metres
//	       offset by +20,000, so 10 km under the 1737.4 km sphere)
//	  https://assets.science.nasa.gov/content/dam/science/cds/svs/a000000/a004700/a004720/ldem_16_uint.tif
//	mars:  MGS MOLA MEGDR 16 px/deg, megt90n000eb.img (5760x2880, MSB int16 m, lon 0..360)
//	  https://pds-geosciences.wustl.edu/mgs/mgs-m-mola-5-megdr-l3-v1/mgsl_300x/meg016/megt90n000eb.img
//	earth: NOAA ETOPO5 ETOPO5.DOS (4320x2160, LSB int16 m, lon 0..360)
//	  https://www.ngdc.noaa.gov/mgg/global/relief/ETOPO5/TOPO/ETOPO5/ETOPO5.DOS
//
// Each source is box-averaged down to the output width. 256 steps cover each
// body (moon 80 m, mars 120 m, earth 30 m); shading cannot tell them from 1 m
// at a texel of 3 km or more, and they pack to a fifth of 16 bits. Earth's sea
// floor is flattened to sea level: relief is drawn on land only.
//
//	go run tools/genheights/main.go -body moon -in ldem_16_uint.tif -out internal/bodies/systems/maps/moon-height.png
package main

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"os"
)

func main() {
	body := flag.String("body", "", "moon, mars or earth")
	in := flag.String("in", "", "source file")
	out := flag.String("out", "", "output PNG")
	w := flag.Int("w", 1920, "output width, height half of it")
	step := flag.Float64("step", 0, "metres a step (default: moon 80, mars 120, earth 30)")
	flag.Parse()
	src, sw, sh, err := load(*body, *in)
	if err != nil {
		log.Fatal(err)
	}
	if *step == 0 {
		*step = map[string]float64{"moon": 80, "mars": 120, "earth": 30}[*body]
	}
	ow, oh := *w, *w/2
	hs := make([]float64, ow*oh)
	lo, hi := math.Inf(1), math.Inf(-1)
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			s, n := 0.0, 0
			for yy := y * sh / oh; yy < (y+1)*sh/oh; yy++ {
				for xx := x * sw / ow; xx < (x+1)*sw/ow; xx++ {
					s += src[yy*sw+xx]
					n++
				}
			}
			h := s / float64(n)
			if *body == "earth" {
				h = max(h, 0)
			}
			lo, hi = math.Min(lo, h), math.Max(hi, h)
			hs[y*ow+x] = h
		}
	}
	if (hi-lo) / *step > 255 {
		log.Fatalf("%.0f to %.0f m does not fit 256 steps of %v m", lo, hi, *step)
	}
	img := image.NewGray(image.Rect(0, 0, ow, oh))
	for i, h := range hs {
		img.Pix[i] = uint8(math.Round((h - lo) / *step))
	}
	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(f, img); err != nil {
		log.Fatal(err)
	}
	f.Close()
	st, _ := os.Stat(*out)
	fmt.Printf("%s %dx%d heights %.0f to %.0f m in %v m steps, %d bytes\n", *out, ow, oh, lo, hi, *step, st.Size())
}

// load returns heights in metres, row-major, longitude -180..180.
func load(body, path string) ([]float64, int, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, 0, err
	}
	switch body {
	case "moon":
		v, w, h, err := tiffU16(data)
		if err != nil {
			return nil, 0, 0, err
		}
		out := make([]float64, len(v))
		for i, x := range v {
			out[i] = float64(x)*0.5 - 10000
		}
		return out, w, h, nil
	case "mars", "earth":
		w, h, order := 5760, 2880, binary.ByteOrder(binary.BigEndian)
		if body == "earth" {
			w, h, order = 4320, 2160, binary.LittleEndian
		}
		if len(data) != w*h*2 {
			return nil, 0, 0, fmt.Errorf("%s: %d bytes, want %d", path, len(data), w*h*2)
		}
		out := make([]float64, w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ { // the source starts at 0E: turn it to start at 180W
				out[y*w+(x+w/2)%w] = float64(int16(order.Uint16(data[2*(y*w+x):])))
			}
		}
		return out, w, h, nil
	}
	return nil, 0, 0, fmt.Errorf("unknown body %q", body)
}

// tiffU16 reads an uncompressed one-sample 16-bit little-endian TIFF.
func tiffU16(d []byte) ([]uint16, int, int, error) {
	if len(d) < 8 || string(d[:4]) != "II*\x00" {
		return nil, 0, 0, errors.New("not a little-endian TIFF")
	}
	le := binary.LittleEndian
	ifd := le.Uint32(d[4:])
	n := int(le.Uint16(d[ifd:]))
	var w, h, bits, comp, spp int
	var offs, counts []int
	val := func(e []byte) []int {
		typ, cnt := le.Uint16(e[2:]), int(le.Uint32(e[4:]))
		size := map[uint16]int{3: 2, 4: 4}[typ]
		p := e[8:12]
		if size*cnt > 4 {
			p = d[le.Uint32(e[8:]):]
		}
		out := make([]int, cnt)
		for i := range out {
			if size == 2 {
				out[i] = int(le.Uint16(p[2*i:]))
			} else {
				out[i] = int(le.Uint32(p[4*i:]))
			}
		}
		return out
	}
	for i := 0; i < n; i++ {
		e := d[int(ifd)+2+12*i:]
		switch le.Uint16(e) {
		case 256:
			w = val(e)[0]
		case 257:
			h = val(e)[0]
		case 258:
			bits = val(e)[0]
		case 259:
			comp = val(e)[0]
		case 277:
			spp = val(e)[0]
		case 273:
			offs = val(e)
		case 279:
			counts = val(e)
		}
	}
	if bits != 16 || comp != 1 || spp > 1 || len(offs) != len(counts) {
		return nil, 0, 0, fmt.Errorf("unsupported TIFF: %d bits, compression %d, %d samples", bits, comp, spp)
	}
	out := make([]uint16, 0, w*h)
	for i, o := range offs {
		for j := 0; j < counts[i]; j += 2 {
			out = append(out, le.Uint16(d[o+j:]))
		}
	}
	if len(out) != w*h {
		return nil, 0, 0, fmt.Errorf("TIFF holds %d samples, want %dx%d", len(out), w, h)
	}
	return out, w, h, nil
}
