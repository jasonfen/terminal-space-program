package screens

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestVABFooterWrapsAndKeepsSaveOpenAt104Columns is the #373 repro for the
// VAB's second footer row: at 104 columns the un-wrapped 132-char string
// ("[+/−] qty  ...  [s] save  [o] open  [esc] back") ran off the pane and
// was cut off mid-token, hiding "[s] save" and "[o] open" entirely — the
// only on-screen way to learn how to keep a build (features-discoverability
// -22-vab-104x24.txt). The fix wraps the footer to as many rows as the
// width needs instead of truncating.
func TestVABFooterWrapsAndKeepsSaveOpenAt104Columns(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.Head.Back = "menu"
	out := ansi.Strip(v.Render(104, 40))

	for _, ln := range strings.Split(out, "\n") {
		if len([]rune(ln)) > 104 {
			t.Errorf("rendered line exceeds 104 columns (%d): %q", len([]rune(ln)), ln)
		}
	}
	if !strings.Contains(out, "[s] save") {
		t.Errorf("footer is missing \"[s] save\" at 104 columns:\n%s", out)
	}
	if !strings.Contains(out, "[o] open") {
		t.Errorf("footer is missing \"[o] open\" at 104 columns:\n%s", out)
	}
	if !strings.Contains(out, "[esc] menu") {
		t.Errorf("footer is missing \"[esc] menu\" at 104 columns:\n%s", out)
	}
}

// TestVABKeyLinesAtDesignSize: at 140x40 every build key is listed, on three
// key lines at the foot of the page (ADR 0082).
func TestVABKeyLinesAtDesignSize(t *testing.T) {
	v := NewVAB(Theme{})
	v.Reset(testVABComps())
	v.Head.Back = "menu"
	v.Head.Status = "a flash"
	lines := strings.Split(ansi.Strip(v.Render(140, 40)), "\n")
	foot := strings.Join(lines[len(lines)-3:], "\n")
	if !strings.Contains(lines[len(lines)-5], "a flash") {
		t.Errorf("the status line is not over the key lines: %q", lines[len(lines)-5])
	}
	for _, ln := range lines[len(lines)-3:] {
		if !strings.HasPrefix(ln, "    [") {
			t.Errorf("key line not at the page margin: %q", ln)
		}
	}
	for _, k := range v.buildKeys() {
		if want := "[" + k.key + "] " + k.act; !strings.Contains(foot, want) {
			t.Errorf("the three key lines lack %q:\n%s", want, foot)
		}
	}
	if above := lines[len(lines)-4]; strings.Contains(above, "[") {
		t.Errorf("a fourth key line: %q", above)
	}
}

// TestWrapFooterHintsKeepsHintsWhole checks the wrap unit directly: a hint
// ("[key] description") must never be split across two lines — only
// gaps between hints are wrap points.
func TestWrapFooterHintsKeepsHintsWhole(t *testing.T) {
	s := "[a] add  [b] bravo  [c] charlie  [d] delta"
	for _, w := range []int{1, 5, 8, 12, 20, 100} {
		lines := wrapFooterHints(s, w)
		joined := strings.Join(lines, "  ")
		if joined != s {
			t.Errorf("wrap at width %d dropped or reordered hints: got %q, want %q", w, joined, s)
		}
		for _, ln := range lines {
			if ln == "" {
				t.Errorf("wrap at width %d produced an empty line", w)
			}
		}
	}
}

func TestWrapFooterHintsEmptyInput(t *testing.T) {
	if got := wrapFooterHints("", 80); got != nil {
		t.Errorf("wrapFooterHints(\"\", 80) = %v, want nil", got)
	}
	if got := wrapFooterHints("hi", 0); got != nil {
		t.Errorf("wrapFooterHints with w<=0 = %v, want nil", got)
	}
}
