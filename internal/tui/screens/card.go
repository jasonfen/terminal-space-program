package screens

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// The card (ADR 0054, #633). Every question the game asks is a card centred
// over the dimmed screen: the question as the title, the choices as short
// rows with their keys in a column, a ▸ on one row. It is the quit card's
// shape (#565) as a shared widget, so every ask draws, moves and answers the
// same way.
//
// A card asks once (#1241): the row picked acts at once. A card whose action
// takes something away opens with the ▸ on the way out.

// CardW is every card's width: the pause card's.
const CardW = MenuCardW

const (
	cardTitleW  = CardW - 4 // the title's room: two indent cells and the box edges
	cardNoteW   = CardW - 6
	cardLabelW  = 26 // the label column when the row has a key; a row with no key may use the whole line
	cardRowW    = CardW - 6
	cardMinRows = 9 // a two- or three-row card is 9 rows tall
)

// CardRow is one choice.
type CardRow struct {
	// ID names the row for the caller's answer; the Card never reads it.
	ID string
	// Label is the verb: one to four words, lower case except a proper name.
	Label string
	// Key is the key column's text ("y", "n  esc"); "" for a letterless row.
	Key string
	// Letters are the keys that pick this row at once ("y", "Y"; "n", "N",
	// "esc"). A destructive extra row has none: it takes ↓/click and enter.
	Letters []string
	// Dim draws the row as one that would refuse now; it can still be picked.
	Dim bool
}

// Card is one question. The zero value is not usable; build it with NewCard.
type Card struct {
	theme  Theme
	title  string
	note   string
	rows   []CardRow
	legend string // the key line
	cursor int              // index into rows
	now    func() time.Time // the highlighted choice's marquee clock; tests pin it
}

// NewCard returns a card with the ▸ on rows[open]. title is
// the question (it is cut to fit); note is at most two dim lines and may be
// empty.
func NewCard(th Theme, title, note string, rows []CardRow, open int) *Card {
	if open < 0 || open >= len(rows) {
		open = 0
	}
	return &Card{theme: th, title: title, note: note, rows: rows, legend: "[↑/↓] pick  [enter] choose", cursor: open, now: time.Now}
}

// Up / Down move the ▸, wrapping at either end.
func (c *Card) Up() { c.cursor = (c.cursor - 1 + len(c.rows)) % len(c.rows) }

func (c *Card) Down() { c.cursor = (c.cursor + 1) % len(c.rows) }

// Choice is the row under the ▸, the one enter picks.
func (c *Card) Choice() int { return c.cursor }

// RowID is the ID of row i.
func (c *Card) RowID(i int) string { return c.rows[i].ID }

// SetCursor puts the ▸ on row i, for a click: the App points the card at the
// clicked row and then sends enter, so a click answers through the same
// handler a key does. An out-of-range row is ignored.
func (c *Card) SetCursor(i int) {
	if i >= 0 && i < len(c.rows) {
		c.cursor = i
	}
}

// Letter is the row that carries key s; ok is false when none does.
func (c *Card) Letter(s string) (row int, ok bool) {
	for i, r := range c.rows {
		for _, l := range r.Letters {
			if l == s {
				return i, true
			}
		}
	}
	return -1, false
}

// noteLines is the note wrapped to the card, at most two lines.
func (c *Card) noteLines() []string {
	var ls []string
	for _, para := range strings.Split(c.note, "\n") { // a "\n" is a deliberate break
		ls = append(ls, wrapText(para, cardNoteW)...)
	}
	if len(ls) > 2 {
		ls = ls[:2]
	}
	return ls
}

// firstRowLine is the line, counted from the box's top edge (line 0), the
// first row sits on: the edge, the title, then the note and its blank, or a
// blank.
func (c *Card) firstRowLine() int {
	if n := len(c.noteLines()); n > 0 {
		return 2 + n + 1
	}
	return 3
}

// Height is the card's height in lines. A two-row card with no note is padded to the 9 a three-row card has.
func (c *Card) Height() int {
	h := c.firstRowLine() + len(c.rows) + 3 // rows, a blank, the legend, the bottom edge
	if h < cardMinRows {
		h = cardMinRows
	}
	return h
}

// HitRow maps a click, counted from the card's top-left corner, to the
// row under it. A click on the box's edges, its text or its blank
// lines is not a hit.
func (c *Card) HitRow(col, row int) (int, bool) {
	if col < 1 || col >= CardW-1 {
		return -1, false
	}
	i := row - c.firstRowLine()
	if i < 0 || i >= len(c.rows) {
		return -1, false
	}
	return i, true
}

// Render returns the card: a rounded CardW-wide box titled with the question,
// an optional dim note, the choices with their keys in a column, and the
// legend.
func (c *Card) Render() string {
	title := "  " + c.theme.Title.Render(cardTitle(c.title))
	var lines []string
	if ns := c.noteLines(); len(ns) > 0 {
		for _, n := range ns {
			lines = append(lines, "  "+c.theme.Dim.Render(n))
		}
	}
	lines = append(lines, "")
	for i, r := range c.rows {
		cursor := "  "
		w := cardLabelW
		if r.Key == "" {
			w = cardRowW
		}
		// A verb too long for the key column keeps its words and puts the key one space after them.
		if r.Key != "" && lipgloss.Width(r.Label) > w-1 {
			w = lipgloss.Width(r.Label) + 1
			if max := cardRowW - lipgloss.Width(r.Key); w > max {
				w = max
			}
		}
		label := truncWidth(r.Label, w-1)
		if i == c.cursor {
			cursor = c.theme.Primary.Render("▸") + " "
			if lipgloss.Width(r.Label) > w-1 {
				label = marquee(r.Label, w-1, c.now())
			}
			label = c.theme.Primary.Render(label)
		} else if r.Dim {
			label = c.theme.Dim.Render(label)
		}
		lines = append(lines, "  "+cursor+padCells(label, w)+c.theme.Dim.Render(r.Key))
	}
	for len(lines)+5 < c.Height() { // a short card pads to its height
		lines = append(lines, "")
	}
	lines = append(lines, "", "  "+c.theme.Footer.Render(c.legend))
	return strings.Join(formBox(c.theme, title, lines, CardW), "\n")
}

// cardTitle cuts a question to the room the title row has (36 cells), keeping
// the "?" it ends in: handles and vessel names have no length limit.
func cardTitle(t string) string {
	room := cardTitleW - 2
	if lipgloss.Width(t) <= room {
		return t
	}
	if stem, ok := strings.CutSuffix(t, "?"); ok {
		return truncWidth(stem, room-1) + "?"
	}
	return truncWidth(t, room)
}
