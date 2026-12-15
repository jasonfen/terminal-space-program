package tui

// New file: the lap-coverage request loop is its own slice of the App (ADR
// 0078 decision 5); its tests sit in app_test.go.

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/tui/screens"
)

// lapMinWall keeps a relay key that wobbles from re-running the grid every tick.
const lapMinWall = 2 * time.Second

// coverageLapMsg carries a finished lap grid back to Update.
type coverageLapMsg struct{ res *sim.CoverageLap }

// lapWantedBody is the body whose lap grid something is showing: the body info
// page's body, or, with the `y` row on "over a lap", the notice's body.
func (a *App) lapWantedBody() (string, bool) {
	sys := a.world.System()
	switch a.active {
	case screenBodyInfo:
		if a.selectedBody >= 0 && a.selectedBody < len(sys.Bodies) {
			return sys.Bodies[a.selectedBody].ID, true
		}
	case screenOrbit:
		if a.orbitView.Settings().CoverageLap {
			return screens.CoverageSourceBody(a.world)
		}
	}
	return "", false
}

// lapCoverageCmd starts a lap grid when the wanted body's relay key moved off
// the last result and nothing for that key is running. The snapshot is taken
// here; the grid runs in the Cmd and never touches the World.
func (a *App) lapCoverageCmd() tea.Cmd {
	id, ok := a.lapWantedBody()
	if !ok {
		return nil
	}
	key := a.world.CoverageLapKey(id)
	if key == "" || (a.lapCov[id] != nil && a.lapCov[id].Key == key) || a.lapPending[id] == key {
		return nil
	}
	if a.lapPending == nil {
		a.lapPending, a.lapAt = map[string]string{}, map[string]time.Time{}
	}
	if now := time.Now(); now.Sub(a.lapAt[id]) < lapMinWall {
		return nil
	}
	job, ok := a.world.CoverageLapJob(id)
	if !ok {
		return nil
	}
	a.lapPending[id], a.lapAt[id] = key, time.Now()
	return func() tea.Msg { return coverageLapMsg{job.Run()} }
}

// coverageLapLanded stores a finished grid unless the relays moved on while it
// ran (its key is outdated): the stale result stays up and the next tick asks again.
func (a *App) coverageLapLanded(m coverageLapMsg) {
	if a.lapPending[m.res.BodyID] == m.res.Key {
		delete(a.lapPending, m.res.BodyID)
	}
	if a.world.CoverageLapKey(m.res.BodyID) != m.res.Key {
		return
	}
	a.lapCov[m.res.BodyID] = m.res
}
