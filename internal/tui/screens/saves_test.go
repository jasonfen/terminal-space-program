package screens

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jasonfen/terminal-space-program/internal/save"
	"github.com/jasonfen/terminal-space-program/internal/tui/keytest"
)

// savesTheme returns a style-free Theme so rendered output is plain
// text (assertable with strings.Contains without ANSI noise).
func savesTheme() Theme {
	return Theme{
		Primary: lipgloss.NewStyle(),
		Warning: lipgloss.NewStyle(),
		Alert:   lipgloss.NewStyle(),
		Dim:     lipgloss.NewStyle(),
		Footer:  lipgloss.NewStyle(),
		Title:   lipgloss.NewStyle(),
	}
}

// savesFixture returns three entries the way save.List would: newest
// SavedAt first — a named save, an autosave, and a Meta-less legacy
// import stand-in (blank in-game date + system, per the S1/S2 handoff).
func savesFixture() []save.SaveInfo {
	return []save.SaveInfo{
		{
			ID: "save-100.json",
			Meta: save.Meta{
				Name:             "Apollo run",
				SavedAt:          time.Date(2026, 7, 11, 10, 0, 0, 0, time.UTC),
				InGameEpoch:      time.Date(2000, 3, 14, 0, 0, 0, 0, time.UTC),
				ActiveVesselName: "Kern Stack",
				SystemName:       "Sol",
			},
			Lane: save.LaneNamed,
		},
		{
			ID: "autosave-1.json",
			Meta: save.Meta{
				SavedAt:          time.Date(2026, 7, 11, 9, 0, 0, 0, time.UTC),
				InGameEpoch:      time.Date(2000, 3, 13, 0, 0, 0, 0, time.UTC),
				ActiveVesselName: "Probe IV",
				SystemName:       "Lumen",
			},
			Lane: save.LaneAutosave,
		},
		{
			ID: "save-42.json",
			Meta: save.Meta{
				// Meta-less legacy header: SavedAt backfilled from ClockT0,
				// everything else zero.
				SavedAt: time.Date(2026, 7, 10, 8, 0, 0, 0, time.UTC),
			},
			Lane: save.LaneNamed,
		},
	}
}

func keyRunes(s string) tea.KeyPressMsg {
	return keytest.Runes([]rune(s))
}

var (
	keyEnter = keytest.Code(tea.KeyEnter)
	keyEsc   = keytest.Code(tea.KeyEsc)
	keyDown  = keytest.Code(tea.KeyDown)
)

// TestSavesListRendersRows — the plan's "List renders N rows with the
// expected columns; newest-first ordering": every entry appears with
// its name / saved-at / in-game date / vessel columns, reserved lanes
// carry a badge, and the row order preserves the (already
// newest-first) List order. Meta-less entries render a blank in-game
// date rather than the zero time.
func TestSavesListRendersRows(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, savesFixture(), "default")
	out := sc.Render(110, 40)

	for _, want := range []string{
		"Apollo run", "2000-03-14", "Kern Stack", // named row columns
		"[AUTOSAVE 1]", "2000-03-13", "Probe IV", // autosave badge + columns
		"(unnamed)", // Meta-less legacy entry
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q\n%s", want, out)
		}
	}
	// Saved-at column renders in local time with the shared layout.
	wantSavedAt := time.Date(2026, 7, 11, 10, 0, 0, 0, time.UTC).Local().Format("2006-01-02 15:04")
	if !strings.Contains(out, wantSavedAt) {
		t.Errorf("render missing saved-at %q\n%s", wantSavedAt, out)
	}
	// Zero InGameEpoch must be blank, never the zero-time text.
	if strings.Contains(out, "0001-01-01") {
		t.Errorf("Meta-less entry rendered a zero in-game date\n%s", out)
	}
	// Newest-first: the given order is preserved on screen.
	iApollo := strings.Index(out, "Apollo run")
	iAuto := strings.Index(out, "[AUTOSAVE 1]")
	iLegacy := strings.Index(out, "(unnamed)")
	if !(iApollo < iAuto && iAuto < iLegacy) {
		t.Errorf("rows out of order: apollo=%d auto=%d legacy=%d", iApollo, iAuto, iLegacy)
	}
}

// TestSavesSaveModeShowsNewRow — save-mode prepends the "＋ New save…"
// row; load-mode does not.
func TestSavesSaveModeShowsNewRow(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, savesFixture(), "default")
	if out := sc.Render(110, 40); !strings.Contains(out, "New save") {
		t.Errorf("save-mode render missing the New save row\n%s", out)
	}
	sc.Open(SavesModeLoad, savesFixture(), "default")
	if out := sc.Render(110, 40); strings.Contains(out, "New save") {
		t.Errorf("load-mode render must not show the New save row\n%s", out)
	}
}

// TestSavesSaveAsDefaultName — Enter on the New save row opens the
// name input prefilled with the default (active vessel + in-game
// day); Enter again commits a SavesActionSaveNew carrying it.
func TestSavesSaveAsDefaultName(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, savesFixture(), "Kern Stack: 2000-03-14")

	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionNone {
		t.Fatalf("enter on New save row returned %v, want None (opens naming)", cmd.Kind)
	}
	if out := sc.Render(110, 40); !strings.Contains(out, "Kern Stack: 2000-03-14") {
		t.Fatalf("naming input not prefilled with the default name\n%s", out)
	}
	cmd := sc.HandleKey(keyEnter)
	if cmd.Kind != SavesActionSaveNew || cmd.Name != "Kern Stack: 2000-03-14" {
		t.Fatalf("commit = %+v, want SaveNew with the default name", cmd)
	}
}

// TestSavesSaveAsWhitespaceFallsBack — an all-whitespace name falls
// back to the default rather than writing a nameless save.
func TestSavesSaveAsWhitespaceFallsBack(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, nil, "fallback name")
	sc.HandleKey(keyEnter) // open naming
	sc.input.SetValue("   ")
	cmd := sc.HandleKey(keyEnter)
	if cmd.Kind != SavesActionSaveNew || cmd.Name != "fallback name" {
		t.Fatalf("commit = %+v, want SaveNew with the fallback default", cmd)
	}
}

// TestSavesOverwriteTargetsSelectedFile — with two rows sharing the
// SAME display name, Enter in save-mode confirms and the command
// carries the selected row's ID, not a name match.
func TestSavesOverwriteTargetsSelectedFile(t *testing.T) {
	twin := func(id string, at time.Time) save.SaveInfo {
		return save.SaveInfo{
			ID:   id,
			Meta: save.Meta{Name: "Twin", SavedAt: at},
			Lane: save.LaneNamed,
		}
	}
	entries := []save.SaveInfo{
		twin("save-2.json", time.Date(2026, 7, 11, 10, 0, 0, 0, time.UTC)),
		twin("save-1.json", time.Date(2026, 7, 11, 9, 0, 0, 0, time.UTC)),
	}
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, entries, "default")

	// Rows: [＋ New save…, save-2, save-1] — select the OLDER twin.
	sc.HandleKey(keyDown)
	sc.HandleKey(keyDown)
	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionNone {
		t.Fatalf("enter on named row returned %v, want None (confirm gate)", cmd.Kind)
	}
	if sc.ActiveCard() == nil || !strings.Contains(sc.ActiveCard().Render(), "Overwrite") {
		t.Fatalf("no overwrite card raised")
	}
	cmd := sc.HandleKey(keyRunes("y"))
	if cmd.Kind != SavesActionOverwrite || cmd.ID != "save-1.json" {
		t.Fatalf("confirm = %+v, want Overwrite of save-1.json (the selected file)", cmd)
	}
}

// TestSavesReservedLaneNotOverwritable — Enter in save-mode on a
// reserved lane is a no-op (§F: loadable + deletable only).
func TestSavesReservedLaneNotOverwritable(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, savesFixture(), "default")
	// Rows: [new, named, autosave, legacy] — cursor to the autosave.
	sc.HandleKey(keyDown)
	sc.HandleKey(keyDown)
	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionNone {
		t.Fatalf("enter on reserved lane returned %v, want None", cmd.Kind)
	}
	if out := sc.Render(110, 40); strings.Contains(out, "Overwrite") {
		t.Fatalf("reserved lane opened an overwrite confirm\n%s", out)
	}
}

// TestSavesRenameNamedRow — r on a named row opens the input prefilled
// with the current name; committing returns SavesActionRename with the
// row's ID and the new name.
func TestSavesRenameNamedRow(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, savesFixture(), "default")
	if cmd := sc.HandleKey(keyRunes("r")); cmd.Kind != SavesActionNone {
		t.Fatalf("r returned %v, want None (opens naming)", cmd.Kind)
	}
	if got := sc.input.Value(); got != "Apollo run" {
		t.Fatalf("rename input prefill = %q, want the current name", got)
	}
	sc.input.SetValue("Apollo 11")
	cmd := sc.HandleKey(keyEnter)
	if cmd.Kind != SavesActionRename || cmd.ID != "save-100.json" || cmd.Name != "Apollo 11" {
		t.Fatalf("commit = %+v, want Rename save-100.json → Apollo 11", cmd)
	}
}

// TestSavesRenameReservedLaneDisabled — r on a reserved lane is a
// no-op: no naming state, no command (§F).
func TestSavesRenameReservedLaneDisabled(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, savesFixture(), "default")
	sc.HandleKey(keyDown) // cursor to the autosave row
	if cmd := sc.HandleKey(keyRunes("r")); cmd.Kind != SavesActionNone {
		t.Fatalf("r on reserved lane returned %v, want None", cmd.Kind)
	}
	if sc.state != savesStateBrowse {
		t.Fatalf("r on reserved lane left browse state (state=%v)", sc.state)
	}
}

// TestSavesLoadConfirmGate — the plan's "load path emits the confirm
// gate before the world swap": Enter renders the §H prompt and returns
// no command; n backs out; y returns SavesActionLoad with the ID.
func TestSavesLoadConfirmGate(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, savesFixture(), "default")

	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionNone {
		t.Fatalf("enter returned %v before the confirm gate", cmd.Kind)
	}
	if sc.ActiveCard() == nil || !strings.Contains(sc.ActiveCard().Render(), "discards the current state") {
		t.Fatalf("missing the load card")
	}
	if cmd := sc.HandleKey(keyRunes("n")); cmd.Kind != SavesActionNone {
		t.Fatalf("n returned %v, want None (back to browse)", cmd.Kind)
	}
	sc.HandleKey(keyEnter)
	cmd := sc.HandleKey(keyRunes("y"))
	if cmd.Kind != SavesActionLoad || cmd.ID != "save-100.json" {
		t.Fatalf("confirm = %+v, want Load save-100.json", cmd)
	}
}

// TestSavesDeleteConfirm — d opens a delete confirm (destructive, §H);
// y returns SavesActionDelete with the ID. Reserved lanes are
// deletable too (§F).
func TestSavesDeleteConfirm(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, savesFixture(), "default")
	sc.HandleKey(keyDown) // the autosave row — reserved lanes delete fine
	if cmd := sc.HandleKey(keyRunes("d")); cmd.Kind != SavesActionNone {
		t.Fatalf("d returned %v, want None (confirm gate)", cmd.Kind)
	}
	if sc.ActiveCard() == nil || !strings.Contains(sc.ActiveCard().Render(), "Delete") {
		t.Fatalf("missing the delete card")
	}
	cmd := sc.HandleKey(keyRunes("y"))
	if cmd.Kind != SavesActionDelete || cmd.ID != "autosave-1.json" {
		t.Fatalf("confirm = %+v, want Delete autosave-1.json", cmd)
	}
}

// TestSavesUnreadableRowNotLoadable — finding 6. An Unreadable entry
// (corrupt / newer-version) renders with its reason label but is NOT
// loadable or renamable; it stays deletable so the player can clear it.
func TestSavesUnreadableRowNotLoadable(t *testing.T) {
	entries := []save.SaveInfo{
		{ID: "save-newer.json", Lane: save.LaneNamed, Unreadable: true, Note: "newer version"},
	}
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, entries, "default")

	out := sc.Render(110, 40)
	if !strings.Contains(out, "unreadable (newer version)") {
		t.Fatalf("unreadable row missing its reason label\n%s", out)
	}
	// A directory holding a file must never read as empty.
	if strings.Contains(out, "no saves yet") {
		t.Errorf("rendered the empty-list message despite a listed (unreadable) entry\n%s", out)
	}

	// Enter must NOT open a load confirm — nothing to hydrate.
	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionNone {
		t.Fatalf("enter on unreadable row returned %v, want None", cmd.Kind)
	}
	if sc.ActiveCard() != nil {
		t.Errorf("unreadable row opened a load confirm")
	}
	// Rename disabled.
	if cmd := sc.HandleKey(keyRunes("r")); cmd.Kind != SavesActionNone || sc.state != savesStateBrowse {
		t.Fatalf("r on unreadable row: cmd=%v state=%v, want no-op", cmd.Kind, sc.state)
	}
	// Delete still works — the player can clear the bad file.
	sc.HandleKey(keyRunes("d"))
	cmd := sc.HandleKey(keyRunes("y"))
	if cmd.Kind != SavesActionDelete || cmd.ID != "save-newer.json" {
		t.Fatalf("delete of unreadable = %+v, want Delete save-newer.json", cmd)
	}
}

// TestSavesSetEntriesClampsCursor — refreshing the list after a delete
// keeps the cursor in range.
func TestSavesSetEntriesClampsCursor(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, savesFixture(), "default")
	sc.HandleKey(keyDown)
	sc.HandleKey(keyDown) // cursor on the last row
	sc.SetEntries(savesFixture()[:1])
	if sc.cursor != 0 {
		t.Fatalf("cursor = %d after shrink to 1 row, want 0", sc.cursor)
	}
	// And an emptied list renders its placeholder without panicking.
	sc.SetEntries(nil)
	if out := sc.Render(110, 40); !strings.Contains(out, "no saves") {
		t.Errorf("empty list missing placeholder\n%s", out)
	}
	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionNone {
		t.Errorf("enter on empty list returned %v, want None", cmd.Kind)
	}
}

// TestSavesEscCancels — esc in browse state returns Cancel; esc in a
// confirm or naming state only backs out to browse.
func TestSavesEscCancels(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, savesFixture(), "default")
	sc.HandleKey(keyEnter) // confirm-load
	if cmd := sc.HandleKey(keyEsc); cmd.Kind != SavesActionNone {
		t.Fatalf("esc in confirm returned %v, want None (back to browse)", cmd.Kind)
	}
	if cmd := sc.HandleKey(keyEsc); cmd.Kind != SavesActionCancel {
		t.Fatalf("esc in browse returned %v, want Cancel", cmd.Kind)
	}
}

// TestSavesPadCellDisplayWidth — finding 8. padCell measures cells by
// display width (not rune count) and always leaves a trailing gap, so a
// wide-rune (CJK/emoji) cell and an overflowing cell both occupy exactly
// width+gap columns instead of shoving the later columns out of line or
// fusing into them.
func TestSavesPadCellDisplayWidth(t *testing.T) {
	want := savesColName + lipgloss.Width(savesColGap) // width + gap, in display cells
	cases := map[string]string{
		"ascii-short": "abc",
		"cjk-wide":    "好好好", // 3 runes, 6 display cells
		"overflow":    strings.Repeat("x", 40),
		"exact-fill":  strings.Repeat("A", savesColName),
	}
	for name, in := range cases {
		got := padCell(in, savesColName)
		if w := lipgloss.Width(got); w != want {
			t.Errorf("%s: padCell width = %d display cells, want %d (width+gap)", name, w, want)
		}
	}
	// Overflow ellipsizes rather than fusing.
	over := strings.TrimRight(padCell(strings.Repeat("x", 40), savesColName), " ")
	if !strings.HasSuffix(over, "…") {
		t.Errorf("overflow padCell should ellipsize, got %q", over)
	}
}

// TestSavesRenderNeverExceedsHeight — a terminal too short for even the
// fixed chrome must still not emit more than `height` lines (else the
// alt-screen scrolls the title off the top). Render clamps as a safety
// net below the windowing floor.
func TestSavesRenderNeverExceedsHeight(t *testing.T) {
	var entries []save.SaveInfo
	for i := 0; i < 12; i++ {
		entries = append(entries, save.SaveInfo{
			ID:   fmt.Sprintf("save-%02d.json", i),
			Meta: save.Meta{Name: fmt.Sprintf("game-%02d", i), SavedAt: time.Now()},
			Lane: save.LaneNamed,
		})
	}
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, entries, "default")
	for _, h := range []int{8, 9, 10, 12} {
		out := sc.Render(80, h)
		if lines := strings.Count(out, "\n") + 1; lines > h {
			t.Errorf("Render(_, %d) = %d lines, want <= %d\n%s", h, lines, h, out)
		}
	}
}

// TestSavesListWindowsToHeight — finding 7. A list taller than the height
// budget renders only a cursor-centred window (so the title/header never
// scroll off the top of the alt-screen), with "more" indicators; the
// cursor row stays visible.
func TestSavesListWindowsToHeight(t *testing.T) {
	var entries []save.SaveInfo
	for i := 0; i < 20; i++ {
		entries = append(entries, save.SaveInfo{
			ID:   fmt.Sprintf("save-%02d.json", i),
			Meta: save.Meta{Name: fmt.Sprintf("game-%02d", i), SavedAt: time.Now()},
			Lane: save.LaneNamed,
		})
	}
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, entries, "default")
	for i := 0; i < 10; i++ { // cursor into the middle
		sc.HandleKey(keyDown)
	}

	out := sc.Render(80, 20)
	if lines := strings.Count(out, "\n") + 1; lines > 20 {
		t.Errorf("rendered %d lines, want <= height 20 (windowing failed)\n%s", lines, out)
	}
	if !strings.Contains(out, "game-10") {
		t.Errorf("cursor row game-10 not in the window\n%s", out)
	}
	if strings.Contains(out, "game-00") {
		t.Errorf("far row game-00 rendered despite the window\n%s", out)
	}
	if !strings.Contains(out, "more") {
		t.Errorf("no ↑/↓ more indicator rendered\n%s", out)
	}
}

// TestSavesInGameColumnCarriesTime (#503): the IN-GAME column shows the
// sim date AND time, so two saves on the same sim day are distinguishable.
func TestSavesInGameColumnCarriesTime(t *testing.T) {
	infos := savesFixture()
	infos[0].Meta.InGameEpoch = time.Date(2000, 3, 14, 7, 45, 0, 0, time.UTC)
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, infos, "default")
	out := sc.Render(140, 40)
	if !strings.Contains(out, "2000-03-14 07:45") {
		t.Errorf("in-game column missing date+time\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Apollo run") && !strings.Contains(line, "Kern Stack") {
			t.Errorf("row wrapped or truncated the vessel: %q", line)
		}
	}
}

// TestAutosaveBadgeOrderMatchesSort (#503): badge numbers follow the
// order the list is shown in (1 = newest shown), not the ring slot.
func TestAutosaveBadgeOrderMatchesSort(t *testing.T) {
	mk := func(id string, hour int) save.SaveInfo {
		return save.SaveInfo{ID: id, Lane: save.LaneAutosave, Meta: save.Meta{
			SavedAt:     time.Date(2026, 7, 11, hour, 0, 0, 0, time.UTC),
			InGameEpoch: time.Date(2000, 1, 1, hour, 0, 0, 0, time.UTC),
		}}
	}
	// Newest first, as save.List returns: slot 3, then 1, then 2.
	infos := []save.SaveInfo{mk("autosave-3.json", 12), mk("autosave-1.json", 11), mk("autosave-2.json", 10)}
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeLoad, infos, "default")
	out := sc.Render(140, 40)
	i1 := strings.Index(out, "[AUTOSAVE 1]")
	i2 := strings.Index(out, "[AUTOSAVE 2]")
	i3 := strings.Index(out, "[AUTOSAVE 3]")
	if i1 < 0 || i2 < 0 || i3 < 0 || !(i1 < i2 && i2 < i3) {
		t.Errorf("badges not 1,2,3 top to bottom: %d %d %d\n%s", i1, i2, i3, out)
	}
	// The newest row is slot 3's file but must read AUTOSAVE 1.
	sc.cursor = 0
	if got := sc.displayName(infos[0]); got != "[AUTOSAVE 1]" {
		t.Errorf("newest autosave badge = %q, want [AUTOSAVE 1]", got)
	}
}

// SaveDisplayNames (the --load matcher) must name entries exactly as the
// browser draws them, including the autosave badge numbered by list position.
func TestSaveDisplayNamesMatchBrowser(t *testing.T) {
	infos := []save.SaveInfo{
		{ID: "autosave-2.json", Lane: save.LaneAutosave},
		{ID: "n.json", Lane: save.LaneNamed, Meta: save.Meta{Name: "Landing"}},
		{ID: "autosave-1.json", Lane: save.LaneAutosave},
		{ID: "q.json", Lane: save.LaneQuicksave},
	}
	sc := &SavesScreen{entries: infos}
	for i, got := range SaveDisplayNames(infos) {
		if want := sc.displayName(infos[i]); got != want {
			t.Errorf("entry %d: %q, browser says %q", i, got, want)
		}
	}
	if got := SaveDisplayNames(infos)[2]; got != "[AUTOSAVE 2]" {
		t.Errorf("second autosave = %q", got)
	}
}

// plainPage is a render without its colours.
func plainPage(s string) string { return ansi.Strip(s) }

// TestSavesOpenPage (ADR 0082): no border, the clock top right, the fact line,
// the key line last and naming only what works on the highlighted row, and the
// highlighted row wholly in the primary colour.
func TestSavesOpenPage(t *testing.T) {
	th := plainThemeColored()
	th.Primary = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	sc := NewSavesScreen(th)
	sc.Head = PageHead{Clock: "2000-02-24  warp 1x", Status: "a status", Back: "menu"}
	sc.Open(SavesModeLoad, savesFixture(), "default")
	out := sc.Render(140, 40)
	rows := strings.Split(plainPage(out), "\n")
	if len(rows) != 40 {
		t.Fatalf("%d rows, want 40", len(rows))
	}
	if strings.ContainsAny(plainPage(out), "╭│╰") {
		t.Errorf("an open page has no border:\n%s", out)
	}
	for i, want := range map[int]string{
		1:  "    Load a game",
		2:  "    3 saves",
		4:  "      NAME                          SAVED",
		5:  "    ▸ Apollo run",
		37: "    a status",
		39: "    [↑/↓] move · [enter] load · [/] find · [r] rename · [d] delete · [esc] menu",
	} {
		if !strings.HasPrefix(rows[i], want) {
			t.Errorf("row %d = %q, want prefix %q", i, rows[i], want)
		}
	}
	if !strings.HasSuffix(rows[1], "warp 1x") || lipgloss.Width(rows[1]) != 136 {
		t.Errorf("clock not at the right margin: %q", rows[1])
	}
	first := strings.Split(out, "\n")[5]
	if !strings.Contains(first, th.Primary.Render("▸ "+strings.TrimSpace(plainPage(first))[len("▸ "):])) {
		t.Errorf("the highlighted row is not one primary run: %q", first)
	}
	// The autosave row cannot be renamed, so the key line does not offer it.
	sc.HandleKey(keyDown)
	if line := strings.Split(plainPage(sc.Render(140, 40)), "\n")[39]; strings.Contains(line, "rename") {
		t.Errorf("autosave row offers rename: %q", line)
	}
}

// TestSavesFind: `/` keeps the rows whose name or vessel contains the text,
// capitals ignored; enter acts on the match and esc restores the list with the
// cursor still on it.
func TestSavesFind(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, savesFixture(), "default")
	sc.HandleKey(keyRunes("/"))
	if !sc.CapturingText() {
		t.Fatal("find does not capture text")
	}
	for _, r := range "PROBE" { // a vessel name, on the autosave row
		sc.HandleKey(keyRunes(string(r)))
	}
	out := plainPage(sc.Render(140, 40))
	for _, want := range []string{"find: PROBE▏", "1 of 3 saves", "▸ [AUTOSAVE 1]", "[type] a name or vessel · [esc] clear"} {
		if !strings.Contains(out, want) {
			t.Errorf("find page lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Apollo run") || strings.Contains(out, "New save") {
		t.Errorf("find kept a row that does not match:\n%s", out)
	}
	sc.HandleKey(keyRunes("d")) // a letter here, not delete
	if out := plainPage(sc.Render(140, 40)); sc.ActiveCard() != nil || !strings.Contains(out, `(no save matches "PROBEd")`) || !strings.Contains(out, "0 of 3 saves") {
		t.Errorf("no-match find:\n%s", out)
	}
	sc.HandleKey(keytest.Code(tea.KeyBackspace))
	if cmd := sc.HandleKey(keyEsc); cmd.Kind != SavesActionNone || sc.CapturingText() {
		t.Fatalf("esc on a find = %+v, want only the find cleared", cmd)
	}
	if info, ok := sc.entryAt(sc.cursor); !ok || info.ID != "autosave-1.json" {
		t.Errorf("cursor left the found save: %+v", info)
	}
	// Name matches too, and enter asks to load it.
	sc.Open(SavesModeLoad, savesFixture(), "default")
	sc.HandleKey(keyRunes("/"))
	sc.HandleKey(keyRunes("o"))
	sc.HandleKey(keyRunes("l"))
	sc.HandleKey(keyEnter)
	if sc.ActiveCard() == nil || !strings.Contains(sc.ActiveCard().Render(), "Apollo run") {
		t.Errorf("enter on a match raised no load card for it")
	}
}

// TestSavesTakenName: a new save under a taken name asks to overwrite that
// file, and the way out returns to the name box; a rename onto it stays put.
func TestSavesTakenName(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, savesFixture(), "Apollo run")
	sc.HandleKey(keyEnter)
	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionNone || sc.ActiveCard() == nil {
		t.Fatalf("taken name: got %+v, card %v; want the overwrite card", cmd, sc.ActiveCard())
	}
	sc.HandleKey(keyRunes("n"))
	if sc.state != savesStateNameNew || sc.input.Value() != "Apollo run" {
		t.Fatalf("way out: state %v, box %q; want the name box as typed", sc.state, sc.input.Value())
	}
	sc.HandleKey(keyEnter)
	if cmd := sc.HandleKey(keyRunes("y")); cmd.Kind != SavesActionOverwrite || cmd.ID != "save-100.json" {
		t.Fatalf("yes = %+v, want Overwrite of save-100.json", cmd)
	}

	entries := savesFixture()
	entries[2].Meta.Name = "Other"
	sc.Open(SavesModeLoad, entries, "")
	sc.HandleKey(keyRunes("r"))
	sc.input.SetValue("Other")
	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionNone || !strings.Contains(sc.Render(140, 40), "name taken") {
		t.Fatalf("rename onto a taken name = %+v, want it refused and said", cmd)
	}
	sc.input.SetValue("Apollo run") // its own name is free
	if cmd := sc.HandleKey(keyEnter); cmd.Kind != SavesActionRename {
		t.Fatalf("rename to its own name = %+v, want Rename", cmd)
	}
}

// TestSavesNewRowStandsOut: New save is styled apart, cursor on it or not, and
// its name is typed in its place, in the same style.
func TestSavesNewRowStandsOut(t *testing.T) {
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, savesFixture(), "x")
	want := actionStyle.Render("New save")
	for _, on := range []string{"on it", "off it"} {
		if !strings.Contains(sc.Render(140, 40), want) || want == "New save" {
			t.Errorf("cursor %s: New save is not in the action style", on)
		}
		sc.HandleKey(keyDown)
	}
	sc.Open(SavesModeSave, savesFixture(), "Moon trip")
	sc.HandleKey(keyEnter)
	out := sc.Render(140, 40)
	if !strings.Contains(out, "▸ "+actionStyle.Render("Moon trip")) || strings.Contains(out, "New save") {
		t.Errorf("the name is not typed in the New save row's place\n%s", out)
	}
}

// TestSavesTypingReplacesSuggestedName: the first character typed replaces a
// new save's suggested name; after an edit key it adds to it, and a rename
// always adds to the old name.
func TestSavesTypingReplacesSuggestedName(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []tea.KeyPressMsg
		want string
	}{
		{"typed", []tea.KeyPressMsg{keyRunes("m"), keyRunes("o")}, "mo"},
		{"edited first", []tea.KeyPressMsg{{Code: tea.KeyBackspace}, keyRunes("X")}, "DescenX"},
	} {
		sc := NewSavesScreen(savesTheme())
		sc.Open(SavesModeSave, savesFixture(), "Descent")
		sc.HandleKey(keyEnter)
		for _, k := range tc.keys {
			sc.HandleKey(k)
		}
		if got := sc.input.Value(); got != tc.want {
			t.Errorf("%s: name box = %q, want %q", tc.name, got, tc.want)
		}
	}
	sc := NewSavesScreen(savesTheme())
	sc.Open(SavesModeSave, savesFixture(), "Descent")
	sc.HandleKey(keyEnter)
	sc.HandleKey(keyEsc) // leave the suggestion untouched, then rename
	sc.Open(SavesModeLoad, savesFixture(), "")
	sc.HandleKey(keyRunes("r"))
	sc.HandleKey(keyRunes("2"))
	if got := sc.input.Value(); got != "Apollo run2" {
		t.Errorf("rename box = %q, want the old name kept", got)
	}
}
