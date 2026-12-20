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
	// Empty is what the list says when it has no rows.
	Empty string
}

// SetRows replaces the rows. The selection stays on the row with the same
// key when there is one, and otherwise keeps its place.
func (l *List) SetRows(rows []Row) {
	var key string
	if r, ok := l.Selected(); ok {
		key = r.Key()
	}
	l.rows = rows
	for i, r := range rows {
		if key != "" && r.Key() == key {
			l.sel = i
			return
		}
	}
	l.sel = min(l.sel, max(len(rows)-1, 0))
}

// Rows returns the rows.
func (l *List) Rows() []Row { return l.rows }

// Len returns the number of rows.
func (l *List) Len() int { return len(l.rows) }

// Index returns the selected row's index, 0 when the list is empty.
func (l *List) Index() int { return l.sel }

// Selected returns the selected row, and false when the list is empty.
func (l *List) Selected() (Row, bool) {
	if len(l.rows) == 0 {
		return nil, false
	}
	return l.rows[l.sel], true
}

// Select moves the selection to row i, kept inside the list.
func (l *List) Select(i int) {
	l.sel = max(0, min(i, len(l.rows)-1))
}

// Move moves the selection by delta rows, stopping at either end.
func (l *List) Move(delta int) { l.Select(l.sel + delta) }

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
		if strings.Contains(strings.ToLower(l.rows[at].Text()), q) {
			return at, true
		}
	}
	return 0, false
}

// rowLines draws row i in width columns as its lines, with the selection
// marker in front.
func (l *List) rowLines(i, width int) []string {
	marker := "  "
	if i == l.sel {
		marker = selectedMarker
	}
	text := l.rows[i].Render(max(width-2, 0), i == l.sel)
	lines := strings.Split(text, "\n")
	for j, line := range lines {
		if j == 0 {
			line = marker + line
		} else {
			line = "  " + line
		}
		if i == l.sel {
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

// scroll moves offset so that the selected row fits in height lines.
func (l *List) scroll(width, height int) {
	l.offset = max(0, min(l.offset, len(l.rows)-1))
	if l.sel < l.offset {
		l.offset = l.sel
		return
	}
	for l.offset < l.sel {
		used := 0
		for i := l.offset; i <= l.sel; i++ {
			used += lipgloss.Height(l.rows[i].Render(max(width-2, 0), i == l.sel))
		}
		if used <= height {
			return
		}
		l.offset++
	}
}

// RowAt returns the index of the row drawn on line y of the list as last
// rendered in width columns, for a mouse click.
func (l *List) RowAt(y, width int) (int, bool) {
	if y < 0 {
		return 0, false
	}
	line := 0
	for i := l.offset; i < len(l.rows); i++ {
		line += lipgloss.Height(l.rows[i].Render(max(width-2, 0), i == l.sel))
		if y < line {
			return i, true
		}
	}
	return 0, false
}
