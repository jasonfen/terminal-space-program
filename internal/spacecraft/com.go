package spacecraft

import (
	"math"

	"github.com/jasonfen/terminal-space-program/internal/orbital"
)

// The center of mass (#1176). In free flight State.R is the center of mass,
// the point that follows the orbit and the nose turns about. On the ground
// (Landed, Crashed) State.R is the engine end, the point standing on the
// surface. The engine end in flight is State.R less the offset below, at the
// live nose, so a turn swings it and nothing has to be kept in step.

// ComOffset is the center of mass measured from the engine end of the stack,
// in metres: U along the nose, L along side-a. State.R was placed with exactly
// this offset, so it, and not the live masses, says where the hull is.
type ComOffset struct {
	U, L float64
	Set  bool // false: State.R was placed by hand, no offset read yet
}

// ComRel is the vector from the engine end to State.R. Zero on the ground and
// while the nose is uninitialised.
func (s *Spacecraft) ComRel() orbital.Vec3 {
	if s.Landed || s.Crashed || (s.Com.U == 0 && s.Com.L == 0) {
		return orbital.Vec3{}
	}
	a := s.CurrentAttitudeDir.Unit()
	if a.Norm() == 0 {
		return orbital.Vec3{}
	}
	d := a.Scale(s.Com.U)
	if s.Com.L != 0 {
		d = d.Add(SideDir(a, s.State.R, s.State.V).Scale(s.Com.L))
	}
	return d
}

// EngineEnd is the engine end of the stack: the surface point on the ground.
func (s *Spacecraft) EngineEnd() orbital.Vec3 { return s.State.R.Sub(s.ComRel()) }

// SetEngineEnd puts the engine end at r, with the center of mass at com from
// it: EngineEnd's inverse. SetEngineEnd(EngineEnd(), new offset) is how a
// change of mass moves State.R and leaves the hull where it was.
func (s *Spacecraft) SetEngineEnd(r orbital.Vec3, com ComOffset) {
	s.Com = com
	s.State.R = r
	s.State.R = r.Add(s.ComRel())
}

// SideEpsilon is the sine of the angle (about 5.7 degrees) inside which the
// nose is "along the orbit normal" and the in-plane side direction fades to a
// fixed inertial one.
const SideEpsilon = 0.1

// SideDir is the unit direction of the side-a port: in the orbit plane and
// perpendicular to the nose, n x axis with n the orbit normal. The game has no
// roll, so this is a free choice; the normal is undefined where the nose lies
// along it, so inside SideEpsilon the direction fades to X x axis (X the fixed
// inertial x axis, Y if the nose is along X). The fade is continuous, and the
// fallback is inertially fixed, so a station holding Inertial never swings its
// side ports. It is NOT flip-free: no rule of the nose alone can be (a tangent
// field on a sphere has a singular spot), and this one has two, where the nose
// is within asin(SideEpsilon/2) of the normal along the +-X line: the side
// direction turns by pi there, so side-a and side-b swap sides. The orbit
// normal is fixed under Kepler motion, so a held station never reaches them
// by itself (TestSideDirFlipsOnlyAtTheTwoSingularSpots pins where they are).
// A side direction carried along as the nose turns would remove the flip.
// r and v are the vessel's primary-relative position and velocity; zero gives
// the fixed fallback alone.
func SideDir(axis, r, v orbital.Vec3) orbital.Vec3 {
	a := axis.Unit()
	ref := orbital.Vec3{X: 1}
	if math.Abs(a.X) > 0.9 {
		ref = orbital.Vec3{Y: 1}
	}
	fb := ref.Cross(a).Unit()
	n := r.Cross(v).Unit()
	raw := n.Cross(a)
	if n.Norm() == 0 || raw.Norm() >= SideEpsilon {
		if n.Norm() == 0 {
			return fb
		}
		return raw.Unit()
	}
	s := raw.Add(fb.Scale(SideEpsilon - raw.Norm()))
	if s.Norm() < 1e-9 {
		return fb
	}
	return s.Unit()
}
