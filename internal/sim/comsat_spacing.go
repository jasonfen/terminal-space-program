package sim

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
	"github.com/jasonfen/terminal-space-program/internal/physics"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
)

// Comsat spacing (#1169): alt+l on a vessel with an ordinary engine plans the two
// burns that move it one slot round its own orbit, so a carrier can release
// the next comsat there with Y. It works on orbital period throughout: burn 1
// raises the period so that the vessel slips one slot behind in the chosen
// laps, burn 2 brings it back, and both end when the period reads its target
// (ManeuverNode.EndPeriodSec), because comsats stay spaced only if their
// periods match.
const (
	spacingMaxEcc = 0.01 // the Rendezvous Planner's limit for a round orbit
	// spacingRingTol is how far a comsat's period may sit from the carrier's
	// and still be in the same ring: 500 to 550 km over Earth is 1.09%.
	spacingRingTol    = 0.01
	spacingLead       = 10 * time.Minute
	spacingBurnSlack  = 30 * time.Second
	spacingMinSats    = 2
	spacingOpenSats   = 3 // no comsats aboard or released: L still moves the vessel round its orbit
	spacingEqualSlack = 1e-9

	// AdvisoryKeySpacing tags both burns, so L before the first replaces them.
	AdvisoryKeySpacing = "comsat-spacing"
)

var spacingLaps = [...]int{1, 2, 3, 5, 10}

// SpacingRow is one way to move one slot: more laps, less Δv, longer wait.
type SpacingRow struct {
	Laps      int
	PeriodSec float64       // the period burn 1 ends on
	DV        float64       // both burns
	Time      time.Duration // burn 1 to burn 2
	Reason    string        // why it cannot be flown; empty when it can
}

// SpacingList is what the L list shows for a ring of Satellites.
type SpacingList struct {
	Satellites int
	PeriodSec  float64 // the ring's period, which burn 2 ends on
	Rows       []SpacingRow
}

// KeepsRaise reports whether alt+l on c is the commanded raise or the spread (ADR
// 0059) instead of comsat spacing: an electric vessel, a released batch and its
// carrier, or a raise already ordered.
func KeepsRaise(c *spacecraft.Spacecraft) bool {
	return c.BatchID != 0 || c.Raise != nil || (c.Thrust > 0 && c.Thrust/c.TotalMass() < raiseMaxAccel)
}

func semiMajorForPeriod(mu, periodSec float64) float64 {
	return math.Cbrt(mu * periodSec * periodSec / (4 * math.Pi * math.Pi))
}

// speedForPeriod is the speed at radius r on an orbit of the given period; 0
// when r is out of that orbit's reach.
func speedForPeriod(mu, r, periodSec float64) float64 {
	return math.Sqrt(math.Max(mu*(2/r-1/semiMajorForPeriod(mu, periodSec)), 0))
}

// OrbitPeriod is c's orbital period now; 0 on an escape path.
func OrbitPeriod(c *spacecraft.Spacecraft) time.Duration {
	if orbitalA(c) <= 0 {
		return 0
	}
	return time.Duration(orbitPeriodSec(c) * float64(time.Second))
}

func orbitPeriodSec(c *spacecraft.Spacecraft) float64 {
	a := orbitalA(c)
	return 2 * math.Pi * math.Sqrt(a*a*a/c.Primary.GravitationalParameter())
}

// periodBurnDVLeft is the Δv burn ab still owes to reach its EndPeriodSec,
// never negative: 0 ends the burn.
func periodBurnDVLeft(c *spacecraft.Spacecraft, ab *ActiveBurn, mu float64) float64 {
	left := speedForPeriod(mu, OrbitState(c).R.Norm(), ab.EndPeriodSec) - OrbitState(c).V.Norm()
	if ab.Mode == spacecraft.BurnRetrograde {
		left = -left
	}
	return math.Max(left, 0)
}

// comsatRing finds the comsats c released onto the orbit it is on now: how many,
// and the period c must fly for the next one to come out on the period of the
// first, so that errors never add up from slot to slot. Deploy sets a comsat
// deploySeparationM further out at c's speed, which puts its semi-major axis
// twice that above c's. With none released it is c's own period.
func (w *World) comsatRing(c *spacecraft.Spacecraft) (released int, periodSec float64) {
	own := orbitPeriodSec(c)
	periodSec = own
	h := OrbitState(c).R.Cross(OrbitState(c).V)
	for _, k := range w.Crafts {
		if k == nil || c.ID == 0 || k.DeployedBy != c.ID || k.Landed || k.Crashed || k.Primary.ID != c.Primary.ID || orbitalA(k) <= 0 {
			continue
		}
		p := orbitPeriodSec(k)
		if math.Abs(p/own-1) > spacingRingTol || planeOffDeg(h, OrbitState(k).R.Cross(OrbitState(k).V)) > spreadPlaneTolDeg {
			continue
		}
		if released == 0 {
			a := orbitalA(k) - 2*deploySeparationM
			periodSec = 2 * math.Pi * math.Sqrt(a*a*a/c.Primary.GravitationalParameter())
		}
		released++
	}
	return released, periodSec
}

// ComsatSpacing lists the ways to move the active vessel one slot round its
// orbit in a ring of satellites; 0 asks for the opening count, the comsats
// aboard plus those already released here. The error is the player's refusal.
func (w *World) ComsatSpacing(satellites int) (SpacingList, error) {
	c := w.ActiveCraft()
	switch {
	case c == nil:
		return SpacingList{}, errors.New("spacing: no vessel")
	case c.Landed || c.Crashed:
		return SpacingList{}, errors.New("spacing: not in orbit")
	case StackHasGuest(c):
		return SpacingList{}, errors.New("spacing: docked with another player's vessel")
	case StackMidBurn(c):
		return SpacingList{}, errors.New("spacing: burn in progress")
	case c.Thrust <= 0 || c.Isp <= 0 || c.ActiveStageFuel() <= 0:
		return SpacingList{}, errors.New("spacing: no engine")
	}
	planted := 0
	for _, n := range c.Nodes {
		if n.AdvisoryKey == AdvisoryKeySpacing {
			planted++
		}
	}
	if planted == 1 { // burn 1 has flown: replanning here would leave the vessel between orbits
		return SpacingList{}, errors.New("spacing: second burn still to come")
	}
	mu := c.Primary.GravitationalParameter()
	if el := orbital.ElementsFromState(OrbitState(c).R, OrbitState(c).V, mu); el.A <= 0 || el.E > spacingMaxEcc+spacingEqualSlack {
		return SpacingList{}, errors.New("spacing: orbit not round: circularize [C] first")
	}
	if !w.canCommand(c) {
		return SpacingList{}, errors.New("NO SIGNAL")
	}

	released, period := w.comsatRing(c)
	if satellites == 0 {
		satellites = released
		if _, _, ok := w.deployablePayload(w.ActiveCraftIdx); ok {
			satellites += len(c.DockedComponents) - 1
		}
		if satellites == 0 {
			satellites = spacingOpenSats
		}
	}
	satellites = max(satellites, spacingMinSats)

	sys, _ := w.ephemerisFor(c)
	reach := math.Inf(1)
	if parent := sys.ParentOf(c.Primary); parent != nil {
		if soi := physics.SOIRadius(c.Primary, *parent); soi > 0 {
			reach = soi
		}
	}
	r := semiMajorForPeriod(mu, period)
	list := SpacingList{Satellites: satellites, PeriodSec: period}
	for _, laps := range spacingLaps {
		mN := float64(laps * satellites)
		row := SpacingRow{Laps: laps, PeriodSec: period * (mN + 1) / mN}
		row.DV = 2 * (speedForPeriod(mu, r, row.PeriodSec) - speedForPeriod(mu, r, period))
		row.Time = time.Duration(float64(laps) * row.PeriodSec * float64(time.Second))
		switch apo := 2*semiMajorForPeriod(mu, row.PeriodSec) - r; {
		case apo >= reach:
			row.Reason = fmt.Sprintf("leaves %s's reach", c.Primary.EnglishName)
		case row.DV > c.RemainingDeltaV()+spacingEqualSlack:
			row.Reason = "unaffordable"
		}
		list.Rows = append(list.Rows, row)
	}
	return list, nil
}

// PlanComsatSpacing plants the two burns of the row with laps, replacing a
// plan whose first burn has not flown. The error is the player's refusal.
func (w *World) PlanComsatSpacing(satellites, laps int) error {
	list, err := w.ComsatSpacing(satellites)
	if err != nil {
		return err
	}
	var row SpacingRow
	for _, r := range list.Rows {
		if r.Laps == laps {
			row = r
		}
	}
	switch {
	case row.Laps == 0:
		return errors.New("spacing: no such row")
	case row.Reason != "":
		return errors.New("spacing: " + row.Reason)
	}
	c := w.ActiveCraft()
	mu := c.Primary.GravitationalParameter()
	est := c.BurnTimeForDV(row.DV / 2)
	lead := max(spacingLead, w.rendezvousLeadBuffer(c, OrbitState(c).V)+est/2)
	at, ok := physics.KeplerStep(OrbitState(c), mu, lead.Seconds())
	if !ok {
		return errors.New("spacing: orbit not round: circularize [C] first")
	}
	r := at.R.Norm()
	up := speedForPeriod(mu, r, row.PeriodSec) - at.V.Norm()
	down := speedForPeriod(mu, r, list.PeriodSec) - speedForPeriod(mu, r, row.PeriodSec)

	w.replaceAdvisoryNode(c, AdvisoryKeySpacing)
	first := w.Clock.SimTime.Add(lead)
	plant := func(dv, endPeriod float64, when time.Time) {
		mode := spacecraft.BurnPrograde
		if dv < 0 {
			mode = spacecraft.BurnRetrograde
		}
		dv = math.Abs(dv)
		w.PlanNode(ManeuverNode{
			Mode: mode, DV: dv, Duration: c.BurnTimeForDV(dv), EndPeriodSec: endPeriod,
			Event: spacecraft.TriggerAbsolute, TriggerTime: when, PrimaryID: c.Primary.ID,
			Throttle: 1, AdvisoryKey: AdvisoryKeySpacing,
		})
	}
	plant(up, row.PeriodSec, first)
	plant(down, list.PeriodSec, first.Add(row.Time))
	return nil
}
