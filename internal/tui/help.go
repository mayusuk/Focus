package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/config"
)

// The help overlay (spec.md, Views; US11.1 to US11.3, FR-028; Phase 4 plan,
// decision 18): every key of the view, or the picker, it was opened from,
// then those of every view, then the ones while attached. It is a list, so
// the motions and search work in it. All but the attached keys come from the
// registry, so none is missing or stale.

// ConfigKeeper is a view that keeps the config last read without an error,
// which is the one an attach uses; nil before the first.
type ConfigKeeper interface {
	LastConfig() *config.Config
}

// help is the open help overlay.
type help struct {
	// of is the scope whose keys it lists, and title its name.
	of    ViewID
	title string
	// under is the overlay it was opened over, which shows again, as it was,
	// when help closes.
	under Overlay
	list  *List
	// closes is the action whose key the hints show for closing help.
	closes string
}

// toggleHelp is ?: it opens help on the view or the picker shown, and closes
// it when it is open.
func (m *Model) toggleHelp() tea.Cmd {
	if _, ok := m.overlay.(*help); ok {
		return m.closeHelp()
	}
	of := m.scope()
	title := string(of) + " view"
	if of.isOverlay() {
		title = "dispatch " + string(of)
	}
	h := &help{of: of, title: strings.ToUpper(title[:1]) + title[1:], under: m.overlay, list: &List{}, closes: "close-help"}
	h.list.SetRows(m.helpRows(h))
	h.list.Select(0)
	// close-help may lose every key, since the key of help closes it too.
	if _, ok := m.reg.Key(Help, h.closes); !ok {
		h.closes = "help"
	}
	m.OpenOverlay(h)
	return nil
}

// closeHelp closes help, if it is open, and shows again what it was over.
func (m *Model) closeHelp() tea.Cmd {
	if h, ok := m.overlay.(*help); ok {
		m.overlay, m.pending = h.under, nil
	}
	return nil
}

// helpRows are the keys of help's scope, in groups.
func (m *Model) helpRows(h *help) []Row {
	var own, every []helpRow
	for _, a := range m.reg.Actions() {
		if !a.WorksIn(h.of) {
			continue
		}
		row := helpRow{keys: m.keys().All(h.of, a.Name), name: a.Name, hint: a.Hint}
		if len(a.Views) == 0 {
			every = append(every, row)
		} else {
			own = append(own, row)
		}
	}
	const back = "back to Focus"
	attached := []helpRow{
		{keys: KeyLabel("ctrl+c"), hint: "interrupt the agent"},
		{keys: KeyLabel("ctrl+c") + " twice", hint: back},
		{keys: configKeyLabel(m.attachedKeys().DetachKey), hint: back},
	}

	var keysW, nameW int
	groups := []struct {
		title string
		rows  []helpRow
	}{{h.title, own}, {"Every view", every}, {"While attached to a session", attached}}
	if h.of.isOverlay() {
		groups[1].title = "Here and in every view"
	}
	for _, g := range groups {
		for _, r := range g.rows {
			keysW, nameW = max(keysW, lipgloss.Width(r.keys)), max(nameW, lipgloss.Width(r.name))
		}
	}
	var out []Row
	for i, g := range groups {
		if len(g.rows) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, NoteRow{ID: fmt.Sprint("gap:", i)})
		}
		out = append(out, NoteRow{ID: fmt.Sprint("group:", i), Label: g.title})
		for _, r := range g.rows {
			r.keysW, r.nameW = keysW, nameW
			out = append(out, r)
		}
	}
	return out
}

// attachedKeys are the [attached] settings in force, as an attach takes them:
// keymap.toml's over the config's, over the defaults.
func (m *Model) attachedKeys() config.Attached {
	var cfg *config.Config
	for _, id := range m.order {
		if v, ok := m.views[id].(ConfigKeeper); ok {
			cfg = v.LastConfig()
			break
		}
	}
	return config.MergeAttached(cfg, m.keymap)
}

// configKeyLabel is KeyLabel for a key as [attached] writes it, such as
// "ctrl-]".
func configKeyLabel(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	for _, mod := range []string{"ctrl-", "alt-"} {
		if rest, ok := strings.CutPrefix(key, mod); ok {
			key = strings.TrimSuffix(mod, "-") + "+" + rest
		}
	}
	return KeyLabel(key)
}

// Scope implements Overlay.
func (h *help) Scope() ViewID { return Help }

// Cancel implements Overlay.
func (h *help) Cancel(m *Model) { m.closeHelp() }

// List implements Lister.
func (h *help) List() *List { return h.list }

// Hints implements Overlay.
func (h *help) Hints() []KeyHint {
	return []KeyHint{
		{[]string{h.closes}, "close"},
		{[]string{"down", "up"}, "move"},
		{[]string{"search"}, "search"},
		{[]string{"top", "bottom"}, "top/bottom"},
		{[]string{"command-line"}, "command"},
		{[]string{"jump-next-blocked"}, "next blocked"},
	}
}

// helpWidth is the widest help gets.
const helpWidth = 78

// Render implements Overlay: a title with the place in the list, which says
// that there is more than shows, and the list.
func (h *help) Render(width, height int) string {
	w := min(width, helpWidth)
	inner := max(w-paneChromeW, 1)
	at, n, lines := 0, 0, 0
	for i, r := range h.list.Rows() {
		lines += lipgloss.Height(r.Render(max(inner-2, 0), false))
		if selectable(r) {
			n++
			if i <= h.list.Index() {
				at = n
			}
		}
	}
	// The borders and the title take three lines.
	listH := min(lines, max(height-3, 1))
	place := fmt.Sprintf("%d/%d", at, n)
	title := ansi.Truncate("Help", max(inner-lipgloss.Width(place)-1, 0), "…")
	gap := max(inner-lipgloss.Width(title)-lipgloss.Width(place), 1)
	head := styles.pageOn.Render(title) + strings.Repeat(" ", gap) + styles.muted.Render(place)
	body := strings.Split(h.list.Render(inner, listH), "\n")
	for len(body) < listH {
		body = append(body, "")
	}
	return styles.borderFocused.Width(w).Render(head + "\n" + strings.Join(body, "\n"))
}

// helpRow is one action: its keys, its name as the command line takes it, and
// what it does. The keys while attached have no name.
type helpRow struct {
	keys, name, hint string
	// keysW and nameW are the widths of the first two columns.
	keysW, nameW int
}

// Key implements Row.
func (r helpRow) Key() string { return r.name + "\x00" + r.keys }

// Text implements Row.
func (r helpRow) Text() string { return strings.Join([]string{r.keys, r.name, r.hint}, " ") }

// Render implements Row. What the action does goes on a line of its own when
// the three don't fit beside each other.
func (r helpRow) Render(width int, selected bool) string {
	pad := func(s string, w int) string { return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0)) }
	keys, name, hint := pad(r.keys, r.keysW), pad(r.name, r.nameW), r.hint
	if !selected {
		keys, hint = styles.hintKey.Render(keys), styles.hintText.Render(hint)
	}
	line := keys + "  " + name + "  " + hint
	if r.keysW+r.nameW+lipgloss.Width(r.hint)+4 <= width {
		return line
	}
	return ansi.Truncate(strings.TrimRight(keys+"  "+r.name, " "), width, "…") + "\n" +
		ansi.Truncate("  "+hint, width, "…")
}
