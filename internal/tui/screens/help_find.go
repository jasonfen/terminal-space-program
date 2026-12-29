package screens

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jasonfen/terminal-space-program/internal/keylayout"
)

// The `/` find across every help page (#1243): while find.on the screen is the
// result list; found is a result's page, one esc above that list.

// helpView is what clearing the find goes back to.
type helpView struct {
	page, cursor, off int
	direct            bool
}

type helpHit struct {
	page int
	row  [2]string
}

// CapturingText reports whether typed keys are the find's text.
func (h *Help) CapturingText() bool { return h.find.on }

// hits is every row matching the find, in page order, by what the page shows.
func (h *Help) hits() []helpHit {
	var out []helpHit
	for n := range helpPageCount() {
		secs := firstFlight
		if n > 0 {
			secs = helpSections[n-1 : n]
		}
		for _, s := range secs {
			for _, g := range s.groups {
				for _, r := range g.rows {
					if h.find.matches(keylayout.DisplayToken(h.layout, r[0]), r[1], g.title, s.header, pageTitle(n)) {
						out = append(out, helpHit{n, r})
					}
				}
			}
		}
	}
	return out
}

func (h *Help) startFind() {
	h.under = helpView{h.page, h.cursor, h.vp.YOffset(), h.direct}
	h.find, h.found, h.hit = findLine{on: true}, false, 0
}

func (h *Help) findKey(msg tea.KeyPressMsg) {
	switch k := msg.String(); k {
	case "up":
		h.Wheel(-1)
	case "down":
		h.Wheel(1)
	case "enter":
		if hits := h.hits(); h.hit < len(hits) {
			h.page, h.cursor, h.direct = hits[h.hit].page, hits[h.hit].page, false
			h.mark, h.found, h.jump = hits[h.hit].row, true, true
			h.find.on = false
		}
	default:
		if h.find.key(k) {
			h.hit = 0
		}
	}
}

// clearFind drops the results and puts back the view `/` was pressed on.
func (h *Help) clearFind() {
	u := h.under
	h.find = findLine{}
	h.page, h.cursor, h.direct = u.page, u.cursor, u.direct
	h.restore = &u.off
}

func (h *Help) renderFind(width, height int) string {
	hits := h.hits()
	var rows []listRow
	cursor := 0
	for i, hit := range hits {
		if i == 0 || hit.page != hits[i-1].page {
			rows = append(rows, listRow{text: pageTitle(hit.page), head: true})
		}
		if i == h.hit {
			cursor = len(rows)
		}
		token := keylayout.DisplayToken(h.layout, hit.row[0])
		rows = append(rows, listRow{text: fmt.Sprintf("%-*s %s", helpKeyColumn-1, token, hit.row[1])})
	}
	body := renderList(h.theme, rows, cursor, pageBodyHeight(height))
	if len(hits) == 0 {
		body = []string{h.theme.Dim.Render(fmt.Sprintf("  (no help row matches %q)", string(h.find.text)))}
	}
	all := (&Help{}).hits()
	title := h.theme.Title.Render("Help") + "   " + h.theme.Primary.Render("find:") + " " + string(h.find.text) + "▏"
	keys := []keyHint{{"type", "a key or word"}}
	if len(hits) > 1 {
		keys = append(keys, keyHint{"↑/↓", "move"})
	}
	if len(hits) > 0 {
		keys = append(keys, keyHint{"enter", "open"})
	}
	return openPage(h.theme, width, height, h.Head, title, fmt.Sprintf("%d of %d rows", len(hits), len(all)),
		body, append(keys, keyHint{"esc", "clear"}))
}

// scrollToPending applies the one-off scroll a find leaves: to the opened row,
// or back to where the page was.
func (h *Help) scrollToPending(layout keylayout.Layout, lines []string, textW int) {
	if h.jump {
		marked := h.renderRows(layout, [][2]string{h.mark}, textW)[0]
		at := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, marked) })
		h.vp.SetYOffset(at - h.vp.Height()/3)
	}
	if h.restore != nil {
		h.vp.SetYOffset(*h.restore)
	}
	h.jump, h.restore = false, nil
}
