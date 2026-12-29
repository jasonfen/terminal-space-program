package screens

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/jasonfen/terminal-space-program/internal/render"
)

// The open page (ADR 0082): no border; title and clock, one dim fact line, the
// content at pageMargin, one status line and one dim key line on the last row.

const pageMargin = 4

// pageChromeRows is every row of an open page that is not content.
const pageChromeRows = 8

// PageHead is what the App hands an open page each frame, already styled but
// for Back, which is where esc leaves the screen for ("menu" or "fly").
type PageHead struct{ Clock, Status, Back string }

type keyHint struct{ key, act string }

func keyLine(th Theme, hints []keyHint) string {
	parts := make([]string, len(hints))
	for i, h := range hints {
		parts[i] = th.Primary.Render("["+h.key+"]") + " " + th.Dim.Render(h.act)
	}
	return strings.Join(parts, th.Dim.Render(" · "))
}

func pageBodyHeight(height int) int { return maxInt(1, height-pageChromeRows) }

// openPage draws exactly height rows (8 at least), none wider than width.
// title and body come styled; fact is plain. above is styled key lines drawn
// over the last one; the status line and the body make room for them.
func openPage(th Theme, width, height int, head PageHead, title, fact string, body []string, keys []keyHint, above ...string) string {
	height = maxInt(pageChromeRows, height)
	rows := make([]string, height)
	indent := strings.Repeat(" ", pageMargin)
	put := func(i int, s string) {
		if s != "" {
			rows[i] = clipLine(indent+s, width)
		}
	}
	put(1, title)
	if head.Clock != "" {
		pad := width - pageMargin - lipgloss.Width(rows[1]) - lipgloss.Width(head.Clock)
		rows[1] = clipLine(rows[1]+strings.Repeat(" ", maxInt(1, pad))+head.Clock, width)
	}
	put(2, th.Dim.Render(fact))
	for i := 0; i < pageBodyHeight(height)-len(above) && i < len(body); i++ {
		put(4+i, body[i])
	}
	put(height-3-len(above), head.Status)
	for i, line := range above {
		put(height-1-len(above)+i, line)
	}
	put(height-1, keyLine(th, keys))
	return strings.Join(rows, "\n")
}

// listRow is one row of the shared list, plain text.
type listRow struct {
	text   string
	note   string // dim, after text; bright with it on the cursor's row
	dim    bool
	action bool // makes something new, unlike the rows it leads
	unlit  bool // the cursor's row in a column without focus: a dim ▸ only
	head   bool // a group heading: the cursor never rests on it
}

// actionStyle sets an action row apart, cursor on it or not.
var actionStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(string(render.ColorTarget)))

// renderList draws rows with ▸ on the cursor's, at most height of them: a
// longer list scrolls around the cursor under "▲ N more" / "▼ N more" (headings
// not counted), with the first shown row's heading kept above it.
func renderList(th Theme, rows []listRow, cursor, height int) []string {
	start, end := 0, len(rows)
	if len(rows) > height {
		n := maxInt(1, height-2)
		start = maxInt(0, minInt(cursor-n/2, len(rows)-n))
		end = start + n
	}
	var out []string
	more := func(mark string, hidden []listRow) {
		n := 0
		for _, r := range hidden {
			if !r.head {
				n++
			}
		}
		if n > 0 {
			out = append(out, th.Dim.Render(fmt.Sprintf("  %s %d more", mark, n)))
		}
	}
	shown, hidden := rows[start:end], start
	// The first shown row's heading takes its place, unless it is the cursor's
	// row or the last of its group.
	if start > 0 && len(shown) > 1 && start != cursor && !shown[0].head && !shown[1].head {
		for i := start - 1; i >= 0; i-- {
			if rows[i].head {
				shown = append([]listRow{rows[i]}, rows[start+1:end]...)
				hidden++
				break
			}
		}
	}
	if start > 0 {
		more("▲", rows[:hidden])
	}
	for j, r := range shown {
		i := start + j
		note := ""
		if r.note != "" {
			note = th.Dim.Render(r.note)
		}
		switch {
		case r.head:
			out = append(out, th.Dim.Render(r.text))
		case i == cursor && r.unlit:
			out = append(out, th.Dim.Render("▸")+" "+r.text+note)
		case i == cursor && r.action:
			out = append(out, th.Primary.Render("▸")+" "+actionStyle.Render(r.text))
		case r.action:
			out = append(out, "  "+actionStyle.Render(r.text))
		case i == cursor && r.dim:
			out = append(out, th.Primary.Render("▸")+" "+th.Dim.Render(r.text))
		case i == cursor:
			out = append(out, th.Primary.Render("▸ "+r.text+r.note))
		case r.dim:
			out = append(out, "  "+th.Dim.Render(r.text))
		default:
			out = append(out, "  "+r.text+note)
		}
	}
	more("▼", rows[end:])
	return out
}

// findLine is a list's `/` find (contains, capitals ignored, ADR 0077).
type findLine struct {
	on   bool
	text []rune
}

// key takes a typed character or backspace and reports whether it did.
func (f *findLine) key(s string) bool {
	if s == "backspace" {
		if len(f.text) > 0 {
			f.text = f.text[:len(f.text)-1]
		}
		return true
	}
	r, ok := typed(s)
	if ok && len(f.text) < 48 {
		f.text = append(f.text, r)
	}
	return ok
}

func (f *findLine) matches(fields ...string) bool {
	want := strings.ToLower(string(f.text))
	for _, s := range fields {
		if strings.Contains(strings.ToLower(s), want) {
			return true
		}
	}
	return false
}
