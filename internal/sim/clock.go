package sim

import "time"

// WarpFactors are the discrete time-warp steps per designdocs/terminal-space-program/plan.md §Time-warp UX.
var WarpFactors = []float64{1, 10, 100, 1000, 10000, 100000}

// Clock tracks sim-time advancement and the currently active warp factor.
type Clock struct {
	SimTime time.Time
	// RotationTime is the clock the drawn body spin reads. It moves with
	// SimTime at every warp (World.Tick advances both).
	RotationTime time.Time
	WarpIdx      int
	Paused       bool
	BaseStep     time.Duration // real-time step per tick at warp 1×
}

// NewClock starts a clock at the J2000 epoch + 0 days, warp 1×.
func NewClock(start time.Time, baseStep time.Duration) *Clock {
	return &Clock{
		SimTime:      start,
		RotationTime: start,
		WarpIdx:      0,
		BaseStep:     baseStep,
	}
}

// Warp returns the current multiplier.
func (c *Clock) Warp() float64 {
	if c.Paused {
		return 0
	}
	return WarpFactors[c.WarpIdx]
}

// WarpUp steps up one warp level (saturates at max).
func (c *Clock) WarpUp() {
	if c.WarpIdx < len(WarpFactors)-1 {
		c.WarpIdx++
	}
}

// WarpDown steps down one level (saturates at 1×).
func (c *Clock) WarpDown() {
	if c.WarpIdx > 0 {
		c.WarpIdx--
	}
}

// TogglePause flips the paused state.
func (c *Clock) TogglePause() { c.Paused = !c.Paused }
