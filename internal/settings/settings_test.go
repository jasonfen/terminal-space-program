package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withConfigRoot points XDG_CONFIG_HOME at a fresh temp dir and returns
// the settings.json path inside it. Optionally seeds the file with the
// given JSON (skipped when content == "").
func withConfigRoot(t *testing.T, content string) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	dir := filepath.Join(root, "terminal-space-program")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, "settings.json")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("seed settings: %v", err)
		}
	}
	return path
}

func TestDefaultAllChipsVisible(t *testing.T) {
	s := Default()
	for _, c := range AllChips {
		if !s.ChipEnabled(c) {
			t.Errorf("Default(): chip %q disabled, want visible", c)
		}
	}
}

func TestLoadMissingFileYieldsDefault(t *testing.T) {
	withConfigRoot(t, "") // no file written

	s, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none for a missing file", warnings)
	}
	for _, c := range AllChips {
		if !s.ChipEnabled(c) {
			t.Errorf("missing file: chip %q disabled, want visible", c)
		}
	}
}

func TestLoadPartialFileFillsAbsentWithDefault(t *testing.T) {
	// Only "stages" is named (and turned off); every other Chip must
	// stay at its visible default.
	withConfigRoot(t, `{"chips":{"stages":false}}`)

	s, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none for a valid partial file", warnings)
	}
	if s.ChipEnabled(ChipStages) {
		t.Errorf("ChipStages enabled, want disabled (explicitly set false)")
	}
	for _, c := range AllChips {
		if c == ChipStages {
			continue
		}
		if !s.ChipEnabled(c) {
			t.Errorf("absent chip %q disabled, want visible default", c)
		}
	}
}

func TestLoadToleratesUnknownKeys(t *testing.T) {
	// A newer build's extra keys (an unknown chip + an unknown top-level
	// pref) must not fail the load; known state still applies.
	withConfigRoot(t, `{"chips":{"target":false,"warpFactor":true},"units":"metric"}`)

	s, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none — unknown keys are tolerated", warnings)
	}
	if s.ChipEnabled(ChipTarget) {
		t.Errorf("ChipTarget enabled, want disabled")
	}
}

// TestLoadToleratesRetiredChipIDs (ADR 0051 slice 2b, decision 16): a
// settings.json written by a build before this ADR can name any of the
// five chip ids this ADR retired from AllChips (attitude, launch,
// descent, projectedOrbit, nodes: the standalone chips that folded
// into the eight instrument boxes). Loading it must not warn or fail,
// and every still-live chip named alongside them must still apply.
// Distinct from TestLoadToleratesUnknownKeys above (a hypothetical
// future/unknown key): this one pins the SPECIFIC ids a real older
// install could have on disk today.
func TestLoadToleratesRetiredChipIDs(t *testing.T) {
	withConfigRoot(t, `{"chips":{"attitude":false,"launch":false,"descent":false,"projectedOrbit":false,"nodes":false,"stages":false}}`)

	s, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none — retired chip ids are tolerated like any unknown key", warnings)
	}
	if s.ChipEnabled(ChipStages) {
		t.Errorf("ChipStages enabled, want disabled (explicitly set false alongside the retired ids)")
	}
	for _, c := range AllChips {
		if c == ChipStages {
			continue
		}
		if !s.ChipEnabled(c) {
			t.Errorf("chip %q disabled by a retired-id file, want visible default", c)
		}
	}
}

func TestLoadMalformedWarnsAndDefaults(t *testing.T) {
	withConfigRoot(t, `{not valid json`)

	s, warnings := Load()
	if len(warnings) != 1 {
		t.Fatalf("warnings = %d, want 1 for malformed JSON", len(warnings))
	}
	for _, c := range AllChips {
		if !s.ChipEnabled(c) {
			t.Errorf("malformed file: chip %q disabled, want visible default", c)
		}
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	withConfigRoot(t, "")

	s := Default()
	s.SetChip(ChipNodes, false)
	s.SetChip(ChipCapture, false)
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if got.ChipEnabled(ChipNodes) {
		t.Errorf("ChipNodes enabled after round-trip, want disabled")
	}
	if got.ChipEnabled(ChipCapture) {
		t.Errorf("ChipCapture enabled after round-trip, want disabled")
	}
	if !got.ChipEnabled(ChipTarget) {
		t.Errorf("ChipTarget disabled after round-trip, want visible default")
	}
}

func TestKeyboardLayoutRoundTrips(t *testing.T) {
	withConfigRoot(t, "")

	// Default omits the field — an absent file is QWERTY (empty string).
	if got := Default().KeyboardLayout; got != "" {
		t.Errorf("Default KeyboardLayout = %q, want empty", got)
	}

	s := Default()
	s.KeyboardLayout = "qwertz"
	s.SetChip(ChipNodes, false) // co-persisted alongside the layout
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if got.KeyboardLayout != "qwertz" {
		t.Errorf("KeyboardLayout = %q after round-trip, want qwertz", got.KeyboardLayout)
	}
	if got.ChipEnabled(ChipNodes) {
		t.Errorf("chip override lost when layout co-persisted")
	}
}

func TestTutorialDefaultsOnChallengesDefaultOff(t *testing.T) {
	// Flight School is on unless switched off; the Challenge ladder stays
	// opt-in (grilled 2026-09-04, #425).
	s := Default()
	if !s.TutorialOn() {
		t.Error("Tutorial should default ON (never-decided reads as on)")
	}
	if s.ChallengesEnabled {
		t.Error("Challenges should default OFF")
	}
}

// TestLoadReadsTutorialOn: every on-disk state short of an explicit off
// reads Flight School as ON.
func TestLoadReadsTutorialOn(t *testing.T) {
	for _, c := range []struct{ name, file string }{
		// An absent settings.json — the fresh-install case — must read as
		// Flight School on, not just Default() in memory.
		{"missing file", ""},
		// A pre-#425 file that explicitly recorded true (hand-edited, or
		// from a build where the field briefly round-tripped true) must
		// still read on under the new pointer representation.
		{"legacy tutorialEnabled true", `{"tutorialEnabled": true}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			withConfigRoot(t, c.file)
			got, warnings := Load()
			if len(warnings) != 0 {
				t.Fatalf("warnings = %v, want none", warnings)
			}
			if !got.TutorialOn() {
				t.Error("Tutorial should read ON")
			}
		})
	}
}

func TestExplicitTutorialOffPersistsAcrossRestart(t *testing.T) {
	// The ONLY thing that silences Flight School: an explicit off chosen
	// in the Settings screen, and it must survive a reload.
	withConfigRoot(t, "")

	s := Default()
	s.SetTutorialEnabled(false)
	s.SetChip(ChipNodes, false) // co-persisted, mirrors prior test's shape
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if got.TutorialOn() {
		t.Error("explicit Tutorial off did not persist across round-trip")
	}
	if got.ChallengesEnabled {
		t.Error("ChallengesEnabled flipped on across round-trip")
	}
	if got.ChipEnabled(ChipNodes) {
		t.Error("chip override lost when mission toggle co-persisted")
	}
}

func TestExplicitTutorialOnRoundTrips(t *testing.T) {
	withConfigRoot(t, "")

	s := Default()
	s.SetTutorialEnabled(true)
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if !got.TutorialOn() {
		t.Error("explicit Tutorial on lost across round-trip")
	}
}

func TestAutosaveIntervalDefaultsToFiveMinutes(t *testing.T) {
	// The zero value / an absent file means the 5-minute default
	// (ADR 0033 §E), not "off".
	s := Default()
	if got := s.AutosaveIntervalMinutes(); got != DefaultAutosaveIntervalMin {
		t.Errorf("AutosaveIntervalMinutes = %d, want %d", got, DefaultAutosaveIntervalMin)
	}
	if got := s.AutosaveInterval(); got != 5*time.Minute {
		t.Errorf("AutosaveInterval = %v, want 5m", got)
	}
}

func TestAutosaveIntervalAbsentFieldYieldsDefault(t *testing.T) {
	// A pre-v0.26 settings.json has no autosaveIntervalMin key; loading
	// it must yield the 5-minute default, not off.
	withConfigRoot(t, `{"chips":{"stages":false}}`)

	s, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if got := s.AutosaveIntervalMinutes(); got != DefaultAutosaveIntervalMin {
		t.Errorf("AutosaveIntervalMinutes = %d, want default %d", got, DefaultAutosaveIntervalMin)
	}
}

func TestAutosaveIntervalRoundTrips(t *testing.T) {
	withConfigRoot(t, "")

	s := Default()
	s.SetAutosaveIntervalMin(15)
	s.SetChip(ChipNodes, false) // co-persisted alongside the interval
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if got.AutosaveIntervalMinutes() != 15 {
		t.Errorf("AutosaveIntervalMinutes = %d after round-trip, want 15", got.AutosaveIntervalMinutes())
	}
	if got.ChipEnabled(ChipNodes) {
		t.Error("chip override lost when interval co-persisted")
	}
}

func TestAutosaveIntervalOffRoundTrips(t *testing.T) {
	// The omitempty trap: an explicit 0 ("off") must survive a
	// Save/Load round-trip and NOT collapse back to the 5-min default.
	withConfigRoot(t, "")

	s := Default()
	s.SetAutosaveIntervalMin(0)
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if got.AutosaveIntervalMinutes() != 0 {
		t.Errorf("AutosaveIntervalMinutes = %d after round-trip, want 0 (off)", got.AutosaveIntervalMinutes())
	}
	if got.AutosaveInterval() != 0 {
		t.Errorf("AutosaveInterval = %v, want 0 (disabled)", got.AutosaveInterval())
	}
}

func TestAutosaveIntervalNegativeClampsToOff(t *testing.T) {
	// A hand-edited negative value degrades to "off" rather than a
	// nonsense negative duration.
	withConfigRoot(t, `{"autosaveIntervalMin":-3}`)

	s, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if got := s.AutosaveIntervalMinutes(); got != 0 {
		t.Errorf("AutosaveIntervalMinutes = %d, want 0 (clamped)", got)
	}
}

func TestNextAutosaveIntervalCyclesSteps(t *testing.T) {
	// Cycling walks the canonical steps in order and wraps from the last
	// back to Off.
	cur := AutosaveIntervalSteps[0]
	for i := 1; i <= len(AutosaveIntervalSteps); i++ {
		cur = NextAutosaveIntervalMin(cur)
		want := AutosaveIntervalSteps[i%len(AutosaveIntervalSteps)]
		if cur != want {
			t.Fatalf("step %d: NextAutosaveIntervalMin = %d, want %d", i, cur, want)
		}
	}
	// A value outside the canonical list (hand-edited file) re-enters the
	// cycle at the first step.
	if got := NextAutosaveIntervalMin(7); got != AutosaveIntervalSteps[0] {
		t.Errorf("NextAutosaveIntervalMin(7) = %d, want %d (re-enter cycle)", got, AutosaveIntervalSteps[0])
	}
}

func TestAutosaveIntervalStepsIncludeDefaultAndOff(t *testing.T) {
	// The Settings row cycles AutosaveIntervalSteps; the default and the
	// off state must both be reachable.
	hasDefault, hasOff := false, false
	for _, v := range AutosaveIntervalSteps {
		if v == DefaultAutosaveIntervalMin {
			hasDefault = true
		}
		if v == 0 {
			hasOff = true
		}
	}
	if !hasDefault || !hasOff {
		t.Errorf("AutosaveIntervalSteps = %v, want both 0 (off) and %d (default) present",
			AutosaveIntervalSteps, DefaultAutosaveIntervalMin)
	}
}

func TestSaveIsIdempotent(t *testing.T) {
	withConfigRoot(t, "")

	s := Default()
	s.SetChip(ChipEngine, false)
	if err := Save(s); err != nil {
		t.Fatalf("first Save: %v", err)
	}
	first, _ := Load()
	if err := Save(first); err != nil {
		t.Fatalf("second Save: %v", err)
	}
	second, _ := Load()

	for _, c := range AllChips {
		if first.ChipEnabled(c) != second.ChipEnabled(c) {
			t.Errorf("chip %q differs across re-save: %v then %v",
				c, first.ChipEnabled(c), second.ChipEnabled(c))
		}
	}
}

func TestSaveOmitsDefaultsWhenNoOverrides(t *testing.T) {
	// Saving the all-defaults Settings must not write a "chips" object —
	// the absent/empty map represents "all on" at zero cost.
	path := withConfigRoot(t, "")

	if err := Save(Default()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := raw["chips"]; ok {
		t.Errorf("default Save wrote a %q key; want it omitted, got %s", "chips", data)
	}
	if _, ok := raw["autosaveIntervalMin"]; ok {
		t.Errorf("default Save wrote an %q key; want it omitted (absent = 5-min default), got %s",
			"autosaveIntervalMin", data)
	}
}

func TestSaveCreatesConfigDir(t *testing.T) {
	// Point XDG at a temp root but do NOT pre-create the
	// terminal-space-program dir; Save must mkdir it.
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)

	s := Default()
	s.SetChip(ChipStages, false)
	if err := Save(s); err != nil {
		t.Fatalf("Save into nonexistent dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "terminal-space-program", "settings.json")); err != nil {
		t.Errorf("settings.json not created: %v", err)
	}
}

func TestPathHonoursXDGConfigHome(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/custom/xdg")
	want := filepath.Join("/custom/xdg", "terminal-space-program", "settings.json")
	if got := Path(); got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestPathFallsBackToHomeConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir: %v", err)
	}
	want := filepath.Join(home, ".config", "terminal-space-program", "settings.json")
	if got := Path(); got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestChipLabelsCoverAllChips(t *testing.T) {
	// Every Chip in the UI-facing list must have an explicit label so the
	// Settings screen never renders a raw key.
	for _, c := range AllChips {
		if _, ok := chipLabels[c]; !ok {
			t.Errorf("chip %q has no label", c)
		}
	}
}

// The Orbit-metrics readout is intentionally NOT a toggleable Chip — a
// player must never be able to permanently hide their current orbit from
// the Settings screen (it stays F2-Declutter-hideable in the tui). Guards
// against it being re-added to the toggle set.
func TestOrbitMetricsNotToggleable(t *testing.T) {
	for _, c := range AllChips {
		if c == Chip("orbitMetrics") {
			t.Errorf("orbitMetrics must not be a toggleable Chip (it is always-on)")
		}
	}
}

func TestEmptyReadingsDefaultsToTidy(t *testing.T) {
	for _, raw := range []string{"", "bogus", "TIDY", "Full "} {
		s := Settings{EmptyReadings: raw}
		if got := s.EmptyReadingsMode(); got != EmptyTidy {
			t.Errorf("EmptyReadings=%q -> %q, want tidy", raw, got)
		}
	}
	if Default().EmptyReadingsMode() != EmptyTidy {
		t.Error("Default() must read Tidy")
	}
}

func TestEmptyReadingsCycleAndRoundTrip(t *testing.T) {
	m := EmptyFull
	var seen []EmptyReadingsMode
	for i := 0; i < 4; i++ {
		seen = append(seen, m)
		m = NextEmptyReadings(m)
	}
	if seen[0] != EmptyFull || seen[1] != EmptyTidy || seen[2] != EmptyCompact || seen[3] != EmptyFull {
		t.Errorf("cycle = %v, want full, tidy, compact, full", seen)
	}
	if NextEmptyReadings("bogus") != EmptyCompact {
		t.Error("unknown reads as Tidy, so next is Compact")
	}

	p := withConfigRoot(t, "")
	s := Default()
	s.SetEmptyReadings(EmptyCompact)
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, _ := os.ReadFile(p)
	if !strings.Contains(string(raw), `"emptyReadings": "compact"`) && !strings.Contains(string(raw), `"emptyReadings":"compact"`) {
		t.Errorf("settings.json missing emptyReadings key: %s", raw)
	}
	got, _ := Load()
	if got.EmptyReadingsMode() != EmptyCompact {
		t.Errorf("round-trip = %q, want compact", got.EmptyReadingsMode())
	}
	// An unknown value on disk loads as Tidy.
	if err := os.WriteFile(p, []byte(`{"emptyReadings":"nonsense"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, _ = Load()
	if got.EmptyReadingsMode() != EmptyTidy {
		t.Errorf("unknown on disk = %q, want tidy", got.EmptyReadingsMode())
	}
}

func TestRecordingWindowDefaultsToSevenDays(t *testing.T) {
	if got := Default().RecordingWindow(); got != 7 {
		t.Errorf("RecordingWindow = %d, want 7", got)
	}
}

func TestRecordingWindowRoundTrips(t *testing.T) {
	withConfigRoot(t, "")
	s := Default()
	s.SetRecordingWindowDays(14)
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, warnings := Load()
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if got.RecordingWindow() != 14 {
		t.Errorf("RecordingWindow = %d after round-trip, want 14", got.RecordingWindow())
	}
}

func TestRecordingWindowBelowOneReadsDefault(t *testing.T) {
	for _, c := range []struct{ in, want int }{{0, 7}, {-1, 7}, {1, 1}} {
		var s Settings
		s.SetRecordingWindowDays(c.in)
		if got := s.RecordingWindow(); got != c.want {
			t.Errorf("RecordingWindow(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestNextRecordingWindowCyclesSteps(t *testing.T) {
	cur := RecordingWindowSteps[0]
	for i := 1; i <= len(RecordingWindowSteps); i++ {
		cur = NextRecordingWindowDays(cur)
		if want := RecordingWindowSteps[i%len(RecordingWindowSteps)]; cur != want {
			t.Fatalf("step %d: got %d, want %d", i, cur, want)
		}
	}
	if got := NextRecordingWindowDays(30); got != 1 {
		t.Errorf("Next(30) = %d, want 1 (wrap)", got)
	}
	if got := NextRecordingWindowDays(5); got != 1 {
		t.Errorf("Next(5) = %d, want 1 (off-list re-enters)", got)
	}
}

func TestLookDefaultsToDotsCyclesAndRoundTrips(t *testing.T) {
	for _, raw := range []string{"", "bogus", "SOLID-FINE"} {
		if got := (Settings{LookName: raw}).LookMode(); got != LookDots {
			t.Errorf("look %q reads %q, want dots", raw, got)
		}
	}
	if NextLook(LookDots) != LookSolidCoarse || NextLook(LookSolidCoarse) != LookSolidFine || NextLook(LookSolidFine) != LookDots || NextLook("bogus") != LookSolidCoarse {
		t.Error("F8 cycle is not dots -> solid-coarse -> solid-fine -> dots")
	}
	if strings.Contains(string(mustJSON(t, Default())), "look") {
		t.Error("an unset look must cost no bytes on disk")
	}
	withConfigRoot(t, "")
	s := Default()
	for _, l := range []Look{LookSolidCoarse, LookSolidFine} {
		s.SetLook(l)
		if err := Save(s); err != nil {
			t.Fatal(err)
		}
		if got, _ := Load(); got.LookMode() != l {
			t.Errorf("round trip = %q, want %q", got.LookMode(), l)
		}
	}
}

// F6 (ADR 0080 decision 9): both by default and for anything unknown, four
// steps that wrap, each step's relief and clouds, and the choice round-trips
// (an unset one costs no bytes).
func TestGroundDefaultsToBothStepsAndRoundTrips(t *testing.T) {
	for _, raw := range []string{"", "bogus", "RELIEF"} {
		if got := (Settings{GroundName: raw}).GroundMode(); got != GroundAll {
			t.Errorf("ground %q reads %q, want clouds-relief", raw, got)
		}
	}
	want := map[Ground][3]any{ // next, relief, clouds
		GroundAll: {GroundRelief, true, true}, GroundRelief: {GroundClouds, true, false},
		GroundClouds: {GroundNone, false, true}, GroundNone: {GroundAll, false, false},
	}
	for g, w := range want {
		if NextGround(g) != w[0] || g.Relief() != w[1] || g.Clouds() != w[2] {
			t.Errorf("%q: next %q relief %v clouds %v, want %v", g, NextGround(g), g.Relief(), g.Clouds(), w)
		}
	}
	if NextGround("bogus") != GroundRelief {
		t.Error("an unknown ground does not step as both")
	}
	if strings.Contains(string(mustJSON(t, Default())), "ground") {
		t.Error("an unset ground must cost no bytes on disk")
	}
	withConfigRoot(t, "")
	s := Default()
	for _, g := range GroundSteps {
		s.SetGround(g)
		if err := Save(s); err != nil {
			t.Fatal(err)
		}
		if got, _ := Load(); got.GroundMode() != g {
			t.Errorf("round trip = %q, want %q", got.GroundMode(), g)
		}
	}
}

// #1077: the look a player with none saved starts on comes from the terminal:
// solid fine in the ones known to draw it, dots elsewhere, never coarse; tmux
// and screen are dots even with a known TERM_PROGRAM behind them; a saved look
// (saved "dots" included) beats the default; and the default is never written.
func TestStartingLookFollowsTheTerminalAndASavedLookWins(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	for _, c := range []struct {
		name string
		env  func(string) string
		want Look
	}{
		{"nothing set", env(), LookDots},
		{"rex", env("TERM_PROGRAM", "rex", "TERM", "xterm-256color"), LookSolidFine},
		{"ghostty by program", env("TERM_PROGRAM", "ghostty"), LookSolidFine},
		{"ghostty by TERM", env("TERM", "xterm-ghostty"), LookSolidFine},
		{"kitty by TERM", env("TERM", "xterm-kitty"), LookSolidFine},
		{"kitty by window id", env("KITTY_WINDOW_ID", "3", "TERM", "xterm-256color"), LookSolidFine},
		{"foot", env("TERM", "foot-direct"), LookSolidFine},
		{"apple terminal", env("TERM_PROGRAM", "Apple_Terminal"), LookDots},
		{"iterm", env("TERM_PROGRAM", "iTerm.app"), LookDots},
		{"tmux inside rex", env("TERM_PROGRAM", "rex", "TMUX", "/tmp/tmux-1/default,1,0", "TERM", "screen-256color"), LookDots},
		{"tmux by TERM only", env("TERM_PROGRAM", "ghostty", "TERM", "tmux-256color"), LookDots},
		{"screen by STY", env("TERM_PROGRAM", "rex", "STY", "12.pts-0"), LookDots},
		{"screen by TERM", env("TERM_PROGRAM", "rex", "TERM", "screen"), LookDots},
	} {
		if got := DetectLook(c.env); got != c.want {
			t.Errorf("%s: DetectLook = %q, want %q", c.name, got, c.want)
		}
		if got := DetectLook(c.env); got == LookSolidCoarse {
			t.Errorf("%s: a new player must never start on solid coarse", c.name)
		}
	}
	// Nothing saved: the default shows. Anything saved: it wins, "dots" too.
	if got := (Settings{LookDefault: LookSolidFine}).LookMode(); got != LookSolidFine {
		t.Errorf("no saved look, default solid fine: got %q", got)
	}
	for _, saved := range []Look{LookDots, LookSolidCoarse, LookSolidFine} {
		if got := (Settings{LookName: string(saved), LookDefault: LookSolidFine}).LookMode(); got != saved {
			t.Errorf("saved %q lost to the default: got %q", saved, got)
		}
	}
	if got := (Settings{LookName: "bogus", LookDefault: LookSolidFine}).LookMode(); got != LookDots {
		t.Errorf("an unrecognised saved value reads %q, want dots", got)
	}
	if strings.Contains(string(mustJSON(t, Settings{LookDefault: LookSolidFine})), "solid") {
		t.Error("the starting default was written to settings.json")
	}
}

func mustJSON(t *testing.T, s Settings) []byte {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ADR 0078 decision 5: the coverage row cycles now -> over a lap -> off ->
// now, starts on now, and the lap step survives a save and load.
func TestCycleCoverage(t *testing.T) {
	s := Default()
	if !s.ChipEnabled(ChipCoverageNow) || s.CoverageLap {
		t.Fatalf("default is not the now step: %+v", s)
	}
	for i, want := range []struct{ now, lap bool }{{false, true}, {false, false}, {true, false}, {false, true}} {
		s.CycleCoverage()
		if s.ChipEnabled(ChipCoverageNow) != want.now || s.CoverageLap != want.lap {
			t.Fatalf("press %d: now=%v lap=%v, want %v", i+1, s.ChipEnabled(ChipCoverageNow), s.CoverageLap, want)
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Settings
	if err := json.Unmarshal(b, &back); err != nil || !back.CoverageLap || back.ChipEnabled(ChipCoverageNow) {
		t.Errorf("round trip lost the lap step: %+v (%v)", back, err)
	}
}
