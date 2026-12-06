package sim

import (
	"fmt"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
)

// Ghost is one remote player's craft placed at this world's sim-time
// (v0.27 S5, ADR 0034): the last-reported orbit evaluated analytically
// at the viewer's clock. Honest staleness by design — it's where
// they'd be if they kept coasting; a burn on their side invalidates it
// until the next report corrects. Pure display data: the orbit screen
// draws it dim with the owner's handle; physics never sees it.
type Ghost struct {
	Owner     string       // ssh key fingerprint (roster identity)
	CraftID   uint64       // the remote craft's stable ID (target resolution)
	Handle    string       // display name, joined from the session roster
	Name      string       // craft name
	Glyph     string       // craft glyph (may be empty)
	PrimaryID string       // SOI primary the ghost orbits
	Pos       orbital.Vec3 // world-frame position at this world's sim-time
	RelPos    orbital.Vec3 // primary-relative position at this world's sim-time
	Vel       orbital.Vec3 // primary-relative velocity at this world's sim-time

	// The reported hull (ADR 0053 decision 9, slice E). Attitude is the unit
	// nose direction as of the report (a turn after it is not seen; Kepler
	// moves the position, not the pointing). A zero Attitude means no shape
	// is known: an older report, or a craft that never reported one. NoseM /
	// WidthM are the hull length and width, Ports the free ports (a list).
	Attitude orbital.Vec3
	NoseM    float64
	WidthM   float64
	Ports    []GhostPort
	// Blocks is the drawn hull of a docked station, one per component in the
	// (axis, side-a) plane; empty for one straight hull of NoseM.
	Blocks []GhostBlock
	// Aimed is the Key of the port the viewer's t card aims at (set when the
	// ghost is looked up as the target, never on the wire); "" is auto.
	Aimed string

	// Landed ghosts (ADR 0066 decision 4): parked on the surface at
	// LatDeg/LonDeg, placed by body rotation at the viewer's clock, so Pos
	// and Vel (omega x R) are a surface point, not an orbit. The antenna
	// fields are the owner's report, kept for the relay work in S8.
	Landed        bool
	LatDeg        float64
	LonDeg        float64
	AntennaKind   string
	AntennaRangeM float64
	Controllable  bool
}

// GhostPort is one reported docking port: its offset from the ghost's
// position along its attitude, and the component it is on.
type GhostPort struct {
	OffsetM float64
	Name    string
	// ADR 0074 decision 7: End is the port's end ("" on a report from an older
	// build: an open axial port), LateralM its offset along side-a, FaceU/FaceL
	// the way it faces, Docked the name of the vessel on it ("" is open).
	End                    string
	LateralM, FaceU, FaceL float64
	Docked                 string
}

// GhostBlock is one reported component hull: bottom and top as (U along the
// attitude, L along side-a) and the width.
type GhostBlock struct{ U0, L0, U1, L1, W float64 }

// GhostPortKey is the Target.Port name of a ghost's port: its end and where it
// sits, so it is the same port while the station stays as reported and reads
// as gone (auto) when a visitor fills it or the layout moves.
func GhostPortKey(p GhostPort) string {
	return fmt.Sprintf("%s@%.1f,%.1f", p.End, p.OffsetM, p.LateralM)
}
