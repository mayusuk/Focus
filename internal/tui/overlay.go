package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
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

// overlayHints draws the overlay's hints, as many as fit. An action with no
// key is left out, as in a view's hints.
func (m *Model) overlayHints() string {
	var out []string
	used := 0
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
		item := styles.hintKey.Render(strings.Join(keys, "/")) + " " + styles.hintText.Render(h.Text)
		w := lipgloss.Width(item)
		if len(out) > 0 {
			w += 2
		}
		if used+w > m.width {
			break
		}
		out = append(out, item)
		used += w
	}
	return strings.Join(out, "  ")
}
