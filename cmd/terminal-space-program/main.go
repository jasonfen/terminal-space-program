package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/bodies"
	"github.com/jasonfen/terminal-space-program/internal/render"
	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/serve"
	"github.com/jasonfen/terminal-space-program/internal/settings"
	"github.com/jasonfen/terminal-space-program/internal/sim"
	"github.com/jasonfen/terminal-space-program/internal/spacecraft"
	"github.com/jasonfen/terminal-space-program/internal/tui"
	"github.com/jasonfen/terminal-space-program/internal/version"
)

func main() {
	// `serve …` subcommands (v0.27 S3) short-circuit before flag
	// parsing — they administer the multiplayer session store, not a
	// game start.
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		runServeCLI(os.Args[2:])
		return
	}

	var (
		showVersion bool
		raw         rawFlags
		listSystems bool
		listBodies  bool
		listLoadout bool
		listSites   bool
		serveMode   bool
		servePort   int
		resetFleet  bool
		loadArg     string
	)
	flag.BoolVar(&showVersion, "version", false, "print version + commit and exit")
	flag.BoolVar(&showVersion, "v", false, "print version + commit and exit (shorthand)")
	flag.StringVar(&raw.system, "system", "", "star system to start in (e.g. Sol, Lumen)")
	flag.StringVar(&raw.body, "orbit", "", "body to orbit / launch from (ID or name)")
	flag.StringVar(&raw.body, "parent", "", "alias for --orbit")
	flag.StringVar(&raw.body, "body", "", "alias for --orbit")
	flag.StringVar(&raw.altitude, "altitude", "", "circular-orbit altitude, e.g. 400km or 400000m (default 500km), or frozen for the Moon frozen ellipse")
	flag.Float64Var(&raw.inclination, "inclination", 0, "orbit inclination in degrees")
	flag.BoolVar(&raw.retrograde, "retrograde", false, "spawn into a retrograde orbit")
	flag.BoolVar(&raw.launchpad, "launchpad", false, "spawn on the surface (launchpad) instead of in orbit")
	flag.StringVar(&raw.launchSite, "launch-site", "", "put the vessel on the pad at a named launch site, e.g. KSC (--list-launch-sites shows them all)")
	flag.Float64Var(&raw.lat, "lat", 0, "launchpad latitude in degrees north (implies --launchpad)")
	flag.Float64Var(&raw.lon, "lon", 0, "launchpad longitude in degrees east (implies --launchpad)")
	flag.StringVar(&raw.loadout, "loadout", "", "vessel loadout, e.g. Falcon-Heavy, Saturn-V or Kern-Stack (default Apollo-TLI; --list-loadouts shows them all)")
	flag.BoolVar(&listSystems, "list-systems", false, "list available star systems and exit")
	flag.BoolVar(&listBodies, "list-bodies", false, "list bodies (honours --system) and exit")
	flag.BoolVar(&listLoadout, "list-loadouts", false, "list vessel loadouts and exit")
	flag.BoolVar(&listSites, "list-launch-sites", false, "list named launch sites and exit")
	flag.BoolVar(&serveMode, "serve", false, "host a multiplayer session: play here and accept SSH guests")
	flag.IntVar(&servePort, "serve-port", serve.DefaultPort, "SSH listener port for --serve")
	flag.BoolVar(&resetFleet, "reset-fleet", false, "with --serve: one-shot fleet reset at startup: wipe every enrolled player's vessel slate to one default vessel on a shared 500x500 km ring and align all subspace clocks (previous saves are backed up)")
	flag.StringVar(&loadArg, "load", "", "start on a save: its name as the Load menu shows it (e.g. \"[AUTOSAVE 1]\"), or a file path; with --serve the host's own game starts from it (guests keep their own)")
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), "terminal-space-program: an orbital flight simulator for the terminal.\n"+
			"Run it with no flags for the start menu. In the game, F1 lists every key.\n"+
			"More: https://github.com/jasonfen/terminal-space-program/blob/main/docs/cli.md\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if showVersion {
		fmt.Printf("terminal-space-program %s (%s)\n", version.Version, version.Commit)
		return
	}

	// Record which flags the user actually passed, so buildScenario can tell
	// an explicit 0 (e.g. --lat 0) from an unset float.
	raw.set = map[string]bool{}
	flag.Visit(func(f *flag.Flag) { raw.set[f.Name] = true })

	// Load systems once (also surfaces user-overlay warnings before bubbletea
	// takes the screen) — reused for the --list-* helpers below.
	systems, sysWarnings, sysErr := bodies.LoadAllWithWarnings()
	if sysErr == nil {
		for _, w := range sysWarnings {
			fmt.Fprintf(os.Stderr, "terminal-space-program: skipping %s: %v\n", w.Path, w.Err)
		}
	}
	if _, warnings, err := render.LoadTheme(); err == nil {
		for _, w := range warnings {
			fmt.Fprintf(os.Stderr, "terminal-space-program: skipping theme %s: %v\n", w.Path, w.Err)
		}
	}
	// UI preferences (per-Chip visibility, ADR 0010). A missing file is the
	// common case and yields all-on defaults silently; a malformed file
	// degrades to defaults plus a warning here.
	if _, warnings := settings.Load(); len(warnings) > 0 {
		for _, w := range warnings {
			fmt.Fprintf(os.Stderr, "terminal-space-program: skipping settings %s: %v\n", w.Path, w.Err)
		}
	}
	// Loadout/parts catalog user overlay (ADR 0026). Layers any user
	// loadouts/parts (the XDG loadouts/ dir) onto the embedded catalog so
	// --list-loadouts and the spawn form reflect mods; a malformed file is
	// skipped with a warning. Must run before printLists + buildScenario so
	// modded loadouts are spawnable.
	for _, w := range spacecraft.LoadCatalogOverlay() {
		fmt.Fprintf(os.Stderr, "terminal-space-program: skipping loadout %s: %v\n", w.Path, w.Err)
	}
	// CommNet ground-station overlay (ADR 0027). Surfaces malformed user
	// ground_stations/*.json before bubbletea takes the screen; NewWorld
	// loads the merged ring into World.GroundStations.
	if _, warnings := sim.LoadGroundStationsWithWarnings(); len(warnings) > 0 {
		for _, w := range warnings {
			fmt.Fprintf(os.Stderr, "terminal-space-program: skipping ground station %s: %v\n", w.Path, w.Err)
		}
	}

	if listSystems || listBodies || listLoadout || listSites {
		printLists(os.Stdout, systems, raw.system, listSystems, listBodies, listLoadout, listSites)
		return
	}

	scenario, err := buildScenario(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", err)
		os.Exit(2)
	}
	if err := checkStartPreset(systems, scenario); err != nil {
		fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", err)
		os.Exit(2)
	}
	// ADR 0044 S3: report an Orbit Band clamp before the TUI takes the
	// screen — "--altitude 60km" at Earth prints the raise here, then
	// ApplyStartScenario's SpawnCraft call applies the identical clamp.
	// A scenario that names an unorbitable body (e.g. "--orbit phobos")
	// prints nothing here; SpawnCraft's own error surfaces below instead.
	if note := startAltitudeClampNote(systems, scenario); note != "" {
		fmt.Fprintf(os.Stderr, "terminal-space-program: altitude %s\n", note)
	}

	if err := validateLoad(loadArg, scenario != nil, resetFleet); err != nil {
		fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", err)
		os.Exit(2)
	}

	// --reset-fleet is a serve-time admin action: refuse it without
	// --serve (and alongside a custom start scenario) before anything
	// else runs.
	if err := validateResetFleet(resetFleet, serveMode, scenario != nil); err != nil {
		fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", err)
		os.Exit(2)
	}

	// v0.26 (ADR 0033 §G): one-time migration of the legacy single-slot
	// save.json into the saves/ directory as a named save. Gated on a
	// settled-marker (not the mere existence of saves/, which an autosave
	// or a once-failed import can create), so a failed import retries next
	// run instead of hiding the legacy save forever. The legacy file stays
	// behind untouched as a downgrade safety net. Never fatal — on failure
	// the player just starts without the import.
	if info, imported, err := save.ImportLegacyIfNeeded(); err != nil {
		fmt.Fprintf(os.Stderr, "terminal-space-program: legacy save import skipped: %v\n", err)
	} else if imported {
		fmt.Fprintf(os.Stderr, "terminal-space-program: imported legacy save.json as %q\n", info.Meta.Name)
	}

	app, err := tui.New(scenario)
	if err != nil {
		fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", err)
		os.Exit(1)
	}
	app.SetLookDefault(settings.DetectLook(os.Getenv))

	// --load: resolve after the legacy import so an imported save is findable.
	// It replaces both the start menu and the --serve autosave resume.
	if loadArg != "" {
		if err := loadStartSave(app, loadArg); err != nil {
			fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", err)
			os.Exit(2)
		}
	}

	// A solo launch with no custom start opens on the start menu (ADR 0082).
	if !serveMode && scenario == nil && loadArg == "" {
		app.ShowStartMenu()
	}

	// v0.27 S1 (ADR 0034): --serve starts the embedded SSH listener next
	// to the host's own in-process game. Guests get fresh ephemeral
	// Worlds; the session ends for everyone when the host quits.
	var srv *serve.Server
	if serveMode {
		keyPath, err := serve.DefaultHostKeyPath()
		if err != nil {
			fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", err)
			os.Exit(1)
		}
		srv, err = serve.New(serve.Config{Addr: fmt.Sprintf(":%d", servePort), HostKeyPath: keyPath})
		if err != nil {
			fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", err)
			os.Exit(1)
		}
		if msg := resumeHostAutosave(app, true, resetFleet || loadArg != ""); msg != "" {
			fmt.Fprintf(os.Stderr, "terminal-space-program: %s\n", msg)
		}
		// --reset-fleet: one-shot startup reset, before the listener
		// starts accepting sessions. The flag persists nothing — the
		// next restart without it changes nothing. The host's world
		// runs in-process (ring slot 0 is exactly its fresh seed
		// placement), so only its clock needs aligning to the epoch.
		if resetFleet {
			entries, epoch, err := srv.ResetFleet(app.World().Clock.SimTime)
			if err != nil {
				fmt.Fprintf(os.Stderr, "terminal-space-program: reset-fleet: %v\n", err)
				os.Exit(1)
			}
			alignHostAfterReset(app, epoch)
			fmt.Fprintf(os.Stderr, "terminal-space-program: fleet reset, %d player(s) on the shared 500x500 km ring, subspace epoch %s\n",
				len(entries), epoch.UTC().Format(time.RFC3339))
			for _, e := range entries {
				switch {
				case e.Host:
					fmt.Fprintf(os.Stderr, "  %s (host): in-process world → 1 vessel, phase %.1f°, clock aligned\n", e.Handle, e.PhaseDeg)
				case e.BackupPath != "":
					craftNoun := "vessels"
					if e.OldCraftCount == 1 {
						craftNoun = "vessel"
					}
					old := fmt.Sprintf("%d %s", e.OldCraftCount, craftNoun)
					if e.OldCraftCount < 0 {
						old = "unreadable save"
					}
					fmt.Fprintf(os.Stderr, "  %s: %s → 1 vessel, phase %.1f°, backup %s\n", e.Handle, old, e.PhaseDeg, e.BackupPath)
				default:
					fmt.Fprintf(os.Stderr, "  %s: no previous save → 1 vessel, phase %.1f°\n", e.Handle, e.PhaseDeg)
				}
			}
		}
		go func() {
			if err := srv.Serve(); err != nil {
				fmt.Fprintf(os.Stderr, "terminal-space-program: ssh listener: %v\n", err)
			}
		}()
		fmt.Fprintf(os.Stderr, "terminal-space-program: serving SSH guests on %s (host key %s)\n", srv.Addr(), keyPath)
	}

	// The host's own game reports into the session store like any
	// guest's (v0.27 S4). v0.28 S3: the App is ALWAYS wrapped now — a
	// nil srv leaves the wrapper inert until [h] on the Session screen
	// starts hosting from inside the running TUI. --serve hands srv in
	// live for headless/scripted parity.
	app.SetHostPort(servePort)
	model := serve.WrapHost(app, srv, servePort)

	p := tea.NewProgram(model)
	// ssh seldom forwards COLORTERM: ask the terminal itself (#1005). The library
	// moves to 24-bit color on a yes and stays as it was on silence.
	if os.Getenv("COLORTERM") == "" {
		go func() {
			p.Send(tea.RequestCapability("RGB")())
			p.Send(tea.RequestCapability("Tc")())
			p.Send(tea.ClearScreen()) // a terminal that does not know the question may print it
		}()
	}
	final, runErr := p.Run()
	// Recover any listener — the one --serve started, or one [h] started
	// mid-session — from the final model (value-receiver wrapper carries
	// the live srv forward). A mid-session [h] stop leaves it nil.
	if hs, ok := final.(interface{ HostServer() *serve.Server }); ok {
		srv = hs.HostServer()
	}
	if srv != nil {
		// The host quitting drops every guest the clean way, with the
		// stop-hosting line, and waits for their final payload writes so
		// the process never exits under them (ADR 0054 decision 6).
		srv.StopHostingForQuit()
	}
	if runErr != nil {
		fmt.Fprintf(os.Stderr, "terminal-space-program: %v\n", runErr)
		os.Exit(1)
	}
}

// printLists handles the --list-* discovery flags. --list-bodies scopes to
// --system when given, else lists every system's bodies.
func printLists(out io.Writer, systems []bodies.System, systemFilter string, sys, bodiesL, loadouts, sites bool) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) // columns as wide as their longest entry
	if sys {
		fmt.Fprintln(w, "Systems:")
		for _, s := range systems {
			fmt.Fprintf(w, "  %s\t(%d bodies)\n", s.Name, len(s.Bodies))
		}
	}
	if bodiesL {
		fmt.Fprintln(w, "Bodies:")
		for _, s := range systems {
			if systemFilter != "" && !strings.EqualFold(s.Name, systemFilter) {
				continue
			}
			fmt.Fprintf(w, "  [%s]\n", s.Name)
			for _, b := range s.Bodies {
				parent := b.ParentID
				if parent == "" {
					parent = "—"
				}
				fmt.Fprintf(w, "    %s\t%s\tparent=%s\n", b.ID, b.EnglishName, parent)
			}
		}
	}
	if loadouts {
		// Reflect the merged catalog (embedded + user overlay, ADR 0026) so a
		// modder can confirm their loadouts/*.json loaded: each loadout with
		// its resolved stage names, then the full parts catalog.
		fmt.Fprintln(w, "Loadouts:")
		for _, id := range spacecraft.LoadoutOrder {
			l := spacecraft.Loadouts[id]
			names := make([]string, len(l.Stages))
			for i, s := range l.Stages {
				names[i] = s.Name
			}
			fmt.Fprintf(w, "  %s\t%s\t[%s]\n", id, l.Name, strings.Join(names, ", "))
		}
		fmt.Fprintln(w, "Parts:")
		pids := make([]string, 0, len(spacecraft.StageCatalog))
		for pid := range spacecraft.StageCatalog {
			pids = append(pids, pid)
		}
		sort.Strings(pids)
		for _, pid := range pids {
			fmt.Fprintf(w, "  %s\t%s\n", pid, spacecraft.StageCatalog[pid].Name)
		}
	}
	if sites {
		fmt.Fprintln(w, "Launch sites:")
		for _, s := range sim.LaunchSites {
			fmt.Fprintf(w, "  %s\t%s\t%7.3f°N  %8.3f°E\n", s.Key, s.Name, s.LatitudeDeg, s.LongitudeEastDeg)
		}
	}
	w.Flush()
}

// alignHostAfterReset puts the fresh host World on the reset epoch and writes
// it to the autosave ring, so it is the newest slot: a plain restart before the
// first autosave would otherwise resume the pre-reset host beside a reset fleet.
func alignHostAfterReset(app *tui.App, epoch time.Time) {
	app.World().Clock.SimTime = epoch
	if err := app.PersistNow(); err != nil {
		fmt.Fprintf(os.Stderr, "terminal-space-program: reset-fleet: could not save the fresh host World: %v\n", err)
	}
}

// resumeHostAutosave is the --serve start-up resume (ADR 0040 amendment 3).
// The host's World is its durable store, so a server restart resumes it. A
// --reset-fleet start stays fresh (the reset aligns that fresh World, ring
// slot 0), and with no readable slot the fresh World stands. Returns the line
// to print, or "" when nothing was resumed.
func resumeHostAutosave(app *tui.App, serveMode, resetFleet bool) string {
	if !serveMode || resetFleet {
		return ""
	}
	id, err := app.ResumeNewestAutosave()
	if err != nil {
		return ""
	}
	return "host resumed autosave " + id
}

// loadStartSave swaps the --load save in as the app's World. A refusal is the
// Load menu's own error text ("load failed: ...").
func loadStartSave(app *tui.App, arg string) error {
	infos, err := save.List()
	if err != nil {
		return err
	}
	id, path, err := resolveLoad(arg, infos)
	if err != nil {
		return err
	}
	if path != "" {
		err = app.LoadSavePath(path)
	} else {
		err = app.LoadSaveID(id)
	}
	if err != nil {
		return fmt.Errorf("load failed: %v", err)
	}
	return nil
}
