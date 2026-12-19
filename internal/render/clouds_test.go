package render

import (
	"math"
	"testing"
	"time"
)

// Earth's clouds (ADR 0080 decision 7) cover a third or so of the globe at any
// time, so a continent can still be found; the layer moves east; the map
// shows them full from 15 km a dot and none from 5 km (the equal cases), and
// the chase view keeps them close in.
func TestCloudsCoverDriftAndFade(t *testing.T) {
	const r = 6371e3
	at := func(h float64) time.Time { return cloudEpoch.Add(time.Duration(h * float64(time.Hour))) }
	on := func(lat, lon float64) (float64, float64, float64) {
		la, lo := lat*math.Pi/180, lon*math.Pi/180
		return math.Cos(la) * math.Cos(lo), math.Cos(la) * math.Sin(lo), math.Sin(la)
	}
	for _, h := range []float64{0, 6, 50, 5000, 87600} {
		n, c := 0, 0
		for lat := -80.0; lat <= 80; lat += 4 {
			for lon := -180.0; lon < 180; lon += 4 {
				x, y, z := on(lat, lon)
				if cloud(x, y, z, r, 20e3, at(h)) > 0.45 {
					c++
				}
				n++
			}
		}
		if f := float64(c) / float64(n); f < 0.2 || f > 0.5 {
			t.Errorf("after %v h clouds cover %.2f of the globe, want 0.2 to 0.5", h, f)
		}
	}
	// East: the field an hour on matches the field now moved east by the
	// drift better than moved west.
	shift := cloudDriftMS * 3600 / r * 180 / math.Pi // degrees an hour
	var east, west float64
	for lat := -60.0; lat <= 60; lat += 3 {
		for lon := -180.0; lon < 180; lon += 3 {
			x, y, z := on(lat, lon)
			now := cloud(x, y, z, r, 20e3, at(3))
			x, y, z = on(lat, lon+shift)
			east += math.Abs(cloud(x, y, z, r, 20e3, at(4)) - now)
			x, y, z = on(lat, lon-shift)
			west += math.Abs(cloud(x, y, z, r, 20e3, at(4)) - now)
		}
	}
	if east >= west*0.8 {
		t.Errorf("an hour on, the clouds differ %.1f from now moved east and %.1f moved west: want them moved east", east, west)
	}
	for _, c := range []struct{ m, want float64 }{{1e3, 0}, {cloudGoneM, 0}, {10e3, 0.5}, {cloudFullM, 1}, {1e6, 1}} {
		if got := cloudFade(c.m); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("the map shows %.2f of the clouds at %v m a dot, want %v", got, c.m, c.want)
		}
	}
	// The chase view keeps them at 10 m a dot: somewhere along the equator
	// the ground with clouds differs from without.
	b := solCatalogBody(t, "earth")
	light := &SolarLight{SubSolarLonDeg: 0, EclipseFactor: 1, Detail: true, Time: at(3)}
	with := SurfaceShader(b, cloudEpoch, light)
	was := b.Texture.Clouds
	b.Texture.Clouds = false
	t.Cleanup(func() { b.Texture.Clouds = was })
	without := SurfaceShader(b, cloudEpoch, light)
	ax, ay, az := BodyAxesWorld(b, cloudEpoch)
	seen := false
	for lon := -60.0; lon <= 60 && !seen; lon += 2 {
		x, y, z := on(0, lon)
		n := add(add(scale(ax, x), scale(ay, y)), scale(az, z))
		seen = with(n, 10) != without(n, 10)
	}
	if !seen {
		t.Error("the chase view shows no cloud at 10 m a dot along 120 degrees of the equator")
	}
	// F6 without clouds (ADR 0080 decision 9) draws the ground as with none.
	b.Texture.Clouds = was
	off := *light
	off.NoClouds = true
	noClouds := SurfaceShader(b, cloudEpoch, &off)
	for lon := -60.0; lon <= 60; lon += 2 {
		x, y, z := on(0, lon)
		n := add(add(scale(ax, x), scale(ay, y)), scale(az, z))
		if noClouds(n, 10) != without(n, 10) {
			t.Fatalf("clouds off: the equator at %v E still has cloud", lon)
		}
	}
}
