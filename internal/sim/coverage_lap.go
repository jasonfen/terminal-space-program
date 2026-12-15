package sim

import (
	"fmt"
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Whole-body coverage over a lap (ADR 0078 decision 5, #879). A World method
// snapshots everything the sampler reads; CoverageLapJob.Run is pure, so the
// tui can run it in a tea.Cmd off the frame (this package spawns nothing).
// The link test is connectivityFull, as SiteCoverage runs it.

const (
	lapCellDeg = 15.0
	lapRows    = 12 // latitude bands, centres -82.5 .. 82.5
	lapCols    = 24 // longitude bands, centres -172.5 .. 172.5
	lapStepS   = 300.0
)

// Lap cell levels, as CoverageLap.Level holds them.
const (
	LapNever  uint8 = 0
	LapPart   uint8 = 1
	LapAlways uint8 = 2
)

// CoveragePoint is a named point whose hours the body info lists.
type CoveragePoint struct {
	Name     string
	Lat, Lon float64
}

// coveragePoints are the points at a body in the viewed system (ADR 0078
// decision 4): the shipped ones in table order, then the player's typed ones.
func (w *World) coveragePoints(bodyName string) []CoveragePoint {
	var out []CoveragePoint
	sys := w.System().Name
	for _, list := range [][]Site{shippedPoints, w.Sites} {
		for _, s := range list {
			if s.Kind == SiteFix && s.Body == bodyName && s.System == sys {
				out = append(out, CoveragePoint{s.Name, s.LatDeg, s.LonDeg})
			}
		}
	}
	return out
}

// PointHours is the covered time of one point over the lap.
type PointHours struct {
	Name  string
	Hours float64
}

// CoverageLap is the result of one lap grid.
type CoverageLap struct {
	Key                 string // the relay-set key it was computed for
	BodyID              string
	LapS                float64
	Always, Part, Never float64 // area-weighted shares of the surface, sum 1
	Level               [lapRows][lapCols]uint8
	WorstGapS           float64
	WorstLat, WorstLon  float64 // centre of the cell with the longest gap
	Points              []PointHours
}

// LapLevelAt is the level of the cell holding body-fixed (lat, lon) degrees.
func (c *CoverageLap) LapLevelAt(lat, lon float64) uint8 {
	r := int(math.Floor((lat + 90) / lapCellDeg))
	k := int(math.Floor((lon + 180) / lapCellDeg))
	r = max(0, min(lapRows-1, r))
	k = ((k % lapCols) + lapCols) % lapCols
	return c.Level[r][k]
}

type lapStep struct {
	t       time.Time
	nodes   []commNode // stations and relays, no probe
	occ     []physics.OccluderBody
	bodyPos orbital.Vec3
	live    []int // indices of nodes in the live network (prepare)
}

// CoverageLapJob is the snapshot a lap grid runs from.
type CoverageLapJob struct {
	Key    string
	BodyID string
	body   bodies.CelestialBody
	lapS   float64
	steps  []lapStep
	points []CoveragePoint

	prepared bool
}

// CoverageLapKey is the key a result for primaryID is current under: the
// relay set and their rounded elements, plus the station count. "" when the
// body has no relay (or is unknown).
func (w *World) CoverageLapKey(primaryID string) string {
	sys := w.System()
	if sys.FindBody(primaryID) == nil {
		return ""
	}
	relays := w.siteRelays(primaryID)
	if len(relays) == 0 {
		return ""
	}
	body := sys.FindBody(primaryID)
	return fmt.Sprintf("%s|%d|%s|%v", primaryID, len(w.GroundStations), w.relaySetKey(primaryID, relays), w.coveragePoints(body.EnglishName))
}

// CoverageLapJob snapshots the relays, stations, body and clock at primaryID.
// ok=false for an unknown body or one with no relay.
func (w *World) CoverageLapJob(primaryID string) (CoverageLapJob, bool) {
	key := w.CoverageLapKey(primaryID)
	if key == "" {
		return CoverageLapJob{}, false
	}
	sys := w.System()
	body := sys.FindBody(primaryID)
	relays := w.siteRelays(primaryID)
	mu, R := body.GravitationalParameter(), body.RadiusMeters()
	lapS := relayLapS(relays, mu)
	stationBodies := map[string]bool{}
	for _, st := range w.GroundStations {
		if sys.FindBody(st.BodyID) != nil {
			stationBodies[st.BodyID] = true
		}
	}
	n := int(lapS/lapStepS) + 1
	job := CoverageLapJob{Key: key, BodyID: primaryID, body: *body, lapS: lapS,
		steps: make([]lapStep, n), points: w.coveragePoints(body.EnglishName)}
	t0 := w.Clock.SimTime
	for i := range job.steps {
		t := t0.Add(time.Duration(float64(i) * lapStepS * float64(time.Second)))
		st := lapStep{t: t, bodyPos: w.BodyPositionAt(*body, t), occ: make([]physics.OccluderBody, len(sys.Bodies))}
		for j := range sys.Bodies {
			st.occ[j] = physics.OccluderBody{Center: w.BodyPositionAt(sys.Bodies[j], t), Radius: sys.Bodies[j].RadiusMeters()}
		}
		for _, g := range w.GroundStations {
			sb := sys.FindBody(g.BodyID)
			if sb == nil {
				continue
			}
			st.nodes = append(st.nodes, commNode{
				pos: stationPosFrom(w.BodyPositionAt(*sb, t), g, *sb, t), rangeM: g.AntennaRangeM,
				forwards: true, station: true, bodyID: g.BodyID,
			})
		}
		for _, c := range relays {
			r := c.state.R
			if c.landed {
				r, _ = surfacePointState(*body, c.lat, c.lon, t)
			} else if s, ok := physics.KeplerStep(c.state, mu, float64(i)*lapStepS); ok {
				r = s.R
			}
			st.nodes = append(st.nodes, commNode{
				pos: st.bodyPos.Add(r), rangeM: c.rangeM, forwards: true, bodyID: primaryID,
				nearHome: stationBodies[primaryID] && r.Norm() <= nearHomeRadiiFactor*R, landed: c.landed,
			})
		}
		job.steps[i] = st
	}
	return job, true
}

// probe reports, per step, whether a ground point (lat, lon) links. The
// point never forwards, so it links exactly when it has a direct link to a
// member of the live network (a station, or a relay with a chain to one):
// that set is the same for every point at a step, so it is solved once per
// step (prepare) and each point tests only its own links.
func (j *CoverageLapJob) probe(lat, lon float64) []bool {
	j.prepare()
	R := j.body.RadiusMeters()
	out := make([]bool, len(j.steps))
	for i := range j.steps {
		st := &j.steps[i]
		dir := render.BodyFixedToWorld(j.body, lat, lon, st.t)
		p := commNode{
			pos:    st.bodyPos.Add(orbital.Vec3{X: R * dir.X, Y: R * dir.Y, Z: R * dir.Z}),
			rangeM: spacecraft.AntennaRangeDirectBasic, probe: true, craftID: siteProbeID,
			bodyID: j.BodyID, landed: true,
		}
		for _, k := range st.live {
			if commLinked(st.nodes[k], p, st.occ) {
				out[i] = true
				break
			}
		}
	}
	return out
}

// prepare solves each step's live network once.
func (j *CoverageLapJob) prepare() {
	if j.prepared {
		return
	}
	j.prepared = true
	for i := range j.steps {
		st := &j.steps[i]
		for k, in := range connectivityFull(st.nodes, st.occ).networked {
			if in {
				st.live = append(st.live, k)
			}
		}
	}
}

// lapLevel classes a cell from its covered sample count: every sample is
// always, none is never, anything between is part.
func lapLevel(covered, n int) uint8 {
	switch {
	case covered >= n:
		return LapAlways
	case covered <= 0:
		return LapNever
	}
	return LapPart
}

// longestRun is the longest run of false in cov.
func longestRun(cov []bool) int {
	best, run := 0, 0
	for _, c := range cov {
		if c {
			run = 0
			continue
		}
		run++
		best = max(best, run)
	}
	return best
}

// Run samples the 15 degree grid and the points. Pure: it reads only the
// snapshot, so it is safe in a goroutine.
func (j *CoverageLapJob) Run() *CoverageLap {
	res := &CoverageLap{Key: j.Key, BodyID: j.BodyID, LapS: j.lapS}
	var total float64
	worst := 0
	for r := 0; r < lapRows; r++ {
		lat := -90 + lapCellDeg*(float64(r)+0.5)
		// Area of the band: the cells of a row are equal, rows differ by sin.
		wgt := math.Sin((lat+lapCellDeg/2)*math.Pi/180) - math.Sin((lat-lapCellDeg/2)*math.Pi/180)
		for k := 0; k < lapCols; k++ {
			lon := -180 + lapCellDeg*(float64(k)+0.5)
			cov := j.probe(lat, lon)
			n := 0
			for _, c := range cov {
				if c {
					n++
				}
			}
			lv := lapLevel(n, len(cov))
			res.Level[r][k] = lv
			total += wgt
			switch lv {
			case LapAlways:
				res.Always += wgt
			case LapPart:
				res.Part += wgt
			default:
				res.Never += wgt
			}
			if g := longestRun(cov); g > worst {
				worst, res.WorstLat, res.WorstLon = g, lat, lon
			}
		}
	}
	res.Always, res.Part, res.Never = res.Always/total, res.Part/total, res.Never/total
	res.WorstGapS = math.Min(float64(worst)*lapStepS, j.lapS) // n samples span a lap, so a never-linked cell reads the lap
	for _, p := range j.points {
		cov := j.probe(p.Lat, p.Lon)
		n := 0
		for _, c := range cov {
			if c {
				n++
			}
		}
		res.Points = append(res.Points, PointHours{p.Name, float64(n) / float64(len(cov)) * j.lapS / 3600})
	}
	return res
}
