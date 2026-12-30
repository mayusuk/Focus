package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Row is one row of a list.
type Row interface {
	// Key identifies the row across reloads, so the selection stays on it
	// when rows move, as a session does when its state changes.
	Key() string
	// Text is the row's plain text, which search matches.
	Text() string
	// Render draws the row in width columns, on one line or more.
	Render(width int, selected bool) string
}

// Unselectable is a row the selection passes over, such as a heading over
// a group of rows or a note saying a group is empty. Motions, search and
// the mouse skip it.
type Unselectable interface {
	Unselectable()
}

func selectable(r Row) bool {
	_, no := r.(Unselectable)
	return !no
}

// NoteRow is a row of muted text that can't be selected, such as a
// heading or a note. It wraps to the width.
type NoteRow struct {
	ID    string
	Label string
}

// Key implements Row.
func (r NoteRow) Key() string { return r.ID }

// Text implements Row.
func (r NoteRow) Text() string { return r.Label }

// Render implements Row.
func (r NoteRow) Render(width int, selected bool) string {
	if width <= 0 {
		return ""
	}
	lines := strings.Split(lipgloss.Wrap(r.Label, width, " "), "\n")
	for i, l := range lines {
		lines[i] = styles.muted.Render(strings.TrimRight(l, " "))
	}
	return strings.Join(lines, "\n")
}

// Unselectable implements Unselectable.
func (NoteRow) Unselectable() {}

// TextRow is a row of plain text.
type TextRow struct {
	ID    string
	Label string
}

// Key implements Row.
func (r TextRow) Key() string { return r.ID }

// Text implements Row.
func (r TextRow) Text() string { return r.Label }

// Render implements Row.
func (r TextRow) Render(width int, selected bool) string {
	return ansi.Truncate(r.Label, width, "…")
}

// List is a list of rows with a selection, the motions j, k, gg and G, and
// search (FR-026). The model draws the selection marker; a row draws only
// itself.
type List struct {
	rows []Row
	sel  int
	// offset is the first row drawn; Render moves it to keep the
	// selection in sight.
	offset int
	// reveal is a row for the next Render to scroll to, as far as the selection
	// can stay in sight; 0 for none, since the first row is where a list starts.
	reveal int
	// Empty is what the list says when it has no rows.
	Empty string
}

// SetRows replaces the rows. The selection stays on the row with the same
// key when there is one, and otherwise keeps its place, on the nearest row
// that can be selected.
func (l *List) SetRows(rows []Row) {
	var key string
	if r, ok := l.Selected(); ok {
		key = r.Key()
	}
	l.rows = rows
	for i, r := range rows {
		if key != "" && r.Key() == key && selectable(r) {
			l.sel = i
			return
		}
	}
	l.Select(l.sel)
}

// Rows returns the rows.
func (l *List) Rows() []Row { return l.rows }

// Len returns the number of rows.
func (l *List) Len() int { return len(l.rows) }

// Index returns the selected row's index, 0 when the list is empty.
func (l *List) Index() int { return l.sel }

// Selected returns the selected row, and false when the list has no row
// that can be selected.
func (l *List) Selected() (Row, bool) {
	if !l.selected(l.sel) {
		return nil, false
	}
	return l.rows[l.sel], true
}

// selected reports whether row i is the selection.
func (l *List) selected(i int) bool {
	return i == l.sel && i >= 0 && i < len(l.rows) && selectable(l.rows[i])
}

// Select moves the selection to row i, kept inside the list. When row i
// can't be selected, the selection goes to the next row that can, or else
// the one before.
func (l *List) Select(i int) {
	i = max(0, min(i, len(l.rows)-1))
	l.sel = i
	if len(l.rows) == 0 || selectable(l.rows[i]) {
		return
	}
	if j, ok := l.nextSelectable(i, 1); ok {
		l.sel = j
	} else if j, ok := l.nextSelectable(i, -1); ok {
		l.sel = j
	}
}

// Reveal has the next Render scroll down so that row i shows too, as far as the
// selection can stay in sight.
func (l *List) Reveal(i int) { l.reveal = i }

// nextSelectable returns the first row that can be selected after row i,
// going by step (1 or -1), and false when there is none.
func (l *List) nextSelectable(i, step int) (int, bool) {
	for j := i + step; j >= 0 && j < len(l.rows); j += step {
		if selectable(l.rows[j]) {
			return j, true
		}
	}
	return 0, false
}

// Move moves the selection by delta rows that can be selected, stopping at
// either end.
func (l *List) Move(delta int) {
	if _, ok := l.Selected(); !ok {
		l.Select(l.sel)
		return
	}
	step := 1
	if delta < 0 {
		step, delta = -1, -delta
	}
	for ; delta > 0; delta-- {
		j, ok := l.nextSelectable(l.sel, step)
		if !ok {
			return
		}
		l.sel = j
	}
}

// Find returns the first row after the selection, going forward or back
// and wrapping around, whose text holds query, ignoring case; the
// selected row itself is tried last.
func (l *List) Find(query string, forward bool) (int, bool) {
	n := len(l.rows)
	if n == 0 || query == "" {
		return 0, false
	}
	q := strings.ToLower(query)
	step := 1
	if !forward {
		step = n - 1
	}
	for i, at := 0, l.sel; i < n; i++ {
		at = (at + step) % n
		if selectable(l.rows[at]) && strings.Contains(strings.ToLower(l.rows[at].Text()), q) {
			return at, true
		}
	}
	return 0, false
}

// rowLines draws row i in width columns as its lines, with the selection
// marker in front.
func (l *List) rowLines(i, width int) []string {
	sel := l.selected(i)
	marker := "  "
	if sel {
		marker = selectedMarker
	}
	text := l.rows[i].Render(max(width-2, 0), sel)
	lines := strings.Split(text, "\n")
	for j, line := range lines {
		if j == 0 {
			line = marker + line
		} else {
			line = "  " + line
		}
		if sel {
			line = styles.selected.Render(ansi.Truncate(line, width, ""))
		}
		lines[j] = line
	}
	return lines
}

// Render draws the list in width columns and height lines, scrolled so the
// selected row shows.
func (l *List) Render(width, height int) string {
	if height <= 0 || width <= 0 {
		return ""
	}
	if len(l.rows) == 0 {
		return styles.muted.Render(ansi.Truncate(l.Empty, width, "…"))
	}
	l.scroll(width, height)
	var out []string
	for i := l.offset; i < len(l.rows) && len(out) < height; i++ {
		out = append(out, l.rowLines(i, width)...)
	}
	if len(out) > height {
		out = out[:height]
	}
	return strings.Join(out, "\n")
}

// scroll moves offset so that the selected row fits in height lines, with
// the headings right above it when they fit too.
func (l *List) scroll(width, height int) {
	l.offset = max(0, min(l.offset, len(l.rows)-1))
	if l.sel < l.offset {
		l.offset = l.sel
		for l.offset > 0 && !selectable(l.rows[l.offset-1]) {
			l.offset--
		}
	}
	// The first row drawn is the earliest, from offset on, from which the
	// rows down to the selection fit; the selection alone when it doesn't
	// fit. Walking back from the selection draws only what fits, so a jump
	// to the end of a long list stays fast.
	l.offset = max(l.offset, l.firstFor(l.sel, width, height))
	if i := min(l.reveal, len(l.rows)-1); i > l.sel {
		l.offset = max(l.offset, min(l.firstFor(i, width, height), l.sel))
	}
	l.reveal = 0
}

// firstFor is the earliest row, from offset on, from which the rows down to row
// last fit in height lines.
func (l *List) firstFor(last, width, height int) int {
	first, used := last, 0
	for i := last; i >= l.offset; i-- {
		used += lipgloss.Height(l.rows[i].Render(max(width-2, 0), l.selected(i)))
		if used > height {
			break
		}
		first = i
	}
	return first
}

// RowAt returns the index of the row drawn on line y of the list as last
// rendered in width columns, for a mouse click; false on a row that can't
// be selected.
func (l *List) RowAt(y, width int) (int, bool) {
	if y < 0 {
		return 0, false
	}
	line := 0
	for i := l.offset; i < len(l.rows); i++ {
		line += lipgloss.Height(l.rows[i].Render(max(width-2, 0), l.selected(i)))
		if y < line {
			return i, selectable(l.rows[i])
		}
	}
	return 0, false
}
