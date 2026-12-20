package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Overlay is a small panel drawn over the current view, such as the
// dispatch picker. While one is open it takes every key typed in Normal
// mode, the hint line shows its own hints, and the mouse does nothing. A
// line it opens with StartInput is typed below it, in Insert mode, as any
// other.
type Overlay interface {
	// Key handles a key typed in Normal mode.
	Key(m *Model, msg tea.KeyPressMsg) tea.Cmd
	// Render draws the panel, border and all, in at most width columns and
	// height lines.
	Render(width, height int) string
	// Hints are the keys the hint line shows while the overlay is open.
	Hints() []KeyHint
}

// KeyHint is one key in the hint line, and what it does.
type KeyHint struct {
	Key  string
	Text string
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

// overlayHints draws the overlay's hints, as many as fit.
func (m *Model) overlayHints() string {
	var out []string
	used := 0
	for _, h := range m.overlay.Hints() {
		item := styles.hintKey.Render(h.Key) + " " + styles.hintText.Render(h.Text)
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
