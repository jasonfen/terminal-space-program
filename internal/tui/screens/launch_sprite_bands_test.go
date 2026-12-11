package screens

// New file: launch_sprite.go's tests are already over the 600-line guideline (#1103).

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Hand-worked: a 20-row engined stage bands 2 (top) + 4 (bottom) + 14 plain;
// 8 rows (the F9 second stage) bands 1 + 1 + 6.
func TestBandedRectsSplitsEnginedStagesFromTheirOwnRows(t *testing.T) {
	st := spacecraft.Loadouts["Falcon-Heavy"].Stages
	plain := launchStackLayout(st)
	banded := bandedRects(plain, st)
	rows := func(rs []stackRect) (n int) {
		for _, r := range rs {
			if r.kind == rectBody || r.kind == rectSide {
				n += r.rows * r.width
			}
		}
		return
	}
	if rows(banded) != rows(plain) {
		t.Fatalf("banding changed the hull area: %d -> %d", rows(plain), rows(banded))
	}
	var pieces []stackRect
	for _, r := range banded {
		if r.stage == 0 && r.kind == rectSide && r.xOffset < 0 {
			pieces = append(pieces, r)
		}
	}
	if len(pieces) != 3 || pieces[0].rows != 4 || pieces[1].rows != 14 || pieces[2].rows != 2 ||
		pieces[1].rowBase != pieces[0].rowBase+4 || pieces[2].rowBase != pieces[0].rowBase+18 {
		t.Fatalf("20-row booster column pieces = %+v, want engine 4 / hull 14 / interstage 2, contiguous", pieces)
	}
	if pieces[0].color == pieces[1].color || pieces[2].color == pieces[1].color || pieces[0].color == pieces[2].color {
		t.Errorf("bands must differ from the hull and each other: %v %v %v", pieces[0].color, pieces[1].color, pieces[2].color)
	}
}

func TestBandedRectsThresholdAndEngineless(t *testing.T) {
	mk := func(rows int, thrust float64) ([]stackRect, []spacecraft.Stage) {
		st := []spacecraft.Stage{{LaunchSpriteRowsPx: rows, LaunchSpriteWidthPx: 4, LaunchSpriteColor: "#E8E8E8", Thrust: thrust}}
		return launchStackLayout(st), st
	}
	for _, c := range []struct {
		rows   int
		thrust float64
		want   int
	}{{bandMinRows, 1, 3}, {bandMinRows - 1, 1, 1}, {20, 0, 1}} {
		rs, st := mk(c.rows, c.thrust)
		if got := len(bandedRects(rs, st)); got != c.want {
			t.Errorf("rows %d thrust %g: %d rects, want %d", c.rows, c.thrust, got, c.want)
		}
	}
}

// The bands recolour pixels; they never move or add one, and the plain composer is untouched.
func TestComposeLaunchSpriteBandedKeepsEveryPixelInPlace(t *testing.T) {
	st := spacecraft.Loadouts["Falcon-Heavy"].Stages
	cmd := boosterTestBasis.Y
	plain := ComposeLaunchSprite(st, cmd, boosterTestBasis, 1.5)
	banded := ComposeLaunchSpriteBanded(st, cmd, boosterTestBasis, 1.5)
	if len(plain) != len(banded) {
		t.Fatalf("pixel count %d -> %d", len(plain), len(banded))
	}
	diff := 0
	for _, p := range plain {
		hit := false
		for _, q := range banded {
			if q.OffsetWorld == p.OffsetWorld {
				hit = true
				if q.Color != p.Color {
					diff++
				}
				break
			}
		}
		if !hit {
			t.Fatalf("banded sprite lost pixel %+v", p)
		}
	}
	if diff == 0 {
		t.Error("banded sprite recoloured nothing")
	}
}

func fhOnPad(t *testing.T, look settings.Look, throttle float64, burn bool) (*sim.World, *LaunchView) {
	t.Helper()
	w, err := sim.NewWorld()
	if err != nil {
		t.Fatal(err)
	}
	c, err := w.SpawnCraft(sim.SpawnSpec{LoadoutID: "Falcon-Heavy", ParentBodyID: "earth", Launchpad: true, Latitude: 28.6083, LongitudeOffset: -80.604})
	if err != nil {
		t.Fatal(err)
	}
	if burn {
		w.StartManualBurn()
	}
	c.Throttle = throttle
	c.CoreAutoOff = true
	for i := 0; i < 5; i++ {
		w.Tick()
	}
	c.Throttle = throttle
	th := launchThemeForTest()
	hud := NewOrbitView(th)
	s := settings.Default()
	s.SetLook(look)
	hud.SetSettings(s)
	return w, NewLaunchView(th, hud)
}

// Colours counted off the real chase-cam canvas, with the colour profile forced
// so the rendered string is coloured too (lipgloss is colourless under go test).
func TestLaunchViewBandsAndFlameOnlyInSolidLooks(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
	engine := shadeHex("#E8E8E8", engineSectionShade) // F9-S1 and the boosters are #E8E8E8
	flame := flameCoreColor                           // every flame (core or booster) has this hot spine
	for _, c := range []struct {
		look     settings.Look
		throttle float64
		bands    bool
		flame    bool
		burn     bool
	}{
		{settings.LookDots, 1, false, true, true},
		{settings.LookSolidFine, 1, true, true, true},
		{settings.LookSolidCoarse, 1, true, true, true},
		{settings.LookSolidFine, 0, true, false, true},  // throttle exactly 0: no flame
		{settings.LookSolidFine, 1, true, false, false}, // engine not lit: no flame
	} {
		w, v := fhOnPad(t, c.look, c.throttle, c.burn)
		out := v.Render(w, 140, 40)
		if got := v.canvas.CountColor(engine) > 0; got != c.bands {
			t.Errorf("%s throttle %g: engine-section cells present = %v, want %v", c.look, c.throttle, got, c.bands)
		}
		if got := v.canvas.CountColor(flame) > 0; got != c.flame {
			t.Errorf("%s throttle %g: flame cells present = %v, want %v", c.look, c.throttle, got, c.flame)
		}
		if c.bands && len(out) == 0 {
			t.Error("empty render")
		}
	}
}
