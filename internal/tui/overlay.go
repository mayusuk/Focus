package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Overlay is a small panel drawn over the current view, such as the
// dispatch picker. While one is open every key typed in Normal mode is
// looked up in its scope alone, the hint line shows its own hints, and the
// mouse does nothing. A line it opens with StartInput is typed below it, in
// Insert mode, as any other.
type Overlay interface {
	// Scope is the scope of the overlay's keys in the registry. A key that
	// isn't bound there does nothing.
	Scope() ViewID
	// Cancel closes the overlay as its own cancel key does, for something
	// that takes its place, such as focus open.
	Cancel(m *Model)
	// Render draws the panel, border and all, in at most width columns and
	// height lines.
	Render(width, height int) string
	// Hints are what the hint line shows while the overlay is open.
	Hints() []KeyHint
}

// KeyHint is one entry of an overlay's hint line: the actions whose keys it
// shows, such as the two that move up and down, and what they do.
type KeyHint struct {
	Actions []string
	Text    string
}

// Lister is an overlay that is a list, which the motions and search act on
// while it is open.
type Lister interface {
	List() *List
}

// OpenOverlay shows o over the current view until CloseOverlay.
func (m *Model) OpenOverlay(o Overlay) {
	m.overlay = o
	m.pending = nil
}

// CloseOverlay closes the overlay, if one is open.
func (m *Model) CloseOverlay() { m.overlay = nil }

// Overlay returns the open overlay, nil when there is none.
func (m *Model) Overlay() Overlay { return m.overlay }

// overlayBody draws the overlay over body, which is width columns and
// height lines: centred across, and a third of the way down.
func (m *Model) overlayBody(body string, width, height int) string {
	box := m.overlay.Render(max(width-4, 1), max(height-2, 1))
	if box == "" {
		return body
	}
	bw, bh := lipgloss.Width(box), lipgloss.Height(box)
	x, y := max((width-bw)/2, 0), max((height-bh)/3, 0)
	return lipgloss.NewCompositor(lipgloss.NewLayer(body), lipgloss.NewLayer(box).X(x).Y(y).Z(1)).Render()
}

// scope is the scope a key is looked up in: the open overlay's, or the
// current view's.
func (m *Model) scope() ViewID {
	if m.overlay != nil {
		return m.overlay.Scope()
	}
	return m.Current().ID()
}

// closeOverlays closes every overlay open, one over another, as its own
// cancel key does, for something that takes their place.
func (m *Model) closeOverlays() {
	for m.overlay != nil {
		o := m.overlay
		// Its owner has to know that it closed.
		o.Cancel(m)
		if m.overlay == o {
			m.CloseOverlay()
		}
	}
}

// overlayHints draws the overlay's hints, as many as fit before the key of
// help. An action with no key is left out, as in a view's hints.
func (m *Model) overlayHints() string {
	var items []string
	for _, h := range m.overlay.Hints() {
		var keys []string
		for _, name := range h.Actions {
			if key, ok := m.reg.Key(m.overlay.Scope(), name); ok {
				keys = append(keys, KeyLabel(key))
			}
		}
		if len(keys) == 0 {
			continue
		}
		items = append(items, hintItem(strings.Join(keys, "/"), h.Text))
	}
	return m.fitHints(items)
}

func hintItem(key, text string) string {
	return styles.hintKey.Render(key) + " " + styles.hintText.Render(text)
}

// fitHints joins as many hints as fit the line, in order, and ends with the
// key of help, for which the others give way (Phase 4 plan, decision 19).
func (m *Model) fitHints(items []string) string {
	last := ""
	if key, ok := m.reg.Key(m.scope(), "help"); ok {
		a, _ := m.reg.Action("help")
		last = hintItem(KeyLabel(key), a.Hint)
	}
	const gap = 2
	room := m.width
	if last != "" {
		room -= lipgloss.Width(last) + gap
	}
	var out []string
	used := 0
	for _, item := range items {
		w := lipgloss.Width(item)
		if len(out) > 0 {
			w += gap
		}
		if used+w > room {
			break
		}
		out = append(out, item)
		used += w
	}
	if last != "" {
		out = append(out, ansi.Truncate(last, m.width, ""))
	}
	return strings.Join(out, strings.Repeat(" ", gap))
}

// renderListPanel draws an overlay that is a list, border and all: a title
// with the place in the list, which says that there is more than shows, and
// the list.
func renderListPanel(title string, l *List, width, height int) string {
	w := min(width, helpWidth)
	inner := max(w-paneChromeW, 1)
	at, n, lines := 0, 0, 0
	for i, r := range l.Rows() {
		lines += lipgloss.Height(r.Render(max(inner-2, 0), false))
		if selectable(r) {
			n++
			if i <= l.Index() {
				at = n
			}
		}
	}
	// The borders and the title take three lines.
	listH := min(lines, max(height-3, 1))
	place := fmt.Sprintf("%d/%d", at, n)
	title = ansi.Truncate(title, max(inner-lipgloss.Width(place)-1, 0), "…")
	gap := max(inner-lipgloss.Width(title)-lipgloss.Width(place), 1)
	head := styles.pageOn.Render(title) + strings.Repeat(" ", gap) + styles.muted.Render(place)
	body := strings.Split(l.Render(inner, listH), "\n")
	for len(body) < listH {
		body = append(body, "")
	}
	return styles.borderFocused.Width(w).Render(head + "\n" + strings.Join(body, "\n"))
}
