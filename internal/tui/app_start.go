package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui/screens"
)

// ShowStartMenu opens the start menu (ADR 0082). Only a solo launch with
// nothing asked for on the command line calls it.
func (a *App) ShowStartMenu() {
	a.atStart = true
	// The periodic autosave counts from the next flight, not the last one.
	a.lastAutosave = time.Time{}
	a.statusMsg = ""
	a.refreshStart()
	a.active = screenStart
}

// refreshStart rereads the save folder for the rows' notes.
func (a *App) refreshStart() {
	infos, err := save.List() // newest first
	if err != nil {
		a.flash(fmt.Sprintf("saves listing failed: %v", err))
	}
	var newest *save.SaveInfo
	for i, in := range infos {
		if in.Lane != save.LaneAutosave || in.Unreadable {
			continue
		}
		if _, err := save.LoadID(in.ID); err == nil {
			newest = &infos[i]
			break
		}
	}
	saved := func(vessel string) string {
		note := "saved " + newest.Meta.SavedAt.Local().Format("Jan 2 15:04")
		if vessel != "" {
			note = vessel + ", " + note
		}
		return note
	}
	var rows []screens.StartRow
	switch {
	case a.flown:
		note := ""
		if c := a.world.ActiveCraft(); c != nil {
			note = c.Name
		}
		if newest != nil {
			note = saved(note)
		}
		rows = append(rows, screens.StartRow{Action: screens.StartContinue, Note: note})
	case newest != nil:
		rows = append(rows, screens.StartRow{Action: screens.StartContinue, Note: saved(newest.Meta.ActiveVesselName)})
	}
	count := ""
	switch n := len(infos); {
	case n == 1:
		count = "1 save"
	case n > 1:
		count = fmt.Sprintf("%d saves", n)
	}
	a.start.SetRows(append(rows,
		screens.StartRow{Action: screens.StartNewFlight, Note: spacecraft.Loadouts[spacecraft.LoadoutDefaultID].Name + ", 500 km over the Earth"},
		screens.StartRow{Action: screens.StartLoad, Note: count},
		screens.StartRow{Action: screens.StartMultiplayer},
		screens.StartRow{Action: screens.StartBuild},
		screens.StartRow{Action: screens.StartSettings},
		screens.StartRow{Action: screens.StartHelp},
		screens.StartRow{Action: screens.StartQuit},
	))
}

func (a *App) startChoose(action screens.StartAction) (tea.Model, tea.Cmd) {
	switch action {
	case screens.StartContinue:
		if err := a.continueFlight(); err != nil {
			a.flashStatus("load", err)
			a.refreshStart()
		}
	case screens.StartNewFlight:
		if err := a.newFlight(); err != nil {
			a.flashStatus("new flight", err)
		}
	case screens.StartLoad:
		a.openSaves(screens.SavesModeLoad)
	case screens.StartMultiplayer:
		a.openSession()
	case screens.StartBuild:
		a.vab.Reset(spacecraft.Components)
		a.active = screenVAB
	case screens.StartSettings:
		a.settingsScreen.Reset()
		a.active = screenSettings
	case screens.StartHelp:
		a.help.ResetScroll() // the index, as the pause menu's row opens it
		a.active = screenHelp
	case screens.StartQuit:
		// Nothing is unsaved, so nothing is asked.
		a.world.CloseRecording()
		return a, tea.Quit
	}
	return a, nil
}

// continueFlight goes back to the flight Main menu left, else loads the
// newest autosave that loads.
func (a *App) continueFlight() error {
	if a.flown {
		a.atStart = false
		a.active = screenOrbit
		return nil
	}
	_, err := a.ResumeNewestAutosave()
	return err
}

// beginHostedFlight starts a flight under a host that asked for one from the
// start menu: Continue's, as a --serve start resumes, else a new one. Without
// it the host would report, and soon autosave, a World nobody is flying.
func (a *App) beginHostedFlight() {
	if a.continueFlight() != nil {
		if err := a.newFlight(); err != nil {
			a.flashStatus("new flight", err)
		}
	}
	a.active = screenSession
}

// newFlight replaces the App with a first start's, so no clock, mission, log,
// view or form carries over. Only what belongs to the seat is kept.
func (a *App) newFlight() error {
	fresh, err := New(nil)
	if err != nil {
		return err
	}
	old := *a
	*a = *fresh
	a.recDir, a.recFolders = old.recDir, old.recFolders
	a.recWorld = old.recWorld // the next tick closes its recording
	a.session.Port = old.session.Port
	a.SetLookDefault(old.orbitView.Settings().LookDefault)
	a.Update(tea.WindowSizeMsg{Width: old.width, Height: old.height})
	a.Update(tea.ColorProfileMsg{Profile: old.colors}) // the terminal says it only once
	return nil
}

// mainMenu autosaves, a paused flight too (New flight comes next and would lose
// it), then shows the start menu. A failed write stays on the pause menu and
// says so.
func (a *App) mainMenu() {
	if a.menu.NoMainMenu {
		return
	}
	if err := a.persistNow(); err != nil {
		a.flashAutosaveFailed(err)
		return
	}
	a.toMap()
	a.flown = true
	a.ShowStartMenu()
}

// stepSetting applies one Settings row. ← is the forward cycle run the rest
// of the way round.
func (a *App) stepSetting(action screens.SettingsAction, chip settings.Chip, back bool) {
	var step func()
	steps := 2
	switch action {
	case screens.SettingsActionToggle:
		step = func() { a.toggleChip(chip) }
		if chip == settings.ChipCoverageNow {
			steps = 3
		}
	case screens.SettingsActionToggleTutorial:
		step = func() { a.toggleMissionProgram(true) }
	case screens.SettingsActionToggleChallenges:
		step = func() { a.toggleMissionProgram(false) }
	case screens.SettingsActionCycleAutosave:
		step, steps = a.cycleAutosaveInterval, len(settings.AutosaveIntervalSteps)
	case screens.SettingsActionCycleRecordingWindow:
		step, steps = a.cycleRecordingWindow, len(settings.RecordingWindowSteps)
	case screens.SettingsActionCycleEmptyReadings:
		step, steps = a.cycleEmptyReadings, len(settings.EmptyReadingsSteps)
	case screens.SettingsActionCycleLook:
		step, steps = a.cycleLook, len(settings.LookSteps)
	case screens.SettingsActionCycleGround:
		step, steps = a.cycleGround, len(settings.GroundSteps)
	case screens.SettingsActionCycleLayout:
		step = a.cycleLayout
		// keylayout.Next wraps; count its cycle rather than export the list.
		steps = 1
		for l := keylayout.Next(a.layout); l != a.layout && steps < 16; l = keylayout.Next(l) {
			steps++
		}
	default:
		return
	}
	n := 1
	if back {
		n = steps - 1
	}
	for range n {
		step()
	}
}
