package screens

import (
	"fmt"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/readout"
)

// BodyInfo is the full-screen detail view for a single celestial body.
// Entered via `i` from OrbitView; `esc` (handled at App level) returns.
type BodyInfo struct {
	theme Theme
	Head  PageHead
	// Lap holds the whole-body coverage results by body id; the App owns and
	// fills it (ADR 0078 decision 5).
	Lap map[string]*sim.CoverageLap
}

func NewBodyInfo(th Theme) *BodyInfo { return &BodyInfo{theme: th} }

// bodyInfoColW is the left column's width on a wide screen.
const bodyInfoColW = 50

// Render draws the body's facts on the open page (ADR 0082): PHYSICAL,
// STELLAR, MOONS and COVERAGE on the left, ORBIT and DISCOVERY on the right.
// width x height is the whole screen. ←/→ step the body (h/l too); t / H / P
// act on the body shown (#495).
func (b *BodyInfo) Render(w *sim.World, selectedIdx, width, height int) string {
	sys := w.System()
	if selectedIdx < 0 || selectedIdx >= len(sys.Bodies) {
		return openPage(b.theme, width, height, b.Head, b.theme.Title.Render("Body info"), "",
			[]string{b.theme.Dim.Render("no body selected")}, []keyHint{{"esc", b.Head.Back}})
	}
	cb := sys.Bodies[selectedIdx]
	lw := minInt(bodyInfoColW, (width-2*pageMargin)/2)
	rw := width - 2*pageMargin - lw

	source := sys.Source
	if source == "" {
		source = "embedded"
	}
	keys := []keyHint{{"←/→", "prev/next body"}, {"t", "target"}, {"H", "transfer"}, {"P", "porkchop"}, {"esc", b.Head.Back}}

	// A screen too short for the columns drops the blank lines and runs the
	// moons together.
	var left, right []string
	for _, tight := range []bool{false, true} {
		left, right = b.columns(w, sys, cb, lw, rw, tight)
		if maxInt(len(left), len(right)) <= pageBodyHeight(height) {
			break
		}
	}
	body := make([]string, maxInt(len(left), len(right)))
	for i := range body {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		body[i] = padCells(l, lw) + r
	}

	title := lipgloss.NewStyle().Foreground(lipgloss.Color(string(render.ColorFor(cb)))).Bold(true).Render(cb.EnglishName)
	fact := fmt.Sprintf("%s in %s (source: %s)", cb.BodyType, sys.Name, source)
	return openPage(b.theme, width, height, b.Head, title, fact, body, keys)
}

// columns is the two columns' lines, each wrapped to its width.
func (b *BodyInfo) columns(w *sim.World, sys bodies.System, cb bodies.CelestialBody, lw, rw int, tight bool) (left, right []string) {
	section := func(col *[]string, width int, head string, lines ...string) {
		if len(*col) > 0 && !tight {
			*col = append(*col, "")
		}
		*col = append(*col, b.theme.Dim.Render(head))
		for _, l := range lines {
			*col = append(*col, wrapBayLine(l, width-1)...)
		}
	}
	row := func(label, value string) string { return "  " + padCells(label, 17) + value }

	section(&left, lw, "Physical",
		row("Mean radius", readout.Distance(cb.MeanRadius*1000)),
		row("Mass", readout.MassSci(cb.MassKg())),
		row("Gravity", bodyGravity(cb)),
		row("Escape velocity", bodyEscape(cb)),
		row("Density", bodyDensity(cb)))

	if cb.StellarClass != "" {
		ls := []string{row("Class", cb.StellarClass), row("Temperature", fmt.Sprintf("%.0f K", cb.Temperature))}
		if cb.Age > 0 {
			ls = append(ls, row("Age", readout.Years(cb.Age)))
		}
		section(&left, lw, "Stellar", ls...)
	}

	if len(cb.Moons) > 0 {
		var ls, names []string
		for _, m := range cb.Moons {
			ls = append(ls, "  "+m.EnglishName)
			names = append(names, m.EnglishName)
		}
		if tight {
			ls = []string{"  " + strings.Join(names, ", ")}
		}
		section(&left, lw, "Moons", ls...)
	}

	if cb.BodyType != "Star" {
		section(&left, lw, "Coverage", b.coverageRows(w, cb, lw)...)
	}

	if cb.SemimajorAxis > 0 {
		peri := cb.SemimajorAxisMeters() * (1 - cb.Eccentricity)
		apo := cb.SemimajorAxisMeters() * (1 + cb.Eccentricity)
		// A moon's closest/farthest points are around its planet, so the
		// Sun's words (perihelion/aphelion) become periapsis/apoapsis.
		nearWord, farWord := "Perihelion", "Aphelion"
		if par := sys.ParentOf(cb); par != nil && par.BodyType != "Star" {
			nearWord, farWord = "Periapsis", "Apoapsis"
		}
		section(&right, rw, "Orbit",
			row("Semimajor axis", readout.Distance(cb.SemimajorAxisMeters())),
			row(nearWord, readout.Distance(peri)),
			row(farWord, readout.Distance(apo)),
			row("Eccentricity", fmt.Sprintf("%.5f", cb.Eccentricity)),
			row("Inclination", fmt.Sprintf("%.3f°", cb.Inclination)),
			row("Ω (LAN)", fmt.Sprintf("%.3f°", cb.LongitudeOfAscendingNode)),
			row("ω (arg peri)", fmt.Sprintf("%.3f°", cb.ArgumentOfPeriapsis)),
			row("Sidereal period", fmt.Sprintf("%.3f days", cb.SideralOrbit)),
			row("Sidereal rot.", fmt.Sprintf("%.3f h", cb.SideralRotation)))
	}

	if cb.DiscoveredBy != "" {
		section(&right, rw, "Discovery",
			"  "+fmt.Sprintf("Discovered by %s (%s)", cb.DiscoveredBy, cb.DiscoveryDate))
	}
	return left, right
}

// bodyGravity is the surface gravity row: the catalog value when it has one,
// else GM/r² from mass and radius, else "--" (#617). The catalog leaves it
// out for every Sol moon and most exoplanet bodies; zero means "not given".
func bodyGravity(cb bodies.CelestialBody) string {
	if cb.Gravity > 0 {
		return readout.Accel(cb.Gravity)
	}
	r := cb.RadiusMeters()
	if gm := cb.GravitationalParameter(); gm > 0 && r > 0 {
		return readout.Accel(gm / (r * r))
	}
	return "--"
}

// bodyEscape is the escape velocity row in km/s: catalog value, else
// sqrt(2GM/r), else "--".
func bodyEscape(cb bodies.CelestialBody) string {
	v := cb.Escape
	if v <= 0 {
		r := cb.RadiusMeters()
		gm := cb.GravitationalParameter()
		if gm <= 0 || r <= 0 {
			return "--"
		}
		v = math.Sqrt(2*gm/r) / 1000
	}
	if v < 0.1 {
		return fmt.Sprintf("%.3f km/s", v)
	}
	return fmt.Sprintf("%.2f km/s", v)
}

// bodyDensity is the mean density row in g/cm³: catalog value, else
// M / (4/3 π r³), else "--".
func bodyDensity(cb bodies.CelestialBody) string {
	if cb.Density > 0 {
		return fmt.Sprintf("%.3f g/cm³", cb.Density)
	}
	r := cb.RadiusMeters()
	if m := cb.MassKg(); m > 0 && r > 0 {
		return fmt.Sprintf("%.3f g/cm³", m/(4.0/3.0*math.Pi*r*r*r)/1000)
	}
	return "--"
}

// coverageRows is the Coverage section: the share of the surface always / partly /
// never linked over a lap, the worst gap and where, each point's hours.
func (b *BodyInfo) coverageRows(w *sim.World, cb bodies.CelestialBody, rw int) []string {
	if w.CoverageLapKey(cb.ID) == "" {
		return []string{"  " + b.theme.Dim.Render("no relay at the "+cb.EnglishName)}
	}
	r := b.Lap[cb.ID]
	if r == nil {
		return []string{"  " + b.theme.Dim.Render("working…")}
	}
	rows := []string{
		fmt.Sprintf("  always %.0f%%  part %.0f%%  never %.0f%%  (lap %s)", 100*r.Always, 100*r.Part, 100*r.Never, hm(r.LapS)),
		fmt.Sprintf("  worst gap %s near %s", hm(r.WorstGapS), latLonShort(r.WorstLat, r.WorstLon)),
	}
	line := ""
	for _, p := range r.Points {
		item := fmt.Sprintf("%s %.1f h", p.Name, p.Hours)
		if line != "" && len([]rune(line+"  "+item)) > rw-4 { // the column less the 2-cell indent and a gap
			rows, line = append(rows, "  "+line), ""
		}
		if line != "" {
			line += "  "
		}
		line += item
	}
	if line != "" {
		rows = append(rows, "  "+line)
	}
	return rows
}

// latLonShort reads a point as 62°S 172°W.
func latLonShort(lat, lon float64) string {
	ns, ew := "N", "E"
	if lat < 0 {
		ns, lat = "S", -lat
	}
	if lon < 0 {
		ew, lon = "W", -lon
	}
	return fmt.Sprintf("%.0f°%s %.0f°%s", lat, ns, lon, ew)
}
